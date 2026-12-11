// Package redis is a [scheduler.Locker] on Redis with go-redis v9, so a
// job runs once per tick when several instances of a service run the same
// scheduler.
//
//	locker := redis.New(client) // any goredis.UniversalClient
//	s := memory.NewScheduler(memory.WithLocker(locker))
//
// A lock is a key set with SET NX PX and a random token; Unlock deletes it
// only if the token still matches (a Lua script), so an instance whose lock
// expired never frees a lock another instance now holds. On Redis Cluster
// or with replicas, a failover can lose a lock that was just taken (Redis
// replication is asynchronous): a tick may then run twice. Jobs should be
// safe to run twice.
package redis

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/AndreeJait/go-corekit/scheduler"
)

var _ scheduler.Locker = (*Locker)(nil)

// unlockScript deletes the key only if it still holds our token.
var unlockScript = goredis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0
`)

// Locker is a [scheduler.Locker] on Redis. It is safe for concurrent use.
type Locker struct {
	client goredis.UniversalClient
	prefix string
}

// Option configures [New].
type Option func(*Locker)

// WithPrefix puts prefix in front of every key. The scheduler's keys
// already start with "scheduler:"; use a prefix when several services share
// one Redis database and have jobs with the same names.
func WithPrefix(prefix string) Option { return func(l *Locker) { l.prefix = prefix } }

// New returns a Locker that keeps locks in client. Close the client yourself.
func New(client goredis.UniversalClient, opts ...Option) *Locker {
	l := &Locker{client: client}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Lock implements [scheduler.Locker]. ttl is rounded up to whole
// milliseconds. It returns [scheduler.ErrLocked] if the key is held, and a
// wrapped error if Redis cannot be reached.
func (l *Locker) Lock(ctx context.Context, key string, ttl time.Duration) (scheduler.Lock, error) {
	token := rand.Text()
	ok, err := l.client.SetNX(ctx, l.prefix+key, token, max(ttl, time.Millisecond)).Result()
	if err != nil {
		return nil, fmt.Errorf("scheduler redis: lock %s: %w", key, err)
	}
	if !ok {
		return nil, scheduler.ErrLocked
	}
	return &lock{l: l, key: l.prefix + key, token: token}, nil
}

type lock struct {
	l     *Locker
	key   string
	token string
}

// Unlock implements [scheduler.Lock].
func (k *lock) Unlock(ctx context.Context) error {
	err := unlockScript.Run(ctx, k.l.client, []string{k.key}, k.token).Err()
	if err != nil && !errors.Is(err, goredis.Nil) {
		return fmt.Errorf("scheduler redis: unlock %s: %w", k.key, err)
	}
	return nil
}
