// Package redisrate limits request rates across every replica of a
// service, with the counters in Redis (go-redis/redis_rate, the GCRA
// algorithm in one Lua script). weft/resilience limits each replica on its
// own; use this for limits that must hold cluster-wide, such as a quota per
// tenant, per API key or per user:
//
//	rdb := goredis.NewClient(&goredis.Options{Addr: "valkey:6379"})
//	limiter := redisrate.New(rdb, cfg.RateLimit)
//	mw = append(mw, limiter.Middleware(redisrate.BySubject))
//
// Put it after authentication, so BySubject sees the verified caller.
package redisrate

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/go-redis/redis_rate/v10"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ritwikmitra/go-weft"
)

// Config is one limit; it is meant for a `rate_limit:` section of
// service.yaml.
type Config struct {
	Rate     int           `yaml:"rate" default:"100" doc:"Requests allowed per period for each key."`
	Period   time.Duration `yaml:"period" default:"1s" doc:"Period the rate applies to."`
	Burst    int           `yaml:"burst" default:"100" doc:"Requests a key may make at once after being idle."`
	Prefix   string        `yaml:"prefix" default:"weft:rate:" doc:"Prefix of the Redis keys, so services sharing a Redis keep separate counters."`
	Timeout  time.Duration `yaml:"timeout" default:"50ms" doc:"Time allowed for the Redis call; after it the request is let through or refused, as fail_open says."`
	FailOpen bool          `yaml:"fail_open" default:"true" doc:"When Redis is unreachable, let requests through (true) or refuse them with UNAVAILABLE (false)."`
}

// Limiter checks requests against one limit.
type Limiter struct {
	cfg   Config
	limit redis_rate.Limit
	rl    *redis_rate.Limiter
}

// New returns a Limiter that keeps its counters in rdb.
func New(rdb goredis.UniversalClient, cfg Config) *Limiter {
	return &Limiter{
		cfg:   cfg,
		limit: redis_rate.Limit{Rate: cfg.Rate, Period: cfg.Period, Burst: cfg.Burst},
		rl:    redis_rate.NewLimiter(rdb),
	}
}

// Unwrap returns the redis_rate limiter, for limits the middleware does
// not express (several units per request, other keys).
func (l *Limiter) Unwrap() *redis_rate.Limiter { return l.rl }

// KeyFunc names the counter a request is charged to. Returning false
// leaves the request unlimited.
type KeyFunc func(ctx context.Context, req any) (string, bool)

// Middleware charges each request to the counter key names. A request
// over the limit fails with RESOURCE_EXHAUSTED (WEFT2501), with a
// Retry-After reply header and retry_after_ms in the error's metadata.
func (l *Limiter) Middleware(key KeyFunc) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			k, ok := key(ctx, req)
			if !ok {
				return next(ctx, req)
			}
			res, err := l.allow(ctx, k)
			switch {
			case err != nil:
				if refused := l.unchecked(ctx, err); refused != nil {
					return nil, refused
				}
			case res.Allowed == 0:
				return nil, exhausted(ctx, res.RetryAfter)
			}
			return next(ctx, req)
		}
	}
}

// allow charges one request to key, within the configured timeout.
func (l *Limiter) allow(ctx context.Context, key string) (*redis_rate.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, l.cfg.Timeout)
	defer cancel()
	return l.rl.Allow(ctx, l.cfg.Prefix+key, l.limit)
}

// unchecked returns the error for a request whose count could not be
// checked: nil (let it run) when fail_open is set, UNAVAILABLE (WEFT2502)
// otherwise. The caller's own cancellation keeps its code.
func (l *Limiter) unchecked(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if l.cfg.FailOpen {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("rate limit check timed out")
	}
	return weft.Wrap(err, weft.CodeUnavailable, "RATE_LIMIT_UNAVAILABLE", "rate limit could not be checked (WEFT2502)")
}

// exhausted is the error for a request over the limit; it sets the
// Retry-After header (whole seconds, rounded up) on the reply.
func exhausted(ctx context.Context, retryAfter time.Duration) error {
	secs := strconv.Itoa(int(math.Ceil(retryAfter.Seconds())))
	setReplyHeader(ctx, "Retry-After", secs)
	return weft.NewError(weft.CodeResourceExhausted, "RATE_LIMITED", "rate limit exceeded; retry after "+secs+"s (WEFT2501)").
		WithMetadata("retry_after_ms", strconv.FormatInt(retryAfter.Milliseconds(), 10))
}
