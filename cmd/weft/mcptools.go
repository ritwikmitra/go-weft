package main

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Arguments of the build tools. Dir defaults to where weft mcp runs.
type (
	dirArgs struct {
		Dir string `json:"dir,omitempty" jsonschema:"service directory; default: the directory weft mcp runs in"`
	}
	scaffoldArgs struct {
		Dir    string   `json:"dir,omitempty" jsonschema:"directory to create the service in; default: the directory weft mcp runs in"`
		Name   string   `json:"name" jsonschema:"service name: lower case letters, digits and hyphens"`
		Module string   `json:"module,omitempty" jsonschema:"Go module path; default example.com/<name>"`
		With   []string `json:"with,omitempty" jsonschema:"infrastructure: postgres, nats or kafka, redis, mcp"`
	}
	checkArgs struct {
		Dir  string   `json:"dir,omitempty" jsonschema:"service directory; default: the directory weft mcp runs in"`
		Skip []string `json:"skip,omitempty" jsonschema:"steps to skip: gofmt, vet, gen, test, lint"`
	}
	testArgs struct {
		Dir      string `json:"dir,omitempty" jsonschema:"service directory; default: the directory weft mcp runs in"`
		Packages string `json:"packages,omitempty" jsonschema:"package pattern; default ./..."`
		Run      string `json:"run,omitempty" jsonschema:"only tests matching this regular expression"`
		Bench    string `json:"bench,omitempty" jsonschema:"benchmarks to run (bench tool); default: all"`
	}
	explainArgs struct {
		Code string `json:"code" jsonschema:"error code such as WEFT1301"`
	}
	configArgs struct {
		Dir  string `json:"dir,omitempty" jsonschema:"service directory; default: the directory weft mcp runs in"`
		Mode string `json:"mode,omitempty" jsonschema:"defaults, effective (with service.yaml) or schema; default effective"`
	}
	planArgs struct {
		Dir     string `json:"dir,omitempty" jsonschema:"service directory; default: the directory weft mcp runs in"`
		Repo    string `json:"repo,omitempty" jsonschema:"image repository; default $KO_DOCKER_REPO"`
		Context string `json:"context,omitempty" jsonschema:"kubeconfig context; default: the current one"`
	}
)

// registerBuildTools adds the tools that run weft and go commands.
func (s *mcpServer) registerBuildTools() {
	addTool(s, &sdk.Tool{Name: "scaffold", Description: "Create a new weft service (weft new): proto API, HTTP and gRPC, config, tests, AGENTS.md; optional infrastructure."},
		func(ctx context.Context, a scaffoldArgs) (any, error) {
			args := []string{"new"}
			if a.Module != "" {
				args = append(args, "--module="+a.Module)
			}
			if len(a.With) > 0 {
				args = append(args, "--with="+strings.Join(a.With, ","))
			}
			return s.weft(ctx, dirOr(a.Dir), append(args, "--", a.Name)...)
		})
	addTool(s, &sdk.Tool{Name: "gen", Description: "Regenerate gen/ (protos, SQL) and deploy/gen/ (Kubernetes manifests) after changing a .proto, db/queries, mesh: or deploy:."},
		func(ctx context.Context, a dirArgs) (any, error) { return s.weft(ctx, dirOr(a.Dir), "gen") })
	addTool(s, &sdk.Tool{Name: "check", Description: "Verify a service: gofmt, go vet, generated code up to date, tests, lint. ok:true means the change is done; findings carry WEFT codes."},
		func(ctx context.Context, a checkArgs) (any, error) {
			args := []string{"check"}
			if len(a.Skip) > 0 {
				args = append(args, "--skip="+strings.Join(a.Skip, ","))
			}
			return s.weft(ctx, dirOr(a.Dir), args...)
		})
	addTool(s, &sdk.Tool{Name: "test", Description: "Run Go tests (go test) and return the result and the end of the output."},
		func(ctx context.Context, a testArgs) (any, error) {
			if err := checkPackages(a.Packages); err != nil {
				return nil, err
			}
			return goCommand(ctx, dirOr(a.Dir), "test", "-run", cmp.Or(a.Run, "."), "-count=1", "--", cmp.Or(a.Packages, "./..."))
		})
	addTool(s, &sdk.Tool{Name: "bench", Description: "Run Go benchmarks with allocation counts (go test -bench -benchmem)."},
		func(ctx context.Context, a testArgs) (any, error) {
			if err := checkPackages(a.Packages); err != nil {
				return nil, err
			}
			return goCommand(ctx, dirOr(a.Dir), "test", "-run", "^$", "-bench", cmp.Or(a.Bench, "."), "-benchmem", "--", cmp.Or(a.Packages, "./..."))
		})
	addTool(s, &sdk.Tool{Name: "explain", Description: "Explain a WEFT error code: what causes it and how to fix it.", Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, a explainArgs) (any, error) {
			return s.weft(ctx, ".", "explain", "--", a.Code)
		})
	addTool(s, &sdk.Tool{Name: "config", Description: "Show a service's config: every key with its default, the effective values, or the JSON Schema.", Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, a configArgs) (any, error) {
			mode := cmp.Or(a.Mode, "effective")
			if !slices.Contains([]string{"defaults", "effective", "schema"}, mode) {
				return nil, fmt.Errorf("mode %q: want defaults, effective or schema", mode)
			}
			return s.weft(ctx, dirOr(a.Dir), "config", "--", mode)
		})
	addTool(s, &sdk.Tool{Name: "deploy_plan", Description: "Plan a deploy (weft deploy plan): build and push the image, diff against the cluster, return a digest. It changes nothing in the cluster; a person reviews the diff and applies it with weft deploy apply --approve <digest>."},
		func(ctx context.Context, a planArgs) (any, error) {
			args := []string{"deploy", "plan"}
			if a.Repo != "" {
				args = append(args, "--repo="+a.Repo)
			}
			if a.Context != "" {
				args = append(args, "--context="+a.Context)
			}
			return s.weft(ctx, dirOr(a.Dir), args...)
		})
	addTool(s, &sdk.Tool{Name: "platform_status", Description: "Show which cluster platform components (Gateway API, Istio, gateway, KEDA, Argo) are installed and ready.", Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, a planArgs) (any, error) {
			args := []string{"platform", "status"}
			if a.Context != "" {
				args = append(args, "--context="+a.Context)
			}
			return s.weft(ctx, ".", args...)
		})
}

// goOutput is the result of a go command run for an agent.
type goOutput struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"` // the last 200 lines
}

// goCommand runs go with args in dir. A failing command is reported in
// OK and Output, and as an error so the call shows as failed.
func goCommand(ctx context.Context, dir string, args ...string) (any, error) {
	if err := checkToolDir(dir); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // go with tool arguments
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	res := goOutput{OK: err == nil, Output: lastLines(string(out), 200)}
	if err != nil {
		return res, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return res, nil
}

// dirOr returns dir made absolute, or "." when it is empty.
func dirOr(dir string) string {
	if dir == "" {
		return "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}
