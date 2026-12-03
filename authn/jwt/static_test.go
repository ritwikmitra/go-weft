package jwt

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/ritwikmitra/go-weft/authn"
)

// hmacVerifier verifies HS256 tokens signed with a shared secret.
func hmacVerifier(t testing.TB) (*Verifier, jwk.Key) {
	key, err := jwk.Import([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	set := jwk.NewSet()
	_ = set.AddKey(key)
	cfg := Config{Audience: []string{"api"}, SubjectClaim: "sub", ScopeClaim: "scp", VerifiedCacheSize: 10, VerifiedCacheTTL: time.Minute}
	v, err := NewFromKeys(cfg, set)
	if err != nil {
		t.Fatal(err)
	}
	return v, key
}

func hmacToken(t testing.TB, key jwk.Key, scp any) string {
	tok, err := jwt.NewBuilder().Subject("svc").Audience([]string{"api"}).Expiration(time.Now().Add(time.Hour)).Claim("scp", scp).Build()
	if err != nil {
		t.Fatal(err)
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.HS256(), key))
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

func TestStaticKeysAndScopeList(t *testing.T) {
	v, key := hmacVerifier(t)
	p, err := v.Verify(context.Background(), hmacToken(t, key, []string{"a", "b"}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Scopes, []string{"a", "b"}) || p.Claims["sub"] != "svc" {
		t.Fatalf("principal = %+v", p)
	}
}

func TestStaticKeysRefuseOtherSecret(t *testing.T) {
	v, _ := hmacVerifier(t)
	other, _ := jwk.Import([]byte("another-secret-another-secret-00"))
	if _, err := v.Verify(context.Background(), hmacToken(t, other, "a")); !errors.Is(err, authn.ErrInvalid) {
		t.Fatalf("err = %v, want authn.ErrInvalid", err)
	}
}

func TestNewFromKeysNeedsAudience(t *testing.T) {
	if _, err := NewFromKeys(Config{}, jwk.NewSet()); err == nil {
		t.Fatal("NewFromKeys accepted a config without audience")
	}
}

func TestVerifiedCacheEviction(t *testing.T) {
	c := newVerifiedCache(10)
	now := time.Now()
	for i := range 25 {
		c.put(string(rune('a'+i)), authn.Principal{}, now.Add(time.Minute))
	}
	if n := len(c.entries); n > 10 {
		t.Fatalf("cache holds %d entries, max 10", n)
	}
	off := newVerifiedCache(0)
	off.put("x", authn.Principal{}, now.Add(time.Minute))
	if _, ok := off.get("x", now); ok {
		t.Fatal("a disabled cache returned an entry")
	}
}

func TestStopIsIdempotent(t *testing.T) {
	v, _ := hmacVerifier(t)
	done := make(chan error, 1)
	go func() { done <- v.Start(context.Background()) }()
	for range 2 {
		if err := v.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func BenchmarkVerify(b *testing.B) {
	is := newIssuer(b)
	for name, size := range map[string]int{"cached": 100, "uncached": 0} {
		cfg := testConfig(is)
		cfg.VerifiedCacheSize = size
		v := newTestVerifier(b, cfg)
		token := is.sign(b, nil)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := v.Verify(context.Background(), token); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
