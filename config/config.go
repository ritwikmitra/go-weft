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
//	secret:"true"        a credential: printed redacted (passwords in URLs, whole tokens)
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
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

// loader is the state of one Load call: its options, what the arguments
// asked for, and the source of each key set so far.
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
//
// Printed values of fields tagged secret:"true" are redacted. The mode
// effective-secrets prints them as loaded, for tools that need them (weft
// dev pointing a service at Toxiproxy); it is not for showing to people
// or agents.
func Args(args []string) Option { return func(l *loader) { l.args = args } }

// Output sets where --print-config writes (default os.Stdout).
func Output(w io.Writer) Option { return func(l *loader) { l.out = w } }

// Load fills dst, which must be a pointer to a struct, from each layer in
// turn: defaults, the YAML file, environment variables, then --set flags
// from Args. It then checks required and enum fields and runs every
// Validator. With --print-config it writes the defaults, the schema or the
// effective config to Output and returns ErrExit.
//
// Errors carry a WEFTxxxx code: an unreadable file (WEFT1001), an unknown
// key (WEFT1002), a bad value or argument (WEFT1003), or failed validation
// (WEFT1004).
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
	case "", "effective", "effective-secrets":
	case "defaults":
		return l.emit(defaultsYAML(root.Type(), fields, l.envPrefix))
	case "schema":
		return l.emit(Schema(dst))
	default:
		return fmt.Errorf("config: unknown --print-config mode %q, want defaults|effective|effective-secrets|schema (WEFT1003)", l.print)
	}
	if err := l.fill(root, fields); err != nil {
		return err
	}
	if err := validate(root, fields); err != nil {
		return err
	}
	switch l.print {
	case "effective":
		return l.emit(printYAML(root, fields, comments{sources: l.sources}))
	case "effective-secrets":
		return l.emit(printYAML(root, revealed(fields), comments{sources: l.sources}))
	}
	return nil
}

// fill applies every layer to root in order, recording each key's source.
func (l *loader) fill(root reflect.Value, fields []field) error {
	if err := applyDefaults(root, fields, l.sources); err != nil {
		return err
	}
	if err := l.loadFile(root, fields); err != nil {
		return err
	}
	if err := l.applyEnv(root, fields); err != nil {
		return err
	}
	return l.applySets(root, fields)
}

// defaultsYAML renders a value of type t holding only its defaults.
func defaultsYAML(t reflect.Type, fields []field, envPrefix string) ([]byte, error) {
	fresh := reflect.New(t)
	if err := ApplyDefaults(fresh.Interface()); err != nil {
		return nil, err
	}
	return printYAML(fresh.Elem(), fields, comments{envPrefix: envPrefix})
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

// applyDefaults sets each field with a default tag, recording the source
// in sources when it is not nil.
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

// emit writes the output of a --print-config mode and returns ErrExit, or
// the error that producing it returned.
func (l *loader) emit(b []byte, err error) error {
	if err != nil {
		return err
	}
	if _, err := l.out.Write(b); err != nil {
		return err
	}
	return ErrExit
}

// structValue returns the struct dst points to.
func structValue(dst any) (reflect.Value, error) {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("config: dst must be a non-nil pointer to a struct, got %T", dst)
	}
	return v.Elem(), nil
}
