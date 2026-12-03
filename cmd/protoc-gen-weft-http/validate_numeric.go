package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var mathPkg = protogen.GoImportPath("math")

// number is a numeric rule value: its Go literal, its text in messages
// (as protovalidate prints it) and its value for comparing bounds.
type number struct {
	lit, text string
	i         int64
	u         uint64
	f         float64
	kind      byte // 'i', 'u' or 'f': which of i, u, f holds the value
}

// atLeast reports whether n >= o, comparing exactly in their own type.
func (n number) atLeast(o number) bool {
	switch n.kind {
	case 'i':
		return n.i >= o.i
	case 'u':
		return n.u >= o.u
	}
	return n.f >= o.f
}

// numericRules writes the checks of the number t under its numeric type
// rules (Int32Rules ... DoubleRules), as protovalidate's native evaluator
// does: const, the range, in, not_in, finite.
func (e *emitter) numericRules(t target) {
	rm := t.rules.ProtoReflect()
	typeField := rm.WhichOneof(rm.Descriptor().Oneofs().ByName("type"))
	r := rm.Get(typeField).Message()
	n := numericSpec{typ: string(typeField.Name()), rules: r, get: numberGetter(ruleKinds[typeField.Name()])}
	g, s := e.g, t.at
	g.P("{")
	g.P("x := ", goType(n.get), "(", t.expr, ")")
	g.P("_ = x")
	if c, ok := e.ruleNumber(n, "const"); ok {
		e.check("x != "+c.lit, s, ruleOf(n.typ+".const", "must equal "+c.text))
	}
	e.numericRange(s, n)
	e.numericLists(s, n)
	if fd := r.Descriptor().Fields().ByName("finite"); fd != nil && r.Get(fd).Bool() {
		cond := g.QualifiedGoIdent(mathPkg.Ident("IsNaN")) + "(x) || " + g.QualifiedGoIdent(mathPkg.Ident("IsInf")) + "(x, 0)"
		e.check(cond, s, ruleOf(n.typ+".finite", "must be finite"))
	}
	g.P("}")
}

// numericSpec is the numeric type rules being written: the type's name
// in rule IDs ("int32"), the rules message, and the protoreflect getter
// whose Go type the value is compared as.
type numericSpec struct {
	typ   string
	rules protoreflect.Message
	get   string
}

// ruleNumber returns the number the rule name holds, if it is set.
func (e *emitter) ruleNumber(n numericSpec, name protoreflect.Name) (number, bool) {
	fd := n.rules.Descriptor().Fields().ByName(name)
	if fd == nil || !n.rules.Has(fd) {
		return number{}, false
	}
	return e.numberOf(n.rules.Get(fd)), true
}

// numericLists writes the in and not_in checks of x.
func (e *emitter) numericLists(s site, n numericSpec) {
	for _, name := range []protoreflect.Name{"in", "not_in"} {
		fd := n.rules.Descriptor().Fields().ByName(name)
		if !n.rules.Has(fd) {
			continue
		}
		l := n.rules.Get(fd).List()
		lits, texts := make([]string, l.Len()), make([]string, l.Len())
		for i := range l.Len() {
			num := e.numberOf(l.Get(i))
			lits[i], texts[i] = num.lit, num.text
		}
		cond := e.g.QualifiedGoIdent(slicesPkg.Ident("Contains")) + "(" + e.listVar("[]"+goType(n.get), lits) + ", x)"
		msg := "must not be in list "
		if name == "in" {
			cond, msg = "!"+cond, "must be in list "
		}
		e.check(cond, s, ruleOf(n.typ+"."+string(name), msg+"["+strings.Join(texts, ", ")+"]"))
	}
}

// numericRange writes the gt/gte and lt/lte checks. With both bounds and
// hi below lo the range is exclusive: x must lie outside it. NaN fails
// every range check of a float.
func (e *emitter) numericRange(s site, n numericSpec) {
	value := func(name protoreflect.Name) (number, bool) { return e.ruleNumber(n, name) }
	loName, lo, hasLo := bound(value, "gt", "gte")
	hiName, hi, hasHi := bound(value, "lt", "lte")
	if !hasLo && !hasHi {
		return
	}
	below := map[string]string{"gt": "x <= ", "gte": "x < "}[loName] + lo.lit
	above := map[string]string{"lt": "x >= ", "lte": "x > "}[hiName] + hi.lit
	loText := map[string]string{"gt": "greater than ", "gte": "greater than or equal to "}[loName] + lo.text
	hiText := map[string]string{"lt": "less than ", "lte": "less than or equal to "}[hiName] + hi.text
	nan := ""
	if n.get == "Float()" {
		nan = e.g.QualifiedGoIdent(mathPkg.Ident("IsNaN")) + "(x) || "
	}
	typ := n.typ
	switch {
	case !hasLo:
		e.check(nan+above, s, ruleOf(typ+"."+hiName, "must be "+hiText))
	case !hasHi:
		e.check(nan+below, s, ruleOf(typ+"."+loName, "must be "+loText))
	case hi.atLeast(lo):
		e.check(nan+above+" || "+below, s, rule{typ + "." + loName, typ + "." + loName + "_" + hiName, "must be " + loText + " and " + hiText})
	default:
		e.check(nan+"("+above+" && "+below+")", s, rule{typ + "." + loName, typ + "." + loName + "_" + hiName + "_exclusive", "must be " + loText + " or " + hiText})
	}
}

// bound returns which of the two exclusive rules (strict, inclusive) is
// set and its value.
func bound(value func(protoreflect.Name) (number, bool), strict, inclusive protoreflect.Name) (string, number, bool) {
	if n, ok := value(strict); ok {
		return string(strict), n, true
	}
	if n, ok := value(inclusive); ok {
		return string(inclusive), n, true
	}
	return "", number{}, false
}

// numberOf converts a rule value to a number. Integers compare as int64
// or uint64 and floats as float64, which holds every float32 exactly.
func (e *emitter) numberOf(v protoreflect.Value) number {
	switch x := v.Interface().(type) {
	case int32:
		return intNumber(int64(x))
	case int64:
		return intNumber(x)
	case uint32:
		return uintNumber(uint64(x))
	case uint64:
		return uintNumber(x)
	case float32:
		return e.floatNumber(float64(x))
	case float64:
		return e.floatNumber(x)
	}
	panic(fmt.Sprintf("numeric rule value of type %T", v.Interface()))
}

func intNumber(x int64) number {
	t := strconv.FormatInt(x, 10)
	return number{lit: t, text: t, i: x, kind: 'i'}
}

func uintNumber(x uint64) number {
	t := strconv.FormatUint(x, 10)
	return number{lit: t, text: t, u: x, kind: 'u'}
}

// floatNumber is f as a Go literal and as protovalidate prints it.
func (e *emitter) floatNumber(f float64) number {
	n := number{f: f, kind: 'f', lit: strconv.FormatFloat(f, 'g', -1, 64), text: strconv.FormatFloat(f, 'f', -1, 64)}
	inf := func() string { return e.g.QualifiedGoIdent(mathPkg.Ident("Inf")) }
	switch {
	case math.IsNaN(f):
		n.lit, n.text = e.g.QualifiedGoIdent(mathPkg.Ident("NaN"))+"()", "NaN"
	case math.IsInf(f, 1):
		n.lit, n.text = inf()+"(1)", "Infinity"
	case math.IsInf(f, -1):
		n.lit, n.text = inf()+"(-1)", "-Infinity"
	case !strings.ContainsAny(n.lit, ".eE"):
		n.lit += ".0"
	}
	return n
}

// numberGetter is the protoreflect.Value method reading a number of kind k.
func numberGetter(k protoreflect.Kind) string {
	switch k {
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return "Float()"
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		return "Uint()"
	}
	return "Int()"
}

// goType is the Go type numberGetter returns.
func goType(get string) string {
	return map[string]string{"Float()": "float64", "Uint()": "uint64", "Int()": "int64"}[get]
}
