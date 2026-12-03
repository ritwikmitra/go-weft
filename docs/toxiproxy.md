# Fault injection with Toxiproxy

[Toxiproxy](https://github.com/Shopify/toxiproxy) is a TCP proxy that can make a connection slow, cut it, or break it in other ways while the service runs. `weft dev` puts one Toxiproxy proxy between your service and each local dependency, so you can check that timeouts, breakers, caches and the outbox behave as designed before production tests them for you.

It is an add-on: nothing changes unless you pass `--toxiproxy`, and nothing is linked into the service. Toxiproxy runs as one container, `weft-toxiproxy` (image `ghcr.io/shopify/toxiproxy:2.13.0`).

## Start

From the service directory:

```sh
weft dev run --toxiproxy            # stack, dependencies, Toxiproxy, then the service
weft dev run --toxiproxy --watch    # the same, with hot reload
weft dev up --toxiproxy             # only the containers; run the service yourself
```

With `weft dev run --toxiproxy`, the service connects to its dependencies through the proxies. weft reads each URL from the service's effective config and points it at the proxy port, keeping the credentials and database name. The proxy port is the dependency's port plus 20000:

| Dependency | Direct | Through Toxiproxy | Variable `weft dev run` sets |
|---|---|---|---|
| Postgres | `localhost:5432` | `localhost:25432` | `WEFT_POSTGRES_URL` |
| NATS | `localhost:4222` | `localhost:24222` | `WEFT_NATS_URL` |
| Redis / Valkey | `localhost:6379` | `localhost:26379` | `WEFT_REDIS_URL` |

If you run the service yourself after `weft dev up --toxiproxy`, set those variables to the proxy ports.

Kafka is not proxied. A Kafka client connects to the address the broker advertises after its first request, so it would bypass the proxy.

## Add faults

```sh
weft dev fault                                         # list proxies and their faults
weft dev fault postgres latency                        # +300 ms ± 50 ms on every response
weft dev fault postgres latency latency=800 jitter=0   # choose the values
weft dev fault redis timeout                           # stop all data; the connection stays open
weft dev fault nats down                               # refuse new connections, close open ones
weft dev fault nats up                                 # accept them again
weft dev fault redis bandwidth rate=5                  # 5 KB/s
weft dev fault postgres reset_peer --toxicity 0.3      # reset 30% of connections
weft dev fault --clear                                 # remove every fault
```

A fault applies to data coming back to the service. Add `--upstream` to apply it to data the service sends. Repeating a command with new values replaces that fault. Add `--json` to any command for machine-readable output.

| Toxic | Default attributes | Effect |
|---|---|---|
| `latency` | `latency=300 jitter=50` (ms) | delays data |
| `bandwidth` | `rate=10` (KB/s) | limits throughput |
| `timeout` | `timeout=0` (ms) | stops data; closes after `timeout` ms, or never with 0 |
| `slow_close` | `delay=1000` (ms) | delays closing the connection |
| `reset_peer` | `timeout=0` (ms) | resets connections (TCP RST) |
| `limit_data` | `bytes=1024` | closes the connection after that many bytes |
| `slicer` | `average_size=64 size_variation=32 delay=10` | splits data into small, delayed packets |

The [Toxiproxy README](https://github.com/Shopify/toxiproxy#toxics) describes each toxic in full.

## What to try

Watch requests in Grafana (`localhost:3000`, Explore → Tempo) or on the command line while you add a fault:

| Fault | What weft should do | Where to look |
|---|---|---|
| `postgres latency latency=200` | Requests that need several queries exceed the method's `timeout` from the proto and fail with `DEADLINE_EXCEEDED` or `UNAVAILABLE` at the timeout, not later | request log `duration`; the span's events |
| `postgres down` | Requests fail within milliseconds with `UNAVAILABLE`; for calls guarded by `weft/load` (`dependencies.postgres`), the breaker opens and rejects them locally (WEFT1504) until Postgres answers again | request log |
| `redis latency latency=500` | Cache reads give up after `caches.<name>.l2_timeout` and are served from L1 or the source | `weft.cache.events` metric; the cache span |
| `redis down` | Reads fall through to the source, or are served stale within `stale_if_error` while the source fails too; invalidations log `WEFT1903` until Redis returns | `weft.cache.events`; log lines |
| `nats down` | Publishing fails with `UNAVAILABLE` (WEFT1801); with the outbox, messages wait in Postgres and the relay logs `WEFT1807` until NATS is back, then catches up | relay log lines `outbox relay failing` and `recovered` |
| `postgres slicer` | Nothing visible: a correct client handles fragmented packets | that nothing changes |

Example with the greeter example (Postgres, NATS, Valkey, method timeout 500 ms):

```console
$ weft dev fault postgres latency latency=200 jitter=0
$ curl -s -w ' %{time_total}s\n' localhost:8080/v1/hello/ada
{"code":"UNAVAILABLE","reason":"DB_UNAVAILABLE","message":"could not record the greeting"} 0.502s
$ weft dev fault postgres down
$ curl -s -w ' %{http_code} %{time_total}s\n' localhost:8080/v1/hello/ada
{"code":"UNAVAILABLE","reason":"DB_UNAVAILABLE","message":"could not record the greeting"} 503 0.003s
$ weft dev fault --clear
$ curl -s localhost:8080/v1/hello/ada
{"message":"Hello, ada! Greetings so far: 3."}
```

## Stop

`weft dev down` removes Toxiproxy with the other containers. `weft dev status` shows whether it is running. The Toxiproxy API is on `localhost:8474` if you want to script it directly.
