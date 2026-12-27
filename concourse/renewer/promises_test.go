package renewer

import (
	"bytes"
	"crypto/x509"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/concourse/sitecert"
)

// left is what the status says about closed hostnames, as application/hostname.
func (w *world) left() map[string]certstatus.Closed {
	w.Helper()
	all := map[string]certstatus.Closed{}
	for _, a := range w.status().Applications {
		for _, c := range a.Closed {
			all[a.Application+"/"+c.Hostname] = c
		}
	}
	return all
}

// good is how many certificates of closed hostnames the status says are still
// good at an application, and until when.
func (w *world) good(application string) (int, time.Time) {
	w.Helper()
	for _, a := range w.status().Applications {
		if a.Application == application {
			return a.StillGood, a.GoodUntil.Time
		}
	}
	return 0, time.Time{}
}

// broken makes the cluster refuse one kind of call for one object.
func (w *world) broken(verb, object string, code int) {
	w.cluster.fails = func(v, kind, name string) error {
		if v == verb && strings.HasSuffix(kind+" "+name, object) {
			return apiError(code)
		}
		return nil
	}
}

// A hostname that was open at two applications and is closed at both has a
// certificate to revoke in each. The status record can say that.
func TestAHostnameThatMoved(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(second, "web")
		w.publish(shop, "shop")
		w.after(settle + 2*every)
		w.unpublish(second)
		w.after(2 * every)
		w.publish(second, "shop")
		w.after(settle + 2*every)
		w.unpublish(second)
		w.after(2 * every)
		w.orders(4)

		asked := 0
		w.refuseRevocations(&asked)
		w.rekey()
		w.after(2 * every)
		if l := w.left(); len(l) != 2 || l["web/"+second].ToRevoke != 1 || l["shop/"+second].ToRevoke != 1 || l["web/"+second].Until.IsZero() {
			t.Errorf("the status says %+v", l)
		}
		w.is(site, certstatus.Good, "")
		w.is(shop, certstatus.Good, "")
		w.orders(6)
		w.authority.Before = nil
		w.after(time.Hour)
		w.revoked(true, true, true, true, false, false)
		if l := w.left(); len(l) != 0 {
			t.Errorf("the status says %+v", l)
		}
	})
}

// The last hostname of an application is closed while a rekey is not done yet.
// Its certificate is revoked all the same.
func TestAnApplicationThatIsClosedAfterARekey(t *testing.T) {
	t.Parallel()
	closing := func(t *testing.T, between func(*world), then func(*world)) {
		in(t, func(w *world) {
			w.authority.Lasts = 9 * time.Hour
			w.publish(shop, "shop")
			w.after(settle + 2*every)
			between(w)
			w.rekey()
			w.after(3 * every)
			w.unpublish(site)
			w.after(2 * every)
			then(w)
		})
	}
	nothing := func(*world) {}
	t.Run("at once", func(t *testing.T) {
		closing(t, nothing, func(w *world) {
			// Not the second one, which nobody has seen. Its key is gone.
			w.revoked(true, false, false, false)
			if n, _ := w.good("web"); n != 1 || len(w.left()) != 0 || len(w.secret("web").Data) != 1 {
				t.Errorf("the status says %+v, and the Secret has %d files", w.status().Applications, len(w.secret("web").Data))
			}
		})
	})
	t.Run("also when no route is left", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.rekey()
			w.unpublish(site)
			w.after(2 * every)
			w.revoked(true)
			if d := w.status(); len(d.Applications) != 0 || d.Rekey != 1 {
				t.Errorf("the status says %+v", d)
			}
		})
	})
	t.Run("when the Secret cannot be read for a while", func(t *testing.T) {
		asked := 0
		closing(t, func(w *world) { w.refuseRevocations(&asked) }, func(w *world) {
			want := w.left()["web/"+site]
			if want.ToRevoke != 1 {
				t.Fatalf("the status says %+v", w.left())
			}
			w.broken("get", "-web", 403)
			w.after(3 * time.Hour)
			if got := w.left()["web/"+site]; got != want {
				t.Errorf("the status says %+v", got)
			}
			w.cluster.fails, w.authority.Before = nil, nil
			w.after(time.Hour)
			if i := w.authority.Issued(); !i[0].Revoked || len(w.left()) != 0 {
				t.Errorf("%+v, %+v", i[0], w.left())
			}
		})
	})
	t.Run("and its Secret is taken away", func(t *testing.T) {
		asked := 0
		closing(t, func(w *world) { w.refuseRevocations(&asked) }, func(w *world) {
			delete(w.cluster.secrets, "farcast-shop/farcast-certificate-web")
			before := w.log.Len()
			w.after(2 * every)
			if d := w.status(); len(d.Applications) != 1 || strings.Contains(w.log.String()[before:], "cannot be read") {
				t.Errorf("the status says %+v\n%s", d.Applications, w.log)
			}
		})
	})
	t.Run("and the right to read it, for ever", func(t *testing.T) {
		asked := 0
		closing(t, func(w *world) { w.refuseRevocations(&asked) }, func(w *world) {
			w.broken("get", "-web", 403)
			w.after(7 * time.Hour)
			if len(w.status().Applications) != 2 {
				t.Errorf("the status says %+v", w.status().Applications)
			}
			w.after(2 * time.Hour) // then nothing there is good any more
			if d := w.status(); len(d.Applications) != 1 {
				t.Errorf("the status says %+v", d.Applications)
			}
		})
	})
}

// With every hostname there can be, and an authority that takes a minute for
// each, a rekey takes longer than an hour. Nobody closes for that.
func TestARekeyOfMany(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(63)
		w.after(settle + 2*every)
		w.orders(64)
		w.authority.Steps = 20
		w.rekey()
		for range 32 {
			for _, h := range w.record.Routes {
				if w.leaf(h.Hostname, h.Paths[0].Application) == nil {
					t.Fatalf("%s has no certificate", h.Hostname)
				}
			}
			w.after(5 * every)
		}
		if h := w.of(site); h.Rekey != 1 || h.ToRevoke != 0 {
			t.Errorf("it is %+v", h)
		}
		w.orders(128)
	})
	// One that never finishes holds the others up for ever. There the leaked
	// keys go away all the same, after three hours.
	in(t, func(w *world) {
		w.many(30)
		w.after(settle + 2*every)
		w.authority.Steps = 1 << 30
		w.rekey()
		w.after(giveUp + longQueue + orderWithin + 3*every)
		for _, h := range w.record.Routes {
			if w.leaf(h.Hostname, h.Paths[0].Application) != nil {
				t.Errorf("%s still has the key from before", h.Hostname)
			}
		}
	})
}

// The hour counts from the first rekey that a certificate did not survive.
func TestTheHourOfARekey(t *testing.T) {
	t.Parallel()
	refused := func(string, string) bool { return false }
	t.Run("a second rekey does not begin it again", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.authority.Allows = refused
			w.rekey()
			w.after(2 * every)
			closes := w.of(site).Closes
			if left := time.Until(closes.Time); left > giveUp || left < giveUp-3*every {
				t.Errorf("the site closes in %v", left)
			}
			for range 3 {
				w.after(15 * time.Minute)
				w.rekey()
			}
			w.after(every)
			if h := w.of(site); h.Closes != closes {
				t.Errorf("it closes at %v and not at %v", h.Closes, closes)
			}
			w.after(15 * time.Minute)
			if w.leaf(site, "web") != nil {
				t.Error("the key that has leaked is still used")
			}
			if n := strings.Count(w.log.String(), "taken away"); n != 1 || !w.of(site).Closes.IsZero() {
				t.Errorf("the log says it %d times, and the status %+v", n, w.of(site))
			}
		})
	})
	for _, verb := range []string{"get", "patch"} {
		t.Run("without its record: "+verb, func(t *testing.T) {
			in(t, func(w *world) {
				w.after(settle + 2*every)
				w.broken(verb, "farcast-certificates", 403)
				w.rekey()
				w.after(giveUp - 3*every)
				if w.leaf(site, "web") == nil {
					t.Error("it is closed too early")
				}
				w.after(5 * every)
				if w.leaf(site, "web") != nil {
					t.Error("the key that has leaked is still used")
				}
				w.orders(1)
				w.revoked(true)
			})
		})
	}
	t.Run("the Secret cannot be written", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.authority.Allows = refused
			w.rekey()
			w.broken("patch", "-web", 403)
			w.after(24 * time.Hour)
			if strings.Contains(w.log.String(), "taken away") {
				t.Error("the log says that the pair is gone, and it is not")
			}
			if n := strings.Count(w.log.String(), "\n"); n > 5 {
				t.Errorf("the log has %d lines:\n%s", n, w.log)
			}
			w.cluster.fails = nil
			w.after(2 * every)
			if w.leaf(site, "web") != nil {
				t.Error("the key that has leaked is still used")
			}
		})
	})
	// Nobody knows from when a pair with a damaged note is. It gets its hour too.
	t.Run("a damaged note after a rekey", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.rekey()
			w.after(5 * time.Hour)
			w.authority.Allows = refused
			w.secret("web").Data[sitecert.FilesOf(site).Note] = []byte("{}")
			w.after(giveUp - 2*every)
			if w.leaf(site, "web") == nil {
				t.Error("a good pair is gone")
			}
			w.after(4 * every)
			if w.leaf(site, "web") != nil {
				t.Error("it is still there")
			}
		})
	})
}

// The doors need their ten minutes from when they can have the new pair.
func TestARevocationWaitsForTheDoors(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		first := w.leaf(site, "web")
		w.broken("patch", "-web", 500)
		w.rekey()
		w.after(20 * time.Minute)
		w.cluster.fails = nil
		w.after(every)
		if w.leaf(site, "web").Equal(first) {
			t.Fatal("the new pair is not there")
		}
		w.after(changeOver - 2*every)
		w.revoked(false, false)
		w.after(3 * every)
		w.revoked(true, false)
	})
}

// Silence of DNS, the cluster or the account's file does not touch the pause
// after a failure, and news ends it also after that.
func TestAPauseIsKept(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breaks, repairs func(*world)
		state           certstatus.State
		problem         certstatus.Problem
	}{
		"DNS": {
			func(w *world) { w.dns.silent[site] = true }, func(w *world) { w.dns.silent[site] = false },
			certstatus.WaitingForDNS, certstatus.Refused,
		},
		"the Secret": {
			func(w *world) { w.broken("get", "-web", 500) }, func(w *world) { w.cluster.fails = nil },
			certstatus.WaitingToRetry, certstatus.NoWrite,
		},
		"the account": {
			func(w *world) { w.account.Address += "0" }, func(w *world) { w.account.Address = w.record.ACMEAccount },
			certstatus.WaitingToRetry, certstatus.NoKey,
		},
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.authority.Allows = func(string, string) bool { return false }
				w.after(settle + 71*time.Minute)
				w.orders(3)
				want := w.is(site, certstatus.WaitingToRetry, certstatus.Refused)
				for range 20 {
					c.breaks(w)
					w.after(every)
					w.is(site, c.state, c.problem)
					c.repairs(w)
					w.after(every)
					if h := w.is(site, certstatus.WaitingToRetry, certstatus.Refused); h.Next != want.Next || h.Pause != want.Pause {
						t.Fatalf("the next try is at %v and not at %v", h.Next, want.Next)
					}
				}
				w.orders(3)
				w.authority.Allows = nil
				w.record.Revision++
				w.after(every)
				w.orders(4)
				w.is(site, certstatus.Good, "")
			})
		})
	}
}

// Whatever is missing in the first minutes, the authority gets its five to see
// the records, and no order is counted that never was.
func TestTheFirstMinutes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ breaks, repairs func(*world) }{
		"the Secret":  {func(w *world) { w.broken("get", "-web", 500) }, func(w *world) { w.cluster.fails = nil }},
		"the account": {func(w *world) { w.account.Address += "0" }, func(w *world) { w.account.Address = w.record.ACMEAccount }},
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				c.breaks(w)
				w.after(2*every + moment)
				c.repairs(w)
				w.after(settle - 3*every)
				w.orders(0)
				w.after(every)
				w.orders(1)
				if h := w.is(site, certstatus.Good, ""); h.Orders != 1 {
					t.Errorf("%d orders are counted", h.Orders)
				}
			})
		})
	}
}

// The authority says how long it wants to be left alone, or it cannot be
// reached any more in the middle of a look.
func TestTheWayToTheAuthorityCloses(t *testing.T) {
	t.Parallel()
	refuse := func(path string, asked *int) func(http.ResponseWriter, *http.Request) bool {
		return func(rw http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != path {
				return false
			}
			*asked++
			rw.Header().Set("Retry-After", "7200")
			rw.WriteHeader(http.StatusTooManyRequests)
			return true
		}
	}
	t.Run("the directory", func(t *testing.T) {
		in(t, func(w *world) {
			asked := 0
			w.authority.Before = refuse("/directory", &asked)
			w.after(settle + 4*time.Hour)
			if h := w.is(site, certstatus.WaitingToRetry, certstatus.TooMany); asked < 18 || asked > 25 || h.Orders != 0 {
				t.Errorf("it was asked %d times in four hours, and the status is %+v", asked, h)
			}
			w.authority.Before = nil
			w.after(longestAlone + every)
			w.is(site, certstatus.Good, "")
		})
	})
	t.Run("the orders", func(t *testing.T) {
		in(t, func(w *world) {
			w.many(12)
			asked := 0
			w.authority.Before = refuse("/new-order", &asked)
			w.after(settle + 30*every)
			failed := 0
			for _, h := range w.status().Hostnames {
				if h.Orders != 0 {
					t.Errorf("%s has %d orders, and there is none", h.Hostname, h.Orders)
				}
				failed += h.Failures
			}
			// The limit may be about one hostname, so the others try in turn.
			if asked != failed || asked < 2 || asked > 4 {
				t.Errorf("it was asked %d times in half an hour, and %d orders failed", asked, failed)
			}
		})
	})
	t.Run("no answer to an order", func(t *testing.T) {
		in(t, func(w *world) {
			asked := 0
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/new-order" {
					return false
				}
				asked++
				rw.WriteHeader(http.StatusBadGateway)
				return true
			}
			w.after(settle + 24*time.Hour)
			if h := w.is(site, certstatus.WaitingToRetry, certstatus.NoWay); asked < 23 || asked > 26 || h.Orders != 0 || time.Until(h.Next.Time) > noWayPause {
				t.Errorf("it was asked %d times in a day, and the status is %+v", asked, h)
			}
			if n := strings.Count(w.log.String(), "\n"); n > 3 {
				t.Errorf("the log has %d lines:\n%s", n, w.log)
			}
			w.authority.Before = nil
			w.after(noWayPause + every)
			w.is(site, certstatus.Good, "")
		})
	})
}

// An authority that never finishes. A look does not go on for hours, and what
// changes meanwhile is seen.
func TestASlowAuthority(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(12)
		w.authority.Steps = 1 << 30
		w.after(settle + orderWithin - 2*moment)
		w.orders(1)
		w.after(3 * moment)
		n := 0
		for _, h := range w.status().Hostnames {
			switch h.State {
			case certstatus.WaitingToRetry:
				n++
				if h.Failed != certstatus.TooSlow {
					t.Errorf("%+v", h)
				}
			case certstatus.WaitingForTurn:
			default:
				t.Errorf("%+v", h)
			}
		}
		if n != 1 {
			t.Errorf("%d orders have failed", n)
		}
		// Those that have not failed yet come first.
		w.after(12 * (orderWithin + every))
		for _, h := range w.status().Hostnames {
			if h.Failures == 0 && h.State != certstatus.Ordering {
				t.Errorf("nobody has tried %s: %+v", h.Hostname, h)
			}
		}
	})
	// One is closed while others are ordered.
	in(t, func(w *world) {
		w.many(5)
		w.authority.Steps = 10 // about a minute for each
		w.after(settle + 2*every)
		w.is("h4.example", certstatus.Settling, "")
		w.unpublish("h4.example")
		w.after(time.Hour)
		w.orders(5)
		for _, i := range w.authority.Issued() {
			if i.Hostname == "h4.example" {
				t.Error("a closed hostname got a certificate")
			}
		}
	})
}

func TestAHostnameThatIsOpenedAgainAndAgain(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Allows = func(string, string) bool { return false }
		// Not close to midnight in UTC.
		w.after(2 * time.Hour)
		for range 30 {
			w.unpublish(site)
			w.after(2 * every)
			w.publish(site, "web")
			w.after(settle + 2*every)
		}
		w.orders(mostADay)
	})
}

// `publish rekey --account`: what the new account may revoke, and what not.
func TestWhatANewAccountMayRevoke(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 30 * time.Hour
		w.publish(second, "web")
		w.after(settle + 2*every)
		w.unpublish(second)
		w.after(2 * every)
		// So `rekey --account` can say beforehand what it takes away.
		if n, until := w.good("web"); n != 1 || !until.After(time.Now()) || len(w.left()) != 0 {
			t.Errorf("%d are still good, until %v, and %+v are left", n, until, w.left())
		}
		w.account = w.newAccount()
		w.record.ACMEAccount = w.account.Address
		w.rekey()
		asked := 0
		w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/revoke" {
				asked++
			}
			return false
		}
		w.after(3 * time.Hour)
		if asked != 0 {
			t.Errorf("it was asked %d times before the new account had a certificate", asked)
		}
		w.dns.account[site] = w.account.Address
		w.after(settle + changeOver + 3*every)
		w.revoked(true, false, false)
		// The closed one never gets an order of the new account, so nobody waits
		// for its certificate, which stays good until it ends.
		h := w.is(site, certstatus.Good, "")
		if n, _ := w.good("web"); asked != 1 || h.Rekey != 1 || h.ToRevoke != 0 || len(w.left()) != 0 || n != 1 {
			t.Errorf("it was asked %d times. The status says %+v and %+v, and %d still good", asked, h, w.left(), n)
		}
		// The application is closed too. `publish rm` need not wait, and can say
		// until when the certificate is good.
		w.unpublish(site)
		w.after(2 * every)
		if n, until := w.good("web"); n != 2 || until.Before(time.Now()) || len(w.left()) != 0 {
			t.Errorf("%d are still good, until %v, and %+v are left", n, until, w.left())
		}
		w.after(30 * time.Hour)
		if d := w.status(); asked != 1 || len(d.Applications) != 0 {
			t.Errorf("it was asked %d times. The status says %+v", asked, d.Applications)
		}
	})
	// One that moved to another application is open there. The new account gets
	// an order for it, and may revoke the old one afterwards.
	in(t, func(w *world) {
		w.publish(second, "web")
		w.after(settle + 2*every)
		w.unpublish(second)
		w.publish(second, "shop")
		w.after(settle + 2*every)
		w.account = w.newAccount()
		w.record.ACMEAccount = w.account.Address
		w.rekey()
		w.after(2 * every)
		if c := w.left()["web/"+second]; c.ToRevoke != 1 {
			t.Errorf("the status says %+v", w.left())
		}
		w.dns.account[site], w.dns.account[second] = w.account.Address, w.account.Address
		w.after(settle + changeOver + 3*every)
		w.revoked(true, true, true, false, false)
		if n, _ := w.good("web"); n != 0 || len(w.left()) != 0 {
			t.Errorf("%d are still good, and %+v are left", n, w.left())
		}
	})
}

// From the real side to the test side: a browser still accepts the old one.
func TestToTheTestSide(t *testing.T) {
	t.Parallel()
	at(t, authority.GoogleStaging, func(w *world) {
		w.after(settle + 2*every)
		names := sitecert.FilesOf(site)
		data := w.secret("web").Data
		data[names.Note] = bytes.ReplaceAll(data[names.Note], []byte("test-api."), []byte("api."))
		asked := 0
		w.refuseRevocations(&asked)
		w.rekey()
		w.after(3 * time.Hour)
		if h := w.is(site, certstatus.Good, ""); asked != 0 || h.ToRevoke != 1 || h.Rekey != 0 {
			t.Errorf("the test side was asked %d times, and the status is %+v", asked, h)
		}
	})
}

// The way closes while there is much to revoke. One request finds it out.
func TestManyToRevoke(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(9)
		w.after(settle + 2*every)
		w.rekey()
		w.after(2 * every)
		w.orders(20)
		asked := map[string]bool{}
		w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/revoke" {
				return false
			}
			asked[time.Now().Truncate(every).String()] = true
			rw.WriteHeader(http.StatusBadGateway)
			return true
		}
		w.after(changeOver + 2*every)
		tried := 0
		for _, r := range w.renewer.refused {
			tried += r.times
		}
		if tried < 1 || tried > len(asked) {
			t.Errorf("it was tried %d times in %d looks", tried, len(asked))
		}
		w.authority.Before = nil
		w.after(2 * time.Hour)
		for _, h := range w.status().Hostnames {
			if h.Rekey != 1 {
				t.Errorf("%+v", h)
			}
		}
	})
}

// An order that could not be written down was not placed, and is not counted.
func TestAnOrderThatIsNotWrittenDown(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle - every)
		w.broken("patch", "farcast-certificates", 500)
		w.after(10 * every)
		w.orders(0)
		w.cluster.fails = nil
		w.after(2 * every)
		w.orders(1)
		if d := w.status(); d.Hostnames[0].Orders != 1 || len(d.Orders) != 1 {
			t.Errorf("the status counts %d and %d orders", d.Hostnames[0].Orders, len(d.Orders))
		}
	})
	in(t, func(w *world) { // one write goes wrong, and the next one does not
		w.after(settle - every)
		n := 0
		w.cluster.fails = func(verb, _, _ string) error {
			if verb != "patch" {
				return nil
			}
			if n++; n == 1 {
				return apiError(500)
			}
			return nil
		}
		w.after(every)
		w.orders(0)
		if d := w.status(); n < 2 || d.Hostnames[0].Problem != certstatus.NoWrite || d.Hostnames[0].Orders != 0 || len(d.Orders) != 0 {
			t.Errorf("after %d writes the status is %+v", n, d)
		}
		w.after(every)
		w.orders(1)
	})
}

// Whether a rekey is done is a number of its own, and nobody says so while the
// Secret cannot be read.
func TestWhenARekeyIsDone(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.broken("get", "-web", 500)
		w.rekey()
		w.after(2 * every)
		if h := w.of(site); h.Rekey != 0 || w.status().Rekey != 1 {
			t.Errorf("the status says %+v", h)
		}
		w.cluster.fails = nil
		w.after(2 * every)
		if h := w.of(site); h.Rekey != 0 || h.ToRevoke != 1 || !h.Closes.IsZero() {
			t.Errorf("the status says %+v", h)
		}
		w.after(changeOver + every)
		if h := w.of(site); h.Rekey != 1 || h.ToRevoke != 0 {
			t.Errorf("the status says %+v", h)
		}
	})
}

// While a rekey goes on, those that had no turn yet do not say that theirs is
// done.
func TestARekeyUnderWay(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(second, "web")
		w.publish(shop, "shop")
		w.after(settle + 2*every)
		w.authority.Steps = 100 // more than three minutes for each
		w.rekey()
		w.after(2 * every)
		orders := 0
		for _, h := range w.status().Hostnames {
			if h.Rekey != 0 {
				t.Errorf("it says that it is done: %+v", h)
			}
			if h.State == certstatus.Ordering {
				orders++
			}
		}
		if d := w.status(); orders != 1 || d.Rekey != 1 {
			t.Errorf("%d orders are under way, and the status is %+v", orders, d)
		}
		w.after(time.Hour)
		for _, h := range w.status().Hostnames {
			if h.Rekey != 1 || h.ToRevoke != 0 {
				t.Errorf("it is not done: %+v", h)
			}
		}
	})
}

// A certificate that the status record has no words for is not usable. Written
// down, it would stop the renewer for every hostname.
func TestAnOddCertificate(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*x509.Certificate){
		"no beginning": func(c *x509.Certificate) { c.NotBefore = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.publish(shop, "shop")
				w.authority.Change = func(c *x509.Certificate) {
					if c.DNSNames[0] == site {
						change(c)
					}
				}
				w.after(settle + 2*every)
				w.is(site, certstatus.WaitingToRetry, certstatus.BadCertificate)
				w.is(shop, certstatus.Good, "")
			})
		})
	}
}

// A thing that goes wrong for a day is one line, and its end another.
func TestTheLogIsShort(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.cluster.status.Data[certstatus.Key] = "{"
		w.broken("patch", "farcast-certificates", 403)
		w.after(24 * time.Hour)
		if n := strings.Count(w.log.String(), "\n"); n != 2 {
			t.Errorf("the log has %d lines:\n%s", n, w.log)
		}
		w.cluster.fails = nil
		w.after(24 * time.Hour)
		if n := strings.Count(w.log.String(), "this is over"); n != 2 {
			t.Errorf("it says %d times that something is over:\n%s", n, w.log)
		}
	})
}

// failed is the pause after each failure.
func TestThePauses(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	noWay := func(free bool, after time.Duration) *order.Error {
		return &order.Error{Problem: certstatus.NoWay, Unplaced: free, After: after}
	}
	for name, c := range map[string]struct {
		failures, orders int           // before it, and with it
		left             time.Duration // until the pair goes, or 0
		err              *order.Error
		pause            time.Duration
		then             int // failures
	}{
		"the first":           {0, 1, 0, &order.Error{}, 10 * time.Minute, 1},
		"the second":          {1, 2, 0, &order.Error{}, time.Hour, 2},
		"the third":           {2, 3, 0, &order.Error{}, 3 * time.Hour, 3},
		"the fourth":          {3, 4, 0, &order.Error{}, 8 * time.Hour, 4},
		"the fifth":           {4, 5, 0, &order.Error{}, day, 5},
		"the twentieth":       {19, 1, 0, &order.Error{}, day, 20},
		"it asks for a pause": {0, 1, 0, &order.Error{After: 2 * time.Hour}, 2 * time.Hour, 1},
		"for a long one":      {0, 1, 0, &order.Error{After: 5 * time.Hour}, 3 * time.Hour, 1},
		"after four failures": {4, 5, 0, &order.Error{After: 5 * time.Hour}, day, 5},
		"and it is open":      {0, 1, 90 * day, &order.Error{After: 5 * time.Hour}, 5 * time.Hour, 1},
		"open, for a week":    {0, 1, 90 * day, &order.Error{After: 7 * day}, day, 1},
		"for a short one":     {1, 2, 0, &order.Error{After: time.Minute}, time.Hour, 2},

		// Nothing was ordered, so an hour is enough.
		"no way, the first":               {0, 0, 0, noWay(true, 0), 10 * time.Minute, 1},
		"no way, for the second time":     {1, 0, 0, noWay(true, 0), time.Hour, 2},
		"no way, for the third time":      {2, 0, 0, noWay(true, 0), time.Hour, 2},
		"no way, and it asks for a day":   {0, 0, 0, noWay(true, day), time.Hour, 1},
		"the way closes after the order":  {3, 4, 0, noWay(false, 0), 8 * time.Hour, 4},
		"another problem before an order": {3, 0, 0, &order.Error{Problem: certstatus.Refused, Unplaced: true}, 8 * time.Hour, 4},

		// The pair will go.
		"in an hour, the first":                           {0, 1, time.Hour, &order.Error{}, 10 * time.Minute, 1},
		"in 50 minutes, the second":                       {1, 2, 50 * time.Minute, &order.Error{}, 25 * time.Minute, 1},
		"in 12 minutes, the second":                       {1, 2, 12 * time.Minute, &order.Error{}, 10 * time.Minute, 1},
		"in 25 minutes, the third":                        {1, 3, 25 * time.Minute, &order.Error{}, time.Hour, 2},
		"in 25 minutes, the third, and it asks for a day": {1, 3, 25 * time.Minute, &order.Error{After: day}, 85 * time.Minute, 1},
		"in 25 minutes, the third, after days":            {30, 3, 25 * time.Minute, &order.Error{}, 85 * time.Minute, 30},
		"in 25 minutes, the fourth, but it was free":      {3, 3, 25 * time.Minute, noWay(true, 0), 12*time.Minute + 30*time.Second, 2},
		"in 25 minutes, but it was free":                  {1, 0, 25 * time.Minute, noWay(true, 0), 12*time.Minute + 30*time.Second, 1},
		"in an hour, and it asks for two":                 {0, 1, time.Hour, &order.Error{After: 2 * time.Hour}, 30 * time.Minute, 1},
		"in an hour, and it asks for one before an order": {0, 0, time.Hour, noWay(true, day), 30 * time.Minute, 1},
		"in ten hours, after days":                        {6, 1, 10 * time.Hour, &order.Error{}, 5 * time.Hour, 6},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				for _, end := range []string{"it ends", "after a rekey"} {
					h := certstatus.Hostname{Failures: c.failures, Orders: c.orders}
					if at := certstatus.At(time.Now().Add(c.left)); c.left > 0 && end == "it ends" {
						h.Ends = at
					} else if c.left > 0 {
						h.Ends, h.Closes = certstatus.At(time.Now().Add(90*day)), at
					}
					failed(&h, c.err)
					if got := time.Until(h.Pause.Time); got != c.pause || h.Failures != c.then || h.Failed != order.Problem(c.err) {
						t.Errorf("%s: the pause is %v and the failures %d, want %v and %d", end, got, h.Failures, c.pause, c.then)
					}
				}
			})
		})
	}
}

func TestTheRecordHasRoomForAllOrders(t *testing.T) {
	d := certstatus.Document{Version: certstatus.Version, Orders: make([]certstatus.Time, mostAnHour)}
	if _, err := d.Marshal(); err != nil || mostAnHour < routes.MaxRoutes {
		t.Errorf("%d orders in an hour: %v", mostAnHour, err)
	}
}
