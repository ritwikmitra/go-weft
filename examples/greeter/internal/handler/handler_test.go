package handler_test

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"

	greeterv1 "github.com/ritwikmitra/go-weft/examples/greeter/gen/greeter/v1"
	"github.com/ritwikmitra/go-weft/examples/greeter/internal/handler"
)

func TestSayHello(t *testing.T) {
	s := handler.NewGreeterService(handler.Deps{})
	res, err := s.SayHello(context.Background(), &greeterv1.SayHelloRequest{Name: "Ada"})
	if err != nil || res.GetMessage() != "Hello, Ada!" {
		t.Fatalf("got %v, %v", res, err)
	}
	_, err = s.SayHello(context.Background(), &greeterv1.SayHelloRequest{})
	if weft.CodeOf(err) != weft.CodeInvalidArgument {
		t.Fatalf("empty name: err = %v", err)
	}
}

func TestSayHelloOverHTTP(t *testing.T) {
	var cfg whttp.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	srv := whttp.NewServer(cfg)
	greeterv1.RegisterGreeterServiceHTTPServer(srv, handler.NewGreeterService(handler.Deps{}))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/hello/Ada", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"message":"Hello, Ada!"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestSayHelloOverGRPC(t *testing.T) {
	var cfg wgrpc.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := wgrpc.NewServer(cfg, wgrpc.Listener(lis))
	greeterv1.RegisterGreeterServiceServer(srv, handler.NewGreeterService(handler.Deps{}))
	go func() { _ = srv.Start(context.Background()) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	})

	conn, err := wgrpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := greeterv1.NewGreeterServiceClient(conn)

	res, err := client.SayHello(context.Background(), &greeterv1.SayHelloRequest{Name: "Ada"})
	if err != nil || res.GetMessage() != "Hello, Ada!" {
		t.Fatalf("got %v, %v", res, err)
	}
	_, err = client.SayHello(context.Background(), &greeterv1.SayHelloRequest{})
	var we *weft.Error
	if !errors.As(err, &we) || we.Code != weft.CodeInvalidArgument || we.Reason != "NAME_REQUIRED" {
		t.Fatalf("empty name over gRPC: err = %v", err)
	}
}
