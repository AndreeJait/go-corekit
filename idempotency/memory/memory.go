// Package memory is an in-memory [idempotency.Store] for tests and
// single-instance services.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/idempotency"
)

var _ idempotency.Store = (*Store)(nil)

type entry struct {
	rec       idempotency.Record
	expiresAt time.Time
}

// Store is an in-memory store. Create it with [New].
type Store struct {
	mu   sync.Mutex
	keys map[string]entry
}

// New returns an empty Store.
func New() *Store { return &Store{keys: map[string]entry{}} }

// Claim implements [idempotency.Store].
func (s *Store) Claim(_ context.Context, key string, ttl time.Duration) (idempotency.Record, bool, error) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.keys[key]; ok && now.Before(e.expiresAt) {
		e.rec.Result = append([]byte(nil), e.rec.Result...)
		return e.rec, false, nil
	}
	for k, e := range s.keys { // drop expired keys so the map stays small
		if !now.Before(e.expiresAt) {
			delete(s.keys, k)
		}
	}
	s.keys[key] = entry{expiresAt: now.Add(ttl)}
	return idempotency.Record{}, true, nil
}

// Complete implements [idempotency.Store].
func (s *Store) Complete(_ context.Context, key string, result []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key] = entry{
		rec:       idempotency.Record{Done: true, Result: append([]byte{}, result...)},
		expiresAt: time.Now().Add(ttl),
	}
	return nil
}

// Release implements [idempotency.Store]. It does nothing for a completed key.
func (s *Store) Release(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.keys[key]; ok && !e.rec.Done {
		delete(s.keys, key)
	}
	return nil
}
