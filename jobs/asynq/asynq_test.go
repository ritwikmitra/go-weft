package asynq_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/ritwikmitra/go-weft/config"
	weftasynq "github.com/ritwikmitra/go-weft/jobs/asynq"
)

// redisURL is WEFT_TEST_REDIS_URL with database 2, which this package's
// tests may flush; other packages use other databases.
func redisURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("WEFT_TEST_REDIS_URL")
	if url == "" {
		t.Skip("WEFT_TEST_REDIS_URL not set")
	}
	return regexp.MustCompile(`(/\d+)?$`).ReplaceAllString(url, "/2")
}

func TestStopWaitsForRunningTask(t *testing.T) {
	cfg := config.Defaults[weftasynq.Config]()
	cfg.RedisURL = redisURL(t)
	var done atomic.Int32
	running := make(chan struct{}, 1)
	mux := asynq.NewServeMux()
	mux.HandleFunc("email:welcome", func(context.Context, *asynq.Task) error {
		running <- struct{}{}
		time.Sleep(300 * time.Millisecond)
		done.Add(1)
		return nil
	})
	var logs bytes.Buffer
	s, err := weftasynq.New(cfg, mux, weftasynq.Logger(slog.New(slog.NewTextHandler(&logs, nil))))
	if err != nil {
		t.Fatal(err)
	}
	client, err := weftasynq.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan error, 1)
	go func() { started <- s.Start(ctx) }()
	if _, err := client.EnqueueContext(ctx, asynq.NewTask("email:welcome", []byte(`{"user":"ada"}`))); err != nil {
		t.Fatal(err)
	}
	select {
	case <-running:
	case <-time.After(10 * time.Second):
		t.Fatal("task never started")
	}
	cancel() // the App cancels Start's context first
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if done.Load() != 1 {
		t.Fatal("the running task did not finish before Stop returned")
	}
	if !strings.Contains(logs.String(), "component=asynq") {
		t.Fatalf("asynq logs not routed to slog: %q", logs.String())
	}
}

func TestValidate(t *testing.T) {
	cfg := config.Defaults[weftasynq.Config]()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Queues = config.Map[weftasynq.QueueConfig]{"critical": {Priority: 0}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("priority 0 passed")
	}
}

func TestBadURL(t *testing.T) {
	cfg := config.Defaults[weftasynq.Config]()
	cfg.RedisURL = "http://nope"
	if _, err := weftasynq.New(cfg, asynq.NewServeMux()); err == nil || !strings.Contains(err.Error(), "WEFT2101") {
		t.Fatalf("err = %v", err)
	}
}
