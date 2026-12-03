// Package authn establishes who is calling: it verifies the credential a
// request carries (a bearer token by default) and stores the caller in the
// request context. weft/authn/jwt verifies JWTs against an OIDC issuer's
// keys; any Verifier works.
//
//	verifier, err := jwt.New(ctx, cfg.Auth)
//	mw = append(mw,
//		authn.Middleware(verifier, authn.Public("/grpc.health.v1.Health/Check")),
//		authz.Middleware(enforcer, authn.Subject),
//	)
//
// The mesh proves which workload is calling (mTLS); authn proves which end
// user is. Put the middleware after logging and recovery, so refusals are
// logged, and before authorization and validation.
package authn

import (
	"context"
	"slices"
	"time"
)

// Principal is a verified caller.
type Principal struct {
	// Subject identifies the caller, for example the token's "sub" claim.
	Subject string
	// Issuer is who vouched for the caller, for example the token's "iss".
	Issuer string
	// Scopes are the permissions the credential grants ("orders.read").
	Scopes []string
	// Expires is when the credential stops being valid; zero if never.
	Expires time.Time
	// Claims holds every claim of the credential, for decisions on claims
	// weft does not map (tenant, roles, email). Treat it as read-only: it
	// is shared by every request that presents the same credential.
	Claims map[string]any
}

// HasScope reports whether p was granted scope.
func (p Principal) HasScope(scope string) bool {
	return slices.Contains(p.Scopes, scope)
}

// Verifier checks a credential. It must be safe for concurrent use.
type Verifier interface {
	// Verify returns the caller that credential proves. An error wrapping
	// ErrInvalid means the credential is not acceptable (bad signature,
	// expired, wrong audience); any other error means it could not be
	// checked (the issuer's keys could not be fetched).
	Verify(ctx context.Context, credential string) (Principal, error)
}

type principalKey struct{}

// NewContext returns a context carrying p, as the middleware does; useful
// in tests of handlers that read the caller.
func NewContext(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the verified caller of the request in ctx, and false
// for an anonymous request (no credential on a public operation).
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Subject returns the verified caller's subject, and false for an
// anonymous request. It has the signature of authz.Subject:
//
//	authz.Middleware(enforcer, authn.Subject)
func Subject(ctx context.Context) (string, bool) {
	p, ok := FromContext(ctx)
	return p.Subject, ok
}
