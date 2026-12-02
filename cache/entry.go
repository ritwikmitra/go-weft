package cache

import (
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"time"
)

// Entry is a cached value with the times that decide whether it is
// served, refreshed or reloaded.
type Entry[V any] struct {
	Value   V
	Missing bool          // a tombstone: the source said the key does not exist
	Loaded  time.Time     // when the source returned it
	Soft    time.Duration // age from which it is served stale and refreshed
	TTL     time.Duration // age from which it is reloaded before serving
	Delta   time.Duration // how long the load took (XFetch)
}

// state is how an entry may be used at a given time.
type state int

const (
	fresh   state = iota // serve
	stale                // serve and refresh in the background
	expired              // reload; serve only if the source fails (stale_if_error)
	dead                 // ignore
)

// state returns the entry's state at now; graceful is stale_if_error.
func (e Entry[V]) state(now time.Time, graceful time.Duration) state {
	age := now.Sub(e.Loaded)
	switch {
	case age < e.Soft:
		return fresh
	case age < e.TTL:
		return stale
	case age < e.TTL+graceful && !e.Missing:
		return expired
	}
	return dead
}

// refreshEarly reports whether a fresh entry should be refreshed now,
// with the XFetch rule: now - delta*ln(rand) >= soft expiry. Slow loads
// and entries near soft expiry are refreshed more often.
func (e Entry[V]) refreshEarly(now time.Time) bool {
	gap := -float64(e.Delta) * math.Log(rand.Float64())
	return now.Add(time.Duration(gap)).Sub(e.Loaded) >= e.Soft
}

// jitter returns d spread by ±ratio at random.
func jitter(d time.Duration, ratio float64) time.Duration {
	return time.Duration(float64(d) * (1 + ratio*(2*rand.Float64()-1)))
}

// wireHeader is the size of an encoded entry's fixed fields: a version
// byte, a flags byte and four int64s.
const wireHeader = 2 + 4*8

const wireVersion = 1

var errBadEntry = errors.New("cache: unknown entry encoding (WEFT1902)")

// encodeEntry writes the entry's times and the already encoded value.
func encodeEntry[V any](e Entry[V], value []byte) []byte {
	b := make([]byte, wireHeader, wireHeader+len(value))
	b[0] = wireVersion
	if e.Missing {
		b[1] = 1
	}
	binary.BigEndian.PutUint64(b[2:], uint64(e.Loaded.UnixNano()))
	binary.BigEndian.PutUint64(b[10:], uint64(e.Soft))
	binary.BigEndian.PutUint64(b[18:], uint64(e.TTL))
	binary.BigEndian.PutUint64(b[26:], uint64(e.Delta))
	return append(b, value...)
}

// decodeEntry splits b into the entry's times and the encoded value.
func decodeEntry[V any](b []byte) (Entry[V], []byte, error) {
	if len(b) < wireHeader || b[0] != wireVersion {
		return Entry[V]{}, nil, errBadEntry
	}
	return Entry[V]{
		Missing: b[1]&1 != 0,
		Loaded:  time.Unix(0, int64(binary.BigEndian.Uint64(b[2:]))),
		Soft:    time.Duration(binary.BigEndian.Uint64(b[10:])),
		TTL:     time.Duration(binary.BigEndian.Uint64(b[18:])),
		Delta:   time.Duration(binary.BigEndian.Uint64(b[26:])),
	}, b[wireHeader:], nil
}
