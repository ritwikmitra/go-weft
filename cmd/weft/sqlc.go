package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// sqlcVersion is the sqlc that `weft new --with postgres` pins in
// tools/sqlc.mod.
const sqlcVersion = "v1.31.1"

// generateSQL runs sqlc in dir when it has a sqlc.yaml and returns the
// generated paths, relative to the output root. With outBase set, the
// code goes under outBase instead of dir (sqlc has no output flag, so a
// copy of the config with redirected paths is used). Without sqlc.yaml it
// does nothing.
func generateSQL(dir string, stream bool, outBase string) ([]string, error) {
	cfgPath := filepath.Join(dir, "sqlc.yaml")
	if _, err := os.Stat(cfgPath); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	cfg, outs, err := readSQLC(cfgPath)
	if err != nil {
		return nil, err
	}
	args, root := []string{"generate"}, dir
	if outBase != "" {
		redirected, err := redirectSQLC(cfg, dir, outBase)
		if err != nil {
			return nil, err
		}
		args, root = append(args, "-f", redirected), outBase
	}
	if _, err := goTool(dir, stream, "sqlc", args...); err != nil {
		return nil, err
	}
	var files []string
	for _, out := range outs {
		err := filepath.WalkDir(filepath.Join(root, out), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// sqlcConfig is the part of sqlc.yaml (version 2) weft reads; the rest is
// kept as it is when the config is redirected.
type sqlcConfig = map[string]any

// readSQLC parses the config at path and returns it with the output
// directory of every Go package it generates.
func readSQLC(path string) (sqlcConfig, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var cfg sqlcConfig
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	var outs []string
	for _, pkg := range sqlcPackages(cfg) {
		if out, ok := goGen(pkg)["out"].(string); ok {
			outs = append(outs, out)
		}
	}
	return cfg, outs, nil
}

// redirectSQLC writes a copy of cfg to outBase whose schema and query
// paths point back into dir, so its output paths (relative to the config
// file, as sqlc resolves every path) land in outBase. It returns the
// copy's path.
func redirectSQLC(cfg sqlcConfig, dir, outBase string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for _, pkg := range sqlcPackages(cfg) {
		for _, key := range []string{"schema", "queries"} {
			if pkg[key], err = rebase(pkg[key], abs, outBase); err != nil {
				return "", err
			}
		}
	}
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return "", err
	}
	p := filepath.Join(outBase, "sqlc.yaml")
	return p, os.WriteFile(p, b, 0o644)
}

// sqlcPackages returns the entries of the config's sql list.
func sqlcPackages(cfg sqlcConfig) []map[string]any {
	list, _ := cfg["sql"].([]any)
	var pkgs []map[string]any
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			pkgs = append(pkgs, m)
		}
	}
	return pkgs
}

// goGen returns an entry's gen.go section (nil when absent).
func goGen(pkg map[string]any) map[string]any {
	gen, _ := pkg["gen"].(map[string]any)
	g, _ := gen["go"].(map[string]any)
	return g
}

// rebase turns a path relative to from (or each path of a list) into
// the same location relative to to.
func rebase(v any, from, to string) (any, error) {
	switch p := v.(type) {
	case string:
		return filepath.Rel(to, filepath.Join(from, p))
	case []any:
		out := make([]any, len(p))
		for i, e := range p {
			r, err := rebase(e, from, to)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}
