package main

import (
	"fmt"
	"strings"
)

// kubectl returns a kubectl command against the selected context.
func (o *platformOpts) kubectl(args ...string) command {
	if o.context != "" {
		args = append([]string{"--context", o.context}, args...)
	}
	return command{Args: append([]string{"kubectl"}, args...)}
}

// helmChart is a chart release that `weft platform install` manages.
type helmChart struct {
	Release, Chart, Repo, Version, Namespace string
}

// helmInstall returns an idempotent `helm upgrade --install` of c with the
// given values that waits until the release is ready.
func (o *platformOpts) helmInstall(c helmChart, values ...string) command {
	args := []string{"helm", "upgrade", "--install", c.Release, c.Chart}
	if c.Repo != "" { // empty for an oci:// chart
		args = append(args, "--repo", c.Repo)
	}
	args = append(args, "--version", c.Version, "--namespace", c.Namespace, "--create-namespace", "--wait", "--timeout", o.timeout.String())
	if o.context != "" {
		args = append(args, "--kube-context", o.context)
	}
	return command{Args: append(args, values...)}
}

// platformStep is one named install step: commands run in order.
type platformStep struct {
	Name     string    `json:"name"`
	Commands []command `json:"commands"`
}

// platformSteps turns the plan into runnable steps; a failure is WEFT1703.
func platformSteps(g *globals, plan []platformStep) []namedStep {
	var steps []namedStep
	for _, s := range plan {
		steps = append(steps, namedStep{s.Name, func() error {
			for _, c := range s.Commands {
				g.progressf("    %s\n", c)
				if _, err := execute(c); err != nil {
					return fmt.Errorf("WEFT1703: %w", err)
				}
			}
			return nil
		}})
	}
	return steps
}

// humanPlan lists each step's commands for --dry-run.
func humanPlan(plan []platformStep) string {
	var b strings.Builder
	for _, s := range plan {
		fmt.Fprintf(&b, "# %s\n", s.Name)
		for _, c := range s.Commands {
			b.WriteString(c.String())
			if c.Stdin != "" {
				b.WriteString(" <<'EOF'\n" + c.Stdin + "EOF")
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}
