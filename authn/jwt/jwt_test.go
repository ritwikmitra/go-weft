package jwt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/ritwikmitra/go-weft/authn"
)

// issuer is a fake OpenID provider: discovery, a key set, and signing.
type issuer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	keys []jwk.Key // private keys; the key set publishes their public halves
}

func newIssuer(t testing.TB) *issuer {
	is := &issuer{}
	is.rotate(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": is.srv.URL, "jwks_uri": is.srv.URL + "/keys"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(is.publicSet(t))
	})
	is.srv = httptest.NewServer(mux)
	t.Cleanup(is.srv.Close)
	return is
}

// rotate adds a new signing key; tokens are signed with the newest.
func (is *issuer) rotate(t testing.TB) {
	raw, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := jwk.Import(raw)
	if err != nil {
		t.Fatal(err)
	}
	is.mu.Lock()
	defer is.mu.Unlock()
	_ = k.Set(jwk.KeyIDKey, time.Now().Format(time.RFC3339Nano))
	is.keys = append(is.keys, k)
}

func (is *issuer) publicSet(t testing.TB) jwk.Set {
	is.mu.Lock()
	defer is.mu.Unlock()
	set := jwk.NewSet()
	for _, k := range is.keys {
		pub, err := k.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		_ = set.AddKey(pub)
	}
	return set
}

// sign returns a token from this issuer for audience "orders-api", with
// edit applied to its claims.
func (is *issuer) sign(t testing.TB, edit func(b *jwt.Builder)) string {
	b := jwt.NewBuilder().Issuer(is.srv.URL).Subject("alice").Audience([]string{"orders-api"}).
		Expiration(time.Now().Add(time.Hour)).Claim("scope", "orders.read orders.write")
	if edit != nil {
		edit(b)
	}
	tok, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	is.mu.Lock()
	key := is.keys[len(is.keys)-1]
	is.mu.Unlock()
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.ES256(), key))
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

func testConfig(is *issuer) Config {
	return Config{
		Issuer: is.srv.URL, Audience: []string{"orders-api"}, Leeway: time.Second,
		SubjectClaim: "sub", ScopeClaim: "scope",
		RefreshInterval: time.Hour, MinRefreshInterval: 0, FetchTimeout: 2 * time.Second,
		VerifiedCacheSize: 100, VerifiedCacheTTL: time.Minute,
	}
}

func newTestVerifier(t testing.TB, cfg Config) *Verifier {
	v, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Stop(context.Background()) })
	return v
}

func TestVerifiesDiscoveredIssuer(t *testing.T) {
	is := newIssuer(t)
	v := newTestVerifier(t, testConfig(is))
	p, err := v.Verify(context.Background(), is.sign(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if p.Subject != "alice" || p.Issuer != is.srv.URL || !p.HasScope("orders.write") || p.Expires.IsZero() {
		t.Fatalf("principal = %+v", p)
	}
}

func TestRefusesBadTokens(t *testing.T) {
	is := newIssuer(t)
	other := newIssuer(t)
	v := newTestVerifier(t, testConfig(is))
	for name, token := range map[string]string{
		"expired":        is.sign(t, func(b *jwt.Builder) { b.Expiration(time.Now().Add(-time.Minute)) }),
		"not yet valid":  is.sign(t, func(b *jwt.Builder) { b.NotBefore(time.Now().Add(time.Minute)) }),
		"other audience": is.sign(t, func(b *jwt.Builder) { b.Audience([]string{"billing-api"}) }),
		"other issuer":   is.sign(t, func(b *jwt.Builder) { b.Issuer("https://evil.example") }),
		"no subject":     is.sign(t, func(b *jwt.Builder) { b.Subject("") }),
		"foreign key":    other.sign(t, func(b *jwt.Builder) { b.Issuer(is.srv.URL) }),
		"malformed":      "not.a.jwt",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := v.Verify(context.Background(), token); !errors.Is(err, authn.ErrInvalid) {
				t.Fatalf("err = %v, want authn.ErrInvalid", err)
			}
		})
	}
}

func TestFetchesRotatedKey(t *testing.T) {
	is := newIssuer(t)
	v := newTestVerifier(t, testConfig(is))
	is.rotate(t) // the verifier has not seen this key
	if _, err := v.Verify(context.Background(), is.sign(t, nil)); err != nil {
		t.Fatalf("token signed with the rotated key: %v", err)
	}
}

func TestUnknownKeyRefreshIsRateLimited(t *testing.T) {
	is := newIssuer(t)
	cfg := testConfig(is)
	cfg.MinRefreshInterval = time.Hour
	v := newTestVerifier(t, cfg)
	if v.keys.refresh(context.Background()) != true {
		t.Fatal("the first forced refresh did not run")
	}
	if v.keys.refresh(context.Background()) {
		t.Fatal("a second forced refresh within min_refresh_interval ran")
	}
}

func TestCachedTokenSkipsVerification(t *testing.T) {
	is := newIssuer(t)
	v := newTestVerifier(t, testConfig(is))
	token := is.sign(t, nil)
	if _, err := v.Verify(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.verified.get(token, time.Now()); !ok {
		t.Fatal("a verified token was not cached")
	}
	if _, ok := v.verified.get(token, time.Now().Add(2*time.Minute)); ok {
		t.Fatal("a token was served from the cache past verified_cache_ttl")
	}
}

func TestDiscoveryMustNameIssuer(t *testing.T) {
	is := newIssuer(t)
	cfg := testConfig(is)
	cfg.Issuer = is.srv.URL + "/"
	if _, err := New(context.Background(), cfg); err == nil {
		t.Fatal("New accepted a discovery document for another issuer")
	}
}

func TestConfigValidate(t *testing.T) {
	for name, cfg := range map[string]Config{
		"no source":   {Audience: []string{"a"}},
		"no audience": {Issuer: "https://issuer"},
	} {
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
}
