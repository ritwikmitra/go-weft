package main

import (
	"fmt"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// list writes the checks of a repeated field t: item counts and
// uniqueness on the list, then each item's rules and nested message.
func (e *emitter) list(t target) {
	g, r := e.g, t.rules.GetRepeated()
	g.P("l := ", t.expr)
	g.P("_ = l")
	if r.HasMinItems() {
		e.check(fmt.Sprintf("uint64(len(l)) < %d", r.GetMinItems()), t.at, ruleOf("repeated.min_items", fmt.Sprintf("must contain at least %d item(s)", r.GetMinItems())))
	}
	if r.HasMaxItems() {
		e.check(fmt.Sprintf("uint64(len(l)) > %d", r.GetMaxItems()), t.at, ruleOf("repeated.max_items", fmt.Sprintf("must contain no more than %d item(s)", r.GetMaxItems())))
	}
	if r.GetUnique() {
		fn := "Unique"
		if t.fd.Kind() == protoreflect.BytesKind {
			fn = "UniqueBytes"
		}
		e.check("!"+e.g.QualifiedGoIdent(validatePkg.Ident(fn))+"(l)", t.at, ruleOf("repeated.unique", "repeated value must contain unique items"))
	}
	item := target{fd: t.fd, rules: r.GetItems(), expr: "item"}
	if !e.hasValueChecks(item) {
		return
	}
	item.at = site{path: t.at.path + ` + "[" + ` + e.strconv() + `.Itoa(i) + "]"`, rulePrefix: "repeated.items."}
	g.P("for i := range l {")
	g.P("item := l[i]")
	e.guardedValue(item)
	g.P("}")
}

// mapField writes the checks of a map field t: pair counts, then each
// key's and value's rules and nested message.
func (e *emitter) mapField(t target) {
	g, r := e.g, t.rules.GetMap()
	g.P("mp := ", t.expr)
	g.P("_ = mp")
	if r.HasMinPairs() {
		e.check(fmt.Sprintf("uint64(len(mp)) < %d", r.GetMinPairs()), t.at, ruleOf("map.min_pairs", fmt.Sprintf("map must be at least %d entries", r.GetMinPairs())))
	}
	if r.HasMaxPairs() {
		e.check(fmt.Sprintf("uint64(len(mp)) > %d", r.GetMaxPairs()), t.at, ruleOf("map.max_pairs", fmt.Sprintf("map must be at most %d entries", r.GetMaxPairs())))
	}
	key := target{fd: t.fd.MapKey(), rules: r.GetKeys(), expr: "mk"}
	val := target{fd: t.fd.MapValue(), rules: r.GetValues(), expr: "mv"}
	if !e.hasValueChecks(key) && !e.hasValueChecks(val) {
		return
	}
	path := t.at.path + ` + "[" + ` + e.mapKeyString(t.fd.MapKey()) + ` + "]"`
	key.at = site{path: path, rulePrefix: "map.keys.", forKey: true}
	val.at = site{path: path, rulePrefix: "map.values."}
	g.P("for mk, mv := range mp {")
	g.P("_, _ = mk, mv")
	for _, kv := range []target{key, val} {
		if e.hasValueChecks(kv) {
			e.guardedValue(kv)
		}
	}
	g.P("}")
}

// hasValueChecks reports whether a single value t (an item, key or value)
// has rules or holds a message with rules, and is not ignored always.
func (e *emitter) hasValueChecks(t target) bool {
	if t.rules.GetIgnore() == validate.Ignore_IGNORE_ALWAYS {
		return false
	}
	if md := t.fd.Message(); md != nil && e.vp.rules[md.FullName()] {
		return true
	}
	return t.rules != nil && t.rules.GetType() != nil
}

// guardedValue writes the checks of an item, key or value t, skipped when
// it is zero and its rules say IGNORE_IF_ZERO_VALUE.
func (e *emitter) guardedValue(t target) {
	if t.rules.GetIgnore() != validate.Ignore_IGNORE_IF_ZERO_VALUE {
		e.value(t)
		return
	}
	e.g.P("if !(", zeroTest(t), ") {")
	e.value(t)
	e.g.P("}")
}

// value writes the checks of one value t: its type's rules, or the
// checks of the message it holds. The plan only lets a message have
// generated checks when every message it holds with rules has them too.
func (e *emitter) value(t target) {
	switch md := t.fd.Message(); {
	case md != nil:
		if e.vp.rules[md.FullName()] {
			e.g.P("vs = ", t.expr, ".ValidateWeftAt(", t.at.path, "+\".\", vs)")
		}
	case t.rules.GetType() != nil:
		e.scalar(t)
	}
}

// mapKeyString is the Go expression formatting the typed map key mk as
// protovalidate writes it in field paths.
func (e *emitter) mapKeyString(fd protoreflect.FieldDescriptor) string {
	sc := e.strconv()
	switch fd.Kind() {
	case protoreflect.StringKind:
		return sc + ".Quote(mk)"
	case protoreflect.BoolKind:
		return sc + ".FormatBool(mk)"
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		return sc + ".FormatUint(uint64(mk), 10)"
	}
	return sc + ".FormatInt(int64(mk), 10)"
}

// strconv returns the name strconv is imported as in the generated file.
func (e *emitter) strconv() string {
	id := e.g.QualifiedGoIdent(strconvPkg.Ident("Itoa"))
	return id[:len(id)-len(".Itoa")]
}

// zeroTest is the Go condition that t's typed value is zero.
func zeroTest(t target) string {
	switch t.fd.Kind() {
	case protoreflect.StringKind:
		return t.expr + ` == ""`
	case protoreflect.BytesKind:
		return "len(" + t.expr + ") == 0"
	case protoreflect.BoolKind:
		return "!" + t.expr
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return t.expr + " == nil"
	}
	return t.expr + " == 0"
}
