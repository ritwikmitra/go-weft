package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// platformStatus is the output of `weft platform status`.
type platformStatus struct {
	GatewayAPI string        `json:"gateway_api"` // CRD bundle version, or "absent"
	Istio      []helmRelease `json:"istio"`       // Helm releases in istio-system
	Gateway    string        `json:"gateway"`     // ready, not ready, or absent
	Addons     []helmRelease `json:"addons"`      // keda, argo-rollouts, argocd releases found
	Ready      bool          `json:"ready"`
	Missing    []string      `json:"missing,omitempty"`
}

// helmRelease is one entry of `helm list -o json`.
type helmRelease struct {
	Name       string `json:"name"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
	Status     string `json:"status"`
}

// istioReleases are the Helm releases `weft platform install` creates.
var istioReleases = []string{"istio-base", "istiod", "istio-cni", "ztunnel"}

func platformStatusCmd(g *globals, o *platformOpts) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show which platform components are installed and ready",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := o.checkCluster(); err != nil {
				return err
			}
			s, err := o.status()
			if err != nil {
				return err
			}
			return g.print(s, humanStatus(s))
		},
	}
}

// status reads the Gateway API CRD version, the Istio Helm releases and
// the ingress gateway's Programmed condition. Components that are not
// installed are reported in Missing, not as errors.
func (o *platformOpts) status() (platformStatus, error) {
	s := platformStatus{GatewayAPI: "absent", Gateway: "absent"}
	if v, ok := o.get("crd/gateways.gateway.networking.k8s.io",
		`{.metadata.annotations.gateway\.networking\.k8s\.io/bundle-version}`); ok {
		s.GatewayAPI = v
	}
	list := command{Args: []string{"helm", "list", "-n", istioNamespace, "-o", "json"}}
	if o.context != "" {
		list.Args = append(list.Args, "--kube-context", o.context)
	}
	out, err := execute(list)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(out), &s.Istio); err != nil {
		return s, fmt.Errorf("helm list: %w", err)
	}
	if v, ok := o.get("gateway/"+gatewayName, `{.status.conditions[?(@.type=="Programmed")].status}`, "-n", gatewayNamespace); ok {
		s.Gateway = map[bool]string{true: "ready", false: "not ready"}[v == "True"]
	}
	s.Addons = o.addonReleases()
	s.Missing = missingComponents(s)
	s.Ready = len(s.Missing) == 0
	return s, nil
}

// addonReleases returns the Helm releases of the add-ons installed in any
// namespace; none (or a failing helm) gives an empty list.
func (o *platformOpts) addonReleases() []helmRelease {
	list := command{Args: []string{"helm", "list", "--all-namespaces", "-o", "json"}}
	if o.context != "" {
		list.Args = append(list.Args, "--kube-context", o.context)
	}
	var all []helmRelease
	out, err := output(list)
	if err != nil || json.Unmarshal([]byte(out), &all) != nil {
		return []helmRelease{}
	}
	return slices.DeleteFunc(all, func(r helmRelease) bool {
		return !slices.Contains([]string{"keda", "argo-rollouts", "argocd"}, r.Name)
	})
}

// get returns a jsonpath field of one resource, named kind/name, and false
// when the resource (or its type) does not exist or cannot be read.
func (o *platformOpts) get(resource, jsonpath string, extra ...string) (string, bool) {
	out, err := execute(o.kubectl(append([]string{"get", resource, "-o", "jsonpath=" + jsonpath}, extra...)...))
	return strings.TrimSpace(out), err == nil
}

// missingComponents lists what is absent or not ready.
func missingComponents(s platformStatus) []string {
	var missing []string
	if s.GatewayAPI == "absent" {
		missing = append(missing, "gateway api crds")
	}
	deployed := map[string]bool{}
	for _, r := range s.Istio {
		deployed[r.Name] = r.Status == "deployed"
	}
	for _, name := range istioReleases {
		if !deployed[name] {
			missing = append(missing, name)
		}
	}
	if s.Gateway != "ready" {
		missing = append(missing, "ingress gateway ("+s.Gateway+")")
	}
	return missing
}

// humanStatus is the text form of a platformStatus.
func humanStatus(s platformStatus) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gateway API   %s\n", s.GatewayAPI)
	for _, r := range s.Istio {
		fmt.Fprintf(&b, "%-13s %s %s (%s)\n", r.Name, r.Chart, r.Status, r.AppVersion)
	}
	fmt.Fprintf(&b, "Gateway       %s/%s %s\n", gatewayNamespace, gatewayName, s.Gateway)
	for _, r := range s.Addons {
		fmt.Fprintf(&b, "%-13s %s %s (%s)\n", r.Name, r.Chart, r.Status, r.AppVersion)
	}
	if s.Ready {
		b.WriteString("Platform ready.")
	} else {
		b.WriteString("Missing: " + strings.Join(s.Missing, ", ") + ". Run weft platform install.")
	}
	return b.String()
}
