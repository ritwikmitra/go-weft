package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"text/template"

	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/mesh"
)

// gatewayName is the shared ingress gateway that `weft platform install`
// creates, in the provider's mesh.Config.GatewayNamespace. Istio runs it
// under the service account <name>-istio.
const gatewayName = "weft-gateway"

// meshData is what the mesh templates are rendered with.
type meshData struct {
	Name, Namespace    string
	Provider           string // mesh.Provider*
	HTTPPort, GRPCPort int    // 0 when the service does not listen on it
	MCPPort            int    // weft/mcp endpoint; 0 without one
	Ports              []namedPort
	Waypoint           bool // Istio: requests go through the namespace waypoint
	// EastWestHTTP and EastWestGRPC report whether calls from other
	// services can be split between stable and canary pods by routes
	// attached to the Service.
	EastWestHTTP, EastWestGRPC bool
	Canary                     bool        // routes split traffic between -stable and -canary Services
	Callers                    []string    // Istio principals of mesh.callers
	CallerRefs                 []callerRef // mesh.callers as service accounts
	Hosts, Paths               []string
	GatewayName                string
	GatewayNamespace           string
	// ZtunnelFrom are the principals the pods accept on Istio: the waypoint
	// (which then enforces Callers) or the callers themselves, plus the
	// ingress gateway when the service is exposed.
	ZtunnelFrom []string
}

// namedPort is one port the service listens on.
type namedPort struct {
	Name string
	Port int
}

// callerRef is a caller's service account.
type callerRef struct{ Name, Namespace string }

// newMeshData checks the spec and resolves names, ports and identities.
// Invalid values fail with WEFT1704.
func newMeshData(s serviceSpec) (meshData, error) {
	m := s.Mesh
	if err := m.Validate(); err != nil {
		return meshData{}, fmt.Errorf("mesh config (WEFT1704): %w", err)
	}
	d := meshData{Name: s.App.Name, Namespace: m.Namespace, Provider: cmp.Or(m.Provider, mesh.ProviderIstio),
		Hosts: m.Gateway.Hosts, Paths: m.Gateway.Paths, GatewayName: gatewayName, GatewayNamespace: m.GatewayNamespace()}
	if d.Namespace == "" {
		d.Namespace = d.Name
	}
	if err := d.resolvePorts(s); err != nil {
		return d, err
	}
	if len(d.Hosts) > 0 && d.HTTPPort == 0 {
		return d, fmt.Errorf("mesh.gateway.hosts (WEFT1704): the service has no HTTP port to expose (transport.http.addr is empty)")
	}
	servesGRPC := d.GRPCPort != 0
	d.Waypoint = m.UsesWaypoint(servesGRPC)
	d.EastWestHTTP = d.HTTPPort != 0 && m.SplitsEastWest(false, servesGRPC)
	d.EastWestGRPC = servesGRPC && m.SplitsEastWest(true, servesGRPC)
	d.Canary = s.Deploy != nil && s.Deploy.Rollout.Strategy == deploy.StrategyCanary
	d.resolveCallers(m)
	return d, nil
}

// resolvePorts reads the HTTP, gRPC and MCP ports from their addresses.
func (d *meshData) resolvePorts(s serviceSpec) error {
	var err error
	if d.HTTPPort, err = port(s.Transport.HTTP.Addr); err != nil {
		return fmt.Errorf("transport.http.addr (WEFT1704): %w", err)
	}
	if d.GRPCPort, err = port(s.Transport.GRPC.Addr); err != nil {
		return fmt.Errorf("transport.grpc.addr (WEFT1704): %w", err)
	}
	if d.MCPPort, err = port(s.MCP.Addr); err != nil {
		return fmt.Errorf("mcp.addr (WEFT1704): %w", err)
	}
	for _, p := range []namedPort{{"http", d.HTTPPort}, {"grpc", d.GRPCPort}, {"mcp", d.MCPPort}} {
		if p.Port != 0 {
			d.Ports = append(d.Ports, p)
		}
	}
	return nil
}

// resolveCallers turns mesh.callers into service accounts and, for Istio,
// into the principals ztunnel and the waypoint check.
func (d *meshData) resolveCallers(m *mesh.Config) {
	principal := func(sa, ns string) string { return m.TrustDomain + "/ns/" + ns + "/sa/" + sa }
	for _, c := range m.Callers {
		name, ns, _ := mesh.ParseCaller(c) // checked by Validate
		ref := callerRef{Name: name, Namespace: cmp.Or(ns, d.Namespace)}
		d.CallerRefs = append(d.CallerRefs, ref)
		d.Callers = append(d.Callers, principal(ref.Name, ref.Namespace))
	}
	d.ZtunnelFrom = d.Callers
	if d.Waypoint {
		d.ZtunnelFrom = []string{principal("waypoint", d.Namespace)}
	}
	if len(d.Hosts) > 0 {
		d.ZtunnelFrom = append(slices.Clip(d.ZtunnelFrom), principal(gatewayName+"-istio", d.GatewayNamespace))
	}
}

// meshFuncs are the template functions of the mesh templates. rules pairs
// a principal list with the data, for the shared "rules" block.
var meshFuncs = template.FuncMap{
	"rules": func(from []string, d meshData) any {
		return struct {
			From []string
			Data meshData
		}{from, d}
	},
}

// renderMesh renders the shared mesh templates and the provider's with d
// and returns the manifests by file name, plus a kustomization.yaml
// listing them. A template that renders to nothing (a waypoint the service
// does not use, a route for a service that is not exposed) produces no
// file.
func renderMesh(d meshData) (map[string][]byte, error) {
	files, err := renderTemplates("templates/mesh/common", d, meshFuncs)
	if err != nil {
		return nil, err
	}
	provider, err := renderTemplates("templates/mesh/"+d.Provider, d, meshFuncs)
	if err != nil {
		return nil, err
	}
	maps.Copy(files, provider)
	files["kustomization.yaml"] = kustomization(slices.Sorted(maps.Keys(files)), "")
	return files, nil
}
