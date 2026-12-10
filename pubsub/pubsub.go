// Package pubsub is the publish/subscribe port.
//
// Business code publishes with a [Publisher] and consumes with a [Handler];
// main.go picks the adapter (pubsub/memory in this module, or Kafka,
// RabbitMQ, NATS and Redis Streams in their own modules). Every adapter
// passes the shared suite in pubsub/pubsubtest.
//
// # Delivery
//
// Delivery is at least once. A message is acknowledged only after the
// handler returns nil; if the handler returns an error (or the process dies
// first) the message is delivered again later. So handlers must be
// idempotent: the same message can arrive more than once. The idempotency
// package helps with that.
//
// Order is not guaranteed across keys. Some adapters keep order per
// [Message.Key] (Kafka partitions); do not rely on it unless the adapter
// says so.
//
// When several subscribers consume the same topic, each message goes to one
// of them (they share the work, like one Kafka consumer group). How a group
// is named is part of each adapter's config.
package pubsub

import (
	"context"
	"errors"
)

// Message is one event or command.
type Message struct {
	// ID identifies the message. Publishers fill it with a random id when
	// empty. Use it to drop duplicates.
	ID string
	// Topic is where the message is published. Required.
	Topic string
	// Key groups related messages (for example the order id). Adapters that
	// partition use it to keep related messages in order. Optional.
	Key string
	// Payload is the body, usually JSON.
	Payload []byte
	// Headers carry metadata such as trace context. Optional.
	Headers map[string]string
}

// ErrNoTopic is returned by Publish for a message without a topic.
var ErrNoTopic = errors.New("pubsub: message has no topic")

// Publisher sends messages. Implementations are safe for concurrent use.
type Publisher interface {
	// Publish sends the messages. It returns after the broker has accepted
	// all of them, or with an error; on error some may have been sent.
	Publish(ctx context.Context, msgs ...Message) error
}

// Handler processes one message. Return nil to acknowledge it; return an
// error to have it delivered again later.
type Handler func(ctx context.Context, msg Message) error

// Middleware wraps a Handler, for example to add logging or retries.
type Middleware func(Handler) Handler

// Chain applies middlewares to h. The first middleware is the outermost.
func Chain(h Handler, mws ...Middleware) Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// Subscriber consumes messages.
type Subscriber interface {
	// Subscribe calls h for each message on topic until ctx is canceled,
	// then returns nil. It returns an error if it cannot consume (for
	// example the broker is unreachable). It may call h from several
	// goroutines at once.
	Subscribe(ctx context.Context, topic string, h Handler) error
}
