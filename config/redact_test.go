package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"postgres://app:s3cret@db:5432/app?sslmode=require": "postgres://app:xxxxx@db:5432/app?sslmode=require",
		"redis://localhost:6379/0":                          "redis://localhost:6379/0",
		"rediss://:pw@cache:6380/1":                         "rediss://:xxxxx@cache:6380/1",
		"nats://u:p@n1:4222,nats://u:p@n2:4222":             "nats://u:xxxxx@n1:4222,nats://u:xxxxx@n2:4222",
		"root:p@ss:w@rd@tcp(db:3306)/app":                   "root:xxxxx@tcp(db:3306)/app",
		"opaque-api-token":                                  "xxxxx",
	} {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrintRedactsSecrets(t *testing.T) {
	type db struct {
		URL  string `yaml:"url" default:"postgres://u:default@localhost/db" secret:"true" doc:"x"`
		Name string `yaml:"name" default:"plain" doc:"y"`
	}
	type cfg struct {
		DB db `yaml:"db"`
	}
	typ := reflect.TypeFor[cfg]()
	fields, err := walk(typ)
	if err != nil {
		t.Fatal(err)
	}
	out, err := defaultsYAML(typ, fields, "APP")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "postgres://u:xxxxx@localhost/db") || strings.Contains(s, "default@") || !strings.Contains(s, "plain") {
		t.Fatalf("secret not redacted, or plain value missing:\n%s", s)
	}
}

func TestEffectiveSecretsMode(t *testing.T) {
	type cfg struct {
		URL string `yaml:"url" default:"postgres://u:pw@localhost/db" secret:"true" doc:"x"`
	}
	for mode, want := range map[string]string{"effective": "u:xxxxx@", "effective-secrets": "u:pw@"} {
		var out strings.Builder
		var c cfg
		if err := Load(&c, Args([]string{"--print-config", mode}), Output(&out)); !errors.Is(err, ErrExit) {
			t.Fatalf("%s: %v", mode, err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("%s printed:\n%s", mode, out.String())
		}
	}
}
