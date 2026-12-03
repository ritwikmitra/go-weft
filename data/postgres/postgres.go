// Package postgres runs a pgx v5 connection pool as part of a weft
// service: config with defaults, a readiness check, goose migrations from
// an embedded directory, and the transactional outbox store. Queries are
// written in SQL and generated with sqlc (`weft gen` runs it when the
// service has a sqlc.yaml).
//
//	db, err := postgres.Open(ctx, cfg.Postgres)
//	err = db.Migrate(ctx, migrations) // embed.FS holding *.sql
//	q := dbgen.New(db.Unwrap())       // sqlc queries
//	checker.AddCheck("postgres", db.Check)
//	app := weft.New(cfg.App, weft.Servers(db, ...)) // first: closes last
package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Config is the `postgres` section of service.yaml.
type Config struct {
	URL             string        `yaml:"url" default:"postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable" secret:"true" doc:"Connection URL; prefer WEFT_POSTGRES_URL from a secret over the file."`
	MaxConns        int32         `yaml:"max_conns" default:"0" doc:"Pool size; 0 means pgx's default, the larger of 4 and the CPU count."`
	MinConns        int32         `yaml:"min_conns" default:"2" doc:"Connections kept open when idle; Warm opens them before the service reports ready."`
	MaxConnLifetime time.Duration `yaml:"max_conn_lifetime" default:"1h" doc:"Connections are replaced after this long."`
	MaxConnIdleTime time.Duration `yaml:"max_conn_idle_time" default:"30m" doc:"Idle connections are closed after this long."`
	ConnectTimeout  time.Duration `yaml:"connect_timeout" default:"5s" doc:"How long Open waits for the database to answer."`
}

// DB is a connection pool. It is a weft.Server whose Stop closes the pool,
// so register it before the servers that use it.
type DB struct {
	pool *pgxpool.Pool
	done chan struct{}
	once sync.Once // closes done and the pool
}

// Open creates the pool and checks that the database answers within
// cfg.ConnectTimeout (WEFT1805). configure functions can change the pgx
// config before the pool is created, for example to add a tracer
// (otelpgx) with c.ConnConfig.Tracer.
func Open(ctx context.Context, cfg Config, configure ...func(*pgxpool.Config)) (*DB, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("postgres: url: %w (WEFT1805)", err)
	}
	if cfg.MaxConns > 0 {
		pc.MaxConns = cfg.MaxConns
	}
	pc.MinConns = min(cfg.MinConns, pc.MaxConns) // pgx rejects more than the pool holds
	pc.MaxConnLifetime, pc.MaxConnIdleTime = cfg.MaxConnLifetime, cfg.MaxConnIdleTime
	pc.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	for _, f := range configure {
		f(pc)
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w (WEFT1805)", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: %s@%s did not answer: %w (WEFT1805)", pc.ConnConfig.User, pc.ConnConfig.Host, err)
	}
	return &DB{pool: pool, done: make(chan struct{})}, nil
}

// Unwrap returns the pgx pool; sqlc's generated New accepts it.
func (db *DB) Unwrap() *pgxpool.Pool { return db.pool }

// Check pings the database; add it to the health checker for readiness.
func (db *DB) Check(ctx context.Context) error { return db.pool.Ping(ctx) }

// Warm opens min_conns connections (at least one) and returns them to the
// pool, so the first requests do not wait for TCP, TLS and authentication.
// Pass it to weft.Warmup. It fails (WEFT1805) when a connection cannot be
// opened before ctx is done.
func (db *DB) Warm(ctx context.Context) error {
	n := max(int(db.pool.Config().MinConns), 1)
	conns, errs := make([]*pgxpool.Conn, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n { // hold every connection so each one is a separate dial
		wg.Go(func() { conns[i], errs[i] = db.pool.Acquire(ctx) })
	}
	wg.Wait()
	for _, c := range conns {
		if c != nil {
			c.Release()
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("postgres: warm-up: %w (WEFT1805)", err)
	}
	return nil
}

// Migrate applies the goose migrations in fsys (*.sql files, or a
// sub-directory picked with fs.Sub) that are not applied yet, and returns
// their file names. A Postgres advisory lock lets every replica call it at
// startup: one migrates, the others wait. Failures are WEFT1806.
func (db *DB) Migrate(ctx context.Context, fsys fs.FS) ([]string, error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("postgres: migrate: %w (WEFT1806)", err)
	}
	sqlDB := stdlib.OpenDBFromPool(db.pool)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, fsys, goose.WithSessionLocker(locker))
	if err != nil {
		return nil, fmt.Errorf("postgres: migrate: %w (WEFT1806)", err)
	}
	results, err := p.Up(ctx)
	applied := make([]string, 0, len(results))
	for _, r := range results {
		applied = append(applied, r.Source.Path)
	}
	if err != nil {
		return applied, fmt.Errorf("postgres: migrate: %w (WEFT1806)", err)
	}
	return applied, nil
}

// Outbox returns the transactional outbox store on this pool.
func (db *DB) Outbox() *Outbox { return &Outbox{pool: db.pool} }

// Start blocks until ctx is done or Stop is called.
func (db *DB) Start(ctx context.Context) error {
	select {
	case <-ctx.Done():
	case <-db.done:
	}
	return nil
}

// Stop closes the pool once its connections are released.
func (db *DB) Stop(context.Context) error {
	db.once.Do(func() {
		close(db.done)
		db.pool.Close()
	})
	return nil
}
