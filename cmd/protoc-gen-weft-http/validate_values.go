package main

import (
	"strconv"
	"strings"
)

// Package-level values the generated checks use, written after the
// message's methods (see emitter.deferred), and literal helpers.

// regexpVar returns a package-level variable holding pattern compiled.
func (e *emitter) regexpVar(pattern string) string {
	name := e.newVar()
	e.deferred = append(e.deferred, "var "+name+" = "+e.g.QualifiedGoIdent(regexpPkg.Ident("MustCompile"))+"("+strconv.Quote(pattern)+")")
	return name
}

// listVar returns a package-level variable holding a slice of literals.
func (e *emitter) listVar(sliceType string, lits []string) string {
	name := e.newVar()
	e.deferred = append(e.deferred, "var "+name+" = "+sliceType+"{"+strings.Join(lits, ", ")+"}")
	return name
}

// bytesVar returns a package-level variable holding b.
func (e *emitter) bytesVar(b []byte) string {
	name := e.newVar()
	e.deferred = append(e.deferred, "var "+name+" = []byte("+strconv.Quote(string(b))+")")
	return name
}

// opt is v when has is set, else nil.
func opt(has bool, v uint64) *uint64 {
	if !has {
		return nil
	}
	return &v
}

func quoteAll(vals []string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strconv.Quote(v)
	}
	return out
}

func quoteBytes(vals [][]byte) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strconv.Quote(string(v))
	}
	return out
}

// bytesText is a bytes list as protovalidate prints it.
func bytesText(vals [][]byte) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = string(v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func int32Texts(vals []int32) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strconv.Itoa(int(v))
	}
	return out
}
