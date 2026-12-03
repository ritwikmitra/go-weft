package cache_test

import (
	"context"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/config"
)

// knownKeys is a Filter holding exactly its keys.
type knownKeys map[string]bool

func (k knownKeys) MayContain(key string) bool { return k[key] }

func TestFilterRejectsUnknownKeys(t *testing.T) {
	var loads int
	c, err := cache.New("users", config.Defaults[cache.Config](), cache.Options[string, string]{
		Source: func(_ context.Context, k string) (string, error) { loads++; return "user " + k, nil },
		Filter: knownKeys{"alice": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(context.Background(), "mallory"); weft.CodeOf(err) != weft.CodeNotFound {
		t.Fatalf("unknown key: err = %v, want NOT_FOUND", err)
	}
	if v, err := c.Get(context.Background(), "alice"); err != nil || v != "user alice" {
		t.Fatalf("known key: %q, %v", v, err)
	}
	if loads != 1 {
		t.Fatalf("%d source loads, want 1 (the filtered key must not reach the source)", loads)
	}
}
