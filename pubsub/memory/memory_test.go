package memory_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
	"github.com/AndreeJait/go-corekit/pubsub/pubsubtest"
)

func TestSuite(t *testing.T) {
	pubsubtest.Run(t, func(*testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		b := memory.New()
		return b, b
	})
}

func TestSubscribersShareMessages(t *testing.T) {
	b := memory.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var a, c atomic.Int32
	slow := func(n *atomic.Int32) pubsub.Handler {
		return func(context.Context, pubsub.Message) error { n.Add(1); time.Sleep(time.Millisecond); return nil }
	}
	go func() { _ = b.Subscribe(ctx, "t", slow(&a)) }()
	go func() { _ = b.Subscribe(ctx, "t", slow(&c)) }()
	for range 100 {
		_ = b.Publish(ctx, pubsub.Message{Topic: "t"})
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.Load()+c.Load() < 100 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a.Load()+c.Load() != 100 || a.Load() == 0 || c.Load() == 0 {
		t.Fatalf("a=%d c=%d, want 100 in total shared by both", a.Load(), c.Load())
	}
}

func TestPanicIsRedelivered(t *testing.T) {
	b := memory.New(memory.WithRedeliveryDelay(time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		_ = b.Subscribe(ctx, "t", func(context.Context, pubsub.Message) error {
			if calls.Add(1) == 1 {
				panic("boom")
			}
			close(done)
			return nil
		})
	}()
	_ = b.Publish(ctx, pubsub.Message{Topic: "t"})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("message not redelivered after panic")
	}
}

func TestCancelKeepsFailedMessage(t *testing.T) {
	b := memory.New(memory.WithRedeliveryDelay(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	handled := make(chan struct{})
	done := make(chan error)
	go func() {
		done <- b.Subscribe(ctx, "t", func(context.Context, pubsub.Message) error {
			close(handled)
			return errors.New("fail")
		})
	}()
	_ = b.Publish(ctx, pubsub.Message{Topic: "t"})
	<-handled
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := b.Pending("t"); n != 1 {
		t.Fatalf("Pending = %d, want the failed message back in the queue", n)
	}
}

func TestPublishCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := memory.New().Publish(ctx, pubsub.Message{Topic: "t"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func Example() {
	broker := memory.New()
	ctx, cancel := context.WithCancel(context.Background())

	_ = broker.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: "order-1", Payload: []byte(`{"id":1}`)})

	_ = broker.Subscribe(ctx, "orders.created", func(_ context.Context, m pubsub.Message) error {
		fmt.Println(m.Key, string(m.Payload))
		cancel() // stop after the first message
		return nil
	})
	// Output:
	// order-1 {"id":1}
}

func ExampleChain() {
	logging := func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, m pubsub.Message) error {
			fmt.Println("handling", m.ID)
			return next(ctx, m)
		}
	}
	h := pubsub.Chain(func(context.Context, pubsub.Message) error { fmt.Println("done"); return nil }, logging)
	_ = h(context.Background(), pubsub.Message{ID: "m1"})
	// Output:
	// handling m1
	// done
}
