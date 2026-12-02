package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ritwikmitra/go-weft/catalog"
)

// finding is one problem reported by `weft check`.
type finding struct {
	Rule    string `json:"rule"`
	Tool    string `json:"tool"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

type checkReport struct {
	OK       bool      `json:"ok"`
	Steps    []step    `json:"steps"`
	Findings []finding `json:"findings"`
}

var posRE = regexp.MustCompile(`^\s*(\S+\.go):(\d+)(?::(\d+))?:\s*(.*)$`)

func checkCmd(g *globals) *cobra.Command {
	var skip []string
	c := &cobra.Command{
		Use:   "check",
		Short: "Run gofmt, go vet, gen drift, tests and golangci-lint; report findings",
		Long: `Runs every check and reports structured findings (rule, file, line, message,
fix). Exits 1 if there are findings. With --json the report is a single JSON
object; feed it back to an agent to fix the findings.

Steps: gofmt, vet, gen (drift), test, lint (skipped if golangci-lint is not installed).`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			r := &checkReport{Findings: []finding{}}
			checks := []struct {
				name string
				fn   func() ([]finding, string, error)
			}{
				{"gofmt", checkGofmt},
				{"vet", checkVet},
				{"gen", checkGenDrift},
				{"test", checkTests},
				{"lint", checkLint},
			}
			for _, c := range checks {
				st := step{Name: c.name, Status: "pass"}
				if contains(skip, c.name) {
					st.Status, st.Note = "skip", "skipped by --skip"
					r.Steps = append(r.Steps, st)
					continue
				}
				if !g.json {
					fmt.Fprintf(os.Stderr, "==> %s\n", c.name)
				}
				start := time.Now()
				fs, note, err := c.fn()
				st.DurationMS = time.Since(start).Milliseconds()
				st.Note = note
				switch {
				case err != nil:
					st.Status, st.Note = "fail", err.Error()
				case note != "" && strings.HasPrefix(note, "skipped"):
					st.Status = "skip"
				case len(fs) > 0:
					st.Status = "fail"
				}
				for i := range fs {
					if e, ok := catalog.Lookup(fs[i].Rule); ok && fs[i].Fix == "" {
						fs[i].Fix = e.Fix
					}
				}
				r.Findings = append(r.Findings, fs...)
				r.Steps = append(r.Steps, st)
			}
			r.Findings = dedupe(r.Findings)
			r.OK = len(r.Findings) == 0
			for _, s := range r.Steps {
				if s.Status == "fail" {
					r.OK = false
				}
			}
			if err := g.print(r, humanReport(r)); err != nil {
				return err
			}
			if !r.OK {
				return exitError(1)
			}
			return nil
		},
	}
	c.Flags().StringSliceVar(&skip, "skip", nil, "steps to skip: gofmt,vet,gen,test,lint")
	return c
}

func humanReport(r *checkReport) string {
	var b strings.Builder
	for _, f := range r.Findings {
		loc := f.File
		if f.Line > 0 {
			loc += ":" + strconv.Itoa(f.Line)
			if f.Column > 0 {
				loc += ":" + strconv.Itoa(f.Column)
			}
		}
		if loc != "" {
			loc += ": "
		}
		fmt.Fprintf(&b, "%s[%s] %s\n", loc, f.Rule, f.Message)
	}
	var parts []string
	for _, s := range r.Steps {
		parts = append(parts, fmt.Sprintf("%s %s", s.Name, s.Status))
	}
	status := "ok"
	if !r.OK {
		status = fmt.Sprintf("FAILED (%d findings)", len(r.Findings))
	}
	fmt.Fprintf(&b, "\n%s  [%s]", status, strings.Join(parts, ", "))
	for _, s := range r.Steps {
		if s.Status == "fail" && s.Note != "" {
			fmt.Fprintf(&b, "\n%s failed: %s", s.Name, strings.TrimSpace(s.Note))
		}
	}
	if !r.OK {
		b.WriteString("\nRun `weft explain <rule>` for details.")
	}
	return b.String()
}

func checkGofmt() ([]finding, string, error) {
	out, err := run(".", false, "gofmt", "-l", ".")
	if err != nil {
		return nil, "", err
	}
	var fs []finding
	for _, f := range strings.Fields(out) {
		fs = append(fs, finding{Rule: "WEFT1302", Tool: "gofmt", File: f, Message: "file is not gofmt-formatted", Fix: "gofmt -w " + f})
	}
	return fs, "", nil
}

func checkVet() ([]finding, string, error) {
	out, err := run(".", false, "go", "vet", "./...")
	fs := parsePositions(out, "WEFT1303", "vet")
	if err != nil && len(fs) == 0 {
		return nil, "", err
	}
	return fs, "", nil
}

func checkGenDrift() ([]finding, string, error) {
	if _, err := os.Stat("buf.gen.yaml"); err != nil {
		return nil, "skipped: no buf.gen.yaml", nil
	}
	tmp, err := os.MkdirTemp("", "weft-gen-*")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if _, err := generate(".", false, tmp); err != nil {
		return nil, "", err
	}
	want := hashTree(filepath.Join(tmp, "gen"))
	have := hashTree("gen")
	var fs []finding
	for _, p := range unionKeys(want, have) {
		switch {
		case have[p] == "":
			fs = append(fs, finding{Rule: "WEFT1301", Tool: "gen", File: "gen/" + p, Message: "generated file is missing"})
		case want[p] == "":
			fs = append(fs, finding{Rule: "WEFT1301", Tool: "gen", File: "gen/" + p, Message: "file in gen/ is not produced by the protos (stale)"})
		case want[p] != have[p]:
			fs = append(fs, finding{Rule: "WEFT1301", Tool: "gen", File: "gen/" + p, Message: "generated file is out of date or was edited by hand"})
		}
	}
	return fs, "", nil
}

func checkTests() ([]finding, string, error) {
	dirs := packageDirs()
	cmd := exec.Command("go", "test", "-json", "./...")
	out, _ := cmd.Output()
	type event struct {
		Action, Package, Test, Output, ImportPath string
	}
	outputs := map[string]*strings.Builder{}
	var fs []finding
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		key := e.Package + "|" + e.Test
		if e.Action == "build-output" {
			key = e.ImportPath + "|"
		}
		if e.Action == "output" || e.Action == "build-output" {
			if outputs[key] == nil {
				outputs[key] = &strings.Builder{}
			}
			outputs[key].WriteString(e.Output)
		}
		pkg := e.Package
		if pkg == "" {
			pkg = e.ImportPath
		}
		switch {
		case e.Action == "fail" && e.Test != "":
			f := finding{Rule: "WEFT1304", Tool: "test", Message: fmt.Sprintf("%s failed in %s", e.Test, pkg)}
			if b := outputs[key]; b != nil {
				if m := firstPosition(b.String()); m != nil {
					f.File = filepath.Join(relTo(cwd(), dirs[pkg]), m[1])
					f.Line, _ = strconv.Atoi(m[2])
					f.Message = fmt.Sprintf("%s: %s", e.Test, strings.TrimSpace(m[4]))
				}
			}
			fs = append(fs, f)
		case e.Action == "build-fail":
			b := outputs[pkg+"|"]
			pf := []finding{}
			if b != nil {
				pf = parsePositions(b.String(), "WEFT1304", "test")
			}
			if len(pf) == 0 {
				pf = append(pf, finding{Rule: "WEFT1304", Tool: "test", Message: "build failed: " + pkg})
			}
			fs = append(fs, pf...)
		}
	}
	return fs, "", nil
}

func checkLint() ([]finding, string, error) {
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		return nil, "skipped: golangci-lint not installed", nil //nolint:nilerr // a missing linter skips the step
	}
	out, _ := exec.Command("golangci-lint", "run", "--output.json.path=stdout", "--output.text.path=", "./...").Output()
	var res struct {
		Issues []struct {
			FromLinter string
			Text       string
			Pos        struct {
				Filename     string
				Line, Column int
			}
		}
	}
	// The JSON object is the first line; anything after is a summary.
	line, _, _ := bytes.Cut(out, []byte("\n"))
	if err := json.Unmarshal(line, &res); err != nil {
		return nil, "", fmt.Errorf("golangci-lint: cannot parse output: %s", strings.TrimSpace(string(out)))
	}
	var fs []finding
	for _, i := range res.Issues {
		fs = append(fs, finding{Rule: "WEFT1305", Tool: "golangci-lint/" + i.FromLinter, File: i.Pos.Filename,
			Line: i.Pos.Line, Column: i.Pos.Column, Message: i.Text})
	}
	return fs, "", nil
}

func parsePositions(out, rule, tool string) []finding {
	var fs []finding
	for _, l := range strings.Split(out, "\n") {
		m := posRE.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		f := finding{Rule: rule, Tool: tool, File: strings.TrimPrefix(m[1], "./"), Message: m[4]}
		f.Line, _ = strconv.Atoi(m[2])
		f.Column, _ = strconv.Atoi(m[3])
		fs = append(fs, f)
	}
	return fs
}

func firstPosition(out string) []string {
	for _, l := range strings.Split(out, "\n") {
		if m := posRE.FindStringSubmatch(l); m != nil {
			return m
		}
	}
	return nil
}

func packageDirs() map[string]string {
	out, _ := exec.Command("go", "list", "-f", "{{.ImportPath}} {{.Dir}}", "./...").Output()
	dirs := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if ip, dir, ok := strings.Cut(l, " "); ok {
			dirs[ip] = dir
		}
	}
	return dirs
}

func hashTree(root string) map[string]string {
	h := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a missing tree hashes as empty
		}
		if e.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		h[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return h
}

func unionKeys(a, b map[string]string) []string {
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func cwd() string {
	d, _ := os.Getwd()
	return d
}

// dedupe drops repeated findings (go test reports a build error once per
// test binary that depends on the broken package).
func dedupe(fs []finding) []finding {
	seen := map[finding]bool{}
	out := fs[:0]
	for _, f := range fs {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}
