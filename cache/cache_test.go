package cache_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/config"
)

// mapL1 is a test L1 that ignores ttl.
type mapL1 struct{ m sync.Map }

func (l *mapL1) Get(k string) (cache.Entry[string], bool) {
	v, ok := l.m.Load(k)
	if !ok {
		return cache.Entry[string]{}, false
	}
	return v.(cache.Entry[string]), true
}
func (l *mapL1) Set(k string, e cache.Entry[string], _ time.Duration) { l.m.Store(k, e) }
func (l *mapL1) Delete(k string)                                      { l.m.Delete(k) }

// bus is an in-process Broadcaster.
type bus struct {
	mu   sync.Mutex
	subs map[string][]func([]byte)
}

func (b *bus) Broadcast(_ context.Context, ch string, msg []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, fn := range b.subs[ch] {
		fn(msg)
	}
	return nil
}

func (b *bus) Subscribe(ch string, fn func([]byte)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = map[string][]func([]byte){}
	}
	b.subs[ch] = append(b.subs[ch], fn)
	return func() {}, nil
}

// source counts calls and returns value+key, or err if set.
type source struct {
	calls atomic.Int32
	delay time.Duration
	mu    sync.Mutex
	value string
	err   error
}

func (s *source) get(_ context.Context, k string) (string, error) {
	s.calls.Add(1)
	time.Sleep(s.delay)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.value + k, s.err
}

func (s *source) set(value string, err error) {
	s.mu.Lock()
	s.value, s.err = value, err
	s.mu.Unlock()
}

func cfg(edit func(*cache.Config)) cache.Config {
	c := config.Defaults[cache.Config]()
	c.EarlyRefresh = "none"
	if edit != nil {
		edit(&c)
	}
	return c
}

func newCache(t *testing.T, c cache.Config, o cache.Options[string, string]) *cache.Cache[string, string] {
	t.Helper()
	cc, err := cache.New("users", c, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cc.Close)
	return cc
}

func mustGet(t *testing.T, c *cache.Cache[string, string], k, want string) {
	t.Helper()
	if v, err := c.Get(context.Background(), k); err != nil || v != want {
		t.Fatalf("Get(%q) = %q, %v; want %q", k, v, err, want)
	}
}

func TestReadThroughAndCoalescing(t *testing.T) {
	src := &source{value: "v-", delay: 20 * time.Millisecond}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: src.get, L1: &mapL1{}})
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { mustGet(t, c, "a", "v-a") })
	}
	wg.Wait()
	mustGet(t, c, "a", "v-a")
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times", n)
	}
}

func TestLeaseAcrossReplicas(t *testing.T) {
	src := &source{value: "v-", delay: 50 * time.Millisecond}
	l2 := cache.NewMemory()
	var wg sync.WaitGroup
	for range 4 { // four replicas, each with its own L1
		c := newCache(t, cfg(nil), cache.Options[string, string]{Source: src.get, L1: &mapL1{}, L2: l2})
		wg.Go(func() { mustGet(t, c, "a", "v-a") })
	}
	wg.Wait()
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times across replicas", n)
	}
}

func TestTombstone(t *testing.T) {
	src := &source{err: weft.NewError(weft.CodeNotFound, "USER_NOT_FOUND", "no such user")}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: src.get, L1: &mapL1{}, L2: cache.NewMemory()})
	for range 3 {
		if _, err := c.Get(context.Background(), "ghost"); weft.CodeOf(err) != weft.CodeNotFound {
			t.Fatalf("err = %v", err)
		}
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("source called %d times", n)
	}
}

func TestStaleWhileRevalidate(t *testing.T) {
	src := &source{value: "old-"}
	c := newCache(t, cfg(func(c *cache.Config) { c.SoftTTL, c.Jitter = 20*time.Millisecond, 0 }),
		cache.Options[string, string]{Source: src.get, L1: &mapL1{}})
	mustGet(t, c, "a", "old-a")
	src.set("new-", nil)
	time.Sleep(30 * time.Millisecond)
	mustGet(t, c, "a", "old-a") // served stale; refresh starts
	deadline := time.Now().Add(time.Second)
	for v, _ := c.Get(context.Background(), "a"); v != "new-a"; v, _ = c.Get(context.Background(), "a") {
		if time.Now().After(deadline) {
			t.Fatal("never refreshed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStaleIfError(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(func(c *cache.Config) { c.TTL, c.Jitter, c.StaleIfError = 20*time.Millisecond, 0, time.Minute }),
		cache.Options[string, string]{Source: src.get, L1: &mapL1{}})
	mustGet(t, c, "a", "v-a")
	src.set("", errors.New("db down"))
	time.Sleep(30 * time.Millisecond)
	mustGet(t, c, "a", "v-a")
	if _, err := c.Get(context.Background(), "b"); err == nil {
		t.Fatal("no error for a key never loaded")
	}
}

func TestInvalidateEveryReplica(t *testing.T) {
	src := &source{value: "v1-"}
	l2, b := cache.NewMemory(), &bus{}
	o := func() cache.Options[string, string] {
		return cache.Options[string, string]{Source: src.get, L1: &mapL1{}, L2: l2, Broadcast: b}
	}
	r1, r2 := newCache(t, cfg(nil), o()), newCache(t, cfg(nil), o())
	mustGet(t, r1, "a", "v1-a")
	mustGet(t, r2, "a", "v1-a")
	src.set("v2-", nil)
	if err := r1.Invalidate(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	mustGet(t, r2, "a", "v2-a")
	mustGet(t, r1, "a", "v2-a")
}

func TestBulkSource(t *testing.T) {
	var calls atomic.Int32
	bulk := func(_ context.Context, keys []string) (map[string]string, error) {
		calls.Add(1)
		out := map[string]string{}
		for _, k := range keys {
			if k != "ghost" {
				out[k] = "v-" + k
			}
		}
		return out, nil
	}
	c := newCache(t, cfg(nil), cache.Options[string, string]{BulkSource: bulk, L1: &mapL1{}})
	got, err := c.GetMany(context.Background(), []string{"a", "b", "ghost"})
	if err != nil || len(got) != 2 || got["b"] != "v-b" || calls.Load() != 1 {
		t.Fatalf("%v, %v, %d bulk calls", got, err, calls.Load())
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	if _, err := cache.New("x", cfg(func(c *cache.Config) { c.Jitter = 1 }), cache.Options[string, string]{Source: (&source{}).get}); err == nil {
		t.Fatal("jitter 1 accepted")
	}
	if _, err := cache.New("x", cfg(nil), cache.Options[string, string]{}); err == nil {
		t.Fatal("no source accepted")
	}
}
