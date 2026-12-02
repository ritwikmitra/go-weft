package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// posRE matches a "file.go:line[:col]: message" line of tool output.
var posRE = regexp.MustCompile(`^\s*(\S+\.go):(\d+)(?::(\d+))?:\s*(.*)$`)

// humanReport renders r for a terminal: one line per finding, then a status
// line naming each step's result, the error of any step that failed to
// run, and a pointer to `weft explain`.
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

// parsePositions turns each "file.go:line[:col]: message" line of out into
// a finding with the given rule and tool; other lines are ignored.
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

// firstPosition returns the submatches of the first "file.go:line" line in
// out, or nil.
func firstPosition(out string) []string {
	for _, l := range strings.Split(out, "\n") {
		if m := posRE.FindStringSubmatch(l); m != nil {
			return m
		}
	}
	return nil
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
