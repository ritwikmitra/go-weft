package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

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

// checkGenDrift regenerates into a temporary directory and reports every
// file in gen/ or deploy/gen/mesh/ that is missing, stale or different
// (WEFT1301), and an options proto that differs from this CLI's. It is
// skipped without a buf.gen.yaml; generation or read failures fail the step.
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
	var fs []finding
	if have, err := os.ReadFile(optionsProto); err != nil || !bytes.Equal(have, embeddedOptionsProto()) {
		fs = append(fs, finding{Rule: "WEFT1301", Tool: "gen", File: optionsProto,
			Message: "weft options proto is missing or differs from this CLI's version", Fix: "weft gen"})
	}
	for _, root := range []string{"gen", meshDir} {
		want, err := hashTree(filepath.Join(tmp, root))
		if err != nil {
			return nil, "", err
		}
		have, err := hashTree(root)
		if err != nil {
			return nil, "", err
		}
		fs = append(fs, genDrift(root, want, have)...)
	}
	return fs, "", nil
}

// genDrift compares the generated tree want with the checked-in tree have
// (both from hashTree, under root) and returns a WEFT1301 finding per
// difference.
func genDrift(root string, want, have map[string]string) []finding {
	all := maps.Clone(want)
	maps.Copy(all, have)
	var fs []finding
	for _, p := range slices.Sorted(maps.Keys(all)) {
		f := finding{Rule: "WEFT1301", Tool: "gen", File: root + "/" + p}
		w, inWant := want[p]
		h, inHave := have[p]
		switch {
		case !inHave:
			f.Message = "generated file is missing"
		case !inWant:
			f.Message = "file in " + root + "/ is not produced by weft gen (stale)"
		case w != h:
			f.Message = "generated file is out of date or was edited by hand"
		default:
			continue
		}
		fs = append(fs, f)
	}
	return fs
}

// hashTree maps each file under root, by slash-separated relative path, to
// its contents. A missing root is an empty tree; any other walk or read
// error is returned.
func hashTree(root string) (map[string]string, error) {
	h := map[string]string{}
	err := filepath.WalkDir(root, func(p string, e iofs.DirEntry, err error) error {
		switch {
		case p == root && errors.Is(err, iofs.ErrNotExist):
			return iofs.SkipAll
		case err != nil:
			return err
		case e.IsDir():
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		h[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return h, err
}

// checkLint runs golangci-lint and reports each issue as WEFT1305. It is
// skipped when golangci-lint is not installed.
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
