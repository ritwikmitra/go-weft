package cache

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// Memory is an in-process L2 with leases, for tests and for trying a cache
// before adding Redis or NATS. It never evicts early; expired keys are
// dropped when read.
type Memory struct {
	mu    sync.Mutex
	items map[string]memItem
	next  int64 // last lease token
}

type memItem struct {
	value   []byte
	expires time.Time
}

// NewMemory returns an empty Memory.
func NewMemory() *Memory { return &Memory{items: map[string]memItem{}} }

// Get returns the value of key if it has not expired.
func (m *Memory) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.live(key)
	return it.value, ok, nil
}

// Set stores value for key until ttl passes.
func (m *Memory) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[key] = memItem{value: value, expires: time.Now().Add(ttl)}
	return nil
}

// Delete removes key.
func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}

// TryLease takes key for ttl unless an unexpired lease holds it.
func (m *Memory) TryLease(_ context.Context, key string, ttl time.Duration) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, held := m.live(key); held {
		return "", false, nil
	}
	m.next++
	token := strconv.FormatInt(m.next, 10)
	m.items[key] = memItem{value: []byte(token), expires: time.Now().Add(ttl)}
	return token, true, nil
}

// ReleaseLease deletes key if token still holds it.
func (m *Memory) ReleaseLease(_ context.Context, key, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if it, ok := m.live(key); ok && string(it.value) == token {
		delete(m.items, key)
	}
	return nil
}

// live returns key's item if it has not expired, deleting it if it has.
// Callers hold m.mu.
func (m *Memory) live(key string) (memItem, bool) {
	it, ok := m.items[key]
	if ok && !time.Now().Before(it.expires) {
		delete(m.items, key)
		return memItem{}, false
	}
	return it, ok
}
