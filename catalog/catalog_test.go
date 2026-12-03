package catalog

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestEveryCodeIsCatalogued scans the repository for WEFTxxxx codes and
// fails if one has no catalog entry.
func TestEveryCodeIsCatalogued(t *testing.T) {
	re := regexp.MustCompile(`WEFT\d{4}`)
	root := filepath.Join("..")
	seen := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "gen" || d.Name() == "bin") {
			return filepath.SkipDir
		}
		if filepath.Base(p) == "framework-preferences.md" { // design doc; uses example codes
			return nil
		}
		if d.IsDir() {
			return nil
		}
		switch filepath.Ext(p) {
		case ".go", ".tmpl", ".md", ".proto":
		default:
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, c := range re.FindAllString(string(b), -1) {
			seen[c] = p
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) < 10 {
		t.Fatalf("found only %d codes; is the scan rooted correctly?", len(seen))
	}
	for code, file := range seen {
		if code == "WEFT0000" {
			continue
		}
		if _, ok := Lookup(code); !ok {
			t.Errorf("%s (used in %s) has no catalog entry", code, file)
		}
	}
}

func TestTablesDoNotOverlap(t *testing.T) {
	for code := range adapterEntries {
		if _, dup := frameworkEntries[code]; dup {
			t.Errorf("%s is in both the framework and the adapter tables", code)
		}
	}
}
