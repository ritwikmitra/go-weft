# 12. Background jobs and workflows

[← 11. Authentication and authorization](11-auth.md) · [Tutorial index](../tutorial.md) · Next: [13. Feature flags →](13-feature-flags.md)

**Packages:** `weft/jobs/river` (Postgres), `weft/jobs/asynq` (Redis), `weft/jobs/temporal` (Temporal). Separate modules; wire them by hand (no scaffold flag).

Each adapter turns the library's worker into a `weft.Server`, so jobs start with the service and **finish (or are handed back) during graceful shutdown**. You keep the library's own API for everything else (`Unwrap()`).

| Runner | Store | Pick it when |
|---|---|---|
| River | Postgres | You already use Postgres and want jobs inserted **in the same transaction** as the business change |
| asynq | Redis | Your durable work already lives in Redis; simple tasks and queues with priorities |
| Temporal | Temporal cluster | Long-running workflows, sagas, timers, human steps: durable execution |

Messages between services belong in pub/sub (chapter 9); jobs are work a service schedules **for itself**.

## 12.1 River (`jobs/river`)

```sh
go get github.com/ritwikmitra/go-weft/jobs/river github.com/riverqueue/river
```

Config (`internal/conf`):

```go
import weftriver "github.com/ritwikmitra/go-weft/jobs/river"

Jobs weftriver.Config `yaml:"jobs"`
```

```yaml
jobs:
  queues:
    default: {}                  # max_workers: 100
    emails: {max_workers: 10}
  job_timeout: 30s
```

A job and its worker (River's API):

```go
type SendReceiptArgs struct {
	OrderID string `json:"order_id"`
}

func (SendReceiptArgs) Kind() string { return "send_receipt" }

type SendReceiptWorker struct {
	river.WorkerDefaults[SendReceiptArgs]
	Mailer *Mailer
}

func (w *SendReceiptWorker) Work(ctx context.Context, job *river.Job[SendReceiptArgs]) error {
	return w.Mailer.SendReceipt(ctx, job.Args.OrderID)   // an error retries with exponential backoff
}
```

Wiring (after the Postgres pool from chapter 8):

```go
if _, err := weftriver.Migrate(ctx, pg.Unwrap()); err != nil {   // River's tables; advisory lock, safe on every replica
	return err
}
workers := river.NewWorkers()
river.AddWorker(workers, &SendReceiptWorker{Mailer: mailer})
rc := cfg.Jobs.River(workers)           // queues and limits from service.yaml; nil workers = insert-only client
rc.Logger = logger                      // and anything else river.Config offers (middleware, periodic jobs, error handlers)
jobs, err := weftriver.New(pg.Unwrap(), rc)   // WEFT2101 if rc is invalid
if err != nil {
	return err
}
app := weft.New(cfg.App, weft.Servers(tel, adminSrv, pg, jobs, grpcSrv, httpSrv))   // pg before jobs: stops after them
```

Insert a job in the business transaction, so it exists exactly when the change commits:

```go
err := pgx.BeginFunc(ctx, s.deps.DB.Unwrap(), func(tx pgx.Tx) error {
	if _, err := db.New(tx).CreateOrder(ctx, params); err != nil {
		return err
	}
	_, err := s.deps.Jobs.Unwrap().InsertTx(ctx, tx, SendReceiptArgs{OrderID: params.ID}, nil)
	return err
})
```

Shutdown: `Stop` stops fetching and lets running jobs finish until the stop deadline, then cancels them (River retries them later) and reports WEFT2101. Jobs do not inherit the App's cancellation.

## 12.2 asynq (`jobs/asynq`)

```sh
go get github.com/ritwikmitra/go-weft/jobs/asynq github.com/hibiken/asynq
```

```go
import (
	"github.com/hibiken/asynq"
	weftasynq "github.com/ritwikmitra/go-weft/jobs/asynq"
)

// internal/conf: Jobs weftasynq.Config `yaml:"jobs"`
```

```yaml
jobs:
  redis_url: redis://localhost:6379/2      # in production: WEFT_JOBS_REDIS_URL from a secret
  queues:
    critical: {priority: 6}
    default:  {priority: 3}
    low:      {priority: 1}
```

Work tasks:

```go
mux := asynq.NewServeMux()
mux.HandleFunc("email:welcome", func(ctx context.Context, t *asynq.Task) error {
	var p WelcomePayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)   // asynq's "do not retry"
	}
	return sendWelcome(ctx, p)
})
jobs, err := weftasynq.New(cfg.Jobs, mux, weftasynq.Logger(logger))   // extra func(*asynq.Config) for retry delays, error handlers
app := weft.New(cfg.App, weft.Servers(tel, adminSrv, jobs, grpcSrv, httpSrv))
```

Enqueue tasks:

```go
client, err := weftasynq.NewClient(cfg.Jobs)
_, err = client.EnqueueContext(ctx, asynq.NewTask("email:welcome", payload), asynq.Queue("default"))
```

A task enqueued this way is **not** part of a database transaction. When a task must exist exactly when a change commits, publish an event through the outbox (chapter 9) and enqueue from its consumer, or use River.

Shutdown: `Stop` stops taking tasks and waits up to `jobs.shutdown_timeout` for running ones; asynq returns unfinished tasks to their queue. Keep `shutdown_timeout` below `app.stop_timeout`. `Start` fails (WEFT2101) if Redis cannot be reached.

## 12.3 Temporal (`jobs/temporal`)

```sh
go get github.com/ritwikmitra/go-weft/jobs/temporal go.temporal.io/sdk
```

```go
import (
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	weftemporal "github.com/ritwikmitra/go-weft/jobs/temporal"
)

// internal/conf: Temporal weftemporal.Config `yaml:"temporal"`
```

```yaml
temporal:
  host_port: temporal-frontend.temporal:7233
  namespace: default
  task_queue: orders          # required
```

```go
c, err := weftemporal.Dial(ctx, cfg.Temporal, weftemporal.Logger(logger))   // WEFT2101 if the frontend does not answer
if err != nil {
	return err
}
defer c.Close()
w := weftemporal.NewWorker(c, cfg.Temporal, func(r worker.Registry) {
	r.RegisterWorkflow(OrderSaga)
	r.RegisterActivity(&Activities{DB: pg})
})
app := weft.New(cfg.App, weft.Servers(tel, adminSrv, w, grpcSrv, httpSrv))

// start a workflow from a handler
run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{TaskQueue: cfg.Temporal.TaskQueue}, OrderSaga, order)
```

`Dial` accepts more `func(*client.Options)` (TLS, data converters, OpenTelemetry interceptors). A fatal worker error stops the App. `Stop` waits up to `temporal.stop_timeout` for running activities. The Temporal frontend is shared by every replica, so it is not a readiness check.

## Configuration reference

### `jobs` for River (package `jobs/river`)

| Key | Default | Meaning |
|---|---|---|
| `jobs.queues.<name>.max_workers` | `100` | Jobs of this queue that run at once per replica |
| `jobs.queues` | `{}` | Queues worked; empty = River's default queue |
| `jobs.job_timeout` | `1m` | Time a job may run before its context is cancelled (a worker's `Timeout` method overrides it) |
| `jobs.max_attempts` | `25` | Attempts before a failing job is discarded |
| `jobs.fetch_poll_interval` | `1s` | Poll interval when no LISTEN/NOTIFY wake-up arrives (at least 100ms) |
| `jobs.rescue_stuck_after` | `1h` | A job still running after this long is made available again |

### `jobs` for asynq (package `jobs/asynq`)

| Key | Default | Meaning |
|---|---|---|
| `jobs.redis_url` | `redis://localhost:6379/0` | Redis holding the queues (secret; prefer `WEFT_JOBS_REDIS_URL`) |
| `jobs.concurrency` | `0` | Tasks run at once per replica; `0` = CPU count |
| `jobs.queues.<name>.priority` | `1` | Share of workers for this queue, relative to the others |
| `jobs.queues` | `{}` | Queues worked; empty = the default queue |
| `jobs.strict_priority` | `false` | Empty higher-priority queues first instead of sharing by weight |
| `jobs.shutdown_timeout` | `20s` | Time running tasks get on shutdown; keep below `app.stop_timeout` |

### `temporal` (package `jobs/temporal`)

| Key | Default | Meaning |
|---|---|---|
| `temporal.host_port` | `localhost:7233` | Temporal frontend address |
| `temporal.namespace` | `default` | Temporal namespace |
| `temporal.task_queue` | `""` | Task queue the worker polls; **required** |
| `temporal.max_activities` | `0` | Concurrent activities per replica; `0` = SDK default (1000) |
| `temporal.max_workflows` | `0` | Concurrent workflow tasks per replica; `0` = SDK default (1000) |
| `temporal.stop_timeout` | `20s` | Time running activities get on shutdown; keep below `app.stop_timeout` |

Related error code: WEFT2101 (job runner failed).

---

[← 11. Authentication and authorization](11-auth.md) · [Tutorial index](../tutorial.md) · Next: [13. Feature flags →](13-feature-flags.md)
