package cache_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/config"
)

// benchKeys is how many distinct keys the benchmarks read, all loaded first.
const benchKeys = 1024

// benchCache returns a cache with every bench key loaded, and the keys.
func benchCache(b *testing.B, o cache.Options[string, string]) (*cache.Cache[string, string], []string) {
	b.Helper()
	o.Source = func(_ context.Context, k string) (string, error) { return "value-" + k, nil }
	c, err := cache.New("bench", config.Defaults[cache.Config](), o)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(c.Close)
	keys := make([]string, benchKeys)
	for i := range keys {
		keys[i] = "user-" + strconv.Itoa(i)
	}
	if err := c.Warm(context.Background(), keys); err != nil {
		b.Fatal(err)
	}
	return c, keys
}

// BenchmarkGetL1Hit is the hot path: a fresh in-process value, with the
// default XFetch early refresh deciding not to refresh.
func BenchmarkGetL1Hit(b *testing.B) {
	c, keys := benchCache(b, cache.Options[string, string]{L1: &mapL1{}})
	ctx := context.Background()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			if _, err := c.Get(ctx, keys[i%benchKeys]); err != nil {
				b.Error(err)
				return
			}
			i++
		}
	})
}

// BenchmarkGetL2Hit reads through the coalescing loader from the shared
// tier and decodes the entry, as a replica does after an L1 miss.
func BenchmarkGetL2Hit(b *testing.B) {
	c, keys := benchCache(b, cache.Options[string, string]{L2: cache.NewMemory()})
	ctx := context.Background()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			if _, err := c.Get(ctx, keys[i%benchKeys]); err != nil {
				b.Error(err)
				return
			}
			i++
		}
	})
}
