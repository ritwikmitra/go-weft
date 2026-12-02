// Package kafka is the Kafka adapter for weft/pubsub, built on franz-go.
//
//	d, err := kafka.Connect(ctx, cfg.Kafka)
//	ps := pubsub.New(d, cfg.PubSub, pubsub.Source(cfg.App.Name))
//	cl := d.Unwrap() // *kgo.Client: transactions, admin, manual assignment...
//
// Subjects are topics. Kafka cannot redeliver one message later, so a
// failed message is retried in place after its backoff, holding up its
// partition (Kafka's ordering guarantee) but not the others. Offsets are
// committed only for handled messages, so delivery is at least once.
package kafka

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ritwikmitra/go-weft/pubsub"
)

// HeaderKey, when set on a published message, is used as the record key,
// so messages with the same key keep their order. The message ID is the
// key otherwise.
const HeaderKey = "kafka-key"

// Config is the `kafka` section of service.yaml.
type Config struct {
	Brokers    []string `yaml:"brokers" default:"localhost:9092" doc:"Seed brokers."`
	Topics     []string `yaml:"topics" default:"" doc:"Topics Connect creates if missing (with their dead-letter topics); empty leaves topics to operators."`
	DeadLetter string   `yaml:"dead_letter" default:".dlq" doc:"Dead-letter suffix for created topics; keep it equal to pubsub.dead_letter."`
	Partitions int      `yaml:"partitions" default:"6" doc:"Partitions of created topics."`
	Replicas   int      `yaml:"replicas" default:"1" doc:"Replication factor of created topics (3 in production clusters)."`
}

// Driver is a pubsub.Driver over Kafka. Publishing uses one shared
// client; each subscription gets its own group client.
type Driver struct {
	cfg  Config
	opts []kgo.Opt
	cl   *kgo.Client
}

// Connect creates the producer client, checks that a broker answers and
// creates missing cfg.Topics. Extra kgo options (SASL, TLS) apply to every
// client the driver makes. It fails with WEFT1804.
func Connect(ctx context.Context, cfg Config, opts ...kgo.Opt) (*Driver, error) {
	d := &Driver{cfg: cfg, opts: append([]kgo.Opt{kgo.SeedBrokers(cfg.Brokers...)}, opts...)}
	cl, err := kgo.NewClient(d.opts...)
	if err != nil {
		return nil, fmt.Errorf("kafka: %w (WEFT1804)", err)
	}
	d.cl = cl
	if err := cl.Ping(ctx); err != nil {
		cl.Close()
		return nil, fmt.Errorf("kafka: no broker at %s answered: %w (WEFT1804)", strings.Join(cfg.Brokers, ","), err)
	}
	if err := d.createTopics(ctx); err != nil {
		cl.Close()
		return nil, err
	}
	return d, nil
}

// createTopics creates cfg.Topics and their dead-letter topics; existing
// topics are left as they are.
func (d *Driver) createTopics(ctx context.Context) error {
	if len(d.cfg.Topics) == 0 {
		return nil
	}
	topics := slices.Clone(d.cfg.Topics)
	if d.cfg.DeadLetter != "" {
		for _, t := range d.cfg.Topics {
			topics = append(topics, t+d.cfg.DeadLetter)
		}
	}
	res, err := kadm.NewClient(d.cl).CreateTopics(ctx, int32(d.cfg.Partitions), int16(d.cfg.Replicas), nil, topics...)
	if err != nil {
		return fmt.Errorf("kafka: create topics: %w (WEFT1804)", err)
	}
	for _, r := range res.Sorted() {
		if r.Err != nil && !errors.Is(r.Err, kerr.TopicAlreadyExists) {
			return fmt.Errorf("kafka: create topic %s: %w (WEFT1804)", r.Topic, r.Err)
		}
	}
	return nil
}

// Publish produces m and waits until the brokers acknowledge it.
func (d *Driver) Publish(ctx context.Context, m pubsub.Message) error {
	r := &kgo.Record{Topic: m.Subject, Value: m.Data, Key: []byte(m.ID)}
	if k := m.Header[HeaderKey]; k != "" {
		r.Key = []byte(k)
	}
	for k, v := range m.Header {
		r.Headers = append(r.Headers, kgo.RecordHeader{Key: k, Value: []byte(v)})
	}
	return d.cl.ProduceSync(ctx, r).FirstErr()
}

// Unwrap returns the producer client.
func (d *Driver) Unwrap() *kgo.Client { return d.cl }

// Check pings a broker; add it to the health checker for readiness.
func (d *Driver) Check(ctx context.Context) error { return d.cl.Ping(ctx) }

// Close flushes buffered records and closes the producer client.
func (d *Driver) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := d.cl.Flush(ctx)
	d.cl.Close()
	return err
}
