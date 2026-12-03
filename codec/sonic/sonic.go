// Package sonic encodes non-proto JSON with bytedance/sonic, which uses
// JIT-compiled encoders on amd64 and arm64 and falls back to
// encoding/json elsewhere. Proto messages keep using protojson.
//
// As a cache codec (the L2 bytes stay readable by cache.JSON, so replicas
// can switch one at a time):
//
//	cache.Options[UserID, *User]{Source: q.GetUser, L2: rdb, Codec: sonic.JSON[*User]{}}
//
// For hand-written HTTP routes:
//
//	srv.Register(whttp.Route{Method: "POST", Path: "/v1/search", Operation: "search",
//		Decode: sonic.Decode[SearchRequest], Handler: search, Encode: sonic.Encode})
package sonic

import (
	"net/http"

	"github.com/bytedance/sonic"
)

// api is sonic's fastest configuration: no HTML escaping and map keys in
// iteration order. Its output is valid JSON that encoding/json decodes.
var api = sonic.ConfigDefault

// JSON is a cache.Codec for V.
type JSON[V any] struct{}

// Marshal encodes v.
func (JSON[V]) Marshal(v V) ([]byte, error) { return api.Marshal(v) }

// Unmarshal decodes b into a new V.
func (JSON[V]) Unmarshal(b []byte) (V, error) {
	var v V
	err := api.Unmarshal(b, &v)
	return v, err
}

// Decode reads the request body as JSON into a new T, for the Decode field
// of a weft/transport/http Route. The server has already limited the body
// to transport.http.max_body.
func Decode[T any](r *http.Request) (any, error) {
	v := new(T)
	if err := api.NewDecoder(r.Body).Decode(v); err != nil {
		return nil, err
	}
	return v, nil
}

// Encode writes v as JSON, for the Encode field of a weft/transport/http
// Route.
func Encode(w http.ResponseWriter, _ *http.Request, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return api.NewEncoder(w).Encode(v)
}
