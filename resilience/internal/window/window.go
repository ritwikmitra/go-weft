// Package window is a rolling time window of counters, split into buckets
// that expire as time moves on. It backs the breaker, the shedder and the
// retry budget.
package window

import (
	"sync"
	"time"
)

// Bucket holds the counts for one slice of the window.
type Bucket struct {
	A, B  int64   // two counters, e.g. requests and accepts
	Sum   float64 // sum of observed values, e.g. latencies
	Count int64   // number of observed values
	start int64   // unix nanos of the bucket's slot; 0 when empty
}

// Window is a ring of buckets covering a fixed duration.
type Window struct {
	mu      sync.Mutex
	buckets []Bucket
	width   int64 // bucket width in nanoseconds
	now     func() time.Time
}

// New returns a window of size split into n buckets.
func New(size time.Duration, n int) *Window {
	if n < 1 {
		n = 1
	}
	w := int64(size) / int64(n)
	if w < 1 {
		w = 1
	}
	return &Window{buckets: make([]Bucket, n), width: w, now: time.Now}
}

// SetClock replaces the clock (tests).
func (w *Window) SetClock(now func() time.Time) { w.now = now }

// current returns the bucket for now, resetting it if it holds an old slot.
// Callers hold w.mu.
func (w *Window) current() *Bucket {
	t := w.now().UnixNano()
	slot := t - t%w.width
	b := &w.buckets[(slot/w.width)%int64(len(w.buckets))]
	if b.start != slot {
		*b = Bucket{start: slot}
	}
	return b
}

// Add adds to the counters of the current bucket.
func (w *Window) Add(a, b int64) {
	w.mu.Lock()
	c := w.current()
	c.A += a
	c.B += b
	w.mu.Unlock()
}

// Observe records a value in the current bucket.
func (w *Window) Observe(v float64) {
	w.mu.Lock()
	c := w.current()
	c.Sum += v
	c.Count++
	w.mu.Unlock()
}

// Totals sums the counters of every live bucket.
func (w *Window) Totals() (a, b int64) {
	w.Each(func(bk Bucket) { a += bk.A; b += bk.B })
	return a, b
}

// Each calls fn for every bucket that is still inside the window, including
// the one currently filling.
func (w *Window) Each(fn func(Bucket)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.now().UnixNano()
	oldest := t - t%w.width - w.width*int64(len(w.buckets)-1)
	for _, b := range w.buckets {
		if b.start != 0 && b.start >= oldest {
			fn(b)
		}
	}
}

// BucketsPerSecond is how many buckets fit in one second.
func (w *Window) BucketsPerSecond() float64 { return float64(time.Second) / float64(w.width) }
