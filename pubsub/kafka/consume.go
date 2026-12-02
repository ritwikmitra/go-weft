package kafka

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// Consume joins sub.Group on the topic sub.Subject and handles each
// polled batch: partitions run concurrently (up to sub.Concurrency), the
// records of one partition in order. Handled records are committed. It
// returns nil once ctx is done, after committing what was handled.
func (d *Driver) Consume(ctx context.Context, sub pubsub.Subscription, handle func(context.Context, pubsub.Delivery)) error {
	cl, err := kgo.NewClient(append(slices.Clone(d.opts),
		kgo.ConsumerGroup(sub.Group), kgo.ConsumeTopics(sub.Subject),
		kgo.AutoCommitMarks(), kgo.BlockRebalanceOnPoll(),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))...)
	if err != nil {
		return err
	}
	// BlockRebalanceOnPoll requires allowing the rebalance that leaving
	// the group causes; marked offsets are committed first.
	defer cl.CloseAllowingRebalance()
	defer func() { _ = cl.CommitMarkedOffsets(context.WithoutCancel(ctx)) }()
	slots := make(chan struct{}, max(1, sub.Concurrency))
	for {
		fetches := cl.PollFetches(ctx)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return nil
		}
		if err := fetchError(fetches); err != nil {
			return err
		}
		var wg sync.WaitGroup
		fetches.EachPartition(func(p kgo.FetchTopicPartition) {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				for _, r := range p.Records {
					if !handleRecord(ctx, r, handle) {
						return // stopping: leave the rest uncommitted
					}
					cl.MarkCommitRecords(r)
				}
			})
		})
		wg.Wait()
		cl.AllowRebalance()
	}
}

// fetchError returns the first fetch error that is not the poll context
// ending.
func fetchError(f kgo.Fetches) error {
	for _, e := range f.Errors() {
		if !errors.Is(e.Err, context.Canceled) && !errors.Is(e.Err, context.DeadlineExceeded) {
			return e.Err
		}
	}
	return nil
}

// handleRecord calls handle until the delivery is acked, waiting each
// Nak's delay before the next attempt. It returns false if ctx ends
// before the record is settled.
func handleRecord(ctx context.Context, r *kgo.Record, handle func(context.Context, pubsub.Delivery)) bool {
	for attempt := 1; ; attempt++ {
		d := newDelivery(r, attempt)
		handle(ctx, d)
		if !d.nak {
			return true
		}
		t := time.NewTimer(d.delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return false
		}
	}
}

// delivery is one attempt at a record.
type delivery struct {
	m     pubsub.Message
	nak   bool
	delay time.Duration
}

func newDelivery(r *kgo.Record, attempt int) *delivery {
	m := pubsub.Message{Subject: r.Topic, Data: r.Value, Header: make(map[string]string, len(r.Headers)), Attempt: attempt}
	for _, h := range r.Headers {
		m.Header[h.Key] = string(h.Value)
	}
	m.ID = m.Header[pubsub.HeaderID]
	return &delivery{m: m}
}

func (d *delivery) Message() pubsub.Message { return d.m }

// Ack does nothing: Consume commits the record's offset once handle
// returns without a Nak.
func (d *delivery) Ack() error { return nil }

// Nak makes Consume call handle again for the same record after delay.
func (d *delivery) Nak(delay time.Duration) error {
	d.nak, d.delay = true, delay
	return nil
}
