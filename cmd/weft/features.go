package main

import (
	"fmt"
	"slices"
	"strings"
)

// features are the optional parts of a service, chosen with
// `weft new --with`.
type features struct {
	Postgres   bool // data/postgres, goose migrations, sqlc queries
	NATS       bool // pubsub on NATS JetStream
	Kafka      bool // pubsub on Kafka
	Redis      bool // cache with otter (L1) and Redis (L2)
	MCP        bool // RPCs marked mcp: true served as MCP tools (weft/mcp)
	Validate   bool // buf.validate rules in the proto, checked by weft/validate
	Auth       bool // bearer JWTs verified by weft/authn/jwt
	Prometheus bool // /metrics for Prometheus on the admin port (weft/otel/prometheus)
}

// featureNames lists the values --with accepts, in the order of the
// features fields.
var featureNames = []string{"postgres", "nats", "kafka", "redis", "mcp", "auth", "prometheus"}

// parseFeatures reads the --with values. NATS and Kafka exclude each
// other: a service has one broker.
func parseFeatures(names []string) (features, error) {
	var f features
	for _, n := range names {
		switch strings.TrimSpace(n) {
		case "postgres":
			f.Postgres = true
		case "nats":
			f.NATS = true
		case "kafka":
			f.Kafka = true
		case "redis":
			f.Redis = true
		case "mcp":
			f.MCP = true
		case "auth":
			f.Auth = true
		case "prometheus":
			f.Prometheus = true
		default:
			return f, fmt.Errorf("--with %q: unknown feature; choose from %s", n, strings.Join(featureNames, ", "))
		}
	}
	if f.NATS && f.Kafka {
		return f, fmt.Errorf("--with nats,kafka: a service uses one broker; pick nats or kafka")
	}
	return f, nil
}

// PubSub reports whether the service publishes and consumes messages.
func (f features) PubSub() bool { return f.NATS || f.Kafka }

// Outbox reports whether events go through the transactional outbox.
func (f features) Outbox() bool { return f.Postgres && f.PubSub() }

// Modules returns the weft modules the service requires besides the core.
func (f features) Modules() []string {
	mods := []string{"otel", "protohttp", "transport/grpc"}
	if f.Postgres {
		mods = append(mods, "data/postgres")
	}
	if f.NATS {
		mods = append(mods, "pubsub/nats")
	}
	if f.Kafka {
		mods = append(mods, "pubsub/kafka")
	}
	if f.Redis {
		mods = append(mods, "cache/otter", "cache/redis")
	}
	if f.MCP {
		mods = append(mods, "mcp")
	}
	if f.Auth {
		mods = append(mods, "authn/jwt")
	}
	if f.Prometheus {
		mods = append(mods, "otel/prometheus")
	}
	slices.Sort(mods)
	return mods
}

// Names returns the chosen features as --with spells them.
func (f features) Names() []string {
	var out []string
	for i, on := range []bool{f.Postgres, f.NATS, f.Kafka, f.Redis, f.MCP, f.Auth, f.Prometheus} {
		if on {
			out = append(out, featureNames[i])
		}
	}
	return out
}

// Containers returns the infrastructure `weft dev up` starts for the
// service: the chosen features that are servers.
func (f features) Containers() []string {
	var out []string
	for i, on := range []bool{f.Postgres, f.NATS, f.Kafka, f.Redis} {
		if on {
			out = append(out, featureNames[i])
		}
	}
	return out
}
