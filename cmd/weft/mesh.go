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

// The shared ingress gateway that `weft platform install` creates. Istio
// runs it under the service account <name>-istio.
const (
	gatewayName      = "weft-gateway"
	gatewayNamespace = "istio-ingress"
)

// meshData is what the mesh templates are rendered with.
type meshData struct {
	Name, Namespace    string
	HTTPPort, GRPCPort int // 0 when the service does not listen on it
	MCPPort            int // weft/mcp endpoint; 0 without one
	Waypoint           bool
	Canary             bool     // routes split traffic between -stable and -canary Services
	Callers            []string // principals of mesh.callers
	Hosts, Paths       []string
	// ZtunnelFrom are the principals the pods accept: the waypoint (which
	// then enforces Callers) or the callers themselves, plus the ingress
	// gateway when the service is exposed.
	ZtunnelFrom []string
}

// newMeshData checks the spec and resolves names, ports and identities.
// Invalid values fail with WEFT1704.
func newMeshData(s serviceSpec) (meshData, error) {
	m := s.Mesh
	if err := m.Validate(); err != nil {
		return meshData{}, fmt.Errorf("mesh config (WEFT1704): %w", err)
	}
	d := meshData{Name: s.App.Name, Namespace: m.Namespace, Hosts: m.Gateway.Hosts, Paths: m.Gateway.Paths}
	if d.Namespace == "" {
		d.Namespace = d.Name
	}
	var err error
	if d.HTTPPort, err = port(s.Transport.HTTP.Addr); err != nil {
		return d, fmt.Errorf("transport.http.addr (WEFT1704): %w", err)
	}
	if d.GRPCPort, err = port(s.Transport.GRPC.Addr); err != nil {
		return d, fmt.Errorf("transport.grpc.addr (WEFT1704): %w", err)
	}
	if d.MCPPort, err = port(s.MCP.Addr); err != nil {
		return d, fmt.Errorf("mcp.addr (WEFT1704): %w", err)
	}
	if len(d.Hosts) > 0 && d.HTTPPort == 0 {
		return d, fmt.Errorf("mesh.gateway.hosts (WEFT1704): the service has no HTTP port to expose (transport.http.addr is empty)")
	}
	d.Waypoint = m.UsesWaypoint(d.GRPCPort != 0)
	d.Canary = s.Deploy != nil && s.Deploy.Rollout.Strategy == deploy.StrategyCanary
	principal := func(sa, ns string) string { return m.TrustDomain + "/ns/" + ns + "/sa/" + sa }
	for _, c := range m.Callers {
		name, ns, _ := mesh.ParseCaller(c) // checked by Validate
		d.Callers = append(d.Callers, principal(name, cmp.Or(ns, d.Namespace)))
	}
	d.ZtunnelFrom = d.Callers
	if d.Waypoint {
		d.ZtunnelFrom = []string{principal("waypoint", d.Namespace)}
	}
	if len(d.Hosts) > 0 {
		d.ZtunnelFrom = append(slices.Clip(d.ZtunnelFrom), principal(gatewayName+"-istio", gatewayNamespace))
	}
	return d, nil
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

// renderMesh renders the mesh templates with d and returns the manifests
// by file name, plus a kustomization.yaml listing them. A template that
// renders to nothing (a waypoint the service does not use, a route for a
// service that is not exposed) produces no file.
func renderMesh(d meshData) (map[string][]byte, error) {
	files, err := renderTemplates("templates/mesh", d, meshFuncs)
	if err != nil {
		return nil, err
	}
	files["kustomization.yaml"] = kustomization(slices.Sorted(maps.Keys(files)), "")
	return files, nil
}
