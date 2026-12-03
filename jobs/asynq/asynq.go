// Package asynq runs asynq tasks (Redis-backed, github.com/hibiken/asynq)
// as part of a weft service, for teams whose durable work lives in Redis
// rather than Postgres (see weft/jobs/river).
//
//	mux := asynq.NewServeMux()
//	mux.HandleFunc("email:welcome", sendWelcome)
//	jobs, err := weftasynq.New(cfg.Jobs, mux, weftasynq.Logger(logger))
//	app := weft.New(cfg.App, weft.Servers(jobs, ...))
//	client, err := weftasynq.NewClient(cfg.Jobs) // to enqueue
//	_, err = client.EnqueueContext(ctx, asynq.NewTask("email:welcome", payload))
//
// A task enqueued this way is not part of a database transaction; publish
// through the outbox (weft/outbox) when a task must exist exactly when a
// change commits.
package asynq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/hibiken/asynq"

	"github.com/ritwikmitra/go-weft/config"
)

// Config is the `jobs` section of service.yaml.
type Config struct {
	RedisURL        string                  `yaml:"redis_url" default:"redis://localhost:6379/0" secret:"true" doc:"Redis holding the queues; prefer WEFT_JOBS_REDIS_URL from a secret."`
	Concurrency     int                     `yaml:"concurrency" default:"0" doc:"Tasks run at once in each replica; 0 means the CPU count."`
	Queues          config.Map[QueueConfig] `yaml:"queues" doc:"Queues this service works, by name; empty means the default queue."`
	StrictPriority  bool                    `yaml:"strict_priority" default:"false" doc:"Empty higher-priority queues before taking from lower ones, instead of sharing by weight."`
	ShutdownTimeout time.Duration           `yaml:"shutdown_timeout" default:"20s" doc:"Time running tasks get to finish on shutdown before they go back to their queue; keep it below app.stop_timeout."`
}

// QueueConfig is one entry of jobs.queues.
type QueueConfig struct {
	Priority int `yaml:"priority" default:"1" doc:"Share of workers this queue gets, relative to the other queues."`
}

// Validate checks values asynq would silently replace.
func (cfg Config) Validate() error {
	if cfg.ShutdownTimeout <= 0 {
		return errors.New("jobs.shutdown_timeout: must be positive")
	}
	for name, q := range cfg.Queues {
		if q.Priority < 1 {
			return fmt.Errorf("jobs.queues.%s.priority: must be at least 1", name)
		}
	}
	return nil
}

// Logger sends asynq's logs to l.
func Logger(l *slog.Logger) func(*asynq.Config) {
	return func(c *asynq.Config) { c.Logger = slogLogger{l} }
}

// Server is an asynq server as a weft.Server: Start works tasks until
// Stop, which lets running tasks finish.
type Server struct {
	srv  *asynq.Server
	h    asynq.Handler
	done chan struct{}
	once sync.Once
}

// New returns a server for cfg that passes tasks to h. setup functions
// change the asynq config further (error handler, retry delays, ...).
// It fails (WEFT2101) when the Redis URL is invalid.
func New(cfg Config, h asynq.Handler, setup ...func(*asynq.Config)) (*Server, error) {
	opt, err := asynq.ParseRedisURI(cfg.RedisURL)
	if err != nil {
		return nil, fmt.Errorf("asynq: redis_url: %w (WEFT2101)", err)
	}
	ac := asynq.Config{Concurrency: cfg.Concurrency, StrictPriority: cfg.StrictPriority, ShutdownTimeout: cfg.ShutdownTimeout}
	if len(cfg.Queues) > 0 {
		ac.Queues = map[string]int{}
		for name, q := range cfg.Queues {
			ac.Queues[name] = q.Priority
		}
	}
	for _, f := range setup {
		f(&ac)
	}
	return &Server{srv: asynq.NewServer(opt, ac), h: h, done: make(chan struct{})}, nil
}

// NewClient returns a client that enqueues tasks on cfg's Redis.
func NewClient(cfg Config) (*asynq.Client, error) {
	opt, err := asynq.ParseRedisURI(cfg.RedisURL)
	if err != nil {
		return nil, fmt.Errorf("asynq: redis_url: %w (WEFT2101)", err)
	}
	return asynq.NewClient(opt), nil
}

// Unwrap returns the asynq server.
func (s *Server) Unwrap() *asynq.Server { return s.srv }

// Start starts working tasks and blocks until Stop. It fails (WEFT2101)
// when Redis cannot be reached.
func (s *Server) Start(context.Context) error {
	if err := s.srv.Start(s.h); err != nil {
		return fmt.Errorf("asynq: start: %w (WEFT2101)", err)
	}
	<-s.done
	return nil
}

// Stop stops taking tasks and waits for running ones, up to
// jobs.shutdown_timeout; asynq then returns unfinished tasks to their
// queue. It fails (WEFT2101) if ctx is done first.
func (s *Server) Stop(ctx context.Context) error {
	stopped := make(chan struct{})
	go func() {
		s.srv.Shutdown()
		close(stopped)
	}()
	defer s.once.Do(func() { close(s.done) })
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("asynq: tasks still running at the stop timeout: %w (WEFT2101)", ctx.Err())
	}
}
