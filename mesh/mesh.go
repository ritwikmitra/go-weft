// Package mesh holds a service's service-mesh settings, under the `mesh` key
// of service.yaml. The service itself does not read them at run time; `weft
// gen` turns them into Kubernetes and mesh resources in deploy/gen/mesh/:
// Istio ambient (the default), Linkerd or Cilium.
//
// The mesh owns mTLS, discovery, load balancing and traffic shifting. The
// application owns timeouts, retries and circuit breakers (see package
// resilience), so `weft platform install` turns mesh retries off.
//
//	mesh:
//	  namespace: shop               # default: app.name
//	  waypoint: auto                # auto | always | never
//	  callers: [web, billing.finance]
//	  gateway:
//	    hosts: [api.example.com]
//	    paths: [/v1/orders]
package mesh

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Mesh providers.
const (
	// ProviderIstio is Istio in ambient mode: ztunnel for mTLS and L4
	// policy, a waypoint where L7 is needed.
	ProviderIstio = "istio-ambient"
	// ProviderLinkerd is Linkerd: a sidecar proxy in every pod, so L7
	// (per-request balancing, traffic splits) is always available.
	ProviderLinkerd = "linkerd"
	// ProviderCilium is Cilium as the cluster's CNI: eBPF policy on
	// service-account identities, WireGuard encryption between nodes, and a
	// per-node Envoy for L7. Unlike Istio and Linkerd it does not prove
	// identities with mTLS certificates.
	ProviderCilium = "cilium"
)

// Waypoint modes.
const (
	// WaypointAuto routes the service through its namespace's waypoint when
	// it serves gRPC. ztunnel balances connections, not requests, so
	// long-lived HTTP/2 connections need a waypoint to spread requests.
	WaypointAuto   = "auto"
	WaypointAlways = "always"
	WaypointNever  = "never"
)

// Config is the `mesh` section of service.yaml. Every field has a default.
type Config struct {
	Provider    string        `yaml:"provider" default:"istio-ambient" enum:"istio-ambient,linkerd,cilium" doc:"Service mesh the cluster runs (weft platform install --mesh): istio-ambient, linkerd or cilium."`
	Namespace   string        `yaml:"namespace" default:"" doc:"Kubernetes namespace of the service; empty means app.name."`
	TrustDomain string        `yaml:"trust_domain" default:"cluster.local" doc:"Mesh trust domain, used in caller identities."`
	Waypoint    string        `yaml:"waypoint" default:"auto" enum:"auto,always,never" doc:"Istio only: route requests through the namespace waypoint: auto (when the service serves gRPC), always or never."`
	Callers     []string      `yaml:"callers" default:"" doc:"Services allowed to call this one, as name (same namespace) or name.namespace; every other caller is denied."`
	Gateway     GatewayConfig `yaml:"gateway"`
}

// GatewayConfig exposes the service's HTTP port through the shared ingress
// gateway that `weft platform install` creates.
type GatewayConfig struct {
	Hosts []string `yaml:"hosts" default:"" doc:"Public host names routed to this service; empty keeps the service internal."`
	Paths []string `yaml:"paths" default:"/" doc:"Path prefixes routed to this service for those hosts."`
}

// dnsLabel is a Kubernetes DNS-1123 label: a namespace or service name.
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// hostname is a DNS name, optionally starting with a "*." wildcard.
var hostname = regexp.MustCompile(`^(\*\.)?[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// Validate checks names, hosts and paths, so a bad value fails at startup
// and in `weft gen` instead of when the manifests are applied.
func (c *Config) Validate() error {
	var errs []error
	if c.Namespace != "" && !dnsLabel.MatchString(c.Namespace) {
		errs = append(errs, fmt.Errorf("mesh.namespace: %q is not a valid Kubernetes name (lowercase letters, digits and '-')", c.Namespace))
	}
	for _, s := range c.Callers {
		if _, _, err := ParseCaller(s); err != nil {
			errs = append(errs, fmt.Errorf("mesh.callers: %w", err))
		}
	}
	for _, h := range c.Gateway.Hosts {
		if !hostname.MatchString(h) {
			errs = append(errs, fmt.Errorf("mesh.gateway.hosts: %q is not a valid host name", h))
		}
	}
	for _, p := range c.Gateway.Paths {
		if !strings.HasPrefix(p, "/") {
			errs = append(errs, fmt.Errorf("mesh.gateway.paths: %q must start with /", p))
		}
	}
	return errors.Join(errs...)
}

// ParseCaller splits "name" or "name.namespace" into the caller's service
// account name and namespace; namespace is empty for the first form, which
// means the caller runs in the service's own namespace.
func ParseCaller(s string) (name, namespace string, err error) {
	name, namespace, _ = strings.Cut(s, ".")
	if !dnsLabel.MatchString(name) || (namespace != "" && !dnsLabel.MatchString(namespace)) {
		return "", "", fmt.Errorf("%q: want name or name.namespace, each a valid Kubernetes name", s)
	}
	return name, namespace, nil
}

// UsesWaypoint reports whether requests to the service go through its
// namespace's waypoint, given whether the service serves gRPC. Only Istio
// ambient has waypoints.
func (c *Config) UsesWaypoint(servesGRPC bool) bool {
	if !c.istio() {
		return false
	}
	switch c.Waypoint {
	case WaypointAlways:
		return true
	case WaypointNever:
		return false
	}
	return servesGRPC
}

// SplitsEastWest reports whether the mesh can split calls between pods of
// the service per request, as canaries need: through the waypoint on
// Istio, in the sidecars on Linkerd, and in Cilium's Envoy for HTTP (its
// Service-attached routes do not cover gRPC).
func (c *Config) SplitsEastWest(grpc, servesGRPC bool) bool {
	switch c.Provider {
	case ProviderLinkerd:
		return true
	case ProviderCilium:
		return !grpc
	}
	return c.UsesWaypoint(servesGRPC)
}

// GatewayNamespace is the namespace of the shared ingress gateway that
// `weft platform install` creates for the provider.
func (c *Config) GatewayNamespace() string {
	if c.istio() {
		return "istio-ingress"
	}
	return "weft-ingress"
}

// istio reports whether the provider is Istio ambient, the default (an
// empty provider is a Config built without defaults).
func (c *Config) istio() bool { return c.Provider == ProviderIstio || c.Provider == "" }
