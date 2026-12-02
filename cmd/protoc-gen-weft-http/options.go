package main

import (
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// optionsFile is the proto that declares the weft.v1 options. The plugin
// reads the options through the descriptors in the request rather than
// compiled-in Go types, so it always matches the service's copy.
const optionsFile = "weft/v1/options.proto"

// rawPolicy is a weft.v1.Policy as written in the proto.
type rawPolicy struct {
	timeout        string
	idempotent     *bool
	rateLimit      float64
	burst          uint32
	maxConcurrency uint32
	critical       *bool
	mcp            *bool
}

// optionReader extracts weft.v1 options from method and service options.
type optionReader struct {
	method, service protoreflect.ExtensionType
	types           *protoregistry.Types
}

// newOptionReader builds a reader from the weft.v1 options file in the
// request. It returns nil, and no error, when no file imports the options;
// a nil reader reads no policies. A file that lacks the method or service
// extension fails with WEFT1505.
func newOptionReader(p *protogen.Plugin) (*optionReader, error) {
	f, ok := p.FilesByPath[optionsFile]
	if !ok {
		return nil, nil // no file imports the options
	}
	r := &optionReader{types: new(protoregistry.Types)}
	for name, dst := range map[protoreflect.Name]*protoreflect.ExtensionType{"method": &r.method, "service": &r.service} {
		xd := f.Desc.Extensions().ByName(name)
		if xd == nil {
			return nil, fmt.Errorf("%s does not declare extension %q (WEFT1505)", optionsFile, name)
		}
		*dst = dynamicpb.NewExtensionType(xd)
		if err := r.types.RegisterExtension(*dst); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// servicePolicy returns the weft.v1.service option of s, or nil.
func (r *optionReader) servicePolicy(s *protogen.Service) (*rawPolicy, error) {
	if r == nil {
		return nil, nil
	}
	return r.read(s.Desc.Options(), &descriptorpb.ServiceOptions{}, r.service)
}

// methodPolicy returns the weft.v1.method option of m, or nil.
func (r *optionReader) methodPolicy(m *protogen.Method) (*rawPolicy, error) {
	if r == nil {
		return nil, nil
	}
	return r.read(m.Desc.Options(), &descriptorpb.MethodOptions{}, r.method)
}

// read returns the policy set on opts with extension xt, or nil. fresh is
// an empty message of opts' type to decode into.
func (r *optionReader) read(opts proto.Message, fresh proto.Message, xt protoreflect.ExtensionType) (*rawPolicy, error) {
	if opts == nil {
		return nil, nil
	}
	// Extensions unknown when the request was parsed are kept as unknown
	// bytes; re-parse them with the extension types from the request.
	b, err := proto.Marshal(opts)
	if err != nil {
		return nil, err
	}
	if err := (proto.UnmarshalOptions{Resolver: r.types}).Unmarshal(b, fresh); err != nil {
		return nil, err
	}
	m := fresh.ProtoReflect()
	if !m.Has(xt.TypeDescriptor()) {
		return nil, nil
	}
	return toRawPolicy(m.Get(xt.TypeDescriptor()).Message()), nil
}

// toRawPolicy copies the fields set on a weft.v1.Policy message.
func toRawPolicy(pm protoreflect.Message) *rawPolicy {
	fields := pm.Descriptor().Fields()
	get := func(name protoreflect.Name) (protoreflect.Value, bool) {
		fd := fields.ByName(name)
		if fd == nil || !pm.Has(fd) {
			return protoreflect.Value{}, false
		}
		return pm.Get(fd), true
	}
	var rp rawPolicy
	if v, ok := get("timeout"); ok {
		rp.timeout = v.String()
	}
	if v, ok := get("idempotent"); ok {
		rp.idempotent = proto.Bool(v.Bool())
	}
	if v, ok := get("rate_limit"); ok {
		rp.rateLimit = v.Float()
	}
	if v, ok := get("burst"); ok {
		rp.burst = uint32(v.Uint())
	}
	if v, ok := get("max_concurrency"); ok {
		rp.maxConcurrency = uint32(v.Uint())
	}
	if v, ok := get("critical"); ok {
		rp.critical = proto.Bool(v.Bool())
	}
	if v, ok := get("mcp"); ok {
		rp.mcp = proto.Bool(v.Bool())
	}
	return &rp
}
