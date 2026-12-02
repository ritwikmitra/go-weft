package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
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

	c.AddCommand(&cobra.Command{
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
	})
	c.AddCommand(&cobra.Command{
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
	})
	c.AddCommand(&cobra.Command{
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
	})
	var cmdDir string
	runCmd := &cobra.Command{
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
				if main, err = findMain(); err != nil {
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
	runCmd.Flags().StringVar(&cmdDir, "cmd", "", "service main package (default: the only directory under ./cmd)")
	c.AddCommand(runCmd)
	return c
}

// containerRuntime picks docker or podman and checks its daemon answers.
func containerRuntime(want string) (string, error) {
	candidates := []string{"docker", "podman"}
	if want != "" {
		candidates = []string{want}
	}
	for _, rt := range candidates {
		if _, err := exec.LookPath(rt); err != nil {
			continue
		}
		if out, err := exec.Command(rt, "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil { //nolint:gosec // rt is docker or podman
			return "", fmt.Errorf("%s is installed but not running (WEFT1403): %s", rt, firstLine(string(out)))
		}
		return rt, nil
	}
	return "", fmt.Errorf("no container runtime found: install Docker or Podman (WEFT1403)")
}

func devState(rt, image string) devStatus {
	st := devStatus{Container: lgtmContainer, Image: image, State: "absent"}
	out, err := exec.Command(rt, "inspect", "--format", "{{.State.Running}} {{.Config.Image}}", lgtmContainer).Output() //nolint:gosec // fixed arguments
	if err != nil {
		return st
	}
	running, img, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	st.Image = img
	st.State = "stopped"
	if running == "true" {
		st.State = "running"
		st.Grafana, st.OTLPGRPC, st.OTLPHTTP = "http://localhost:3000", "localhost:4317", "http://localhost:4318"
	}
	return st
}

func devUp(g *globals, o *devOpts) (devStatus, error) {
	rt, err := containerRuntime(o.runtime)
	if err != nil {
		return devStatus{}, err
	}
	switch st := devState(rt, o.image); st.State {
	case "stopped":
		if _, err := run(".", false, rt, "start", lgtmContainer); err != nil {
			return devStatus{}, err
		}
	case "absent":
		if !g.json {
			fmt.Fprintf(os.Stderr, "==> starting %s (%s)\n", lgtmContainer, o.image)
		}
		if _, err := run(".", !g.json, rt, "run", "-d", "--name", lgtmContainer,
			"-p", "3000:3000", "-p", "4317:4317", "-p", "4318:4318", o.image); err != nil {
			return devStatus{}, fmt.Errorf("%w (WEFT1403)", err)
		}
	}
	if !g.json {
		fmt.Fprintln(os.Stderr, "==> waiting for Grafana")
	}
	if err := waitHTTP("http://localhost:3000/api/health", o.wait); err != nil {
		return devStatus{}, fmt.Errorf("telemetry stack not ready after %s (WEFT1403): %w; see `%s logs %s`", o.wait, err, rt, lgtmContainer)
	}
	return devState(rt, o.image), nil
}

func waitHTTP(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	var last error
	for time.Now().Before(deadline) {
		res, err := client.Get(url)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("status %d", res.StatusCode)
		}
		last = err
		time.Sleep(time.Second)
	}
	return last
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

func humanDev(st devStatus) string {
	if st.State != "running" {
		return fmt.Sprintf("%s: %s", st.Container, st.State)
	}
	return fmt.Sprintf(`%s: running (%s)
  Grafana    %s  (anonymous admin; Explore → Tempo, Loki, Prometheus)
  OTLP gRPC  %s
  OTLP HTTP  %s`, st.Container, st.Image, st.Grafana, st.OTLPGRPC, st.OTLPHTTP)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
