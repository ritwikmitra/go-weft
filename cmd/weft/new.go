package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// newFlags are the options of `weft new`.
type newFlags struct {
	module, weftReplace, weftVersion string
	noGen                            bool
}

// newCmd is `weft new`: plan the service, render the templates, then
// (unless --no-gen) install tools, generate, tidy and build.
func newCmd(g *globals) *cobra.Command {
	var f newFlags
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
			d, target, err := planService(args[0], f)
			if err != nil {
				return err
			}
			files, err := render(target, d)
			if err != nil {
				return err
			}
			steps := []step{{Name: "scaffold", Status: "pass", Note: fmt.Sprintf("%d files", len(files))}}
			if !f.noGen {
				more, err := runSteps(g, setupSteps(g, target, d))
				steps = append(steps, more...)
				if err != nil && g.json {
					_ = g.print(map[string]any{"dir": target, "files": files, "steps": steps, "error": steps[len(steps)-1].Name + " failed"}, "")
					return exitError(1)
				}
				if err != nil {
					return err
				}
			}
			next := []string{"cd " + d.Name, "go run ./cmd/" + d.Name, "curl localhost:8080/v1/hello/Ada", "weft check"}
			return g.print(map[string]any{"dir": target, "files": files, "steps": steps, "next": next},
				fmt.Sprintf("Created %s (%d files).\n\nNext:\n  %s", target, len(files), strings.Join(next, "\n  ")))
		},
	}
	c.Flags().StringVar(&f.module, "module", "", "Go module path (default example.com/NAME)")
	c.Flags().StringVar(&f.weftReplace, "weft-replace", "", "path to a local weft checkout to use via replace directives (for developing weft itself)")
	c.Flags().StringVar(&f.weftVersion, "weft-version", "", "weft version to depend on (default: this CLI's version, or the latest release for a local build)")
	c.Flags().BoolVar(&f.noGen, "no-gen", false, "only write files; skip tool install, code generation and build")
	return c
}

// planService validates name and works out what to scaffold and where:
// ./name, which must be absent or empty, depending on weft either through a
// local checkout (--weft-replace) or a released version.
func planService(name string, f newFlags) (serviceData, string, error) {
	if !nameRE.MatchString(name) {
		return serviceData{}, "", fmt.Errorf("invalid name %q: use lower-case letters, digits and hyphens, starting with a letter", name)
	}
	d := serviceData{
		Name:     name,
		Module:   f.module,
		ProtoPkg: strings.ReplaceAll(name, "-", "_"),
		GoPkg:    strings.ReplaceAll(name, "-", ""),
		Service:  camel(name),
	}
	if d.Module == "" {
		d.Module = "example.com/" + name
	}
	target, err := filepath.Abs(name)
	if err != nil {
		return serviceData{}, "", err
	}
	if entries, err := os.ReadDir(target); err == nil && len(entries) > 0 {
		return serviceData{}, "", fmt.Errorf("%s already exists and is not empty", target)
	}
	if f.weftReplace != "" {
		err = d.replaceWeft(target, f.weftReplace)
	} else {
		d.WeftVersion, err = resolveWeftVersion(f.weftVersion)
	}
	return d, target, err
}

// replaceWeft makes the service at target use the weft checkout at
// checkout through replace directives. It fails if checkout is not weft.
func (d *serviceData) replaceWeft(target, checkout string) error {
	root, err := filepath.Abs(checkout)
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(filepath.Join(root, "go.mod")); err != nil || !bytes.Contains(b, []byte("module "+weftModule+"\n")) {
		return fmt.Errorf("--weft-replace %s is not a weft checkout (no go.mod for %s)", checkout, weftModule)
	}
	d.WeftReplace = relPath(target, root)
	// With -modfile, relative replace paths resolve from the module root
	// (the service directory), not from tools/.
	d.ToolsWeftReplace = d.WeftReplace
	d.WeftVersion = "v0.0.0"
	return nil
}

// namedStep is one setup step of `weft new`.
type namedStep struct {
	name string
	fn   func() error
}

// setupSteps are the steps that make the rendered service at target build:
// install the code-generation tools, generate, tidy and build.
func setupSteps(g *globals, target string, d serviceData) []namedStep {
	stream := !g.json
	return []namedStep{
		{"install tools", func() error {
			if _, err := run(target, stream, "go", "get", "-modfile=tools/buf.mod", "-tool",
				"github.com/bufbuild/buf/cmd/buf@latest"); err != nil {
				return err
			}
			_, err := run(target, stream, "go", "get", "-modfile=tools/go.mod", "-tool",
				"google.golang.org/protobuf/cmd/protoc-gen-go@latest",
				"google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest",
				weftModule+"/cmd/protoc-gen-weft-http@"+d.WeftVersion)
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
	}
}

// runSteps runs steps in order, stopping at the first failure, and returns
// the status of each step run. On failure the last status is "fail" and the
// error names the step.
func runSteps(g *globals, steps []namedStep) ([]step, error) {
	var out []step
	for _, s := range steps {
		g.progressf("==> %s\n", s.name)
		start := time.Now()
		err := s.fn()
		st := step{Name: s.name, Status: "pass", DurationMS: time.Since(start).Milliseconds()}
		if err != nil {
			st.Status, st.Note = "fail", err.Error()
			return append(out, st), fmt.Errorf("%s failed: %w", s.name, err)
		}
		out = append(out, st)
	}
	return out, nil
}
