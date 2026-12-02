package load

import (
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/resilience/breaker"
)

// GuardConfig bounds calls to one dependency. Every field has a default.
type GuardConfig struct {
	Timeout        time.Duration `yaml:"timeout" default:"2s" doc:"Timeout for one call to the dependency."`
	MaxConcurrency int           `yaml:"max_concurrency" default:"64" doc:"Concurrent calls allowed (bulkhead); 0 means unlimited."`
	MaxWait        time.Duration `yaml:"max_wait" default:"100ms" doc:"How long a call may wait for a free slot before it is rejected."`
	RateLimit      float64       `yaml:"rate_limit" default:"0" doc:"Calls per second; 0 means unlimited."`
	Burst          int           `yaml:"burst" default:"0" doc:"Rate-limit burst; 0 means max(1, rate_limit)."`
	Breaker        bool          `yaml:"breaker" default:"true" doc:"Reject calls locally while the dependency is failing (resilience.breaker settings)."`
}

// Dependencies maps a dependency name to its guard settings, under the
// `dependencies` key of service.yaml. Fields left out of an entry take
// their defaults, and unknown keys are rejected:
//
//	dependencies:
//	  postgres: {max_concurrency: 32}
//	  fx-api:   {timeout: 500ms, rate_limit: 50}
type Dependencies = config.Map[GuardConfig]

// DefaultGuardConfig returns a GuardConfig with every default applied.
func DefaultGuardConfig() GuardConfig { return config.Defaults[GuardConfig]() }

// Guards hands out one Guard per dependency name, built from the
// `dependencies` config. Names without an entry get the defaults.
type Guards struct {
	deps    Dependencies
	breaker breaker.Config
	mu      sync.Mutex
	guards  map[string]*Guard
}

// NewGuards returns the guard set for deps.
func NewGuards(deps Dependencies, b breaker.Config) *Guards {
	return &Guards{deps: deps, breaker: b, guards: map[string]*Guard{}}
}

// Get returns the guard for name, creating it on first use.
func (gs *Guards) Get(name string) *Guard {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if g, ok := gs.guards[name]; ok {
		return g
	}
	g := NewGuard(name, gs.deps.Get(name), gs.breaker)
	gs.guards[name] = g
	return g
}
