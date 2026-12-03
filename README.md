# weft

*Weave resilient services.* An opinionated Go microservice framework for people and AI agents, inspired by go-zero, go-kratos and go-zero-looklook. The design and library choices are in [framework-preferences.md](framework-preferences.md).

> Status: **milestone 7** (core, telemetry, resilience and load protection, mesh, messaging and data, deployment, agent layer).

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
weft new greeter --with postgres,nats,redis,mcp  # + Postgres (sqlc, goose), NATS events via an outbox, a Redis-backed cache, MCP tools
claude mcp add weft -- weft mcp                  # weft's own tools for AI agents (also in each service's .mcp.json)
weft dev up                                      # Grafana + local Postgres, NATS, Valkey containers
weft platform install --with keda,rollouts       # Istio ambient + Gateway API (+ KEDA, Argo Rollouts) in the current cluster
weft deploy plan                                 # build the image with ko, diff against the cluster, print a digest
weft deploy apply --approve <digest>             # apply exactly that plan
```

The new service is a standalone module that depends on the same weft release as the CLI (override with `--weft-version`). Its layout and workflow are described in its own `AGENTS.md`. `examples/hello` is a service generated this way, and `examples/greeter` one generated `--with postgres,nats,redis,mcp`.

## What's included

### Milestone 7: agent layer

| Piece | Where | Notes |
|---|---|---|
| `weft mcp` | MCP server on stdio (official Go SDK v1.9.0) | Tools: `scaffold`, `gen`, `check`, `test`, `bench`, `explain`, `config`, `deploy_plan`, `platform_status`, and `traces`, `trace`, `logs`, `slo_status`, which query Tempo, Loki and Prometheus through Grafana (`--grafana`, default the `weft dev` stack). Build tools run this weft binary with `--json`, so they behave exactly like the CLI |
| Guardrails | `weft mcp` | Every call is appended to an audit log (`~/.config/weft/audit.jsonl`; a call whose entry cannot be written is reported to the agent as failed). There is no apply tool: `deploy_plan` returns a diff and digest for a person to approve. Service names and trace IDs are checked before they go into queries |
| Service tools | `option (weft.v1.method) = {mcp: true}` | `protoc-gen-weft-http` writes `<Service>MCPTools` with each tool's JSON input schema built from the request message and its comments, and the method comment as the description; `weft/mcp` (separate module) serves them over streamable HTTP at `mcp.addr` (`:9092`/mcp) through the same middleware as HTTP and gRPC (transport kind `mcp`), with errors as `{code, reason, message}`. Requests that are not JSON objects fail `weft gen` (WEFT1505) |
| Context | `weft new` | `AGENTS.md`, `CLAUDE.md` (imports it), `.mcp.json` (registers `weft mcp`) and a `weft-change` skill (`.claude/skills/`) describing the edit → gen → check → observe → plan workflow; `--with mcp` wires the service's tools |
| Mesh | `weft gen` | The MCP port is added to the Service, the container and the callers-only AuthorizationPolicy |

Verified with an MCP client over stdio against `weft mcp` (explain, check with findings, traces, trace, logs, slo_status on the local stack, rejected injection attempts, audit entries) and over streamable HTTP against a service generated `--with mcp`, whose tool calls appear in traces and RED metrics like other requests.

### Milestone 6: deployment

| Piece | Where | Notes |
|---|---|---|
| Deploy config | `deploy:` in `service.yaml` (`deploy.Config`) | Replicas and autoscaling bounds, resources, `secret_env`, `queues` (lag scaling), `rollout` (`rolling` or `canary` with steps, pause, thresholds compared with stable, latency percentile, and `analysis` timing: interval, window, failure limit, minimum requests, initial delay), `gitops` |
| Generated workload | `weft gen` → `deploy/gen/app/` | Deployment (or Argo Rollout), HPA (or KEDA ScaledObject), PodDisruptionBudget, the config as a hashed ConfigMap (a config change rolls the pods), probes on the admin port, non-root read-only container, grace period from `app.stop_timeout`; `deploy/gen/kustomization.yaml` covers mesh and app; `weft check` reports drift |
| Images | ko, `.ko.yaml` | No Dockerfile: distroless non-root base, amd64 and arm64, `-trimpath`; `default.pgo` is picked up automatically |
| Plan, then apply | `weft deploy plan\|apply` | `plan` builds and pushes (`--repo`, `KO_DOCKER_REPO`; `kind.local` for kind), runs `kubectl diff` and saves the resolved manifests under a digest; `apply --approve <digest>` applies exactly that plan, once, within an hour, to the context it was planned against |
| Canary | `rollout: {strategy: canary}` | Argo Rollouts with the Gateway API plugin shifts weights on the east-west HTTPRoute/GRPCRoute at the waypoint and on the gateway route; an AnalysisTemplate judges the canary's pods on their own requests (selected by pod-template hash through `target_info`) and compares them with stable's: it fails when the canary breaks `success_rate` and has more faults than stable by `max_error_increase`, or breaks `max_latency` at `latency_percentile` and is slower than stable by `max_latency_ratio`. Checks start after `initial_delay`, run every `interval` over the last `window`, skip windows under `min_requests` canary requests, and roll back after `failure_limit` + 1 failures |
| Queue autoscaling | `deploy.queues` | KEDA ScaledObject with CPU plus `nats-jetstream` or `kafka` lag triggers; the consumer name comes from `pubsub.ConsumerName` |
| GitOps | `weft deploy release`, `deploy.gitops` | Builds, pushes and pins the image digest in `deploy/release/kustomization.yaml`; generated CI (`.github/workflows/weft.yml`) runs `weft check`, `buf breaking`, `weft deploy release`, cosign keyless signing and opens a pull request; `deploy/gen/argocd/application.yaml` points Argo CD at `deploy/release` |
| PGO | `weft pgo pull --from <admin url>` | Records CPU profiles from running instances and merges them into `cmd/<svc>/default.pgo` |
| Memory limit | `app.memory_limit_ratio` (0.9) | The App sets the Go memory limit from the container's cgroup limit unless `GOMEMLIMIT` is set |
| Platform add-ons | `weft platform install --with keda,rollouts,argocd` | KEDA 2.21.1, Argo Rollouts 1.10 with the Gateway API plugin v0.18.0 (for the nodes' architecture), Argo CD; `weft platform status` lists them |

Verified on kind with Istio 1.32 ambient, KEDA 2.21 and Argo Rollouts 1.10. The first `weft deploy plan` lists every object as new (kubectl cannot diff into a namespace that does not exist yet). Plans of an unchanged service get the same digest, because ko builds are reproducible. A plan is refused when applied a second time. Healthy releases moved HTTP and gRPC traffic 20% → 50% → 100% at the waypoint with the analysis passing. A release whose handler returned INTERNAL was aborted at 20% about a minute later, and all traffic went back to stable. A canary failing 5% of its requests (a whole-service success rate of 99.1%, which the earlier whole-service check passed) was aborted at 20% about 100 s after apply. With pods that are slow for their first 8 s, a release with a warmer served 3,773 requests during the rollout with none over 0.5 s; without the warmer, 20 requests met a cold pod, and the analysis passed anyway, since the cold window was shorter than `initial_delay`. KEDA scaled a NATS consumer from 1 to 4 replicas within 10 s of a 300-message backlog, and back to 1 after the cooldown. The CPU triggers of the HPA and KEDA need metrics-server: managed clusters have it, kind does not. `weft deploy release` pushed to a registry and pinned the digest, and kustomize resolved it.

### Milestone 5: messaging and data

| Piece | Where | Notes |
|---|---|---|
| Pub/sub | `pubsub` (core) | `Publish`, `Subscribe(subject, group, handler)`; a `weft.Server`. CloudEvents `ce-*` headers, message IDs for deduplication, retries with doubling backoff, dead-letter subject `<subject>.dlq` after `max_deliveries` (or at once for `pubsub.Permanent`), panic recovery, handler timeout. Same behaviour on every broker; `pubsub.NewMemory()` for tests |
| NATS (default) | `pubsub/nats` | JetStream; creates the stream (and dead-letter subjects) at startup and again after a reconnect to a server that lost it; durable pull consumers, recreated if deleted; `Nats-Msg-Id` deduplication; `NewBroadcaster` for cache invalidation; `Unwrap()` → `jetstream.JetStream` |
| Kafka | `pubsub/kafka` | franz-go; creates topics; a failed message is retried in place, holding only its partition; offsets committed for handled records only; `Unwrap()` → `*kgo.Client` |
| Outbox | `outbox` (core) + `data/postgres` | `Enqueue` in the business transaction, `outbox.Relay` publishes in order (one relay at a time, by advisory lock) and keeps the message ID, so a crash causes a duplicate, never a loss |
| Postgres | `data/postgres` | pgx v5 pool from config, readiness check, goose migrations from `embed.FS` under an advisory lock, `Unwrap()` for sqlc |
| SQL code generation | `weft gen` | Runs sqlc when the service has `sqlc.yaml` (pinned in `tools/sqlc.mod`); `weft check` reports drift in `gen/db` |
| Cache | `cache` (core) | `cache.New(name, cfg, cache.Options{Source, L1, L2, Broadcast})`: per-key coalescing, distributed lease, stale-while-revalidate (`soft_ttl`), XFetch early refresh, TTL jitter, tombstones (`negative_ttl`), `stale_if_error`, L2 breaker and `l2_timeout`, `Invalidate` across replicas, `GetMany` with batching |
| Cache tiers | `cache/otter`, `cache/redis`, `cache/natskv` | otter v2 in process; Redis or Valkey (go-redis v9) with `SET NX PX` leases and Lua release; NATS KV with per-key TTL (nats-server 2.11+) |
| Telemetry | `tel.PubSub(driver)`, `tel.CacheObserver()` | Producer and consumer spans in one trace across the broker (also through the outbox), `messaging.*.duration` histograms, `weft.cache.events` and `weft.cache.load.duration` |
| Scaffolding | `weft new --with postgres,nats\|kafka,redis` | Config, wiring (`cmd/<svc>/wiring.go`), migrations, queries and an example flow: record a greeting, enqueue its event, consume it, serve the count through the cache |
| Local infrastructure | `weft dev up\|status\|down` | Starts Postgres 17, NATS 2.12, Kafka 4.1 or Valkey 8 for the weft modules in `go.mod`, waits until each serves, creates the service's database |

Verified with `examples/greeter` (two replicas) on Postgres 17, NATS 2.12 and Valkey 8, and the Kafka variant on Kafka 4.1. Counts stay consistent across replicas, and each event is handled once per group. While NATS is down, events wait in the outbox and are published when it returns, also when the new server has lost its streams. While Valkey is paused, requests still answer in about 250 ms from the database. One trace covers the HTTP request, the relayed publish and the handler. Redis and the broker are not readiness checks: every replica shares them, so failing readiness would take the whole service down.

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
| App lifecycle | `weft.App` | Starts servers together; reports ready only once they listen and the warmers (`weft.Warmup`: Postgres `min_conns`, `wgrpc.Warm` for dependencies, your own) are done within `app.warmup_timeout`; stops them in reverse order with a readiness drain and a stop timeout |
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
| `.../pubsub/nats` | core + `nats.go` |
| `.../pubsub/kafka` | core + `franz-go` |
| `.../data/postgres` | core + `pgx/v5` + `goose/v3` |
| `.../cache/otter` | core + `otter/v2` |
| `.../cache/redis` | core + `go-redis/v9` |
| `.../cache/natskv` | core + `nats.go` |
| `.../mcp` | core + `protobuf` + the MCP Go SDK |
| `.../cmd/protoc-gen-weft-http` | protobuf + googleapis annotations (build tool only) |
| `.../cmd/weft` | core + cobra (CLI only, never linked into services) |

The core packages `pubsub`, `outbox` and `cache` use only the standard library. Generated services keep code-generation tools in `tools/go.mod` (protoc plugins), `tools/buf.mod` (buf) and, with Postgres, `tools/sqlc.mod` (sqlc), run with `go tool -modfile=...`, so tool dependencies never touch the service's `go.mod`.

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
| `greeter` binary, stripped | 35.5 MB with pgx, goose, NATS, go-redis and otter; `hello` stays 18.4 MB because it imports none of them |

## Developing weft

```sh
scripts/check-all.sh    # gofmt, vet, test -race in every module
scripts/lint-all.sh     # golangci-lint in every module
scripts/bench.sh        # benchmarks; compare runs with benchstat
scripts/size-budget.sh  # stripped example binary vs budget
```

Adapter tests run against in-process servers (NATS, miniredis, kfake). The Postgres tests need a database: `WEFT_TEST_POSTGRES_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable` (CI starts one); `WEFT_TEST_REDIS_URL` and `WEFT_TEST_NATS_URL` run the Redis and NATS KV tests against real servers instead.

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

It tags the root module (`v0.2.0`), tidies the sub-modules against it, then tags each sub-module (`protohttp/v0.2.0`, `pubsub/nats/v0.2.0`, `cache/redis/v0.2.0`, ..., `cmd/weft/v0.2.0`).

## Not yet (later milestones)

Adapters (milestone 8): connect, zap/zerolog, sonic, vtproto, rueidis and Bloom-filter cache adapters, MySQL, Toxiproxy and hot reload in `weft dev`. See §8 of the preferences doc.
