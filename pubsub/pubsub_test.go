package pubsub_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/pubsub"
)

func testConfig(t *testing.T) pubsub.Config {
	t.Helper()
	var c pubsub.Config
	if err := config.ApplyDefaults(&c); err != nil {
		t.Fatal(err)
	}
	c.Backoff, c.MaxBackoff, c.MaxDeliveries = time.Millisecond, 4*time.Millisecond, 3
	return c
}

// run starts ps and returns a function that stops it.
func run(t *testing.T, ps *pubsub.PubSub) {
	t.Helper()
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
	time.Sleep(10 * time.Millisecond) // let consumers subscribe
}

func receive(t *testing.T, ch <-chan pubsub.Message) pubsub.Message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("no message")
		return pubsub.Message{}
	}
}

func TestPublishSubscribe(t *testing.T) {
	ps := pubsub.New(pubsub.NewMemory(), testConfig(t), pubsub.Source("orders"))
	got := make(chan pubsub.Message, 1)
	ps.Subscribe("orders.*", "", func(_ context.Context, m pubsub.Message) error { got <- m; return nil })
	run(t, ps)
	hdr := map[string]string{"x": "1"}
	if err := ps.Publish(context.Background(), pubsub.Message{Subject: "orders.created", Data: []byte("hi"), Header: hdr}); err != nil {
		t.Fatal(err)
	}
	m := receive(t, got)
	if string(m.Data) != "hi" || m.Attempt != 1 || m.ID == "" || m.Header[pubsub.HeaderID] != m.ID ||
		m.Header[pubsub.HeaderSource] != "orders" || m.Header[pubsub.HeaderType] != "orders.created" || m.Header["x"] != "1" {
		t.Fatalf("%+v", m)
	}
	if len(hdr) != 1 {
		t.Fatal("caller's header map was modified")
	}
}

func TestRetryThenDeadLetter(t *testing.T) {
	ps := pubsub.New(pubsub.NewMemory(), testConfig(t))
	var attempts atomic.Int32
	ps.Subscribe("jobs", "workers", func(context.Context, pubsub.Message) error {
		attempts.Add(1)
		return errors.New("boom")
	})
	dlq := make(chan pubsub.Message, 1)
	ps.Subscribe("jobs.dlq", "ops", func(_ context.Context, m pubsub.Message) error { dlq <- m; return nil })
	run(t, ps)
	if err := ps.Publish(context.Background(), pubsub.Message{ID: "m1", Subject: "jobs"}); err != nil {
		t.Fatal(err)
	}
	m := receive(t, dlq)
	if attempts.Load() != 3 || m.ID != "m1.dlq" || m.Header[pubsub.HeaderDeadLetterError] != "boom" ||
		m.Header[pubsub.HeaderDeadLetterSubject] != "jobs" || m.Header[pubsub.HeaderDeadLetterGroup] != "workers" {
		t.Fatalf("attempts %d, %+v", attempts.Load(), m)
	}
}

func TestPermanentAndPanicSkipRetries(t *testing.T) {
	ps := pubsub.New(pubsub.NewMemory(), testConfig(t))
	var attempts atomic.Int32
	ps.Subscribe("bad", "g", func(context.Context, pubsub.Message) error {
		attempts.Add(1)
		return pubsub.Permanent(errors.New("cannot decode"))
	})
	ps.Subscribe("panics", "g", func(_ context.Context, m pubsub.Message) error {
		if m.Attempt == 1 {
			panic("nil map")
		}
		return nil
	})
	dlq := make(chan pubsub.Message, 2)
	ps.Subscribe("*.dlq", "ops", func(_ context.Context, m pubsub.Message) error { dlq <- m; return nil })
	run(t, ps)
	_ = ps.Publish(context.Background(), pubsub.Message{Subject: "bad"})
	_ = ps.Publish(context.Background(), pubsub.Message{Subject: "panics"})
	if m := receive(t, dlq); m.Subject != "bad.dlq" || attempts.Load() != 1 {
		t.Fatalf("attempts %d, %+v", attempts.Load(), m)
	}
	select {
	case m := <-dlq:
		t.Fatalf("panicking message was dead-lettered instead of retried: %+v", m)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestInstrumentation(t *testing.T) {
	var published, handled atomic.Int32
	inst := pubsub.Instrumentation{
		Inject: func(_ context.Context, h map[string]string) { h["traceparent"] = "00-abc" },
		Extract: func(ctx context.Context, h map[string]string) context.Context {
			return context.WithValue(ctx, ctxKey{}, h["traceparent"])
		},
		Publish: func(next pubsub.PublishFunc) pubsub.PublishFunc {
			return func(ctx context.Context, m pubsub.Message) error { published.Add(1); return next(ctx, m) }
		},
		Handle: func(_ pubsub.Subscription, next pubsub.Handler) pubsub.Handler {
			return func(ctx context.Context, m pubsub.Message) error { handled.Add(1); return next(ctx, m) }
		},
	}
	ps := pubsub.New(pubsub.NewMemory(), testConfig(t), pubsub.Instrument(inst))
	got := make(chan any, 1)
	ps.Subscribe("a", "g", func(ctx context.Context, _ pubsub.Message) error { got <- ctx.Value(ctxKey{}); return nil })
	run(t, ps)
	_ = ps.Publish(context.Background(), pubsub.Message{Subject: "a"})
	select {
	case v := <-got:
		if v != "00-abc" || published.Load() != 1 || handled.Load() != 1 {
			t.Fatalf("trace %v, published %d, handled %d", v, published.Load(), handled.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("no message")
	}
}

type ctxKey struct{}

func TestStopClosesDriver(t *testing.T) {
	ps := pubsub.New(pubsub.NewMemory(), testConfig(t))
	if err := ps.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := ps.Publish(context.Background(), pubsub.Message{Subject: "a"}); err == nil {
		t.Fatal("publish after Stop succeeded")
	}
}

func TestMatchSubject(t *testing.T) {
	for _, c := range []struct {
		pattern, subject string
		want             bool
	}{
		{"a.b", "a.b", true}, {"a.b", "a.c", false}, {"a.*", "a.b", true}, {"a.*", "a.b.c", false},
		{"a.>", "a.b.c", true}, {"a.>", "a", false}, {"*.dlq", "x.dlq", true}, {"a.b.c", "a.b", false},
	} {
		if got := pubsub.MatchSubject(c.pattern, c.subject); got != c.want {
			t.Errorf("MatchSubject(%q, %q) = %v", c.pattern, c.subject, got)
		}
	}
}

func TestConsumerName(t *testing.T) {
	if got := pubsub.ConsumerName("billing", "orders.*.>"); got != "billing__orders_any_all" {
		t.Fatal(got)
	}
}
