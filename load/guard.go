package load

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/time/rate"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/deadline"
	"github.com/ritwikmitra/go-weft/internal/ratelimit"
	"github.com/ritwikmitra/go-weft/resilience/breaker"
)

// Guard bounds calls to one dependency. Share one per dependency.
type Guard struct {
	name    string
	cfg     GuardConfig
	sem     chan struct{}
	limiter *rate.Limiter
	breaker *breaker.Breaker
}

// NewGuard returns a guard for the dependency name.
func NewGuard(name string, cfg GuardConfig, b breaker.Config) *Guard {
	g := &Guard{name: name, cfg: cfg, limiter: ratelimit.New(cfg.RateLimit, cfg.Burst)}
	if cfg.MaxConcurrency > 0 {
		g.sem = make(chan struct{}, cfg.MaxConcurrency)
	}
	if cfg.Breaker {
		g.breaker = breaker.New(name, b)
	}
	return g
}

// Name returns the dependency name.
func (g *Guard) Name() string { return g.name }

// Breaker returns the guard's breaker (nil when disabled).
func (g *Guard) Breaker() *breaker.Breaker { return g.breaker }

// Do runs fn within the guard's limits.
func (g *Guard) Do(ctx context.Context, fn func(context.Context) error) error {
	_, err := Call(ctx, g, func(ctx context.Context) (struct{}, error) { return struct{}{}, fn(ctx) })
	return err
}

// Call runs fn within g's limits and returns its value. The order is:
// breaker, rate limit, bulkhead, timeout.
func Call[V any](ctx context.Context, g *Guard, fn func(context.Context) (V, error)) (V, error) {
	var zero V
	if err := g.breaker.Allow(); err != nil {
		return zero, err
	}
	if g.limiter != nil && !g.limiter.Allow() {
		return zero, weft.NewError(weft.CodeResourceExhausted, "DEPENDENCY_RATE_LIMITED",
			g.name+": rate limit reached (WEFT1603)").WithMetadata("dependency", g.name)
	}
	if g.sem != nil {
		if err := g.acquire(ctx); err != nil {
			return zero, err
		}
		defer func() { <-g.sem }()
	}
	ctx, cancel := deadline.Cap(ctx, g.cfg.Timeout)
	defer cancel()
	v, err := fn(ctx)
	g.breaker.Record(err)
	return v, err
}

// acquire claims a bulkhead slot, waiting up to MaxWait for one to free
// up. It fails with RESOURCE_EXHAUSTED (DEPENDENCY_BUSY) when none frees in
// time, or at once when MaxWait is not positive, and with ctx's error if
// ctx ends first. On success the caller must release the slot.
func (g *Guard) acquire(ctx context.Context) error {
	select {
	case g.sem <- struct{}{}:
		return nil
	default:
	}
	full := func() error {
		return weft.NewError(weft.CodeResourceExhausted, "DEPENDENCY_BUSY",
			fmt.Sprintf("%s: all %d slots busy (WEFT1604)", g.name, cap(g.sem))).WithMetadata("dependency", g.name)
	}
	if g.cfg.MaxWait <= 0 {
		return full()
	}
	t := time.NewTimer(g.cfg.MaxWait)
	defer t.Stop()
	select {
	case g.sem <- struct{}{}:
		return nil
	case <-t.C:
		return full()
	case <-ctx.Done():
		return weft.FromError(ctx.Err())
	}
}
