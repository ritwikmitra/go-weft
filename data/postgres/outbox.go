package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// OutboxSchema creates the outbox table. Put it in one of the service's
// migrations.
const OutboxSchema = `CREATE TABLE IF NOT EXISTS weft_outbox (
	seq     bigserial PRIMARY KEY,
	id      text NOT NULL,
	subject text NOT NULL,
	data    bytea NOT NULL,
	header  jsonb NOT NULL DEFAULT '{}',
	created timestamptz NOT NULL DEFAULT now()
);`

// relayLock is the advisory lock key that lets one relay run at a time,
// which keeps messages in order across replicas.
const relayLock = 0x77656674 // "weft"

// Execer runs a statement; pgx.Tx, *pgx.Conn and *pgxpool.Pool are all
// Execers.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Outbox is an outbox.Store in the weft_outbox table.
type Outbox struct{ pool *pgxpool.Pool }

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
	_, err = tx.Exec(ctx, `INSERT INTO weft_outbox (id, subject, data, header) VALUES ($1, $2, $3, $4)`,
		m.ID, m.Subject, m.Data, header)
	return err
}

// Relay publishes up to limit messages in insertion order and deletes the
// ones that were published, in one transaction. Only one replica relays
// at a time (an advisory lock); the others return 0 at once. It stops at
// the first publish failure and returns it with the count sent before it.
// If the delete fails, the sent messages stay and are published again
// later with the same IDs.
func (o *Outbox) Relay(ctx context.Context, limit int, publish func(context.Context, pubsub.Message) error) (int, error) {
	var n int
	var pubErr error
	err := pgx.BeginFunc(ctx, o.pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, relayLock).Scan(&locked); err != nil || !locked {
			return err
		}
		msgs, seqs, err := pending(ctx, tx, limit)
		if err != nil {
			return err
		}
		for i, m := range msgs {
			if pubErr = publish(ctx, m); pubErr != nil {
				seqs = seqs[:i]
				break
			}
		}
		n = len(seqs)
		_, err = tx.Exec(ctx, `DELETE FROM weft_outbox WHERE seq = ANY($1)`, seqs)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, pubErr
}

// pending reads up to limit outbox rows, oldest first.
func pending(ctx context.Context, tx pgx.Tx, limit int) ([]pubsub.Message, []int64, error) {
	rows, err := tx.Query(ctx, `SELECT seq, id, subject, data, header FROM weft_outbox ORDER BY seq LIMIT $1`, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var msgs []pubsub.Message
	var seqs []int64
	for rows.Next() {
		var seq int64
		var m pubsub.Message
		if err := rows.Scan(&seq, &m.ID, &m.Subject, &m.Data, &m.Header); err != nil {
			return nil, nil, fmt.Errorf("outbox row: %w", err)
		}
		msgs, seqs = append(msgs, m), append(seqs, seq)
	}
	return msgs, seqs, rows.Err()
}
