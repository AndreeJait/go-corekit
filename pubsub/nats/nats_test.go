package nats_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/testcontainers/testcontainers-go"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/nats"
	"github.com/AndreeJait/go-corekit/pubsub/pubsubtest"
)

// url of the test server (JetStream on), started once in TestMain.
var url string

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tcnats.Run(ctx, "nats:2-alpine")
	if err != nil {
		log.Fatalf("start nats: %v", err)
	}
	if url, err = c.ConnectionString(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func connect(t *testing.T) *natsgo.Conn {
	t.Helper()
	nc, err := nats.Connect(nats.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func pair(t *testing.T, cfg nats.Config) (*nats.Publisher, *nats.Subscriber) {
	t.Helper()
	nc := connect(t)
	pub, err := nats.NewPublisher(nc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := nats.NewSubscriber(nc, cfg, nats.WithRedeliveryDelay(50*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return pub, sub
}

// With Config.Stream, every topic lives in one stream that ops created,
// here "shared.>". The suite's topics get a "shared." prefix on the way in
// and lose it on the way out.
func TestSuiteSharedStream(t *testing.T) {
	js, err := jetstream.New(connect(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "SHARED", Subjects: []string{"shared.>"}}); err != nil {
		t.Fatal(err)
	}
	pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		pub, sub := pair(t, nats.Config{URL: url, Stream: "SHARED", Group: "shared-" + strings.ReplaceAll(t.Name(), "/", "-")})
		return prefixPub{pub}, prefixSub{sub}
	})
}

const prefix = "shared."

type prefixPub struct{ pubsub.Publisher }

func (p prefixPub) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	out := make([]pubsub.Message, len(msgs))
	for i, m := range msgs {
		if m.Topic != "" {
			m.Topic = prefix + m.Topic
		}
		out[i] = m
	}
	return p.Publisher.Publish(ctx, out...)
}

type prefixSub struct{ pubsub.Subscriber }

func (s prefixSub) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	return s.Subscriber.Subscribe(ctx, prefix+topic, func(ctx context.Context, m pubsub.Message) error {
		m.Topic = strings.TrimPrefix(m.Topic, prefix)
		return h(ctx, m)
	})
}

func TestSuite(t *testing.T) {
	pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		return pair(t, nats.Config{URL: url, Group: "suite-" + strings.ReplaceAll(t.Name(), "/", "-")})
	})
}

// Publishing the same ID twice stores one message (JetStream dedup).
func TestDuplicateIDIsDropped(t *testing.T) {
	topic := pubsubtest.NewTopic()
	pub, sub := pair(t, nats.Config{URL: url, Group: "dedup"})
	for range 2 {
		if err := pub.Publish(t.Context(), pubsub.Message{ID: "same", Topic: topic, Payload: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	got := make(chan struct{}, 10)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = sub.Subscribe(ctx, topic, func(context.Context, pubsub.Message) error { got <- struct{}{}; return nil })
	}()
	<-got
	time.Sleep(time.Second)
	if n := len(got); n != 0 {
		t.Fatalf("duplicate delivered (%d extra)", n)
	}
}

func TestErrors(t *testing.T) {
	_, sub := pair(t, nats.Config{URL: url})
	if err := sub.Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("no group: want error")
	}
	_, sub = pair(t, nats.Config{URL: url, Group: "g", Stream: "MISSING"})
	if err := sub.Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("missing stream: want error")
	}
	if _, err := nats.Connect(nats.Config{URL: "nats://127.0.0.1:1"}); err == nil {
		t.Fatal("unreachable server: want error")
	}
	if err := nats.Check(connect(t))(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func Example() {
	cfg := nats.Config{URL: os.Getenv("NATS_URL"), Group: "billing"}
	nc, err := nats.Connect(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()

	ctx := context.Background()
	pub, _ := nats.NewPublisher(nc, cfg)
	_ = pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: "order-1", Payload: []byte(`{"id":1}`)})

	sub, _ := nats.NewSubscriber(nc, cfg)
	err = sub.Subscribe(ctx, "orders.created", func(_ context.Context, m pubsub.Message) error {
		fmt.Println(m.Key, string(m.Payload))
		return nil
	})
	fmt.Println(err)
}
