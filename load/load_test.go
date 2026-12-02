package load_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/load"
)

func TestLoaderCoalesces(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	l := load.New(func(_ context.Context, k string) (string, error) {
		calls.Add(1)
		<-release
		return "v:" + k, nil
	})
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if v, err := l.Get(context.Background(), "a"); err != nil || v != "v:a" {
				t.Errorf("got %q %v", v, err)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d source calls for 50 concurrent gets", n)
	}
	// Not a cache: the next Get loads again.
	_, _ = l.Get(context.Background(), "a")
	if calls.Load() != 2 {
		t.Fatal("result was cached")
	}
}

func TestCallerCancelDoesNotFailOthers(t *testing.T) {
	release := make(chan struct{})
	var sawCancel atomic.Bool
	l := load.New(func(ctx context.Context, _ int) (int, error) {
		<-release
		if ctx.Err() != nil {
			sawCancel.Store(true)
		}
		return 42, nil
	})
	first, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, err := l.Get(first, 1); errc <- err }()
	time.Sleep(10 * time.Millisecond)
	second := make(chan int, 1)
	go func() { v, _ := l.Get(context.Background(), 1); second <- v }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-errc; weft.CodeOf(err) != weft.CodeCanceled {
		t.Fatalf("cancelled caller got %v", err)
	}
	close(release)
	if v := <-second; v != 42 || sawCancel.Load() {
		t.Fatalf("second caller got %d; source saw cancel=%v", v, sawCancel.Load())
	}
}

func TestPanicBecomesError(t *testing.T) {
	l := load.New(func(context.Context, int) (int, error) { panic("boom") })
	_, err := l.Get(context.Background(), 1)
	if e := weft.FromError(err); e.Code != weft.CodeInternal || e.Reason != "LOAD_PANIC" {
		t.Fatalf("err %v", err)
	}
}

func TestErrorTTL(t *testing.T) {
	var calls atomic.Int32
	l := load.New(func(context.Context, int) (int, error) {
		calls.Add(1)
		return 0, errors.New("down")
	}, load.ErrorTTL(50*time.Millisecond))
	for range 5 {
		_, _ = l.Get(context.Background(), 1)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d calls within the error TTL", calls.Load())
	}
	time.Sleep(60 * time.Millisecond)
	_, _ = l.Get(context.Background(), 1)
	if calls.Load() != 2 {
		t.Fatal("error not forgotten after the TTL")
	}
}

func TestBatcher(t *testing.T) {
	var mu sync.Mutex
	var batches [][]int
	b := load.NewBatcher(func(_ context.Context, keys []int) (map[int]string, error) {
		mu.Lock()
		batches = append(batches, append([]int(nil), keys...))
		mu.Unlock()
		out := map[int]string{}
		for _, k := range keys {
			if k != 404 {
				out[k] = fmt.Sprint("v", k)
			}
		}
		return out, nil
	}, load.Window(5*time.Millisecond), load.MaxBatch(10))

	var wg sync.WaitGroup
	for i := range 25 {
		wg.Go(func() {
			v, err := b.Get(context.Background(), i%20) // 5 duplicate keys
			if err != nil || v != fmt.Sprint("v", i%20) {
				t.Errorf("key %d: %q %v", i, v, err)
			}
		})
	}
	wg.Wait()
	total := 0
	for _, bt := range batches {
		if len(bt) > 10 {
			t.Fatalf("batch of %d exceeds MaxBatch", len(bt))
		}
		total += len(bt)
	}
	// 20 distinct keys; a duplicate that arrives after its key's batch
	// finished is loaded again (Batcher does not cache).
	if total < 20 || total > 25 || len(batches) > 5 {
		t.Fatalf("%d keys in %d batches: %v", total, len(batches), batches)
	}

	got, err := b.GetMany(context.Background(), []int{1, 404, 2})
	if err != nil || len(got) != 2 || got[2] != "v2" {
		t.Fatalf("GetMany %v %v", got, err)
	}
	if _, err := b.Get(context.Background(), 404); weft.CodeOf(err) != weft.CodeNotFound {
		t.Fatalf("missing key: %v", err)
	}
}
