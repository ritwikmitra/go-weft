package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// generatedRules lists, per buf.validate rules message, the rules weft
// generates checks for. A rule missing here (a string format, a custom
// CEL expression, a rule added to buf.validate later) sends its message
// to protovalidate, so no rule is ever skipped. "example" only documents.
var generatedRules = map[protoreflect.Name][]protoreflect.Name{
	"StringRules": {"const", "len", "min_len", "max_len", "len_bytes", "min_bytes", "max_bytes", "pattern", "prefix", "suffix", "contains", "not_contains", "in", "not_in",
		"email", "hostname", "ip", "ipv4", "ipv6", "uri", "uri_ref", "address", "uuid", "tuuid", "ulid", "ip_with_prefixlen", "ipv4_with_prefixlen",
		"ipv6_with_prefixlen", "ip_prefix", "ipv4_prefix", "ipv6_prefix", "host_and_port", "well_known_regex", "strict", "example"},
	"BytesRules":    {"const", "len", "min_len", "max_len", "prefix", "suffix", "contains", "in", "not_in", "ip", "ipv4", "ipv6", "uuid", "example"},
	"BoolRules":     {"const", "example"},
	"EnumRules":     {"const", "defined_only", "in", "not_in", "example"},
	"RepeatedRules": {"min_items", "max_items", "unique", "items"},
	"MapRules":      {"min_pairs", "max_pairs", "keys", "values"},
}

// numericRules are the rules of every numeric rules message
// (Int32Rules ... DoubleRules); "finite" only exists on floats.
var numericRules = []protoreflect.Name{"const", "lt", "lte", "gt", "gte", "in", "not_in", "finite", "example"}

// ruleKinds maps the FieldRules type fields to the field kind they apply to.
var ruleKinds = map[protoreflect.Name]protoreflect.Kind{
	"string": protoreflect.StringKind, "bytes": protoreflect.BytesKind, "bool": protoreflect.BoolKind,
	"enum": protoreflect.EnumKind, "float": protoreflect.FloatKind, "double": protoreflect.DoubleKind,
	"int32": protoreflect.Int32Kind, "int64": protoreflect.Int64Kind, "uint32": protoreflect.Uint32Kind,
	"uint64": protoreflect.Uint64Kind, "sint32": protoreflect.Sint32Kind, "sint64": protoreflect.Sint64Kind,
	"fixed32": protoreflect.Fixed32Kind, "fixed64": protoreflect.Fixed64Kind,
	"sfixed32": protoreflect.Sfixed32Kind, "sfixed64": protoreflect.Sfixed64Kind,
}

// fieldRules returns the buf.validate rules on fd, or nil.
func fieldRules(fd protoreflect.FieldDescriptor) *validate.FieldRules {
	r, _ := proto.GetExtension(fd.Options(), validate.E_Field).(*validate.FieldRules)
	return r
}

// messageRules returns the buf.validate rules on md, or nil.
func messageRules(md protoreflect.MessageDescriptor) *validate.MessageRules {
	r, _ := proto.GetExtension(md.Options(), validate.E_Message).(*validate.MessageRules)
	return r
}

// oneofRequired reports whether od has (buf.validate.oneof).required.
func oneofRequired(od protoreflect.OneofDescriptor) bool {
	r, _ := proto.GetExtension(od.Options(), validate.E_Oneof).(*validate.OneofRules)
	return r.GetRequired()
}

// slot is what a set of field rules applies to: a field, or the items,
// keys or values of one. Kind, Enum and Message describe a single value.
type slot struct {
	fd     protoreflect.FieldDescriptor
	list   bool // a repeated field (not its items)
	mapped bool // a map field (not its keys or values)
}

func fieldSlot(fd protoreflect.FieldDescriptor) slot {
	return slot{fd: fd, list: fd.IsList(), mapped: fd.IsMap()}
}

// unsupported returns why generated checks cannot cover rules on s ("" if
// they can): the first rule outside the generated subset, a rule for
// another type, or a rule protovalidate would reject at compile time.
func unsupported(rules *validate.FieldRules, s slot) string {
	if rules == nil {
		return ""
	}
	reason := ""
	rules.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch name := f.Name(); {
		case f.IsExtension():
			reason = "predefined rule " + string(f.FullName())
		case name == "required" || name == "ignore":
		case name == "repeated" && s.list, name == "map" && s.mapped:
			reason = containerUnsupported(name, v.Message(), s)
		case s.fd.Message() != nil && !s.list && !s.mapped:
			reason = string(name) + " rules" // well-known types, wrappers
		case s.list || s.mapped || ruleKinds[name] != s.fd.Kind():
			reason = fmt.Sprintf("%s rules on a %s field", name, kindName(s))
		default:
			reason = typeUnsupported(name, v.Message())
		}
		return reason == ""
	})
	if reason == "" && len(rules.ProtoReflect().GetUnknown()) > 0 {
		reason = "predefined rule"
	}
	return reason
}

// containerUnsupported checks repeated or map rules and the rules on the
// items, keys or values they hold.
func containerUnsupported(name protoreflect.Name, rules protoreflect.Message, s slot) string {
	if r := typeUnsupported(name, rules); r != "" {
		return r
	}
	if name == "repeated" {
		if rules.Has(rules.Descriptor().Fields().ByName("unique")) && s.fd.Message() != nil {
			return "repeated.unique on messages"
		}
		items, _ := rules.Interface().(*validate.RepeatedRules)
		return prefixed("repeated.items.", nestedUnsupported(items.GetItems(), slot{fd: s.fd}))
	}
	m, _ := rules.Interface().(*validate.MapRules)
	if r := nestedUnsupported(m.GetKeys(), slot{fd: s.fd.MapKey()}); r != "" {
		return "map.keys." + r
	}
	return prefixed("map.values.", nestedUnsupported(m.GetValues(), slot{fd: s.fd.MapValue()}))
}

// nestedUnsupported checks the rules on items, keys or values, which may
// not say required.
func nestedUnsupported(rules *validate.FieldRules, s slot) string {
	if rules.GetRequired() {
		return "required"
	}
	return unsupported(rules, s)
}

// typeUnsupported checks the rules of one type (StringRules, Int32Rules ...)
// against the generated subset and protovalidate's compile-time checks.
func typeUnsupported(name protoreflect.Name, rules protoreflect.Message) string {
	allowed := generatedRules[rules.Descriptor().Name()]
	if _, numeric := ruleKinds[name]; numeric && allowed == nil {
		allowed = numericRules
	}
	if len(rules.GetUnknown()) > 0 {
		return string(name) + " predefined rule"
	}
	reason := ""
	rules.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case f.IsExtension() || !slices.Contains(allowed, f.Name()):
			reason = string(name) + "." + string(f.Name())
		case f.Name() == "pattern" && !compiles(v.String()):
			reason = string(name) + ".pattern that does not compile"
		case f.Name() == "well_known_regex" && v.Enum() != 1 && v.Enum() != 2:
			reason = string(name) + ".well_known_regex of an unknown kind"
		case f.Kind() == protoreflect.FloatKind || f.Kind() == protoreflect.DoubleKind:
			if f.Cardinality() != protoreflect.Repeated && math.IsNaN(v.Float()) {
				reason = string(name) + "." + string(f.Name()) + " of NaN"
			}
		}
		return reason == ""
	})
	return reason
}

// messageUnsupported returns why md's own rules (message rules and the
// rules on its fields, not the messages they hold) need protovalidate.
func messageUnsupported(md protoreflect.MessageDescriptor) string {
	if mr := messageRules(md); mr != nil && hasAnyField(mr.ProtoReflect()) {
		return "message rules (cel or oneof)"
	}
	fields := md.Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if r := unsupported(fieldRules(fd), fieldSlot(fd)); r != "" {
			return r + " on field " + string(fd.Name())
		}
	}
	return ""
}

// hasOwnRules reports whether md, its fields or its oneofs carry any rule.
func hasOwnRules(md protoreflect.MessageDescriptor) bool {
	if mr := messageRules(md); mr != nil && hasAnyField(mr.ProtoReflect()) {
		return true
	}
	for i := range md.Oneofs().Len() {
		if oneofRequired(md.Oneofs().Get(i)) {
			return true
		}
	}
	for i := range md.Fields().Len() {
		if r := fieldRules(md.Fields().Get(i)); r != nil && hasAnyField(r.ProtoReflect()) {
			return true
		}
	}
	return false
}

func hasAnyField(m protoreflect.Message) bool {
	found := len(m.GetUnknown()) > 0
	m.Range(func(protoreflect.FieldDescriptor, protoreflect.Value) bool { found = true; return false })
	return found
}

func kindName(s slot) string {
	switch {
	case s.list:
		return "repeated"
	case s.mapped:
		return "map"
	}
	return s.fd.Kind().String()
}

func prefixed(prefix, reason string) string {
	if reason == "" {
		return ""
	}
	return prefix + reason
}

func compiles(pattern string) bool {
	_, err := regexp.Compile(pattern)
	return err == nil
}
