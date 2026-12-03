package main

import (
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	lgtmImage     = "grafana/otel-lgtm:0.41.2"
	lgtmContainer = "weft-lgtm"
)

type devOpts struct {
	runtime   string
	image     string
	wait      time.Duration
	toxiproxy bool // also start Toxiproxy in front of the infrastructure
}

type devStatus struct {
	Container string `json:"container"`
	Image     string `json:"image"`
	State     string `json:"state"` // running, stopped, absent
	Grafana   string `json:"grafana,omitempty"`
	OTLPGRPC  string `json:"otlp_grpc,omitempty"`
	OTLPHTTP  string `json:"otlp_http,omitempty"`
	// Deps are the containers for the service's infrastructure
	// (postgres, nats, kafka, redis), found from its go.mod.
	Deps []depStatus `json:"deps,omitempty"`
	// Toxiproxy is the fault-injection proxy, when it was asked for.
	Toxiproxy string `json:"toxiproxy,omitempty"`
}

// devCmd is `weft dev` and its subcommands; --runtime, --image and --wait
// apply to all of them.
func devCmd(g *globals) *cobra.Command {
	o := &devOpts{}
	c := &cobra.Command{
		Use:   "dev",
		Short: "Run a local telemetry stack, the service's infrastructure and the service",
		Long: `Local development with telemetry. Uses the grafana/otel-lgtm image: one
container with an OpenTelemetry Collector, Prometheus, Tempo, Loki, Pyroscope
and Grafana. Needs Docker or Podman.

In a service that uses weft/data/postgres, weft/pubsub/nats, weft/pubsub/kafka
or weft/cache/redis, it also starts Postgres, NATS, Kafka or Valkey on their
usual ports, where the service's default config expects them.

  weft dev up       start the stack (Grafana on :3000, OTLP on :4317 and :4318)
                    and the service's infrastructure
  weft dev run      start the stack, then go run the service with telemetry on;
                    --watch rebuilds and restarts it when files change
  weft dev fault    inject network faults (with up or run --toxiproxy)
  weft dev status   show whether the stack is running
  weft dev down     remove the stack's container`,
	}
	c.PersistentFlags().StringVar(&o.runtime, "runtime", "", "container runtime: docker or podman (default: whichever is installed)")
	c.PersistentFlags().StringVar(&o.image, "image", lgtmImage, "telemetry stack image")
	c.PersistentFlags().DurationVar(&o.wait, "wait", 2*time.Minute, "how long to wait for the stack to become ready")
	c.AddCommand(devUpCmd(g, o), devStatusCmd(g, o), devDownCmd(g, o), devRunCmd(g, o), devFaultCmd(g))
	return c
}

func devUpCmd(g *globals, o *devOpts) *cobra.Command {
	c := &cobra.Command{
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
	c.Flags().BoolVar(&o.toxiproxy, "toxiproxy", false, "also start Toxiproxy, a proxy per dependency for `weft dev fault`")
	return c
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
			for _, d := range serviceDeps(".") {
				st.Deps = append(st.Deps, depState(rt, d))
			}
			if state := containerState(rt, toxiproxyContainer); state != "absent" {
				st.Toxiproxy = state
			}
			return g.print(st, humanDev(st))
		},
	}
}

func devDownCmd(g *globals, o *devOpts) *cobra.Command {
	return &cobra.Command{
		Use:   "down",
		Short: "Stop and remove the telemetry stack's and infrastructure containers (their data is discarded)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rt, err := containerRuntime(o.runtime)
			if err != nil {
				return err
			}
			removed, err := removeContainers(rt, append([]string{lgtmContainer, toxiproxyContainer}, depContainers()...))
			if err != nil {
				return err
			}
			_, _ = run(".", false, rt, "network", "rm", devNetwork) // absent or in use by others: keep it
			msg := "nothing to remove"
			if len(removed) > 0 {
				msg = "removed " + strings.Join(removed, ", ")
			}
			return g.print(map[string]any{"removed": removed}, msg)
		},
	}
}
