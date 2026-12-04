# 15. Local development and testing

[← 14. MCP: tools for AI agents](14-mcp.md) · [Tutorial index](../tutorial.md) · Next: [16. Service mesh and the cluster platform →](16-mesh-and-platform.md)

**Commands:** `weft dev up | run | status | down | fault`, `weft check`, `weft explain`. **Package:** `weft/testing/containers` (separate module, tests only).

`weft dev` gives you, on your laptop, the same observability you get in production plus the infrastructure your service uses, in containers. It needs Docker or Podman.

## 15.1 `weft dev up`: the local stack

```sh
weft dev up
```

Starts:

| Container | Image | Ports | Started when |
|---|---|---|---|
| telemetry stack | `grafana/otel-lgtm` (Collector, Prometheus, Tempo, Loki, Pyroscope, Grafana) | Grafana `:3000` (anonymous admin), OTLP gRPC `:4317`, OTLP HTTP `:4318` | always |
| `weft-postgres` | `postgres:17-alpine` (user/password `postgres`) | `:5432` | `go.mod` uses `weft/data/postgres`; the service's database is created |
| `weft-nats` | `nats:2.12-alpine` (JetStream) | `:4222` | `weft/pubsub/nats` |
| `weft-kafka` | `apache/kafka:4.1.1` | `:9092` | `weft/pubsub/kafka` |
| `weft-valkey` | `valkey/valkey:8-alpine` | `:6379` | `weft/cache/redis` |
| `weft-toxiproxy` | `ghcr.io/shopify/toxiproxy:2.13.0` | dependency port + 20000 | `--toxiproxy` |

These are the addresses the default config already expects, so `go run ./cmd/orders` connects without any change. Ports are published on loopback only, and containers share a `weft-dev` network. `up` waits until each serves.

```sh
weft dev status          # what is running (add --json for scripts)
weft dev down            # stop and remove every container; their data is discarded
```

Global `weft dev` flags: `--runtime docker|podman` (default: whichever is installed), `--image` (telemetry image, default `grafana/otel-lgtm:0.41.2`), `--wait` (readiness wait, default `2m`).

## 15.2 `weft dev run`: run the service with telemetry

```sh
weft dev run                                   # stack + infrastructure if needed, then go run ./cmd/<service>
weft dev run -- --set app.log.level=debug      # service flags after --
weft dev run --cmd ./cmd/orders-worker         # when ./cmd has several commands
```

It sets `WEFT_TELEMETRY_ENDPOINT=localhost:4317` and `WEFT_TELEMETRY_SAMPLE_RATIO=1`, so every request is traced. Stop it with Ctrl-C; the stack keeps running for the next run.

In Grafana (`http://localhost:3000`) → Explore:

- **Tempo**: search by service name; each trace shows the HTTP/gRPC span, database and cache spans, and, for events, the publish, the outbox relay and the consumer in one trace.
- **Loki**: `{service_name="orders"}`; every line has a `trace_id` linking to Tempo.
- **Prometheus**: `http_server_request_duration_seconds_bucket`, `rpc_server_call_duration_seconds_bucket`, `weft_cache_events_total`, ...

### Hot reload

```sh
weft dev run --watch
```

Rebuilds and restarts the service when a `.go`, `.proto`, `.sql` or `.yaml` file changes, running `weft gen --code-only` first so proto and query changes regenerate `gen/`. It uses [air](https://github.com/air-verse/air), pinned into `tools/air.mod` on first use. About 6 s from save to serving on the greeter example.

## 15.3 Fault injection with Toxiproxy

```sh
weft dev run --toxiproxy            # dependencies reached through Toxiproxy
weft dev fault postgres latency latency=500 jitter=100
weft dev fault redis timeout
weft dev fault nats down
weft dev fault nats up
weft dev fault --clear
```

Toxiproxy sits between the service and Postgres (`:25432`), NATS (`:24222`) and Redis (`:26379`); `weft dev run --toxiproxy` points `WEFT_POSTGRES_URL`, `WEFT_NATS_URL` and `WEFT_REDIS_URL` at the proxies. Use it to watch timeouts, breakers, the cache's `stale_if_error` and the outbox behave as designed. Kafka is not proxied.

| `weft dev fault` flag | Default | Meaning |
|---|---|---|
| `--toxicity` | `1` | Share of connections the toxic applies to |
| `--upstream` | `false` | Apply to data the service sends instead of data it receives |
| `--clear` | `false` | Remove every fault |

Toxics: `latency`, `bandwidth`, `timeout`, `slow_close`, `reset_peer`, `limit_data`, `slicer`, plus `down`/`up`. [docs/toxiproxy.md](../toxiproxy.md) lists every toxic's attributes and the behaviour to expect for each fault.

## 15.4 `weft check` and `weft explain`

```sh
weft check                 # gofmt, vet, gen drift, test, lint
weft check --json          # {"ok": true, ...} or findings with rule, file, line, message, fix
weft check --skip lint,test
weft explain WEFT1504      # cause and fix of any code
weft explain               # list every code
```

Run `weft check` before every commit; the generated CI runs it too (without lint).

## 15.5 Unit tests

The scaffold's `handler_test.go` shows three levels; copy them for your methods.

**The handler alone** (fastest; no transports):

```go
s := handler.NewOrdersService(handler.Deps{})     // nil deps turn features off
_, err := s.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: "missing"})
if weft.CodeOf(err) != weft.CodeNotFound { t.Fatal(err) }
```

**Over HTTP** without opening a port:

```go
var cfg whttp.Config
_ = config.ApplyDefaults(&cfg)
srv := whttp.NewServer(cfg)
ordersv1.RegisterOrdersServiceHTTPServer(srv, handler.NewOrdersService(handler.Deps{}))
rec := httptest.NewRecorder()
srv.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/orders/o-1", nil))
```

**Over gRPC** with an in-memory listener (`bufconn`) and `wgrpc.Listener(lis)`, as in the scaffold; errors come back as `*weft.Error`.

To test **middleware** together with the handler (validation, auth), pass the same middleware to the test server: `whttp.NewServer(cfg, whttp.Middleware(validate.Middleware(ordersv1.OrdersServiceValidation)))`. To fake an authenticated caller, use `authn.NewContext(ctx, authn.Principal{Subject: "alice"})`. In-memory stand-ins: `pubsub.NewMemory()` (broker), `cache.NewMemory()` (L2).

Run with the race detector: `go test -race ./...`.

## 15.6 Integration tests with real infrastructure

`weft/testing/containers` gives a test a real server, with no setup beyond Docker:

```sh
go get github.com/ritwikmitra/go-weft/testing/containers
```

```go
import "github.com/ritwikmitra/go-weft/testing/containers"

func TestOrderFlow(t *testing.T) {
	pgURL := containers.Postgres(t)   // postgres:// URL
	natsURL := containers.NATS(t)     // nats:// URL with JetStream
	redisURL := containers.Redis(t)   // redis:// URL (Valkey)
	// ... build postgres.Config{URL: pgURL}, natsps.Config{URL: natsURL}, ...
}
```

| Function | Returns | Image | Variable that overrides it |
|---|---|---|---|
| `containers.Postgres(t)` | `postgres://` URL | `postgres:17-alpine` | `WEFT_TEST_POSTGRES_URL` |
| `containers.MySQL(t)` | go-sql-driver DSN | `mysql:8.4` | `WEFT_TEST_MYSQL_DSN` |
| `containers.Redis(t)` | `redis://` URL | `valkey/valkey:8-alpine` | `WEFT_TEST_REDIS_URL` |
| `containers.NATS(t)` | `nats://` URL | `nats:2.12-alpine` | `WEFT_TEST_NATS_URL` |
| `containers.Kafka(t)` | `host:port` | `apache/kafka:4.1.1` | `WEFT_TEST_KAFKA_BROKERS` |

- If the variable is set (CI services, or a `weft dev up` server), it is used and no container starts.
- Otherwise one container starts **per test binary**, shared by the package's tests, so each test must clean up the data it creates. Containers are removed when the test binary exits.
- Without the variable and without Docker, the test is **skipped**, not failed.

## 15.7 Benchmarks and profiles

```sh
go test -bench . -benchmem ./internal/handler     # ns/op and allocations
go tool pprof http://localhost:9091/debug/pprof/profile?seconds=30   # CPU profile of a running service
```

`weft pgo pull` turns production profiles into profile-guided optimisation (chapter 17).

---

[← 14. MCP: tools for AI agents](14-mcp.md) · [Tutorial index](../tutorial.md) · Next: [16. Service mesh and the cluster platform →](16-mesh-and-platform.md)
