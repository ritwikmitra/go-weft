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
//	  alerts:
//	    period: 720h                        # burn-rate alerts on the same SLOs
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
	Alerts         Alerts                  `yaml:"alerts"`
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
//
// A canary is judged on its own pods' requests and compared with stable's:
// it fails only when it breaks the absolute threshold and is also worse
// than stable by the allowed margin, so a fix released while stable is
// failing can still go through.
type Rollout struct {
	Strategy          string        `yaml:"strategy" default:"rolling" enum:"rolling,canary" doc:"rolling (Deployment) or canary (Argo Rollout with traffic steps and SLO analysis; needs a waypoint or gateway hosts)."`
	Steps             []int         `yaml:"steps" default:"[10, 50]" doc:"Canary traffic percentages, ascending; full traffic follows the last step."`
	Pause             time.Duration `yaml:"pause" default:"2m" doc:"Time at each canary step while the analysis runs."`
	Prometheus        string        `yaml:"prometheus" default:"http://prometheus.monitoring:9090" doc:"Prometheus that the canary analysis queries."`
	SuccessRate       float64       `yaml:"success_rate" default:"0.99" doc:"Share of the canary's requests that must not be server faults."`
	MaxErrorIncrease  float64       `yaml:"max_error_increase" default:"0.005" doc:"How far the canary's server-fault share may exceed stable's (0.005 = half a percentage point) before a success_rate breach fails it."`
	LatencyPercentile float64       `yaml:"latency_percentile" default:"0.95" doc:"Latency percentile compared, for canary and stable alike; p99 needs about ten times the requests of p95 to be stable."`
	MaxLatency        time.Duration `yaml:"max_latency" default:"500ms" doc:"Canary latency (at latency_percentile) above which it may fail."`
	MaxLatencyRatio   float64       `yaml:"max_latency_ratio" default:"1.2" doc:"How many times stable's latency the canary's may reach before a max_latency breach fails it."`
	Analysis          Analysis      `yaml:"analysis" doc:"How often, over how much traffic and after what delay the thresholds are checked."`
}

// Analysis sets the timing of the canary's checks. A bad release is rolled
// back roughly initial_delay + window + failure_limit × interval after the
// canary gets traffic, provided it serves min_requests in a window.
type Analysis struct {
	Interval     time.Duration `yaml:"interval" default:"30s" doc:"Time between checks; at most rollout.pause so every step is checked."`
	Window       time.Duration `yaml:"window" default:"1m" doc:"Traffic each check looks back over; at least interval so no request goes unchecked."`
	FailureLimit int           `yaml:"failure_limit" default:"1" doc:"Failed checks tolerated; one more rolls the canary back."`
	MinRequests  int           `yaml:"min_requests" default:"100" doc:"Canary requests a window needs before it is judged; a quieter window counts as passing. The canary gets only its step's share of traffic."`
	InitialDelay time.Duration `yaml:"initial_delay" default:"30s" doc:"Time after the canary first gets traffic before checks start, so a cold start is not judged; keep it at least telemetry.metric_interval, as a new pod's first export is not counted. Every second here delays the rollback of a bad release by a second."`
}

// Alerts configures the burn-rate alerts on the SLOs that rollout
// defines: success_rate of requests are not server faults, and
// latency_percentile of them finish within max_latency. They page when the
// error budget of period burns fast (2% in an hour, 5% in six) and open a
// ticket when it burns steadily (10% in a day or in three days), as in
// the Google SRE workbook's multiwindow, multi-burn-rate alerts.
type Alerts struct {
	Enabled    bool          `yaml:"enabled" default:"true" doc:"Generate the alerts as a PrometheusRule (deploy/gen/alerts/alerts.yaml) for the Prometheus Operator."`
	Period     time.Duration `yaml:"period" default:"720h" doc:"SLO period whose error budget the alerts guard; at least 72h, the longest alert window."`
	RunbookURL string        `yaml:"runbook_url" default:"" doc:"Runbook linked from each alert's annotations."`
}

// minAlertPeriod is the longest window the burn-rate alerts look over.
const minAlertPeriod = 72 * time.Hour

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
	if c.Alerts.Enabled {
		errs = append(errs, c.validateAlerts())
	}
	return errors.Join(append(errs, c.Rollout.validate())...)
}

// validateAlerts checks that the alerts' period and SLOs leave an error
// budget to burn.
func (c *Config) validateAlerts() error {
	r := c.Rollout
	switch {
	case c.Alerts.Period < minAlertPeriod:
		return fmt.Errorf("deploy.alerts.period %s: must be at least %s, the longest alert window", c.Alerts.Period, minAlertPeriod)
	case r.SuccessRate <= 0 || r.SuccessRate >= 1 || r.LatencyPercentile <= 0 || r.LatencyPercentile >= 1:
		return fmt.Errorf("deploy.alerts: rollout.success_rate (%g) and latency_percentile (%g) must be between 0 and 1, exclusive, to leave an error budget", r.SuccessRate, r.LatencyPercentile)
	case r.MaxLatency <= 0:
		return errors.New("deploy.alerts: rollout.max_latency must be positive")
	}
	return nil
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
	if r.MaxErrorIncrease < 0 || r.MaxErrorIncrease >= 1 || r.LatencyPercentile <= 0 || r.LatencyPercentile >= 1 || r.MaxLatencyRatio < 1 {
		return errors.New("deploy.rollout: need 0 <= max_error_increase < 1, 0 < latency_percentile < 1 and max_latency_ratio >= 1")
	}
	return r.Analysis.validate(r.Pause)
}

// validate checks that the checks cover every step and all of its traffic.
func (a Analysis) validate(pause time.Duration) error {
	if a.Interval < time.Second || a.Interval > pause || a.Window < a.Interval {
		return fmt.Errorf("deploy.rollout.analysis: need 1s <= interval (%s) <= pause (%s) and window (%s) >= interval", a.Interval, pause, a.Window)
	}
	if a.FailureLimit < 0 || a.MinRequests < 0 || a.InitialDelay < 0 {
		return errors.New("deploy.rollout.analysis: failure_limit, min_requests and initial_delay must not be negative")
	}
	if a.InitialDelay+a.Interval > pause {
		return fmt.Errorf("deploy.rollout.analysis: initial_delay (%s) + interval (%s) exceeds pause (%s): the first step would pass unchecked", a.InitialDelay, a.Interval, pause)
	}
	return nil
}

// Autoscaled reports whether replicas may change at run time.
func (c Config) Autoscaled() bool { return c.MaxReplicas > c.Replicas }
