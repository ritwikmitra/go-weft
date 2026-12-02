// Package handler implements the hello API. Business logic lives here;
// the transports in gen/ call it for both HTTP and gRPC.
package handler

import (
	"context"

	"github.com/ritwikmitra/go-weft"

	hellov1 "github.com/ritwikmitra/go-weft/examples/hello/gen/hello/v1"
)

// HelloService implements hellov1.HelloServiceServer.
type HelloService struct {
	hellov1.UnimplementedHelloServiceServer
}

// NewHelloService creates the service.
func NewHelloService() *HelloService { return &HelloService{} }

// SayHello greets a person by name.
func (s *HelloService) SayHello(_ context.Context, req *hellov1.SayHelloRequest) (*hellov1.SayHelloResponse, error) {
	if req.GetName() == "" {
		return nil, weft.NewError(weft.CodeInvalidArgument, "NAME_REQUIRED", "name is required")
	}
	return &hellov1.SayHelloResponse{Message: "Hello, " + req.GetName() + "!"}, nil
}
