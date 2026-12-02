package otel

import (
	"context"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// durationBuckets are the semantic-convention buckets for request durations,
// in seconds.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// reasonKey carries weft.Error.Reason, e.g. LOAD_SHED or ORDER_NOT_FOUND.
// Reasons are stable identifiers from a fixed set, so they are safe as a
// metric attribute.
var reasonKey = attribute.Key("weft.error.reason")

// request is what spans and metrics record about a finished request. It is
// comparable, so it also keys the metric attribute cache.
type request struct {
	kind              transport.Kind
	op, method, route string
	code              weft.Code
	reason            string
}

// newRequest describes the request tr after it finished with err.
func newRequest(tr transport.Transporter, err error) request {
	rq := request{kind: tr.Kind(), op: tr.Operation(), code: weft.CodeOK}
	if h, ok := tr.(transport.HTTPTransporter); ok {
		rq.method, rq.route = h.Method(), h.Route()
	}
	if err != nil {
		e := weft.FromError(err)
		rq.code, rq.reason = e.Code, e.Reason
	}
	return rq
}

// attrs returns the semantic-convention attributes shared by the server
// span and the duration histogram: method, route and status for HTTP;
// system, method and status for gRPC; error.type and weft.error.reason for
// failures. http.route is left out when the request matched no route.
func (rq request) attrs() []attribute.KeyValue {
	kv := make([]attribute.KeyValue, 0, 6)
	if rq.kind == transport.KindHTTP {
		kv = append(kv, semconv.HTTPRequestMethodKey.String(rq.method))
		if rq.route != "" {
			kv = append(kv, semconv.HTTPRoute(rq.route))
		}
		kv = append(kv, semconv.HTTPResponseStatusCode(rq.code.HTTPStatus()))
	} else {
		system := semconv.RPCSystemNameGRPC
		if rq.kind != transport.KindGRPC {
			system = semconv.RPCSystemNameKey.String(string(rq.kind)) // e.g. "mcp" for tool calls
		}
		kv = append(kv, system,
			semconv.RPCMethod(strings.TrimPrefix(rq.op, "/")),
			semconv.RPCResponseStatusCode(rq.code.String()))
	}
	if rq.code != weft.CodeOK {
		kv = append(kv, semconv.ErrorTypeKey.String(rq.code.String()))
	}
	if rq.reason != "" {
		kv = append(kv, reasonKey.String(rq.reason))
	}
	return kv
}

// red records request duration histograms. Attribute sets are built once per
// distinct request and cached, so recording does not allocate them per
// request.
type red struct {
	http, rpc metric.Float64Histogram

	mu    sync.Mutex
	cache atomic.Pointer[map[request][]metric.RecordOption]
}

// maxRedKeys bounds the cache; beyond it attributes are built per request.
const maxRedKeys = 4096

// newRED creates the http.server.request.duration and
// rpc.server.call.duration histograms on m.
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
	rd.cache.Store(&map[request][]metric.RecordOption{})
	return rd, nil
}

// record adds one request of the given duration to its transport's
// histogram.
func (r *red) record(ctx context.Context, rq request, seconds float64) {
	hist := r.rpc
	if rq.kind == transport.KindHTTP {
		hist = r.http
	}
	if !hist.Enabled(ctx) {
		return
	}
	opts, ok := (*r.cache.Load())[rq]
	if !ok {
		opts = r.options(rq)
	}
	hist.Record(ctx, seconds, opts...)
}

// options builds the record options for rq and caches them, copy-on-write,
// until the cache holds maxRedKeys entries.
func (r *red) options(rq request) []metric.RecordOption {
	opt := []metric.RecordOption{metric.WithAttributeSet(attribute.NewSet(rq.attrs()...))}
	r.mu.Lock()
	defer r.mu.Unlock()
	old := *r.cache.Load()
	if _, ok := old[rq]; ok || len(old) >= maxRedKeys {
		return opt
	}
	next := maps.Clone(old)
	next[rq] = opt
	r.cache.Store(&next)
	return opt
}
