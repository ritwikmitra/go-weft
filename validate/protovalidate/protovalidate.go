// Package protovalidate is the engine weft/validate uses for the messages
// its generated checks do not cover: custom CEL rules, rules on well-known
// types (timestamps, durations, Any), bytes.pattern, protobuf names and
// predefined rules. It wraps buf.build/go/protovalidate, which links the
// CEL interpreter (about 7 MiB), so only services whose protos need it
// import this module.
//
// `weft gen` wires it in for you: the generated <Service>Validation plan
// names protovalidate.Engine() when one of the service's request types
// needs it, and go.mod gains this module. Nothing in main.go changes.
package protovalidate

import (
	"errors"
	"fmt"

	pv "buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft/validate"
)

// engine checks messages with a protovalidate validator.
type engine struct{ v pv.Validator }

// Engine returns an engine on protovalidate's shared validator, which
// compiles a message's rules on first use and caches them.
func Engine() validate.Engine { return engine{pv.GlobalValidator} }

// EngineWith returns an engine on v, for example one built with
// pv.WithMessages(...) to compile rules at startup.
func EngineWith(v pv.Validator) validate.Engine { return engine{v} }

// Check validates msg, which must be a protobuf message; anything else has
// no rules and passes. Broken rules are violations; rules protovalidate
// cannot compile or evaluate are an error.
func (e engine) Check(msg any) ([]validate.Violation, error) {
	m, ok := msg.(proto.Message)
	if !ok {
		return nil, nil
	}
	err := e.v.Validate(m)
	if err == nil {
		return nil, nil
	}
	var invalid *pv.ValidationError
	if !errors.As(err, &invalid) {
		return nil, fmt.Errorf("protovalidate: %w", err)
	}
	vs := make([]validate.Violation, 0, len(invalid.Violations))
	for _, v := range invalid.Violations {
		vs = append(vs, validate.Violation{
			Field:   pv.FieldPathString(v.Proto.GetField()),
			Rule:    pv.FieldPathString(v.Proto.GetRule()),
			RuleID:  v.Proto.GetRuleId(),
			Message: v.Proto.GetMessage(),
			ForKey:  v.Proto.GetForKey(),
		})
	}
	return vs, nil
}
