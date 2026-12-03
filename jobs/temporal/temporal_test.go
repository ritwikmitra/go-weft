package temporal_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/ritwikmitra/go-weft/config"
	weftemporal "github.com/ritwikmitra/go-weft/jobs/temporal"
)

func Greet(ctx workflow.Context, name string) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second})
	var out string
	err := workflow.ExecuteActivity(ctx, Hello, name).Get(ctx, &out)
	return out, err
}

func Hello(_ context.Context, name string) (string, error) { return "hello " + name, nil }

// TestWorkflowRuns needs WEFT_TEST_TEMPORAL_HOSTPORT, for example a dev
// server: docker run -p 7233:7233 temporalio/temporal server start-dev --ip 0.0.0.0
func TestWorkflowRuns(t *testing.T) {
	hostPort := os.Getenv("WEFT_TEST_TEMPORAL_HOSTPORT")
	if hostPort == "" {
		t.Skip("WEFT_TEST_TEMPORAL_HOSTPORT not set")
	}
	cfg := config.Defaults[weftemporal.Config]()
	cfg.HostPort, cfg.TaskQueue = hostPort, "weft-test-"+time.Now().Format("150405.000")
	ctx := context.Background()
	var logs bytes.Buffer
	c, err := weftemporal.Dial(ctx, cfg, weftemporal.Logger(slog.New(slog.NewTextHandler(&logs, nil))))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	w := weftemporal.NewWorker(c, cfg, func(r worker.Registry) {
		r.RegisterWorkflow(Greet)
		r.RegisterActivity(Hello)
	})
	started := make(chan error, 1)
	go func() { started <- w.Start(ctx) }()
	run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{TaskQueue: cfg.TaskQueue}, Greet, "ada")
	if err != nil {
		t.Fatal(err)
	}
	var out string
	if err := run.Get(ctx, &out); err != nil || out != "hello ada" {
		t.Fatalf("%q %v", out, err)
	}
	if err := w.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "Started Worker") {
		t.Fatalf("SDK logs not routed to slog: %q", logs.String())
	}
}

func TestDialFails(t *testing.T) {
	cfg := config.Defaults[weftemporal.Config]()
	cfg.HostPort = "127.0.0.1:1"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := weftemporal.Dial(ctx, cfg); err == nil || !strings.Contains(err.Error(), "WEFT2101") {
		t.Fatalf("err = %v", err)
	}
}

func TestTaskQueueRequired(t *testing.T) {
	if err := config.Defaults[weftemporal.Config]().Validate(); err == nil {
		t.Fatal("empty task_queue passed")
	}
}
