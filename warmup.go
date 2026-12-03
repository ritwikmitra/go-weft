package weft

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Warmer prepares the service for its first requests: it opens pooled
// connections, dials dependencies or fills caches. It returns nil when done.
type Warmer func(ctx context.Context) error

// Listening is implemented by servers that bind their address inside
// Start. The App reports ready only after the channel is closed, so no
// request is routed to a port that is not open yet.
type Listening interface {
	Listening() <-chan struct{}
}

// Warmup adds warmers. They run concurrently after the servers start and
// before the App reports ready, within Config.WarmupTimeout.
func Warmup(w ...Warmer) Option { return func(a *App) { a.warmers = append(a.warmers, w...) } }

// warmUp waits until every server that implements Listening is listening,
// then runs the warmers concurrently, all within WarmupTimeout (0 means no
// limit). It returns WEFT1103 when a server does not listen in time or a
// warmer fails; the App then never reports ready and stops.
func (a *App) warmUp(ctx context.Context) error {
	start := time.Now()
	ctx, cancel := withOptionalTimeout(ctx, a.cfg.WarmupTimeout)
	defer cancel()
	for _, srv := range a.servers {
		l, ok := srv.(Listening)
		if !ok {
			continue
		}
		select {
		case <-l.Listening():
		case <-ctx.Done():
			return fmt.Errorf("weft: warm-up: %T is not listening: %w (WEFT1103)", srv, ctx.Err())
		}
	}
	errs := make([]error, len(a.warmers))
	var wg sync.WaitGroup
	for i, w := range a.warmers {
		wg.Go(func() { errs[i] = w(ctx) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("weft: warm-up: %w (WEFT1103)", err)
	}
	a.logger.LogAttrs(ctx, slog.LevelInfo, "app warm",
		slog.Int("warmers", len(a.warmers)), slog.Duration("took", time.Since(start)))
	return nil
}

// withOptionalTimeout is context.WithTimeout, except that d <= 0 means no
// timeout.
func withOptionalTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}
