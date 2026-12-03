package openfga_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfga/go-sdk/client"

	"github.com/ritwikmitra/go-weft/authz"
	"github.com/ritwikmitra/go-weft/authz/openfga"
	"github.com/ritwikmitra/go-weft/config"
)

// fakeFGA answers checks from a set of allowed "user relation object"
// triples and records the last check.
type fakeFGA struct {
	mu      sync.Mutex
	allowed map[string]bool
	last    client.ClientCheckRequest
}

func (f *fakeFGA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TupleKey client.ClientCheckRequest `json:"tuple_key"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = body.TupleKey
	k := body.TupleKey
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"allowed": f.allowed[k.User+" "+k.Relation+" "+k.Object]})
}

// store is a valid store ID (a ULID) for the fake server.
const store = "01HVMMBCMGZNT3SED4Z17ECXCA"

func connect(t *testing.T, url, store string) *openfga.Authorizer {
	t.Helper()
	cfg := config.Defaults[openfga.Config]()
	cfg.URL, cfg.StoreID = url, store
	a, err := openfga.Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDefaultCheck(t *testing.T) {
	fake := &fakeFGA{allowed: map[string]bool{
		"user:alice can_call operation:shop.v1.ShopService/DeleteItem": true,
		"user:* can_call operation:shop.v1.ShopService/ListItems":      true,
	}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	a := connect(t, srv.URL, store)
	cases := []struct {
		sub, op string
		want    bool
	}{
		{"alice", "/shop.v1.ShopService/DeleteItem", true},
		{"bob", "/shop.v1.ShopService/DeleteItem", false},
		{"", "/shop.v1.ShopService/ListItems", true},
	}
	for _, c := range cases {
		if got, err := a.Allow(context.Background(), authz.Request{Subject: c.sub, Operation: c.op}); got != c.want || err != nil {
			t.Errorf("%q %s: %v %v, want %v (sent %+v)", c.sub, c.op, got, err, c.want, fake.last)
		}
	}
}

func TestCustomCheckAndTimeout(t *testing.T) {
	fake := &fakeFGA{allowed: map[string]bool{"user:alice viewer document:42": true}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	type getDoc struct{ ID string }
	a := connect(t, srv.URL, store).WithCheck(func(r authz.Request) client.ClientCheckRequest {
		return client.ClientCheckRequest{User: "user:" + r.Subject, Relation: "viewer", Object: "document:" + r.Message.(*getDoc).ID}
	})
	if ok, err := a.Allow(context.Background(), authz.Request{Subject: "alice", Message: &getDoc{ID: "42"}}); !ok || err != nil {
		t.Fatalf("viewer refused: %v %v", ok, err)
	}
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release) // before Close, which waits for the handler
	start := time.Now()
	if _, err := connect(t, slow.URL, store).Allow(context.Background(), authz.Request{Subject: "alice"}); err == nil || time.Since(start) > time.Second {
		t.Fatalf("slow server: err = %v after %s, want a timeout near 250ms", err, time.Since(start))
	}
}

func TestStoreRequired(t *testing.T) {
	if _, err := openfga.Connect(config.Defaults[openfga.Config]()); err == nil || !strings.Contains(err.Error(), "WEFT2003") {
		t.Fatalf("err = %v", err)
	}
}

// model lets users (or everyone, user:*) call operations.
const model = `{"schema_version":"1.1","type_definitions":[{"type":"user"},{"type":"operation",
"relations":{"can_call":{"this":{}}},
"metadata":{"relations":{"can_call":{"directly_related_user_types":[{"type":"user"},{"type":"user","wildcard":{}}]}}}}]}`

// TestAgainstServer runs against WEFT_TEST_OPENFGA_URL (an OpenFGA server
// the test may create stores on), for example `docker run -p 8080:8080
// openfga/openfga run`.
func TestAgainstServer(t *testing.T) {
	url := os.Getenv("WEFT_TEST_OPENFGA_URL")
	if url == "" {
		t.Skip("WEFT_TEST_OPENFGA_URL not set")
	}
	ctx := context.Background()
	admin, err := client.NewSdkClient(&client.ClientConfiguration{ApiUrl: url})
	if err != nil {
		t.Fatal(err)
	}
	created, err := admin.CreateStore(ctx).Body(client.ClientCreateStoreRequest{Name: "weft-test"}).Execute()
	if err != nil {
		t.Fatal(err)
	}
	a := connect(t, url, created.Id)
	var req client.ClientWriteAuthorizationModelRequest
	if err := json.Unmarshal([]byte(model), &req); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Unwrap().WriteAuthorizationModel(ctx).Body(req).Execute(); err != nil {
		t.Fatal(err)
	}
	tuples := client.ClientWriteTuplesBody{
		{User: "user:alice", Relation: "can_call", Object: "operation:shop.v1.ShopService/DeleteItem"},
		{User: "user:*", Relation: "can_call", Object: "operation:shop.v1.ShopService/ListItems"},
	}
	if _, err := a.Unwrap().WriteTuples(ctx).Body(tuples).Execute(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		sub, op string
		want    bool
	}{
		{"alice", "/shop.v1.ShopService/DeleteItem", true},
		{"bob", "/shop.v1.ShopService/DeleteItem", false},
		{"", "/shop.v1.ShopService/ListItems", true},
		{"bob", "/shop.v1.ShopService/ListItems", true},
	} {
		if got, err := a.Allow(ctx, authz.Request{Subject: c.sub, Operation: c.op}); got != c.want || err != nil {
			t.Errorf("%q %s: %v %v, want %v", c.sub, c.op, got, err, c.want)
		}
	}
}
