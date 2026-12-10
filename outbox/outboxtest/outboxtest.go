// Package outboxtest is the shared test suite for [outbox.Store] adapters:
//
//	func TestSuite(t *testing.T) {
//		outboxtest.Run(t, func(t *testing.T) (outbox.Store, sqldb.TxManager) {
//			return newStoreWithFreshTable(t), txm
//		})
//	}
//
// The factory must return an empty store (for example a new table) and the
// transaction manager whose transactions the store joins.
package outboxtest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/sqldb"
)

// Run runs the suite. newStore is called once per sub-test.
func Run(t *testing.T, newStore func(t *testing.T) (outbox.Store, sqldb.TxManager)) {
	tests := []struct {
		name string
		fn   func(t *testing.T, s outbox.Store, txm sqldb.TxManager)
	}{
		{"CommitThenRelay", commitThenRelay},
		{"RollbackSavesNothing", rollback},
		{"AddOutsideTx", outsideTx},
		{"PublishErrorKeepsMessages", publishError},
		{"BatchLimitAndOrder", batchOrder},
		{"ConcurrentRelaysPublishOnce", concurrentRelays},
		{"CrashBeforeRelayLosesNothing", crash},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, txm := newStore(t)
			tt.fn(t, s, txm)
		})
	}
}

func msg(i int) pubsub.Message {
	return pubsub.Message{
		ID: fmt.Sprint("m", i), Topic: "orders.created", Key: fmt.Sprint("k", i),
		Payload: []byte(fmt.Sprintf(`{"n":%d}`, i)), Headers: map[string]string{"traceparent": fmt.Sprint("t", i)},
	}
}

// relayAll relays until the store is empty and returns what was published.
func relayAll(t *testing.T, s outbox.Store, limit int) []pubsub.Message {
	t.Helper()
	var out []pubsub.Message
	for {
		n, err := s.Relay(t.Context(), limit, func(_ context.Context, msgs []pubsub.Message) error {
			out = append(out, msgs...)
			return nil
		})
		if err != nil {
			t.Fatalf("Relay: %v", err)
		}
		if n == 0 {
			return out
		}
	}
}

func add(t *testing.T, s outbox.Store, txm sqldb.TxManager, msgs ...pubsub.Message) {
	t.Helper()
	if err := txm.WithinTx(t.Context(), func(ctx context.Context) error { return s.Add(ctx, msgs...) }); err != nil {
		t.Fatalf("Add in tx: %v", err)
	}
}

func commitThenRelay(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	add(t, s, txm, msg(1), msg(2))
	got := relayAll(t, s, 10)
	if len(got) != 2 {
		t.Fatalf("relayed %d, want 2", len(got))
	}
	want := msg(1)
	g := got[0]
	if g.ID != want.ID || g.Topic != want.Topic || g.Key != want.Key || string(g.Payload) != string(want.Payload) ||
		g.Headers["traceparent"] != "t1" {
		t.Fatalf("got %+v\nwant %+v", g, want)
	}
	if again := relayAll(t, s, 10); len(again) != 0 {
		t.Fatalf("relayed %d again, want 0", len(again))
	}
}

func rollback(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if err := s.Add(ctx, msg(1)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WithinTx = %v", err)
	}
	if got := relayAll(t, s, 10); len(got) != 0 {
		t.Fatalf("rolled-back message relayed: %+v", got)
	}
}

func outsideTx(t *testing.T, s outbox.Store, _ sqldb.TxManager) {
	if err := s.Add(t.Context(), msg(1)); err != nil {
		t.Fatal(err)
	}
	if got := relayAll(t, s, 10); len(got) != 1 {
		t.Fatalf("relayed %d, want 1", len(got))
	}
}

func publishError(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	add(t, s, txm, msg(1))
	down := errors.New("broker down")
	n, err := s.Relay(t.Context(), 10, func(context.Context, []pubsub.Message) error { return down })
	if !errors.Is(err, down) || n != 0 {
		t.Fatalf("Relay = %d, %v; want 0 and the publish error", n, err)
	}
	if got := relayAll(t, s, 10); len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("after failed publish relayed %+v, want m1", got)
	}
}

func batchOrder(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	for i := range 5 {
		add(t, s, txm, msg(i))
	}
	n, err := s.Relay(t.Context(), 2, func(_ context.Context, msgs []pubsub.Message) error {
		if len(msgs) != 2 {
			t.Errorf("batch of %d, want 2", len(msgs))
		}
		return nil
	})
	if err != nil || n != 2 {
		t.Fatalf("Relay = %d, %v", n, err)
	}
	got := relayAll(t, s, 2)
	for i, m := range got {
		if want := fmt.Sprint("m", i+2); m.ID != want {
			t.Fatalf("order: got %s at %d, want %s", m.ID, i, want)
		}
	}
}

func concurrentRelays(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	const total = 100
	for i := range total / 10 {
		msgs := make([]pubsub.Message, 10)
		for j := range msgs {
			msgs[j] = msg(i*10 + j)
		}
		add(t, s, txm, msgs...)
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				n, err := s.Relay(t.Context(), 7, func(_ context.Context, msgs []pubsub.Message) error {
					mu.Lock()
					for _, m := range msgs {
						seen[m.ID]++
					}
					mu.Unlock()
					return nil
				})
				if err != nil {
					t.Errorf("Relay: %v", err)
					return
				}
				if n == 0 {
					return
				}
			}
		})
	}
	wg.Wait()
	if len(seen) != total {
		t.Fatalf("published %d distinct messages, want %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("message %s published %d times", id, n)
		}
	}
}

// crash: the business transaction commits, then the process dies before
// any relay runs. A relay started later still publishes the message once.
func crash(t *testing.T, s outbox.Store, txm sqldb.TxManager) {
	add(t, s, txm, msg(1)) // committed; no relay running
	pub := outbox.NewPublisher(s)
	_ = txm.WithinTx(t.Context(), func(ctx context.Context) error {
		return pub.Publish(ctx, pubsub.Message{Topic: "orders.paid", Payload: []byte("p")})
	})
	// "Restart": a new relay sees both messages.
	got := relayAll(t, s, 10)
	if len(got) != 2 || got[0].ID != "m1" || got[1].Topic != "orders.paid" || got[1].ID == "" {
		t.Fatalf("after restart relayed %+v", got)
	}
}
