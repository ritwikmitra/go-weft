# 14. MCP: tools for AI agents

[← 13. Feature flags](13-feature-flags.md) · [Tutorial index](../tutorial.md) · Next: [15. Local development and testing →](15-local-dev-and-testing.md)

**Packages and commands:** `weft/mcp` (separate module; `--with mcp`), and the `weft mcp` command.

The [Model Context Protocol](https://modelcontextprotocol.io/) lets AI agents call tools. weft uses it in two separate ways:

| | What | Who uses it |
|---|---|---|
| **Your service's tools** (`weft/mcp`) | Selected RPC methods of your service, served as MCP tools over streamable HTTP | Agents that use your service (support bots, internal assistants) |
| **`weft mcp`** | weft's own CLI as MCP tools over stdio: scaffold, gen, check, test, telemetry queries, deploy plans | Coding agents working **on** your service (Claude Code, other MCP clients) |

## 14.1 Expose service methods as tools

```sh
weft new orders --module github.com/you/orders --with mcp
```

Mark each method agents may call with `mcp: true`:

```proto
// GetOrder returns one order by ID, with its customer and total in cents.
// Use it to answer questions about a specific order.
rpc GetOrder(GetOrderRequest) returns (Order) {
  option (google.api.http) = {get: "/v1/orders/{id}"};
  option (weft.v1.method) = {timeout: "200ms", mcp: true};
}

// GetOrderRequest is the request for GetOrder.
message GetOrderRequest {
  // Order ID, as returned by CreateOrder (for example "o-42").
  string id = 1 [(buf.validate.field).string.min_len = 1];
}
```

`weft gen` generates `ordersv1.OrdersServiceMCPTools(svc)`:

- the tool name from the service and method (e.g. `orders_get_order`),
- the **method comment** as the tool description,
- a JSON Schema of the **request message**, with field comments and validation rules, as the input schema,
- the `idempotent` policy as a hint to agents.

So write comments for a reader who has never seen your code. Request messages must be JSON objects; anything else fails `weft gen` (WEFT1505).

`main.go` (from the scaffold):

```go
import weftmcp "github.com/ritwikmitra/go-weft/mcp"

mcpSrv := weftmcp.NewServer(cfg.MCP, ordersv1.OrdersServiceMCPTools(svc),
	weftmcp.Name(cfg.App.Name, cfg.App.Version),
	weftmcp.Middleware(mw...),          // the same chain as HTTP and gRPC
	weftmcp.Logger(logger))
app := weft.New(cfg.App, weft.Servers(tel, adminSrv, grpcSrv, httpSrv, mcpSrv))
```

The endpoint is `http://<host>:9092/mcp` (streamable HTTP). Tool calls:

- run through the **same middleware** as other requests, with transport kind `mcp` and the request's HTTP headers, so `authn` (bearer tokens), rate limits, timeouts and validation all apply, and calls show up in traces and RED metrics;
- return errors as `{code, reason, message}`;
- refuse cross-site browser requests (403), so a web page cannot call tools with a user's network access;
- close idle sessions after `mcp.session_timeout`.

Try it with any MCP client, for example:

```sh
claude mcp add --transport http orders http://localhost:9092/mcp
```

`mcpSrv.Handler()` returns the endpoint as an `http.Handler` if you prefer to mount it on another server. In Kubernetes, `weft gen` adds the MCP port to the Service, the container and the callers-only mesh policy; expose it like any API, only to allowed callers.

## 14.2 `weft mcp`: weft's tools for coding agents

Every scaffolded service has `.mcp.json` registering `weft mcp`, so MCP-aware editors and agents pick it up automatically. To add it to Claude Code by hand:

```sh
claude mcp add weft -- weft mcp
```

| Tool | Does | Read-only |
|---|---|---|
| `scaffold` | `weft new` | |
| `gen` | `weft gen` | |
| `check` | `weft check --json`; `ok: true` means done; findings carry WEFT codes | |
| `test` | `go test` | |
| `bench` | `go test -bench -benchmem` | |
| `explain` | Explain a WEFT code | yes |
| `config` | Defaults, effective values or schema | yes |
| `deploy_plan` | `weft deploy plan`: builds, diffs, returns a digest | |
| `platform_status` | `weft platform status` | yes |
| `traces` | Recent traces of a service (Tempo) | yes |
| `trace` | All spans of one trace | yes |
| `logs` | Recent log lines (Loki), each with `trace_id` | yes |
| `slo_status` | Request rate, server-fault share and p99 per operation (Prometheus) | yes |

Guardrails:

- There is **no apply tool**: `deploy_plan` returns a diff and a digest; a person runs `weft deploy apply --approve <digest>`.
- Every call is appended to an **audit log** (JSON lines). A call whose entry cannot be written is reported to the agent as failed.
- Service names and trace IDs are checked before they go into queries; tool arguments cannot become CLI flags or point outside the repository.
- Build tools run this same `weft` binary with `--json`, so they behave exactly like the CLI.

| Flag | Default | Meaning |
|---|---|---|
| `--grafana` | `http://localhost:3000` | Grafana whose Tempo, Loki and Prometheus data sources the telemetry tools query (the `weft dev` stack) |
| `--audit-log` | `audit.jsonl` in the user config directory (`~/.config/weft/` on Linux, `~/Library/Application Support/weft/` on macOS) | Where every call is appended |

### The agent context files

`weft new` also writes files that teach agents the workflow (chapter 1.8):

| File | Purpose |
|---|---|
| `AGENTS.md` | Layout, commands, rules, and how each feature is used in this service |
| `CLAUDE.md` | Imports `AGENTS.md` for Claude Code |
| `.mcp.json` | Registers `weft mcp` |
| `.claude/skills/weft-change/` | A skill describing the edit → gen → check → observe → plan loop |

## Configuration reference

### `mcp` (package `mcp`)

| Key | Default | Meaning |
|---|---|---|
| `mcp.addr` | `:9092` | Listen address of the MCP endpoint (streamable HTTP at `/mcp`) |
| `mcp.session_timeout` | `10m` | Close an agent's session after this long without a request; `0` keeps sessions until the agent closes them |

Related error codes: WEFT1101 (server failed to start, e.g. the port is taken), WEFT1505 (invalid `weft.v1` option, including a request that is not a JSON object).

---

[← 13. Feature flags](13-feature-flags.md) · [Tutorial index](../tutorial.md) · Next: [15. Local development and testing →](15-local-dev-and-testing.md)
