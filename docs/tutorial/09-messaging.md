# 9. Messaging and the transactional outbox

[← 8. Databases](08-databases.md) · [Tutorial index](../tutorial.md) · Next: [10. Caching →](10-caching.md)

**Packages:** `weft/pubsub` and `weft/outbox` (core, standard library only), `weft/pubsub/nats` (NATS JetStream, the default broker), `weft/pubsub/kafka` (franz-go), `weft/pubsub/cloudevents` (CloudEvents SDK conversion). **Scaffold:** `--with nats` or `--with kafka` (plus `postgres` for the outbox).

## 9.1 Concepts

| Term | Meaning in weft |
|---|---|
| **Subject** | Where a message is published: a NATS subject (`orders.created`) or a Kafka topic |
| **Group** | A set of consumers sharing a subscription; each message goes to **one** member of each group. Defaults to the service name, so each replica gets a share and every event is handled once per service |
| **At-least-once** | A message can arrive more than once (after a crash, a timeout, a redelivery). Handlers must be **idempotent** |
| **Message ID** | Every message has one (`m.ID`); brokers (NATS) and handlers use it to drop duplicates |
| **Dead-letter subject** | After `max_deliveries` failed attempts, a message goes to `<subject>.dlq` (WEFT1803) instead of blocking the others |
| **Outbox** | A table in your database where events are written in the same transaction as the business change, then relayed to the broker |

The same `pubsub.PubSub` API, with the same retry, dead-letter and telemetry behaviour, runs on every broker.

## 9.2 Set up with the scaffold

```sh
weft new orders --module github.com/you/orders --with postgres,nats
cd orders
weft dev up          # Postgres 17 and NATS 2.12 (JetStream) in containers, plus Grafana
go run ./cmd/orders
curl localhost:8080/v1/hello/ada
# the service logs: msg=greeted name=ada message_id=... attempt=1
```

`service.yaml` gains:

```yaml
nats:
  stream: ORDERS              # created (or updated) at startup
  subjects: ["orders.>"]      # every subject of the service, plus their .dlq subjects
```

`wiring.go` connects the broker, adds telemetry, and registers both the pub/sub runner and the outbox relay as servers:

```go
broker, err := natsps.Connect(ctx, w.cfg.NATS)
inst, err := w.tel.PubSub(w.cfg.PubSub.Driver)                     // producer/consumer spans and metrics
ps := pubsub.New(broker, w.cfg.PubSub,
	pubsub.Source(w.cfg.App.Name), pubsub.Logger(w.logger), pubsub.Instrument(inst))
w.servers = append(w.servers, ps)                                  // runs subscriptions; Stop closes the connection
w.servers = append(w.servers, outbox.NewRelay(w.deps.DB.Outbox(), ps, w.cfg.Outbox).WithLogger(w.logger))
w.deps.PubSub = ps
```

and `main.go` subscribes the handler **before** the App starts:

```go
w.deps.PubSub.Subscribe(handler.GreetedSubject, "", svc.OnGreeted)   // "" = group defaults to the service name
```

The broker is deliberately **not** a readiness check: every replica shares it, so failing readiness would take the whole service out at once. Publishing fails with `UNAVAILABLE` while it is down, and the outbox keeps events safe.

## 9.3 Publishing

```go
b, _ := json.Marshal(OrderCreated{ID: o.GetId(), Total: o.GetTotalCents()})
err := s.deps.PubSub.Publish(ctx, pubsub.Message{
	Subject: "orders.created",
	Data:    b,                                            // usually JSON or a marshalled proto
	Header:  map[string]string{"content-type": "application/json"},
	// ID: "order-" + o.GetId(),                           // optional: a business key makes republishing safe
})
```

`Publish` returns once the broker has **stored** the message. Before sending it fills in what is missing:

- `ID`: a random 128-bit hex ID (or yours),
- CloudEvents headers in binary content mode: `ce-id`, `ce-source` (the `Source` option, i.e. the service name), `ce-type`, `ce-specversion`, `ce-time`,
- the trace context of `ctx`, so the consumer's span joins this trace.

Failures are `UNAVAILABLE` (WEFT1801).

**Never publish directly for a database change.** If the transaction commits and the publish fails (or the other way round), the system is inconsistent: that is the "dual write" problem. Use the outbox.

## 9.4 The transactional outbox

Write the event **in the same transaction** as the change; the relay publishes it after commit:

```go
err := pgx.BeginFunc(ctx, s.deps.DB.Unwrap(), func(tx pgx.Tx) error {
	if _, err := db.New(tx).CreateOrder(ctx, params); err != nil {
		return err
	}
	msg := s.deps.PubSub.Prepare(ctx, orderCreatedEvent(params.ID))   // ID, CloudEvents headers, trace context: as if published now
	return s.deps.DB.Outbox().Enqueue(ctx, tx, msg)
})
```

Guarantees:

- The event exists **if and only if** the change committed.
- The relay publishes in insertion order and stops at the first failure, so nothing is lost or reordered. While the broker or database fails it backs off (doubling up to `outbox.max_backoff`) and logs WEFT1807 when the failure starts and then once a minute.
- A crash between publishing and deleting causes a **duplicate** with the **same ID**, never a loss; NATS drops it within `nats.duplicates`, and idempotent handlers absorb the rest.
- Only one replica relays at a time (a Postgres advisory lock; `GET_LOCK` on MySQL); the others idle.

The outbox table must exist: the scaffold's first migration creates it. Otherwise add `postgres.OutboxSchema` (or `mysql.OutboxSchema`) to a migration.

The relay polls every `outbox.interval` (200 ms). To publish sooner, keep a reference to the relay and call `relay.Notify()` right after the transaction commits; it never blocks.

## 9.5 Consuming

```go
// OnOrderCreated must be idempotent: a message can arrive more than once.
func (s *BillingService) OnOrderCreated(ctx context.Context, m pubsub.Message) error {
	var e OrderCreated
	if err := json.Unmarshal(m.Data, &e); err != nil {
		return pubsub.Permanent(err)          // can never succeed: dead-letter it now
	}
	if done, _ := s.alreadyInvoiced(ctx, m.ID); done {
		return nil                             // duplicate: acknowledge and skip
	}
	return s.invoice(ctx, e)                   // an error is retried with backoff
}
```

```go
ps.Subscribe("orders.created", "billing", svc.OnOrderCreated)   // explicit group
ps.Subscribe("orders.*", "", svc.OnAnyOrderEvent)               // NATS wildcards: * = one token, > = the rest
```

- Returning `nil` acknowledges the message.
- Returning an error redelivers it after `pubsub.backoff`, doubling up to `pubsub.max_backoff`.
- After `pubsub.max_deliveries` deliveries (including the first), or at once for `pubsub.Permanent(err)`, the message goes to `<subject>` + `pubsub.dead_letter` (`orders.created.dlq`), with headers `weft-dlq-error`, `weft-dlq-subject` and `weft-dlq-group`. With `dead_letter: ""` failed messages are dropped after logging.
- A handler panic is recovered and treated as a failure. A handler that exceeds `pubsub.handler_timeout` has its context cancelled and the broker redelivers the message.
- Up to `pubsub.concurrency` messages per subscription are handled at once.
- `m.Attempt` counts deliveries from 1; `m.Header` holds every header.

Call `Subscribe` before the App starts. `PubSub.Start` fails (WEFT1802) if a subscription cannot start; the App then stops.

## 9.6 NATS JetStream (`pubsub/nats`)

- `natsps.Connect(ctx, cfg.NATS, extraOpts...)` connects to `nats.url` (comma-separated URLs for a cluster). Extra `nats.Option`s (credentials, TLS) are applied after weft's.
- With `nats.stream` set, Connect creates or updates that stream to hold `nats.subjects` **and** their dead-letter subjects, again after every reconnect (a server that lost its state gets the stream back). Leave `stream` empty if operators manage streams.
- Message IDs are sent as `Nats-Msg-Id`, so the stream drops a repeated ID within `nats.duplicates`.
- Each `(group, subject)` gets a durable pull consumer named `pubsub.ConsumerName(group, subject)` (`billing` on `orders.*` → `billing__orders_any`), created again if deleted. KEDA uses the same name to scale on lag (chapter 17).
- `broker.Unwrap()` returns the `jetstream.JetStream` client (KV, object store, ordered consumers); `broker.Conn()` the core `*nats.Conn` (also used for cache invalidations, chapter 10); `broker.Check` is a ping if you do want a readiness check.

## 9.7 Kafka (`pubsub/kafka`)

```sh
weft new orders --with postgres,kafka     # instead of nats
```

`service.yaml`:

```yaml
pubsub:
  driver: kafka
kafka:
  brokers: [localhost:9092]
  topics: [orders.created]     # created at startup (with orders.created.dlq) if missing
```

Wiring differs only in the connect call: `broker, err := kafka.Connect(ctx, w.cfg.Kafka, extraKgoOpts...)` (SASL, TLS as `kgo.Opt`s). Behaviour specific to Kafka:

- Subjects are topics; groups are Kafka consumer groups.
- Kafka cannot redeliver one message later, so a failed message is retried **in place** after its backoff, holding up its own partition (preserving Kafka's ordering) but not the others.
- Partitions are handled concurrently (up to `pubsub.concurrency`), records of one partition in order. Offsets are committed only for handled records.
- Set header `kafka-key` (`kafka.HeaderKey`) to choose the record key; messages with the same key keep their order. Otherwise the message ID is the key.
- `broker.Unwrap()` returns the `*kgo.Client` (transactions, admin, manual assignment).
- `weft dev up` starts Kafka 4.1 on `localhost:9092`. Toxiproxy cannot proxy Kafka (clients reconnect to the advertised address).

## 9.8 In-memory broker for tests

```go
ps := pubsub.New(pubsub.NewMemory(), config.Defaults[pubsub.Config](), pubsub.Source("test"))
ps.Subscribe("orders.created", "", handler)
go ps.Start(ctx)
defer ps.Stop(ctx)
_ = ps.Publish(ctx, pubsub.Message{Subject: "orders.created", Data: b})
```

`pubsub.NewMemory()` matches subjects with NATS wildcards and keeps no history: a group receives only messages published after it subscribed. Set `pubsub.driver: memory` to document that a service uses it.

## 9.9 CloudEvents SDK (`pubsub/cloudevents`)

weft messages already are CloudEvents in binary content mode. This add-on converts to and from the SDK's `event.Event` for typed attributes, extensions and `DataAs`:

```sh
go get github.com/ritwikmitra/go-weft/pubsub/cloudevents
```

```go
import (
	"github.com/cloudevents/sdk-go/v2/event"
	"github.com/ritwikmitra/go-weft/pubsub/cloudevents"
)

// consume
ps.Subscribe("orders.created", "billing", cloudevents.Handler(func(ctx context.Context, e event.Event) error {
	var o OrderCreated
	return e.DataAs(&o)
}))

// produce
e := event.New()
e.SetType("com.example.order.created")
e.SetSource("orders-api")
_ = e.SetData(event.ApplicationJSON, order)
m, err := cloudevents.FromEvent("orders.created", e)
err = ps.Publish(ctx, m)            // or Outbox().Enqueue(ctx, tx, ps.Prepare(ctx, m))
```

`cloudevents.ToEvent(m)` converts a received message. A message that is not a valid CloudEvent goes straight to the dead-letter subject (`pubsub.Permanent`).

## 9.10 Scaling consumers

Declare queues under `deploy.queues` and `weft gen` writes a KEDA ScaledObject that scales the service on consumer lag as well as CPU (chapter 17):

```yaml
deploy:
  queues:
    orders.created: {lag: 100}           # aim for ~100 pending messages per replica
    orders.paid:    {group: billing, lag: 50}
```

## Configuration reference

### `pubsub` (package `pubsub`)

| Key | Default | Meaning |
|---|---|---|
| `pubsub.driver` | `nats` | `nats`, `kafka` or `memory`; `main.go` wires the matching adapter |
| `pubsub.max_deliveries` | `5` | Deliveries, including the first, before dead-lettering |
| `pubsub.backoff` | `1s` | Redelivery delay after the first failure; doubles each attempt |
| `pubsub.max_backoff` | `1m` | Upper bound on the redelivery delay |
| `pubsub.dead_letter` | `.dlq` | Dead-letter suffix; empty drops failed messages after logging |
| `pubsub.handler_timeout` | `30s` | Time a handler may take for one message |
| `pubsub.concurrency` | `16` | Messages one subscription handles at once (Kafka: per partition, one at a time) |

### `nats` (package `pubsub/nats`)

| Key | Default | Meaning |
|---|---|---|
| `nats.url` | `nats://localhost:4222` | Server URLs, comma-separated (secret; may hold credentials) |
| `nats.connect_timeout` | `5s` | How long Connect waits |
| `nats.stream` | `""` | Stream Connect creates or updates; empty leaves streams to operators |
| `nats.subjects` | `[]` | Subjects the stream holds, wildcards allowed, e.g. `[orders.>]` |
| `nats.dead_letter` | `.dlq` | Dead-letter suffix added to the stream; keep equal to `pubsub.dead_letter` |
| `nats.max_age` | `168h` | How long the stream keeps messages |
| `nats.replicas` | `1` | Stream replicas (3 in production clusters) |
| `nats.duplicates` | `2m` | Window in which a repeated message ID is dropped |

### `kafka` (package `pubsub/kafka`)

| Key | Default | Meaning |
|---|---|---|
| `kafka.brokers` | `[localhost:9092]` | Seed brokers |
| `kafka.topics` | `[]` | Topics Connect creates if missing (with dead-letter topics) |
| `kafka.dead_letter` | `.dlq` | Dead-letter suffix for created topics; keep equal to `pubsub.dead_letter` |
| `kafka.partitions` | `6` | Partitions of created topics |
| `kafka.replicas` | `1` | Replication factor of created topics (3 in production) |

### `outbox` (package `outbox`)

| Key | Default | Meaning |
|---|---|---|
| `outbox.interval` | `200ms` | How often the relay checks an empty outbox; `Notify` wakes it sooner |
| `outbox.batch` | `100` | Messages relayed per database transaction |
| `outbox.max_backoff` | `10s` | Longest wait between attempts while publishing or the database fails |

Related error codes: WEFT1801 (publish failed), WEFT1802 (subscription failed), WEFT1803 (dead-lettered), WEFT1804 (broker unreachable or not set up), WEFT1807 (outbox relay failing).

---

[← 8. Databases](08-databases.md) · [Tutorial index](../tutorial.md) · Next: [10. Caching →](10-caching.md)
