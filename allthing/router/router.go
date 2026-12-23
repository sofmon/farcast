// Package router asks the backends that policy allows, in its order, and stops
// at the first that answers. It never adds one.
package router

import (
	"context"
	"errors"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/policy"
)

// ErrRefused: nothing here may answer the request, now or later.
var ErrRefused = errors.New("router: nothing may answer this")

// Router holds the backends in two halves, by where the content goes.
type Router struct {
	policy            policy.Policy
	private, external []backend.Backend
}

// New refuses a backend in the wrong half. Which half it is in is decided once
// here, and not again for each request.
func New(p policy.Policy, private, external []backend.Backend) (*Router, error) {
	for _, b := range private {
		if b.Privacy() != backend.Private {
			return nil, errors.New("router: a backend outside the instance is listed as private")
		}
	}
	for _, b := range external {
		if b.Privacy() != backend.External {
			return nil, errors.New("router: a private backend is listed as external")
		}
	}
	return &Router{policy: p, private: private, external: external}, nil
}

// Private is the half inside the instance.
func (r *Router) Private() []backend.Backend { return r.private }

// Candidates is who may answer.
func (r *Router) Candidates(privacy backend.Privacy, depth backend.Depth, owner string) []backend.Backend {
	return policy.Candidates(privacy, depth, owner, r.policy, r.private, r.external)
}

// Served is what a finished answer says about itself.
type Served struct {
	// Privacy is external as soon as any of the content was sent out, also if
	// a private backend answered in the end.
	Privacy backend.Privacy
	Depth   backend.Depth
	Usage   backend.Usage
}

// Answer asks. up says why a backend cannot be asked now, or nil if it can;
// the reason of the first that cannot is returned if none was asked.
//
// The next candidate is tried only while nothing has been passed on. After
// that a second backend would continue somebody else's sentence. A request or
// an answer that is too long for one may fit another, so that is tried too.
func (r *Router) Answer(ctx context.Context, privacy backend.Privacy, depth backend.Depth, req backend.Request,
	up func(backend.Backend) error, emit func(string) error) (Served, error) {
	served := Served{Privacy: backend.Private}
	failed, asleep := error(nil), error(nil)
	for _, b := range r.Candidates(privacy, depth, req.Owner) {
		if err := up(b); err != nil {
			if asleep == nil {
				asleep = err
			}
			continue
		}
		if b.Privacy() == backend.External {
			served.Privacy = backend.External
		}
		said, done := false, false
		err := b.Chat(ctx, req, func(c backend.Chunk) error {
			if c.Done {
				done, served.Usage = true, c.Usage
				return nil
			}
			if c.Content == "" {
				return nil
			}
			said = true
			return emit(c.Content)
		})
		switch {
		case err == nil && done:
			served.Depth = b.Depth()
			return served, nil
		case err == nil:
			err = errors.New("router: the backend stopped without ending its answer")
		}
		failed = err
		if said || ctx.Err() != nil {
			break
		}
	}
	switch {
	case failed != nil:
		return Served{}, failed
	case asleep != nil:
		return Served{}, asleep
	}
	return Served{}, ErrRefused
}
