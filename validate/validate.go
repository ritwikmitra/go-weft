// Package validate checks every request against the rules declared in its
// proto with buf.validate options, before the handler runs:
//
//	string name = 1 [(buf.validate.field).string.min_len = 1];
//
//	mw = append(mw, validate.Middleware(ordersv1.OrdersServiceValidation))
//
// protoc-gen-weft-http (`weft gen`) generates plain Go checks for the
// standard rules: presence, lengths, ranges, patterns, enums, list and map
// sizes, and the string and bytes formats (email, hostname, IP, URI, uuid,
// ulid, IP prefixes, host and port, HTTP headers). A message that uses any
// other rule (custom CEL, well-known types, predefined rules) is checked by
// protovalidate instead, through weft/validate/protovalidate, which the
// generated plan then names as its Engine. Both report the same rule IDs,
// messages and error.
//
// It runs for HTTP, gRPC and Connect alike, since all three decode into
// the same message before the middleware chain. Put it after
// authentication and authorization, so anonymous callers learn nothing
// about the request shape, and before the handler.
package validate

import (
	"context"
	"strings"

	"github.com/ritwikmitra/go-weft"
)

// Violation is one broken rule.
type Violation struct {
	// Field is the path of the field, e.g. "items[2].name" or `labels["env"]`;
	// empty for a rule on the whole message.
	Field string
	// Rule is the path of the rule within buf.validate.FieldRules, e.g.
	// "repeated.items.string.min_len".
	Rule string
	// RuleID identifies the rule, e.g. "string.min_len".
	RuleID string
	// Message says what is wrong, as protovalidate words it.
	Message string
	// ForKey reports that the violation is on a map key, not its value.
	ForKey bool
}

// Checker is implemented by messages whose rules protoc-gen-weft-http
// generated checks for.
type Checker interface {
	// ValidateWeft returns the message's violations, nil when it is valid.
	ValidateWeft() []Violation
}

// NestedChecker is the generated method a message's checks call on the
// messages it holds, with the path of the field that holds them.
type NestedChecker interface {
	// ValidateWeftAt appends the message's violations, with field paths
	// under prefix ("items[2]."), to vs.
	ValidateWeftAt(prefix string, vs []Violation) []Violation
}

// Engine validates the messages the generated checks do not cover.
// weft/validate/protovalidate provides one.
type Engine interface {
	// Check returns msg's violations. An error means the rules could not
	// be evaluated (a broken CEL expression), not that msg is invalid.
	Check(msg any) ([]Violation, error)
}

// Plan is how a service's requests are validated; protoc-gen-weft-http
// generates one per service as <Service>Validation.
type Plan struct {
	// Engine checks the messages listed in EngineMessages; nil when every
	// request type has generated checks.
	Engine Engine
	// EngineMessages names the request types that need Engine, each with
	// the rule that needs it ("pkg.Msg: timestamp rules on field born").
	EngineMessages []string
}

// Middleware validates each request with p: generated checks when the
// message has them, else p.Engine when it is set. Requests that have
// neither (no rules, or not protobuf messages) pass unchecked.
//
// A request that breaks a rule fails with INVALID_ARGUMENT (WEFT2301); the
// error's metadata maps each field path ("address.city", or "(message)"
// for a rule on the whole message) to what is wrong with it. A rule the
// engine cannot evaluate fails with INTERNAL (WEFT2302).
func Middleware(p Plan) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			vs, err := p.check(req)
			if err != nil {
				return nil, weft.Wrap(err, weft.CodeInternal, "VALIDATION_FAILED", "request validation rules could not be evaluated (WEFT2302)")
			}
			if len(vs) > 0 {
				return nil, Rejection(vs)
			}
			return next(ctx, req)
		}
	}
}

// check returns req's violations from its generated checks or the engine.
func (p Plan) check(req any) ([]Violation, error) {
	if c, ok := req.(Checker); ok {
		return c.ValidateWeft(), nil
	}
	if p.Engine == nil {
		return nil, nil
	}
	return p.Engine.Check(req)
}

// messageRule is the metadata key for violations of a rule on the whole
// message rather than on one field.
const messageRule = "(message)"

// Rejection is the error for a request with violations vs: INVALID_ARGUMENT
// (WEFT2301) with each field path mapped to its message in the metadata.
func Rejection(vs []Violation) *weft.Error {
	kv := make([]string, 0, 2*len(vs))
	summary := make([]string, 0, len(vs))
	for _, v := range vs {
		field := v.Field
		if field == "" {
			field = messageRule
		}
		kv = append(kv, field, v.Message)
		summary = append(summary, field+": "+v.Message)
	}
	msg := "invalid request: " + strings.Join(summary, "; ") + " (WEFT2301)"
	return weft.NewError(weft.CodeInvalidArgument, "INVALID_ARGUMENT", msg).WithMetadata(kv...)
}
