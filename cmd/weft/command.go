package main

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// command is one kubectl or helm invocation, with optional stdin.
type command struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin,omitempty"`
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
	cmd := exec.Command(c.Args[0], c.Args[1:]...)
	cmd.Stdin = strings.NewReader(c.Stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s: %w\n%s", c, err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}
