package main

import (
	"encoding/base64"
)

// Pinned cert-manager, which renews Linkerd's issuer.
const (
	certManagerVersion   = "v1.21.3"
	certManagerCharts    = "https://charts.jetstack.io"
	certManagerNamespace = "cert-manager"
)

// certManagerStep installs cert-manager with its CRDs.
func (o *platformOpts) certManagerStep() platformStep {
	chart := helmChart{Release: "cert-manager", Chart: "cert-manager", Repo: certManagerCharts, Version: certManagerVersion, Namespace: certManagerNamespace}
	return platformStep{"cert-manager", []command{o.helmInstall(chart, "--set", "crds.enabled=true")}}
}

// linkerdIdentityStep applies the trust anchor secret (when it is new),
// the cert-manager Issuer that signs with it and the issuer Certificate,
// then waits until cert-manager has issued it: the control plane cannot
// start without it.
func (o *platformOpts) linkerdIdentityStep() platformStep {
	manifest := o.anchorSecret + linkerdIssuerManifest
	return platformStep{"linkerd identity", []command{
		{Args: o.kubectl("apply", "-f", "-").Args, Stdin: manifest},
		o.kubectl("wait", "--for=condition=Ready", "certificate/linkerd-identity-issuer", "-n", linkerdNamespace, "--timeout", o.timeout.String()),
	}}
}

// trustAnchorSecretManifest is the secret holding a new trust anchor,
// which cert-manager's CA Issuer signs Linkerd's issuer with.
func trustAnchorSecretManifest(cert, key string) string {
	b64 := base64.StdEncoding.EncodeToString
	return `apiVersion: v1
kind: Secret
metadata:
  name: ` + trustAnchorSecret + `
  namespace: ` + linkerdNamespace + `
type: kubernetes.io/tls
data:
  tls.crt: ` + b64([]byte(cert)) + `
  tls.key: ` + b64([]byte(key)) + `
---
`
}

// linkerdIssuerManifest is the CA Issuer backed by the trust anchor and
// the issuer Certificate it keeps renewed in the secret Linkerd reads
// (identity.issuer.scheme kubernetes.io/tls).
const linkerdIssuerManifest = `apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: ` + trustAnchorSecret + `
  namespace: ` + linkerdNamespace + `
spec:
  ca:
    secretName: ` + trustAnchorSecret + `
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: linkerd-identity-issuer
  namespace: ` + linkerdNamespace + `
spec:
  secretName: linkerd-identity-issuer
  duration: ` + issuerLifetime + `
  renewBefore: ` + issuerRenewBefore + `
  issuerRef:
    name: ` + trustAnchorSecret + `
    kind: Issuer
  commonName: identity.linkerd.cluster.local
  dnsNames:
    - identity.linkerd.cluster.local
  isCA: true
  privateKey:
    algorithm: ECDSA
    rotationPolicy: Always
  usages:
    - cert sign
    - crl sign
    - server auth
    - client auth
`
