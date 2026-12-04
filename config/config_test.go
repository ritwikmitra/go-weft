package config_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft/config"
)

type httpConf struct {
	Addr    string        `yaml:"addr" default:":8080" doc:"Listen address."`
	Timeout time.Duration `yaml:"timeout" default:"5s"`
	MaxBody config.Bytes  `yaml:"max_body" default:"4MiB"`
}

type testConf struct {
	Name   string   `yaml:"name" required:"true"`
	Level  string   `yaml:"level" default:"info" enum:"debug,info,warn,error"`
	Tags   []string `yaml:"tags" default:"a,b"`
	Ratio  float64  `yaml:"ratio" default:"0.1"`
	HTTP   httpConf `yaml:"http"`
	Secret string   `yaml:"secret" env:"MY_SECRET"`
}

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "service.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLayers(t *testing.T) {
	p := write(t, "name: orders\nhttp:\n  timeout: 2s\n  max_body: 1MiB\n")
	t.Setenv("WEFT_HTTP_ADDR", ":9000")
	t.Setenv("MY_SECRET", "s3cr3t")
	var c testConf
	err := config.Load(&c, config.File(p), config.Args([]string{"--set", "level=debug", "--set=ratio=0.5"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "orders" || c.HTTP.Timeout != 2*time.Second || c.HTTP.MaxBody != config.MiB {
		t.Errorf("file layer not applied: %+v", c)
	}
	if c.HTTP.Addr != ":9000" || c.Secret != "s3cr3t" {
		t.Errorf("env layer not applied: %+v", c)
	}
	if c.Level != "debug" || c.Ratio != 0.5 {
		t.Errorf("flag layer not applied: %+v", c)
	}
	if strings.Join(c.Tags, ",") != "a,b" {
		t.Errorf("default not applied: %v", c.Tags)
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	p := write(t, "name: x\nhttp:\n  adr: :1\n")
	var c testConf
	err := config.Load(&c, config.File(p))
	if err == nil || !strings.Contains(err.Error(), "WEFT1002") {
		t.Fatalf("err = %v, want WEFT1002", err)
	}
	err = config.Load(&c, config.Args([]string{"--set", "nope=1"}))
	if err == nil || !strings.Contains(err.Error(), "WEFT1002") {
		t.Fatalf("err = %v, want WEFT1002", err)
	}
}

func TestValidation(t *testing.T) {
	var c testConf
	err := config.Load(&c, config.Args([]string{"--set", "level=loud"}))
	if err == nil || !strings.Contains(err.Error(), "WEFT1004") ||
		!strings.Contains(err.Error(), "name is required") || !strings.Contains(err.Error(), "level") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadValue(t *testing.T) {
	var c testConf
	err := config.Load(&c, config.Args([]string{"--set", "http.timeout=5"}))
	if err == nil || !strings.Contains(err.Error(), "WEFT1003") {
		t.Fatalf("err = %v, want WEFT1003", err)
	}
}

func TestPrintModes(t *testing.T) {
	var out bytes.Buffer
	var c testConf
	err := config.Load(&c, config.Args([]string{"--print-config", "defaults"}), config.Output(&out))
	if !errors.Is(err, config.ErrExit) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"addr: :8080", "env WEFT_HTTP_ADDR", "# Listen address.", "max_body: 4MiB", "timeout: 5s",
		"tags: # env WEFT_TAGS\n", "ratio: 0.1 # env WEFT_RATIO\n", "http:\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("defaults output missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	t.Setenv("WEFT_LEVEL", "warn")
	err = config.Load(&c, config.Args([]string{"--set", "name=x", "--print-config=effective"}), config.Output(&out))
	if !errors.Is(err, config.ErrExit) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"from flag", "from env WEFT_LEVEL", "from default"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("effective output missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	err = config.Load(&c, config.Args([]string{"--print-config", "schema"}), config.Output(&out))
	if !errors.Is(err, config.ErrExit) {
		t.Fatalf("err = %v", err)
	}
	var s map[string]any
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	props := s["properties"].(map[string]any)
	if props["ratio"].(map[string]any)["default"] != 0.1 {
		t.Errorf("schema default for ratio = %v", props["ratio"])
	}
	if props["http"].(map[string]any)["additionalProperties"] != false {
		t.Errorf("nested object should reject unknown keys")
	}
}

func TestBytes(t *testing.T) {
	for in, want := range map[string]config.Bytes{"512": 512, "64KiB": 64 << 10, "4MiB": 4 << 20, "1 GiB": 1 << 30, "2MB": 2 << 20} {
		var b config.Bytes
		if err := b.UnmarshalText([]byte(in)); err != nil || b != want {
			t.Errorf("%q → %d, %v; want %d", in, b, err, want)
		}
	}
	var b config.Bytes
	if err := b.UnmarshalText([]byte("lots")); err == nil {
		t.Error("expected error for invalid size")
	}
}

func TestOptionalFileMissing(t *testing.T) {
	var c testConf
	if err := config.Load(&c, config.OptionalFile("/nope/service.yaml"), config.Args([]string{"--set", "name=x"})); err != nil {
		t.Fatal(err)
	}
	if err := config.Load(&c, config.File("/nope/service.yaml")); err == nil || !strings.Contains(err.Error(), "WEFT1001") {
		t.Fatalf("err = %v, want WEFT1001", err)
	}
}
