package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// schema is a JSON Schema object.
type schema = map[string]any

// inputSchema returns the JSON Schema of m as protojson reads it (JSON
// field names, 64-bit integers as numbers or strings, enums by name), with
// each field's comment as its description. MCP tool arguments are JSON
// objects, so a type protojson writes otherwise (a wrapper such as
// StringValue) is an error.
func inputSchema(m *protogen.Message) (string, error) {
	s := messageSchema(m, map[protoreflect.FullName]bool{})
	if s["type"] != "object" {
		return "", fmt.Errorf("request %s is not a JSON object; use a message with fields", m.Desc.FullName())
	}
	b, err := json.Marshal(s)
	return string(b), err
}

// wellKnown maps well-known types to the JSON protojson uses for them.
var wellKnown = map[protoreflect.FullName]schema{
	"google.protobuf.Timestamp": {"type": "string", "format": "date-time"},
	"google.protobuf.Duration":  {"type": "string", "description": "Seconds with an s suffix, e.g. \"1.5s\"."},
	"google.protobuf.FieldMask": {"type": "string", "description": "Comma-separated field paths."},
	"google.protobuf.Struct":    {"type": "object"},
	"google.protobuf.Value":     {},
	"google.protobuf.ListValue": {"type": "array"},
	"google.protobuf.Any":       {"type": "object"},
	"google.protobuf.Empty":     {"type": "object"},
}

// messageSchema describes m. A message already being described (a
// recursive type) is a plain object, so the schema stays finite.
func messageSchema(m *protogen.Message, seen map[protoreflect.FullName]bool) schema {
	name := m.Desc.FullName()
	if s, ok := wellKnown[name]; ok {
		return s
	}
	if strings.HasPrefix(string(name), "google.protobuf.") && strings.HasSuffix(string(name), "Value") && len(m.Fields) == 1 {
		return kindSchema(m.Fields[0], seen) // wrappers such as StringValue are their bare value
	}
	if seen[name] {
		return schema{"type": "object"}
	}
	seen[name] = true
	defer delete(seen, name)
	props := schema{}
	for _, f := range m.Fields {
		props[f.Desc.JSONName()] = fieldSchema(f, seen)
	}
	return schema{"type": "object", "properties": props}
}

// fieldSchema describes one field, with its comment.
func fieldSchema(f *protogen.Field, seen map[protoreflect.FullName]bool) schema {
	var s schema
	switch {
	case f.Desc.IsMap():
		s = schema{"type": "object", "additionalProperties": kindSchema(f.Message.Fields[1], seen)}
	case f.Desc.IsList():
		s = schema{"type": "array", "items": kindSchema(f, seen)}
	default:
		s = kindSchema(f, seen)
	}
	if c := strings.TrimSpace(string(f.Comments.Leading)); c != "" {
		s = withDescription(s, c)
	}
	return s
}

// kindSchema describes a single value of f's type.
func kindSchema(f *protogen.Field, seen map[protoreflect.FullName]bool) schema {
	switch f.Desc.Kind() {
	case protoreflect.BoolKind:
		return schema{"type": "boolean"}
	case protoreflect.StringKind:
		return schema{"type": "string"}
	case protoreflect.BytesKind:
		return schema{"type": "string", "contentEncoding": "base64"}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind, protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return schema{"type": "integer"}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind, protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return schema{"type": []string{"integer", "string"}}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return schema{"type": "number"}
	case protoreflect.EnumKind:
		var names []string
		for _, v := range f.Enum.Values {
			names = append(names, string(v.Desc.Name()))
		}
		return schema{"type": "string", "enum": names}
	}
	return messageSchema(f.Message, seen)
}

// withDescription returns a copy of s with a description, leaving shared
// schemas (well-known types) unchanged.
func withDescription(s schema, d string) schema {
	out := maps.Clone(s)
	if out == nil {
		out = schema{}
	}
	out["description"] = d
	return out
}
