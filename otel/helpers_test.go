package otel_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/transport"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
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
