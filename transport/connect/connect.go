// Package connect serves Connect RPC (connect-go) handlers through the weft
// middleware chain. One handler answers the Connect, gRPC and gRPC-Web
// protocols, so browsers can call the service without a proxy. Mount it on
// the service's HTTP server (h2c is on by default), next to the REST
// routes:
//
//	httpSrv.Handle(ordersv1connect.NewOrdersServiceHandler(svc, weftconnect.Middleware(mw...)))
//
// Generate the handlers with protoc-gen-connect-go and its simple option,
// so they call the same methods as the gRPC server:
//
//	plugins:
//	  - local: [go, tool, -modfile=tools/go.mod, protoc-gen-connect-go]
//	    out: gen
//	    opt: [paths=source_relative, simple]
//
// grpc-go stays the default gRPC server: it is faster than connect-go.
package connect

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// Middleware returns a handler option that runs mw around every unary call
// (see Interceptor).
func Middleware(mw ...weft.Middleware) connect.HandlerOption {
	return connect.WithInterceptors(Interceptor(mw...))
}

// Interceptor runs mw, outermost first, around every unary call a handler
// serves, with the request message as the middleware's request.
// Middleware sees the operation ("/pkg.Service/Method"), the request
// headers and transport.KindConnect through transport.FromServerContext,
// and its errors reach the client with their weft code. Middleware must
// call the next handler to produce a reply; it may only replace the reply
// with an error. Streaming calls get the transport context but no
// middleware. On clients the interceptor does nothing.
func Interceptor(mw ...weft.Middleware) connect.Interceptor {
	return interceptor{chain: weft.Chain(mw...)}
}

type interceptor struct{ chain weft.Middleware }

// WrapUnary composes the chain once per procedure.
func (i interceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	h := i.chain(func(ctx context.Context, _ any) (any, error) {
		tr, _ := transport.FromServerContext(ctx)
		c := tr.(*call)
		res, err := next(ctx, c.req)
		if err != nil {
			return nil, fromConnect(err)
		}
		c.res = res
		return res.Any(), nil
	})
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if req.Spec().IsClient {
			return next(ctx, req)
		}
		c := &call{req: req, reply: http.Header{}}
		_, err := h(transport.NewServerContext(ctx, c), req.Any())
		if err == nil && c.res == nil {
			err = weft.NewError(weft.CodeInternal, "NO_REPLY", "middleware returned a reply without calling the handler")
		}
		if err != nil {
			return nil, toConnect(err, c.reply)
		}
		mergeHeader(c.res.Header(), c.reply)
		return c.res, nil
	}
}

// WrapStreamingClient leaves client streams alone.
func (interceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler gives streaming handlers the transport context.
func (interceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		c := &call{procedure: conn.Spec().Procedure, header: conn.RequestHeader(), reply: conn.ResponseHeader()}
		return next(transport.NewServerContext(ctx, c), conn)
	}
}

// call is the transport.Transporter of one Connect call.
type call struct {
	req       connect.AnyRequest // nil for streams
	res       connect.AnyResponse
	procedure string
	header    http.Header
	reply     http.Header
}

func (c *call) Kind() transport.Kind { return transport.KindConnect }

func (c *call) Operation() string {
	if c.req != nil {
		return c.req.Spec().Procedure
	}
	return c.procedure
}

func (c *call) RequestHeader() transport.Header {
	if c.req != nil {
		return c.req.Header()
	}
	return c.header
}

func (c *call) ReplyHeader() transport.Header { return c.reply }

// fromConnect turns a handler's *connect.Error into a weft error with the
// same code, so middleware (metrics, logs, breakers) classify it.
func fromConnect(err error) error {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	return weft.Wrap(err, weft.Code(ce.Code()), ce.Code().String(), ce.Message())
}

// toConnect turns a weft error into a *connect.Error with the same code,
// carrying the reason (Weft-Reason) and the headers middleware set.
func toConnect(err error, reply http.Header) error {
	e := weft.FromError(err)
	ce := connect.NewError(connect.Code(e.Code), errors.New(e.Message))
	if e.Reason != "" {
		ce.Meta().Set("Weft-Reason", e.Reason)
	}
	mergeHeader(ce.Meta(), reply)
	return ce
}

// mergeHeader adds src's values to dst.
func mergeHeader(dst, src http.Header) {
	for k, vs := range src {
		dst[k] = append(dst[k], vs...)
	}
}
