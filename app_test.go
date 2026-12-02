package weft_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
)

type fakeServer struct {
	name     string
	startErr error
	stop     chan struct{}
	once     sync.Once
	log      *[]string
	mu       *sync.Mutex
}

func newFake(name string, log *[]string, mu *sync.Mutex) *fakeServer {
	return &fakeServer{name: name, stop: make(chan struct{}), log: log, mu: mu}
}

func (f *fakeServer) Start(ctx context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	<-f.stop
	return nil
}

func (f *fakeServer) Stop(context.Context) error {
	f.mu.Lock()
	*f.log = append(*f.log, "stop "+f.name)
	f.mu.Unlock()
	f.once.Do(func() { close(f.stop) })
	return nil
}

func quiet() weft.Option { return weft.Logger(slog.New(slog.NewTextHandler(io.Discard, nil))) }

func TestAppStopsInReverseOrder(t *testing.T) {
	var log []string
	var mu sync.Mutex
	a, b := newFake("a", &log, &mu), newFake("b", &log, &mu)
	app := weft.New(weft.Config{StopTimeout: time.Second}, weft.Servers(a, b), quiet())
	done := make(chan error)
	go func() { done <- app.Run(context.Background()) }()
	time.Sleep(20 * time.Millisecond)
	if !app.Health().Ready(context.Background()).Ready {
		t.Fatal("app not ready while running")
	}
	app.Shutdown()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if join(log) != "stop b,stop a" {
		t.Fatalf("stop order = %v", log)
	}
	if app.Health().Ready(context.Background()).Ready {
		t.Fatal("app still ready after shutdown")
	}
}

func TestAppReturnsStartError(t *testing.T) {
	var log []string
	var mu sync.Mutex
	bad := newFake("bad", &log, &mu)
	bad.startErr = errors.New("address in use")
	ok := newFake("ok", &log, &mu)
	app := weft.New(weft.Config{StopTimeout: time.Second}, weft.Servers(ok, bad), quiet())
	if err := app.Run(context.Background()); err == nil || err.Error() != "address in use" {
		t.Fatalf("err = %v", err)
	}
}
