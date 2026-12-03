#!/usr/bin/env bash
# Regenerates user.pb.go and user_vtproto.pb.go, using the buf pinned by
# the greeter example and the generators at the versions below.
set -euo pipefail
cd "$(dirname "$0")"
root=$(cd ../../../.. && pwd)
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN=$bin GOWORK=off go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
GOBIN=$bin GOWORK=off go install github.com/planetscale/vtprotobuf/cmd/protoc-gen-go-vtproto@v0.6.0
cat > "$bin/buf.gen.yaml" <<YAML
version: v2
plugins:
  - local: $bin/protoc-gen-go
    out: .
    opt: paths=source_relative
  - local: $bin/protoc-gen-go-vtproto
    out: .
    opt: [paths=source_relative, features=marshal+unmarshal+size]
YAML
(cd "$root/examples/greeter" && GOWORK=off go tool -modfile=tools/buf.mod buf generate "$root/codec/vtproto/internal/testpb" \
  --template "$bin/buf.gen.yaml" -o "$root/codec/vtproto/internal/testpb")
