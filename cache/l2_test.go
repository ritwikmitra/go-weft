package cache_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
)

// brokenL2 fails every call.
type brokenL2 struct{}

var errDown = errors.New("connection refused")

func (brokenL2) Get(context.Context, string) ([]byte, bool, error)        { return nil, false, errDown }
func (brokenL2) Set(context.Context, string, []byte, time.Duration) error { return errDown }
func (brokenL2) Delete(context.Context, string) error                     { return errDown }
func (brokenL2) TryLease(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, errDown
}
func (brokenL2) ReleaseLease(context.Context, string, string) error { return errDown }

func TestL2DownStillServes(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: src.get, L2: brokenL2{}})
	mustGet(t, c, "a", "v-a")
}

// hangingL2 blocks every call until its context ends, like an
// unreachable server.
type hangingL2 struct{}

func (hangingL2) Get(ctx context.Context, _ string) ([]byte, bool, error) {
	<-ctx.Done()
	return nil, false, ctx.Err()
}
func (hangingL2) Set(ctx context.Context, _ string, _ []byte, _ time.Duration) error {
	<-ctx.Done()
	return ctx.Err()
}
func (hangingL2) Delete(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() }

func TestHangingL2IsBounded(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(func(c *cache.Config) { c.L2Timeout = 20 * time.Millisecond }),
		cache.Options[string, string]{Source: src.get, L2: hangingL2{}})
	start := time.Now()
	mustGet(t, c, "a", "v-a")
	if err := c.Invalidate(context.Background(), "a"); weft.CodeOf(err) != weft.CodeUnavailable {
		t.Fatalf("invalidate: %v", err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("took %s with l2_timeout 20ms", d)
	}
}
