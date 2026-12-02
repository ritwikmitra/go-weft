// Package natskv is the shared (L2) tier of weft/cache on a NATS
// JetStream key-value bucket, for services that already run NATS and do
// not want Redis. It also grants the load lease. Benchmark it before
// relying on it for hot keys: it is not a dedicated cache.
//
//	d, err := natsps.Connect(ctx, cfg.NATS)
//	kv, err := natskv.New(ctx, d.Unwrap(), cfg.CacheKV)
//	users, err := cache.New("users", c, cache.Options[UserID, *User]{
//		Source: q.GetUser, L2: kv, Broadcast: natsps.NewBroadcaster(d.Conn()),
//	})
//
// Per-key expiry needs nats-server 2.11 or later.
package natskv

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Config is the bucket's settings, e.g. the `cache_kv` section of
// service.yaml.
type Config struct {
	Bucket   string `yaml:"bucket" default:"weft-cache" doc:"Key-value bucket that holds every cache's entries."`
	Storage  string `yaml:"storage" default:"memory" enum:"memory,file" doc:"Keep entries in memory (faster) or on disk (survive a server restart)."`
	Replicas int    `yaml:"replicas" default:"1" doc:"Bucket replicas (3 in production clusters)."`
	MaxBytes int64  `yaml:"max_bytes" default:"-1" doc:"Size limit of the bucket; -1 means unlimited. When full, the oldest entries are dropped."`
}

// Store is a cache.L2 and cache.Leaser on a key-value bucket.
type Store struct {
	js     jetstream.JetStream
	kv     jetstream.KeyValue
	prefix string // subject prefix of the bucket's keys
}

// New creates or updates the bucket and returns a Store on it. It fails
// with WEFT1805 if the bucket cannot be set up (for example when the
// server is older than 2.11).
func New(ctx context.Context, js jetstream.JetStream, cfg Config) (*Store, error) {
	storage := jetstream.MemoryStorage
	if cfg.Storage == "file" {
		storage = jetstream.FileStorage
	}
	kv, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket: cfg.Bucket, Storage: storage, Replicas: cfg.Replicas, MaxBytes: cfg.MaxBytes,
		History: 1, LimitMarkerTTL: time.Minute, // enables per-key TTL
	})
	if err != nil {
		return nil, fmt.Errorf("natskv: bucket %s: %w (WEFT1805)", cfg.Bucket, err)
	}
	return &Store{js: js, kv: kv, prefix: "$KV." + cfg.Bucket + "."}, nil
}

// Unwrap returns the key-value bucket.
func (s *Store) Unwrap() jetstream.KeyValue { return s.kv }

// encode maps any cache key to the characters NATS keys allow.
func encode(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

// Get returns the value of key; a missing or expired key is (nil, false, nil).
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	e, err := s.kv.Get(ctx, encode(key))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return e.Value(), true, nil
}

// Set stores value for key, expiring after ttl. A KV Put cannot carry a
// TTL, so it publishes to the key's subject with a per-message TTL, which
// is what a Put does on the wire.
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	_, err := s.js.Publish(ctx, s.prefix+encode(key), value, jetstream.WithMsgTTL(max(ttl, time.Second)))
	return err
}

// Delete removes key.
func (s *Store) Delete(ctx context.Context, key string) error {
	return s.kv.Delete(ctx, encode(key))
}

// TryLease creates key with a TTL unless it exists; the token is the
// revision it was created at.
func (s *Store) TryLease(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	rev, err := s.kv.Create(ctx, encode(key), nil, jetstream.KeyTTL(max(ttl, time.Second)))
	if errors.Is(err, jetstream.ErrKeyExists) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strconv.FormatUint(rev, 10), true, nil
}

// ReleaseLease deletes key if its latest revision is still token's.
func (s *Store) ReleaseLease(ctx context.Context, key, token string) error {
	rev, err := strconv.ParseUint(token, 10, 64)
	if err != nil {
		return err
	}
	err = s.kv.Delete(ctx, encode(key), jetstream.LastRevision(rev))
	if errors.Is(err, jetstream.ErrKeyExists) { // a newer revision: someone else's lease
		return nil
	}
	return err
}
