// Package admin serves operational endpoints on a separate port: liveness,
// readiness, pprof and the OpenAPI document. Keep this port off the public
// ingress.
package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft/health"
)

// Config configures the admin server.
type Config struct {
	Addr  string `yaml:"addr" default:":9091" doc:"Admin listen address (health, pprof). Do not expose publicly."`
	Pprof bool   `yaml:"pprof" default:"true" doc:"Serve /debug/pprof/."`
}

// Server is the admin HTTP server. It implements weft.Server.
type Server struct {
	cfg    Config
	srv    *http.Server
	mux    *http.ServeMux
	logger *slog.Logger

	mu  sync.Mutex
	lis net.Listener
}

// NewServer creates an admin server that reports health from h.
func NewServer(cfg Config, h *health.Checker, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.Handle("GET /livez", h.LiveHandler())
	mux.Handle("GET /readyz", h.ReadyHandler())
	if cfg.Pprof {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}
	return &Server{
		cfg: cfg, mux: mux, logger: logger,
		srv: &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second},
	}
}

// Handle adds an endpoint, for example a metrics handler.
func (s *Server) Handle(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// OpenAPI serves doc, an OpenAPI document such as the generated
// <Service>OpenAPI constant, at GET /openapi.json.
func (s *Server) OpenAPI(doc string) {
	s.mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, doc)
	})
}

// ServeHTTP lets the server be used with httptest.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Start listens and serves until Stop is called.
func (s *Server) Start(ctx context.Context) error {
	lis, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("weft/admin: listen %s: %w (WEFT1101)", s.cfg.Addr, err)
	}
	s.mu.Lock()
	s.lis = lis
	s.mu.Unlock()
	s.logger.LogAttrs(ctx, slog.LevelInfo, "admin server listening", slog.String("addr", lis.Addr().String()))
	if err := s.srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("weft/admin: %w", err)
	}
	return nil
}

// Stop shuts the server down.
func (s *Server) Stop(ctx context.Context) error { return s.srv.Shutdown(ctx) }
