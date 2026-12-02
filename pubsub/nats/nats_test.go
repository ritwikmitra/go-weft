package nats_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/pubsub"
	natsps "github.com/ritwikmitra/go-weft/pubsub/nats"
)

// startServer runs an in-process NATS server with JetStream.
func startServer(t *testing.T) string {
	t.Helper()
	s, err := server.NewServer(&server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(s.Shutdown)
	return s.ClientURL()
}

func connect(t *testing.T) *natsps.Driver {
	t.Helper()
	cfg := config.Defaults[natsps.Config]()
	cfg.URL, cfg.Stream, cfg.Subjects = startServer(t), "ORDERS", []string{"orders.>"}
	d, err := natsps.Connect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newPubSub(t *testing.T, d *natsps.Driver, subscribe func(*pubsub.PubSub)) *pubsub.PubSub {
	t.Helper()
	cfg := config.Defaults[pubsub.Config]()
	cfg.Backoff, cfg.MaxBackoff, cfg.MaxDeliveries = 10*time.Millisecond, 20*time.Millisecond, 2
	ps := pubsub.New(d, cfg, pubsub.Source("test"))
	subscribe(ps)
	errc := make(chan error, 1)
	go func() { errc <- ps.Start(context.Background()) }()
	t.Cleanup(func() {
		if err := ps.Stop(context.Background()); err != nil {
			t.Error(err)
		}
		if err := <-errc; err != nil {
			t.Error(err)
		}
	})
	time.Sleep(100 * time.Millisecond) // consumers created
	return ps
}

func recv(t *testing.T, ch <-chan pubsub.Message) pubsub.Message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
		return pubsub.Message{}
	}
}

func TestPublishConsumeDedup(t *testing.T) {
	got := make(chan pubsub.Message, 4)
	ps := newPubSub(t, connect(t), func(ps *pubsub.PubSub) {
		ps.Subscribe("orders.created", "billing", func(_ context.Context, m pubsub.Message) error { got <- m; return nil })
	})
	m := pubsub.Message{ID: "order-1", Subject: "orders.created", Data: []byte("x"), Header: map[string]string{"tenant": "acme"}}
	for range 2 { // the second publish is a duplicate
		if err := ps.Publish(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	r := recv(t, got)
	if r.ID != "order-1" || string(r.Data) != "x" || r.Header["tenant"] != "acme" || r.Attempt != 1 || r.Header[pubsub.HeaderSource] != "test" {
		t.Fatalf("%+v", r)
	}
	select {
	case r := <-got:
		t.Fatalf("duplicate delivered: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRetryAndDeadLetter(t *testing.T) {
	var attempts atomic.Int32
	dlq := make(chan pubsub.Message, 1)
	ps := newPubSub(t, connect(t), func(ps *pubsub.PubSub) {
		ps.Subscribe("orders.paid", "shipping", func(context.Context, pubsub.Message) error {
			attempts.Add(1)
			return errors.New("warehouse down")
		})
		ps.Subscribe("orders.paid.dlq", "ops", func(_ context.Context, m pubsub.Message) error { dlq <- m; return nil })
	})
	if err := ps.Publish(context.Background(), pubsub.Message{Subject: "orders.paid"}); err != nil {
		t.Fatal(err)
	}
	m := recv(t, dlq)
	if attempts.Load() != 2 || m.Header[pubsub.HeaderDeadLetterError] != "warehouse down" {
		t.Fatalf("attempts %d, %+v", attempts.Load(), m)
	}
}

func TestPublishWithoutStreamFails(t *testing.T) {
	d := connect(t)
	defer func() { _ = d.Close() }()
	if err := d.Publish(context.Background(), pubsub.Message{ID: "1", Subject: "nowhere"}); err == nil {
		t.Fatal("publish to a subject no stream holds succeeded")
	}
	if err := d.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBroadcaster(t *testing.T) {
	d := connect(t)
	defer func() { _ = d.Close() }()
	b := natsps.NewBroadcaster(d.Conn())
	got := make(chan string, 1)
	stop, err := b.Subscribe("weft.cache.inval.users", func(msg []byte) { got <- string(msg) })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	_ = d.Conn().Flush()
	if err := b.Broadcast(context.Background(), "weft.cache.inval.users", []byte("42")); err != nil {
		t.Fatal(err)
	}
	select {
	case k := <-got:
		if k != "42" {
			t.Fatal(k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no invalidation")
	}
}

func TestConsumerRecreatedAfterDelete(t *testing.T) {
	d := connect(t)
	got := make(chan pubsub.Message, 1)
	ps := newPubSub(t, d, func(ps *pubsub.PubSub) {
		ps.Subscribe("orders.shipped", "mail", func(_ context.Context, m pubsub.Message) error { got <- m; return nil })
	})
	if err := d.Unwrap().DeleteConsumer(context.Background(), "ORDERS", "mail__orders_shipped"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := ps.Publish(context.Background(), pubsub.Message{Subject: "orders.shipped"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(15 * time.Second):
		t.Fatal("subscription did not recover after its consumer was deleted")
	}
}
