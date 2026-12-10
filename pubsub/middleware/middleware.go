// Package middleware has [pubsub.Middleware] for subscribers: panic
// recovery, logging, in-process retries, dead-lettering and idempotency.
// They work the same on every adapter.
//
// A typical chain, outermost first:
//
//	h := pubsub.Chain(handle,
//		middleware.Log(log),                        // logs the final outcome
//		middleware.DeadLetter(pub),                 // after retries: park the message, ack it
//		middleware.Retry(retry.Policy{MaxAttempts: 5}),
//		middleware.Idempotent(store, 24*time.Hour), // skip messages already handled
//		middleware.Recover(),                       // a panic becomes an error, so it is retried
//	)
//
// Without DeadLetter, a message that keeps failing is delivered again and
// again by the broker (and on Kafka it blocks its partition).
package middleware

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/AndreeJait/go-corekit/idempotency"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/retry"
)

// ErrPanic wraps a panic turned into an error by [Recover].
var ErrPanic = errors.New("pubsub: handler panicked")

// Recover turns a panic in the handler into an error wrapping [ErrPanic],
// so the message is retried or dead-lettered instead of crashing the
// process. The error text includes the panic value and stack.
func Recover() pubsub.Middleware {
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) (err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("%w: %v\n%s", ErrPanic, r, debug.Stack())
				}
			}()
			return next(ctx, msg)
		}
	}
}

// Log logs each handled message: errors at Error level, successes at Debug
// level, with topic, id and duration.
func Log(l *slog.Logger) pubsub.Middleware {
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			start := time.Now()
			err := next(ctx, msg)
			attrs := []slog.Attr{
				slog.String("topic", msg.Topic),
				slog.String("message_id", msg.ID),
				slog.Duration("duration", time.Since(start)),
			}
			if err != nil {
				l.LogAttrs(ctx, slog.LevelError, "pubsub: handler failed", append(attrs, slog.Any("error", err))...)
				return err
			}
			l.LogAttrs(ctx, slog.LevelDebug, "pubsub: handled", attrs...)
			return nil
		}
	}
}

// Retry runs the handler again in the same process, with backoff, before
// giving the error back to the broker. Errors marked with retry.Permanent
// are not retried. See [retry.Policy] for the defaults.
func Retry(p retry.Policy) pubsub.Middleware {
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			return retry.Do(ctx, p, func(ctx context.Context) error { return next(ctx, msg) })
		}
	}
}

// Headers set on dead-lettered messages.
const (
	HeaderDLQTopic = "dlq-topic" // the topic the message came from
	HeaderDLQError = "dlq-error" // the handler's error text
)

// DLQOption configures [DeadLetter].
type DLQOption func(*dlqConfig)

type dlqConfig struct {
	topic func(string) string
}

// WithDLQTopic sets how the dead-letter topic is named from the original
// topic. The default appends ".dlq".
func WithDLQTopic(name func(topic string) string) DLQOption {
	return func(c *dlqConfig) { c.topic = name }
}

// DeadLetter publishes a message whose handler failed to a dead-letter
// topic ("<topic>.dlq" by default) and then acknowledges it, so one bad
// message does not block or loop forever. The copy keeps ID, Key, Payload
// and Headers, plus [HeaderDLQTopic] and [HeaderDLQError].
//
// If publishing to the dead-letter topic fails, both errors are returned and
// the broker delivers the message again. A canceled ctx (shutdown) is not
// dead-lettered.
func DeadLetter(pub pubsub.Publisher, opts ...DLQOption) pubsub.Middleware {
	c := dlqConfig{topic: func(t string) string { return t + ".dlq" }}
	for _, o := range opts {
		o(&c)
	}
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			err := next(ctx, msg)
			if err == nil || ctx.Err() != nil {
				return err
			}
			dead := msg
			dead.Topic = c.topic(msg.Topic)
			dead.Headers = make(map[string]string, len(msg.Headers)+2)
			for k, v := range msg.Headers {
				dead.Headers[k] = v
			}
			dead.Headers[HeaderDLQTopic] = msg.Topic
			dead.Headers[HeaderDLQError] = err.Error()
			if perr := pub.Publish(context.WithoutCancel(ctx), dead); perr != nil {
				return errors.Join(err, fmt.Errorf("pubsub: dead-letter to %s: %w", dead.Topic, perr))
			}
			return nil
		}
	}
}

// IdempotentOption configures [Idempotent].
type IdempotentOption func(*idemConfig)

type idemConfig struct {
	key func(pubsub.Message) string
}

// WithKey sets how the idempotency key is built from a message. The
// default is "<topic>:<id>".
func WithKey(key func(pubsub.Message) string) IdempotentOption {
	return func(c *idemConfig) { c.key = key }
}

// Idempotent runs the handler at most once per message, using
// [idempotency.Do] with store: a duplicate of a message that was already
// handled is acknowledged without calling the handler. While the first
// delivery is still running, a duplicate fails with
// [idempotency.ErrInProgress], so the broker tries it again later.
// Keys are kept for ttl.
func Idempotent(store idempotency.Store, ttl time.Duration, opts ...IdempotentOption) pubsub.Middleware {
	c := idemConfig{key: func(m pubsub.Message) string { return m.Topic + ":" + m.ID }}
	for _, o := range opts {
		o(&c)
	}
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			_, err := idempotency.Do(ctx, store, c.key(msg), ttl, func(ctx context.Context) ([]byte, error) {
				return nil, next(ctx, msg)
			})
			return err
		}
	}
}
