package http_test

import (
	"context"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

func TestListeningAfterStart(t *testing.T) {
	cfg := config.Defaults[whttp.Config]()
	cfg.Addr = "127.0.0.1:0"
	s := whttp.NewServer(cfg)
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
