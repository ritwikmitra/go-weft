package otel_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/pubsub"
)

func TestPubSubTraceFollowsMessage(t *testing.T) {
	cfg := defaults(t)
	cfg.SampleRatio = 1
	f := newFixture(t, cfg)
	inst, err := f.tel.PubSub("nats")
	if err != nil {
		t.Fatal(err)
	}
	ps := pubsub.New(pubsub.NewMemory(), config.Defaults[pubsub.Config](), pubsub.Instrument(inst))
	got := make(chan trace.SpanContext, 1)
	ps.Subscribe("orders.created", "billing", func(ctx context.Context, _ pubsub.Message) error {
		got <- trace.SpanContextFromContext(ctx)
		return nil
	})
	go func() { _ = ps.Start(context.Background()) }()
	defer func() { _ = ps.Stop(context.Background()) }()
	time.Sleep(10 * time.Millisecond)

	ctx, parent := f.tel.TracerProvider().Tracer("test").Start(context.Background(), "create order")
	if err := ps.Publish(ctx, pubsub.Message{Subject: "orders.created"}); err != nil {
		t.Fatal(err)
	}
	parent.End()
	var handled trace.SpanContext
	select {
	case handled = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("not handled")
	}
	if handled.TraceID() != parent.SpanContext().TraceID() {
		t.Fatal("handler is not in the publisher's trace")
	}
	time.Sleep(20 * time.Millisecond) // consumer span ends after the handler returns
	kinds := map[string]trace.SpanKind{}
	for _, s := range f.spans.GetSpans() {
		if s.SpanContext.TraceID() == handled.TraceID() {
			kinds[s.Name] = s.SpanKind
		}
	}
	if kinds["send orders.created"] != trace.SpanKindProducer || kinds["process orders.created"] != trace.SpanKindConsumer {
		t.Fatalf("spans %v", kinds)
	}
	if len(histogram(t, f.reader, "messaging.process.duration")) == 0 || len(histogram(t, f.reader, "messaging.client.operation.duration")) == 0 {
		t.Fatal("no messaging metrics")
	}
}

func TestCacheObserver(t *testing.T) {
	f := newFixture(t, defaults(t))
	obs, err := f.tel.CacheObserver()
	if err != nil {
		t.Fatal(err)
	}
	c, err := cache.New("users", config.Defaults[cache.Config](), cache.Options[int, int]{
		Source:   func(context.Context, int) (int, error) { return 1, nil },
		L2:       cache.NewMemory(),
		Observer: obs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, _ = c.Get(context.Background(), 1)
	}
	var rm metricdata.ResourceMetrics
	if err := f.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if sum, ok := m.Data.(metricdata.Sum[int64]); ok && m.Name == "weft.cache.events" {
				for _, dp := range sum.DataPoints {
					v, _ := dp.Attributes.Value("weft.cache.event")
					counts[v.AsString()] += dp.Value
				}
			}
		}
	}
	if counts["miss"] != 1 || counts["l2_hit"] != 1 {
		t.Fatalf("events %v", counts)
	}
	if len(histogram(t, f.reader, "weft.cache.load.duration")) == 0 {
		t.Fatal("no load duration")
	}
}
