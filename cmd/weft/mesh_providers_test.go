package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/mesh"
)

func TestRenderLinkerd(t *testing.T) {
	d, err := newMeshData(spec(t, ":9090", func(m *mesh.Config) {
		m.Provider, m.Callers, m.Gateway.Hosts = mesh.ProviderLinkerd, []string{"web", "billing.finance"}, []string{"api.example.com"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if d.Waypoint || !d.EastWestHTTP || !d.EastWestGRPC || d.GatewayNamespace != "weft-ingress" {
		t.Fatalf("data %+v", d)
	}
	files, err := renderMesh(d)
	if err != nil {
		t.Fatal(err)
	}
	if files["waypoint.yaml"] != nil || files["peerauthentication.yaml"] != nil {
		t.Fatal("Istio resources rendered for Linkerd")
	}
	ns := string(files["namespace.yaml"])
	if !strings.Contains(ns, "linkerd.io/inject: enabled") || !strings.Contains(ns, "default-inbound-policy: deny") {
		t.Fatalf("namespace:\n%s", ns)
	}
	got := kinds(docs(t, files["policy.yaml"]))
	want := []string{"Server", "AuthorizationPolicy", "AuthorizationPolicy", "Server", "AuthorizationPolicy", "MeshTLSAuthentication", "MeshTLSAuthentication"}
	if !slices.Equal(got, want) {
		t.Fatalf("policy kinds %v", got)
	}
	policy := string(files["policy.yaml"])
	for _, s := range []string{"name: billing\n      namespace: finance", "proxyProtocol: gRPC", "*.envoy-gateway-system.serviceaccount.identity.linkerd.cluster.local"} {
		if !strings.Contains(policy, s) {
			t.Errorf("policy lacks %q", s)
		}
	}
	if route := string(files["httproute.yaml"]); !strings.Contains(route, "namespace: weft-ingress") {
		t.Fatalf("route:\n%s", route)
	}
}

func TestRenderLinkerdWithoutCallers(t *testing.T) {
	d, _ := newMeshData(spec(t, "", func(m *mesh.Config) { m.Provider = mesh.ProviderLinkerd }))
	files, err := renderMesh(d)
	if err != nil {
		t.Fatal(err)
	}
	// A Server with no authorization denies every connection to its port.
	if got := kinds(docs(t, files["policy.yaml"])); !slices.Equal(got, []string{"Server"}) {
		t.Fatalf("policy kinds %v", got)
	}
}

func TestRenderCilium(t *testing.T) {
	d, err := newMeshData(spec(t, ":9090", func(m *mesh.Config) {
		m.Provider, m.Callers, m.Gateway.Hosts = mesh.ProviderCilium, []string{"web"}, []string{"api.example.com"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !d.EastWestHTTP || d.EastWestGRPC {
		t.Fatalf("Cilium splits HTTP, not gRPC: %+v", d)
	}
	files, err := renderMesh(d)
	if err != nil {
		t.Fatal(err)
	}
	p := docs(t, files["ciliumnetworkpolicy.yaml"])
	ingress := p[0]["spec"].(map[string]any)["ingress"].([]any)
	if len(ingress) != 3 {
		t.Fatalf("ingress rules %v", ingress)
	}
	callers := ingress[0].(map[string]any)
	sel := callers["fromEndpoints"].([]any)[0].(map[string]any)["matchLabels"].(map[string]any)
	if sel["io.cilium.k8s.policy.serviceaccount"] != "web" || sel["io.kubernetes.pod.namespace"] != "orders" {
		t.Fatalf("caller selector %v", sel)
	}
	if svc := string(files["service.yaml"]); !strings.Contains(svc, "service.cilium.io/lb-l7: enabled") {
		t.Fatalf("service:\n%s", svc)
	}
}

func TestCanaryRoutesPerProvider(t *testing.T) {
	cases := []struct {
		provider string
		grpcOnly bool
		want     []string // kinds in canary.yaml; nil means a WEFT1706 error
	}{
		{mesh.ProviderLinkerd, false, []string{"Service", "Service", "HTTPRoute", "GRPCRoute", "AnalysisTemplate"}},
		{mesh.ProviderCilium, false, []string{"Service", "Service", "HTTPRoute", "AnalysisTemplate"}},
		{mesh.ProviderCilium, true, nil}, // gRPC only, not exposed: nothing can split it
	}
	for _, c := range cases {
		s := appSpec(func(s *serviceSpec) {
			s.Mesh.Provider, s.Deploy.Rollout.Strategy = c.provider, deploy.StrategyCanary
			if c.grpcOnly {
				s.Transport.HTTP.Addr = ""
			}
		})
		sets, err := manifestSets(serviceDir(t), s)
		if c.want == nil {
			if err == nil || !strings.Contains(err.Error(), "WEFT1706") {
				t.Errorf("%s grpc-only: err = %v", c.provider, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.provider, err)
		}
		if got := kinds(docs(t, sets["app"]["canary.yaml"])); !slices.Equal(got, c.want) {
			t.Errorf("%s: canary kinds %v", c.provider, got)
		}
	}
}
