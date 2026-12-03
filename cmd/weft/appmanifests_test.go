package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/mesh"
)

// serviceDir writes the files koImage and renderApp read: go.mod,
// cmd/orders/ and service.yaml.
func serviceDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":             "module example.com/orders\n\ngo 1.26.0\n",
		"cmd/orders/main.go": "package main\n",
		"service.yaml":       "app:\n  name: orders\n",
	} {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// appSpec returns a spec for "orders" (HTTP and gRPC) with default mesh
// and deploy sections, then edit.
func appSpec(edit func(*serviceSpec)) serviceSpec {
	var s serviceSpec
	s.App.Name, s.App.StopTimeout = "orders", 30e9
	s.Transport.HTTP.Addr, s.Transport.GRPC.Addr, s.Admin.Addr = ":8080", ":9090", ":9091"
	m, d := config.Defaults[mesh.Config](), config.Defaults[deploy.Config]()
	s.Mesh, s.Deploy = &m, &d
	edit(&s)
	return s
}

// render renders every manifest set of s and returns the documents of
// each file under deploy/gen, by path.
func renderSpec(t *testing.T, s serviceSpec) map[string][]map[string]any {
	t.Helper()
	sets, err := manifestSets(serviceDir(t), s)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]map[string]any{}
	for sub, files := range sets {
		for name, b := range files {
			out[filepath.Join(sub, name)] = docs(t, b)
		}
	}
	return out
}

// kinds returns the kind of every document in the file.
func kinds(ds []map[string]any) []string {
	var k []string
	for _, d := range ds {
		k = append(k, d["kind"].(string))
	}
	return k
}

func TestRollingDeployment(t *testing.T) {
	m := renderSpec(t, appSpec(func(*serviceSpec) {}))
	w := m["app/workload.yaml"][0]
	spec := w["spec"].(map[string]any)
	if w["kind"] != "Deployment" || spec["replicas"] != nil { // autoscaled: the HPA owns replicas
		t.Fatalf("%v", w)
	}
	pod := spec["template"].(map[string]any)["spec"].(map[string]any)
	c := pod["containers"].([]any)[0].(map[string]any)
	if c["image"] != "ko://example.com/orders/cmd/orders" || pod["terminationGracePeriodSeconds"] != 35 {
		t.Fatalf("container %v, pod %v", c["image"], pod["terminationGracePeriodSeconds"])
	}
	if got := kinds(m["app/scaling.yaml"]); !slices.Equal(got, []string{"HorizontalPodAutoscaler"}) {
		t.Fatalf("scaling %v", got)
	}
	if m["app/canary.yaml"] != nil || m["argocd/application.yaml"] != nil {
		t.Fatal("canary or Argo CD manifests without config")
	}
	k := m["kustomization.yaml"][0]["resources"].([]any)
	if len(k) != 2 || !strings.Contains(string(mustYAML(t, m["app/kustomization.yaml"][0])), "orders-config") {
		t.Fatalf("kustomizations %v", k)
	}
}

func TestCanaryRollout(t *testing.T) {
	m := renderSpec(t, appSpec(func(s *serviceSpec) {
		s.Deploy.Rollout.Strategy = deploy.StrategyCanary
		s.Mesh.Gateway.Hosts = []string{"api.example.com"}
		s.Deploy.GitOps.Repo = "https://github.com/acme/orders"
	}))
	w := m["app/workload.yaml"][0]
	canary := w["spec"].(map[string]any)["strategy"].(map[string]any)["canary"].(map[string]any)
	plugin := canary["trafficRouting"].(map[string]any)["plugins"].(map[string]any)["argoproj-labs/gatewayAPI"].(map[string]any)
	if w["kind"] != "Rollout" || len(plugin["httpRoutes"].([]any)) != 2 || len(plugin["grpcRoutes"].([]any)) != 1 {
		t.Fatalf("rollout %v", canary)
	}
	if got := kinds(m["app/canary.yaml"]); !slices.Equal(got, []string{"Service", "Service", "HTTPRoute", "GRPCRoute", "AnalysisTemplate"}) {
		t.Fatalf("canary kinds %v", got)
	}
	steps := canary["steps"].([]any)
	if len(steps) != 4 || steps[1].(map[string]any)["pause"].(map[string]any)["duration"] != "120s" {
		t.Fatalf("steps %v", steps)
	}
	analysis := string(mustYAML(t, m["app/canary.yaml"][4]))
	for _, want := range []string{"interval: 30s", "initialDelay: 30s", "failureLimit: 1", "[60s]", ">= 100 or on() vector(NaN)",
		`target_info{weft_revision="{{args.canary-hash}}"}`, `target_info{weft_revision="{{args.stable-hash}}"}`, "histogram_quantile(0.95,", "* 1.2, 0.5)", "+ 0.005, 1 - 0.99)"} {
		if !strings.Contains(analysis, want) {
			t.Fatalf("analysis lacks %q:\n%s", want, analysis)
		}
	}
	pod := string(mustYAML(t, w))
	for _, want := range []string{"rollouts-pod-template-hash", "service.instance.id=$(POD_NAME),weft.revision=$(WEFT_REVISION)", "podTemplateHashValue: Latest"} {
		if !strings.Contains(pod, want) {
			t.Fatalf("rollout lacks %q", want)
		}
	}
	gw := string(mustYAML(t, m["mesh/httproute.yaml"][0]))
	if !strings.Contains(gw, "orders-canary") || m["argocd/application.yaml"] == nil {
		t.Fatalf("gateway route %s", gw)
	}
}

func TestQueueScaling(t *testing.T) {
	queues := config.Map[deploy.QueueConfig]{"orders.created": {Lag: 50}}
	nats := renderSpec(t, appSpec(func(s *serviceSpec) { s.Deploy.Queues, s.NATS.Stream = queues, "ORDERS" }))
	so := string(mustYAML(t, nats["app/scaling.yaml"][0]))
	for _, want := range []string{"ScaledObject", "nats-jetstream", "consumer: orders__orders_created", `lagThreshold: "50"`, "stream: ORDERS"} {
		if !strings.Contains(so, want) {
			t.Errorf("nats ScaledObject lacks %q:\n%s", want, so)
		}
	}
	kafka := renderSpec(t, appSpec(func(s *serviceSpec) {
		s.Deploy.Queues, s.Kafka.Brokers = queues, []string{"k1:9092", "k2:9092"}
		s.PubSub = &struct {
			Driver string `yaml:"driver"`
		}{Driver: "kafka"}
	}))
	if so := string(mustYAML(t, kafka["app/scaling.yaml"][0])); !strings.Contains(so, "bootstrapServers: k1:9092,k2:9092") || !strings.Contains(so, "consumerGroup: orders") {
		t.Errorf("kafka ScaledObject:\n%s", so)
	}
}

func TestAppDataErrors(t *testing.T) {
	for name, edit := range map[string]func(*serviceSpec){
		"canary without split point": func(s *serviceSpec) {
			s.Deploy.Rollout.Strategy, s.Transport.GRPC.Addr = deploy.StrategyCanary, "" // HTTP only: no waypoint
		},
		"queues without stream": func(s *serviceSpec) { s.Deploy.Queues = config.Map[deploy.QueueConfig]{"a": {Lag: 1}} },
		"no admin port":         func(s *serviceSpec) { s.Admin.Addr = "" },
		"invalid deploy":        func(s *serviceSpec) { s.Deploy.MaxReplicas = 0 },
	} {
		if _, err := manifestSets(serviceDir(t), appSpec(edit)); err == nil || !strings.Contains(err.Error(), "WEFT1706") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// mustYAML encodes v as YAML.
func mustYAML(t *testing.T, v any) []byte {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
