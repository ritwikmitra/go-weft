// Package ratelimit builds the token-bucket limiters weft configures from
// rate_limit and burst settings.
package ratelimit

import "golang.org/x/time/rate"

// New returns a limiter allowing perSecond requests per second, or nil when
// perSecond is not positive (no limit). A burst that is not positive
// defaults to max(1, perSecond), so one second's worth of requests may
// arrive at once.
func New(perSecond float64, burst int) *rate.Limiter {
	if perSecond <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = max(1, int(perSecond))
	}
	return rate.NewLimiter(rate.Limit(perSecond), burst)
}
