package load

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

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
// their defaults:
//
//	dependencies:
//	  postgres: {max_concurrency: 32}
//	  fx-api:   {timeout: 500ms, rate_limit: 50}
type Dependencies map[string]GuardConfig

// UnmarshalYAML fills each entry from the defaults first and rejects
// unknown keys, like the rest of the config.
func (d *Dependencies) UnmarshalYAML(n *yaml.Node) error {
	var raw map[string]yaml.Node
	if err := n.Decode(&raw); err != nil {
		return err
	}
	known := guardKeys()
	out := make(Dependencies, len(raw))
	for name, node := range raw {
		var keys map[string]any
		if err := node.Decode(&keys); err != nil {
			return fmt.Errorf("dependencies.%s: %w", name, err)
		}
		for k := range keys {
			if !known[k] {
				return fmt.Errorf("dependencies.%s: unknown key %q (WEFT1002); valid keys: %s", name, k, strings.Join(slices.Sorted(maps.Keys(known)), ", "))
			}
		}
		cfg := DefaultGuardConfig()
		if err := node.Decode(&cfg); err != nil {
			return fmt.Errorf("dependencies.%s: %w", name, err)
		}
		out[name] = cfg
	}
	*d = out
	return nil
}

// DefaultGuardConfig returns a GuardConfig with every default applied.
func DefaultGuardConfig() GuardConfig {
	var c GuardConfig
	if err := config.ApplyDefaults(&c); err != nil {
		panic(err) // the struct tags are fixed; covered by tests
	}
	return c
}

// guardKeys returns the yaml keys GuardConfig accepts.
func guardKeys() map[string]bool {
	t := reflect.TypeFor[GuardConfig]()
	keys := map[string]bool{}
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		keys[name] = true
	}
	return keys
}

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
	cfg, ok := gs.deps[name]
	if !ok {
		cfg = DefaultGuardConfig()
	}
	g := NewGuard(name, cfg, gs.breaker)
	gs.guards[name] = g
	return g
}
