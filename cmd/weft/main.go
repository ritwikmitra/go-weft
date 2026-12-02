// Command weft is the weft framework CLI: scaffold services, generate code,
// check everything, and explain error codes. Every command accepts --json
// and never prompts, so AI agents can drive it as easily as people.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/spf13/cobra"
)

// cliVersion is the module version this binary was built from: "v0.1.0"
// after `go install .../cmd/weft@v0.1.0`, "(devel)" for a local build.
func cliVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

// step is the outcome of one step of a multi-step command (weft new,
// weft check).
type step struct {
	Name       string `json:"name"`
	Status     string `json:"status"` // pass | fail | skip
	DurationMS int64  `json:"duration_ms"`
	Note       string `json:"note,omitempty"`
}

type globals struct {
	json bool
	dir  string
}

// main runs the weft CLI and exits with its status.
func main() {
	g := &globals{}
	root := &cobra.Command{
		Use:           "weft",
		Short:         "Build, check and run weft services",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			// Check and build each service on its own, as CI does, and
			// because `go tool -modfile` does not work in workspace mode.
			if err := os.Setenv("GOWORK", "off"); err != nil {
				return err
			}
			if g.dir != "" {
				return os.Chdir(g.dir)
			}
			return nil
		},
	}
	root.PersistentFlags().BoolVar(&g.json, "json", false, "write machine-readable JSON to stdout")
	root.PersistentFlags().StringVarP(&g.dir, "dir", "C", "", "run as if started in this directory")
	root.AddCommand(newCmd(g), genCmd(g), checkCmd(g), explainCmd(g), configCmd(g), devCmd(g), platformCmd(g), deployCmd(g), pgoCmd(g), mcpCmd(g), &cobra.Command{
		Use:   "version",
		Short: "Print the CLI version",
		RunE: func(*cobra.Command, []string) error {
			return g.print(map[string]string{"version": cliVersion()}, "weft "+cliVersion())
		},
	})
	if err := root.Execute(); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			os.Exit(int(exit))
		}
		if g.json {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, "weft:", err)
		}
		os.Exit(1)
	}
}

// exitError makes the process exit with a status after output has been written.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// progressf writes a human-readable progress line to stderr. With --json
// it writes nothing, so the output stays one JSON document.
func (g *globals) progressf(format string, args ...any) {
	if !g.json {
		fmt.Fprintf(os.Stderr, format, args...)
	}
}

// print writes v as JSON with --json, otherwise the human text.
func (g *globals) print(v any, human string) error {
	if g.json {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	fmt.Println(human)
	return nil
}

// namedStep is one step of a multi-step command (weft new, weft platform install).
type namedStep struct {
	name string
	fn   func() error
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

// stepsFailed reports a failed runSteps: with --json it prints out plus the
// steps and the error, then exits with status 1; otherwise it returns err
// for main to print.
func (g *globals) stepsFailed(out map[string]any, steps []step, err error) error {
	if !g.json {
		return err
	}
	out["steps"], out["error"] = steps, err.Error()
	_ = g.print(out, "")
	return exitError(1)
}
