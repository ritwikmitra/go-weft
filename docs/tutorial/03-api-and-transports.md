# 3. APIs, transports and errors

[← 2. Configuration](02-configuration.md) · [Tutorial index](../tutorial.md) · Next: [4. App lifecycle, health and middleware →](04-lifecycle-and-middleware.md)

A weft API is written once, in a `.proto` file, and served over HTTP/JSON and gRPC (and optionally Connect and MCP) by the same handler. This chapter covers how routes are declared, what `weft gen` produces, how errors look on each transport and how to add routes the proto cannot express.

## 3.1 The proto file

```
api/
├── orders/v1/orders.proto     ← package orders.v1 → Go package ordersv1 in gen/orders/v1
└── weft/v1/options.proto      ← weft's options; never edit
```

Conventions the scaffold follows (and `buf lint` with the `STANDARD` rules checks):

- One package per API version: `orders.v1`. A breaking change becomes `orders.v2`, served side by side.
- Each RPC has its own request message (`GetOrderRequest`), even if it holds one field.
- Comments on services, methods, messages and fields are kept: they become the OpenAPI descriptions and MCP tool descriptions, so write them for a reader.
- Imports available out of the box (from `buf.yaml` deps): `google/api/annotations.proto` (HTTP routes), `buf/validate/validate.proto` (validation, chapter 5), `weft/v1/options.proto` (policies, chapter 7).

## 3.2 HTTP routes from `google.api.http`

weft's code generator (`protoc-gen-weft-http`) reads [google.api.http](https://cloud.google.com/endpoints/docs/grpc/transcoding) annotations:

```proto
rpc GetOrder(GetOrderRequest) returns (Order) {
  option (google.api.http) = {get: "/v1/orders/{id}"};
}
```

### Methods

`get`, `post`, `put`, `patch`, `delete`, and `custom: {kind: "HEAD", path: "..."}`.

### Where request fields come from

| Source | Rule | Example |
|---|---|---|
| Path variables | `{field}`, nested `{a.b}`, a pattern `{name=shelves/*}`, or a trailing catch-all `{path=**}` | `get: "/v1/{name=shelves/*/books/*}"` |
| Body | `body: "*"`: the whole JSON body is the request (path variables still apply); `body: "order"`: the body is the top-level field `order`; no `body`: no body is read | `post: "/v1/orders", body: "*"` |
| Query string | Every field not bound by the path or body, when `body` is not `"*"` | `GET /v1/orders?customer=ada&page_size=10` |

Further rules:

- Bodies must be JSON (`Content-Type: application/json`); anything else is `INVALID_ARGUMENT` with reason `UNSUPPORTED_MEDIA_TYPE`, and malformed JSON is reason `BAD_REQUEST` (WEFT1201).
- Unknown query parameters are ignored. Map fields cannot be set from the path or query.
- `response_body` is not supported (`weft gen` fails); the whole response message is returned.
- `additional_bindings` add more routes for the same method:

  ```proto
  option (google.api.http) = {
    get: "/v1/orders/{id}"
    additional_bindings {get: "/v1/customers/{customer}/orders/{id}"}
  };
  ```

- **Default routes**: a method *without* a `google.api.http` option still gets `POST /<package>.<Service>/<Method>` with `body: "*"`, so every unary method is reachable over HTTP. A method *with* an annotation gets only the routes it declares.
- Streaming RPCs are served over gRPC only.

JSON follows protobuf's JSON mapping (`protojson`): field names are lowerCamelCase in responses (`totalCents`) and either form is accepted in requests; 64-bit integers are strings; enums are names; `google.protobuf.Timestamp` is RFC 3339.

### Generator options

The plugin's options go in `buf.gen.yaml`, on the `protoc-gen-weft-http` entry:

```yaml
  - local: [go, tool, -modfile=tools/go.mod, protoc-gen-weft-http]
    out: gen
    opt: [paths=source_relative, default_routes=false, validate_engine=off]
```

| Option | Default | Meaning |
|---|---|---|
| `default_routes` | `true` | Add `POST /pkg.Service/Method` for methods without `google.api.http` |
| `openapi` | `true` | Write an OpenAPI 3.1 document per service |
| `validate_engine` | `auto` | `auto`: generated checks, protovalidate for the rest; `off`: generated checks only (a rule that needs protovalidate fails `weft gen`); `all`: protovalidate for every message. See [chapter 5](05-validation.md) |

## 3.3 What `weft gen` produces

For `api/orders/v1/orders.proto` with `service OrdersService`, `gen/orders/v1/` contains:

| File | Contents | Used in |
|---|---|---|
| `orders.pb.go` | Message types (`ordersv1.Order`, ...) | everywhere |
| `orders_grpc.pb.go` | `OrdersServiceServer` interface, `RegisterOrdersServiceServer`, `NewOrdersServiceClient` | `main.go`, clients |
| `orders_http.pb.go` | `OrdersServiceHTTPServer` interface, `RegisterOrdersServiceHTTPServer` | `main.go` |
| `orders_weft.pb.go` | `OrdersServicePolicies` (from `weft.v1` options) | `resilience.Server`, `resilience.NewClient` |
| `orders_validate.pb.go` | `ValidateWeft()` methods, `OrdersServiceValidation` | `validate.Middleware` |
| `orders_openapi.pb.go`, `orders.OrdersService.openapi.json` | `OrdersServiceOpenAPI` (a string constant) and the same document as a file | `admin.Server.OpenAPI`, client generators |
| `orders_mcp.pb.go` | `OrdersServiceMCPTools(svc)` (only for methods with `mcp: true`) | `mcp.NewServer` |
| `gen/db/` | sqlc query code, when the service has `sqlc.yaml` | handlers |

`weft gen` also writes `deploy/gen/` from the `mesh:` and `deploy:` config (chapters 16–17). `weft gen --code-only` skips the manifests. `weft check` fails with WEFT1301 when any of it is stale.

## 3.4 The error model

Every transport uses one error type, `*weft.Error`:

```go
type Error struct {
	Code     Code              // canonical code, e.g. weft.CodeNotFound
	Reason   string            // stable machine-readable reason, e.g. "ORDER_NOT_FOUND"
	Message  string            // human-readable, may change
	Metadata map[string]string // details, e.g. {"id": "o-9"}
}
```

Clients (and AI agents) branch on **Code** and **Reason**, never on Message.

### Creating errors

```go
weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found")
weft.Errorf(weft.CodeFailedPrecondition, "ORDER_PAID", "order %s is already paid", id)
weft.NewError(weft.CodeInvalidArgument, "BAD_COUPON", "coupon expired").WithMetadata("coupon", code)

// Keep the underlying error for logs, but never send it to the client:
weft.Wrap(err, weft.CodeUnavailable, "DB_UNAVAILABLE", "could not load the order")
```

Any other error a handler returns (`fmt.Errorf(...)`, a driver error) becomes `INTERNAL` with a generic message, so internal details never leak; the original is logged. Context errors become `CANCELLED` and `DEADLINE_EXCEEDED`.

### Inspecting errors

```go
weft.CodeOf(err) == weft.CodeNotFound       // code of any error (CodeOK for nil)
var we *weft.Error
if errors.As(err, &we) && we.Reason == "ORDER_NOT_FOUND" { ... }

var ErrNotFound = weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found")
errors.Is(err, ErrNotFound)                 // true for any error with the same code and reason
```

### Codes, HTTP statuses and server faults

| Code | HTTP | Server fault | Typical use |
|---|---|---|---|
| `CodeCanceled` (`CANCELLED`) | 499 | | caller went away |
| `CodeUnknown` | 500 | yes | |
| `CodeInvalidArgument` | 400 | | bad input (validation) |
| `CodeDeadlineExceeded` | 504 | yes | timeout |
| `CodeNotFound` | 404 | | missing entity |
| `CodeAlreadyExists` | 409 | | duplicate create |
| `CodePermissionDenied` | 403 | | authorized caller, forbidden action |
| `CodeResourceExhausted` | 429 | | rate / concurrency limits |
| `CodeFailedPrecondition` | 400 | | state does not allow it |
| `CodeAborted` | 409 | | concurrency conflict |
| `CodeOutOfRange` | 400 | | |
| `CodeUnimplemented` | 501 | yes | |
| `CodeInternal` | 500 | yes | bug |
| `CodeUnavailable` | 503 | yes | dependency down, load shed; retryable |
| `CodeDataLoss` | 500 | yes | |
| `CodeUnauthenticated` | 401 | | missing or bad credential |

"Server fault" (`Code.ServerFault()`) is weft's single definition of a failure of the service itself: such requests are logged at error level, mark their trace span failed, count against SLOs and canary analysis, and trip breakers. Client errors (400s) do none of that.

### On the wire

HTTP: the status above, with a JSON body:

```json
{"code":"NOT_FOUND","reason":"ORDER_NOT_FOUND","message":"order not found","metadata":{"id":"o-9"}}
```

gRPC: a `google.rpc.Status` with the code and message and a `google.rpc.ErrorInfo` detail (domain `weft`) carrying the reason and metadata. Go clients built with `wgrpc.NewClient` get `*weft.Error` back; for other connections convert with `wgrpc.FromStatus(err)`.

When you return an error you got from **another** service, map it to your own code and reason first: the callee's `PERMISSION_DENIED` describes *your* request to it, not your caller's.

## 3.5 Registering the handler on each transport

```go
svc := handler.NewOrdersService(deps)

httpSrv := whttp.NewServer(cfg.Transport.HTTP, whttp.Middleware(mw...), whttp.Logger(logger))
ordersv1.RegisterOrdersServiceHTTPServer(httpSrv, svc)

grpcSrv := wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.Middleware(mw...), wgrpc.Logger(logger))
ordersv1.RegisterOrdersServiceServer(grpcSrv, svc)
```

Options of `whttp.NewServer`: `Middleware(...)`, `Logger(...)`, `Listener(net.Listener)` (tests). Options of `wgrpc.NewServer`: the same, plus `ServerOptions(...grpc.ServerOption)` as an escape hatch (for example a codec, chapter 10). The gRPC server always registers the standard health service (`grpc.health.v1.Health`) and, with `transport.grpc.reflection`, reflection; neither runs through the middleware chain, so probes create no logs or spans.

Several services in one binary: register each on the same two servers and pass each one's policies and validation plan:

```go
resilience.Server(cfg.Resilience, resilience.Methods(ordersv1.OrdersServicePolicies, refundsv1.RefundsServicePolicies))
```

## 3.6 Hand-written HTTP routes

For things the proto cannot express (file downloads, webhooks with fixed payloads, server-sent events), use the HTTP server directly.

**Through the middleware chain** (telemetry, logging, resilience, auth all apply): register a `whttp.Route`:

```go
httpSrv.Register(whttp.Route{
	Method:    "POST",
	Path:      "/v1/webhooks/payments",
	Operation: "/orders.v1.Webhooks/Payment",       // used in logs, metrics, policies
	Decode: func(r *http.Request) (any, error) {    // body → request value
		var ev PaymentEvent
		return &ev, json.NewDecoder(r.Body).Decode(&ev)
	},
	Handler: func(ctx context.Context, req any) (any, error) {
		return handlePayment(ctx, req.(*PaymentEvent))
	},
	Encode: func(w http.ResponseWriter, _ *http.Request, reply any) error {
		return json.NewEncoder(w).Encode(reply)
	},
})
```

`codec/sonic` provides fast generic `Decode`/`Encode` functions for such routes ([chapter 10](10-caching.md#108-codecs)).

**Outside the chain** (plain `net/http`; wrap it with your own net/http middleware):

```go
httpSrv.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(assets))))
```

`whttp.WriteError(w, err)` writes any error in the weft JSON format with the right status, for use in such handlers.

## 3.7 Connect, gRPC-Web and browsers (`transport/connect`)

`weft/transport/connect` serves [connect-go](https://connectrpc.com/) handlers through the weft middleware chain on the existing HTTP port. One handler then speaks the Connect protocol, gRPC and gRPC-Web, so browsers can call the service without a proxy.

1. Add the plugin to the service's tools:

   ```sh
   go get -tool -modfile=tools/go.mod connectrpc.com/connect/cmd/protoc-gen-connect-go
   go get github.com/ritwikmitra/go-weft/transport/connect
   ```

2. Generate handlers with the `simple` option, so they call the same methods as the gRPC server. Add to `buf.gen.yaml`:

   ```yaml
     - local: [go, tool, -modfile=tools/go.mod, protoc-gen-connect-go]
       out: gen
       opt: [paths=source_relative, simple]
   ```

3. `weft gen`, then mount the handler in `main.go` with the same middleware:

   ```go
   import weftconnect "github.com/ritwikmitra/go-weft/transport/connect"

   httpSrv.Handle(ordersv1connect.NewOrdersServiceHandler(svc, weftconnect.Middleware(mw...)))
   ```

Middleware sees `transport.KindConnect` (`connect_rpc`) as the transport kind; errors reach clients with their weft codes. Streaming calls get the transport context but no middleware. grpc-go stays the default gRPC server because it is faster. `transport.http.h2c` (on by default) lets gRPC clients use the HTTP port without TLS.

## 3.8 Calling other services

Dial other weft services with `wgrpc.NewClient`, adding telemetry and resilience:

```go
ordersPolicies := resilience.NewClient("orders", cfg.Resilience, ordersv1.OrdersServicePolicies)
conn, err := wgrpc.NewClient("dns:///orders.orders.svc:9090",
	tel.GRPCClient(),                    // continue the trace (chapter 6)
	wgrpc.Resilience(ordersPolicies),    // callee's timeouts, breaker, retries (chapter 7)
)
orders := ordersv1.NewOrdersServiceClient(conn)
app := weft.New(cfg.App, weft.Warmup(wgrpc.Warm(conn)), ...)   // dial before reporting ready (chapter 4)
```

Inside the mesh the connection is plain text; the mesh adds mutual TLS. For HTTP dependencies use `&http.Client{Transport: tel.HTTPTransport(nil)}` and wrap calls with `weft/load` guards (chapter 7).

---

[← 2. Configuration](02-configuration.md) · [Tutorial index](../tutorial.md) · Next: [4. App lifecycle, health and middleware →](04-lifecycle-and-middleware.md)
