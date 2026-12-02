package pubsub

import (
	"context"
	"log/slog"
	"time"
)

// Config is the `pubsub` section of service.yaml. Every field has a
// default.
type Config struct {
	Driver         string        `yaml:"driver" default:"nats" enum:"nats,kafka,memory" doc:"Broker the service uses; main.go wires the matching adapter (weft/pubsub/nats or weft/pubsub/kafka)."`
	MaxDeliveries  int           `yaml:"max_deliveries" default:"5" doc:"Deliveries of a message, including the first, before it goes to the dead-letter subject."`
	Backoff        time.Duration `yaml:"backoff" default:"1s" doc:"Redelivery delay after the first failure; doubles each attempt up to max_backoff."`
	MaxBackoff     time.Duration `yaml:"max_backoff" default:"1m" doc:"Upper bound on the redelivery delay."`
	DeadLetter     string        `yaml:"dead_letter" default:".dlq" doc:"Suffix of the dead-letter subject (orders.created goes to orders.created.dlq); empty drops failed messages after logging them."`
	HandlerTimeout time.Duration `yaml:"handler_timeout" default:"30s" doc:"Time a handler may take for one message; the broker redelivers it if it is not settled by then."`
	Concurrency    int           `yaml:"concurrency" default:"16" doc:"Messages one subscription handles at once (Kafka: one at a time per partition)."`
}

// Handler handles one message. Returning nil acknowledges it; an error
// has it delivered again later (see Permanent). Handlers must be
// idempotent, since a message can arrive more than once.
type Handler func(ctx context.Context, m Message) error

// PublishFunc sends one message; PublishMiddleware wraps it.
type PublishFunc func(ctx context.Context, m Message) error

// Instrumentation adds telemetry to a PubSub; weft/otel provides one.
// Every field is optional.
type Instrumentation struct {
	// Inject writes the trace context of ctx into a message header.
	Inject func(ctx context.Context, header map[string]string)
	// Extract returns ctx with the trace context read from a header.
	Extract func(ctx context.Context, header map[string]string) context.Context
	// Publish wraps every publish (span and metrics).
	Publish func(PublishFunc) PublishFunc
	// Handle wraps every handler call (span and metrics).
	Handle func(sub Subscription, h Handler) Handler
}

// Option configures a PubSub.
type Option func(*PubSub)

// Source sets the ce-source header of published messages and the default
// consumer group; use the service name.
func Source(name string) Option { return func(p *PubSub) { p.source = name } }

// Logger sets the logger for failed handlers and settlements (default
// slog.Default()).
func Logger(l *slog.Logger) Option { return func(p *PubSub) { p.logger = l } }

// Instrument adds telemetry hooks.
func Instrument(i Instrumentation) Option { return func(p *PubSub) { p.inst = i } }
