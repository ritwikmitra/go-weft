// Package conf defines the service configuration. Every field has a
// default; see `weft config defaults`.
package conf

import (
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/admin"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

// Config is the root configuration, loaded from service.yaml, WEFT_*
// environment variables and --set flags.
type Config struct {
	App        weft.Config     `yaml:"app"`
	Transport  Transport       `yaml:"transport"`
	Admin      admin.Config    `yaml:"admin"`
	Telemetry  weftotel.Config `yaml:"telemetry"`
	Resilience Resilience      `yaml:"resilience"`
}

// Transport configures the HTTP and gRPC servers.
type Transport struct {
	HTTP whttp.Config `yaml:"http"`
	GRPC wgrpc.Config `yaml:"grpc"`
}

// Resilience holds request-level protection settings.
type Resilience struct {
	Timeout time.Duration `yaml:"timeout" default:"1s" doc:"Default per-request timeout."`
}
