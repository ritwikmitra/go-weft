package grpc_test

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	testpb "google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/resilience"
	"github.com/ritwikmitra/go-weft/transport"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
)

type testService struct {
	testpb.UnimplementedTestServiceServer
}

func (testService) EmptyCall(context.Context, *testpb.Empty) (*testpb.Empty, error) {
	return &testpb.Empty{}, nil
}

func start(t *testing.T, mw ...weft.Middleware) *ggrpc.ClientConn {
	t.Helper()
	return dial(t, serve(t, mw...))
}

func serve(t *testing.T, mw ...weft.Middleware) *bufconn.Listener {
	t.Helper()
	var cfg wgrpc.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	s := wgrpc.NewServer(cfg, wgrpc.Listener(lis), wgrpc.Middleware(mw...))
	testpb.RegisterTestServiceServer(s, testService{})
	go func() { _ = s.Start(context.Background()) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Stop(ctx)
	})
	return lis
}

func dial(t *testing.T, lis *bufconn.Listener, opts ...ggrpc.DialOption) *ggrpc.ClientConn {
	t.Helper()
	conn, err := wgrpc.NewClient("passthrough:///bufnet", append([]ggrpc.DialOption{
		ggrpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
	}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestMiddlewareSeesGRPCTransport(t *testing.T) {
	var op, tenant string
	var kind transport.Kind
	conn := start(t, func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			op, kind, tenant = tr.Operation(), tr.Kind(), tr.RequestHeader().Get("X-Tenant")
			return next(ctx, req)
		}
	})
	ctx := metadata.AppendToOutgoingContext(context.Background(), "x-tenant", "acme")
	if _, err := testpb.NewTestServiceClient(conn).EmptyCall(ctx, &testpb.Empty{}); err != nil {
		t.Fatal(err)
	}
	if op != "/grpc.testing.TestService/EmptyCall" || kind != transport.KindGRPC || tenant != "acme" {
		t.Fatalf("op=%q kind=%q tenant=%q", op, kind, tenant)
	}
}

func TestHealthBypassesMiddleware(t *testing.T) {
	called := false
	conn := start(t, func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			called = true
			return next(ctx, req)
		}
	})
	c := healthpb.NewHealthClient(conn)
	var res *healthpb.HealthCheckResponse
	var err error
	for range 50 { // wait for Start to flip status to SERVING
		if res, err = c.Check(context.Background(), &healthpb.HealthCheckRequest{}); err == nil && res.Status == healthpb.HealthCheckResponse_SERVING {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || res.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health = %v, %v", res, err)
	}
	if called {
		t.Fatal("middleware ran for a health check")
	}
}

func TestMiddlewareErrorBecomesWeftErrorOnClient(t *testing.T) {
	conn := start(t, func(weft.Handler) weft.Handler {
		return func(context.Context, any) (any, error) {
			return nil, weft.NewError(weft.CodePermissionDenied, "NO_ACCESS", "denied").WithMetadata("scope", "orders.read")
		}
	})
	_, err := testpb.NewTestServiceClient(conn).EmptyCall(context.Background(), &testpb.Empty{})
	var we *weft.Error
	if !errors.As(err, &we) || we.Code != weft.CodePermissionDenied || we.Reason != "NO_ACCESS" || we.Metadata["scope"] != "orders.read" {
		t.Fatalf("err = %#v", err)
	}
}

func TestToStatus(t *testing.T) {
	if s, _ := status.FromError(wgrpc.ToStatus(errors.New("secret"))); s.Code() != codes.Internal || s.Message() != "internal error" {
		t.Fatalf("got %v", s)
	}
	orig := status.Error(codes.Unavailable, "x")
	if !errors.Is(wgrpc.ToStatus(orig), orig) {
		t.Fatal("status error not passed through")
	}
	if wgrpc.ToStatus(nil) != nil {
		t.Fatal("nil not preserved")
	}
}

func TestClientResilienceRetriesIdempotent(t *testing.T) {
	var calls atomic.Int32
	lis := serve(t, func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			if calls.Add(1) < 3 {
				return nil, weft.NewError(weft.CodeUnavailable, "LOAD_SHED", "busy")
			}
			return next(ctx, req)
		}
	})
	var cfg resilience.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Retry.BaseBackoff = time.Millisecond
	c := resilience.NewClient("test", cfg, resilience.Policies{"/grpc.testing.TestService/EmptyCall": {Idempotent: true}})
	conn := dial(t, lis, wgrpc.Resilience(c))
	if _, err := testpb.NewTestServiceClient(conn).EmptyCall(context.Background(), &testpb.Empty{}); err != nil {
		t.Fatalf("not retried: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("%d calls", calls.Load())
	}
	// Not idempotent: one attempt, and the error is a *weft.Error.
	calls.Store(0)
	_, err := testpb.NewTestServiceClient(conn).UnaryCall(context.Background(), &testpb.SimpleRequest{})
	var we *weft.Error
	if !errors.As(err, &we) || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}
