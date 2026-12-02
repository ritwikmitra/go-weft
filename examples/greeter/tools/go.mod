// Code-generation tools, kept out of the service's go.mod so they never
// affect its dependencies. Run them with `go tool -modfile=tools/go.mod <tool>`;
// `weft gen` does this for you. buf lives in tools/buf.mod.
module github.com/ritwikmitra/go-weft/examples/greeter/tools

go 1.26.0

tool (
	github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http
	google.golang.org/grpc/cmd/protoc-gen-go-grpc
	google.golang.org/protobuf/cmd/protoc-gen-go
)

require github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http v0.0.0

require (
	google.golang.org/genproto/googleapis/api v0.0.0-20261201194521-28d205f37f71 // indirect
	google.golang.org/grpc/cmd/protoc-gen-go-grpc v1.6.2 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http => ../../cmd/protoc-gen-weft-http
