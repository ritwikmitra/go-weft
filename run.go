package weft

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/signal"
	"slices"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft/internal/deadline"
)

// Run starts all servers, warms up (see Warmup) and reports ready, then
// blocks until a shutdown signal arrives, ctx is cancelled, Shutdown is
// called, or a server fails. It then marks the App not ready, waits
// DrainDelay (unless a server or the warm-up failed), and stops the
// servers in reverse order within StopTimeout. It returns the first server
// or warm-up error (WEFT1103), else the stop errors (WEFT1102 if stopping
// timed out).
func (a *App) Run(ctx context.Context) error {
	if len(a.servers) == 0 {
		return errors.New("weft: no servers registered (WEFT1101)")
	}
	ctx, stopSignals := signal.NotifyContext(ctx, a.signals...)
	defer stopSignals()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()

	a.setMemoryLimit()
	errc, running := a.startServers(ctx, cancel)
	startErr := a.serve(ctx, errc)
	stopErr := a.stopServers(running)
	if startErr != nil {
		return startErr
	}
	if stopErr != nil {
		return stopErr
	}
	a.logger.LogAttrs(context.Background(), slog.LevelInfo, "app stopped")
	return nil
}

// startServers starts every server in its own goroutine. A server that
// fails sends its error on the returned channel and calls cancel. The
// WaitGroup is done when every Start has returned.
func (a *App) startServers(ctx context.Context, cancel context.CancelFunc) (<-chan error, *sync.WaitGroup) {
	errc := make(chan error, len(a.servers))
	var wg sync.WaitGroup
	for _, srv := range a.servers {
		wg.Go(func() {
			if err := srv.Start(ctx); err != nil {
				errc <- err
				cancel()
			}
		})
	}
	return errc, &wg
}

// serve warms up and reports ready until ctx is done, then reports not
// ready and drains. It returns the error of a server that failed, else
// the warm-up error.
func (a *App) serve(ctx context.Context, errc <-chan error) error {
	if err := a.warmUp(ctx); err != nil {
		if serverErr := a.failure(errc); serverErr != nil {
			return serverErr // the warm-up stopped because a server failed
		}
		a.logger.LogAttrs(context.Background(), slog.LevelError, "warm-up failed", slog.String("error", err.Error()))
		return err
	}
	a.health.SetReady(true)
	a.logger.LogAttrs(ctx, slog.LevelInfo, "app started",
		slog.String("version", a.cfg.Version), slog.Int("servers", len(a.servers)))
	<-ctx.Done()
	a.health.SetReady(false)
	return a.drain(errc)
}

// failure returns the error of a server that failed, if one did.
func (a *App) failure(errc <-chan error) error {
	select {
	case err := <-errc:
		a.logger.LogAttrs(context.Background(), slog.LevelError, "server failed", slog.String("error", err.Error()))
		return err
	default:
		return nil
	}
}

// drain returns the error of a server that failed, if one did. Otherwise
// it waits DrainDelay so load balancers stop sending traffic before the
// servers stop.
func (a *App) drain(errc <-chan error) error {
	if err := a.failure(errc); err != nil {
		return err
	}
	a.logger.LogAttrs(context.Background(), slog.LevelInfo, "shutting down")
	if a.cfg.DrainDelay > 0 {
		time.Sleep(a.cfg.DrainDelay)
	}
	return nil
}

// stopServers stops the servers in reverse registration order and waits
// for running (their Start calls) to return, all within StopTimeout. It
// returns the joined Stop errors, plus WEFT1102 if the timeout passed.
func (a *App) stopServers(running *sync.WaitGroup) error {
	stopCtx, cancel := deadline.Cap(context.Background(), a.cfg.StopTimeout)
	defer cancel()
	var errs []error
	for _, srv := range slices.Backward(a.servers) {
		if err := srv.Stop(stopCtx); err != nil {
			errs = append(errs, err)
		}
	}
	done := make(chan struct{})
	go func() { running.Wait(); close(done) }()
	select {
	case <-done:
	case <-stopCtx.Done():
		errs = append(errs, fmt.Errorf("weft: shutdown timed out after %s (WEFT1102)", a.cfg.StopTimeout))
	}
	return errors.Join(errs...)
}

// Shutdown asks a running App to stop, as if it had received SIGTERM.
func (a *App) Shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}
