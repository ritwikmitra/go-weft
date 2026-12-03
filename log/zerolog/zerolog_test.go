package zerolog_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"testing/slogtest"

	"github.com/rs/zerolog"

	"github.com/ritwikmitra/go-weft"
	weftzerolog "github.com/ritwikmitra/go-weft/log/zerolog"
)

// lines parses JSON lines, renaming zerolog's "message" to slog's "msg".
func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		m := map[string]any{}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		m[slog.MessageKey] = m[zerolog.MessageFieldName]
		delete(m, zerolog.MessageFieldName)
		out = append(out, m)
	}
	return out
}

func TestSlogHandlerRules(t *testing.T) {
	var buf bytes.Buffer
	h := weftzerolog.NewHandler(zerolog.New(&buf).Level(zerolog.DebugLevel))
	if err := slogtest.TestHandler(h, func() []map[string]any { return lines(t, &buf) }); err != nil {
		t.Fatal(err)
	}
}

func TestNewLoggerLevelsAndFields(t *testing.T) {
	var buf bytes.Buffer
	log := weftzerolog.NewLogger(weft.LogConfig{Level: "warn", Format: "json"}, &buf)
	log.Info("dropped")
	log.With("service", "orders").WithGroup("req").Warn("slow", "ms", 900)
	got := lines(t, &buf)
	if len(got) != 1 {
		t.Fatalf("got %d lines, want only the warning: %s", len(got), buf.String())
	}
	req, _ := got[0]["req"].(map[string]any)
	if got[0]["level"] != "warn" || got[0]["service"] != "orders" || req["ms"] != float64(900) {
		t.Fatalf("line = %v", got[0])
	}
}

func TestTextFormat(t *testing.T) {
	var buf bytes.Buffer
	weftzerolog.NewLogger(weft.LogConfig{Level: "info", Format: "text"}, &buf).Info("hello", "user", "alice")
	if out := buf.String(); !strings.Contains(out, "hello") || !strings.Contains(out, "user=") {
		t.Fatalf("console output %q", out)
	}
}
