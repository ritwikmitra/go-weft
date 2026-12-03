package main

// Pinned Linkerd and Envoy Gateway versions. Linkerd's stable releases
// need a Buoyant licence for organisations over 50 employees, so weft
// installs the Apache-2.0 edge release. Linkerd has no ingress of its own;
// Envoy Gateway, meshed by Linkerd, is the shared gateway.
const (
	linkerdVersion      = "2026.11.3" // linkerd-crds and linkerd-control-plane charts (edge-26.11.3)
	linkerdCharts       = "https://helm.linkerd.io/edge"
	linkerdNamespace    = "linkerd"
	envoyGatewayVersion = "v1.10.0"
	envoyGatewayChart   = "oci://docker.io/envoyproxy/gateway-helm"
	envoyGatewayNS      = "envoy-gateway-system"
)

// linkerdSteps installs cert-manager, Linkerd with an issuer cert-manager
// rotates, and Envoy Gateway as the shared ingress.
func (o *platformOpts) linkerdSteps() []platformStep {
	chart := func(release string) helmChart {
		return helmChart{Release: release, Chart: release, Repo: linkerdCharts, Version: linkerdVersion, Namespace: linkerdNamespace}
	}
	return []platformStep{
		o.certManagerStep(),
		// The Gateway API CRDs are installed by weft, at its pinned version.
		{"linkerd crds", []command{o.helmInstall(chart("linkerd-crds"), "--set", "installGatewayAPI=false")}},
		o.linkerdIdentityStep(),
		{"linkerd control plane", []command{o.helmInstall(chart("linkerd-control-plane"), o.identity...)}},
		// Envoy Gateway's own CRDs, from its release: its chart would also
		// install the experimental Gateway API CRDs over weft's pinned
		// standard ones.
		{"envoy gateway", []command{
			o.kubectl("apply", "--server-side", "-f",
				"https://github.com/envoyproxy/gateway/releases/download/"+envoyGatewayVersion+"/envoy-gateway-crds.yaml"),
			o.helmInstall(helmChart{Release: "eg", Chart: envoyGatewayChart, Version: envoyGatewayVersion, Namespace: envoyGatewayNS}, "--skip-crds"),
		}},
		{"ingress gateway", []command{
			{Args: o.kubectl("apply", "-f", "-").Args, Stdin: o.linkerdGateway()},
			o.waitGateway(),
		}},
	}
}

// linkerdGateway is the shared ingress gateway on Envoy Gateway. Its Envoy
// pods get Linkerd proxies, so they reach services over mTLS with an
// identity that services' policies admit (deploy/gen/mesh/policy.yaml).
func (o *platformOpts) linkerdGateway() string {
	return `apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: weft
  namespace: ` + envoyGatewayNS + `
spec:
  provider:
    type: Kubernetes
    kubernetes:
      envoyService:
        type: ` + o.serviceType + `
      envoyDeployment:
        pod:
          annotations:
            linkerd.io/inject: enabled
---
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: weft
spec:
  controllerName: gateway.envoyproxy.io/gatewayclass-controller
  parametersRef:
    group: gateway.envoyproxy.io
    kind: EnvoyProxy
    name: weft
    namespace: ` + envoyGatewayNS + `
` + sharedGateway(o.gatewayNamespace(), "weft")
}

// sharedGateway is the namespace and Gateway services attach their
// HTTPRoutes to, on the given GatewayClass.
func sharedGateway(namespace, class string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  name: ` + namespace + `
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: ` + gatewayName + `
  namespace: ` + namespace + `
spec:
  gatewayClassName: ` + class + `
` + gatewayListeners
}
