package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseFeatures(t *testing.T) {
	f, err := parseFeatures([]string{"postgres", " nats", "redis"})
	if err != nil || !f.Postgres || !f.NATS || !f.Redis || f.Kafka || !f.Outbox() {
		t.Fatalf("%+v %v", f, err)
	}
	if !slices.Equal(f.Names(), []string{"postgres", "nats", "redis"}) || !slices.Equal(f.Containers(), f.Names()) {
		t.Fatalf("names %v, containers %v", f.Names(), f.Containers())
	}
	for _, bad := range [][]string{{"mysql"}, {"nats", "kafka"}} {
		if _, err := parseFeatures(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	want := []string{"cache/otter", "cache/redis", "data/postgres", "otel", "protohttp", "pubsub/nats", "transport/grpc"}
	if got := f.Modules(); !slices.Equal(got, want) {
		t.Fatalf("modules %v", got)
	}
}

// renderWith renders the templates for a service with the features in
// with, failing if any Go file does not parse.
func renderWith(t *testing.T, with ...string) (string, []string) {
	t.Helper()
	f, err := parseFeatures(with)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d := serviceData{Name: "greeter", Module: "example.com/greeter", ProtoPkg: "greeter", GoPkg: "greeter",
		Service: "Greeter", WeftVersion: "v0.0.0", With: f}
	files, err := render(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, ".go") {
			if _, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, 0); err != nil {
				t.Errorf("%s does not parse: %v", name, err)
			}
		}
	}
	return dir, files
}

func TestRenderFeatures(t *testing.T) {
	featureFiles := []string{"cmd/greeter/wiring.go", "sqlc.yaml", "tools/sqlc.mod", "db/migrations/00001_greetings.sql",
		"db/migrations/migrations.go", "db/queries/greetings.sql", "internal/handler/greetings.go", "internal/handler/events.go"}
	_, plain := renderWith(t)
	for _, f := range featureFiles {
		if slices.Contains(plain, f) {
			t.Errorf("%s rendered without features", f)
		}
	}
	dir, all := renderWith(t, "postgres", "nats", "redis")
	for _, f := range featureFiles {
		if !slices.Contains(all, f) {
			t.Errorf("%s missing with every feature", f)
		}
	}
	yaml, _ := os.ReadFile(filepath.Join(dir, "service.yaml"))
	for _, want := range []string{"stream: GREETER", `subjects: ["greeter.>"]`, "localhost:5432/greeter", "greetings:"} {
		if !strings.Contains(string(yaml), want) {
			t.Errorf("service.yaml lacks %q", want)
		}
	}
	mig, _ := os.ReadFile(filepath.Join(dir, "db/migrations/00001_greetings.sql"))
	if !strings.Contains(string(mig), "CREATE TABLE weft_outbox") {
		t.Error("outbox table missing with postgres and nats")
	}
	_, kafka := renderWith(t, "kafka")
	if slices.Contains(kafka, "db/migrations/00001_greetings.sql") || !slices.Contains(kafka, "internal/handler/events.go") {
		t.Errorf("kafka only: %v", kafka)
	}
}

func TestRenderAddonFeatures(t *testing.T) {
	f, err := parseFeatures([]string{"auth", "prometheus"})
	if err != nil || len(f.Containers()) != 0 {
		t.Fatalf("%+v %v: containers %v", f, err, f.Containers())
	}
	if mods := f.Modules(); !slices.Contains(mods, "authn/jwt") || !slices.Contains(mods, "otel/prometheus") {
		t.Fatalf("modules %v", mods)
	}
	dir, _ := renderWith(t, "auth", "prometheus")
	checks := map[string][]string{
		"cmd/greeter/main.go":          {"authn.Middleware(verifier", "validate.Middleware(greeterv1.GreeterServiceValidation)", "prom.Mount(adminSrv)", "adminSrv.OpenAPI(greeterv1.GreeterServiceOpenAPI)", "weftotel.WithMetricReader(prom.Reader())"},
		"internal/conf/conf.go":        {"weftjwt.Config", "weftprom.Config"},
		"buf.yaml":                     {"buf.build/bufbuild/protovalidate"},
		"api/greeter/v1/greeter.proto": {`import "buf/validate/validate.proto";`, "min_len: 1"},
		"service.yaml":                 {"audience: [greeter]", "prometheus:"},
	}
	for file, wants := range checks {
		b, _ := os.ReadFile(filepath.Join(dir, file))
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %q", file, want)
			}
		}
	}
	plain, _ := renderWith(t)
	main, _ := os.ReadFile(filepath.Join(plain, "cmd/greeter/main.go"))
	if !strings.Contains(string(main), "adminSrv.OpenAPI(") || !strings.Contains(string(main), "validate.Middleware(") || strings.Contains(string(main), "authn") {
		t.Error("a plain service should serve OpenAPI, validate requests and have no authentication")
	}
}
