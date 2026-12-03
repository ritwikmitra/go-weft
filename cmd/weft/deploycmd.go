package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

// koVersion is the ko that `weft deploy plan` builds images with.
const koVersion = "v0.19.1"

// deployOpts are the flags of `weft deploy`.
type deployOpts struct {
	context string // kubeconfig context; empty means the current one
	repo    string // image repository; empty means $KO_DOCKER_REPO
	approve string // plan digest that `apply` applies
}

// deployCmd is `weft deploy`: plan, then apply exactly what was planned.
func deployCmd(g *globals) *cobra.Command {
	o := &deployOpts{}
	c := &cobra.Command{
		Use:   "deploy",
		Short: "Build the image with ko, show what would change in the cluster, then apply that plan",
		Long: `Deploys deploy/gen (run weft gen first) in two steps, so a person or an
agent always sees the change before it happens:

  weft deploy plan                    build and push the image (ko), kubectl diff,
                                      save the result under a digest
  weft deploy apply --approve DIGEST  apply that saved plan, to the same context
  weft deploy release                 build, push and pin the image in deploy/release
                                      for Argo CD (deploy.gitops)

The image goes to --repo or $KO_DOCKER_REPO (kind.local loads it into a
kind cluster). Applying needs the cluster add-ons the manifests use:
weft platform install --with keda,rollouts.`,
	}
	c.PersistentFlags().StringVar(&o.context, "context", "", "kubeconfig context (default: the current context)")
	c.AddCommand(deployPlanCmd(g, o), deployApplyCmd(g, o), deployReleaseCmd(g, o))
	return c
}

// deployPlanCmd is `weft deploy plan`.
func deployPlanCmd(g *globals, o *deployOpts) *cobra.Command {
	c := &cobra.Command{
		Use:   "plan",
		Short: "Build and push the image, diff the manifests against the cluster and save the plan",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, err := o.plan(g)
			if err != nil {
				return err
			}
			human := fmt.Sprintf("%s\nPlan %s for context %s. Apply it with:\n  weft deploy apply --approve %s",
				cmp.Or(strings.TrimSpace(p.Diff), "No changes."), p.Digest, p.Context, p.Digest)
			return g.print(map[string]any{"digest": p.Digest, "context": p.Context, "diff": p.Diff, "changes": p.Diff != ""}, human)
		},
	}
	c.Flags().StringVar(&o.repo, "repo", "", "image repository (default: $KO_DOCKER_REPO)")
	return c
}

// deployApplyCmd is `weft deploy apply`: apply a saved plan if it is
// still valid for the current context, then forget it.
func deployApplyCmd(g *globals, o *deployOpts) *cobra.Command {
	c := &cobra.Command{
		Use:   "apply --approve DIGEST",
		Short: "Apply a plan made by weft deploy plan",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, err := loadPlan(o.approve)
			if err != nil {
				return err
			}
			if ctx, err := o.currentContext(); err != nil || ctx != p.Context {
				return fmt.Errorf("plan %s was made for context %q, not %q (WEFT1708): plan again for this cluster", p.Digest, p.Context, ctx)
			}
			out, err := execute(command{Args: o.kubectl("apply", "--server-side", "--force-conflicts", "-f", "-"), Stdin: p.Manifests})
			if err != nil {
				return fmt.Errorf("applying plan %s (WEFT1707): %w", p.Digest, err)
			}
			_ = os.Remove(planPath(p.Digest)) // applied: it cannot be approved twice
			return g.print(map[string]any{"digest": p.Digest, "context": p.Context, "applied": strings.Fields(out)}, strings.TrimSpace(out))
		},
	}
	c.Flags().StringVar(&o.approve, "approve", "", "digest printed by weft deploy plan (required)")
	_ = c.MarkFlagRequired("approve")
	return c
}

// plan renders deploy/gen with kustomize, resolves the ko:// images (ko
// builds and pushes them), diffs the result against the cluster and saves
// it. Failures are WEFT1707.
func (o *deployOpts) plan(g *globals) (deployPlan, error) {
	if _, err := os.Stat(filepath.Join(genDir, "kustomization.yaml")); err != nil {
		return deployPlan{}, fmt.Errorf("no %s/kustomization.yaml (WEFT1707): run weft gen, with a deploy: section in the config", genDir)
	}
	repo := cmp.Or(o.repo, os.Getenv("KO_DOCKER_REPO"))
	if repo == "" {
		return deployPlan{}, errors.New("no image repository (WEFT1707): pass --repo or set KO_DOCKER_REPO (kind.local for kind)")
	}
	kubeContext, err := o.currentContext()
	if err != nil {
		return deployPlan{}, err
	}
	g.progressf("==> kustomize %s\n", genDir)
	manifests, err := output(command{Args: []string{"kubectl", "kustomize", genDir}})
	if err != nil {
		return deployPlan{}, fmt.Errorf("WEFT1707: %w", err)
	}
	if manifests, err = o.withAlerts(g, manifests); err != nil {
		return deployPlan{}, err
	}
	g.progressf("==> ko resolve (build and push to %s)\n", repo)
	resolved, err := output(command{Args: []string{"go", "run", "github.com/google/ko@" + koVersion, "resolve", "-f", "-"},
		Stdin: manifests, Env: []string{"KO_DOCKER_REPO=" + repo, "KO_CONTEXT=" + kubeContext}})
	if err != nil {
		return deployPlan{}, fmt.Errorf("WEFT1707: %w", err)
	}
	diff, err := o.diff(resolved)
	if err != nil {
		return deployPlan{}, err
	}
	return savePlan(kubeContext, resolved, diff)
}

// diff returns `kubectl diff` of manifests against the cluster; empty
// means no change. kubectl exits 1 when there are differences. Conflicts
// are forced, as apply forces them: the Argo Rollouts traffic plugin owns
// the route weights between deploys, and a new version starts its canary
// from stable anyway. Into a
// namespace that does not exist yet kubectl cannot diff, so every object
// is listed as new.
func (o *deployOpts) diff(manifests string) (string, error) {
	out, err := output(command{Args: o.kubectl("diff", "--server-side", "--force-conflicts", "-f", "-"), Stdin: manifests})
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return out, nil
	}
	if err != nil && strings.Contains(err.Error(), "namespaces") && strings.Contains(err.Error(), "not found") {
		return newObjects(manifests)
	}
	if err != nil {
		return "", fmt.Errorf("WEFT1707: %w", err)
	}
	return out, nil
}

// currentContext returns --context or kubectl's current context.
func (o *deployOpts) currentContext() (string, error) {
	if o.context != "" {
		return o.context, nil
	}
	out, err := output(command{Args: []string{"kubectl", "config", "current-context"}})
	if err != nil {
		return "", fmt.Errorf("no Kubernetes context (WEFT1702): %w", err)
	}
	return strings.TrimSpace(out), nil
}

// kubectl returns kubectl args against --context, if set.
func (o *deployOpts) kubectl(args ...string) []string {
	if o.context != "" {
		args = append([]string{"--context", o.context}, args...)
	}
	return append([]string{"kubectl"}, args...)
}

// newObjects lists every object in manifests as one "+ Kind namespace/name"
// line, for a first deploy.
func newObjects(manifests string) (string, error) {
	dec := yaml.NewDecoder(strings.NewReader(manifests))
	var b strings.Builder
	for {
		var obj struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name      string `yaml:"name"`
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
		}
		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			return b.String(), nil
		}
		if err != nil {
			return "", fmt.Errorf("reading manifests (WEFT1707): %w", err)
		}
		if obj.Kind != "" {
			fmt.Fprintf(&b, "+ %s %s\n", obj.Kind, path.Join(obj.Metadata.Namespace, obj.Metadata.Name))
		}
	}
}
