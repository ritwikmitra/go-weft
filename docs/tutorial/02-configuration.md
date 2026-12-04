# 2. Configuration

[← 1. Getting started](01-getting-started.md) · [Tutorial index](../tutorial.md) · Next: [3. APIs, transports and errors →](03-api-and-transports.md)

weft loads all configuration **once, at startup**, into one Go struct (`internal/conf.Config`). Every field has a default, so a service runs with no file at all; you write down only what you change. A mistake (an unknown key, a bad value) stops the service before it serves anything.

## 2.1 The four layers

Each layer overrides the one before it:

```
struct-tag defaults  →  service.yaml  →  WEFT_* environment variables  →  --set flags
     (in the code)        (the file)         (Kubernetes secrets, CI)        (one-off overrides)
```

Example: the HTTP port.

```sh
go run ./cmd/orders                                   # :8080, the default
echo 'transport: {http: {addr: ":8081"}}' >> service.yaml
go run ./cmd/orders                                   # :8081, from the file
WEFT_TRANSPORT_HTTP_ADDR=:8082 go run ./cmd/orders    # :8082, env beats the file
WEFT_TRANSPORT_HTTP_ADDR=:8082 go run ./cmd/orders --set transport.http.addr=:8083   # :8083, flag beats env
```

### The file

`main.go` loads `service.yaml` from the working directory **if it exists** (`config.OptionalFile("service.yaml")`). To load another file, which then **must** exist:

```sh
go run ./cmd/orders --config config/prod.yaml     # or -c
```

In Kubernetes, `weft gen` packs `service.yaml` into a ConfigMap and mounts it (chapter 17), so the same file works locally and in the cluster.

### Environment variables

The variable name is `WEFT_` plus the key in upper case with dots replaced by underscores:

| Key | Variable |
|---|---|
| `transport.http.addr` | `WEFT_TRANSPORT_HTTP_ADDR` |
| `postgres.url` | `WEFT_POSTGRES_URL` |
| `resilience.retry.max_attempts` | `WEFT_RESILIENCE_RETRY_MAX_ATTEMPTS` |

`weft config defaults` prints the variable next to each key. A field can name its own variable with an `env:"PORT"` tag.

### `--set` flags

```sh
go run ./cmd/orders --set app.log.level=debug --set telemetry.sample_ratio=1
```

`--set` takes exactly one `KEY=VALUE` and can be repeated. Through `weft dev run`, pass service flags after `--`: `weft dev run -- --set app.log.level=debug`.

## 2.2 Value formats

The same parsing rules apply to defaults, environment variables and `--set`:

| Type | Examples | Notes |
|---|---|---|
| string | `:8080`, `info` | as is |
| number, bool | `0.25`, `64`, `true` | YAML scalars |
| duration | `250ms`, `2s`, `1m30s`, `168h` | Go duration syntax; no `d` unit (use `720h` for 30 days) |
| size (`config.Bytes`) | `512`, `64KiB`, `4MiB`, `1GiB` | `KB`/`MB`/`GB` are read as binary units too |
| list of strings | `web,billing.finance` or `[web, billing.finance]` | comma-separated, or a YAML list |
| map / section of named entries | `'{users: {ttl: 1m}}'` | a YAML value; see below |

**Named sections** (`dependencies`, `caches`, `jobs.queues`, `deploy.queues`) are maps whose every entry starts from the defaults of its type, so an entry lists only what it changes:

```yaml
caches:
  users:  {ttl: 1m, l1: {max_entries: 50000}}   # other fields keep cache defaults
  orders: {}                                     # all defaults
```

Because the entry names are yours, `--set caches.users.ttl=1m` is **not** a known key (WEFT1002). Override the whole section instead: `WEFT_CACHES='{users: {ttl: 1m}}'` or `--set 'caches={users: {ttl: 1m}}'`.

## 2.3 Validation at startup

`config.Load` refuses to start the service when:

| Problem | Code | Example |
|---|---|---|
| The file cannot be read (or a required `--config` file is missing) | WEFT1001 | `--config prod.yaml` with no such file |
| A key does not exist | WEFT1002 | `app: {nme: x}` → `field nme not found in type weft.Config` |
| A value cannot be parsed, or a flag is malformed | WEFT1003 | `--set app.stop_timeout=soon` |
| A value is not allowed | WEFT1004 | `app.log.level: verbose` → `is not one of debug, info, warn, error` |

Unknown keys are errors on purpose: a typo in a YAML file never silently becomes a default.

## 2.4 Printing the configuration

Every service binary understands `--print-config`; the `weft config` command runs it for you:

```sh
weft config defaults                       # every key, its default, its doc and its env var
weft config effective                      # values after file, env and flags, with where each came from
weft config effective -- --set app.log.level=debug   # pass service flags after --
weft config schema                         # JSON Schema (draft 2020-12)
go run ./cmd/orders --print-config effective          # the same, without the CLI
```

Fields tagged `secret:"true"` (database URLs with passwords, tokens) are printed **redacted** in every mode. Point your editor's YAML extension at the schema (`weft config schema > service.schema.json`) for completion and inline docs.

## 2.5 Adding your own settings

Add a section to `internal/conf/conf.go`. Every field needs a `yaml` key, a `default` and a `doc`; credentials also get `secret:"true"`.

```go
// Payments configures the payment provider client.
type Payments struct {
	BaseURL  string        `yaml:"base_url" default:"https://api.payments.example" doc:"Payment provider API."`
	APIKey   string        `yaml:"api_key" secret:"true" doc:"API key; set WEFT_PAYMENTS_API_KEY from a secret."`
	Timeout  time.Duration `yaml:"timeout" default:"2s" doc:"Timeout of one call."`
	Currency string        `yaml:"currency" default:"EUR" enum:"EUR,USD,GBP" doc:"Settlement currency."`
}

type Config struct {
	// ... existing fields ...
	Payments Payments `yaml:"payments"`
}
```

Then use `cfg.Payments` in `main.go` (pass it into `handler.Deps` or a client). The supported tags:

| Tag | Meaning |
|---|---|
| `yaml:"key"` | Key name (defaults to snake_case of the field name) |
| `default:"..."` | Default value, parsed like an environment variable |
| `doc:"..."` | Description, printed by `weft config defaults` and in the schema |
| `enum:"a,b,c"` | Allowed values |
| `required:"true"` | Must be non-zero after loading |
| `env:"NAME"` | Exact environment variable name instead of `WEFT_...` |
| `secret:"true"` | A credential: redacted when printed |

For checks the tags cannot express, give the struct a `Validate() error` method; it runs after loading and failures are WEFT1004:

```go
func (p *Payments) Validate() error {
	if p.Timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	return nil
}
```

For a section of named entries of your own, use `config.Map[T]` and read an entry with `.Get(name)` (missing names return `T`'s defaults):

```go
Partners config.Map[Partner] `yaml:"partners" doc:"Partner APIs by name."`
// ...
p := cfg.Partners.Get("acme")
```

In tests, build a config with defaults applied: `cfg := config.Defaults[conf.Config]()` or `config.ApplyDefaults(&cfg)`.

## 2.6 Secrets

- Never put credentials in `service.yaml`: it is deployed as a ConfigMap, readable by anyone who can read the namespace.
- Put them in environment variables backed by Kubernetes Secrets. List the Secrets under `deploy.secret_env` and every key of each becomes an environment variable (chapter 17):

  ```yaml
  deploy:
    secret_env: [orders-secrets]   # contains WEFT_POSTGRES_URL, WEFT_PAYMENTS_API_KEY, ...
  ```

- Tag credential fields `secret:"true"` so `--print-config` and the agent tools never show them.

## 2.7 Core configuration reference

These sections exist in every service. Later chapters list the sections their features add.

### `app` (package `weft`)

| Key | Default | Meaning |
|---|---|---|
| `app.name` | `""` | Service name, used in logs, metrics and traces (the scaffold sets it) |
| `app.version` | `dev` | Service version, usually set by the build |
| `app.stop_timeout` | `30s` | Maximum time for graceful shutdown (WEFT1102 if exceeded) |
| `app.drain_delay` | `0s` | Time between reporting not-ready and stopping servers; the generated Kubernetes workload sets `5s` |
| `app.warmup_timeout` | `30s` | Maximum time from start to ready (servers listening and warmers done); `0` = no limit; exceeding it stops the App (WEFT1103) |
| `app.memory_limit_ratio` | `0.9` | Share of the container memory limit used as the Go memory limit; `0` leaves it unset; `GOMEMLIMIT` overrides it |
| `app.log.level` | `info` | `debug`, `info`, `warn` or `error` |
| `app.log.format` | `json` | `json` or `text` (the scaffold sets `text` for local readability) |

### `transport.http` (package `transport/http`)

| Key | Default | Meaning |
|---|---|---|
| `addr` | `:8080` | Listen address |
| `read_header_timeout` | `5s` | Time allowed to read request headers |
| `read_timeout` | `30s` | Time allowed to read the whole request |
| `write_timeout` | `30s` | Time allowed to write the response |
| `idle_timeout` | `2m` | Keep-alive idle timeout |
| `max_body` | `4MiB` | Maximum request body size (larger bodies are refused) |
| `h2c` | `true` | Accept HTTP/2 without TLS (inside the mesh, which provides mTLS) |

### `transport.grpc` (package `transport/grpc`)

| Key | Default | Meaning |
|---|---|---|
| `addr` | `:9090` | Listen address |
| `max_recv_msg` | `4MiB` | Maximum inbound message size |
| `max_send_msg` | `4MiB` | Maximum outbound message size |
| `max_header_list` | `1MiB` | Maximum request metadata size (grpc-go's own default is 16MiB) |
| `keepalive` | `30s` | Ping idle clients after this long |
| `keepalive_timeout` | `10s` | Close the connection if a ping is not answered in this time |
| `max_connection_age` | `0s` | Close connections after this age so clients rebalance; `0` disables |
| `reflection` | `true` | Serve gRPC reflection (grpcurl, agents) |

### `admin` (package `admin`)

| Key | Default | Meaning |
|---|---|---|
| `admin.addr` | `:9091` | Admin listen address (health, pprof, OpenAPI, metrics). Never expose it publicly |
| `admin.pprof` | `true` | Serve `/debug/pprof/` |

### Other sections in every service

| Section | Chapter |
|---|---|
| `telemetry` | [6. Observability](06-observability.md#configuration-reference) |
| `resilience`, `dependencies` | [7. Resilience](07-resilience.md#configuration-reference) |
| `mesh` | [16. Mesh and platform](16-mesh-and-platform.md#configuration-reference) |
| `deploy` | [17. Deployment](17-deployment.md#configuration-reference) |

---

[← 1. Getting started](01-getting-started.md) · [Tutorial index](../tutorial.md) · Next: [3. APIs, transports and errors →](03-api-and-transports.md)
