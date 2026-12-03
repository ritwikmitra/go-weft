// Package http is the weft HTTP transport, built on net/http.
//
// Generated code (protoc-gen-weft-http) registers one Route per RPC method.
// Each route runs the same weft.Middleware chain as the gRPC transport.
// Hand-written routes can be added with Handle; any net/http middleware
// works with them unchanged.
package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/transport"
)

// Config is the HTTP server configuration. Every field has a default.
type Config struct {
	Addr              string        `yaml:"addr" default:":8080" doc:"Listen address."`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout" default:"5s" doc:"Time allowed to read request headers."`
	ReadTimeout       time.Duration `yaml:"read_timeout" default:"30s" doc:"Time allowed to read the whole request."`
	WriteTimeout      time.Duration `yaml:"write_timeout" default:"30s" doc:"Time allowed to write the response."`
	IdleTimeout       time.Duration `yaml:"idle_timeout" default:"120s" doc:"Keep-alive idle timeout."`
	MaxBody           config.Bytes  `yaml:"max_body" default:"4MiB" doc:"Maximum request body size."`
	H2C               bool          `yaml:"h2c" default:"true" doc:"Accept HTTP/2 without TLS (inside the mesh, which provides mTLS)."`
}

// Route binds one HTTP method and path to an operation. Generated code
// fills it in; Decode and Encode use protojson.
type Route struct {
	Method    string // "GET", "POST", ...
	Path      string // net/http pattern path, e.g. "/v1/orders/{id}"
	Operation string // full RPC name, e.g. "/orders.v1.Orders/GetOrder"
	Decode    func(r *http.Request) (any, error)
	Handler   weft.Handler
	Encode    func(w http.ResponseWriter, r *http.Request, reply any) error
}

// Server is an HTTP server that implements weft.Server.
type Server struct {
	cfg    Config
	mux    *http.ServeMux
	srv    *http.Server
	chain  weft.Middleware
	logger *slog.Logger

	mu        sync.Mutex
	lis       net.Listener
	listening chan struct{} // closed once lis is bound
	bound     sync.Once
}

// Option configures a Server.
type Option func(*Server)

// Middleware sets the middleware chain for generated routes. The first
// middleware is the outermost.
func Middleware(m ...weft.Middleware) Option { return func(s *Server) { s.chain = weft.Chain(m...) } }

// Logger sets the logger used for encode failures.
func Logger(l *slog.Logger) Option { return func(s *Server) { s.logger = l } }

// Listener makes the server use lis instead of listening on Config.Addr.
func Listener(lis net.Listener) Option { return func(s *Server) { s.lis = lis } }

// NewServer creates a Server. Register routes before calling Start.
func NewServer(cfg Config, opts ...Option) *Server {
	s := &Server{cfg: cfg, mux: http.NewServeMux(), chain: weft.Chain(), logger: slog.Default(), listening: make(chan struct{})}
	for _, o := range opts {
		o(s)
	}
	s.srv = &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		Protocols:         new(http.Protocols),
	}
	s.srv.Protocols.SetHTTP1(true)
	s.srv.Protocols.SetUnencryptedHTTP2(cfg.H2C)
	return s
}

// Register adds a route. The middleware chain is composed once here, not
// per request.
func (s *Server) Register(rt Route) {
	h := s.chain(rt.Handler)
	// A request that fails to decode still runs through the chain, so
	// logging and telemetry count it; the handler just returns the error.
	failed := s.chain(func(_ context.Context, req any) (any, error) { return nil, req.(decodeFailure).err })
	maxBody := int64(s.cfg.MaxBody)
	s.mux.HandleFunc(rt.Method+" "+rt.Path, func(w http.ResponseWriter, r *http.Request) {
		if maxBody > 0 && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		ctx := transport.NewServerContext(r.Context(), &httpTransport{
			op: rt.Operation, method: rt.Method, route: rt.Path, req: r.Header, reply: w.Header(),
		})
		var req any
		if rt.Decode != nil {
			var err error
			if req, err = rt.Decode(r); err != nil {
				_, err = failed(ctx, decodeFailure{decodeError(err)})
				WriteError(w, err)
				return
			}
		}
		reply, err := h(ctx, req)
		if err != nil {
			WriteError(w, err)
			return
		}
		encode := rt.Encode
		if encode == nil {
			encode = encodeJSON
		}
		if err := encode(w, r, reply); err != nil {
			s.logger.LogAttrs(ctx, slog.LevelError, "encode reply failed",
				slog.String("operation", rt.Operation), slog.String("error", err.Error()))
		}
	})
}

// Handle registers a hand-written handler, for example "GET /static/".
// It bypasses the weft middleware chain; wrap it with net/http middleware.
func (s *Server) Handle(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// ServeHTTP lets the server be used directly with httptest.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Start listens and serves until Stop is called.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.lis == nil {
		lis, err := net.Listen("tcp", s.cfg.Addr)
		if err != nil {
			s.mu.Unlock()
			return fmt.Errorf("weft/http: listen %s: %w (WEFT1101)", s.cfg.Addr, err)
		}
		s.lis = lis
	}
	lis := s.lis
	s.mu.Unlock()
	s.srv.BaseContext = func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	s.logger.LogAttrs(ctx, slog.LevelInfo, "http server listening", slog.String("addr", lis.Addr().String()))
	s.bound.Do(func() { close(s.listening) }) // the bound listener queues connections until Serve accepts
	if err := s.srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("weft/http: %w", err)
	}
	return nil
}

// Stop stops accepting connections and waits for in-flight requests.
func (s *Server) Stop(ctx context.Context) error { return s.srv.Shutdown(ctx) }

// Listening returns a channel that is closed once Start has bound its
// address; the App reports ready only after that (weft.Listening).
func (s *Server) Listening() <-chan struct{} { return s.listening }

// Addr returns the listening address once started, or the configured one.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lis != nil {
		return s.lis.Addr().String()
	}
	return s.cfg.Addr
}

// WriteError writes err as a JSON weft.Error with the matching status code.
func WriteError(w http.ResponseWriter, err error) {
	e := weft.FromError(err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.HTTPStatus())
	_ = json.NewEncoder(w).Encode(e)
}

func decodeError(err error) error {
	var we *weft.Error
	if errors.As(err, &we) {
		return we
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return weft.Errorf(weft.CodeInvalidArgument, "BODY_TOO_LARGE", "request body exceeds %d bytes (WEFT1201)", mbe.Limit)
	}
	return weft.Wrap(err, weft.CodeInvalidArgument, "BAD_REQUEST", "invalid request: "+err.Error()+" (WEFT1201)")
}

func encodeJSON(w http.ResponseWriter, _ *http.Request, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

// decodeFailure is the request value passed through the chain when the
// body or parameters could not be decoded.
type decodeFailure struct{ err error }

type httpTransport struct {
	op, method, route string
	req, reply        http.Header
}

func (t *httpTransport) Method() string { return t.method }
func (t *httpTransport) Route() string  { return t.route }

func (t *httpTransport) Kind() transport.Kind            { return transport.KindHTTP }
func (t *httpTransport) Operation() string               { return t.op }
func (t *httpTransport) RequestHeader() transport.Header { return t.req }
func (t *httpTransport) ReplyHeader() transport.Header   { return t.reply }
