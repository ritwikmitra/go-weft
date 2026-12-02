package cache

import (
	"context"
	"log/slog"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/load"
)

// fill loads key after an L1 miss; calls are coalesced per key. A usable
// L2 entry wins (one past soft_ttl also starts a refresh); otherwise the
// source is called.
func (c *Cache[K, V]) fill(ctx context.Context, key K) (Entry[V], error) {
	k := c.o.Key(key)
	e, ok := c.l2Get(ctx, k)
	if ok {
		switch e.state(time.Now(), c.cfg.StaleIfError) {
		case fresh:
			c.setL1(k, e)
			c.observe(EventL2Hit)
			return e, nil
		case stale:
			c.setL1(k, e)
			c.refresh(ctx, key)
			c.observe(EventStale)
			return e, nil
		}
	}
	return c.load(ctx, key, c.fallback(k, e, ok))
}

// refresh starts a background reload of key unless one is running, and
// reports whether it started one. The reload uses an L2 entry only if it
// is fresh (another replica already refreshed it).
func (c *Cache[K, V]) refresh(ctx context.Context, key K) bool {
	k := c.o.Key(key)
	if _, running := c.refreshing.LoadOrStore(k, struct{}{}); running {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer c.refreshing.Delete(k)
		e, ok := c.l2Get(ctx, k)
		if ok && e.state(time.Now(), c.cfg.StaleIfError) == fresh {
			c.setL1(k, e)
			return
		}
		if _, err := c.load(ctx, key, c.fallback(k, e, ok)); err != nil {
			c.o.Logger.LogAttrs(ctx, slog.LevelWarn, "cache refresh failed", slog.String("cache", c.name), slog.String("error", err.Error()))
		}
	}()
	return true
}

// fallback returns the newest entry that stale_if_error allows serving if
// the source fails: the L2 entry e (when found) or the L1 entry.
func (c *Cache[K, V]) fallback(k string, e Entry[V], found bool) *Entry[V] {
	now := time.Now()
	if l1, ok := c.l1Get(k); ok && (!found || l1.Loaded.After(e.Loaded)) {
		e, found = l1, true
	}
	if !found || e.state(now, c.cfg.StaleIfError) == dead || e.Missing {
		return nil
	}
	return &e
}

// load calls the source under the L2 lease and stores the result. While
// another replica holds the lease it serves fallback, if there is one, or
// waits for that replica's value. A NOT_FOUND result becomes a tombstone;
// any other failure serves fallback if there is one.
func (c *Cache[K, V]) load(ctx context.Context, key K, fallback *Entry[V]) (Entry[V], error) {
	k := c.o.Key(key)
	token, leased := c.tryLease(ctx, k)
	if !leased {
		if fallback != nil {
			return *fallback, nil
		}
		c.observe(EventLeaseWait)
		if e, ok := c.waitForL2(ctx, k); ok {
			return e, nil
		}
	}
	if token != "" {
		defer c.releaseLease(ctx, k, token)
	}
	start := time.Now()
	v, err := c.callSource(ctx, key)
	c.observeLoad(time.Since(start), err)
	ttl := jitter(c.cfg.TTL, c.cfg.Jitter)
	e := Entry[V]{Value: v, Loaded: start, Soft: c.cfg.softTTL(ttl), TTL: ttl, Delta: time.Since(start)}
	switch {
	case err == nil:
		c.observe(EventMiss)
	case weft.CodeOf(err) == weft.CodeNotFound && c.cfg.NegativeTTL > 0:
		ttl := jitter(c.cfg.NegativeTTL, c.cfg.Jitter)
		e = Entry[V]{Missing: true, Loaded: start, Soft: ttl, TTL: ttl}
	case fallback != nil:
		c.observe(EventStaleOnError)
		c.o.Logger.LogAttrs(ctx, slog.LevelWarn, "cache source failed, serving an old value", slog.String("cache", c.name),
			slog.Duration("age", time.Since(fallback.Loaded)), slog.String("error", err.Error()))
		return *fallback, nil
	default:
		return Entry[V]{}, err
	}
	c.store(ctx, k, e)
	return e, nil
}

// callSource calls the source through the guard, if there is one.
func (c *Cache[K, V]) callSource(ctx context.Context, key K) (V, error) {
	if c.o.Guard == nil {
		return c.o.Source(ctx, key)
	}
	return load.Call(ctx, c.o.Guard, func(ctx context.Context) (V, error) { return c.o.Source(ctx, key) })
}

// waitForL2 polls L2 until the lease holder has stored a usable value or
// the lease time passes.
func (c *Cache[K, V]) waitForL2(ctx context.Context, k string) (Entry[V], bool) {
	poll := max(c.cfg.Lease/20, 5*time.Millisecond)
	t := time.NewTicker(poll)
	defer t.Stop()
	deadline := time.Now().Add(c.cfg.Lease)
	for time.Now().Before(deadline) {
		select {
		case <-t.C:
		case <-ctx.Done():
			return Entry[V]{}, false
		}
		if e, ok := c.l2Get(ctx, k); ok && e.state(time.Now(), 0) <= stale {
			c.setL1(k, e)
			return e, true
		}
	}
	return Entry[V]{}, false
}
