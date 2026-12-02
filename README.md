# weft

*Weave resilient services.* An opinionated Go microservice framework for people and AI agents, inspired by go-zero, go-kratos and go-zero-looklook. The design and library choices are in [framework-preferences.md](framework-preferences.md).

> Status: **milestone 1** (core).

## Quickstart

Requires Go 1.26 or later. Nothing else: buf and the protoc plugins are installed per service with `go tool`.

```sh
go install github.com/ritwikmitra/go-weft/cmd/weft@latest

weft new orders --module github.com/you/orders   # scaffold, generate, build
cd orders
go run ./cmd/orders                              # HTTP :8080, gRPC :9090, admin :9091
curl localhost:8080/v1/hello/Ada                 # {"message":"Hello, Ada!"}
weft check                                       # gofmt, vet, gen drift, tests, lint
```

The new service is a standalone module that depends on the same weft release as the CLI (override with `--weft-version`). Its layout and workflow are described in its own `AGENTS.md`. `examples/hello` is a service generated this way.

## What milestone 1 includes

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
| CLI | `cmd/weft` | `new`, `gen`, `check`, `explain`, `config`, `version`; `--json` everywhere, never prompts |
| CI | `.github/workflows/ci.yml` | Tests on Go 1.26 and 1.27 with `-race`, lint, `weft check` on the example, binary size budget, benchmarks vs base |

## Modules

Unused features add nothing to your binary: each heavy dependency lives in its own module.

| Module | Depends on |
|---|---|
| `github.com/ritwikmitra/go-weft` (core) | standard library + `go.yaml.in/yaml/v3` |
| `.../protohttp` | core + `google.golang.org/protobuf` |
| `.../transport/grpc` | core + `google.golang.org/grpc` |
| `.../cmd/protoc-gen-weft-http` | protobuf + googleapis annotations (build tool only) |
| `.../cmd/weft` | core + cobra (CLI only, never linked into services) |

Generated services keep code-generation tools in `tools/go.mod` (protoc plugins) and `tools/buf.mod` (buf), run with `go tool -modfile=...`, so tool dependencies never touch the service's `go.mod`.

## Performance (Apple M-series, Go 1.27)

| Benchmark | Result |
|---|---|
| Middleware chain, 6 layers | 6.7 ns/op, **0 allocs** (enforced by `TestChainZeroAlloc`) |
| Default chain (recovery, logging, timeout) | 212 ns/op, 4 allocs (from `context.WithTimeout`) |
| HTTP route dispatch, no body | 258 ns/op, 7 allocs |
| `hello` binary, stripped | 14.0 MB; weft adds ~1.4 MB over bare grpc-go + net/http (budget 16 MiB) |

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

OpenTelemetry, `weft.method` proto annotations (per-method timeout, retries, idempotency), breaker and load shedding, `weft/load` and `weft/cache`, NATS/Kafka, Postgres, the Istio mesh setup, Kubernetes manifests, `weft mcp`. See §8 of the preferences doc.
