package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// newFlags are the options of `weft new`.
type newFlags struct {
	module, weftReplace, weftVersion string
	with                             []string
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

--with adds infrastructure, wired in main.go with its config in service.yaml
and used by the example handler:
  postgres  pgx pool, goose migrations (db/migrations), sqlc queries (db/queries -> gen/db)
  nats      pubsub on NATS JetStream (or kafka: pubsub on Kafka); with postgres
            events go through the transactional outbox
  redis     tiered cache: otter in process, Redis or Valkey shared
` + "`weft dev up`" + ` starts local containers for them.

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
				if err != nil {
					return g.stepsFailed(map[string]any{"dir": target, "files": files}, steps, err)
				}
			}
			next := []string{"cd " + d.Name, "go run ./cmd/" + d.Name, "curl localhost:8080/v1/hello/Ada", "weft check"}
			if len(d.With.Containers()) > 0 {
				next = slices.Insert(next, 1, "weft dev up   # local "+strings.Join(d.With.Containers(), ", "))
			}
			return g.print(map[string]any{"dir": target, "files": files, "steps": steps, "next": next},
				fmt.Sprintf("Created %s (%d files).\n\nNext:\n  %s", target, len(files), strings.Join(next, "\n  ")))
		},
	}
	c.Flags().StringVar(&f.module, "module", "", "Go module path (default example.com/NAME)")
	c.Flags().StringVar(&f.weftReplace, "weft-replace", "", "path to a local weft checkout to use via replace directives (for developing weft itself)")
	c.Flags().StringVar(&f.weftVersion, "weft-version", "", "weft version to depend on (default: this CLI's version, or the latest release for a local build)")
	c.Flags().StringSliceVar(&f.with, "with", nil, "infrastructure to add: "+strings.Join(featureNames, ", ")+" (comma-separated)")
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
	with, err := parseFeatures(f.with)
	if err != nil {
		return serviceData{}, "", err
	}
	d := serviceData{
		With:     with,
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
	// Relative paths must be computed between the real directories: with a
	// symlink in either path (macOS's /var is /private/var), the go command
	// would resolve them from somewhere else.
	d.WeftReplace = relPath(realPath(target), realPath(root))
	// With -modfile, relative replace paths resolve from the module root
	// (the service directory), not from tools/.
	d.ToolsWeftReplace = d.WeftReplace
	d.WeftVersion = "v0.0.0"
	return nil
}

// realPath returns p absolute with symbolic links resolved; a path that
// does not exist yet resolves through its nearest existing parent.
func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs
	}
	return filepath.Join(realPath(parent), filepath.Base(abs))
}

// setupSteps are the steps that make the rendered service at target build:
// install the code-generation tools, generate code, tidy, generate the
// Kubernetes manifests and build.
func setupSteps(g *globals, target string, d serviceData) []namedStep {
	stream := !g.json
	return []namedStep{
		{"install tools", func() error {
			if _, err := run(target, stream, "go", "get", "-modfile=tools/buf.mod", "-tool",
				"github.com/bufbuild/buf/cmd/buf@latest"); err != nil {
				return err
			}
			if _, err := run(target, stream, "go", "get", "-modfile=tools/go.mod", "-tool",
				"google.golang.org/protobuf/cmd/protoc-gen-go@latest",
				"google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest",
				weftModule+"/cmd/protoc-gen-weft-http@"+d.WeftVersion); err != nil {
				return err
			}
			if !d.With.Postgres {
				return nil
			}
			_, err := run(target, stream, "go", "get", "-modfile=tools/sqlc.mod", "-tool",
				"github.com/sqlc-dev/sqlc/cmd/sqlc@"+sqlcVersion)
			return err
		}},
		{"generate code", func() error { _, err := generateCode(target, stream, ""); return err }},
		{"go mod tidy", func() error {
			// tools/go.mod is maintained by `go get -tool`; tidying it would
			// also scan the service's packages.
			_, err := run(target, stream, "go", "mod", "tidy")
			return err
		}},
		// Manifests come from the service's own config, so the service
		// must build first.
		{"generate manifests", func() error { _, err := generateManifests(target, ""); return err }},
		{"go build", func() error { _, err := run(target, stream, "go", "build", "./..."); return err }},
	}
}
