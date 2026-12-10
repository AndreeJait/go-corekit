package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// Defaults for [NewSubscriber].
const (
	DefaultRedeliveryDelay = time.Second
	DefaultReconnectDelay  = time.Second
)

var _ pubsub.Subscriber = (*Subscriber)(nil)

// Subscriber consumes the queue of its group. Each Subscribe call has its
// own connection.
type Subscriber struct {
	cfg        Config
	redelivery time.Duration
	reconnect  time.Duration
	log        *slog.Logger
}

// SubscriberOption configures [NewSubscriber].
type SubscriberOption func(*Subscriber)

// WithRedeliveryDelay sets the wait before a failed message is requeued.
// Default [DefaultRedeliveryDelay].
func WithRedeliveryDelay(d time.Duration) SubscriberOption {
	return func(s *Subscriber) { s.redelivery = d }
}

// WithReconnectDelay sets the wait between reconnect attempts. Default
// [DefaultReconnectDelay].
func WithReconnectDelay(d time.Duration) SubscriberOption {
	return func(s *Subscriber) { s.reconnect = d }
}

// WithLogger logs handler failures and reconnects to l. Default
// slog.Default().
func WithLogger(l *slog.Logger) SubscriberOption { return func(s *Subscriber) { s.log = l } }

// NewSubscriber returns a Subscriber for cfg.Group.
func NewSubscriber(cfg Config, opts ...SubscriberOption) *Subscriber {
	s := &Subscriber{cfg: cfg, redelivery: DefaultRedeliveryDelay, reconnect: DefaultReconnectDelay, log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// errLost means the connection or channel closed while consuming.
var errLost = errors.New("rabbitmq: connection lost")

// Subscribe implements [pubsub.Subscriber]. It returns an error if
// cfg.Group is empty or the first connection fails. After that it
// reconnects until ctx is canceled, then returns nil.
func (s *Subscriber) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	if s.cfg.Group == "" {
		return errors.New("rabbitmq: subscribe: Config.Group is empty")
	}
	err := s.consume(ctx, topic, h)
	if ctx.Err() == nil && !errors.Is(err, errLost) {
		return fmt.Errorf("rabbitmq: subscribe %s: %w", topic, err) // never connected
	}
	// Connected once: from now on, reconnect until ctx is canceled.
	for ctx.Err() == nil {
		s.log.Warn("rabbitmq: reconnecting", slog.String("topic", topic), slog.Any("error", err))
		sleep(ctx, s.reconnect)
		if ctx.Err() == nil {
			err = s.consume(ctx, topic, h)
		}
	}
	return nil
}

// closeTimeout bounds closing a connection: on a half-dead connection the
// broker may never answer, and shutdown must not hang.
const closeTimeout = 5 * time.Second

// consume connects, declares the queue and handles deliveries until ctx is
// canceled (returns nil) or the connection drops (returns errLost).
func (s *Subscriber) consume(ctx context.Context, topic string, h pubsub.Handler) error {
	conn, err := dial(ctx, s.cfg.URL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseDeadline(time.Now().Add(closeTimeout)) }()
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	prefetch := max(s.cfg.Prefetch, 1)
	if err := ch.Qos(prefetch, 0, false); err != nil {
		return err
	}
	if err := declare(ch, s.cfg.exchange(), s.cfg.Group, topic); err != nil {
		return err
	}
	deliveries, err := ch.Consume(QueueName(s.cfg.Group, topic), "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))

	// Workers take deliveries until stop is closed, finishing the message
	// they hold. Messages delivered but not taken are requeued by the
	// broker when the connection closes.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range prefetch {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case d, ok := <-deliveries:
					if !ok {
						return
					}
					s.handle(ctx, h, d)
				}
			}
		})
	}
	var result error
	select {
	case <-ctx.Done():
	case e := <-closed:
		result = fmt.Errorf("%w: %w", errLost, e)
	}
	close(stop)
	wg.Wait()
	return result
}

// handle acks d after h succeeded, or requeues it after the redelivery
// delay. Acks on a dropped connection fail silently: the broker requeues
// unacked messages itself.
func (s *Subscriber) handle(ctx context.Context, h pubsub.Handler, d amqp.Delivery) {
	msg := fromDelivery(d)
	err := call(ctx, h, msg)
	if err == nil {
		_ = d.Ack(false)
		return
	}
	if ctx.Err() == nil {
		s.log.Error("rabbitmq: handler failed, requeueing", slog.String("topic", msg.Topic),
			slog.String("message_id", msg.ID), slog.Any("error", err))
		sleep(ctx, s.redelivery)
	}
	_ = d.Nack(false, true)
}

// call runs h and turns a panic into an error.
func call(ctx context.Context, h pubsub.Handler, msg pubsub.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("rabbitmq: handler panicked: %v", r)
		}
	}()
	return h(ctx, msg)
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
