package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// appData is what the deploy templates are rendered with: the mesh data
// (name, namespace, ports, waypoint, canary) plus the workload settings.
type appData struct {
	meshData
	Deploy     deploy.Config
	Image      string // ko://<module>/cmd/<name>; ko resolves it to a built image
	AdminPort  int
	Grace      int  // terminationGracePeriodSeconds
	SetDrain   bool // the config has no drain delay; give pods 5s to leave endpoints
	HTTPRoutes []string
	GRPCRoutes []string // routes whose weights the canary shifts
	Broker     string   // nats or kafka, for queue autoscaling
	Stream     string
	Brokers    string // Kafka bootstrap servers, comma-separated
	Queues     []queueData
	// ServerFaults matches the error.type values the canary counts as
	// failures (serverFaults).
	ServerFaults string
	Alerts       sloAlerts // burn-rate alerts, when deploy.alerts.enabled
}

// queueData is one KEDA lag trigger.
type queueData struct {
	Subject, Group, Consumer string
	Lag                      int
}

// newAppData checks the deploy section against the rest of the config and
// resolves the image, routes and queues. Problems are WEFT1706.
func newAppData(dir string, s serviceSpec, md meshData) (appData, error) {
	d := appData{meshData: md, Deploy: *s.Deploy, Broker: "nats", Stream: s.NATS.Stream, Brokers: strings.Join(s.Kafka.Brokers, ","), ServerFaults: serverFaults()}
	if err := d.Deploy.Validate(); err != nil {
		return d, fmt.Errorf("deploy config (WEFT1706): %w", err)
	}
	var err error
	if d.AdminPort, err = port(s.Admin.Addr); err != nil || d.AdminPort == 0 {
		return d, fmt.Errorf("admin.addr (WEFT1706): the probes need the admin port (%q)", s.Admin.Addr)
	}
	if d.Image, err = koImage(dir); err != nil {
		return d, err
	}
	d.Alerts = newSLOAlerts(d.Deploy)
	d.Grace = int((s.App.StopTimeout + s.App.DrainDelay + 5*time.Second) / time.Second)
	d.SetDrain = s.App.DrainDelay == 0
	if d.Canary {
		if err := d.canaryRoutes(); err != nil {
			return d, err
		}
	}
	if s.PubSub != nil {
		d.Broker = s.PubSub.Driver
	}
	return d, d.resolveQueues(s.App.Name)
}

// canaryRoutes lists the routes whose weights the canary shifts: the
// gateway route of an exposed service and the east-west routes the mesh
// can split (see mesh.Config.SplitsEastWest). A canary needs at least one.
func (d *appData) canaryRoutes() error {
	if len(d.Hosts) > 0 {
		d.HTTPRoutes = append(d.HTTPRoutes, d.Name)
	}
	if d.EastWestHTTP {
		d.HTTPRoutes = append(d.HTTPRoutes, d.Name+"-http")
	}
	if d.EastWestGRPC {
		d.GRPCRoutes = append(d.GRPCRoutes, d.Name+"-grpc")
	}
	if len(d.HTTPRoutes)+len(d.GRPCRoutes) == 0 {
		return errors.New("deploy.rollout.strategy canary (WEFT1706): no route can split this service's traffic; set mesh.gateway.hosts, or on Istio mesh.waypoint: always (Cilium splits HTTP only)")
	}
	return nil
}

// resolveQueues turns deploy.queues into KEDA triggers. NATS needs the
// stream that holds the subjects; Kafka needs its brokers.
func (d *appData) resolveQueues(app string) error {
	for _, subject := range slices.Sorted(maps.Keys(d.Deploy.Queues)) {
		q := d.Deploy.Queues[subject]
		group := q.Group
		if group == "" {
			group = app
		}
		d.Queues = append(d.Queues, queueData{Subject: subject, Group: group, Consumer: pubsub.ConsumerName(group, subject), Lag: q.Lag})
	}
	switch {
	case len(d.Queues) == 0:
		return nil
	case d.Broker == "nats" && d.Stream == "":
		return errors.New("deploy.queues (WEFT1706): KEDA reads lag per stream; set nats.stream")
	case d.Broker == "kafka" && d.Brokers == "":
		return errors.New("deploy.queues (WEFT1706): set kafka.brokers")
	case d.Broker != "nats" && d.Broker != "kafka":
		return fmt.Errorf("deploy.queues (WEFT1706): pubsub.driver %q has no lag scaler", d.Broker)
	}
	return nil
}

// koImage returns the ko reference of the service's main package:
// ko://<module>/cmd/<name>.
func koImage(dir string) (string, error) {
	main, err := findMain(dir)
	if err != nil {
		return "", err
	}
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return "ko://" + strings.TrimSpace(mod) + "/" + strings.TrimPrefix(main, "./"), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod has no module line", dir)
}

// deployFuncs are the deploy templates' functions.
var deployFuncs = template.FuncMap{
	"seconds": func(d time.Duration) string { return fmt.Sprintf("%ds", int(d.Seconds())) },
	"list":    func(v ...string) []string { return v },
}

// renderApp renders the deploy templates with d, adds a copy of the
// service's service.yaml and a kustomization.yaml that turns it into the
// <name>-config ConfigMap. The ConfigMap name carries a content hash, so
// changing the config rolls the pods.
func renderApp(dir string, d appData) (map[string][]byte, error) {
	files, err := renderTemplates("templates/deploy", d, deployFuncs)
	if err != nil {
		return nil, err
	}
	resources := slices.Sorted(maps.Keys(files))
	cfg, err := os.ReadFile(filepath.Join(dir, "service.yaml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	header := "# Copied by weft gen from service.yaml (mounted at /etc/" + d.Name + "/service.yaml). DO NOT EDIT.\n"
	files["service.yaml"] = append([]byte(header), bytes.TrimLeft(cfg, "\n")...)
	extra := "configMapGenerator:\n  - name: " + d.Name + "-config\n    namespace: " + d.Namespace + "\n    files:\n      - service.yaml\n"
	if d.Canary {
		files["kustomizeconfig.yaml"] = []byte(rolloutNameReference)
		extra += "configurations:\n  - kustomizeconfig.yaml\n"
	}
	files["kustomization.yaml"] = kustomization(resources, extra)
	return files, nil
}

// rolloutNameReference teaches kustomize where a Rollout refers to a
// ConfigMap, so the hashed <name>-config name is filled in there too, as
// it is for a Deployment.
const rolloutNameReference = `# Code generated by weft gen. DO NOT EDIT.
nameReference:
  - kind: ConfigMap
    version: v1
    fieldSpecs:
      - kind: Rollout
        group: argoproj.io
        path: spec/template/spec/volumes/configMap/name
`
