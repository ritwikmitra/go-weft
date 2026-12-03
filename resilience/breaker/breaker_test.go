package breaker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
)

func cfg() Config { return Config{Enabled: true, K: 1.5, Window: 10 * time.Second, MinRequests: 20} }

func TestHealthyNeverRejects(t *testing.T) {
	b := New("db", cfg())
	for range 1000 {
		if err := b.Allow(); err != nil {
			t.Fatal(err)
		}
		b.Record(nil)
	}
	if p := b.DropRatio(); p != 0 {
		t.Fatalf("drop ratio %v", p)
	}
}

func TestFailingDependencyIsThrottledAndRecovers(t *testing.T) {
	now := time.Unix(1000, 0)
	b := New("db", cfg())
	b.win.SetClock(func() time.Time { return now })
	down := weft.NewError(weft.CodeUnavailable, "", "down")
	for range 200 {
		if b.Allow() == nil {
			b.Record(down)
		}
	}
	rejected := 0
	for range 1000 {
		if err := b.Allow(); err != nil {
			rejected++
			if !errors.Is(err, ErrOpen) || weft.FromError(err).Reason != "BREAKER_OPEN" {
				t.Fatalf("err %v", err)
			}
		} else {
			b.Record(down)
		}
	}
	if rejected < 900 {
		t.Fatalf("only %d/1000 rejected while failing", rejected)
	}
	// Recovery: the failures age out of the window while the few calls let
	// through succeed, so the drop ratio falls back to zero.
	for range 120 {
		now = now.Add(100 * time.Millisecond)
		for range 10 {
			if b.Allow() == nil {
				b.Record(nil)
			}
		}
	}
	for range 100 {
		if b.Allow() == nil {
			b.Record(nil)
		}
	}
	if p := b.DropRatio(); p > 0.01 {
		t.Fatalf("drop ratio after recovery %v", p)
	}
}

func TestClientErrorsDoNotTrip(t *testing.T) {
	b := New("db", cfg())
	for range 500 {
		_ = b.Do(context.Background(), func(context.Context) error {
			return weft.NewError(weft.CodeNotFound, "", "nope")
		})
	}
	if p := b.DropRatio(); p != 0 {
		t.Fatalf("NOT_FOUND tripped the breaker: %v", p)
	}
	if Failure(context.Canceled) {
		t.Fatal("caller cancellation counted as failure")
	}
	if !Failure(errors.New("driver: connection reset")) {
		t.Fatal("plain error not counted")
	}
}

func TestDisabled(t *testing.T) {
	c := cfg()
	c.Enabled = false
	b := New("db", c)
	for range 100 {
		b.Record(errors.New("x"))
	}
	if b.Allow() != nil {
		t.Fatal("disabled breaker rejected")
	}
}

// TestMinRequestsBoundary checks the breaker stays closed below
// min_requests and may reject from exactly min_requests onwards.
func TestMinRequestsBoundary(t *testing.T) {
	down := weft.NewError(weft.CodeUnavailable, "", "down")
	for _, tc := range []struct {
		recorded int
		open     bool
	}{{19, false}, {20, true}, {21, true}} {
		b := New("db", cfg())
		for range tc.recorded {
			b.Record(down)
		}
		if got := b.DropRatio() > 0; got != tc.open {
			t.Errorf("%d failures: drop ratio %v, want open=%v", tc.recorded, b.DropRatio(), tc.open)
		}
	}
}

func TestFailureCodes(t *testing.T) {
	for code, want := range map[weft.Code]bool{
		weft.CodeResourceExhausted: true, weft.CodeUnavailable: true, weft.CodeDeadlineExceeded: true,
		weft.CodeUnimplemented: false, weft.CodeNotFound: false, weft.CodeInvalidArgument: false,
	} {
		if got := Failure(weft.NewError(code, "", "")); got != want {
			t.Errorf("Failure(%s) = %v, want %v", code, got, want)
		}
	}
}

// BenchmarkAllowRecord is the cost the breaker adds to every healthy call.
func BenchmarkAllowRecord(b *testing.B) {
	br := New("db", cfg())
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := br.Allow(); err != nil {
				b.Error(err)
				return
			}
			br.Record(nil)
		}
	})
}
