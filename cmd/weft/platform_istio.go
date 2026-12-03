package main

// Pinned Istio version. Istio 1.32 is built against Gateway API v1.6, and
// from 1.32.0 meshConfig.defaultHttpRetryPolicy also applies to waypoints,
// which is how mesh retries are turned off.
const (
	istioVersion   = "1.32.1"
	istioCharts    = "https://blob.istio.io/istio-release/charts"
	istioNamespace = "istio-system"
)

// istioChart is the Istio chart at --istio-version, released into
// istio-system.
func (o *platformOpts) istioChart(release, chart string) helmChart {
	return helmChart{Release: release, Chart: chart, Repo: istioCharts, Version: o.istio, Namespace: istioNamespace}
}

// istioSteps installs Istio in ambient mode and its ingress gateway.
func (o *platformOpts) istioSteps() []platformStep {
	return []platformStep{
		{"istio base", []command{o.helmInstall(o.istioChart("istio-base", "base"))}},
		// The application owns retries (resilience package); a mesh retry on
		// top would multiply them, so the mesh default is no retries.
		{"istiod", []command{o.helmInstall(o.istioChart("istiod", "istiod"), "--set", "profile=ambient",
			"--set-json", `meshConfig={"defaultHttpRetryPolicy":{"attempts":0}}`)}},
		{"istio cni", []command{o.helmInstall(o.istioChart("istio-cni", "cni"), "--set", "profile=ambient")}},
		{"ztunnel", []command{o.helmInstall(o.istioChart("ztunnel", "ztunnel"))}},
		{"ingress gateway", []command{
			{Args: o.kubectl("apply", "-f", "-").Args, Stdin: o.istioGateway()},
			o.waitGateway(),
		}},
	}
}

// istioGateway is the shared ingress gateway that services attach their
// HTTPRoutes to (mesh.gateway.hosts).
func (o *platformOpts) istioGateway() string {
	return `apiVersion: v1
kind: Namespace
metadata:
  name: ` + o.gatewayNamespace() + `
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: ` + gatewayName + `
  namespace: ` + o.gatewayNamespace() + `
  annotations:
    networking.istio.io/service-type: ` + o.serviceType + `
spec:
  gatewayClassName: istio
` + gatewayListeners
}

// gatewayListeners is the shared gateway's one listener: plain HTTP on
// port 80 for routes from every namespace.
const gatewayListeners = `  listeners:
    - name: http
      port: 80
      protocol: HTTP
      allowedRoutes:
        namespaces:
          from: All
`
