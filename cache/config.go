package cache

import (
	"errors"
	"time"
)

// Config is one entry of the `caches` section of service.yaml. Every field
// has a default; read an entry with cfg.Caches.Get("users").
type Config struct {
	TTL          time.Duration `yaml:"ttl" default:"10m" doc:"How long a loaded value is valid. Shared (L2) entries are kept for ttl + stale_if_error."`
	SoftTTL      time.Duration `yaml:"soft_ttl" default:"8m" doc:"Age after which a value is still served but refreshed in the background (stale-while-revalidate); 0 or more than ttl means ttl."`
	StaleIfError time.Duration `yaml:"stale_if_error" default:"30m" doc:"How long past ttl an old value may be served while the source fails."`
	NegativeTTL  time.Duration `yaml:"negative_ttl" default:"30s" doc:"How long a not-found result is cached (tombstone); 0 disables."`
	Jitter       float64       `yaml:"jitter" default:"0.1" doc:"Random spread of ttl (0.1 means ±10%), so entries written together do not expire together."`
	Lease        time.Duration `yaml:"lease" default:"2s" doc:"How long one replica may hold the right to load a missing key while the others wait for it; 0 disables leases."`
	EarlyRefresh string        `yaml:"early_refresh" default:"xfetch" enum:"xfetch,none" doc:"Refresh popular keys before soft_ttl with a probability that grows near it (XFetch)."`
	Version      int           `yaml:"version" default:"1" doc:"Part of every shared key; bump it to invalidate the whole cache."`
	L2Timeout    time.Duration `yaml:"l2_timeout" default:"250ms" doc:"Time one call to the shared tier may take; a slow or unreachable L2 is then treated as a miss (and trips its breaker) instead of holding requests."`
	L1           L1Config      `yaml:"l1"`
}

// L1Config sizes the in-process tier.
type L1Config struct {
	MaxEntries int           `yaml:"max_entries" default:"10000" doc:"Entries the in-process cache holds before evicting."`
	TTL        time.Duration `yaml:"ttl" default:"30s" doc:"How long one replica keeps a value in memory; bounds how stale it can be after another replica changes it."`
}

// Validate checks the ranges the struct tags cannot express.
func (c *Config) Validate() error {
	var errs []error
	if c.TTL <= 0 {
		errs = append(errs, errors.New("ttl must be positive"))
	}
	if c.Jitter < 0 || c.Jitter >= 1 {
		errs = append(errs, errors.New("jitter must be at least 0 and below 1"))
	}
	if c.L2Timeout <= 0 {
		errs = append(errs, errors.New("l2_timeout must be positive"))
	}
	if c.L1.MaxEntries < 1 || c.L1.TTL <= 0 {
		errs = append(errs, errors.New("l1.max_entries and l1.ttl must be positive"))
	}
	return errors.Join(errs...)
}

// softTTL returns the soft TTL, clamped to (0, ttl].
func (c *Config) softTTL(ttl time.Duration) time.Duration {
	if c.SoftTTL <= 0 || c.SoftTTL > ttl {
		return ttl
	}
	return c.SoftTTL
}
