package deploy_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/deploy"
)

func TestDefaultsAreValid(t *testing.T) {
	c := config.Defaults[deploy.Config]()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Replicas != 2 || !c.Autoscaled() || len(c.Rollout.Steps) != 2 || c.Rollout.Steps[1] != 50 {
		t.Fatalf("%+v", c)
	}
}

func TestValidate(t *testing.T) {
	for name, edit := range map[string]func(*deploy.Config){
		"max below replicas": func(c *deploy.Config) { c.MaxReplicas = 1 },
		"zero replicas":      func(c *deploy.Config) { c.Replicas, c.MaxReplicas = 0, 0 },
		"cpu target":         func(c *deploy.Config) { c.CPUTarget = 101 },
		"quantity":           func(c *deploy.Config) { c.Resources.Memory = "lots" },
		"lag":                func(c *deploy.Config) { c.Queues = config.Map[deploy.QueueConfig]{"a": {Lag: 0}} },
		"steps order":        func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.Steps = deploy.StrategyCanary, []int{50, 10} },
		"step 100":           func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.Steps = deploy.StrategyCanary, []int{10, 100} },
		"success rate":       func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.SuccessRate = deploy.StrategyCanary, 1.5 },
		"interval over pause": func(c *deploy.Config) {
			c.Rollout.Strategy, c.Rollout.Analysis.Interval, c.Rollout.Analysis.Window = deploy.StrategyCanary, 3*time.Minute, 3*time.Minute
		},
		"window under interval": func(c *deploy.Config) {
			c.Rollout.Strategy, c.Rollout.Analysis.Window = deploy.StrategyCanary, 29*time.Second
		},
		"negative min requests": func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.Analysis.MinRequests = deploy.StrategyCanary, -1 },
		"percentile 1":          func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.LatencyPercentile = deploy.StrategyCanary, 1 },
		"latency ratio below 1": func(c *deploy.Config) { c.Rollout.Strategy, c.Rollout.MaxLatencyRatio = deploy.StrategyCanary, 0.9 },
		"first step unchecked": func(c *deploy.Config) {
			c.Rollout.Strategy, c.Rollout.Analysis.InitialDelay = deploy.StrategyCanary, c.Rollout.Pause-c.Rollout.Analysis.Interval+time.Second
		},
	} {
		c := config.Defaults[deploy.Config]()
		edit(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "deploy") {
			t.Errorf("%s: %v", name, err)
		}
	}
	c := config.Defaults[deploy.Config]()
	c.Rollout.Strategy, c.Rollout.Analysis.Window = deploy.StrategyCanary, c.Rollout.Analysis.Interval // boundary: window = interval
	c.Rollout.Analysis.InitialDelay = c.Rollout.Pause - c.Rollout.Analysis.Interval                    // boundary: one check in the first step
	c.Replicas, c.MaxReplicas = 3, 3                                                                   // boundary: equal means no autoscaling, still valid
	if err := c.Validate(); err != nil || c.Autoscaled() {
		t.Fatalf("%v %v", err, c.Autoscaled())
	}
}
