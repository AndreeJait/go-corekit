package middleware_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/idempotency"
	"github.com/AndreeJait/go-corekit/idempotency/memory"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/middleware"
	"github.com/AndreeJait/go-corekit/retry"
)

var msg = pubsub.Message{ID: "m1", Topic: "orders", Key: "k", Payload: []byte("p"), Headers: map[string]string{"h": "v"}}

func TestRecover(t *testing.T) {
	h := middleware.Recover()(func(context.Context, pubsub.Message) error { panic("boom") })
	err := h(t.Context(), msg)
	if !errors.Is(err, middleware.ErrPanic) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want ErrPanic with panic value", err)
	}
	ok := middleware.Recover()(func(context.Context, pubsub.Message) error { return nil })
	if err := ok(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
}

func TestLog(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	boom := errors.New("boom")
	_ = middleware.Log(l)(func(context.Context, pubsub.Message) error { return boom })(t.Context(), msg)
	_ = middleware.Log(l)(func(context.Context, pubsub.Message) error { return nil })(t.Context(), msg)
	out := buf.String()
	for _, want := range []string{"level=ERROR", "handler failed", "error=boom", "level=DEBUG", "topic=orders", "message_id=m1"} {
		if !strings.Contains(out, want) {
			t.Errorf("log misses %q:\n%s", want, out)
		}
	}
}

func TestRetry(t *testing.T) {
	var calls atomic.Int32
	h := middleware.Retry(retry.Policy{MaxAttempts: 3, InitialDelay: time.Millisecond})(func(context.Context, pubsub.Message) error {
		if calls.Add(1) < 3 {
			return errors.New("flaky")
		}
		return nil
	})
	if err := h(t.Context(), msg); err != nil || calls.Load() != 3 {
		t.Fatalf("err = %v, calls = %d; want nil after 3", err, calls.Load())
	}
	calls.Store(0)
	perm := middleware.Retry(retry.Policy{MaxAttempts: 3})(func(context.Context, pubsub.Message) error {
		calls.Add(1)
		return retry.Permanent(errors.New("bad payload"))
	})
	if err := perm(t.Context(), msg); err == nil || calls.Load() != 1 {
		t.Fatalf("permanent: err = %v, calls = %d; want error after 1", err, calls.Load())
	}
}

// recorder is a Publisher that records messages, or fails.
type recorder struct {
	msgs []pubsub.Message
	err  error
}

func (r *recorder) Publish(_ context.Context, msgs ...pubsub.Message) error {
	if r.err != nil {
		return r.err
	}
	r.msgs = append(r.msgs, msgs...)
	return nil
}

func TestDeadLetter(t *testing.T) {
	boom := errors.New("boom")
	failing := func(context.Context, pubsub.Message) error { return boom }

	pub := &recorder{}
	if err := middleware.DeadLetter(pub)(failing)(t.Context(), msg); err != nil {
		t.Fatalf("err = %v, want nil (acked after dead-lettering)", err)
	}
	if len(pub.msgs) != 1 {
		t.Fatalf("published %d, want 1", len(pub.msgs))
	}
	d := pub.msgs[0]
	if d.Topic != "orders.dlq" || d.ID != "m1" || d.Key != "k" || string(d.Payload) != "p" ||
		d.Headers["h"] != "v" || d.Headers[middleware.HeaderDLQTopic] != "orders" || d.Headers[middleware.HeaderDLQError] != "boom" {
		t.Fatalf("dead letter = %+v", d)
	}
	if _, ok := msg.Headers[middleware.HeaderDLQTopic]; ok {
		t.Fatal("original message headers were changed")
	}

	custom := &recorder{}
	_ = middleware.DeadLetter(custom, middleware.WithDLQTopic(func(t string) string { return "dead." + t }))(failing)(t.Context(), msg)
	if custom.msgs[0].Topic != "dead.orders" {
		t.Fatalf("topic = %q", custom.msgs[0].Topic)
	}

	down := &recorder{err: errors.New("broker down")}
	if err := middleware.DeadLetter(down)(failing)(t.Context(), msg); !errors.Is(err, boom) || !strings.Contains(err.Error(), "broker down") {
		t.Fatalf("err = %v, want both errors", err)
	}

	ok := &recorder{}
	if err := middleware.DeadLetter(ok)(func(context.Context, pubsub.Message) error { return nil })(t.Context(), msg); err != nil || len(ok.msgs) != 0 {
		t.Fatal("success was dead-lettered")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	shut := &recorder{}
	if err := middleware.DeadLetter(shut)(failing)(ctx, msg); !errors.Is(err, boom) || len(shut.msgs) != 0 {
		t.Fatal("message dead-lettered during shutdown")
	}
}

func TestIdempotent(t *testing.T) {
	store := memory.New()
	var calls atomic.Int32
	h := middleware.Idempotent(store, time.Minute)(func(context.Context, pubsub.Message) error {
		calls.Add(1)
		return nil
	})
	for range 3 {
		if err := h(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
	other := msg
	other.Topic = "payments" // default key includes the topic
	_ = h(t.Context(), other)
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}

	// A failed message is not remembered: the next delivery runs again.
	var tries atomic.Int32
	flaky := middleware.Idempotent(store, time.Minute, middleware.WithKey(func(m pubsub.Message) string { return "custom:" + m.ID }))(
		func(context.Context, pubsub.Message) error {
			if tries.Add(1) == 1 {
				return errors.New("first fails")
			}
			return nil
		})
	_ = flaky(t.Context(), msg)
	if err := flaky(t.Context(), msg); err != nil || tries.Load() != 2 {
		t.Fatalf("err = %v, tries = %d", err, tries.Load())
	}
	if _, claimed, _ := store.Claim(t.Context(), "custom:m1", time.Minute); claimed {
		t.Fatal("WithKey not used")
	}

	// While the first delivery runs, a duplicate gets ErrInProgress.
	started, release := make(chan struct{}), make(chan struct{})
	slow := middleware.Idempotent(memory.New(), time.Minute)(func(context.Context, pubsub.Message) error {
		close(started)
		<-release
		return nil
	})
	go func() { _ = slow(context.Background(), msg) }()
	<-started
	if err := slow(t.Context(), msg); !errors.Is(err, idempotency.ErrInProgress) {
		t.Fatalf("err = %v, want ErrInProgress", err)
	}
	close(release)
}

func Example() {
	pub := &recorder{} // in a service: the same broker adapter you subscribe with
	handle := func(context.Context, pubsub.Message) error { return errors.New("cannot parse payload") }

	h := pubsub.Chain(handle,
		middleware.DeadLetter(pub),
		middleware.Retry(retry.Policy{MaxAttempts: 3, InitialDelay: time.Millisecond}),
		middleware.Recover(),
	)
	err := h(context.Background(), pubsub.Message{ID: "1", Topic: "orders.created"})
	fmt.Println(err, pub.msgs[0].Topic, pub.msgs[0].Headers[middleware.HeaderDLQError])
	// Output: <nil> orders.created.dlq retry: 3 attempts: cannot parse payload
}
