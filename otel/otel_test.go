package otel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/ritwikmitra/go-weft"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/transport"
)

const (
	parentTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	parentSpan   = "00f067aa0ba902b7"
	traceparent1 = "00-" + parentTrace + "-" + parentSpan + "-01" // sampled
)

func TestHTTPSpanContinuesCallerTrace(t *testing.T) {
	f := newFixture(t, defaults(t))
	srv := f.httpServer(t, func(context.Context, any) (any, error) { return map[string]string{}, nil })
	if code := get(t, srv.URL+"/v1/orders/42", map[string]string{"traceparent": traceparent1}); code != 200 {
		t.Fatalf("status %d", code)
	}
	spans := f.spans.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("got %d spans", len(spans))
	}
	s := spans[0]
	if s.Name != "GET /v1/orders/{id}" || s.SpanKind != trace.SpanKindServer {
		t.Fatalf("span %q kind %v", s.Name, s.SpanKind)
	}
	if s.SpanContext.TraceID().String() != parentTrace || s.Parent.SpanID().String() != parentSpan {
		t.Fatalf("not a child of the caller: %v parent %v", s.SpanContext.TraceID(), s.Parent.SpanID())
	}
	attrs := attrMap(s.Attributes)
	if attrs["http.route"] != "/v1/orders/{id}" || attrs["http.response.status_code"] != "200" || attrs["weft.operation"] != "/orders.v1.Orders/GetOrder" {
		t.Fatalf("attrs %v", attrs)
	}
	// The log line written inside the handler carries the span's IDs.
	var line map[string]any
	if err := json.Unmarshal(f.out.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	if line["trace_id"] != parentTrace || line["span_id"] != s.SpanContext.SpanID().String() {
		t.Fatalf("log line %v", line)
	}
	// And the exported log record is correlated too.
	recs := f.logs.records()
	if len(recs) != 1 || recs[0].TraceID().String() != parentTrace {
		t.Fatalf("exported logs %v", recs)
	}
}

func TestREDMetrics(t *testing.T) {
	f := newFixture(t, defaults(t))
	srv := f.httpServer(t, func(_ context.Context, req any) (any, error) {
		if req == "404" {
			return nil, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "no such order")
		}
		return map[string]string{}, nil
	})
	get(t, srv.URL+"/v1/orders/1", nil)
	get(t, srv.URL+"/v1/orders/2", nil)
	get(t, srv.URL+"/v1/orders/404", nil)
	if code := get(t, srv.URL+"/v1/orders/bad", nil); code != 400 {
		t.Fatalf("decode failure status %d", code)
	}

	counts := map[string]uint64{}
	for _, dp := range histogram(t, f.reader, "http.server.request.duration") {
		a := attrMap(dp.Attributes.ToSlice())
		counts[a["http.response.status_code"]+" "+a["error.type"]] += dp.Count
		if a["error.type"] == "NOT_FOUND" && a["weft.error.reason"] != "ORDER_NOT_FOUND" {
			t.Fatalf("reason missing: %v", a)
		}
		if a["http.route"] != "/v1/orders/{id}" || a["http.request.method"] != "GET" {
			t.Fatalf("attrs %v", a)
		}
	}
	want := map[string]uint64{"200 ": 2, "404 NOT_FOUND": 1, "400 INVALID_ARGUMENT": 1}
	if len(counts) != len(want) {
		t.Fatalf("counts %v", counts)
	}
	for k, v := range want {
		if counts[k] != v {
			t.Fatalf("counts %v, want %v", counts, want)
		}
	}
}

func TestGRPCSpanAndMetric(t *testing.T) {
	f := newFixture(t, defaults(t))
	h := weft.Chain(f.tel.Middleware())(func(context.Context, any) (any, error) {
		return nil, weft.NewError(weft.CodeUnavailable, "DB_DOWN", "database unavailable")
	})
	tr := &fakeGRPC{op: "/orders.v1.Orders/GetOrder", h: http.Header{}}
	tr.h.Set("traceparent", traceparent1)
	if _, err := h(transport.NewServerContext(context.Background(), tr), nil); err == nil {
		t.Fatal("want error")
	}
	s := f.spans.GetSpans()[0]
	a := attrMap(s.Attributes)
	if s.Name != "orders.v1.Orders/GetOrder" || a["rpc.system.name"] != "grpc" || a["rpc.response.status_code"] != "UNAVAILABLE" {
		t.Fatalf("span %q attrs %v", s.Name, a)
	}
	if s.Status.Code.String() != "Error" {
		t.Fatalf("server fault not marked as error: %v", s.Status)
	}
	dps := histogram(t, f.reader, "rpc.server.call.duration")
	if len(dps) != 1 || attrMap(dps[0].Attributes.ToSlice())["rpc.method"] != "orders.v1.Orders/GetOrder" {
		t.Fatalf("datapoints %v", dps)
	}
	if len(dps[0].Exemplars) == 0 || dps[0].Exemplars[0].TraceID == nil {
		t.Fatal("no exemplar linking the metric to the trace")
	}
}

func TestClientErrorIsNotSpanError(t *testing.T) {
	cfg := defaults(t)
	cfg.SampleRatio = 1
	f := newFixture(t, cfg)
	h := weft.Chain(f.tel.Middleware())(func(context.Context, any) (any, error) {
		return nil, weft.NewError(weft.CodeNotFound, "X", "x")
	})
	_, _ = h(transport.NewServerContext(context.Background(), &fakeGRPC{op: "/a.B/C", h: http.Header{}}), nil)
	if s := f.spans.GetSpans()[0]; s.Status.Code.String() == "Error" {
		t.Fatal("NOT_FOUND marked the server span as an error")
	}
}

func TestSampling(t *testing.T) {
	cfg := defaults(t)
	cfg.SampleRatio = 0
	f := newFixture(t, cfg)
	h := weft.Chain(f.tel.Middleware())(func(context.Context, any) (any, error) { return nil, nil })
	_, _ = h(transport.NewServerContext(context.Background(), &fakeGRPC{op: "/a.B/C", h: http.Header{}}), nil)
	if n := len(f.spans.GetSpans()); n != 0 {
		t.Fatalf("ratio 0 sampled %d new traces", n)
	}
	tr := &fakeGRPC{op: "/a.B/C", h: http.Header{}}
	tr.h.Set("traceparent", traceparent1)
	_, _ = h(transport.NewServerContext(context.Background(), tr), nil)
	if n := len(f.spans.GetSpans()); n != 1 {
		t.Fatalf("sampled parent not followed: %d spans", n)
	}
	// Metrics are recorded for every request, sampled or not.
	if dps := histogram(t, f.reader, "rpc.server.call.duration"); dps[0].Count != 2 {
		t.Fatalf("count %d", dps[0].Count)
	}
}

func TestNoEndpointStillPropagatesToLogs(t *testing.T) {
	cfg := defaults(t)
	tel, err := weftotel.New(context.Background(), cfg, weft.Config{Name: "orders"}, weftotel.WithoutGlobal())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	logger := slog.New(tel.LogHandler(slog.NewJSONHandler(&out, nil)))
	h := weft.Chain(tel.Middleware())(func(ctx context.Context, _ any) (any, error) {
		logger.InfoContext(ctx, "x")
		return nil, nil
	})
	tr := &fakeGRPC{op: "/a.B/C", h: http.Header{}}
	tr.h.Set("traceparent", traceparent1)
	_, _ = h(transport.NewServerContext(context.Background(), tr), nil)
	if !strings.Contains(out.String(), `"trace_id":"`+parentTrace+`"`) {
		t.Fatalf("log line %s", out.String())
	}
	if err := tel.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBadSampleRatio(t *testing.T) {
	cfg := defaults(t)
	cfg.SampleRatio = 2
	if _, err := weftotel.New(context.Background(), cfg, weft.Config{}, weftotel.WithoutGlobal()); err == nil || !strings.Contains(err.Error(), "WEFT1402") {
		t.Fatalf("err = %v", err)
	}
}
