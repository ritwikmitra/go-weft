// Package health implements liveness and readiness for Kubernetes probes.
//
// Liveness only says the process is running. Readiness is true while the App
// is serving and every registered check passes.
package health

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Check reports whether a dependency is usable. Return nil when healthy.
type Check func(ctx context.Context) error

// Checker holds readiness state and dependency checks.
type Checker struct {
	ready   atomic.Bool
	timeout time.Duration

	mu     sync.RWMutex
	checks map[string]Check
}

// New returns a Checker that starts not-ready.
func New() *Checker {
	return &Checker{checks: map[string]Check{}, timeout: time.Second}
}

// SetReady sets the App-controlled readiness flag.
func (c *Checker) SetReady(ready bool) { c.ready.Store(ready) }

// AddCheck registers a named readiness check, for example a database ping.
func (c *Checker) AddCheck(name string, fn Check) {
	c.mu.Lock()
	c.checks[name] = fn
	c.mu.Unlock()
}

// Result is the readiness report.
type Result struct {
	Ready  bool              `json:"ready"`
	Checks map[string]string `json:"checks,omitempty"`
}

// Ready runs every check and reports overall readiness.
func (c *Checker) Ready(ctx context.Context) Result {
	res := Result{Ready: c.ready.Load()}
	c.mu.RLock()
	names := make([]string, 0, len(c.checks))
	for n := range c.checks {
		names = append(names, n)
	}
	c.mu.RUnlock()
	sort.Strings(names)
	if len(names) > 0 {
		res.Checks = make(map[string]string, len(names))
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	for _, n := range names {
		c.mu.RLock()
		fn := c.checks[n]
		c.mu.RUnlock()
		if err := fn(ctx); err != nil {
			res.Ready = false
			res.Checks[n] = err.Error()
		} else {
			res.Checks[n] = "ok"
		}
	}
	return res
}

// LiveHandler serves /livez: always 200 while the process runs.
func (c *Checker) LiveHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
}

// ReadyHandler serves /readyz: 200 when ready, 503 otherwise, with a JSON report.
func (c *Checker) ReadyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := c.Ready(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if !res.Ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(res)
	})
}
