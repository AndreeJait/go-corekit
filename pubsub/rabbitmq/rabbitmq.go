// Package rabbitmq implements the [pubsub.Publisher] and [pubsub.Subscriber]
// ports on RabbitMQ with amqp091-go.
//
//	pub, err := rabbitmq.NewPublisher(ctx, cfg.Rabbit)
//	sub := rabbitmq.NewSubscriber(cfg.Rabbit) // cfg.Rabbit.Group names the queues
//
// # Topology
//
// All messages go through one durable topic exchange (Config.Exchange); the
// message topic is the routing key. Each subscriber group has a durable
// queue named "<group>.<topic>" bound to it, so every group gets every
// message and the members of a group share it.
//
// RabbitMQ drops a message that no queue is bound to. Queues are declared
// when a group first subscribes; to keep messages published before that,
// list the groups in Config.DeclareGroups on the publisher.
//
// # Delivery
//
// Messages are persistent and Publish waits for publisher confirms. A
// message is acked after the handler returned nil; on error it is nacked
// and requeued after the redelivery delay. Publisher and subscriber
// reconnect after the connection is lost.
package rabbitmq

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// HeaderKey is the AMQP header that carries Message.Key. Message.ID is the
// AMQP message-id property.
const HeaderKey = "message-key"

// Config is the RabbitMQ configuration. It has env tags for the config
// package:
//
//	type Config struct {
//		Rabbit rabbitmq.Config `envPrefix:"RABBITMQ_"` // RABBITMQ_URL, RABBITMQ_GROUP, ...
//	}
type Config struct {
	// URL is an AMQP URI, e.g. amqp://guest:guest@localhost:5672/.
	URL string `env:"URL" required:"true"`
	// Exchange is the topic exchange all messages go through.
	Exchange string `env:"EXCHANGE" default:"pubsub"`
	// Group is the subscriber group. Its queue for a topic is "<group>.<topic>".
	Group string `env:"GROUP"`
	// DeclareGroups are groups whose queues the publisher declares and binds
	// before its first publish to a topic, so their messages are kept even
	// if that group has never subscribed yet.
	DeclareGroups []string `env:"DECLARE_GROUPS"`
	// Prefetch is how many unacked messages a subscriber holds; the handler
	// runs on this many goroutines.
	Prefetch int `env:"PREFETCH" default:"10"`
}

func (c Config) exchange() string {
	if c.Exchange == "" {
		return "pubsub"
	}
	return c.Exchange
}

// QueueName returns the queue of group for topic.
func QueueName(group, topic string) string { return group + "." + topic }

// declare declares the exchange, and the queue of group bound to topic when
// group is not empty.
func declare(ch *amqp.Channel, exchange, group, topic string) error {
	if err := ch.ExchangeDeclare(exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange %s: %w", exchange, err)
	}
	if group == "" {
		return nil
	}
	q := QueueName(group, topic)
	if _, err := ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue %s: %w", q, err)
	}
	if err := ch.QueueBind(q, topic, exchange, false, nil); err != nil {
		return fmt.Errorf("bind queue %s: %w", q, err)
	}
	return nil
}

var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher sends messages to RabbitMQ with publisher confirms. It is safe
// for concurrent use (publishes are serialized on one channel). Close it on
// shutdown.
type Publisher struct {
	cfg Config

	mu       sync.Mutex
	conn     *amqp.Connection
	ch       *amqp.Channel
	declared map[string]bool // topics whose group queues are declared
}

// NewPublisher connects to RabbitMQ and declares the exchange.
func NewPublisher(ctx context.Context, cfg Config) (*Publisher, error) {
	p := &Publisher{cfg: cfg, declared: map[string]bool{}}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.channel(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// channel returns an open confirm-mode channel, reconnecting if needed.
// p.mu must be held.
func (p *Publisher) channel(ctx context.Context) (*amqp.Channel, error) {
	if p.ch != nil && !p.ch.IsClosed() {
		return p.ch, nil
	}
	if p.conn == nil || p.conn.IsClosed() {
		conn, err := dial(ctx, p.cfg.URL)
		if err != nil {
			return nil, err
		}
		p.conn = conn
		p.declared = map[string]bool{} // the broker may have lost non-durable state
	}
	ch, err := p.conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("rabbitmq: open channel: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("rabbitmq: confirm mode: %w", err)
	}
	if err := declare(ch, p.cfg.exchange(), "", ""); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("rabbitmq: %w", err)
	}
	p.ch = ch
	return ch, nil
}

// Publish implements [pubsub.Publisher]. It waits until the broker has
// confirmed every message. After a lost connection it reconnects once.
func (p *Publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	for _, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	err := p.publish(ctx, msgs)
	if err != nil && ctx.Err() == nil && (p.ch == nil || p.ch.IsClosed()) {
		err = p.publish(ctx, msgs) // the channel or connection dropped: try once more
	}
	return err
}

func (p *Publisher) publish(ctx context.Context, msgs []pubsub.Message) error {
	ch, err := p.channel(ctx)
	if err != nil {
		return err
	}
	confirms := make([]*amqp.DeferredConfirmation, 0, len(msgs))
	for _, m := range msgs {
		if !p.declared[m.Topic] {
			for _, g := range p.cfg.DeclareGroups {
				if err := declare(ch, p.cfg.exchange(), g, m.Topic); err != nil {
					return fmt.Errorf("rabbitmq: %w", err)
				}
			}
			p.declared[m.Topic] = true
		}
		dc, err := ch.PublishWithDeferredConfirmWithContext(ctx, p.cfg.exchange(), m.Topic, false, false, toPublishing(m))
		if err != nil {
			return fmt.Errorf("rabbitmq: publish to %s: %w", m.Topic, err)
		}
		confirms = append(confirms, dc)
	}
	for _, dc := range confirms {
		ok, err := dc.WaitContext(ctx)
		if err != nil {
			return fmt.Errorf("rabbitmq: wait for confirm: %w", err)
		}
		if !ok {
			return fmt.Errorf("rabbitmq: broker rejected message %d (nack)", dc.DeliveryTag)
		}
	}
	return nil
}

// Close closes the channel and the connection.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		return nil
	}
	return p.conn.CloseDeadline(time.Now().Add(5 * time.Second))
}

// Check returns a health check that reports whether the connection is open.
func (p *Publisher) Check() func(ctx context.Context) error {
	return func(ctx context.Context) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		_, err := p.channel(ctx)
		return err
	}
}

func toPublishing(m pubsub.Message) amqp.Publishing {
	id := m.ID
	if id == "" {
		id = rand.Text()
	}
	h := amqp.Table{}
	for k, v := range m.Headers {
		h[k] = v
	}
	if m.Key != "" {
		h[HeaderKey] = m.Key
	}
	return amqp.Publishing{
		MessageId:    id,
		DeliveryMode: amqp.Persistent,
		Timestamp:    time.Now(),
		Headers:      h,
		Body:         m.Payload,
	}
}

func fromDelivery(d amqp.Delivery) pubsub.Message {
	m := pubsub.Message{ID: d.MessageId, Topic: d.RoutingKey, Payload: d.Body}
	for k, v := range d.Headers {
		s, ok := v.(string)
		if !ok {
			s = fmt.Sprint(v)
		}
		if k == HeaderKey {
			m.Key = s
			continue
		}
		if m.Headers == nil {
			m.Headers = make(map[string]string, len(d.Headers))
		}
		m.Headers[k] = s
	}
	return m
}

func dial(ctx context.Context, url string) (*amqp.Connection, error) {
	type result struct {
		c   *amqp.Connection
		err error
	}
	done := make(chan result, 1)
	go func() {
		c, err := amqp.Dial(url)
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return nil, fmt.Errorf("rabbitmq: dial: %w", r.err)
		}
		return r.c, nil
	case <-ctx.Done():
		go func() {
			if r := <-done; r.c != nil {
				_ = r.c.Close()
			}
		}()
		return nil, fmt.Errorf("rabbitmq: dial: %w", ctx.Err())
	}
}
