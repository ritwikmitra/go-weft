// Package outbox publishes messages that were stored in the same database
// transaction as a business change, so a change and its event are never
// half done (no dual writes).
//
//	// in the transaction that creates the order:
//	err := pg.Outbox().Enqueue(ctx, tx, ps.Prepare(ctx, msg))
//
//	// once per service: publish what was enqueued
//	relay := outbox.NewRelay(pg.Outbox(), ps, cfg.Outbox).WithLogger(logger)
//	app := weft.New(cfg.App, weft.Servers(ps, relay, httpSrv))
//
// The relay publishes in order and stops at the first failure, so it may
// publish a message twice (after a crash between publishing and deleting
// it) but never loses or reorders one. The message ID stays the same, so
// broker deduplication (NATS) or the handler drops the duplicate.
package outbox

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// Store holds unsent messages. weft/data/postgres provides one.
type Store interface {
	// Relay passes up to limit unsent messages, oldest first, to publish,
	// stops at the first that fails, and removes the ones that were
	// published. It returns how many it removed. Concurrent relays (one
	// per replica) must not publish the same message at the same time.
	Relay(ctx context.Context, limit int, publish func(context.Context, pubsub.Message) error) (int, error)
}

// Publisher sends a message; *pubsub.PubSub is one.
type Publisher interface {
	Publish(ctx context.Context, m pubsub.Message) error
}

// Config is the `outbox` section of service.yaml.
type Config struct {
	Interval   time.Duration `yaml:"interval" default:"200ms" doc:"How often the relay checks an empty outbox; Notify wakes it sooner."`
	Batch      int           `yaml:"batch" default:"100" doc:"Messages relayed per database transaction."`
	MaxBackoff time.Duration `yaml:"max_backoff" default:"10s" doc:"Longest wait between attempts while publishing or the database fails."`
}

// Relay moves messages from a Store to a Publisher. It is a weft.Server.
type Relay struct {
	store  Store
	pub    Publisher
	cfg    Config
	logger *slog.Logger
	wake   chan struct{}
	stop   chan struct{}
	once   sync.Once // closes stop
	done   chan struct{}
}

// NewRelay returns a relay from s to p that logs to slog.Default().
func NewRelay(s Store, p Publisher, cfg Config) *Relay {
	return &Relay{store: s, pub: p, cfg: cfg, logger: slog.Default(),
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
}

// WithLogger makes r log to l and returns r. Call it before Start.
func (r *Relay) WithLogger(l *slog.Logger) *Relay {
	r.logger = l
	return r
}

// Notify wakes the relay at once, for example right after a transaction
// that enqueued messages commits. It never blocks.
func (r *Relay) Notify() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Start relays until ctx is done or Stop is called. While publishing or
// the database fails it backs off, doubling the wait up to MaxBackoff, and
// logs WEFT1807 when the failure starts and then once a minute.
func (r *Relay) Start(ctx context.Context) error {
	defer close(r.done)
	var wait time.Duration
	var failingSince, lastLog time.Time
	for {
		n, err := r.store.Relay(ctx, r.cfg.Batch, r.pub.Publish)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			wait = min(max(2*wait, r.cfg.Interval), r.cfg.MaxBackoff)
			if failingSince.IsZero() {
				failingSince = time.Now()
			}
			if time.Since(lastLog) >= time.Minute {
				lastLog = time.Now()
				r.logger.LogAttrs(ctx, slog.LevelError, "outbox relay failing (WEFT1807)", slog.Int("sent", n),
					slog.Duration("failing_for", time.Since(failingSince).Round(time.Millisecond)), slog.String("error", err.Error()))
			}
		default:
			if !failingSince.IsZero() {
				r.logger.LogAttrs(ctx, slog.LevelInfo, "outbox relay recovered", slog.Duration("failed_for", time.Since(failingSince).Round(time.Millisecond)))
				failingSince, lastLog = time.Time{}, time.Time{}
			}
			wait = r.cfg.Interval
			if n >= r.cfg.Batch {
				wait = 0 // more are waiting
			}
		}
		if !r.sleep(ctx, wait) {
			return nil
		}
	}
}

// sleep waits d (or until Notify), reporting false if the relay should stop.
func (r *Relay) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-r.wake:
	case <-r.stop:
		return false
	case <-ctx.Done():
		return false
	}
	return true
}

// Stop ends the relay after its current batch.
func (r *Relay) Stop(ctx context.Context) error {
	r.once.Do(func() { close(r.stop) })
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
