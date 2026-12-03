package authz_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/authz"
	"github.com/ritwikmitra/go-weft/transport"
)

// call is a gRPC request to op with the given headers.
type call struct {
	op string
	h  http.Header
}

func (c call) Kind() transport.Kind            { return transport.KindGRPC }
func (c call) Operation() string               { return c.op }
func (c call) RequestHeader() transport.Header { return c.h }
func (c call) ReplyHeader() transport.Header   { return http.Header{} }
func (c call) ctx() context.Context            { return transport.NewServerContext(context.Background(), c) }

func asUser(user, op string) context.Context {
	return call{op: op, h: http.Header{"X-User": {user}}}.ctx()
}

func anonymous(op string) context.Context { return call{op: op, h: http.Header{}}.ctx() }

func ok(context.Context, any) (any, error) { return "done", nil }

// allowFunc is an Authorizer from a function.
type allowFunc func(authz.Request) (bool, error)

func policy(f func(authz.Request) (bool, error)) authz.Authorizer { return allowFunc(f) }

func (f allowFunc) Allow(_ context.Context, r authz.Request) (bool, error) { return f(r) }

func TestMiddlewareDecisions(t *testing.T) {
	var seen authz.Request
	admins := policy(func(r authz.Request) (bool, error) {
		seen = r
		return r.Subject == "alice" || r.Operation == "/shop.v1.Shop/List", nil
	})
	h := authz.Middleware(admins, authz.HeaderSubject("x-user"))(ok)
	cases := []struct {
		name string
		ctx  context.Context
		want weft.Code
	}{
		{"allowed subject", asUser("alice", "/shop.v1.Shop/Delete"), weft.CodeOK},
		{"denied subject", asUser("bob", "/shop.v1.Shop/Delete"), weft.CodePermissionDenied},
		{"anonymous denied", anonymous("/shop.v1.Shop/Delete"), weft.CodeUnauthenticated},
		{"anonymous on a public operation", anonymous("/shop.v1.Shop/List"), weft.CodeOK},
	}
	for _, c := range cases {
		if _, err := h(c.ctx, "msg"); weft.CodeOf(err) != c.want {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
	if seen.Message != "msg" || seen.Operation != "/shop.v1.Shop/List" {
		t.Fatalf("request passed to the authorizer: %+v", seen)
	}
}

func TestMiddlewareFailsClosed(t *testing.T) {
	broken := policy(func(authz.Request) (bool, error) { return true, errors.New("policy store down") })
	h := authz.Middleware(broken, authz.HeaderSubject("x-user"))(ok)
	if _, err := h(asUser("alice", "/a.B/C"), nil); weft.CodeOf(err) != weft.CodeUnavailable {
		t.Fatalf("err = %v, want UNAVAILABLE", err)
	}
	cancelled := policy(func(authz.Request) (bool, error) { return false, context.Canceled })
	h = authz.Middleware(cancelled, authz.HeaderSubject("x-user"))(ok)
	if _, err := h(asUser("alice", "/a.B/C"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's cancellation", err)
	}
}

func TestHeaderSubjectWithoutTransport(t *testing.T) {
	if s, found := authz.HeaderSubject("x-user")(context.Background()); found || s != "" {
		t.Fatalf("subject %q found=%v outside a request", s, found)
	}
}
