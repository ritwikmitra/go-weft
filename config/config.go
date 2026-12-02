// Package config loads a service's configuration upfront, in layers:
//
//	struct-tag defaults → YAML file → environment variables → --set flags
//
// Every key has a default, so a service runs with no file at all. The layer
// that set each key is recorded and can be printed, and a JSON Schema can be
// generated for editors and agents.
//
// Struct tags:
//
//	yaml:"addr"          key name (snake_case of the field name if absent)
//	default:":8080"      default value, parsed like an environment variable
//	doc:"..."            description, shown in printed config and the schema
//	enum:"json,text"     allowed values
//	required:"true"      must be non-zero after loading
//	env:"PORT"           exact environment variable name, overriding the prefix rule
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ErrExit is returned by Load after it has printed config because of
// --print-config. The caller should exit with status 0.
var ErrExit = errors.New("config: printed; exit")

// Validator is implemented by config structs (or nested structs) that check
// their own values after loading.
type Validator interface{ Validate() error }

// Source names where a value came from.
const (
	SourceDefault = "default"
	SourceFile    = "file"
	SourceEnv     = "env"
	SourceFlag    = "flag"
)

type loader struct {
	file         string
	fileRequired bool
	envPrefix    string
	args         []string
	out          io.Writer
	print        string
	sets         []string
	sources      map[string]string
}

// Option configures Load.
type Option func(*loader)

// File loads the YAML file at path. The file must exist.
func File(path string) Option { return func(l *loader) { l.file, l.fileRequired = path, true } }

// OptionalFile loads the YAML file at path if it exists.
func OptionalFile(path string) Option {
	return func(l *loader) { l.file, l.fileRequired = path, false }
}

// EnvPrefix sets the environment variable prefix (default "WEFT"). The key
// transport.http.addr is read from WEFT_TRANSPORT_HTTP_ADDR.
func EnvPrefix(p string) Option { return func(l *loader) { l.envPrefix = p } }

// Args parses command-line arguments:
//
//	-c, --config PATH          YAML file to load (must exist)
//	--set KEY=VALUE            override one key; repeatable
//	--print-config MODE        print defaults | effective | schema, then return ErrExit
func Args(args []string) Option { return func(l *loader) { l.args = args } }

// Output sets where --print-config writes (default os.Stdout).
func Output(w io.Writer) Option { return func(l *loader) { l.out = w } }

// Load fills dst, which must be a pointer to a struct.
func Load(dst any, opts ...Option) error {
	l := &loader{envPrefix: "WEFT", out: os.Stdout, sources: map[string]string{}}
	for _, o := range opts {
		o(l)
	}
	if err := l.parseArgs(); err != nil {
		return err
	}
	root, err := structValue(dst)
	if err != nil {
		return err
	}
	fields, err := walk(root.Type())
	if err != nil {
		return err
	}

	switch l.print {
	case "":
	case "defaults":
		fresh := reflect.New(root.Type())
		if err := ApplyDefaults(fresh.Interface()); err != nil {
			return err
		}
		return l.emit(printYAML(fresh.Elem(), fields, nil, l.envPrefix))
	case "schema":
		b, err := Schema(dst)
		if err != nil {
			return err
		}
		return l.emit(b, nil)
	case "effective":
	default:
		return fmt.Errorf("config: unknown --print-config mode %q, want defaults|effective|schema (WEFT1003)", l.print)
	}

	if err := applyDefaults(root, fields, l.sources); err != nil {
		return err
	}
	if err := l.loadFile(root, fields); err != nil {
		return err
	}
	for _, f := range fields {
		name := envName(l.envPrefix, f)
		if v, ok := os.LookupEnv(name); ok {
			if err := setString(f.value(root), v); err != nil {
				return fmt.Errorf("config: env %s: %w (WEFT1003)", name, err)
			}
			l.sources[f.Key] = SourceEnv + " " + name
		}
	}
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
	if err := validate(root, fields); err != nil {
		return err
	}
	if l.print == "effective" {
		return l.emit(printYAML(root, fields, l.sources, l.envPrefix))
	}
	return nil
}

// ApplyDefaults sets every field that has a default tag. dst must be a
// pointer to a struct.
func ApplyDefaults(dst any) error {
	root, err := structValue(dst)
	if err != nil {
		return err
	}
	fields, err := walk(root.Type())
	if err != nil {
		return err
	}
	return applyDefaults(root, fields, nil)
}

func applyDefaults(root reflect.Value, fields []field, sources map[string]string) error {
	for _, f := range fields {
		if !f.HasDefault {
			continue
		}
		if err := setString(f.value(root), f.Default); err != nil {
			return fmt.Errorf("config: default for %s: %w", f.Key, err)
		}
		if sources != nil {
			sources[f.Key] = SourceDefault
		}
	}
	return nil
}

func (l *loader) parseArgs() error {
	args := l.args
	value := func(i *int, name string) (string, error) {
		a := args[*i]
		if _, v, ok := strings.Cut(a, "="); ok {
			return v, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("config: flag %s needs a value (WEFT1003)", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, _ := strings.Cut(a, "=")
		switch name {
		case "-c", "--config", "-config":
			v, err := value(&i, name)
			if err != nil {
				return err
			}
			l.file, l.fileRequired = v, true
		case "--set", "-set":
			v, err := value(&i, name)
			if err != nil {
				return err
			}
			l.sets = append(l.sets, v)
		case "--print-config", "-print-config":
			v, err := value(&i, name)
			if err != nil {
				return err
			}
			l.print = v
		default:
			return fmt.Errorf("config: unknown argument %q; supported: --config, --set, --print-config (WEFT1003)", a)
		}
	}
	return nil
}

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

func validate(root reflect.Value, fields []field) error {
	var errs []error
	for _, f := range fields {
		v := f.value(root)
		if f.Required && v.IsZero() {
			errs = append(errs, fmt.Errorf("%s is required", f.Key))
		}
		if len(f.Enum) > 0 && v.Kind() == reflect.String && v.String() != "" && !slices.Contains(f.Enum, v.String()) {
			errs = append(errs, fmt.Errorf("%s: %q is not one of %s", f.Key, v.String(), strings.Join(f.Enum, ", ")))
		}
	}
	var visit func(v reflect.Value)
	visit = func(v reflect.Value) {
		if v.CanAddr() {
			if val, ok := v.Addr().Interface().(Validator); ok {
				if err := val.Validate(); err != nil {
					errs = append(errs, err)
				}
			}
		}
		if v.Kind() != reflect.Struct || isLeafType(v.Type()) {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				visit(v.Field(i))
			}
		}
	}
	visit(root)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("config: validation failed (WEFT1004):\n%w", err)
	}
	return nil
}

func (l *loader) emit(b []byte, err error) error {
	if err != nil {
		return err
	}
	if _, err := l.out.Write(b); err != nil {
		return err
	}
	return ErrExit
}

func structValue(dst any) (reflect.Value, error) {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("config: dst must be a non-nil pointer to a struct, got %T", dst)
	}
	return v.Elem(), nil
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
