// Package transport carries request metadata through the context, so
// middleware can read the operation and headers without knowing whether the
// request arrived over HTTP or gRPC.
package transport

import "context"

// Kind identifies a transport.
type Kind string

// Transport kinds.
const (
	KindHTTP Kind = "http"
	KindGRPC Kind = "grpc"
)

// Header is the common subset of http.Header and gRPC metadata.
// http.Header satisfies it directly.
type Header interface {
	Get(key string) string
	Set(key, value string)
	Add(key, value string)
	Values(key string) []string
}

// Transporter describes the request being served.
type Transporter interface {
	Kind() Kind
	// Operation is the full RPC name, for example "/greeter.v1.Greeter/SayHello".
	// For hand-written HTTP routes it is the route pattern.
	Operation() string
	RequestHeader() Header
	ReplyHeader() Header
}

type serverKey struct{}

// NewServerContext returns a context carrying tr.
func NewServerContext(ctx context.Context, tr Transporter) context.Context {
	return context.WithValue(ctx, serverKey{}, tr)
}

// FromServerContext returns the Transporter stored in ctx, if any.
func FromServerContext(ctx context.Context) (Transporter, bool) {
	tr, ok := ctx.Value(serverKey{}).(Transporter)
	return tr, ok
}
