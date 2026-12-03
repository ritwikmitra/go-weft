package jwt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
)

// maxDiscoveryBody bounds the OpenID configuration document read.
const maxDiscoveryBody = 1 << 20

// keySource holds the keys tokens are checked against.
type keySource interface {
	// current returns the key set to verify with now.
	current() jwk.Set
	// refresh fetches the keys again unless that happened recently, and
	// reports whether it did.
	refresh(ctx context.Context) bool
	close(ctx context.Context) error
}

// staticKeys is a fixed key set.
type staticKeys struct{ set jwk.Set }

func (s staticKeys) current() jwk.Set           { return s.set }
func (staticKeys) refresh(context.Context) bool { return false }
func (staticKeys) close(context.Context) error  { return nil }

// remoteKeys is a key set fetched from a URL and refreshed by jwx's cache.
type remoteKeys struct {
	cache       *jwk.Cache
	url         string
	set         jwk.CachedSet
	minInterval time.Duration
	last        atomic.Int64 // unix nanoseconds of the last forced refresh
}

// fetchKeys finds the key set URL, discovering it from the issuer unless
// cfg names it, and fetches it once before returning.
func fetchKeys(ctx context.Context, cfg Config) (*remoteKeys, error) {
	client := &http.Client{Timeout: cfg.FetchTimeout}
	url := cfg.JWKSURL
	if url == "" {
		var err error
		if url, err = discover(ctx, client, cfg.Issuer); err != nil {
			return nil, err
		}
	}
	cache, err := jwk.NewCache(context.Background(), httprc.NewClient())
	if err != nil {
		return nil, err
	}
	err = cache.Register(ctx, url,
		jwk.WithHTTPClient(client),
		jwk.WithMinInterval(cfg.MinRefreshInterval),
		jwk.WithMaxInterval(cfg.RefreshInterval))
	if err != nil {
		_ = cache.Shutdown(ctx)
		return nil, fmt.Errorf("fetch key set %s: %w", url, err)
	}
	set, err := cache.CachedSet(url)
	if err != nil {
		_ = cache.Shutdown(ctx)
		return nil, err
	}
	return &remoteKeys{cache: cache, url: url, set: set, minInterval: cfg.MinRefreshInterval}, nil
}

func (r *remoteKeys) current() jwk.Set { return r.set }

func (r *remoteKeys) refresh(ctx context.Context) bool {
	now := time.Now().UnixNano()
	last := r.last.Load()
	if now-last < int64(r.minInterval) || !r.last.CompareAndSwap(last, now) {
		return false
	}
	_, err := r.cache.Refresh(ctx, r.url)
	return err == nil
}

func (r *remoteKeys) close(ctx context.Context) error { return r.cache.Shutdown(ctx) }

// discover reads jwks_uri from issuer's OpenID configuration. The document
// must name the same issuer, as OpenID Connect Discovery requires.
func discover(ctx context.Context, client *http.Client, issuer string) (string, error) {
	url := strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("discovery: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("discovery: %s returned %s", url, resp.Status)
	}
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDiscoveryBody)).Decode(&doc); err != nil {
		return "", fmt.Errorf("discovery: %s: %w", url, err)
	}
	switch {
	case doc.Issuer != issuer:
		return "", fmt.Errorf("discovery: %s names issuer %q, want %q", url, doc.Issuer, issuer)
	case doc.JWKSURI == "":
		return "", errors.New("discovery: " + url + " has no jwks_uri")
	}
	if err := requireHTTPS(doc.JWKSURI); err != nil {
		return "", fmt.Errorf("discovery: %s: %w", url, err)
	}
	return doc.JWKSURI, nil
}

// requireHTTPS refuses a key or discovery URL that is not https, unless it
// points at this machine (a local issuer in development and tests): keys
// fetched in the clear could be replaced on the way, and with them any
// token accepted. An empty URL is not set and passes.
func requireHTTPS(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return fmt.Errorf("%q is not a URL: %w", raw, err)
	}
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); u.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil
	}
	return fmt.Errorf("%q must use https", raw)
}

// keySetOptions pick the key by the token's kid when it has one, and take
// the algorithm from the key (keys published without "alg" are common).
func keySetOptions() []any {
	return []any{jws.WithInferAlgorithmFromKey(true), jws.WithRequireKid(false)}
}

// signatureRefused reports whether err is a failed signature check, which
// a key the Verifier has not fetched yet could explain.
func signatureRefused(err error) bool {
	return errors.Is(err, jws.VerifyError()) || errors.Is(err, jws.VerificationError())
}
