package admin

import (
	"net/http/httptest"
	"testing"

	"github.com/ritwikmitra/go-weft/health"
)

func TestOpenAPI(t *testing.T) {
	s := NewServer(Config{}, health.New(), nil)
	s.OpenAPI(`{"openapi":"3.1.0"}`)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/openapi.json", nil))
	if rec.Code != 200 || rec.Body.String() != `{"openapi":"3.1.0"}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("GET /openapi.json = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}

func TestHealthEndpoints(t *testing.T) {
	s := NewServer(Config{}, health.New(), nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/livez", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /livez = %d", rec.Code)
	}
}
