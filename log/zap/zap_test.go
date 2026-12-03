package zap_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/slogtest"

	"github.com/ritwikmitra/go-weft"
	weftzap "github.com/ritwikmitra/go-weft/log/zap"
)

// lines parses JSON lines.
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
		out = append(out, m)
	}
	return out
}

func TestSlogHandlerRules(t *testing.T) {
	var buf *bytes.Buffer
	slogtest.Run(t, func(t *testing.T) slog.Handler {
		if strings.Contains(t.Name(), "zero-time") {
			t.Skip("zap always writes a time")
		}
		buf = &bytes.Buffer{}
		return weftzap.NewLogger(weft.LogConfig{Level: "debug"}, buf).Handler()
	}, func(t *testing.T) map[string]any {
		got := lines(t, buf)
		if len(got) != 1 {
			t.Fatalf("%d lines: %s", len(got), buf)
		}
		return got[0]
	})
}

func TestNewLoggerMatchesWeftFields(t *testing.T) {
	var buf bytes.Buffer
	log := weftzap.NewLogger(weft.LogConfig{Level: "warn"}, &buf)
	log.Info("dropped")
	log.With("service", "orders").WithGroup("req").Error("failed", "err", errors.New("boom"), "ms", 900)
	got := lines(t, &buf)
	if len(got) != 1 {
		t.Fatalf("got %d lines, want only the error: %s", len(got), buf.String())
	}
	req, _ := got[0]["req"].(map[string]any)
	if got[0]["level"] != "ERROR" || got[0]["msg"] != "failed" || got[0]["service"] != "orders" || req["err"] != "boom" {
		t.Fatalf("line = %v", got[0])
	}
}

func TestUnwrapSharesFields(t *testing.T) {
	var buf bytes.Buffer
	h := weftzap.NewLogger(weft.LogConfig{}, &buf).With("service", "orders").Handler()
	h.(*weftzap.Handler).Unwrap().Info("native")
	if got := lines(t, &buf); len(got) != 1 || got[0]["service"] != "orders" {
		t.Fatalf("native logger lost the fields: %s", buf.String())
	}
}
