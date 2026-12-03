package main

import (
	"fmt"
	"net"
	"strings"
)

// ciliumVersion is the pinned Cilium release. Cilium replaces kube-proxy
// and must be the cluster's only CNI.
const (
	ciliumVersion = "1.20.5"
	ciliumCharts  = "https://helm.cilium.io"
)

// ciliumSteps installs Cilium with Gateway API and WireGuard encryption,
// then the shared ingress gateway. Cilium's mutual authentication (SPIRE)
// is beta and its bundled SPIRE server did not start on kind, so it is
// left off: workloads are identified by their service-account labels.
func (o *platformOpts) ciliumSteps() []platformStep {
	host, port, _ := net.SplitHostPort(o.apiServer)
	return []platformStep{
		{"cilium", []command{o.helmInstall(helmChart{Release: "cilium", Chart: "cilium", Repo: ciliumCharts, Version: ciliumVersion, Namespace: "kube-system"},
			"--set", "kubeProxyReplacement=true",
			"--set", "k8sServiceHost="+host, "--set", "k8sServicePort="+port,
			"--set", "gatewayAPI.enabled=true",
			"--set", "encryption.enabled=true", "--set", "encryption.type=wireguard",
		)}},
		{"ingress gateway", []command{
			{Args: o.kubectl("apply", "-f", "-").Args, Stdin: o.ciliumGateway()},
			o.waitGateway(),
		}},
	}
}

// detectAPIServer records the API server address pods use (the default
// kubernetes Service's endpoint), which Cilium needs to replace
// kube-proxy. Not finding it is WEFT2201.
func (o *platformOpts) detectAPIServer() error {
	out, err := output(o.kubectl("get", "endpointslices", "-n", "default", "-l", "kubernetes.io/service-name=kubernetes",
		"-o", "jsonpath={.items[0].endpoints[0].addresses[0]} {.items[0].ports[0].port}"))
	if err != nil {
		return fmt.Errorf("cilium (WEFT2201): cannot read the default/kubernetes endpoints: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return fmt.Errorf("cilium (WEFT2201): no API server address in the default/kubernetes endpoints (%q)", out)
	}
	o.apiServer = net.JoinHostPort(fields[0], fields[1])
	return nil
}

// ciliumGateway is the shared ingress gateway on Cilium's Gateway API
// implementation, with the Service type set through a
// CiliumGatewayClassConfig.
func (o *platformOpts) ciliumGateway() string {
	return `apiVersion: cilium.io/v2alpha1
kind: CiliumGatewayClassConfig
metadata:
  name: weft
  namespace: kube-system
spec:
  service:
    type: ` + o.serviceType + `
---
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: weft
spec:
  controllerName: io.cilium/gateway-controller
  parametersRef:
    group: cilium.io
    kind: CiliumGatewayClassConfig
    name: weft
    namespace: kube-system
` + sharedGateway(o.gatewayNamespace(), "weft")
}
