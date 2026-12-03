// Command hello runs the hello service.
//
//	go run ./cmd/hello                          # uses service.yaml if present
//	go run ./cmd/hello --set transport.http.addr=:8081
//	go run ./cmd/hello --print-config effective
//	weft dev run                                    # with Grafana, Tempo, Loki, Prometheus
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/admin"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/health"
	"github.com/ritwikmitra/go-weft/middleware"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/resilience"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
	"github.com/ritwikmitra/go-weft/validate"

	hellov1 "github.com/ritwikmitra/go-weft/examples/hello/gen/hello/v1"
	"github.com/ritwikmitra/go-weft/examples/hello/internal/conf"
	"github.com/ritwikmitra/go-weft/examples/hello/internal/handler"
)

func main() {
	var cfg conf.Config
	err := config.Load(&cfg, config.OptionalFile("service.yaml"), config.Args(os.Args[1:]))
	if errors.Is(err, config.ErrExit) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(cfg conf.Config) error {
	ctx := context.Background()
	// Telemetry first: the logger adds trace IDs to every line and, when
	// telemetry.endpoint is set, exports logs alongside traces and metrics.
	base := weft.NewLogger(cfg.App.Log, os.Stdout).With("service", cfg.App.Name)
	tel, err := weftotel.New(ctx, cfg.Telemetry, cfg.App, weftotel.WithLogger(base))
	if err != nil {
		return err
	}
	logger := slog.New(tel.LogHandler(base.Handler()))
	// Order matters: tracing first, so everything below is on the span and
	// request logs carry its trace ID; recovery and logging next, so
	// rejections are logged; then load shedding, rate and concurrency limits
	// and timeouts from the weft.v1 options in the proto; then the request against the buf.validate rules in
	// the proto (`weft gen` generates the checks).
	mw := []weft.Middleware{
		tel.Middleware(),
		middleware.Recovery(logger),
		middleware.Logging(logger),
		resilience.Server(cfg.Resilience, resilience.Methods(hellov1.HelloServicePolicies)),
		validate.Middleware(hellov1.HelloServiceValidation),
	}
	svc := handler.NewHelloService(handler.Deps{})

	httpSrv := whttp.NewServer(cfg.Transport.HTTP, whttp.Middleware(mw...), whttp.Logger(logger))
	hellov1.RegisterHelloServiceHTTPServer(httpSrv, svc)

	grpcSrv := wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.Middleware(mw...), wgrpc.Logger(logger))
	hellov1.RegisterHelloServiceServer(grpcSrv, svc)

	checker := health.New()
	// The admin port serves health, pprof and the API's OpenAPI document
	// at /openapi.json.
	adminSrv := admin.NewServer(cfg.Admin, checker, logger)
	adminSrv.OpenAPI(hellov1.HelloServiceOpenAPI)

	app := weft.New(cfg.App,
		weft.Logger(logger),
		weft.Health(checker),
		// Servers stop in reverse order, so telemetry stops last and flushes
		// everything the other servers recorded while draining.
		weft.Servers(tel, adminSrv, grpcSrv, httpSrv),
	)
	return app.Run(ctx)
}
