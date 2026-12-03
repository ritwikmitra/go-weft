package main

import (
	"slices"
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
			r := runChecks(skip, g.progressf)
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

// check is one step of `weft check`. fn returns the findings, a note
// (starting with "skipped" when the step could not run) and an error when
// the step itself failed to run.
type check struct {
	name string
	fn   func() ([]finding, string, error)
}

var checks = []check{
	{"gofmt", checkGofmt},
	{"vet", checkVet},
	{"gen", checkGenDrift},
	{"validation engine", checkValidationEngine},
	{"test", checkTests},
	{"lint", checkLint},
}

// runChecks runs every step not named in skip, reporting each step's name
// to progressf as it starts. The report is OK when there are no findings and no
// step failed to run. Repeated findings are reported once, and findings
// without a fix get the catalog's.
func runChecks(skip []string, progressf func(format string, args ...any)) *checkReport {
	r := &checkReport{Findings: []finding{}}
	for _, c := range checks {
		if slices.Contains(skip, c.name) {
			r.Steps = append(r.Steps, step{Name: c.name, Status: "skip", Note: "skipped by --skip"})
			continue
		}
		progressf("==> %s\n", c.name)
		st, fs := c.run()
		r.Steps = append(r.Steps, st)
		r.Findings = append(r.Findings, fs...)
	}
	r.Findings = dedupe(r.Findings)
	r.OK = len(r.Findings) == 0 && !slices.ContainsFunc(r.Steps, func(s step) bool { return s.Status == "fail" })
	return r
}

// run runs the step and returns its status and findings.
func (c check) run() (step, []finding) {
	start := time.Now()
	fs, note, err := c.fn()
	st := step{Name: c.name, Status: "pass", Note: note, DurationMS: time.Since(start).Milliseconds()}
	switch {
	case err != nil:
		st.Status, st.Note = "fail", err.Error()
	case strings.HasPrefix(note, "skipped"):
		st.Status = "skip"
	case len(fs) > 0:
		st.Status = "fail"
	}
	for i := range fs {
		if e, ok := catalog.Lookup(fs[i].Rule); ok && fs[i].Fix == "" {
			fs[i].Fix = e.Fix
		}
	}
	return st, fs
}
