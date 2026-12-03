package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func genCmd(g *globals) *cobra.Command {
	var codeOnly bool
	c := &cobra.Command{
		Use:   "gen",
		Short: "Generate gen/ from the protos and SQL queries, and deploy/gen/ from the mesh and deploy config",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if codeOnly {
				files, err := generateCode(".", !g.json, "")
				if err != nil {
					return err
				}
				return g.print(map[string]any{"files": files}, fmt.Sprintf("Generated %d files in gen/.", len(files)))
			}
			files, err := generate(".", !g.json, "")
			if err != nil {
				return err
			}
			return g.print(map[string]any{"files": files}, fmt.Sprintf("Generated %d files in gen/ and deploy/gen/.", len(files)))
		},
	}
	c.Flags().BoolVar(&codeOnly, "code-only", false, "generate gen/ only, not deploy/gen/ (as `weft dev run --watch` does on each rebuild)")
	return c
}

// generate runs generateCode and then generateManifests, and returns the
// paths of every generated file. With outBase set, output goes under
// outBase instead of dir (used by `weft check` to detect drift without
// touching the service).
func generate(dir string, stream bool, outBase string) ([]string, error) {
	files, err := generateCode(dir, stream, outBase)
	if err != nil {
		return nil, err
	}
	manifests, err := generateManifests(dir, outBase)
	return append(files, manifests...), err
}

// generateCode generates the Go code in gen/: from the protos (buf, which
// first empties gen/) and then from the SQL queries (sqlc, when the
// service has a sqlc.yaml). The service need not build yet. Unless
// writing elsewhere (outBase), it then adds or removes the protovalidate
// engine in go.mod to match what gen/ imports (syncEngine).
func generateCode(dir string, stream bool, outBase string) ([]string, error) {
	files, err := generateProtos(dir, stream, outBase)
	if err != nil {
		return nil, err
	}
	sql, err := generateSQL(dir, stream, outBase)
	if err != nil || outBase != "" {
		return append(files, sql...), err
	}
	change, err := syncEngine(dir, stream)
	if change != "" && stream {
		fmt.Fprintln(os.Stderr, "validate: "+change)
	}
	return append(files, sql...), err
}

// generateProtos runs buf in dir, writing gen/ (under outBase if set), and
// returns the generated paths. The service need not build yet.
func generateProtos(dir string, stream bool, outBase string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(dir, "buf.gen.yaml")); err != nil {
		return nil, fmt.Errorf("no buf.gen.yaml in %s; run from the service root or use -C", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "buf.lock")); os.IsNotExist(err) {
		if _, err := goTool(dir, stream, "buf", "dep", "update"); err != nil {
			return nil, err
		}
	}
	if outBase == "" {
		if err := syncOptionsProto(dir); err != nil {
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

// optionsProto is where services keep their copy of weft/v1/options.proto.
const optionsProto = "api/weft/v1/options.proto"

// embeddedOptionsProto returns this CLI's copy of weft/v1/options.proto.
func embeddedOptionsProto() []byte {
	b, err := templates.ReadFile("templates/service/" + optionsProto)
	if err != nil {
		panic(err) // embedded at build time
	}
	return b
}

// syncOptionsProto writes the CLI's options.proto into the service, so
// services pick up new weft.v1 options when they upgrade the CLI.
func syncOptionsProto(dir string) error {
	p := filepath.Join(dir, optionsProto)
	want := embeddedOptionsProto()
	if have, err := os.ReadFile(p); err == nil && bytes.Equal(have, want) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, want, 0o644)
}
