package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// engineModule is the protovalidate engine. Generated code imports it
// only when a request type uses rules the generated checks do not cover.
const engineModule = weftModule + "/validate/protovalidate"

// goModFile is the part of `go mod edit -json` weft reads.
type goModFile struct {
	Require []struct{ Path, Version string }
	Replace []struct {
		Old struct{ Path string }
		New struct{ Path, Version string }
	}
}

// readGoMod parses dir/go.mod with `go mod edit -json`.
func readGoMod(dir string) (goModFile, error) {
	var m goModFile
	out, err := run(dir, false, "go", "mod", "edit", "-json")
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal([]byte(out), &m)
}

// requires returns the version go.mod requires of module, or "".
func (m goModFile) requires(module string) string {
	for _, r := range m.Require {
		if r.Path == module {
			return r.Version
		}
	}
	return ""
}

// localPath returns the directory module is replaced with, or "".
func (m goModFile) localPath(module string) string {
	for _, r := range m.Replace {
		if r.Old.Path == module && r.New.Version == "" {
			return r.New.Path
		}
	}
	return ""
}

// engineImported reports whether any generated Go file under genRoot
// imports the protovalidate engine.
func engineImported(genRoot string) (bool, error) {
	quoted := []byte(`"` + engineModule + `"`)
	found := false
	err := filepath.WalkDir(genRoot, func(p string, e fs.DirEntry, err error) error {
		if err != nil || found || e.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		b, err := os.ReadFile(p)
		found = err == nil && bytes.Contains(b, quoted)
		return err
	})
	if os.IsNotExist(err) {
		return false, nil
	}
	return found, err
}

// syncEngine makes dir/go.mod require the protovalidate engine exactly
// when gen/ imports it, at the version of the weft core module (and
// replaced by the same checkout when the core is). It edits go.mod only
// when the requirement must be added or removed, then tidies, so
// regenerating without that change leaves go.mod and go.sum untouched.
// It returns what it changed, or "".
func syncEngine(dir string, stream bool) (string, error) {
	needed, err := engineImported(filepath.Join(dir, "gen"))
	if err != nil {
		return "", err
	}
	m, err := readGoMod(dir)
	if err != nil {
		return "", err
	}
	have := m.requires(engineModule) != ""
	var edit []string
	var change string
	switch {
	case needed && !have:
		edit = []string{"-require=" + engineModule + "@" + m.requires(weftModule)}
		if local := m.localPath(weftModule); local != "" {
			edit = append(edit, "-replace="+engineModule+"="+filepath.ToSlash(filepath.Join(local, "validate/protovalidate")))
		}
		change = "added " + engineModule + " to go.mod: a request type uses rules beyond the generated checks (see <Service>Validation.EngineMessages); it adds about 7 MiB"
	case !needed && have:
		edit = []string{"-droprequire=" + engineModule}
		if m.localPath(engineModule) != "" {
			edit = append(edit, "-dropreplace="+engineModule)
		}
		change = "removed " + engineModule + " from go.mod: every request type's rules now have generated checks"
	default:
		return "", nil
	}
	if _, err := run(dir, false, "go", append([]string{"mod", "edit"}, edit...)...); err != nil {
		return "", err
	}
	if _, err := run(dir, stream, "go", "mod", "tidy"); err != nil {
		return "", err
	}
	return change, nil
}

// checkValidationEngine reports a go.mod out of step with gen/: the
// generated code imports the protovalidate engine without go.mod requiring
// it, or go.mod still requires it after the code stopped needing it
// (WEFT2303). `weft gen` fixes both.
func checkValidationEngine() ([]finding, string, error) {
	needed, err := engineImported("gen")
	if err != nil {
		return nil, "", err
	}
	m, err := readGoMod(".")
	if err != nil {
		return nil, "", err
	}
	switch have := m.requires(engineModule) != ""; {
	case needed && !have:
		return []finding{{Rule: "WEFT2303", Tool: "gen", File: "go.mod",
			Message: "generated code needs " + engineModule + " (a request type uses rules beyond the generated checks), but go.mod does not require it", Fix: "weft gen"}}, "", nil
	case !needed && have:
		return []finding{{Rule: "WEFT2303", Tool: "gen", File: "go.mod",
			Message: engineModule + " is no longer needed: every request type's rules have generated checks; removing it saves about 7 MiB", Fix: "weft gen"}}, "", nil
	}
	return nil, "", nil
}
