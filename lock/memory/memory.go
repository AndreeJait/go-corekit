// Package memory is a [lock.Locker] inside one process, for tests and for
// services with one instance.
package memory

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
	"github.com/AndreeJait/go-corekit/lock"
)

var _ lock.Locker = (*Locker)(nil)

// Locker is an in-process [lock.Locker]. Create it with [New].
type Locker struct {
	clock clock.Clock

	mu    sync.Mutex
	locks map[string]held
}

type held struct {
	token     string
	expiresAt time.Time
}

// Option configures [New].
type Option func(*Locker)

// WithClock sets the clock that decides when locks expire. Default
// clock.Real().
func WithClock(c clock.Clock) Option { return func(l *Locker) { l.clock = c } }

// New returns an empty Locker.
func New(opts ...Option) *Locker {
	l := &Locker{clock: clock.Real(), locks: map[string]held{}}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Lock implements [lock.Locker].
func (l *Locker) Lock(_ context.Context, key string, ttl time.Duration) (lock.Lock, error) {
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if h, ok := l.locks[key]; ok && now.Before(h.expiresAt) {
		return nil, lock.ErrLocked
	}
	for k, h := range l.locks { // drop expired locks so the map stays small
		if !now.Before(h.expiresAt) {
			delete(l.locks, k)
		}
	}
	h := held{token: rand.Text(), expiresAt: now.Add(ttl)}
	l.locks[key] = h
	return &handle{l: l, key: key, token: h.token}, nil
}

type handle struct {
	l     *Locker
	key   string
	token string
}

func (k *handle) Unlock(context.Context) error {
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	if h, ok := k.l.locks[k.key]; ok && h.token == k.token {
		delete(k.l.locks, k.key)
	}
	return nil
}
