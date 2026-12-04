# 0. Go primer for weft

[← Tutorial index](../tutorial.md) · Next: [1. Getting started →](01-getting-started.md)

This chapter covers only the Go you need to read and change a weft service. If you already write Go, skip to [chapter 1](01-getting-started.md). For a fuller introduction, take the [Tour of Go](https://go.dev/tour/) (about two hours).

## 0.1 Install Go

weft needs **Go 1.26 or later**.

```sh
go version            # go version go1.26.x darwin/arm64 (or newer)
```

If it is missing or older, download it from <https://go.dev/dl/>. Make sure `$(go env GOPATH)/bin` is on your `PATH`, because `go install` puts binaries (including `weft`) there:

```sh
export PATH="$PATH:$(go env GOPATH)/bin"     # add to ~/.zshrc or ~/.bashrc
```

## 0.2 Modules and packages

- A **module** is a versioned unit of code with a `go.mod` file at its root. Your service is one module; weft is a set of modules.
- A **package** is a directory of `.go` files inside a module. Every file starts with `package <name>`.
- You **import** a package by its module path plus directory: `import "github.com/ritwikmitra/go-weft/cache"`.
- An **alias** renames an import: `whttp "github.com/ritwikmitra/go-weft/transport/http"` lets you write `whttp.NewServer(...)`.
- A name starting with a **capital letter** is exported (public): `cache.New`. Lowercase names are private to their package.
- `package main` with a `func main()` builds into an executable. In weft services it lives in `cmd/<service>/`.
- `internal/` directories can only be imported by code in the same module.

Everyday commands:

| Command | What it does |
|---|---|
| `go build ./...` | Compile every package |
| `go run ./cmd/orders` | Compile and run the `orders` command |
| `go test ./...` | Run every test |
| `go test -race ./...` | Run tests with the data-race detector |
| `go mod tidy` | Add missing and remove unused dependencies in `go.mod` |
| `go get github.com/x/y@v1.2.3` | Add or upgrade a dependency |
| `go tool -modfile=tools/go.mod <tool>` | Run a tool pinned in a separate `go.mod` (weft uses this for buf, protoc plugins, sqlc and air) |
| `go doc github.com/ritwikmitra/go-weft/cache` | Read a package's documentation in the terminal |

`go doc` is the fastest way to see every function a weft package offers. Run `go doc -all <package>` inside your service directory.

## 0.3 Variables, functions and multiple return values

```go
name := "Ada"                    // declare and assign (type inferred)
var count int                    // declare with the zero value (0)

func greet(name string) (string, error) {   // two return values
	if name == "" {
		return "", errors.New("name is required")
	}
	return "Hello, " + name + "!", nil
}

msg, err := greet("Ada")
if err != nil {                  // the Go way to handle errors
	return err
}
```

`_` discards a value you do not need: `_, err := greet("Ada")`.

## 0.4 Structs, pointers and methods

```go
type Order struct {
	ID    string
	Total int64
}

o := Order{ID: "o-1", Total: 4200}   // a value
p := &o                              // a pointer to it
p.Total = 5000                       // fields are reached the same way through a pointer

func (o *Order) Discount(pct int64) { o.Total -= o.Total * pct / 100 }  // a method on *Order
```

Handlers in weft are methods on a service struct: `func (s *OrdersService) GetOrder(ctx context.Context, req *ordersv1.GetOrderRequest) (*ordersv1.Order, error)`.

## 0.5 Struct tags (how weft config works)

Struct tags are strings after a field that libraries read at run time. weft's config loader reads these:

```go
type Config struct {
	Addr    string        `yaml:"addr" default:":8080" doc:"Listen address."`
	Timeout time.Duration `yaml:"timeout" default:"2s" doc:"Call timeout."`
	Token   string        `yaml:"token" secret:"true" doc:"API token; printed redacted."`
}
```

`yaml` is the key in `service.yaml`, `default` the value used when nothing else sets it, `doc` the description `weft config defaults` prints. Chapter 2 lists every tag.

## 0.6 Interfaces

An interface lists methods. Any type that has those methods satisfies it automatically; there is no `implements` keyword.

```go
type Server interface {                     // weft.Server
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}
```

weft's HTTP server, gRPC server, Postgres pool, pub/sub runner, outbox relay and job runners all satisfy `weft.Server`, which is why you can hand all of them to `weft.Servers(...)`.

## 0.7 Errors

- An error is any value with an `Error() string` method. `nil` means success.
- `errors.Is(err, target)` and `errors.As(err, &target)` look through wrapped errors.
- `fmt.Errorf("loading order: %w", err)` wraps an error.

weft adds one error type, `*weft.Error`, with a **code** (like `NOT_FOUND`), a stable **reason** and a **message**:

```go
return nil, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found")
```

Chapter 3 explains the error model in full.

## 0.8 `context.Context`

Every handler receives a `ctx context.Context` as its first argument. It carries:

- the request's **deadline** (timeouts),
- **cancellation** (the client hung up),
- request-scoped values (trace ID, the authenticated caller).

Rules: always pass `ctx` on to databases, caches, other services and loggers (`logger.InfoContext(ctx, ...)`); never replace it with `context.Background()` inside a handler.

```go
ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)   // a tighter deadline
defer cancel()                                                   // always release it
```

## 0.9 Goroutines, `defer` and closures

- `go f()` runs `f` concurrently. weft starts its servers this way for you; you rarely need it in handlers.
- `defer f()` runs `f` when the surrounding function returns. Used for cleanup (`defer rows.Close()`).
- Functions are values: `func(ctx context.Context) error { return db.Ping(ctx) }` is a closure you can pass to `weft.Warmup(...)` or `checker.AddCheck(...)`.

## 0.10 Generics

Some weft types take **type parameters** in square brackets. You fill them in with your key and value types:

```go
// A cache from string keys to *Order values.
orders, err := cache.New("orders", cfg.Caches.Get("orders"), cache.Options[string, *Order]{
	Source: loadOrder,          // func(ctx context.Context, id string) (*Order, error)
})

// A loader that coalesces calls by int64 key.
getUser := load.New(q.GetUser)  // types inferred from q.GetUser's signature
```

## 0.11 Tests

Test files end in `_test.go` and contain functions `func TestXxx(t *testing.T)`:

```go
func TestGreet(t *testing.T) {
	got, err := greet("Ada")
	if err != nil || got != "Hello, Ada!" {
		t.Fatalf("got %q, %v", got, err)
	}
}
```

Run them with `go test ./...`; `weft check` runs them too.

## 0.12 Protocol Buffers in one minute

weft APIs are written in [Protocol Buffers](https://protobuf.dev/) (`.proto` files): a language-neutral description of messages and RPC methods.

```proto
syntax = "proto3";
package orders.v1;

service OrdersService {
  rpc GetOrder(GetOrderRequest) returns (Order);
}

message GetOrderRequest { string id = 1; }       // field name, type and a unique number
message Order { string id = 1; int64 total = 2; }
```

`weft gen` compiles them (with `buf` and protoc plugins) into Go types (`ordersv1.Order`), a gRPC server interface (`ordersv1.OrdersServiceServer`), HTTP routes, validation checks and more, all under `gen/`. Getters such as `req.GetId()` are safe to call on nil messages.

Field numbers must never change once published; add new fields with new numbers. `buf breaking` (run in the generated CI) catches incompatible changes.

---

[← Tutorial index](../tutorial.md) · Next: [1. Getting started →](01-getting-started.md)
