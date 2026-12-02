package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenDrift(t *testing.T) {
	want := map[string]string{"a.go": "a", "b.go": "b", "same.go": "s", "empty.go": ""}
	have := map[string]string{"b.go": "edited", "c.go": "", "same.go": "s", "empty.go": ""}
	got := map[string]string{}
	for _, f := range genDrift("gen", want, have) {
		got[f.File] = f.Message
	}
	if len(got) != 3 || got["gen/a.go"] != "generated file is missing" ||
		got["gen/c.go"] != "file in gen/ is not produced by weft gen (stale)" ||
		got["gen/b.go"] != "generated file is out of date or was edited by hand" {
		t.Fatalf("findings %v", got)
	}
}

func TestHashTree(t *testing.T) {
	if h, err := hashTree(filepath.Join(t.TempDir(), "missing")); err != nil || len(h) != 0 {
		t.Fatalf("missing tree: %v, %v", h, err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x", "f.go"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := hashTree(dir)
	if err != nil || h["x/f.go"] != "hi" {
		t.Fatalf("%v, %v", h, err)
	}
}

func TestTestParser(t *testing.T) {
	p := testParser{dirs: map[string]string{"ex/pkg": "/abs/pkg"}, outputs: map[string]*strings.Builder{}}
	for _, e := range []testEvent{
		{Action: "output", Package: "ex/pkg", Test: "TestX", Output: "    x_test.go:12: boom\n"},
		{Action: "fail", Package: "ex/pkg", Test: "TestX"},
		{Action: "fail", Package: "ex/pkg"}, // package summary: no extra finding
		{Action: "build-output", ImportPath: "ex/broken", Output: "broken/b.go:3:4: undefined: y\n"},
		{Action: "build-fail", ImportPath: "ex/broken"},
	} {
		p.add(e)
	}
	if len(p.findings) != 2 {
		t.Fatalf("findings %+v", p.findings)
	}
	if f := p.findings[0]; f.Line != 12 || f.Message != "TestX: boom" || filepath.Base(f.File) != "x_test.go" {
		t.Errorf("test failure %+v", f)
	}
	if f := p.findings[1]; f.File != "broken/b.go" || f.Line != 3 || f.Column != 4 {
		t.Errorf("build failure %+v", f)
	}
}
