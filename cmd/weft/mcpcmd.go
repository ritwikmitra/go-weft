package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

// mcpInstructions tell agents how to use the weft tools safely.
const mcpInstructions = `Tools for building and operating weft services.
After every change run check; fix WEFT findings with explain.
Change protos or db/queries, then gen. Read traces, logs and slo_status to see
how the running service behaves (weft dev run starts it with telemetry).
deploy_plan only plans: show the diff to a person, who applies it with
weft deploy apply --approve <digest>. Never try to apply or bypass this.`

// mcpServer holds what the weft MCP tools need.
type mcpServer struct {
	srv     *sdk.Server
	exe     string // this weft binary, run for each CLI-backed tool
	grafana string // Grafana base URL for traces, logs and metrics
	audit   *auditLog
	http    *http.Client
}

// mcpCmd is `weft mcp`: an MCP server on stdin and stdout.
func mcpCmd(g *globals) *cobra.Command {
	var grafana, audit string
	c := &cobra.Command{
		Use:   "mcp",
		Short: "Serve weft's tools to AI agents over the Model Context Protocol (stdio)",
		Long: `Runs an MCP server on stdin/stdout with tools to scaffold, generate, check,
test and benchmark services, explain error codes, read config, query traces,
logs and SLO metrics, and plan deploys. Every call is appended to an audit log.
There is no apply tool: a person applies deploy plans.

  claude mcp add weft -- weft mcp`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			s := &mcpServer{exe: exe, grafana: strings.TrimSuffix(grafana, "/"), audit: &auditLog{path: audit},
				http: &http.Client{Timeout: 30 * time.Second},
				srv:  sdk.NewServer(&sdk.Implementation{Name: "weft", Version: cliVersion()}, &sdk.ServerOptions{Instructions: mcpInstructions})}
			s.registerBuildTools()
			s.registerObserveTools()
			return s.srv.Run(cmd.Context(), &sdk.StdioTransport{})
		},
	}
	c.Flags().StringVar(&grafana, "grafana", "http://localhost:3000", "Grafana whose Tempo, Loki and Prometheus data sources the traces, logs and slo_status tools query")
	c.Flags().StringVar(&audit, "audit-log", defaultAuditPath(), "file every tool call is appended to (JSON lines)")
	return c
}

// addTool registers a tool whose calls are audited. fn's result is
// returned as JSON; its error becomes a tool error the agent can read.
func addTool[In any](s *mcpServer, t *sdk.Tool, fn func(context.Context, In) (any, error)) {
	sdk.AddTool(s.srv, t, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
		start := time.Now()
		out, err := fn(ctx, in)
		e := auditEntry{Time: start.UTC(), Tool: t.Name, Arguments: in, OK: err == nil, DurationMS: time.Since(start).Milliseconds()}
		if err != nil {
			e.Error = err.Error()
		}
		if aerr := s.audit.record(e); aerr != nil {
			err = errors.Join(err, fmt.Errorf("writing the audit log %s: %w", s.audit.path, aerr))
		}
		return toolResult(out, err), nil, nil
	})
}

// toolResult renders a tool's output and error for the agent: the output
// as JSON text (and structured content when it is an object), with
// IsError set when err is not nil.
func toolResult(out any, err error) *sdk.CallToolResult {
	res := &sdk.CallToolResult{IsError: err != nil}
	var text []string
	if out != nil {
		b, merr := json.MarshalIndent(out, "", "  ")
		if merr != nil {
			b = []byte(fmt.Sprint(out))
		}
		text = append(text, string(b))
		if bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
			res.StructuredContent = json.RawMessage(b)
		}
	}
	if err != nil {
		text = append(text, "error: "+err.Error())
	}
	res.Content = []sdk.Content{&sdk.TextContent{Text: strings.Join(text, "\n")}}
	return res
}

// weft runs this weft binary with --json in dir and returns its JSON
// output. A command that fails after printing JSON returns that JSON too,
// so the agent sees the findings.
func (s *mcpServer) weft(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
	if err := checkToolDir(dir); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.exe, append([]string{"-C", dir, "--json"}, args...)...) //nolint:gosec // this binary
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := json.RawMessage(bytes.TrimSpace(stdout.Bytes()))
	if !json.Valid(out) {
		out = nil
	}
	if err != nil {
		return out, fmt.Errorf("weft %s: %w %s", strings.Join(args, " "), err, lastLines(stderr.String(), 20))
	}
	return out, nil
}

// lastLines returns at most n trailing lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}
