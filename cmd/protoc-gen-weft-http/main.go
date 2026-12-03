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
// With the plugin option openapi=true (the default) it also writes an
// OpenAPI 3.1 document per service: <Service>OpenAPI in
// <file>_openapi.pb.go and <file>.<Service>.openapi.json.
//
// Methods without an annotation get a default route
// "POST /<package>.<Service>/<Method>" with body "*", so every unary
// method is reachable over HTTP. Disable with the plugin option
// default_routes=false.
package main

import (
	"flag"
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

const version = "0.1.0"

func main() {
	var flags flag.FlagSet
	defaultRoutes := flags.Bool("default_routes", true, "add POST /pkg.Service/Method for methods without google.api.http")
	openAPI := flags.Bool("openapi", true, "write an OpenAPI 3.1 document per service")
	engine := flags.String("validate_engine", engineAuto, "auto: generated checks, protovalidate for the rest; off: generated checks only; all: protovalidate for every message")
	protogen.Options{ParamFunc: flags.Set}.Run(func(p *protogen.Plugin) error {
		p.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL | pluginpb.CodeGeneratorResponse_FEATURE_SUPPORTS_EDITIONS)
		p.SupportedEditionsMinimum, p.SupportedEditionsMaximum = descriptorpb.Edition_EDITION_PROTO2, descriptorpb.Edition_EDITION_2023
		if *engine != engineAuto && *engine != engineOff && *engine != engineAll {
			return fmt.Errorf("validate_engine=%q: choose auto, off or all (WEFT2303)", *engine)
		}
		vp := planValidation(p, *engine)
		for _, f := range p.Files {
			if !f.Generate {
				continue
			}
			if err := generateValidation(p, f, vp); err != nil {
				return err
			}
			if len(f.Services) == 0 {
				continue
			}
			svcs, err := httpServices(f, *defaultRoutes)
			if err != nil {
				return err
			}
			generateFile(p, f, svcs)
			if *openAPI {
				if err := generateOpenAPI(p, f, svcs); err != nil {
					return err
				}
			}
			if err := generatePolicies(p, f); err != nil {
				return err
			}
		}
		return nil
	})
}
