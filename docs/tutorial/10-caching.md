# 10. Caching

[← 9. Messaging and the outbox](09-messaging.md) · [Tutorial index](../tutorial.md) · Next: [11. Authentication and authorization →](11-auth.md)

**Packages:** `weft/cache` (core, standard library only); tiers `weft/cache/otter` (in process), `weft/cache/redis` (Redis/Valkey, go-redis), `weft/cache/rueidis` (Redis with client-side caching), `weft/cache/natskv` (NATS KV); filter `weft/cache/bloom`; codecs `weft/codec/sonic`, `weft/codec/vtproto`. All except `cache` are separate modules. **Scaffold:** `--with redis` (with `postgres`, an example cache is built).

## 10.1 The model

`weft/cache` is a **read-through** cache: you give it a **source** (a function that loads one key, usually a database query) and it serves `Get` from up to two tiers in front:

```
Get(key) ─► L1 (in process, per replica: otter)
               │ miss
               ▼
            L2 (shared by replicas: Redis / Valkey / NATS KV)
               │ miss
               ▼
            Source (database, API)   ── under a lease, so only one replica loads a key
```

What it handles for you:

| Problem | Mechanism | Setting |
|---|---|---|
| Stampede on a hot key in one replica | Per-key coalescing: one load per key per process | always |
| Stampede across replicas | A distributed **lease** in L2: one replica loads, the others wait for its value | `lease` |
| Latency spikes when hot keys expire | **Stale-while-revalidate**: past `soft_ttl`, serve the old value and refresh in the background | `soft_ttl` |
| Synchronised expiry | **XFetch** early refresh (probability rises near expiry) and TTL **jitter** | `early_refresh`, `jitter` |
| Lookups of keys that do not exist | **Tombstones**: a `NOT_FOUND` from the source is cached | `negative_ttl` |
| Lookups of keys that never existed (penetration) | Optional Bloom **filter** answers `NOT_FOUND` without touching L2 or the source | `Options.Filter` |
| Source outage | **stale-if-error**: serve a value up to this long past its TTL | `stale_if_error` |
| Slow or dead L2 | Each L2 call is bounded; a failing L2 trips a breaker and is skipped | `l2_timeout` |
| Stale copies on other replicas after a write | `Invalidate` broadcasts to every replica | `Options.Broadcast` |
| Changing the cached type | Bump `version`: it is part of every shared key | `version` |
| Cold start | `Warmer` preloads hot keys before the replica reports ready | `cache.Warmer` |

## 10.2 With the scaffold

```sh
weft new orders --module github.com/you/orders --with postgres,nats,redis
weft dev up     # Postgres, NATS and Valkey 8 on localhost:6379
```

`service.yaml`:

```yaml
redis:
  url: redis://localhost:6379/0     # in production: WEFT_REDIS_URL from a secret
caches:
  greetings:                        # each entry lists only what it changes
    ttl: 1m
    soft_ttl: 50s
```

`wiring.go` builds the cache:

```go
rdb, err := redis.Connect(ctx, w.cfg.Redis)                        // pings (WEFT1805)
obs, err := w.tel.CacheObserver()                                  // metrics
c := w.cfg.Caches.Get("greetings")                                 // the entry, over cache.Config defaults
greetings, err := cache.New("greetings", c, cache.Options[string, int64]{
	Source:    db.New(w.deps.DB.Unwrap()).CountGreetings,          // func(ctx, string) (int64, error)
	L1:        otter.New[int64](c.L1.MaxEntries),
	L2:        rdb,                                                // also the Leaser
	Broadcast: natsps.NewBroadcaster(w.broker.Conn()),             // or rdb (Redis pub/sub) without NATS
	Observer:  obs,
	Logger:    w.logger,
})
w.closers = append(w.closers, greetings.Close)
w.deps.Greetings = greetings
```

Redis is **not** a readiness check: the cache keeps serving from L1 and the source while Redis is down.

## 10.3 Building a cache

```go
type Order struct { ID string; Customer string; TotalCents int64 }

loadOrder := func(ctx context.Context, id string) (*Order, error) {
	row, err := q.GetOrder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "order not found")   // → tombstone
	}
	if err != nil {
		return nil, weft.Wrap(err, weft.CodeUnavailable, "DB_UNAVAILABLE", "could not load the order")
	}
	return &Order{ID: row.ID, Customer: row.Customer, TotalCents: row.TotalCents}, nil
}

cfgOrders := cfg.Caches.Get("orders")
orders, err := cache.New("orders", cfgOrders, cache.Options[string, *Order]{
	Source:    loadOrder,
	Guard:     guards.Get("postgres"),                 // optional: bound source calls (chapter 7)
	L1:        otter.New[*Order](cfgOrders.L1.MaxEntries),
	L2:        rdb,
	Broadcast: rdb,
	Observer:  obs,
})
```

| `cache.Options` field | Required | Meaning |
|---|---|---|
| `Source` | yes (or `BulkSource`) | Loads one key. Return a weft `NOT_FOUND` error for a missing key so it is cached as a tombstone |
| `BulkSource` | | Loads many keys in one call; concurrent misses are batched (as `load.Batcher`). Keys missing from the map are `NOT_FOUND` |
| `Guard` | | `*load.Guard` around source calls |
| `L1` | | In-process tier (`otter.New[V](max)`) |
| `L2` | | Shared tier (`redis`, `rueidis`, `natskv`, or `cache.NewMemory()` for tests); used as the lease provider if it implements `cache.Leaser` |
| `Broadcast` | | Sends invalidations to other replicas (`natsps.NewBroadcaster(conn)`, a `redis`/`rueidis` client) |
| `Filter` | | `cache.Filter` (e.g. `bloom.Filter`) |
| `Codec` | | How values are stored in L2 (default `cache.JSON[V]{}`) |
| `Key` | | `func(K) string`; default: the string itself, or `fmt.Sprint` |
| `Observer` | | Metrics (`tel.CacheObserver()`) |
| `Logger` | | Default `slog.Default()` |

`cache.New` fails (WEFT1901) if the config is invalid, no source is set, or the invalidation subscription fails.

## 10.4 Using it

```go
o, err := orders.Get(ctx, id)                        // NOT_FOUND for missing keys (also from tombstones)
many, err := orders.GetMany(ctx, []string{"o-1", "o-2"})   // missing keys are left out of the map

// after changing the source:
if err := orders.Invalidate(ctx, id); err != nil {
	slog.WarnContext(ctx, "cache invalidation failed", slog.String("error", err.Error()))
}
```

`Invalidate` removes the key from L2 and from L1 on **every** replica (through the Broadcaster). It always drops the local copy; if L2 or the broadcast fails (`UNAVAILABLE`, WEFT1903), other replicas may serve the old value until it expires: at most `l1.ttl` from their L1, `ttl` from L2. That bound is why `l1.ttl` defaults to a short 30 s.

### Freshness timeline of one entry

```
 loaded          soft_ttl (8m)            ttl (10m)               ttl + stale_if_error (40m)
   │── fresh: served ──│── stale: served + one background refresh ──│── only if the source fails ──│
```

- Fresh: served from the tier that has it.
- Stale (past `soft_ttl`): served at once, while one background refresh runs.
- Expired (past `ttl`): reloaded before serving; if the source fails, the old value is served until `ttl + stale_if_error` (event `stale_on_error`).
- Tombstones (`NOT_FOUND`) live for `negative_ttl`.
- Every TTL is spread by `jitter` (±10%) and popular keys may refresh early (XFetch).

## 10.5 Warming

Preload the hottest keys before the replica reports ready, so the first requests do not all miss:

```go
app := weft.New(cfg.App,
	weft.Warmup(orders.Warmer(func(ctx context.Context) ([]string, error) {
		return q.TopOrderIDs(ctx, 1000)
	})),
	...
)
```

Keys come from L2 when another replica already has them, otherwise from the source. Keys the source does not have become tombstones (not an error). Any other failure fails the warm-up (WEFT1904), so a replica that cannot reach its source never takes traffic. `orders.Warm(ctx, keys)` does the same on demand.

## 10.6 Choosing tiers

| Setup | When |
|---|---|
| L1 only (`otter`) | Single replica, or data where per-replica staleness up to `l1.ttl` is fine |
| L1 + L2 (`otter` + `redis`) + Broadcast | The default: fast local reads, shared fills, cross-replica invalidation |
| `rueidis` alone | Redis 6+/Valkey with client-side caching: Redis tells each client when a key changes, so it replaces both the L1 and the Broadcaster for values in Redis |
| L1 + `natskv` | You already run NATS and do not want Redis (benchmark it first: it is not a dedicated cache) |
| `cache.NewMemory()` as L2 | Tests, or trying the API before adding Redis |

### `cache/otter` (L1)

`otter.New[V](maxEntries)`: bounded, concurrent, W-TinyLFU eviction, per-entry expiry. Size it with `caches.<name>.l1.max_entries`. `Unwrap()` returns the otter cache for stats.

### `cache/redis` (L2, Leaser, Broadcaster)

`redis.Connect(ctx, cfg.Redis)` opens a go-redis client for `redis.url` (`redis://` or `rediss://`, with optional user, password and database). For clusters or Sentinel, build your own client and wrap it: `redis.New(goredis.NewUniversalClient(...))` (enable `ContextTimeoutEnabled`, or `l2_timeout` cannot cut slow calls short). Leases use `SET NX PX` and a compare-and-delete Lua script. `Check` is a ping, `Unwrap()` the go-redis client, `Close()` closes it.

### `cache/rueidis` (L2 with client-side caching)

```go
import "github.com/ritwikmitra/go-weft/cache/rueidis"

// internal/conf: Redis rueidis.Config `yaml:"redis"` (adds client_cache_ttl and client_cache_size)
rc, err := rueidis.Connect(ctx, cfg.Redis)
users, err := cache.New("users", c, cache.Options[string, *User]{Source: q.GetUser, L2: rc})
```

Values read from Redis stay in process memory for up to `client_cache_ttl` and are invalidated by Redis (RESP3 tracking) as soon as the key changes. A write waits (up to 50 ms) until its own client's copy is invalidated. With an otter L1 in front (to save decoding), keep `Broadcast: rc`, because Redis tracks its own values, not the L1's. Set `client_cache_ttl: 0` for servers without RESP3 tracking.

### `cache/natskv` (L2 on NATS JetStream KV)

```go
import "github.com/ritwikmitra/go-weft/cache/natskv"

// internal/conf: CacheKV natskv.Config `yaml:"cache_kv"`
kv, err := natskv.New(ctx, broker.Unwrap(), cfg.CacheKV)    // creates or updates the bucket (WEFT1805 on failure)
users, err := cache.New("users", c, cache.Options[string, *User]{
	Source: q.GetUser, L2: kv, Broadcast: natsps.NewBroadcaster(broker.Conn()),
})
```

Needs nats-server 2.11+ (per-key TTL).

## 10.7 Bloom filter (`cache/bloom`)

For key sets known at startup (or growing slowly) where lookups of non-existent keys are common or abusive:

```go
import "github.com/ritwikmitra/go-weft/cache/bloom"

ids := bloom.New(1_000_000, 0.01)                 // expected keys, false-positive rate (1% of unknown keys pass)
stop, err := ids.Share("users", rdb)              // Add reaches every replica (or a NATS broadcaster)
defer stop()
warmers = append(warmers, func(ctx context.Context) error {
	return q.EachUserID(ctx, ids.AddLocal)        // fill before ready (your own iterator query)
})
users, err := cache.New("users", c, cache.Options[string, *User]{Source: q.GetUser, Filter: ids})

// after inserting a user:
err = ids.Add(ctx, newUser.ID)
```

**Every key the source has must be in the filter**, or the cache reports it missing (event `filtered`). A replica that misses a broadcast rejects that key until it restarts.

## 10.8 Codecs

Values in L2 are bytes. The default codec is `cache.JSON[V]{}` (encoding/json).

| Codec | Package | Use |
|---|---|---|
| `cache.JSON[V]{}` | `cache` | Default |
| `sonic.JSON[V]{}` | `codec/sonic` | JIT-compiled JSON (amd64, arm64); bytes stay readable by `cache.JSON`, so replicas can switch one at a time. About 1.3× encoding/json on a small struct, with more bytes allocated: measure on your types |
| `vtproto.Message[pb.T]()` | `codec/vtproto` | Protobuf messages with generated `MarshalVT`/`UnmarshalVT` (about 2× `proto.Marshal`); falls back to `proto.Marshal` for messages without them |

```go
cache.Options[string, *User]{..., Codec: sonic.JSON[*User]{}}
cache.Options[string, *pb.User]{..., Codec: vtproto.Message[pb.User]()}
```

Both codec modules have other uses:

- `codec/sonic`: `sonic.Decode[T]` and `sonic.Encode` for hand-written HTTP routes (`whttp.Route{Decode: sonic.Decode[SearchRequest], Encode: sonic.Encode, ...}`).
- `codec/vtproto`: a gRPC codec. Generate the methods by adding `protoc-gen-go-vtproto` to `tools/go.mod` and `buf.gen.yaml` (`opt: [paths=source_relative, features=marshal+unmarshal+size]`), then `wgrpc.NewServer(cfg, wgrpc.ServerOptions(vtproto.ServerOption()), ...)` and `wgrpc.NewClient(target, vtproto.DialOption())`. ⚠️ vtprotobuf has not released since January 2024; the adapter depends only on the generated methods.

After changing the cached type or codec in an incompatible way, bump `caches.<name>.version`. An entry that cannot be decoded is treated as a miss (WEFT1902).

## 10.9 Metrics

`tel.CacheObserver()` counts `weft.cache.events` by cache name and event and records `weft.cache.load.duration`:

| Event | Meaning |
|---|---|
| `hit` / `l2_hit` | Served from L1 / L2 |
| `miss` | Loaded from the source |
| `negative_hit` | A cached not-found |
| `stale` | Served past `soft_ttl`, refresh started |
| `early_refresh` | XFetch refresh started |
| `lease_wait` | Waited for another replica's load |
| `stale_on_error` | Source failed, old value served |
| `l2_error` | L2 failed or its breaker is open |
| `filtered` | Rejected by the Filter |

## Configuration reference

### `caches.<name>` (package `cache`, `cache.Config`)

| Key | Default | Meaning |
|---|---|---|
| `ttl` | `10m` | How long a loaded value is valid; L2 keeps entries for `ttl + stale_if_error` |
| `soft_ttl` | `8m` | Age after which a value is served but refreshed in the background; `0` or more than `ttl` means `ttl` |
| `stale_if_error` | `30m` | How long past `ttl` an old value may be served while the source fails |
| `negative_ttl` | `30s` | How long a not-found result is cached; `0` disables |
| `jitter` | `0.1` | Random spread of `ttl` (±10%); at least 0, below 1 |
| `lease` | `2s` | How long one replica may hold the right to load a missing key; `0` disables leases |
| `early_refresh` | `xfetch` | `xfetch` or `none` |
| `version` | `1` | Part of every shared key; bump it to invalidate the whole cache |
| `l2_timeout` | `250ms` | Time one L2 call may take before it counts as a miss (and trips the L2 breaker) |
| `l1.max_entries` | `10000` | Entries the in-process tier holds |
| `l1.ttl` | `30s` | How long one replica keeps a value in memory; bounds staleness after another replica's change |

### `redis` (package `cache/redis`)

| Key | Default | Meaning |
|---|---|---|
| `redis.url` | `redis://localhost:6379/0` | `redis://` or `rediss://` URL (secret; prefer `WEFT_REDIS_URL`) |

### `redis` when using `cache/rueidis`

| Key | Default | Meaning |
|---|---|---|
| `url` | `redis://localhost:6379/0` | As above |
| `client_cache_ttl` | `1m` | Longest time a value is served from process memory; `0` turns client-side caching off |
| `client_cache_size` | `128MiB` | Memory for client-side caching, per connection to each Redis node |

### `cache_kv` (package `cache/natskv`; the section name is yours)

| Key | Default | Meaning |
|---|---|---|
| `bucket` | `weft-cache` | Key-value bucket holding every cache's entries |
| `storage` | `memory` | `memory` (faster) or `file` (survives a restart) |
| `replicas` | `1` | Bucket replicas (3 in production) |
| `max_bytes` | `-1` | Size limit; `-1` = unlimited; when full the oldest entries are dropped |

Related error codes: WEFT1805 (data store unreachable), WEFT1901–1904 (cache setup, undecodable entry, invalidation, warm-up).

---

[← 9. Messaging and the outbox](09-messaging.md) · [Tutorial index](../tutorial.md) · Next: [11. Authentication and authorization →](11-auth.md)
