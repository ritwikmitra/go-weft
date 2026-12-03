// Package mcp serves a service's RPCs as Model Context Protocol tools, so
// AI agents can call them. A method opts in with its weft.v1 option
// (mcp: true); protoc-gen-weft-http then generates <Service>MCPTools.
//
//	tools := hellov1.HelloServiceMCPTools(svc)
//	srv := mcp.NewServer(cfg.MCP, tools, mcp.Name(cfg.App.Name, cfg.App.Version), mcp.Middleware(mw...))
//	app := weft.New(cfg.App, weft.Servers(..., srv))
//
// Tool calls run through the same middleware chain as HTTP and gRPC
// requests (telemetry, authentication, rate limits, timeouts), with
// transport kind "mcp". The endpoint speaks streamable HTTP at /mcp.
package mcp

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft"
)

// Config is the `mcp` section of service.yaml.
type Config struct {
	Addr           string        `yaml:"addr" default:":9092" doc:"Listen address of the MCP endpoint (streamable HTTP at /mcp). Expose it like any API: only to allowed callers."`
	SessionTimeout time.Duration `yaml:"session_timeout" default:"10m" doc:"Close an agent's session after this long without a request, so abandoned sessions do not pile up in memory; 0 keeps them until the agent closes them."`
}

// Tool is one RPC exposed as an MCP tool. Generated code fills it in.
type Tool struct {
	Name        string // e.g. "hello_say_hello"
	Description string // the method's proto comment
	Operation   string // full RPC name, "/hello.v1.HelloService/SayHello"
	InputSchema string // JSON Schema of the request message
	Idempotent  bool   // from the weft.v1 policy; a hint to agents
	// New returns an empty request message to decode arguments into.
	New func() proto.Message
	// Handler calls the service method with the decoded request.
	Handler weft.Handler
}

// Server serves tools over streamable HTTP. It is a weft.Server.
type Server struct {
	cfg     Config
	tools   []Tool
	chain   weft.Middleware
	impl    sdk.Implementation
	logger  *slog.Logger
	srv     *http.Server
	lis     net.Listener
	started chan struct{}
}

// Option configures a Server.
type Option func(*Server)

// Middleware sets the chain each tool call runs through; pass the same
// middleware as the HTTP and gRPC servers.
func Middleware(m ...weft.Middleware) Option { return func(s *Server) { s.chain = weft.Chain(m...) } }

// Name sets the server name and version that agents see (use app.name and
// app.version).
func Name(name, version string) Option {
	return func(s *Server) { s.impl = sdk.Implementation{Name: name, Version: version} }
}

// Logger sets the logger (default slog.Default()).
func Logger(l *slog.Logger) Option { return func(s *Server) { s.logger = l } }

// Listener serves on l instead of listening on cfg.Addr (tests).
func Listener(l net.Listener) Option { return func(s *Server) { s.lis = l } }

// NewServer returns a server for tools.
func NewServer(cfg Config, tools []Tool, opts ...Option) *Server {
	s := &Server{cfg: cfg, tools: tools, chain: weft.Chain(), impl: sdk.Implementation{Name: "weft", Version: "dev"},
		logger: slog.Default(), started: make(chan struct{})}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Handler returns the MCP endpoint as an http.Handler, for mounting it on
// another server. Requests a browser sends from another origin are refused
// (403), so a web page cannot call tools with a user's network access, and
// idle sessions close after session_timeout. Request bodies are capped by
// the SDK (DefaultMaxRequestBodyBytes).
func (s *Server) Handler() http.Handler {
	mcpServer := sdk.NewServer(&s.impl, nil)
	for _, t := range s.tools {
		mcpServer.AddTool(t.sdkTool(), s.call(t))
	}
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return mcpServer },
		&sdk.StreamableHTTPOptions{SessionTimeout: s.cfg.SessionTimeout})
	mux := http.NewServeMux()
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(h))
	return mux
}

// Start serves /mcp until Stop. It fails if the address cannot be bound
// (WEFT1101).
func (s *Server) Start(context.Context) error {
	lis := s.lis
	if lis == nil {
		var err error
		if lis, err = net.Listen("tcp", s.cfg.Addr); err != nil {
			close(s.started)
			return weft.Wrap(err, weft.CodeUnavailable, "LISTEN_FAILED", "weft/mcp: listen "+s.cfg.Addr+" (WEFT1101)")
		}
	}
	// No WriteTimeout: a session's event stream stays open while it is used.
	s.srv = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	close(s.started)
	s.logger.Info("mcp server listening", slog.String("addr", lis.Addr().String()), slog.Int("tools", len(s.tools)))
	if err := s.srv.Serve(lis); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Listening returns a channel that is closed once Start has bound its
// address, or failed to, which Start reports (weft.Listening).
func (s *Server) Listening() <-chan struct{} { return s.started }

// Stop finishes in-flight tool calls, until ctx is done.
func (s *Server) Stop(ctx context.Context) error {
	select {
	case <-s.started:
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.srv == nil {
		return nil
	}
	return s.srv.Shutdown(ctx)
}
