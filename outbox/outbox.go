// Package outbox publishes messages reliably from a service that writes to
// a database: the messages are saved in the same transaction as the
// business data, and a [Relay] publishes them to the broker afterwards.
// A crash between the commit and the publish loses nothing: the relay
// publishes the saved messages when it runs again.
//
//	pub := outbox.NewPublisher(store) // store: outbox/postgres or outbox/mysql
//
//	err := txm.WithinTx(ctx, func(ctx context.Context) error {
//		if err := orders.Create(ctx, o); err != nil {
//			return err
//		}
//		return pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: o.ID, Payload: body})
//	})
//
//	a.Add("outbox-relay", outbox.NewRelay(store, kafkaPublisher)) // an app.Component
//
// Delivery is at least once: if the broker accepts a batch but the relay
// dies before deleting it, the batch is published again. Consumers must be
// idempotent anyway (see pubsub).
package outbox

import (
	"context"
	"crypto/rand"
	"log/slog"
	"time"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// Store keeps outgoing messages in the service's database. Implementations
// are safe for concurrent use; several relays may run at once.
type Store interface {
	// Add saves msgs. It joins the transaction in ctx (from a
	// sqldb.TxManager), so the messages are committed or rolled back with
	// the business data. Outside a transaction they are saved at once.
	Add(ctx context.Context, msgs ...pubsub.Message) error
	// Relay takes up to limit saved messages, oldest first, skipping those
	// another relay is working on, and calls publish with them. If publish
	// returns nil they are deleted; otherwise they stay for the next try.
	// It returns how many messages were published.
	Relay(ctx context.Context, limit int, publish func(ctx context.Context, msgs []pubsub.Message) error) (int, error)
}

var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher is a [pubsub.Publisher] that saves messages in a [Store]
// instead of sending them. Business code uses it like any publisher.
type Publisher struct {
	store Store
}

// NewPublisher returns a Publisher that saves to store.
func NewPublisher(store Store) *Publisher { return &Publisher{store: store} }

// Publish saves msgs in the store, in the transaction carried by ctx. It
// fills empty IDs and rejects messages without a topic
// ([pubsub.ErrNoTopic]) before saving anything.
func (p *Publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	out := make([]pubsub.Message, len(msgs))
	for i, m := range msgs {
		if m.Topic == "" {
			return pubsub.ErrNoTopic
		}
		if m.ID == "" {
			m.ID = rand.Text()
		}
		out[i] = m
	}
	if len(out) == 0 {
		return nil
	}
	return p.store.Add(ctx, out...)
}

// Defaults for [NewRelay].
const (
	DefaultInterval  = time.Second
	DefaultBatchSize = 100
)

// RelayOption configures [NewRelay].
type RelayOption func(*Relay)

// WithInterval sets how long the relay waits when the outbox is empty or a
// publish failed. Default [DefaultInterval].
func WithInterval(d time.Duration) RelayOption { return func(r *Relay) { r.interval = d } }

// WithBatchSize sets how many messages are published at once. Default
// [DefaultBatchSize].
func WithBatchSize(n int) RelayOption { return func(r *Relay) { r.batch = n } }

// WithLogger logs failed relay rounds to l. Default slog.Default().
func WithLogger(l *slog.Logger) RelayOption { return func(r *Relay) { r.log = l } }

// Relay moves messages from a [Store] to a broker. It is an app.Component.
type Relay struct {
	store    Store
	pub      pubsub.Publisher
	interval time.Duration
	batch    int
	log      *slog.Logger
}

// NewRelay returns a Relay that publishes messages from store with pub.
func NewRelay(store Store, pub pubsub.Publisher, opts ...RelayOption) *Relay {
	r := &Relay{store: store, pub: pub, interval: DefaultInterval, batch: DefaultBatchSize, log: slog.Default()}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Run relays until ctx is canceled, then returns nil. Full batches are
// followed at once by the next; otherwise it waits for the interval. A
// failed round is logged and tried again after the interval.
func (r *Relay) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		n, err := r.RelayOnce(ctx)
		if err != nil && ctx.Err() == nil {
			r.log.ErrorContext(ctx, "outbox: relay failed", slog.Any("error", err))
		}
		if err == nil && n == r.batch {
			continue // more may be waiting
		}
		t := time.NewTimer(r.interval)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
		}
	}
	return nil
}

// RelayOnce publishes one batch and returns how many messages it published.
func (r *Relay) RelayOnce(ctx context.Context) (int, error) {
	return r.store.Relay(ctx, r.batch, func(ctx context.Context, msgs []pubsub.Message) error {
		return r.pub.Publish(ctx, msgs...)
	})
}
