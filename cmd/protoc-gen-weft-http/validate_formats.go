package main

import (
	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// stringFormat is a well-known string format rule: the validate helper
// that checks it, and its messages (protovalidate's). An empty emptyMsg
// means an empty value is checked like any other.
type stringFormat struct{ fn, msg, emptyMsg string }

// validOf is the usual pair of messages for a format named what.
func validOf(fn, what string) stringFormat {
	return stringFormat{fn, "must be a valid " + what, "value is empty, which is not a valid " + what}
}

// stringFormats are the string.<name> format rules generated checks
// cover: all of protovalidate's except protobuf_fqn and protobuf_dot_fqn,
// which protovalidate itself evaluates with CEL.
var stringFormats = map[protoreflect.Name]stringFormat{
	"email":               validOf("IsEmail", "email address"),
	"hostname":            validOf("IsHostname", "hostname"),
	"ip":                  validOf("IsIP", "IP address"),
	"ipv4":                validOf("IsIPv4", "IPv4 address"),
	"ipv6":                validOf("IsIPv6", "IPv6 address"),
	"uri":                 validOf("IsURI", "URI"),
	"uri_ref":             {"IsURIRef", "must be a valid URI Reference", ""},
	"address":             validOf("IsAddress", "hostname, or ip address"),
	"uuid":                validOf("IsUUID", "UUID"),
	"tuuid":               validOf("IsTUUID", "trimmed UUID"),
	"ulid":                validOf("IsULID", "ULID"),
	"ip_with_prefixlen":   validOf("IsIPWithPrefixLen", "IP prefix"),
	"ipv4_with_prefixlen": validOf("IsIPv4WithPrefixLen", "IPv4 address with prefix length"),
	"ipv6_with_prefixlen": validOf("IsIPv6WithPrefixLen", "IPv6 address with prefix length"),
	"ip_prefix":           validOf("IsIPPrefix", "IP prefix"),
	"ipv4_prefix":         validOf("IsIPv4Prefix", "IPv4 prefix"),
	"ipv6_prefix":         validOf("IsIPv6Prefix", "IPv6 prefix"),
	"host_and_port": {"IsHostAndPort", "must be a valid host (hostname or IP address) and port pair",
		"value is empty, which is not a valid host and port pair"},
}

// stringFormat writes the check of r's well-known format, if one is set:
// an empty value and a malformed one are separate rules.
func (e *emitter) stringFormat(r *validate.StringRules, s site) {
	rm := r.ProtoReflect()
	fd := rm.WhichOneof(rm.Descriptor().Oneofs().ByName("well_known"))
	switch {
	case fd == nil:
		return
	case fd.Name() == "well_known_regex":
		e.headerFormat(r, s)
		return
	case !rm.Get(fd).Bool():
		return // a format set to false checks nothing
	}
	name, f := "string."+string(fd.Name()), stringFormats[fd.Name()]
	if f.emptyMsg != "" {
		e.g.P("if s == \"\" {")
		e.violation(s, rule{name, name + "_empty", f.emptyMsg})
		e.g.P("} else if !", validatePkg.Ident(f.fn), "(s) {")
	} else {
		e.g.P("if !", validatePkg.Ident(f.fn), "(s) {")
	}
	e.violation(s, ruleOf(name, f.msg))
	e.g.P("}")
}

// headerFormat writes the HTTP header name or value check of
// string.well_known_regex; strict (RFC 7230) unless strict is set false.
func (e *emitter) headerFormat(r *validate.StringRules, s site) {
	const path = "string.well_known_regex"
	strict := "true"
	if r.HasStrict() && !r.GetStrict() {
		strict = "false"
	}
	if r.GetWellKnownRegex() == validate.KnownRegex_KNOWN_REGEX_HTTP_HEADER_NAME {
		e.g.P("if s == \"\" {")
		e.violation(s, rule{path, path + ".header_name_empty", "value is empty, which is not a valid HTTP header name"})
		e.g.P("} else if !", validatePkg.Ident("IsHeaderName"), "(s, ", strict, ") {")
		e.violation(s, rule{path, path + ".header_name", "must be a valid HTTP header name"})
		e.g.P("}")
		return
	}
	e.g.P("if !", validatePkg.Ident("IsHeaderValue"), "(s, ", strict, ") {")
	e.violation(s, rule{path, path + ".header_value", "must be a valid HTTP header value"})
	e.g.P("}")
}

// bytesFormats are the bytes.<name> format rules: the lengths a valid
// value has, and what it is.
var bytesFormats = map[protoreflect.Name]struct {
	sizes string // Go condition on n that a valid length meets
	what  string
}{
	"ip":   {"n == 4 || n == 16", "IP address"},
	"ipv4": {"n == 4", "IPv4 address"},
	"ipv6": {"n == 16", "IPv6 address"},
	"uuid": {"n == 16", "UUID"},
}

// bytesFormat writes the check of r's well-known format, if one is set:
// by length, as protovalidate checks it.
func (e *emitter) bytesFormat(r *validate.BytesRules, s site) {
	rm := r.ProtoReflect()
	fd := rm.WhichOneof(rm.Descriptor().Oneofs().ByName("well_known"))
	if fd == nil || !rm.Get(fd).Bool() {
		return
	}
	name, f := "bytes."+string(fd.Name()), bytesFormats[fd.Name()]
	e.g.P("if n := len(b); n == 0 {")
	e.violation(s, rule{name, name + "_empty", "value is empty, which is not a valid " + f.what})
	e.g.P("} else if !(", f.sizes, ") {")
	e.violation(s, ruleOf(name, "must be a valid "+f.what))
	e.g.P("}")
}
