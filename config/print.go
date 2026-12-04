package config

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// comments chooses each printed key's line comment: the layer that set it
// (sources, for the effective config) or else its environment variable.
type comments struct {
	sources   map[string]string
	envPrefix string
}

// revealed returns fields with none marked secret, so they print as is.
func revealed(fields []field) []field {
	out := slices.Clone(fields)
	for i := range out {
		out[i].Secret = false
	}
	return out
}

// printYAML renders the config as YAML. Each key carries its doc as a head
// comment and the line comment c chooses; secret fields are redacted.
func printYAML(root reflect.Value, fields []field, c comments) ([]byte, error) {
	doc := &yaml.Node{Kind: yaml.MappingNode}
	for _, f := range fields {
		parent := doc
		parts := strings.Split(f.Key, ".")
		for _, p := range parts[:len(parts)-1] {
			parent = child(parent, p)
		}
		val := &yaml.Node{}
		v := f.value(root).Interface()
		if s, ok := v.(string); ok && f.Secret {
			v = redact(s)
		}
		if err := val.Encode(v); err != nil {
			return nil, fmt.Errorf("config: encode %s: %w", f.Key, err)
		}
		key := &yaml.Node{Kind: yaml.ScalarNode, Value: parts[len(parts)-1], HeadComment: f.Doc}
		commentLine(key, val, c.lineComment(f))
		parent.Content = append(parent.Content, key, val)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// lineComment is the comment printed after field f: its environment
// variable, or for the effective config the layer that set it.
func (c comments) lineComment(f field) string {
	if c.sources == nil {
		return "env " + envName(c.envPrefix, f)
	}
	if src := c.sources[f.Key]; src != "" {
		return "from " + src
	}
	return "from zero value"
}

// commentLine puts comment on the line of key. A non-empty list or map
// prints as a block below its key, and yaml.v3 drops a block value's line
// comment or prints it after the next key, so it goes on the key; any
// other value prints on the key's line and carries it itself.
func commentLine(key, val *yaml.Node, comment string) {
	if len(val.Content) > 0 {
		key.LineComment = comment
		return
	}
	val.LineComment = comment
}

func child(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	n := &yaml.Node{Kind: yaml.MappingNode}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, n)
	return n
}

// Schema returns a JSON Schema (draft 2020-12) for the config struct, with
// defaults, descriptions and allowed values. Editors use it for completion
// and agents use it to validate a file before running the service.
func Schema(dst any) ([]byte, error) {
	t := reflect.TypeOf(dst)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("config: Schema needs a struct, got %s", t)
	}
	s := objectSchema(t)
	s["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	s["title"] = t.Name()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type schema = map[string]any

func objectSchema(t reflect.Type) schema {
	props := schema{}
	var rec func(t reflect.Type, into schema)
	rec = func(t reflect.Type, into schema) {
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			name, inline := yamlName(sf)
			if name == "-" {
				continue
			}
			if inline {
				rec(sf.Type, into)
				continue
			}
			var s schema
			if isLeafType(sf.Type) {
				s = leafSchema(sf.Type)
				if d, ok := sf.Tag.Lookup("default"); ok {
					s["default"] = defaultJSON(sf.Type, d)
				}
				if e := sf.Tag.Get("enum"); e != "" {
					s["enum"] = strings.Split(e, ",")
				}
			} else {
				s = objectSchema(sf.Type)
			}
			if d := sf.Tag.Get("doc"); d != "" {
				s["description"] = d
			}
			into[name] = s
		}
	}
	rec(t, props)
	return schema{"type": "object", "properties": props, "additionalProperties": false}
}

const durationPattern = `^-?([0-9]+(\.[0-9]*)?(ns|us|µs|ms|s|m|h))+$`

func leafSchema(t reflect.Type) schema {
	switch {
	case t == durationType:
		return schema{"type": "string", "pattern": durationPattern}
	case t == reflect.TypeFor[Bytes]():
		return schema{"type": []string{"integer", "string"}, "pattern": `^[0-9]+ ?(B|KiB|MiB|GiB|KB|MB|GB)?$`}
	case reflect.PointerTo(t).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()):
		return schema{"type": "string"}
	}
	switch t.Kind() {
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return schema{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return schema{"type": "number"}
	case reflect.Slice, reflect.Array:
		return schema{"type": "array", "items": leafOrObject(t.Elem())}
	case reflect.Map:
		return schema{"type": "object", "additionalProperties": leafOrObject(t.Elem())}
	}
	return schema{}
}

func leafOrObject(t reflect.Type) schema {
	if isLeafType(t) {
		return leafSchema(t)
	}
	return objectSchema(t)
}

// defaultJSON converts a default tag to the JSON value the schema expects.
func defaultJSON(t reflect.Type, d string) any {
	if t == durationType || t == reflect.TypeFor[Bytes]() || t.Kind() == reflect.String {
		return d
	}
	v := reflect.New(t).Elem()
	if err := setString(v, d); err != nil {
		return d
	}
	return v.Interface()
}
