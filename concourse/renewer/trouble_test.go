package renewer

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
)

// down answers 503 to every request whose path begins like this.
func down(path string) func(http.ResponseWriter, *http.Request) bool {
	return func(rw http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, path) {
			return false
		}
		rw.WriteHeader(503)
		return true
	}
}

// troubles are ways in which an authority gives no certificate, with false for
// the end of it.
var troubles = map[string]func(w *world, begins bool){
	"it gets no answer from DNS": func(w *world, begins bool) {
		w.authority.Why = "dns"
		w.authority.Allows = func(string, string) bool { return !begins }
	},
	"it never finishes": func(w *world, begins bool) {
		w.authority.Steps = 0
		if begins {
			w.authority.Steps = 1 << 30
		}
	},
	"it takes orders and then fails": func(w *world, begins bool) {
		w.authority.Before = nil
		if begins {
			w.authority.Before = down("/authz/")
		}
	},
	"it takes no orders": func(w *world, begins bool) {
		w.authority.Before = nil
		if begins {
			w.authority.Before = down("/new-order")
		}
	},
	"it is away": func(w *world, begins bool) { w.network.Down.Store(begins) },
}

// A site closes when a rekey and a trouble of the authority come together. How
// long it is closed must have to do with how long the trouble was. The tries
// before the hour is over are paid with those after it.
func TestTroubleAfterARekey(t *testing.T) {
	t.Parallel()
	for name, trouble := range troubles {
		for _, minutes := range []int{30, 50, 120, 300} {
			t.Run(fmt.Sprintf("%s for %d minutes", name, minutes), func(t *testing.T) {
				t.Parallel()
				in(t, func(w *world) {
					w.after(24*time.Hour + 5*every) // a new day, with all its orders
					trouble(w, true)
					w.rekey()
					closed := 0
					for i := range 30 * 60 {
						if i == minutes {
							trouble(w, false)
						}
						w.after(every)
						if w.leaf(site, "web") == nil {
							closed++
						} else if i > minutes && len(w.old()) == 0 {
							break
						}
					}
					if minutes <= 30 && closed > 0 || closed > minutes*5/2 {
						t.Errorf("it was closed for %d minutes, and there were %d orders", closed, w.authority.Orders()-1)
					}
					w.is(site, certstatus.Good, "")
				})
			})
		}
	}
}

// Somebody has repaired what was wrong, and says so by changing the record.
// There is an order left for that.
func TestARepairAfterALongTrouble(t *testing.T) {
	t.Parallel()
	for name, trouble := range troubles {
		for _, hours := range []int{2, 11} {
			t.Run(fmt.Sprintf("%s, %d hours", name, hours), func(t *testing.T) {
				t.Parallel()
				in(t, func(w *world) {
					w.after(24*time.Hour + 5*every) // a new day, with all its orders
					trouble(w, true)
					w.rekey()
					w.after(time.Duration(hours) * time.Hour)
					if w.leaf(site, "web") != nil {
						t.Fatal("the site is open")
					}
					trouble(w, false)
					w.record.Revision++
					w.after(orderWithin + 3*every) // one may be under way
					w.is(site, certstatus.Good, "")
				})
			})
		}
	}
}

// One answer asks for a pause of a day, and the authority is well again at once.
// While the old pair has to go, nobody waits that long.
func TestOneAnswerDoesNotCloseASite(t *testing.T) {
	t.Parallel()
	for _, code := range []int{429, 503} {
		for _, path := range []string{"/new-order", "/authz/"} {
			for earlier := range 4 { // good orders on the same day
				t.Run(fmt.Sprint(code, path, earlier), func(t *testing.T) {
					in(t, func(w *world) {
						w.after(24*time.Hour + settle + 2*every)
						for range earlier {
							w.rekey()
							w.after(20 * every)
						}
						if h := w.is(site, certstatus.Good, ""); earlier > 0 && h.Orders != earlier {
							t.Fatalf("it is %+v", h)
						}
						w.authority.Before = says(path, 1, code, "Retry-After", "86400")
						w.rekey()
						closed := 0
						for range 5 * 60 {
							w.after(every)
							if w.leaf(site, "web") == nil {
								closed++
							}
						}
						// With orders to spare there is a try before the end, and
						// without them one an hour after it.
						if most := 62; closed > 0 && earlier < 2 || closed > most {
							t.Errorf("it was closed for %d minutes", closed)
						}
						w.is(site, certstatus.Good, "")
					})
				})
			}
		}
	}
	// It has no certificate at all, because its application is another one now.
	t.Run("it has none", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(3 * time.Hour)
			w.authority.Before = says("/new-order", 1, 429, "Retry-After", "86400")
			w.unpublish(site)
			w.publish(site, "other")
			w.after(longestWish + settle + 3*every)
			w.is(site, certstatus.Good, "")
		})
	})
}

// The hour of a rekey ends while an order is under way, and that order's answer
// asks for a pause of a day. The old pair is still there at that moment, and the
// next look takes it away.
func TestTheHourEndsDuringAnOrder(t *testing.T) {
	t.Parallel()
	const slow = 9 * time.Minute // before the answer
	in(t, func(w *world) {
		w.after(24*time.Hour + 5*every)
		w.rekey()
		rekeyed := time.Now()
		var placed, last time.Time
		w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/new-order" {
				placed = time.Now()
				w.authority.Steps = 0
				if time.Since(rekeyed) < time.Hour {
					w.authority.Steps = 1 << 30
				}
			}
			if w.authority.Steps == 0 || !strings.HasPrefix(r.URL.Path, "/authz/") || time.Since(placed) < slow {
				return false
			}
			last = time.Now()
			rw.Header().Set("Retry-After", "86400")
			rw.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		closed := 0
		for range 30 * 60 {
			w.after(every)
			if w.leaf(site, "web") == nil {
				closed++
			}
		}
		if placed.IsZero() || last.Sub(rekeyed) < time.Hour || last.Sub(rekeyed) > time.Hour+slow {
			t.Fatalf("the last bad answer came %v after the rekey, so this shows nothing", last.Sub(rekeyed))
		}
		if closed == 0 || time.Duration(closed)*time.Minute > longestWish+settle {
			t.Errorf("it was closed for %d minutes", closed)
		}
		w.is(site, certstatus.Good, "")
	})
}

// Two renewers for a quarter of an hour. The first ends an order and cannot
// write that down, because the second has written since. That result is not one
// of the second one's next order.
func TestTheResultOfAnOlderOrder(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(24*time.Hour + 5*every)
		w.authority.Steps = 1 << 30 // no order is ever finished
		before := w.authority.OrdersFor(site)
		w.rekey()
		w.after(every)
		w.is(site, certstatus.Ordering, "")
		first := w.stop
		w.stop = nil
		w.start()
		for i := range 8 * 60 {
			if i == 40 {
				first()
			}
			w.after(every)
			if h, n := w.of(site), w.authority.OrdersFor(site)-before; h.Orders < n {
				t.Fatalf("after %d minutes there were %d orders, and the record says %d", i, n, h.Orders)
			}
		}
	})
}

// Two renewers for some minutes. The first is busy, the second marks an order
// for the next hostname and places it. What the first wanted to write about that
// hostname is not true any more, and it must not put it over the mark.
func TestTheMarkOfAnotherProcess(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(shop, "shop")
		w.after(3 * time.Hour)
		w.authority.Steps = 100
		w.rekey()
		w.after(every)
		first := w.stop
		w.stop = nil
		w.after(4 * every)
		w.start()
		w.after(12 * every)
		first()
		w.after(30 * every)
		// The first certificate, and the one for the rekey.
		if h, n := w.is(shop, certstatus.Good, ""), w.authority.OrdersFor(shop); n != 2 || h.Orders != 2 {
			t.Errorf("there were %d orders, and the record says %d", n, h.Orders)
		}
	})
}

// Nobody gets a turn while the record cannot be written. So nobody waits for
// one, and each pair from before a rekey goes after its hour.
func TestNobodyHasATurn(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(6)
		w.after(3 * time.Hour)
		tries := 0
		w.cluster.fails = func(verb, _, name string) error {
			if verb != "patch" || name != "farcast-certificates" {
				return nil
			}
			tries++
			return apiError(403)
		}
		w.rekey()
		w.staysOpen(giveUp - every)
		if looks := int(giveUp / every); tries > 2*looks {
			t.Errorf("it tried to write %d times in %d looks", tries, looks)
		}
		w.after(3 * every)
		if names := w.closedNow(); len(names) != len(w.record.Routes) {
			t.Errorf("only these are closed: %v", names)
		}
		for name := range w.old() {
			t.Errorf("the old pair of %s is still there", name)
		}
	})
	t.Run("for a moment", func(t *testing.T) { // that takes nobody's place away
		t.Parallel()
		in(t, func(w *world) {
			w.many(45)
			w.after(3 * time.Hour)
			w.authority.Steps = 30
			w.rekey()
			w.after(50 * every)
			w.broken("patch", "farcast-certificates", 500)
			w.after(3 * every)
			w.cluster.fails = nil
			for i := 0; len(w.old()) > 0 && i < 3*60 && !t.Failed(); i++ {
				w.staysOpen(every)
			}
			if old := w.old(); len(old) > 0 {
				t.Errorf("these are left: %v", old)
			}
		})
	})
}

// old are the pairs from before the last rekey that the doors still have.
func (w *world) old() map[string]bool {
	found := map[string]bool{}
	for _, r := range w.record.Routes {
		b := &box{data: w.secret(r.Paths[0].Application).Data}
		if h, _ := b.read(r.Hostname); h.leaf != nil && h.note.Rekey < w.record.Rekey {
			found[r.Hostname] = true
		}
	}
	return found
}

// Nobody has read an application's Secret since the program began, and the
// record says nothing about it. Its last hostname is closed after a rekey. As
// long as nobody knows what is in there, the record does not say that it is
// done, and when it can be read again, it is done.
func TestNobodyKnowsWhatIsLeft(t *testing.T) {
	t.Parallel()
	for name, begins := range map[string]func(t *testing.T, w *world){
		"the record was emptied": func(t *testing.T, w *world) {
			w.after(3 * time.Hour)
			w.cluster.status.Data[certstatus.Key] = emptyRecord(t)
			w.cluster.status.Metadata.ResourceVersion = w.cluster.version()
		},
		"it ended in the middle of a look": func(t *testing.T, w *world) {
			w.authority.Steps = 60
			w.after(settle + 5*every)
			if w.leaf(site, "web") == nil || w.of("keep.example").State != certstatus.Ordering {
				t.Fatalf("it is not in the middle: %+v", w.status())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in(t, func(w *world) {
				w.publish("keep.example", "keep")
				begins(t, w)
				w.broken("get", "-web", 500)
				w.start()
				w.after(2 * every)
				w.rekey()
				w.unpublish(site)
				web := func() (certstatus.Application, bool) {
					all := w.status().Applications
					i := slices.IndexFunc(all, func(a certstatus.Application) bool { return a.Application == "web" })
					if i < 0 {
						return certstatus.Application{}, false
					}
					return all[i], true
				}
				w.after(20 * every)
				first, there := web()
				if !there || first.Revision >= w.record.Revision || first.Until.IsZero() {
					t.Errorf("the record says that it is done: %+v", w.status())
				}
				w.start() // and the next one does not begin to count again
				w.after(24 * time.Hour)
				if a, _ := web(); !a.Until.Equal(first.Until.Time) {
					t.Errorf("it stays until %v, and before that until %v", a.Until, first.Until)
				}
				w.cluster.fails = nil
				w.after(30 * every)
				if _, there := web(); there || !w.authority.Issued()[0].Revoked {
					t.Errorf("it is not done: %+v", w.status().Applications)
				}
				if n := len(w.secret("web").Data); n != 0 {
					t.Errorf("there are still %d files", n)
				}
			})
		})
	}
	t.Run("and nobody ever will", func(t *testing.T) {
		in(t, func(w *world) {
			w.broken("get", "-web", 403)
			w.publish("keep.example", "keep")
			w.after(3 * time.Hour)
			w.unpublish(site)
			closed := time.Now()
			w.after(2 * every)
			d := w.status()
			if len(d.Applications) != 2 {
				t.Fatalf("there are %+v", d.Applications)
			}
			i := slices.IndexFunc(d.Applications, func(a certstatus.Application) bool { return a.Application == "web" })
			if stays := d.Applications[i].Until.Sub(closed); stays < longestLife || stays > longestLife+every {
				t.Errorf("it stays for %v", stays)
			}
			// Nobody waits for a hundred days here.
			d.Applications[i].Until = certstatus.At(time.Now().Add(time.Hour))
			raw, err := d.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			w.cluster.status.Data[certstatus.Key] = string(raw)
			w.cluster.status.Metadata.ResourceVersion = w.cluster.version()
			w.start()
			w.after(time.Hour - every)
			if n := len(w.status().Applications); n != 2 {
				t.Errorf("there are %d", n)
			}
			w.after(3 * every)
			if n := len(w.status().Applications); n != 1 {
				t.Errorf("there are %d", n)
			}
		})
	})
}

// While other orders go on, the record already says until when a new certificate
// is good.
func TestUntilWhenInTheMiddleOfALook(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(shop, "shop")
		w.authority.Steps = 60
		w.after(settle + 5*every)
		first, second := w.of(site), w.of(shop)
		if first.State != certstatus.Good || second.State != certstatus.Ordering {
			t.Fatalf("it is not in the middle: %+v", w.status())
		}
		for _, a := range w.status().Applications {
			if a.Application == "web" && !a.Until.Equal(first.Ends.Time) {
				t.Errorf("until %v, but the certificate ends %v", a.Until, first.Ends)
			}
		}
	})
}

// A pair comes back after it was closed, because only the answer to its write
// was lost. A rekey does not revoke it before there is a new one.
func TestAPairThatComesBack(t *testing.T) {
	t.Parallel()
	const second = "second.example"
	in(t, func(w *world) {
		w.publish(shop, "shop")
		w.after(3 * time.Hour)
		w.publish(second, "web")
		lost := false
		w.startBehind(func(call string, after bool) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if !after || call != "patch secret" || lost {
				return nil
			}
			lost = true
			w.unpublish(second)
			w.publish(second, "other")
			w.broken("get", "-other", 403)
			return apiError(500)
		})
		w.after(settle + 4*every)
		if !lost || w.leaf(second, "web") != nil {
			t.Fatal("it is still at the first one")
		}
		w.unpublish(second)
		w.publish(second, "web")
		w.after(3 * every)
		back := w.leaf(second, "web")
		if back == nil || w.authority.Orders() != 3 {
			t.Fatalf("it did not come back, and there were %d orders", w.authority.Orders())
		}
		w.authority.Allows = func(string, string) bool { return false }
		w.rekey()
		for range 55 {
			w.after(every)
			for _, i := range w.authority.Issued() {
				if i.Serial.Cmp(back.SerialNumber) == 0 && i.Revoked && w.leaf(second, "web") != nil {
					t.Fatal("it is revoked and in use")
				}
			}
		}
		// Its hour is over at the same time as that of the others.
		w.after(30 * every)
		if w.leaf(second, "web") != nil {
			t.Error("it is still there")
		}
	})
}

// A Secret that can be read and not be written. The authority is asked once to
// revoke what is in it, and the log is short.
func TestARevocationThatIsNotWritten(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 30 * time.Hour
		w.after(22 * time.Hour)
		w.orders(2) // one renewal, so one is in the list
		asked := 0
		w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/revoke" {
				asked++
			}
			return false
		}
		w.authority.Allows = func(string, string) bool { return false }
		w.broken("patch", "-web", 403)
		w.rekey()
		before := w.log.Len()
		w.after(50 * every)
		lines := w.log.String()[before:]
		if n := strings.Count(lines, "\n"); asked != 1 || n > 4 || strings.Contains(lines, "this is over") {
			t.Errorf("it was asked %d times, and there are %d lines:\n%s", asked, n, lines)
		}
		if h := w.of(site); h.Rekey != 0 {
			t.Errorf("the record says that it is done: %+v", h)
		}
		w.cluster.fails = nil
		w.after(2 * every)
		if h := w.of(site); asked != 1 || h.ToRevoke != 1 {
			t.Errorf("it was asked %d times, and the record says %+v", asked, h)
		}
	})
}

// After a second rekey those that still wait from the first come before those
// that had their turn.
func TestTheOldestPairComesFirst(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(39)
		w.after(settle + 5*every)
		w.authority.Steps = 45 // about three minutes for each
		w.rekey()
		w.staysOpen(95 * time.Minute)
		w.rekey()
		for i := 0; len(w.old()) > 0 && i < 5*60 && !t.Failed(); i++ {
			w.staysOpen(every)
		}
		if old := w.old(); len(old) > 0 {
			t.Errorf("these are left: %v", old)
		}
	})
}

// A rekey is under way when a new hostname is opened. It has nothing to lose, so
// those come first whose certificates will be taken away.
func TestANewHostnameWaitsForARekey(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(20)
		w.after(3 * time.Hour)
		w.authority.Steps = 45 // about three minutes for each
		w.rekey()
		w.publish("a.example", "a") // the first one in the record
		for i := 0; w.leaf("a.example", "a") == nil && i < 300; i++ {
			w.after(every)
		}
		w.is("a.example", certstatus.Good, "")
		if old := w.old(); len(old) > 0 {
			t.Errorf("these still had an old one: %v", old)
		}
	})
}

// One application had more hostnames than the record has room for. The renewer
// goes on with all others, and that application is not done.
func TestMoreClosedThanThereIsRoomFor(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 90 * 24 * time.Hour
		w.after(settle + 2*every)
		for round := range 3 {
			for i := range 45 {
				w.publish(fmt.Sprintf("r%d-%d.example", round, i), "web")
			}
			w.after(settle + 3*every)
			for i := range 45 {
				w.unpublish(fmt.Sprintf("r%d-%d.example", round, i))
			}
			w.after(55 * every)
		}
		// The new account cannot revoke those of closed hostnames.
		w.account = w.newAccount()
		w.record.ACMEAccount = w.account.Address
		w.rekey()
		for h := range w.dns.account {
			w.dns.account[h] = w.account.Address
		}
		w.after(30 * every)
		d := w.status()
		if time.Since(d.Looked.Time) > quiet || d.Revision != w.record.Revision || w.leaf(site, "web") == nil {
			t.Errorf("the record is from %v, and the site is closed: %v", d.Looked, w.leaf(site, "web") == nil)
		}
		if n := len(d.Applications[0].Closed); n != certstatus.MaxClosed {
			t.Errorf("%d are listed", n)
		}
		// The rest is not listed, and nobody may think that this is all.
		if a := d.Applications[0]; a.Revision != 0 {
			t.Errorf("the list has an end, and says that it is right for revision %d", a.Revision)
		}
		if n := strings.Count(w.log.String(), "there is more to revoke than"); n != 1 {
			t.Errorf("the log says it %d times", n)
		}
	})
}
