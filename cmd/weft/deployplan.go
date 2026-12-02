package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// deployPlan is a resolved set of manifests saved by `weft deploy plan`
// for `weft deploy apply` to apply unchanged.
type deployPlan struct {
	Digest    string    `json:"digest"`  // first 12 hex digits of the manifests' SHA-256
	Context   string    `json:"context"` // kubeconfig context it was diffed against
	Created   time.Time `json:"created"`
	Manifests string    `json:"manifests"`
	Diff      string    `json:"-"`
}

// planTTL is how long a plan may be applied: the cluster drifts.
const planTTL = time.Hour

// planPath is where the plan with digest is saved.
func planPath(digest string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "weft", "plans", digest+".json")
}

// savePlan stores manifests planned against kubeContext and returns the
// plan, with diff attached for the caller to show.
func savePlan(kubeContext, manifests, diff string) (deployPlan, error) {
	sum := sha256.Sum256([]byte(kubeContext + "\n" + manifests))
	p := deployPlan{Digest: hex.EncodeToString(sum[:])[:12], Context: kubeContext, Created: time.Now().UTC(), Manifests: manifests, Diff: diff}
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	path := planPath(p.Digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return p, err
	}
	return p, os.WriteFile(path, b, 0o600)
}

// loadPlan returns the saved plan with digest. A missing, expired or
// altered plan is WEFT1708.
func loadPlan(digest string) (deployPlan, error) {
	var p deployPlan
	b, err := os.ReadFile(planPath(digest))
	if errors.Is(err, fs.ErrNotExist) {
		return p, fmt.Errorf("no plan %s (WEFT1708): run weft deploy plan; a plan is applied once", digest)
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("plan %s is unreadable (WEFT1708): %w", digest, err)
	}
	sum := sha256.Sum256([]byte(p.Context + "\n" + p.Manifests))
	if hex.EncodeToString(sum[:])[:12] != digest {
		return p, fmt.Errorf("plan %s was altered (WEFT1708): run weft deploy plan", digest)
	}
	if time.Since(p.Created) > planTTL {
		return p, fmt.Errorf("plan %s is older than %s (WEFT1708): run weft deploy plan again", digest, planTTL)
	}
	return p, nil
}
