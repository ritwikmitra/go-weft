package cache

import (
	"context"
	"encoding/json"
	"time"
)

// L1 is the in-process tier, keyed by the cache key string.
// weft/cache/otter provides one. It must be safe for concurrent use.
type L1[V any] interface {
	// Get returns the entry for key, if present.
	Get(key string) (Entry[V], bool)
	// Set stores e for key, to be evicted after ttl at the latest.
	Set(key string, e Entry[V], ttl time.Duration)
	// Delete removes key.
	Delete(key string)
}

// L2 is the shared tier (weft/cache/redis, weft/cache/natskv). Keys
// include the cache name and version. A miss is (nil, false, nil).
type L2 interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Set stores value for key until ttl passes.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

// Leaser is implemented by L2 tiers that can grant a short lease, so one
// replica loads a missing key while the others wait for it. A lease is a
// hint for performance: correctness never depends on it.
type Leaser interface {
	// TryLease takes the lease on key for ttl unless someone else holds
	// it. ok reports whether it was taken; token releases it.
	TryLease(ctx context.Context, key string, ttl time.Duration) (token string, ok bool, err error)
	// ReleaseLease drops the lease if token still holds it.
	ReleaseLease(ctx context.Context, key, token string) error
}

// Broadcaster sends invalidations to every replica. weft/pubsub/nats and
// weft/cache/redis provide one.
type Broadcaster interface {
	// Broadcast sends msg to every subscriber of channel, including this
	// process.
	Broadcast(ctx context.Context, channel string, msg []byte) error
	// Subscribe calls fn for each message on channel until stop is called.
	Subscribe(channel string, fn func(msg []byte)) (stop func(), err error)
}

// Filter rejects keys that certainly do not exist before they reach L2
// or the source (cache penetration). weft/cache/bloom provides one. It
// may report a key that does not exist (a false positive), never the
// reverse, so every key the source has must have been added to it.
type Filter interface {
	MayContain(key string) bool
}

// Codec turns values into bytes for the L2 tier.
type Codec[V any] interface {
	Marshal(V) ([]byte, error)
	Unmarshal([]byte) (V, error)
}

// JSON is the default Codec.
type JSON[V any] struct{}

// Marshal encodes v as JSON.
func (JSON[V]) Marshal(v V) ([]byte, error) { return json.Marshal(v) }

// Unmarshal decodes JSON into a new V.
func (JSON[V]) Unmarshal(b []byte) (V, error) {
	var v V
	err := json.Unmarshal(b, &v)
	return v, err
}

// Event is something a cache counts.
type Event string

// The events a cache reports to its Observer.
const (
	EventHit          Event = "hit"            // served from L1
	EventL2Hit        Event = "l2_hit"         // served from L2
	EventMiss         Event = "miss"           // loaded from the source
	EventNegativeHit  Event = "negative_hit"   // a cached not-found
	EventStale        Event = "stale"          // served past soft_ttl, refresh started
	EventEarlyRefresh Event = "early_refresh"  // XFetch refresh started
	EventLeaseWait    Event = "lease_wait"     // waited for another replica's load
	EventStaleOnError Event = "stale_on_error" // source failed, old value served
	EventL2Error      Event = "l2_error"       // L2 failed or its breaker is open
	EventFiltered     Event = "filtered"       // rejected by the Filter as not existing
)

// Observer receives a cache's events and source load times; weft/otel
// turns them into metrics. It must be safe for concurrent use.
type Observer interface {
	Observe(cache string, e Event)
	ObserveLoad(cache string, d time.Duration, err error)
}
