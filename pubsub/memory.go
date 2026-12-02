package pubsub

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Memory is an in-process Driver for tests and local runs. Subjects match
// with NATS wildcards (* for one token, > for the rest). It keeps no
// history: a group receives the messages published after it subscribes.
type Memory struct {
	mu     sync.Mutex
	groups map[string]*queue // by group + "\x00" + subject pattern
	closed bool
}

// NewMemory returns an empty in-process broker.
func NewMemory() *Memory { return &Memory{groups: map[string]*queue{}} }

// ErrClosed is returned by Memory after Close.
var ErrClosed = errors.New("pubsub: driver closed")

// Publish queues m for every group whose subject pattern matches.
func (b *Memory) Publish(_ context.Context, m Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	for _, q := range b.groups {
		if MatchSubject(q.pattern, m.Subject) {
			m := m.withHeader()
			m.Attempt = 1
			q.push(m)
		}
	}
	return nil
}

// Consume runs sub.Concurrency workers on the group's queue until ctx is
// done. A Nak puts the message back after its delay.
func (b *Memory) Consume(ctx context.Context, sub Subscription, handle func(context.Context, Delivery)) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	key := sub.Group + "\x00" + sub.Subject
	q, ok := b.groups[key]
	if !ok {
		q = &queue{pattern: sub.Subject, ready: make(chan struct{}, 1)}
		b.groups[key] = q
	}
	b.mu.Unlock()
	var wg sync.WaitGroup
	for range max(1, sub.Concurrency) {
		wg.Go(func() {
			for m, ok := q.pop(ctx); ok; m, ok = q.pop(ctx) {
				handle(ctx, &memDelivery{m: m, q: q})
			}
		})
	}
	wg.Wait()
	return nil
}

// Close makes later Publish and Consume calls fail.
func (b *Memory) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	return nil
}

// queue is an unbounded FIFO of messages for one group.
type queue struct {
	pattern string
	mu      sync.Mutex
	items   []Message
	ready   chan struct{} // holds a token while items may be non-empty
}

func (q *queue) push(m Message) {
	q.mu.Lock()
	q.items = append(q.items, m)
	q.mu.Unlock()
	q.signal()
}

func (q *queue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// pop removes the oldest message, waiting for one until ctx is done
// (then it returns false).
func (q *queue) pop(ctx context.Context) (Message, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			m := q.items[0]
			q.items = q.items[1:]
			more := len(q.items) > 0
			q.mu.Unlock()
			if more {
				q.signal() // wake another worker
			}
			return m, true
		}
		q.mu.Unlock()
		select {
		case <-q.ready:
		case <-ctx.Done():
			return Message{}, false
		}
	}
}

type memDelivery struct {
	m Message
	q *queue
}

func (d *memDelivery) Message() Message { return d.m }
func (d *memDelivery) Ack() error       { return nil }

// Nak queues the message again after delay, with Attempt incremented.
func (d *memDelivery) Nak(delay time.Duration) error {
	m := d.m
	m.Attempt++
	time.AfterFunc(delay, func() { d.q.push(m) })
	return nil
}

// MatchSubject reports whether subject matches pattern, where a "*" token
// matches any one token and a final ">" matches one or more tokens.
func MatchSubject(pattern, subject string) bool {
	pt, st := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, p := range pt {
		switch {
		case p == ">" && i == len(pt)-1:
			return len(st) > i
		case i >= len(st):
			return false
		case p != "*" && p != st[i]:
			return false
		}
	}
	return len(pt) == len(st)
}
