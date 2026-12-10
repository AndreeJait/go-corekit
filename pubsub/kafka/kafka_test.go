package kafka_test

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
	tckafka "github.com/testcontainers/testcontainers-go/modules/kafka"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/kafka"
	"github.com/AndreeJait/go-corekit/pubsub/pubsubtest"
)

// brokers of the test cluster, started once in TestMain.
var brokers []string

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tckafka.Run(ctx, "confluentinc/confluent-local:7.5.0", tckafka.WithClusterID("corekit"))
	if err != nil {
		log.Fatalf("start kafka: %v", err)
	}
	if brokers, err = c.Brokers(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func config(group string) kafka.Config {
	return kafka.Config{Brokers: brokers, Group: group, AutoCreateTopics: true}
}

func TestSuite(t *testing.T) {
	pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		pub, err := kafka.NewPublisher(config(""))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pub.Close)
		group := "suite-" + strings.ReplaceAll(t.Name(), "/", "-")
		return pub, kafka.NewSubscriber(config(group), kafka.WithRedeliveryDelay(50*time.Millisecond))
	})
}

func TestKeyKeepsOrder(t *testing.T) {
	pub, err := kafka.NewPublisher(config(""))
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	topic := pubsubtest.NewTopic()
	var msgs []pubsub.Message
	for i := range 20 {
		msgs = append(msgs, pubsub.Message{Topic: topic, Key: "order-1", Payload: []byte(fmt.Sprint(i))})
	}
	if err := pub.Publish(t.Context(), msgs...); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 20)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- kafka.NewSubscriber(config("order")).Subscribe(ctx, topic, func(_ context.Context, m pubsub.Message) error {
			got <- string(m.Payload)
			return nil
		})
	}()
	for i := range 20 {
		select {
		case p := <-got:
			if p != fmt.Sprint(i) {
				t.Fatalf("message %d has payload %s: order lost", i, p)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("got %d of 20", i)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A second subscriber in the same group starts after the first committed:
// it gets nothing already handled.
func TestCommittedOffsetsSurviveRestart(t *testing.T) {
	pub, err := kafka.NewPublisher(config(""))
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	topic := pubsubtest.NewTopic()
	run := func(want int) []string {
		var got []string
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		ch := make(chan string, 10)
		go func() {
			done <- kafka.NewSubscriber(config("restart")).Subscribe(ctx, topic, func(_ context.Context, m pubsub.Message) error {
				ch <- string(m.Payload)
				return nil
			})
		}()
		deadline := time.After(30 * time.Second)
		for len(got) < want {
			select {
			case p := <-ch:
				got = append(got, p)
			case <-deadline:
				t.Fatalf("got %v, want %d messages", got, want)
			}
		}
		time.Sleep(500 * time.Millisecond) // anything extra would show up now
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		for len(ch) > 0 {
			got = append(got, <-ch)
		}
		return got
	}
	_ = pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("a")})
	if got := run(1); len(got) != 1 || got[0] != "a" {
		t.Fatalf("first run got %v", got)
	}
	_ = pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("b")})
	if got := run(1); len(got) != 1 || got[0] != "b" {
		t.Fatalf("second run got %v, want only b", got)
	}
}

func TestSubscribeErrors(t *testing.T) {
	err := kafka.NewSubscriber(kafka.Config{Brokers: brokers}).Subscribe(t.Context(), "t", nil)
	if err == nil || !strings.Contains(err.Error(), "Group") {
		t.Fatalf("no group: err = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err = kafka.NewSubscriber(kafka.Config{Brokers: []string{"127.0.0.1:1"}, Group: "g"}).Subscribe(ctx, "t", nil)
	if ctx.Err() == nil && err == nil {
		t.Fatal("unreachable broker: want error or wait until ctx ends")
	}
}

func TestPublisherCheck(t *testing.T) {
	pub, err := kafka.NewPublisher(config(""))
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Check()(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func Example() {
	cfg := kafka.Config{Brokers: []string{os.Getenv("KAFKA_BROKER")}, Group: "billing"}
	pub, err := kafka.NewPublisher(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer pub.Close()

	ctx := context.Background()
	_ = pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: "order-1", Payload: []byte(`{"id":1}`)})

	sub := kafka.NewSubscriber(cfg)
	err = sub.Subscribe(ctx, "orders.created", func(_ context.Context, m pubsub.Message) error {
		fmt.Println(m.Key, string(m.Payload))
		return nil
	})
	fmt.Println(err)
}
