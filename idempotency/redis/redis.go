// Package redis is an [idempotency.Store] on Redis with go-redis v9.
//
//	store := redis.New(client) // any goredis.UniversalClient
//	res, err := idempotency.Do(ctx, store, "pay:"+key, 24*time.Hour, charge)
//
// Keys expire through Redis TTLs, so nothing needs cleaning up. Claim and
// Release run as Lua scripts, so they are atomic. Like any Redis data, keys
// can be lost if Redis restarts without persistence; use the Postgres store
// when that matters.
package redis

import (
	"context"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/AndreeJait/go-corekit/idempotency"
)

// DefaultPrefix is put in front of every key unless [WithPrefix] is given.
const DefaultPrefix = "idempotency:"

// Stored values: "0" while in progress, "1" followed by the result when done.
const (
	inProgress = "0"
	done       = "1"
)

// claimScript sets the key if it is free and returns {1}; otherwise it
// returns {0, value}.
var claimScript = goredis.NewScript(`
if redis.call('SET', KEYS[1], ARGV[1], 'NX', 'PX', ARGV[2]) then
	return {1}
end
return {0, redis.call('GET', KEYS[1])}
`)

// releaseScript deletes the key only while it is in progress.
var releaseScript = goredis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0
`)

var _ idempotency.Store = (*Store)(nil)

// Store is an [idempotency.Store] on Redis. It is safe for concurrent use.
type Store struct {
	client goredis.UniversalClient
	prefix string
}

// Option configures [New].
type Option func(*Store)

// WithPrefix puts prefix in front of every key instead of [DefaultPrefix].
func WithPrefix(prefix string) Option { return func(s *Store) { s.prefix = prefix } }

// New returns a Store that keeps keys in client. Close the client yourself.
func New(client goredis.UniversalClient, opts ...Option) *Store {
	s := &Store{client: client, prefix: DefaultPrefix}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Claim implements [idempotency.Store].
func (s *Store) Claim(ctx context.Context, key string, ttl time.Duration) (idempotency.Record, bool, error) {
	res, err := claimScript.Run(ctx, s.client, []string{s.prefix + key}, inProgress, millis(ttl)).Slice()
	if err != nil {
		return idempotency.Record{}, false, fmt.Errorf("idempotency redis: claim: %w", err)
	}
	if n, _ := res[0].(int64); n == 1 {
		return idempotency.Record{}, true, nil
	}
	var v string
	if len(res) > 1 {
		v, _ = res[1].(string)
	}
	if v == "" || v[:1] == inProgress {
		return idempotency.Record{}, false, nil
	}
	return idempotency.Record{Done: true, Result: []byte(v[1:])}, false, nil
}

// Complete implements [idempotency.Store].
func (s *Store) Complete(ctx context.Context, key string, result []byte, ttl time.Duration) error {
	v := append([]byte(done), result...)
	if err := s.client.Set(ctx, s.prefix+key, v, time.Duration(millis(ttl))*time.Millisecond).Err(); err != nil {
		return fmt.Errorf("idempotency redis: complete: %w", err)
	}
	return nil
}

// Release implements [idempotency.Store]. It does nothing for a completed key.
func (s *Store) Release(ctx context.Context, key string) error {
	err := releaseScript.Run(ctx, s.client, []string{s.prefix + key}, inProgress).Err()
	if err != nil && !errors.Is(err, goredis.Nil) {
		return fmt.Errorf("idempotency redis: release: %w", err)
	}
	return nil
}

// millis rounds ttl up to whole milliseconds, at least 1: Redis rejects 0.
func millis(ttl time.Duration) int64 {
	ms := (ttl + time.Millisecond - 1) / time.Millisecond
	return max(int64(ms), 1)
}
