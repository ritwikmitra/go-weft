package main

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed all:templates
var templates embed.FS

// serviceData is what the service templates are rendered with.
type serviceData struct {
	Name             string // "order-api"
	Module           string // "example.com/order-api"
	ProtoPkg         string // "order_api"
	GoPkg            string // "orderapi"
	Service          string // "OrderApi"
	WeftReplace      string // relative path to a local weft checkout, or ""
	ToolsWeftReplace string
	WeftVersion      string // version required for every weft module, e.g. "v0.1.0"
	With             features
}

// Stream is the NATS JetStream stream for the service's subjects:
// "order-api" becomes "ORDER_API".
func (d serviceData) Stream() string { return strings.ToUpper(d.ProtoPkg) }

// render writes the service templates into target and returns the paths
// written, relative to target. Templates are executed with d, renamed for
// the service (proto package, cmd directory, .gitignore) and Go files are
// gofmt-ed. A template that renders to nothing but space (a feature the
// service does not use) is skipped. It fails on the first template or
// write error.
func render(target string, d serviceData) ([]string, error) {
	var files []string
	err := fs.WalkDir(templates, "templates/service", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(p, "templates/service/"), ".tmpl")
		switch {
		case rel == "api/proto/service.proto":
			rel = filepath.Join("api", d.ProtoPkg, "v1", d.ProtoPkg+".proto")
		case strings.HasPrefix(rel, "cmd/main/"):
			rel = filepath.Join("cmd", d.Name, strings.TrimPrefix(rel, "cmd/main/"))
		case rel == "gitignore":
			rel = ".gitignore"
		case rel == "ko.yaml", rel == "mcp.json", strings.HasPrefix(rel, "github/"), strings.HasPrefix(rel, "claude/"):
			rel = "." + rel // dot files and directories
		}
		src, err := templates.ReadFile(p)
		if err != nil {
			return err
		}
		t, err := template.New(rel).Funcs(template.FuncMap{"join": strings.Join}).Parse(string(src))
		if err != nil {
			return fmt.Errorf("template %s: %w", p, err)
		}
		var buf bytes.Buffer
		if err := t.Execute(&buf, d); err != nil {
			return fmt.Errorf("template %s: %w", p, err)
		}
		content := buf.Bytes()
		if len(bytes.TrimSpace(content)) == 0 {
			return nil
		}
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

// camel turns a hyphenated name into an exported Go identifier:
// "order-api" becomes "OrderApi".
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
