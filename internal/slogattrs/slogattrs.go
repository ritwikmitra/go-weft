// Package slogattrs keeps the groups and attributes a slog.Handler was given
// through WithGroup and WithAttrs, and nests a record's attributes under
// them. Handlers that write into another logger (weft/log/zap,
// weft/log/zerolog) use it to follow the slog.Handler rules: empty groups
// are dropped, attributes with empty keys are ignored, and a group with an
// empty key is inlined.
package slogattrs

import "log/slog"

// State is the handler state below its open groups. The zero value has no
// groups. A State is immutable: the With methods return a new one.
type State struct {
	groups []string
	// attrs[i] were added while i groups were open; attrs[0] is unused
	// when the handler keeps top-level attributes in its own logger.
	attrs [][]slog.Attr
}

// Grouped reports whether a group is open. Until then a handler may add
// attributes straight to its underlying logger.
func (s State) Grouped() bool { return len(s.groups) > 0 }

// WithGroup returns s with group name open. An empty name changes nothing.
func (s State) WithGroup(name string) State {
	if name == "" {
		return s
	}
	return State{groups: append(s.groups[:len(s.groups):len(s.groups)], name), attrs: s.level(len(s.groups) + 1)}
}

// WithAttrs returns s with as added inside the innermost open group.
func (s State) WithAttrs(as []slog.Attr) State {
	n := len(s.groups)
	attrs := s.level(n)
	attrs[n] = append(attrs[n][:len(attrs[n]):len(attrs[n])], as...)
	return State{groups: s.groups, attrs: attrs}
}

// level returns a copy of s.attrs with n+1 levels, so callers can append
// at level n without changing s.
func (s State) level(n int) [][]slog.Attr {
	out := make([][]slog.Attr, n+1)
	copy(out, s.attrs)
	return out
}

// Nest returns the attributes to write for r: r's own attributes inside the
// open groups, with the attributes added at each level alongside. Values
// are resolved, and empty groups and keys are removed.
func (s State) Nest(r slog.Record) []slog.Attr {
	n := len(s.groups)
	inner := s.cleaned(n)
	r.Attrs(func(a slog.Attr) bool {
		inner = Clean(inner, a)
		return true
	})
	for i := n - 1; i >= 0; i-- {
		outer := s.cleaned(i)
		if len(inner) > 0 {
			outer = append(outer, slog.Attr{Key: s.groups[i], Value: slog.GroupValue(inner...)})
		}
		inner = outer
	}
	return inner
}

// cleaned returns the attributes added at level i, passed through Clean.
func (s State) cleaned(i int) []slog.Attr {
	var out []slog.Attr
	if i < len(s.attrs) {
		for _, a := range s.attrs[i] {
			out = Clean(out, a)
		}
	}
	return out
}

// Clean appends a to dst, resolved and following the slog.Handler rules:
// an empty attribute is dropped, an empty group is dropped, and a group
// with an empty key is inlined.
func Clean(dst []slog.Attr, a slog.Attr) []slog.Attr {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() != slog.KindGroup {
		if a.Key == "" {
			return dst
		}
		return append(dst, a)
	}
	var members []slog.Attr
	for _, m := range a.Value.Group() {
		members = Clean(members, m)
	}
	switch {
	case len(members) == 0:
		return dst
	case a.Key == "":
		return append(dst, members...)
	}
	return append(dst, slog.Attr{Key: a.Key, Value: slog.GroupValue(members...)})
}
