package kafka_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/pubsub"
	"github.com/ritwikmitra/go-weft/pubsub/kafka"
)

func connect(t *testing.T) *kafka.Driver {
	t.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	cfg := config.Defaults[kafka.Config]()
	cfg.Brokers, cfg.Topics, cfg.Partitions = c.ListenAddrs(), []string{"orders.created", "orders.paid"}, 2
	d, err := kafka.Connect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func start(t *testing.T, d *kafka.Driver, subscribe func(*pubsub.PubSub)) *pubsub.PubSub {
	t.Helper()
	cfg := config.Defaults[pubsub.Config]()
	cfg.Backoff, cfg.MaxBackoff, cfg.MaxDeliveries = 10*time.Millisecond, 20*time.Millisecond, 3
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
	return ps
}

func recv(t *testing.T, ch <-chan pubsub.Message) pubsub.Message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(10 * time.Second):
		t.Fatal("no message")
		return pubsub.Message{}
	}
}

func TestPublishConsume(t *testing.T) {
	got := make(chan pubsub.Message, 1)
	ps := start(t, connect(t), func(ps *pubsub.PubSub) {
		ps.Subscribe("orders.created", "billing", func(_ context.Context, m pubsub.Message) error { got <- m; return nil })
	})
	err := ps.Publish(context.Background(), pubsub.Message{ID: "o1", Subject: "orders.created", Data: []byte("x"),
		Header: map[string]string{kafka.HeaderKey: "customer-7"}})
	if err != nil {
		t.Fatal(err)
	}
	m := recv(t, got)
	if m.ID != "o1" || string(m.Data) != "x" || m.Attempt != 1 || m.Header[pubsub.HeaderSource] != "test" {
		t.Fatalf("%+v", m)
	}
}

func TestRetryInPlaceThenDeadLetter(t *testing.T) {
	var attempts atomic.Int32
	dlq := make(chan pubsub.Message, 1)
	ps := start(t, connect(t), func(ps *pubsub.PubSub) {
		ps.Subscribe("orders.paid", "shipping", func(_ context.Context, m pubsub.Message) error {
			attempts.Store(int32(m.Attempt))
			return errors.New("warehouse down")
		})
		ps.Subscribe("orders.paid.dlq", "ops", func(_ context.Context, m pubsub.Message) error { dlq <- m; return nil })
	})
	if err := ps.Publish(context.Background(), pubsub.Message{Subject: "orders.paid"}); err != nil {
		t.Fatal(err)
	}
	m := recv(t, dlq)
	if attempts.Load() != 3 || m.Header[pubsub.HeaderDeadLetterSubject] != "orders.paid" {
		t.Fatalf("attempts %d, %+v", attempts.Load(), m)
	}
}
