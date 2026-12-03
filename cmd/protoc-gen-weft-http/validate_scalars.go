package main

import (
	"fmt"
	"strconv"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/compiler/protogen"
)

var (
	bytesPkg   = protogen.GoImportPath("bytes")
	regexpPkg  = protogen.GoImportPath("regexp")
	slicesPkg  = protogen.GoImportPath("slices")
	stringsPkg = protogen.GoImportPath("strings")
	utf8Pkg    = protogen.GoImportPath("unicode/utf8")
)

// scalar writes the checks of t under its type's rules (string, bytes,
// bool, enum or a number). Messages match protovalidate's word for word.
func (e *emitter) scalar(t target) {
	switch r := t.rules.GetType().(type) {
	case *validate.FieldRules_String_:
		e.stringRules(r.String_, t)
	case *validate.FieldRules_Bytes:
		e.bytesRules(r.Bytes, t)
	case *validate.FieldRules_Bool:
		if r.Bool.HasConst() {
			e.check(fmt.Sprintf("%s != %t", t.expr, r.Bool.GetConst()), t.at, ruleOf("bool.const", fmt.Sprintf("must equal %t", r.Bool.GetConst())))
		}
	case *validate.FieldRules_Enum:
		e.enumRules(r.Enum, t)
	default:
		e.numericRules(t)
	}
}

// lengthSpec is a set of exact, minimum and maximum length rules of a
// type, counted in unit ("characters", "bytes"). A nil limit is unset.
type lengthSpec struct {
	typ, unit string
	names     [3]string
	limits    [3]*uint64
}

// lengths writes the checks of spec against n, declared by the caller.
func (e *emitter) lengths(s site, spec lengthSpec) {
	msgs := [3]string{"must be %d " + spec.unit, "must be at least %d " + spec.unit, "must be at most %d " + spec.unit}
	ops := [3]string{"!=", "<", ">"}
	for i, l := range spec.limits {
		if l != nil {
			e.check(fmt.Sprintf("n %s %d", ops[i], *l), s, ruleOf(spec.typ+"."+spec.names[i], fmt.Sprintf(msgs[i], *l)))
		}
	}
}

// stringRules writes StringRules checks, in protovalidate's order.
func (e *emitter) stringRules(r *validate.StringRules, t target) {
	g, s := e.g, t.at
	g.P("{")
	g.P("s := ", t.expr)
	g.P("_ = s")
	if r.HasConst() {
		e.check("s != "+strconv.Quote(r.GetConst()), s, ruleOf("string.const", fmt.Sprintf("must equal `%s`", r.GetConst())))
	}
	if r.HasLen() || r.HasMinLen() || r.HasMaxLen() {
		g.P("{")
		g.P("n := uint64(", utf8Pkg.Ident("RuneCountInString"), "(s))")
		e.lengths(s, lengthSpec{"string", "characters", [3]string{"len", "min_len", "max_len"},
			[3]*uint64{opt(r.HasLen(), r.GetLen()), opt(r.HasMinLen(), r.GetMinLen()), opt(r.HasMaxLen(), r.GetMaxLen())}})
		g.P("}")
	}
	if r.HasLenBytes() || r.HasMinBytes() || r.HasMaxBytes() {
		g.P("{")
		g.P("n := uint64(len(s))")
		e.lengths(s, lengthSpec{"string", "bytes", [3]string{"len_bytes", "min_bytes", "max_bytes"},
			[3]*uint64{opt(r.HasLenBytes(), r.GetLenBytes()), opt(r.HasMinBytes(), r.GetMinBytes()), opt(r.HasMaxBytes(), r.GetMaxBytes())}})
		g.P("}")
	}
	if r.HasPattern() {
		e.check("!"+e.regexpVar(r.GetPattern())+".MatchString(s)", s, ruleOf("string.pattern", fmt.Sprintf("does not match regex pattern `%s`", r.GetPattern())))
	}
	e.substrings(r, s)
	e.inLists(s, inSpec{typ: "string", x: "s", sliceType: "[]string", in: quoteAll(r.GetIn()), notIn: quoteAll(r.GetNotIn()),
		inText: "[" + strings.Join(r.GetIn(), ", ") + "]", notInText: "[" + strings.Join(r.GetNotIn(), ", ") + "]"})
	e.stringFormat(r, s)
	g.P("}")
}

// substrings writes the prefix, suffix, contains and not_contains checks
// of the string s.
func (e *emitter) substrings(r *validate.StringRules, s site) {
	for _, c := range []struct {
		has       bool
		val, fn   string
		negate    bool
		name, msg string
	}{
		{r.HasPrefix(), r.GetPrefix(), "HasPrefix", true, "prefix", "does not have prefix `%s`"},
		{r.HasSuffix(), r.GetSuffix(), "HasSuffix", true, "suffix", "does not have suffix `%s`"},
		{r.HasContains(), r.GetContains(), "Contains", true, "contains", "does not contain substring `%s`"},
		{r.HasNotContains(), r.GetNotContains(), "Contains", false, "not_contains", "contains substring `%s`"},
	} {
		if !c.has {
			continue
		}
		cond := e.g.QualifiedGoIdent(stringsPkg.Ident(c.fn)) + "(s, " + strconv.Quote(c.val) + ")"
		if c.negate {
			cond = "!" + cond
		}
		e.check(cond, s, ruleOf("string."+c.name, fmt.Sprintf(c.msg, c.val)))
	}
}

// inSpec is an in and not_in pair: Go literals for the checks, and the
// lists as protovalidate prints them.
type inSpec struct {
	typ, x, sliceType string
	in, notIn         []string
	inText, notInText string
}

// inLists writes the in and not_in checks of l.x.
func (e *emitter) inLists(s site, l inSpec) {
	contains := func() string { return e.g.QualifiedGoIdent(slicesPkg.Ident("Contains")) }
	if len(l.in) > 0 {
		list := e.listVar(l.sliceType, l.in)
		e.check("!"+contains()+"("+list+", "+l.x+")", s, ruleOf(l.typ+".in", "must be in list "+l.inText))
	}
	if len(l.notIn) > 0 {
		list := e.listVar(l.sliceType, l.notIn)
		e.check(contains()+"("+list+", "+l.x+")", s, ruleOf(l.typ+".not_in", "must not be in list "+l.notInText))
	}
}
