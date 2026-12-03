package sonic_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/codec/sonic"
	whttp "github.com/ritwikmitra/go-weft/transport/http"
)

type user struct {
	ID    int64             `json:"id"`
	Name  string            `json:"name"`
	Roles []string          `json:"roles,omitempty"`
	Attrs map[string]string `json:"attrs,omitempty"`
}

func TestCodecInterchangeableWithCacheJSON(t *testing.T) {
	in := &user{ID: 7, Name: "Ada <admin>", Roles: []string{"a"}, Attrs: map[string]string{"k": "v"}}
	b, err := sonic.JSON[*user]{}.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	viaStd, err := cache.JSON[*user]{}.Unmarshal(b)
	if err != nil || viaStd.Name != in.Name || viaStd.Attrs["k"] != "v" {
		t.Fatalf("encoding/json read %+v, %v", viaStd, err)
	}
	std, _ := cache.JSON[*user]{}.Marshal(in)
	viaSonic, err := sonic.JSON[*user]{}.Unmarshal(std)
	if err != nil || viaSonic.ID != 7 || viaSonic.Roles[0] != "a" {
		t.Fatalf("sonic read %+v, %v", viaSonic, err)
	}
}

func TestHTTPRoute(t *testing.T) {
	srv := whttp.NewServer(whttp.Config{})
	srv.Register(whttp.Route{
		Method: "POST", Path: "/v1/users", Operation: "create-user",
		Decode: sonic.Decode[user],
		Handler: func(_ context.Context, req any) (any, error) {
			u := req.(*user)
			u.ID = 42
			return u, nil
		},
		Encode: sonic.Encode,
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/users", strings.NewReader(`{"name":"Ada"}`)))
	body, _ := io.ReadAll(rec.Body)
	var got user
	if err := json.Unmarshal(body, &got); err != nil || got.ID != 42 || got.Name != "Ada" {
		t.Fatalf("%d %s: %v", rec.Code, body, err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/users", strings.NewReader(`{"name":`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body: status %d, want 400", rec.Code)
	}
}

func BenchmarkCodec(b *testing.B) {
	u := &user{ID: 7, Name: "Ada Lovelace", Roles: []string{"admin", "dev"}, Attrs: map[string]string{"team": "core"}}
	for _, c := range []struct {
		name  string
		codec cache.Codec[*user]
	}{{"encoding-json", cache.JSON[*user]{}}, {"sonic", sonic.JSON[*user]{}}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				data, _ := c.codec.Marshal(u)
				_, _ = c.codec.Unmarshal(data)
			}
		})
	}
}
