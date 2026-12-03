package rueidis_test

import (
	"context"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/rueidis"
	"github.com/ritwikmitra/go-weft/config"
)

// realRedis is WEFT_TEST_REDIS_URL with database 1, which this package's
// tests may flush; other packages use other databases.
var realRedis = withDB(os.Getenv("WEFT_TEST_REDIS_URL"), "1")

func withDB(url, db string) string {
	if url == "" {
		return ""
	}
	return regexp.MustCompile(`(/\d+)?$`).ReplaceAllString(url, "/"+db)
}

// connect opens a client on WEFT_TEST_REDIS_URL with client-side caching,
// or on an in-process miniredis without it (miniredis has no client
// tracking). The database is flushed first.
func connect(t *testing.T) *rueidis.Client {
	t.Helper()
	cfg := config.Defaults[rueidis.Config]()
	cfg.URL = realRedis
	if realRedis == "" {
		cfg.URL, cfg.ClientCacheTTL = "redis://"+miniredis.RunT(t).Addr(), 0
	}
	c := open(t, cfg)
	u := c.Unwrap()
	if err := u.Do(context.Background(), u.B().Flushdb().Build()).Error(); err != nil {
		t.Fatal(err)
	}
	return c
}

func open(t *testing.T, cfg rueidis.Config) *rueidis.Client {
	t.Helper()
	c, err := rueidis.Connect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestGetSetDelete(t *testing.T) {
	c, ctx := connect(t), context.Background()
	if _, ok, err := c.Get(ctx, "k"); ok || err != nil {
		t.Fatalf("missing key: %v %v", ok, err)
	}
	if err := c.Set(ctx, "k", []byte("v\x00binary"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := c.Get(ctx, "k"); string(b) != "v\x00binary" || !ok || err != nil {
		t.Fatalf("%q %v %v", b, ok, err)
	}
	if err := c.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.Get(ctx, "k"); ok {
		t.Fatal("deleted key present")
	}
}

func TestLease(t *testing.T) {
	c, ctx := connect(t), context.Background()
	token, ok, err := c.TryLease(ctx, "l", time.Minute)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, ok, _ := c.TryLease(ctx, "l", time.Minute); ok {
		t.Fatal("second lease granted")
	}
	if err := c.ReleaseLease(ctx, "l", "not-mine"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.TryLease(ctx, "l", time.Minute); ok {
		t.Fatal("released with the wrong token")
	}
	if err := c.ReleaseLease(ctx, "l", token); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.TryLease(ctx, "l", time.Minute); !ok {
		t.Fatal("lease not released")
	}
}

func TestClientSideCacheIsInvalidatedByRedis(t *testing.T) {
	if realRedis == "" {
		t.Skip("needs WEFT_TEST_REDIS_URL: miniredis has no client tracking")
	}
	reader, writer, ctx := connect(t), connect(t), context.Background()
	if err := writer.Set(ctx, "user:1", []byte("v1"), time.Minute); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second read is served from memory
		if b, _, err := reader.Get(ctx, "user:1"); string(b) != "v1" || err != nil {
			t.Fatalf("%q %v", b, err)
		}
	}
	if err := writer.Set(ctx, "user:1", []byte("v2"), time.Minute); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for b, _, _ := reader.Get(ctx, "user:1"); string(b) != "v2"; b, _, _ = reader.Get(ctx, "user:1") {
		if time.Now().After(deadline) {
			t.Fatalf("reader still serves %q from its local cache", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReplicasShareLoadAndInvalidation(t *testing.T) {
	c := connect(t)
	var calls, version atomic.Int32
	src := func(context.Context, string) (int32, error) {
		calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		return version.Load(), nil
	}
	newReplica := func() *cache.Cache[string, int32] {
		r, err := cache.New("users", config.Defaults[cache.Config](), cache.Options[string, int32]{
			Source: src, L1: &syncL1{}, L2: c, Broadcast: c,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		return r
	}
	r1, r2 := newReplica(), newReplica()
	var wg sync.WaitGroup
	for _, r := range []*cache.Cache[string, int32]{r1, r2, r1, r2} {
		wg.Go(func() {
			if _, err := r.Get(context.Background(), "u1"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("source called %d times", n)
	}
	version.Store(2)
	if err := r1.Invalidate(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for v, _ := r2.Get(context.Background(), "u1"); v != 2; v, _ = r2.Get(context.Background(), "u1") {
		if time.Now().After(deadline) {
			t.Fatal("replica 2 kept the old value")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// syncL1 is a minimal L1 that ignores ttl.
type syncL1 struct{ m sync.Map }

func (l *syncL1) Get(k string) (cache.Entry[int32], bool) {
	v, ok := l.m.Load(k)
	if !ok {
		return cache.Entry[int32]{}, false
	}
	return v.(cache.Entry[int32]), true
}

func (l *syncL1) Set(k string, e cache.Entry[int32], _ time.Duration) { l.m.Store(k, e) }

func (l *syncL1) Delete(k string) { l.m.Delete(k) }
