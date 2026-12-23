// Package fake is a model for tests. It answers what it is told to, records
// what it was asked, and fails the test when it must not be asked at all.
package fake

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
)

// Backend implements backend.Backend.
type Backend struct {
	Model string
	Where backend.Privacy
	Deep  backend.Depth
	// Takes is how long it thinks before it answers.
	Takes time.Duration
	// Reply gives the pieces of an answer, or how it goes wrong after them.
	// Nil answers "ok".
	Reply func(req backend.Request) ([]string, error)
	// Forbidden, if set, is the test that ends when this backend is asked.
	Forbidden testing.TB

	mu    sync.Mutex
	asked []backend.Request
}

// Name implements backend.Backend, and so do the next three.
func (b *Backend) Name() string { return b.Model }

func (b *Backend) Privacy() backend.Privacy { return b.Where }

func (b *Backend) Depth() backend.Depth { return b.Deep }

func (b *Backend) Chat(ctx context.Context, req backend.Request, emit func(backend.Chunk) error) error {
	if b.Forbidden != nil {
		b.Forbidden.Errorf("%s was asked, and must never be", b.Model)
	}
	b.mu.Lock()
	b.asked = append(b.asked, req)
	takes, reply := b.Takes, b.Reply
	b.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(takes):
	}
	pieces, err := []string{"ok"}, error(nil)
	if reply != nil {
		pieces, err = reply(req)
	}
	out := 0
	for _, p := range pieces {
		if err := emit(backend.Chunk{Content: p}); err != nil {
			return err
		}
		out++
	}
	if err != nil {
		return err
	}
	return emit(backend.Chunk{Done: true, Usage: backend.Usage{InputTokens: 7, OutputTokens: out}})
}

// Set changes how it answers from the next request on, while it is in use.
func (b *Backend) Set(takes time.Duration, reply func(req backend.Request) ([]string, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Takes, b.Reply = takes, reply
}

// Asked is every request it was given, in order.
func (b *Backend) Asked() []backend.Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]backend.Request(nil), b.asked...)
}
