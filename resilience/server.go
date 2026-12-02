package resilience

import (
	"context"
	"time"

	"golang.org/x/time/rate"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/deadline"
	"github.com/ritwikmitra/go-weft/internal/ratelimit"
	"github.com/ritwikmitra/go-weft/resilience/shed"
	"github.com/ritwikmitra/go-weft/transport"
)

// Option configures Server.
type Option func(*serverOpts)

type serverOpts struct {
	policies []Policies
	shedder  *shed.Shedder
}

// Methods adds generated per-method policies. When several maps name the
// same operation, the last one wins.
func Methods(p ...Policies) Option {
	return func(o *serverOpts) { o.policies = append(o.policies, p...) }
}

// Shedder replaces the shedder built from Config.Shedding (tests, or to
// share one shedder between servers built separately).
func Shedder(s *shed.Shedder) Option { return func(o *serverOpts) { o.shedder = s } }

// Server returns the server-side middleware. Build it once and share it
// between the HTTP and gRPC servers so limits are per instance, not per
// transport. Put it after recovery and logging, so rejections are logged.
//
// Each request is checked, in order, against the load shedder (skipped for
// critical methods), the method's rate limit and its concurrency limit;
// rejections are UNAVAILABLE (LOAD_SHED) or RESOURCE_EXHAUSTED
// (RATE_LIMITED, CONCURRENCY_LIMITED). Admitted requests run with the
// method's timeout, unless the caller's deadline is sooner.
func Server(cfg Config, opts ...Option) weft.Middleware {
	o := serverOpts{}
	for _, opt := range opts {
		opt(&o)
	}
	sh := o.shedder
	if sh == nil {
		sh = shed.New(cfg.Shedding)
	}
	methods := compileMethods(cfg.Timeout, merge(o.policies))
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			m := methods.lookup(ctx)
			tok, err := m.acquireShed(sh)
			if err != nil {
				return nil, err
			}
			defer sh.Release(tok)
			if err := m.acquireLimits(); err != nil {
				return nil, err
			}
			defer m.releaseLimits()
			ctx, cancel := deadline.Cap(ctx, m.timeout)
			defer cancel()
			return next(ctx, req)
		}
	}
}

// method is a Policy compiled into the limiters it enforces.
type method struct {
	timeout  time.Duration
	limiter  *rate.Limiter // nil: no rate limit
	sem      chan struct{} // nil: no concurrency limit
	critical bool
}

// methodTable holds the compiled policy of every declared operation and the
// default for the rest.
type methodTable struct {
	def  *method
	byOp map[string]*method
}

// compileMethods builds the limiters for each policy once, at startup.
// Methods without a declared timeout get defaultTimeout.
func compileMethods(defaultTimeout time.Duration, ps Policies) methodTable {
	t := methodTable{def: &method{timeout: defaultTimeout}, byOp: make(map[string]*method, len(ps))}
	for op, p := range ps {
		m := &method{timeout: defaultTimeout, critical: p.Critical, limiter: ratelimit.New(p.RateLimit, p.Burst)}
		if p.Timeout > 0 {
			m.timeout = p.Timeout
		}
		if p.MaxConcurrency > 0 {
			m.sem = make(chan struct{}, p.MaxConcurrency)
		}
		t.byOp[op] = m
	}
	return t
}

// lookup returns the compiled policy for the request's operation.
func (t methodTable) lookup(ctx context.Context) *method {
	if tr, ok := transport.FromServerContext(ctx); ok {
		if m, ok := t.byOp[tr.Operation()]; ok {
			return m
		}
	}
	return t.def
}

// acquireShed claims an in-flight slot from the shedder; critical methods
// are counted but never rejected. Release the token when the request ends.
func (m *method) acquireShed(sh *shed.Shedder) (shed.Token, error) {
	if m.critical {
		return sh.Track(), nil
	}
	return sh.Acquire()
}

// acquireLimits takes a rate-limit token and claims a concurrency slot.
// When it returns nil, call releaseLimits when the request ends.
func (m *method) acquireLimits() error {
	if m.limiter != nil && !m.limiter.Allow() {
		return weft.NewError(weft.CodeResourceExhausted, "RATE_LIMITED", "rate limit exceeded, retry later (WEFT1502)")
	}
	if m.sem == nil {
		return nil
	}
	select {
	case m.sem <- struct{}{}:
		return nil
	default:
		return weft.NewError(weft.CodeResourceExhausted, "CONCURRENCY_LIMITED", "too many concurrent requests, retry later (WEFT1503)")
	}
}

// releaseLimits frees the concurrency slot claimed by acquireLimits.
func (m *method) releaseLimits() {
	if m.sem != nil {
		<-m.sem
	}
}
