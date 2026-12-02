package main

import (
	"fmt"
	"slices"
	"strings"
)

// Pinned add-on versions for `weft platform install --with`.
const (
	kedaVersion          = "2.21.1"  // kedacore/keda chart and app
	rolloutsChartVersion = "2.43.12" // argo-rollouts chart (Argo Rollouts v1.10)
	gatewayPluginVersion = "v0.18.0" // rollouts-plugin-trafficrouter-gatewayapi
	argocdChartVersion   = "10.20.4" // argo-cd chart
	argoCharts           = "https://argoproj.github.io/argo-helm"
)

// addonNames are the add-ons --with accepts, in install order.
var addonNames = []string{"keda", "rollouts", "argocd"}

// checkAddons reports an add-on name --with does not know (WEFT1703).
func checkAddons(names []string) error {
	for _, n := range names {
		if !slices.Contains(addonNames, n) {
			return fmt.Errorf("--with %q (WEFT1703): choose from %s", n, strings.Join(addonNames, ", "))
		}
	}
	return nil
}

// addonSteps returns an install step for each add-on in --with:
// KEDA (queue autoscaling), Argo Rollouts with the Gateway API traffic
// plugin (canaries) and Argo CD (GitOps).
func (o *platformOpts) addonSteps() []platformStep {
	var steps []platformStep
	for _, name := range addonNames {
		if !slices.Contains(o.with, name) {
			continue
		}
		switch name {
		case "keda":
			steps = append(steps, platformStep{"keda", []command{o.helmInstall(helmChart{
				Release: "keda", Chart: "keda", Repo: "https://kedacore.github.io/charts", Version: kedaVersion, Namespace: "keda"})}})
		case "rollouts":
			steps = append(steps, platformStep{"argo rollouts", []command{o.helmInstall(helmChart{
				Release: "argo-rollouts", Chart: "argo-rollouts", Repo: argoCharts, Version: rolloutsChartVersion, Namespace: "argo-rollouts"},
				"--set-json", `controller.trafficRouterPlugins=[{"name":"argoproj-labs/gatewayAPI","location":"`+o.gatewayPluginURL()+`"}]`)}})
		case "argocd":
			steps = append(steps, platformStep{"argo cd", []command{o.helmInstall(helmChart{
				Release: "argocd", Chart: "argo-cd", Repo: argoCharts, Version: argocdChartVersion, Namespace: "argocd"})}})
		}
	}
	return steps
}

// gatewayPluginURL is the Gateway API plugin binary for the nodes' CPU
// architecture (amd64 unless the cluster said otherwise).
func (o *platformOpts) gatewayPluginURL() string {
	arch := o.nodeArch
	if arch == "" {
		arch = "amd64"
	}
	return "https://github.com/argoproj-labs/rollouts-plugin-trafficrouter-gatewayapi/releases/download/" +
		gatewayPluginVersion + "/gatewayapi-plugin-linux-" + arch
}

// detectNodeArch records the first node's CPU architecture, for the
// rollouts plugin binary. It leaves it empty if the cluster does not say.
func (o *platformOpts) detectNodeArch() {
	out, err := output(o.kubectl("get", "nodes", "-o", "jsonpath={.items[0].status.nodeInfo.architecture}"))
	if err == nil {
		o.nodeArch = strings.TrimSpace(out)
	}
}
