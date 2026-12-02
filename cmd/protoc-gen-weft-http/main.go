// Command protoc-gen-weft-http generates net/http handlers for protobuf
// services from google.api.http annotations. The handlers call the same
// service implementation as gRPC and run the same weft middleware chain.
//
// Supported: get/post/put/patch/delete/custom methods, body "" / "*" /
// top-level field, path variables {field}, {a.b}, {name=shelves/*},
// a trailing {path=**}, and additional_bindings.
//
// It also writes <file>_weft.pb.go with a resilience.Policies map per
// service, built from the weft.v1.method and weft.v1.service options
// (timeout, idempotent, rate_limit, burst, max_concurrency, critical).
//
// Methods without an annotation get a default route
// "POST /<package>.<Service>/<Method>" with body "*", so every unary
// method is reachable over HTTP. Disable with the plugin option
// default_routes=false.
package main

import (
	"flag"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/pluginpb"
)

const version = "0.1.0"

func main() {
	var flags flag.FlagSet
	defaultRoutes := flags.Bool("default_routes", true, "add POST /pkg.Service/Method for methods without google.api.http")
	protogen.Options{ParamFunc: flags.Set}.Run(func(p *protogen.Plugin) error {
		p.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
		for _, f := range p.Files {
			if !f.Generate || len(f.Services) == 0 {
				continue
			}
			if err := generateFile(p, f, *defaultRoutes); err != nil {
				return err
			}
			if err := generatePolicies(p, f); err != nil {
				return err
			}
		}
		return nil
	})
}
