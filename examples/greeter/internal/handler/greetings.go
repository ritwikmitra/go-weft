package handler

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/ritwikmitra/go-weft"

	"github.com/ritwikmitra/go-weft/examples/greeter/gen/db"
)

// recordGreeting stores a greeting for name and returns how many name has
// had. The greeted event is written to the outbox in the same
// transaction, so it is published if and only if the greeting is stored.
func (s *GreeterService) recordGreeting(ctx context.Context, name string) (int64, error) {
	err := pgx.BeginFunc(ctx, s.deps.DB.Unwrap(), func(tx pgx.Tx) error {
		if _, err := db.New(tx).CreateGreeting(ctx, name); err != nil {
			return err
		}
		if s.deps.PubSub == nil {
			return nil
		}
		return s.deps.DB.Outbox().Enqueue(ctx, tx, s.deps.PubSub.Prepare(ctx, greetedEvent(name)))
	})
	if err != nil {
		return 0, weft.Wrap(err, weft.CodeUnavailable, "DB_UNAVAILABLE", "could not record the greeting")
	}
	if s.deps.Greetings != nil {
		// The count changed: drop it from every replica's cache, then read
		// it through the cache. If that fails, read the database so this
		// answer is right anyway; other replicas catch up within l1.ttl.
		err := s.deps.Greetings.Invalidate(ctx, name)
		if err == nil {
			return s.deps.Greetings.Get(ctx, name)
		}
		slog.WarnContext(ctx, "cache invalidation failed", slog.String("error", err.Error()))
	}
	return db.New(s.deps.DB.Unwrap()).CountGreetings(ctx, name)
}
