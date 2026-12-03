package main

import (
	"reflect"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/deploy"
)

func TestBurnFactors(t *testing.T) {
	var d deploy.Config
	d.Rollout.SuccessRate, d.Rollout.LatencyPercentile, d.Rollout.MaxLatency = 0.999, 0.95, 300*time.Millisecond
	d.Alerts.Period = 30 * 24 * time.Hour
	a := newSLOAlerts(d)
	var factors []string
	for _, b := range a.Burns {
		factors = append(factors, b.Severity+":"+b.Long+"/"+b.Short+"="+b.Factor)
	}
	want := []string{"page:1h/5m=14.4", "page:6h/30m=6", "ticket:1d/2h=3", "ticket:3d/6h=1"}
	if !reflect.DeepEqual(factors, want) {
		t.Errorf("burns = %v, want %v", factors, want)
	}
	if !reflect.DeepEqual(a.Windows, []string{"5m", "30m", "1h", "2h", "6h", "1d", "3d"}) {
		t.Errorf("windows = %v", a.Windows)
	}
	if a.ErrorBudget != "0.001" || a.SlowBudget != "0.05" || a.Period != "30d" {
		t.Errorf("budgets = %s, %s over %s", a.ErrorBudget, a.SlowBudget, a.Period)
	}
	if a.LatencyBucket != "0.5" || !a.BucketMoved {
		t.Errorf("300ms counted at %s (moved %v), want the next boundary 0.5", a.LatencyBucket, a.BucketMoved)
	}
}

func TestBurnFactorsScaleWithPeriod(t *testing.T) {
	var d deploy.Config
	d.Rollout.SuccessRate, d.Rollout.LatencyPercentile, d.Rollout.MaxLatency = 0.99, 0.95, time.Second
	d.Alerts.Period = 7 * 24 * time.Hour
	if got := newSLOAlerts(d).Burns[0].Factor; got != "3.36" {
		t.Errorf("7d page factor = %s, want 3.36 (2%% of 168h in 1h)", got)
	}
}

func TestLatencyBucket(t *testing.T) {
	for d, want := range map[time.Duration]string{500 * time.Millisecond: "0.5", time.Second: "1", 20 * time.Second: "10", time.Millisecond: "0.005"} {
		if got, _ := latencyBucket(d); got != want {
			t.Errorf("latencyBucket(%s) = %s, want %s", d, got, want)
		}
	}
}

func TestPromDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{72 * time.Hour: "3d", 6 * time.Hour: "6h", 30 * time.Minute: "30m", 90 * time.Second: "90s"} {
		if got := promDuration(d); got != want {
			t.Errorf("promDuration(%s) = %s, want %s", d, got, want)
		}
	}
}
