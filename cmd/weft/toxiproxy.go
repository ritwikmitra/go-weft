package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	toxiproxyImage     = "ghcr.io/shopify/toxiproxy:2.13.0"
	toxiproxyContainer = "weft-toxiproxy"
	toxiproxyAPI       = "http://localhost:8474"
	// proxyPortOffset is added to a dependency's port to get its proxy's:
	// Postgres 5432 is reachable through Toxiproxy on 25432.
	proxyPortOffset = 20000
)

// proxied reports whether faults can be injected into d. Kafka cannot:
// its clients connect to the broker's advertised address after the first
// request, bypassing any proxy.
func proxied(d devDep) bool { return d.Name != "kafka" }

// proxyPort is the host port of d's proxy.
func proxyPort(d devDep) string {
	p, _ := strconv.Atoi(d.Port)
	return strconv.Itoa(p + proxyPortOffset)
}

// startToxiproxy runs the Toxiproxy container, publishing its API and a
// port per proxied dependency on this machine only, and creates the
// proxies. Upstreams are the dependencies' containers, reached by name on
// the weft-dev network.
func (o *devOpts) startToxiproxy(g *globals, rt string, deps []devDep) error {
	args := []string{"run", "-d", "--name", toxiproxyContainer, "--network", devNetwork, "-p", localPort("8474")}
	for _, d := range deps {
		if proxied(d) {
			args = append(args, "-p", localPort(proxyPort(d)))
			if err := joinNetwork(rt, d.Container); err != nil {
				return err
			}
		}
	}
	if err := o.ensureToxiproxy(g, rt, append(args, toxiproxyImage)); err != nil {
		return err
	}
	if err := waitHTTP(toxiproxyAPI+"/version", o.wait); err != nil {
		return fmt.Errorf("toxiproxy not ready after %s (WEFT1403): %w", o.wait, err)
	}
	var proxies []map[string]any
	for _, d := range deps {
		if proxied(d) {
			proxies = append(proxies, map[string]any{
				"name": d.Name, "enabled": true,
				"listen":   "0.0.0.0:" + proxyPort(d),
				"upstream": d.Container + ":" + d.Port,
			})
		}
	}
	return toxiproxySend(http.MethodPost, "/populate", proxies)
}

// ensureToxiproxy starts the Toxiproxy container, creating it with
// runArgs when it does not exist.
func (o *devOpts) ensureToxiproxy(g *globals, rt string, runArgs []string) error {
	switch containerState(rt, toxiproxyContainer) {
	case "stopped":
		_, err := run(".", false, rt, "start", toxiproxyContainer)
		return err
	case "absent":
		g.progressf("==> starting %s\n", toxiproxyContainer)
		if _, err := run(".", !g.json, rt, runArgs...); err != nil {
			return fmt.Errorf("%w (WEFT1403)", err)
		}
	}
	return nil
}

// proxiedEnv returns the WEFT_* variables that point the service at the
// proxies instead of the dependencies, keeping the rest of each URL
// (credentials, database) from its effective config.
func proxiedEnv(spec serviceSpec, deps []devDep) ([]string, error) {
	urls := map[string]string{"postgres": spec.Postgres.URL, "nats": spec.NATS.URL, "redis": spec.Redis.URL}
	var env []string
	for _, d := range deps {
		if !proxied(d) || urls[d.Name] == "" {
			continue
		}
		u, err := url.Parse(urls[d.Name])
		if err != nil {
			return nil, fmt.Errorf("%s.url: %w", d.Name, err)
		}
		u.Host = net.JoinHostPort(u.Hostname(), proxyPort(d))
		env = append(env, "WEFT_"+envName(d.Name)+"_URL="+u.String())
	}
	return env, nil
}

// envName is the config section's name in WEFT_* variables.
func envName(section string) string { return strings.ToUpper(section) }

// toxiproxySend sends body (nil for none) as JSON to the Toxiproxy API.
func toxiproxySend(method, path string, body any) error {
	var payload io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, toxiproxyAPI+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return toxiproxyDo(req, nil)
}

// toxiproxyGet decodes the Toxiproxy API's reply to GET path into out.
func toxiproxyGet(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, toxiproxyAPI+path, nil)
	if err != nil {
		return err
	}
	return toxiproxyDo(req, out)
}

// toxiproxyDo sends req and decodes the reply into out (when out is not
// nil). A status of 300 or more is an error carrying the API's message.
func toxiproxyDo(req *http.Request, out any) error {
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("toxiproxy is not reachable; start it with `weft dev up --toxiproxy`: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		return fmt.Errorf("toxiproxy %s %s: %s %s", req.Method, req.URL.Path, res.Status, e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
