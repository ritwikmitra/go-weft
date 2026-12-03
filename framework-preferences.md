# weft: Stack Preferences for a Go Microservice Framework (v2)

> Draft v2 · 2026-12-02 · Inspired by go-zero, go-kratos and go-zero-looklook

## 0. What changed from v1

| Topic | v1 | v2 |
|---|---|---|
| Service discovery | Kubernetes DNS, mesh optional | **A mesh is required and set up by `weft`: Istio ambient by default.** It handles discovery, mTLS, L7 load balancing and ingress. |
| Messaging | Kafka by default, NATS optional | **NATS JetStream by default.** Kafka (franz-go) is a supported adapter with the same API. |
| RPC transport | ConnectRPC + Vanguard | **grpc-go for gRPC and `net/http` for REST**, because they perform better. Connect is an adapter. |
| Library choice | My own judgement | **Checked against usage data** (pkg.go.dev "imported by" counts and latest release dates) and available benchmarks |
| Core | Mixed dependencies | **Standard library in the core; everything else is an adapter in its own Go module** |
| Config | Loaded at runtime | **Declared upfront:** every option has a default, a schema, and a command that prints the effective value |

---

## 1. Goals, in priority order

1. **Performance.** Low latency and few allocations on the request path. The framework's own overhead is measured in CI.
2. **No bloat.** A feature you don't import adds nothing to your binary or your `go.sum`.
3. **No missing features.** Every adapter exposes the underlying client, so you never lose a feature of the library you chose.
4. **Small learning curve.** If you know `net/http`, `context` and `log/slog`, you know most of `weft`.
5. **Defaults declared upfront.** Every option has a documented default. Nothing changes your configuration behind your back.
6. **Usable by people and AI agents alike.** The spec drives everything, `weft check` verifies everything, errors have stable codes, and `weft mcp` exposes the framework's operations.

---

## 2. How libraries were evaluated

For each feature area I compared the most popular Go libraries on four criteria:

- **Adoption:** the number of modules that import the package, from pkg.go.dev on **2026-12-02**. This counts only public, indexed modules, so treat it as a relative signal.
- **Maintenance:** the latest version and its release date, from `proxy.golang.org`.
- **Performance:** published benchmarks where they exist (see Sources). Several are vendor-run and marked as such.
- **Features you would lose:** what a choice would give up compared with the alternatives.

Rule: **the standard library (or `golang.org/x`) implementation goes in the core. Popular or faster libraries are adapters in their own modules.** Where no standard library option exists, the default is the best performer that is actively maintained, unless something else is much more widely adopted.

Legend: ✅ default · 🔌 adapter (separate module) · ⚠️ caveat

---

## 3. Modular architecture (keeping unused features out)

### 3.1 Module layout

```
github.com/ritwikmitra/go-weft                      ← CORE: standard library, golang.org/x/{sync,time}, go.yaml.in/yaml/v3
github.com/ritwikmitra/go-weft/transport/grpc       ← grpc-go
github.com/ritwikmitra/go-weft/protohttp            ← protobuf runtime for generated HTTP handlers
github.com/ritwikmitra/go-weft/transport/connect    ← connect-go (adapter)
github.com/ritwikmitra/go-weft/otel                 ← OpenTelemetry SDK + exporters
github.com/ritwikmitra/go-weft/pubsub/nats          ← nats.go (default broker)
github.com/ritwikmitra/go-weft/pubsub/kafka         ← franz-go
github.com/ritwikmitra/go-weft/data/postgres        ← pgx v5
github.com/ritwikmitra/go-weft/data/mysql           ← database/sql + go-sql-driver
github.com/ritwikmitra/go-weft/cache/otter          ← L1 in-process (otter v2)
github.com/ritwikmitra/go-weft/cache/redis          ← L2 + lease + invalidation (go-redis v9; Redis or Valkey)
github.com/ritwikmitra/go-weft/cache/rueidis        ← L2 with server-assisted client-side caching
github.com/ritwikmitra/go-weft/cache/natskv         ← L2 on NATS KV (no Redis needed)
github.com/ritwikmitra/go-weft/cache/bloom          ← cache-penetration filter (bits-and-blooms)
github.com/ritwikmitra/go-weft/codec/sonic          ← sonic JSON
github.com/ritwikmitra/go-weft/codec/vtproto        ← vtprotobuf
github.com/ritwikmitra/go-weft/jobs/river | asynq | temporal
github.com/ritwikmitra/go-weft/authz/casbin | openfga | opa
github.com/ritwikmitra/go-weft/log/zap | zerolog    ← slog handlers
github.com/ritwikmitra/go-weft/cmd/weft             ← CLI + MCP server (never linked into services)
github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http ← HTTP code generator (build tool only)
```

### 3.2 Rules that keep binaries small

1. **One Go module per heavy dependency.** You download and link only what you import. The core `go.mod` contains only the standard library, `golang.org/x/sync`, `golang.org/x/time` and the YAML parser (needed for upfront config; pure Go, no dependencies).
2. **No `init()` registration and no blank imports.** Features are wired with explicit options (`weft.WithPubSub(nats.New(cfg))`), so the linker can drop everything you don't use.
3. **No `reflect.Method`/`MethodByName` and no `text/template` at runtime in the core.** Both prevent the linker from removing unused methods.
4. **Code is generated only for what the spec declares.** No Kafka in `service.yaml` means no Kafka code in `gen/`.
5. **Bloat is measured.** CI tracks binary size and `go.sum` length for a reference "hello" service and fails if a budget is exceeded.

### 3.3 Not losing features

Every adapter implements a small `weft` interface **and** exposes the native client:

```go
type Unwrapper[T any] interface { Unwrap() T }

js := nats.From(app).Unwrap()      // *jetstream.JetStream: KV, object store, ordered consumers…
kc := kafka.From(app).Unwrap()     // *kgo.Client: transactions, manual partition assignment…
```

The `weft` interface covers the common 80% (and gets telemetry, resilience and config for free). For the rest, use the native client directly.

---

## 4. Stack choices

### 4.1 Language and runtime

| Concern | Choice | Notes |
|---|---|---|
| Go version | ✅ Latest two stable releases (currently **1.27.x and 1.26.x**) | Go 1.25+ sets `GOMAXPROCS` from the container's CPU limit, so `automaxprocs` isn't needed |
| `GOMEMLIMIT` | ✅ Set automatically by `weft` from the cgroup memory limit (default 90%) | Fewer GC-driven out-of-memory kills |
| PGO | ✅ `weft pgo pull` fetches production CPU profiles from Pyroscope into `default.pgo` | Usually a 2–14% CPU gain for no code change |

### 4.2 Contract and code generation

| Concern | Choice | Adoption (importers) / latest | Why |
|---|---|---|---|
| IDL | ✅ Protobuf (`google.golang.org/protobuf`) | 23,079 · v1.36.12 | Standard |
| Toolchain | ✅ `buf` (lint, breaking-change checks, generation) | n/a | Replaces raw protoc; breaking-change checks in CI |
| HTTP mapping | ✅ `google.api.http` annotations | n/a | Familiar from Kratos |
| Request validation | ✅ `buf.validate` rules in the proto; checks generated by `protoc-gen-weft-http` for the common rules, `protovalidate` (`buf.build/go/protovalidate`, 410 · v1.4.1) for the rest | n/a | Generated checks: no CEL, about 10× faster, +0.5 MiB. protovalidate (+7 MiB of CEL) is added by `weft gen` only for request types whose rules need it. Parity is enforced by protovalidate's conformance suite. PGV (1,562) is in maintenance mode |
| Fast proto codec | 🔌 `vtprotobuf` | 22 · v0.6.0 (**Jan 2024**) | 2–3x faster marshalling, but ⚠️ inactive since 2024. Kept as an optional codec only |
| `weft` options | ✅ `weft.method` / `weft.service` (timeout, idempotent, auth, SLO, cache, MCP exposure) | n/a | Behaviour declared next to the method |
| Generators | ✅ `protoc-gen-weft-{grpc,http,client,errors,mcp,docs}` written with `protogen` | n/a | The HTTP plugin follows the Kratos approach: generated `net/http` handlers, no proxy hop |
| OpenAPI | ✅ OpenAPI 3.1 generated by `protoc-gen-weft-http` (`openapi=true`), served at `/openapi.json` on the admin port | n/a | For consumers outside the proto ecosystem; describes exactly the routes the handlers serve |

### 4.3 Transport

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| gRPC | ✅ **grpc-go** | **87,092** · v1.85.0 | The most used option and the fastest in Go benchmarks (about 20k vs 16k RPS for Connect in one comparison). Its custom HTTP/2 transport beats `net/http`'s, and it supports xDS, keepalive tuning, buffer pools and health checks |
| HTTP/REST | ✅ **`net/http` + `http.ServeMux`** (standard library, with method and path patterns since Go 1.22) | std | Zero dependencies. Handlers are generated, so a third-party router adds nothing |
| Router adapters | 🔌 chi (17,260) | v5.5.0 | Only needed for hand-written routes. Any `net/http` middleware works as-is |
| Connect / gRPC-Web | 🔌 connect-go (2,224) + vanguard (50 ⚠️ young) | v1.21.1 / v0.5.0 | Browser clients and a single-port option. Slower than grpc-go |
| Not used | gin (80,811), echo, fiber/fasthttp, Hertz, Kitex | n/a | gin and echo add nothing over generated `net/http` handlers. fiber and Hertz aren't `net/http`-compatible, which would split the middleware ecosystem. Kitex is fast but Thrift-first and brings its own world |
| Ports | ✅ `:8080` HTTP, `:9090` gRPC, `:9091` admin (metrics, pprof, health) | n/a | Splitting ports avoids `cmux`, and grpc-go's `ServeHTTP` path is slower |
| Middleware | ✅ One `weft.Middleware` signature, adapted to grpc-go interceptors and `http.Handler` | n/a | Write it once, use it on both transports. No allocations in the chain |

### 4.4 Application core (standard library only)

| Concern | Core (std) | Adapters | Notes |
|---|---|---|---|
| Lifecycle | ✅ `weft.App`: `errgroup`, ordered start and stop, `SIGTERM`, a drain timed to the `preStop` hook | n/a | Borrowed from Kratos |
| Dependency injection | ✅ Explicit constructors; `weft gen` writes `gen/wire.go` | ✗ fx (3,083), wire (2,527, v0.7.0 Aug 2025) not used | No reflection or container, so less to learn |
| Logging | ✅ **`log/slog`** with a fast JSON handler, trace IDs, a PII allowlist, and typed `LogAttrs` on hot paths | 🔌 zap (46,751), zerolog (18,428) as slog handlers | zerolog and zap benchmark faster, but slog is close when typed attributes are used. Teams that need the last nanoseconds can swap in a handler with no code changes |
| JSON (non-proto) | ✅ `encoding/json` (moves to `encoding/json/v2` once it's GA ⚠️ still marked experimental in tip docs) | 🔌 sonic (1,632; fastest on amd64/arm64), goccy/go-json (2,636) | Behind a `codec.JSON` interface |
| Proto JSON | ✅ `protojson` | n/a | Required for correct REST transcoding. ⚠️ Known to be slow; vtprotobuf JSON is a possible later option |
| Errors | ✅ Reasons as proto enums → `weft.Error`, mapped to HTTP status and `google.rpc.Status`, with a stable `WEFTxxxx` code and `weft explain` | n/a | One error model |
| Health | ✅ `/livez`, `/readyz`, and the gRPC health protocol | n/a | Wired to the Kubernetes probes |

### 4.5 Configuration (declared upfront, with defaults)

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| Loader | ✅ `weft/config` in the core: defaults from struct tags → `service.yaml` → env (`WEFT_…`) → flags | std + YAML | Each layer is shown by `weft config print --effective --source` |
| YAML parser | ✅ `go.yaml.in/yaml/v3` | 1,658 · v3.0.6 (Oct 2026) | The YAML organisation's maintained continuation of `gopkg.in/yaml.v3` (42,641, **unchanged since 2022**) |
| Validation | ✅ `go-playground/validator` v10 at startup only | 22,871 · v10.30.6 | Most widely used and familiar; reflection only at boot. Fails fast with `WEFT` codes |
| Schema | ✅ JSON Schema generated for `service.yaml` and `weft.yaml` | n/a | Editor autocompletion; agents validate before running |
| Dynamic sources | 🔌 viper (65,655), koanf (1,353), NATS KV | n/a | For teams that need remote or hot-reloaded config |
| Feature flags | 🔌 OpenFeature (167) + flagd | v1.20.0 | Vendor-neutral |

Every key is listed with its default by `weft config defaults`:

```yaml
# service.yaml: every value shown here is the default unless you change it
name: orders
transport:
  http: { addr: ":8080", read_timeout: 5s, write_timeout: 10s, max_body: 4MiB }
  grpc: { addr: ":9090", max_recv_msg: 4MiB, keepalive: 30s }
resilience:
  timeout: 1s              # overridable per method in proto
  retry: { budget: 0.1, max_attempts: 3, only_idempotent: true }
  breaker: { algorithm: sre, k: 1.5 }
  shedding: { enabled: true, cpu_threshold: 0.9 }
telemetry: { exporter: otlp, sample_ratio: 0.1, log_level: info }
dependencies:              # weft/load guard per dependency (core)
  fx-api: { timeout: 800ms, max_concurrency: 50, rate: 100/s, breaker: sre }
caches:                    # only if you import weft/cache; tiers are wired in code
  users:
    ttl: 10m               # valid this long; L2 keeps it ttl + stale_if_error
    soft_ttl: 8m           # serve stale + refresh in background after this
    stale_if_error: 30m
    negative_ttl: 30s
    jitter: 0.1
    lease: 2s
    early_refresh: xfetch  # xfetch | none
    l2_timeout: 250ms      # a slow L2 counts as a miss and trips its breaker
    version: 1             # bump to invalidate the whole cache
    l1: { max_entries: 10000, ttl: 30s }
pubsub: { driver: nats, max_deliveries: 5, backoff: 1s, max_backoff: 1m, dead_letter: .dlq }   # nats | kafka
mesh: { provider: istio-ambient, waypoint: auto, callers: [], gateway: { hosts: [] } }
```

### 4.6 Service mesh and discovery (set up by `weft`)

| Concern | Choice | Why |
|---|---|---|
| Mesh | ✅ **Istio ambient mode** | Apache-2.0, CNCF graduated, and no sidecars (ztunnel per node). In an independent mTLS benchmark it added **~8% latency, vs 33% for Linkerd and 99% for Cilium**. Stable releases are free |
| Adapters | 🔌 Linkerd, 🔌 Cilium mesh | Linkerd won Buoyant's own (vendor) gRPC load-balancing benchmark, but ⚠️ since 2.15 stable builds come only through Buoyant Enterprise, free only for organisations under 50 employees. Cilium fits teams already on the Cilium CNI |
| Discovery | ✅ Kubernetes Services plus the mesh. A client dials `orders.<ns>.svc:9090` | No etcd or Consul; the same code works in `weft dev` through compose DNS |
| L7 / gRPC load balancing | ✅ `weft` creates a **waypoint** for namespaces whose services use gRPC | ⚠️ ztunnel is L4 only; per-request balancing of long-lived HTTP/2 connections needs a waypoint |
| Install | ✅ `weft platform install` installs a pinned Istio ambient profile, labels namespaces, and sets up Gateway API CRDs | Works out of the box |
| Policy from the spec | ✅ Generated `AuthorizationPolicy` (who may call whom, from the callee's `mesh.callers`), `PeerAuthentication STRICT` | mTLS and least-privilege by default; the owner of a service decides who may call it |
| Division of work | ✅ **The application owns timeouts, retries and circuit breakers** (it knows which methods are idempotent). **The mesh owns mTLS, discovery, load balancing and traffic shifting.** Generated config turns off mesh-level retries | Avoids multiplied retries (app × mesh). ⚠️ Istio retries by default unless told not to |
| Ingress | ✅ Istio's Gateway API implementation | One less component than a separate Envoy Gateway or nginx |

### 4.7 MLT: metrics, logs, traces (and profiles)

| Concern | Choice | Adoption / latest | Notes |
|---|---|---|---|
| Instrumentation | ✅ OpenTelemetry Go (`weft/otel` module) | 13,498 · v1.47.0 | Semantic conventions enforced by lint |
| Metrics | ✅ OTel metrics (OTLP); RED metrics per method, attached to traces as exemplars | n/a | 🔌 `prometheus/client_golang` (38,448) for Prometheus-only setups |
| Log bridge | ✅ `otelslog` | 590 · v0.21.0 | Logs correlated with traces |
| Mesh telemetry | ✅ ztunnel and waypoint metrics, scraped too | n/a | Network-level view to go with the application view |
| Backend | ✅ OTel Collector → Prometheus/Mimir, Tempo, Loki, Pyroscope; Grafana | n/a | Dashboards and burn-rate alerts generated from SLO annotations |
| Local | ✅ `grafana/otel-lgtm` in `weft dev` | n/a | One container |
| Sampling | ✅ Parent-based, 10% head sampling by default; tail sampling in the Collector to keep errors and slow traces | n/a | Keeps telemetry overhead bounded |

### 4.8 Resilience

| Concern | Core (std) | Adapters | Notes |
|---|---|---|---|
| Circuit breaker | ✅ SRE adaptive throttle (a port of the go-zero/Kratos `aegis` algorithm; aegis itself is unmaintained, last release 2023) | 🔌 sony/gobreaker v2 (most used breaker: v1 1,080, v2 210) | No half-open state to tune |
| Load shedding | ✅ BBR-style shedding on CPU and in-flight requests, aware of the cgroup CPU limit; `shed_reason` metric | n/a | Keeps go-zero's protection without the unexplained 503s |
| Rate limiting | ✅ `golang.org/x/time/rate` (13,253) | 🔌 `redis_rate` (163, ⚠️ last release 2023) for distributed limits | n/a |
| Retry | ✅ Own implementation: jittered backoff, a retry budget, idempotent methods only | 🔌 cenkalti/backoff v5 | No dependency on the hot path |
| Full policy set | n/a | 🔌 **failsafe-go** (53 · v0.9.8, active): hedging, bulkheads, adaptive concurrency limits, fallbacks | Use it when you need more than the core provides |
| Deduplication | ✅ `golang.org/x/sync/singleflight` | n/a | Cache stampede protection |
| Fault injection | ✅ Istio fault injection (from `weft chaos`) plus Toxiproxy in `weft dev` | n/a | Tests the defaults |

### 4.9 Messaging: NATS by default, Kafka available

One `weft/pubsub` interface (Publish, Subscribe with ack/nak, headers, dedup ID). Both adapters give equal telemetry, retries and dead-letter handling.

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| **Default** | ✅ **NATS JetStream** (`nats.go` + `jetstream`) | **5,798** · v1.56.0 (Nov 2026) | A single lightweight binary. Persistence, request-reply, **KV and object store** (usable for config, locks and flags), and `Nats-Msg-Id` deduplication for exactly-once publishing. Much simpler to operate than Kafka |
| Kafka | 🔌 **franz-go** | 712 · v1.22.4 (Dec 2026) | Benchmarks (mostly from its author) show it fastest; supports the full protocol, transactions and recent KIPs, and is pure Go |
| Kafka alternatives considered | sarama (2,112; slower), confluent-kafka-go (699; ⚠️ cgo), segmentio/kafka-go (3,810; fewer features) | n/a | Sarama is more widely used, but franz-go wins on performance and features |
| Testing | ✅ In-memory driver in the core | std | Fast unit tests |
| Envelope | ✅ CloudEvents headers, proto payloads | n/a | 🔌 `cloudevents/sdk-go` (676) for interop |
| Outbox | ✅ `weft/outbox`: table → relay → broker, deduplicated by message ID | n/a | No dual writes |
| Autoscaling | ✅ KEDA with the NATS JetStream or Kafka lag scaler | n/a | Generated from `service.yaml` |
| Considered, not used | Watermill (647) | n/a | A good abstraction, but an extra layer on the hot path; `weft/pubsub` is thinner |

⚠️ Published NATS vs Kafka benchmarks are mostly vendor-run or anecdotal. `weft bench pubsub` should run both on your own hardware.

### 4.10 Data

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| Postgres driver | ✅ **pgx v5** (native pool) | 12,108 · v5.13.0 | Faster than `database/sql`; supports COPY, LISTEN/NOTIFY and batching |
| MySQL | 🔌 `database/sql` + go-sql-driver (44,141) | v1.11.0 | Uses the standard library interface |
| Queries | ✅ **sqlc** (code generation) | n/a | No reflection, type-safe, fastest |
| ORMs | 🔌 GORM (44,668), ent (1,792), bun (1,366) | n/a | `weft` only manages pool lifecycle, health and telemetry, so any of them plugs in |
| Migrations | ✅ **goose** | 3,081 · v3.30.2 | Go migrations, `embed.FS` support, no "dirty state" lockups. golang-migrate (7,545) is more widely used but has that failure mode |
| Caching | See §4.11 | n/a | n/a |

### 4.11 Caching and load protection

**Two layers:**

- **Load protection is core.** Package `weft/load` uses only the standard library. It protects *any* expensive call (database, external API, another service), with or without a cache.
- **Caching is an add-on.** Package `weft/cache` holds the logic and uses only the standard library. It lives in the core module, so if you don't import it, it isn't in your binary. Storage backends are separate modules you add when needed.

#### `weft/load` (core): protection with or without a cache

| Mechanism | Problem it solves | Detail |
|---|---|---|
| **Per-key coalescing** (generic singleflight) | Many concurrent requests for the same key all hit the source | The loader runs with `context.WithoutCancel` plus its own timeout, so one caller cancelling doesn't fail everyone else. Each waiter can still give up on its own deadline. Panics are recovered. A cleaner alternative to `x/sync/singleflight` |
| **Batching** (dataloader-style) | N+1 queries; chatty calls to external APIs | Collects keys over a window (default 1 ms, max 100 keys) into one `BulkLoader` call |
| **Per-dependency guard** | A slow source overwhelmed by requests that miss the cache | Timeout, concurrency limit (bulkhead), rate limit and breaker from §4.8, configured per dependency in `service.yaml` |
| **Short error memo** (opt-in) | Every request retrying a source that is already failing | Caches an error for a short time (for example 500 ms) |

```go
getRate := load.New(fx.GetRate,                 // func(ctx, Currency) (Rate, error)
    load.Dependency("fx-api"),                  // timeout, bulkhead, limiter, breaker from config
    load.Batch(fx.GetRates, time.Millisecond),  // optional
)
```

#### `weft/cache` (add-on): tiered read-through cache

```go
c := cfg.Caches.Get("users")                    // policy from service.yaml → caches.users
users, err := cache.New("users", c, cache.Options[UserID, *User]{
    Source: q.GetUser, BulkSource: q.GetUsers,  // one of the two
    L1: otter.New[*User](c.L1.MaxEntries), L2: rdb, Broadcast: natsps.NewBroadcaster(nc),
})
u, err := users.Get(ctx, id)        // or GetMany(ctx, ids)
users.Invalidate(ctx, id)           // after a write
```

**How `Get` works:**

1. **L1 has a fresh value:** return it.
2. **L1 value has passed its soft TTL:** return the stale value now, and start one background refresh (coalesced).
3. **L1 value is close to expiry:** refresh early with a probability that increases as expiry approaches (**XFetch**), so popular keys never all expire at once.
4. **L1 miss:** coalesce the request, then check L2. On an L2 hit, fill L1 and return.
5. **L2 miss:** take a **distributed lease** (`SET k:lease token NX PX 2s`). The replica that gets it loads from the source through the dependency guard, writes L2 with a jittered TTL, and releases the lease (compare-and-delete in Lua). The other replicas wait for L2 to be filled, returning a stale value if they have one, and load it themselves only if the lease expires. *The lease improves performance; correctness never depends on it.*
6. **The record doesn't exist:** store a **tombstone** for the negative TTL. 🔌 A Bloom filter can reject unknown keys before they reach L2.
7. **The source fails:** return a stale value if it is still within `stale_if_error`; otherwise return a typed `WEFT` error.
8. **L2 is unreachable:** a breaker skips L2. Then L1, coalescing and the bulkhead protect the database.

**Stampede scenarios and what handles them:**

| Scenario | Handled by |
|---|---|
| A popular key expires and every request hits the database | Coalescing in each process, a lease across replicas, stale-while-revalidate, XFetch |
| Many keys written together expire together | TTL jitter (default ±10%) |
| Requests for records that don't exist (penetration) | Tombstones, plus an optional Bloom filter |
| The cache cluster goes down (avalanche) | L1 keeps serving, the L2 breaker opens, the bulkhead and load shedder protect the database |
| Cold start after a deploy | Optional `Warm(keys)` hook; rolling deploys keep L2 warm |
| An external API is slow or rate-limited | Dependency guard, stale-if-error, batching |

**Invalidation:**
- **Write path:** write to the database, then call `Invalidate`, which deletes from L2, drops the local L1 entry, and broadcasts on NATS `weft.cache.inval.<name>` so other replicas drop theirs.
- **Guaranteed delivery:** for writes that must invalidate, publish the invalidation through the outbox (§4.9).
- **Bulk invalidation:** keys are versioned (`users:v3:<id>`); bump the version to invalidate a whole namespace.
- **Safety net:** a short L1 TTL by default (30 s) bounds how stale any replica can be.
- **rueidis adapter:** server-assisted client-side caching (RESP3 tracking) replaces both L1 and the broadcast.

**Observability:** metrics for hit, miss, stale-served, coalesced, lease-waited, early-refresh, tombstone, and load latency per cache. Spans for each tier. `redisotel` on the L2 client.

#### Library choices

| Role | Choice | Adoption / latest | Notes |
|---|---|---|---|
| Coalescing | ✅ Own generic implementation in `weft/load` | std | `x/sync/singleflight` (4,930) is the reference, but it isn't generic and its waiters share the first caller's context |
| L1 | 🔌 **otter v2** (default) | 107 · v2.4.0 (Oct 2026) | Fastest; built-in loading, bulk loading and refresh-ahead (`RefreshCalculator`) |
| L1 alternatives | 🔌 ristretto (271), ttlcache (501); bigcache/freecache (375/604) for large values without GC pressure | n/a | ✗ `patrickmn/go-cache` (5,729) has had no release since 2017 |
| L2 | 🔌 **go-redis v9** (default) | 16,692 · v9.24.1 | Redis or Valkey; the lease is built in (no Redlock needed) |
| L2 with client-side caching | 🔌 rueidis / valkey-go | ≈335 · v1.0.80 | Fastest option for read-heavy workloads |
| L2 without Redis | 🔌 NATS KV | n/a | Reuses the default broker. ⚠️ Benchmark it; it isn't a dedicated cache |
| Locks (reference) | bsm/redislock (525), redsync (640) | n/a | Not needed: a lease is a hint, not a mutex |
| Codec | ✅ proto (🔌 vtproto) for proto values, JSON otherwise; zstd (`klauspost/compress`, 3,691) above 1 KiB | n/a | ✗ msgpack v5 (no release since 2023) |
| Penetration filter | 🔌 bits-and-blooms/bloom v3 | 267 · v3.7.2 | Optional |
| Prior art | sturdyc (26, active) for coalescing, early refresh and batching; go-zero cache for tombstones and expiry jitter; Facebook's memcache leases | n/a | Ideas borrowed; no dependency |

### 4.12 Jobs and workflows

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| In-process cron | ✅ gocron v2 | 645 · v2.23.2 | robfig/cron (6,557) has had no release since 2020 |
| Durable jobs | 🔌 **River** (Postgres) | 216 · v0.51.2 | Enqueued in the same transaction as business writes |
| Durable jobs (Redis) | 🔌 asynq | 1,284 · v0.26.0 | For teams on Redis (the looklook pattern) |
| Workflows and sagas | 🔌 Temporal | 796 · v1.52.0 | Replaces DTM (client last released 2023) |

### 4.13 Security

| Concern | Choice | Adoption / latest | Notes |
|---|---|---|---|
| mTLS | ✅ Provided by the mesh (§4.6) | n/a | Nothing to do in application code |
| JWT, OIDC, JWKS | 🔌 `weft/authn/jwt` on lestrrat-go/jwx v3 | 213 · v3.5.1 | Chosen in milestone 9: JWS, JWE, JWK and a self-refreshing key set in one library. golang-jwt v5 (19,155 · v5.4.0) verifies 10-15% faster but needs go-oidc or keyfunc for key sets; weft's cache of verified tokens (0.23 µs a hit) makes the difference moot |
| Authorization | ✅ Scope checks generated from proto `auth:`; 🔌 casbin (1,618), OpenFGA, OPA | n/a | Simple checks are declarative; complex models plug in |
| Secrets and supply chain | ✅ External Secrets Operator; `ko` SBOM, cosign, govulncheck in CI, SHA-pinned actions; SLSA provenance still open (milestone 10, finding 14) | n/a | n/a |

### 4.14 Build, deploy, operate

| Concern | Choice | Notes |
|---|---|---|
| Images | ✅ `ko`, distroless base, multi-arch, PGO-enabled builds | No Dockerfile |
| Manifests | ✅ Generated Kustomize, including mesh resources (waypoint, AuthorizationPolicy), HPA, PDB, probes, KEDA, migration Job | `service.yaml` → `deploy/gen/` |
| Delivery | ✅ Argo CD (GitOps), plus Argo Rollouts canaries using Istio traffic splitting, gated by SLO analysis | Automatic rollback |
| CI | ✅ GitHub Actions: `weft check` → `buf breaking` → tests → benchmarks (benchstat gate) → size budget → `ko build` → sign → GitOps PR | Catches performance and bloat regressions |
| Local | ✅ `weft dev`: compose (NATS, Postgres, Valkey, otel-lgtm, Toxiproxy) plus `air` hot reload. 🔌 Tilt with kind and Istio for mesh parity | Same service names locally and in the cluster |

### 4.15 Developer tooling and testing

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| CLI | ✅ cobra | **99,323** · v1.10.2 | Most used and familiar |
| Assertions | ✅ testify | 11,085 · v1.12.1 | Familiar, so less to learn; go-cmp (5,007) for diffs |
| Mocks | ✅ go.uber.org/mock | 4,006 · v0.6.0 | `golang/mock` (12,546) is archived |
| Integration tests | ✅ testcontainers-go | 2,396 · v0.45.0 | Real dependencies |
| Linting | ✅ golangci-lint v2 plus `weft` analyzers (no `context.Background` in handlers, typed slog attributes on hot paths, no `http.DefaultClient`…) | n/a | Rules enforced in code |
| Load tests | ✅ k6 scripts generated per method; `weft bench` | n/a | Checks performance and SLOs |

### 4.16 Agent layer

| Concern | Choice | Adoption / latest | Why |
|---|---|---|---|
| MCP SDK | ✅ **Official `modelcontextprotocol/go-sdk`** | **3,599** · v1.9.0 | Now more widely used than mark3labs/mcp-go (2,862) |
| `weft mcp` | ✅ Tools: scaffold, gen, check, test, bench, traces, logs, slo_status, deploy_plan | n/a | Agents can check that their change works |
| Service tools | ✅ Methods marked `mcp: true` in `weft.v1.method` become MCP tools (`weft/mcp`), running the same middleware (and so the same auth checks) | n/a | n/a |
| Context | ✅ Generated `AGENTS.md` and `CLAUDE.md`, plus skills | n/a | n/a |
| Guardrails | ✅ `--json` on every command, `weft explain`, deploys show a plan first, production needs human approval, audit log | n/a | n/a |

---

## 5. Performance

**Targets** (measured in CI on a reference machine, with regressions above 5% failing via benchstat):

| Path | Target for `weft`'s own overhead |
|---|---|
| Middleware chain (log, trace, metrics, recovery, timeout, auth) | ≤ 2 µs and **0 allocations** per request, excluding the exporters |
| Breaker, shedder and limiter check | ≤ 100 ns, 0 allocations |
| Hello-world gRPC throughput | Within 5% of bare grpc-go |
| Hello-world HTTP throughput | Within 5% of bare `net/http` |
| Hello-service binary | Size budget tracked; core module adds ≤ 3 MB |

**Practices:**
- grpc-go performance options on by default (receive buffer pool, shared write buffer). 🔌 vtprotobuf codec.
- `sync.Pool` for buffers; typed slog attributes; no `fmt` or reflection on hot paths.
- Telemetry stays cheap: head sampling, batching exporters, metric instruments created once at startup.
- PGO from production profiles; `GOMEMLIMIT` taken from the cgroup.
- The mesh adds latency of its own. Ambient's ztunnel (L4) is cheap; waypoints are only created where L7 features are needed.

---

## 6. Keeping the learning curve small

- **Five concepts:** `App`, `Service` (generated from proto), `Middleware`, `Adapter`, `Config`.
- **APIs shaped like the standard library:** handlers take `context.Context`, logs are a `*slog.Logger`, HTTP is `http.Handler`. Nothing new to learn there.
- **One way to do each thing.** Alternatives are adapters, not parallel APIs.
- **A one-page quickstart:** `weft new orders && weft dev` gives a running service with traces in Grafana in under five minutes.
- **Readable generated code**, with comments that point to the spec line that produced it.
- **Self-explaining errors:** `weft explain WEFT1042`.
- **Defaults you can see:** `weft config defaults` and `weft config print --effective`.

---

## 7. Explicitly not used (and why)

| Not used | Reason |
|---|---|
| goctl `.api` DSL | Custom DSL; code generation edits files in place |
| etcd / Consul discovery | The mesh plus Kubernetes Services cover discovery |
| gin / echo / fiber / Hertz | Generated `net/http` handlers make them unnecessary; fiber and Hertz aren't `net/http`-compatible |
| grpc-gateway | Generated in-process HTTP handlers avoid the extra marshal and proxy hop |
| Linkerd as the default | ⚠️ Stable builds require a paid licence for organisations over 50 employees; kept as an adapter |
| GORM as the default | Reflection overhead and hidden behaviour; allowed as an adapter |
| viper as the default | Global state and many dependencies; allowed as an adapter |
| uber/fx, wire | A container or generator that isn't needed with explicit constructors |
| ELK, standalone Jaeger, nginx, DTM | Replaced by the Grafana stack, Tempo, Istio Gateway, and the outbox plus Temporal |
| `gopkg.in/yaml.v3`, `golang/mock`, `robfig/cron` | Unmaintained; replaced by their maintained successors |

---

## 8. Milestones

1. ✅ **Core** (scaffolded 2026-12-02; see README.md): `weft.App`, `net/http` and grpc-go transports, middleware, errors, config with defaults and schema, `weft new`, `weft gen`, `weft check`. Benchmarks and size budget in CI from day one.
2. ✅ **Telemetry** (2026-12-02): `weft/otel`, slog bridge, RED metrics, `weft dev` with otel-lgtm. Export is off until `telemetry.endpoint` is set; the OTel SDK adds ~4.4 MB to a service binary, so the size budget is now 20 MiB.
3. ✅ **Resilience and load protection** (2026-12-02): breaker, shedder, retry budget, limiter, all driven by proto annotations, plus `weft/load` (coalescing, batching, per-dependency guards). The breaker does not count locally rejected calls (as go-zero), so it recovers within one window. The `weft.v1` options are read from the request's descriptors by `protoc-gen-weft-http`, which also writes the policies; a separate `protoc-gen-weft` plugin can come later.
4. ✅ **Mesh** (2026-12-02): `weft platform install` (Gateway API v1.6.3, Istio 1.32.1 ambient via Helm, shared ingress Gateway, `defaultHttpRetryPolicy.attempts: 0`) and `deploy/gen/mesh/` from `weft gen`: ambient Namespace, ServiceAccount, Service, PeerAuthentication STRICT, deny-by-default AuthorizationPolicy, a per-namespace waypoint for gRPC services, HTTPRoute. Allowed callers come from the callee's `mesh.callers`, not from callers' `dependencies:`: a caller-written ALLOW policy would let any team grant itself access and would switch the callee to deny-by-default without its owner knowing. Deployments wait for milestone 6.
5. ✅ **Messaging and data** (2026-12-02): `weft/pubsub` (core) with NATS JetStream (default) and Kafka (franz-go) adapters, `weft/outbox` with a Postgres store, `weft/data/postgres` (pgx v5, goose migrations under an advisory lock), sqlc run by `weft gen`, `weft/cache` (core) with otter, redis and natskv tiers, leases, and invalidation over NATS or Redis pub/sub. `weft new --with postgres,nats|kafka,redis` scaffolds the wiring and `weft dev up` starts the local infrastructure. Cache tiers are wired in code (`cache.Options`), so the config holds only policy: no `l1.driver`, `l2.driver` or `invalidate_via` keys. Kafka redelivers a failed message in place (it cannot delay one message), holding its partition. Redis and the broker are not readiness checks, because every replica shares them. The default L2 codec is JSON (set `Options.Codec` for proto). Not yet: the rueidis and Bloom-filter adapters, zstd for large values, and spans per cache tier (events and load times are metrics).
6. ✅ **Deployment** (2026-12-03): `deploy:` in `service.yaml` → `deploy/gen/app/` (Deployment or Argo Rollout, HPA or KEDA ScaledObject, PDB, hashed config ConfigMap, probes, hardened pod), images with ko (distroless, multi-arch, PGO from `default.pgo`), `weft deploy plan` / `apply --approve <digest>` (plan first, applied once, same context), canaries with the Argo Rollouts Gateway API plugin at the waypoint and gateway, gated by an AnalysisTemplate on the RED metrics, KEDA on NATS JetStream or Kafka lag, `weft deploy release` + generated GitHub Actions (check, `buf breaking`, release, cosign, GitOps pull request) + an Argo CD Application on `deploy/release`, `weft pgo pull` from running instances, and the Go memory limit from the cgroup. No migration Job: migrations run at startup under an advisory lock. The SLO gate measures the whole service (stable and canary together), which is enough to catch a bad canary at 20% within a minute; comparing canary and stable separately would need every build to set a distinct `app.version` (it becomes the `service_version` label). Not yet: Toxiproxy and hot reload in `weft dev`, benchstat gates in the generated CI.
7. ✅ **Agent layer** (2026-12-03): `weft mcp` (official Go SDK v1.9.0, stdio) with scaffold, gen, check, test, bench, explain, config, deploy_plan, platform_status, traces, trace, logs and slo_status; an audit log of every call and no apply tool. Service tools come from `mcp: true` in `weft.v1.method`, generated by `protoc-gen-weft-http` (not a separate `protoc-gen-weft-mcp`) with JSON schemas from the request messages, and served by `weft/mcp` through the service's middleware. `weft new` writes `AGENTS.md`, `CLAUDE.md`, `.mcp.json` and a `weft-change` skill. (`--json` and `weft explain` start in milestone 1.)
8. ✅ **Adapters** (2026-12-03): `weft/authz` (core) with casbin v3, OpenFGA and OPA authorizers; connect-go on the HTTP server through the middleware (vanguard left out: weft already transcodes REST, and vanguard is young); zap and zerolog slog handlers written for weft (zap's own `zapslog` has not released since 2024); sonic and vtproto codecs (vtproto measured 2.1× proto on a test message, sonic only 1.3× encoding/json on arm64); rueidis with client-side caching and a Bloom-filter `cache.Filter`; MySQL with the outbox; River, asynq and Temporal as `weft.Server`s; `mesh.provider: linkerd` (edge, Envoy Gateway ingress) and `cilium` with `weft platform install --mesh`. otter was already done in milestone 5. Cilium's mutual authentication is left off (beta; its SPIRE server did not start on kind), so Cilium identities are service-account labels, not mTLS certificates, and Cilium splits only HTTP canaries east-west.
9. ✅ **Review and gap closing** (2026-12-03): [docs/milestone-9-review.md](docs/milestone-9-review.md) lists what earlier milestones left open, answers five §9 open questions with measurements, and compares weft with go-zero, go-kratos and go-zero-looklook (binary size, features, dependency health). Built from the decisions: validation (generated checks for the common `buf.validate` rules, with protovalidate added per message by `weft gen` for the rest, passing protovalidate's conformance suite), authentication (`weft/authn` in the core, `weft/authn/jwt` with jwx v3, chosen over golang-jwt for its key-set handling, with a cache of verified tokens that makes the measured speed difference moot), OpenAPI 3.1 from `protoc-gen-weft-http`, burn-rate alerts from `deploy.rollout`, cert-manager rotating Linkerd's issuer, Toxiproxy (`weft dev --toxiproxy`, `weft dev fault`) and hot reload (`weft dev run --watch`, air) in `weft dev`, and the add-ons Prometheus `/metrics` (`--with prometheus`, a config switch), distributed rate limits (redis_rate), CloudEvents, OpenFeature and testcontainers. Dropped: chi, failsafe-go, gobreaker, viper/koanf and ristretto, whose roles the core already fills.
10. ✅ **Security review** (2026-12-03): [docs/milestone-10-security-review.md](docs/milestone-10-security-review.md) sets out the trust boundaries, runs govulncheck and gosec over every module, and lists 17 findings. Fixed:
    - `weft mcp` tool arguments could become `go test` flags (`-exec` runs any program), and tool directories could leave the repository;
    - generated releases were built with the go.mod minimum Go, which lacks standard-library fixes (now the newest Go, plus govulncheck in CI);
    - JWTs without `exp` were accepted, and key sets could be fetched over plain HTTP;
    - `weft dev` published Postgres, Toxiproxy and Grafana on every network interface (now loopback, on a shared container network);
    - `--print-config` and the agent `config` tool showed credentials (now `secret:"true"` fields print redacted);
    - pods mounted an unused Kubernetes API token;
    - `weft/mcp` dropped request headers (so authentication could not work), kept sessions forever and had no cross-origin check;
    - CI actions were pinned by mutable tags (now commit SHAs, kept current by Dependabot);
    - gRPC accepted 16 MiB of metadata.

    Also delivered: the benchstat gate in weft's CI (`scripts/bench-gate.sh`: base and head alternate on one runner; a significant slowdown over 15%, B/op over 10% or any new allocation fails) and `Cache.Warm`/`Cache.Warmer` for warm readiness. Open: SLSA provenance for generated releases.

---

## 9. Open questions

Answered in milestone 9 ([docs/milestone-9-review.md](docs/milestone-9-review.md)): grpc-go served 2.3× connect-go's requests, so it stays the default; through slog, zerolog's handler is 28% faster than slog's JSON handler and zap's 17% slower, so slog stays the default; `encoding/json/v2` is GA in Go 1.27 (8% faster than v1), and the core switches when Go 1.26 leaves the supported pair; vtprotobuf stays an adapter that depends only on generated methods.

- **Benchmark on our own hardware before freezing defaults:** NATS vs Kafka, Istio ambient (with and without a waypoint) vs Linkerd vs Cilium. These need a multi-node cluster; most published numbers are vendor-run or anecdotal.
- **protovalidate cost** (answered in milestone 9): 0.5 µs a request, fast enough; the cost was 7 MiB of CEL in every binary. Generated checks now cover the common rules (50 ns, no allocations, +0.5 MiB) and protovalidate is linked only into services whose rules need it.
- **Waypoint per namespace vs per service:** a trade-off between cost and isolation.
- **Non-Kubernetes targets:** out of scope while the mesh is required.

---

## Sources

- Adoption and latest-release data: pkg.go.dev "Imported by" counts and `proxy.golang.org/@latest`, collected 2026-12-02.
- gRPC benchmarks: [engineered.at: Benchmarking gRPC in Go](https://engineered.at/articles/benchmarking-grpc-golang), [kmcd.dev: Benchmarking Go gRPC](https://kmcd.dev/posts/benchmarking-go-grpc/), [connect-go discussion #390](https://www.github.com/connectrpc/connect-go/discussions/390), [Buf: Connect vs gRPC conformance](https://buf.build/blog/grpc-conformance-deep-dive)
- Mesh: [arXiv 2411.02267: Service mesh mTLS performance comparison](https://arxiv.org/html/2411.02267v1), [Buoyant: gRPC load-balancing benchmark 2026 (vendor)](https://www.buoyant.io/blog/benchmarking-grpc-load-balancing-on-kubernetes-linkerd-vs-istio-vs-cilium), [Istio: ztunnel L4 networking](https://preliminary.istio.io/latest/docs/ambient/usage/ztunnel/), [Istio 1.31 change notes](https://istio.io/latest/news/releases/1.31.x/announcing-1.31/change-notes), [Buoyant: How Linkerd licensing works](https://www.buoyant.io/articles/how-linkerd-licensing-actually-works-apache-2-0-edge-releases-and-what-bel-pays-for), [The New Stack: Linkerd release model](https://thenewstack.io/buoyant-revises-release-model-for-the-linkerd-service-mesh/)
- JSON v2: [Go blog: A new experimental Go API for JSON](https://go.dev/blog/jsonv2-exp), [pkg.go.dev: encoding/json/v2](https://pkg.go.dev/encoding/json/v2)
- Kafka clients: [pkg.go.dev: franz-go](https://pkg.go.dev/github.com/twmb/franz-go), [gguridi/benchmark-kafka-go-clients](https://www.github.com/gguridi/benchmark-kafka-go-clients)
- Logging: [Go slog benchmarks](https://go.googlesource.com/exp/+/master/slog/benchmarks), [Better Stack: Go logging libraries compared](https://betterstack.com/community/guides/logging/best-golang-logging-libraries), [fortio/logger-bench](https://github.com/fortio/logger-bench)
- NATS vs Kafka: [Encore: NATS vs Kafka](https://encore.dev/articles/nats-vs-kafka), [University of Turku: A Comparative Study of Kafka and NATS](https://www.utupub.fi/handle/10024/182402), [Synadia NATS vs Kafka (vendor)](https://synadia.com/lp/ty-nats-vs-kafka)
