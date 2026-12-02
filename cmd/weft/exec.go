package main

import (
	"bytes"
	"fmt"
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
		cmd.Stdout = ioMulti(&buf)
		cmd.Stderr = ioMulti(&buf)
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

type teeWriter struct{ buf *bytes.Buffer }

func (t teeWriter) Write(p []byte) (int, error) {
	t.buf.Write(p)
	return os.Stderr.Write(p)
}

func ioMulti(buf *bytes.Buffer) teeWriter { return teeWriter{buf} }

// goTool runs a code-generation tool pinned in tools/go.mod, or buf from
// tools/buf.mod.
func goTool(dir string, stream bool, tool string, args ...string) (string, error) {
	modfile := "tools/go.mod"
	if tool == "buf" {
		modfile = "tools/buf.mod"
	}
	return run(dir, stream, "go", append([]string{"tool", "-modfile=" + modfile, tool}, args...)...)
}
