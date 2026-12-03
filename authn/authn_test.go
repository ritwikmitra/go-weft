package authn_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/authn"
	"github.com/ritwikmitra/go-weft/transport"
)

// call is the Transporter of a fake request.
type call struct {
	op string
	h  http.Header
}

func (c call) Kind() transport.Kind            { return transport.KindHTTP }
func (c call) Operation() string               { return c.op }
func (c call) RequestHeader() transport.Header { return c.h }
func (c call) ReplyHeader() transport.Header   { return http.Header{} }
func (c call) ctx() context.Context            { return transport.NewServerContext(context.Background(), c) }
func request(op, name, value string) call      { return call{op: op, h: http.Header{name: {value}}} }
func bearer(op, token string) context.Context {
	return request(op, "Authorization", "Bearer "+token).ctx()
}
func anonymous(op string) context.Context                           { return call{op: op, h: http.Header{}}.ctx() }
func tokens(f func(string) (authn.Principal, error)) authn.Verifier { return verifierFunc(f) }

type verifierFunc func(string) (authn.Principal, error)

func (f verifierFunc) Verify(_ context.Context, c string) (authn.Principal, error) { return f(c) }

// known accepts "good" as alice and refuses anything else; "down" fails as
// an unreachable issuer would.
var known = tokens(func(c string) (authn.Principal, error) {
	switch c {
	case "good":
		return authn.Principal{Subject: "alice", Scopes: []string{"orders.read"}}, nil
	case "down":
		return authn.Principal{}, errors.New("jwks: connection refused")
	}
	return authn.Principal{}, fmt.Errorf("%w: token expired", authn.ErrInvalid)
})

// caller is a handler that replies with the verified subject.
func caller(ctx context.Context, _ any) (any, error) {
	s, _ := authn.Subject(ctx)
	return s, nil
}

func serve(ctx context.Context, opts ...authn.Option) (any, error) {
	return authn.Middleware(known, opts...)(caller)(ctx, nil)
}

func code(err error) weft.Code {
	var werr *weft.Error
	if errors.As(err, &werr) {
		return werr.Code
	}
	return weft.CodeUnknown
}

func TestVerifiedCallerReachesHandler(t *testing.T) {
	got, err := serve(bearer("/o.v1.Orders/Get", "good"))
	if err != nil || got != "alice" {
		t.Fatalf("got %v, %v; want alice", got, err)
	}
}

func TestRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		ctx  context.Context
		want weft.Code
	}{
		"missing":        {anonymous("/o.v1.Orders/Get"), weft.CodeUnauthenticated},
		"other scheme":   {request("/o.v1.Orders/Get", "Authorization", "Basic Zm9vOmJhcg==").ctx(), weft.CodeUnauthenticated},
		"empty token":    {bearer("/o.v1.Orders/Get", " "), weft.CodeUnauthenticated},
		"invalid":        {bearer("/o.v1.Orders/Get", "expired"), weft.CodeUnauthenticated},
		"issuer down":    {bearer("/o.v1.Orders/Get", "down"), weft.CodeUnavailable},
		"no transporter": {context.Background(), weft.CodeUnauthenticated},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := serve(tc.ctx); code(err) != tc.want {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestInvalidCredentialHidesCause(t *testing.T) {
	_, err := serve(bearer("/o.v1.Orders/Get", "expired"))
	var werr *weft.Error
	if !errors.As(err, &werr) || werr.Message != "invalid credential (WEFT2401)" {
		t.Fatalf("err = %v, want the generic message", err)
	}
	if !errors.Is(err, authn.ErrInvalid) {
		t.Fatal("the cause is not kept for the logs")
	}
}

func TestPublicOperation(t *testing.T) {
	public := authn.Public("/grpc.health.v1.Health/Check")
	if got, err := serve(anonymous("/grpc.health.v1.Health/Check"), public); err != nil || got != "" {
		t.Fatalf("anonymous: got %v, %v; want an anonymous call", got, err)
	}
	if got, _ := serve(bearer("/grpc.health.v1.Health/Check", "good"), public); got != "alice" {
		t.Fatalf("signed in: got %v, want alice", got)
	}
	if _, err := serve(bearer("/grpc.health.v1.Health/Check", "expired"), public); code(err) != weft.CodeUnauthenticated {
		t.Fatalf("a bad credential on a public operation passed: %v", err)
	}
}

func TestAPIKeyHeader(t *testing.T) {
	got, err := serve(request("/o.v1.Orders/Get", "X-Api-Key", "good").ctx(), authn.Header("x-api-key", ""))
	if err != nil || got != "alice" {
		t.Fatalf("got %v, %v; want alice", got, err)
	}
}

func TestCanceledKeepsCode(t *testing.T) {
	v := tokens(func(string) (authn.Principal, error) { return authn.Principal{}, context.Canceled })
	_, err := authn.Middleware(v)(caller)(bearer("/o.v1.Orders/Get", "x"), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestPrincipalInContext(t *testing.T) {
	p := authn.Principal{Subject: "bob", Scopes: []string{"a", "b"}}
	got, ok := authn.FromContext(authn.NewContext(context.Background(), p))
	if !ok || got.Subject != "bob" || !got.HasScope("b") || got.HasScope("c") {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if _, ok := authn.Subject(context.Background()); ok {
		t.Fatal("an empty context has a subject")
	}
}
