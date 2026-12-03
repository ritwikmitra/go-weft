package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The weft mcp tools take their arguments from an agent, which may be
// following instructions it read in a file or a web page. These checks keep
// an argument to its stated meaning: a value never becomes a flag of the
// command it is passed to (such as go test -exec, which runs any program),
// and a directory never leaves the tree weft mcp was started in.

// checkPackages refuses a go package pattern that would be read as a flag.
func checkPackages(pattern string) error {
	for _, p := range strings.Fields(pattern) {
		if strings.HasPrefix(p, "-") {
			return fmt.Errorf("packages %q: a package pattern cannot start with '-'", p)
		}
	}
	return nil
}

// checkToolDir refuses dir unless it is the working directory of weft mcp
// or inside it, after resolving symbolic links of the part that exists.
func checkToolDir(dir string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, abs := realPath(root), realPath(dir)
	if rel, err := filepath.Rel(root, abs); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("dir %q is outside %s, where weft mcp runs", dir, root)
	}
	return nil
}
