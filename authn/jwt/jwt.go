// Package jwt verifies bearer JWTs for weft/authn with jwx, against the
// keys an OpenID Connect issuer publishes:
//
//	auth:
//	  issuer: https://accounts.example.com
//	  audience: [orders-api]
//
//	verifier, err := jwt.New(ctx, cfg.Auth)
//	mw = append(mw, authn.Middleware(verifier))
//
// The key set is discovered from the issuer, refreshed in the background,
// and fetched again when a token names a key it does not have (the issuer
// rotated its keys). A token verified once is accepted from a cache until
// verified_cache_ttl or its expiry, whichever is sooner, so a busy caller
// costs a hash and a map lookup instead of a signature check.
package jwt

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/ritwikmitra/go-weft/authn"
)

// Config configures a Verifier; it is meant for an `auth:` section of
// service.yaml.
type Config struct {
	Issuer             string        `yaml:"issuer" doc:"Expected iss claim. Unless jwks_url is set, keys are discovered from <issuer>/.well-known/openid-configuration."`
	JWKSURL            string        `yaml:"jwks_url" doc:"URL of the JSON Web Key Set, instead of discovering it from the issuer."`
	Audience           []string      `yaml:"audience" doc:"Accepted aud values (this API's identifiers); a token must name at least one. Required: without it any token from the issuer, meant for any API, would pass."`
	Leeway             time.Duration `yaml:"leeway" default:"30s" doc:"Clock skew tolerated when checking exp, nbf and iat."`
	AllowNoExpiry      bool          `yaml:"allow_no_expiry" default:"false" doc:"Accept tokens without an exp claim. Off by default: such a token stays valid until the issuer stops publishing its signing key."`
	SubjectClaim       string        `yaml:"subject_claim" default:"sub" doc:"Claim that identifies the caller (authn.Principal.Subject)."`
	ScopeClaim         string        `yaml:"scope_claim" default:"scope" doc:"Claim with the granted scopes: a space-separated string (scope) or a list (scp)."`
	RefreshInterval    time.Duration `yaml:"refresh_interval" default:"15m" doc:"How often the key set is fetched again in the background."`
	MinRefreshInterval time.Duration `yaml:"min_refresh_interval" default:"1m" doc:"Least time between fetches caused by tokens that name an unknown key."`
	FetchTimeout       time.Duration `yaml:"fetch_timeout" default:"5s" doc:"Timeout of each discovery or key set request."`
	VerifiedCacheSize  int           `yaml:"verified_cache_size" default:"10000" doc:"Verified tokens remembered, so their signatures are not checked again. 0 turns the cache off."`
	VerifiedCacheTTL   time.Duration `yaml:"verified_cache_ttl" default:"1m" doc:"How long a verified token is accepted from the cache (never past its exp). Bounds how long a token signed by a key the issuer removed keeps working."`
}

// Validate reports a Config that cannot verify tokens safely: no key
// source, no audience, or keys fetched over plain HTTP from anywhere but
// this machine.
func (c *Config) Validate() error {
	switch {
	case c.Issuer == "" && c.JWKSURL == "":
		return errors.New("auth: set issuer (for OIDC discovery) or jwks_url (WEFT2403)")
	case len(c.Audience) == 0:
		return errors.New("auth.audience is required: name this API's identifier, as tokens carry it in aud (WEFT2403)")
	}
	for _, u := range []string{c.Issuer, c.JWKSURL} {
		if err := requireHTTPS(u); err != nil {
			return fmt.Errorf("auth: %w (WEFT2403)", err)
		}
	}
	return nil
}

// Verifier verifies JWTs; it implements authn.Verifier and weft.Server
// (Stop ends the background key refresh).
type Verifier struct {
	cfg      Config
	keys     keySource
	verified *verifiedCache
	done     chan struct{}
	stop     sync.Once
}

// New returns a Verifier for cfg. It discovers the key set URL (unless
// jwks_url is set) and fetches the keys, and fails with WEFT2403 when it
// cannot: a service that cannot verify any token should not report ready.
// The background refresh runs until Stop.
func New(ctx context.Context, cfg Config) (*Verifier, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	keys, err := fetchKeys(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("auth: %w (WEFT2403)", err)
	}
	return newVerifier(cfg, keys), nil
}

// NewFromKeys returns a Verifier that checks tokens against a fixed key
// set, such as a shared HMAC secret or keys from a file. Nothing is
// fetched or refreshed.
func NewFromKeys(cfg Config, keys jwk.Set) (*Verifier, error) {
	if len(cfg.Audience) == 0 {
		return nil, errors.New("auth.audience is required (WEFT2403)")
	}
	return newVerifier(cfg, staticKeys{keys}), nil
}

func newVerifier(cfg Config, keys keySource) *Verifier {
	return &Verifier{cfg: cfg, keys: keys, verified: newVerifiedCache(cfg.VerifiedCacheSize), done: make(chan struct{})}
}

// Verify returns the caller token proves. A token that is malformed,
// badly signed, expired, not yet valid, from another issuer or for
// another audience fails with an error wrapping authn.ErrInvalid.
func (v *Verifier) Verify(ctx context.Context, token string) (authn.Principal, error) {
	now := time.Now()
	if p, ok := v.verified.get(token, now); ok {
		return p, nil
	}
	tok, err := v.parse(ctx, token)
	if err != nil {
		return authn.Principal{}, fmt.Errorf("%w: %w", authn.ErrInvalid, err)
	}
	p, err := principal(tok, v.cfg)
	if err != nil {
		return authn.Principal{}, fmt.Errorf("%w: %w", authn.ErrInvalid, err)
	}
	v.verified.put(token, p, v.cacheUntil(p, now))
	return p, nil
}

// parse verifies token against the current keys and claims; when no key
// matched, it fetches the keys again (rate-limited) and retries once.
func (v *Verifier) parse(ctx context.Context, token string) (jwt.Token, error) {
	tok, err := jwt.ParseString(token, v.parseOptions(ctx)...)
	if err == nil || !signatureRefused(err) || !v.keys.refresh(ctx) {
		return tok, err
	}
	return jwt.ParseString(token, v.parseOptions(ctx)...)
}

// parseOptions checks the signature with the current key set and the
// registered claims against the config.
func (v *Verifier) parseOptions(ctx context.Context) []jwt.ParseOption {
	opts := []jwt.ParseOption{
		jwt.WithKeySet(v.keys.current(), keySetOptions()...),
		jwt.WithContext(ctx),
		jwt.WithAcceptableSkew(v.cfg.Leeway),
		jwt.WithValidator(audienceValidator(v.cfg.Audience)),
	}
	if !v.cfg.AllowNoExpiry {
		opts = append(opts, jwt.WithRequiredClaim(jwt.ExpirationKey))
	}
	if v.cfg.Issuer != "" {
		opts = append(opts, jwt.WithIssuer(v.cfg.Issuer))
	}
	return opts
}

// cacheUntil is when a token verified at now stops being served from the
// cache: verified_cache_ttl later, or at its expiry if sooner.
func (v *Verifier) cacheUntil(p authn.Principal, now time.Time) time.Time {
	until := now.Add(v.cfg.VerifiedCacheTTL)
	if !p.Expires.IsZero() && p.Expires.Before(until) {
		return p.Expires
	}
	return until
}

// Start waits until Stop, so the Verifier can be one of the App's servers.
func (v *Verifier) Start(ctx context.Context) error {
	select {
	case <-ctx.Done():
	case <-v.done:
	}
	return nil
}

// Stop ends the background key refresh.
func (v *Verifier) Stop(ctx context.Context) error {
	var err error
	v.stop.Do(func() {
		close(v.done)
		err = v.keys.close(ctx)
	})
	return err
}
