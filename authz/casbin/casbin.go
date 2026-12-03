// Package casbin is an authz.Authorizer on a casbin enforcer: RBAC, ABAC
// or ACL policies from a model and a policy store (files, a database
// adapter, ...).
//
//	e, err := casbin.NewSyncedEnforcer(model, policy) // github.com/casbin/casbin/v3
//	a, err := weftcasbin.New(e)
//	mw = append(mw, authz.Middleware(a, authz.HeaderSubject("x-user-id")))
//
// By default the enforcer is asked Enforce(subject, operation); RBACModel
// is a model for that request. Use Request to send other values, such as
// fields of the request message.
package casbin

import (
	"context"
	"fmt"

	"github.com/ritwikmitra/go-weft/authz"
)

// RBACModel is a casbin model for the default request: roles (g) and
// operations matched with keyMatch, so "/shop.v1.ShopService/*" covers a
// whole service. A policy line reads `p, admin, /shop.v1.ShopService/*`;
// `g, alice, admin` gives alice the admin role.
const RBACModel = `[request_definition]
r = sub, op

[policy_definition]
p = sub, op

[role_definition]
g = _, _

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = g(r.sub, p.sub) && keyMatch(r.op, p.op)
`

// Enforcer is the casbin enforcer method the adapter calls.
// *casbin.SyncedEnforcer and *casbin.SyncedCachedEnforcer implement it
// and are safe while policies change; a plain *casbin.Enforcer is safe
// only if its policy never changes after startup.
type Enforcer interface {
	Enforce(rvals ...any) (bool, error)
}

// Authorizer asks a casbin enforcer about each request.
type Authorizer struct {
	e       Enforcer
	request func(authz.Request) []any
}

// Option configures New.
type Option func(*Authorizer)

// Request sets the values passed to Enforce for each request; they must
// match the model's request_definition.
func Request(f func(authz.Request) []any) Option {
	return func(a *Authorizer) { a.request = f }
}

// New returns an Authorizer on e. It asks e once about an empty request,
// so a model whose request_definition does not match the request fails
// here (WEFT2003) instead of on every call.
func New(e Enforcer, opts ...Option) (*Authorizer, error) {
	a := &Authorizer{e: e, request: func(r authz.Request) []any { return []any{r.Subject, r.Operation} }}
	for _, o := range opts {
		o(a)
	}
	if _, err := e.Enforce(a.request(authz.Request{})...); err != nil {
		return nil, fmt.Errorf("casbin: the model rejects the request values: %w (WEFT2003)", err)
	}
	return a, nil
}

// Allow reports whether the enforcer allows r.
func (a *Authorizer) Allow(_ context.Context, r authz.Request) (bool, error) {
	return a.e.Enforce(a.request(r)...)
}

// Unwrap returns the enforcer, to change policies at run time.
func (a *Authorizer) Unwrap() Enforcer { return a.e }
