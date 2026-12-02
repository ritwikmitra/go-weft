package shed

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
)

func cfg() Config {
	return Config{Enabled: true, CPUThreshold: 0.8, Window: 5 * time.Second, Cooldown: time.Second}
}

// warm records n completed requests of latency rt.
func warm(s *Shedder, n int, rt time.Duration) {
	base := time.Now()
	for range n {
		s.now = func() time.Time { return base }
		tok, _ := s.Acquire()
		s.now = func() time.Time { return base.Add(rt) }
		s.Release(tok)
	}
	s.now = time.Now
}

func TestLowCPUNeverSheds(t *testing.T) {
	s := New(cfg(), CPU(func() float64 { return 0.1 }))
	for range 10000 {
		if _, err := s.Acquire(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHighCPUShedsAboveCapacity(t *testing.T) {
	var cpu atomic.Value
	cpu.Store(0.95)
	s := New(cfg(), CPU(func() float64 { return cpu.Load().(float64) }))
	warm(s, 100, 10*time.Millisecond) // 100 per bucket × 10ms → ~10 in flight
	limit := s.MaxInflight()
	if limit < 5 || limit > 20 {
		t.Fatalf("max inflight %d", limit)
	}
	admitted := 0
	var shedErr error
	for range 100 {
		if _, err := s.Acquire(); err != nil {
			shedErr = err
			continue
		}
		admitted++
	}
	if int64(admitted) > limit+1 || shedErr == nil {
		t.Fatalf("admitted %d with limit %d", admitted, limit)
	}
	if e := weft.FromError(shedErr); e.Code != weft.CodeUnavailable || e.Reason != "LOAD_SHED" {
		t.Fatalf("err %v", shedErr)
	}
	// CPU falls: shedding continues only during the cool-down.
	cpu.Store(0.1)
	if _, err := s.Acquire(); err == nil {
		t.Fatal("cool-down did not keep shedding while over the limit")
	}
	s.lastDrop.Store(time.Now().Add(-2 * time.Second).UnixNano())
	if _, err := s.Acquire(); err != nil {
		t.Fatal("still shedding after the cool-down")
	}
}

func TestCriticalTrackedNotShed(t *testing.T) {
	s := New(cfg(), CPU(func() float64 { return 1 }))
	for range 50 {
		s.Track()
	}
	if s.Inflight() != 50 {
		t.Fatalf("inflight %d", s.Inflight())
	}
}

func TestUsageSampler(t *testing.T) {
	u := Usage()
	if u < 0 || u > 4 {
		t.Fatalf("usage %v", u)
	}
}

func BenchmarkAcquireRelease(b *testing.B) {
	s := New(cfg(), CPU(func() float64 { return 0.1 }))
	b.ReportAllocs()
	for b.Loop() {
		tok, _ := s.Acquire()
		s.Release(tok)
	}
}

// TestCPUThresholdBoundary checks that shedding starts at exactly
// cpu_threshold (inclusive), not only above it.
func TestCPUThresholdBoundary(t *testing.T) {
	for _, tc := range []struct {
		cpu  float64
		shed bool
	}{{0.79, false}, {0.8, true}, {0.81, true}} {
		s := New(cfg(), CPU(func() float64 { return tc.cpu }))
		warm(s, 100, 10*time.Millisecond)
		s.inflight.Store(s.MaxInflight() + 1)
		_, err := s.Acquire()
		if got := err != nil; got != tc.shed {
			t.Errorf("cpu %v: shed=%v, want %v", tc.cpu, got, tc.shed)
		}
	}
}
