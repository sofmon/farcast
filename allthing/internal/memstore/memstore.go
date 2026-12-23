// Package memstore is AllThing's storage for tests: a map that can be sealed,
// broken and damaged.
package memstore

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/sofmon/farcast/allthing/store"
)

// Store implements store.Objects. The zero value is empty and unsealed.
type Store struct {
	mu      sync.Mutex
	objects map[string][]byte
	damaged map[string]bool
	err     error
	writes  int
	slip    func(ctx context.Context, op, key string) (done bool, err error)
}

// ErrDown is what a store that does not answer returns.
var ErrDown = errors.New("memstore: no answer")

// Fail makes every call return this error, until Fail(nil). store.ErrSealed
// seals it.
func (s *Store) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Slip has every call ask f first, which may take its time. If f returns an
// error the call fails with it, and is carried out all the same if done: then
// only its answer was lost. op is get, put, delete or list, and key has no
// prefix.
func (s *Store) Slip(f func(ctx context.Context, op, key string) (done bool, err error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slip = f
}

// slipped is what goes wrong with a call. lost is an answer that is not given.
func (s *Store) slipped(ctx context.Context, op, key string) (lost, err error) {
	s.mu.Lock()
	f := s.slip
	s.mu.Unlock()
	if f == nil {
		return nil, nil
	}
	done, err := f(ctx, op, strings.TrimPrefix(key, store.Prefix))
	if done {
		return err, nil
	}
	return nil, err
}

// Damage makes every object whose key holds this text unreadable.
func (s *Store) Damage(part string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.damaged == nil {
		s.damaged = map[string]bool{}
	}
	s.damaged[part] = true
}

// Keys is every key, sorted, and without the prefix.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := slices.Sorted(maps.Keys(s.objects))
	for i, k := range keys {
		keys[i] = strings.TrimPrefix(k, store.Prefix)
	}
	return keys
}

// Writes counts the calls to Put and Delete.
func (s *Store) Writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writes
}

func (s *Store) begin(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasPrefix(key, store.Prefix) {
		return errors.New("memstore: a key outside AllThing's scope")
	}
	return s.err
}

// Get implements store.Objects.
func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if _, err := s.slipped(ctx, "get", key); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.begin(ctx, key); err != nil {
		return nil, err
	}
	data, ok := s.objects[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	for part := range s.damaged {
		if strings.Contains(key, part) {
			return nil, store.ErrDamaged
		}
	}
	return slices.Clone(data), nil
}

// Put implements store.Objects.
func (s *Store) Put(ctx context.Context, key string, data []byte) error {
	lost, err := s.slipped(ctx, "put", key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.begin(ctx, key); err != nil {
		return err
	}
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = slices.Clone(data)
	s.writes++
	return lost
}

// Delete implements store.Objects.
func (s *Store) Delete(ctx context.Context, key string) error {
	lost, err := s.slipped(ctx, "delete", key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.begin(ctx, key); err != nil {
		return err
	}
	delete(s.objects, key)
	s.writes++
	return lost
}

// List implements store.Objects.
func (s *Store) List(ctx context.Context, prefix string) ([]string, error) {
	if _, err := s.slipped(ctx, "list", prefix); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.begin(ctx, prefix); err != nil {
		return nil, err
	}
	var keys []string
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys, nil
}
