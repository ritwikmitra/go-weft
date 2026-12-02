package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServiceDatabase(t *testing.T) {
	for yaml, want := range map[string]string{
		"": "",
		"postgres: {url: 'postgres://u:p@h:5432/orders?sslmode=disable'}": "orders",
		"postgres: {url: 'postgres://u:p@h:5432/postgres'}":               "",
		"postgres: {url: '::not a url'}":                                  "",
		"app: {name: x}":                                                  "",
	} {
		dir := t.TempDir()
		if yaml != "" {
			if err := os.WriteFile(filepath.Join(dir, "service.yaml"), []byte(yaml), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := serviceDatabase(dir); got != want {
			t.Errorf("%q: got %q, want %q", yaml, got, want)
		}
	}
}

func TestServiceDeps(t *testing.T) {
	dir := t.TempDir()
	mod := "module x\n\nrequire (\n\t" + weftModule + " v0.1.0\n\t" + weftModule + "/data/postgres v0.1.0\n\t" + weftModule + "/cache/redis v0.1.0\n)\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range serviceDeps(dir) {
		names = append(names, d.Name)
	}
	if !slices.Equal(names, []string{"postgres", "redis"}) {
		t.Fatalf("deps %v", names)
	}
	if serviceDeps(t.TempDir()) != nil {
		t.Fatal("deps outside a service")
	}
}
