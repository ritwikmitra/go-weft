package otel_test

import (
	"context"
	"net/http"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/transport"
)

// benchMiddleware measures the middleware on a gRPC request with traces
// sampled at ratio.
func benchMiddleware(b *testing.B, ratio float64) {
	var cfg weftotel.Config
	_ = config.ApplyDefaults(&cfg)
	cfg.SampleRatio = ratio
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

func BenchmarkMiddlewareUnsampled(b *testing.B) { benchMiddleware(b, 0) }

func BenchmarkMiddlewareSampled(b *testing.B) { benchMiddleware(b, 1) }
