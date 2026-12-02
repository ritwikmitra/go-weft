package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	dir := t.TempDir()
	d := serviceData{Name: "order-api", Module: "example.com/order-api", ProtoPkg: "order_api", GoPkg: "orderapi",
		Service: camel("order-api"), WeftReplace: "../weft", ToolsWeftReplace: "../weft", WeftVersion: "v0.0.0"}
	files, err := render(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"api/order_api/v1/order_api.proto", "cmd/order-api/main.go", ".gitignore", "AGENTS.md",
		"go.mod", "tools/go.mod", "tools/buf.mod", "buf.yaml", "buf.gen.yaml", "service.yaml", "internal/handler/handler.go"}
	for _, w := range want {
		if !slices.Contains(files, w) {
			t.Errorf("missing %s in %v", w, files)
		}
	}
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") {
			continue
		}
		if _, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, f), nil, 0); err != nil {
			t.Errorf("%s does not parse: %v", f, err)
		}
	}
	proto, _ := os.ReadFile(filepath.Join(dir, "api/order_api/v1/order_api.proto"))
	if !strings.Contains(string(proto), "service OrderApiService") || !strings.Contains(string(proto), "package order_api.v1;") {
		t.Errorf("proto not rendered as expected:\n%s", proto)
	}
	mod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if !strings.Contains(string(mod), "github.com/ritwikmitra/go-weft => ../weft") {
		t.Errorf("replace missing:\n%s", mod)
	}
}

func TestHelpers(t *testing.T) {
	if camel("order-api") != "OrderApi" || camel("hello") != "Hello" {
		t.Error("camel")
	}
	if got := relPath("/a/b/svc", "/a/weft"); got != "../../weft" {
		t.Errorf("relPath = %s", got)
	}
	if got := relPath("/a", "/a/weft"); got != "./weft" {
		t.Errorf("relPath = %s", got)
	}
	if !nameRE.MatchString("order-api") || nameRE.MatchString("Order") || nameRE.MatchString("1x") {
		t.Error("nameRE")
	}
}
