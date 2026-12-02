package protohttp_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/apipb"
	"google.golang.org/protobuf/types/known/typepb"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/protohttp"
)

func TestPathAndQuery(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/fields/id?number=3&kind=TYPE_STRING&packed=true&jsonName=x&unknown=1", nil)
	r.SetPathValue("name", "id")
	var f typepb.Field
	err := protohttp.Decode(r, &f, protohttp.Binding{PathVars: []protohttp.PathVar{{Field: "name", Segments: []string{"{name}"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "id" || f.Number != 3 || f.Kind != typepb.Field_TYPE_STRING || !f.Packed || f.JsonName != "x" {
		t.Fatalf("got %v", &f)
	}
}

func TestNestedPathAndBodyStar(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/apis/a.proto", strings.NewReader(`{"name":"orders","version":"v1"}`))
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("source_context_file_name", "a.proto")
	var api apipb.Api
	err := protohttp.Decode(r, &api, protohttp.Binding{Body: "*", PathVars: []protohttp.PathVar{
		{Field: "source_context.file_name", Segments: []string{"protos", "{source_context_file_name}"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if api.Name != "orders" || api.Version != "v1" || api.GetSourceContext().GetFileName() != "protos/a.proto" {
		t.Fatalf("got %v", &api)
	}
}

func TestBodyField(t *testing.T) {
	r := httptest.NewRequest("PATCH", "/v1/apis/orders", strings.NewReader(`{"fileName":"b.proto"}`))
	r.SetPathValue("name", "orders")
	var api apipb.Api
	err := protohttp.Decode(r, &api, protohttp.Binding{Body: "source_context", PathVars: []protohttp.PathVar{{Field: "name", Segments: []string{"{name}"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if api.Name != "orders" || api.GetSourceContext().GetFileName() != "b.proto" {
		t.Fatalf("got %v", &api)
	}
}

func TestBadValues(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/fields/x?number=abc", nil)
	var f typepb.Field
	err := protohttp.Decode(r, &f, protohttp.Binding{})
	if weft.CodeOf(err) != weft.CodeInvalidArgument {
		t.Fatalf("err = %v", err)
	}
	r = httptest.NewRequest("POST", "/v1/fields", strings.NewReader("{"))
	r.Header.Set("Content-Type", "text/plain")
	err = protohttp.Decode(r, &f, protohttp.Binding{Body: "*"})
	if weft.CodeOf(err) != weft.CodeInvalidArgument || !strings.Contains(err.Error(), "UNSUPPORTED_MEDIA_TYPE") {
		t.Fatalf("err = %v", err)
	}
}

func TestEncode(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := protohttp.Encode(rec, nil, &typepb.Field{JsonName: "x", Number: 2}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), `"jsonName"`) || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %s", rec.Body)
	}
}
