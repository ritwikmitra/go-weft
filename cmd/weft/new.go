package main

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/spf13/cobra"
)

//go:embed all:templates
var templates embed.FS

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type serviceData struct {
	Name             string // "order-api"
	Module           string // "example.com/order-api"
	ProtoPkg         string // "order_api"
	GoPkg            string // "orderapi"
	Service          string // "OrderApi"
	WeftReplace      string // relative path to a local weft checkout, or ""
	ToolsWeftReplace string
	WeftVersion      string // version required for every weft module, e.g. "v0.1.0"
}

type step struct {
	Name       string `json:"name"`
	Status     string `json:"status"` // pass | fail | skip
	DurationMS int64  `json:"duration_ms"`
	Note       string `json:"note,omitempty"`
}

func newCmd(g *globals) *cobra.Command {
	var module, weftReplace, weftVersion string
	var noGen bool
	c := &cobra.Command{
		Use:   "new NAME",
		Short: "Scaffold a new service in ./NAME",
		Long: `Scaffold a service with a proto API, HTTP and gRPC servers, config with
defaults, a handler with tests and an AGENTS.md. Unless --no-gen is set it
then installs the code-generation tools, runs ` + "`weft gen`" + `, tidies modules
and builds.

The service depends on the same weft version as this CLI. To develop weft
itself, point --weft-replace at a local checkout instead:
  weft new orders --weft-replace ~/src/go-weft`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if !nameRE.MatchString(name) {
				return fmt.Errorf("invalid name %q: use lower-case letters, digits and hyphens, starting with a letter", name)
			}
			d := serviceData{
				Name:     name,
				Module:   module,
				ProtoPkg: strings.ReplaceAll(name, "-", "_"),
				GoPkg:    strings.ReplaceAll(name, "-", ""),
				Service:  camel(name),
			}
			if d.Module == "" {
				d.Module = "example.com/" + name
			}
			target, err := filepath.Abs(name)
			if err != nil {
				return err
			}
			if entries, err := os.ReadDir(target); err == nil && len(entries) > 0 {
				return fmt.Errorf("%s already exists and is not empty", target)
			}
			if weftReplace != "" {
				root, err := filepath.Abs(weftReplace)
				if err != nil {
					return err
				}
				if b, err := os.ReadFile(filepath.Join(root, "go.mod")); err != nil || !bytes.Contains(b, []byte("module github.com/ritwikmitra/go-weft\n")) {
					return fmt.Errorf("--weft-replace %s is not a weft checkout (no go.mod for github.com/ritwikmitra/go-weft)", weftReplace)
				}
				d.WeftReplace = relPath(target, root)
				// With -modfile, relative replace paths resolve from the module
				// root (the service directory), not from tools/.
				d.ToolsWeftReplace = d.WeftReplace
				d.WeftVersion = "v0.0.0"
			} else {
				v, err := resolveWeftVersion(weftVersion)
				if err != nil {
					return err
				}
				d.WeftVersion = v
			}
			files, err := render(target, d)
			if err != nil {
				return err
			}
			steps := []step{{Name: "scaffold", Status: "pass", Note: fmt.Sprintf("%d files", len(files))}}
			if !noGen {
				stream := !g.json
				for _, s := range []struct {
					name string
					fn   func() error
				}{
					{"install tools", func() error {
						if _, err := run(target, stream, "go", "get", "-modfile=tools/buf.mod", "-tool",
							"github.com/bufbuild/buf/cmd/buf@latest"); err != nil {
							return err
						}
						_, err := run(target, stream, "go", "get", "-modfile=tools/go.mod", "-tool",
							"google.golang.org/protobuf/cmd/protoc-gen-go@latest",
							"google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest",
							"github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http@"+d.WeftVersion)
						return err
					}},
					{"weft gen", func() error { _, err := generate(target, stream, ""); return err }},
					{"go mod tidy", func() error {
						// tools/go.mod is maintained by `go get -tool`; tidying it would
						// also scan the service's packages.
						_, err := run(target, stream, "go", "mod", "tidy")
						return err
					}},
					{"go build", func() error { _, err := run(target, stream, "go", "build", "./..."); return err }},
				} {
					start := time.Now()
					if !g.json {
						fmt.Fprintf(os.Stderr, "==> %s\n", s.name)
					}
					err := s.fn()
					st := step{Name: s.name, Status: "pass", DurationMS: time.Since(start).Milliseconds()}
					if err != nil {
						st.Status, st.Note = "fail", err.Error()
						steps = append(steps, st)
						if g.json {
							_ = g.print(map[string]any{"dir": target, "files": files, "steps": steps, "error": s.name + " failed"}, "")
							return exitError(1)
						}
						return fmt.Errorf("%s failed: %w", s.name, err)
					}
					steps = append(steps, st)
				}
			}
			next := []string{"cd " + name, "go run ./cmd/" + name, "curl localhost:8080/v1/hello/Ada", "weft check"}
			return g.print(map[string]any{"dir": target, "files": files, "steps": steps, "next": next},
				fmt.Sprintf("Created %s (%d files).\n\nNext:\n  %s", target, len(files), strings.Join(next, "\n  ")))
		},
	}
	c.Flags().StringVar(&module, "module", "", "Go module path (default example.com/NAME)")
	c.Flags().StringVar(&weftReplace, "weft-replace", "", "path to a local weft checkout to use via replace directives (for developing weft itself)")
	c.Flags().StringVar(&weftVersion, "weft-version", "", "weft version to depend on (default: this CLI's version, or the latest release for a local build)")
	c.Flags().BoolVar(&noGen, "no-gen", false, "only write files; skip tool install, code generation and build")
	return c
}

// render writes the service templates into target and returns the paths written.
func render(target string, d serviceData) ([]string, error) {
	var files []string
	err := fs.WalkDir(templates, "templates/service", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(p, "templates/service/"), ".tmpl")
		switch rel {
		case "api/proto/service.proto":
			rel = filepath.Join("api", d.ProtoPkg, "v1", d.ProtoPkg+".proto")
		case "cmd/main/main.go":
			rel = filepath.Join("cmd", d.Name, "main.go")
		case "gitignore":
			rel = ".gitignore"
		}
		src, err := templates.ReadFile(p)
		if err != nil {
			return err
		}
		t, err := template.New(rel).Parse(string(src))
		if err != nil {
			return fmt.Errorf("template %s: %w", p, err)
		}
		var buf bytes.Buffer
		if err := t.Execute(&buf, d); err != nil {
			return fmt.Errorf("template %s: %w", p, err)
		}
		content := buf.Bytes()
		if strings.HasSuffix(rel, ".go") {
			if content, err = format.Source(content); err != nil {
				return fmt.Errorf("template %s: gofmt: %w", p, err)
			}
		}
		out := filepath.Join(target, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, content, 0o644); err != nil {
			return err
		}
		files = append(files, rel)
		return nil
	})
	return files, err
}

func camel(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "-") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

// relPath returns a go.mod-compatible relative path from dir to target.
func relPath(dir, target string) string {
	r, err := filepath.Rel(dir, target)
	if err != nil {
		return target
	}
	r = filepath.ToSlash(r)
	if !strings.HasPrefix(r, ".") {
		r = "./" + r
	}
	return r
}

const weftModule = "github.com/ritwikmitra/go-weft"

// resolveWeftVersion picks the weft version a new service depends on: the
// flag, else the version this CLI was installed at (all weft modules are
// released together), else the latest published release.
func resolveWeftVersion(flag string) (string, error) {
	if flag != "" {
		if !strings.HasPrefix(flag, "v") {
			flag = "v" + flag
		}
		return flag, nil
	}
	if v := cliVersion(); strings.HasPrefix(v, "v") {
		return v, nil
	}
	out, err := run(os.TempDir(), false, "go", "list", "-m", "-f", "{{.Version}}", weftModule+"@latest")
	if err != nil {
		return "", fmt.Errorf("cannot find the latest weft release (pass --weft-version or --weft-replace): %w", err)
	}
	return strings.TrimSpace(out), nil
}
