package router

import (
	"errors"
	"slices"
	"testing"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/internal/backends/fake"
	"github.com/sofmon/farcast/allthing/policy"
)

var (
	errAsleep = errors.New("asleep")
	errBroken = errors.New("broken")
)

func ask(t *testing.T, r *Router, privacy backend.Privacy, up func(backend.Backend) error) (Served, []string, error) {
	t.Helper()
	var got []string
	if up == nil {
		up = func(backend.Backend) error { return nil }
	}
	s, err := r.Answer(t.Context(), privacy, backend.Casual, backend.Request{Owner: "operator"}, up,
		func(p string) error { got = append(got, p); return nil })
	return s, got, err
}

func build(t *testing.T, first backend.Privacy, private, external *fake.Backend) *Router {
	t.Helper()
	private.Where, private.Deep, external.Where, external.Deep = backend.Private, backend.Focused, backend.External, backend.Deep
	r, err := New(policy.Policy{First: map[backend.Depth]backend.Privacy{backend.Casual: first}, External: map[string]bool{"operator": true}},
		[]backend.Backend{private}, []backend.Backend{external})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func breaks(pieces ...string) func(backend.Request) ([]string, error) {
	return func(backend.Request) ([]string, error) { return pieces, errBroken }
}

// Whatever happens to it inside, a private request is never tried outside.
func TestAPrivateRequestIsNeverTriedOutside(t *testing.T) {
	r := build(t, backend.External, &fake.Backend{Reply: breaks()}, &fake.Backend{Model: "public", Forbidden: t})
	for _, privacy := range []backend.Privacy{backend.Private, "", "External"} {
		if _, _, err := ask(t, r, privacy, nil); !errors.Is(err, errBroken) {
			t.Errorf("%q, broken inside: %v", privacy, err)
		}
		if _, _, err := ask(t, r, privacy, func(backend.Backend) error { return errAsleep }); !errors.Is(err, errAsleep) {
			t.Errorf("%q, asleep inside: %v", privacy, err)
		}
	}
}

func TestARequestThatMayLeaveTriesTheNext(t *testing.T) {
	// Asleep inside: outside answers.
	r := build(t, backend.Private, &fake.Backend{}, &fake.Backend{Reply: func(backend.Request) ([]string, error) { return []string{"from ", "outside"}, nil }})
	s, got, err := ask(t, r, backend.External, func(b backend.Backend) error {
		if b.Privacy() == backend.Private {
			return errAsleep
		}
		return nil
	})
	if err != nil || s.Privacy != backend.External || s.Depth != backend.Deep || s.Usage.OutputTokens != 2 || !slices.Equal(got, []string{"from ", "outside"}) {
		t.Errorf("got %+v, %q, %v", s, got, err)
	}
	// Broken outside, answered inside: the content has left all the same.
	r = build(t, backend.External, &fake.Backend{}, &fake.Backend{Reply: breaks()})
	if s, _, err := ask(t, r, backend.External, nil); err != nil || s.Privacy != backend.External || s.Depth != backend.Focused {
		t.Errorf("got %+v, %v", s, err)
	}
	// Broken in the middle of a sentence: nobody else finishes it.
	inside := &fake.Backend{}
	r = build(t, backend.External, inside, &fake.Backend{Reply: breaks("half a ")})
	if _, got, err := ask(t, r, backend.External, nil); !errors.Is(err, errBroken) || len(got) != 1 || len(inside.Asked()) != 0 {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestNobodyMayAnswer(t *testing.T) {
	r, err := New(policy.Policy{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ask(t, r, backend.External, nil); !errors.Is(err, ErrRefused) {
		t.Errorf("got %v", err)
	}
	inside, outside := &fake.Backend{Where: backend.Private}, &fake.Backend{Where: backend.External}
	if _, err := New(policy.Policy{}, []backend.Backend{outside}, nil); err == nil {
		t.Error("a backend outside was taken as private")
	}
	if _, err := New(policy.Policy{}, nil, []backend.Backend{inside}); err == nil {
		t.Error("a private backend was taken as external")
	}
}
