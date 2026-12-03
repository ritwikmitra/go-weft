// Package weft is the core of the weft microservice framework.
//
// The core depends only on the Go standard library (plus a YAML parser for
// configuration). Transports, brokers, caches and other integrations live in
// their own modules, so a feature you do not import adds nothing to your binary.
package weft

import (
	"context"
	"log/slog"
	"os"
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
	// WarmupTimeout bounds the warm-up between starting the servers and
	// reporting ready: listening, then the warmers (see Warmup).
	WarmupTimeout time.Duration `yaml:"warmup_timeout" default:"30s" doc:"Maximum time from start to ready: servers listening and warmers done; 0 means no limit. Exceeding it stops the App (WEFT1103)."`
	// MemoryLimitRatio sets the Go memory limit (GOMEMLIMIT) to this share
	// of the container's memory limit, so the GC works harder before the
	// kernel kills the process. GOMEMLIMIT, when set, wins.
	MemoryLimitRatio float64   `yaml:"memory_limit_ratio" default:"0.9" doc:"Share of the container memory limit used as the Go memory limit; 0 leaves it unset. GOMEMLIMIT overrides it."`
	Log              LogConfig `yaml:"log"`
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
	warmers []Warmer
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
