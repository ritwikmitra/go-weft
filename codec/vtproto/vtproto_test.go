package vtproto_test

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft/codec/vtproto"
	"github.com/ritwikmitra/go-weft/codec/vtproto/internal/testpb"
)

func user(avatar int) *testpb.User {
	return &testpb.User{Id: 7, Name: "Ada", Roles: []string{"admin"}, Avatar: bytes.Repeat([]byte{1}, avatar)}
}

func TestCodecRoundTrip(t *testing.T) {
	// Small messages are marshalled directly, large ones into pooled buffers.
	for _, size := range []int{10, 64 << 10} {
		in := user(size)
		data, err := vtproto.Codec{}.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		std, _ := proto.Marshal(in)
		if !bytes.Equal(data.Materialize(), std) {
			t.Fatalf("size %d: wire bytes differ from proto.Marshal", size)
		}
		out := &testpb.User{}
		if err := (vtproto.Codec{}).Unmarshal(data, out); err != nil || !proto.Equal(in, out) {
			t.Fatalf("size %d: %v, %v", size, out, err)
		}
		data.Free()
	}
}

func TestCodecFallsBackWithoutVTMethods(t *testing.T) {
	in := &healthpb.HealthCheckRequest{Service: "orders"}
	data, err := vtproto.Codec{}.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out := &healthpb.HealthCheckRequest{}
	if err := (vtproto.Codec{}).Unmarshal(data, out); err != nil || out.Service != "orders" {
		t.Fatalf("%v, %v", out, err)
	}
	if _, err := (vtproto.Codec{}).Marshal("not a message"); err == nil || !strings.Contains(err.Error(), "not a proto message") {
		t.Fatalf("err = %v", err)
	}
	if err := (vtproto.Codec{}).Unmarshal(mem.BufferSlice{}, new(int)); err == nil {
		t.Fatal("unmarshal into a non-message succeeded")
	}
}

func TestCacheCodec(t *testing.T) {
	c := vtproto.Message[testpb.User]()
	b, err := c.Marshal(user(3))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Unmarshal(b)
	if err != nil || !proto.Equal(got, user(3)) {
		t.Fatalf("%v, %v", got, err)
	}
}

func TestServerAndClientOptions(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer(vtproto.ServerOption())
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), vtproto.DialOption())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	res, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	if err != nil || res.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("%v, %v", res, err)
	}
}

func BenchmarkMarshal(b *testing.B) {
	m := user(256)
	b.Run("proto", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			data, _ := proto.Marshal(m)
			_ = proto.Unmarshal(data, &testpb.User{})
		}
	})
	b.Run("vtproto", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			data, _ := m.MarshalVT()
			_ = (&testpb.User{}).UnmarshalVT(data)
		}
	})
}
