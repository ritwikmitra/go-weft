package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ritwikmitra/go-weft/mesh"
)

// platformStatus is the output of `weft platform status`.
type platformStatus struct {
	GatewayAPI string        `json:"gateway_api"` // CRD bundle version, or "absent"
	Mesh       string        `json:"mesh"`        // the provider checked (--mesh)
	Releases   []helmRelease `json:"releases"`    // the mesh's Helm releases found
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

// meshRelease is a Helm release `weft platform install` creates.
type meshRelease struct{ Name, Namespace string }

// meshReleases are the Helm releases of the chosen mesh and its gateway.
func (o *platformOpts) meshReleases() []meshRelease {
	switch o.mesh {
	case mesh.ProviderLinkerd:
		return []meshRelease{{"cert-manager", certManagerNamespace}, {"linkerd-crds", linkerdNamespace}, {"linkerd-control-plane", linkerdNamespace}, {"eg", envoyGatewayNS}}
	case mesh.ProviderCilium:
		return []meshRelease{{"cilium", "kube-system"}}
	}
	var out []meshRelease
	for _, name := range []string{"istio-base", "istiod", "istio-cni", "ztunnel"} {
		out = append(out, meshRelease{name, istioNamespace})
	}
	return out
}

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
			return g.print(s, humanStatus(s, o.gatewayNamespace()))
		},
	}
}

// status reads the Gateway API CRD version, the mesh's Helm releases and
// the ingress gateway's Programmed condition. Components that are not
// installed are reported in Missing, not as errors.
func (o *platformOpts) status() (platformStatus, error) {
	s := platformStatus{GatewayAPI: "absent", Gateway: "absent"}
	if v, ok := o.get("crd/gateways.gateway.networking.k8s.io",
		`{.metadata.annotations.gateway\.networking\.k8s\.io/bundle-version}`); ok {
		s.GatewayAPI = v
	}
	s.Mesh = o.mesh
	releases, err := o.releasesIn(o.meshReleases())
	if err != nil {
		return s, err
	}
	s.Releases = releases
	if v, ok := o.get("gateway/"+gatewayName, `{.status.conditions[?(@.type=="Programmed")].status}`, "-n", o.gatewayNamespace()); ok {
		s.Gateway = map[bool]string{true: "ready", false: "not ready"}[v == "True"]
	}
	s.Addons = o.addonReleases()
	s.Missing = missingComponents(s, o.meshReleases())
	s.Ready = len(s.Missing) == 0
	return s, nil
}

// releasesIn lists the Helm releases in the namespaces of want; a
// namespace that does not exist has none.
func (o *platformOpts) releasesIn(want []meshRelease) ([]helmRelease, error) {
	var all []helmRelease
	seen := map[string]bool{}
	for _, r := range want {
		if seen[r.Namespace] {
			continue
		}
		seen[r.Namespace] = true
		list := command{Args: []string{"helm", "list", "-n", r.Namespace, "-o", "json"}}
		if o.context != "" {
			list.Args = append(list.Args, "--kube-context", o.context)
		}
		out, err := execute(list)
		if err != nil {
			return nil, err
		}
		var rs []helmRelease
		if err := json.Unmarshal([]byte(out), &rs); err != nil {
			return nil, fmt.Errorf("helm list: %w", err)
		}
		all = append(all, rs...)
	}
	return all, nil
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

// missingComponents lists what is absent or not ready, given the mesh's
// releases.
func missingComponents(s platformStatus, want []meshRelease) []string {
	var missing []string
	if s.GatewayAPI == "absent" {
		missing = append(missing, "gateway api crds")
	}
	deployed := map[string]bool{}
	for _, r := range s.Releases {
		deployed[r.Name] = r.Status == "deployed"
	}
	for _, r := range want {
		if !deployed[r.Name] {
			missing = append(missing, r.Name)
		}
	}
	if s.Gateway != "ready" {
		missing = append(missing, "ingress gateway ("+s.Gateway+")")
	}
	return missing
}

// humanStatus is the text form of a platformStatus.
func humanStatus(s platformStatus, gatewayNamespace string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gateway API   %s\n", s.GatewayAPI)
	fmt.Fprintf(&b, "Mesh          %s\n", s.Mesh)
	for _, r := range s.Releases {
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
