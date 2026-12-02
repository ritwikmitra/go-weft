module github.com/ritwikmitra/go-weft/examples/hello

go 1.26.0

require (
	github.com/ritwikmitra/go-weft v0.0.0
	github.com/ritwikmitra/go-weft/protohttp v0.0.0
	github.com/ritwikmitra/go-weft/transport/grpc v0.0.0
	google.golang.org/genproto/googleapis/api v0.0.0-20260817212433-ac3dfec99bb1
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)

require (
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261123191846-1e707ab9fbc2 // indirect
)

replace (
	github.com/ritwikmitra/go-weft => ../..
	github.com/ritwikmitra/go-weft/protohttp => ../../protohttp
	github.com/ritwikmitra/go-weft/transport/grpc => ../../transport/grpc
)
