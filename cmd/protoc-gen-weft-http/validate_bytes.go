package main

import (
	"fmt"
	"strconv"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Checks of bytes and enum values.

// bytesRules writes BytesRules checks, in protovalidate's order.
func (e *emitter) bytesRules(r *validate.BytesRules, t target) {
	g, s := e.g, t.at
	g.P("{")
	g.P("b := ", t.expr)
	g.P("_ = b")
	if r.HasConst() {
		e.check("!"+g.QualifiedGoIdent(bytesPkg.Ident("Equal"))+"(b, "+e.bytesVar(r.GetConst())+")", s, ruleOf("bytes.const", fmt.Sprintf("must be %x", r.GetConst())))
	}
	if r.HasLen() || r.HasMinLen() || r.HasMaxLen() {
		g.P("{")
		g.P("n := uint64(len(b))")
		e.lengths(s, lengthSpec{"bytes", "bytes", [3]string{"len", "min_len", "max_len"},
			[3]*uint64{opt(r.HasLen(), r.GetLen()), opt(r.HasMinLen(), r.GetMinLen()), opt(r.HasMaxLen(), r.GetMaxLen())}})
		g.P("}")
	}
	for _, c := range []struct {
		has       bool
		val       []byte
		fn        string
		name, msg string
	}{
		{r.HasPrefix(), r.GetPrefix(), "HasPrefix", "prefix", "does not have prefix %x"},
		{r.HasSuffix(), r.GetSuffix(), "HasSuffix", "suffix", "does not have suffix %x"},
		{r.HasContains(), r.GetContains(), "Contains", "contains", "does not contain %x"},
	} {
		if c.has {
			e.check("!"+g.QualifiedGoIdent(bytesPkg.Ident(c.fn))+"(b, "+e.bytesVar(c.val)+")", s, ruleOf("bytes."+c.name, fmt.Sprintf(c.msg, c.val)))
		}
	}
	// protovalidate prints each value of a bytes list as text, as CEL does.
	e.inLists(s, inSpec{typ: "bytes", x: "string(b)", sliceType: "[]string", in: quoteBytes(r.GetIn()), notIn: quoteBytes(r.GetNotIn()),
		inText: bytesText(r.GetIn()), notInText: bytesText(r.GetNotIn())})
	e.bytesFormat(r, s)
	g.P("}")
}

// enumRules writes EnumRules checks.
func (e *emitter) enumRules(r *validate.EnumRules, t target) {
	g, s := e.g, t.at
	g.P("{")
	g.P("n := int32(", t.expr, ")")
	g.P("_ = n")
	if r.HasConst() {
		e.check(fmt.Sprintf("n != %d", r.GetConst()), s, ruleOf("enum.const", fmt.Sprintf("must equal %d", r.GetConst())))
	}
	if r.GetDefinedOnly() {
		defined := e.listVar("[]int32", definedNumbers(t.fd.Enum()))
		e.check("!"+g.QualifiedGoIdent(slicesPkg.Ident("Contains"))+"("+defined+", n)", s, ruleOf("enum.defined_only", "value must be one of the defined enum values"))
	}
	in, notIn := int32Texts(r.GetIn()), int32Texts(r.GetNotIn())
	e.inLists(s, inSpec{typ: "enum", x: "n", sliceType: "[]int32", in: in, notIn: notIn,
		inText: "[" + strings.Join(in, ", ") + "]", notInText: "[" + strings.Join(notIn, ", ") + "]"})
	g.P("}")
}

// definedNumbers lists ed's value numbers once each (aliases share one).
func definedNumbers(ed protoreflect.EnumDescriptor) []string {
	var nums []string
	seen := map[protoreflect.EnumNumber]bool{}
	values := ed.Values()
	for i := range values.Len() {
		if n := values.Get(i).Number(); !seen[n] {
			seen[n] = true
			nums = append(nums, strconv.Itoa(int(n)))
		}
	}
	return nums
}
