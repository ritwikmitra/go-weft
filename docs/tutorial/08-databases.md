# 8. Databases: Postgres and MySQL

[← 7. Resilience and load protection](07-resilience.md) · [Tutorial index](../tutorial.md) · Next: [9. Messaging and the outbox →](09-messaging.md)

**Packages:** `weft/data/postgres` (pgx v5 + goose; `--with postgres`), `weft/data/mysql` (database/sql + go-sql-driver + goose; manual wiring). Both are separate modules.

weft's database approach: write **SQL**, not an ORM. Migrations are plain `.sql` files applied at startup by [goose](https://github.com/pressly/goose); queries are plain `.sql` files compiled into type-safe Go by [sqlc](https://sqlc.dev/), which `weft gen` runs.

## 8.1 Postgres with the scaffold

```sh
weft new orders --module github.com/you/orders --with postgres
cd orders
weft dev up          # starts Postgres 17 on localhost:5432 (and Grafana) and creates the "orders" database
go run ./cmd/orders
curl localhost:8080/v1/hello/ada     # "Hello, ada! Greetings so far: 1."
```

What `--with postgres` adds:

```
db/
├── migrations/
│   ├── 00001_greetings.sql   ← schema (goose format)
│   └── migrations.go         ← //go:embed *.sql → migrations.FS
└── queries/greetings.sql     ← SQL queries, compiled by sqlc
sqlc.yaml                     ← sqlc settings
tools/sqlc.mod                ← pinned sqlc version
gen/db/                       ← generated query code (never edit)
cmd/orders/wiring.go          ← opens the pool, migrates, adds readiness and warm-up
```

and `postgres:` in `service.yaml`:

```yaml
postgres:
  url: postgres://postgres:postgres@localhost:5432/orders?sslmode=disable
```

In production, set `WEFT_POSTGRES_URL` from a Kubernetes Secret instead (chapter 2).

### What the wiring does

From `cmd/orders/wiring.go`:

```go
pg, err := postgres.Open(ctx, w.cfg.Postgres)          // pool; fails (WEFT1805) if the DB does not answer within connect_timeout
w.servers = append(w.servers, pg)                      // a weft.Server: Stop closes the pool after the transports stop
_, err = pg.Migrate(ctx, migrations.FS)                // apply new migrations (advisory lock: one replica migrates, others wait)
w.checker.AddCheck("postgres", pg.Check)               // readiness: ping
w.warmers = append(w.warmers, pg.Warm)                 // open min_conns connections before ready
w.deps.DB = pg                                         // handler.Deps.DB
```

## 8.2 Migrations

Add one file per change, numbered, never editing a migration that has been applied anywhere:

```sql
-- db/migrations/00002_orders.sql

-- +goose Up
CREATE TABLE orders (
    id          text PRIMARY KEY,
    customer    text NOT NULL,
    total_cents bigint NOT NULL CHECK (total_cents > 0),
    created     timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE orders;
```

They run at startup, embedded in the binary (no separate migration job), under a Postgres advisory lock so replicas can start together. Failures stop the service with WEFT1806. `Migrate` returns the file names it applied. For long-running migrations on large tables, follow the usual expand/contract pattern: add new columns first, backfill, then drop old ones in a later release.

To migrate from a sub-directory of an embedded FS, pass `fs.Sub(...)`.

## 8.3 Queries with sqlc

Write queries with sqlc's name annotations:

```sql
-- db/queries/orders.sql

-- name: CreateOrder :one
INSERT INTO orders (id, customer, total_cents) VALUES ($1, $2, $3) RETURNING *;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = $1;

-- name: ListOrdersByCustomer :many
SELECT * FROM orders WHERE customer = $1 ORDER BY created DESC LIMIT $2;
```

Run `weft gen`. sqlc checks every query against the schema the migrations build and writes `gen/db`: a `db.Order` struct and methods such as `GetOrder(ctx, id) (db.Order, error)`. `weft check` fails (WEFT1301) when `gen/db` is out of date.

The scaffolded `sqlc.yaml`:

```yaml
version: "2"
sql:
  - engine: postgresql
    schema: db/migrations      # goose files: sqlc reads the Up sections
    queries: db/queries
    gen:
      go:
        package: db
        out: gen/db
        sql_package: pgx/v5
```

Any sqlc option works (`emit_json_tags`, type `overrides`, ...); see the [sqlc docs](https://docs.sqlc.dev/).

## 8.4 Using the database in a handler

`handler.Deps.DB` is a `*postgres.DB`; `Unwrap()` returns the pgx pool that sqlc's `New` accepts.

```go
import (
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ritwikmitra/go-weft"
	"github.com/you/orders/gen/db"
)

func (s *OrdersService) GetOrder(ctx context.Context, req *ordersv1.GetOrderRequest) (*ordersv1.Order, error) {
	row, err := db.New(s.deps.DB.Unwrap()).GetOrder(ctx, req.GetId())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found")
	}
	if err != nil {
		return nil, weft.Wrap(err, weft.CodeUnavailable, "DB_UNAVAILABLE", "could not load the order")
	}
	return &ordersv1.Order{Id: row.ID, Customer: row.Customer, TotalCents: row.TotalCents}, nil
}
```

Rules of thumb:

- Pass the request `ctx`, so the method's timeout cancels the query.
- Map "no rows" to `NOT_FOUND` and connection errors to `UNAVAILABLE` (retryable, and counted by breakers); never return driver errors as they are (they would become a generic `INTERNAL`).
- Guard the database with a `load.Guard` (`dependencies.postgres`, chapter 7) to cap concurrent queries and fail fast while it is down.

### Transactions

```go
err := pgx.BeginFunc(ctx, s.deps.DB.Unwrap(), func(tx pgx.Tx) error {
	q := db.New(tx)
	if _, err := q.CreateOrder(ctx, db.CreateOrderParams{ID: id, Customer: c, TotalCents: t}); err != nil {
		return err
	}
	return s.deps.DB.Outbox().Enqueue(ctx, tx, s.deps.PubSub.Prepare(ctx, orderCreated(id)))   // chapter 9
})
```

`pgx.BeginFunc` commits when the function returns nil and rolls back otherwise. The transactional outbox (chapter 9) writes events in the same transaction.

### Tracing queries

`postgres.Open` accepts functions that adjust the pgx config before the pool is created, for example to add an OpenTelemetry tracer such as [otelpgx](https://github.com/exaring/otelpgx):

```go
pg, err := postgres.Open(ctx, cfg.Postgres, func(c *pgxpool.Config) {
	c.ConnConfig.Tracer = otelpgx.NewTracer()
})
```

## 8.5 Adding Postgres to an existing service by hand

1. `go get github.com/ritwikmitra/go-weft/data/postgres`
2. Add `Postgres postgres.Config \`yaml:"postgres"\`` to `internal/conf.Config`.
3. Create `db/migrations/` with `migrations.go` (`//go:embed *.sql` / `var FS embed.FS`) and your first migration.
4. Add `sqlc.yaml` and pin sqlc: create `tools/sqlc.mod` containing `module <your module>/tools/sqlc` and `go 1.26.0`, then `go get -modfile=tools/sqlc.mod -tool github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`.
5. Wire it in `main.go` as in [8.1](#what-the-wiring-does), registering `pg` among the servers **before** the transports.
6. `weft gen`.

Comparing with a scaffold made by `weft new demo --with postgres` is the quickest way to get every detail right.

## 8.6 MySQL (`data/mysql`)

The MySQL module mirrors the Postgres one, on `database/sql` and go-sql-driver/mysql:

```sh
go get github.com/ritwikmitra/go-weft/data/mysql
```

```go
import "github.com/ritwikmitra/go-weft/data/mysql"

// internal/conf: MySQL mysql.Config `yaml:"mysql"`

my, err := mysql.Open(ctx, cfg.MySQL)              // WEFT1805 if the server does not answer
if err != nil {
	return err
}
if _, err := my.Migrate(ctx, migrations.FS); err != nil {   // goose, under a lock table
	return err
}
checker.AddCheck("mysql", my.Check)
app := weft.New(cfg.App,
	weft.Warmup(my.Warm),
	weft.Servers(tel, adminSrv, my, grpcSrv, httpSrv),
)
q := db.New(my.Unwrap())                           // *sql.DB for sqlc
```

Differences from Postgres:

- `sqlc.yaml` uses `engine: mysql` and the default `database/sql` package (omit `sql_package`).
- Transactions use `database/sql`: `tx, err := my.Unwrap().BeginTx(ctx, nil)`, then `db.New(tx)`, `tx.Commit()` / `tx.Rollback()`.
- `parseTime` is always on, so `DATETIME`/`TIMESTAMP` scan into `time.Time`.
- The outbox table is `mysql.OutboxSchema`; one relay runs at a time using `GET_LOCK`.
- `weft dev up` does not start MySQL; run one yourself, or use `containers.MySQL(t)` in tests (chapter 15).

## 8.7 Testing with a real database

Unit-test handlers with `handler.Deps{}` (a nil `DB` turns the feature off in the scaffolded handler). For queries and migrations, test against a real server:

```go
func TestOrdersQueries(t *testing.T) {
	url := containers.Postgres(t)   // WEFT_TEST_POSTGRES_URL if set, else a postgres:17-alpine container (skipped without Docker)
	cfg := config.Defaults[postgres.Config]()   // every default applied
	cfg.URL = url
	pg, err := postgres.Open(context.Background(), cfg)
	// ... Migrate, run queries, clean up what the test created
}
```

See [chapter 15](15-local-dev-and-testing.md#156-integration-tests-with-real-infrastructure).

## Configuration reference

### `postgres` (package `data/postgres`)

| Key | Default | Meaning |
|---|---|---|
| `postgres.url` | `postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable` | Connection URL (secret; prefer `WEFT_POSTGRES_URL`) |
| `postgres.max_conns` | `0` | Pool size; `0` = pgx's default, the larger of 4 and the CPU count |
| `postgres.min_conns` | `2` | Connections kept open when idle; `Warm` opens them before ready |
| `postgres.max_conn_lifetime` | `1h` | Connections are replaced after this long |
| `postgres.max_conn_idle_time` | `30m` | Idle connections are closed after this long |
| `postgres.connect_timeout` | `5s` | How long `Open` waits for the database |

### `mysql` (package `data/mysql`)

| Key | Default | Meaning |
|---|---|---|
| `mysql.dsn` | `root:mysql@tcp(localhost:3306)/app` | DSN `user:password@tcp(host:port)/database?params` (secret; prefer `WEFT_MYSQL_DSN`); `parseTime` is always on |
| `mysql.max_open_conns` | `10` | Most connections open at once |
| `mysql.min_conns` | `2` | Connections `Warm` opens, and the most kept idle |
| `mysql.max_conn_lifetime` | `1h` | Replace connections after this long; keep it below the server's `wait_timeout` |
| `mysql.max_conn_idle_time` | `30m` | Close idle connections after this long |
| `mysql.connect_timeout` | `5s` | How long `Open`, and each new connection, waits |

Related error codes: WEFT1805 (data store unreachable), WEFT1806 (migration failed).

---

[← 7. Resilience and load protection](07-resilience.md) · [Tutorial index](../tutorial.md) · Next: [9. Messaging and the outbox →](09-messaging.md)
