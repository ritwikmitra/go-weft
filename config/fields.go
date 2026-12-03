package config

import (
	"encoding"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// field is one leaf key of a config struct.
type field struct {
	Key        string
	Index      []int
	Type       reflect.Type
	Default    string
	HasDefault bool
	Doc        string
	Enum       []string
	Required   bool
	Secret     bool // printed redacted (secret:"true")
	Env        string
}

func (f field) value(root reflect.Value) reflect.Value { return root.FieldByIndex(f.Index) }

var (
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
	durationType    = reflect.TypeFor[time.Duration]()
)

// isLeafType reports whether t is set as a single value rather than walked.
func isLeafType(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return true
	}
	return reflect.PointerTo(t).Implements(textUnmarshaler)
}

// walk lists every leaf key of the struct type t in declaration order.
func walk(t reflect.Type) ([]field, error) {
	var out []field
	var rec func(t reflect.Type, prefix string, index []int) error
	rec = func(t reflect.Type, prefix string, index []int) error {
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			name, inline := yamlName(sf)
			if name == "-" {
				continue
			}
			idx := append(append([]int(nil), index...), i)
			key := name
			if prefix != "" {
				key = prefix + "." + name
			}
			if sf.Type.Kind() == reflect.Pointer {
				return fmt.Errorf("config: %s: pointer fields are not supported; use a value type", key)
			}
			if !isLeafType(sf.Type) {
				p := key
				if inline {
					p = prefix
				}
				if err := rec(sf.Type, p, idx); err != nil {
					return err
				}
				continue
			}
			f := field{Key: key, Index: idx, Type: sf.Type, Doc: sf.Tag.Get("doc"), Env: sf.Tag.Get("env")}
			f.Default, f.HasDefault = sf.Tag.Lookup("default")
			if e := sf.Tag.Get("enum"); e != "" {
				f.Enum = strings.Split(e, ",")
			}
			f.Required = sf.Tag.Get("required") == "true"
			f.Secret = sf.Tag.Get("secret") == "true"
			out = append(out, f)
		}
		return nil
	}
	if err := rec(t, "", nil); err != nil {
		return nil, err
	}
	return out, nil
}

func yamlName(sf reflect.StructField) (name string, inline bool) {
	tag := sf.Tag.Get("yaml")
	name, opts, _ := strings.Cut(tag, ",")
	if strings.Contains(opts, "inline") {
		return "", true
	}
	if name == "" {
		name = snake(sf.Name)
	}
	return name, false
}

func snake(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i, c := range r {
		if unicode.IsUpper(c) {
			if i > 0 && (unicode.IsLower(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(c))
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// setString parses s into v using the same rules for defaults, environment
// variables and --set flags.
func setString(v reflect.Value, s string) error {
	if v.CanAddr() {
		if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return u.UnmarshalText([]byte(s))
		}
	}
	switch {
	case v.Type() == durationType:
		d, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		v.SetInt(int64(d))
		return nil
	case v.Kind() == reflect.String:
		v.SetString(s)
		return nil
	case v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.String && !strings.HasPrefix(strings.TrimSpace(s), "["):
		if strings.TrimSpace(s) == "" {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
			return nil
		}
		parts := strings.Split(s, ",")
		sl := reflect.MakeSlice(v.Type(), len(parts), len(parts))
		for i, p := range parts {
			sl.Index(i).SetString(strings.TrimSpace(p))
		}
		v.Set(sl)
		return nil
	}
	// Numbers, bools, lists and maps: parse as a YAML value.
	ptr := reflect.New(v.Type())
	if err := yaml.Unmarshal([]byte(s), ptr.Interface()); err != nil {
		return fmt.Errorf("cannot parse %q as %s: %w", s, v.Type(), err)
	}
	v.Set(ptr.Elem())
	return nil
}

// Bytes is a size in bytes that reads "512", "64KiB", "4MiB" or "1GiB".
type Bytes int64

// Size units.
const (
	KiB Bytes = 1 << 10
	MiB Bytes = 1 << 20
	GiB Bytes = 1 << 30
)

// UnmarshalText parses a size with an optional KiB/MiB/GiB (or KB/MB/GB,
// treated as binary) suffix.
func (b *Bytes) UnmarshalText(text []byte) error {
	s := strings.TrimSpace(string(text))
	mult := Bytes(1)
	for _, u := range []struct {
		suffix string
		m      Bytes
	}{{"KiB", KiB}, {"MiB", MiB}, {"GiB", GiB}, {"KB", KiB}, {"MB", MiB}, {"GB", GiB}, {"B", 1}} {
		if strings.HasSuffix(s, u.suffix) {
			s, mult = strings.TrimSpace(strings.TrimSuffix(s, u.suffix)), u.m
			break
		}
	}
	var n int64
	if _, err := fmt.Sscan(s, &n); err != nil || n < 0 {
		return fmt.Errorf("invalid size %q, want e.g. 512, 64KiB, 4MiB", string(text))
	}
	*b = Bytes(n) * mult
	return nil
}

// MarshalText writes the size with the largest exact unit.
func (b Bytes) MarshalText() ([]byte, error) {
	switch {
	case b != 0 && b%GiB == 0:
		return fmt.Appendf(nil, "%dGiB", b/GiB), nil
	case b != 0 && b%MiB == 0:
		return fmt.Appendf(nil, "%dMiB", b/MiB), nil
	case b != 0 && b%KiB == 0:
		return fmt.Appendf(nil, "%dKiB", b/KiB), nil
	}
	return fmt.Appendf(nil, "%d", int64(b)), nil
}
