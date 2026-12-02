// Package resilience protects a service and the services it calls.
//
// Server side, one middleware applies, per method: load shedding, a rate
// limit, a concurrency limit and a timeout. Client side, Client applies the
// callee's timeout, a breaker and budgeted retries for idempotent methods.
//
// Per-method behaviour is declared in the proto with the weft.v1.method
// option (weft gen turns it into a generated Policies map); everything else
// comes from service.yaml under `resilience`:
//
//	rpc GetOrder(GetOrderRequest) returns (Order) {
//	  option (weft.v1.method) = {timeout: "300ms", idempotent: true, rate_limit: 500};
//	}
//
//	mw := []weft.Middleware{..., resilience.Server(cfg.Resilience, resilience.Methods(ordersv1.OrdersServicePolicies))}
package resilience

import (
	"maps"
	"time"

	"github.com/ritwikmitra/go-weft/resilience/breaker"
	"github.com/ritwikmitra/go-weft/resilience/retry"
	"github.com/ritwikmitra/go-weft/resilience/shed"
)

// Config holds the service-wide resilience settings. Every field has a
// default; embed it in the service config under `resilience`.
type Config struct {
	Timeout  time.Duration  `yaml:"timeout" default:"1s" doc:"Server timeout for methods without a weft.v1 timeout."`
	Shedding shed.Config    `yaml:"shedding"`
	Breaker  breaker.Config `yaml:"breaker"`
	Retry    retry.Config   `yaml:"retry"`
}

// Policy is the per-method behaviour declared with the weft.v1.method (or
// weft.v1.service) proto option. Zero values mean "not set": the service
// default timeout applies, and there is no rate or concurrency limit.
type Policy struct {
	Timeout        time.Duration // server timeout; clients use it as the call deadline
	Idempotent     bool          // safe to retry; GET routes are idempotent unless declared otherwise
	RateLimit      float64       // requests per second per instance
	Burst          int           // rate-limit burst; defaults to max(1, RateLimit)
	MaxConcurrency int           // concurrent requests per instance
	Critical       bool          // never shed (health-like or must-succeed methods)
}

// Policies maps a full operation name ("/pkg.Service/Method") to its policy.
// weft gen writes one per service: <Service>Policies.
type Policies map[string]Policy

// merge combines ps into one map; a later entry for the same operation wins.
func merge(ps []Policies) Policies {
	out := Policies{}
	for _, p := range ps {
		maps.Copy(out, p)
	}
	return out
}
