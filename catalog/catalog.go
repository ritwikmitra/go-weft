// Package catalog lists every weft framework error code with its cause and
// fix. `weft explain WEFT1002` prints an entry; framework errors include the
// code in their message so people and agents can look it up.
package catalog

import (
	"sort"
	"strings"
)

// Entry describes one framework error code.
type Entry struct {
	Code  string `json:"code"`
	Title string `json:"title"`
	Cause string `json:"cause"`
	Fix   string `json:"fix"`
}

// entries is every code: the framework's, the data packages' and the
// adapters'.
var entries = join(frameworkEntries, dataEntries, adapterEntries)

// join merges tables whose codes do not overlap (catalog_test checks).
func join(tables ...map[string]Entry) map[string]Entry {
	out := map[string]Entry{}
	for _, t := range tables {
		for c, e := range t {
			out[c] = e
		}
	}
	return out
}

// Lookup returns the entry for code (case-insensitive).
func Lookup(code string) (Entry, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	e, ok := entries[code]
	e.Code = code
	return e, ok
}

// All returns every entry, sorted by code.
func All() []Entry {
	out := make([]Entry, 0, len(entries))
	for c, e := range entries {
		e.Code = c
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}
