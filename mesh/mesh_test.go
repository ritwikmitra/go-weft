package mesh_test

import (
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/mesh"
)

func TestDefaults(t *testing.T) {
	var c mesh.Config
	if err := config.ApplyDefaults(&c); err != nil {
		t.Fatal(err)
	}
	if c.Provider != "istio-ambient" || c.Waypoint != mesh.WaypointAuto || c.TrustDomain != "cluster.local" {
		t.Fatalf("defaults %+v", c)
	}
	if len(c.Callers) != 0 || len(c.Gateway.Hosts) != 0 || len(c.Gateway.Paths) != 1 || c.Gateway.Paths[0] != "/" {
		t.Fatalf("list defaults %+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	c := mesh.Config{
		Namespace: "Shop",
		Callers:   []string{"web", "billing.finance", "a.b.c", "-x"},
		Gateway:   mesh.GatewayConfig{Hosts: []string{"api.example.com", "*.example.com", "bad_host"}, Paths: []string{"/v1", "v2"}},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{`"Shop"`, `"a.b.c"`, `"-x"`, `"bad_host"`, `"v2"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
	for _, ok := range []string{`"web"`, `"billing.finance"`, `"api.example.com"`, `"*.example.com"`, `"/v1"`} {
		if strings.Contains(err.Error(), ok) {
			t.Errorf("valid value %s rejected:\n%v", ok, err)
		}
	}
}

func TestParseCaller(t *testing.T) {
	for in, want := range map[string][2]string{"web": {"web", ""}, "web.front": {"web", "front"}} {
		name, ns, err := mesh.ParseCaller(in)
		if err != nil || name != want[0] || ns != want[1] {
			t.Errorf("%s: %q %q %v", in, name, ns, err)
		}
	}
}

func TestUsesWaypoint(t *testing.T) {
	cases := []struct {
		mode string
		grpc bool
		want bool
	}{
		{mesh.WaypointAuto, true, true}, {mesh.WaypointAuto, false, false},
		{mesh.WaypointAlways, false, true}, {mesh.WaypointNever, true, false},
	}
	for _, c := range cases {
		cfg := mesh.Config{Waypoint: c.mode}
		if got := cfg.UsesWaypoint(c.grpc); got != c.want {
			t.Errorf("%s grpc=%v: %v", c.mode, c.grpc, got)
		}
	}
}

func TestProviders(t *testing.T) {
	cases := []struct {
		provider             string
		waypoint, http, grpc bool
		gatewayNamespace     string
	}{
		{mesh.ProviderIstio, true, true, true, "istio-ingress"},
		{mesh.ProviderLinkerd, false, true, true, "weft-ingress"},
		{mesh.ProviderCilium, false, true, false, "weft-ingress"},
	}
	for _, c := range cases {
		cfg := mesh.Config{Provider: c.provider, Waypoint: mesh.WaypointAuto}
		if got := cfg.UsesWaypoint(true); got != c.waypoint {
			t.Errorf("%s: UsesWaypoint = %v", c.provider, got)
		}
		if got := cfg.SplitsEastWest(false, true); got != c.http {
			t.Errorf("%s: splits HTTP = %v", c.provider, got)
		}
		if got := cfg.SplitsEastWest(true, true); got != c.grpc {
			t.Errorf("%s: splits gRPC = %v", c.provider, got)
		}
		if got := cfg.GatewayNamespace(); got != c.gatewayNamespace {
			t.Errorf("%s: gateway namespace %s", c.provider, got)
		}
	}
}
