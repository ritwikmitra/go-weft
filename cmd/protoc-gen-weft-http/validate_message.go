package main

import (
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
)

// message writes ValidateWeft and ValidateWeftAt for m, then the
// package-level values its checks use.
func (e *emitter) message(m *protogen.Message) {
	g, name := e.g, m.GoIdent.GoName
	e.msg, e.vars = name, 0
	fields := e.checkedFields(m)
	violation := g.QualifiedGoIdent(validatePkg.Ident("Violation"))
	g.P("// ValidateWeft checks the buf.validate rules of ", m.Desc.FullName(), ".")
	g.P("func (x *", name, ") ValidateWeft() []", violation, " { return x.ValidateWeftAt(\"\", nil) }")
	g.P()
	g.P("// ValidateWeftAt appends the violations of x, with field paths under prefix, to vs.")
	g.P("func (x *", name, ") ValidateWeftAt(prefix string, vs []", violation, ") []", violation, " {")
	g.P("if x == nil { return vs }")
	g.P("m := x.ProtoReflect()")
	g.P("_ = m")
	if len(fields) > 0 {
		g.P("fd := _weftFields_", name, "()")
		g.P("_ = fd")
	}
	e.oneofs(m)
	for i, f := range fields {
		e.field(f, fmt.Sprintf("fd[%d]", i))
	}
	g.P("return vs")
	g.P("}")
	g.P()
	for _, d := range e.deferred {
		g.P(d)
	}
	e.deferred = nil
	if len(fields) > 0 {
		e.fieldDescriptors(name, fields)
	}
}

// fieldDescriptors writes the lazily built descriptors of fields, which
// the checks use to test presence.
func (e *emitter) fieldDescriptors(name string, fields []*protogen.Field) {
	g := e.g
	nums := make([]string, len(fields))
	for i, f := range fields {
		nums[i] = fmt.Sprintf("fs.ByNumber(%d)", f.Desc.Number())
	}
	g.P("var _weftFields_", name, " = ", syncPkg.Ident("OnceValue"), "(func() []", protoreflectPkg.Ident("FieldDescriptor"), " {")
	g.P("fs := (*", name, ")(nil).ProtoReflect().Descriptor().Fields()")
	g.P("return []", protoreflectPkg.Ident("FieldDescriptor"), "{", strings.Join(nums, ", "), "}")
	g.P("})")
	g.P()
}

// checkedFields are m's fields with rules or holding messages with rules,
// in declaration order (protovalidate's order); fields ignored always are
// left out.
func (e *emitter) checkedFields(m *protogen.Message) []*protogen.Field {
	var out []*protogen.Field
	for _, f := range m.Fields {
		if ignoredAlways(f.Desc) {
			continue
		}
		held := heldMessage(f)
		if held != nil && heldIgnoredAlways(f.Desc) {
			held = nil
		}
		if r := fieldRules(f.Desc); (r != nil && hasAnyField(r.ProtoReflect())) || (held != nil && e.vp.rules[held.FullName()]) {
			out = append(out, f)
		}
	}
	return out
}

// oneofs writes the required checks of m's oneofs.
func (e *emitter) oneofs(m *protogen.Message) {
	for _, o := range m.Oneofs {
		if o.Desc.IsSynthetic() || !oneofRequired(o.Desc) {
			continue
		}
		e.g.P("if m.WhichOneof(m.Descriptor().Oneofs().ByName(", strconv.Quote(string(o.Desc.Name())), ")) == nil {")
		e.violation(site{path: "prefix + " + strconv.Quote(string(o.Desc.Name()))}, rule{"", "required", "exactly one field is required in oneof"})
		e.g.P("}")
	}
}

// field writes the checks of f, whose descriptor is the expression fd:
// required, then (unless empty and ignored when empty) its value, read
// with the generated getter so no value is boxed.
func (e *emitter) field(f *protogen.Field, fd string) {
	g, rules := e.g, fieldRules(f.Desc)
	at := site{path: "prefix + " + strconv.Quote(string(f.Desc.Name()))}
	ignoreEmpty := f.Desc.HasPresence() || rules.GetIgnore().String() == "IGNORE_IF_ZERO_VALUE"
	switch {
	case rules.GetRequired():
		g.P("if !m.Has(", fd, ") {")
		e.violation(at, ruleOf("required", "value is required"))
		g.P("} else {")
	case ignoreEmpty:
		g.P("if m.Has(", fd, ") {")
	default:
		g.P("{")
	}
	t := target{fd: f.Desc, rules: rules, at: at, expr: "x.Get" + f.GoName + "()"}
	switch {
	case f.Desc.IsList():
		e.list(t)
	case f.Desc.IsMap():
		e.mapField(t)
	default:
		e.value(t)
	}
	g.P("}")
}
