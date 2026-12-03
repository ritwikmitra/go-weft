package rueidis

import (
	"context"
	"time"

	"github.com/redis/rueidis"
)

// resubscribeDelay is the pause between attempts to subscribe again after
// the pub/sub connection is lost.
const resubscribeDelay = time.Second

// Broadcast publishes msg on channel (Redis PUBLISH).
func (c *Client) Broadcast(ctx context.Context, channel string, msg []byte) error {
	return c.c.Do(ctx, c.c.B().Publish().Channel(channel).Message(rueidis.BinaryString(msg)).Build()).Error()
}

// Subscribe calls fn for each message on channel until stop is called. It
// returns once Redis has confirmed the subscription, and subscribes again
// on a new connection when the current one is lost.
func (c *Client) Subscribe(channel string, fn func([]byte)) (stop func(), err error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := subscription{c: c.c, channel: channel, fn: fn}
	lost, err := s.open(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	go s.keep(ctx, lost)
	return cancel, nil
}

// subscription is one channel subscription on a dedicated connection.
type subscription struct {
	c       rueidis.Client
	channel string
	fn      func([]byte)
}

// open subscribes on a new dedicated connection and returns once Redis has
// confirmed. lost is closed when the connection drops; the connection is
// released then or when ctx is done.
func (s subscription) open(ctx context.Context) (lost <-chan struct{}, err error) {
	dc, release := s.c.Dedicate()
	errs := dc.SetPubSubHooks(rueidis.PubSubHooks{OnMessage: func(m rueidis.PubSubMessage) { s.fn([]byte(m.Message)) }})
	if err := dc.Do(ctx, dc.B().Subscribe().Channel(s.channel).Build()).Error(); err != nil {
		release()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case err := <-errs: // the connection dropped; keep subscribes again
			_ = err
		case <-ctx.Done():
		}
		release()
	}()
	return done, nil
}

// keep subscribes again each time the connection is lost, until ctx is
// done. Messages published while it reconnects are missed; caches then
// serve the old value until l1.ttl expires.
func (s subscription) keep(ctx context.Context, lost <-chan struct{}) {
	for {
		<-lost
		for {
			if ctx.Err() != nil {
				return
			}
			var err error
			if lost, err = s.open(ctx); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(resubscribeDelay):
			}
		}
	}
}
