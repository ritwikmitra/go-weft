package cloudevents

import (
	"context"
	"testing"
	"time"

	"github.com/cloudevents/sdk-go/v2/event"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/pubsub"
)

type order struct {
	ID    string `json:"id"`
	Total int    `json:"total"`
}

func newEvent(t *testing.T) event.Event {
	e := event.New()
	e.SetID("evt-1")
	e.SetType("com.example.order.created")
	e.SetSource("orders-api")
	e.SetSubject("order/42")
	e.SetTime(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC))
	e.SetExtension("tenant", "acme")
	if err := e.SetData(event.ApplicationJSON, order{ID: "42", Total: 7}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestRoundTrip(t *testing.T) {
	m, err := FromEvent("orders.created", newEvent(t))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header["ce-tenant"] != "acme" || m.Header["content-type"] != event.ApplicationJSON || m.ID != "evt-1" {
		t.Fatalf("headers = %v", m.Header)
	}
	e, err := ToEvent(m)
	if err != nil {
		t.Fatal(err)
	}
	var o order
	if err := e.DataAs(&o); err != nil || o.Total != 7 {
		t.Fatalf("data = %+v, %v", o, err)
	}
	if e.Subject() != "order/42" || e.Extensions()["tenant"] != "acme" || !e.Time().Equal(newEvent(t).Time()) {
		t.Fatalf("event = %v", e)
	}
}

func TestToEventRejectsInvalid(t *testing.T) {
	for name, h := range map[string]map[string]string{
		"no id":    {"ce-specversion": "1.0", "ce-source": "s", "ce-type": "t"},
		"bad time": {"ce-specversion": "1.0", "ce-id": "1", "ce-source": "s", "ce-type": "t", "ce-time": "yesterday"},
	} {
		if _, err := ToEvent(pubsub.Message{Header: h}); err == nil {
			t.Errorf("%s: ToEvent accepted it", name)
		}
	}
}

func TestPublishedMessageIsAnEvent(t *testing.T) {
	var cfg pubsub.Config
	if err := config.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	ps := pubsub.New(pubsub.NewMemory(), cfg, pubsub.Source("orders-api"))
	got := make(chan event.Event, 1)
	ps.Subscribe("orders.created", "billing", Handler(func(_ context.Context, e event.Event) error {
		got <- e
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ps.Start(ctx) }()
	defer func() { _ = ps.Stop(context.Background()) }()
	time.Sleep(10 * time.Millisecond) // let the consumer subscribe
	// A plain weft message, not built with the SDK, is a valid event too.
	if err := ps.Publish(ctx, pubsub.Message{Subject: "orders.created", Data: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-got:
		if e.Source() != "orders-api" || e.Type() != "orders.created" {
			t.Fatalf("event = %v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event delivered")
	}
}

func TestInvalidEventIsPermanent(t *testing.T) {
	h := Handler(func(context.Context, event.Event) error { return nil })
	if err := h(context.Background(), pubsub.Message{}); !pubsub.IsPermanent(err) {
		t.Fatalf("err = %v, want a permanent error", err)
	}
}
