// Package conf defines the service configuration. Every field has a
// default; see `weft config defaults`.
package conf

import (
	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/admin"
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/redis"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/data/postgres"
	"github.com/ritwikmitra/go-weft/deploy"
	"github.com/ritwikmitra/go-weft/load"
	weftmcp "github.com/ritwikmitra/go-weft/mcp"
	"github.com/ritwikmitra/go-weft/mesh"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/outbox"
	"github.com/ritwikmitra/go-weft/pubsub"
	natsps "github.com/ritwikmitra/go-weft/pubsub/nats"
	"github.com/ritwikmitra/go-weft/resilience"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

// Config is the root configuration, loaded from service.yaml, WEFT_*
// environment variables and --set flags.
type Config struct {
	App        weft.Config       `yaml:"app"`
	Transport  Transport         `yaml:"transport"`
	Admin      admin.Config      `yaml:"admin"`
	Telemetry  weftotel.Config   `yaml:"telemetry"`
	Resilience resilience.Config `yaml:"resilience"`
	// Dependencies configures a load.Guard per downstream dependency
	// (database, external API): timeout, bulkhead, rate limit, breaker.
	Dependencies load.Dependencies `yaml:"dependencies" doc:"Per-dependency guards, e.g. {postgres: {max_concurrency: 32}}; omitted fields take load.GuardConfig defaults."`
	Postgres     postgres.Config   `yaml:"postgres"`
	PubSub       pubsub.Config     `yaml:"pubsub"`
	NATS         natsps.Config     `yaml:"nats"`
	Outbox       outbox.Config     `yaml:"outbox"`
	Redis        redis.Config      `yaml:"redis"`
	// Caches holds each cache's policy by name; an entry only lists what
	// it changes from the cache.Config defaults.
	Caches config.Map[cache.Config] `yaml:"caches" doc:"Cache policies by name, e.g. {greetings: {ttl: 1m}}; omitted fields take cache.Config defaults."`
	MCP    weftmcp.Config           `yaml:"mcp"`
	// Mesh is read by `weft gen`, which writes the Kubernetes and Istio
	// resources in deploy/gen/mesh/; the service does not use it at run time.
	Mesh mesh.Config `yaml:"mesh"`
	// Deploy is read by `weft gen` too: the Deployment or canary Rollout,
	// autoscaling and disruption budget in deploy/gen/app/.
	Deploy deploy.Config `yaml:"deploy"`
}

// Transport configures the HTTP and gRPC servers.
type Transport struct {
	HTTP whttp.Config `yaml:"http"`
	GRPC wgrpc.Config `yaml:"grpc"`
}
