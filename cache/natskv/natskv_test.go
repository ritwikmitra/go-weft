package natskv_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/natskv"
	"github.com/ritwikmitra/go-weft/config"
)

// connect uses WEFT_TEST_NATS_URL when set, and an in-process server
// otherwise.
func connect(t *testing.T) *natskv.Store {
	t.Helper()
	url := os.Getenv("WEFT_TEST_NATS_URL")
	if url == "" {
		s, err := server.NewServer(&server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		go s.Start()
		if !s.ReadyForConnections(5 * time.Second) {
			t.Fatal("nats not ready")
		}
		t.Cleanup(s.Shutdown)
		url = s.ClientURL()
	}
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	cfg := config.Defaults[natskv.Config]()
	cfg.Bucket = "test-" + t.Name()
	_ = js.DeleteKeyValue(context.Background(), cfg.Bucket)
	st, err := natskv.New(context.Background(), js, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestGetSetExpireDelete(t *testing.T) {
	s, ctx := connect(t), context.Background()
	if _, ok, err := s.Get(ctx, "users:v1:42"); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := s.Set(ctx, "users:v1:42", []byte("v"), time.Second); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := s.Get(ctx, "users:v1:42"); string(b) != "v" || !ok || err != nil {
		t.Fatalf("%q %v %v", b, ok, err)
	}
	if err := s.Delete(ctx, "users:v1:42"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, "users:v1:42"); ok {
		t.Fatal("deleted key present")
	}
	_ = s.Set(ctx, "short", []byte("v"), time.Second)
	time.Sleep(2500 * time.Millisecond)
	if _, ok, err := s.Get(ctx, "short"); ok || err != nil {
		t.Fatalf("expired key: %v %v", ok, err)
	}
}

func TestLease(t *testing.T) {
	s, ctx := connect(t), context.Background()
	token, ok, err := s.TryLease(ctx, "k:lease", 5*time.Second)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, ok, err := s.TryLease(ctx, "k:lease", 5*time.Second); ok || err != nil {
		t.Fatal("second lease", ok, err)
	}
	if err := s.ReleaseLease(ctx, "k:lease", token); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.TryLease(ctx, "k:lease", 5*time.Second); !ok || err != nil {
		t.Fatal("lease not released", ok, err)
	}
}

func TestWithCache(t *testing.T) {
	s := connect(t)
	calls := 0
	opts := cache.Options[int, string]{L2: s, Source: func(context.Context, int) (string, error) { calls++; return "v", nil }}
	for range 2 { // two replicas without L1 share the bucket
		c, err := cache.New("t", config.Defaults[cache.Config](), opts)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := c.Get(context.Background(), 1); v != "v" || err != nil {
			t.Fatal(v, err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d source calls", calls)
	}
}
