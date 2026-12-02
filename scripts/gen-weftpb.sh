#!/usr/bin/env bash
# Regenerate protohttp/weftpb from weft/v1/options.proto. Services import it
# from their generated .pb.go, which registers the weft.v1 options. Run after editing
# cmd/weft/templates/service/api/weft/v1/options.proto.
# Uses the example service's pinned buf and protoc-gen-go.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/proto/weft/v1"
cp "$root/cmd/weft/templates/service/api/weft/v1/options.proto" "$tmp/proto/weft/v1/"
cat > "$tmp/buf.gen.yaml" <<YAML
version: v2
plugins:
  - local: [go, tool, -modfile=tools/go.mod, protoc-gen-go]
    out: $tmp/out
    opt: paths=source_relative
YAML
cd "$root/examples/hello"
GOWORK=off go tool -modfile=tools/buf.mod buf generate "$tmp/proto" --template "$tmp/buf.gen.yaml"
dst="$root/protohttp/weftpb"
mkdir -p "$dst"
cp "$tmp/out/weft/v1/options.pb.go" "$dst/options.pb.go"
echo "wrote $dst/options.pb.go"
