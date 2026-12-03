// Package mysql runs a database/sql pool on MySQL (go-sql-driver/mysql) as
// part of a weft service: config with defaults, a readiness check, a
// warm-up, goose migrations from an embedded directory, and the
// transactional outbox store. Queries are written in SQL and generated
// with sqlc (engine: mysql).
//
//	db, err := mysql.Open(ctx, cfg.MySQL)
//	_, err = db.Migrate(ctx, migrations) // embed.FS holding *.sql
//	q := dbgen.New(db.Unwrap())          // sqlc queries
//	checker.AddCheck("mysql", db.Check)
//	app := weft.New(cfg.App, weft.Warmup(db.Warm), weft.Servers(db, ...)) // first: closes last
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Config is the `mysql` section of service.yaml.
type Config struct {
	DSN             string        `yaml:"dsn" default:"root:mysql@tcp(localhost:3306)/app" secret:"true" doc:"Data source name (user:password@tcp(host:port)/database?params); prefer WEFT_MYSQL_DSN from a secret over the file. parseTime is always on."`
	MaxOpenConns    int           `yaml:"max_open_conns" default:"10" doc:"Most connections open at once, in use or idle."`
	MinConns        int           `yaml:"min_conns" default:"2" doc:"Connections Warm opens before the service reports ready, and the most kept idle."`
	MaxConnLifetime time.Duration `yaml:"max_conn_lifetime" default:"1h" doc:"Connections are replaced after this long; keep it below the server's wait_timeout."`
	MaxConnIdleTime time.Duration `yaml:"max_conn_idle_time" default:"30m" doc:"Idle connections are closed after this long."`
	ConnectTimeout  time.Duration `yaml:"connect_timeout" default:"5s" doc:"How long Open, and each new connection, waits for the server."`
}

// DB is a connection pool. It is a weft.Server whose Stop closes the pool,
// so register it before the servers that use it.
type DB struct {
	db       *sql.DB
	minConns int
	done     chan struct{}
	once     sync.Once // closes done and the pool
}

// Open creates the pool and checks that the server answers within
// cfg.ConnectTimeout (WEFT1805).
func Open(ctx context.Context, cfg Config) (*DB, error) {
	mc, err := mysql.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("mysql: dsn: %w (WEFT1805)", err)
	}
	mc.ParseTime, mc.Timeout = true, cfg.ConnectTimeout
	conn, err := mysql.NewConnector(mc)
	if err != nil {
		return nil, fmt.Errorf("mysql: %w (WEFT1805)", err)
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(max(cfg.MinConns, 1))
	db.SetConnMaxLifetime(cfg.MaxConnLifetime)
	db.SetConnMaxIdleTime(cfg.MaxConnIdleTime)
	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mysql: %s@%s did not answer: %w (WEFT1805)", mc.User, mc.Addr, err)
	}
	return &DB{db: db, minConns: cfg.MinConns, done: make(chan struct{})}, nil
}

// Unwrap returns the *sql.DB; sqlc's generated New accepts it.
func (db *DB) Unwrap() *sql.DB { return db.db }

// Check pings the server; add it to the health checker for readiness.
func (db *DB) Check(ctx context.Context) error { return db.db.PingContext(ctx) }

// Warm opens min_conns connections (at least one) and returns them to the
// pool, so the first requests do not wait for TCP, TLS and authentication.
// Pass it to weft.Warmup. It fails (WEFT1805) when a connection cannot be
// opened before ctx is done.
func (db *DB) Warm(ctx context.Context) error {
	n := max(db.minConns, 1)
	conns, errs := make([]*sql.Conn, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n { // hold every connection so each one is a separate dial
		wg.Go(func() {
			if conns[i], errs[i] = db.db.Conn(ctx); errs[i] == nil {
				errs[i] = conns[i].PingContext(ctx)
			}
		})
	}
	wg.Wait()
	for _, c := range conns {
		if c != nil {
			_ = c.Close() // returns it to the pool
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("mysql: warm-up: %w (WEFT1805)", err)
	}
	return nil
}

// Migrate applies the goose migrations in fsys (*.sql files, or a
// sub-directory picked with fs.Sub) that are not applied yet, and returns
// their file names. A lock table lets every replica call it at startup:
// one migrates, the others wait. Failures are WEFT1806.
func (db *DB) Migrate(ctx context.Context, fsys fs.FS) ([]string, error) {
	locker, err := lock.NewMySQLTableLocker()
	if err != nil {
		return nil, fmt.Errorf("mysql: migrate: %w (WEFT1806)", err)
	}
	p, err := goose.NewProvider(goose.DialectMySQL, db.db, fsys, goose.WithLocker(locker))
	if err != nil {
		return nil, fmt.Errorf("mysql: migrate: %w (WEFT1806)", err)
	}
	results, err := p.Up(ctx)
	applied := make([]string, 0, len(results))
	for _, r := range results {
		applied = append(applied, r.Source.Path)
	}
	if err != nil {
		return applied, fmt.Errorf("mysql: migrate: %w (WEFT1806)", err)
	}
	return applied, nil
}

// Outbox returns the transactional outbox store on this pool.
func (db *DB) Outbox() *Outbox { return &Outbox{db: db.db} }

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
		_ = db.db.Close()
	})
	return nil
}
