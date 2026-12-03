package weft_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
)

// notListening is a server whose address never gets bound.
type notListening struct{ *fakeServer }

func (notListening) Listening() <-chan struct{} { return make(chan struct{}) }

// runApp runs app in the background and returns its result channel.
func runApp(app *weft.App) <-chan error {
	done := make(chan error, 1)
	go func() { done <- app.Run(context.Background()) }()
	return done
}

func ready(app *weft.App) bool { return app.Health().Ready(context.Background()).Ready }

func TestReadyOnlyAfterWarmup(t *testing.T) {
	var log []string
	var mu sync.Mutex
	release := make(chan struct{})
	warmer := func(ctx context.Context) error { <-release; return nil }
	app := weft.New(weft.Config{StopTimeout: time.Second}, weft.Servers(newFake("a", &log, &mu)), weft.Warmup(warmer), quiet())
	done := runApp(app)
	time.Sleep(20 * time.Millisecond)
	if ready(app) {
		t.Fatal("ready while warming up")
	}
	close(release)
	time.Sleep(20 * time.Millisecond)
	if !ready(app) {
		t.Fatal("not ready after warm-up")
	}
	app.Shutdown()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWarmupFailureStopsApp(t *testing.T) {
	var log []string
	var mu sync.Mutex
	failing := func(context.Context) error { return errors.New("postgres: connection refused") }
	app := weft.New(weft.Config{StopTimeout: time.Second}, weft.Servers(newFake("a", &log, &mu)), weft.Warmup(failing), quiet())
	err := <-runApp(app)
	if err == nil || !strings.Contains(err.Error(), "connection refused") || !strings.Contains(err.Error(), "WEFT1103") {
		t.Fatalf("err = %v", err)
	}
	if ready(app) || join(log) != "stop a" {
		t.Fatalf("ready=%v, stopped %v", ready(app), log)
	}
}

func TestWarmupWaitsForListening(t *testing.T) {
	var log []string
	var mu sync.Mutex
	cfg := weft.Config{StopTimeout: time.Second, WarmupTimeout: 50 * time.Millisecond}
	app := weft.New(cfg, weft.Servers(notListening{newFake("a", &log, &mu)}), quiet())
	if err := <-runApp(app); err == nil || !strings.Contains(err.Error(), "not listening") {
		t.Fatalf("err = %v", err)
	}
}

func TestServerFailureDuringWarmup(t *testing.T) {
	var log []string
	var mu sync.Mutex
	bad := newFake("bad", &log, &mu)
	bad.startErr = errors.New("address in use")
	waiting := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	app := weft.New(weft.Config{StopTimeout: time.Second}, weft.Servers(bad), weft.Warmup(waiting), quiet())
	if err := <-runApp(app); err == nil || err.Error() != "address in use" {
		t.Fatalf("the server's error should win over the warm-up's: %v", err)
	}
}
