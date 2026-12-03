// Package nats is the NATS JetStream adapter for weft/pubsub, the default
// broker. It also provides a cache.Broadcaster over core NATS for cache
// invalidation.
//
//	d, err := natsps.Connect(ctx, cfg.NATS)
//	ps := pubsub.New(d, cfg.PubSub, pubsub.Source(cfg.App.Name))
//	js := d.Unwrap() // KV, object store, ordered consumers...
//
// Message IDs are sent as Nats-Msg-Id, so the stream drops a message
// published again within its duplicate window.
package nats

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// Config is the `nats` section of service.yaml.
type Config struct {
	URL            string        `yaml:"url" default:"nats://localhost:4222" secret:"true" doc:"NATS server URLs, comma-separated."`
	ConnectTimeout time.Duration `yaml:"connect_timeout" default:"5s" doc:"How long Connect waits for the server."`
	Stream         string        `yaml:"stream" default:"" doc:"JetStream stream that Connect creates or updates to hold subjects (and their dead-letter subjects); empty leaves streams to operators."`
	Subjects       []string      `yaml:"subjects" default:"" doc:"Subjects the stream holds, NATS wildcards allowed, e.g. [orders.>]."`
	DeadLetter     string        `yaml:"dead_letter" default:".dlq" doc:"Dead-letter suffix to add to the stream's subjects; keep it equal to pubsub.dead_letter."`
	MaxAge         time.Duration `yaml:"max_age" default:"168h" doc:"How long the stream keeps messages."`
	Replicas       int           `yaml:"replicas" default:"1" doc:"Stream replicas (3 in production clusters)."`
	Duplicates     time.Duration `yaml:"duplicates" default:"2m" doc:"Window in which a repeated message ID is dropped."`
}

// Driver is a pubsub.Driver over JetStream.
type Driver struct {
	nc *nats.Conn
	js jetstream.JetStream
}

// Connect connects to cfg.URL and, if cfg.Stream is set, creates or
// updates that stream (again after every reconnect). Extra nats options (credentials, TLS) are applied
// after weft's. It fails if the server cannot be reached or the stream
// cannot be set up (WEFT1804).
func Connect(ctx context.Context, cfg Config, opts ...nats.Option) (*Driver, error) {
	base := []nats.Option{nats.Timeout(cfg.ConnectTimeout), nats.MaxReconnects(-1)}
	if cfg.Stream != "" {
		// A server that lost its state (a new single node) comes back
		// without the stream; create it again so publishing recovers.
		base = append(base, nats.ReconnectHandler(func(nc *nats.Conn) {
			ctx, cancel := context.WithTimeout(context.Background(), cfg.ConnectTimeout)
			defer cancel()
			if js, err := jetstream.New(nc); err == nil {
				_ = ensureStream(ctx, js, cfg)
			}
		}))
	}
	nc, err := nats.Connect(cfg.URL, append(base, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("nats: connect %s: %w (WEFT1804)", cfg.URL, err)
	}
	d, err := New(nc)
	if err == nil && cfg.Stream != "" {
		err = ensureStream(ctx, d.js, cfg)
	}
	if err != nil {
		nc.Close()
		return nil, err
	}
	return d, nil
}

// New returns a Driver over an existing connection. Close closes nc.
func New(nc *nats.Conn) (*Driver, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, fmt.Errorf("nats: jetstream: %w (WEFT1804)", err)
	}
	return &Driver{nc: nc, js: js}, nil
}

// ensureStream creates or updates cfg.Stream to hold cfg.Subjects and
// their dead-letter subjects.
func ensureStream(ctx context.Context, js jetstream.JetStream, cfg Config) error {
	_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name: cfg.Stream, Subjects: streamSubjects(cfg), MaxAge: cfg.MaxAge,
		Replicas: cfg.Replicas, Duplicates: cfg.Duplicates,
	})
	if err != nil {
		return fmt.Errorf("nats: stream %s: %w (WEFT1804)", cfg.Stream, err)
	}
	return nil
}

// streamSubjects returns cfg.Subjects plus the dead-letter subjects the
// stream must also hold. NATS rejects overlapping stream subjects, so a
// dead-letter subject that another subject already covers is left out
// ("orders.>" covers "orders.created.dlq"); a subject ending in ">" takes
// no suffix.
func streamSubjects(cfg Config) []string {
	if cfg.DeadLetter == "" {
		return slices.Clone(cfg.Subjects)
	}
	var dls []string
	for _, s := range cfg.Subjects {
		if !strings.HasSuffix(s, ">") {
			dls = append(dls, s+cfg.DeadLetter)
		}
	}
	all := slices.Concat(cfg.Subjects, dls)
	out := slices.Clone(cfg.Subjects)
	for _, dl := range dls {
		if !slices.ContainsFunc(all, func(p string) bool { return p != dl && pubsub.MatchSubject(p, dl) }) {
			out = append(out, dl)
		}
	}
	return out
}

// Unwrap returns the JetStream client for features beyond pubsub.
func (d *Driver) Unwrap() jetstream.JetStream { return d.js }

// Conn returns the NATS connection.
func (d *Driver) Conn() *nats.Conn { return d.nc }

// Check reports whether the connection is up; add it to the health
// checker for readiness.
func (d *Driver) Check(context.Context) error {
	if s := d.nc.Status(); s != nats.CONNECTED {
		return fmt.Errorf("nats: %s", s)
	}
	return nil
}

// Close flushes pending publishes and closes the connection.
func (d *Driver) Close() error {
	err := d.nc.Flush()
	d.nc.Close()
	return err
}
