package main

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/ritwikmitra/go-weft/cmd/protoc-gen-weft-http/internal/testpb"
)

// shopPlugin returns a plugin run over shop.proto and its imports, as buf
// would invoke protoc-gen-weft-http.
func shopPlugin(t *testing.T) *protogen.Plugin {
	t.Helper()
	req := &pluginpb.CodeGeneratorRequest{}
	seen := map[string]bool{}
	var add func(fd protoreflect.FileDescriptor)
	add = func(fd protoreflect.FileDescriptor) {
		if seen[fd.Path()] {
			return
		}
		seen[fd.Path()] = true
		for i := range fd.Imports().Len() {
			add(fd.Imports().Get(i).FileDescriptor)
		}
		req.ProtoFile = append(req.ProtoFile, protodesc.ToFileDescriptorProto(fd))
	}
	shop := testpb.File_shop_proto
	add(shop)
	req.FileToGenerate = []string{shop.Path()}
	req.Parameter = proto.String("paths=source_relative")
	p, err := protogen.Options{}.New(req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// generated runs the validation generator in mode and returns the
// content of shop_validate.pb.go.
func generated(t *testing.T, mode string) (string, error) {
	t.Helper()
	p := shopPlugin(t)
	vp := planValidation(p, mode)
	for _, f := range p.Files {
		if f.Generate {
			if err := generateValidation(p, f, vp); err != nil {
				return "", err
			}
		}
	}
	for _, f := range p.Response().GetFile() {
		if strings.HasSuffix(f.GetName(), "_validate.pb.go") {
			return f.GetContent(), nil
		}
	}
	t.Fatal("no _validate.pb.go written")
	return "", nil
}

func TestAutoRoutesPerMessage(t *testing.T) {
	code, err := generated(t, engineAuto)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func (x *AddItemRequest) ValidateWeft()",
		"func (x *Address) ValidateWeftAt(",
		"vs = x.GetShipTo().ValidateWeftAt(",
		"Engine: protovalidate.Engine(),",
		`"weft.plugin.test.v1.SignUpRequest: timestamp rules on field born"`,
		`"weft.plugin.test.v1.PlaceOrderRequest: field contact holds weft.plugin.test.v1.Contact (message rules (cel or oneof))"`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code lacks %q", want)
		}
	}
	for _, unwanted := range []string{"func (x *SignUpRequest) ValidateWeft", "func (x *PlaceOrderRequest) ValidateWeft", "func (x *Contact) ValidateWeft"} {
		if strings.Contains(code, unwanted) {
			t.Errorf("generated checks for a message protovalidate must check: %q", unwanted)
		}
	}
}

func TestOffRefusesEngineMessages(t *testing.T) {
	_, err := generated(t, engineOff)
	if err == nil || !strings.Contains(err.Error(), "WEFT2303") || !strings.Contains(err.Error(), "timestamp rules on field born") {
		t.Fatalf("err = %v, want WEFT2303 naming the rule", err)
	}
}

func TestAllUsesProtovalidateForEverything(t *testing.T) {
	code, err := generated(t, engineAll)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(code, "ValidateWeft()") || !strings.Contains(code, `"weft.plugin.test.v1.AddItemRequest: validate_engine=all"`) {
		t.Fatalf("validate_engine=all generated:\n%s", code)
	}
}

func TestUnsupportedReasons(t *testing.T) {
	md := testpb.File_shop_proto.Messages()
	for name, want := range map[protoreflect.Name]string{
		"AddItemRequest": "",
		"SignUpRequest":  "timestamp rules on field born",
		"Contact":        "message rules (cel or oneof)",
	} {
		if got := messageUnsupported(md.ByName(name)); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
