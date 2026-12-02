package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// loadFile decodes the YAML file, if one was given, over root and marks
// the keys it sets. A missing optional file is skipped; a missing required
// one is WEFT1001, an unknown key WEFT1002 and a bad value WEFT1003.
func (l *loader) loadFile(root reflect.Value, fields []field) error {
	if l.file == "" {
		return nil
	}
	b, err := os.ReadFile(l.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !l.fileRequired {
			return nil
		}
		return fmt.Errorf("config: %w (WEFT1001)", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(root.Addr().Interface()); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		code := "WEFT1003"
		if strings.Contains(err.Error(), "not found in type") {
			code = "WEFT1002"
		}
		return fmt.Errorf("config: %s: %w (%s)", l.file, err, code)
	}
	var node yaml.Node
	if err := yaml.Unmarshal(b, &node); err == nil && len(node.Content) > 0 {
		markFileKeys(node.Content[0], "", fields, l.sources, SourceFile+" "+l.file)
	}
	return nil
}

// markFileKeys records src as the source of every config key that the YAML
// mapping n (at key prefix) sets.
func markFileKeys(n *yaml.Node, prefix string, fields []field, sources map[string]string, src string) {
	if n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if prefix != "" {
			key = prefix + "." + key
		}
		if findField(fields, key) != nil {
			sources[key] = src
			continue
		}
		markFileKeys(n.Content[i+1], key, fields, sources, src)
	}
}

// applyEnv sets each field whose environment variable is set.
func (l *loader) applyEnv(root reflect.Value, fields []field) error {
	for _, f := range fields {
		name := envName(l.envPrefix, f)
		v, ok := os.LookupEnv(name)
		if !ok {
			continue
		}
		if err := setString(f.value(root), v); err != nil {
			return fmt.Errorf("config: env %s: %w (WEFT1003)", name, err)
		}
		l.sources[f.Key] = SourceEnv + " " + name
	}
	return nil
}

// applySets applies each --set KEY=VALUE in order. A malformed pair or bad
// value is WEFT1003, an unknown key WEFT1002.
func (l *loader) applySets(root reflect.Value, fields []field) error {
	for _, kv := range l.sets {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("config: --set %q: want KEY=VALUE (WEFT1003)", kv)
		}
		f := findField(fields, k)
		if f == nil {
			return fmt.Errorf("config: --set: unknown key %q (WEFT1002)", k)
		}
		if err := setString(f.value(root), v); err != nil {
			return fmt.Errorf("config: --set %s: %w (WEFT1003)", k, err)
		}
		l.sources[k] = SourceFlag
	}
	return nil
}

func envName(prefix string, f field) string {
	if f.Env != "" {
		return f.Env
	}
	name := strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(f.Key))
	if prefix == "" {
		return name
	}
	return prefix + "_" + name
}

func findField(fields []field, key string) *field {
	for i := range fields {
		if fields[i].Key == key {
			return &fields[i]
		}
	}
	return nil
}
