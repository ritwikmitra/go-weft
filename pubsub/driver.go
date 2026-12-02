package pubsub

import (
	"context"
	"strings"
	"time"
)

// Driver is a broker adapter. PubSub adds IDs, headers, telemetry,
// retries and dead-lettering on top, so every adapter behaves the same.
type Driver interface {
	// Publish sends m and returns once the broker has stored it.
	Publish(ctx context.Context, m Message) error
	// Consume receives messages for sub and calls handle for each, up to
	// sub.Concurrency at once. It returns nil once ctx is done and every
	// handle call has returned, or an error if the subscription cannot be
	// set up or fails.
	Consume(ctx context.Context, sub Subscription, handle func(context.Context, Delivery)) error
	// Close releases the broker connection. PubSub calls it last, after
	// every Consume has returned.
	Close() error
}

// Delivery is a received message and the way to settle it. PubSub settles
// every delivery exactly once.
type Delivery interface {
	// Message returns the message, with Attempt set.
	Message() Message
	// Ack marks the message as handled.
	Ack() error
	// Nak asks the broker to deliver the message again after delay.
	Nak(delay time.Duration) error
}

// Subscription is what a Driver needs to consume one subject.
type Subscription struct {
	// Subject is the subject (NATS wildcards allowed) or topic.
	Subject string
	// Group names the durable consumer (NATS) or consumer group (Kafka).
	// Each message goes to one member of each group.
	Group string
	// Concurrency is the most messages handled at once.
	Concurrency int
	// AckWait is how long the broker waits for a settlement before it
	// delivers the message again.
	AckWait time.Duration
}

// consumerChars maps the characters NATS consumer names cannot hold.
var consumerChars = strings.NewReplacer(".", "_", "*", "any", ">", "all")

// ConsumerName is the durable consumer name for a group's subscription to
// subject, unique per group and subject: "billing" on "orders.*" is
// "billing__orders_any". The NATS driver names its consumers this way, and
// `weft gen` uses it to point KEDA at their lag.
func ConsumerName(group, subject string) string {
	return consumerChars.Replace(group + "__" + subject)
}
