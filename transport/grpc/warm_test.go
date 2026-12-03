package grpc_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
)

func TestWarmConnectsClient(t *testing.T) {
	conn := dial(t, serve(t))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := wgrpc.Warm(conn)(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestWarmFailsWhenUnreachable(t *testing.T) {
	lis, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := lis.Addr().String()
	_ = lis.Close() // nothing listens here any more
	conn, err := wgrpc.NewClient("passthrough:///" + addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := wgrpc.Warm(conn)(ctx); err == nil || !strings.Contains(err.Error(), "WEFT1103") {
		t.Fatalf("err = %v", err)
	}
}

func TestListeningAfterStart(t *testing.T) {
	cfg := config.Defaults[wgrpc.Config]()
	cfg.Addr = "127.0.0.1:0"
	s := wgrpc.NewServer(cfg)
	select {
	case <-s.Listening():
		t.Fatal("listening before Start")
	default:
	}
	go func() { _ = s.Start(context.Background()) }()
	defer func() { _ = s.Stop(context.Background()) }()
	select {
	case <-s.Listening():
	case <-time.After(5 * time.Second):
		t.Fatal("not listening after Start")
	}
}
