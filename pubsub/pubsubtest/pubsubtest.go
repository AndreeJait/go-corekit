// Package pubsubtest is the shared test suite for [pubsub] adapters.
// Every adapter runs it, so all adapters behave the same:
//
//	func TestSuite(t *testing.T) {
//		pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
//			return newKafkaPublisher(t), newKafkaSubscriber(t)
//		})
//	}
//
// Subscribers must treat a panic in the handler like an error (the message
// is delivered again), and must allow several Subscribe calls at once on
// different topics.
//
// Each sub-test uses its own random topic (letters, digits and "-") and
// publishes before it subscribes, so subscribers must read a new topic from
// its start. Adapters that need topics created in advance should create
// them in the factory or on first use.
package pubsubtest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/middleware"
	"github.com/AndreeJait/go-corekit/retry"
)

// Timeout is how long the suite waits for a message.
var Timeout = 30 * time.Second

// Run runs the suite. newPair is called once per sub-test.
func Run(t *testing.T, newPair func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber)) {
	tests := []struct {
		name string
		fn   func(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string)
	}{
		{"DeliversAllFields", deliversAllFields},
		{"FillsEmptyID", fillsID},
		{"RejectsMissingTopic", missingTopic},
		{"PublishesBatch", batch},
		{"ErrorMeansRedelivery", redelivery},
		{"PanicMeansRedelivery", panicRedelivery},
		{"DeadLetterAfterRetries", deadLetter},
		{"AckedIsNotRedelivered", ackedOnce},
		{"TopicsAreSeparate", separateTopics},
		{"SubscribeReturnsNilOnCancel", returnsOnCancel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pub, sub := newPair(t)
			tt.fn(t, pub, sub, NewTopic())
		})
	}
}

// NewTopic returns a random topic name such as "pubsubtest-k3x...".
func NewTopic() string {
	return "pubsubtest-" + strings.ToLower(rand.Text())[:16]
}

// subscribe runs sub.Subscribe in the background until the test ends and
// checks that it then returns nil.
func subscribe(t *testing.T, sub pubsub.Subscriber, topic string, h pubsub.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sub.Subscribe(ctx, topic, h) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Subscribe returned %v after cancel, want nil", err)
			}
		case <-time.After(Timeout):
			t.Error("Subscribe did not return after cancel")
		}
	})
}

func publish(t *testing.T, pub pubsub.Publisher, msgs ...pubsub.Message) {
	t.Helper()
	if err := pub.Publish(t.Context(), msgs...); err != nil {
		t.Fatalf("Publish: %v", err)
	}
}

// collector records delivered messages and lets the test wait for them.
type collector struct {
	mu   sync.Mutex
	msgs []pubsub.Message
	more chan struct{}
}

func newCollector() *collector { return &collector{more: make(chan struct{}, 1000)} }

func (c *collector) handle(_ context.Context, m pubsub.Message) error {
	c.mu.Lock()
	c.msgs = append(c.msgs, m)
	c.mu.Unlock()
	c.more <- struct{}{}
	return nil
}

// wait blocks until n messages arrived in total, and returns them.
func (c *collector) wait(t *testing.T, n int) []pubsub.Message {
	t.Helper()
	deadline := time.After(Timeout)
	for {
		c.mu.Lock()
		got := append([]pubsub.Message(nil), c.msgs...)
		c.mu.Unlock()
		if len(got) >= n {
			return got
		}
		select {
		case <-c.more:
		case <-deadline:
			t.Fatalf("got %d messages after %v, want %d", len(got), Timeout, n)
		}
	}
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

func deliversAllFields(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	want := pubsub.Message{
		ID: "id-1", Topic: topic, Key: "order-7", Payload: []byte(`{"total":42}`),
		Headers: map[string]string{"traceparent": "00-abc-def-01", "x-tenant": "t1"},
	}
	publish(t, pub, want)
	c := newCollector()
	subscribe(t, sub, topic, c.handle)
	got := c.wait(t, 1)[0]
	if got.ID != want.ID || got.Topic != want.Topic || got.Key != want.Key || string(got.Payload) != string(want.Payload) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	for k, v := range want.Headers {
		if got.Headers[k] != v {
			t.Errorf("header %q = %q, want %q", k, got.Headers[k], v)
		}
	}
}

func fillsID(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	publish(t, pub, pubsub.Message{Topic: topic, Payload: []byte("a")}, pubsub.Message{Topic: topic, Payload: []byte("b")})
	c := newCollector()
	subscribe(t, sub, topic, c.handle)
	got := c.wait(t, 2)
	if got[0].ID == "" || got[1].ID == "" || got[0].ID == got[1].ID {
		t.Fatalf("ids %q, %q: want two different non-empty ids", got[0].ID, got[1].ID)
	}
}

func missingTopic(t *testing.T, pub pubsub.Publisher, _ pubsub.Subscriber, _ string) {
	err := pub.Publish(t.Context(), pubsub.Message{Payload: []byte("x")})
	if !errors.Is(err, pubsub.ErrNoTopic) {
		t.Fatalf("Publish without topic = %v, want ErrNoTopic", err)
	}
}

func batch(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	const n = 50
	msgs := make([]pubsub.Message, n)
	for i := range msgs {
		msgs[i] = pubsub.Message{ID: fmt.Sprint("m", i), Topic: topic, Key: fmt.Sprint("k", i%5), Payload: []byte(fmt.Sprint(i))}
	}
	publish(t, pub, msgs...)
	c := newCollector()
	subscribe(t, sub, topic, c.handle)
	seen := map[string]bool{}
	for _, m := range c.wait(t, n) {
		seen[m.ID] = true
	}
	for _, m := range msgs {
		if !seen[m.ID] {
			t.Errorf("message %s not delivered", m.ID)
		}
	}
}

func redelivery(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	publish(t, pub, pubsub.Message{ID: "r1", Topic: topic, Payload: []byte("x")})
	var mu sync.Mutex
	attempts := 0
	c := newCollector()
	subscribe(t, sub, topic, func(ctx context.Context, m pubsub.Message) error {
		mu.Lock()
		attempts++
		first := attempts == 1
		mu.Unlock()
		if first {
			return errors.New("try again")
		}
		return c.handle(ctx, m)
	})
	if got := c.wait(t, 1)[0]; got.ID != "r1" || string(got.Payload) != "x" {
		t.Fatalf("redelivered %+v", got)
	}
}

func ackedOnce(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	publish(t, pub, pubsub.Message{Topic: topic, Payload: []byte("once")})
	c := newCollector()
	subscribe(t, sub, topic, c.handle)
	c.wait(t, 1)
	time.Sleep(time.Second)
	if n := c.count(); n != 1 {
		t.Fatalf("acked message delivered %d times", n)
	}
}

func separateTopics(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	other := NewTopic()
	publish(t, pub, pubsub.Message{Topic: other, Payload: []byte("other")})
	publish(t, pub, pubsub.Message{Topic: topic, Payload: []byte("mine")})
	c := newCollector()
	subscribe(t, sub, topic, c.handle)
	c.wait(t, 1)
	time.Sleep(500 * time.Millisecond)
	for _, m := range c.wait(t, 1) {
		if string(m.Payload) != "mine" || m.Topic != topic {
			t.Fatalf("got message from another topic: %+v", m)
		}
	}
}

func returnsOnCancel(t *testing.T, _ pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- sub.Subscribe(ctx, topic, func(context.Context, pubsub.Message) error { return nil }) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Subscribe = %v, want nil", err)
		}
	case <-time.After(Timeout):
		t.Fatal("Subscribe did not return after cancel")
	}
}

func panicRedelivery(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	publish(t, pub, pubsub.Message{ID: "p1", Topic: topic, Payload: []byte("x")})
	var attempts atomic.Int32
	c := newCollector()
	subscribe(t, sub, topic, func(ctx context.Context, m pubsub.Message) error {
		if attempts.Add(1) == 1 {
			panic("handler bug")
		}
		return c.handle(ctx, m)
	})
	if got := c.wait(t, 1)[0]; got.ID != "p1" {
		t.Fatalf("redelivered %+v", got)
	}
}

// deadLetter checks the middleware chain on a real broker: a message that
// always fails is retried in process, then published to "<topic>.dlq" and
// acknowledged, so it is not delivered again.
func deadLetter(t *testing.T, pub pubsub.Publisher, sub pubsub.Subscriber, topic string) {
	publish(t, pub, pubsub.Message{ID: "d1", Topic: topic, Key: "k", Payload: []byte("bad")})
	var attempts atomic.Int32
	failing := func(context.Context, pubsub.Message) error {
		attempts.Add(1)
		return errors.New("cannot handle")
	}
	h := pubsub.Chain(failing,
		middleware.DeadLetter(pub),
		middleware.Retry(retry.Policy{MaxAttempts: 2, InitialDelay: 10 * time.Millisecond}),
	)
	dlq := newCollector()
	subscribe(t, sub, topic+".dlq", dlq.handle)
	subscribe(t, sub, topic, h)

	got := dlq.wait(t, 1)[0]
	if got.ID != "d1" || got.Key != "k" || string(got.Payload) != "bad" ||
		got.Headers[middleware.HeaderDLQTopic] != topic || got.Headers[middleware.HeaderDLQError] == "" {
		t.Fatalf("dead letter = %+v", got)
	}
	time.Sleep(time.Second)
	if n := attempts.Load(); n != 2 {
		t.Fatalf("handler ran %d times, want 2 (then dead-lettered and acked)", n)
	}
	if n := dlq.count(); n != 1 {
		t.Fatalf("dead letter delivered %d times, want 1", n)
	}
}
