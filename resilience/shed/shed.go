// Package shed implements BBR-style adaptive load shedding, as in Kratos.
//
// The shedder tracks the highest throughput (completed requests per bucket)
// and the lowest latency seen over a rolling window. Their product,
// maxInflight, is roughly how many requests the service can work on at once
// without queueing. When CPU usage is above the threshold and more than
// maxInflight requests are in flight, new requests are rejected at once
// instead of queueing until they time out. After CPU falls, shedding
// continues for a short cool-down while in-flight is still above the limit,
// so the service does not flap.
//
// CPU usage is the process's CPU time divided by GOMAXPROCS, which Go sizes
// to the container's CPU limit, so it reads correctly inside Kubernetes.
package shed

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/resilience/internal/window"
)

// Config tunes the shedder. Every field has a default.
type Config struct {
	Enabled      bool          `yaml:"enabled" default:"true" doc:"Reject requests early when the service is overloaded."`
	CPUThreshold float64       `yaml:"cpu_threshold" default:"0.8" doc:"CPU usage (0 to 1 of the CPU limit) above which shedding may start."`
	Window       time.Duration `yaml:"window" default:"5s" doc:"History used to estimate throughput and latency."`
	Cooldown     time.Duration `yaml:"cooldown" default:"1s" doc:"How long shedding continues after CPU falls below the threshold."`
}

// Shedder is safe for concurrent use.
type Shedder struct {
	cfg      Config
	cpu      func() float64
	pass     *window.Window // A = completed requests
	rt       *window.Window // Sum/Count = latency in ms
	inflight atomic.Int64
	lastDrop atomic.Int64 // unix nanos
	now      func() time.Time
}

// Option configures a Shedder.
type Option func(*Shedder)

// CPU replaces the CPU usage source (tests, or a custom signal).
func CPU(f func() float64) Option { return func(s *Shedder) { s.cpu = f } }

// New returns a shedder. With Enabled false, Acquire always admits.
func New(cfg Config, opts ...Option) *Shedder {
	if cfg.Window <= 0 {
		cfg.Window = 5 * time.Second
	}
	s := &Shedder{
		cfg:  cfg,
		pass: window.New(cfg.Window, 50),
		rt:   window.New(cfg.Window, 50),
		now:  time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	if s.cpu == nil {
		s.cpu = Usage
	}
	return s
}

// Acquire admits or rejects a request. Admitting claims an in-flight slot:
// when it returns nil, call Release with the returned token when the
// request finishes. A rejection is UNAVAILABLE with reason LOAD_SHED.
func (s *Shedder) Acquire() (Token, error) {
	if s == nil || !s.cfg.Enabled {
		return Token{}, nil
	}
	if s.shouldDrop() {
		return Token{}, weft.NewError(weft.CodeUnavailable, "LOAD_SHED", "server overloaded, retry later (WEFT1501)")
	}
	s.inflight.Add(1)
	return Token{start: s.now()}, nil
}

// Track admits a request without the overload check (critical methods)
// while still counting it as in flight. Call Release with the token.
func (s *Shedder) Track() Token {
	if s == nil || !s.cfg.Enabled {
		return Token{}
	}
	s.inflight.Add(1)
	return Token{start: s.now()}
}

// Token is returned by Acquire and Track and passed to Release.
type Token struct{ start time.Time }

// Release frees the in-flight slot of an admitted request and records its
// latency. A zero Token (from a disabled shedder) is ignored.
func (s *Shedder) Release(t Token) {
	if s == nil || t.start.IsZero() {
		return
	}
	s.inflight.Add(-1)
	s.pass.Add(1, 0)
	s.rt.Observe(float64(s.now().Sub(t.start)) / float64(time.Millisecond))
}

func (s *Shedder) shouldDrop() bool {
	now := s.now().UnixNano()
	if s.cpu() < s.cfg.CPUThreshold {
		last := s.lastDrop.Load()
		if last == 0 || now-last > int64(s.cfg.Cooldown) {
			return false
		}
		return s.overLimit()
	}
	if !s.overLimit() {
		return false
	}
	s.lastDrop.Store(now)
	return true
}

func (s *Shedder) overLimit() bool {
	in := s.inflight.Load()
	return in > 1 && in > s.MaxInflight()
}

// MaxInflight is the current estimate of how many concurrent requests the
// service can handle: max throughput per bucket × min latency.
func (s *Shedder) MaxInflight() int64 {
	var maxPass int64 = 1
	s.pass.Each(func(b window.Bucket) {
		if b.A > maxPass {
			maxPass = b.A
		}
	})
	minRT := math.MaxFloat64
	s.rt.Each(func(b window.Bucket) {
		if b.Count > 0 {
			if avg := b.Sum / float64(b.Count); avg < minRT {
				minRT = avg
			}
		}
	})
	if minRT == math.MaxFloat64 {
		minRT = 1
	}
	return int64(math.Ceil(float64(maxPass) * minRT * s.pass.BucketsPerSecond() / 1000))
}

// Inflight is the number of admitted requests that have not finished.
func (s *Shedder) Inflight() int64 { return s.inflight.Load() }
