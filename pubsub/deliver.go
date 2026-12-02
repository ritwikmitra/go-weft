package pubsub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/ritwikmitra/go-weft/internal/deadline"
)

// permanentError marks a handler error that retrying cannot fix.
type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

// Permanent wraps err so the message goes to the dead-letter subject at
// once instead of being retried, for example when its payload cannot be
// decoded. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

// IsPermanent reports whether err, or an error it wraps, came from
// Permanent.
func IsPermanent(err error) bool { return errors.As(err, new(permanentError)) }

// deliver returns the function a Driver calls for each message of s: it
// runs the handler with the trace context from the headers, the handler
// timeout and panic recovery, then settles the delivery.
func (p *PubSub) deliver(s subscription) func(context.Context, Delivery) {
	h := s.handler
	if p.inst.Handle != nil {
		h = p.inst.Handle(s.Subscription, h)
	}
	return func(ctx context.Context, d Delivery) {
		// In-flight messages finish even when the subscription stops.
		ctx = context.WithoutCancel(ctx)
		m := d.Message()
		if p.inst.Extract != nil {
			ctx = p.inst.Extract(ctx, m.Header)
		}
		p.settle(ctx, attempt{sub: s, d: d, m: m}, p.call(ctx, h, m))
	}
}

// attempt is one delivery of a message to a subscription.
type attempt struct {
	sub subscription
	d   Delivery
	m   Message
}

// attrs describes the attempt in a log line, with err.
func (a attempt) attrs(err error) []slog.Attr {
	return []slog.Attr{slog.String("subject", a.m.Subject), slog.String("group", a.sub.Group),
		slog.String("message_id", a.m.ID), slog.Int("attempt", a.m.Attempt), slog.String("error", err.Error())}
}

// call runs h within the handler timeout and turns a panic into an error.
func (p *PubSub) call(ctx context.Context, h Handler, m Message) (err error) {
	ctx, cancel := deadline.Cap(ctx, p.cfg.HandlerTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return h(ctx, m)
}

// settle acks a handled message, naks a failed one for redelivery after a
// backoff, and dead-letters it once it is out of attempts or the error is
// permanent. A message whose dead-lettering fails is redelivered instead.
func (p *PubSub) settle(ctx context.Context, a attempt, err error) {
	var settleErr error
	switch {
	case err == nil:
		settleErr = a.d.Ack()
	case !IsPermanent(err) && a.m.Attempt < p.cfg.MaxDeliveries:
		p.logger.LogAttrs(ctx, slog.LevelWarn, "message handler failed, will retry", a.attrs(err)...)
		settleErr = a.d.Nak(p.backoff(a.m.Attempt))
	default:
		p.logger.LogAttrs(ctx, slog.LevelError, "message handler failed, dead-lettering (WEFT1803)", a.attrs(err)...)
		if dlqErr := p.deadLetter(ctx, a, err); dlqErr != nil {
			p.logger.LogAttrs(ctx, slog.LevelError, "dead-letter publish failed, will retry", a.attrs(dlqErr)...)
			settleErr = a.d.Nak(p.backoff(a.m.Attempt))
			break
		}
		settleErr = a.d.Ack()
	}
	if settleErr != nil {
		p.logger.LogAttrs(ctx, slog.LevelWarn, "settling message failed; the broker will redeliver it", a.attrs(settleErr)...)
	}
}

// deadLetter publishes the attempt's message to its dead-letter subject
// with the failure in the headers. Without a dead-letter suffix the
// message is dropped.
func (p *PubSub) deadLetter(ctx context.Context, a attempt, cause error) error {
	if p.cfg.DeadLetter == "" {
		return nil
	}
	dl := a.m.withHeader()
	dl.Subject, dl.Attempt = a.m.Subject+p.cfg.DeadLetter, 0
	dl.ID = a.m.ID + p.cfg.DeadLetter // a new ID, still stable across retries
	dl.Header[HeaderDeadLetterError] = cause.Error()
	dl.Header[HeaderDeadLetterSubject] = a.m.Subject
	dl.Header[HeaderDeadLetterGroup] = a.sub.Group
	return p.Publish(ctx, dl)
}

// backoff returns the redelivery delay after failed attempt n (from 1):
// Backoff doubled n-1 times, capped at MaxBackoff.
func (p *PubSub) backoff(n int) time.Duration {
	d := p.cfg.Backoff
	for i := 1; i < n && d < p.cfg.MaxBackoff; i++ {
		d *= 2
	}
	return min(d, p.cfg.MaxBackoff)
}
