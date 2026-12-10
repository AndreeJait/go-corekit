package redisstream_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/pubsubtest"
	"github.com/AndreeJait/go-corekit/pubsub/redisstream"
)

// client is connected to the test server, started once in TestMain.
var client *goredis.Client

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		log.Fatalf("start redis: %v", err)
	}
	uri, err := c.ConnectionString(ctx)
	if err != nil {
		log.Fatal(err)
	}
	opt, err := goredis.ParseURL(uri)
	if err != nil {
		log.Fatal(err)
	}
	client = goredis.NewClient(opt)
	code := m.Run()
	_ = client.Close()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func TestSuite(t *testing.T) {
	pubsubtest.Run(t, func(t *testing.T) (pubsub.Publisher, pubsub.Subscriber) {
		group := "suite-" + strings.ReplaceAll(t.Name(), "/", "-")
		return redisstream.NewPublisher(client), redisstream.NewSubscriber(client, group, redisstream.WithRedeliveryDelay(100*time.Millisecond))
	})
}

// A member takes a message and dies without acking; another member of the
// group claims it after the redelivery delay.
func TestDeadConsumersMessagesAreClaimed(t *testing.T) {
	topic := pubsubtest.NewTopic()
	if err := redisstream.NewPublisher(client).Publish(t.Context(), pubsub.Message{ID: "orphan", Topic: topic}); err != nil {
		t.Fatal(err)
	}
	// The "dead" member reads the entry and never acks.
	if err := client.XGroupCreateMkStream(t.Context(), topic, "g", "0").Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.XReadGroup(t.Context(), &goredis.XReadGroupArgs{Group: "g", Consumer: "dead", Streams: []string{topic, ">"}}).Err(); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_ = redisstream.NewSubscriber(client, "g", redisstream.WithRedeliveryDelay(200*time.Millisecond)).Subscribe(ctx, topic,
			func(_ context.Context, m pubsub.Message) error { got <- m.ID; return nil })
	}()
	select {
	case id := <-got:
		if id != "orphan" {
			t.Fatalf("got %q", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("orphaned message was not claimed")
	}
}

func TestGroupsFanOut(t *testing.T) {
	topic := pubsubtest.NewTopic()
	_ = redisstream.NewPublisher(client).Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte("x")})
	for _, g := range []string{"billing", "shipping"} {
		got := make(chan struct{}, 1)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			_ = redisstream.NewSubscriber(client, g).Subscribe(ctx, topic, func(context.Context, pubsub.Message) error {
				got <- struct{}{}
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

func TestMaxLen(t *testing.T) {
	topic := pubsubtest.NewTopic()
	pub := redisstream.NewPublisher(client, redisstream.WithMaxLen(10))
	for i := range 500 {
		_ = pub.Publish(t.Context(), pubsub.Message{Topic: topic, Payload: []byte(fmt.Sprint(i))})
	}
	if n := client.XLen(t.Context(), topic).Val(); n >= 500 {
		t.Fatalf("XLEN = %d, want trimmed", n)
	}
}

func TestErrors(t *testing.T) {
	if err := redisstream.NewSubscriber(client, "").Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("empty group: want error")
	}
	down := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer down.Close()
	if err := redisstream.NewSubscriber(down, "g").Subscribe(t.Context(), "t", nil); err == nil {
		t.Fatal("unreachable redis: want error")
	}
	if err := redisstream.NewPublisher(down).Publish(t.Context(), pubsub.Message{Topic: "t"}); err == nil {
		t.Fatal("unreachable redis: want publish error")
	}
}

func Example() {
	client := goredis.NewClient(&goredis.Options{Addr: os.Getenv("REDIS_ADDR")})
	defer client.Close()

	ctx := context.Background()
	pub := redisstream.NewPublisher(client, redisstream.WithMaxLen(100_000))
	_ = pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: "order-1", Payload: []byte(`{"id":1}`)})

	sub := redisstream.NewSubscriber(client, "billing")
	err := sub.Subscribe(ctx, "orders.created", func(_ context.Context, m pubsub.Message) error {
		fmt.Println(m.Key, string(m.Payload))
		return nil
	})
	fmt.Println(err)
}
