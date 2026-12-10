// Package redisstream implements the [pubsub.Publisher] and
// [pubsub.Subscriber] ports on Redis Streams with go-redis v9.
//
//	pub := redisstream.NewPublisher(client, redisstream.WithMaxLen(100_000))
//	sub := redisstream.NewSubscriber(client, "billing") // the consumer group
//
// The message topic is the stream key. Each group is a Redis consumer
// group: every group gets every message, and the members of a group share
// them. A new group starts at the beginning of the stream, so messages
// published before a group first subscribes are kept.
//
// # Delivery
//
// A message is acknowledged (XACK) after the handler returned nil. A failed
// message stays pending and is claimed again (XAUTOCLAIM) once it has been
// idle for the redelivery delay; the same happens to messages held by a
// consumer that died. Streams grow until trimmed: use [WithMaxLen].
package redisstream

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// Stream entry fields. Headers are stored as "h:<name>".
const (
	fieldID      = "id"
	fieldKey     = "key"
	fieldPayload = "payload"
	headerPrefix = "h:"
)

var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher adds messages to streams. It is safe for concurrent use. It
// does not own the client.
type Publisher struct {
	client goredis.UniversalClient
	maxLen int64
}

// PublisherOption configures [NewPublisher].
type PublisherOption func(*Publisher)

// WithMaxLen trims each stream to about n entries on every publish
// (XADD MAXLEN ~ n). Trimmed entries are gone even if a group has not read
// them yet, so keep n well above the backlog you expect. Default: no
// trimming.
func WithMaxLen(n int64) PublisherOption { return func(p *Publisher) { p.maxLen = n } }

// NewPublisher returns a Publisher on client.
func NewPublisher(client goredis.UniversalClient, opts ...PublisherOption) *Publisher {
	p := &Publisher{client: client}
	for _, o := range opts {
		o(p)
	}
	return p
}

// Publish implements [pubsub.Publisher]. All messages are sent in one
// pipeline; it returns after Redis stored them.
func (p *Publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	for _, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	cmds, err := p.client.Pipelined(ctx, func(pipe goredis.Pipeliner) error {
		for _, m := range msgs {
			args := &goredis.XAddArgs{Stream: m.Topic, Values: toValues(m)}
			if p.maxLen > 0 {
				args.MaxLen, args.Approx = p.maxLen, true
			}
			pipe.XAdd(ctx, args)
		}
		return nil
	})
	if err != nil {
		for _, c := range cmds {
			if c.Err() != nil {
				return fmt.Errorf("redisstream: publish: %w", c.Err())
			}
		}
		return fmt.Errorf("redisstream: publish: %w", err)
	}
	return nil
}

func toValues(m pubsub.Message) []any {
	id := m.ID
	if id == "" {
		id = rand.Text()
	}
	v := make([]any, 0, 6+2*len(m.Headers))
	v = append(v, fieldID, id, fieldKey, m.Key, fieldPayload, m.Payload)
	for k, hv := range m.Headers {
		v = append(v, headerPrefix+k, hv)
	}
	return v
}

func fromEntry(topic string, e goredis.XMessage) pubsub.Message {
	m := pubsub.Message{Topic: topic}
	for k, v := range e.Values {
		s, _ := v.(string)
		switch {
		case k == fieldID:
			m.ID = s
		case k == fieldKey:
			m.Key = s
		case k == fieldPayload:
			m.Payload = []byte(s)
		case strings.HasPrefix(k, headerPrefix):
			if m.Headers == nil {
				m.Headers = map[string]string{}
			}
			m.Headers[strings.TrimPrefix(k, headerPrefix)] = s
		}
	}
	return m
}

// Defaults for [NewSubscriber].
const (
	DefaultRedeliveryDelay = 5 * time.Second
	DefaultBatch           = 10
	blockFor               = time.Second
)

var _ pubsub.Subscriber = (*Subscriber)(nil)

// Subscriber reads streams as a member of a consumer group.
type Subscriber struct {
	client     goredis.UniversalClient
	group      string
	consumer   string
	redelivery time.Duration
	batch      int64
	log        *slog.Logger
}

// SubscriberOption configures [NewSubscriber].
type SubscriberOption func(*Subscriber)

// WithRedeliveryDelay sets how long a failed (or orphaned) message stays
// pending before it is claimed again. Keep it longer than your slowest
// handler, or a message still being handled is claimed by another member.
// Default [DefaultRedeliveryDelay].
func WithRedeliveryDelay(d time.Duration) SubscriberOption {
	return func(s *Subscriber) { s.redelivery = d }
}

// WithBatch sets how many entries are read per call. Default [DefaultBatch].
func WithBatch(n int64) SubscriberOption { return func(s *Subscriber) { s.batch = n } }

// WithConsumerName sets this member's name in the group. Default: host
// name, process id and a random suffix.
func WithConsumerName(name string) SubscriberOption { return func(s *Subscriber) { s.consumer = name } }

// WithLogger logs handler failures and read errors to l. Default
// slog.Default().
func WithLogger(l *slog.Logger) SubscriberOption { return func(s *Subscriber) { s.log = l } }

// NewSubscriber returns a Subscriber in group on client. It does not own
// the client.
func NewSubscriber(client goredis.UniversalClient, group string, opts ...SubscriberOption) *Subscriber {
	host, _ := os.Hostname()
	s := &Subscriber{
		client:     client,
		group:      group,
		consumer:   fmt.Sprintf("%s-%d-%s", host, os.Getpid(), strings.ToLower(rand.Text()[:6])),
		redelivery: DefaultRedeliveryDelay,
		batch:      DefaultBatch,
		log:        slog.Default(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Subscribe implements [pubsub.Subscriber]. It returns an error if the
// group is empty or cannot be created (Redis unreachable); otherwise it
// reads until ctx is canceled and returns nil. Read errors after that are
// logged and retried.
func (s *Subscriber) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	if s.group == "" {
		return errors.New("redisstream: subscribe: group is empty")
	}
	err := s.client.XGroupCreateMkStream(ctx, topic, s.group, "0").Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return unlessStopped(ctx, fmt.Errorf("redisstream: create group %s on %s: %w", s.group, topic, err))
	}
	next := time.Now() // next time to look for pending messages to claim
	for ctx.Err() == nil {
		if !time.Now().Before(next) {
			if err := s.claim(ctx, topic, h); err != nil {
				s.fail(ctx, topic, "claim", err)
				continue
			}
			next = time.Now().Add(s.redelivery / 2)
		}
		res, err := s.client.XReadGroup(ctx, &goredis.XReadGroupArgs{
			Group: s.group, Consumer: s.consumer, Streams: []string{topic, ">"},
			Count: s.batch, Block: blockFor,
		}).Result()
		if errors.Is(err, goredis.Nil) {
			continue
		}
		if err != nil {
			s.fail(ctx, topic, "read", err)
			continue
		}
		for _, st := range res {
			for _, e := range st.Messages {
				s.handle(ctx, topic, h, e)
			}
		}
	}
	return nil
}

// claim takes over entries pending for longer than the redelivery delay
// (failed here, or held by a dead member) and handles them.
func (s *Subscriber) claim(ctx context.Context, topic string, h pubsub.Handler) error {
	start := "0-0"
	for ctx.Err() == nil {
		entries, cursor, err := s.client.XAutoClaim(ctx, &goredis.XAutoClaimArgs{
			Stream: topic, Group: s.group, Consumer: s.consumer,
			MinIdle: s.redelivery, Start: start, Count: s.batch,
		}).Result()
		if err != nil {
			return err
		}
		for _, e := range entries {
			s.handle(ctx, topic, h, e)
		}
		if cursor == "0-0" {
			return nil
		}
		start = cursor
	}
	return nil
}

// handle acks e after h succeeded; on error it stays pending.
func (s *Subscriber) handle(ctx context.Context, topic string, h pubsub.Handler, e goredis.XMessage) {
	msg := fromEntry(topic, e)
	err := call(ctx, h, msg)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("redisstream: handler failed, will redeliver", slog.String("topic", topic),
				slog.String("message_id", msg.ID), slog.Any("error", err))
		}
		return
	}
	if err := s.client.XAck(context.WithoutCancel(ctx), topic, s.group, e.ID).Err(); err != nil {
		s.log.Warn("redisstream: ack failed, will redeliver", slog.String("topic", topic),
			slog.String("message_id", msg.ID), slog.Any("error", err))
	}
}

func (s *Subscriber) fail(ctx context.Context, topic, op string, err error) {
	if ctx.Err() != nil {
		return
	}
	s.log.Warn("redisstream: "+op+" failed, retrying", slog.String("topic", topic), slog.Any("error", err))
	t := time.NewTimer(time.Second)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// call runs h and turns a panic into an error.
func call(ctx context.Context, h pubsub.Handler, msg pubsub.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("redisstream: handler panicked: %v", r)
		}
	}()
	return h(ctx, msg)
}

// unlessStopped returns err, or nil if ctx is canceled: an error caused by
// shutting down is not a failure.
func unlessStopped(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		return err
	}
	return nil
}
