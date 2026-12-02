package main

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// Pinned platform versions. Istio 1.32 is built against Gateway API v1.6,
// and from 1.32.0 meshConfig.defaultHttpRetryPolicy also applies to
// waypoints, which is how mesh retries are turned off.
const (
	istioVersion      = "1.32.1"
	gatewayAPIVersion = "v1.6.3"
	istioCharts       = "https://blob.istio.io/istio-release/charts"
	istioNamespace    = "istio-system"
)

// platformOpts are the flags shared by `weft platform` subcommands.
type platformOpts struct {
	context     string
	istio       string
	gatewayAPI  string
	serviceType string
	timeout     time.Duration
	dryRun      bool
	with        []string // add-ons (platform_addons.go)
	nodeArch    string   // nodes' CPU architecture, for the rollouts plugin
}

// kubectl returns a kubectl command against the selected context.
func (o *platformOpts) kubectl(args ...string) command {
	if o.context != "" {
		args = append([]string{"--context", o.context}, args...)
	}
	return command{Args: append([]string{"kubectl"}, args...)}
}

// helmChart is a chart release that `weft platform install` manages.
type helmChart struct {
	Release, Chart, Repo, Version, Namespace string
}

// istioChart is the Istio chart at --istio-version, released into
// istio-system.
func (o *platformOpts) istioChart(release, chart string) helmChart {
	return helmChart{Release: release, Chart: chart, Repo: istioCharts, Version: o.istio, Namespace: istioNamespace}
}

// helmInstall returns an idempotent `helm upgrade --install` of c with the
// given values that waits until the release is ready.
func (o *platformOpts) helmInstall(c helmChart, values ...string) command {
	args := []string{"helm", "upgrade", "--install", c.Release, c.Chart, "--repo", c.Repo, "--version", c.Version,
		"--namespace", c.Namespace, "--create-namespace", "--wait", "--timeout", o.timeout.String()}
	if o.context != "" {
		args = append(args, "--kube-context", o.context)
	}
	return command{Args: append(args, values...)}
}

// platformStep is one named install step: commands run in order.
type platformStep struct {
	Name     string    `json:"name"`
	Commands []command `json:"commands"`
}

// installPlan returns the steps of `weft platform install`. Every step is
// safe to repeat.
func (o *platformOpts) installPlan() []platformStep {
	return append([]platformStep{
		{"gateway api crds", []command{o.kubectl("apply", "--server-side", "-f",
			"https://github.com/kubernetes-sigs/gateway-api/releases/download/"+o.gatewayAPI+"/standard-install.yaml")}},
		{"istio base", []command{o.helmInstall(o.istioChart("istio-base", "base"))}},
		// The application owns retries (resilience package); a mesh retry on
		// top would multiply them, so the mesh default is no retries.
		{"istiod", []command{o.helmInstall(o.istioChart("istiod", "istiod"), "--set", "profile=ambient",
			"--set-json", `meshConfig={"defaultHttpRetryPolicy":{"attempts":0}}`)}},
		{"istio cni", []command{o.helmInstall(o.istioChart("istio-cni", "cni"), "--set", "profile=ambient")}},
		{"ztunnel", []command{o.helmInstall(o.istioChart("ztunnel", "ztunnel"))}},
		{"ingress gateway", []command{
			{Args: o.kubectl("apply", "-f", "-").Args, Stdin: o.gatewayManifest()},
			o.kubectl("wait", "--for=condition=Programmed", "gateway/"+gatewayName, "-n", gatewayNamespace, "--timeout", o.timeout.String()),
		}},
	}, o.addonSteps()...)
}

// gatewayManifest is the shared ingress gateway that services attach their
// HTTPRoutes to (mesh.gateway.hosts).
func (o *platformOpts) gatewayManifest() string {
	return `apiVersion: v1
kind: Namespace
metadata:
  name: ` + gatewayNamespace + `
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: ` + gatewayName + `
  namespace: ` + gatewayNamespace + `
  annotations:
    networking.istio.io/service-type: ` + o.serviceType + `
spec:
  gatewayClassName: istio
  listeners:
    - name: http
      port: 80
      protocol: HTTP
      allowedRoutes:
        namespaces:
          from: All
`
}

// checkCluster reports a missing kubectl or helm (WEFT1701) or an
// unreachable cluster (WEFT1702).
func (o *platformOpts) checkCluster() error {
	for _, tool := range []string{"kubectl", "helm"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s not found on PATH (WEFT1701)", tool)
		}
	}
	if _, err := execute(o.kubectl("cluster-info", "--request-timeout", "10s")); err != nil {
		return fmt.Errorf("no Kubernetes cluster reachable (WEFT1702): %w", err)
	}
	return nil
}

// platformCmd is `weft platform` and its subcommands.
func platformCmd(g *globals) *cobra.Command {
	o := &platformOpts{}
	c := &cobra.Command{
		Use:   "platform",
		Short: "Set up the cluster platform: Istio ambient mesh, Gateway API and the ingress gateway",
		Long: `Installs what weft services expect in a Kubernetes cluster, with kubectl and helm:

  weft platform install   Gateway API CRDs, Istio ambient (mesh retries off), ingress gateway;
                          --with keda,rollouts,argocd adds what deploy/gen/app may need
  weft platform status    what is installed and whether it is ready

Each service's own resources (namespace, policies, waypoint, routes, workload,
autoscaler) are generated by weft gen into deploy/gen/ and applied with
weft deploy.`,
	}
	c.PersistentFlags().StringVar(&o.context, "context", "", "kubeconfig context (default: the current context)")
	c.AddCommand(platformInstallCmd(g, o), platformStatusCmd(g, o))
	return c
}

// platformInstallCmd is `weft platform install`: the install plan, or with
// --dry-run only its commands.
func platformInstallCmd(g *globals, o *platformOpts) *cobra.Command {
	c := &cobra.Command{
		Use:   "install",
		Short: "Install Gateway API CRDs, Istio ambient and the weft ingress gateway (safe to repeat)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := checkAddons(o.with); err != nil {
				return err
			}
			if slices.Contains(o.with, "rollouts") && !o.dryRun {
				o.detectNodeArch()
			}
			plan := o.installPlan()
			if o.dryRun {
				return g.print(map[string]any{"dry_run": true, "steps": plan}, humanPlan(plan))
			}
			steps, err := runSteps(g, append([]namedStep{{"check cluster", o.checkCluster}}, platformSteps(g, plan)...))
			if err != nil {
				return g.stepsFailed(map[string]any{}, steps, err)
			}
			return g.print(map[string]any{"steps": steps, "istio": o.istio, "gateway_api": o.gatewayAPI, "addons": o.with},
				fmt.Sprintf("Installed Istio %s (ambient) and Gateway API %s. Next: weft gen, then weft deploy plan", o.istio, o.gatewayAPI))
		},
	}
	c.Flags().StringVar(&o.istio, "istio-version", istioVersion, "Istio chart version")
	c.Flags().StringVar(&o.gatewayAPI, "gateway-api-version", gatewayAPIVersion, "Gateway API release")
	c.Flags().StringVar(&o.serviceType, "gateway-service-type", "LoadBalancer", "Kubernetes Service type of the ingress gateway: LoadBalancer, NodePort or ClusterIP")
	c.Flags().DurationVar(&o.timeout, "timeout", 5*time.Minute, "how long each step may wait for readiness")
	c.Flags().BoolVar(&o.dryRun, "dry-run", false, "print the commands without running them")
	c.Flags().StringSliceVar(&o.with, "with", nil, "add-ons: keda (queue autoscaling), rollouts (canaries), argocd (GitOps)")
	return c
}

// platformSteps turns the plan into runnable steps; a failure is WEFT1703.
func platformSteps(g *globals, plan []platformStep) []namedStep {
	var steps []namedStep
	for _, s := range plan {
		steps = append(steps, namedStep{s.Name, func() error {
			for _, c := range s.Commands {
				g.progressf("    %s\n", c)
				if _, err := execute(c); err != nil {
					return fmt.Errorf("WEFT1703: %w", err)
				}
			}
			return nil
		}})
	}
	return steps
}

// humanPlan lists each step's commands for --dry-run.
func humanPlan(plan []platformStep) string {
	var b strings.Builder
	for _, s := range plan {
		fmt.Fprintf(&b, "# %s\n", s.Name)
		for _, c := range s.Commands {
			b.WriteString(c.String())
			if c.Stdin != "" {
				b.WriteString(" <<'EOF'\n" + c.Stdin + "EOF")
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}
