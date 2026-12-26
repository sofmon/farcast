package order_test

import (
	"context"
	"crypto/elliptic"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
)

type reply func(http.ResponseWriter, *http.Request)

func status(code int, header ...string) reply {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(code)
	}
}

func fails(code int, kind string) reply {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, `{"type":"urn:ietf:params:acme:error:%s","detail":%q,"status":%d}`, kind, ordertest.Marker, code)
	}
}

func text(s string) reply {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, s) }
}

// first gives the first n requests for a path another answer. The authority
// does not see them.
func (w *world) first(n int64, path string, what reply) (asked *atomic.Int64) {
	asked = new(atomic.Int64)
	before := w.authority.Before
	w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, path) {
			if asked.Add(1) <= n {
				what(rw, r)
				return true
			}
		}
		return before != nil && before(rw, r)
	}
	return asked
}

// Once the certificate may have been made, no bad answer loses it.
func TestAfterTheLastRequest(t *testing.T) {
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "5000")
		_, _ = fmt.Fprint(w, "-----BEGIN CERTIFICATE-----\nMIIB")
		panic(http.ErrAbortHandler)
	}
	for name, what := range map[string]reply{
		"too many":             status(429, "Retry-After", "2"),
		"too many, for long":   status(429, "Retry-After", "7200"),
		"not there yet":        status(404),
		"nothing":              status(200),
		"no JSON":              text("<html>"),
		"cut in the middle":    cut,
		"down":                 status(503),
		"an error of its own":  fails(500, "serverInternal"),
		"something unheard of": fails(400, "teapot"),
		"unauthorized":         fails(401, "unauthorized"),
	} {
		for _, path := range []string{"/cert/", "/order/"} {
			t.Run(name+" at "+path, func(t *testing.T) {
				for _, lost := range []bool{false, true} {
					in(t, func(w *world) {
						w.authority.Lost = lost
						key := newKey(t, elliptic.P384())
						// Only what comes after the last request.
						w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
							if strings.HasPrefix(r.URL.Path, "/finalize/") {
								w.authority.Before = nil
								w.first(4, path, what)
							}
							return false
						}
						began := time.Now()
						chain, err := w.client.Order(w.Context(), hostname, key)
						w.good(chain, err, key)
						if n, took := len(w.authority.Issued()), time.Since(began); n != 1 || took > 2*time.Minute {
							t.Errorf("%d certificates in %v", n, took)
						}
					})
				}
			})
		}
	}
}

// The last request itself did not arrive, or was refused.
func TestTheLastRequest(t *testing.T) {
	for name, what := range map[string]reply{
		"down": status(503), "too many": status(429), "too early": fails(403, "orderNotReady"), "nothing": status(200),
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.first(6, "/finalize/", what)
				key := newKey(t, elliptic.P384())
				chain, err := w.client.Order(w.Context(), hostname, key)
				w.good(chain, err, key)
				if n := len(w.authority.Issued()); n != 1 {
					t.Errorf("%d certificates", n)
				}
			})
		})
	}
	for kind, want := range map[string]certstatus.Problem{"caa": certstatus.Refused, "badCSR": certstatus.Other, "rejectedIdentifier": certstatus.Refused} {
		in(t, func(w *world) {
			asked := w.first(1<<30, "/finalize/", fails(403, kind))
			began := time.Now()
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, want)
			if took := time.Since(began); asked.Load() != 1 || took > 30*time.Second {
				t.Errorf("%s: it was asked %d times in %v", kind, asked.Load(), took)
			}
			if e := (*order.Error)(nil); !errors.As(err, &e) || e.Unplaced {
				t.Errorf("%s: %+v", kind, e)
			}
		})
	}
	// Nothing but bad answers: it ends when the caller wants it to.
	in(t, func(w *world) {
		ctx, cancel := context.WithTimeout(w.Context(), 10*time.Minute)
		defer cancel()
		asked := w.first(1<<30, "/cert/", status(404))
		began := time.Now()
		_, err := w.client.Order(ctx, hostname, newKey(t, elliptic.P384()))
		if err == nil || time.Since(began) != 10*time.Minute || asked.Load() > 250 {
			t.Errorf("%v after %v and %d requests", err, time.Since(began), asked.Load())
		}
		noWords(t, err)
	})
}

// Why the authority's look at the hostname failed is its own reason.
func TestWhyALookFailed(t *testing.T) {
	for kind, want := range map[string]certstatus.Problem{
		"unauthorized": certstatus.Refused, "incorrectResponse": certstatus.Refused, "caa": certstatus.Refused, "teapot": certstatus.Refused,
		"dns": certstatus.TheirDNS, "serverInternal": certstatus.NoWay, "rateLimited": certstatus.TooMany,
	} {
		in(t, func(w *world) {
			w.authority.Allows = func(string, string) bool { return false }
			w.authority.Why = kind
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, want)
		})
	}
	for _, state := range []string{"deactivated", "expired", "revoked"} {
		in(t, func(w *world) {
			w.authority.State = state
			asked, began := w.first(0, "/", nil), time.Now()
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, certstatus.Other)
			if took := time.Since(began); took > time.Minute || asked.Load() > 12 {
				t.Errorf("%s: %d requests in %v", state, asked.Load(), took)
			}
		})
	}
	in(t, func(w *world) { // it is no end, whatever it is
		w.authority.State = "resting"
		ctx, cancel := context.WithTimeout(w.Context(), 10*time.Minute)
		defer cancel()
		if _, err := w.client.Order(ctx, hostname, newKey(t, elliptic.P384())); err == nil {
			t.Error("there is a certificate")
		}
	})
}

// Before anybody has looked at the hostname, a refusal is about the account.
func TestANewOrder(t *testing.T) {
	for name, c := range map[string]struct {
		what  reply
		want  certstatus.Problem
		times int64
	}{
		"unauthorized":        {fails(403, "unauthorized"), certstatus.Account, 1},
		"unauthorized, 401":   {fails(401, "unauthorized"), certstatus.Account, 1},
		"another key":         {fails(400, "malformed"), certstatus.Account, 0},
		"a new agreement":     {fails(403, "userActionRequired"), certstatus.Agreement, 1},
		"down":                {status(503), certstatus.NoWay, 1},
		"an error of its own": {fails(500, "serverInternal"), certstatus.NoWay, 1},
		"a gateway":           {status(504), certstatus.NoWay, 1},
		"too many":            {fails(429, "rateLimited"), certstatus.TooMany, 1},
		"the name":            {fails(400, "rejectedIdentifier"), certstatus.Refused, 0},
	} {
		in(t, func(w *world) {
			asked := w.first(1<<30, "/new-order", c.what)
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, c.want)
			if e := (*order.Error)(nil); !errors.As(err, &e) || !e.Unplaced {
				t.Errorf("%s: %+v", name, e)
			}
			// One that may have been placed is not placed again.
			if c.times != 0 && asked.Load() != c.times {
				t.Errorf("%s: it was asked %d times", name, asked.Load())
			}
		})
	}
	in(t, func(w *world) { // with a real signature by the wrong key
		c := order.New(w.google, w.account, newKey(t, elliptic.P256()), w.way)
		_, err := c.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
		wants(t, err, certstatus.Account)
	})
	in(t, func(w *world) { // the directory, a few times
		w.first(2, "/directory", status(503))
		key := newKey(t, elliptic.P384())
		chain, err := w.client.Order(w.Context(), hostname, key)
		w.good(chain, err, key)
	})
}

// The answer to "look at my hostname now" is not needed.
func TestALostYes(t *testing.T) {
	for _, steps := range []int{0, 5} {
		for name, what := range map[string]reply{"down": status(503), "nothing": status(200), "unheard of": fails(400, "teapot")} {
			in(t, func(w *world) {
				w.authority.Steps = steps
				w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
					if !strings.HasPrefix(r.URL.Path, "/chall/") {
						return false
					}
					w.authority.Before = nil
					w.authority.ServeHTTP(&nowhere{h: http.Header{}}, r) // it does arrive
					w.first(1<<30, "/chall/", what)
					what(rw, r)
					return true
				}
				key := newKey(t, elliptic.P384())
				chain, err := w.client.Order(w.Context(), hostname, key)
				if err != nil {
					t.Errorf("%s, %d steps: %v", name, steps, err)
					return
				}
				w.good(chain, err, key)
			})
		}
	}
	in(t, func(w *world) { // and one that never arrives is no reason to wait for long
		w.first(1<<30, "/chall/", status(503))
		began := time.Now()
		_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
		wants(t, err, certstatus.NoWay)
		if took := time.Since(began); took > time.Minute {
			t.Errorf("it took %v", took)
		}
	})
}

// nowhere takes an answer that is lost on the way.
type nowhere struct{ h http.Header }

func (n *nowhere) Header() http.Header         { return n.h }
func (n *nowhere) WriteHeader(int)             {}
func (n *nowhere) Write(b []byte) (int, error) { return len(b), nil }

// The order is there and counts, so one lost answer does not give it away.
func TestALostAnswerWhileTheyLook(t *testing.T) {
	for _, path := range []string{"/authz/", "/order/"} {
		in(t, func(w *world) {
			w.authority.Steps = 3
			lost := false
			w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
				if !lost && strings.HasPrefix(r.URL.Path, path) {
					lost = true
					w.network.Lose(1)
				}
				return false
			}
			key := newKey(t, elliptic.P384())
			chain, err := w.client.Order(w.Context(), hostname, key)
			w.good(chain, err, key)
			if !lost || w.authority.Orders() != 1 {
				t.Errorf("%s: lost %v, %d orders", path, lost, w.authority.Orders())
			}
		})
		in(t, func(w *world) { // and one that never arrives is no reason to wait for long
			w.authority.Steps = 3
			w.first(1<<30, path, status(503))
			began := time.Now()
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, certstatus.NoWay)
			if took := time.Since(began); took < 20*time.Second || took > 2*time.Minute {
				t.Errorf("%s: it took %v", path, took)
			}
		})
		in(t, func(w *world) { // a clear answer ends it at once
			w.authority.Steps = 3
			w.first(1<<30, path, fails(403, "unauthorized"))
			began := time.Now()
			_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
			wants(t, err, certstatus.Refused)
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("%s: it took %v", path, took)
			}
		})
	}
}

func TestLongHeaders(t *testing.T) {
	in(t, func(w *world) {
		size := 1 << 10
		w.authority.Before = func(rw http.ResponseWriter, _ *http.Request) bool {
			rw.Header().Set("X", strings.Repeat("a", size))
			return false
		}
		if err := w.client.Reach(w.Context()); err != nil {
			t.Error(err)
		}
		size = 200 << 10
		err := order.New(w.google, w.account, w.key, w.way).Reach(w.Context())
		wants(t, err, certstatus.NoWay)
	})
}
