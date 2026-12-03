package main

import (
	"context"
	"log/slog"
	"slices"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
	"github.com/ritwikmitra/go-weft/cache/otter"
	"github.com/ritwikmitra/go-weft/cache/redis"
	"github.com/ritwikmitra/go-weft/data/postgres"
	"github.com/ritwikmitra/go-weft/health"
	weftotel "github.com/ritwikmitra/go-weft/otel"
	"github.com/ritwikmitra/go-weft/outbox"
	"github.com/ritwikmitra/go-weft/pubsub"
	natsps "github.com/ritwikmitra/go-weft/pubsub/nats"

	"github.com/ritwikmitra/go-weft/examples/greeter/db/migrations"
	"github.com/ritwikmitra/go-weft/examples/greeter/gen/db"
	"github.com/ritwikmitra/go-weft/examples/greeter/internal/conf"
	"github.com/ritwikmitra/go-weft/examples/greeter/internal/handler"
)

// wiring connects the infrastructure configured in service.yaml. It
// collects the handler's clients (deps), what the App runs (servers, which
// stop after the transports), what runs before the service reports ready
// (warmers) and what main closes on exit (closers).
type wiring struct {
	cfg     conf.Config
	tel     *weftotel.Telemetry
	logger  *slog.Logger
	checker *health.Checker
	deps    handler.Deps
	servers []weft.Server
	warmers []weft.Warmer
	closers []func()
	broker  *natsps.Driver
}

// connect opens every client. On failure it stops what it already opened.
func (w *wiring) connect(ctx context.Context) error {
	for _, step := range []func(context.Context) error{
		w.postgres,
		w.pubsub,
		w.cache,
	} {
		if err := step(ctx); err != nil {
			for _, s := range slices.Backward(w.servers) {
				_ = s.Stop(ctx)
			}
			return err
		}
	}
	return nil
}

// close runs the closers, last opened first.
func (w *wiring) close() {
	for _, c := range slices.Backward(w.closers) {
		c()
	}
}

// postgres opens the pool and applies the migrations in db/migrations.
func (w *wiring) postgres(ctx context.Context) error {
	pg, err := postgres.Open(ctx, w.cfg.Postgres)
	if err != nil {
		return err
	}
	w.servers = append(w.servers, pg) // its Stop closes the pool
	if _, err := pg.Migrate(ctx, migrations.FS); err != nil {
		return err
	}
	w.checker.AddCheck("postgres", pg.Check)
	w.warmers = append(w.warmers, pg.Warm) // open postgres.min_conns before ready
	w.deps.DB = pg
	return nil
}

// pubsub connects to the broker and starts publishing and consuming. The
// outbox relay publishes the events the handler stores with its data.
func (w *wiring) pubsub(ctx context.Context) error {
	broker, err := natsps.Connect(ctx, w.cfg.NATS)
	if err != nil {
		return err
	}
	inst, err := w.tel.PubSub(w.cfg.PubSub.Driver)
	if err != nil {
		_ = broker.Close()
		return err
	}
	ps := pubsub.New(broker, w.cfg.PubSub, pubsub.Source(w.cfg.App.Name), pubsub.Logger(w.logger), pubsub.Instrument(inst))
	// Not a readiness check: every replica shares the broker, so failing
	// readiness would take them all out of service at once.
	w.servers = append(w.servers, ps) // its Stop closes the broker connection
	w.servers = append(w.servers, outbox.NewRelay(w.deps.DB.Outbox(), ps, w.cfg.Outbox).WithLogger(w.logger))
	w.deps.PubSub = ps
	w.broker = broker
	return nil
}

// cache connects to Redis and builds the greetings cache: otter in
// process, Redis shared, the database behind both. Invalidations reach the
// other replicas over NATS.
func (w *wiring) cache(ctx context.Context) error {
	rdb, err := redis.Connect(ctx, w.cfg.Redis)
	if err != nil {
		return err
	}
	// Not a readiness check: the cache serves from memory and the source
	// while Redis is down.
	w.closers = append(w.closers, func() { _ = rdb.Close() })
	obs, err := w.tel.CacheObserver()
	if err != nil {
		return err
	}
	c := w.cfg.Caches.Get("greetings")
	greetings, err := cache.New("greetings", c, cache.Options[string, int64]{
		Source:    db.New(w.deps.DB.Unwrap()).CountGreetings,
		L1:        otter.New[int64](c.L1.MaxEntries),
		L2:        rdb,
		Broadcast: natsps.NewBroadcaster(w.broker.Conn()),
		Observer:  obs,
		Logger:    w.logger,
	})
	if err != nil {
		return err
	}
	w.closers = append(w.closers, greetings.Close)
	w.deps.Greetings = greetings
	return nil
}
