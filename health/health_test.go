package health_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/ritwikmitra/go-weft/health"
)

func TestReadiness(t *testing.T) {
	h := health.New()
	get := func() int {
		rec := httptest.NewRecorder()
		h.ReadyHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
		return rec.Code
	}
	if get() != 503 {
		t.Fatal("ready before SetReady")
	}
	h.SetReady(true)
	if get() != 200 {
		t.Fatal("not ready after SetReady")
	}
	h.AddCheck("db", func(context.Context) error { return errors.New("down") })
	if get() != 503 {
		t.Fatal("ready with failing check")
	}
}
