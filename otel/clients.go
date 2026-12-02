package otel

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
)

// HTTPTransport wraps base (nil means http.DefaultTransport) so outgoing
// requests carry trace context and get client spans and metrics.
func (t *Telemetry) HTTPTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return otelhttp.NewTransport(base,
		otelhttp.WithTracerProvider(t.tp), otelhttp.WithMeterProvider(t.mp), otelhttp.WithPropagators(t.propagator))
}

// GRPCClient returns a dial option that makes outgoing gRPC calls carry
// trace context and get client spans and metrics:
//
//	conn, err := wgrpc.NewClient("dns:///orders:9090", tel.GRPCClient())
func (t *Telemetry) GRPCClient() grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler(
		otelgrpc.WithTracerProvider(t.tp), otelgrpc.WithMeterProvider(t.mp), otelgrpc.WithPropagators(t.propagator)))
}
