package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/transport"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

type greetReq struct{ Name string }

func newServer(t *testing.T, h weft.Handler, mw ...weft.Middleware) *whttp.Server {
	t.Helper()
	var cfg whttp.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.MaxBody = 16
	s := whttp.NewServer(cfg, whttp.Middleware(mw...))
	s.Register(whttp.Route{
		Method: "POST", Path: "/v1/greet/{name}", Operation: "/greeter.v1.Greeter/Greet",
		Decode: func(r *http.Request) (any, error) {
			if _, err := io.ReadAll(r.Body); err != nil {
				return nil, err
			}
			return &greetReq{Name: r.PathValue("name")}, nil
		},
		Handler: h,
	})
	return s
}

func TestRouteRunsMiddlewareWithTransport(t *testing.T) {
	var op string
	var kind transport.Kind
	mw := func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			op, kind = tr.Operation(), tr.Kind()
			tr.ReplyHeader().Set("X-Seen", "yes")
			return next(ctx, req)
		}
	}
	s := newServer(t, func(_ context.Context, req any) (any, error) {
		return map[string]string{"greeting": "hi " + req.(*greetReq).Name}, nil
	}, mw)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/greet/ada", strings.NewReader("{}")))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hi ada") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if op != "/greeter.v1.Greeter/Greet" || kind != transport.KindHTTP || rec.Header().Get("X-Seen") != "yes" {
		t.Fatalf("transport not visible to middleware: op=%q kind=%q", op, kind)
	}
}

func TestDecodeFailureRunsMiddleware(t *testing.T) {
	var code weft.Code
	var route, method string
	handlerCalled := false
	mw := func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			h := tr.(transport.HTTPTransporter)
			method, route = h.Method(), h.Route()
			reply, err := next(ctx, req)
			code = weft.CodeOf(err)
			return reply, err
		}
	}
	s := newServer(t, func(context.Context, any) (any, error) {
		handlerCalled = true
		return nil, nil
	}, mw)
	rec := httptest.NewRecorder()
	// The body exceeds MaxBody (16 bytes), so Decode fails.
	s.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/greet/ada", strings.NewReader(strings.Repeat("x", 64))))
	if rec.Code != http.StatusRequestEntityTooLarge && rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
	if handlerCalled {
		t.Fatal("handler ran after a decode failure")
	}
	if code == weft.CodeOK || method != "POST" || route != "/v1/greet/{name}" {
		t.Fatalf("middleware saw code=%v method=%q route=%q", code, method, route)
	}
}

func TestErrorsAreJSON(t *testing.T) {
	s := newServer(t, func(context.Context, any) (any, error) {
		return nil, weft.NewError(weft.CodeNotFound, "NO_SUCH_PERSON", "nobody called ada")
	})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/greet/ada", nil))
	var e map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != 404 || e["code"] != "NOT_FOUND" || e["reason"] != "NO_SUCH_PERSON" {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}

	s = newServer(t, func(context.Context, any) (any, error) { return nil, errors.New("password=hunter2") })
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/greet/ada", nil))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("internal error leaked: %d %s", rec.Code, rec.Body)
	}
}

func TestMaxBody(t *testing.T) {
	s := newServer(t, func(context.Context, any) (any, error) { return struct{}{}, nil })
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/greet/ada", strings.NewReader(strings.Repeat("x", 100))))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "BODY_TOO_LARGE") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func BenchmarkRoute(b *testing.B) {
	var cfg whttp.Config
	_ = config.ApplyDefaults(&cfg)
	s := whttp.NewServer(cfg)
	s.Register(whttp.Route{
		Method: "GET", Path: "/v1/ping", Operation: "/ping.v1.Ping/Ping",
		Handler: func(context.Context, any) (any, error) { return nil, nil },
		Encode:  func(w http.ResponseWriter, _ *http.Request, _ any) error { w.WriteHeader(204); return nil },
	})
	req := httptest.NewRequest("GET", "/v1/ping", nil)
	b.ReportAllocs()
	for b.Loop() {
		s.ServeHTTP(httptest.NewRecorder(), req)
	}
}
