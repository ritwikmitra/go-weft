package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/ritwikmitra/go-weft/deploy"
)

// latencyBuckets are the boundaries, in seconds, of weft's request
// duration histograms. They must match durationBuckets in otel/red.go:
// a latency SLO can only be counted at a boundary.
var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// burnWindow is one multiwindow burn-rate condition: it fires when both
// windows spend the error budget at Factor times the sustainable rate.
type burnWindow struct {
	Severity    string // page or ticket
	Long, Short string // PromQL durations
	Factor      string // burn rate
	Spent       string // share of the period's budget burned over Long, for the description
}

// sloAlerts is what alerts.yaml.tmpl renders: the windows to record and
// the conditions to alert on, for both SLOs.
type sloAlerts struct {
	Windows       []string     // every window the conditions use, shortest first
	Burns         []burnWindow // page conditions first
	ErrorBudget   string       // 1 - success_rate
	SlowBudget    string       // 1 - latency_percentile
	LatencyBucket string       // histogram boundary counted as "fast enough", in seconds
	BucketMoved   bool         // max_latency is not a boundary; LatencyBucket is the next one up
	Period        string
	Runbook       string
}

// newSLOAlerts derives the burn-rate alerts of the SLOs in d.Rollout over
// d.Alerts.Period. Each condition's factor is the budget share it guards
// times the period over its long window: with 30 days, 2% in an hour is
// 14.4 times the sustainable rate.
func newSLOAlerts(d deploy.Config) sloAlerts {
	conditions := []struct {
		severity    string
		long, short time.Duration
		budget      float64
	}{
		{"page", time.Hour, 5 * time.Minute, 0.02},
		{"page", 6 * time.Hour, 30 * time.Minute, 0.05},
		{"ticket", 24 * time.Hour, 2 * time.Hour, 0.10},
		{"ticket", 72 * time.Hour, 6 * time.Hour, 0.10},
	}
	a := sloAlerts{
		ErrorBudget: formatFloat(1 - d.Rollout.SuccessRate),
		SlowBudget:  formatFloat(1 - d.Rollout.LatencyPercentile),
		Period:      promDuration(d.Alerts.Period),
		Runbook:     d.Alerts.RunbookURL,
	}
	a.LatencyBucket, a.BucketMoved = latencyBucket(d.Rollout.MaxLatency)
	var windows []time.Duration
	for _, c := range conditions {
		factor := c.budget * float64(d.Alerts.Period) / float64(c.long)
		a.Burns = append(a.Burns, burnWindow{
			Severity: c.severity, Long: promDuration(c.long), Short: promDuration(c.short),
			Factor: formatFloat(factor), Spent: strconv.Itoa(int(c.budget*100)) + "%",
		})
		windows = append(windows, c.short, c.long)
	}
	slices.Sort(windows)
	for _, w := range slices.Compact(windows) {
		a.Windows = append(a.Windows, promDuration(w))
	}
	return a
}

// latencyBucket returns the smallest histogram boundary at or above max,
// and whether it differs from max. Above the last boundary it returns the
// last one.
func latencyBucket(max time.Duration) (string, bool) {
	s := max.Seconds()
	for _, b := range latencyBuckets {
		if b >= s {
			return formatFloat(b), b != s
		}
	}
	return formatFloat(latencyBuckets[len(latencyBuckets)-1]), true
}

// promDuration writes d in PromQL's units: 5m, 6h, 3d.
func promDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}

// renderAlerts renders deploy/gen/alerts/: the PrometheusRule and its own
// kustomization. It is not part of deploy/gen's kustomization, because a
// cluster without the Prometheus Operator rejects the whole apply;
// `weft deploy` adds it when the cluster has the PrometheusRule CRD.
func renderAlerts(d appData) (map[string][]byte, error) {
	files, err := renderTemplates("templates/alerts", d, deployFuncs)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	files["kustomization.yaml"] = kustomization([]string{"alerts.yaml"}, "")
	return files, nil
}

// alertsDir holds the generated alerts, outside deploy/gen's kustomization.
const alertsDir = genDir + "/alerts"

// withAlerts appends the alerts in alertsDir to manifests when the target
// cluster has the PrometheusRule CRD, and says why it does not otherwise.
func (o *deployOpts) withAlerts(g *globals, manifests string) (string, error) {
	if !fileExists(filepath.Join(alertsDir, "kustomization.yaml")) {
		return manifests, nil
	}
	if !o.hasCRD("prometheusrules.monitoring.coreos.com") {
		g.progressf("==> skipping %s: the cluster has no PrometheusRule CRD (install the Prometheus Operator, e.g. kube-prometheus-stack)\n", alertsDir)
		return manifests, nil
	}
	alerts, err := output(command{Args: []string{"kubectl", "kustomize", alertsDir}})
	if err != nil {
		return "", fmt.Errorf("WEFT1707: %w", err)
	}
	return manifests + "---\n" + alerts, nil
}

// hasCRD reports whether the target cluster serves the named CRD; an
// unreachable cluster reads as not.
func (o *deployOpts) hasCRD(name string) bool {
	_, err := output(command{Args: o.kubectl("get", "crd", name)})
	return err == nil
}

// fileExists reports whether path names a file that can be inspected.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// formatFloat writes f without trailing zeros or binary noise (0.01, not
// 0.010000000000000009).
func formatFloat(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }
