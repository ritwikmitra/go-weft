package main

import (
	"crypto/tls"
	"crypto/x509"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"helm":                 "helm",
		"--timeout=5m0s":       "--timeout=5m0s",
		`meshConfig={"a":0}`:   `'meshConfig={"a":0}'`,
		"it's":                 `'it'\''s'`,
		"":                     "''",
		"{.status.conditions}": "'{.status.conditions}'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestInstallPlan(t *testing.T) {
	o := &platformOpts{context: "kind-weft", mesh: "istio-ambient", istio: "1.32.1", gatewayAPI: "v1.6.3", serviceType: "ClusterIP", timeout: time.Minute}
	plan := o.installPlan()
	var names []string
	for _, s := range plan {
		names = append(names, s.Name)
		for _, c := range s.Commands {
			ctx := map[string]string{"kubectl": "--context", "helm": "--kube-context"}[c.Args[0]]
			if !slices.Contains(c.Args, ctx) || !slices.Contains(c.Args, "kind-weft") {
				t.Errorf("%s: no %s flag: %s", s.Name, ctx, c)
			}
		}
	}
	want := []string{"gateway api crds", "istio base", "istiod", "istio cni", "ztunnel", "ingress gateway"}
	if !slices.Equal(names, want) {
		t.Fatalf("steps %v", names)
	}
	istiod := plan[2].Commands[0].String()
	for _, s := range []string{"--version 1.32.1", "profile=ambient", `'meshConfig={"defaultHttpRetryPolicy":{"attempts":0}}'`} {
		if !strings.Contains(istiod, s) {
			t.Errorf("istiod command lacks %s: %s", s, istiod)
		}
	}
	if gw := plan[5].Commands[0].Stdin; !strings.Contains(gw, "service-type: ClusterIP") || !strings.Contains(gw, "from: All") {
		t.Errorf("gateway manifest:\n%s", gw)
	}
}

func TestMissingComponents(t *testing.T) {
	s := platformStatus{GatewayAPI: "v1.6.3", Gateway: "not ready", Releases: []helmRelease{
		{Name: "istio-base", Status: "deployed"}, {Name: "istiod", Status: "failed"}, {Name: "ztunnel", Status: "deployed"},
	}}
	o := &platformOpts{mesh: "istio-ambient"}
	want := []string{"istiod", "istio-cni", "ingress gateway (not ready)"}
	if got := missingComponents(s, o.meshReleases()); !slices.Equal(got, want) {
		t.Fatalf("missing %v", got)
	}
}

func TestLinkerdPlan(t *testing.T) {
	o := &platformOpts{mesh: "linkerd", gatewayAPI: gatewayAPIVersion, serviceType: "NodePort", timeout: time.Minute, dryRun: true}
	if err := o.prepare(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range o.installPlan() {
		names = append(names, s.Name)
	}
	if want := []string{"gateway api crds", "cert-manager", "linkerd crds", "linkerd identity", "linkerd control plane", "envoy gateway", "ingress gateway"}; !slices.Equal(names, want) {
		t.Fatalf("steps %v", names)
	}
	plan := o.installPlan()
	if cm := plan[1].Commands[0].String(); !strings.Contains(cm, "crds.enabled=true") || !strings.Contains(cm, "--version "+certManagerVersion) {
		t.Errorf("cert-manager: %s", cm)
	}
	if crds := plan[2].Commands[0].String(); !strings.Contains(crds, "installGatewayAPI=false") || !strings.Contains(crds, "--version "+linkerdVersion) {
		t.Errorf("linkerd crds: %s", crds)
	}
	identity := plan[3].Commands[0].Stdin
	for _, s := range []string{"kind: Secret", "kind: Issuer", "kind: Certificate", "duration: " + issuerLifetime, "renewBefore: " + issuerRenewBefore, "isCA: true"} {
		if !strings.Contains(identity, s) {
			t.Errorf("identity manifest lacks %q:\n%s", s, identity)
		}
	}
	if wait := plan[3].Commands[1].String(); !strings.Contains(wait, "certificate/linkerd-identity-issuer") {
		t.Errorf("identity wait: %s", wait)
	}
	cp := plan[4].Commands[0].String()
	for _, s := range []string{"identityTrustAnchorsPEM=<generated>/ca.crt", "identity.issuer.scheme=kubernetes.io/tls"} {
		if !strings.Contains(cp, s) {
			t.Errorf("control plane lacks %s: %s", s, cp)
		}
	}
	if crds := plan[5].Commands[0].String(); !strings.Contains(crds, "envoy-gateway-crds.yaml") {
		t.Errorf("envoy gateway crds: %s", crds)
	}
	if eg := plan[5].Commands[1].String(); strings.Contains(eg, "--repo") || !strings.Contains(eg, envoyGatewayChart) || !strings.Contains(eg, "--skip-crds") {
		t.Errorf("envoy gateway: %s", eg)
	}
	gw := plan[6].Commands[0].Stdin
	for _, s := range []string{"linkerd.io/inject: enabled", "type: NodePort", "namespace: weft-ingress", "gatewayClassName: weft"} {
		if !strings.Contains(gw, s) {
			t.Errorf("gateway manifest lacks %q:\n%s", s, gw)
		}
	}
}

func TestCiliumPlan(t *testing.T) {
	o := &platformOpts{mesh: "cilium", gatewayAPI: gatewayAPIVersion, serviceType: "NodePort", timeout: time.Minute, apiServer: "172.18.0.2:6443"}
	plan := o.installPlan()
	cilium := plan[1].Commands[0].String()
	for _, s := range []string{"k8sServiceHost=172.18.0.2", "k8sServicePort=6443", "kubeProxyReplacement=true", "encryption.type=wireguard", "gatewayAPI.enabled=true"} {
		if !strings.Contains(cilium, s) {
			t.Errorf("cilium install lacks %s: %s", s, cilium)
		}
	}
	if gw := plan[2].Commands[0].Stdin; !strings.Contains(gw, "io.cilium/gateway-controller") || !strings.Contains(gw, "type: NodePort") {
		t.Errorf("gateway manifest:\n%s", gw)
	}
	if err := checkMesh("consul"); err == nil {
		t.Fatal("unknown mesh accepted")
	}
}

func TestTrustAnchor(t *testing.T) {
	cert, key, err := newTrustAnchor()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
	if err != nil {
		t.Fatalf("anchor certificate and key do not match: %v", err)
	}
	anchor, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if !anchor.IsCA || anchor.MaxPathLen != 1 || time.Until(anchor.NotAfter) < 9*365*24*time.Hour {
		t.Fatalf("anchor: CA %v, path length %d, expires %s", anchor.IsCA, anchor.MaxPathLen, anchor.NotAfter)
	}
	if secret := trustAnchorSecretManifest(cert, key); !strings.Contains(secret, "type: kubernetes.io/tls") {
		t.Fatalf("secret manifest:\n%s", secret)
	}
}

func TestAddonSteps(t *testing.T) {
	o := &platformOpts{istio: istioVersion, gatewayAPI: gatewayAPIVersion, timeout: time.Minute, with: []string{"rollouts", "keda"}, nodeArch: "arm64"}
	var names []string
	for _, s := range o.installPlan() {
		names = append(names, s.Name)
	}
	if !slices.Equal(names[len(names)-2:], []string{"keda", "argo rollouts"}) {
		t.Fatalf("steps %v", names)
	}
	rollouts := o.installPlan()[len(names)-1].Commands[0].String()
	if !strings.Contains(rollouts, "gatewayapi-plugin-linux-arm64") || !strings.Contains(rollouts, "--version "+rolloutsChartVersion) {
		t.Fatalf("rollouts install: %s", rollouts)
	}
	if err := checkAddons([]string{"keda", "istio"}); err == nil {
		t.Fatal("unknown add-on accepted")
	}
}
