// Package otter is the in-process (L1) tier of weft/cache, built on otter
// v2: a fast, bounded, concurrent cache with per-entry expiry.
//
//	users, err := cache.New("users", c, cache.Options[UserID, *User]{
//		Source: q.GetUser,
//		L1:     otter.New[*User](c.L1.MaxEntries),
//	})
package otter

import (
	"time"

	"github.com/maypok86/otter/v2"

	"github.com/ritwikmitra/go-weft/cache"
)

// item is a cache entry with the time L1 may keep it.
type item[V any] struct {
	entry cache.Entry[V]
	ttl   time.Duration
}

// L1 is a cache.L1 backed by otter.
type L1[V any] struct{ c *otter.Cache[string, item[V]] }

// New returns an L1 holding at most maxEntries entries; when full it
// evicts the least valuable ones (W-TinyLFU). maxEntries must be positive.
func New[V any](maxEntries int) *L1[V] {
	return &L1[V]{c: otter.Must(&otter.Options[string, item[V]]{
		MaximumSize: maxEntries,
		ExpiryCalculator: otter.ExpiryWritingFunc(func(e otter.Entry[string, item[V]]) time.Duration {
			return e.Value.ttl
		}),
	})}
}

// Get returns the entry for key if it is present and not expired.
func (l *L1[V]) Get(key string) (cache.Entry[V], bool) {
	it, ok := l.c.GetIfPresent(key)
	return it.entry, ok
}

// Set stores e for key until ttl passes (or it is evicted).
func (l *L1[V]) Set(key string, e cache.Entry[V], ttl time.Duration) {
	l.c.Set(key, item[V]{entry: e, ttl: ttl})
}

// Delete removes key.
func (l *L1[V]) Delete(key string) { l.c.Invalidate(key) }

// Unwrap returns the otter cache, for stats and bulk operations.
func (l *L1[V]) Unwrap() *otter.Cache[string, item[V]] { return l.c }
