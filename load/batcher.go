package load

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft"
)

// Batcher coalesces loads like Loader and also groups keys requested within
// a short window into one bulk call (dataloader-style), which removes N+1
// queries.
type Batcher[K comparable, V any] struct {
	bulk    func(context.Context, []K) (map[K]V, error)
	o       options
	mu      sync.Mutex
	calls   map[K]*call[V] // pending or in flight
	pending []K
	ctx     context.Context // context of the first key in the pending batch
	timer   *time.Timer
}

// NewBatcher returns a Batcher for bulk. bulk returns the values it found;
// keys missing from the map fail with NOT_FOUND.
func NewBatcher[K comparable, V any](bulk func(context.Context, []K) (map[K]V, error), opts ...Option) *Batcher[K, V] {
	return &Batcher[K, V]{bulk: bulk, o: newOptions(opts), calls: map[K]*call[V]{}}
}

// Get loads one key as part of the next batch.
func (b *Batcher[K, V]) Get(ctx context.Context, key K) (V, error) {
	b.mu.Lock()
	c := b.enqueue(ctx, key)
	b.mu.Unlock()
	return c.wait(ctx)
}

// GetMany loads keys, batching them with any other pending keys. It returns
// the values found; the error is the first failure other than NOT_FOUND.
func (b *Batcher[K, V]) GetMany(ctx context.Context, keys []K) (map[K]V, error) {
	b.mu.Lock()
	calls := make([]*call[V], len(keys))
	for i, k := range keys {
		calls[i] = b.enqueue(ctx, k)
	}
	b.mu.Unlock()
	out := make(map[K]V, len(keys))
	for i, c := range calls {
		v, err := c.wait(ctx)
		switch {
		case err == nil:
			out[keys[i]] = v
		case weft.CodeOf(err) != weft.CodeNotFound:
			return out, err
		}
	}
	return out, nil
}

// enqueue returns the call for key, adding it to the pending batch if it is
// not already pending or in flight. Callers hold b.mu.
func (b *Batcher[K, V]) enqueue(ctx context.Context, key K) *call[V] {
	if c, ok := b.calls[key]; ok && c.live(time.Now()) {
		return c
	}
	c := newCall[V]()
	b.calls[key] = c
	if len(b.pending) == 0 {
		b.ctx = ctx
		b.timer = time.AfterFunc(b.o.window, b.flushTimer)
	}
	b.pending = append(b.pending, key)
	if len(b.pending) >= b.o.maxBatch {
		b.timer.Stop()
		b.flushLocked()
	}
	return c
}

func (b *Batcher[K, V]) flushTimer() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushLocked()
}

// flushLocked sends the pending batch. Callers hold b.mu.
func (b *Batcher[K, V]) flushLocked() {
	if len(b.pending) == 0 {
		return
	}
	keys, ctx := b.pending, b.ctx
	b.pending, b.ctx = nil, nil
	calls := make([]*call[V], len(keys))
	for i, k := range keys {
		calls[i] = b.calls[k]
	}
	go func() {
		vals, err := run(ctx, b.o, func(ctx context.Context) (map[K]V, error) { return b.bulk(ctx, keys) })
		b.settle(keys, calls, batchResult[K, V]{vals, err})
	}()
}

// batchResult is what one bulk call returned.
type batchResult[K comparable, V any] struct {
	vals map[K]V
	err  error
}

// settle completes calls[i] (the call for keys[i]) from r: the bulk error
// if there was one, else the key's value, else NOT_FOUND. Failures other
// than NOT_FOUND stay memoised for ErrorTTL; everything else is dropped so
// the next Get loads afresh. It then wakes every waiter.
func (b *Batcher[K, V]) settle(keys []K, calls []*call[V], r batchResult[K, V]) {
	b.mu.Lock()
	for i, k := range keys {
		c := calls[i]
		switch v, ok := r.vals[k]; {
		case r.err != nil:
			c.err = r.err
		case ok:
			c.val = v
		default:
			c.err = weft.NewError(weft.CodeNotFound, "NOT_FOUND", fmt.Sprintf("%v not found (WEFT1602)", k))
		}
		if weft.CodeOf(c.err) == weft.CodeNotFound || !c.memoise(b.o.errorTTL) {
			delete(b.calls, k)
		}
	}
	b.mu.Unlock()
	for _, c := range calls {
		close(c.done)
	}
}
