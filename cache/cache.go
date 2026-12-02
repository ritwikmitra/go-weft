// Package cache is a tiered read-through cache: an in-process tier (L1),
// a shared tier (L2) and the source behind them, with protection against
// stampedes, missing keys and failing tiers.
//
//	users, err := cache.New("users", cfg.Caches.Get("users"), cache.Options[UserID, *User]{
//		Source: q.GetUser,
//		L1:     otter.New[*User](cfg.Caches.Get("users").L1.MaxEntries),
//		L2:     redis.New(rdb),
//		Broadcast: natsps.Broadcaster(nc),
//	})
//	u, err := users.Get(ctx, id)
//	err = users.Invalidate(ctx, id) // after writing the user
//
// Get serves a fresh L1 value, serves a value past soft_ttl while one
// background refresh runs, and otherwise loads once per key per process
// (coalesced): from L2, or from the source under a lease so that only one
// replica loads it. A source NOT_FOUND is cached as a tombstone for
// negative_ttl. When the source fails, a value up to stale_if_error past
// its ttl is served instead. A breaker skips a failing L2.
//
// The package uses only the standard library; tiers are separate modules.
package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/load"
	"github.com/ritwikmitra/go-weft/resilience/breaker"
)

// Options wires a cache's source and tiers. Source (or BulkSource) is
// required; every other field is optional.
type Options[K comparable, V any] struct {
	// Source loads one key. Return a weft NOT_FOUND error for a key that
	// does not exist, so it is cached as a tombstone.
	Source func(ctx context.Context, key K) (V, error)
	// BulkSource loads many keys in one call; concurrent misses are
	// batched (see load.Batcher). Keys missing from the map are NOT_FOUND.
	BulkSource func(ctx context.Context, keys []K) (map[K]V, error)
	// Guard bounds source calls (timeout, bulkhead, rate limit, breaker).
	Guard *load.Guard
	L1    L1[V]
	L2    L2 // used as a Leaser too if it implements one
	// Broadcast sends invalidations to the other replicas.
	Broadcast Broadcaster
	Codec     Codec[V]       // default JSON
	Key       func(K) string // default: the string itself, or fmt.Sprint
	Observer  Observer
	Logger    *slog.Logger // default slog.Default()
}

// Cache is safe for concurrent use.
type Cache[K comparable, V any] struct {
	name       string
	cfg        Config
	o          Options[K, V]
	leaser     Leaser
	l2breaker  *breaker.Breaker
	fills      *load.Loader[K, Entry[V]]
	refreshing sync.Map // L1 key → struct{} while a background refresh runs
	stop       func()   // ends the invalidation subscription
}

// New returns the cache called name. It fails (WEFT1901) if cfg is
// invalid, no source is set, or the invalidation subscription fails.
func New[K comparable, V any](name string, cfg Config, o Options[K, V]) (*Cache[K, V], error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("cache %s: %w (WEFT1901)", name, err)
	}
	c := &Cache[K, V]{name: name, cfg: cfg, o: withDefaults(o), stop: func() {}}
	if c.o.Source == nil {
		return nil, fmt.Errorf("cache %s: Options.Source or Options.BulkSource is required (WEFT1901)", name)
	}
	c.leaser, _ = o.L2.(Leaser)
	c.l2breaker = breaker.New("cache "+name+" l2", config.Defaults[breaker.Config]())
	c.fills = load.New(c.fill)
	if o.Broadcast != nil {
		stop, err := o.Broadcast.Subscribe(c.channel(), func(key []byte) { c.dropL1(string(key)) })
		if err != nil {
			return nil, fmt.Errorf("cache %s: subscribe to invalidations: %w (WEFT1901)", name, err)
		}
		c.stop = stop
	}
	return c, nil
}

// withDefaults fills the optional Options fields and turns a BulkSource
// into a batched Source.
func withDefaults[K comparable, V any](o Options[K, V]) Options[K, V] {
	if o.Source == nil && o.BulkSource != nil {
		o.Source = load.NewBatcher(o.BulkSource).Get
	}
	if o.Codec == nil {
		o.Codec = JSON[V]{}
	}
	if o.Key == nil {
		o.Key = func(k K) string {
			if s, ok := any(k).(string); ok {
				return s
			}
			return fmt.Sprint(k)
		}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// Name returns the cache name.
func (c *Cache[K, V]) Name() string { return c.name }

// Close ends the invalidation subscription. The cache still serves reads.
func (c *Cache[K, V]) Close() { c.stop() }

// Get returns the value for key. A key the source does not have fails
// with NOT_FOUND; other source failures are returned as they are unless an
// old value can be served (stale_if_error).
func (c *Cache[K, V]) Get(ctx context.Context, key K) (V, error) {
	k := c.o.Key(key)
	if e, ok := c.l1Get(k); ok {
		switch now := time.Now(); e.state(now, c.cfg.StaleIfError) {
		case fresh:
			if c.cfg.EarlyRefresh == "xfetch" && e.refreshEarly(now) && c.refresh(ctx, key) {
				c.observe(EventEarlyRefresh)
			}
			c.observe(EventHit)
			return c.result(e)
		case stale:
			c.refresh(ctx, key)
			c.observe(EventStale)
			return c.result(e)
		}
	}
	e, err := c.fills.Get(ctx, key)
	if err != nil {
		var zero V
		return zero, err
	}
	return c.result(e)
}

// GetMany returns the values for keys, loading misses concurrently (and in
// batches with a BulkSource). Keys that do not exist are left out; any
// other failure is returned.
func (c *Cache[K, V]) GetMany(ctx context.Context, keys []K) (map[K]V, error) {
	out := make(map[K]V, len(keys))
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Go(func() {
			v, err := c.Get(ctx, k)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				out[k] = v
			case weft.CodeOf(err) != weft.CodeNotFound && firstErr == nil:
				firstErr = err
			}
		})
	}
	wg.Wait()
	return out, firstErr
}

// Invalidate removes key from L2 and from L1 here and, through the
// Broadcaster, on every replica. Call it after changing the source. It
// always drops the local copy and tries both steps; a failure of either
// (UNAVAILABLE, WEFT1903) means other replicas may serve the old value
// until it expires (l1.ttl locally, ttl in L2).
func (c *Cache[K, V]) Invalidate(ctx context.Context, key K) error {
	k := c.o.Key(key)
	c.dropL1(k)
	var errs []error
	if c.o.L2 != nil {
		errs = append(errs, c.l2Call(ctx, func(ctx context.Context) error { return c.o.L2.Delete(ctx, c.l2Key(k)) }))
	}
	if c.o.Broadcast != nil {
		errs = append(errs, c.o.Broadcast.Broadcast(ctx, c.channel(), []byte(k)))
	}
	if err := errors.Join(errs...); err != nil {
		return weft.Wrap(err, weft.CodeUnavailable, "CACHE_INVALIDATE_FAILED", "cache "+c.name+": invalidate failed (WEFT1903)")
	}
	return nil
}

// result turns an entry into Get's return values.
func (c *Cache[K, V]) result(e Entry[V]) (V, error) {
	if e.Missing {
		c.observe(EventNegativeHit)
		var zero V
		return zero, notFound(c.name)
	}
	return e.Value, nil
}

// channel is the Broadcaster channel of this cache's invalidations.
func (c *Cache[K, V]) channel() string { return "weft.cache.inval." + c.name }

// l2Key is the shared key: name, version and key.
func (c *Cache[K, V]) l2Key(k string) string {
	return fmt.Sprintf("%s:v%d:%s", c.name, c.cfg.Version, k)
}

func (c *Cache[K, V]) observe(e Event) {
	if c.o.Observer != nil {
		c.o.Observer.Observe(c.name, e)
	}
}
