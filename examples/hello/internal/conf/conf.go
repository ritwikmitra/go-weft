// Package conf defines the service configuration. Every field has a
// default; see `weft config defaults`.
package conf

import (
	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/admin"
	"github.com/ritwikmitra/go-weft/load"
	weftotel "github.com/ritwikmitra/go-weft/otel"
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
}

// Transport configures the HTTP and gRPC servers.
type Transport struct {
	HTTP whttp.Config `yaml:"http"`
	GRPC wgrpc.Config `yaml:"grpc"`
}
