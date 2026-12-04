# 1. Getting started

[← 0. Go primer](00-go-primer.md) · [Tutorial index](../tutorial.md) · Next: [2. Configuration →](02-configuration.md)

In this chapter you install weft, generate a service called `orders`, run it, call it over HTTP and gRPC, add two API methods, test them and verify everything with `weft check`.

## 1.1 Prerequisites

| Tool | Needed for | Check |
|---|---|---|
| Go 1.26+ | everything | `go version` |
| git | the generated CI, `buf breaking` | `git --version` |
| Docker or Podman | `weft dev` (local Grafana, Postgres, NATS, Kafka, Valkey) and `testing/containers` | `docker info` |
| curl | calling the HTTP API | `curl --version` |
| grpcurl (optional) | calling the gRPC API | `grpcurl --version` ([install](https://github.com/fullstorydev/grpcurl)) |
| golangci-lint (optional) | the `lint` step of `weft check` (skipped if missing) | `golangci-lint --version` |
| kubectl, helm, kind (later) | chapters 16 and 17 | — |

You do **not** need to install `protoc`, `buf` or any protoc plugin: each service pins them in `tools/go.mod` and `tools/buf.mod` and runs them with `go tool`.

## 1.2 Install the CLI

```sh
go install github.com/ritwikmitra/go-weft/cmd/weft@latest
weft version
```

`weft` is only a development and deployment tool; it is never linked into your service.

## 1.3 Scaffold a service

```sh
weft new orders --module github.com/you/orders
cd orders
```

- `NAME` must be lower-case letters, digits and hyphens, starting with a letter. The directory `./orders` must not exist or must be empty.
- `--module` is the Go module path (default `example.com/orders`). Use your repository's path.

`weft new` writes the files, installs the code-generation tools, runs `weft gen`, runs `go mod tidy` and builds everything, so the first run takes a minute or two (it downloads modules). The flags:

| Flag | Default | Meaning |
|---|---|---|
| `--module` | `example.com/NAME` | Go module path |
| `--with` | none | Infrastructure to add, comma-separated: `postgres`, `nats` *or* `kafka`, `redis`, `mcp`, `auth`, `prometheus` (see the table below) |
| `--no-gen` | `false` | Only write files; skip tool install, code generation and build |
| `--weft-version` | the CLI's own version | weft version the service depends on |
| `--weft-replace` | none | Path to a local weft checkout (for developing weft itself) |
| `-C, --dir` | current directory | Run as if started in this directory (global flag) |
| `--json` | `false` | Machine-readable output (global flag) |

What each `--with` feature adds:

| Feature | Adds | Chapter |
|---|---|---|
| `postgres` | pgx pool, goose migrations (`db/migrations`), sqlc queries (`db/queries` → `gen/db`), readiness check, warm-up | [8](08-databases.md) |
| `nats` | pub/sub on NATS JetStream; with `postgres`, events go through the transactional outbox | [9](09-messaging.md) |
| `kafka` | pub/sub on Kafka (choose `nats` *or* `kafka`) | [9](09-messaging.md) |
| `redis` | Redis/Valkey client; with `postgres`, a tiered example cache (otter in process + Redis) | [10](10-caching.md) |
| `mcp` | methods marked `mcp: true` served as MCP tools on `:9092` | [14](14-mcp.md) |
| `auth` | bearer JWT verification against an OIDC issuer | [11](11-auth.md) |
| `prometheus` | `/metrics` on the admin port | [6](06-observability.md) |

Validation, telemetry, resilience, health and the admin server are in every service; they are not flags.

> Example: `weft new shop --with postgres,nats,redis,auth,prometheus,mcp` produces a service with every scaffolded feature. The repository's `examples/greeter` was generated with `--with postgres,nats,redis,mcp`.

## 1.4 What was generated

```
orders/
├── api/
│   ├── orders/v1/orders.proto   ← your API contract (edit)
│   └── weft/v1/options.proto    ← weft's proto options (never edit; weft gen keeps it in sync)
├── cmd/orders/main.go           ← wiring: config, telemetry, middleware, servers (rarely edit)
├── internal/
│   ├── conf/conf.go             ← the config struct (add your own settings here)
│   └── handler/
│       ├── handler.go           ← your business logic (edit)
│       ├── deps.go              ← clients the handler uses (DB, cache, ...)
│       └── handler_test.go      ← tests over the handler, HTTP and gRPC
├── gen/                         ← generated Go (never edit)
├── deploy/gen/                  ← generated Kubernetes manifests (never edit)
├── service.yaml                 ← configuration (edit)
├── buf.yaml, buf.gen.yaml, buf.lock   ← proto build settings
├── tools/go.mod, tools/buf.mod  ← pinned code-generation tools
├── .ko.yaml                     ← container image build (ko)
├── .github/workflows/weft.yml   ← CI: check, buf breaking, release
├── AGENTS.md, CLAUDE.md, .mcp.json, .claude/skills/   ← context for AI coding agents
└── go.mod, go.sum
```

The service's own `AGENTS.md` is a compact reference for everything in this tutorial; keep it.

## 1.5 Run it

```sh
go run ./cmd/orders
```

The service starts four servers and logs one line each:

| Port | Server | Config key |
|---|---|---|
| `:8080` | HTTP/JSON API (also HTTP/2 cleartext) | `transport.http.addr` |
| `:9090` | gRPC API (with health and reflection services) | `transport.grpc.addr` |
| `:9091` | admin: `/livez`, `/readyz`, `/debug/pprof/`, `/openapi.json` | `admin.addr` |
| `:9092` | MCP tools (only with `--with mcp`) | `mcp.addr` |

If a port is taken, move it without editing any file:

```sh
go run ./cmd/orders --set transport.http.addr=:18080
```

Stop the service with Ctrl-C: it stops accepting requests, finishes in-flight ones and exits (graceful shutdown, chapter 4).

## 1.6 Call it

The scaffold has one method, `SayHello`, bound to `GET /v1/hello/{name}`:

```sh
curl localhost:8080/v1/hello/Ada
# {"message":"Hello, Ada!"}
```

Break a validation rule (the name may be at most 100 characters) and you get a structured error, before your handler even runs:

```sh
curl -i localhost:8080/v1/hello/$(printf 'a%.0s' {1..101})
# HTTP/1.1 400 Bad Request
# {"code":"INVALID_ARGUMENT","reason":"INVALID_ARGUMENT",
#  "message":"invalid request: name: must be at most 100 characters (WEFT2301)",
#  "metadata":{"name":"must be at most 100 characters"}}
```

The same method over gRPC (reflection is on, so grpcurl needs no proto files):

```sh
grpcurl -plaintext localhost:9090 list
grpcurl -plaintext -d '{"name":"Ada"}' localhost:9090 orders.v1.OrdersService/SayHello
```

Operational endpoints on the admin port:

```sh
curl localhost:9091/livez         # 200 while the process runs
curl localhost:9091/readyz        # {"ready":true} once servers listen and warm-up is done
curl localhost:9091/openapi.json  # OpenAPI 3.1 document generated from the proto
```

## 1.7 Add your own methods

You will add `CreateOrder` and `GetOrder`, stored in memory for now (chapter 8 moves them to Postgres).

### Step 1: describe the API in the proto

Edit `api/orders/v1/orders.proto` and add, inside `service OrdersService { ... }`:

```proto
  // CreateOrder stores a new order and returns it with its ID.
  rpc CreateOrder(CreateOrderRequest) returns (Order) {
    option (google.api.http) = {post: "/v1/orders", body: "*"};
    option (weft.v1.method) = {timeout: "300ms"};
  }

  // GetOrder returns one order by ID.
  rpc GetOrder(GetOrderRequest) returns (Order) {
    option (google.api.http) = {get: "/v1/orders/{id}"};
    option (weft.v1.method) = {timeout: "200ms", rate_limit: 500};
  }
```

and below the existing messages:

```proto
// CreateOrderRequest is the request for CreateOrder.
message CreateOrderRequest {
  // Customer placing the order.
  string customer = 1 [(buf.validate.field).string = {min_len: 1, max_len: 64}];
  // Total in cents; must be positive.
  int64 total_cents = 2 [(buf.validate.field).int64.gt = 0];
}

// GetOrderRequest is the request for GetOrder.
message GetOrderRequest {
  // Order ID.
  string id = 1 [(buf.validate.field).string.min_len = 1];
}

// Order is a customer's order.
message Order {
  string id = 1;
  string customer = 2;
  int64 total_cents = 3;
}
```

What the options mean:

- `google.api.http` binds the RPC to an HTTP method and path. `body: "*"` reads the whole JSON body into the request; `{id}` fills the `id` field from the path. Chapter 3 has the full rules.
- `weft.v1.method` declares the method's resilience policy: here a 300 ms / 200 ms server timeout and, for `GetOrder`, 500 requests per second per instance. Chapter 7 lists every field.
- `buf.validate.field` declares validation rules, checked before the handler. Chapter 5 lists them.

### Step 2: generate code

```sh
weft gen
```

This rewrites `gen/` (Go types, gRPC interface, HTTP routes, policies, validation, OpenAPI) and `deploy/gen/`. The `OrdersServiceServer` interface now has `CreateOrder` and `GetOrder`; until you implement them, the embedded `UnimplementedOrdersServiceServer` answers `UNIMPLEMENTED`.

### Step 3: implement the handler

Edit `internal/handler/handler.go`. Add a store to the service struct and the two methods:

```go
package handler

import (
	"context"
	"fmt"
	"sync"

	"github.com/ritwikmitra/go-weft"

	ordersv1 "github.com/you/orders/gen/orders/v1"
)

// OrdersService implements ordersv1.OrdersServiceServer.
type OrdersService struct {
	ordersv1.UnimplementedOrdersServiceServer
	deps Deps

	mu     sync.Mutex // guards orders: handlers run concurrently
	orders map[string]*ordersv1.Order
}

// NewOrdersService creates the service with the clients in d.
func NewOrdersService(d Deps) *OrdersService {
	return &OrdersService{deps: d, orders: map[string]*ordersv1.Order{}}
}

// CreateOrder stores a new order and returns it with its ID.
func (s *OrdersService) CreateOrder(_ context.Context, req *ordersv1.CreateOrderRequest) (*ordersv1.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := &ordersv1.Order{
		Id:         fmt.Sprintf("o-%d", len(s.orders)+1),
		Customer:   req.GetCustomer(),
		TotalCents: req.GetTotalCents(),
	}
	s.orders[o.GetId()] = o
	return o, nil
}

// GetOrder returns one order by ID.
func (s *OrdersService) GetOrder(_ context.Context, req *ordersv1.GetOrderRequest) (*ordersv1.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[req.GetId()]
	if !ok {
		return nil, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found").
			WithMetadata("id", req.GetId())
	}
	return o, nil
}
```

Keep the existing `SayHello` method, or delete it from both the proto and the handler (and its tests) and run `weft gen` again.

Notice what the handler does **not** do: it does not check that `customer` is non-empty or `total_cents` positive (validation did), set a timeout (the resilience middleware did), log the request or record metrics (the logging and telemetry middleware did), or know whether the call came over HTTP or gRPC.

### Step 4: try it

```sh
go run ./cmd/orders
```

```sh
curl -s -XPOST localhost:8080/v1/orders -H 'content-type: application/json' \
     -d '{"customer":"ada","totalCents":4200}'
# {"id":"o-1","customer":"ada","totalCents":"4200"}

curl -s localhost:8080/v1/orders/o-1
# {"id":"o-1","customer":"ada","totalCents":"4200"}

curl -s -i localhost:8080/v1/orders/o-9 | sed -n '1p;$p'
# HTTP/1.1 404 Not Found
# {"code":"NOT_FOUND","reason":"ORDER_NOT_FOUND","message":"order not found","metadata":{"id":"o-9"}}

curl -s -XPOST localhost:8080/v1/orders -H 'content-type: application/json' -d '{"customer":"ada","totalCents":0}'
# 400 INVALID_ARGUMENT, metadata {"total_cents": "must be greater than 0"}
```

JSON uses protobuf's JSON mapping: field names are lowerCamelCase (`totalCents`; the original `total_cents` is accepted too) and 64-bit integers are strings in responses.

### Step 5: test it

Add to `internal/handler/handler_test.go`:

```go
func TestCreateAndGetOrder(t *testing.T) {
	s := handler.NewOrdersService(handler.Deps{})
	ctx := context.Background()

	created, err := s.CreateOrder(ctx, &ordersv1.CreateOrderRequest{Customer: "ada", TotalCents: 4200})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: created.GetId()})
	if err != nil || got.GetTotalCents() != 4200 {
		t.Fatalf("got %v, %v", got, err)
	}
	_, err = s.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: "missing"})
	if weft.CodeOf(err) != weft.CodeNotFound {
		t.Fatalf("missing order: err = %v", err)
	}
}
```

The scaffolded tests already show how to test over real HTTP (`httptest`) and gRPC (`bufconn`) without opening ports; copy them for new methods when the transport matters. Run:

```sh
go test ./...
```

### Step 6: check everything

```sh
weft check
```

`weft check` runs, in order:

| Step | Finds | Code |
|---|---|---|
| `gofmt` | unformatted files | WEFT1302 |
| `vet` | `go vet` findings | WEFT1303 |
| `gen` | `gen/` or `deploy/gen/` out of date with the protos, SQL or config | WEFT1301 |
| `test` | failing tests | WEFT1304 |
| `lint` | golangci-lint findings (skipped if not installed) | WEFT1305 |

It exits 1 when there are findings. `weft check --json` prints one JSON object (`"ok": true` when clean) for scripts and agents; `--skip lint,test` skips steps. Explain any code with `weft explain WEFT1301`.

## 1.8 The change workflow

Every change follows the same loop, which is also what the scaffolded `AGENTS.md` and `.claude/skills/weft-change` teach coding agents:

1. Edit the proto (and SQL under `db/` if you use a database), then `weft gen`.
2. Implement or change the handler in `internal/handler/`.
3. Return errors as `weft.NewError(code, "STABLE_REASON", "message")`.
4. Add a test next to the handler.
5. `weft check` until it passes.
6. Observe it locally with `weft dev run` ([chapter 15](15-local-dev-and-testing.md)).
7. Ship with `weft deploy plan` / `apply` ([chapter 17](17-deployment.md)).

Two rules to remember: never edit `gen/` or `deploy/gen/` by hand, and never edit `api/weft/v1/options.proto`.

## 1.9 Reading `main.go`

You rarely change `cmd/orders/main.go`, but it is worth reading once. In order, it:

1. Loads config: `config.Load(&cfg, config.OptionalFile("service.yaml"), config.Args(os.Args[1:]))` ([chapter 2](02-configuration.md)).
2. Builds the logger and telemetry: `weftotel.New(...)` and `tel.LogHandler(...)` ([chapter 6](06-observability.md)).
3. Builds **one** middleware list used by every transport ([chapter 4](04-lifecycle-and-middleware.md)):

   ```go
   mw := []weft.Middleware{
   	tel.Middleware(),                 // traces and RED metrics
   	middleware.Recovery(logger),      // panic → INTERNAL
   	middleware.Logging(logger),       // one line per request
   	resilience.Server(cfg.Resilience, resilience.Methods(ordersv1.OrdersServicePolicies)), // shedding, limits, timeouts
   	validate.Middleware(ordersv1.OrdersServiceValidation),                                 // buf.validate rules
   }
   ```

4. Creates the handler, the HTTP server and the gRPC server, and registers the handler on both:

   ```go
   httpSrv := whttp.NewServer(cfg.Transport.HTTP, whttp.Middleware(mw...), whttp.Logger(logger))
   ordersv1.RegisterOrdersServiceHTTPServer(httpSrv, svc)
   grpcSrv := wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.Middleware(mw...), wgrpc.Logger(logger))
   ordersv1.RegisterOrdersServiceServer(grpcSrv, svc)
   ```

5. Creates the admin server and the health checker, and serves the OpenAPI document.
6. Runs everything with `weft.New(cfg.App, weft.Logger(...), weft.Health(...), weft.Servers(tel, adminSrv, grpcSrv, httpSrv)).Run(ctx)`.

## Configuration introduced in this chapter

| Key | Default | Meaning |
|---|---|---|
| `app.name` | `""` (the scaffold sets it) | Service name in logs, metrics and traces |
| `transport.http.addr` | `:8080` | HTTP listen address |
| `transport.grpc.addr` | `:9090` | gRPC listen address |
| `admin.addr` | `:9091` | Admin listen address |

The full list of core keys is in [chapter 2](02-configuration.md#27-core-configuration-reference).

---

[← 0. Go primer](00-go-primer.md) · [Tutorial index](../tutorial.md) · Next: [2. Configuration →](02-configuration.md)
