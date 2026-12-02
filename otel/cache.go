package otel

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/cache"
)

var (
	cacheNameKey  = attribute.Key("weft.cache.name")
	cacheEventKey = attribute.Key("weft.cache.event")
)

// CacheObserver returns a cache.Observer that counts cache events (hits,
// misses, stale serves, lease waits...) in weft.cache.events and records
// source load times in the weft.cache.load.duration histogram, both by
// cache name.
//
//	obs, err := tel.CacheObserver()
//	users, err := cache.New("users", c, cache.Options[UserID, *User]{..., Observer: obs})
func (t *Telemetry) CacheObserver() (cache.Observer, error) {
	m := t.mp.Meter(ScopeName)
	events, err := m.Int64Counter("weft.cache.events", metric.WithUnit("{event}"),
		metric.WithDescription("Cache lookups and refreshes by outcome."))
	if err != nil {
		return nil, err
	}
	loads, err := m.Float64Histogram("weft.cache.load.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of loads from a cache's source."), metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return nil, err
	}
	return &cacheObserver{events: events, loads: loads}, nil
}

type cacheObserver struct {
	events metric.Int64Counter
	loads  metric.Float64Histogram
}

func (o *cacheObserver) Observe(name string, e cache.Event) {
	o.events.Add(context.Background(), 1, metric.WithAttributes(cacheNameKey.String(name), cacheEventKey.String(string(e))))
}

func (o *cacheObserver) ObserveLoad(name string, d time.Duration, err error) {
	attrs := []attribute.KeyValue{cacheNameKey.String(name)}
	if err != nil {
		attrs = append(attrs, semconv.ErrorTypeKey.String(weft.CodeOf(err).String()))
	}
	o.loads.Record(context.Background(), d.Seconds(), metric.WithAttributes(attrs...))
}
