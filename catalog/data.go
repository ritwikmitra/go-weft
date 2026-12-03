package catalog

// dataEntries are the codes of the core data packages: pubsub, the outbox
// and the cache.
var dataEntries = map[string]Entry{
	"WEFT1801": {
		Title: "Publish failed",
		Cause: "pubsub.Publish could not get the broker to store a message: the broker is unreachable, no NATS stream holds the subject, the Kafka topic does not exist, or the context ended first. The error wraps the broker's own message.",
		Fix:   "Check the broker (`weft dev status` locally) and that the subject belongs to a stream (nats.stream and nats.subjects) or the topic exists (kafka.topics). For events tied to a database change, use the outbox so a broker outage delays them instead of failing the request.",
	},
	"WEFT1802": {
		Title: "Subscription failed",
		Cause: "A subscription could not start or stopped with an error: no NATS stream holds its subject, the consumer could not be created, or the Kafka group could not join. PubSub then stops every subscription and the App shuts down, so the orchestrator restarts it.",
		Fix:   "Read the wrapped error. For NATS, make sure a stream covers the subject (nats.subjects); for Kafka, that the topic exists and the group may read it.",
	},
	"WEFT1803": {
		Title: "Message dead-lettered",
		Cause: "A handler failed on its last allowed delivery (pubsub.max_deliveries) or returned a pubsub.Permanent error, so the message was published to <subject><pubsub.dead_letter> with weft-dlq-error, weft-dlq-subject and weft-dlq-group headers and acknowledged.",
		Fix:   "Read weft-dlq-error on the dead-lettered message and the handler's logs (same message_id). Fix the handler or the data, then republish the message to its original subject.",
	},
	"WEFT1804": {
		Title: "Broker unreachable or not set up",
		Cause: "natsps.Connect or kafka.Connect could not reach the broker, or could not create the configured NATS stream or Kafka topics.",
		Fix:   "Check nats.url or kafka.brokers (locally, `weft dev up` starts NATS or Kafka). If the stream exists with other settings, change it with the nats CLI or remove nats.stream to manage streams yourself.",
	},
	"WEFT1805": {
		Title: "Data store unreachable",
		Cause: "postgres.Open, redis.Connect or natskv.New could not reach the server, the URL is invalid, or the key-value bucket could not be created (per-key TTLs need nats-server 2.11 or later).",
		Fix:   "Check postgres.url, redis.url or the NATS server version and credentials. Locally, `weft dev up` starts Postgres and Valkey on the default URLs.",
	},
	"WEFT1806": {
		Title: "Migration failed",
		Cause: "postgres.DB.Migrate could not apply a goose migration: its SQL failed, or the migration history in goose_db_version does not match the files.",
		Fix:   "Run the failing statement by hand to see the database's error, fix it in a new migration file (never edit an applied one), and start the service again.",
	},
	"WEFT1807": {
		Title: "Outbox relay failing",
		Cause: "The outbox relay could not publish stored messages or read the outbox table. Messages stay in the table and are retried with backoff, in order, so nothing is lost; this is logged when the failure starts and once a minute after.",
		Fix:   "Fix the broker or the database (the error says which). When it recovers the relay logs \"outbox relay recovered\" and catches up on its own.",
	},
	"WEFT1901": {
		Title: "Invalid cache setup",
		Cause: "cache.New was given an invalid caches.<name> entry (ttl, jitter, l2_timeout or l1 sizes out of range), no Source or BulkSource, or the invalidation subscription failed.",
		Fix:   "Fix the listed key under caches.<name> in service.yaml (`weft config schema` describes them) or pass Options.Source; check the Broadcaster's connection.",
	},
	"WEFT1902": {
		Title: "Cache entry undecodable",
		Cause: "A value read from the shared tier could not be decoded (another service version wrote a different type or encoding), or a value could not be encoded. The entry is treated as a miss and loaded from the source.",
		Fix:   "After changing a cached type incompatibly, bump caches.<name>.version so old entries are no longer read. Make sure the Codec can encode the value type.",
	},
	"WEFT1903": {
		Title: "Cache invalidation failed",
		Cause: "Cache.Invalidate could not delete the key from the shared tier or broadcast the invalidation. The local copy was dropped, but other replicas may serve the old value until it expires (l1.ttl in memory, ttl in the shared tier).",
		Fix:   "Check Redis or NATS. If stale reads after a write are not acceptable, keep l1.ttl short and publish invalidations through the outbox.",
	},
	"WEFT1904": {
		Title: "Cache warm-up failed",
		Cause: "A warmer from Cache.Warmer could not list the keys to warm, or loading some of them failed with an error other than NOT_FOUND (the source or its guard failed, or app.warmup_timeout passed). The App does not report ready and stops (WEFT1103).",
		Fix:   "The wrapped error names the cause: fix the source or the key listing, or warm fewer keys so it fits in app.warmup_timeout. Keys that no longer exist are fine; they are cached as tombstones.",
	},
}
