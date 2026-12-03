package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ritwikmitra/go-weft"
)

// warmConcurrency bounds the keys Warm loads at once, so warming a large
// key set does not open more source calls than a busy minute would. Keys
// loaded together still share one bulk call with a BulkSource.
const warmConcurrency = 64

// Warm loads keys into the in-process tier, from L2 when another replica
// already has them and otherwise from the source, exactly as Get would.
// Keys the source does not have are cached as tombstones and are not an
// error. It returns the failures of the other keys, joined, after trying
// every key; it stops early only when ctx ends.
func (c *Cache[K, V]) Warm(ctx context.Context, keys []K) error {
	sem := make(chan struct{}, warmConcurrency)
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for _, k := range keys {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return errors.Join(append(errs, ctx.Err())...)
		}
		wg.Go(func() {
			defer func() { <-sem }()
			if _, err := c.Get(ctx, k); err != nil && weft.CodeOf(err) != weft.CodeNotFound {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Warmer returns a weft.Warmer that loads the keys listed by keys (for
// example the most read ones, from a query or a file) before the App
// reports ready:
//
//	app := weft.New(cfg.App, weft.Warmup(users.Warmer(q.TopUserIDs)))
//
// A failure of keys or of any key's load fails the warm-up (WEFT1904), so
// a replica that cannot reach its source does not take traffic.
func (c *Cache[K, V]) Warmer(keys func(context.Context) ([]K, error)) weft.Warmer {
	return func(ctx context.Context) error {
		ks, err := keys(ctx)
		if err != nil {
			return fmt.Errorf("cache %s: list keys to warm: %w (WEFT1904)", c.name, err)
		}
		if err := c.Warm(ctx, ks); err != nil {
			return fmt.Errorf("cache %s: warm %d keys: %w (WEFT1904)", c.name, len(ks), err)
		}
		return nil
	}
}
