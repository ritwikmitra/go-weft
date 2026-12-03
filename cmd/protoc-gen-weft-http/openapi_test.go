package main

import (
	"reflect"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func protoName(s string) protoreflect.FullName { return protoreflect.FullName(s) }

func TestOpenAPIPath(t *testing.T) {
	for in, want := range map[string]string{
		"/v1/hello/{name}":                  "/v1/hello/{name}",
		"/v1/files/{path...}":               "/v1/files/{path}",
		"/v1/shelves/{name}/books/{name_0}": "/v1/shelves/{name}/books/{name_0}",
		"/v1/operations:cancel":             "/v1/operations:cancel",
	} {
		if got := openAPIPath(in); got != want {
			t.Errorf("openAPIPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWildcards(t *testing.T) {
	got := wildcards([]string{"shelves", "{name}", "books", "{name_0}"})
	if !reflect.DeepEqual(got, []string{"name", "name_0"}) {
		t.Fatalf("wildcards = %v", got)
	}
}

func TestAPIVersion(t *testing.T) {
	for in, want := range map[string]string{"hello.v1": "v1", "acme.orders.v2beta": "v2beta", "hello": "0", "x.vnext": "0"} {
		if got := apiVersion(protoName(in)); got != want {
			t.Errorf("apiVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
