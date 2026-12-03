package connect_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
	weftconnect "github.com/ritwikmitra/go-weft/transport/connect"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

const echo = "/test.v1.EchoService/Echo"

// seen records what middleware observed about the last call.
type seen struct {
	op, user, msg string
	kind          transport.Kind
	code          weft.Code
}

// observe records the call and its outcome, refuses user "mallory", and
// sets a reply header.
func observe(s *seen) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			*s = seen{op: tr.Operation(), kind: tr.Kind(), user: tr.RequestHeader().Get("X-User"), msg: req.(*wrapperspb.StringValue).Value}
			if s.user == "mallory" {
				return nil, weft.NewError(weft.CodePermissionDenied, "DENIED", "no")
			}
			tr.ReplyHeader().Set("X-Served-By", "weft")
			reply, err := next(ctx, req)
			s.code = weft.CodeOf(err)
			return reply, err
		}
	}
}

// serve starts an HTTP/2 server with the echo handler mounted on a weft
// HTTP server, and returns its URL and client.
func serve(t *testing.T, s *seen) (string, *http.Client) {
	t.Helper()
	srv := whttp.NewServer(whttp.Config{})
	srv.Handle(echo, connect.NewUnaryHandler(echo, func(_ context.Context, req *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.StringValue], error) {
		switch req.Msg.Value {
		case "missing":
			return nil, weft.NewError(weft.CodeNotFound, "ECHO_NOT_FOUND", "nothing to echo")
		case "bad":
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("bad input"))
		}
		return connect.NewResponse(wrapperspb.String("echo: " + req.Msg.Value)), nil
	}, weftconnect.Middleware(observe(s))))
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts.URL, ts.Client()
}

func call(t *testing.T, url string, hc *http.Client, user, msg string, opts ...connect.ClientOption) (*connect.Response[wrapperspb.StringValue], error) {
	t.Helper()
	c := connect.NewClient[wrapperspb.StringValue, wrapperspb.StringValue](hc, url+echo, opts...)
	req := connect.NewRequest(wrapperspb.String(msg))
	req.Header().Set("X-User", user)
	return c.CallUnary(context.Background(), req)
}

func TestMiddlewareSeesTheCall(t *testing.T) {
	var s seen
	url, hc := serve(t, &s)
	for name, opts := range map[string][]connect.ClientOption{"connect": nil, "grpc": {connect.WithGRPC()}, "grpc-web": {connect.WithGRPCWeb()}} {
		res, err := call(t, url, hc, "alice", "hi", opts...)
		if err != nil || res.Msg.Value != "echo: hi" {
			t.Fatalf("%s: %v %v", name, res, err)
		}
		if s.op != echo || s.kind != transport.KindConnect || s.user != "alice" || s.msg != "hi" {
			t.Fatalf("%s: middleware saw %+v", name, s)
		}
		if res.Header().Get("X-Served-By") != "weft" {
			t.Fatalf("%s: reply header lost: %v", name, res.Header())
		}
	}
}

func TestErrorsKeepTheirCodes(t *testing.T) {
	var s seen
	url, hc := serve(t, &s)
	cases := []struct {
		user, msg string
		want      connect.Code
		reason    string
	}{
		{"alice", "missing", connect.CodeNotFound, "ECHO_NOT_FOUND"},
		{"mallory", "hi", connect.CodePermissionDenied, "DENIED"},
		{"alice", "bad", connect.CodeInvalidArgument, ""},
	}
	for _, c := range cases {
		_, err := call(t, url, hc, c.user, c.msg)
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != c.want || ce.Meta().Get("Weft-Reason") != c.reason && c.reason != "" {
			t.Fatalf("%s/%s: err = %v (meta %v), want %s", c.user, c.msg, err, ce.Meta(), c.want)
		}
	}
	// A handler's *connect.Error reaches middleware with its weft code.
	if s.code != weft.CodeInvalidArgument {
		t.Fatalf("middleware saw %s for a connect INVALID_ARGUMENT", s.code)
	}
}
