# weft

*Weave resilient services.* An opinionated Go microservice framework for people and AI agents, inspired by go-zero, go-kratos and go-zero-looklook. The design and library choices are in [framework-preferences.md](framework-preferences.md).

> Status: **milestone 4** (core, telemetry, resilience and load protection, mesh).

## Quickstart

Requires Go 1.26 or later. Nothing else: buf and the protoc plugins are installed per service with `go tool`.

```sh
go install github.com/ritwikmitra/go-weft/cmd/weft@latest

weft new orders --module github.com/you/orders   # scaffold, generate, build
cd orders
go run ./cmd/orders                              # HTTP :8080, gRPC :9090, admin :9091
curl localhost:8080/v1/hello/Ada                 # {"message":"Hello, Ada!"}
weft check                                       # gofmt, vet, gen drift, tests, lint
weft dev run                                     # same service + Grafana on :3000 (needs Docker or Podman)
weft platform install                            # Istio ambient + Gateway API in the current cluster (kubectl, helm)
kubectl apply -k deploy/gen/mesh                 # the service's namespace, Service, identity and policies
```

The new service is a standalone module that depends on the same weft release as the CLI (override with `--weft-version`). Its layout and workflow are described in its own `AGENTS.md`. `examples/hello` is a service generated this way.

## What's included

### Milestone 4: mesh

| Piece | Where | Notes |
|---|---|---|
| Platform install | `weft platform install\|status` | Gateway API CRDs v1.6.3, Istio 1.32.1 in ambient mode (Helm: base, istiod, cni, ztunnel) and a shared ingress Gateway, `istio-ingress/weft-gateway`. Safe to repeat; `--dry-run` prints the commands; `--context`, `--json` |
| Mesh retries off | `meshConfig.defaultHttpRetryPolicy.attempts: 0` | The application owns retries (`resilience`), so the gateway and waypoints do not retry; otherwise Istio retries twice |
| Mesh config | `mesh:` in `service.yaml` (`mesh.Config`) | `namespace`, `waypoint: auto\|always\|never`, `callers`, `gateway: {hosts, paths}`. Checked at startup and by `weft gen` |
| Generated resources | `weft gen` → `deploy/gen/mesh/` | Namespace (ambient), ServiceAccount, Service, PeerAuthentication `STRICT`, AuthorizationPolicy, waypoint, HTTPRoute, kustomization. `weft check` reports drift |
| Least privilege | `mesh.callers` | Only the listed services may call; everyone else is denied, also with no callers listed. Enforced by ztunnel, or by the waypoint for services behind one (the pods then accept only the waypoint and the gateway) |
| L7 balancing | `waypoint: auto` | Services that serve gRPC go through the namespace waypoint, which balances each request instead of each HTTP/2 connection |

Allowed callers are declared by the service being called, not taken from each caller's `dependencies:`. That way only the owning service decides who may call it, and a caller cannot turn another team's workload to deny-by-default. Verified on a kind cluster: allowed callers pass, others get `RBAC: access denied`, plaintext is refused, calling a pod directly does not bypass the waypoint, kubelet probes still work, and the gateway and waypoint carry no retry policy.

### Milestone 3: resilience and load protection

| Piece | Where | Notes |
|---|---|---|
| Proto options | `api/weft/v1/options.proto` | `option (weft.v1.method) = {timeout: "300ms", idempotent: true, rate_limit: 500, max_concurrency: 64, critical: false}`; `weft.v1.service` sets defaults. `weft gen` writes `<Service>Policies` and keeps the options file in sync with the CLI |
| Server protection | `resilience.Server` | One middleware for HTTP and gRPC: load shedding, per-method rate limit, concurrency limit and timeout. Rejections are typed errors (`LOAD_SHED`, `RATE_LIMITED`, `CONCURRENCY_LIMITED`) |
| Load shedding | `resilience/shed` | BBR-style (as in Kratos): sheds only when CPU is above 80% of the container limit and in-flight requests exceed throughput × latency; `critical` methods are never shed |
| Breaker | `resilience/breaker` | Google SRE adaptive throttle (go-zero/Kratos algorithm). Only dependency faults count; client errors and cancellations do not |
| Retries | `resilience/retry` | Idempotent methods only, on UNAVAILABLE, full-jitter backoff, retry budget (20% of recent calls + 10/s) |
| Client protection | `resilience.NewClient` + `wgrpc.Resilience` | Callee's declared timeouts, breaker and budgeted retries on outgoing gRPC calls |
| `weft/load` | `load.New`, `load.NewBatcher` | Per-key coalescing that survives caller cancellation, dataloader-style batching (1 ms / 100 keys), optional error memo, panic recovery |
| Dependency guards | `load.Guard`, `dependencies:` | Per dependency: timeout, bulkhead with bounded wait, rate limit, breaker, configured in `service.yaml` |

Telemetry records each error's reason (`weft.error.reason`), so shed, limited and breaker-rejected requests show up separately in metrics and traces.

### Milestone 2: telemetry

| Piece | Where | Notes |
|---|---|---|
| Traces | `otel` (own module) | One middleware for HTTP and gRPC: continues the caller's W3C trace context, server span per request named by route or RPC, server faults marked as errors. Parent-based sampling, 10% of new traces by default |
| RED metrics | `otel` | `http.server.request.duration` and `rpc.server.call.duration` histograms (semantic conventions) with `error.type`, plus exemplars linking buckets to traces. Go runtime metrics |
| Logs | `otel.LogHandler` | Adds `trace_id`/`span_id` to every slog line logged with a request context; exports logs over OTLP too |
| Export | `otel.Config` | OTLP over gRPC or HTTP. Off until `telemetry.endpoint` is set; incoming trace context still reaches logs. Bounded flush at shutdown (`flush_timeout`); an unreachable collector never fails requests or shutdown |
| Outgoing calls | `tel.GRPCClient()`, `tel.HTTPTransport()` | Client spans and propagation for grpc-go and `net/http` |
| Local stack | `weft dev up\|run\|status\|down` | `grafana/otel-lgtm` (Collector, Prometheus, Tempo, Loki, Pyroscope, Grafana) in one container; `weft dev run` runs the service with every request traced |

Probes skip the chain: gRPC health and reflection calls create no logs, spans or metrics. HTTP requests that fail to decode now run through the chain, so they are logged and counted.

### Milestone 1: core

| Piece | Where | Notes |
|---|---|---|
| App lifecycle | `weft.App` | Starts servers together, stops them in reverse order, readiness drain, stop timeout |
| One middleware model | `weft.Middleware`, `middleware/` | The same chain runs on HTTP and gRPC. Defaults: recovery, logging, timeout |
| One error model | `weft.Error` | Code + stable reason + metadata. JSON over HTTP; `google.rpc.Status` + `ErrorInfo` over gRPC |
| HTTP transport | `transport/http` | `net/http`, h2c, body limit, routes generated from `google.api.http` |
| gRPC transport | `transport/grpc` (own module) | grpc-go, health service, reflection, keepalive, error mapping, client helper |
| Config upfront | `config/` | Defaults in struct tags → YAML → `WEFT_*` env → `--set`. Unknown keys rejected. `--print-config defaults\|effective\|schema` |
| Health and admin | `health/`, `admin/` | `/livez`, `/readyz`, pprof on a separate port |
| Error catalog | `catalog/` | Every `WEFTxxxx` code has a cause and a fix; `weft explain` |
| HTTP codegen | `cmd/protoc-gen-weft-http` + `protohttp` | Path vars (incl. `{name=shelves/*}`, `**`), body `*`/field, query params, additional bindings |
| CLI | `cmd/weft` | `new`, `gen`, `check`, `explain`, `config`, `dev`, `version`; `--json` everywhere, never prompts |
| CI | `.github/workflows/ci.yml` | Tests on Go 1.26 and 1.27 with `-race`, lint, `weft check` on the example, binary size budget, benchmarks vs base |

## Modules

Unused features add nothing to your binary: each heavy dependency lives in its own module.

| Module | Depends on |
|---|---|
| `github.com/ritwikmitra/go-weft` (core) | standard library + `go.yaml.in/yaml/v3` + `golang.org/x/time` (rate limiter) |
| `.../protohttp` | core + `google.golang.org/protobuf` (also `weftpb`, the registered `weft.v1` options) |
| `.../transport/grpc` | core + `google.golang.org/grpc` |
| `.../otel` | core + OpenTelemetry SDK, OTLP exporters, otelslog, otelgrpc, otelhttp |
| `.../cmd/protoc-gen-weft-http` | protobuf + googleapis annotations (build tool only) |
| `.../cmd/weft` | core + cobra (CLI only, never linked into services) |

Generated services keep code-generation tools in `tools/go.mod` (protoc plugins) and `tools/buf.mod` (buf), run with `go tool -modfile=...`, so tool dependencies never touch the service's `go.mod`.

## Performance (Apple M-series, Go 1.27)

| Benchmark | Result |
|---|---|
| Middleware chain, 6 layers | 6.7 ns/op, **0 allocs** (enforced by `TestChainZeroAlloc`) |
| Default chain (recovery, logging, timeout) | 212 ns/op, 4 allocs (from `context.WithTimeout`) |
| HTTP route dispatch, no body | 258 ns/op, 7 allocs |
| Resilience middleware (shed + rate limit + concurrency + timeout) | 480 ns/op, 4 allocs (all from `context.WithTimeout`) |
| Shedder admit/done | 173 ns/op, 0 allocs |
| Telemetry middleware, trace not sampled | 540 ns/op, 4 allocs (span context, metric record) |
| Telemetry middleware, trace sampled | 950 ns/op, 8 allocs |
| `hello` binary, stripped | 18.4 MB: 14.0 MB core (weft adds ~1.4 MB over bare grpc-go + net/http) + 4.4 MB OpenTelemetry SDK and exporters (budget 20 MiB) |

## Developing weft

```sh
scripts/check-all.sh    # gofmt, vet, test -race in every module
scripts/lint-all.sh     # golangci-lint in every module
scripts/bench.sh        # benchmarks; compare runs with benchstat
scripts/size-budget.sh  # stripped example binary vs budget
```

Local development uses `go.work`, which points every module at your checkout; published modules carry no `replace` directives, so `go install ...@version` works. To try templates against your checkout:

```sh
go build -o bin/weft ./cmd/weft
bin/weft new demo --weft-replace .   # replace directives → this checkout
```

### Releasing

All modules are released together at one version:

```sh
scripts/release.sh v0.2.0
```

It tags the root module (`v0.2.0`), tidies the sub-modules against it, then tags each sub-module (`protohttp/v0.2.0`, `transport/grpc/v0.2.0`, `cmd/protoc-gen-weft-http/v0.2.0`, `cmd/weft/v0.2.0`).

## Not yet (later milestones)

`weft/cache`, NATS/Kafka, Postgres, Deployments and the rest of the Kubernetes manifests (milestone 6), `weft mcp`. See §8 of the preferences doc.
