// Package rueidis is the shared (L2) tier of weft/cache on Redis or Valkey,
// with rueidis and server-assisted client-side caching: a value read from
// Redis stays in this process's memory, and Redis tells the client when
// the key changes (RESP3 client tracking). It also grants the load lease
// and broadcasts over Redis pub/sub.
//
// Client-side caching does what an L1 and a Broadcaster do for values in
// Redis, so a cache can use rueidis alone:
//
//	rc, err := rueidis.Connect(ctx, cfg.Redis)
//	users, err := cache.New("users", c, cache.Options[UserID, *User]{Source: q.GetUser, L2: rc})
//
// An otter L1 in front still saves decoding each read; keep a Broadcaster
// then (rc is one), because Redis tracks its own values, not the L1's. A
// replica that re-reads a key in the milliseconds before Redis invalidates
// its local copy can put the old value in its L1, for at most l1.ttl.
package rueidis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/redis/rueidis"

	"github.com/ritwikmitra/go-weft/config"
)

// Config is the `redis` section of service.yaml for this tier.
type Config struct {
	URL             string        `yaml:"url" default:"redis://localhost:6379/0" secret:"true" doc:"redis:// or rediss:// URL with optional user, password and database; prefer WEFT_REDIS_URL from a secret."`
	ClientCacheTTL  time.Duration `yaml:"client_cache_ttl" default:"1m" doc:"Longest time a value read from Redis is served from this process's memory; Redis invalidates it as soon as the key changes. 0 turns client-side caching off."`
	ClientCacheSize config.Bytes  `yaml:"client_cache_size" default:"128MiB" doc:"Memory for client-side caching, per connection to each Redis node."`
}

// Client is a cache.L2, cache.Leaser and cache.Broadcaster on Redis.
type Client struct {
	c   rueidis.Client
	ttl time.Duration // client-side cache TTL; 0 means off
}

// Connect opens a client for cfg and pings Redis (WEFT1805). Client-side
// caching needs Redis 6 or Valkey; set client_cache_ttl to 0 for servers
// without RESP3 client tracking.
func Connect(ctx context.Context, cfg Config) (*Client, error) {
	opt, err := rueidis.ParseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("rueidis: url: %w (WEFT1805)", err)
	}
	opt.DisableCache = cfg.ClientCacheTTL <= 0
	opt.CacheSizeEachConn = int(cfg.ClientCacheSize)
	rc, err := rueidis.NewClient(opt)
	if err != nil {
		return nil, fmt.Errorf("rueidis: %v did not answer: %w (WEFT1805)", opt.InitAddress, err)
	}
	c := New(rc, cfg.ClientCacheTTL)
	if err := c.Check(ctx); err != nil {
		rc.Close()
		return nil, fmt.Errorf("rueidis: %v did not answer: %w (WEFT1805)", opt.InitAddress, err)
	}
	return c, nil
}

// New wraps an existing client. Reads are served from client-side cache
// for up to ttl; 0 reads from Redis every time.
func New(rc rueidis.Client, ttl time.Duration) *Client { return &Client{c: rc, ttl: ttl} }

// Unwrap returns the rueidis client.
func (c *Client) Unwrap() rueidis.Client { return c.c }

// Check pings Redis; add it to the health checker for readiness.
func (c *Client) Check(ctx context.Context) error {
	return c.c.Do(ctx, c.c.B().Ping().Build()).Error()
}

// Close closes the client.
func (c *Client) Close() error {
	c.c.Close()
	return nil
}

// Get returns the value of key, from client-side cache when it holds it;
// a missing key is (nil, false, nil). Only values are served from memory:
// a miss remembered there is checked with Redis again, because this
// replica may have just written the key (Redis's invalidation of the
// local copy arrives asynchronously).
func (c *Client) Get(ctx context.Context, key string) ([]byte, bool, error) {
	var res rueidis.RedisResult
	if c.ttl > 0 {
		res = c.c.DoCache(ctx, c.c.B().Get().Key(key).Cache(), c.ttl)
	}
	if c.ttl <= 0 || (res.IsCacheHit() && rueidis.IsRedisNil(res.Error())) {
		res = c.c.Do(ctx, c.c.B().Get().Key(key).Build())
	}
	b, err := res.AsBytes()
	if rueidis.IsRedisNil(err) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// Set stores value for key, expiring after ttl.
// It returns once this client's local copy of key, if any, holds value.
func (c *Client) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := c.c.Do(ctx, c.c.B().Set().Key(key).Value(rueidis.BinaryString(value)).Px(ttl).Build()).Error(); err != nil {
		return err
	}
	c.settle(ctx, key, value)
	return nil
}

// Delete removes key; Redis drops it from every client's local cache. It
// returns once this client's local copy is gone.
func (c *Client) Delete(ctx context.Context, key string) error {
	if err := c.c.Do(ctx, c.c.B().Del().Key(key).Build()).Error(); err != nil {
		return err
	}
	c.settle(ctx, key, nil)
	return nil
}

// settleWait bounds how long a write waits for Redis to invalidate this
// client's local copy of the key.
const settleWait = 50 * time.Millisecond

// settle waits until this client's local copy of key matches its own
// write (want; nil after a delete), or until settleWait passes. Redis
// invalidates local copies asynchronously, sometimes after the write's
// reply, and a cache that re-read the key in between would keep the old
// value in its L1 until l1.ttl.
func (c *Client) settle(ctx context.Context, key string, want []byte) {
	if c.ttl <= 0 {
		return
	}
	deadline := time.Now().Add(settleWait)
	for time.Now().Before(deadline) {
		res := c.c.DoCache(ctx, c.c.B().Get().Key(key).Cache(), c.ttl)
		got, err := res.AsBytes()
		if !res.IsCacheHit() || (want == nil && rueidis.IsRedisNil(err)) || (want != nil && string(got) == string(want)) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// TryLease sets key to a random token for ttl if it does not exist
// (SET NX PX).
func (c *Client) TryLease(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	err := c.c.Do(ctx, c.c.B().Set().Key(key).Value(token).Nx().Px(ttl).Build()).Error()
	if rueidis.IsRedisNil(err) {
		return token, false, nil
	}
	return token, err == nil, err
}

// release deletes a lease only while it still holds the caller's token.
var release = rueidis.NewLuaScript(`if redis.call("GET", KEYS[1]) == ARGV[1] then return redis.call("DEL", KEYS[1]) end return 0`)

// ReleaseLease deletes key if it still holds token (compare and delete in
// Lua), so an expired lease taken over by another replica is left alone.
func (c *Client) ReleaseLease(ctx context.Context, key, token string) error {
	return release.Exec(ctx, c.c, []string{key}, []string{token}).Error()
}
