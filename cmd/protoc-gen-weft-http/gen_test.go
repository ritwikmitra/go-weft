package main

import (
	"reflect"
	"testing"
)

func TestParseTemplate(t *testing.T) {
	cases := []struct {
		in, path string
		vars     []pathVar
	}{
		{"/v1/hello", "/v1/hello", nil},
		{"/v1/hello/{name}", "/v1/hello/{name}", []pathVar{{"name", []string{"{name}"}}}},
		{"/v1/{book.id}", "/v1/{book_id}", []pathVar{{"book.id", []string{"{book_id}"}}}},
		{"/v1/{name=shelves/*/books/*}", "/v1/shelves/{name}/books/{name_0}",
			[]pathVar{{"name", []string{"shelves", "{name}", "books", "{name_0}"}}}},
		{"/v1/files/{path=**}", "/v1/files/{path...}", []pathVar{{"path", []string{"{path}"}}}},
		{"/v1/operations:cancel", "/v1/operations:cancel", nil},
	}
	for _, c := range cases {
		path, vars, err := parseTemplate(c.in)
		if err != nil || path != c.path || !reflect.DeepEqual(vars, c.vars) {
			t.Errorf("%s → %q %v %v; want %q %v", c.in, path, vars, err, c.path, c.vars)
		}
	}
	for _, bad := range []string{"v1/x", "/v1/{name}:cancel", "/v1/x{name}", "/v1/{p=**}/more"} {
		if _, _, err := parseTemplate(bad); err == nil {
			t.Errorf("%s: expected error", bad)
		}
	}
}
