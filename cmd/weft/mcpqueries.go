package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// traceID is a W3C trace ID in hex.
var traceID = regexp.MustCompile(`^[0-9a-f]{16,32}$`)

// spanView is one span as the trace tool shows it.
type spanView struct {
	Service    string  `json:"service"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	SpanID     string  `json:"span_id"`
	ParentID   string  `json:"parent_id,omitempty"`
	StartMS    float64 `json:"start_ms"` // after the trace's first span
	DurationMS float64 `json:"duration_ms"`
	Error      bool    `json:"error,omitempty"`
	startNS    int64
}

// trace returns every span of one trace from Tempo, in start order.
func (s *mcpServer) trace(ctx context.Context, a traceArgs) (any, error) {
	if !traceID.MatchString(a.TraceID) {
		return nil, fmt.Errorf("trace_id %q: want 32 hex digits", a.TraceID)
	}
	var res struct {
		Batches []struct {
			Resource struct {
				Attributes []struct {
					Key   string `json:"key"`
					Value struct {
						StringValue string `json:"stringValue"`
					} `json:"value"`
				} `json:"attributes"`
			} `json:"resource"`
			ScopeSpans []struct {
				Spans []struct {
					SpanID, ParentSpanID, Name, Kind   string
					StartTimeUnixNano, EndTimeUnixNano string
					Status                             struct{ Code string }
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"batches"`
	}
	if err := s.grafanaGet(ctx, "/api/datasources/proxy/uid/tempo/api/traces/"+a.TraceID, &res); err != nil {
		return nil, err
	}
	var spans []spanView
	for _, b := range res.Batches {
		service := ""
		for _, kv := range b.Resource.Attributes {
			if kv.Key == "service.name" {
				service = kv.Value.StringValue
			}
		}
		for _, ss := range b.ScopeSpans {
			for _, sp := range ss.Spans {
				start, _ := strconv.ParseInt(sp.StartTimeUnixNano, 10, 64)
				end, _ := strconv.ParseInt(sp.EndTimeUnixNano, 10, 64)
				spans = append(spans, spanView{Service: service, Name: sp.Name, Kind: strings.TrimPrefix(sp.Kind, "SPAN_KIND_"),
					SpanID: hexID(sp.SpanID), ParentID: hexID(sp.ParentSpanID), DurationMS: float64(end-start) / 1e6,
					Error: sp.Status.Code == "STATUS_CODE_ERROR", startNS: start})
			}
		}
	}
	slices.SortFunc(spans, func(x, y spanView) int { return cmp.Compare(x.startNS, y.startNS) })
	for i := range spans {
		spans[i].StartMS = float64(spans[i].startNS-spans[0].startNS) / 1e6
	}
	return map[string]any{"trace_id": a.TraceID, "spans": spans}, nil
}

// hexID turns an ID from Tempo's OTLP JSON (base64) into the hex form
// that trace IDs, logs and other tools use. Anything else is kept.
func hexID(id string) string {
	b, err := base64.StdEncoding.DecodeString(id)
	if err != nil || len(b) == 0 {
		return id
	}
	return hex.EncodeToString(b)
}

// noisyLabels are Loki labels and metadata the logs tool leaves out.
var noisyLabels = []string{"service_name", "service_version", "host_name", "observed_timestamp", "scope_name",
	"severity_number", "detected_level", "telemetry_sdk_language", "telemetry_sdk_name", "telemetry_sdk_version"}

// logs reads a service's log lines from Loki, newest first.
func (s *mcpServer) logs(ctx context.Context, a observeArgs) (any, error) {
	start, end, err := a.window()
	if err != nil {
		return nil, err
	}
	q := fmt.Sprintf(`{service_name=%q}`, a.Service)
	if a.Contains != "" {
		q += fmt.Sprintf(" |= %q", a.Contains)
	}
	if a.ErrorsOnly {
		q += ` | detected_level="error"`
	}
	var res struct {
		Data struct {
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][2]string       `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	err = s.grafanaGet(ctx, apiPath("/api/datasources/proxy/uid/loki/loki/api/v1/query_range", url.Values{"query": {q},
		"limit": {strconv.Itoa(cmp.Or(a.Limit, 20))}, "direction": {"backward"},
		"start": {strconv.FormatInt(start.UnixNano(), 10)}, "end": {strconv.FormatInt(end.UnixNano(), 10)}}), &res)
	if err != nil {
		return nil, err
	}
	lines := []map[string]string{}
	for _, r := range res.Data.Result {
		for _, v := range r.Values {
			ns, _ := strconv.ParseInt(v[0], 10, 64)
			line := map[string]string{"time": time.Unix(0, ns).UTC().Format(time.RFC3339Nano), "message": v[1]}
			for k, val := range r.Stream {
				if !slices.Contains(noisyLabels, k) {
					line[k] = val
				}
			}
			lines = append(lines, line)
		}
	}
	slices.SortFunc(lines, func(x, y map[string]string) int { return strings.Compare(y["time"], x["time"]) })
	return map[string]any{"query": q, "lines": lines[:min(len(lines), cmp.Or(a.Limit, 20))]}, nil
}
