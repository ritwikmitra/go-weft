package postgres_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/data/postgres"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// open connects to WEFT_TEST_POSTGRES_URL, a database the test may wipe,
// and skips the test when it is not set.
func open(t *testing.T) *postgres.DB {
	t.Helper()
	url := os.Getenv("WEFT_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("WEFT_TEST_POSTGRES_URL not set")
	}
	cfg := config.Defaults[postgres.Config]()
	cfg.URL = url
	ctx := context.Background()
	db, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Stop(ctx) })
	_, err = db.Unwrap().Exec(ctx, `DROP TABLE IF EXISTS weft_outbox, goose_db_version, widgets`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

var migrations = fstest.MapFS{
	"00001_outbox.sql":  {Data: []byte("-- +goose Up\n" + postgres.OutboxSchema + "\n")},
	"00002_widgets.sql": {Data: []byte("-- +goose Up\nCREATE TABLE widgets (id int PRIMARY KEY);\n")},
}

func TestMigrateOnce(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	applied, err := db.Migrate(ctx, migrations)
	if err != nil || !slices.Equal(applied, []string{"00001_outbox.sql", "00002_widgets.sql"}) {
		t.Fatalf("%v %v", applied, err)
	}
	if applied, err := db.Migrate(ctx, migrations); err != nil || len(applied) != 0 {
		t.Fatalf("second run: %v %v", applied, err)
	}
	if err := db.Check(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOutboxCommitRollbackAndOrder(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	ob := db.Outbox()
	enqueue := func(ids ...string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			for _, id := range ids {
				m := pubsub.Message{ID: id, Subject: "orders.created", Data: []byte(id), Header: map[string]string{"k": id}}
				if err := ob.Enqueue(ctx, tx, m); err != nil {
					return err
				}
			}
			return nil
		}
	}
	rollback := errors.New("rollback")
	if err := pgx.BeginFunc(ctx, db.Unwrap(), func(tx pgx.Tx) error { _ = enqueue("lost")(tx); return rollback }); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, db.Unwrap(), enqueue("a", "b", "c")); err != nil {
		t.Fatal(err)
	}
	var sent []pubsub.Message
	failOn := "b"
	publish := func(_ context.Context, m pubsub.Message) error {
		if m.ID == failOn {
			return errors.New("broker down")
		}
		sent = append(sent, m)
		return nil
	}
	if n, err := ob.Relay(ctx, 10, publish); n != 1 || err == nil {
		t.Fatalf("first relay: %d %v", n, err)
	}
	failOn = ""
	if n, err := ob.Relay(ctx, 10, publish); n != 2 || err != nil {
		t.Fatalf("second relay: %d %v", n, err)
	}
	var ids []string
	for _, m := range sent {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) || sent[2].Header["k"] != "c" || string(sent[2].Data) != "c" {
		t.Fatalf("sent %v %+v", ids, sent)
	}
}

func TestWarmOpensMinConns(t *testing.T) {
	db := open(t)
	if err := db.Warm(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := db.Unwrap().Stat().TotalConns(); got < 2 {
		t.Fatalf("%d connections after Warm, want min_conns (2)", got)
	}
}

func TestOutboxEmptyPayload(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	if err := db.Outbox().Enqueue(ctx, db.Unwrap(), pubsub.Message{Subject: "orders.pinged"}); err != nil {
		t.Fatalf("enqueue without data: %v", err)
	}
}
