package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const (
	lgtmImage     = "grafana/otel-lgtm:0.41.2"
	lgtmContainer = "weft-lgtm"
)

type devOpts struct {
	runtime string
	image   string
	wait    time.Duration
}

type devStatus struct {
	Container string `json:"container"`
	Image     string `json:"image"`
	State     string `json:"state"` // running, stopped, absent
	Grafana   string `json:"grafana,omitempty"`
	OTLPGRPC  string `json:"otlp_grpc,omitempty"`
	OTLPHTTP  string `json:"otlp_http,omitempty"`
}

// devCmd is `weft dev` and its subcommands; --runtime, --image and --wait
// apply to all of them.
func devCmd(g *globals) *cobra.Command {
	o := &devOpts{}
	c := &cobra.Command{
		Use:   "dev",
		Short: "Run a local telemetry stack (Grafana, Prometheus, Tempo, Loki, Pyroscope) and the service",
		Long: `Local development with telemetry. Uses the grafana/otel-lgtm image: one
container with an OpenTelemetry Collector, Prometheus, Tempo, Loki, Pyroscope
and Grafana. Needs Docker or Podman.

  weft dev up       start the stack (Grafana on :3000, OTLP on :4317 and :4318)
  weft dev run      start the stack, then go run the service with telemetry on
  weft dev status   show whether the stack is running
  weft dev down     remove the stack's container`,
	}
	c.PersistentFlags().StringVar(&o.runtime, "runtime", "", "container runtime: docker or podman (default: whichever is installed)")
	c.PersistentFlags().StringVar(&o.image, "image", lgtmImage, "telemetry stack image")
	c.PersistentFlags().DurationVar(&o.wait, "wait", 2*time.Minute, "how long to wait for the stack to become ready")
	c.AddCommand(devUpCmd(g, o), devStatusCmd(g, o), devDownCmd(g, o), devRunCmd(g, o))
	return c
}

func devUpCmd(g *globals, o *devOpts) *cobra.Command {
	return &cobra.Command{
		Use:   "up",
		Short: "Start the telemetry stack and wait until Grafana is ready",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, err := devUp(g, o)
			if err != nil {
				return err
			}
			return g.print(st, humanDev(st))
		},
	}
}

func devStatusCmd(g *globals, o *devOpts) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the telemetry stack's state",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rt, err := containerRuntime(o.runtime)
			if err != nil {
				return err
			}
			st := devState(rt, o.image)
			return g.print(st, humanDev(st))
		},
	}
}

func devDownCmd(g *globals, o *devOpts) *cobra.Command {
	return &cobra.Command{
		Use:   "down",
		Short: "Stop and remove the telemetry stack's container (its data is discarded)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rt, err := containerRuntime(o.runtime)
			if err != nil {
				return err
			}
			if devState(rt, o.image).State != "absent" {
				if _, err := run(".", false, rt, "rm", "-f", lgtmContainer); err != nil {
					return err
				}
			}
			st := devStatus{Container: lgtmContainer, Image: o.image, State: "absent"}
			return g.print(st, "weft-lgtm removed")
		},
	}
}

func devRunCmd(g *globals, o *devOpts) *cobra.Command {
	var cmdDir string
	c := &cobra.Command{
		Use:   "run [-- service flags]",
		Short: "Start the stack, then run the service with telemetry exported to it",
		Long: `Starts the stack if needed, then runs ` + "`go run ./cmd/<service>`" + ` with
WEFT_TELEMETRY_ENDPOINT=localhost:4317 and WEFT_TELEMETRY_SAMPLE_RATIO=1, so
every request is traced. Arguments after -- go to the service, for example
` + "`weft dev run -- --set app.log.level=debug`" + `. Stop with Ctrl-C; the stack
keeps running for the next run (` + "`weft dev down`" + ` removes it).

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
			return runService(main, args)
		},
	}
	c.Flags().StringVar(&cmdDir, "cmd", "", "service main package (default: the only directory under ./cmd)")
	return c
}

// runService runs the service in the foreground with telemetry pointed at
// the local stack. Ctrl-C reaches the service directly (same process group);
// weft waits for it to shut down gracefully.
func runService(main string, args []string) error {
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	defer signal.Reset(os.Interrupt, syscall.SIGTERM)
	cmd := exec.CommandContext(context.Background(), "go", append([]string{"run", main}, args...)...) //nolint:gosec // runs the user's own service
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(),
		"WEFT_TELEMETRY_ENDPOINT=localhost:4317",
		"WEFT_TELEMETRY_SAMPLE_RATIO=1",
	)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && !exit.Exited() {
			return nil // stopped by a signal
		}
		return err
	}
	return nil
}
