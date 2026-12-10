// Package kafka implements the [pubsub.Publisher] and [pubsub.Subscriber]
// ports on Apache Kafka with franz-go.
//
//	pub, err := kafka.NewPublisher(cfg.Kafka)
//	sub := kafka.NewSubscriber(cfg.Kafka) // cfg.Kafka.Group names the consumer group
//
// # Mapping
//
// Message.Key is the record key, so messages with the same key go to the
// same partition and keep their order. Message.ID travels in the
// [HeaderID] record header; Message.Headers are record headers.
//
// # Delivery
//
// Each partition is handled by its own goroutine, in order. A record's
// offset is committed only after the handler returned nil. When the handler
// fails, the same record is retried after the redelivery delay, which
// holds up the rest of its partition: put middleware.DeadLetter in front of
// handlers that can fail for good.
package kafka

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// HeaderID is the record header that carries Message.ID.
const HeaderID = "message-id"

// Config is the Kafka configuration. It has env tags for the config package:
//
//	type Config struct {
//		Kafka kafka.Config `envPrefix:"KAFKA_"` // KAFKA_BROKERS, KAFKA_GROUP, ...
//	}
type Config struct {
	// Brokers are the seed brokers, host:port.
	Brokers []string `env:"BROKERS" required:"true"`
	// ClientID names this client in broker logs and metrics.
	ClientID string `env:"CLIENT_ID"`
	// Group is the consumer group of the Subscriber. Subscribers with the
	// same group share a topic's partitions.
	Group string `env:"GROUP"`
	// AutoCreateTopics creates missing topics with the broker's default
	// settings when publishing or subscribing. Leave it off where topics are
	// managed by ops.
	AutoCreateTopics bool `env:"AUTO_CREATE_TOPICS" default:"false"`
}

func (c Config) clientOpts() []kgo.Opt {
	opts := []kgo.Opt{kgo.SeedBrokers(c.Brokers...)}
	if c.ClientID != "" {
		opts = append(opts, kgo.ClientID(c.ClientID))
	}
	return opts
}

var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher sends messages to Kafka. It is safe for concurrent use. Close
// it on shutdown.
type Publisher struct {
	cl *kgo.Client
}

// NewPublisher returns a Publisher. extra options are passed to franz-go,
// for example kgo.ProducerBatchCompression or SASL settings. By default all
// in-sync replicas must accept a record and the producer is idempotent.
func NewPublisher(cfg Config, extra ...kgo.Opt) (*Publisher, error) {
	opts := cfg.clientOpts()
	if cfg.AutoCreateTopics {
		opts = append(opts, kgo.AllowAutoTopicCreation())
	}
	cl, err := kgo.NewClient(append(opts, extra...)...)
	if err != nil {
		return nil, fmt.Errorf("kafka: new producer: %w", err)
	}
	return &Publisher{cl: cl}, nil
}

// Publish implements [pubsub.Publisher]. It waits until the brokers have
// accepted every record.
func (p *Publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	recs := make([]*kgo.Record, len(msgs))
	for i, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
		recs[i] = toRecord(m)
	}
	if len(recs) == 0 {
		return nil
	}
	if err := p.cl.ProduceSync(ctx, recs...).FirstErr(); err != nil {
		return fmt.Errorf("kafka: produce: %w", err)
	}
	return nil
}

// Close flushes nothing (Publish is synchronous) and closes the client.
func (p *Publisher) Close() { p.cl.Close() }

// Check returns a health check that asks a broker for metadata.
func (p *Publisher) Check() func(ctx context.Context) error {
	return p.cl.Ping
}

func toRecord(m pubsub.Message) *kgo.Record {
	id := m.ID
	if id == "" {
		id = rand.Text()
	}
	r := &kgo.Record{Topic: m.Topic, Value: m.Payload, Headers: make([]kgo.RecordHeader, 0, len(m.Headers)+1)}
	if m.Key != "" {
		r.Key = []byte(m.Key)
	}
	r.Headers = append(r.Headers, kgo.RecordHeader{Key: HeaderID, Value: []byte(id)})
	for k, v := range m.Headers {
		r.Headers = append(r.Headers, kgo.RecordHeader{Key: k, Value: []byte(v)})
	}
	return r
}

func fromRecord(r *kgo.Record) pubsub.Message {
	m := pubsub.Message{Topic: r.Topic, Key: string(r.Key), Payload: r.Value}
	if len(r.Headers) > 1 || (len(r.Headers) == 1 && r.Headers[0].Key != HeaderID) {
		m.Headers = make(map[string]string, len(r.Headers))
	}
	for _, h := range r.Headers {
		if h.Key == HeaderID {
			m.ID = string(h.Value)
			continue
		}
		m.Headers[h.Key] = string(h.Value)
	}
	return m
}

// createTopic creates topic with the broker's defaults if it is missing.
func createTopic(ctx context.Context, cl *kgo.Client, topic string) error {
	res, err := kadm.NewClient(cl).CreateTopic(ctx, -1, -1, nil, topic)
	if err == nil {
		err = res.Err
	}
	if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
		return fmt.Errorf("kafka: create topic %s: %w", topic, err)
	}
	return nil
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
