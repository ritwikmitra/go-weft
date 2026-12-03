// Command greeter runs the greeter service.
//
//	go run ./cmd/greeter                          # uses service.yaml if present
//	go run ./cmd/greeter --set transport.http.addr=:8081
//	go run ./cmd/greeter --print-config effective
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
	weftmcp "github.com/ritwikmitra/go-weft/mcp"
	"github.com/ritwikmitra/go-weft/middleware"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/resilience"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
	"github.com/ritwikmitra/go-weft/validate"

	greeterv1 "github.com/ritwikmitra/go-weft/examples/greeter/gen/greeter/v1"
	"github.com/ritwikmitra/go-weft/examples/greeter/internal/conf"
	"github.com/ritwikmitra/go-weft/examples/greeter/internal/handler"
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
		resilience.Server(cfg.Resilience, resilience.Methods(greeterv1.GreeterServicePolicies)),
		validate.Middleware(greeterv1.GreeterServiceValidation),
	}
	slog.SetDefault(logger)
	checker := health.New()
	w := &wiring{cfg: cfg, tel: tel, logger: logger, checker: checker}
	defer w.close()
	if err := w.connect(ctx); err != nil {
		return err
	}
	svc := handler.NewGreeterService(w.deps)
	w.deps.PubSub.Subscribe(handler.GreetedSubject, "", svc.OnGreeted)

	httpSrv := whttp.NewServer(cfg.Transport.HTTP, whttp.Middleware(mw...), whttp.Logger(logger))
	greeterv1.RegisterGreeterServiceHTTPServer(httpSrv, svc)

	grpcSrv := wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.Middleware(mw...), wgrpc.Logger(logger))
	greeterv1.RegisterGreeterServiceServer(grpcSrv, svc)

	// Methods marked mcp: true in the proto, served to AI agents through
	// the same middleware.
	mcpSrv := weftmcp.NewServer(cfg.MCP, greeterv1.GreeterServiceMCPTools(svc),
		weftmcp.Name(cfg.App.Name, cfg.App.Version), weftmcp.Middleware(mw...), weftmcp.Logger(logger))

	// The admin port serves health, pprof and the API's OpenAPI document
	// at /openapi.json.
	adminSrv := admin.NewServer(cfg.Admin, checker, logger)
	adminSrv.OpenAPI(greeterv1.GreeterServiceOpenAPI)

	// Servers stop in reverse order: the transports first, then the
	// infrastructure they use, then telemetry, which flushes everything
	// recorded while draining.
	servers := append([]weft.Server{tel, adminSrv}, w.servers...)
	app := weft.New(cfg.App,
		weft.Logger(logger),
		weft.Health(checker),
		weft.Warmup(w.warmers...), // /readyz passes once these are done
		weft.Servers(append(servers, grpcSrv, httpSrv, mcpSrv)...),
	)
	return app.Run(ctx)
}
