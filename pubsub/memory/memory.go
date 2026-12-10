// Package memory is an in-memory pub/sub broker for tests and for wiring a
// service without a real broker. It implements both [pubsub.Publisher] and
// [pubsub.Subscriber].
//
// Each topic is a queue: messages published before anyone subscribes wait
// in it, and several Subscribe calls on one topic share the messages. A
// message whose handler returns an error goes back to the end of the queue
// after the redelivery delay. Messages are lost when the process exits.
package memory

import (
	"context"
	"crypto/rand"
	"maps"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/pubsub"
)

var (
	_ pubsub.Publisher  = (*Broker)(nil)
	_ pubsub.Subscriber = (*Broker)(nil)
)

// DefaultRedeliveryDelay is the wait before a failed message is delivered again.
const DefaultRedeliveryDelay = 50 * time.Millisecond

// Option configures [New].
type Option func(*Broker)

// WithRedeliveryDelay sets the wait before a failed message is delivered
// again. Default [DefaultRedeliveryDelay].
func WithRedeliveryDelay(d time.Duration) Option { return func(b *Broker) { b.redelivery = d } }

// Broker is an in-memory broker. The zero value is not usable; call [New].
type Broker struct {
	redelivery time.Duration

	mu     sync.Mutex
	topics map[string]*queue
}

type queue struct {
	msgs   []pubsub.Message
	signal chan struct{} // closed and replaced when a message is added
}

// New returns an empty Broker.
func New(opts ...Option) *Broker {
	b := &Broker{redelivery: DefaultRedeliveryDelay, topics: map[string]*queue{}}
	for _, o := range opts {
		o(b)
	}
	return b
}

func (b *Broker) queue(topic string) *queue {
	q, ok := b.topics[topic]
	if !ok {
		q = &queue{signal: make(chan struct{})}
		b.topics[topic] = q
	}
	return q
}

// Publish implements [pubsub.Publisher]. Messages are copied.
func (b *Broker) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range msgs {
		if m.ID == "" {
			m.ID = rand.Text()
		}
		b.push(copyMsg(m))
	}
	return nil
}

// push adds m to its topic. b.mu must be held.
func (b *Broker) push(m pubsub.Message) {
	q := b.queue(m.Topic)
	q.msgs = append(q.msgs, m)
	close(q.signal)
	q.signal = make(chan struct{})
}

// pop takes the next message, or returns the channel to wait on.
func (b *Broker) pop(topic string) (pubsub.Message, bool, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.queue(topic)
	if len(q.msgs) == 0 {
		return pubsub.Message{}, false, q.signal
	}
	m := q.msgs[0]
	q.msgs[0] = pubsub.Message{}
	q.msgs = q.msgs[1:]
	return m, true, nil
}

// Subscribe implements [pubsub.Subscriber]. It calls h for one message at a
// time; call Subscribe from several goroutines for parallel handling.
// A panic in h is treated like an error.
func (b *Broker) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	var redeliveries sync.WaitGroup
	defer redeliveries.Wait()
	for {
		m, ok, wait := b.pop(topic)
		if !ok {
			select {
			case <-ctx.Done():
				return nil
			case <-wait:
				continue
			}
		}
		if ctx.Err() != nil { // put it back: it was never handled
			b.requeue(m)
			return nil
		}
		if err := handle(ctx, h, copyMsg(m)); err != nil {
			redeliveries.Go(func() {
				t := time.NewTimer(b.redelivery)
				defer t.Stop()
				select {
				case <-t.C:
				case <-ctx.Done():
				}
				b.requeue(m)
			})
		}
	}
}

func (b *Broker) requeue(m pubsub.Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.push(m)
}

func handle(ctx context.Context, h pubsub.Handler, m pubsub.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errPanic
		}
	}()
	return h(ctx, m)
}

type panicError struct{}

func (panicError) Error() string { return "pubsub/memory: handler panicked" }

var errPanic error = panicError{}

// Pending returns the number of messages waiting in topic.
func (b *Broker) Pending(topic string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if q, ok := b.topics[topic]; ok {
		return len(q.msgs)
	}
	return 0
}

func copyMsg(m pubsub.Message) pubsub.Message {
	if m.Payload != nil {
		m.Payload = append([]byte(nil), m.Payload...)
	}
	if m.Headers != nil {
		m.Headers = maps.Clone(m.Headers)
	}
	return m
}
