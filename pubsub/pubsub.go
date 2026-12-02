package pubsub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft"
)

// PubSub publishes messages and runs subscriptions on a Driver. It is safe
// for concurrent use.
type PubSub struct {
	driver  Driver
	cfg     Config
	source  string
	logger  *slog.Logger
	inst    Instrumentation
	publish PublishFunc

	mu      sync.Mutex
	subs    []subscription
	cancel  context.CancelFunc
	stopped chan struct{} // closed when Start returns; nil before Start
}

type subscription struct {
	Subscription
	handler Handler
}

// New returns a PubSub that sends and receives through d with the
// settings in cfg.
func New(d Driver, cfg Config, opts ...Option) *PubSub {
	p := &PubSub{driver: d, cfg: cfg, logger: slog.Default()}
	for _, o := range opts {
		o(p)
	}
	p.publish = d.Publish
	if p.inst.Publish != nil {
		p.publish = p.inst.Publish(p.publish)
	}
	return p
}

// Driver returns the broker adapter, for features beyond PubSub (each
// adapter has Unwrap for its native client).
func (p *PubSub) Driver() Driver { return p.driver }

// Publish prepares m (see Prepare) and sends it, returning once the broker
// has stored it. Failures are UNAVAILABLE errors (WEFT1801).
func (p *PubSub) Publish(ctx context.Context, m Message) error {
	m = p.Prepare(ctx, m)
	if err := p.publish(ctx, m); err != nil {
		return weft.Wrap(err, weft.CodeUnavailable, "PUBLISH_FAILED", "publish to "+m.Subject+" failed (WEFT1801)")
	}
	return nil
}

// Prepare returns a copy of m with the ID, the CloudEvents headers and the
// trace context of ctx filled in where they are missing. Publish calls it;
// call it yourself to store a message (for example in an outbox) that is
// published later exactly as if it were published now.
func (p *PubSub) Prepare(ctx context.Context, m Message) Message {
	m = m.withHeader()
	m.ID = cmp.Or(m.ID, m.Header[HeaderID])
	if m.ID == "" {
		m.ID = NewID()
	}
	m.Header[HeaderID] = m.ID
	m.setDefault(HeaderSource, p.source)
	m.setDefault(HeaderType, m.Subject)
	m.setDefault(HeaderSpecVersion, "1.0")
	m.setDefault(HeaderTime, time.Now().UTC().Format(time.RFC3339Nano))
	if p.inst.Inject != nil && m.Header["traceparent"] == "" {
		p.inst.Inject(ctx, m.Header)
	}
	return m
}

// Subscribe registers h for messages on subject, shared among the members
// of group (empty means the Source name). Call it before Start.
func (p *PubSub) Subscribe(subject, group string, h Handler) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subs = append(p.subs, subscription{Subscription{
		Subject: subject, Group: cmp.Or(group, p.source),
		Concurrency: max(1, p.cfg.Concurrency), AckWait: p.cfg.HandlerTimeout,
	}, h})
}

// Start runs every subscription until ctx is done or Stop is called, and
// returns once all handlers have returned. It fails (WEFT1802) if a
// subscription cannot start or breaks, stopping the others.
func (p *PubSub) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p.mu.Lock()
	p.cancel, p.stopped = cancel, make(chan struct{})
	subs := slices.Clone(p.subs)
	p.mu.Unlock()
	defer close(p.stopped)

	errs := make([]error, len(subs))
	var wg sync.WaitGroup
	for i, s := range subs {
		wg.Go(func() {
			if err := p.driver.Consume(ctx, s.Subscription, p.deliver(s)); err != nil {
				errs[i] = fmt.Errorf("pubsub: subscription %s (group %s): %w (WEFT1802)", s.Subject, s.Group, err)
				cancel()
			}
		})
	}
	<-ctx.Done()
	wg.Wait()
	return errors.Join(errs...)
}

// Stop ends the subscriptions, waits for in-flight handlers (until ctx is
// done), then closes the driver. Publishing fails after Stop.
func (p *PubSub) Stop(ctx context.Context) error {
	p.mu.Lock()
	cancel, stopped := p.cancel, p.stopped
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-stopped:
		case <-ctx.Done():
			return errors.Join(fmt.Errorf("pubsub: handlers still running: %w", ctx.Err()), p.driver.Close())
		}
	}
	return p.driver.Close()
}
