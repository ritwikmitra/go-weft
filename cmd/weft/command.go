package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// command is one kubectl, helm or ko invocation, with optional stdin and
// extra environment variables.
type command struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin,omitempty"`
	Env   []string `json:"env,omitempty"` // KEY=VALUE, added to this process's environment
}

// String is the command as a shell line, quoting arguments that need it,
// so --dry-run output can be pasted into a shell.
func (c command) String() string {
	quoted := make([]string, len(c.Args))
	for i, a := range c.Args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}

// shellQuote single-quotes a unless it has only characters a POSIX shell
// takes literally.
func shellQuote(a string) string {
	if a != "" && strings.Trim(a, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=,@%+") == "" {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}

// execute runs c and returns its combined output; a failure includes it.
func execute(c command) (string, error) {
	var out bytes.Buffer
	if err := c.run(&out, &out); err != nil {
		return out.String(), fmt.Errorf("%s: %w\n%s", c, err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// output runs c and returns its standard output alone, for commands whose
// output is data (manifests); stderr is only reported on failure.
func output(c command) (string, error) {
	var out, stderr bytes.Buffer
	if err := c.run(&out, &stderr); err != nil {
		return out.String(), fmt.Errorf("%s: %w\n%s", c, err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// run runs c with its stdin and environment, writing to stdout and stderr.
func (c command) run(stdout, stderr io.Writer) error {
	cmd := exec.Command(c.Args[0], c.Args[1:]...) //nolint:gosec // kubectl, helm and ko with arguments weft builds
	cmd.Stdin = strings.NewReader(c.Stdin)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}
