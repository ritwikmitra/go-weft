package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// checkTests runs `go test -json ./...` and reports each failed test and
// each package that failed to build (WEFT1304), located at the first
// file:line in its output. The step fails when go test cannot run or exits
// with an error but reports no failure. When package directories cannot be
// listed, test findings carry no file and the note says why.
func checkTests() ([]finding, string, error) {
	var note string
	dirs, err := packageDirs()
	if err != nil {
		note = "test failures have no file locations: " + err.Error()
	}
	var stderr bytes.Buffer
	cmd := exec.Command("go", "test", "-json", "./...")
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	p := testParser{dirs: dirs, outputs: map[string]*strings.Builder{}}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e testEvent
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			p.add(e)
		}
	}
	var exit *exec.ExitError
	if runErr != nil && (!errors.As(runErr, &exit) || len(p.findings) == 0) {
		return nil, "", fmt.Errorf("go test: %w\n%s", runErr, strings.TrimSpace(stderr.String()))
	}
	return p.findings, note, nil
}

// testEvent is one line of `go test -json` output.
type testEvent struct {
	Action, Package, Test, Output, ImportPath string
}

// testParser collects each test's output and turns failures into findings.
type testParser struct {
	dirs     map[string]string // import path -> directory
	outputs  map[string]*strings.Builder
	findings []finding
}

// add records e's output, and a finding when e is a test or build failure.
func (p *testParser) add(e testEvent) {
	pkg, key := cmp.Or(e.Package, e.ImportPath), e.Package+"|"+e.Test
	if e.Action == "build-output" {
		key = e.ImportPath + "|"
	}
	switch e.Action {
	case "output", "build-output":
		if p.outputs[key] == nil {
			p.outputs[key] = &strings.Builder{}
		}
		p.outputs[key].WriteString(e.Output)
	case "fail":
		if e.Test != "" {
			p.findings = append(p.findings, p.testFailure(pkg, e.Test, p.output(key)))
		}
	case "build-fail":
		fs := parsePositions(p.output(pkg+"|"), "WEFT1304", "test")
		if len(fs) == 0 {
			fs = []finding{{Rule: "WEFT1304", Tool: "test", Message: "build failed: " + pkg}}
		}
		p.findings = append(p.findings, fs...)
	}
}

// output returns everything recorded for key so far.
func (p *testParser) output(key string) string {
	if b := p.outputs[key]; b != nil {
		return b.String()
	}
	return ""
}

// testFailure is the finding for test in pkg, located at the first
// file:line in its output when there is one.
func (p *testParser) testFailure(pkg, test, output string) finding {
	f := finding{Rule: "WEFT1304", Tool: "test", Message: fmt.Sprintf("%s failed in %s", test, pkg)}
	m := firstPosition(output)
	if m == nil {
		return f
	}
	if dir := p.dirs[pkg]; dir != "" {
		f.File = filepath.Join(relTo(cwd(), dir), m[1])
	}
	f.Line, _ = strconv.Atoi(m[2])
	f.Message = fmt.Sprintf("%s: %s", test, strings.TrimSpace(m[4]))
	return f
}

// packageDirs maps the import path of each package under the current
// directory to its directory. Packages that fail to load are still listed.
func packageDirs() (map[string]string, error) {
	out, err := exec.Command("go", "list", "-e", "-f", "{{.ImportPath}} {{.Dir}}", "./...").Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	dirs := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if ip, dir, ok := strings.Cut(l, " "); ok {
			dirs[ip] = dir
		}
	}
	return dirs, nil
}

// cwd returns the working directory, or "" if it cannot be read (paths are
// then left absolute).
func cwd() string {
	d, _ := os.Getwd()
	return d
}
