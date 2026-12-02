package main

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// devDep is a local container for infrastructure a service uses. The
// ports and credentials match the defaults of the weft adapters, so the
// service needs no config to reach it.
type devDep struct {
	Module    string   // weft module whose presence in go.mod asks for it
	Name      string   // postgres, nats, kafka, redis
	Container string   // container name, shared by every service
	Image     string   // pinned image
	Port      string   // published on the same host port
	Run       []string // extra `run` arguments before the image
	Cmd       []string // arguments after the image
	Ready     []string // command run in the container that succeeds once it serves
}

var devDeps = []devDep{
	{Module: "data/postgres", Name: "postgres", Container: "weft-postgres", Image: "postgres:17-alpine", Port: "5432",
		Run:   []string{"-e", "POSTGRES_PASSWORD=postgres"},
		Ready: []string{"pg_isready", "-q", "-h", "127.0.0.1", "-U", "postgres"}},
	{Module: "pubsub/nats", Name: "nats", Container: "weft-nats", Image: "nats:2.12-alpine", Port: "4222",
		Cmd:   []string{"-js", "-m", "8222"},
		Ready: []string{"wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8222/healthz?js-enabled-only=true"}},
	{Module: "pubsub/kafka", Name: "kafka", Container: "weft-kafka", Image: "apache/kafka:4.1.1", Port: "9092",
		Ready: []string{"/opt/kafka/bin/kafka-broker-api-versions.sh", "--bootstrap-server", "localhost:9092"}},
	{Module: "cache/redis", Name: "redis", Container: "weft-valkey", Image: "valkey/valkey:8-alpine", Port: "6379",
		Ready: []string{"valkey-cli", "ping"}},
}

// depContainers returns the names of every dependency container.
func depContainers() []string {
	names := make([]string, len(devDeps))
	for i, d := range devDeps {
		names[i] = d.Container
	}
	return names
}

// removeContainers force-removes those of names that exist and returns
// them; it stops at the first removal that fails.
func removeContainers(rt string, names []string) ([]string, error) {
	removed := []string{}
	for _, c := range names {
		if _, err := exec.Command(rt, "inspect", c).Output(); err != nil { //nolint:gosec // fixed arguments
			continue // absent
		}
		if _, err := run(".", false, rt, "rm", "-f", c); err != nil {
			return removed, err
		}
		removed = append(removed, c)
	}
	return removed, nil
}

// depStatus is one dependency container in `weft dev` output.
type depStatus struct {
	Name      string `json:"name"`
	Container string `json:"container"`
	Image     string `json:"image"`
	State     string `json:"state"` // running, stopped, absent
	Address   string `json:"address,omitempty"`
}

// serviceDeps returns the dependencies the service in dir uses, read from
// the weft modules its go.mod requires. Outside a service it returns none.
func serviceDeps(dir string) []devDep {
	b, err := os.ReadFile(dir + "/go.mod")
	if err != nil {
		return nil
	}
	var deps []devDep
	for _, d := range devDeps {
		if strings.Contains(string(b), weftModule+"/"+d.Module+" ") {
			deps = append(deps, d)
		}
	}
	return deps
}

// depState inspects d's container.
func depState(rt string, d devDep) depStatus {
	st := depStatus{Name: d.Name, Container: d.Container, Image: d.Image, State: "absent"}
	out, err := exec.Command(rt, "inspect", "--format", "{{.State.Running}}", d.Container).Output() //nolint:gosec // fixed arguments
	if err != nil {
		return st
	}
	st.State = "stopped"
	if strings.TrimSpace(string(out)) == "true" {
		st.State, st.Address = "running", "localhost:"+d.Port
	}
	return st
}

// startDeps starts each dependency's container, creating it if absent,
// and waits up to o.wait for it to serve (WEFT1403).
func (o *devOpts) startDeps(g *globals, rt string, deps []devDep) ([]depStatus, error) {
	var out []depStatus
	for _, d := range deps {
		switch depState(rt, d).State {
		case "stopped":
			if _, err := run(".", false, rt, "start", d.Container); err != nil {
				return out, fmt.Errorf("%w (WEFT1403)", err)
			}
		case "absent":
			g.progressf("==> starting %s (%s)\n", d.Container, d.Image)
			args := append([]string{"run", "-d", "--name", d.Container, "-p", d.Port + ":" + d.Port}, d.Run...)
			if _, err := run(".", !g.json, rt, append(append(args, d.Image), d.Cmd...)...); err != nil {
				return out, fmt.Errorf("%w (WEFT1403)", err)
			}
		}
		if err := waitReady(rt, d, o.wait); err != nil {
			return out, fmt.Errorf("%s not ready after %s (WEFT1403): %w; see `%s logs %s`", d.Name, o.wait, err, rt, d.Container)
		}
		if d.Name == "postgres" {
			if err := createDatabase(rt, d, "."); err != nil {
				return out, err
			}
		}
		out = append(out, depState(rt, d))
	}
	return out, nil
}

// waitReady runs d's readiness command in its container every half
// second until it succeeds, returning its last output if timeout passes
// first. (The published port accepts connections before the server is
// up, so dialling it proves nothing.)
func waitReady(rt string, d devDep, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		out, err := exec.Command(rt, append([]string{"exec", d.Container}, d.Ready...)...).CombinedOutput() //nolint:gosec // fixed commands
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: %s", err, firstLine(out))
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// createDatabase creates the database the service in dir uses
// (serviceDatabase), so services sharing the local server keep their
// tables and migration history apart. It does nothing if it exists.
func createDatabase(rt string, d devDep, dir string) error {
	name := serviceDatabase(dir)
	if name == "" {
		return nil
	}
	exists, err := run(dir, false, rt, "exec", d.Container, "psql", "-U", "postgres", "-tAc",
		"SELECT 1 FROM pg_database WHERE datname = '"+strings.ReplaceAll(name, "'", "''")+"'")
	if err != nil || strings.TrimSpace(exists) == "1" {
		return err
	}
	_, err = run(dir, false, rt, "exec", d.Container, "createdb", "-U", "postgres", name)
	return err
}

// serviceDatabase returns the database named in postgres.url of the
// service.yaml in dir. It returns "" when there is none to create: no
// file or URL, a URL the service itself will reject (WEFT1805), or the
// server's own "postgres" database.
func serviceDatabase(dir string) string {
	var cfg struct {
		Postgres struct {
			URL string `yaml:"url"`
		} `yaml:"postgres"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "service.yaml"))
	if err != nil || yaml.Unmarshal(b, &cfg) != nil {
		return ""
	}
	u, err := url.Parse(cfg.Postgres.URL)
	if err != nil {
		return ""
	}
	if name := strings.TrimPrefix(u.Path, "/"); name != "postgres" {
		return name
	}
	return ""
}
