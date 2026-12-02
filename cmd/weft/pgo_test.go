package main

import (
	"net/http"
	"net/http/httptest"
	"net/http/pprof"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPGOPull(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	a, b := httptest.NewServer(mux), httptest.NewServer(mux)
	defer a.Close()
	defer b.Close()
	dir := filepath.Join(t.TempDir(), "cmd", "orders")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	o := &pgoOpts{from: []string{a.URL, b.URL}, seconds: 1, cmdDir: dir}
	path, size, err := o.pull(&globals{json: true})
	if err != nil || size == 0 || path != filepath.Join(dir, "default.pgo") {
		t.Fatalf("%s %d %v", path, size, err)
	}
	if _, err := fetchProfile(a.URL+"/nothing", 1); err == nil || !strings.Contains(err.Error(), "WEFT1709") {
		t.Fatalf("bad URL: %v", err)
	}
}
