package nats

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// Publish sends m to its subject and waits for the stream's ack. The
// subject must belong to a stream.
func (d *Driver) Publish(ctx context.Context, m pubsub.Message) error {
	msg := nats.NewMsg(m.Subject)
	msg.Data = m.Data
	for k, v := range m.Header {
		msg.Header.Set(k, v)
	}
	_, err := d.js.PublishMsg(ctx, msg, jetstream.WithMsgID(m.ID))
	return err
}

// Consume creates or updates a durable pull consumer named after the
// group and subject on the stream that holds sub.Subject, then handles up
// to sub.Concurrency messages at once until ctx is done. Redelivery is
// left to PubSub (MaxDeliver is unlimited). If the consumer disappears
// (deleted, or a server that lost its state), it is created again.
func (d *Driver) Consume(ctx context.Context, sub pubsub.Subscription, handle func(context.Context, pubsub.Delivery)) error {
	for {
		err := d.consumeOnce(ctx, sub, handle)
		select {
		case <-ctx.Done():
			return nil // stopping: the iterator error is the stop itself
		default:
		}
		if !errors.Is(err, jetstream.ErrNoHeartbeat) && !errors.Is(err, jetstream.ErrConsumerDeleted) {
			return err
		}
		select { // wait for the server before setting the consumer up again
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil
		}
	}
}

// consumeOnce sets up the consumer and handles its messages until ctx is
// done (nil) or the iterator fails, returning once every handler is done.
func (d *Driver) consumeOnce(ctx context.Context, sub pubsub.Subscription, handle func(context.Context, pubsub.Delivery)) error {
	stream, err := d.js.StreamNameBySubject(ctx, sub.Subject)
	if err != nil {
		return fmt.Errorf("no stream holds %s: %w", sub.Subject, err)
	}
	cons, err := d.js.CreateOrUpdateConsumer(ctx, stream, jetstream.ConsumerConfig{
		Durable: durableName(sub), FilterSubject: sub.Subject, AckPolicy: jetstream.AckExplicitPolicy,
		AckWait: sub.AckWait + 5*time.Second, MaxDeliver: -1, MaxAckPending: 4 * sub.Concurrency,
	})
	if err != nil {
		return err
	}
	// Short pulls with heartbeats notice a lost consumer within seconds.
	it, err := cons.Messages(jetstream.PullMaxMessages(sub.Concurrency), jetstream.PullExpiry(10*time.Second),
		jetstream.PullHeartbeat(3*time.Second), jetstream.WithMessagesErrOnMissingHeartbeat(true))
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, it.Stop)
	defer stop()
	slots := make(chan struct{}, sub.Concurrency)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		msg, err := it.Next()
		if errors.Is(err, jetstream.ErrMsgIteratorClosed) {
			return nil
		}
		if err != nil {
			it.Stop()
			return err
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			handle(ctx, newDelivery(msg))
		})
	}
}

// durableName is a consumer name unique per group and subject: NATS names
// cannot hold ".", "*" or ">".
func durableName(sub pubsub.Subscription) string {
	r := strings.NewReplacer(".", "_", "*", "any", ">", "all")
	return r.Replace(sub.Group + "__" + sub.Subject)
}

// delivery adapts a jetstream.Msg.
type delivery struct {
	msg jetstream.Msg
	m   pubsub.Message
}

// newDelivery reads msg's headers, ID and delivery count.
func newDelivery(msg jetstream.Msg) delivery {
	m := pubsub.Message{Subject: msg.Subject(), Data: msg.Data(), Header: map[string]string{}, Attempt: 1}
	for k, v := range msg.Headers() {
		if len(v) > 0 {
			m.Header[k] = v[0]
		}
	}
	m.ID = m.Header[pubsub.HeaderID]
	if md, err := msg.Metadata(); err == nil {
		m.Attempt = int(md.NumDelivered)
	}
	return delivery{msg, m}
}

func (d delivery) Message() pubsub.Message       { return d.m }
func (d delivery) Ack() error                    { return d.msg.Ack() }
func (d delivery) Nak(delay time.Duration) error { return d.msg.NakWithDelay(delay) }
