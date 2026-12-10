package rabbitmq_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcrabbit "github.com/testcontainers/testcontainers-go/modules/rabbitmq"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/pubsubtest"
	"github.com/AndreeJait/go-corekit/pubsub/rabbitmq"
)

var (
	url       string                      // of the test broker, started once in TestMain
	container *tcrabbit.RabbitMQContainer // to restart the broker
)

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	var err error
	if container, err = tcrabbit.Run(ctx, "rabbitmq:4-alpine"); err != nil {
		log.Fatalf("start rabbitmq: %v", err)
	}
	if url, err = container.AmqpURL(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(container)
	os.Exit(code)
}

func config(group string) rabbitmq.Config {
	return rabbitmq.Config{URL: url, Group: group, DeclareGroups: []string{group}, Prefetch: 10}
}

func TestSuite(t *testing.T) {
	pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		group := "suite-" + strings.ReplaceAll(t.Name(), "/", "-")
		pub, err := rabbitmq.NewPublisher(t.Context(), config(group))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pub.Close() })
		return pub, rabbitmq.NewSubscriber(config(group), rabbitmq.WithRedeliveryDelay(50*time.Millisecond))
	})
}

// Each group gets every message.
func TestGroupsFanOut(t *testing.T) {
	topic := pubsubtest.NewTopic()
	cfg := config("billing")
	cfg.DeclareGroups = []string{"billing", "shipping"}
	pub, err := rabbitmq.NewPublisher(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"billing", "shipping"} {
		got := make(chan pubsub.Message, 1)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			_ = rabbitmq.NewSubscriber(config(g)).Subscribe(ctx, topic, func(_ context.Context, m pubsub.Message) error {
				got <- m
				return nil
			})
		}()
		select {
		case <-got:
		case <-time.After(10 * time.Second):
			t.Fatalf("group %s got nothing", g)
		}
		cancel()
	}
}

// The broker restarts (rabbitmqctl stop_app / start_app): the subscriber
// reconnects and the publisher's next publish works.
func TestSurvivesBrokerRestart(t *testing.T) {
	topic := pubsubtest.NewTopic()
	cfg := config("restart")
	pub, err := rabbitmq.NewPublisher(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()

	got := make(chan string, 10)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- rabbitmq.NewSubscriber(cfg, rabbitmq.WithReconnectDelay(200*time.Millisecond)).Subscribe(ctx, topic,
			func(_ context.Context, m pubsub.Message) error { got <- string(m.Payload); return nil })
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case p := <-got:
			if p != want {
				t.Fatalf("got %q, want %q", p, want)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("no %q within 60s", want)
		}
	}
	if err := pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("before")}); err != nil {
		t.Fatal(err)
	}
	expect("before")

	for _, cmd := range [][]string{{"rabbitmqctl", "stop_app"}, {"rabbitmqctl", "start_app"}} {
		if code, _, err := container.Exec(t.Context(), cmd); err != nil || code != 0 {
			t.Fatalf("%v: code %d, %v", cmd, code, err)
		}
	}
	var perr error
	for range 50 { // the broker needs a moment after start_app
		if perr = pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("after")}); perr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if perr != nil {
		t.Fatalf("publish after restart: %v", perr)
	}
	expect("after")
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Subscribe = %v, want nil", err)
	}
}

func TestErrors(t *testing.T) {
	if err := rabbitmq.NewSubscriber(rabbitmq.Config{URL: url}).Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("no group: want error")
	}
	bad := rabbitmq.Config{URL: "amqp://guest:guest@127.0.0.1:1/", Group: "g"}
	if err := rabbitmq.NewSubscriber(bad).Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("unreachable broker: want error")
	}
	if _, err := rabbitmq.NewPublisher(t.Context(), bad); err == nil {
		t.Fatal("unreachable broker: want error from NewPublisher")
	}
	pub, err := rabbitmq.NewPublisher(t.Context(), config("x"))
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Check()(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func Example() {
	ctx := context.Background()
	cfg := rabbitmq.Config{URL: os.Getenv("RABBITMQ_URL"), Group: "billing", DeclareGroups: []string{"billing"}}
	pub, err := rabbitmq.NewPublisher(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer pub.Close()
	_ = pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: "order-1", Payload: []byte(`{"id":1}`)})

	err = rabbitmq.NewSubscriber(cfg).Subscribe(ctx, "orders.created", func(_ context.Context, m pubsub.Message) error {
		fmt.Println(m.Key, string(m.Payload))
		return nil
	})
	fmt.Println(err)
}
