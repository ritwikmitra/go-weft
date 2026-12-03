package authn

import (
	"context"
	"errors"
	"strings"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// ErrInvalid marks a credential that was checked and refused. Verifiers
// wrap it; the middleware answers UNAUTHENTICATED for it and UNAVAILABLE
// for any other error.
var ErrInvalid = errors.New("invalid credential")

// Option configures Middleware.
type Option func(*options)

type options struct {
	header string
	scheme string
	public map[string]bool
}

// Public lets requests to the given operations ("/pkg.Service/Method")
// through without a credential. A credential they do carry is still
// verified, so a handler can tell signed-in callers apart.
func Public(operations ...string) Option {
	return func(o *options) {
		for _, op := range operations {
			o.public[op] = true
		}
	}
}

// Header reads the credential from header name, after the scheme prefix
// ("Bearer"). An empty scheme takes the whole value, as for API keys in
// "x-api-key". The default is the Authorization header with "Bearer".
func Header(name, scheme string) Option {
	return func(o *options) { o.header, o.scheme = name, scheme }
}

// Middleware verifies each request's credential with v and stores the
// caller in the context (FromContext, Subject). A request without a
// credential fails with UNAUTHENTICATED (WEFT2401) unless its operation is
// Public; a credential v refuses fails with UNAUTHENTICATED (WEFT2401);
// one v cannot check fails with UNAVAILABLE (WEFT2402), so clients retry.
func Middleware(v Verifier, opts ...Option) weft.Middleware {
	o := options{header: "Authorization", scheme: "Bearer", public: map[string]bool{}}
	for _, opt := range opts {
		opt(&o)
	}
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			credential, present := o.credential(tr)
			if !present {
				if tr != nil && o.public[tr.Operation()] {
					return next(ctx, req)
				}
				return nil, unauthenticated("credential required")
			}
			p, err := v.Verify(ctx, credential)
			if err != nil {
				return nil, refusal(err)
			}
			return next(NewContext(ctx, p), req)
		}
	}
}

// credential returns the request's credential and whether it has one. A
// header with another scheme counts as no credential.
func (o *options) credential(tr transport.Transporter) (string, bool) {
	if tr == nil {
		return "", false
	}
	v := tr.RequestHeader().Get(o.header)
	if o.scheme == "" {
		return v, v != ""
	}
	scheme, token, ok := strings.Cut(v, " ")
	if !ok || !strings.EqualFold(scheme, o.scheme) {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// refusal is the error for a credential that failed verification. The
// client sees a generic message; the cause (expired, wrong audience) is
// kept for the logs. A caller's own cancellation keeps its code.
func refusal(err error) error {
	switch {
	case errors.Is(err, ErrInvalid):
		return weft.Wrap(err, weft.CodeUnauthenticated, "UNAUTHENTICATED", "invalid credential (WEFT2401)")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return weft.Wrap(err, weft.CodeUnavailable, "AUTHN_UNAVAILABLE", "credential could not be verified (WEFT2402)")
}

// unauthenticated is the error for a request without a credential.
func unauthenticated(detail string) error {
	return weft.NewError(weft.CodeUnauthenticated, "UNAUTHENTICATED", detail+" (WEFT2401)")
}
