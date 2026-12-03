// Runs protovalidate's conformance suite against weft's generated checks
// (scripts/validate-conformance.sh). Test tooling: never released, so it
// may use replace directives.
module github.com/ritwikmitra/go-weft/validate/conformance

go 1.26.0

require (
	buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go v1.36.12-20260825204119-511051f7f437.2
	github.com/ritwikmitra/go-weft v0.1.0
	github.com/ritwikmitra/go-weft/validate/protovalidate v0.0.0-00010101000000-000000000000
	google.golang.org/protobuf v1.36.12
)

require (
	buf.build/go/protovalidate v1.4.1 // indirect
	cel.dev/cel-go v0.33.2 // indirect
	cel.dev/expr v0.25.3 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.1 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/exp v0.0.0-20260820142414-ca536658362e // indirect
	golang.org/x/text v0.41.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20260819154853-08b0e4226688 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260819154853-08b0e4226688 // indirect
)

replace (
	github.com/ritwikmitra/go-weft => ../..
	github.com/ritwikmitra/go-weft/validate/protovalidate => ../protovalidate
)
