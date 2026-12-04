# 18. Reference: CLI, error codes and modules

[← 17. Deployment](17-deployment.md) · [Tutorial index](../tutorial.md)

## 18.1 The `weft` CLI

Global flags on every command: `-C, --dir DIR` (run as if started in `DIR`) and `--json` (machine-readable output on stdout). No command ever prompts.

| Command | Does | Main flags (default) |
|---|---|---|
| `weft new NAME` | Scaffold a service in `./NAME`, install tools, generate, tidy, build | `--module` (`example.com/NAME`), `--with` (`postgres`, `nats`\|`kafka`, `redis`, `mcp`, `auth`, `prometheus`), `--no-gen`, `--weft-version`, `--weft-replace` |
| `weft gen` | Generate `gen/` from protos and SQL, `deploy/gen/` from `mesh:` and `deploy:` | `--code-only` |
| `weft check` | gofmt, vet, gen drift, tests, golangci-lint; exit 1 on findings | `--skip gofmt,vet,gen,test,lint` |
| `weft explain [CODE]` | Explain a `WEFTxxxx` code, or list all | |
| `weft config defaults\|effective\|schema [-- service flags]` | Print config via the service's `--print-config` | |
| `weft dev up` | Start Grafana/OTel stack and the service's infrastructure containers | `--toxiproxy` |
| `weft dev run [-- service flags]` | Stack, then `go run` the service with telemetry on | `--watch`, `--toxiproxy`, `--cmd` |
| `weft dev status` | Show the stack's state | |
| `weft dev down` | Remove the stack and infrastructure containers (data discarded) | |
| `weft dev fault [dep (down\|up\|TOXIC [k=v...])]` | Toxiproxy faults on `postgres`, `nats`, `redis` | `--clear`, `--toxicity` (`1`), `--upstream` |
| `weft dev *` | | `--runtime` (docker or podman), `--image` (`grafana/otel-lgtm:0.41.2`), `--wait` (`2m`) |
| `weft platform install` | Gateway API, mesh, ingress gateway, add-ons (safe to repeat) | `--mesh` (`istio-ambient`), `--with keda,rollouts,argocd`, `--gateway-service-type` (`LoadBalancer`), `--dry-run`, `--timeout` (`5m`), `--istio-version` (`1.32.1`), `--gateway-api-version` (`v1.6.3`), `--context` |
| `weft platform status` | Installed components and readiness | `--context` |
| `weft deploy plan` | Build and push with ko, `kubectl diff`, save under a digest | `--repo` (`$KO_DOCKER_REPO`), `--context` |
| `weft deploy apply --approve DIGEST` | Apply that plan once, within an hour, to the same context | `--context` |
| `weft deploy release` | Build, push and pin the digest in `deploy/release` (GitOps) | `--repo` |
| `weft pgo pull --from URL` | Record CPU profiles into `cmd/<svc>/default.pgo` | `--from` (repeatable), `--seconds` (`30`), `--cmd` |
| `weft mcp` | weft's tools for AI agents over stdio (chapter 14) | `--grafana` (`http://localhost:3000`), `--audit-log` |
| `weft version` | Print the CLI version | |

Every service binary also accepts `--config/-c PATH`, `--set KEY=VALUE` (repeatable) and `--print-config defaults|effective|schema`.

## 18.2 Error codes

Every framework error carries a `WEFTxxxx` code. `weft explain CODE` prints its cause and fix.

| Code | Meaning |
|---|---|
| `WEFT1001` | Config file not found or unreadable |
| `WEFT1002` | Unknown config key |
| `WEFT1003` | Invalid config value or argument |
| `WEFT1004` | Config validation failed |
| `WEFT1101` | Server failed to start |
| `WEFT1102` | Shutdown timed out |
| `WEFT1103` | Warm-up failed |
| `WEFT1201` | Request could not be decoded |
| `WEFT1202` | Unsupported HTTP binding |
| `WEFT1203` | Panic recovered |
| `WEFT1204` | Request timed out |
| `WEFT1301` | Generated code is out of date |
| `WEFT1302` | File is not gofmt-formatted |
| `WEFT1303` | go vet finding |
| `WEFT1304` | Test failed |
| `WEFT1305` | Lint finding |
| `WEFT1401` | Telemetry export failing |
| `WEFT1402` | Invalid telemetry config |
| `WEFT1403` | Local telemetry stack unavailable |
| `WEFT1501` | Request shed: server overloaded |
| `WEFT1502` | Rate limit exceeded |
| `WEFT1503` | Concurrency limit reached |
| `WEFT1504` | Breaker open: dependency failing |
| `WEFT1505` | Invalid weft.v1 option |
| `WEFT1601` | Loader panicked |
| `WEFT1602` | Key not returned by bulk loader |
| `WEFT1603` | Dependency rate limit reached |
| `WEFT1604` | Dependency busy: bulkhead full |
| `WEFT1701` | Platform tool not installed |
| `WEFT1702` | No Kubernetes cluster reachable |
| `WEFT1703` | Platform install step failed |
| `WEFT1704` | Invalid mesh config |
| `WEFT1705` | Service config could not be read |
| `WEFT1706` | Invalid deploy config |
| `WEFT1707` | Deploy step failed |
| `WEFT1708` | Deploy plan not applicable |
| `WEFT1709` | Profile not recorded |
| `WEFT1801` | Publish failed |
| `WEFT1802` | Subscription failed |
| `WEFT1803` | Message dead-lettered |
| `WEFT1804` | Broker unreachable or not set up |
| `WEFT1805` | Data store unreachable |
| `WEFT1806` | Migration failed |
| `WEFT1807` | Outbox relay failing |
| `WEFT1901` | Invalid cache setup |
| `WEFT1902` | Cache entry undecodable |
| `WEFT1903` | Cache invalidation failed |
| `WEFT1904` | Cache warm-up failed |
| `WEFT2001` | Request not authorized |
| `WEFT2002` | Authorization check failed |
| `WEFT2003` | Invalid authorizer setup |
| `WEFT2101` | Job runner failed |
| `WEFT2201` | Invalid mesh provider setup |
| `WEFT2301` | Request breaks its validation rules |
| `WEFT2302` | Validation rules could not be evaluated |
| `WEFT2303` | Validation engine out of step |
| `WEFT2401` | Request not authenticated |
| `WEFT2402` | Credential could not be verified |
| `WEFT2403` | Invalid authentication setup |
| `WEFT2501` | Rate limit exceeded |
| `WEFT2502` | Rate limit could not be checked |
| `WEFT2601` | Feature flag provider not ready |

Ranges: 10xx config, 11xx app lifecycle, 12xx transports, 13xx `weft check`, 14xx telemetry, 15xx resilience, 16xx `weft/load`, 17xx platform and deploy, 18xx messaging and data, 19xx cache, 20xx authorization, 21xx jobs, 22xx mesh providers, 23xx validation, 24xx authentication, 25xx distributed rate limits, 26xx feature flags.

## 18.3 Rejection reasons returned to clients

| Code | Reason | From |
|---|---|---|
| `INVALID_ARGUMENT` | `INVALID_ARGUMENT` | validation (WEFT2301) |
| `INVALID_ARGUMENT` | `UNSUPPORTED_MEDIA_TYPE`, `BAD_REQUEST` | HTTP decoding (WEFT1201) |
| `INTERNAL` | `VALIDATION_FAILED` | validation rules could not be evaluated (WEFT2302) |
| `UNAVAILABLE` | `LOAD_SHED` | load shedding (WEFT1501) |
| `RESOURCE_EXHAUSTED` | `RATE_LIMITED` | per-instance rate limit (WEFT1502) or Redis rate limit (WEFT2501) |
| `RESOURCE_EXHAUSTED` | `CONCURRENCY_LIMITED` | per-method concurrency limit (WEFT1503) |
| `UNAVAILABLE` | `BREAKER_OPEN` | client or guard breaker (WEFT1504) |
| `RESOURCE_EXHAUSTED` | `DEPENDENCY_RATE_LIMITED`, `DEPENDENCY_BUSY` | `load.Guard` (WEFT1603, WEFT1604) |
| `INTERNAL` | `LOAD_PANIC` | panic in a loader source (WEFT1601) |
| `UNAUTHENTICATED` | `UNAUTHENTICATED` | authn (WEFT2401) or authz without a subject (WEFT2001) |
| `UNAVAILABLE` | `AUTHN_UNAVAILABLE` | credential could not be checked (WEFT2402) |
| `PERMISSION_DENIED` | `PERMISSION_DENIED` | authz (WEFT2001) |
| `UNAVAILABLE` | `AUTHZ_UNAVAILABLE` | authorizer could not decide (WEFT2002) |
| `UNAVAILABLE` | `RATE_LIMIT_UNAVAILABLE` | Redis rate limiter unreachable, `fail_open: false` (WEFT2502) |

## 18.4 Modules

Each heavy dependency lives in its own module; a service that does not import a module gets none of its dependencies. Import paths start with `github.com/ritwikmitra/go-weft`.

| Module | Packages | Depends on | Chapter |
|---|---|---|---|
| core | `weft`, `config`, `middleware`, `health`, `admin`, `transport`, `transport/http`, `resilience` (+`shed`, `breaker`, `retry`), `load`, `validate`, `authn`, `authz`, `pubsub`, `outbox`, `cache`, `mesh`, `deploy` | standard library, `go.yaml.in/yaml/v3`, `golang.org/x/time` | 2–5, 7, 9–11, 16–17 |
| `transport/grpc` | gRPC server and client helpers | grpc-go | 3 |
| `protohttp` | runtime of generated HTTP handlers, `weftpb` options | protobuf | 3 |
| `otel` | telemetry | OpenTelemetry SDK, OTLP exporters | 6 |
| `otel/prometheus` | `/metrics` | client_golang, OTel Prometheus exporter | 6 |
| `log/zap`, `log/zerolog` | slog handlers | zap, zerolog | 6 |
| `validate/protovalidate` | validation engine | protovalidate (CEL) | 5 |
| `resilience/redisrate` | cluster-wide rate limits | redis_rate, go-redis | 7 |
| `data/postgres`, `data/mysql` | pools, migrations, outbox | pgx v5 / go-sql-driver, goose | 8 |
| `pubsub/nats`, `pubsub/kafka` | brokers | nats.go / franz-go | 9 |
| `pubsub/cloudevents` | CloudEvents SDK conversion | CloudEvents SDK | 9 |
| `cache/otter`, `cache/redis`, `cache/rueidis`, `cache/natskv`, `cache/bloom` | cache tiers and filter | otter v2 / go-redis / rueidis / nats.go / bits-and-blooms | 10 |
| `codec/sonic`, `codec/vtproto` | codecs | sonic / grpc + protobuf | 10 |
| `authn/jwt` | JWT verifier | jwx v3 | 11 |
| `authz/casbin`, `authz/openfga`, `authz/opa` | authorizers | casbin v3 / OpenFGA SDK / OPA | 11 |
| `jobs/river`, `jobs/asynq`, `jobs/temporal` | job runners | River / asynq / Temporal SDK | 12 |
| `flags/openfeature` | feature flags | OpenFeature SDK | 13 |
| `mcp` | MCP tools server | MCP Go SDK | 14 |
| `transport/connect` | Connect handlers | connect-go | 3 |
| `testing/containers` | test containers | testcontainers-go | 15 |
| `cmd/protoc-gen-weft-http` | code generator (build tool) | protobuf, googleapis | 3 |
| `cmd/weft` | the CLI (never linked into services) | cobra, MCP SDK | all |

All modules are released together at one version. A service depends on the weft version of the CLI that created it (`weft new --weft-version` overrides it).

## 18.5 Generated identifiers

For `service OrdersService` in package `orders.v1` (Go package `ordersv1`):

| Identifier | Kind | Used by |
|---|---|---|
| `ordersv1.OrdersServiceServer`, `UnimplementedOrdersServiceServer` | interface, embeddable struct | your handler |
| `ordersv1.RegisterOrdersServiceServer(grpcSrv, svc)` | func | gRPC |
| `ordersv1.RegisterOrdersServiceHTTPServer(httpSrv, svc)` | func | HTTP |
| `ordersv1.NewOrdersServiceClient(conn)` | func | callers |
| `ordersv1.OrdersServicePolicies` | `resilience.Policies` | `resilience.Server`, `resilience.NewClient` |
| `ordersv1.OrdersServiceValidation` | `validate.Plan` | `validate.Middleware` |
| `ordersv1.OrdersServiceOpenAPI` | string constant | `adminSrv.OpenAPI` |
| `ordersv1.OrdersServiceMCPTools(svc)` | `[]mcp.Tool` | `weftmcp.NewServer` |
| `(*Msg).ValidateWeft()` | method | validation outside requests |

---

[← 17. Deployment](17-deployment.md) · [Tutorial index](../tutorial.md)
