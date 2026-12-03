// Package vtproto marshals protobuf messages with the methods
// protoc-gen-go-vtproto generates (MarshalVT, UnmarshalVT, SizeVT), which
// avoid reflection and are typically 2-3x faster than proto.Marshal.
// Messages without them fall back to the standard proto codec, so the
// codec is safe to turn on before every message is generated.
//
// Generate the methods next to protoc-gen-go's output (buf.gen.yaml):
//
//	plugins:
//	  - local: [go, tool, -modfile=tools/go.mod, protoc-gen-go-vtproto]
//	    out: gen
//	    opt: [paths=source_relative, features=marshal+unmarshal+size]
//
// then use the codec on the gRPC server and clients, and for cached
// messages:
//
//	wgrpc.NewServer(cfg.Transport.GRPC, wgrpc.ServerOptions(vtproto.ServerOption()), ...)
//	wgrpc.NewClient(target, vtproto.DialOption())
//	cache.Options[UserID, *pb.User]{..., Codec: vtproto.Message[pb.User]()}
//
// ⚠️ planetscale/vtprotobuf has had no release since v0.6.0 (January
// 2024). This package depends only on the generated methods, not on the
// vtprotobuf module, so dropping it later means only regenerating without
// the plugin.
package vtproto

import (
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft/cache"
)

// marshaler is a message with generated vtprotobuf methods.
type marshaler interface {
	SizeVT() int
	MarshalVT() ([]byte, error)
	MarshalToSizedBufferVT(dAtA []byte) (int, error)
	UnmarshalVT(dAtA []byte) error
}

// Codec is a gRPC codec (encoding.CodecV2) named "proto", so peers see no
// difference on the wire.
type Codec struct{}

// Name returns "proto": vtprotobuf writes the standard wire format.
func (Codec) Name() string { return "proto" }

// Marshal encodes v, into a pooled buffer when it is large enough for
// pooling to pay off.
func (Codec) Marshal(v any) (mem.BufferSlice, error) {
	m, ok := v.(marshaler)
	if !ok {
		return marshalProto(v)
	}
	size := m.SizeVT()
	if mem.IsBelowBufferPoolingThreshold(size) {
		b, err := m.MarshalVT()
		if err != nil {
			return nil, err
		}
		return mem.BufferSlice{mem.SliceBuffer(b)}, nil
	}
	pool := mem.DefaultBufferPool()
	buf := pool.Get(size)
	if _, err := m.MarshalToSizedBufferVT((*buf)[:size]); err != nil {
		pool.Put(buf)
		return nil, err
	}
	return mem.BufferSlice{mem.NewBuffer(buf, pool)}, nil
}

// Unmarshal decodes data into v.
func (Codec) Unmarshal(data mem.BufferSlice, v any) error {
	buf := data.MaterializeToBuffer(mem.DefaultBufferPool())
	defer buf.Free()
	if m, ok := v.(marshaler); ok {
		return m.UnmarshalVT(buf.ReadOnlyData())
	}
	pm, ok := v.(proto.Message)
	if !ok {
		return fmt.Errorf("vtproto: cannot unmarshal into %T: not a proto message", v)
	}
	return proto.Unmarshal(buf.ReadOnlyData(), pm)
}

// marshalProto encodes a message without vtprotobuf methods with
// proto.Marshal.
func marshalProto(v any) (mem.BufferSlice, error) {
	pm, ok := v.(proto.Message)
	if !ok {
		return nil, fmt.Errorf("vtproto: cannot marshal %T: not a proto message", v)
	}
	b, err := proto.Marshal(pm)
	if err != nil {
		return nil, err
	}
	return mem.BufferSlice{mem.SliceBuffer(b)}, nil
}

// ServerOption makes a gRPC server use Codec for every method.
func ServerOption() grpc.ServerOption { return grpc.ForceServerCodecV2(Codec{}) }

// DialOption makes a gRPC client use Codec for every call.
func DialOption() grpc.DialOption {
	return grpc.WithDefaultCallOptions(grpc.ForceCodecV2(Codec{}))
}

// Message returns a cache.Codec for the generated message type T, used as
// *T: Codec: vtproto.Message[pb.User]().
func Message[T any, PT interface {
	*T
	marshaler
}]() cache.Codec[PT] {
	return messageCodec[T, PT]{}
}

// messageCodec is the cache.Codec Message returns.
type messageCodec[T any, PT interface {
	*T
	marshaler
}] struct{}

// Marshal encodes m.
func (messageCodec[T, PT]) Marshal(m PT) ([]byte, error) { return m.MarshalVT() }

// Unmarshal decodes b into a new message.
func (messageCodec[T, PT]) Unmarshal(b []byte) (PT, error) {
	m := PT(new(T))
	return m, m.UnmarshalVT(b)
}
