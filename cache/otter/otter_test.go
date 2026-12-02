package otter_test

import (
	"context"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/otter"
	"github.com/ritwikmitra/go-weft/config"
)

func TestL1(t *testing.T) {
	l := otter.New[string](100)
	l.Set("a", cache.Entry[string]{Value: "x"}, 30*time.Millisecond)
	if e, ok := l.Get("a"); !ok || e.Value != "x" {
		t.Fatalf("%+v %v", e, ok)
	}
	l.Delete("a")
	if _, ok := l.Get("a"); ok {
		t.Fatal("deleted entry present")
	}
	l.Set("b", cache.Entry[string]{Value: "y"}, 20*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if _, ok := l.Get("b"); ok {
		t.Fatal("expired entry present")
	}
}

func TestWithCache(t *testing.T) {
	calls := 0
	c, err := cache.New("t", config.Defaults[cache.Config](), cache.Options[int, string]{
		Source: func(context.Context, int) (string, error) { calls++; return "v", nil },
		L1:     otter.New[string](10),
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if v, err := c.Get(context.Background(), 7); v != "v" || err != nil {
			t.Fatal(v, err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d source calls", calls)
	}
}
