package window

import (
	"testing"
	"time"
)

func TestExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	w := New(time.Second, 10)
	w.SetClock(func() time.Time { return now })
	w.Add(1, 2)
	now = now.Add(500 * time.Millisecond)
	w.Add(1, 0)
	if a, b := w.Totals(); a != 2 || b != 2 {
		t.Fatalf("totals %d %d", a, b)
	}
	now = now.Add(600 * time.Millisecond) // first bucket left the window
	if a, b := w.Totals(); a != 1 || b != 0 {
		t.Fatalf("after expiry %d %d", a, b)
	}
	now = now.Add(2 * time.Second)
	if a, _ := w.Totals(); a != 0 {
		t.Fatalf("after full expiry %d", a)
	}
}

func TestObserve(t *testing.T) {
	w := New(time.Second, 4)
	w.Observe(2)
	w.Observe(4)
	var sum float64
	var n int64
	w.Each(func(b Bucket) { sum += b.Sum; n += b.Count })
	if sum != 6 || n != 2 {
		t.Fatalf("sum %v n %d", sum, n)
	}
}
