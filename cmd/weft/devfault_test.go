package main

import (
	"slices"
	"strings"
	"testing"
)

func TestProxiedEnv(t *testing.T) {
	var spec serviceSpec
	spec.Postgres.URL = "postgres://app:secret@localhost:5432/shop?sslmode=disable"
	spec.Redis.URL = "redis://localhost:6379/2"
	deps := []devDep{{Name: "postgres", Port: "5432"}, {Name: "redis", Port: "6379"}, {Name: "kafka", Port: "9092"}}
	env, err := proxiedEnv(spec, deps)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"WEFT_POSTGRES_URL=postgres://app:secret@localhost:25432/shop?sslmode=disable",
		"WEFT_REDIS_URL=redis://localhost:26379/2",
	}
	if !slices.Equal(env, want) {
		t.Fatalf("env = %v, want %v (kafka is not proxied)", env, want)
	}
}

func TestToxic(t *testing.T) {
	o := &faultOpts{toxicity: 0.5, upstream: true}
	toxic, err := o.toxic("postgres", "latency", []string{"latency=800"})
	if err != nil {
		t.Fatal(err)
	}
	attrs := toxic["attributes"].(map[string]int)
	if attrs["latency"] != 800 || attrs["jitter"] != 50 || toxic["stream"] != "upstream" || toxic["toxicity"] != 0.5 || toxic["name"] != "postgres_latency_upstream" {
		t.Fatalf("toxic = %v", toxic)
	}
	if toxicDefaults["latency"]["latency"] != 300 {
		t.Fatal("building a toxic changed the defaults")
	}
	for _, bad := range [][]string{{"latency", "latency"}, {"latency", "latency=fast"}, {"earthquake"}} {
		if _, err := o.toxic("postgres", bad[0], bad[1:]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestAirArgs(t *testing.T) {
	r := serviceRun{main: "./cmd/shop", args: []string{"--set", "app.log.level=debug"}}
	args := strings.Join(r.airArgs("/usr/local/bin/weft"), " ")
	for _, want := range []string{
		`"/usr/local/bin/weft" gen --code-only && go build -o tmp/weft-dev/service ./cmd/shop`,
		"-build.exclude_dir gen,tmp,deploy,tools,vendor,.git",
		"-build.send_interrupt true",
		"-build.args_bin --set,app.log.level=debug",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("air args lack %q:\n%s", want, args)
		}
	}
}
