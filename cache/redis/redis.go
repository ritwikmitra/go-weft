// Package redis is the shared (L2) tier of weft/cache on Redis or Valkey,
// with go-redis v9. It also grants the load lease and broadcasts
// invalidations over Redis pub/sub.
//
//	rdb, err := redis.Connect(ctx, cfg.Redis)
//	users, err := cache.New("users", c, cache.Options[UserID, *User]{
//		Source: q.GetUser, L1: otter.New[*User](c.L1.MaxEntries),
//		L2: rdb, Broadcast: rdb,
//	})
package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Config is the `redis` section of service.yaml.
type Config struct {
	URL string `yaml:"url" default:"redis://localhost:6379/0" secret:"true" doc:"redis:// or rediss:// URL with optional user, password and database; prefer WEFT_REDIS_URL from a secret."`
}

// Client is a cache.L2, cache.Leaser and cache.Broadcaster on Redis.
type Client struct{ rdb goredis.UniversalClient }

// Connect opens a client for cfg.URL and pings it (WEFT1805).
func Connect(ctx context.Context, cfg Config) (*Client, error) {
	opts, err := goredis.ParseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("redis: url: %w (WEFT1805)", err)
	}
	// Honour context deadlines (cache.Config.L2Timeout) instead of only
	// the client's read and write timeouts.
	opts.ContextTimeoutEnabled = true
	c := New(goredis.NewClient(opts))
	if err := c.Check(ctx); err != nil {
		_ = c.rdb.Close()
		return nil, fmt.Errorf("redis: %s did not answer: %w (WEFT1805)", opts.Addr, err)
	}
	return c, nil
}

// New wraps an existing client, for example a cluster or failover client.
// Enable its ContextTimeoutEnabled option, or cache.Config.L2Timeout cannot
// cut a slow call short.
func New(rdb goredis.UniversalClient) *Client { return &Client{rdb: rdb} }

// Unwrap returns the go-redis client.
func (c *Client) Unwrap() goredis.UniversalClient { return c.rdb }

// Check pings Redis; add it to the health checker for readiness.
func (c *Client) Check(ctx context.Context) error { return c.rdb.Ping(ctx).Err() }

// Close closes the client.
func (c *Client) Close() error { return c.rdb.Close() }

// Get returns the value of key; a missing key is (nil, false, nil).
func (c *Client) Get(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// Set stores value for key, expiring after ttl.
func (c *Client) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return c.rdb.Set(ctx, key, value, ttl).Err()
}

// Delete removes key.
func (c *Client) Delete(ctx context.Context, key string) error { return c.rdb.Del(ctx, key).Err() }

// TryLease sets key to a random token for ttl if it does not exist
// (SET NX PX).
func (c *Client) TryLease(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	ok, err := c.rdb.SetNX(ctx, key, token, ttl).Result()
	return token, ok, err
}

// release deletes a lease only while it still holds the caller's token.
var release = goredis.NewScript(`if redis.call("GET", KEYS[1]) == ARGV[1] then return redis.call("DEL", KEYS[1]) end return 0`)

// ReleaseLease deletes key if it still holds token (compare and delete in
// Lua), so an expired lease taken over by another replica is left alone.
func (c *Client) ReleaseLease(ctx context.Context, key, token string) error {
	return release.Run(ctx, c.rdb, []string{key}, token).Err()
}
