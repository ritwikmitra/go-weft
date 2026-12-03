package slogattrs_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/internal/slogattrs"
)

// render prints attrs as key=value pairs, groups in braces.
func render(attrs []slog.Attr) string {
	out := ""
	for i, a := range attrs {
		if i > 0 {
			out += " "
		}
		if a.Value.Kind() == slog.KindGroup {
			out += a.Key + "{" + render(a.Value.Group()) + "}"
			continue
		}
		out += a.Key + "=" + a.Value.String()
	}
	return out
}

func record(attrs ...slog.Attr) slog.Record {
	r := slog.NewRecord(time.Time{}, slog.LevelInfo, "m", 0)
	r.AddAttrs(attrs...)
	return r
}

func TestNest(t *testing.T) {
	s := slogattrs.State{}.
		WithAttrs([]slog.Attr{slog.Int("top", 1)}).
		WithGroup("req").
		WithAttrs([]slog.Attr{slog.String("id", "7"), slog.String("", "dropped")}).
		WithGroup("db")
	cases := []struct {
		name string
		r    slog.Record
		want string
	}{
		{"nested", record(slog.Int("rows", 3)), "top=1 req{id=7 db{rows=3}}"},
		{"empty innermost group dropped", record(), "top=1 req{id=7}"},
		{"empty-key group inlined", record(slog.Group("", slog.Int("a", 1))), "top=1 req{id=7 db{a=1}}"},
		{"empty group attr dropped", record(slog.Group("g")), "top=1 req{id=7}"},
	}
	for _, c := range cases {
		if got := render(s.Nest(c.r)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStateIsImmutable(t *testing.T) {
	base := slogattrs.State{}.WithGroup("g")
	a := base.WithAttrs([]slog.Attr{slog.Int("a", 1)})
	b := base.WithAttrs([]slog.Attr{slog.Int("b", 2)})
	if got := render(a.Nest(record())); got != "g{a=1}" {
		t.Fatalf("a = %q", got)
	}
	if got := render(b.Nest(record())); got != "g{b=2}" {
		t.Fatalf("b = %q (a leaked into b)", got)
	}
	if base.Grouped() != true || (slogattrs.State{}).Grouped() {
		t.Fatal("Grouped")
	}
}
