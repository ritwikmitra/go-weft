package load_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/load"
	"github.com/ritwikmitra/go-weft/resilience/breaker"
)

func TestGuardBulkhead(t *testing.T) {
	cfg := load.DefaultGuardConfig()
	cfg.MaxConcurrency, cfg.MaxWait = 1, 10*time.Millisecond
	g := load.NewGuard("db", cfg, breaker.Config{})
	release := make(chan struct{})
	go func() { _ = g.Do(context.Background(), func(context.Context) error { <-release; return nil }) }()
	time.Sleep(5 * time.Millisecond)
	err := g.Do(context.Background(), func(context.Context) error { return nil })
	if e := weft.FromError(err); e.Reason != "DEPENDENCY_BUSY" || e.Metadata["dependency"] != "db" {
		t.Fatalf("err %v", err)
	}
	close(release)
}

func TestGuardTimeoutAndBreaker(t *testing.T) {
	cfg := load.DefaultGuardConfig()
	cfg.Timeout = 5 * time.Millisecond
	var bc breaker.Config
	_ = config.ApplyDefaults(&bc)
	g := load.NewGuard("api", cfg, bc)
	calls := 0
	for range 200 {
		_ = g.Do(context.Background(), func(ctx context.Context) error {
			calls++
			<-ctx.Done()
			return ctx.Err()
		})
	}
	if calls > 60 {
		t.Fatalf("breaker let %d of 200 timed-out calls through", calls)
	}
}

func TestDependenciesConfig(t *testing.T) {
	type C struct {
		Dependencies load.Dependencies `yaml:"dependencies"`
	}
	dir := t.TempDir()
	write := func(s string) string {
		p := dir + "/c.yaml"
		if err := writeFile(p, s); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var c C
	err := config.Load(&c, config.File(write("dependencies:\n  postgres: {max_concurrency: 8}\n")), config.Args(nil))
	if err != nil {
		t.Fatal(err)
	}
	pg := c.Dependencies["postgres"]
	if pg.MaxConcurrency != 8 || pg.Timeout != 2*time.Second || !pg.Breaker {
		t.Fatalf("defaults not applied: %+v", pg)
	}
	err = config.Load(&c, config.File(write("dependencies:\n  postgres: {max_concurency: 8}\n")), config.Args(nil))
	if err == nil || !strings.Contains(err.Error(), "max_concurency") {
		t.Fatalf("typo accepted: %v", err)
	}
	gs := load.NewGuards(c.Dependencies, breaker.Config{})
	if a, b := gs.Get("other"), gs.Get("other"); a != b {
		t.Fatal("guards not shared")
	}
}

// TestGuardMaxWaitZero checks that max_wait 0 rejects at once when every
// slot is busy instead of waiting.
func TestGuardMaxWaitZero(t *testing.T) {
	cfg := load.DefaultGuardConfig()
	cfg.MaxConcurrency, cfg.MaxWait = 1, 0
	g := load.NewGuard("db", cfg, breaker.Config{})
	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = g.Do(context.Background(), func(context.Context) error { close(held); <-release; return nil })
	}()
	<-held
	defer close(release)
	start := time.Now()
	err := g.Do(context.Background(), func(context.Context) error { return nil })
	if weft.FromError(err).Reason != "DEPENDENCY_BUSY" || time.Since(start) > 5*time.Millisecond {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}
