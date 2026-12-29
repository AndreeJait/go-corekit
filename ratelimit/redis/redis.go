// Package redis is a [ratelimit.Limiter] on Redis with go-redis v9: all
// instances of a service share one limit per key.
//
//	l := redis.New(client, ratelimit.PerMinute(60)) // any goredis.UniversalClient
//	h := httpx.Chain(api, httpx.RateLimit(l))
//
// Every request is one round trip: a Lua script reads and moves one number
// per key, using the clock of the Redis server, so clock differences
// between instances do not matter. The key expires when its burst is full
// again, so idle clients take no memory.
package redis

import (
	"context"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/AndreeJait/go-corekit/ratelimit"
)

var _ ratelimit.Limiter = (*Limiter)(nil)

// script is GCRA. KEYS[1] holds the time the burst is full again, in
// microseconds since the Unix epoch. ARGV: interval and window (interval *
// burst) in microseconds. It returns allowed, microseconds to wait, and
// microseconds until the burst is full.
//
// Numbers go through %.0f because Lua's tostring keeps only 14 digits.
var script = goredis.NewScript(`
local t = redis.call('TIME')
local now = t[1] * 1000000 + t[2]
local interval, window = tonumber(ARGV[1]), tonumber(ARGV[2])
local full = math.max(tonumber(redis.call('GET', KEYS[1]) or 0), now)
local next = full + interval
local wait = next - now - window
if wait > 0 then
	return {0, string.format('%.0f', wait), string.format('%.0f', full - now)}
end
redis.call('SET', KEYS[1], string.format('%.0f', next), 'PX', math.ceil((next - now) / 1000))
return {1, '0', string.format('%.0f', next - now)}
`)

// Limiter is a [ratelimit.Limiter] on Redis. Create it with [New].
type Limiter struct {
	client   goredis.UniversalClient
	limit    ratelimit.Limit
	interval int64 // microseconds
	prefix   string
}

// Option configures [New].
type Option func(*Limiter)

// WithPrefix replaces the prefix "ratelimit:" put in front of every key.
// Two limiters with different limits need different prefixes, or they count
// the same requests.
func WithPrefix(prefix string) Option { return func(l *Limiter) { l.prefix = prefix } }

// New returns a Limiter that gives every key the same limit. Close the
// client yourself. It panics if the limit is not valid
// ([ratelimit.Limit.Validate]). Intervals are rounded to microseconds.
func New(client goredis.UniversalClient, limit ratelimit.Limit, opts ...Option) *Limiter {
	if err := limit.Validate(); err != nil {
		panic(err)
	}
	l := &Limiter{
		client:   client,
		limit:    limit,
		interval: limit.Interval().Round(time.Microsecond).Microseconds(),
		prefix:   "ratelimit:",
	}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Allow implements [ratelimit.Limiter]. The error is not nil if Redis
// cannot be reached.
func (l *Limiter) Allow(ctx context.Context, key string) (ratelimit.Result, error) {
	burst := int64(l.limit.Size())
	window := l.interval * burst
	v, err := script.Run(ctx, l.client, []string{l.prefix + key}, l.interval, window).Int64Slice()
	if err != nil {
		return ratelimit.Result{}, fmt.Errorf("ratelimit redis: %s: %w", key, err)
	}
	if len(v) != 3 {
		return ratelimit.Result{}, fmt.Errorf("ratelimit redis: %s: unexpected reply %v", key, v)
	}
	res := ratelimit.Result{
		Allowed:    v[0] == 1,
		Limit:      l.limit.Size(),
		RetryAfter: time.Duration(v[1]) * time.Microsecond,
		ResetAfter: time.Duration(v[2]) * time.Microsecond,
	}
	if res.Allowed {
		res.Remaining = int((window - v[2]) / l.interval)
	}
	return res, nil
}
