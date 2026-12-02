package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
)

type tier struct {
	TTL time.Duration `yaml:"ttl" default:"30s"`
}

type entry struct {
	L1   tier   `yaml:"l1"`
	Mode string `yaml:"mode" default:"fast" enum:"fast,slow"`
}

type withMap struct {
	Caches config.Map[entry] `yaml:"caches"`
}

func loadMap(t *testing.T, yaml string) (withMap, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	var c withMap
	return c, config.Load(&c, config.File(p), config.Args(nil))
}

func TestMapDefaults(t *testing.T) {
	c, err := loadMap(t, "caches:\n  users: {l1: {ttl: 5s}}\n  orders: {}\n")
	if err != nil {
		t.Fatal(err)
	}
	if u := c.Caches["users"]; u.L1.TTL != 5*time.Second || u.Mode != "fast" {
		t.Fatalf("users %+v", u)
	}
	if o := c.Caches["orders"]; o.L1.TTL != 30*time.Second {
		t.Fatalf("orders %+v", o)
	}
}

func TestMapUnknownKey(t *testing.T) {
	for _, in := range []string{
		"caches:\n  users: {l1: {tll: 5s}}\n",
		"caches:\n  users: {l3: {}}\n",
		"caches:\n  users: {mode: fast, nope: 1}\n",
	} {
		_, err := loadMap(t, in)
		if err == nil || !strings.Contains(err.Error(), "WEFT1002") || !strings.Contains(err.Error(), "line 2") {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestMapValidate(t *testing.T) {
	_, err := loadMap(t, "caches:\n  users: {mode: medium}\n")
	if err == nil || !strings.Contains(err.Error(), "WEFT1004") || !strings.Contains(err.Error(), `users.mode: "medium"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestMapGet(t *testing.T) {
	m := config.Map[entry]{"users": {Mode: "slow"}}
	if m.Get("users").Mode != "slow" || m.Get("other").Mode != "fast" || m.Get("other").L1.TTL != 30*time.Second {
		t.Fatalf("%+v %+v", m.Get("users"), m.Get("other"))
	}
}
