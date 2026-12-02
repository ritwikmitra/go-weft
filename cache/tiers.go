package cache

import (
	"context"
	"log/slog"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/deadline"
)

func (c *Cache[K, V]) l1Get(k string) (Entry[V], bool) {
	if c.o.L1 == nil {
		return Entry[V]{}, false
	}
	return c.o.L1.Get(k)
}

// setL1 keeps e in L1 for l1.ttl, or less if it would be dead sooner.
func (c *Cache[K, V]) setL1(k string, e Entry[V]) {
	if c.o.L1 == nil {
		return
	}
	ttl := min(c.cfg.L1.TTL, time.Until(e.Loaded.Add(c.keep(e))))
	if ttl > 0 {
		c.o.L1.Set(k, e, ttl)
	}
}

func (c *Cache[K, V]) dropL1(k string) {
	if c.o.L1 != nil {
		c.o.L1.Delete(k)
	}
}

// keep is how long after loading e is worth storing: its ttl plus
// stale_if_error (tombstones are never served past their ttl).
func (c *Cache[K, V]) keep(e Entry[V]) time.Duration {
	if e.Missing {
		return e.TTL
	}
	return e.TTL + c.cfg.StaleIfError
}

// l2Get reads and decodes k from L2. Errors, an open L2 breaker and
// undecodable entries count as misses (and are logged or observed).
func (c *Cache[K, V]) l2Get(ctx context.Context, k string) (Entry[V], bool) {
	if c.o.L2 == nil {
		return Entry[V]{}, false
	}
	var b []byte
	var found bool
	err := c.l2Call(ctx, func(ctx context.Context) (err error) {
		b, found, err = c.o.L2.Get(ctx, c.l2Key(k))
		return err
	})
	if err != nil {
		c.observe(EventL2Error)
		return Entry[V]{}, false
	}
	if !found {
		return Entry[V]{}, false
	}
	e, value, err := decodeEntry[V](b)
	if err == nil && !e.Missing {
		e.Value, err = c.o.Codec.Unmarshal(value)
	}
	if err != nil {
		c.o.Logger.LogAttrs(ctx, slog.LevelWarn, "cache entry undecodable, treating as a miss (WEFT1902)",
			slog.String("cache", c.name), slog.String("error", err.Error()))
		return Entry[V]{}, false
	}
	return e, true
}

// store writes e to L1 and L2. An L2 failure is observed, not returned:
// the value is still served from this load.
func (c *Cache[K, V]) store(ctx context.Context, k string, e Entry[V]) {
	c.setL1(k, e)
	if c.o.L2 == nil {
		return
	}
	var value []byte
	if !e.Missing {
		var err error
		if value, err = c.o.Codec.Marshal(e.Value); err != nil {
			c.o.Logger.LogAttrs(ctx, slog.LevelWarn, "cache value not encodable, not stored in L2 (WEFT1902)",
				slog.String("cache", c.name), slog.String("error", err.Error()))
			return
		}
	}
	err := c.l2Call(ctx, func(ctx context.Context) error {
		return c.o.L2.Set(ctx, c.l2Key(k), encodeEntry(e, value), c.keep(e))
	})
	if err != nil {
		c.observe(EventL2Error)
	}
}

// tryLease takes the load lease on k. leased is false only when another
// replica holds it; without a Leaser, with leases off or when L2 fails it
// is true with no token, so the caller loads.
func (c *Cache[K, V]) tryLease(ctx context.Context, k string) (token string, leased bool) {
	if c.leaser == nil || c.cfg.Lease <= 0 {
		return "", true
	}
	err := c.l2Call(ctx, func(ctx context.Context) (err error) {
		token, leased, err = c.leaser.TryLease(ctx, c.l2Key(k)+":lease", c.cfg.Lease)
		return err
	})
	if err != nil {
		c.observe(EventL2Error)
		return "", true
	}
	return token, leased
}

func (c *Cache[K, V]) releaseLease(ctx context.Context, k, token string) {
	err := c.l2Call(context.WithoutCancel(ctx), func(ctx context.Context) error {
		return c.leaser.ReleaseLease(ctx, c.l2Key(k)+":lease", token)
	})
	if err != nil {
		c.observe(EventL2Error) // the lease expires on its own
	}
}

// l2Call runs fn against L2 through the L2 breaker, within l2_timeout.
func (c *Cache[K, V]) l2Call(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := deadline.Cap(ctx, c.cfg.L2Timeout)
	defer cancel()
	return c.l2breaker.Do(ctx, fn)
}

func (c *Cache[K, V]) observeLoad(d time.Duration, err error) {
	if c.o.Observer != nil {
		c.o.Observer.ObserveLoad(c.name, d, err)
	}
}

// notFound is the error Get returns for a cached tombstone.
func notFound(name string) error {
	return weft.NewError(weft.CodeNotFound, "NOT_FOUND", name+": not found (cached)")
}
