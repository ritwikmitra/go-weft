package grpc

import (
	"context"
	"fmt"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/ritwikmitra/go-weft/resilience"
)

// NewClient creates a client connection to target, for example
// "dns:///orders.default.svc:9090". Inside the mesh the connection is plain
// text: the mesh adds mTLS. Errors returned by RPCs are *weft.Error.
func NewClient(target string, opts ...ggrpc.DialOption) (*ggrpc.ClientConn, error) {
	base := []ggrpc.DialOption{
		ggrpc.WithTransportCredentials(insecure.NewCredentials()),
		ggrpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *ggrpc.ClientConn, invoker ggrpc.UnaryInvoker, o ...ggrpc.CallOption) error {
			if err := invoker(ctx, method, req, reply, cc, o...); err != nil {
				return FromStatus(err)
			}
			return nil
		}),
	}
	return ggrpc.NewClient(target, append(base, opts...)...)
}

// Resilience protects calls made on the connection with c: the callee's
// declared timeouts, c's breaker, and budgeted retries of idempotent
// methods.
//
//	orders := resilience.NewClient("orders", cfg.Resilience, ordersv1.OrdersServicePolicies)
//	conn, err := wgrpc.NewClient("dns:///orders:9090", wgrpc.Resilience(orders))
func Resilience(c *resilience.Client) ggrpc.DialOption {
	return ggrpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *ggrpc.ClientConn, invoker ggrpc.UnaryInvoker, o ...ggrpc.CallOption) error {
		return c.Call(ctx, method, func(ctx context.Context) error {
			if err := invoker(ctx, method, req, reply, cc, o...); err != nil {
				return FromStatus(err) // the breaker and retry classify weft codes
			}
			return nil
		})
	})
}

// Warm returns a weft.Warmer that connects conn and waits until it is
// ready, so the first RPCs do not pay for name resolution and the dial.
// The warmer fails (WEFT1103) if conn is not ready when ctx is done;
// failed attempts are retried with backoff until then.
//
//	app := weft.New(cfg.App, weft.Warmup(wgrpc.Warm(ordersConn)), ...)
func Warm(conn *ggrpc.ClientConn) func(context.Context) error {
	return func(ctx context.Context) error {
		conn.Connect()
		for state := conn.GetState(); state != connectivity.Ready; state = conn.GetState() {
			if !conn.WaitForStateChange(ctx, state) {
				return fmt.Errorf("weft/grpc: %s is %s: %w (WEFT1103)", conn.CanonicalTarget(), state, ctx.Err())
			}
		}
		return nil
	}
}
