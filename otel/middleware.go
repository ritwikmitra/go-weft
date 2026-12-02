package otel

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// Middleware traces every request and records RED metrics. Put it first in
// the chain, before middleware.Defaults, so log lines carry the span's trace
// ID and recovered panics are counted as errors. Only server faults
// (weft.Code.ServerFault) mark a span as failed.
func (t *Telemetry) Middleware() weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, ok := transport.FromServerContext(ctx)
			if !ok {
				return next(ctx, req)
			}
			ctx = t.propagator.Extract(ctx, carrier(tr.RequestHeader()))
			ctx, span := t.tracer.Start(ctx, spanName(tr), serverSpan...)
			start := time.Now()
			reply, err := next(ctx, req)
			elapsed := time.Since(start).Seconds()
			rq := newRequest(tr, err)
			if span.IsRecording() {
				span.SetAttributes(append(rq.attrs(), operationKey.String(rq.op))...)
				if rq.code.ServerFault() {
					span.SetStatus(codes.Error, err.Error())
					span.RecordError(err)
				}
			}
			t.red.record(ctx, rq, elapsed)
			span.End()
			return reply, err
		}
	}
}

// spanName follows the semantic conventions: "GET /v1/orders/{id}" for HTTP
// routes and "orders.v1.Orders/GetOrder" for gRPC.
func spanName(tr transport.Transporter) string {
	if h, ok := tr.(transport.HTTPTransporter); ok && h.Route() != "" {
		return h.Method() + " " + h.Route()
	}
	return strings.TrimPrefix(tr.Operation(), "/")
}

// operationKey carries the full operation name ("/pkg.Service/Method") on
// spans, so HTTP and gRPC spans of one method can be found together.
var operationKey = attribute.Key("weft.operation")

// serverSpan is built once; building span options per request allocates.
var serverSpan = []trace.SpanStartOption{trace.WithSpanKind(trace.SpanKindServer)}

// carrier returns h as a propagation.TextMapCarrier without allocating
// when it already is one (gRPC metadata) or is an http.Header.
func carrier(h transport.Header) propagation.TextMapCarrier {
	switch c := h.(type) {
	case propagation.TextMapCarrier:
		return c
	case http.Header:
		return propagation.HeaderCarrier(c)
	}
	return headerCarrier{h}
}

// headerCarrier adapts any other transport.Header.
type headerCarrier struct{ h transport.Header }

func (c headerCarrier) Get(k string) string { return c.h.Get(k) }
func (c headerCarrier) Set(k, v string)     { c.h.Set(k, v) }
func (c headerCarrier) Keys() []string      { return nil } // not needed by trace context or baggage
