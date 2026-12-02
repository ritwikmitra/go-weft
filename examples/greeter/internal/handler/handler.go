// Package handler implements the greeter API. Business logic lives here;
// the transports in gen/ call it for both HTTP and gRPC.
package handler

import (
	"context"
	"fmt"

	"github.com/ritwikmitra/go-weft"

	greeterv1 "github.com/ritwikmitra/go-weft/examples/greeter/gen/greeter/v1"
)

// GreeterService implements greeterv1.GreeterServiceServer.
type GreeterService struct {
	greeterv1.UnimplementedGreeterServiceServer
	deps Deps
}

// NewGreeterService creates the service with the clients in d.
func NewGreeterService(d Deps) *GreeterService { return &GreeterService{deps: d} }

// SayHello greets a person by name. With a database it records the greeting
// and says how many the person has had.
func (s *GreeterService) SayHello(ctx context.Context, req *greeterv1.SayHelloRequest) (*greeterv1.SayHelloResponse, error) {
	if req.GetName() == "" {
		return nil, weft.NewError(weft.CodeInvalidArgument, "NAME_REQUIRED", "name is required")
	}
	msg := "Hello, " + req.GetName() + "!"
	if s.deps.DB != nil {
		n, err := s.recordGreeting(ctx, req.GetName())
		if err != nil {
			return nil, err
		}
		msg += fmt.Sprintf(" Greetings so far: %d.", n)
	}
	return &greeterv1.SayHelloResponse{Message: msg}, nil
}
