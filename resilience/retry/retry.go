// Package retry retries idempotent calls with jittered exponential backoff,
// limited by a retry budget so retries cannot multiply load on a dependency
// that is already struggling (Finagle-style: retries may add at most Ratio
// of recent traffic, plus a small floor so quiet clients can still retry).
package retry

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/resilience/internal/window"
)

// Config tunes retries. Every field has a default.
type Config struct {
	MaxAttempts  int           `yaml:"max_attempts" default:"3" doc:"Attempts per call, including the first. 1 disables retries."`
	BudgetRatio  float64       `yaml:"budget_ratio" default:"0.2" doc:"Retries may add at most this share of the calls made in the last 10 seconds."`
	MinPerSecond float64       `yaml:"min_per_second" default:"10" doc:"Retries always allowed per second, so low-traffic clients can still retry."`
	BaseBackoff  time.Duration `yaml:"base_backoff" default:"25ms" doc:"Backoff before the first retry; doubles each attempt, with full jitter."`
	MaxBackoff   time.Duration `yaml:"max_backoff" default:"1s" doc:"Upper bound on a single backoff."`
}

const budgetWindow = 10 * time.Second

// Budget limits retries to a share of recent calls. It is safe for
// concurrent use; share one per dependency.
type Budget struct {
	ratio, floor float64
	win          *window.Window // A = calls, B = retries
}

// NewBudget returns a budget from cfg.
func NewBudget(cfg Config) *Budget {
	return &Budget{ratio: cfg.BudgetRatio, floor: cfg.MinPerSecond * budgetWindow.Seconds(), win: window.New(budgetWindow, 10)}
}

// Call records a first attempt.
func (b *Budget) Call() { b.win.Add(1, 0) }

// Retry takes a retry from the budget, reporting false if it is spent.
func (b *Budget) Retry() bool {
	calls, retries := b.win.Totals()
	if float64(retries+1) > b.floor+b.ratio*float64(calls) {
		return false
	}
	b.win.Add(0, 1)
	return true
}

// Backoff returns the wait before retry number n (1 for the first retry):
// a random duration in [0, min(max, base*2^(n-1))].
func Backoff(cfg Config, n int) time.Duration {
	d := cfg.BaseBackoff << (n - 1)
	if d <= 0 || d > cfg.MaxBackoff {
		d = cfg.MaxBackoff
	}
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d) + 1))
}

// Retryable reports whether an error is worth retrying on an idempotent
// call: the dependency was unavailable or shed the request. Timeouts are not
// retried, since the caller's deadline is usually spent.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	e := weft.FromError(err)
	return e.Code == weft.CodeUnavailable && e.Reason != "BREAKER_OPEN"
}

// Do calls fn up to cfg.MaxAttempts times while it fails with a Retryable
// error, the budget allows and ctx is not done. Only use it for idempotent
// calls. budget may be nil (no budget).
func Do(ctx context.Context, cfg Config, budget *Budget, fn func(context.Context) error) error {
	if budget != nil {
		budget.Call()
	}
	var err error
	for attempt := 1; ; attempt++ {
		if err = fn(ctx); err == nil || !Retryable(err) || attempt >= cfg.MaxAttempts {
			return err
		}
		if budget != nil && !budget.Retry() {
			return err
		}
		t := time.NewTimer(Backoff(cfg, attempt))
		select {
		case <-ctx.Done():
			t.Stop()
			return err
		case <-t.C:
		}
	}
}
