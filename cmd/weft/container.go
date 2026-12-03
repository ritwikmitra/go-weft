package main

import (
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// containerRuntime picks docker or podman and checks its daemon answers.
func containerRuntime(want string) (string, error) {
	candidates := []string{"docker", "podman"}
	if want != "" {
		candidates = []string{want}
	}
	for _, rt := range candidates {
		if _, err := exec.LookPath(rt); err != nil {
			continue
		}
		if out, err := exec.Command(rt, "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil { //nolint:gosec // rt is docker or podman
			return "", fmt.Errorf("%s is installed but not running (WEFT1403): %s", rt, firstLine(out))
		}
		return rt, nil
	}
	return "", fmt.Errorf("no container runtime found: install Docker or Podman (WEFT1403)")
}

// containerState is "running", "stopped" or, when it does not exist or
// cannot be inspected, "absent".
func containerState(rt, name string) string {
	out, err := exec.Command(rt, "inspect", "--format", "{{.State.Running}}", name).Output() //nolint:gosec // fixed arguments
	switch {
	case err != nil:
		return "absent"
	case strings.TrimSpace(string(out)) == "true":
		return "running"
	}
	return "stopped"
}

// devState inspects the stack's container: absent, stopped, or running
// with its endpoints filled in. Any inspect failure reads as absent.
func devState(rt, image string) devStatus {
	st := devStatus{Container: lgtmContainer, Image: image, State: "absent"}
	out, err := exec.Command(rt, "inspect", "--format", "{{.State.Running}} {{.Config.Image}}", lgtmContainer).Output() //nolint:gosec // fixed arguments
	if err != nil {
		return st
	}
	running, img, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	st.Image = img
	st.State = "stopped"
	if running == "true" {
		st.State = "running"
		st.Grafana, st.OTLPGRPC, st.OTLPHTTP = "http://localhost:3000", "localhost:4317", "http://localhost:4318"
	}
	return st
}

// devUp starts the stack's container, creating it if absent, and waits
// up to o.wait for Grafana to answer, then does the same for the service's
// infrastructure containers (startDeps). Errors are WEFT1403 and name the
// command that shows the container's logs.
func devUp(g *globals, o *devOpts) (devStatus, error) {
	rt, err := containerRuntime(o.runtime)
	if err != nil {
		return devStatus{}, err
	}
	switch st := devState(rt, o.image); st.State {
	case "stopped":
		if _, err := run(".", false, rt, "start", lgtmContainer); err != nil {
			return devStatus{}, err
		}
	case "absent":
		g.progressf("==> starting %s (%s)\n", lgtmContainer, o.image)
		if _, err := run(".", !g.json, rt, "run", "-d", "--name", lgtmContainer,
			"-p", localPort("3000"), "-p", localPort("4317"), "-p", localPort("4318"), o.image); err != nil {
			return devStatus{}, fmt.Errorf("%w (WEFT1403)", err)
		}
	}
	g.progressf("==> waiting for Grafana\n")
	if err := waitHTTP("http://localhost:3000/api/health", o.wait); err != nil {
		return devStatus{}, fmt.Errorf("telemetry stack not ready after %s (WEFT1403): %w; see `%s logs %s`", o.wait, err, rt, lgtmContainer)
	}
	st := devState(rt, o.image)
	deps := serviceDeps(".")
	if err := ensureNetwork(rt); err != nil {
		return st, err
	}
	if st.Deps, err = o.startDeps(g, rt, deps); err != nil || !o.toxiproxy {
		return st, err
	}
	if err := o.startToxiproxy(g, rt, deps); err != nil {
		return st, err
	}
	st.Toxiproxy = "running"
	return st, nil
}

// waitHTTP polls url once a second until it answers 200 OK, returning the
// last error or unexpected status if timeout passes first.
func waitHTTP(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	var last error
	for time.Now().Before(deadline) {
		res, err := client.Get(url)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("status %d", res.StatusCode)
		}
		last = err
		time.Sleep(time.Second)
	}
	return last
}

// humanDev is the text form of a devStatus: the stack, then each
// infrastructure container.
func humanDev(st devStatus) string {
	var b strings.Builder
	if st.State != "running" {
		fmt.Fprintf(&b, "%s: %s", st.Container, st.State)
	} else {
		fmt.Fprintf(&b, `%s: running (%s)
  Grafana    %s  (anonymous admin; Explore → Tempo, Loki, Prometheus)
  OTLP gRPC  %s
  OTLP HTTP  %s`, st.Container, st.Image, st.Grafana, st.OTLPGRPC, st.OTLPHTTP)
	}
	for _, d := range st.Deps {
		fmt.Fprintf(&b, "\n%s: %s %s (%s)", d.Container, d.State, d.Address, d.Image)
	}
	if st.Toxiproxy != "" {
		fmt.Fprintf(&b, "\n%s: %s (API localhost:8474; proxies on each port + %d; `weft dev fault`)", toxiproxyContainer, st.Toxiproxy, proxyPortOffset)
	}
	return b.String()
}

// firstLine returns the first line of out after trimming surrounding space.
func firstLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line
}
