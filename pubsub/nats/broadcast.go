package nats

import (
	"context"

	"github.com/nats-io/nats.go"
)

// Broadcaster sends cache invalidations over core NATS (not JetStream):
// every subscribed replica gets each message, and none is stored.
type Broadcaster struct{ nc *nats.Conn }

// NewBroadcaster returns a cache.Broadcaster on nc (for example
// Driver.Conn()).
func NewBroadcaster(nc *nats.Conn) *Broadcaster { return &Broadcaster{nc: nc} }

// Broadcast publishes msg on the subject channel.
func (b *Broadcaster) Broadcast(_ context.Context, channel string, msg []byte) error {
	return b.nc.Publish(channel, msg)
}

// Subscribe calls fn for every message on the subject channel until stop
// is called.
func (b *Broadcaster) Subscribe(channel string, fn func([]byte)) (stop func(), err error) {
	sub, err := b.nc.Subscribe(channel, func(m *nats.Msg) { fn(m.Data) })
	if err != nil {
		return nil, err
	}
	return func() { _ = sub.Unsubscribe() }, nil
}
