package cache_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
)

// warmSource has every key except "gone" and fails for "broken".
func warmSource(src *source) func(context.Context, string) (string, error) {
	return func(ctx context.Context, k string) (string, error) {
		switch k {
		case "gone":
			src.calls.Add(1)
			return "", weft.NewError(weft.CodeNotFound, "NO_USER", "no such user")
		case "broken":
			src.calls.Add(1)
			return "", weft.NewError(weft.CodeUnavailable, "DB_DOWN", "database down")
		}
		return src.get(ctx, k)
	}
}

func TestWarmLoadsKeysAndTombstones(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: warmSource(src), L1: &mapL1{}})
	if err := c.Warm(context.Background(), []string{"a", "b", "gone"}); err != nil {
		t.Fatalf("Warm: %v", err)
	}
	before := src.calls.Load()
	mustGet(t, c, "a", "v-a")
	mustGet(t, c, "b", "v-b")
	if _, err := c.Get(context.Background(), "gone"); weft.CodeOf(err) != weft.CodeNotFound {
		t.Fatalf("Get(gone) = %v, want NOT_FOUND", err)
	}
	if after := src.calls.Load(); after != before {
		t.Fatalf("reads after Warm called the source %d times", after-before)
	}
}

func TestWarmerFailsOnSourceAndListErrors(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: warmSource(src), L1: &mapL1{}})
	list := func(context.Context) ([]string, error) { return []string{"a", "broken"}, nil }
	err := c.Warmer(list)(context.Background())
	if err == nil || !strings.Contains(err.Error(), "WEFT1904") || weft.CodeOf(err) != weft.CodeUnavailable {
		t.Fatalf("Warmer = %v, want UNAVAILABLE wrapped in WEFT1904", err)
	}
	mustGet(t, c, "a", "v-a") // the other keys are still loaded
	listErr := errors.New("no top keys")
	failing := func(context.Context) ([]string, error) { return nil, listErr }
	if err := c.Warmer(failing)(context.Background()); !errors.Is(err, listErr) {
		t.Fatalf("Warmer = %v, want the listing error", err)
	}
}

func TestWarmStopsWhenContextEnds(t *testing.T) {
	src := &source{value: "v-"}
	c := newCache(t, cfg(nil), cache.Options[string, string]{Source: warmSource(src), L1: &mapL1{}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	keys := make([]string, 1000)
	for i := range keys {
		keys[i] = "k" + string(rune('a'+i%26))
	}
	if err := c.Warm(ctx, keys); !errors.Is(err, context.Canceled) {
		t.Fatalf("Warm = %v, want context.Canceled", err)
	}
}
