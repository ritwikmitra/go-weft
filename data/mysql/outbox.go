package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// OutboxSchema creates the outbox table. Put it in one of the service's
// migrations.
const OutboxSchema = `CREATE TABLE IF NOT EXISTS weft_outbox (
	seq     BIGINT AUTO_INCREMENT PRIMARY KEY,
	id      VARCHAR(64) NOT NULL,
	subject VARCHAR(255) NOT NULL,
	data    LONGBLOB NOT NULL,
	header  JSON NOT NULL,
	created TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
);`

// relayLock is the named lock (GET_LOCK) that lets one relay run at a
// time, which keeps messages in order across replicas.
const relayLock = "weft_outbox_relay"

// Execer runs a statement; *sql.Tx, *sql.Conn and *sql.DB are all Execers.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Outbox is an outbox.Store in the weft_outbox table.
type Outbox struct{ db *sql.DB }

// Enqueue stores m in the outbox through tx, which should be the
// transaction of the business change, so both commit or neither does.
// Prepare m with pubsub.PubSub.Prepare first to give it an ID, headers and
// the current trace context; an empty ID is replaced with a random one.
func (o *Outbox) Enqueue(ctx context.Context, tx Execer, m pubsub.Message) error {
	if m.ID == "" {
		m.ID = pubsub.NewID()
	}
	if m.Data == nil {
		m.Data = []byte{} // an empty payload, not SQL NULL
	}
	header, err := json.Marshal(m.Header)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO weft_outbox (id, subject, data, header) VALUES (?, ?, ?, ?)`,
		m.ID, m.Subject, m.Data, header)
	return err
}

// Relay publishes up to limit messages in insertion order and deletes the
// ones that were published, in one transaction. Only one replica relays
// at a time (a named lock); the others return 0 at once. It stops at the
// first publish failure and returns it with the count sent before it. If
// the delete fails, the sent messages stay and are published again later
// with the same IDs.
func (o *Outbox) Relay(ctx context.Context, limit int, publish func(context.Context, pubsub.Message) error) (int, error) {
	conn, err := o.db.Conn(ctx) // GET_LOCK belongs to a session
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	var locked sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?, 0)`, relayLock).Scan(&locked); err != nil || locked.Int64 != 1 {
		return 0, err
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT RELEASE_LOCK(?)`, relayLock) }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	msgs, seqs, err := pending(ctx, tx, limit)
	if err != nil {
		return 0, err
	}
	var pubErr error
	for i, m := range msgs {
		if pubErr = publish(ctx, m); pubErr != nil {
			seqs = seqs[:i]
			break
		}
	}
	if err := deleteSent(ctx, tx, seqs); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(seqs), pubErr
}

// pending reads up to limit outbox rows, oldest first.
func pending(ctx context.Context, tx *sql.Tx, limit int) ([]pubsub.Message, []any, error) {
	rows, err := tx.QueryContext(ctx, `SELECT seq, id, subject, data, header FROM weft_outbox ORDER BY seq LIMIT ?`, limit)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var msgs []pubsub.Message
	var seqs []any
	for rows.Next() {
		var seq int64
		var header []byte
		var m pubsub.Message
		if err := rows.Scan(&seq, &m.ID, &m.Subject, &m.Data, &header); err != nil {
			return nil, nil, fmt.Errorf("outbox row: %w", err)
		}
		if err := json.Unmarshal(header, &m.Header); err != nil {
			return nil, nil, fmt.Errorf("outbox row %d header: %w", seq, err)
		}
		msgs, seqs = append(msgs, m), append(seqs, seq)
	}
	return msgs, seqs, rows.Err()
}

// deleteSent removes the rows with the given sequence numbers.
func deleteSent(ctx context.Context, tx *sql.Tx, seqs []any) error {
	if len(seqs) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(seqs)), ",")
	_, err := tx.ExecContext(ctx, `DELETE FROM weft_outbox WHERE seq IN (`+placeholders+`)`, seqs...)
	return err
}
