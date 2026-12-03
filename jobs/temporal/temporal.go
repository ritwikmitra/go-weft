// Package temporal runs a Temporal worker (go.temporal.io/sdk) as part of
// a weft service, for durable workflows and sagas.
//
//	c, err := weftemporal.Dial(ctx, cfg.Temporal, weftemporal.Logger(logger))
//	w := weftemporal.NewWorker(c, cfg.Temporal, func(r worker.Registry) {
//		r.RegisterWorkflow(OrderSaga)
//		r.RegisterActivity(&Activities{DB: db})
//	})
//	app := weft.New(cfg.App, weft.Servers(w, ...))
//	run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{TaskQueue: cfg.Temporal.TaskQueue}, OrderSaga, order)
//
// The Temporal frontend is shared by every replica, so it is not a
// readiness check: failing it would take all of them out at once.
package temporal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
)

// Config is the `temporal` section of service.yaml.
type Config struct {
	HostPort      string        `yaml:"host_port" default:"localhost:7233" doc:"Temporal frontend address."`
	Namespace     string        `yaml:"namespace" default:"default" doc:"Temporal namespace."`
	TaskQueue     string        `yaml:"task_queue" default:"" doc:"Task queue this service's worker polls; required."`
	MaxActivities int           `yaml:"max_activities" default:"0" doc:"Activities run at once per replica; 0 means the SDK default (1000)."`
	MaxWorkflows  int           `yaml:"max_workflows" default:"0" doc:"Workflow tasks run at once per replica; 0 means the SDK default (1000)."`
	StopTimeout   time.Duration `yaml:"stop_timeout" default:"20s" doc:"Time running activities get to finish on shutdown; keep it below app.stop_timeout."`
}

// Validate checks that a task queue is set.
func (cfg Config) Validate() error {
	if cfg.TaskQueue == "" {
		return errors.New("temporal.task_queue: required")
	}
	return nil
}

// Logger sends the SDK's logs to l.
func Logger(l *slog.Logger) func(*client.Options) {
	return func(o *client.Options) { o.Logger = log.NewStructuredLogger(l) }
}

// Dial connects to cfg's frontend and namespace. setup functions change
// the client options further (interceptors for OpenTelemetry, TLS, data
// converters). It fails (WEFT2101) when the frontend does not answer.
func Dial(ctx context.Context, cfg Config, setup ...func(*client.Options)) (client.Client, error) {
	opts := client.Options{HostPort: cfg.HostPort, Namespace: cfg.Namespace}
	for _, f := range setup {
		f(&opts)
	}
	c, err := client.DialContext(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("temporal: %s: %w (WEFT2101)", cfg.HostPort, err)
	}
	return c, nil
}

// Worker is a Temporal worker as a weft.Server.
type Worker struct {
	w     worker.Worker
	fatal chan error // the worker failed while running
	done  chan struct{}
	once  sync.Once
}

// NewWorker returns a worker on c polling cfg.TaskQueue, with the
// workflows and activities register adds.
func NewWorker(c client.Client, cfg Config, register func(worker.Registry)) *Worker {
	w := &Worker{fatal: make(chan error, 1), done: make(chan struct{})}
	w.w = worker.New(c, cfg.TaskQueue, worker.Options{
		MaxConcurrentActivityExecutionSize:     cfg.MaxActivities,
		MaxConcurrentWorkflowTaskExecutionSize: cfg.MaxWorkflows,
		WorkerStopTimeout:                      cfg.StopTimeout,
		OnFatalError:                           func(err error) { w.fatal <- err },
	})
	register(w.w)
	return w
}

// Unwrap returns the Temporal worker.
func (w *Worker) Unwrap() worker.Worker { return w.w }

// Start starts polling and blocks until Stop, or fails (WEFT2101) when the
// worker cannot start or fails while running.
func (w *Worker) Start(context.Context) error {
	if err := w.w.Start(); err != nil {
		return fmt.Errorf("temporal: start worker: %w (WEFT2101)", err)
	}
	select {
	case <-w.done:
		return nil
	case err := <-w.fatal:
		return fmt.Errorf("temporal: worker failed: %w (WEFT2101)", err)
	}
}

// Stop stops polling and waits up to temporal.stop_timeout for running
// activities. It fails (WEFT2101) if ctx is done first.
func (w *Worker) Stop(ctx context.Context) error {
	stopped := make(chan struct{})
	go func() {
		w.w.Stop()
		close(stopped)
	}()
	defer w.once.Do(func() { close(w.done) })
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("temporal: activities still running at the stop timeout: %w (WEFT2101)", ctx.Err())
	}
}
