package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/data/mysql"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// open connects to WEFT_TEST_MYSQL_DSN, a database the test may wipe, and
// skips the test when it is not set.
func open(t *testing.T) *mysql.DB {
	t.Helper()
	dsn := os.Getenv("WEFT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("WEFT_TEST_MYSQL_DSN not set")
	}
	cfg := config.Defaults[mysql.Config]()
	cfg.DSN = dsn
	ctx := context.Background()
	db, err := mysql.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Stop(ctx) })
	if _, err := db.Unwrap().ExecContext(ctx, `DROP TABLE IF EXISTS weft_outbox, goose_db_version, goose_lock, widgets`); err != nil {
		t.Fatal(err)
	}
	return db
}

var migrations = fstest.MapFS{
	"00001_outbox.sql":  {Data: []byte("-- +goose Up\n" + mysql.OutboxSchema + "\n")},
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

// inTx runs f in a transaction, committing when it returns nil.
func inTx(ctx context.Context, db *sql.DB, f func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func TestOutboxCommitRollbackAndOrder(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	ob := db.Outbox()
	enqueue := func(ids ...string) func(*sql.Tx) error {
		return func(tx *sql.Tx) error {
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
	if err := inTx(ctx, db.Unwrap(), func(tx *sql.Tx) error { _ = enqueue("lost")(tx); return rollback }); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err := inTx(ctx, db.Unwrap(), enqueue("a", "b", "c")); err != nil {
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

func TestOneRelayAtATime(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	if err := db.Outbox().Enqueue(ctx, db.Unwrap(), pubsub.Message{ID: "a", Subject: "s"}); err != nil {
		t.Fatal(err)
	}
	holder, err := db.Unwrap().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	if _, err := holder.ExecContext(ctx, `SELECT GET_LOCK('weft_outbox_relay', 0)`); err != nil {
		t.Fatal(err)
	}
	n, err := db.Outbox().Relay(ctx, 10, func(context.Context, pubsub.Message) error { return nil })
	if n != 0 || err != nil {
		t.Fatalf("relayed %d (%v) while another replica held the lock", n, err)
	}
}

func TestWarmOpensMinConns(t *testing.T) {
	db := open(t)
	if err := db.Warm(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := db.Unwrap().Stats().Idle; got < 2 {
		t.Fatalf("%d idle connections after Warm, want min_conns (2)", got)
	}
}

func TestOpenFailsFast(t *testing.T) {
	cfg := config.Defaults[mysql.Config]()
	cfg.DSN = "root:x@tcp(127.0.0.1:1)/none"
	if _, err := mysql.Open(context.Background(), cfg); err == nil {
		t.Fatal("opened a server that is not there")
	}
}
