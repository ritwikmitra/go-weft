package river_test

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/ritwikmitra/go-weft/config"
	weftriver "github.com/ritwikmitra/go-weft/jobs/river"
)

// pool connects to WEFT_TEST_POSTGRES_URL and migrates River's tables into
// a fresh weft_river_test schema.
func pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("WEFT_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("WEFT_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pc, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	// River's objects go in their own schema, apart from other packages'
	// tests sharing the database.
	pc.ConnConfig.RuntimeParams["search_path"] = "weft_river_test"
	p, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if _, err := p.Exec(ctx, `DROP SCHEMA IF EXISTS weft_river_test CASCADE; CREATE SCHEMA weft_river_test`); err != nil {
		t.Fatal(err)
	}
	if _, err := weftriver.Migrate(ctx, p); err != nil {
		t.Fatal(err)
	}
	return p
}

type receiptArgs struct {
	OrderID string `json:"order_id"`
}

func (receiptArgs) Kind() string { return "receipt" }

// receiptWorker counts jobs and takes delay to finish each one.
type receiptWorker struct {
	river.WorkerDefaults[receiptArgs]
	done  atomic.Int32
	delay time.Duration
}

func (w *receiptWorker) Work(ctx context.Context, _ *river.Job[receiptArgs]) error {
	select {
	case <-time.After(w.delay):
		w.done.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func start(t *testing.T, p *pgxpool.Pool, w *receiptWorker) *weftriver.Server {
	t.Helper()
	workers := river.NewWorkers()
	river.AddWorker(workers, w)
	cfg := config.Defaults[weftriver.Config]()
	cfg.FetchPollInterval = 100 * time.Millisecond
	s, err := weftriver.New(p, cfg.River(workers))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJobCommitsWithTheTransaction(t *testing.T) {
	p := pool(t)
	w := &receiptWorker{}
	s := start(t, p, w)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	rollback := errors.New("rollback")
	err := pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		_, _ = s.Unwrap().InsertTx(ctx, tx, receiptArgs{OrderID: "lost"}, nil)
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		_, err := s.Unwrap().InsertTx(ctx, tx, receiptArgs{OrderID: "o-1"}, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for w.done.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // a rolled-back job would have run by now
	if n := w.done.Load(); n != 1 {
		t.Fatalf("%d jobs worked, want 1", n)
	}
	cancel()
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStopLetsRunningJobsFinish(t *testing.T) {
	p := pool(t)
	w := &receiptWorker{delay: 300 * time.Millisecond}
	s := start(t, p, w)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = s.Start(ctx) }()
	if _, err := s.Unwrap().Insert(ctx, receiptArgs{OrderID: "o-2"}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // the job is running
	cancel()                           // the App cancels Start's context first
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := s.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if w.done.Load() != 1 {
		t.Fatal("the running job did not finish before Stop returned")
	}
}

func TestDefaultQueue(t *testing.T) {
	rc := config.Defaults[weftriver.Config]().River(river.NewWorkers())
	if q, ok := rc.Queues[river.QueueDefault]; !ok || q.MaxWorkers != 100 {
		t.Fatalf("queues %+v", rc.Queues)
	}
	if rc := config.Defaults[weftriver.Config]().River(nil); rc.Queues != nil || rc.Workers != nil {
		t.Fatal("an insert-only client must not have queues")
	}
}

func TestPollIntervalValidated(t *testing.T) {
	cfg := config.Defaults[weftriver.Config]()
	cfg.FetchPollInterval = 10 * time.Millisecond
	if err := cfg.Validate(); err == nil {
		t.Fatal("a poll interval below River's 100ms fetch cooldown passed validation")
	}
	cfg.FetchPollInterval = 100 * time.Millisecond
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
