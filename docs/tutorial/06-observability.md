# 6. Observability: traces, metrics and logs

[← 5. Request validation](05-validation.md) · [Tutorial index](../tutorial.md) · Next: [7. Resilience and load protection →](07-resilience.md)

**Packages:** `weft/otel` (separate module, in every service), `weft/otel/prometheus` (`--with prometheus`), `weft/log/zap`, `weft/log/zerolog` (optional loggers).

Every request gets a trace span, RED metrics (rate, errors, duration) and a log line with its trace ID, without any code in your handlers. Telemetry is [OpenTelemetry](https://opentelemetry.io/) exported over OTLP, so it works with any backend (Grafana Tempo/Loki/Prometheus/Mimir, Jaeger, Honeycomb, Datadog, ...).

## 6.1 See it in 30 seconds

```sh
weft dev run            # starts Grafana + collector in Docker/Podman, then runs the service with every request traced
curl localhost:8080/v1/orders/o-1
open http://localhost:3000   # Grafana (anonymous admin): Explore → Tempo, Loki or Prometheus
```

`weft dev run` sets `WEFT_TELEMETRY_ENDPOINT=localhost:4317` and `WEFT_TELEMETRY_SAMPLE_RATIO=1`. Chapter 15 covers the local stack in detail.

## 6.2 How it is wired

From the scaffolded `main.go`:

```go
base := weft.NewLogger(cfg.App.Log, os.Stdout).With("service", cfg.App.Name)
tel, err := weftotel.New(ctx, cfg.Telemetry, cfg.App, weftotel.WithLogger(base))
logger := slog.New(tel.LogHandler(base.Handler()))   // adds trace_id/span_id; exports logs
mw := []weft.Middleware{tel.Middleware(), ...}       // first in the chain
app := weft.New(cfg.App, weft.Servers(tel, ...))     // first server, so it stops (and flushes) last
```

- With **no** `telemetry.endpoint`, nothing is exported and no spans or metrics are recorded, but incoming trace context still reaches logs and outgoing calls. That is the default for `go run`.
- With an endpoint, each signal (`traces`, `metrics`, `logs`) is exported if its switch is on.
- An unreachable collector never fails requests or shutdown; the loss is logged at most once a minute (WEFT1401).
- `New` installs its providers as the OpenTelemetry globals, so any library instrumented with OpenTelemetry (database drivers, HTTP clients) reports into the same pipeline. `weftotel.WithoutGlobal()` turns that off.

## 6.3 What you get per request

**Spans.** One server span per request, named after the RPC (`orders.v1.OrdersService/GetOrder`) or HTTP route, continuing the caller's W3C `traceparent` and baggage. Only server faults (`Code.ServerFault()`, see chapter 3) mark a span as failed; a 404 does not. The span carries `weft.operation` and, for errors, `weft.error.reason`, so rejected requests (`LOAD_SHED`, `RATE_LIMITED`, `BREAKER_OPEN`, ...) are told apart.

**Metrics.** Histograms following the OpenTelemetry semantic conventions, with exemplars linking slow buckets to traces:

| Metric | Recorded for | Key attributes |
|---|---|---|
| `http.server.request.duration` | HTTP requests | `http.request.method`, `http.route`, `http.response.status_code`, `error.type` |
| `rpc.server.call.duration` | gRPC, Connect and MCP calls | `rpc.system`, `rpc.method`, `error.type` |
| `messaging.client.operation.duration` | each publish (chapter 9) | `messaging.system`, `messaging.destination.name` |
| `messaging.process.duration` | each consumed message (chapter 9) | `messaging.consumer.group.name`, `error.type` |
| `weft.cache.events` | cache hits, misses, stale serves, ... (chapter 10) | `weft.cache.name`, `weft.cache.event` |
| `weft.cache.load.duration` | cache source loads (chapter 10) | `weft.cache.name`, `error.type` |
| Go runtime metrics | GC, memory, goroutines (`telemetry.runtime_metrics`) | |

`error.type` is the weft code name (`NOT_FOUND`, `UNAVAILABLE`), which the generated SLO alerts and canary analysis use.

**Logs.** Every line logged with a request context gets `trace_id` and `span_id`. Always log with the context:

```go
logger.InfoContext(ctx, "order created", slog.String("order_id", o.GetId()))
slog.WarnContext(ctx, "cache invalidation failed", slog.String("error", err.Error()))
```

With `telemetry.logs` on, records also go to the collector (Loki), in addition to stdout.

**Resource attributes.** `service.name` (`app.name`), `service.version` (`app.version`), `service.instance.id` and `deployment.environment.name` (`telemetry.environment`). `OTEL_RESOURCE_ATTRIBUTES` adds more; the generated Kubernetes workload uses it to set the pod name and revision.

## 6.4 Sampling

`telemetry.sample_ratio` (default `0.1`) is the share of **new** traces recorded. A request whose caller already sampled its trace is always recorded (parent-based sampling), so a trace is never cut in half between services. Metrics and logs are not sampled. Set `1` locally (`weft dev run` does) or temporarily when debugging.

## 6.5 Outgoing calls

Continue the trace into the services you call:

```go
conn, err := wgrpc.NewClient("dns:///payments.payments.svc:9090", tel.GRPCClient())   // gRPC
client := &http.Client{Transport: tel.HTTPTransport(nil)}                              // net/http
```

Both create client spans and metrics and inject the trace context. Messages published through `weft/pubsub` carry it in their headers, so consumer spans join the publisher's trace, even when relayed later from an outbox.

## 6.6 Custom spans and metrics

Use the standard OpenTelemetry API; it reaches the providers weft installed:

```go
import "go.opentelemetry.io/otel"

var tracer = otel.Tracer("github.com/you/orders/internal/handler")
var meter = otel.Meter("github.com/you/orders/internal/handler")
var ordersCreated, _ = meter.Int64Counter("orders.created", metric.WithUnit("{order}"))

func (s *OrdersService) CreateOrder(ctx context.Context, req *ordersv1.CreateOrderRequest) (*ordersv1.Order, error) {
	ctx, span := tracer.Start(ctx, "price order")
	total := s.price(ctx, req)
	span.End()
	ordersCreated.Add(ctx, 1)
	// ...
}
```

Or use `tel.TracerProvider()` and `tel.MeterProvider()` directly. For a database tracer, `postgres.Open` accepts a `func(*pgxpool.Config)` to set `ConnConfig.Tracer` (for example otelpgx).

Tests can capture spans with `weftotel.WithSpanProcessor(...)` (an in-memory exporter) and metrics with `weftotel.WithMetricReader(...)`; both turn recording on without an endpoint.

## 6.7 In Kubernetes

Point the service at your OpenTelemetry Collector:

```yaml
telemetry:
  endpoint: otel-collector.observability:4317   # gRPC; or protocol: http and :4318
  environment: prod
```

`insecure: true` (the default) sends OTLP without TLS, which is right inside a mesh that already encrypts traffic. The canary analysis and burn-rate alerts (chapter 17) query the RED metrics, so metrics must reach the Prometheus named in `deploy.rollout.prometheus`.

## 6.8 Prometheus scrape endpoint (`otel/prometheus`)

For clusters whose Prometheus **scrapes pods** instead of receiving OTLP. `weft new --with prometheus` wires it; by hand:

```sh
go get github.com/ritwikmitra/go-weft/otel/prometheus
```

```go
import weftprom "github.com/ritwikmitra/go-weft/otel/prometheus"

// internal/conf: Prometheus weftprom.Config `yaml:"prometheus"`

prom, err := weftprom.New(cfg.Prometheus)
if err != nil {
	return err
}
tel, err := weftotel.New(ctx, cfg.Telemetry, cfg.App, weftotel.WithLogger(base), weftotel.WithMetricReader(prom.Reader()))
// ...
adminSrv := admin.NewServer(cfg.Admin, checker, logger)
prom.Mount(adminSrv)   // GET /metrics on the admin port
```

The same OpenTelemetry instruments feed a second reader, so OTLP export keeps working alongside. With `prometheus.enabled: false`, `Reader()` returns nil and `Mount` does nothing: turning the endpoint off is a config change. `prom.Handler()` returns the handler to serve elsewhere. It uses its own registry, so nothing registered in Go's default Prometheus registry leaks in. Adds about 0.4 MiB to the binary.

```sh
curl localhost:9091/metrics | grep http_server_request_duration
```

## 6.9 Choosing a logger backend (`log/zap`, `log/zerolog`)

Services always log through `*slog.Logger`. To write through zap or zerolog instead of the standard library's handler, replace one line:

```go
import weftzerolog "github.com/ritwikmitra/go-weft/log/zerolog"   // or weftzap "github.com/ritwikmitra/go-weft/log/zap"

base := weftzerolog.NewLogger(cfg.App.Log, os.Stdout).With("service", cfg.App.Name)   // instead of weft.NewLogger
```

Both honour `app.log.level` and `app.log.format` and name fields as `weft.NewLogger` does (`time`, `level`, `msg`), so log queries work either way. To reuse an existing setup: `slog.New(weftzap.NewHandler(existingZap.Core()))` or `slog.New(weftzerolog.NewHandler(existingZerolog))`. Measured per request line, zerolog is about 28% faster than slog's JSON handler and zap about 17% slower, which is why slog stays the default.

## Configuration reference

### `telemetry` (package `otel`)

| Key | Default | Meaning |
|---|---|---|
| `telemetry.endpoint` | `""` | OTLP collector: `host:port` for grpc, `host:port` or URL for http. Empty disables export. `weft dev` sets it |
| `telemetry.protocol` | `grpc` | `grpc` or `http` |
| `telemetry.insecure` | `true` | Send OTLP without TLS (the mesh provides mTLS) |
| `telemetry.sample_ratio` | `0.1` | Share of new traces to sample (0 to 1); caller-sampled traces are always sampled |
| `telemetry.traces` | `true` | Export traces |
| `telemetry.metrics` | `true` | Export metrics |
| `telemetry.logs` | `true` | Export logs (in addition to stdout) |
| `telemetry.runtime_metrics` | `true` | Export Go runtime metrics |
| `telemetry.metric_interval` | `15s` | How often metrics are exported |
| `telemetry.flush_timeout` | `5s` | Time allowed at shutdown to send buffered telemetry |
| `telemetry.environment` | `""` | `deployment.environment.name` resource attribute, e.g. `prod` |

### `prometheus` (package `otel/prometheus`)

| Key | Default | Meaning |
|---|---|---|
| `prometheus.enabled` | `true` | Serve metrics in the Prometheus format on the admin port |
| `prometheus.path` | `/metrics` | Path of the scrape endpoint |

### `app.log` (package `weft`)

| Key | Default | Meaning |
|---|---|---|
| `app.log.level` | `info` | `debug`, `info`, `warn`, `error` |
| `app.log.format` | `json` | `json` or `text` |

Related error codes: WEFT1401 (export failing), WEFT1402 (invalid telemetry config), WEFT1403 (local stack unavailable).

---

[← 5. Request validation](05-validation.md) · [Tutorial index](../tutorial.md) · Next: [7. Resilience and load protection →](07-resilience.md)
