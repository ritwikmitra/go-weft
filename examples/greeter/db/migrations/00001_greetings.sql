-- Migrations run at startup (goose, under an advisory lock, so replicas
-- can start together). Add a file per change: 00002_<what>.sql.

-- +goose Up
CREATE TABLE greetings (
    id      bigserial PRIMARY KEY,
    name    text NOT NULL,
    created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX greetings_name ON greetings (name);

-- The transactional outbox: events written with the data they describe,
-- then published by the relay (same as postgres.OutboxSchema).
CREATE TABLE weft_outbox (
    seq     bigserial PRIMARY KEY,
    id      text NOT NULL,
    subject text NOT NULL,
    data    bytea NOT NULL,
    header  jsonb NOT NULL DEFAULT '{}',
    created timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE weft_outbox;
DROP TABLE greetings;
