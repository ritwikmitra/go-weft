package jwt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/ritwikmitra/go-weft/authn"
)

// principal maps a verified token onto the caller: the subject from
// cfg.SubjectClaim, scopes from cfg.ScopeClaim, and every claim. A token
// without a subject proves no caller and is refused.
func principal(tok jwt.Token, cfg Config) (authn.Principal, error) {
	claims := make(map[string]any, len(tok.Keys()))
	for _, k := range tok.Keys() {
		var v any
		if err := tok.Get(k, &v); err == nil {
			claims[k] = v
		}
	}
	subject, _ := claims[cfg.SubjectClaim].(string)
	if subject == "" {
		return authn.Principal{}, fmt.Errorf("token has no %q claim", cfg.SubjectClaim)
	}
	p := authn.Principal{Subject: subject, Scopes: scopes(claims[cfg.ScopeClaim]), Claims: claims}
	p.Issuer, _ = tok.Issuer()
	p.Expires, _ = tok.Expiration()
	return p, nil
}

// scopes reads a scope claim written as a space-separated string (OAuth's
// "scope") or as a list (Azure AD's and Okta's "scp").
func scopes(claim any) []string {
	switch v := claim.(type) {
	case string:
		return strings.Fields(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, s := range v {
			if str, ok := s.(string); ok {
				out = append(out, str)
			}
		}
		return out
	case []string:
		return v
	}
	return nil
}

// audienceValidator requires the token's aud to name one of accepted.
func audienceValidator(accepted []string) jwt.Validator {
	return jwt.ValidatorFunc(func(_ context.Context, tok jwt.Token) error {
		aud, _ := tok.Audience()
		for _, a := range aud {
			if slices.Contains(accepted, a) {
				return nil
			}
		}
		return errors.New("aud names none of the accepted audiences")
	})
}
