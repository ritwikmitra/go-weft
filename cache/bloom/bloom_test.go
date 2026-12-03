package bloom_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/bloom"
	"github.com/ritwikmitra/go-weft/config"
)

// bus is an in-process Broadcaster that, like the real ones, also
// delivers to the sender.
type bus struct {
	mu   sync.Mutex
	subs map[string][]func([]byte)
}

func (b *bus) Broadcast(_ context.Context, ch string, msg []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, fn := range b.subs[ch] {
		fn(msg)
	}
	return nil
}

func (b *bus) Subscribe(ch string, fn func([]byte)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = map[string][]func([]byte){}
	}
	b.subs[ch] = append(b.subs[ch], fn)
	return func() {}, nil
}

func TestFalsePositiveRate(t *testing.T) {
	f := bloom.New(10_000, 0.01)
	for i := range 10_000 {
		f.AddLocal(fmt.Sprint("user-", i))
	}
	for i := range 10_000 {
		if !f.MayContain(fmt.Sprint("user-", i)) {
			t.Fatalf("user-%d added but rejected", i)
		}
	}
	var passed int
	for i := range 10_000 {
		if f.MayContain(fmt.Sprint("ghost-", i)) {
			passed++
		}
	}
	if passed > 300 { // 1% expected; allow noise
		t.Fatalf("%d of 10000 unknown keys passed", passed)
	}
}

func TestAddReachesEveryReplica(t *testing.T) {
	b := &bus{}
	r1, r2 := bloom.New(100, 0.01), bloom.New(100, 0.01)
	for _, r := range []*bloom.Filter{r1, r2} {
		if _, err := r.Share("users", b); err != nil {
			t.Fatal(err)
		}
	}
	if err := r1.Add(context.Background(), "new-user"); err != nil {
		t.Fatal(err)
	}
	if !r2.MayContain("new-user") {
		t.Fatal("replica 2 rejects a key added on replica 1")
	}
}

func TestFilterInCache(t *testing.T) {
	ids := bloom.New(100, 0.001)
	ids.AddLocal("alice")
	var loads int
	c, err := cache.New("users", config.Defaults[cache.Config](), cache.Options[string, string]{
		Source: func(_ context.Context, k string) (string, error) { loads++; return k, nil },
		Filter: ids,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(context.Background(), "mallory"); weft.CodeOf(err) != weft.CodeNotFound || loads != 0 {
		t.Fatalf("unknown key: %v after %d loads", err, loads)
	}
	if v, err := c.Get(context.Background(), "alice"); v != "alice" || err != nil {
		t.Fatalf("%q %v", v, err)
	}
}
