// Package authz decides, for every request, whether its caller may run it.
// The decision comes from an Authorizer: weft/authz/casbin,
// weft/authz/openfga or weft/authz/opa, or your own.
//
//	enforcer, err := casbin.New(e)
//	mw = append(mw, authn.Middleware(verifier), authz.Middleware(enforcer, authn.Subject))
//
// authn.Subject is the caller authn.Middleware verified, so it must run
// first. HeaderSubject is for a caller the ingress gateway verified.
//
// The mesh proves which workload is calling (mTLS); authz decides what the
// end user may do. Put the middleware after logging and recovery, so
// refusals are logged, and before the handler's own work.
package authz

import (
	"context"
	"errors"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// Request is what an Authorizer decides on.
type Request struct {
	// Subject is the caller, as returned by the Subject func; empty when
	// the request carries none (an anonymous caller).
	Subject string
	// Operation is the full RPC name, for example
	// "/orders.v1.OrdersService/GetOrder".
	Operation string
	// Message is the decoded request message, for decisions that depend
	// on its fields (which order, which tenant).
	Message any
}

// Authorizer decides whether a request may run. It must be safe for
// concurrent use.
type Authorizer interface {
	// Allow reports whether r may run. An error means no decision could be
	// made; the middleware then refuses the request (it fails closed).
	Allow(ctx context.Context, r Request) (bool, error)
}

// Subject returns the caller of the request in ctx, and false when the
// request carries none.
type Subject func(ctx context.Context) (string, bool)

// HeaderSubject reads the caller from a request header, such as one the
// ingress gateway sets from a verified JWT claim (Istio's
// RequestAuthentication outputClaimToHeaders). Only trust a header that
// the gateway overwrites: a client could otherwise send it itself, and so
// could any mesh caller that does not come through the gateway. Prefer
// authn.Subject, which the service verifies itself.
func HeaderSubject(name string) Subject {
	return func(ctx context.Context) (string, bool) {
		tr, ok := transport.FromServerContext(ctx)
		if !ok {
			return "", false
		}
		v := tr.RequestHeader().Get(name)
		return v, v != ""
	}
}

// Middleware asks a for a decision before each request runs. A refused
// request fails with UNAUTHENTICATED when it has no subject and with
// PERMISSION_DENIED otherwise (WEFT2001); when a cannot decide, it fails
// with UNAVAILABLE (WEFT2002). Anonymous requests still reach a, so a
// policy can allow public operations.
func Middleware(a Authorizer, subject Subject) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			r := Request{Message: req}
			r.Subject, _ = subject(ctx)
			if tr, ok := transport.FromServerContext(ctx); ok {
				r.Operation = tr.Operation()
			}
			allowed, err := a.Allow(ctx, r)
			if err != nil {
				return nil, undecided(err)
			}
			if !allowed {
				return nil, refused(r)
			}
			return next(ctx, req)
		}
	}
}

// refused is the error for a request the Authorizer did not allow.
func refused(r Request) error {
	if r.Subject == "" {
		return weft.NewError(weft.CodeUnauthenticated, "UNAUTHENTICATED", "authentication required (WEFT2001)")
	}
	return weft.NewError(weft.CodePermissionDenied, "PERMISSION_DENIED", "not allowed to call "+r.Operation+" (WEFT2001)")
}

// undecided is the error for a request the Authorizer could not decide on.
// A caller's own cancellation keeps its code; anything else is UNAVAILABLE,
// so clients may retry.
func undecided(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return weft.Wrap(err, weft.CodeUnavailable, "AUTHZ_UNAVAILABLE", "authorization check failed (WEFT2002)")
}
