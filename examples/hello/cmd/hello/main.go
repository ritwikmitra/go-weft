// Command hello runs the hello service.
//
//	go run ./cmd/hello                          # uses service.yaml if present
//	go run ./cmd/hello --set transport.http.addr=:8081
//	go run ./cmd/hello --print-config effective
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/admin"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/health"
	"github.com/ritwikmitra/go-weft/middleware"
	wgrpc "github.com/ritwikmitra/go-weft/transport/grpc"
	whttp "github.com/ritwikmitra/go-weft/transport/http"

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
	logger := weft.NewLogger(cfg.App.Log, os.Stdout).With("service", cfg.App.Name)
	mw := middleware.Defaults(logger, cfg.Resilience.Timeout)
	svc := handler.NewHelloService()

	httpSrv := whttp.NewServer(cfg.Transport.HTTP, whttp.Middleware(mw...), whttp.Logger(logger))
	hellov1.RegisterHelloServiceHTTPServer(httpSrv, svc)

	grpcSrv := wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.Middleware(mw...), wgrpc.Logger(logger))
	hellov1.RegisterHelloServiceServer(grpcSrv, svc)

	checker := health.New()
	app := weft.New(cfg.App,
		weft.Logger(logger),
		weft.Health(checker),
		weft.Servers(admin.NewServer(cfg.Admin, checker, logger), grpcSrv, httpSrv),
	)
	return app.Run(context.Background())
}
