// Package bloom is a cache.Filter on a Bloom filter (bits-and-blooms/bloom),
// so requests for keys that do not exist are answered NOT_FOUND without
// reaching L2 or the source (cache penetration).
//
// Every key the source has must be in the filter, or the cache reports it
// missing. Fill the filter before the service reports ready, and add each
// new key on every replica, through a Broadcaster:
//
//	ids := bloom.New(1_000_000, 0.01)
//	stop, err := ids.Share("users", rdb) // or a NATS broadcaster
//	warmers = append(warmers, func(ctx context.Context) error { return q.EachUserID(ctx, ids.AddLocal) })
//	users, err := cache.New("users", c, cache.Options[string, *User]{Source: q.GetUser, Filter: ids})
//	err = ids.Add(ctx, newUser.ID) // after inserting the user
//
// A replica that misses a broadcast rejects that key until it restarts,
// so use a filter for key sets that are known at startup or grow slowly.
package bloom

import (
	"context"
	"sync"

	"github.com/bits-and-blooms/bloom/v3"

	"github.com/ritwikmitra/go-weft/cache"
)

// Filter is a cache.Filter safe for concurrent use.
type Filter struct {
	mu      sync.RWMutex
	f       *bloom.BloomFilter
	share   cache.Broadcaster // nil until Share
	channel string
}

// New returns an empty filter sized for expected keys with the given
// false-positive rate (0.01 lets 1% of unknown keys through to L2 and the
// source). Adding many more keys than expected raises the rate.
func New(expected uint, falsePositiveRate float64) *Filter {
	return &Filter{f: bloom.NewWithEstimates(expected, falsePositiveRate)}
}

// MayContain reports whether key may exist: false means it certainly was
// never added.
func (f *Filter) MayContain(key string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.f.TestString(key)
}

// AddLocal adds key to this replica's filter only, for filling it at
// startup.
func (f *Filter) AddLocal(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.f.AddString(key)
}

// Add adds key on this replica and, after Share, on every other one. The
// local copy is updated even when the broadcast fails.
func (f *Filter) Add(ctx context.Context, key string) error {
	f.AddLocal(key)
	f.mu.RLock()
	b, channel := f.share, f.channel
	f.mu.RUnlock()
	if b == nil {
		return nil
	}
	return b.Broadcast(ctx, channel, []byte(key))
}

// Share makes Add reach every replica of the filter called name through b.
// stop ends the subscription.
func (f *Filter) Share(name string, b cache.Broadcaster) (stop func(), err error) {
	channel := "weft.bloom.add." + name
	stop, err = b.Subscribe(channel, func(key []byte) { f.AddLocal(string(key)) })
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.share, f.channel = b, channel
	return stop, nil
}

// Unwrap returns the underlying filter, for example to persist it with
// WriteTo. It is not safe to use while the Filter is in use.
func (f *Filter) Unwrap() *bloom.BloomFilter { return f.f }
