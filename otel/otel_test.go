package otel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/transport"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

const (
	parentTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	parentSpan   = "00f067aa0ba902b7"
	traceparent1 = "00-" + parentTrace + "-" + parentSpan + "-01" // sampled
)

func defaults(t *testing.T) weftotel.Config {
	t.Helper()
	var cfg weftotel.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

type fixture struct {
	tel    *weftotel.Telemetry
	spans  *tracetest.InMemoryExporter
	reader *sdkmetric.ManualReader
	logs   *logCollector
	out    *bytes.Buffer
	logger *slog.Logger
}

func newFixture(t *testing.T, cfg weftotel.Config) *fixture {
	t.Helper()
	f := &fixture{spans: tracetest.NewInMemoryExporter(), reader: sdkmetric.NewManualReader(), logs: &logCollector{}, out: &bytes.Buffer{}}
	cfg.RuntimeMetrics = false
	tel, err := weftotel.New(context.Background(), cfg, weft.Config{Name: "orders", Version: "v1.2.3"},
		weftotel.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(f.spans)),
		weftotel.WithMetricReader(f.reader),
		weftotel.WithLogProcessor(f.logs),
		weftotel.WithoutGlobal())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Stop(context.Background()) })
	f.tel = tel
	f.logger = slog.New(tel.LogHandler(slog.NewJSONHandler(f.out, nil)))
	return f
}

// httpServer serves one generated-style route through the weft chain.
func (f *fixture) httpServer(t *testing.T, h weft.Handler) *httptest.Server {
	t.Helper()
	var cfg whttp.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	logging := func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			f.logger.InfoContext(ctx, "handled")
			return next(ctx, req)
		}
	}
	s := whttp.NewServer(cfg, whttp.Middleware(f.tel.Middleware(), logging))
	s.Register(whttp.Route{
		Method: "GET", Path: "/v1/orders/{id}", Operation: "/orders.v1.Orders/GetOrder",
		Decode: func(r *http.Request) (any, error) {
			if r.PathValue("id") == "bad" {
				return nil, errors.New("id must be numeric")
			}
			return r.PathValue("id"), nil
		},
		Handler: h,
	})
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string, header map[string]string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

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

// TestExportOTLP sends all three signals to an in-process OTLP/gRPC
// collector and checks Stop flushes them.
func TestExportOTLP(t *testing.T) {
	col := &collector{}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := grpc.NewServer()
	coltrace.RegisterTraceServiceServer(gs, traceSvc{collector: col})
	colmetrics.RegisterMetricsServiceServer(gs, metricSvc{collector: col})
	collogs.RegisterLogsServiceServer(gs, logSvc{collector: col})
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	cfg := defaults(t)
	cfg.Endpoint = lis.Addr().String()
	cfg.SampleRatio = 1
	tel, err := weftotel.New(context.Background(), cfg, weft.Config{Name: "orders", Version: "v1"}, weftotel.WithoutGlobal())
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(tel.LogHandler(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	h := weft.Chain(tel.Middleware())(func(ctx context.Context, _ any) (any, error) {
		logger.InfoContext(ctx, "hello")
		return nil, nil
	})
	_, _ = h(transport.NewServerContext(context.Background(), &fakeGRPC{op: "/a.B/C", h: http.Header{}}), nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tel.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	col.mu.Lock()
	defer col.mu.Unlock()
	if col.spans == 0 || col.metrics == 0 || col.logs == 0 {
		t.Fatalf("collector got spans=%d metrics=%d logs=%d", col.spans, col.metrics, col.logs)
	}
	if col.service != "orders" {
		t.Fatalf("service.name = %q", col.service)
	}
}

func BenchmarkMiddlewareUnsampled(b *testing.B) {
	var cfg weftotel.Config
	_ = config.ApplyDefaults(&cfg)
	cfg.SampleRatio = 0
	cfg.RuntimeMetrics = false
	tel, _ := weftotel.New(context.Background(), cfg, weft.Config{Name: "bench"},
		weftotel.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
		weftotel.WithMetricReader(sdkmetric.NewManualReader()), weftotel.WithoutGlobal())
	h := weft.Chain(tel.Middleware())(func(context.Context, any) (any, error) { return nil, nil })
	ctx := transport.NewServerContext(context.Background(), &fakeGRPC{op: "/a.B/C", h: http.Header{}})
	b.ReportAllocs()
	for b.Loop() {
		_, _ = h(ctx, nil)
	}
}

func BenchmarkMiddlewareSampled(b *testing.B) {
	var cfg weftotel.Config
	_ = config.ApplyDefaults(&cfg)
	cfg.SampleRatio = 1
	cfg.RuntimeMetrics = false
	tel, _ := weftotel.New(context.Background(), cfg, weft.Config{Name: "bench"},
		weftotel.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(tracetest.NewNoopExporter())),
		weftotel.WithMetricReader(sdkmetric.NewManualReader()), weftotel.WithoutGlobal())
	h := weft.Chain(tel.Middleware())(func(context.Context, any) (any, error) { return nil, nil })
	ctx := transport.NewServerContext(context.Background(), &fakeGRPC{op: "/a.B/C", h: http.Header{}})
	b.ReportAllocs()
	for b.Loop() {
		_, _ = h(ctx, nil)
	}
}

// --- helpers ---

type fakeGRPC struct {
	op string
	h  http.Header
}

func (f *fakeGRPC) Kind() transport.Kind            { return transport.KindGRPC }
func (f *fakeGRPC) Operation() string               { return f.op }
func (f *fakeGRPC) RequestHeader() transport.Header { return f.h }
func (f *fakeGRPC) ReplyHeader() transport.Header   { return http.Header{} }

func attrMap(kvs []attribute.KeyValue) map[string]string {
	m := map[string]string{}
	for _, kv := range kvs {
		m[string(kv.Key)] = kv.Value.String()
	}
	return m
}

func histogram(t *testing.T, r *sdkmetric.ManualReader, name string) []metricdata.HistogramDataPoint[float64] {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == name {
				return m.Data.(metricdata.Histogram[float64]).DataPoints
			}
		}
	}
	t.Fatalf("metric %s not found", name)
	return nil
}

type logCollector struct {
	mu   sync.Mutex
	recs []sdklog.Record
}

func (c *logCollector) OnEmit(_ context.Context, r *sdklog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recs = append(c.recs, r.Clone())
	return nil
}
func (c *logCollector) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }
func (c *logCollector) Shutdown(context.Context) error                         { return nil }
func (c *logCollector) ForceFlush(context.Context) error                       { return nil }
func (c *logCollector) records() []sdklog.Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sdklog.Record(nil), c.recs...)
}

type collector struct {
	mu                   sync.Mutex
	spans, metrics, logs int
	service              string
}

type traceSvc struct {
	coltrace.UnimplementedTraceServiceServer
	*collector
}

func (c traceSvc) Export(_ context.Context, r *coltrace.ExportTraceServiceRequest) (*coltrace.ExportTraceServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rs := range r.ResourceSpans {
		for _, a := range rs.Resource.Attributes {
			if a.Key == "service.name" {
				c.service = a.Value.GetStringValue()
			}
		}
		for _, ss := range rs.ScopeSpans {
			c.spans += len(ss.Spans)
		}
	}
	return &coltrace.ExportTraceServiceResponse{}, nil
}

type metricSvc struct {
	colmetrics.UnimplementedMetricsServiceServer
	*collector
}

func (c metricSvc) Export(_ context.Context, r *colmetrics.ExportMetricsServiceRequest) (*colmetrics.ExportMetricsServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rm := range r.ResourceMetrics {
		for _, sm := range rm.ScopeMetrics {
			c.metrics += len(sm.Metrics)
		}
	}
	return &colmetrics.ExportMetricsServiceResponse{}, nil
}

type logSvc struct {
	collogs.UnimplementedLogsServiceServer
	*collector
}

func (c logSvc) Export(_ context.Context, r *collogs.ExportLogsServiceRequest) (*collogs.ExportLogsServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rl := range r.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			c.logs += len(sl.LogRecords)
		}
	}
	return &collogs.ExportLogsServiceResponse{}, nil
}
