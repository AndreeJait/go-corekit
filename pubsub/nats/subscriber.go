package nats

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// DefaultRedeliveryDelay is the wait before a failed message is delivered again.
const DefaultRedeliveryDelay = time.Second

var _ pubsub.Subscriber = (*Subscriber)(nil)

// Subscriber consumes topics with durable pull consumers.
type Subscriber struct {
	cfg        Config
	streams    *streams
	redelivery time.Duration
	log        *slog.Logger
}

// SubscriberOption configures [NewSubscriber].
type SubscriberOption func(*Subscriber)

// WithRedeliveryDelay sets the wait before a failed message is delivered
// again. Default [DefaultRedeliveryDelay].
func WithRedeliveryDelay(d time.Duration) SubscriberOption {
	return func(s *Subscriber) { s.redelivery = d }
}

// WithLogger logs handler failures to l. Default slog.Default().
func WithLogger(l *slog.Logger) SubscriberOption { return func(s *Subscriber) { s.log = l } }

// NewSubscriber returns a Subscriber on nc for cfg.Group.
func NewSubscriber(nc *natsgo.Conn, cfg Config, opts ...SubscriberOption) (*Subscriber, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, fmt.Errorf("nats: jetstream: %w", err)
	}
	s := &Subscriber{
		cfg:        cfg,
		streams:    &streams{js: js, fixed: cfg.Stream, seen: map[string]jetstream.Stream{}},
		redelivery: DefaultRedeliveryDelay,
		log:        slog.Default(),
	}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// Subscribe implements [pubsub.Subscriber]. It returns an error if
// cfg.Group is empty or the stream or consumer cannot be set up; otherwise
// it consumes until ctx is canceled, lets the handler finish the current
// message and returns nil.
func (s *Subscriber) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	if s.cfg.Group == "" {
		return errors.New("nats: subscribe: Config.Group is empty")
	}
	st, err := s.streams.get(ctx, topic)
	if err != nil {
		return unlessStopped(ctx, err)
	}
	cons, err := st.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       name(s.cfg.Group + "_" + topic),
		FilterSubject: topic,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxAckPending: max(s.cfg.MaxAckPending, 1),
	})
	if err != nil {
		return unlessStopped(ctx, fmt.Errorf("nats: consumer for %s: %w", topic, err))
	}
	cc, err := cons.Consume(func(m jetstream.Msg) { s.handle(ctx, h, m) })
	if err != nil {
		return fmt.Errorf("nats: consume %s: %w", topic, err)
	}
	<-ctx.Done()
	cc.Drain() // stop pulling; the message being handled finishes
	<-cc.Closed()
	return nil
}

func (s *Subscriber) handle(ctx context.Context, h pubsub.Handler, m jetstream.Msg) {
	msg := fromMsg(m)
	err := call(ctx, h, msg)
	if err == nil {
		_ = m.Ack()
		return
	}
	if ctx.Err() != nil {
		_ = m.Nak() // shutting down: let another member take it now
		return
	}
	s.log.Error("nats: handler failed, will redeliver", slog.String("topic", msg.Topic),
		slog.String("message_id", msg.ID), slog.Any("error", err))
	_ = m.NakWithDelay(s.redelivery)
}

// call runs h and turns a panic into an error.
func call(ctx context.Context, h pubsub.Handler, msg pubsub.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("nats: handler panicked: %v", r)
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
