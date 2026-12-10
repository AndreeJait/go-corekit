package outbox_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
)

// fakeStore is an outbox.Store in memory, without transactions.
type fakeStore struct {
	mu   sync.Mutex
	msgs []pubsub.Message
}

func (s *fakeStore) Add(_ context.Context, msgs ...pubsub.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, msgs...)
	return nil
}

func (s *fakeStore) Relay(ctx context.Context, limit int, publish func(context.Context, []pubsub.Message) error) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := min(limit, len(s.msgs))
	if n == 0 {
		return 0, nil
	}
	if err := publish(ctx, s.msgs[:n]); err != nil {
		return 0, err
	}
	s.msgs = s.msgs[n:]
	return n, nil
}

func (s *fakeStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.msgs)
}

func TestPublisher(t *testing.T) {
	s := &fakeStore{}
	p := outbox.NewPublisher(s)
	if err := p.Publish(t.Context(), pubsub.Message{Topic: "a"}, pubsub.Message{ID: "x", Topic: "b"}); err != nil {
		t.Fatal(err)
	}
	if s.msgs[0].ID == "" || s.msgs[1].ID != "x" {
		t.Fatalf("ids = %q, %q", s.msgs[0].ID, s.msgs[1].ID)
	}
	err := p.Publish(t.Context(), pubsub.Message{Topic: "ok"}, pubsub.Message{})
	if !errors.Is(err, pubsub.ErrNoTopic) || s.len() != 2 {
		t.Fatalf("err = %v, stored = %d; want ErrNoTopic and nothing saved", err, s.len())
	}
	if err := p.Publish(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// failingPub fails the first n publishes.
type failingPub struct {
	mu    sync.Mutex
	fails int
	inner pubsub.Publisher
}

func (f *failingPub) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	f.mu.Lock()
	fail := f.fails > 0
	f.fails--
	f.mu.Unlock()
	if fail {
		return errors.New("broker down")
	}
	return f.inner.Publish(ctx, msgs...)
}

func TestRelayRun(t *testing.T) {
	s := &fakeStore{}
	for i := range 25 {
		_ = s.Add(t.Context(), pubsub.Message{ID: fmt.Sprint(i), Topic: "t"})
	}
	broker := memory.New()
	var logs bytes.Buffer
	r := outbox.NewRelay(s, &failingPub{fails: 1, inner: broker},
		outbox.WithBatchSize(10), outbox.WithInterval(10*time.Millisecond),
		outbox.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	got := make(chan string, 100)
	subCtx, stopSub := context.WithCancel(t.Context())
	defer stopSub()
	go func() {
		_ = broker.Subscribe(subCtx, "t", func(_ context.Context, m pubsub.Message) error { got <- m.ID; return nil })
	}()
	seen := map[string]bool{}
	for len(seen) < 25 {
		select {
		case id := <-got:
			seen[id] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("relayed %d of 25", len(seen))
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if s.len() != 0 {
		t.Fatalf("%d left in store", s.len())
	}
	if !strings.Contains(logs.String(), "broker down") {
		t.Fatalf("failed round not logged: %s", logs.String())
	}
}

func TestRelayOnce(t *testing.T) {
	s := &fakeStore{}
	_ = s.Add(t.Context(), pubsub.Message{Topic: "t"}, pubsub.Message{Topic: "t"})
	r := outbox.NewRelay(s, memory.New())
	if n, err := r.RelayOnce(t.Context()); err != nil || n != 2 {
		t.Fatalf("RelayOnce = %d, %v", n, err)
	}
	if n, err := r.RelayOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RelayOnce on empty = %d, %v", n, err)
	}
}

func Example() {
	store := &fakeStore{} // outbox/postgres or outbox/mysql in a service
	broker := memory.New()
	ctx := context.Background()

	// In business code, inside txm.WithinTx: saved with the business data.
	pub := outbox.NewPublisher(store)
	_ = pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Payload: []byte(`{"id":1}`)})

	// In main.go the relay runs as an app component; here one round.
	n, err := outbox.NewRelay(store, broker).RelayOnce(ctx)
	fmt.Println(n, err)
	// Output: 1 <nil>
}
