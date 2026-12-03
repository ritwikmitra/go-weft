package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
)

// telemetryEnv points the service at the local stack and samples every
// trace.
var telemetryEnv = []string{"WEFT_TELEMETRY_ENDPOINT=localhost:4317", "WEFT_TELEMETRY_SAMPLE_RATIO=1"}

// devRunCmd is `weft dev run`: devUp, then the service in the foreground,
// rebuilt on changes with --watch.
func devRunCmd(g *globals, o *devOpts) *cobra.Command {
	var cmdDir string
	var watch bool
	c := &cobra.Command{
		Use:   "run [-- service flags]",
		Short: "Start the stack, then run the service with telemetry exported to it",
		Long: `Starts the stack if needed, then runs ` + "`go run ./cmd/<service>`" + ` with
WEFT_TELEMETRY_ENDPOINT=localhost:4317 and WEFT_TELEMETRY_SAMPLE_RATIO=1, so
every request is traced. Arguments after -- go to the service, for example
` + "`weft dev run -- --set app.log.level=debug`" + `. Stop with Ctrl-C; the stack
keeps running for the next run (` + "`weft dev down`" + ` removes it).

--watch rebuilds and restarts the service when a .go, .proto, .sql or .yaml
file changes, running ` + "`weft gen`" + ` first so proto and query changes
regenerate gen/. It uses air, installed into tools/air.mod on first use.

--toxiproxy starts Toxiproxy and connects the service to Postgres, NATS and
Redis through it, so ` + "`weft dev fault`" + ` can slow or cut those connections.

With --json the stack status is printed as one JSON line before the
service's own output.`,
		RunE: func(_ *cobra.Command, args []string) error {
			main := "./" + filepath.ToSlash(filepath.Clean(cmdDir))
			if cmdDir == "" {
				var err error
				if main, err = findMain("."); err != nil {
					return err
				}
			}
			st, err := devUp(g, o)
			if err != nil {
				return err
			}
			if err := g.print(st, humanDev(st)); err != nil {
				return err
			}
			env, err := o.serviceEnv()
			if err != nil {
				return err
			}
			svc := serviceRun{main: main, args: args, env: env}
			if watch {
				return svc.watch(g)
			}
			return svc.foreground(append([]string{"go", "run", main}, args...))
		},
	}
	c.Flags().StringVar(&cmdDir, "cmd", "", "service main package (default: the only directory under ./cmd)")
	c.Flags().BoolVar(&watch, "watch", false, "rebuild and restart the service when its files change (hot reload with air)")
	c.Flags().BoolVar(&o.toxiproxy, "toxiproxy", false, "route the service's Postgres, NATS and Redis connections through Toxiproxy")
	return c
}

// serviceEnv is the environment the service runs with: telemetry to the
// local stack and, with Toxiproxy, dependency URLs on the proxies.
func (o *devOpts) serviceEnv() ([]string, error) {
	env := append(os.Environ(), telemetryEnv...)
	if !o.toxiproxy {
		return env, nil
	}
	spec, err := readServiceSpec(".")
	if err != nil {
		return nil, err
	}
	proxied, err := proxiedEnv(spec, serviceDeps("."))
	return append(env, proxied...), err
}

// serviceRun is how `weft dev run` runs the service: its main package,
// the arguments after --, and the environment.
type serviceRun struct {
	main      string
	args, env []string
}

// foreground runs argv in the foreground with the run's environment.
// Ctrl-C reaches the process directly (same process group); weft waits
// for it to shut down gracefully.
func (r serviceRun) foreground(argv []string) error {
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	defer signal.Reset(os.Interrupt, syscall.SIGTERM)
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...) //nolint:gosec // runs the user's own service
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = r.env
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && !exit.Exited() {
			return nil // stopped by a signal
		}
		return err
	}
	return nil
}
