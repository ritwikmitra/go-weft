package grpc

import (
	"context"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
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
