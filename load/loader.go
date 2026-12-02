package load

import (
	"context"
	"sync"
	"time"
)

// Loader coalesces concurrent loads of the same key. It does not cache:
// once a load finishes, the next Get calls the source again (unless
// ErrorTTL memoises a failure).
type Loader[K comparable, V any] struct {
	fn    func(context.Context, K) (V, error)
	o     options
	mu    sync.Mutex
	calls map[K]*call[V]
}

// New returns a Loader for fn.
func New[K comparable, V any](fn func(context.Context, K) (V, error), opts ...Option) *Loader[K, V] {
	return &Loader[K, V]{fn: fn, o: newOptions(opts), calls: map[K]*call[V]{}}
}

// Get loads key, sharing the call with concurrent Gets of the same key.
func (l *Loader[K, V]) Get(ctx context.Context, key K) (V, error) {
	l.mu.Lock()
	if c, ok := l.calls[key]; ok && c.live(time.Now()) {
		l.mu.Unlock()
		return c.wait(ctx)
	}
	c := newCall[V]()
	l.calls[key] = c
	l.mu.Unlock()

	go func() {
		c.val, c.err = run(ctx, l.o, func(ctx context.Context) (V, error) { return l.fn(ctx, key) })
		l.mu.Lock()
		if !c.memoise(l.o.errorTTL) {
			delete(l.calls, key)
		}
		l.mu.Unlock()
		close(c.done)
	}()
	return c.wait(ctx)
}
