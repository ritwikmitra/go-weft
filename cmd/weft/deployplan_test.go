package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPlanRoundTrip(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir()) // macOS: UserCacheDir is under HOME
	p, err := savePlan("kind-weft", "kind: Deployment\n", "+ replicas")
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadPlan(p.Digest)
	if err != nil || got.Context != "kind-weft" || got.Manifests != "kind: Deployment\n" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := loadPlan("000000000000"); err == nil || !strings.Contains(err.Error(), "WEFT1708") {
		t.Fatalf("missing plan: %v", err)
	}
	// An edited plan no longer matches its digest.
	b, _ := os.ReadFile(planPath(p.Digest))
	_ = os.WriteFile(planPath(p.Digest), []byte(strings.Replace(string(b), "Deployment", "Rollout", 1)), 0o600)
	if _, err := loadPlan(p.Digest); err == nil || !strings.Contains(err.Error(), "altered") {
		t.Fatalf("altered plan: %v", err)
	}
	old := deployPlan{Context: "c", Manifests: "m"}
	stale, _ := savePlan(old.Context, old.Manifests, "")
	stale.Created = time.Now().Add(-2 * planTTL)
	writePlanForTest(t, stale)
	if _, err := loadPlan(stale.Digest); err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("stale plan: %v", err)
	}
}

// writePlanForTest saves p as it is, keeping its Created time.
func writePlanForTest(t *testing.T, p deployPlan) {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath(p.Digest), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNewObjects(t *testing.T) {
	got, err := newObjects("kind: Namespace\nmetadata: {name: orders}\n---\nkind: Rollout\nmetadata: {name: orders, namespace: orders}\n")
	if err != nil || got != "+ Namespace orders\n+ Rollout orders/orders\n" {
		t.Fatalf("%q %v", got, err)
	}
}
