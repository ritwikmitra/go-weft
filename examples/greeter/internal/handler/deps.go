package handler

import (
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/data/postgres"
	"github.com/ritwikmitra/go-weft/pubsub"
)

// Deps are the clients main.go wires into the handler. A nil field turns
// its feature off, so unit tests need no infrastructure.
type Deps struct {
	// DB is the Postgres pool; db.New(DB.Unwrap()) gives the sqlc queries
	// generated from db/queries into gen/db.
	DB *postgres.DB
	// PubSub publishes events. Events about database changes go through the
	// outbox instead (DB.Outbox().Enqueue in the same transaction), so they
	// are published exactly when the change commits.
	PubSub *pubsub.PubSub
	// Greetings caches greeting counts by name (caches.greetings in
	// service.yaml): otter in process, Redis shared between replicas.
	Greetings *cache.Cache[string, int64]
}
