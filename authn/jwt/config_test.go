package jwt

import (
	"context"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwt"
)

// noExpiry is a token from is without an exp claim.
func noExpiry(t *testing.T, is *issuer) jwt.Token {
	tok, err := jwt.NewBuilder().Issuer(is.srv.URL).Subject("alice").Audience([]string{"orders-api"}).Build()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestAllowNoExpiry(t *testing.T) {
	is := newIssuer(t)
	cfg := testConfig(is)
	cfg.AllowNoExpiry = true
	v := newTestVerifier(t, cfg)
	if _, err := v.Verify(context.Background(), is.signToken(t, noExpiry(t, is))); err != nil {
		t.Fatalf("allow_no_expiry: %v", err)
	}
}

func TestConfigValidate(t *testing.T) {
	for name, cfg := range map[string]Config{
		"no source":    {Audience: []string{"a"}},
		"no audience":  {Issuer: "https://issuer"},
		"http issuer":  {Issuer: "http://issuer.example", Audience: []string{"a"}},
		"http key set": {JWKSURL: "http://10.0.0.1/keys", Audience: []string{"a"}},
		"other scheme": {JWKSURL: "file:///etc/keys.json", Audience: []string{"a"}},
	} {
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
	for _, ok := range []string{"https://issuer.example", "http://localhost:8080", "http://127.0.0.1:9000/keys", "http://[::1]/"} {
		if err := (&Config{JWKSURL: ok, Audience: []string{"a"}}).Validate(); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}
