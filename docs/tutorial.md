# weft tutorial

A step-by-step guide to building, running and shipping Go microservices with weft. It assumes you know **basic Go syntax only** (or are willing to learn it as you go: chapter 0 covers everything the later chapters use) and that you are comfortable with system-design ideas such as caches, retries, circuit breakers, message queues, Kubernetes and canary deployments.

Every chapter ends with a table of the configuration keys it introduced, with their defaults, taken from the code. The authoritative list for your own service is always one command away:

```sh
weft config defaults          # every key, its default and its environment variable
weft config schema            # the same as JSON Schema (editors, agents)
```

## How the tutorial is organised

Read chapters 0 to 4 in order: they build one service, `orders`, from nothing to a tested API. Every later chapter adds one feature to that service and can be read on its own.

### Part 1: the basics

| # | Chapter | You will learn |
|---|---|---|
| 0 | [Go primer for weft](tutorial/00-go-primer.md) | Just enough Go: modules, packages, structs, struct tags, interfaces, errors, `context`, generics, `go tool` |
| 1 | [Getting started](tutorial/01-getting-started.md) | Install weft, scaffold a service, run it, call it over HTTP and gRPC, add a method, test it, `weft check` |
| 2 | [Configuration](tutorial/02-configuration.md) | `service.yaml`, environment variables, `--set`, printing config, adding your own settings, secrets |
| 3 | [APIs, transports and errors](tutorial/03-api-and-transports.md) | Protos, HTTP routes from `google.api.http`, gRPC, OpenAPI, the error model, hand-written routes, Connect |
| 4 | [App lifecycle, health and middleware](tutorial/04-lifecycle-and-middleware.md) | `weft.App`, startup, warm-up, readiness, graceful shutdown, the admin port, writing middleware |

### Part 2: features and add-ons

| # | Chapter | Modules | Scaffold flag |
|---|---|---|---|
| 5 | [Request validation](tutorial/05-validation.md) | `validate`, `validate/protovalidate` | always on |
| 6 | [Observability](tutorial/06-observability.md) | `otel`, `otel/prometheus`, `log/zap`, `log/zerolog` | always on; `--with prometheus` |
| 7 | [Resilience and load protection](tutorial/07-resilience.md) | `resilience` (+ `shed`, `breaker`, `retry`), `load`, `resilience/redisrate` | always on |
| 8 | [Databases](tutorial/08-databases.md) | `data/postgres`, `data/mysql`, sqlc, goose | `--with postgres` |
| 9 | [Messaging and the outbox](tutorial/09-messaging.md) | `pubsub`, `pubsub/nats`, `pubsub/kafka`, `outbox`, `pubsub/cloudevents` | `--with nats` or `--with kafka` |
| 10 | [Caching](tutorial/10-caching.md) | `cache`, `cache/otter`, `cache/redis`, `cache/rueidis`, `cache/natskv`, `cache/bloom`, `codec/sonic`, `codec/vtproto` | `--with redis` |
| 11 | [Authentication and authorization](tutorial/11-auth.md) | `authn`, `authn/jwt`, `authz`, `authz/casbin`, `authz/openfga`, `authz/opa` | `--with auth` |
| 12 | [Background jobs and workflows](tutorial/12-jobs.md) | `jobs/river`, `jobs/asynq`, `jobs/temporal` | manual wiring |
| 13 | [Feature flags](tutorial/13-feature-flags.md) | `flags/openfeature` | manual wiring |
| 14 | [MCP: tools for AI agents](tutorial/14-mcp.md) | `mcp`, `weft mcp` | `--with mcp` |

### Part 3: develop, test and ship

| # | Chapter | You will learn |
|---|---|---|
| 15 | [Local development and testing](tutorial/15-local-dev-and-testing.md) | `weft dev up/run/status/down`, hot reload, Grafana, Toxiproxy fault injection, unit and integration tests, `testing/containers` |
| 16 | [Service mesh and the cluster platform](tutorial/16-mesh-and-platform.md) | `mesh:` config, Istio ambient / Linkerd / Cilium, `weft platform install`, least-privilege callers, ingress |
| 17 | [Deployment](tutorial/17-deployment.md) | `deploy:` config, ko images, `weft deploy plan/apply`, autoscaling (HPA, KEDA), canaries with Argo Rollouts, burn-rate alerts, GitOps with Argo CD, PGO, memory limits |
| 18 | [Reference: CLI and error codes](tutorial/18-reference.md) | Every `weft` command and flag, every `WEFTxxxx` code, the module list |

## The mental model in one picture

```
                 service.yaml ── WEFT_* env ── --set flags
                                   │
                                   ▼
            ┌────────────────── weft.App ──────────────────┐
            │  servers start together, stop in reverse     │
            │                                              │
 HTTP :8080 ─┐                                             │
 gRPC :9090 ─┼─► one middleware chain ─► your handler ─────┼─► Postgres / MySQL
 MCP  :9092 ─┘   (telemetry, recovery, logging,            │   NATS / Kafka (+ outbox)
                  resilience, authn, authz, validation)    │   Redis / Valkey cache
            │                                              │   other services (resilience.Client)
 admin :9091 ─► /livez /readyz /debug/pprof /openapi.json /metrics
            └──────────────────────────────────────────────┘
                                   │
          weft gen ──► gen/ (Go code)   deploy/gen/ (Kubernetes + mesh manifests)
                                   │
          weft deploy plan ─► digest ─► weft deploy apply --approve <digest>
```

Three ideas run through every chapter:

1. **The proto is the contract.** Routes, timeouts, rate limits, retries, validation rules and MCP tools are all declared next to the RPC method in the `.proto` file. `weft gen` turns them into Go.
2. **Every setting has a default.** A service runs with an empty `service.yaml`. You only write down what you change.
3. **One middleware chain for every transport.** HTTP, gRPC, Connect and MCP requests all pass through the same `weft.Middleware` list, so behaviour never differs by protocol.

## Conventions used in this tutorial

- Shell commands start with no prompt and are run from the service directory unless stated otherwise.
- `orders` is the example service. Replace it with your own name.
- Import aliases match the generated code: `whttp` is `weft/transport/http`, `wgrpc` is `weft/transport/grpc`, `weftotel` is `weft/otel`, `natsps` is `weft/pubsub/nats`.
- "Module path" means the full import path, for example `github.com/ritwikmitra/go-weft/cache/redis`; tables shorten it to `cache/redis`.
