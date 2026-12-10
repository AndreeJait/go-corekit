// Package nats implements the [pubsub.Publisher] and [pubsub.Subscriber]
// ports on NATS JetStream with nats.go.
//
//	nc, err := nats.Connect(cfg.NATS) // reconnects by itself; Close on shutdown
//	pub := nats.NewPublisher(nc, cfg.NATS)
//	sub := nats.NewSubscriber(nc, cfg.NATS) // cfg.NATS.Group names the durable consumer
//
// # Streams
//
// The message topic is the subject. By default each topic gets its own
// stream, created on first use with the server's defaults and named after
// the topic ("orders.created" → "orders_created"). Set Config.Stream to use
// one existing stream instead; it must cover every topic's subject.
//
// # Delivery
//
// JetStream's Nats-Msg-Id header is set to "<topic>:<id>", so a message
// published twice to the same topic within the stream's duplicate window is
// stored once (an outbox relay that republishes after a crash). The same ID
// on another topic, such as a dead-letter copy, is not a duplicate. Each group has
// a durable pull consumer per topic; members of a group share it. A message
// is acked after the handler returned nil, and nacked with the redelivery
// delay on error.
package nats

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// Headers that carry Message fields.
const (
	HeaderID  = "Message-Id"  // Message.ID
	HeaderKey = "Message-Key" // Message.Key
)

// Config is the NATS configuration. It has env tags for the config package:
//
//	type Config struct {
//		NATS nats.Config `envPrefix:"NATS_"` // NATS_URL, NATS_GROUP, ...
//	}
type Config struct {
	// URL is the server URL, or several separated by commas.
	URL string `env:"URL" default:"nats://127.0.0.1:4222"`
	// Name names this connection in server logs.
	Name string `env:"NAME"`
	// Group is the subscriber group; its durable consumer for a topic is
	// "<group>_<topic>".
	Group string `env:"GROUP"`
	// Stream, if set, is the one stream used for all topics. It must exist
	// and cover the topics' subjects. If empty, each topic gets its own
	// stream, created on first use.
	Stream string `env:"STREAM"`
	// MaxAckPending is how many unacked messages a consumer may have out.
	MaxAckPending int `env:"MAX_ACK_PENDING" default:"100"`
}

// Connect opens a NATS connection that reconnects forever.
func Connect(cfg Config, opts ...natsgo.Option) (*natsgo.Conn, error) {
	base := []natsgo.Option{natsgo.MaxReconnects(-1)}
	if cfg.Name != "" {
		base = append(base, natsgo.Name(cfg.Name))
	}
	nc, err := natsgo.Connect(cfg.URL, append(base, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("nats: connect: %w", err)
	}
	return nc, nil
}

// Check returns a health check that reports whether nc is connected.
func Check(nc *natsgo.Conn) func(ctx context.Context) error {
	return func(context.Context) error {
		if !nc.IsConnected() {
			return fmt.Errorf("nats: %s", nc.Status())
		}
		return nil
	}
}

// name turns a topic or group into a valid stream or consumer name.
func name(s string) string {
	return strings.NewReplacer(".", "_", "*", "_", ">", "_", " ", "_", "/", "_", "\\", "_").Replace(s)
}

// streams finds or creates the stream of each topic, once per topic.
type streams struct {
	js    jetstream.JetStream
	fixed string

	mu   sync.Mutex
	seen map[string]jetstream.Stream
}

func (s *streams) get(ctx context.Context, topic string) (jetstream.Stream, error) {
	n := s.fixed
	if n == "" {
		n = name(topic)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.seen[n]; ok {
		return st, nil
	}
	st, err := s.js.Stream(ctx, n)
	if errors.Is(err, jetstream.ErrStreamNotFound) && s.fixed == "" {
		st, err = s.js.CreateStream(ctx, jetstream.StreamConfig{Name: n, Subjects: []string{topic}})
		if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
			st, err = s.js.Stream(ctx, n)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("nats: stream %s: %w", n, err)
	}
	s.seen[n] = st
	return st, nil
}

var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher sends messages to JetStream. It is safe for concurrent use.
type Publisher struct {
	js      jetstream.JetStream
	streams *streams
}

// NewPublisher returns a Publisher on nc.
func NewPublisher(nc *natsgo.Conn, cfg Config) (*Publisher, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, fmt.Errorf("nats: jetstream: %w", err)
	}
	return &Publisher{js: js, streams: &streams{js: js, fixed: cfg.Stream, seen: map[string]jetstream.Stream{}}}, nil
}

// Publish implements [pubsub.Publisher]. It waits for the stream to store
// every message.
func (p *Publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	for _, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
	}
	futures := make([]jetstream.PubAckFuture, 0, len(msgs))
	for _, m := range msgs {
		if _, err := p.streams.get(ctx, m.Topic); err != nil {
			return err
		}
		id := m.ID
		if id == "" {
			id = rand.Text()
		}
		nm := &natsgo.Msg{Subject: m.Topic, Data: m.Payload, Header: natsgo.Header{}}
		for k, v := range m.Headers {
			nm.Header[k] = []string{v}
		}
		nm.Header[HeaderID] = []string{id}
		if m.Key != "" {
			nm.Header[HeaderKey] = []string{m.Key}
		}
		f, err := p.js.PublishMsgAsync(nm, jetstream.WithMsgID(m.Topic+":"+id))
		if err != nil {
			return fmt.Errorf("nats: publish to %s: %w", m.Topic, err)
		}
		futures = append(futures, f)
	}
	for _, f := range futures {
		select {
		case <-f.Ok():
		case err := <-f.Err():
			return fmt.Errorf("nats: publish to %s: %w", f.Msg().Subject, err)
		case <-ctx.Done():
			return fmt.Errorf("nats: publish: %w", ctx.Err())
		}
	}
	return nil
}

func fromMsg(m jetstream.Msg) pubsub.Message {
	out := pubsub.Message{Topic: m.Subject(), Payload: m.Data()}
	for k, vs := range m.Headers() {
		if len(vs) == 0 {
			continue
		}
		switch k {
		case natsgo.MsgIdHdr:
			// dedup key, not part of the message
		case HeaderID:
			out.ID = vs[0]
		case HeaderKey:
			out.Key = vs[0]
		default:
			if out.Headers == nil {
				out.Headers = map[string]string{}
			}
			out.Headers[k] = vs[0]
		}
	}
	return out
}
