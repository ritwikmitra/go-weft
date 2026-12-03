// Package opa is an authz.Authorizer that evaluates Rego policies with the
// Open Policy Agent library, in process: no sidecar and no network hop.
//
//	a, err := opa.New(ctx, "data.weft.authz.allow", rego.Module("authz.rego", policy))
//	mw = append(mw, authz.Middleware(a, authz.HeaderSubject("x-user-id")))
//
// The policy sees input.subject and input.operation:
//
//	package weft.authz
//	default allow := false
//	allow if input.subject == "admin"
//	allow if startswith(input.operation, "/shop.v1.ShopService/Get")
//
// Any rego option works (rego.Load for files or bundles, rego.Store for
// data); WithInput adds fields of the request message.
package opa

import (
	"context"
	"fmt"

	"github.com/open-policy-agent/opa/v1/rego"

	"github.com/ritwikmitra/go-weft/authz"
)

// Authorizer evaluates a prepared Rego query for each request.
type Authorizer struct {
	query rego.PreparedEvalQuery
	input func(authz.Request) any
}

// New compiles the policies given in opts and prepares query, which must
// evaluate to true to allow a request; an undefined result denies it.
// Compile errors and an empty query fail here (WEFT2003).
func New(ctx context.Context, query string, opts ...func(*rego.Rego)) (*Authorizer, error) {
	if query == "" {
		return nil, fmt.Errorf("opa: empty query (WEFT2003)")
	}
	pq, err := rego.New(append([]func(*rego.Rego){rego.Query(query)}, opts...)...).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("opa: %w (WEFT2003)", err)
	}
	return &Authorizer{query: pq, input: defaultInput}, nil
}

// defaultInput is {"subject": ..., "operation": ...}.
func defaultInput(r authz.Request) any {
	return map[string]any{"subject": r.Subject, "operation": r.Operation}
}

// WithInput replaces the policy input built from each request, for example
// to add fields of r.Message. It returns a.
func (a *Authorizer) WithInput(f func(authz.Request) any) *Authorizer {
	a.input = f
	return a
}

// Allow evaluates the query for r.
func (a *Authorizer) Allow(ctx context.Context, r authz.Request) (bool, error) {
	rs, err := a.query.Eval(ctx, rego.EvalInput(a.input(r)))
	if err != nil {
		return false, err
	}
	return rs.Allowed(), nil
}

// Unwrap returns the prepared query.
func (a *Authorizer) Unwrap() rego.PreparedEvalQuery { return a.query }
