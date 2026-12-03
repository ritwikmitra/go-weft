// Package catalog lists every weft framework error code with its cause and
// fix. `weft explain WEFT1002` prints an entry; framework errors include the
// code in their message so people and agents can look it up.
package catalog

import (
	"sort"
	"strings"
)

// Entry describes one framework error code.
type Entry struct {
	Code  string `json:"code"`
	Title string `json:"title"`
	Cause string `json:"cause"`
	Fix   string `json:"fix"`
}

var entries = map[string]Entry{
	"WEFT1001": {
		Title: "Config file not found or unreadable",
		Cause: "The file passed with --config (or config.File) does not exist or cannot be read.",
		Fix:   "Check the path, or use config.OptionalFile if the service should run on defaults alone.",
	},
	"WEFT1002": {
		Title: "Unknown config key",
		Cause: "The YAML file or a --set flag names a key the config struct does not have. Unknown keys are rejected so typos never pass silently.",
		Fix:   "Run `weft config defaults` to list valid keys, then fix the spelling or nesting.",
	},
	"WEFT1003": {
		Title: "Invalid config value or argument",
		Cause: "A value could not be parsed into its field type (for example a duration without a unit), or the service received an unsupported command-line argument.",
		Fix:   "Durations need a unit (`5s`, `250ms`); sizes accept `512`, `64KiB`, `4MiB`. Supported flags are --config, --set KEY=VALUE and --print-config.",
	},
	"WEFT1004": {
		Title: "Config validation failed",
		Cause: "A required key is empty, a value is outside its allowed set (enum), or a Validate method returned an error.",
		Fix:   "Read the listed keys in the error, then compare with `weft config schema`.",
	},
	"WEFT1101": {
		Title: "Server failed to start",
		Cause: "No servers were registered with the App, or a server could not listen (often the address is already in use).",
		Fix:   "Register servers with weft.Servers(...). For address conflicts, stop the other process or change the address with --set transport.http.addr=:8081.",
	},
	"WEFT1102": {
		Title: "Shutdown timed out",
		Cause: "Servers did not finish in-flight work within app.stop_timeout.",
		Fix:   "Find long-running handlers (check traces), make them respect ctx cancellation, or raise app.stop_timeout.",
	},
	"WEFT1103": {
		Title: "Warm-up failed",
		Cause: "Between starting the servers and reporting ready, a server did not start listening or a warmer (weft.Warmup: database connections, dependency dials, cache fills) failed or ran past app.warmup_timeout. The App never reported ready and stopped.",
		Fix:   "Read the warmer's error: usually a dependency is unreachable from the pod. If warming is just slow, raise app.warmup_timeout and keep it below the startup probe's budget.",
	},
	"WEFT1201": {
		Title: "Request could not be decoded",
		Cause: "The HTTP body is not valid JSON for the request message, a path or query value has the wrong type, or the body exceeds transport.http.max_body.",
		Fix:   "Send protojson (camelCase field names); check path/query types; raise max_body only if large bodies are expected.",
	},
	"WEFT1202": {
		Title: "Unsupported HTTP binding",
		Cause: "A google.api.http rule uses a feature protoc-gen-weft-http does not support yet: path templates with `=` patterns, custom verbs, response_body or additional_bindings.",
		Fix:   "Use simple `{field}` path variables and `body: \"*\"` or a message field, or write the route by hand with Server.Handle.",
	},
	"WEFT1203": {
		Title: "Panic recovered",
		Cause: "A handler panicked. The Recovery middleware returned INTERNAL to the client and logged the stack.",
		Fix:   "Read the `stack` field in the log line and fix the nil dereference, index or type assertion at its top frame.",
	},
	"WEFT1204": {
		Title: "Request timed out",
		Cause: "The handler did not finish before the request deadline (resilience.timeout or the caller's deadline).",
		Fix:   "Check the trace for the slow dependency. Raise the timeout only if the work is expected to be slow.",
	},
	"WEFT1301": {
		Title: "Generated code is out of date",
		Cause: "Files in gen/ differ from what `weft gen` produces from the current protos.",
		Fix:   "Run `weft gen` and commit the result. Never edit files in gen/ by hand.",
	},
	"WEFT1302": {
		Title: "File is not gofmt-formatted",
		Cause: "gofmt would change the file.",
		Fix:   "Run `gofmt -w <file>`.",
	},
	"WEFT1303": {
		Title: "go vet finding",
		Cause: "go vet reported a likely bug at the given position.",
		Fix:   "Read the message; it names the check (printf, copylocks, lostcancel, ...). Fix the code rather than silencing vet.",
	},
	"WEFT1304": {
		Title: "Test failed",
		Cause: "A Go test failed or the package did not build.",
		Fix:   "Run `go test ./<package> -run <Test> -v` to see the full output.",
	},
	"WEFT1305": {
		Title: "Lint finding",
		Cause: "golangci-lint reported an issue.",
		Fix:   "Read the linter name in the message and fix the code.",
	},
	"WEFT1401": {
		Title: "Telemetry export failing",
		Cause: "Spans, metrics or logs could not be sent to the OTLP collector at telemetry.endpoint: it is unreachable, rejecting the data, or too slow. Requests are not affected; telemetry is dropped. This is logged at most once a minute.",
		Fix:   "Check that the collector is running and telemetry.endpoint and telemetry.protocol match it (gRPC is usually :4317, HTTP :4318). Locally, run `weft dev up`.",
	},
	"WEFT1402": {
		Title: "Invalid telemetry config",
		Cause: "otel.New could not build an exporter or resource from the telemetry config, or sample_ratio is outside 0 to 1.",
		Fix:   "Run `go run ./cmd/<service> --print-config effective` and fix the telemetry section; the error names the bad value.",
	},
	"WEFT1403": {
		Title: "Local telemetry stack unavailable",
		Cause: "`weft dev` needs Docker or Podman to run the grafana/otel-lgtm container, and none was found or its daemon is not running, or the container did not become ready in time.",
		Fix:   "Install and start Docker Desktop, Podman or colima, then rerun. If the container started but is not ready, read its logs with `docker logs weft-lgtm`; the first start downloads the image and can take a few minutes.",
	},
	"WEFT1501": {
		Title: "Request shed: server overloaded",
		Cause: "CPU usage is above resilience.shedding.cpu_threshold and more requests are in flight than the service has recently been able to complete, so the request was rejected at once (UNAVAILABLE, reason LOAD_SHED) instead of queueing until it timed out.",
		Fix:   "Callers: retry with backoff (weft clients retry idempotent methods automatically). Operators: add replicas or CPU, or find what made requests slow. Mark must-succeed methods `critical: true` in their weft.v1 option.",
	},
	"WEFT1502": {
		Title: "Rate limit exceeded",
		Cause: "The method's weft.v1 rate_limit (requests per second per instance) was exceeded; the request failed with RESOURCE_EXHAUSTED, reason RATE_LIMITED.",
		Fix:   "Callers: slow down and retry later. Owners: raise rate_limit or burst in the method's weft.v1 option if the limit is too low.",
	},
	"WEFT1503": {
		Title: "Concurrency limit reached",
		Cause: "The method's weft.v1 max_concurrency requests were already running on this instance; the request failed with RESOURCE_EXHAUSTED, reason CONCURRENCY_LIMITED.",
		Fix:   "Callers: retry later. Owners: raise max_concurrency, or make the method faster so slots free up sooner.",
	},
	"WEFT1504": {
		Title: "Breaker open: dependency failing",
		Cause: "Recent calls to the dependency named in the error metadata mostly failed (timeouts, UNAVAILABLE, internal errors), so the breaker rejected this call locally without sending it. It lets more calls through as soon as calls succeed again.",
		Fix:   "Fix or wait for the dependency. Check its health and its own logs. Tune resilience.breaker (k, window, min_requests) only if it trips on normal error rates.",
	},
	"WEFT1505": {
		Title: "Invalid weft.v1 option",
		Cause: "A weft.v1.method or weft.v1.service option in a proto has a value weft cannot use, such as a timeout that is not a positive Go duration or a negative rate_limit. `weft gen` stops.",
		Fix:   "Fix the option named in the message. Timeouts look like \"300ms\" or \"2s\"; see api/weft/v1/options.proto for every field.",
	},
	"WEFT1601": {
		Title: "Loader panicked",
		Cause: "The function passed to load.New or load.NewBatcher panicked. The panic was recovered and every caller waiting on that key got an INTERNAL error (reason LOAD_PANIC); the stack is in the error's cause.",
		Fix:   "Log the error with its cause to see the stack, then fix the loader.",
	},
	"WEFT1602": {
		Title: "Key not returned by bulk loader",
		Cause: "A Batcher's bulk function returned no value for a requested key, so that key failed with NOT_FOUND.",
		Fix:   "Treat NOT_FOUND as \"does not exist\". If the key does exist, make the bulk function return every key it finds, keyed exactly as requested.",
	},
	"WEFT1603": {
		Title: "Dependency rate limit reached",
		Cause: "Calls to the dependency named in the error metadata exceeded dependencies.<name>.rate_limit, so the call was not made (RESOURCE_EXHAUSTED, reason DEPENDENCY_RATE_LIMITED).",
		Fix:   "Raise rate_limit or burst for the dependency in service.yaml if the dependency allows it, or reduce calls with load.NewBatcher or a cache.",
	},
	"WEFT1604": {
		Title: "Dependency busy: bulkhead full",
		Cause: "dependencies.<name>.max_concurrency calls to the dependency were already running and no slot freed up within max_wait, so the call was not made (RESOURCE_EXHAUSTED, reason DEPENDENCY_BUSY). This keeps a slow dependency from tying up every request.",
		Fix:   "Find why the dependency is slow. If it can take more load, raise max_concurrency (and the pool size of its client to match) or max_wait.",
	},
	"WEFT1701": {
		Title: "Platform tool not installed",
		Cause: "`weft platform` needs kubectl and helm on the PATH to talk to the cluster.",
		Fix:   "Install kubectl (https://kubernetes.io/docs/tasks/tools/) and helm (https://helm.sh/docs/intro/install/), then run the command again.",
	},
	"WEFT1702": {
		Title: "No Kubernetes cluster reachable",
		Cause: "kubectl has no current context, or the cluster behind it did not answer.",
		Fix:   "Check `kubectl config current-context` and `kubectl cluster-info`, or pass --context NAME.",
	},
	"WEFT1703": {
		Title: "Platform install step failed",
		Cause: "A step of `weft platform install` (Gateway API CRDs, an Istio Helm chart, the ingress gateway) failed or did not become ready in time. The error includes the tool's output.",
		Fix:   "Read the output, fix the cause (often missing cluster permissions or too little CPU or memory for istiod), and run the command again; every step is safe to repeat. `weft platform status` shows what is installed.",
	},
	"WEFT1704": {
		Title: "Invalid mesh config",
		Cause: "`weft gen` could not turn the mesh section of service.yaml into manifests: a namespace, caller or host is not a valid Kubernetes or DNS name, a path does not start with /, or gateway hosts are set for a service without an HTTP port.",
		Fix:   "Fix the listed key in service.yaml; `weft config schema` describes each mesh key.",
	},
	"WEFT1705": {
		Title: "Service config could not be read",
		Cause: "`weft gen` runs the service with --print-config effective to read its config, and that failed: the service does not build, or its config is invalid.",
		Fix:   "Run `go build ./...` and `weft config effective` in the service and fix the error they print.",
	},
	"WEFT1706": {
		Title: "Invalid deploy config",
		Cause: "`weft gen` could not turn the deploy section of service.yaml into manifests: a value is out of range (replicas, cpu_target, resource quantities, canary steps), a canary has no waypoint or gateway route to split traffic at, deploy.queues has no nats.stream or kafka.brokers to read lag from, or admin.addr is empty so there is no port for probes.",
		Fix:   "Fix the key named in the message; `weft config schema` describes every deploy key. For a canary of an HTTP-only service, set mesh.waypoint: always or expose it with mesh.gateway.hosts.",
	},
	"WEFT1707": {
		Title: "Deploy step failed",
		Cause: "`weft deploy plan`, `apply` or `release` failed: deploy/gen is missing (run weft gen), no image repository was given, ko could not build or push the image, or kubectl could not diff or apply the manifests (often a missing add-on such as KEDA or Argo Rollouts).",
		Fix:   "Read the tool output in the message. Set KO_DOCKER_REPO (kind.local for kind) and log in to the registry; install add-ons with `weft platform install --with keda,rollouts`.",
	},
	"WEFT1708": {
		Title: "Deploy plan not applicable",
		Cause: "`weft deploy apply --approve` names a plan that does not exist, was already applied, is older than an hour, was changed after planning, or was made for another kubeconfig context.",
		Fix:   "Run `weft deploy plan` against the cluster you mean to change, review the diff, then apply the digest it prints.",
	},
	"WEFT1709": {
		Title: "Profile not recorded",
		Cause: "`weft pgo pull` could not record a CPU profile from an instance's admin server, or could not merge the profiles.",
		Fix:   "Check that the URL reaches the admin port (kubectl port-forward deploy/<name> 9091) and admin.pprof is true; run `go tool pprof` on the URL to see the error.",
	},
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
}

// Lookup returns the entry for code (case-insensitive).
func Lookup(code string) (Entry, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	e, ok := entries[code]
	e.Code = code
	return e, ok
}

// All returns every entry, sorted by code.
func All() []Entry {
	out := make([]Entry, 0, len(entries))
	for c, e := range entries {
		e.Code = c
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}
