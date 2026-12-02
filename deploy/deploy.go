// Package deploy holds a service's deployment settings, under the `deploy`
// key of service.yaml. The service does not read them at run time; `weft
// gen` turns them into Kubernetes resources in deploy/gen/app/: a
// Deployment (or an Argo Rollout for canaries), an autoscaler (HPA, or a
// KEDA ScaledObject when the service consumes queues), a
// PodDisruptionBudget and the service's config.
//
//	deploy:
//	  replicas: 2
//	  max_replicas: 10
//	  resources: {cpu: 250m, memory: 256Mi, memory_limit: 512Mi}
//	  secret_env: [greeter-secrets]        # WEFT_POSTGRES_URL and friends
//	  queues:
//	    greeter.greeted: {lag: 100}         # scale on consumer lag (KEDA)
//	  rollout:
//	    strategy: canary                    # Argo Rollouts, SLO-gated
//	    steps: [10, 50]
//	  gitops:
//	    repo: https://github.com/acme/greeter
package deploy

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/ritwikmitra/go-weft/config"
)

// Rollout strategies.
const (
	// StrategyRolling replaces pods gradually with a Deployment.
	StrategyRolling = "rolling"
	// StrategyCanary shifts traffic in steps with an Argo Rollout and rolls
	// back when the SLO analysis fails.
	StrategyCanary = "canary"
)

// Config is the `deploy` section of service.yaml. Every field has a
// default.
type Config struct {
	Replicas       int                     `yaml:"replicas" default:"2" doc:"Replicas, and the autoscaler's minimum."`
	MaxReplicas    int                     `yaml:"max_replicas" default:"10" doc:"Autoscaler maximum; equal to replicas turns autoscaling off."`
	CPUTarget      int                     `yaml:"cpu_target" default:"70" doc:"Average CPU use, in percent of the CPU request, that the autoscaler aims for."`
	Resources      Resources               `yaml:"resources"`
	SecretEnv      []string                `yaml:"secret_env" default:"" doc:"Secrets whose keys become environment variables, e.g. WEFT_POSTGRES_URL (create them with External Secrets or kubectl)."`
	Queues         config.Map[QueueConfig] `yaml:"queues" doc:"Subjects (NATS) or topics (Kafka) whose consumer lag scales the service through KEDA, e.g. {orders.created: {lag: 100}}."`
	NATSMonitoring string                  `yaml:"nats_monitoring" default:"nats.nats.svc:8222" doc:"NATS monitoring endpoint that KEDA reads consumer lag from."`
	Rollout        Rollout                 `yaml:"rollout"`
	GitOps         GitOps                  `yaml:"gitops"`
}

// Resources are the container's requests and limits, as Kubernetes
// quantities.
type Resources struct {
	CPU         string `yaml:"cpu" default:"100m" doc:"CPU request."`
	Memory      string `yaml:"memory" default:"128Mi" doc:"Memory request."`
	CPULimit    string `yaml:"cpu_limit" default:"" doc:"CPU limit; empty (recommended) avoids CFS throttling."`
	MemoryLimit string `yaml:"memory_limit" default:"256Mi" doc:"Memory limit; app.memory_limit_ratio of it becomes the Go memory limit."`
}

// QueueConfig is one entry of deploy.queues, keyed by subject or topic.
type QueueConfig struct {
	Group string `yaml:"group" default:"" doc:"Consumer group of the subscription; empty means app.name (the pubsub default)."`
	Lag   int    `yaml:"lag" default:"100" doc:"Pending messages per replica that KEDA aims for."`
}

// Rollout configures how a new version replaces the old one.
type Rollout struct {
	Strategy    string        `yaml:"strategy" default:"rolling" enum:"rolling,canary" doc:"rolling (Deployment) or canary (Argo Rollout with traffic steps and SLO analysis; needs a waypoint or gateway hosts)."`
	Steps       []int         `yaml:"steps" default:"[10, 50]" doc:"Canary traffic percentages, ascending; full traffic follows the last step."`
	Pause       time.Duration `yaml:"pause" default:"2m" doc:"Time at each canary step while the analysis runs."`
	Prometheus  string        `yaml:"prometheus" default:"http://prometheus.monitoring:9090" doc:"Prometheus that the canary analysis queries."`
	SuccessRate float64       `yaml:"success_rate" default:"0.99" doc:"Share of requests that must not be server faults for the canary to continue."`
	MaxLatency  time.Duration `yaml:"max_latency" default:"500ms" doc:"p99 request latency above which the canary is rolled back."`
}

// GitOps describes where Argo CD finds the manifests.
type GitOps struct {
	Repo     string `yaml:"repo" default:"" doc:"Git repository Argo CD syncs from; empty means no Argo CD Application is generated."`
	Path     string `yaml:"path" default:"deploy/release" doc:"Directory Argo CD syncs: the release kustomization that weft deploy release writes."`
	Revision string `yaml:"revision" default:"main" doc:"Branch, tag or commit to sync."`
}

// quantity is a Kubernetes resource quantity such as 250m, 1, 512Mi.
var quantity = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(m|k|M|G|T|Ki|Mi|Gi|Ti)?$`)

// Validate checks the values the struct tags cannot, so a mistake fails
// in `weft gen` instead of when the manifests are applied.
func (c *Config) Validate() error {
	var errs []error
	if c.Replicas < 1 || c.MaxReplicas < c.Replicas {
		errs = append(errs, fmt.Errorf("deploy: need 1 <= replicas (%d) <= max_replicas (%d)", c.Replicas, c.MaxReplicas))
	}
	if c.CPUTarget < 1 || c.CPUTarget > 100 {
		errs = append(errs, fmt.Errorf("deploy.cpu_target %d: must be 1 to 100", c.CPUTarget))
	}
	for key, q := range map[string]string{"cpu": c.Resources.CPU, "memory": c.Resources.Memory,
		"cpu_limit": c.Resources.CPULimit, "memory_limit": c.Resources.MemoryLimit} {
		if q != "" && !quantity.MatchString(q) {
			errs = append(errs, fmt.Errorf("deploy.resources.%s %q: not a Kubernetes quantity", key, q))
		}
	}
	for subject, q := range c.Queues {
		if q.Lag < 1 {
			errs = append(errs, fmt.Errorf("deploy.queues.%s.lag: must be positive", subject))
		}
	}
	return errors.Join(append(errs, c.Rollout.validate())...)
}

// validate checks the canary steps and SLO thresholds.
func (r *Rollout) validate() error {
	if r.Strategy != StrategyCanary {
		return nil
	}
	if len(r.Steps) == 0 || !slices.IsSorted(r.Steps) || r.Steps[0] < 1 || r.Steps[len(r.Steps)-1] > 99 {
		return fmt.Errorf("deploy.rollout.steps %v: need ascending percentages from 1 to 99", r.Steps)
	}
	if r.SuccessRate <= 0 || r.SuccessRate > 1 || r.MaxLatency <= 0 || r.Pause <= 0 {
		return errors.New("deploy.rollout: success_rate must be in (0, 1]; max_latency and pause must be positive")
	}
	return nil
}

// Autoscaled reports whether replicas may change at run time.
func (c Config) Autoscaled() bool { return c.MaxReplicas > c.Replicas }
