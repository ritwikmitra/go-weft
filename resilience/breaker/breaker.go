// Package breaker implements the adaptive throttle from Google's SRE book
// ("Handling Overload"), the same algorithm go-zero and Kratos use.
//
// Instead of open/half-open/closed states it tracks, over a rolling window,
// how many requests were attempted and how many the dependency accepted.
// When the dependency fails, requests are rejected locally with probability
//
//	max(0, (requests - K*accepts) / (requests + 1))
//
// so load falls as the failure rate rises and recovers by itself as soon as
// calls succeed again. There is no half-open state to tune.
//
// Like go-zero, and unlike the book, calls rejected locally are not counted
// as requests. Counting them keeps the ratio near 1 long after the
// dependency recovers, because almost nothing gets through to be accepted.
package breaker

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/resilience/internal/window"
)

// Config tunes a breaker. Every field has a default.
type Config struct {
	Enabled     bool          `yaml:"enabled" default:"true" doc:"Reject calls locally when a dependency is failing."`
	K           float64       `yaml:"k" default:"1.5" doc:"Tolerance multiplier: calls are throttled once requests exceed K times accepts. Lower is more aggressive (minimum 1)."`
	Window      time.Duration `yaml:"window" default:"10s" doc:"How much history the breaker considers."`
	MinRequests int           `yaml:"min_requests" default:"20" doc:"Requests in the window before the breaker may reject anything."`
}

// ErrOpen is returned (wrapped in a weft.Error) when a call is rejected.
var ErrOpen = errors.New("breaker open")

// Breaker is safe for concurrent use.
type Breaker struct {
	name string
	cfg  Config
	win  *window.Window // A = requests, B = accepts
	rand func() float64
}

// New returns a breaker for the dependency name.
func New(name string, cfg Config) *Breaker {
	if cfg.K < 1 {
		cfg.K = 1
	}
	if cfg.Window <= 0 {
		cfg.Window = 10 * time.Second
	}
	return &Breaker{name: name, cfg: cfg, win: window.New(cfg.Window, 40), rand: rand.Float64}
}

// Allow reports whether a call may proceed. If it returns an error the call
// must not be made (and must not be recorded); otherwise call Record with
// the outcome.
func (b *Breaker) Allow() error {
	if b == nil || !b.cfg.Enabled {
		return nil
	}
	if p := b.DropRatio(); p > 0 && b.rand() < p {
		return weft.Wrap(ErrOpen, weft.CodeUnavailable, "BREAKER_OPEN",
			b.name+" is failing; call rejected locally (WEFT1504)").WithMetadata("dependency", b.name)
	}
	return nil
}

// Record reports the outcome of an allowed call. Use Failure to classify
// errors: only errors that mean the dependency is unhealthy count against it.
func (b *Breaker) Record(err error) {
	if b == nil || !b.cfg.Enabled {
		return
	}
	if Failure(err) {
		b.win.Add(1, 0)
	} else {
		b.win.Add(1, 1)
	}
}

// DropRatio is the current probability of rejecting a call.
func (b *Breaker) DropRatio() float64 {
	req, acc := b.win.Totals()
	if req < int64(b.cfg.MinRequests) {
		return 0
	}
	p := (float64(req) - b.cfg.K*float64(acc)) / float64(req+1)
	if p < 0 {
		return 0
	}
	return p
}

// Do runs fn through the breaker.
func (b *Breaker) Do(ctx context.Context, fn func(context.Context) error) error {
	if err := b.Allow(); err != nil {
		return err
	}
	err := fn(ctx)
	b.Record(err)
	return err
}

// Failure reports whether err means the dependency is unhealthy: a server
// fault (weft.Code.ServerFault) or RESOURCE_EXHAUSTED (overloaded).
// UNIMPLEMENTED is excluded, since retrying elsewhere or later cannot fix
// it, as are client mistakes (not found, invalid argument) and the caller
// cancelling.
func Failure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	code := weft.CodeOf(err)
	return code == weft.CodeResourceExhausted || (code.ServerFault() && code != weft.CodeUnimplemented)
}
