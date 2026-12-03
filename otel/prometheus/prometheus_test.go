package prometheus

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/ritwikmitra/go-weft/admin"
	"github.com/ritwikmitra/go-weft/health"
)

func TestScrapeServesWeftMetrics(t *testing.T) {
	prom, err := New(Config{Enabled: true, Path: "/metrics"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(prom.Reader()))
	t.Cleanup(func() { _ = mp.Shutdown(ctx) })
	counter, err := mp.Meter("test").Int64Counter("weft.test.requests")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(ctx, 3)
	srv := admin.NewServer(admin.Config{}, health.New(), nil)
	prom.Mount(srv)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != 200 || !strings.Contains(string(body), "weft_test_requests_total{") || !strings.Contains(string(body), "go_build_info") {
		t.Fatalf("GET /metrics = %d:\n%s", rec.Code, body)
	}
}

func TestDisabledDoesNothing(t *testing.T) {
	prom, err := New(Config{Enabled: false, Path: "/metrics"})
	if err != nil {
		t.Fatal(err)
	}
	if prom.Reader() != nil || prom.Handler() != nil {
		t.Fatal("a disabled exporter returned a reader or handler")
	}
	srv := admin.NewServer(admin.Config{}, health.New(), nil)
	prom.Mount(srv)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 404 {
		t.Fatalf("GET /metrics on a disabled exporter = %d, want 404", rec.Code)
	}
}

func TestValidatePath(t *testing.T) {
	if _, err := New(Config{Enabled: true, Path: "metrics"}); err == nil {
		t.Fatal("New accepted a path without a leading /")
	}
}
