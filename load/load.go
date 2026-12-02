// Package load protects expensive calls (a database, an external API,
// another service) whether or not a cache sits in front of them.
//
//   - Loader coalesces concurrent loads of the same key into one call.
//
//   - Batcher also collects keys over a short window into one bulk call.
//
//   - Guard bounds calls to one dependency: timeout, concurrency limit
//     (bulkhead), rate limit and breaker, configured per dependency.
//
//     guards := load.NewGuards(cfg.Dependencies, cfg.Resilience.Breaker)
//     getRate := load.New(fx.GetRate, load.WithGuard(guards.Get("fx-api")))
//     rate, err := getRate.Get(ctx, "EUR")
//
// The source call runs detached from the caller's cancellation (with its own
// timeout), so one caller giving up does not fail every other caller waiting
// on the same key; each caller still returns as soon as its own context is
// done.
package load

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/deadline"
)

// Option configures a Loader or Batcher.
type Option func(*options)

type options struct {
	guard    *Guard
	timeout  time.Duration
	errorTTL time.Duration
	window   time.Duration
	maxBatch int
}

func newOptions(opts []Option) options {
	o := options{timeout: 10 * time.Second, window: time.Millisecond, maxBatch: 100}
	for _, f := range opts {
		f(&o)
	}
	return o
}

// WithGuard runs every source call through g.
func WithGuard(g *Guard) Option { return func(o *options) { o.guard = g } }

// Timeout bounds one source call (default 10s; a guard's timeout, if
// shorter, also applies).
func Timeout(d time.Duration) Option { return func(o *options) { o.timeout = d } }

// ErrorTTL remembers a failed load for d, so callers arriving in that time
// get the same error instead of hitting a source that is already failing.
// Off by default; 500ms is a sensible value.
func ErrorTTL(d time.Duration) Option { return func(o *options) { o.errorTTL = d } }

// Window sets how long a Batcher collects keys before calling the bulk
// loader (default 1ms).
func Window(d time.Duration) Option { return func(o *options) { o.window = d } }

// MaxBatch sets the most keys per bulk call (default 100). A full batch is
// sent at once without waiting for the window.
func MaxBatch(n int) Option { return func(o *options) { o.maxBatch = n } }

// call is one in-flight (or memoised) load of a key.
type call[V any] struct {
	done    chan struct{}
	val     V
	err     error
	expires time.Time // set while a failure is memoised
}

func newCall[V any]() *call[V] { return &call[V]{done: make(chan struct{})} }

// wait returns the call's result, or ctx's error if ctx ends first.
func (c *call[V]) wait(ctx context.Context) (V, error) {
	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		var zero V
		return zero, weft.FromError(ctx.Err())
	}
}

// live reports whether later callers may share this call: it is still in
// flight, or its memoised failure has not expired.
func (c *call[V]) live(now time.Time) bool {
	return c.expires.IsZero() || now.Before(c.expires)
}

// memoise keeps the call's failure for ttl and reports whether it did. It
// does nothing, and returns false, for a success or when ttl is not
// positive; the caller then drops the call so the next load runs afresh.
// Callers hold the owner's lock.
func (c *call[V]) memoise(ttl time.Duration) bool {
	if c.err == nil || ttl <= 0 {
		return false
	}
	c.expires = time.Now().Add(ttl)
	return true
}

// run calls fn detached from ctx's cancellation, with the loader's timeout,
// through the guard, recovering panics.
func run[V any](ctx context.Context, o options, fn func(context.Context) (V, error)) (v V, err error) {
	ctx, cancel := deadline.Cap(context.WithoutCancel(ctx), o.timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = weft.Wrap(fmt.Errorf("panic: %v\n%s", r, debug.Stack()), weft.CodeInternal, "LOAD_PANIC", "internal error (WEFT1601)")
		}
	}()
	if o.guard == nil {
		return fn(ctx)
	}
	return Call(ctx, o.guard, fn)
}
