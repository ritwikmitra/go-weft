// Package river runs River jobs (Postgres-backed, github.com/riverqueue/river)
// as part of a weft service. Jobs are inserted in the same transaction as
// the business change, so a job exists exactly when the change committed.
//
//	_, err = weftriver.Migrate(ctx, db.Unwrap()) // River's tables, once per deploy
//	workers := river.NewWorkers()
//	river.AddWorker(workers, &SendReceiptWorker{})
//	rc := cfg.Jobs.River(workers) // queues and limits from service.yaml
//	rc.Logger = logger            // and anything else river.Config offers
//	jobs, err := weftriver.New(db.Unwrap(), rc)
//	app := weft.New(cfg.App, weft.Servers(db, jobs, ...))
//	_, err = jobs.Unwrap().InsertTx(ctx, tx, SendReceiptArgs{OrderID: id}, nil)
package river

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/ritwikmitra/go-weft/config"
)

// Config is the `jobs` section of service.yaml.
type Config struct {
	Queues            config.Map[QueueConfig] `yaml:"queues" doc:"Queues this service works, by name; empty means River's default queue."`
	JobTimeout        time.Duration           `yaml:"job_timeout" default:"1m" doc:"Time a job may run before its context is cancelled; a worker's Timeout method overrides it."`
	MaxAttempts       int                     `yaml:"max_attempts" default:"25" doc:"Attempts before a failing job is discarded; River backs off exponentially between them."`
	FetchPollInterval time.Duration           `yaml:"fetch_poll_interval" default:"1s" doc:"How often queues are polled when no LISTEN/NOTIFY wake-up arrives; at least 100ms."`
	RescueStuckAfter  time.Duration           `yaml:"rescue_stuck_after" default:"1h" doc:"A job still running after this long (its worker died) is made available again."`
}

// minPollInterval is River's fetch cooldown: polling more often is refused.
const minPollInterval = 100 * time.Millisecond

// Validate checks the limits River enforces, so a bad value fails when the
// config loads (WEFT1004).
func (cfg Config) Validate() error {
	if cfg.FetchPollInterval < minPollInterval {
		return fmt.Errorf("jobs.fetch_poll_interval: %s is below River's minimum of %s", cfg.FetchPollInterval, minPollInterval)
	}
	return nil
}

// QueueConfig is one entry of jobs.queues.
type QueueConfig struct {
	MaxWorkers int `yaml:"max_workers" default:"100" doc:"Jobs of this queue that run at once in each replica."`
}

// River returns the River config for cfg working the given workers; nil
// workers make an insert-only client. Change the result for anything
// else River supports (middleware, periodic jobs, error handlers).
func (cfg Config) River(workers *river.Workers) *river.Config {
	rc := &river.Config{
		JobTimeout: cfg.JobTimeout, MaxAttempts: cfg.MaxAttempts,
		FetchPollInterval: cfg.FetchPollInterval, RescueStuckJobsAfter: cfg.RescueStuckAfter,
	}
	if workers == nil {
		return rc
	}
	rc.Workers, rc.Queues = workers, map[string]river.QueueConfig{}
	for name, q := range cfg.Queues {
		rc.Queues[name] = river.QueueConfig{MaxWorkers: q.MaxWorkers}
	}
	if len(rc.Queues) == 0 {
		rc.Queues[river.QueueDefault] = river.QueueConfig{MaxWorkers: config.Defaults[QueueConfig]().MaxWorkers}
	}
	return rc
}

// Server is a River client as a weft.Server: Start works jobs until Stop,
// which lets running jobs finish.
type Server struct{ c *river.Client[pgx.Tx] }

// New returns a client on pool configured by rc (see Config.River). It
// fails (WEFT2101) when rc is invalid.
func New(pool *pgxpool.Pool, rc *river.Config) (*Server, error) {
	c, err := river.NewClient(riverpgxv5.New(pool), rc)
	if err != nil {
		return nil, fmt.Errorf("river: %w (WEFT2101)", err)
	}
	return &Server{c: c}, nil
}

// Unwrap returns the River client, to insert jobs (InsertTx) and manage
// queues.
func (s *Server) Unwrap() *river.Client[pgx.Tx] { return s.c }

// Start starts working jobs and blocks until Stop. Jobs do not inherit
// ctx's cancellation, so shutting down lets them finish (see Stop).
func (s *Server) Start(ctx context.Context) error {
	if err := s.c.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("river: start: %w (WEFT2101)", err)
	}
	<-s.c.Stopped()
	return nil
}

// Stop stops fetching jobs and waits for running ones until ctx is done;
// then it cancels them (River retries them later) and fails (WEFT2101).
func (s *Server) Stop(ctx context.Context) error {
	err := s.c.Stop(ctx)
	if err == nil {
		return nil
	}
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.c.StopAndCancel(cancelCtx)
	return fmt.Errorf("river: jobs still running at the stop timeout were cancelled: %w (WEFT2101)", err)
}

// migrateLock serialises River migrations across replicas.
const migrateLock = "weft.river.migrate"

// Migrate creates or upgrades River's tables in pool's database and
// returns the versions it applied. A session advisory lock lets every
// replica call it at startup: one migrates, the others wait. Failures are
// WEFT1806.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	versions, err := migrateLocked(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("river: migrate: %w (WEFT1806)", err)
	}
	return versions, nil
}

// migrateLocked runs River's migrations while holding migrateLock on a
// connection of its own. River runs each migration in its own transaction.
func migrateLocked(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, migrateLock); err != nil {
		return nil, err
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext($1))`, migrateLock)
	}()
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return nil, err
	}
	res, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return nil, err
	}
	versions := make([]int, 0, len(res.Versions))
	for _, v := range res.Versions {
		versions = append(versions, v.Version)
	}
	return versions, nil
}
