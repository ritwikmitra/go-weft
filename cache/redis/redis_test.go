package redis_test

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/redis"
	"github.com/ritwikmitra/go-weft/config"
)

// connect uses WEFT_TEST_REDIS_URL (a database the test may flush) when
// set, and an in-process miniredis otherwise.
func connect(t *testing.T) *redis.Client {
	t.Helper()
	url := os.Getenv("WEFT_TEST_REDIS_URL")
	if url == "" {
		url = "redis://" + miniredis.RunT(t).Addr()
	}
	c, err := redis.Connect(context.Background(), redis.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Unwrap().FlushDB(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGetSetDelete(t *testing.T) {
	c, ctx := connect(t), context.Background()
	if _, ok, err := c.Get(ctx, "k"); ok || err != nil {
		t.Fatalf("missing key: %v %v", ok, err)
	}
	if err := c.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := c.Get(ctx, "k"); string(b) != "v" || !ok || err != nil {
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

func TestReplicasShareLoadAndInvalidation(t *testing.T) {
	c := connect(t)
	var calls atomic.Int32
	var version atomic.Int32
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
func (l *syncL1) Delete(k string)                                     { l.m.Delete(k) }
