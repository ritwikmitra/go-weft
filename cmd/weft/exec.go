package main

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// run executes a command and returns its combined output. In human mode
// with stream set, output is also copied to stderr as it happens.
func run(dir string, stream bool, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	if stream {
		cmd.Stdout = io.MultiWriter(&buf, os.Stderr)
		cmd.Stderr = cmd.Stdout
	} else {
		cmd.Stdout = &buf
		cmd.Stderr = &buf
	}
	err := cmd.Run()
	if err != nil {
		return buf.String(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(buf.String()))
	}
	return buf.String(), nil
}

// toolModfiles are the tools kept in their own modfile, so their
// dependencies never move the versions of the others.
var toolModfiles = map[string]string{"buf": "tools/buf.mod", "sqlc": "tools/sqlc.mod"}

// goTool runs a code-generation tool pinned in tools/go.mod, or in its own
// modfile (toolModfiles).
func goTool(dir string, stream bool, tool string, args ...string) (string, error) {
	modfile := cmp.Or(toolModfiles[tool], "tools/go.mod")
	return run(dir, stream, "go", append([]string{"tool", "-modfile=" + modfile, tool}, args...)...)
}
