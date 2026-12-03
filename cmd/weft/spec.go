package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/mesh"
)

// serviceSpec is the part of a service's effective config that `weft gen`
// turns into Kubernetes manifests. Sections the service's config struct
// does not have are nil.
type serviceSpec struct {
	App struct {
		Name        string        `yaml:"name"`
		StopTimeout time.Duration `yaml:"stop_timeout"`
		DrainDelay  time.Duration `yaml:"drain_delay"`
	} `yaml:"app"`
	Transport struct {
		HTTP struct {
			Addr string `yaml:"addr"`
		} `yaml:"http"`
		GRPC struct {
			Addr string `yaml:"addr"`
		} `yaml:"grpc"`
	} `yaml:"transport"`
	Admin struct {
		Addr string `yaml:"addr"`
	} `yaml:"admin"`
	MCP struct {
		Addr string `yaml:"addr"`
	} `yaml:"mcp"`
	Mesh   *mesh.Config   `yaml:"mesh"`
	Deploy *deploy.Config `yaml:"deploy"`
	PubSub *struct {
		Driver string `yaml:"driver"`
	} `yaml:"pubsub"`
	NATS struct {
		URL    string `yaml:"url"`
		Stream string `yaml:"stream"`
	} `yaml:"nats"`
	// Postgres and Redis give `weft dev run --toxiproxy` the URLs to
	// route through Toxiproxy.
	Postgres struct {
		URL string `yaml:"url"`
	} `yaml:"postgres"`
	Redis struct {
		URL string `yaml:"url"`
	} `yaml:"redis"`
	Kafka struct {
		Brokers []string `yaml:"brokers"`
	} `yaml:"kafka"`
}

// readServiceSpec returns the effective config of the service in dir, as
// the service itself loads it from service.yaml and defaults, credentials
// included (proxiedEnv keeps them in the URLs it rewrites). WEFT_*
// environment variables are left out so the output does not depend on the
// shell it runs in. Failures are WEFT1705.
func readServiceSpec(dir string) (serviceSpec, error) {
	var s serviceSpec
	main, err := findMain(dir)
	if err != nil {
		return s, err
	}
	cmd := exec.Command("go", "run", main, "--print-config", "effective-secrets")
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "WEFT_") })
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return s, fmt.Errorf("reading the service config with %s --print-config effective-secrets (WEFT1705): %w\n%s", main, err, strings.TrimSpace(stderr.String()))
	}
	if err := yaml.Unmarshal(out, &s); err != nil {
		return s, fmt.Errorf("parsing the effective config (WEFT1705): %w", err)
	}
	return s, nil
}

// port returns the port of a listen address such as ":8080", or 0 for an
// empty address.
func port(addr string) (int, error) {
	if addr == "" {
		return 0, nil
	}
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(p)
}
