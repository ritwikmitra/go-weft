package otel

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// durationBuckets are the semantic-convention buckets for request durations,
// in seconds.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// Middleware traces every request and records RED metrics. Put it first in
// the chain, before middleware.Defaults, so log lines carry the span's trace
// ID and recovered panics are counted as errors.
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
			code := weft.CodeOf(err)
			if span.IsRecording() {
				span.SetAttributes(spanAttrs(tr, code)...)
				if serverFault(code) {
					span.SetStatus(codes.Error, err.Error())
					span.RecordError(err)
				}
			}
			t.red.record(ctx, tr, code, elapsed)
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

func spanAttrs(tr transport.Transporter, code weft.Code) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, 5)
	if h, ok := tr.(transport.HTTPTransporter); ok {
		attrs = append(attrs,
			semconv.HTTPRequestMethodKey.String(h.Method()),
			semconv.HTTPRoute(h.Route()),
			semconv.HTTPResponseStatusCode(code.HTTPStatus()),
		)
	} else {
		attrs = append(attrs,
			semconv.RPCSystemNameGRPC,
			semconv.RPCMethod(strings.TrimPrefix(tr.Operation(), "/")),
			semconv.RPCResponseStatusCode(code.String()),
		)
	}
	attrs = append(attrs, attribute.String("weft.operation", tr.Operation()))
	if code != weft.CodeOK {
		attrs = append(attrs, semconv.ErrorTypeKey.String(code.String()))
	}
	return attrs
}

// serverFault reports whether code means the server failed, as opposed to
// the client sending a bad request. Only server faults mark a server span as
// an error, following the semantic conventions.
func serverFault(code weft.Code) bool {
	switch code {
	case weft.CodeUnknown, weft.CodeDeadlineExceeded, weft.CodeUnimplemented,
		weft.CodeInternal, weft.CodeUnavailable, weft.CodeDataLoss:
		return true
	}
	return false
}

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

// red records request duration histograms. Attribute sets are built once per
// (route, code) and cached, so recording does not allocate them per request.
type red struct {
	http, rpc metric.Float64Histogram

	mu    sync.Mutex
	cache atomic.Pointer[map[redKey][]metric.RecordOption]
}

type redKey struct {
	kind              transport.Kind
	op, method, route string
	code              weft.Code
}

// maxRedKeys bounds the cache; beyond it attributes are built per request.
const maxRedKeys = 4096

func newRED(m metric.Meter) (*red, error) {
	h, err := m.Float64Histogram("http.server.request.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of HTTP server requests."), metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return nil, err
	}
	r, err := m.Float64Histogram("rpc.server.call.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of RPCs received by the server."), metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return nil, err
	}
	rd := &red{http: h, rpc: r}
	empty := map[redKey][]metric.RecordOption{}
	rd.cache.Store(&empty)
	return rd, nil
}

func (r *red) record(ctx context.Context, tr transport.Transporter, code weft.Code, seconds float64) {
	hist := r.rpc
	k := redKey{kind: tr.Kind(), op: tr.Operation(), code: code}
	if h, ok := tr.(transport.HTTPTransporter); ok {
		hist = r.http
		k.method, k.route = h.Method(), h.Route()
	}
	if !hist.Enabled(ctx) {
		return
	}
	opts, ok := (*r.cache.Load())[k]
	if !ok {
		opts = r.attrs(k)
	}
	hist.Record(ctx, seconds, opts...)
}

func (r *red) attrs(k redKey) []metric.RecordOption {
	var kv []attribute.KeyValue
	if k.kind == transport.KindHTTP && k.route != "" {
		kv = []attribute.KeyValue{
			semconv.HTTPRequestMethodKey.String(k.method),
			semconv.HTTPRoute(k.route),
			semconv.HTTPResponseStatusCode(k.code.HTTPStatus()),
		}
	} else {
		kv = []attribute.KeyValue{
			semconv.RPCSystemNameGRPC,
			semconv.RPCMethod(strings.TrimPrefix(k.op, "/")),
			semconv.RPCResponseStatusCode(k.code.String()),
		}
	}
	if k.code != weft.CodeOK {
		kv = append(kv, semconv.ErrorTypeKey.String(k.code.String()))
	}
	opt := []metric.RecordOption{metric.WithAttributeSet(attribute.NewSet(kv...))}

	r.mu.Lock()
	defer r.mu.Unlock()
	old := *r.cache.Load()
	if _, ok := old[k]; ok || len(old) >= maxRedKeys {
		return opt
	}
	next := make(map[redKey][]metric.RecordOption, len(old)+1)
	for kk, v := range old {
		next[kk] = v
	}
	next[k] = opt
	r.cache.Store(&next)
	return opt
}
