// Package cloudevents converts between weft pubsub messages and CloudEvents
// SDK events. weft already publishes every message as a CloudEvent in
// binary content mode (the ce-* headers); this package lets a service use
// the SDK's event type: typed attributes, extensions, validation, and
// DataAs to decode the payload.
//
//	ps.Subscribe("orders.created", "billing", cloudevents.Handler(func(ctx context.Context, e event.Event) error {
//		var o Order
//		return e.DataAs(&o)
//	}))
//
//	e := event.New()
//	e.SetType("com.example.order.created")
//	e.SetSource("orders-api")
//	_ = e.SetData(event.ApplicationJSON, order)
//	m, err := cloudevents.FromEvent("orders.created", e)
//	err = ps.Publish(ctx, m) // or enqueue m in the outbox
package cloudevents

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cloudevents/sdk-go/v2/event"
	"github.com/cloudevents/sdk-go/v2/types"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// Headers of binary content mode that are not ce-* attributes.
const (
	headerPrefix      = "ce-"
	headerContentType = "content-type"
)

// ToEvent returns the CloudEvent m carries: its ce-* headers as context
// attributes and extensions, content-type as datacontenttype, and its
// data. It fails when the result is not a valid CloudEvent (a required
// attribute is missing or malformed).
func ToEvent(m pubsub.Message) (event.Event, error) {
	e := event.New(m.Header[pubsub.HeaderSpecVersion])
	for k, v := range m.Header {
		name, ok := strings.CutPrefix(strings.ToLower(k), headerPrefix)
		if !ok {
			continue
		}
		if err := setAttribute(&e, name, v); err != nil {
			return event.Event{}, fmt.Errorf("cloudevents: header %s: %w", k, err)
		}
	}
	if ct := m.Header[headerContentType]; ct != "" {
		e.SetDataContentType(ct)
	}
	e.DataEncoded = m.Data
	if err := e.Validate(); err != nil {
		return event.Event{}, fmt.Errorf("cloudevents: %w", err)
	}
	return e, nil
}

// setAttribute sets the context attribute or extension name from its
// header value.
func setAttribute(e *event.Event, name, v string) error {
	switch name {
	case "specversion":
		return nil // chosen when the event was created
	case "id":
		e.SetID(v)
	case "source":
		e.SetSource(v)
	case "type":
		e.SetType(v)
	case "subject":
		e.SetSubject(v)
	case "dataschema":
		e.SetDataSchema(v)
	case "time":
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return err
		}
		e.SetTime(t)
	default:
		e.SetExtension(name, v)
	}
	return nil
}

// FromEvent returns a message carrying e on subject, in binary content
// mode: context attributes and extensions as ce-* headers, datacontenttype
// as content-type, and the encoded data, ready for PubSub.Publish or the
// outbox (a missing time is set when it is published). It fails when e is
// not valid.
func FromEvent(subject string, e event.Event) (pubsub.Message, error) {
	if err := e.Validate(); err != nil {
		return pubsub.Message{}, fmt.Errorf("cloudevents: %w", err)
	}
	h := map[string]string{
		pubsub.HeaderSpecVersion: e.SpecVersion(),
		pubsub.HeaderID:          e.ID(),
		pubsub.HeaderSource:      e.Source(),
		pubsub.HeaderType:        e.Type(),
	}
	optional := map[string]string{"ce-subject": e.Subject(), "ce-dataschema": e.DataSchema(), headerContentType: e.DataContentType()}
	if !e.Time().IsZero() {
		optional[pubsub.HeaderTime] = e.Time().UTC().Format(time.RFC3339Nano)
	}
	for k, v := range optional {
		if v != "" {
			h[k] = v
		}
	}
	for name, v := range e.Extensions() {
		s, err := types.Format(v)
		if err != nil {
			return pubsub.Message{}, fmt.Errorf("cloudevents: extension %s: %w", name, err)
		}
		h[headerPrefix+name] = s
	}
	return pubsub.Message{ID: e.ID(), Subject: subject, Data: e.Data(), Header: h}, nil
}

// Handler adapts h, a handler of CloudEvents, to a pubsub subscription.
// A message that is not a valid CloudEvent can never succeed, so it goes
// straight to the dead-letter subject (pubsub.Permanent).
func Handler(h func(ctx context.Context, e event.Event) error) pubsub.Handler {
	return func(ctx context.Context, m pubsub.Message) error {
		e, err := ToEvent(m)
		if err != nil {
			return pubsub.Permanent(err)
		}
		return h(ctx, e)
	}
}
