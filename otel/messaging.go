package otel

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// PubSub returns the telemetry hooks for weft/pubsub. Published messages
// carry the trace context in their headers, so a handler's span joins the
// publisher's trace, also for messages relayed later from an outbox.
// Every publish gets a producer span and every handled message a consumer
// span, and their durations are recorded as the
// messaging.client.operation.duration and messaging.process.duration
// histograms. system names the broker ("nats", "kafka"), usually
// cfg.PubSub.Driver.
//
//	inst, err := tel.PubSub(cfg.PubSub.Driver)
//	ps := pubsub.New(d, cfg.PubSub, pubsub.Source(cfg.App.Name), pubsub.Instrument(inst))
func (t *Telemetry) PubSub(system string) (pubsub.Instrumentation, error) {
	m := t.mp.Meter(ScopeName)
	send, err := m.Float64Histogram("messaging.client.operation.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of messaging operations initiated by a producer or consumer client."),
		metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return pubsub.Instrumentation{}, err
	}
	process, err := m.Float64Histogram("messaging.process.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of processing operations."), metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return pubsub.Instrumentation{}, err
	}
	ms := &messaging{t: t, send: send, process: process, system: semconv.MessagingSystemKey.String(system)}
	return pubsub.Instrumentation{
		Inject: func(ctx context.Context, h map[string]string) { t.propagator.Inject(ctx, propagation.MapCarrier(h)) },
		Extract: func(ctx context.Context, h map[string]string) context.Context {
			return t.propagator.Extract(ctx, propagation.MapCarrier(h))
		},
		Publish: ms.tracePublish,
		Handle:  ms.traceHandler,
	}, nil
}

// messaging holds the instruments of one PubSub.
type messaging struct {
	t             *Telemetry
	send, process metric.Float64Histogram
	system        attribute.KeyValue
}

// tracePublish wraps next in a producer span whose parent is the trace
// context in the message (set by Prepare), then writes the producer
// span's context into the message so consumers link to it.
func (ms *messaging) tracePublish(next pubsub.PublishFunc) pubsub.PublishFunc {
	t := ms.t
	return func(ctx context.Context, m pubsub.Message) error {
		parent := t.propagator.Extract(ctx, propagation.MapCarrier(m.Header))
		attrs := []attribute.KeyValue{ms.system, semconv.MessagingOperationName("send"), semconv.MessagingDestinationName(m.Subject)}
		ctx, span := t.tracer.Start(parent, "send "+m.Subject, trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(append(attrs, semconv.MessagingOperationTypeSend, semconv.MessagingMessageID(m.ID))...))
		t.propagator.Inject(ctx, propagation.MapCarrier(m.Header))
		start := time.Now()
		err := next(ctx, m)
		ms.send.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(withErrorType(attrs, err)...))
		endSpan(span, err)
		return err
	}
}

// traceHandler wraps a handler in a consumer span (its parent comes from
// the headers, extracted by PubSub before the call).
func (ms *messaging) traceHandler(sub pubsub.Subscription, next pubsub.Handler) pubsub.Handler {
	attrs := []attribute.KeyValue{ms.system, semconv.MessagingOperationName("process"),
		semconv.MessagingDestinationTemplate(sub.Subject), semconv.MessagingConsumerGroupName(sub.Group)}
	return func(ctx context.Context, m pubsub.Message) error {
		ctx, span := ms.t.tracer.Start(ctx, "process "+sub.Subject, trace.WithSpanKind(trace.SpanKindConsumer),
			trace.WithAttributes(append(attrs, semconv.MessagingOperationTypeProcess, semconv.MessagingDestinationName(m.Subject),
				semconv.MessagingMessageID(m.ID), attribute.Int("messaging.message.attempt", m.Attempt))...))
		start := time.Now()
		err := next(ctx, m)
		ms.process.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(withErrorType(attrs, err)...))
		endSpan(span, err)
		return err
	}
}

// withErrorType returns attrs plus error.type when err is not nil.
func withErrorType(attrs []attribute.KeyValue, err error) []attribute.KeyValue {
	if err == nil {
		return attrs
	}
	return append(attrs[:len(attrs):len(attrs)], semconv.ErrorTypeKey.String(weft.CodeOf(err).String()))
}

// endSpan marks the span failed when err is not nil and ends it.
func endSpan(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		span.RecordError(err)
	}
	span.End()
}
