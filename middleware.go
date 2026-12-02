package weft

import "context"

// Handler is a transport-independent unary handler. Generated HTTP and gRPC
// code adapts every RPC method to this shape, so one middleware works on
// both transports.
type Handler func(ctx context.Context, req any) (any, error)

// Middleware wraps a Handler. Use transport.FromServerContext(ctx) to read
// the operation name, the transport kind and the request headers.
type Middleware func(Handler) Handler

// Chain composes middleware so that the first one is the outermost:
// Chain(a, b)(h) runs a, then b, then h.
//
// Compose once at registration time, not per request: the composed handler
// adds no allocations of its own.
func Chain(m ...Middleware) Middleware {
	return func(next Handler) Handler {
		for i := len(m) - 1; i >= 0; i-- {
			next = m[i](next)
		}
		return next
	}
}
