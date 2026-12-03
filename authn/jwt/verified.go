package jwt

import (
	"crypto/sha256"
	"sync"
	"time"

	"github.com/ritwikmitra/go-weft/authn"
)

// verifiedCache remembers tokens whose signature and claims were checked,
// keyed by the token's SHA-256 so the cache holds no credentials. When
// full, it drops expired entries, then arbitrary ones.
type verifiedCache struct {
	mu      sync.RWMutex
	max     int
	entries map[[sha256.Size]byte]verifiedEntry
}

type verifiedEntry struct {
	p     authn.Principal
	until time.Time
}

// newVerifiedCache returns a cache of up to size tokens; size 0 turns it
// off.
func newVerifiedCache(size int) *verifiedCache {
	return &verifiedCache{max: size, entries: make(map[[sha256.Size]byte]verifiedEntry)}
}

// get returns the caller of a token verified earlier, if it is still
// within its cache lifetime at now.
func (c *verifiedCache) get(token string, now time.Time) (authn.Principal, bool) {
	if c.max == 0 {
		return authn.Principal{}, false
	}
	key := sha256.Sum256([]byte(token))
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || !now.Before(e.until) {
		return authn.Principal{}, false
	}
	return e.p, true
}

// put remembers that token proves p until until.
func (c *verifiedCache) put(token string, p authn.Principal, until time.Time) {
	if c.max == 0 {
		return
	}
	key := sha256.Sum256([]byte(token))
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.max {
		c.evict(time.Now())
	}
	c.entries[key] = verifiedEntry{p: p, until: until}
}

// evict removes expired entries and, if none had expired, a tenth of the
// cache. Map iteration order is random, so the victims are too.
func (c *verifiedCache) evict(now time.Time) {
	before := len(c.entries)
	for k, e := range c.entries {
		if !now.Before(e.until) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) < before {
		return
	}
	drop := max(1, c.max/10)
	for k := range c.entries {
		if drop == 0 {
			return
		}
		delete(c.entries, k)
		drop--
	}
}
