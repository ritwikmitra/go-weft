package main

import (
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// parameters lists r's path variables and, unless the whole message is
// the body, the top-level non-message fields the decoder reads from the
// query string.
func parameters(in *protogen.Message, r route) []schema {
	var params []schema
	bound := map[string]bool{}
	for _, pv := range r.pathVars {
		bound[strings.Split(pv.field, ".")[0]] = true
		for _, w := range wildcards(pv.segments) {
			params = append(params, pathParameter(in, pv.field, w))
		}
	}
	if r.body == "*" {
		return params
	}
	for _, fld := range in.Fields {
		name := string(fld.Desc.Name())
		if bound[name] || name == r.body || fld.Desc.Kind() == protoreflect.MessageKind || fld.Desc.IsMap() {
			continue
		}
		params = append(params, schema{"name": fld.Desc.JSONName(), "in": "query", "schema": fieldSchema(fld, seenNone())})
	}
	return params
}

// pathParameter describes wildcard w of the path variable bound to the
// dotted field path: the field's type and comment when the variable is
// the whole field, a string segment otherwise ({name=shelves/*}).
func pathParameter(in *protogen.Message, path, w string) schema {
	p := schema{"name": w, "in": "path", "required": true, "schema": schema{"type": "string"}}
	f := fieldByPath(in, path)
	if f == nil {
		return p
	}
	if c := comment(f.Comments); c != "" {
		p["description"] = c
	}
	if w == strings.ReplaceAll(path, ".", "_") && f.Desc.Kind() != protoreflect.MessageKind {
		p["schema"] = kindSchema(f, seenNone())
	}
	return p
}

// fieldByPath returns the field a dotted path names, or nil.
func fieldByPath(m *protogen.Message, path string) *protogen.Field {
	var found *protogen.Field
	for _, name := range strings.Split(path, ".") {
		if m == nil {
			return nil
		}
		found = nil
		for _, f := range m.Fields {
			if string(f.Desc.Name()) == name {
				found = f
			}
		}
		if found == nil {
			return nil
		}
		m = found.Message
	}
	return found
}

// requestBody is the schema of the body: the whole input for "*", the
// named field's schema, or nil when the route has no body.
func requestBody(in *protogen.Message, body string) schema {
	switch body {
	case "":
		return nil
	case "*":
		return messageSchema(in, seenNone())
	}
	for _, fld := range in.Fields {
		if string(fld.Desc.Name()) == body {
			return fieldSchema(fld, seenNone())
		}
	}
	return nil
}
