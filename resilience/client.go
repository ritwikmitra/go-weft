package resilience

import (
	"context"

	"github.com/ritwikmitra/go-weft/internal/deadline"
	"github.com/ritwikmitra/go-weft/resilience/breaker"
	"github.com/ritwikmitra/go-weft/resilience/retry"
)

// Client protects calls to one dependency (another service): the callee's
// declared timeout, a breaker, and retries of idempotent methods within a
// retry budget. Create one per dependency and share it.
type Client struct {
	cfg      Config
	policies Policies
	breaker  *breaker.Breaker
	budget   *retry.Budget
}

// NewClient returns a Client for the dependency name. Pass the callee's
// generated policies so the client knows its timeouts and which methods
// are idempotent; when several maps name the same operation, the last wins.
func NewClient(name string, cfg Config, policies ...Policies) *Client {
	return &Client{cfg: cfg, policies: merge(policies), breaker: breaker.New(name, cfg.Breaker), budget: retry.NewBudget(cfg.Retry)}
}

// Breaker returns the client's breaker.
func (c *Client) Breaker() *breaker.Breaker { return c.breaker }

// Call runs fn, the call to operation op, with the client's protection.
// fn must return errors that weft.CodeOf understands (*weft.Error, or
// context errors); the gRPC transport converts statuses for you.
func (c *Client) Call(ctx context.Context, op string, fn func(context.Context) error) error {
	p := c.policies[op]
	ctx, cancel := deadline.Cap(ctx, p.Timeout)
	defer cancel()
	attempt := func(ctx context.Context) error { return c.breaker.Do(ctx, fn) }
	if !p.Idempotent || c.cfg.Retry.MaxAttempts <= 1 {
		return attempt(ctx)
	}
	return retry.Do(ctx, c.cfg.Retry, c.budget, attempt)
}
