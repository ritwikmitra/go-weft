package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Linkerd identity. weft creates the trust anchor, the root every proxy
// trusts, once; cert-manager signs the issuer with it and renews the
// issuer daily, and Linkerd's identity service picks each new issuer up.
// Replacing the trust anchor would cut off every running proxy, so a
// re-install always keeps the one in the cluster.
const (
	trustAnchorLifetime = 10 * 365 * 24 * time.Hour
	trustAnchorSecret   = "linkerd-trust-anchor"
	// issuerLifetime and issuerRenewBefore follow Linkerd's cert-manager
	// guide: a 48h issuer renewed 25h before it expires.
	issuerLifetime    = "48h0m0s"
	issuerRenewBefore = "25h0m0s"
)

// linkerdIdentityPlaceholder stands for the trust anchor in a dry run.
var linkerdIdentityPlaceholder = identityValues("<generated>/ca.crt")

// identityValues are the control plane's helm values: trust the anchor at
// anchorPath (the chart publishes it to proxies as the trust roots
// ConfigMap) and read the issuer from the kubernetes.io/tls secret that
// cert-manager keeps renewed.
func identityValues(anchorPath string) []string {
	return []string{
		"--set-file", "identityTrustAnchorsPEM=" + anchorPath,
		"--set", "identity.issuer.scheme=kubernetes.io/tls",
	}
}

// prepareLinkerdIdentity reads the trust anchor from the cluster, or
// creates one (applied as a secret by the "linkerd identity" step), and
// writes its certificate to a temporary file for helm. A control plane
// installed without cert-manager has no anchor secret to sign issuers
// with, so it is refused. Failures are WEFT2201.
func (o *platformOpts) prepareLinkerdIdentity() error {
	anchorPEM, err := o.existingTrustAnchor()
	if err != nil {
		return err
	}
	if anchorPEM == "" {
		cert, key, err := newTrustAnchor()
		if err != nil {
			return fmt.Errorf("linkerd trust anchor (WEFT2201): %w", err)
		}
		anchorPEM, o.anchorSecret = cert, trustAnchorSecretManifest(cert, key)
	}
	dir, err := os.MkdirTemp("", "weft-linkerd-")
	if err != nil {
		return fmt.Errorf("linkerd trust anchor (WEFT2201): %w", err)
	}
	path := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(path, []byte(anchorPEM), 0o600); err != nil {
		return fmt.Errorf("linkerd trust anchor (WEFT2201): %w", err)
	}
	o.identity = identityValues(path)
	return nil
}

// existingTrustAnchor returns the PEM certificate of the trust anchor in
// the cluster, or "" when there is none and no control plane either.
func (o *platformOpts) existingTrustAnchor() (string, error) {
	out, err := output(o.kubectl("get", "secret", trustAnchorSecret, "-n", linkerdNamespace, "-o", "jsonpath={.data.tls\\.crt}"))
	if err == nil && out != "" {
		pemBytes, err := base64.StdEncoding.DecodeString(out)
		return string(pemBytes), err
	}
	status := []string{"helm", "status", "linkerd-control-plane", "-n", linkerdNamespace}
	if o.context != "" {
		status = append(status, "--kube-context", o.context)
	}
	if _, err := output(command{Args: status}); err == nil {
		return "", errors.New("linkerd is installed without the " + trustAnchorSecret + " secret that cert-manager signs issuers with (WEFT2201): create it from your trust anchor's certificate and key (kubectl create secret tls), then run install again")
	}
	return "", nil
}

// newTrustAnchor creates an ECDSA P-256 root CA for Linkerd and returns
// its certificate and key, PEM-encoded.
func newTrustAnchor() (cert, key string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	tmpl := caTemplate("root.linkerd.cluster.local", trustAnchorLifetime, 1)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return "", "", err
	}
	return pemBlock("CERTIFICATE", der), pemBlock("EC PRIVATE KEY", keyDER), nil
}

// caTemplate is a CA certificate for name, valid for lifetime, that may
// sign CAs down to maxPathLen levels below it.
func caTemplate(name string, lifetime time.Duration, maxPathLen int) *x509.Certificate {
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	now := time.Now()
	return &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(lifetime),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: maxPathLen, MaxPathLenZero: maxPathLen == 0,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
}

func pemBlock(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}
