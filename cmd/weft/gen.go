package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func genCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "gen",
		Short: "Generate gen/ from the protos (buf + protoc-gen-go, -go-grpc, -weft-http)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			files, err := generate(".", !g.json, "")
			if err != nil {
				return err
			}
			return g.print(map[string]any{"files": files}, fmt.Sprintf("Generated %d files in gen/.", len(files)))
		},
	}
}

// generate runs buf in dir. With outBase set, output goes to outBase/gen
// instead of gen (used by `weft check` to detect drift without touching gen/).
func generate(dir string, stream bool, outBase string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(dir, "buf.gen.yaml")); err != nil {
		return nil, fmt.Errorf("no buf.gen.yaml in %s; run from the service root or use -C", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "buf.lock")); os.IsNotExist(err) {
		if _, err := goTool(dir, stream, "buf", "dep", "update"); err != nil {
			return nil, err
		}
	}
	args := []string{"generate"}
	if outBase != "" {
		args = append(args, "-o", outBase)
	}
	if _, err := goTool(dir, stream, "buf", args...); err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "gen")
	if outBase != "" {
		root = filepath.Join(outBase, "gen")
	}
	var files []string
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Dir(root), p)
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	return files, err
}

// relTo makes p relative to base when possible.
func relTo(base, p string) string {
	if r, err := filepath.Rel(base, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}
