package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"helm":                 "helm",
		"--timeout=5m0s":       "--timeout=5m0s",
		`meshConfig={"a":0}`:   `'meshConfig={"a":0}'`,
		"it's":                 `'it'\''s'`,
		"":                     "''",
		"{.status.conditions}": "'{.status.conditions}'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestInstallPlan(t *testing.T) {
	o := &platformOpts{context: "kind-weft", istio: "1.32.1", gatewayAPI: "v1.6.3", serviceType: "ClusterIP", timeout: time.Minute}
	plan := o.installPlan()
	var names []string
	for _, s := range plan {
		names = append(names, s.Name)
		for _, c := range s.Commands {
			ctx := map[string]string{"kubectl": "--context", "helm": "--kube-context"}[c.Args[0]]
			if !slices.Contains(c.Args, ctx) || !slices.Contains(c.Args, "kind-weft") {
				t.Errorf("%s: no %s flag: %s", s.Name, ctx, c)
			}
		}
	}
	want := []string{"gateway api crds", "istio base", "istiod", "istio cni", "ztunnel", "ingress gateway"}
	if !slices.Equal(names, want) {
		t.Fatalf("steps %v", names)
	}
	istiod := plan[2].Commands[0].String()
	for _, s := range []string{"--version 1.32.1", "profile=ambient", `'meshConfig={"defaultHttpRetryPolicy":{"attempts":0}}'`} {
		if !strings.Contains(istiod, s) {
			t.Errorf("istiod command lacks %s: %s", s, istiod)
		}
	}
	if gw := plan[5].Commands[0].Stdin; !strings.Contains(gw, "service-type: ClusterIP") || !strings.Contains(gw, "from: All") {
		t.Errorf("gateway manifest:\n%s", gw)
	}
}

func TestMissingComponents(t *testing.T) {
	s := platformStatus{GatewayAPI: "v1.6.3", Gateway: "not ready", Istio: []helmRelease{
		{Name: "istio-base", Status: "deployed"}, {Name: "istiod", Status: "failed"}, {Name: "ztunnel", Status: "deployed"},
	}}
	want := []string{"istiod", "istio-cni", "ingress gateway (not ready)"}
	if got := missingComponents(s); !slices.Equal(got, want) {
		t.Fatalf("missing %v", got)
	}
}

func TestAddonSteps(t *testing.T) {
	o := &platformOpts{istio: istioVersion, gatewayAPI: gatewayAPIVersion, timeout: time.Minute, with: []string{"rollouts", "keda"}, nodeArch: "arm64"}
	var names []string
	for _, s := range o.installPlan() {
		names = append(names, s.Name)
	}
	if !slices.Equal(names[len(names)-2:], []string{"keda", "argo rollouts"}) {
		t.Fatalf("steps %v", names)
	}
	rollouts := o.installPlan()[len(names)-1].Commands[0].String()
	if !strings.Contains(rollouts, "gatewayapi-plugin-linux-arm64") || !strings.Contains(rollouts, "--version "+rolloutsChartVersion) {
		t.Fatalf("rollouts install: %s", rollouts)
	}
	if err := checkAddons([]string{"keda", "istio"}); err == nil {
		t.Fatal("unknown add-on accepted")
	}
}
