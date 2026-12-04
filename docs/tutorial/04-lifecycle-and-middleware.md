# 4. App lifecycle, health and middleware

[← 3. APIs, transports and errors](03-api-and-transports.md) · [Tutorial index](../tutorial.md) · Next: [5. Request validation →](05-validation.md)

This chapter explains what happens between `go run` and Ctrl-C: how `weft.App` starts servers, decides when the service is ready, shuts down without dropping requests, and how every request flows through the middleware chain.

## 4.1 `weft.App` and `weft.Server`

Anything with `Start` and `Stop` is a server:

```go
type Server interface {
	Start(ctx context.Context) error // blocks until stopped or failed
	Stop(ctx context.Context) error  // makes Start return; finishes in-flight work before ctx is done
}
```

The HTTP, gRPC, admin and MCP servers are servers, and so are many things that are not network listeners: telemetry (`*weftotel.Telemetry`, which flushes on stop), the Postgres pool (closes on stop), `*pubsub.PubSub` (runs subscriptions), the outbox relay, job runners, the JWT verifier (key refresh) and the feature-flag client. You give them all to the App:

```go
app := weft.New(cfg.App,
	weft.Logger(logger),
	weft.Health(checker),
	weft.Warmup(pg.Warm, wgrpc.Warm(paymentsConn)),
	weft.Servers(tel, adminSrv, pg, ps, relay, grpcSrv, httpSrv),
)
return app.Run(ctx)
```

| Option | Meaning |
|---|---|
| `weft.Servers(s...)` | Servers to run. They start **together** and stop in **reverse** order |
| `weft.Warmup(w...)` | Warmers to run after the servers start and before the App reports ready |
| `weft.Health(checker)` | The health checker whose readiness the App controls; share it with the admin server |
| `weft.Logger(l)` | The App's logger (default: built from `app.log`) |
| `weft.Signals(sig...)` | Signals that trigger shutdown (default SIGINT and SIGTERM) |

`app.Shutdown()` stops a running App from code, as if it received SIGTERM.

### Ordering rule

Because servers stop in reverse order, **register what others depend on first**:

```
tel, adminSrv, <infrastructure: db pool, pubsub, relay, jobs>, grpcSrv, httpSrv, mcpSrv
└ stops last                                                  └ stops first ┘
```

The transports stop first (no new requests), then the infrastructure they used, and telemetry last, so everything recorded while draining is still exported.

## 4.2 The lifecycle, step by step

```
Run
 ├─ set the Go memory limit from the container (app.memory_limit_ratio)
 ├─ start every server concurrently
 ├─ wait until each listening server has bound its port
 ├─ run the warmers concurrently                   ┐ within app.warmup_timeout
 ├─ report READY  (/readyz → 200)                  ┘ (else WEFT1103, the App stops)
 │
 │   ... serving ...   until SIGTERM / SIGINT, ctx cancelled, app.Shutdown(), or a server fails
 │
 ├─ report NOT READY (/readyz → 503)
 ├─ wait app.drain_delay (skipped if a server or the warm-up failed)
 └─ stop servers in reverse order                   within app.stop_timeout (else WEFT1102)
```

Why each step exists:

- **Listening before ready.** A pod is never added to a load balancer before its ports accept connections.
- **Warm before ready.** The first real requests should not pay for opening database connections, dialling dependencies or filling caches. In Kubernetes the readiness probe only passes after warm-up, so a rollout never sends traffic to a cold pod.
- **Drain delay.** After a pod reports not-ready, endpoints and the mesh need a few seconds to stop routing to it. Serving during `drain_delay` avoids errors for requests already on their way. Keep `0s` locally; the generated Kubernetes workload sets `WEFT_APP_DRAIN_DELAY=5s`.
- **Bounded stop.** Each server finishes in-flight work until `stop_timeout`; the generated pod's `terminationGracePeriodSeconds` is `stop_timeout + drain_delay + 5s`, so Kubernetes never kills it first.

The log shows each step:

```
level=INFO msg="http server listening" addr=[::]:8080
level=INFO msg="app warm" warmers=0 took=619µs
level=INFO msg="app started" version=dev servers=4
level=INFO msg="shutting down"
level=INFO msg="app stopped"
```

## 4.3 Warmers

A warmer is `func(ctx context.Context) error`. Built-in ones:

| Warmer | From | Does |
|---|---|---|
| `pg.Warm` / `mysqlDB.Warm` | `data/postgres`, `data/mysql` | Opens `min_conns` connections |
| `wgrpc.Warm(conn)` | `transport/grpc` | Resolves and connects a client connection, retrying until ready |
| `cache.Warmer(listKeys)` | `cache` | Loads the hottest keys into the in-process tier |

Your own:

```go
weft.Warmup(func(ctx context.Context) error {
	return rates.Refresh(ctx)   // load exchange rates before serving
})
```

A failing warmer (or one that does not finish within `app.warmup_timeout`) stops the App with WEFT1103; in Kubernetes the pod restarts and is never sent traffic.

## 4.4 Health: liveness and readiness

The admin server (`:9091`) serves:

| Endpoint | Answers | Used by |
|---|---|---|
| `GET /livez` | Always 200 while the process runs | Kubernetes startup and liveness probes |
| `GET /readyz` | 200 `{"ready":true}` when the App is serving **and** every readiness check passes, else 503 with a JSON report | Kubernetes readiness probe |
| `GET /debug/pprof/...` | Go profiles (`admin.pprof`) | `go tool pprof`, `weft pgo pull` |
| `GET /openapi.json` | The service's OpenAPI document, if `adminSrv.OpenAPI(...)` was called | client generators |
| `GET /metrics` | Prometheus metrics, with `otel/prometheus` mounted | Prometheus |

Add readiness checks for dependencies **this replica alone** depends on:

```go
checker := health.New()
checker.AddCheck("postgres", pg.Check)   // a ping
adminSrv := admin.NewServer(cfg.Admin, checker, logger)
adminSrv.Handle("GET /debug/build", buildInfoHandler)   // add your own admin endpoints
```

Do **not** add a readiness check for something every replica shares and the service can survive without, such as the message broker, Redis or Temporal: when it fails, every replica would become not-ready at once and the whole service would disappear from the load balancer. The scaffold deliberately adds only Postgres.

## 4.5 The middleware chain

A handler, for every transport, has one shape, and middleware wraps it:

```go
type Handler func(ctx context.Context, req any) (any, error)
type Middleware func(Handler) Handler
```

The list you pass to `whttp.Middleware(...)`, `wgrpc.Middleware(...)`, `weftmcp.Middleware(...)` and `weftconnect.Middleware(...)` runs **first-to-last on the way in**. The scaffold's order, and the reason for it:

| # | Middleware | Why here |
|---|---|---|
| 1 | `tel.Middleware()` | Outermost, so every log line below carries the trace ID and every rejection is measured |
| 2 | `middleware.Recovery(logger)` | Turns panics anywhere below into `INTERNAL` (WEFT1203) and logs the stack |
| 3 | `middleware.Logging(logger)` | One line per request; sees every rejection below |
| 4 | `resilience.Server(...)` | Load shedding, rate and concurrency limits, timeouts: reject cheaply before any real work ([chapter 7](07-resilience.md)) |
| 5 | `authn.Middleware(...)` | Who is calling ([chapter 11](11-auth.md)) |
| — | `authz.Middleware(...)`, `limiter.Middleware(...)`, `flags.Middleware()` | Optional: authorization, cluster-wide rate limits, flag context; all need the caller from authn |
| 6 | `validate.Middleware(...)` | Request rules, after auth so anonymous callers learn nothing about the request shape ([chapter 5](05-validation.md)) |
|   | your handler | |

Build the chain **once** and share it between transports, so rate limits and concurrency limits count every request of the instance regardless of protocol. The chain itself adds no allocations (enforced by weft's `TestChainZeroAlloc`).

### Built-in middleware (`weft/middleware`)

| Function | Behaviour |
|---|---|
| `Recovery(logger)` | Panic → `INTERNAL` error, stack logged |
| `Logging(logger)` | Fields: `operation`, `kind` (http, grpc, mcp, connect_rpc), `code`, `duration`, `error`. Success at **debug**, client errors at **warn**, server faults at **error**, so production logs stay small |
| `Timeout(d)` | Bounds every request unless the caller's deadline is sooner. Scaffolded services use `resilience.Server` instead, which also applies per-method timeouts |
| `Defaults(logger, timeout)` | `Recovery`, `Logging`, `Timeout` in one call, for services that do not use `resilience` |

Set `app.log.level: debug` to see a line for successful requests too.

### Writing your own middleware

Read the operation, transport kind and headers with `transport.FromServerContext`:

```go
import "github.com/ritwikmitra/go-weft/transport"

// TenantHeader requires an x-tenant header and stores it in the context.
func TenantHeader() weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, ok := transport.FromServerContext(ctx)
			if !ok {
				return next(ctx, req)
			}
			tenant := tr.RequestHeader().Get("x-tenant")
			if tenant == "" {
				return nil, weft.NewError(weft.CodeInvalidArgument, "TENANT_REQUIRED", "x-tenant header is required")
			}
			tr.ReplyHeader().Set("x-tenant", tenant)
			return next(context.WithValue(ctx, tenantKey{}, tenant), req)
		}
	}
}
```

`Transporter` gives you `Kind()` (`transport.KindHTTP`, `KindGRPC`, `KindMCP`, `KindConnect`), `Operation()` (`"/orders.v1.OrdersService/GetOrder"`, or the route pattern for hand-written routes), `RequestHeader()` and `ReplyHeader()` (gRPC metadata for gRPC; header names are case-insensitive). HTTP requests also implement `transport.HTTPTransporter` with `Method()` and `Route()`.

`req` is the decoded request message (`*ordersv1.GetOrderRequest`), so middleware can inspect fields with a type switch or through protobuf reflection.

Add it to the list in `main.go` at the right position. `weft.Chain(a, b, c)` composes several middleware into one.

## 4.6 The Go memory limit

In a container with a memory limit, the App sets Go's soft memory limit (`GOMEMLIMIT`) to `app.memory_limit_ratio` (default 0.9) of the cgroup limit, so the garbage collector works harder before the kernel kills the process for using too much memory. It does nothing outside containers, when `GOMEMLIMIT` is already set, or when the ratio is 0. The limit comes from `deploy.resources.memory_limit` (chapter 17).

## Configuration reference

| Key | Default | Meaning |
|---|---|---|
| `app.stop_timeout` | `30s` | Maximum time for graceful shutdown |
| `app.drain_delay` | `0s` | Time between not-ready and stopping servers (`5s` in the generated workload) |
| `app.warmup_timeout` | `30s` | Maximum time from start to ready; `0` = no limit |
| `app.memory_limit_ratio` | `0.9` | Share of the container memory limit used as the Go memory limit |
| `admin.addr` | `:9091` | Admin listen address |
| `admin.pprof` | `true` | Serve `/debug/pprof/` |

---

[← 3. APIs, transports and errors](03-api-and-transports.md) · [Tutorial index](../tutorial.md) · Next: [5. Request validation →](05-validation.md)
