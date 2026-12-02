package config

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Map is a config section of named entries that share one struct type,
// such as `dependencies` or `caches`:
//
//	caches:
//	  users:  {l1: {ttl: 10s}}
//	  orders: {}
//
// Each entry starts from T's defaults, so it only lists what it changes.
// An unknown key fails with WEFT1002, and Validate checks every entry like
// the rest of the config (WEFT1004).
type Map[T any] map[string]T

// UnmarshalYAML decodes each entry over T's defaults, rejecting keys T
// does not have.
func (m *Map[T]) UnmarshalYAML(n *yaml.Node) error {
	var raw map[string]yaml.Node
	if err := n.Decode(&raw); err != nil {
		return err
	}
	fields, err := walk(reflect.TypeFor[T]())
	if err != nil {
		return err
	}
	out := make(Map[T], len(raw))
	for name, node := range raw {
		if err := checkKeys(&node, "", fields); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		var v T
		if err := applyDefaults(reflect.ValueOf(&v).Elem(), fields, nil); err != nil {
			return err
		}
		if err := node.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		out[name] = v
	}
	*m = out
	return nil
}

// Get returns the entry called name, or Defaults[T]() when the config has
// no such entry.
func (m Map[T]) Get(name string) T {
	if v, ok := m[name]; ok {
		return v
	}
	return Defaults[T]()
}

// Defaults returns a T, which must be a struct, with every default tag
// applied. It panics if a default tag cannot be parsed: tags are fixed in
// the source, so that is a programming error that every Load of T reports
// too.
func Defaults[T any]() T {
	var v T
	if err := ApplyDefaults(&v); err != nil {
		panic(err)
	}
	return v
}

// Validate checks each entry's required and enum fields and runs its
// Validate methods, naming the entry in every failure.
func (m Map[T]) Validate() error {
	fields, err := walk(reflect.TypeFor[T]())
	if err != nil {
		return err
	}
	var msgs []string
	for _, name := range slices.Sorted(maps.Keys(m)) {
		v := m[name]
		if err := validate(reflect.ValueOf(&v).Elem(), fields); err != nil {
			_, detail, _ := strings.Cut(err.Error(), ":\n")
			msgs = append(msgs, strings.ReplaceAll(name+"."+detail, "\n", "\n"+name+"."))
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(msgs, "\n"))
}

// checkKeys returns a WEFT1002 error for the first key in the mapping n
// (at key prefix) that is neither a field nor a parent of one.
func checkKeys(n *yaml.Node, prefix string, fields []field) error {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if prefix != "" {
			key = prefix + "." + key
		}
		switch {
		case slices.ContainsFunc(fields, func(f field) bool { return f.Key == key }):
		case slices.ContainsFunc(fields, func(f field) bool { return strings.HasPrefix(f.Key, key+".") }):
			if err := checkKeys(n.Content[i+1], key, fields); err != nil {
				return err
			}
		default:
			return fmt.Errorf("line %d: unknown key %q (WEFT1002); valid keys: %s",
				n.Content[i].Line, key, strings.Join(fieldKeys(fields), ", "))
		}
	}
	return nil
}

// fieldKeys returns the dotted key of every field.
func fieldKeys(fields []field) []string {
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	return keys
}
