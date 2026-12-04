# 7. Resilience and load protection

[← 6. Observability](06-observability.md) · [Tutorial index](../tutorial.md) · Next: [8. Databases →](08-databases.md)

**Packages:** `weft/resilience` with `resilience/shed`, `resilience/breaker`, `resilience/retry` (core, in every service), `weft/load` (core), `weft/resilience/redisrate` (separate module).

weft splits protection into three places:

| Where | What | Configured in |
|---|---|---|
| **Server side** (`resilience.Server`) | Load shedding, per-method rate limit, concurrency limit and timeout | `weft.v1.method` options in the proto + `resilience:` |
| **Calling other weft services** (`resilience.NewClient`) | The callee's timeouts, a breaker, budgeted retries of idempotent methods | the callee's generated policies + `resilience:` |
| **Calling databases and external APIs** (`weft/load`) | Coalescing, batching, timeout, bulkhead, rate limit, breaker per dependency | `dependencies:` |

The service mesh does **not** retry (weft's platform install turns mesh retries off): only the application knows which methods are safe to retry.

## 7.1 Per-method policies in the proto

```proto
service OrdersService {
  // Defaults for every method of the service.
  option (weft.v1.service) = {timeout: "1s", max_concurrency: 256};

  rpc GetOrder(GetOrderRequest) returns (Order) {
    option (google.api.http) = {get: "/v1/orders/{id}"};
    option (weft.v1.method) = {timeout: "200ms", rate_limit: 500, burst: 100};
  }

  rpc CreateOrder(CreateOrderRequest) returns (Order) {
    option (google.api.http) = {post: "/v1/orders", body: "*"};
    option (weft.v1.method) = {timeout: "300ms", idempotent: false, max_concurrency: 64, critical: true};
  }
}
```

| Field | Default when unset | Meaning |
|---|---|---|
| `timeout` | `resilience.timeout` (1s) | Server timeout (e.g. `"300ms"`, `"2s"`). Clients built from the generated policies use it as the call deadline |
| `idempotent` | `true` for methods bound to HTTP GET, else `false` | Safe to retry; clients retry idempotent methods on `UNAVAILABLE` within the retry budget |
| `rate_limit` | `0` (no limit) | Requests per second **per instance**; excess fails with `RESOURCE_EXHAUSTED` / `RATE_LIMITED` (WEFT1502) |
| `burst` | `0` = `max(1, rate_limit)` | Burst size for `rate_limit` |
| `max_concurrency` | `0` (no limit) | Concurrent requests per instance; excess fails with `RESOURCE_EXHAUSTED` / `CONCURRENCY_LIMITED` (WEFT1503) |
| `critical` | `false` | Never load-shed (health-like or must-succeed methods) |
| `mcp` | `false` | Serve the method as an MCP tool ([chapter 14](14-mcp.md)) |

A method's own option overrides the fields it sets; the rest come from `weft.v1.service`, then from `service.yaml`. An invalid option (a bad duration, a negative limit) fails `weft gen` with WEFT1505. `weft gen` writes the result to `ordersv1.OrdersServicePolicies`.

## 7.2 Server-side protection

`main.go` adds one middleware, shared by every transport so limits count all requests of the instance:

```go
resilience.Server(cfg.Resilience, resilience.Methods(ordersv1.OrdersServicePolicies))
```

For each request, in order:

1. **Load shedding** (skipped for `critical` methods). Fails fast with `UNAVAILABLE` / `LOAD_SHED` (WEFT1501).
2. **Rate limit** of the method.
3. **Concurrency limit** of the method.
4. The method's **timeout** (or the caller's deadline, if sooner). A handler that overruns gets a cancelled context and the request fails with `DEADLINE_EXCEEDED`.

### How load shedding decides

BBR-style, as in Kratos: the shedder tracks, over `shedding.window`, the highest throughput and the lowest latency it has seen; their product estimates how many requests the instance can work on without queueing (`maxInflight`). When CPU use is above `shedding.cpu_threshold` (80% of the container's CPU limit by default) **and** more than `maxInflight` requests are in flight, new requests are rejected at once instead of queueing until they time out. Shedding continues for `shedding.cooldown` after CPU falls, so it does not flap. CPU is the process's CPU time divided by `GOMAXPROCS`, which Go sizes to the container's CPU limit.

`UNAVAILABLE` is retryable, so a client with retries (below) moves the request to another, less loaded instance.

## 7.3 Calling another weft service

Create one `resilience.Client` per dependency and attach it to the gRPC connection:

```go
import (
	"github.com/ritwikmitra/go-weft/resilience"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	paymentsv1 "github.com/acme/payments/gen/payments/v1"
)

payments := resilience.NewClient("payments", cfg.Resilience, paymentsv1.PaymentsServicePolicies)
conn, err := wgrpc.NewClient("dns:///payments.payments.svc:9090",
	tel.GRPCClient(),
	wgrpc.Resilience(payments),
)
if err != nil {
	return err
}
paymentsClient := paymentsv1.NewPaymentsServiceClient(conn)
app := weft.New(cfg.App, weft.Warmup(wgrpc.Warm(conn)), ...)
```

Passing the **callee's** generated policies (import its `gen` package, or a shared API module) tells the client:

- each method's timeout, used as the call deadline unless yours is sooner;
- which methods are idempotent, so only those are retried.

Every call then goes through:

- **A breaker** (Google SRE adaptive throttling, as in go-zero and Kratos). Instead of open/half-open/closed states, it rejects calls locally with probability `max(0, (requests − K·accepts) / (requests + 1))` over `breaker.window`. With `k: 1.5`, it starts rejecting once fewer than 2 of 3 calls succeed, and recovers by itself as calls succeed again. Only dependency faults count (server faults and `RESOURCE_EXHAUSTED`); client errors such as `NOT_FOUND` or a cancelled caller do not. Rejections are `UNAVAILABLE` / `BREAKER_OPEN` (WEFT1504).
- **Retries** of idempotent methods on `UNAVAILABLE` (including `LOAD_SHED`), up to `retry.max_attempts` attempts, with full-jitter exponential backoff from `retry.base_backoff` up to `retry.max_backoff`. Timeouts are not retried (the deadline is usually spent).
- **A retry budget**: retries may add at most `retry.budget_ratio` (20%) of the calls made in the last 10 seconds, plus `retry.min_per_second`, so retries can never multiply load on a struggling dependency.

For calls that are not gRPC, use the client directly:

```go
err := payments.Call(ctx, "/payments.v1.PaymentsService/Charge", func(ctx context.Context) error {
	return chargeOverHTTP(ctx, req)   // must return *weft.Error or context errors
})
```

`payments.Breaker().DropRatio()` exposes the breaker's current rejection probability.

## 7.4 Calling databases and external APIs (`weft/load`)

`weft/load` protects expensive calls, with or without a cache in front.

### Guards: one per dependency

```go
// once, in main.go (or wiring.go)
guards := load.NewGuards(cfg.Dependencies, cfg.Resilience.Breaker)
fx := guards.Get("fx-api")

// run any call through the guard
rate, err := load.Call(ctx, fx, func(ctx context.Context) (float64, error) {
	return fxClient.Rate(ctx, "EUR")
})
// or, without a return value:
err = guards.Get("postgres").Do(ctx, func(ctx context.Context) error { return q.Touch(ctx, id) })
```

The guard applies, in order: the **breaker** (shared `resilience.breaker` settings), the **rate limit** (`DEPENDENCY_RATE_LIMITED`, WEFT1603), the **bulkhead** (at most `max_concurrency` concurrent calls; a call waits at most `max_wait` for a slot, else `DEPENDENCY_BUSY`, WEFT1604) and the **timeout**. Configure each dependency in `service.yaml`; names without an entry get the defaults:

```yaml
dependencies:
  postgres: {max_concurrency: 32}
  fx-api:   {timeout: 500ms, rate_limit: 50, burst: 10}
```

### Loaders: coalesce concurrent calls for the same key

```go
getUser := load.New(q.GetUser, load.WithGuard(guards.Get("postgres")))
u, err := getUser.Get(ctx, id)   // 100 concurrent Gets of the same id → one query
```

The source call runs **detached** from the caller's cancellation, with its own timeout, so one caller giving up does not fail the others waiting on the same key; each caller still returns as soon as its own context ends. A Loader does not cache: once a load finishes, the next `Get` calls the source again (use `weft/cache` for caching, chapter 10).

### Batchers: remove N+1 queries

```go
getUsers := load.NewBatcher(func(ctx context.Context, ids []int64) (map[int64]*User, error) {
	return q.GetUsersByIDs(ctx, ids)   // one query for many ids
}, load.WithGuard(guards.Get("postgres")))

u, err := getUsers.Get(ctx, id)                  // joins the next batch
many, err := getUsers.GetMany(ctx, []int64{1, 2, 3})
```

Keys requested within `Window` (1 ms) are sent together, up to `MaxBatch` (100) keys per call; a full batch goes at once. Keys missing from the returned map fail with `NOT_FOUND` (WEFT1602).

### Loader and Batcher options

| Option | Default | Meaning |
|---|---|---|
| `load.WithGuard(g)` | none | Run every source call through `g` |
| `load.Timeout(d)` | `10s` | Bound one source call (a shorter guard timeout also applies) |
| `load.ErrorTTL(d)` | off | Remember a failed load for `d` (500ms is sensible), so a storm of callers does not hammer a failing source |
| `load.Window(d)` | `1ms` | Batcher only: how long to collect keys |
| `load.MaxBatch(n)` | `100` | Batcher only: most keys per bulk call |

A panic in a source is recovered and returned as `INTERNAL` / `LOAD_PANIC` (WEFT1601).

## 7.5 Cluster-wide rate limits (`resilience/redisrate`)

`resilience.Server` limits each **instance**. For limits that must hold across all replicas (a quota per tenant, API key or user), use the Redis-backed limiter (GCRA, go-redis/redis_rate):

```sh
go get github.com/ritwikmitra/go-weft/resilience/redisrate
```

```go
import (
	goredis "github.com/redis/go-redis/v9"
	"github.com/ritwikmitra/go-weft/resilience/redisrate"
)

// internal/conf: RateLimit redisrate.Config `yaml:"rate_limit"`

opt, err := goredis.ParseURL(cfg.Redis.URL)
if err != nil {
	return err
}
limiter := redisrate.New(goredis.NewClient(opt), cfg.RateLimit)
mw = append(mw, limiter.Middleware(redisrate.BySubject))   // after authn.Middleware
```

If the service already uses `cache/redis`, reuse its client: `redisrate.New(rdb.Unwrap(), cfg.RateLimit)`.

Key functions decide which counter a request is charged to (returning false leaves it unlimited):

| Key function | Counter per |
|---|---|
| `redisrate.BySubject` | verified caller (`authn`); anonymous requests are not limited here |
| `redisrate.ByHeader("x-api-key")` | value of a header (an API key, a gateway-set tenant header) |
| `redisrate.PerOperation(key)` | the inner key **and** method: the limit applies once per method instead of in total |
| your own `func(ctx context.Context, req any) (string, bool)` | anything, e.g. a field of the request message |

Over the limit: `RESOURCE_EXHAUSTED` / `RATE_LIMITED` (WEFT2501) with a `Retry-After` reply header and `retry_after_ms` in the error metadata. If Redis does not answer within `timeout`, the request is let through (`fail_open: true`, the default) or refused with `UNAVAILABLE` / `RATE_LIMIT_UNAVAILABLE` (WEFT2502). `limiter.Unwrap()` returns the redis_rate limiter for limits the middleware does not express. ⚠️ redis_rate has not released since 2023; it is one Lua script.

## 7.6 Seeing it work

- Every rejection has its own reason and code, recorded as `weft.error.reason` on spans and `error.type` on metrics, so shed, rate-limited and breaker-rejected requests show up separately in Grafana.
- Use Toxiproxy faults (chapter 15) to watch timeouts and breakers react: `weft dev fault postgres latency latency=800`.
- `weft explain WEFT1501` (and 1502–1504, 1601–1604) explains each rejection and its fix.

## Configuration reference

### `resilience` (package `resilience`)

| Key | Default | Meaning |
|---|---|---|
| `resilience.timeout` | `1s` | Server timeout for methods without a `weft.v1` timeout |
| `resilience.shedding.enabled` | `true` | Reject requests early when overloaded |
| `resilience.shedding.cpu_threshold` | `0.8` | CPU use (0 to 1 of the CPU limit) above which shedding may start |
| `resilience.shedding.window` | `5s` | History used to estimate throughput and latency |
| `resilience.shedding.cooldown` | `1s` | How long shedding continues after CPU falls below the threshold |
| `resilience.breaker.enabled` | `true` | Reject calls locally when a dependency is failing |
| `resilience.breaker.k` | `1.5` | Tolerance: throttle once requests exceed K × accepts; lower is more aggressive (minimum 1) |
| `resilience.breaker.window` | `10s` | History the breaker considers |
| `resilience.breaker.min_requests` | `20` | Requests in the window before the breaker may reject anything |
| `resilience.retry.max_attempts` | `3` | Attempts per call including the first; `1` disables retries |
| `resilience.retry.budget_ratio` | `0.2` | Retries may add at most this share of calls made in the last 10 s |
| `resilience.retry.min_per_second` | `10` | Retries always allowed per second |
| `resilience.retry.base_backoff` | `25ms` | Backoff before the first retry; doubles each attempt, full jitter |
| `resilience.retry.max_backoff` | `1s` | Upper bound on one backoff |

### `dependencies.<name>` (package `load`, `load.GuardConfig`)

| Key | Default | Meaning |
|---|---|---|
| `timeout` | `2s` | Timeout of one call |
| `max_concurrency` | `64` | Concurrent calls allowed (bulkhead); `0` = unlimited |
| `max_wait` | `100ms` | How long a call may wait for a free slot |
| `rate_limit` | `0` | Calls per second; `0` = unlimited |
| `burst` | `0` | Rate-limit burst; `0` = `max(1, rate_limit)` |
| `breaker` | `true` | Use a breaker (with `resilience.breaker` settings) |

### `rate_limit` (package `resilience/redisrate`; the section name is yours)

| Key | Default | Meaning |
|---|---|---|
| `rate` | `100` | Requests allowed per period for each key |
| `period` | `1s` | Period the rate applies to |
| `burst` | `100` | Requests a key may make at once after being idle |
| `prefix` | `weft:rate:` | Prefix of the Redis keys, so services sharing a Redis keep separate counters |
| `timeout` | `50ms` | Time allowed for the Redis call |
| `fail_open` | `true` | When Redis is unreachable, let requests through (`true`) or refuse them (`false`) |

---

[← 6. Observability](06-observability.md) · [Tutorial index](../tutorial.md) · Next: [8. Databases →](08-databases.md)
