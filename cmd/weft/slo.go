package main

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/ritwikmitra/go-weft"
)

// serverFaults is a PromQL regular expression matching the error.type of
// server faults (weft.Code.ServerFault), leaving out UNIMPLEMENTED, which
// a release or a load spike does not cause. The canary analysis and
// slo_status count the same faults.
func serverFaults() string {
	var codes []string
	for c := weft.CodeOK; c <= weft.CodeUnauthenticated; c++ {
		if c.ServerFault() && c != weft.CodeUnimplemented {
			codes = append(codes, c.String())
		}
	}
	return strings.Join(codes, "|")
}

// redSeries selects a service's RED metric series with suffix (_count or
// _bucket) and extra label matchers.
func redSeries(service, suffix, extra string) string {
	return fmt.Sprintf(`{__name__=~"http_server_request_duration_seconds%s|rpc_server_call_duration_seconds%s", job=%q%s}`, suffix, suffix, service, extra)
}

// promSample is one series of an instant query result.
type promSample struct {
	Labels map[string]string
	Value  float64
}

// promQuery runs an instant PromQL query through Grafana.
func (s *mcpServer) promQuery(ctx context.Context, q string) ([]promSample, error) {
	var res struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := s.grafanaGet(ctx, apiPath("/api/datasources/proxy/uid/prometheus/api/v1/query", url.Values{"query": {q}}), &res); err != nil {
		return nil, err
	}
	out := make([]promSample, 0, len(res.Data.Result))
	for _, r := range res.Data.Result {
		str, _ := r.Value[1].(string)
		v, _ := strconv.ParseFloat(str, 64)
		out = append(out, promSample{Labels: r.Metric, Value: v})
	}
	return out, nil
}

// sloLine is the RED summary of a service or one of its operations.
type sloLine struct {
	Operation        string   `json:"operation,omitempty"`
	RequestsPerSec   float64  `json:"requests_per_second"`
	ServerFaultRatio float64  `json:"server_fault_ratio"`
	P99Seconds       *float64 `json:"p99_seconds,omitempty"` // nil without traffic
}

// sloStatus summarises a service's RED metrics over the window, for the
// whole service and per operation (HTTP route or RPC method).
func (s *mcpServer) sloStatus(ctx context.Context, a observeArgs) (any, error) {
	if _, _, err := a.window(); err != nil {
		return nil, err
	}
	w := a.Since
	if w == "" {
		w = "15m"
	}
	by := map[string]*sloLine{}
	line := func(l map[string]string) *sloLine {
		op := l["http_route"] + l["rpc_method"]
		if by[op] == nil {
			by[op] = &sloLine{Operation: op}
		}
		return by[op]
	}
	queries := []struct {
		q   string
		set func(*sloLine, float64)
	}{
		{fmt.Sprintf(`sum by (http_route, rpc_method) (rate(%s[%s]))`, redSeries(a.Service, "_count", ""), w),
			func(l *sloLine, v float64) { l.RequestsPerSec = v }},
		{fmt.Sprintf(`sum by (http_route, rpc_method) (rate(%s[%s])) / sum by (http_route, rpc_method) (rate(%s[%s]))`,
			redSeries(a.Service, "_count", `, error_type=~"`+serverFaults()+`"`), w, redSeries(a.Service, "_count", ""), w),
			func(l *sloLine, v float64) { l.ServerFaultRatio = v }},
		{fmt.Sprintf(`histogram_quantile(0.99, sum by (le, http_route, rpc_method) (rate(%s[%s])))`, redSeries(a.Service, "_bucket", ""), w),
			func(l *sloLine, v float64) { l.P99Seconds = &v }},
	}
	for _, q := range queries {
		samples, err := s.promQuery(ctx, q.q)
		if err != nil {
			return nil, err
		}
		for _, sm := range samples {
			if !math.IsNaN(sm.Value) {
				q.set(line(sm.Labels), sm.Value)
			}
		}
	}
	ops := make([]sloLine, 0, len(by))
	for _, l := range by {
		ops = append(ops, *l)
	}
	return map[string]any{"service": a.Service, "window": w, "operations": ops,
		"note": "server_fault_ratio counts " + serverFaults() + "; client errors such as NOT_FOUND are not faults"}, nil
}
