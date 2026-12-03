// Package grpc is the weft gRPC transport, built on grpc-go.
//
// It runs the same weft.Middleware chain as the HTTP transport, maps
// *weft.Error to a gRPC status with a google.rpc.ErrorInfo detail, and
// registers the standard gRPC health service.
package grpc

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/transport"
)

// Config is the gRPC server configuration. Every field has a default.
type Config struct {
	Addr             string        `yaml:"addr" default:":9090" doc:"Listen address."`
	MaxRecvMsg       config.Bytes  `yaml:"max_recv_msg" default:"4MiB" doc:"Maximum inbound message size."`
	MaxSendMsg       config.Bytes  `yaml:"max_send_msg" default:"4MiB" doc:"Maximum outbound message size."`
	MaxHeaderList    config.Bytes  `yaml:"max_header_list" default:"1MiB" doc:"Maximum size of a request's metadata (headers), as for HTTP; grpc-go's own default is 16MiB."`
	Keepalive        time.Duration `yaml:"keepalive" default:"30s" doc:"Ping idle clients after this long."`
	KeepaliveTimeout time.Duration `yaml:"keepalive_timeout" default:"10s" doc:"Close the connection if a ping is not answered in this time."`
	MaxConnectionAge time.Duration `yaml:"max_connection_age" default:"0s" doc:"Close connections after this age so clients rebalance; 0 disables."`
	Reflection       bool          `yaml:"reflection" default:"true" doc:"Serve gRPC reflection, used by grpcurl and agents to discover methods."`
}

// Server is a gRPC server that implements weft.Server. It embeds
// *grpc.Server, so generated Register functions accept it directly.
type Server struct {
	*ggrpc.Server
	cfg    Config
	chain  weft.Middleware
	logger *slog.Logger
	health *health.Server
	extra  []ggrpc.ServerOption

	mu        sync.Mutex
	lis       net.Listener
	listening chan struct{} // closed once lis is bound
	bound     sync.Once
}

// Option configures a Server.
type Option func(*Server)

// Middleware sets the middleware chain. The first middleware is the outermost.
func Middleware(m ...weft.Middleware) Option { return func(s *Server) { s.chain = weft.Chain(m...) } }

// Logger sets the logger.
func Logger(l *slog.Logger) Option { return func(s *Server) { s.logger = l } }

// Listener makes the server use lis instead of listening on Config.Addr.
func Listener(lis net.Listener) Option { return func(s *Server) { s.lis = lis } }

// ServerOptions passes extra grpc.ServerOptions (escape hatch).
func ServerOptions(o ...ggrpc.ServerOption) Option {
	return func(s *Server) { s.extra = append(s.extra, o...) }
}

// NewServer creates a Server. Register services on it before Start.
func NewServer(cfg Config, opts ...Option) *Server {
	s := &Server{cfg: cfg, chain: weft.Chain(), logger: slog.Default(), health: health.NewServer(), listening: make(chan struct{})}
	for _, o := range opts {
		o(s)
	}
	gopts := []ggrpc.ServerOption{
		ggrpc.MaxRecvMsgSize(int(cfg.MaxRecvMsg)),
		ggrpc.MaxSendMsgSize(int(cfg.MaxSendMsg)),
		ggrpc.KeepaliveParams(keepalive.ServerParameters{
			Time: cfg.Keepalive, Timeout: cfg.KeepaliveTimeout, MaxConnectionAge: cfg.MaxConnectionAge,
		}),
		ggrpc.ChainUnaryInterceptor(s.unary),
		ggrpc.ChainStreamInterceptor(s.stream),
	}
	if cfg.MaxHeaderList > 0 {
		gopts = append(gopts, ggrpc.MaxHeaderListSize(uint32(min(cfg.MaxHeaderList, math.MaxUint32))))
	}
	s.Server = ggrpc.NewServer(append(gopts, s.extra...)...)
	healthpb.RegisterHealthServer(s.Server, s.health)
	if cfg.Reflection {
		reflection.Register(s.Server)
	}
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	return s
}

// Start listens and serves until Stop is called.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.lis == nil {
		lis, err := net.Listen("tcp", s.cfg.Addr)
		if err != nil {
			s.mu.Unlock()
			return fmt.Errorf("weft/grpc: listen %s: %w (WEFT1101)", s.cfg.Addr, err)
		}
		s.lis = lis
	}
	lis := s.lis
	s.mu.Unlock()
	for name := range s.GetServiceInfo() {
		s.health.SetServingStatus(name, healthpb.HealthCheckResponse_SERVING)
	}
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	s.logger.LogAttrs(ctx, slog.LevelInfo, "grpc server listening", slog.String("addr", lis.Addr().String()))
	s.bound.Do(func() { close(s.listening) }) // the bound listener queues connections until Serve accepts
	if err := s.Serve(lis); err != nil {
		return fmt.Errorf("weft/grpc: %w", err)
	}
	return nil
}

// Stop reports NOT_SERVING, then drains in-flight RPCs until ctx is done,
// after which remaining RPCs are cancelled.
func (s *Server) Stop(ctx context.Context) error {
	s.health.Shutdown()
	done := make(chan struct{})
	go func() { s.GracefulStop(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		s.Server.Stop()
	}
	return nil
}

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

func (s *Server) unary(ctx context.Context, req any, info *ggrpc.UnaryServerInfo, handler ggrpc.UnaryHandler) (any, error) {
	if infraMethod(info.FullMethod) {
		return handler(ctx, req)
	}
	md, _ := metadata.FromIncomingContext(ctx)
	tr := &grpcTransport{op: info.FullMethod, req: header(md), reply: header{}}
	ctx = transport.NewServerContext(ctx, tr)
	h := s.chain(weft.Handler(handler))
	reply, err := h(ctx, req)
	if len(tr.reply) > 0 {
		_ = ggrpc.SetHeader(ctx, metadata.MD(tr.reply))
	}
	return reply, ToStatus(err)
}

// stream sets the transport context for streaming RPCs. Middleware is
// unary-only in milestone 1.
func (s *Server) stream(srv any, ss ggrpc.ServerStream, info *ggrpc.StreamServerInfo, handler ggrpc.StreamHandler) error {
	md, _ := metadata.FromIncomingContext(ss.Context())
	tr := &grpcTransport{op: info.FullMethod, req: header(md), reply: header{}}
	return ToStatus(handler(srv, &wrappedStream{ServerStream: ss, ctx: transport.NewServerContext(ss.Context(), tr)}))
}

// infraMethod reports whether method belongs to the health or reflection
// services. Those bypass the middleware chain, so probes do not show up in
// request logs, traces and metrics.
func infraMethod(method string) bool {
	return strings.HasPrefix(method, "/grpc.health.v1.") || strings.HasPrefix(method, "/grpc.reflection.")
}

type wrappedStream struct {
	ggrpc.ServerStream
	ctx context.Context
}

func (w *wrappedStream) Context() context.Context { return w.ctx }

// header adapts gRPC metadata to transport.Header. Keys are lower-cased.
type header metadata.MD

func (h header) Get(k string) string {
	if v := h[strings.ToLower(k)]; len(v) > 0 {
		return v[0]
	}
	return ""
}
func (h header) Set(k, v string)          { h[strings.ToLower(k)] = []string{v} }
func (h header) Add(k, v string)          { k = strings.ToLower(k); h[k] = append(h[k], v) }
func (h header) Values(k string) []string { return h[strings.ToLower(k)] }

// Keys lists the keys, which makes header an OpenTelemetry TextMapCarrier.
func (h header) Keys() []string {
	ks := make([]string, 0, len(h))
	for k := range h {
		ks = append(ks, k)
	}
	return ks
}

type grpcTransport struct {
	op         string
	req, reply header
}

func (t *grpcTransport) Kind() transport.Kind            { return transport.KindGRPC }
func (t *grpcTransport) Operation() string               { return t.op }
func (t *grpcTransport) RequestHeader() transport.Header { return t.req }
func (t *grpcTransport) ReplyHeader() transport.Header   { return t.reply }
