package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeGrafana answers the data source proxy paths the tools use and
// records the queries it was sent.
func fakeGrafana(t *testing.T, queries *[]string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/datasources/proxy/uid/tempo/api/search", func(w http.ResponseWriter, r *http.Request) {
		*queries = append(*queries, r.URL.Query().Get("q"))
		_, _ = w.Write([]byte(`{"traces":[{"traceID":"abc123","rootTraceName":"GET /v1/x","startTimeUnixNano":"1700000000000000000","durationMs":12}]}`))
	})
	mux.HandleFunc("/api/datasources/proxy/uid/tempo/api/traces/0123456789abcdef0123456789abcdef", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"orders"}}]},
			"scopeSpans":[{"spans":[{"spanId":"AQID","name":"child","kind":"SPAN_KIND_CLIENT","startTimeUnixNano":"2000000","endTimeUnixNano":"3000000","status":{"code":"STATUS_CODE_ERROR"}},
			{"spanId":"BAU=","name":"root","kind":"SPAN_KIND_SERVER","startTimeUnixNano":"1000000","endTimeUnixNano":"5000000"}]}]}]}`))
	})
	mux.HandleFunc("/api/datasources/proxy/uid/loki/loki/api/v1/query_range", func(w http.ResponseWriter, r *http.Request) {
		*queries = append(*queries, r.URL.Query().Get("query"))
		_, _ = w.Write([]byte(`{"data":{"result":[{"stream":{"service_name":"orders","trace_id":"abc","severity_text":"ERROR"},"values":[["1700000000000000000","boom"]]}]}}`))
	})
	mux.HandleFunc("/api/datasources/proxy/uid/prometheus/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		*queries = append(*queries, r.URL.Query().Get("query"))
		_, _ = w.Write([]byte(`{"data":{"result":[{"metric":{"http_route":"/v1/x"},"value":[1700000000,"0.5"]}]}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// connectMCP runs the observability tools against grafana and returns a
// client session and the audit log path.
func connectMCP(t *testing.T, grafana string) (*sdk.ClientSession, string) {
	t.Helper()
	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	s := &mcpServer{grafana: grafana, audit: &auditLog{path: audit}, http: &http.Client{Timeout: 5 * time.Second},
		srv: sdk.NewServer(&sdk.Implementation{Name: "weft"}, nil)}
	s.registerObserveTools()
	st, ct := sdk.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := s.srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, audit
}

// callJSON calls a tool and decodes its text result.
func callJSON(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(res.Content[0].(*sdk.TextContent).Text), &out)
	return out, res.IsError
}

func TestObserveTools(t *testing.T) {
	var queries []string
	cs, audit := connectMCP(t, fakeGrafana(t, &queries).URL)
	if out, isErr := callJSON(t, cs, "traces", map[string]any{"service": "orders", "errors_only": true}); isErr || len(out["traces"].([]any)) != 1 {
		t.Fatalf("traces %v", out)
	}
	out, _ := callJSON(t, cs, "trace", map[string]any{"trace_id": "0123456789abcdef0123456789abcdef"})
	spans := out["spans"].([]any)
	first := spans[0].(map[string]any)
	if first["name"] != "root" || first["span_id"] != "0405" || spans[1].(map[string]any)["start_ms"] != 1.0 || spans[1].(map[string]any)["error"] != true {
		t.Fatalf("spans %v", spans)
	}
	if out, _ := callJSON(t, cs, "logs", map[string]any{"service": "orders", "contains": `say "hi"`, "errors_only": true}); out["lines"].([]any)[0].(map[string]any)["trace_id"] != "abc" {
		t.Fatalf("logs %v", out)
	}
	if out, _ := callJSON(t, cs, "slo_status", map[string]any{"service": "orders", "since": "5m"}); len(out["operations"].([]any)) != 1 {
		t.Fatalf("slo %v", out)
	}
	want := []string{`{resource.service.name="orders" && status=error}`, `{service_name="orders"} |= "say \"hi\"" | detected_level="error"`}
	if queries[0] != want[0] || queries[1] != want[1] || !strings.Contains(queries[3], `error_type=~"`+serverFaults()+`"`) {
		t.Fatalf("queries %q", queries)
	}
	if _, isErr := callJSON(t, cs, "logs", map[string]any{"service": `orders"} or {x="`}); !isErr {
		t.Fatal("a service name that could change the query was accepted")
	}
	b, _ := os.ReadFile(audit)
	if n := strings.Count(string(b), "\n"); n != 5 || !strings.Contains(string(b), `"ok":false`) {
		t.Fatalf("audit log has %d entries:\n%s", n, b)
	}
}

func TestServerFaults(t *testing.T) {
	if got := serverFaults(); got != "UNKNOWN|DEADLINE_EXCEEDED|INTERNAL|UNAVAILABLE|DATA_LOSS" {
		t.Fatal(got)
	}
}
