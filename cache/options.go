package cache

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ritwikmitra/go-weft/load"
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
	// Filter answers NOT_FOUND for keys it does not contain without
	// asking L1, L2 or the source.
	Filter   Filter
	Codec    Codec[V]       // default JSON
	Key      func(K) string // default: the string itself, or fmt.Sprint
	Observer Observer
	Logger   *slog.Logger // default slog.Default()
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
