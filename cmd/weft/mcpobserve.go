package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// observeArgs select a service's telemetry.
type observeArgs struct {
	Service    string `json:"service" jsonschema:"service name (app.name)"`
	Since      string `json:"since,omitempty" jsonschema:"how far back, e.g. 15m or 2h; default 15m"`
	Limit      int    `json:"limit,omitempty" jsonschema:"most results; default 20"`
	ErrorsOnly bool   `json:"errors_only,omitempty" jsonschema:"only failed traces or error logs"`
	Contains   string `json:"contains,omitempty" jsonschema:"logs: only lines containing this text"`
}

// traceArgs select one trace.
type traceArgs struct {
	TraceID string `json:"trace_id" jsonschema:"trace ID from the traces tool or a log line"`
}

// serviceName is what a service name may contain; it is put in queries.
var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// window returns the time range a.Since asks for (default 15m), after
// checking the service name.
func (a observeArgs) window() (start, end time.Time, err error) {
	if !serviceName.MatchString(a.Service) {
		return start, end, fmt.Errorf("service %q: use the service's app.name", a.Service)
	}
	d, err := time.ParseDuration(cmp.Or(a.Since, "15m"))
	if err != nil || d <= 0 {
		return start, end, fmt.Errorf("since %q: want a duration such as 15m", a.Since)
	}
	end = time.Now()
	return end.Add(-d), end, nil
}

// registerObserveTools adds the tools that read the telemetry backend.
func (s *mcpServer) registerObserveTools() {
	ro := &sdk.ToolAnnotations{ReadOnlyHint: true}
	addTool(s, &sdk.Tool{Name: "traces", Annotations: ro, Description: "Find recent traces of a service (Tempo): root span, duration, errors. Use trace for one trace's spans."}, s.traces)
	addTool(s, &sdk.Tool{Name: "trace", Annotations: ro, Description: "Show every span of one trace: service, name, duration and status, in start order."}, s.trace)
	addTool(s, &sdk.Tool{Name: "logs", Annotations: ro, Description: "Read recent log lines of a service (Loki), newest first; each line carries trace_id."}, s.logs)
	addTool(s, &sdk.Tool{Name: "slo_status", Annotations: ro, Description: "Request rate, share of server faults and p99 latency of a service and of each of its operations, from its RED metrics (Prometheus)."}, s.sloStatus)
}

// apiPath joins a Grafana API path and its query parameters.
func apiPath(path string, query url.Values) string { return path + "?" + query.Encode() }

// traces searches Tempo with TraceQL.
func (s *mcpServer) traces(ctx context.Context, a observeArgs) (any, error) {
	start, end, err := a.window()
	if err != nil {
		return nil, err
	}
	q := fmt.Sprintf(`{resource.service.name=%q}`, a.Service)
	if a.ErrorsOnly {
		q = fmt.Sprintf(`{resource.service.name=%q && status=error}`, a.Service)
	}
	var res struct {
		Traces []struct {
			TraceID           string `json:"traceID"`
			RootTraceName     string `json:"rootTraceName"`
			StartTimeUnixNano string `json:"startTimeUnixNano"`
			DurationMs        int    `json:"durationMs"`
		} `json:"traces"`
	}
	err = s.grafanaGet(ctx, apiPath("/api/datasources/proxy/uid/tempo/api/search", url.Values{"q": {q}, "limit": {strconv.Itoa(cmp.Or(a.Limit, 20))},
		"start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)}}), &res)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, t := range res.Traces {
		ns, _ := strconv.ParseInt(t.StartTimeUnixNano, 10, 64)
		out = append(out, map[string]any{"trace_id": t.TraceID, "root": t.RootTraceName,
			"start": time.Unix(0, ns).UTC().Format(time.RFC3339Nano), "duration_ms": t.DurationMs})
	}
	return map[string]any{"query": q, "traces": out}, nil
}

// grafanaGet GETs target (a path with its query, see apiPath) from Grafana
// and decodes the JSON reply into out.
func (s *mcpServer) grafanaGet(ctx context.Context, target string, out any) error {
	path, _, _ := strings.Cut(target, "?")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.grafana+target, nil)
	if err != nil {
		return err
	}
	res, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("telemetry backend at %s unreachable: %w (start it with weft dev up, or pass weft mcp --grafana)", s.grafana, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("%s: status %d: %s", path, res.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(res.Body).Decode(out)
}
