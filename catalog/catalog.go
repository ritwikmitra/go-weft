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
