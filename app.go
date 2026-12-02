// Package weft is the core of the weft microservice framework.
//
// The core depends only on the Go standard library (plus a YAML parser for
// configuration). Transports, brokers, caches and other integrations live in
// their own modules, so a feature you do not import adds nothing to your binary.
package weft

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/ritwikmitra/go-weft/health"
)

// Server is anything the App starts and stops: an HTTP or gRPC server, the
// admin server, a message consumer, a job runner.
//
// Start must block until the server stops or fails. Stop must make Start
// return and should finish in-flight work before ctx is done.
type Server interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Config holds the application-level settings. Every field has a default, so
// a zero-value file is valid. It is meant to be embedded in a service's
// config struct under the `app` key.
type Config struct {
	Name    string `yaml:"name" doc:"Service name, used in logs, metrics and traces."`
	Version string `yaml:"version" default:"dev" doc:"Service version, usually set by the build."`
	// StopTimeout bounds the whole graceful shutdown.
	StopTimeout time.Duration `yaml:"stop_timeout" default:"30s" doc:"Maximum time allowed for graceful shutdown."`
	// DrainDelay is how long the App keeps serving after it reports not-ready,
	// so load balancers and the mesh stop sending new traffic first. Set it to
	// a few seconds in Kubernetes; keep 0 for local development.
	DrainDelay time.Duration `yaml:"drain_delay" default:"0s" doc:"Time between reporting not-ready and stopping servers."`
	Log        LogConfig     `yaml:"log"`
}

// LogConfig configures the default slog logger.
type LogConfig struct {
	Level  string `yaml:"level" default:"info" enum:"debug,info,warn,error" doc:"Minimum log level."`
	Format string `yaml:"format" default:"json" enum:"json,text" doc:"Log output format."`
}

// App owns the lifecycle of a service: it starts every server, waits for a
// signal or a failure, then shuts everything down in reverse order.
type App struct {
	cfg     Config
	servers []Server
	logger  *slog.Logger
	health  *health.Checker
	signals []os.Signal

	mu     sync.Mutex
	cancel context.CancelFunc
}

// Option configures an App.
type Option func(*App)

// Servers adds servers to the App. They start concurrently and stop in
// reverse order of registration.
func Servers(s ...Server) Option { return func(a *App) { a.servers = append(a.servers, s...) } }

// Logger sets the logger. By default the App builds one from Config.Log
// and adds a "service" attribute.
func Logger(l *slog.Logger) Option { return func(a *App) { a.logger = l } }

// Health sets the health checker whose readiness the App controls. Share the
// same checker with the admin server so /readyz reflects the App's state.
func Health(h *health.Checker) Option { return func(a *App) { a.health = h } }

// Signals overrides the signals that trigger shutdown (default SIGINT, SIGTERM).
func Signals(sig ...os.Signal) Option { return func(a *App) { a.signals = sig } }

// New creates an App from its config and options.
func New(cfg Config, opts ...Option) *App {
	a := &App{cfg: cfg, signals: []os.Signal{syscall.SIGINT, syscall.SIGTERM}}
	for _, o := range opts {
		o(a)
	}
	if a.logger == nil {
		a.logger = NewLogger(cfg.Log, os.Stdout)
		if cfg.Name != "" {
			a.logger = a.logger.With(slog.String("service", cfg.Name))
		}
	}
	if a.health == nil {
		a.health = health.New()
	}
	return a
}

// Logger returns the App's logger.
func (a *App) Logger() *slog.Logger { return a.logger }

// Health returns the App's health checker.
func (a *App) Health() *health.Checker { return a.health }

// Run starts all servers and blocks until a shutdown signal arrives, ctx is
// cancelled, Shutdown is called, or a server fails. It returns the first
// server error, if any.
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

	errc := make(chan error, len(a.servers))
	var wg sync.WaitGroup
	for _, srv := range a.servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := srv.Start(ctx); err != nil {
				errc <- err
				cancel()
			}
		}()
	}
	a.health.SetReady(true)
	a.logger.LogAttrs(ctx, slog.LevelInfo, "app started",
		slog.String("version", a.cfg.Version), slog.Int("servers", len(a.servers)))

	<-ctx.Done()
	a.health.SetReady(false)

	var startErr error
	select {
	case startErr = <-errc:
		a.logger.LogAttrs(context.Background(), slog.LevelError, "server failed", slog.String("error", startErr.Error()))
	default:
		a.logger.LogAttrs(context.Background(), slog.LevelInfo, "shutting down")
		if a.cfg.DrainDelay > 0 {
			time.Sleep(a.cfg.DrainDelay)
		}
	}

	stopCtx := context.Background()
	if a.cfg.StopTimeout > 0 {
		var stopCancel context.CancelFunc
		stopCtx, stopCancel = context.WithTimeout(stopCtx, a.cfg.StopTimeout)
		defer stopCancel()
	}
	var stopErrs []error
	for i := len(a.servers) - 1; i >= 0; i-- {
		if err := a.servers[i].Stop(stopCtx); err != nil {
			stopErrs = append(stopErrs, err)
		}
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-stopCtx.Done():
		stopErrs = append(stopErrs, fmt.Errorf("weft: shutdown timed out after %s (WEFT1102)", a.cfg.StopTimeout))
	}

	if startErr != nil {
		return startErr
	}
	if err := errors.Join(stopErrs...); err != nil {
		return err
	}
	a.logger.LogAttrs(context.Background(), slog.LevelInfo, "app stopped")
	return nil
}

// Shutdown asks a running App to stop, as if it had received SIGTERM.
func (a *App) Shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}
