package outbox_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/outbox"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// memStore is an outbox Store over a slice.
type memStore struct {
	mu   sync.Mutex
	msgs []pubsub.Message
}

func (s *memStore) Relay(ctx context.Context, limit int, publish func(context.Context, pubsub.Message) error) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.msgs[:min(limit, len(s.msgs))] {
		if err := publish(ctx, m); err != nil {
			s.msgs = s.msgs[n:]
			return n, err
		}
		n++
	}
	s.msgs = s.msgs[n:]
	return n, nil
}

// flaky fails its first `fail` publishes, then records the rest.
type flaky struct {
	mu   sync.Mutex
	fail int
	got  []string
}

func (f *flaky) Publish(_ context.Context, m pubsub.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail > 0 {
		f.fail--
		return errors.New("broker down")
	}
	f.got = append(f.got, m.ID)
	return nil
}

func (f *flaky) ids() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func TestRelayInOrderAcrossFailures(t *testing.T) {
	store := &memStore{}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		store.msgs = append(store.msgs, pubsub.Message{ID: id, Subject: "s"})
	}
	pub := &flaky{fail: 2}
	r := outbox.NewRelay(store, pub, outbox.Config{Interval: time.Millisecond, Batch: 2, MaxBackoff: 5 * time.Millisecond})
	go func() { _ = r.Start(context.Background()) }()
	deadline := time.Now().Add(2 * time.Second)
	for len(pub.ids()) < 5 && time.Now().Before(deadline) {
		r.Notify()
		time.Sleep(time.Millisecond)
	}
	if err := r.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := pub.ids(); !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("published %v", got)
	}
	if err := r.Stop(context.Background()); err != nil {
		t.Fatal("second Stop:", err)
	}
}
