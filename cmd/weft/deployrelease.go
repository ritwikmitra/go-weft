package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// releaseDir holds the release kustomization: deploy/gen pinned to a
// built image, which is what Argo CD syncs.
const releaseDir = "deploy/release"

// deployReleaseCmd is `weft deploy release`.
func deployReleaseCmd(g *globals, o *deployOpts) *cobra.Command {
	c := &cobra.Command{
		Use:   "release",
		Short: "Build and push the image, and pin deploy/gen to it in deploy/release (for GitOps)",
		Long: `Builds and pushes the image with ko and writes deploy/release/kustomization.yaml:
the manifests in deploy/gen with the ko:// image replaced by the pushed digest.
Commit it (CI opens a pull request); Argo CD syncs deploy/release
(deploy.gitops.path), so what runs is always a reviewed commit.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ref, err := o.release(g)
			if err != nil {
				return err
			}
			return g.print(map[string]any{"image": ref, "path": releaseDir + "/kustomization.yaml"},
				fmt.Sprintf("Pinned %s in %s/kustomization.yaml. Commit it.", ref, releaseDir))
		},
	}
	c.Flags().StringVar(&o.repo, "repo", "", "image repository (default: $KO_DOCKER_REPO)")
	return c
}

// release builds and pushes the image of the service in the current
// directory and writes the release kustomization. It returns the pushed
// image reference (with digest). Failures are WEFT1707.
func (o *deployOpts) release(g *globals) (string, error) {
	repo := cmp.Or(o.repo, os.Getenv("KO_DOCKER_REPO"))
	if repo == "" {
		return "", errors.New("no image repository (WEFT1707): pass --repo or set KO_DOCKER_REPO")
	}
	image, err := koImage(".")
	if err != nil {
		return "", err
	}
	main, err := findMain(".")
	if err != nil {
		return "", err
	}
	g.progressf("==> ko build (push to %s)\n", repo)
	out, err := output(command{Args: []string{"go", "run", "github.com/google/ko@" + koVersion, "build", "--base-import-paths", main},
		Env: []string{"KO_DOCKER_REPO=" + repo}})
	if err != nil {
		return "", fmt.Errorf("WEFT1707: %w", err)
	}
	ref := strings.TrimSpace(out)
	name, digest, ok := strings.Cut(ref, "@")
	if !ok {
		return "", fmt.Errorf("ko printed %q, not an image digest (WEFT1707)", ref)
	}
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		return "", err
	}
	k := fmt.Sprintf(`# Written by weft deploy release: deploy/gen with the image built from this
# commit. Argo CD syncs this directory; commit the change.
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../gen
images:
  - name: %s
    newName: %s
    digest: %s
`, image, name, digest)
	return ref, os.WriteFile(filepath.Join(releaseDir, "kustomization.yaml"), []byte(k), 0o644)
}
