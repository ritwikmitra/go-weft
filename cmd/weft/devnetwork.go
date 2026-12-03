package main

import (
	"fmt"
	"strings"
)

// devNetwork is the container network weft dev's containers share, so
// Toxiproxy reaches each dependency by its container name.
const devNetwork = "weft-dev"

// localPort publishes port on the same port of this machine's loopback
// address only. Local containers use well-known passwords (postgres,
// mysql) and unauthenticated APIs (Toxiproxy, Grafana), so they must not
// be reachable from the rest of the network.
func localPort(port string) string { return "127.0.0.1:" + port + ":" + port }

// ensureNetwork creates the weft-dev network unless it exists (WEFT1403).
func ensureNetwork(rt string) error {
	if _, err := run(".", false, rt, "network", "inspect", devNetwork); err == nil {
		return nil
	}
	if _, err := run(".", false, rt, "network", "create", devNetwork); err != nil {
		return fmt.Errorf("create the %s network: %w (WEFT1403)", devNetwork, err)
	}
	return nil
}

// joinNetwork connects container to the weft-dev network, which a
// container created by an older weft is not on. Already being on it is
// not an error.
func joinNetwork(rt, container string) error {
	out, err := run(".", false, rt, "network", "connect", devNetwork, container)
	if err != nil && !strings.Contains(strings.ToLower(out+err.Error()), "already") {
		return fmt.Errorf("connect %s to the %s network: %w (WEFT1403)", container, devNetwork, err)
	}
	return nil
}
