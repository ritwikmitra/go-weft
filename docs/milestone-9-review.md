# Milestone 9: review

> 2026-12-03 · weft at milestone 8 · measurements on an Apple M3 Pro, Go 1.27.1, darwin/arm64

Three parts: what earlier milestones left open (for us to decide), the open questions from §9 of [framework-preferences.md](../framework-preferences.md) that measurements now answer, and a comparison with go-zero, go-kratos and go-zero-looklook.

## 1. Open items to decide

Each row is something the preferences doc promises, or an earlier milestone deferred, that weft does not do yet. The recommendation is a starting point for discussion.

| # | Item | From | Recommendation |
|---|---|---|---|
| 1 | **Request validation** (protovalidate, rules in the proto) | §4.2 | **Do.** go-zero and kratos both validate requests; weft does not validate at all. Generate the check into the HTTP and gRPC handlers so it runs before the middleware's handler, and measure the CEL cost on the greeter example |
| 2 | **Authentication** (JWT and OIDC/JWKS, golang-jwt v5 and go-oidc v3) | §4.13 | **Do.** `weft/authz` decides what a caller may do but trusts a header for who the caller is. A `weft/authn` middleware that verifies a bearer token (JWKS with key rotation) and sets the subject closes that gap. The `auth:` scopes in `weft.v1.method` would build on it |
| 3 | `weft new --with` for the milestone 8 adapters (mysql, river, asynq, temporal, connect, zap/zerolog, authz) | milestone 8 | **Do some:** `mysql`, `river` and `connect` change the wiring the most. Leave the rest to the README snippets |
| 4 | Toxiproxy and hot reload (air) in `weft dev` | milestones 5, 6 | **Do Toxiproxy** (fault injection in front of Postgres/NATS/Redis exercises the breakers and leases locally). **Drop air:** `go run` restarts in about a second, and agents restart explicitly |
| 5 | benchstat gate in the generated CI and in weft's own CI | milestones 1, 6 | **Do for weft's own CI** (middleware chain, breaker, cache hit path, codecs): this is the "performance measured in CI" goal. For generated services, offer it as opt-in, since noisy shared runners cause false failures |
| 6 | `weft chaos` (Istio fault injection from the CLI) | §4.8 | **Defer.** Toxiproxy (item 4) covers local runs; mesh fault injection differs per provider now that there are three |
| 7 | OpenAPI from the protos (`protoc-gen-weft-docs`) | §4.2 | **Do.** Small: buf's `protoc-gen-openapiv2` already reads `google.api.http`; weft only needs to add it to `buf.gen.yaml` and serve it on the admin port |
| 8 | weft lint analyzers (no `context.Background` in handlers, typed slog attributes, no `http.DefaultClient`) | §4.15 | **Do later.** They are useful for agents too; they belong in the golangci-lint config `weft check` runs |
| 9 | k6 scripts per method, `weft bench` against a running service | §4.15 | **Defer.** `weft mcp`'s `bench` tool runs Go benchmarks; load tests need the deployed service and differ by team |
| 10 | Cache: zstd above 1 KiB, a span per tier, a `Warm(keys)` hook | milestone 5 | **Do the `Warm(keys)` hook** now that warm readiness exists (milestone 7 follow-up). zstd and spans when a service needs them |
| 11 | Cilium mutual authentication (SPIRE) | milestone 8 | **Defer.** Beta in Cilium 1.20, and its bundled SPIRE server did not start on kind. Re-test with the next Cilium minor |
| 12 | Linkerd issuer rotation | milestone 8 | **Do.** `weft platform install --mesh linkerd` creates an issuer valid for one year; add `weft platform rotate-issuer` before that matters |
| 13 | Tail sampling, SLO dashboards and burn-rate alerts | §4.7 | **Do the alerts** (generated from `deploy.rollout` thresholds, which already define the SLO). Tail sampling is collector config, documented, not generated |
| 14 | In-process cron (gocron v2) | §4.12 | **Drop.** River and asynq have periodic jobs that run once per cluster; an in-process cron runs once per replica, which is rarely what's wanted |
| 15 | Adapters listed in §3 and §4 but not built: chi, failsafe-go, gobreaker, redis_rate, prometheus client_golang, viper/koanf, OpenFeature, CloudEvents SDK, jwx, ristretto, testcontainers | §4 | **Drop from the plan** unless a service asks. Each is a thin wrapper a team can write; weft's core already covers the role (ServeMux, breaker, limiter, OTel metrics, config) |
| 16 | Multi-cluster, non-Kubernetes targets | §9 | **Keep out of scope** (a mesh is required) |

### Decisions and what was built

| # | Decision | Built |
|---|---|---|
| 1 | **Do** validation; then, to avoid CEL's 7 MiB, **generate checks for the common rules and add protovalidate automatically for the rest** | See "Validation" below |
| 2 | **Do, as an add-on**, with the most performant and feature-rich JWT library | `weft/authn` (core: middleware, `Verifier`, caller in the context) and `weft/authn/jwt` on jwx v3 (see below), `--with auth`. +2.0 MiB |
| 4 | **Do both:** Toxiproxy as an opt-in add-on, documented; keep hot reload | `weft dev up/run --toxiproxy`, `weft dev fault`, [docs/toxiproxy.md](toxiproxy.md); `weft dev run --watch` with air in `tools/air.mod` |
| 7 | **Do:** OpenAPI | OpenAPI 3.1 per service from `protoc-gen-weft-http`, served at `/openapi.json` on the admin port |
| 12 | **Do, with cert-manager** rotating the issuer | `weft platform install --mesh linkerd` installs cert-manager 1.21; a CA Issuer on the trust anchor renews a 48 h issuer daily. Verified on kind with a forced rotation |
| 13 | **Do:** burn-rate alerts | `deploy.alerts` → `deploy/gen/alerts/` (PrometheusRule), checked with `promtool test rules` |
| 15 | **Keep as add-ons:** CloudEvents, redis_rate, OpenFeature, testcontainers; Prometheus as a configurable add-on. **Drop:** chi, failsafe-go, gobreaker, viper/koanf, ristretto | `pubsub/cloudevents`, `resilience/redisrate`, `flags/openfeature`, `testing/containers`, `otel/prometheus` (`--with prometheus`, `prometheus.enabled`) |

**Validation.** Every scaffolded service validates requests against the `buf.validate` rules in its proto with `validate.Middleware(<Service>Validation)`:

- `weft gen` (protoc-gen-weft-http) generates plain Go checks for presence, `ignore`, string and bytes lengths, `const`, `pattern`, prefix, suffix and substring rules, `in` and `not_in`, every string and bytes format protovalidate checks natively (email, hostname, ip/ipv4/ipv6 and their prefix forms, uri, uri_ref, address, host_and_port, uuid, tuuid, ulid, HTTP header names and values; bytes ip and uuid, using protovalidate's own format code), every numeric range (including protovalidate's "outside the range" form), `finite`, bool, enum `defined_only`, list item counts, `unique` and item rules, map pair counts and key and value rules, required oneofs, and nested messages. A valid five-field request takes 50 ns with no allocations; protovalidate takes 487 ns and 5 allocations. An invalid one takes 210 ns against 1,633.
- A request type with any other rule (custom CEL, well-known types such as timestamps, `bytes.pattern`, `protobuf_fqn`, predefined rules), or holding a message with one, is checked by protovalidate. `weft gen` names it with the rule in `<Service>Validation.EngineMessages`, imports `weft/validate/protovalidate` in the generated plan, and adds the module to go.mod. It removes it again when no request needs it. `main.go` never changes. `validate_engine=off` (plugin option) makes such a rule a generation error; `=all` sends every message to protovalidate.
- go.mod changes only on those two transitions. Regenerating otherwise leaves go.mod and go.sum byte-identical, and the transitions write the same bytes on Go 1.26 and 1.27 (`scripts/gen-idempotence.sh`, in CI on both).
- Parity: protovalidate's conformance suite (v1.2.0) passes in full with exact messages: 2,872 cases, 1,536 through generated checks and 1,336 through protovalidate (string suite: 269 of 297 generated; bytes: 65 of 70) (`scripts/validate-conformance.sh`, in CI). The first run found 21 failures, all `IGNORE_ALWAYS` on list items and map entries, which were fixed.
- Size: hello is 18.2 MiB with validation (+0.5 MiB for the `buf.validate` option types its proto imports). A service whose rules need protovalidate adds 7 MiB.

**JWT library.** Verifying one token with an issuer, an audience and an expiry, on the same machine (ns per token, allocations):

| Algorithm | golang-jwt v5.4.0 | jwx v3.5.1 | go-jose v4.1.9 |
|---|---|---|---|
| RS256 | 26,896 (47) | 30,591 (139) | 29,106 (109) |
| ES256 | 43,841 (58) | 48,385 (160) | 46,153 (120) |
| EdDSA | 33,748 (36) | 37,007 (128) | 35,808 (98) |
| HS256 | 2,577 (42) | 5,307 (121) | 4,694 (104) |

golang-jwt is fastest: 10-15% on public-key signatures, where the cryptography dominates, and twice as fast on HS256. jwx has the most features: JWS, JWE, JWK, every algorithm, and a key-set cache that refreshes itself. golang-jwt needs a second library (go-oidc or keyfunc) for key sets. weft uses **jwx** and removes the speed difference where it matters with a cache of verified tokens: a token seen before costs a SHA-256 and a map lookup, **0.23 µs instead of 52 µs** (ES256, through the whole Verifier). Cached tokens stay accepted for at most `verified_cache_ttl` (1 m) and never past their `exp`.

**New dependencies, checked for maintenance:** protovalidate v1.4.1 (Nov 2026), jwx v3.5.1 (Dec 2026), client_golang v1.25.0 and the OTel Prometheus exporter v0.69.0 (Oct 2026), OpenFeature go-sdk v1.20.0 (Oct 2026), testcontainers-go v0.45.0 (Nov 2026), cert-manager v1.21.3 (Oct 2026), Toxiproxy 2.13.0 (Oct 2026), air v1.67.4 (Aug 2026). Two are old: **redis_rate v10.0.1 (April 2023)**, which is one Lua script on a current go-redis, and the CloudEvents SDK v2.16.2 (Sept 2025), which pulls in `json-iterator/go` (no release since 2021). air pulls in Hugo's modules, but only into `tools/air.mod`, never a service.

**Done after the milestone:** 5 (`scripts/bench-gate.sh` gates pull requests in weft's own CI) and 10 (`Cache.Warm` and `Cache.Warmer`; zstd and per-tier spans still wait for a service that needs them).

**Still open:** 3 (`--with` for more adapters), 6 (`weft chaos`), 8 (lint analyzers), 9 (k6), 11 (Cilium mutual authentication), 14 (in-process cron, dropped), 16 (out of scope). Possible next for validation: the rules' limits in the OpenAPI and MCP schemas.

## 2. Open questions answered

### `encoding/json/v2`

It is GA in Go 1.27: it builds without `GOEXPERIMENT`. weft supports the latest two Go releases, and Go 1.26 still needs the experiment flag, so the core can switch when Go 1.28 is released (February 2027) and 1.26 drops out. On a small struct, a marshal and unmarshal round trip took:

| Codec | ns/op | B/op | allocs |
|---|---|---|---|
| `encoding/json` (v1) | 934 | 593 | 10 |
| `encoding/json/v2` | 860 | 593 | 10 |
| sonic (`codec/sonic`) | 713 | 1,133 | 11 |

v2 is 8% faster than v1 at the same allocations; sonic is another 17% faster but allocates twice the bytes. **Decision:** switch to v2 with Go 1.28; keep sonic as an adapter, not a default.

### slog vs zap vs zerolog

One request line as `middleware.Logging` writes it (four typed attributes, one pre-set field), through `*slog.Logger` to `io.Discard`:

| Handler | ns/op | allocs |
|---|---|---|
| slog `JSONHandler` (`weft.NewLogger`) | 473 | 0 |
| zap (`log/zap`) | 553 | 1 |
| zerolog (`log/zerolog`) | 342 | 0 |
| any, below the level (a debug line in production) | 6.7 | 0 |

The first versions of both adapters allocated 4 and 12 times per line; writing attributes with each library's typed methods, and skipping group nesting when no group is open, removed that. **Decision:** keep slog's JSON handler as the default (no dependency, no allocation). zerolog is 28% faster per enabled line for services that log heavily; zap is for teams with existing zap sinks, not for speed.

### grpc-go vs connect-go

The same grpc-go client (64 goroutines over 4 connections, loopback h2c) called `grpc.health.v1.Health/Check` on each server for 5 s, three times:

| Server | requests/s | p50 | p99 |
|---|---|---|---|
| grpc-go | 271,000 | 187 µs | 912 µs |
| connect-go (gRPC protocol) | 119,000 | 474 µs | 1.28 ms |

grpc-go served 2.3× the requests. **Decision:** grpc-go stays the default; Connect is for browser clients and single-port setups (`transport/connect` mounts it on the HTTP server).

### vtprotobuf

`MarshalVT` + `UnmarshalVT` took 118 ns against 243 ns for `proto.Marshal` + `proto.Unmarshal` on a test message (2.1×). The project has not released since January 2024. **Decision:** keep it as an adapter: `codec/vtproto` depends only on the generated methods, not on the vtprotobuf module, and falls back to `proto.Marshal` for messages without them. Removing it means regenerating without the plugin.

### Still open

- **protovalidate cost:** 0.49 µs and 4 allocations a request for a message with length, email and range rules plus a CEL message rule. Fast enough; the cost was the 7 MiB CEL adds to the binary, which generated checks now avoid for the common rules (see §1, Validation).
- **NATS vs Kafka, Istio vs Linkerd vs Cilium latency, waypoint per namespace vs per service:** these need a multi-node cluster and a load generator outside it; kind on a laptop measures the laptop. They stay open until we have such a cluster.

## 3. Comparison with go-zero, go-kratos and go-zero-looklook

go-zero-looklook is an application built on go-zero (a travel booking system), not a framework, so it shows go-zero's stack in use.

### Binary size and dependencies

Each framework's own scaffold, built with `-trimpath -ldflags "-s -w"`. "Old" means the module's latest release is more than two years old (not always a problem: a finished library like xxhash does not need releases).

| Service | Serves | Size | Modules linked | Deprecated | Old |
|---|---|---|---|---|---|
| weft `weft new hello` | HTTP + gRPC + admin, OTLP traces, metrics and logs | **17.7 MiB** | 40 | 0 | 3, all through OpenTelemetry |
| weft `weft new greeter --with postgres,nats,redis,mcp` | the above + pgx, NATS, Redis, otter, MCP | 35.6 MiB | 58 | 0 | 9 |
| go-zero `goctl api new` | HTTP | 16.4 MiB | 43 | 1 (the OTel Zipkin exporter) | 10 (yaml.v2, beorn7/perks 2019, spaolacci/murmur3 2018, ...) |
| go-zero `goctl rpc new` | gRPC | **58.6 MiB** | 94 | 2 (`golang/protobuf`, the OTel Zipkin exporter) | 21 (gogo/protobuf, json-iterator, modern-go/concurrent 2018, ...) |
| go-kratos `kratos new` (kratos-layout) | HTTP + gRPC, no telemetry exporter | 20.9 MiB | 41 | 0 | 11 (gorilla/mux, `gopkg.in/yaml.v3` 2022, doublestar v1 2020, ...) |

- **weft's hello is smaller than kratos's** while linking three OTLP exporters that kratos-layout leaves out, and a fifth the size of go-zero's gRPC service, which links an etcd client and Kubernetes client-go for discovery even when it dials a fixed address. go-zero needs two such binaries for HTTP and gRPC.
- **kratos-layout did not compile as generated:** it pins grpc v1.81.1 with an x/net that no longer has `http2.TrailerPrefix`; it built after `go get google.golang.org/grpc@v1.85.0`.
- weft's adapters add little: `transport/connect` 2 modules, `log/zap` 2, `codec/sonic` 3, `cache/rueidis` 3, `cache/bloom` 4, `data/mysql` 6, `authz/openfga` 10, `jobs/asynq` 11, `jobs/river` 16, `authz/opa` 21, `jobs/temporal` 23; `authz/casbin` imports none (the service imports casbin itself).
- **Unmaintained modules weft pulls in**, all isolated in an adapter module: `jobs/temporal` (the Temporal SDK links `gogo/protobuf`, `golang/mock` and `facebookgo/clock`, all archived, and `robfig/cron` v1), `jobs/asynq` (`robfig/cron/v3`, 2020), `authz/opa` (`xeipuuv/gojsonpointer` 2019, `gojsonreference` 2018), and vtprotobuf through generated code. These are the libraries' own dependencies; there is no maintained alternative for Temporal or OPA.
- **go-zero-looklook** pins Go 1.22, go-zero v1.7.3 (latest v1.11.0), grpc v1.65 (latest v1.85), asynq v0.20 (v0.26), `golang-jwt/jwt/v4` (v5 is current) and `pkg/errors` (archived in 2021), with 92 indirect requirements. That is the cost of a stack wired by hand: nothing regenerates it.

### Features

| | weft | go-zero | go-kratos | go-zero-looklook |
|---|---|---|---|---|
| Contract | Protobuf + `google.api.http`, buf | `.api` DSL (HTTP) and protobuf (gRPC), goctl | Protobuf + `google.api.http` | goctl |
| HTTP | Generated `net/http` handlers on `ServeMux` | Own router (`rest`) | gorilla/mux | go-zero |
| gRPC, Connect | grpc-go; Connect and gRPC-Web adapter on the HTTP port | grpc-go (`zrpc`); `gateway` maps HTTP to gRPC | grpc-go | go-zero |
| One middleware for HTTP and gRPC | Yes (`weft.Middleware`, zero allocations, CI-checked) | Separate HTTP and gRPC chains | Yes (`middleware.Middleware`) | go-zero |
| Discovery | Kubernetes Services + the mesh | etcd, Kubernetes or direct | Registry: etcd, Consul, Nacos, Kubernetes (contrib) | go-zero |
| Mesh | Generated least-privilege policies, mTLS, waypoints and gateway for Istio ambient, Linkerd or Cilium; `weft platform install` | None | None | None |
| Breaker, shedding, rate limit | SRE breaker, CPU and in-flight shedding, limiter, retry budget; per method from proto options; per dependency (`weft/load`) | SRE breaker, adaptive shedding, limiters; per service in config | Breaker and BBR limiter middleware (aegis) | go-zero |
| Retries | Budgeted, idempotent methods only; mesh retries off | None built in (grpc-go's service config can add them) | None built in | go-zero |
| Cache | L1 + L2 with leases, XFetch, tombstones, stale-if-error, Bloom filter, invalidation broadcast; Redis, rueidis, NATS KV | Redis cache with singleflight and not-found placeholders, Bloom filter | None | go-zero cache |
| Data | pgx + sqlc + goose, MySQL; transactional outbox | sqlx (MySQL, Postgres), Mongo; goctl model generation | None in core | MySQL via go-zero, squirrel |
| Messaging and jobs | `weft/pubsub` (NATS, Kafka) with outbox and dead-lettering; River, asynq, Temporal adapters | go-queue (separate) | None in core | Kafka (go-queue), asynq |
| Authentication and authorization | JWT/OIDC with key-set refresh and a verified-token cache (`authn/jwt`); authorization middleware (casbin, OpenFGA, OPA) | JWT in `rest` | JWT middleware | JWT (v4) |
| Validation | `buf.validate` rules in the proto; generated checks, protovalidate only where needed; conformance-tested; one middleware for HTTP, gRPC and Connect | `validation` | `validate` middleware (PGV-style `Validate()`) | go-zero |
| API docs | OpenAPI 3.1 generated with the handlers, served on the admin port | Swagger from the `.api` DSL (goctl) | OpenAPI 3.0 via gnostic's protoc-gen-openapi (in kratos-layout's buf.gen.yaml) | goctl |
| Config | Typed defaults, JSON Schema, `--print-config effective`, unknown keys rejected | Typed defaults, config centre (etcd) | File and env, contrib sources | go-zero |
| Telemetry | OTLP traces, metrics and logs; RED metrics per method | OTel traces, Prometheus metrics | Tracing and metrics middleware | go-zero |
| Readiness | Ready only when warm (listeners bound, warmers done) | Health probe that services mark ready | None built in | go-zero |
| Errors | `WEFTxxxx` codes with cause and fix, `weft explain` | `errorx` | Reasons from proto enums | |
| Deployment | Generated Kubernetes manifests, ko images, plan/approve/apply, SLO-gated canaries (Argo Rollouts), KEDA, GitOps with Argo CD | goctl generates Dockerfiles and Kubernetes YAML | Dockerfile in the layout | docker-compose for the dependencies |
| AI agents | `weft mcp` (scaffold, gen, check, deploy plan, traces, logs, SLOs, audit log); service methods as MCP tools; generated `AGENTS.md` and skill | `mcp` package: MCP server on `rest` | `AGENTS.md` in the layout | |

**Where weft is ahead:** binary size and dependency health per feature, the mesh, deployment and canaries, burn-rate alerts, cache depth, one-place config with schema, local fault injection, the agent tooling. **Where it is behind:** service discovery outside Kubernetes (out of scope), and maturity: go-zero and kratos run in production at scale, weft does not yet. Validation and authentication, the two gaps this review found, are closed (see §1).

## 4. Suggested order

1. Validation (1) and authentication (2): the two gaps against go-zero and kratos.
2. benchstat in weft's CI (5) and OpenAPI (7): small, and they back claims made elsewhere.
3. Toxiproxy (4), `Warm(keys)` (10), Linkerd issuer rotation (12), burn-rate alerts (13).
4. Then milestone 10, the security review, which items 1 and 2 feed into.
