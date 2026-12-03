package redisrate

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/authn"
	"github.com/ritwikmitra/go-weft/transport"
)

// call is the Transporter of a fake request.
type call struct {
	op           string
	req, replies http.Header
}

func (c call) Kind() transport.Kind            { return transport.KindHTTP }
func (c call) Operation() string               { return c.op }
func (c call) RequestHeader() transport.Header { return c.req }
func (c call) ReplyHeader() transport.Header   { return c.replies }

func request(op, subject string) (context.Context, call) {
	c := call{op: op, req: http.Header{}, replies: http.Header{}}
	ctx := transport.NewServerContext(context.Background(), c)
	if subject != "" {
		ctx = authn.NewContext(ctx, authn.Principal{Subject: subject})
	}
	return ctx, c
}

func ok(context.Context, any) (any, error) { return "ok", nil }

// testRedis returns a client on database 3 of WEFT_TEST_REDIS_URL, emptied
// first, or skips the test.
func testRedis(t *testing.T) *goredis.Client {
	url := os.Getenv("WEFT_TEST_REDIS_URL")
	if url == "" {
		t.Skip("WEFT_TEST_REDIS_URL not set")
	}
	opts, err := goredis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	opts.DB = 3
	rdb := goredis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.FlushDB(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	return rdb
}

func testConfig() Config {
	return Config{Rate: 2, Period: time.Minute, Burst: 2, Prefix: "test:", Timeout: time.Second, FailOpen: true}
}

func TestLimitPerSubject(t *testing.T) {
	h := New(testRedis(t), testConfig()).Middleware(BySubject)(ok)
	for i := range 2 {
		ctx, _ := request("/o.v1.Orders/Get", "alice")
		if _, err := h(ctx, nil); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	ctx, c := request("/o.v1.Orders/Get", "alice")
	_, err := h(ctx, nil)
	var werr *weft.Error
	if !errors.As(err, &werr) || werr.Code != weft.CodeResourceExhausted || werr.Metadata["retry_after_ms"] == "" {
		t.Fatalf("third request: %v, want RESOURCE_EXHAUSTED", err)
	}
	if c.replies.Get("Retry-After") == "" {
		t.Fatal("no Retry-After header")
	}
	if ctx, _ := request("/o.v1.Orders/Get", "bob"); func() error { _, err := h(ctx, nil); return err }() != nil {
		t.Fatal("bob was limited by alice's requests")
	}
}

func TestPerOperation(t *testing.T) {
	h := New(testRedis(t), testConfig()).Middleware(PerOperation(BySubject))(ok)
	for _, op := range []string{"/a", "/a", "/b", "/b"} {
		ctx, _ := request(op, "alice")
		if _, err := h(ctx, nil); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
}

func TestAnonymousIsNotLimited(t *testing.T) {
	cfg := testConfig()
	cfg.FailOpen = false
	h := New(goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"}), cfg).Middleware(BySubject)(ok)
	ctx, _ := request("/a", "")
	if _, err := h(ctx, nil); err != nil {
		t.Fatalf("anonymous request: %v", err)
	}
}

func TestRedisDown(t *testing.T) {
	down := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	t.Cleanup(func() { _ = down.Close() })
	cfg := testConfig()
	ctx, _ := request("/a", "alice")
	if _, err := New(down, cfg).Middleware(BySubject)(ok)(ctx, nil); err != nil {
		t.Fatalf("fail_open: %v", err)
	}
	cfg.FailOpen = false
	_, err := New(down, cfg).Middleware(BySubject)(ok)(ctx, nil)
	var werr *weft.Error
	if !errors.As(err, &werr) || werr.Code != weft.CodeUnavailable {
		t.Fatalf("fail closed: %v, want UNAVAILABLE", err)
	}
}

func TestByHeader(t *testing.T) {
	ctx, c := request("/a", "")
	if _, limited := ByHeader("X-Api-Key")(ctx, nil); limited {
		t.Fatal("a request without the header was given a key")
	}
	c.req.Set("X-Api-Key", "k1")
	if key, limited := ByHeader("X-Api-Key")(ctx, nil); !limited || key != "header:X-Api-Key:k1" {
		t.Fatalf("key = %q, %v", key, limited)
	}
}
