package retry

import (
	"context"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
)

func cfg() Config {
	return Config{MaxAttempts: 3, BudgetRatio: 0.2, MinPerSecond: 0, BaseBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond}
}

var unavailable = weft.NewError(weft.CodeUnavailable, "", "down")

func TestRetriesUntilSuccess(t *testing.T) {
	n := 0
	err := Do(context.Background(), cfg(), nil, func(context.Context) error {
		if n++; n < 3 {
			return unavailable
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("err %v after %d attempts", err, n)
	}
}

func TestStopsOnNonRetryable(t *testing.T) {
	n := 0
	_ = Do(context.Background(), cfg(), nil, func(context.Context) error {
		n++
		return weft.NewError(weft.CodeInvalidArgument, "", "bad")
	})
	if n != 1 {
		t.Fatalf("%d attempts", n)
	}
	if Retryable(weft.NewError(weft.CodeUnavailable, "BREAKER_OPEN", "")) {
		t.Fatal("local breaker rejection is retryable")
	}
}

func TestBudgetCapsRetries(t *testing.T) {
	b := NewBudget(cfg()) // 20% of calls, no floor
	retries := 0
	for range 100 {
		_ = Do(context.Background(), cfg(), b, func(context.Context) error {
			retries++
			return unavailable
		})
	}
	retries -= 100 // first attempts
	if retries > 20 || retries < 15 {
		t.Fatalf("%d retries for 100 calls; budget is 20%%", retries)
	}
}

func TestBackoffBounds(t *testing.T) {
	c := cfg()
	for n := 1; n < 10; n++ {
		if d := Backoff(c, n); d < 0 || d > c.MaxBackoff {
			t.Fatalf("backoff(%d) = %v", n, d)
		}
	}
}

// TestMaxAttemptsBoundary checks max_attempts counts the first call: 1
// means no retries, 2 means one retry.
func TestMaxAttemptsBoundary(t *testing.T) {
	for _, attempts := range []int{0, 1, 2} {
		c := cfg()
		c.MaxAttempts = attempts
		n := 0
		_ = Do(context.Background(), c, nil, func(context.Context) error { n++; return unavailable })
		if want := max(1, attempts); n != want {
			t.Errorf("max_attempts %d: %d calls, want %d", attempts, n, want)
		}
	}
}
