package main

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v3"

	"github.com/ritwikmitra/go-weft/mesh"
)

// meshDir is where `weft gen` writes the mesh manifests, relative to the
// service root.
const meshDir = "deploy/gen/mesh"

// The shared ingress gateway that `weft platform install` creates. Istio
// runs it under the service account <name>-istio.
const (
	gatewayName      = "weft-gateway"
	gatewayNamespace = "istio-ingress"
)

// meshSpec is the part of a service's effective config that the mesh
// manifests are generated from.
type meshSpec struct {
	App struct {
		Name string `yaml:"name"`
	} `yaml:"app"`
	Transport struct {
		HTTP struct {
			Addr string `yaml:"addr"`
		} `yaml:"http"`
		GRPC struct {
			Addr string `yaml:"addr"`
		} `yaml:"grpc"`
	} `yaml:"transport"`
	Mesh *mesh.Config `yaml:"mesh"`
}

// readMeshSpec returns the effective config of the service in dir, as the
// service itself loads it from service.yaml and defaults. WEFT_*
// environment variables are left out so the output does not depend on the
// shell it runs in. A service whose config has no mesh section returns a
// spec with a nil Mesh.
func readMeshSpec(dir string) (meshSpec, error) {
	var s meshSpec
	main, err := findMain(dir)
	if err != nil {
		return s, err
	}
	cmd := exec.Command("go", "run", main, "--print-config", "effective")
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "WEFT_") })
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return s, fmt.Errorf("reading the service config with %s --print-config effective (WEFT1705): %w\n%s", main, err, strings.TrimSpace(stderr.String()))
	}
	if err := yaml.Unmarshal(out, &s); err != nil {
		return s, fmt.Errorf("parsing the effective config (WEFT1705): %w", err)
	}
	return s, nil
}

// meshData is what the mesh templates are rendered with.
type meshData struct {
	Name, Namespace    string
	HTTPPort, GRPCPort int // 0 when the service does not listen on it
	Waypoint           bool
	Callers            []string // principals of mesh.callers
	Hosts, Paths       []string
	// ZtunnelFrom are the principals the pods accept: the waypoint (which
	// then enforces Callers) or the callers themselves, plus the ingress
	// gateway when the service is exposed.
	ZtunnelFrom []string
}

// newMeshData checks the spec and resolves names, ports and identities.
// Invalid values fail with WEFT1704.
func newMeshData(s meshSpec) (meshData, error) {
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
	if len(d.Hosts) > 0 && d.HTTPPort == 0 {
		return d, fmt.Errorf("mesh.gateway.hosts (WEFT1704): the service has no HTTP port to expose (transport.http.addr is empty)")
	}
	d.Waypoint = m.UsesWaypoint(d.GRPCPort != 0)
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

// port returns the port of a listen address such as ":8080", or 0 for an
// empty address.
func port(addr string) (int, error) {
	if addr == "" {
		return 0, nil
	}
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(p)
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

// renderMesh renders each mesh template with d and returns the manifests
// by file name, plus a kustomization.yaml listing them. A template that
// renders to nothing (a waypoint the service does not use, a route for a
// service that is not exposed) produces no file.
func renderMesh(d meshData) (map[string][]byte, error) {
	tmpl, err := template.New("").Funcs(meshFuncs).ParseFS(templates, "templates/mesh/*.yaml.tmpl")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, t := range tmpl.Templates() {
		if !strings.HasSuffix(t.Name(), ".yaml.tmpl") {
			continue // a {{define}} block, not a file
		}
		var b bytes.Buffer
		if err := t.Execute(&b, d); err != nil {
			return nil, err
		}
		if out := bytes.TrimSpace(b.Bytes()); len(out) > 0 {
			files[strings.TrimSuffix(path.Base(t.Name()), ".tmpl")] = append(out, '\n')
		}
	}
	k := "# Code generated by weft gen. DO NOT EDIT.\napiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		k += "  - " + name + "\n"
	}
	files["kustomization.yaml"] = []byte(k)
	return files, nil
}

// generateMesh writes the mesh manifests of the service in dir to
// base/deploy/gen/mesh (base is dir unless outBase is set), replacing what
// was there, and returns their paths relative to base. A service without a
// mesh section in its config gets none.
func generateMesh(dir, outBase string) ([]string, error) {
	spec, err := readMeshSpec(dir)
	if err != nil || spec.Mesh == nil {
		return nil, err
	}
	d, err := newMeshData(spec)
	if err != nil {
		return nil, err
	}
	files, err := renderMesh(d)
	if err != nil {
		return nil, err
	}
	out := filepath.Join(cmp.Or(outBase, dir), meshDir)
	if err := os.RemoveAll(out); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	var paths []string
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(out, name), b, 0o644); err != nil {
			return nil, err
		}
		paths = append(paths, meshDir+"/"+name)
	}
	slices.Sort(paths)
	return paths, nil
}
