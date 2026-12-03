package main

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// toxicDefaults are the attributes each Toxiproxy toxic gets unless the
// command line sets them: enough to see the effect on a service.
var toxicDefaults = map[string]map[string]int{
	"latency":    {"latency": 300, "jitter": 50}, // ms added to each response
	"bandwidth":  {"rate": 10},                   // KB/s
	"timeout":    {"timeout": 0},                 // stop all data; 0 never closes
	"slow_close": {"delay": 1000},                // ms before close
	"reset_peer": {"timeout": 0},                 // reset connections (ms until reset)
	"limit_data": {"bytes": 1024},                // close after this many bytes
	"slicer":     {"average_size": 64, "size_variation": 32, "delay": 10},
}

// faultOpts are the flags of `weft dev fault`.
type faultOpts struct {
	upstream bool
	toxicity float64
	clear    bool
}

// devFaultCmd is `weft dev fault`: add, list and clear Toxiproxy faults.
func devFaultCmd(g *globals) *cobra.Command {
	o := &faultOpts{}
	c := &cobra.Command{
		Use:   "fault [dependency (down|up|TOXIC [key=value...])]",
		Short: "Inject network faults between the service and its infrastructure (needs `weft dev up --toxiproxy`)",
		Long: `Adds a fault to the connection between the service and one dependency
(postgres, nats or redis), through Toxiproxy. Without arguments it lists the
proxies and their faults.

  weft dev fault postgres latency latency=500 jitter=100   slow every response
  weft dev fault redis timeout                             stop all data, keep the connection open
  weft dev fault nats down                                 refuse connections
  weft dev fault nats up                                   accept them again
  weft dev fault --clear                                   remove every fault

Toxics: ` + strings.Join(slices.Sorted(maps.Keys(toxicDefaults)), ", ") + `. Attributes
are integers (milliseconds, KB/s or bytes; see the Toxiproxy README). Faults
apply to data flowing back to the service unless --upstream is set.`,
		RunE: func(_ *cobra.Command, args []string) error {
			switch {
			case o.clear:
				if err := toxiproxySend(http.MethodPost, "/reset", nil); err != nil {
					return err
				}
				return g.print(map[string]any{"cleared": true}, "every fault removed")
			case len(args) == 0:
				return listFaults(g)
			case len(args) == 1:
				return fmt.Errorf("name a fault for %s: down, up or one of %s", args[0], strings.Join(slices.Sorted(maps.Keys(toxicDefaults)), ", "))
			}
			return o.apply(g, args[0], args[1:])
		},
	}
	c.Flags().BoolVar(&o.upstream, "upstream", false, "apply the toxic to data sent by the service instead of data it receives")
	c.Flags().Float64Var(&o.toxicity, "toxicity", 1, "share of connections the toxic applies to (0 to 1)")
	c.Flags().BoolVar(&o.clear, "clear", false, "remove every fault and re-enable every proxy")
	return c
}

// apply adds the fault described by args to dependency dep's proxy.
func (o *faultOpts) apply(g *globals, dep string, args []string) error {
	switch kind := args[0]; kind {
	case "down", "up":
		if err := toxiproxySend(http.MethodPost, "/proxies/"+dep, map[string]bool{"enabled": kind == "up"}); err != nil {
			return err
		}
		return g.print(map[string]any{"proxy": dep, "enabled": kind == "up"}, dep+" is "+kind)
	}
	toxic, err := o.toxic(dep, args[0], args[1:])
	if err != nil {
		return err
	}
	// Replace a toxic of the same name, so repeating a command changes it.
	_ = toxiproxySend(http.MethodDelete, "/proxies/"+dep+"/toxics/"+toxic["name"].(string), nil)
	if err := toxiproxySend(http.MethodPost, "/proxies/"+dep+"/toxics", toxic); err != nil {
		return err
	}
	return g.print(toxic, fmt.Sprintf("%s: %s %v", dep, toxic["type"], toxic["attributes"]))
}

// toxic builds the Toxiproxy toxic of type kind for dep, with attrs
// ("key=value") over the kind's defaults.
func (o *faultOpts) toxic(dep, kind string, attrs []string) (map[string]any, error) {
	defaults, ok := toxicDefaults[kind]
	if !ok {
		return nil, fmt.Errorf("unknown toxic %q; choose from %s", kind, strings.Join(slices.Sorted(maps.Keys(toxicDefaults)), ", "))
	}
	values := maps.Clone(defaults)
	for _, a := range attrs {
		k, v, found := strings.Cut(a, "=")
		n, err := strconv.Atoi(v)
		if !found || err != nil {
			return nil, fmt.Errorf("attribute %q: want key=integer", a)
		}
		values[k] = n
	}
	stream := "downstream"
	if o.upstream {
		stream = "upstream"
	}
	return map[string]any{
		"name": dep + "_" + kind + "_" + stream, "type": kind, "stream": stream,
		"toxicity": o.toxicity, "attributes": values,
	}, nil
}

// listFaults prints every proxy with its state and toxics.
func listFaults(g *globals) error {
	var proxies map[string]struct {
		Listen   string           `json:"listen"`
		Upstream string           `json:"upstream"`
		Enabled  bool             `json:"enabled"`
		Toxics   []map[string]any `json:"toxics"`
	}
	if err := toxiproxyGet("/proxies", &proxies); err != nil {
		return err
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(proxies)) {
		p := proxies[name]
		state := "up"
		if !p.Enabled {
			state = "down"
		}
		fmt.Fprintf(&b, "%s: %s, %s → %s\n", name, state, p.Listen, p.Upstream)
		for _, t := range p.Toxics {
			fmt.Fprintf(&b, "  %s %s %v\n", t["type"], t["stream"], t["attributes"])
		}
	}
	return g.print(proxies, strings.TrimSuffix(b.String(), "\n"))
}
