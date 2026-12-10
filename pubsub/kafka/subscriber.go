package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/AndreeJait/go-corekit/pubsub"
)

// DefaultRedeliveryDelay is the wait before a failed record is handled again.
const DefaultRedeliveryDelay = time.Second

var _ pubsub.Subscriber = (*Subscriber)(nil)

// Subscriber consumes topics as a member of a consumer group. Each
// Subscribe call has its own franz-go client.
type Subscriber struct {
	cfg        Config
	extra      []kgo.Opt
	redelivery time.Duration
	log        *slog.Logger
}

// SubscriberOption configures [NewSubscriber].
type SubscriberOption func(*Subscriber)

// WithRedeliveryDelay sets the wait before a failed record is handled
// again. Default [DefaultRedeliveryDelay].
func WithRedeliveryDelay(d time.Duration) SubscriberOption {
	return func(s *Subscriber) { s.redelivery = d }
}

// WithLogger logs handler failures and fetch errors to l. Default
// slog.Default().
func WithLogger(l *slog.Logger) SubscriberOption { return func(s *Subscriber) { s.log = l } }

// WithClientOptions passes extra options to franz-go, for example SASL or
// TLS settings.
func WithClientOptions(opts ...kgo.Opt) SubscriberOption {
	return func(s *Subscriber) { s.extra = append(s.extra, opts...) }
}

// NewSubscriber returns a Subscriber for cfg.Group. A new group starts at
// the oldest record of each partition.
func NewSubscriber(cfg Config, opts ...SubscriberOption) *Subscriber {
	s := &Subscriber{cfg: cfg, redelivery: DefaultRedeliveryDelay, log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Subscribe implements [pubsub.Subscriber]. It returns an error if
// cfg.Group is empty or no broker answers; otherwise it consumes until ctx
// is canceled, commits what was handled, leaves the group and returns nil.
func (s *Subscriber) Subscribe(ctx context.Context, topic string, h pubsub.Handler) error {
	if s.cfg.Group == "" {
		return errors.New("kafka: subscribe: Config.Group is empty")
	}
	c := &consumer{s: s, h: h, workers: map[int32]*worker{}}
	opts := append(s.cfg.clientOpts(),
		kgo.ConsumerGroup(s.cfg.Group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.AutoCommitMarks(),
		kgo.OnPartitionsAssigned(c.assigned),
		kgo.OnPartitionsRevoked(c.revoked),
		kgo.OnPartitionsLost(c.lost),
	)
	cl, err := kgo.NewClient(append(opts, s.extra...)...)
	if err != nil {
		return fmt.Errorf("kafka: new consumer: %w", err)
	}
	c.cl = cl
	if err := cl.Ping(ctx); err != nil {
		cl.Close()
		return unlessStopped(ctx, fmt.Errorf("kafka: subscribe %s: %w", topic, err))
	}
	if s.cfg.AutoCreateTopics {
		if err := createTopic(ctx, cl, topic); err != nil {
			cl.Close()
			return unlessStopped(ctx, err)
		}
	}
	c.poll(ctx)

	// Shutdown: stop the workers, commit what they marked, leave the group.
	c.stopAll()
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := cl.CommitMarkedOffsets(commitCtx); err != nil {
		s.log.Warn("kafka: commit on shutdown", slog.String("topic", topic), slog.Any("error", err))
	}
	cl.Close()
	return nil
}

// consumer is one Subscribe call: a poll loop that hands each partition's
// records to that partition's worker.
type consumer struct {
	s  *Subscriber
	h  pubsub.Handler
	cl *kgo.Client

	mu      sync.Mutex
	workers map[int32]*worker // by partition; one topic per consumer
}

type worker struct {
	recs   chan []*kgo.Record
	cancel context.CancelFunc
	done   chan struct{}
}

func (c *consumer) poll(ctx context.Context) {
	for {
		fetches := c.cl.PollFetches(ctx)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return
		}
		fetches.EachError(func(topic string, p int32, err error) {
			if !errors.Is(err, context.Canceled) {
				c.s.log.Warn("kafka: fetch", slog.String("topic", topic), slog.Int("partition", int(p)), slog.Any("error", err))
			}
		})
		fetches.EachPartition(func(p kgo.FetchTopicPartition) {
			if len(p.Records) == 0 {
				return
			}
			c.mu.Lock()
			w := c.workers[p.Partition]
			c.mu.Unlock()
			if w == nil {
				return // revoked meanwhile; the new owner fetches these again
			}
			select {
			case w.recs <- p.Records:
			case <-w.done:
			case <-ctx.Done():
			}
		})
	}
}

func (c *consumer) assigned(ctx context.Context, _ *kgo.Client, assigned map[string][]int32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, parts := range assigned {
		for _, p := range parts {
			wctx, cancel := context.WithCancel(ctx)
			w := &worker{recs: make(chan []*kgo.Record, 1), cancel: cancel, done: make(chan struct{})}
			c.workers[p] = w
			go c.work(wctx, w)
		}
	}
}

func (c *consumer) revoked(ctx context.Context, cl *kgo.Client, revoked map[string][]int32) {
	c.stop(revoked)
	if err := cl.CommitMarkedOffsets(ctx); err != nil {
		c.s.log.Warn("kafka: commit on revoke", slog.Any("error", err))
	}
}

func (c *consumer) lost(_ context.Context, _ *kgo.Client, lost map[string][]int32) {
	c.stop(lost) // another member owns them now: nothing to commit
}

func (c *consumer) stop(parts map[string][]int32) {
	var ws []*worker
	c.mu.Lock()
	for _, ps := range parts {
		for _, p := range ps {
			if w := c.workers[p]; w != nil {
				ws = append(ws, w)
				delete(c.workers, p)
			}
		}
	}
	c.mu.Unlock()
	for _, w := range ws {
		w.cancel()
		<-w.done
	}
}

func (c *consumer) stopAll() {
	c.mu.Lock()
	parts := map[string][]int32{"": nil}
	for p := range c.workers {
		parts[""] = append(parts[""], p)
	}
	c.mu.Unlock()
	c.stop(parts)
}

// work handles one partition's records in order. A record is marked for
// commit only after the handler succeeded; a failure is retried in place.
func (c *consumer) work(ctx context.Context, w *worker) {
	defer close(w.done)
	for {
		select {
		case <-ctx.Done():
			return
		case recs := <-w.recs:
			for _, r := range recs {
				if !c.handle(ctx, r) {
					return
				}
				c.cl.MarkCommitRecords(r)
			}
		}
	}
}

// handle calls the handler until it succeeds. It returns false if ctx ended
// first.
func (c *consumer) handle(ctx context.Context, r *kgo.Record) bool {
	msg := fromRecord(r)
	for {
		err := call(ctx, c.h, msg)
		if err == nil {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		c.s.log.Error("kafka: handler failed, retrying", slog.String("topic", msg.Topic),
			slog.String("message_id", msg.ID), slog.Int64("offset", r.Offset), slog.Any("error", err))
		sleep(ctx, c.s.redelivery)
		if ctx.Err() != nil {
			return false
		}
	}
}

// call runs h and turns a panic into an error.
func call(ctx context.Context, h pubsub.Handler, msg pubsub.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("kafka: handler panicked: %v", r)
		}
	}()
	return h(ctx, msg)
}

// unlessStopped returns err, or nil if ctx is canceled: an error caused by
// shutting down is not a failure.
func unlessStopped(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		return err
	}
	return nil
}
