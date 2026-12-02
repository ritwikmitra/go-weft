package otel_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	collogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"

	"github.com/ritwikmitra/go-weft"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/transport"
)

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
