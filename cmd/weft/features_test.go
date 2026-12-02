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
	if !slices.Equal(f.Names(), []string{"postgres", "nats", "redis"}) {
		t.Fatalf("names %v", f.Names())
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
