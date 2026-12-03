package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckPackages(t *testing.T) {
	for _, ok := range []string{"", "./...", "./internal/... ./cmd/x"} {
		if err := checkPackages(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"-exec=/bin/sh", "./... -toolexec=x", "--json"} {
		if checkPackages(bad) == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

func TestCheckToolDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("svc", 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, "escape"); err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{".", "svc", filepath.Join(root, "svc"), "new-service/sub"} {
		if err := checkToolDir(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"..", "/", outside, "escape", "escape/svc", "svc/../.."} {
		if checkToolDir(bad) == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
