package redisrate

import (
	"context"

	"github.com/ritwikmitra/go-weft/authn"
	"github.com/ritwikmitra/go-weft/transport"
)

// BySubject charges each verified caller (weft/authn) its own counter.
// Anonymous requests are not limited here; limit them per replica with
// weft/resilience or with ByHeader on a gateway-set header.
func BySubject(ctx context.Context, _ any) (string, bool) {
	s, ok := authn.Subject(ctx)
	return "subject:" + s, ok && s != ""
}

// ByHeader charges each value of request header name its own counter, for
// example an API key or a tenant header the gateway sets. Requests without
// the header are not limited.
func ByHeader(name string) KeyFunc {
	return func(ctx context.Context, _ any) (string, bool) {
		tr, ok := transport.FromServerContext(ctx)
		if !ok {
			return "", false
		}
		v := tr.RequestHeader().Get(name)
		return "header:" + name + ":" + v, v != ""
	}
}

// PerOperation charges each operation separately within key: the caller
// gets the limit once per method instead of once in total.
func PerOperation(key KeyFunc) KeyFunc {
	return func(ctx context.Context, req any) (string, bool) {
		k, ok := key(ctx, req)
		tr, hasOp := transport.FromServerContext(ctx)
		if !ok || !hasOp {
			return k, ok
		}
		return k + ":" + tr.Operation(), true
	}
}

// setReplyHeader sets a reply header, when the request has a transport.
func setReplyHeader(ctx context.Context, name, value string) {
	if tr, ok := transport.FromServerContext(ctx); ok {
		tr.ReplyHeader().Set(name, value)
	}
}
