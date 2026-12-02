package redis

import "context"

// Broadcast publishes msg on channel (Redis PUBLISH).
func (c *Client) Broadcast(ctx context.Context, channel string, msg []byte) error {
	return c.rdb.Publish(ctx, channel, msg).Err()
}

// Subscribe calls fn for each message on channel until stop is called. It
// returns once Redis has confirmed the subscription.
func (c *Client) Subscribe(channel string, fn func([]byte)) (stop func(), err error) {
	ps := c.rdb.Subscribe(context.Background(), channel)
	if _, err := ps.Receive(context.Background()); err != nil {
		_ = ps.Close()
		return nil, err
	}
	ch := ps.Channel()
	go func() {
		for m := range ch {
			fn([]byte(m.Payload))
		}
	}()
	return func() { _ = ps.Close() }, nil
}
