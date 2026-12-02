package handler

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// GreetedSubject is the subject of the event published for each greeting.
const GreetedSubject = "greeter.greeted"

// greeted is the payload of a greeted event.
type greeted struct {
	Name string `json:"name"`
}

// greetedEvent returns the event for a greeting of name.
func greetedEvent(name string) pubsub.Message {
	b, _ := json.Marshal(greeted{Name: name}) // a struct of strings always marshals
	return pubsub.Message{Subject: GreetedSubject, Data: b, Header: map[string]string{"content-type": "application/json"}}
}

// OnGreeted handles greeted events. Like every handler it must be
// idempotent: a message can arrive more than once (m.ID identifies it).
// A payload that cannot be decoded goes straight to the dead-letter
// subject; any other error is retried with backoff.
func (s *GreeterService) OnGreeted(ctx context.Context, m pubsub.Message) error {
	var e greeted
	if err := json.Unmarshal(m.Data, &e); err != nil {
		return pubsub.Permanent(err)
	}
	slog.InfoContext(ctx, "greeted", slog.String("name", e.Name), slog.String("message_id", m.ID), slog.Int("attempt", m.Attempt))
	return nil
}
