package cache

import (
	"testing"
	"time"
)

func TestEntryStateBoundaries(t *testing.T) {
	loaded := time.Now()
	e := Entry[int]{Loaded: loaded, Soft: 8 * time.Minute, TTL: 10 * time.Minute}
	grace := 30 * time.Minute
	for _, c := range []struct {
		age  time.Duration
		want state
	}{
		{8*time.Minute - 1, fresh}, {8 * time.Minute, stale},
		{10*time.Minute - 1, stale}, {10 * time.Minute, expired},
		{40*time.Minute - 1, expired}, {40 * time.Minute, dead},
	} {
		if got := e.state(loaded.Add(c.age), grace); got != c.want {
			t.Errorf("age %s: state %d, want %d", c.age, got, c.want)
		}
	}
	tomb := Entry[int]{Missing: true, Loaded: loaded, Soft: time.Minute, TTL: time.Minute}
	if tomb.state(loaded.Add(time.Minute), grace) != dead {
		t.Error("tombstone served past its ttl")
	}
}

func TestEntryEncoding(t *testing.T) {
	e := Entry[int]{Missing: true, Loaded: time.Unix(0, 1234567890), Soft: 3, TTL: 4, Delta: 5}
	got, value, err := decodeEntry[int](encodeEntry(e, []byte("payload")))
	if err != nil || got != e || string(value) != "payload" {
		t.Fatalf("%+v %q %v", got, value, err)
	}
	if _, _, err := decodeEntry[int]([]byte{9}); err == nil {
		t.Fatal("short entry decoded")
	}
}

func TestRefreshEarly(t *testing.T) {
	loaded := time.Now()
	e := Entry[int]{Loaded: loaded, Soft: time.Minute, Delta: time.Second}
	if e.refreshEarly(loaded) {
		// At age 0 with a 1s load, refreshing needs -ln(rand) >= 60, p = e^-60.
		t.Fatal("refreshed a brand-new entry")
	}
	if !e.refreshEarly(loaded.Add(time.Minute)) {
		t.Fatal("did not refresh at soft expiry")
	}
}

func TestJitterRange(t *testing.T) {
	for range 1000 {
		if d := jitter(100*time.Second, 0.1); d < 90*time.Second || d > 110*time.Second {
			t.Fatalf("jitter %s", d)
		}
	}
}
