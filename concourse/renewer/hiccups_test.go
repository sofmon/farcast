package renewer

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/sitecert"
)

// closedNow are the open hostnames without a certificate.
func (w *world) closedNow() (names []string) {
	for _, r := range w.record.Routes {
		if w.leaf(r.Hostname, r.Paths[0].Application) == nil {
			names = append(names, r.Hostname)
		}
	}
	return names
}

// staysOpen lets time pass and looks every minute that no hostname closes.
func (w *world) staysOpen(d time.Duration) {
	w.Helper()
	for began := time.Now(); time.Since(began) < d; {
		w.after(every)
		if names := w.closedNow(); len(names) > 0 {
			w.Errorf("after %v these are closed: %v\n%s", time.Since(began), names, w.log)
			return
		}
	}
}

// says gives the first n requests for a path another answer. 0 is always.
func says(path string, n, status int, header ...string) func(http.ResponseWriter, *http.Request) bool {
	asked := 0
	return func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		if asked++; n > 0 && asked > n {
			return false
		}
		for i := 0; i < len(header); i += 2 {
			rw.Header().Set(header[i], header[i+1])
		}
		rw.WriteHeader(status)
		return true
	}
}

// That nothing can be revoked is no reason to order nothing. The sites of the
// others would close for that.
func TestARevocationHoldsUpNoOrder(t *testing.T) {
	t.Parallel()
	for name, what := range map[string]func(http.ResponseWriter, *http.Request) bool{
		"later": says("/revoke", 0, 429, "Retry-After", "3600"),
		"down":  says("/revoke", 0, 503),
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.many(9)
				w.after(settle + 2*every)
				w.rekey()
				w.after(2 * every)
				w.authority.Before = what
				w.after(changeOver + 2*every)
				w.publish("new.example", "new")
				w.after(settle + 6*every)
				if w.leaf("new.example", "new") == nil {
					t.Errorf("it waits: %+v", w.of("new.example"))
				}
				w.rekey()
				w.staysOpen(2 * time.Hour)
				if h := w.of(site); h.State != certstatus.Good || h.ToRevoke != 2 {
					t.Errorf("it is %+v", h)
				}
				w.authority.Before = nil
				w.after(5 * time.Hour)
				if h := w.of(site); h.ToRevoke != 0 || h.Rekey != 2 {
					t.Errorf("it is %+v", h)
				}
			})
		})
	}
	t.Run("slow", func(t *testing.T) {
		in(t, func(w *world) {
			w.many(60)
			w.after(settle + 2*every)
			w.after(time.Hour)
			w.rekey()
			w.after(2 * every)
			w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/revoke" {
					w.mu.Unlock()
					time.Sleep(25 * time.Second)
					w.mu.Lock()
				}
				return false
			}
			w.after(changeOver - 2*every)
			w.publish("new.example", "new")
			w.after(settle + revokeWithin + 5*every)
			if w.leaf("new.example", "new") == nil {
				t.Errorf("it waits: %+v", w.of("new.example"))
			}
		})
	})
}

// A rekey of many takes longer than an hour. Whatever goes wrong once in that
// time closes nobody, and the record never says that a time is over which is not.
func TestAHiccupInALongQueue(t *testing.T) {
	t.Parallel()
	once := func(verb, object string) func(*world) {
		return func(w *world) {
			var done bool
			w.cluster.fails = func(v, _, name string) error {
				if done || v != verb || name != object {
					return nil
				}
				done = true
				return apiError(500)
			}
		}
	}
	for name, hiccup := range map[string]func(*world){
		"an order":          func(w *world) { w.authority.Before = says("/new-order", 1, 503) },
		"the way":           func(w *world) { w.authority.Before = says("/directory", 9, 503) },
		"the record":        once("get", "farcast-certificates"),
		"one Secret":        once("get", SecretPrefix+"app0"),
		"it is new":         func(w *world) { w.start() },
		"DNS says nothing":  func(w *world) { w.quietly(12 * every) },
		"the first of them": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in(t, func(w *world) {
				w.many(27)
				w.after(settle + 2*every)
				w.after(time.Hour)
				w.authority.Steps = 55 // most of three minutes
				if hiccup == nil {
					w.authority.Before = says("/new-order", 1, 503)
				}
				w.rekey()
				w.staysOpen(62 * every)
				waiting := 0
				for _, h := range w.status().Hostnames {
					if h.Rekey == 0 && h.State == certstatus.WaitingForTurn {
						waiting++
					}
				}
				if waiting < 3 {
					t.Fatalf("only %d wait, so this shows nothing", waiting)
				}
				if hiccup != nil {
					hiccup(w)
				}
				for range 60 {
					w.staysOpen(every)
					for _, h := range w.status().Hostnames {
						if !h.Closes.IsZero() && time.Since(h.Closes.Time) > lookWithin+orderWithin {
							t.Fatalf("%s should have closed at %v: %+v", h.Hostname, h.Closes, h)
						}
					}
				}
				for _, h := range w.status().Hostnames {
					if h.State != certstatus.Good || !h.Closes.IsZero() || !h.Since.IsZero() || !h.Turn.IsZero() {
						t.Errorf("it is %+v", h)
					}
				}
			})
		})
	}
}

// quietly makes DNS silent for a time.
func (w *world) quietly(d time.Duration) {
	for h := range w.dns.account {
		w.dns.silent[h] = true
	}
	time.AfterFunc(d, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		clear(w.dns.silent)
	})
}

// The pauses get longer and longer. But there is another try before the pair
// that is there goes.
func TestAnotherTryBeforeTheEnd(t *testing.T) {
	t.Parallel()
	t.Run("the authority is down when the rekey comes", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.authority.Before = says("/new-order", 0, 503)
			w.rekey()
			w.after(11 * every)
			w.authority.Before = nil
			w.staysOpen(2 * time.Hour)
			w.orders(2)
		})
	})
	t.Run("there were failures before the rekey", func(t *testing.T) {
		in(t, func(w *world) {
			w.authority.Lasts = 3 * 24 * time.Hour
			w.after(settle + 2*every)
			w.after(time.Until(w.of(site).Renew.Time) - every)
			w.authority.Allows = func(string, string) bool { return false }
			w.after(14 * time.Hour)
			if h := w.of(site); h.Failures < 4 {
				t.Fatalf("it is %+v", h)
			}
			w.rekey()
			w.after(2 * every)
			w.authority.Allows = nil
			w.staysOpen(2 * time.Hour)
		})
	})
	t.Run("the certificate ends", func(t *testing.T) {
		in(t, func(w *world) {
			w.authority.Lasts = 5 * 24 * time.Hour
			w.after(settle + 2*every)
			w.after(time.Until(w.of(site).Renew.Time) - every)
			w.authority.Allows = func(string, string) bool { return false }
			w.after(time.Until(w.of(site).Ends.Time) - 11*time.Hour)
			w.authority.Allows = nil
			w.staysOpen(48 * time.Hour)
		})
	})
}

// A pair that has survived one rekey gets a whole hour at the next.
func TestTheHourOfASecondRekey(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.dns.account[site] = "" // DNS is wrong
		w.rekey()
		w.after(50 * every)
		w.dns.account[site] = w.account.Address
		w.authority.Steps = 60 // three minutes
		w.after(6*every + 30*time.Second)
		if h := w.of(site); h.State != certstatus.Ordering {
			t.Fatalf("it is %+v", h)
		}
		w.rekey()
		w.authority.Allows = func(string, string) bool { return false }
		w.staysOpen(giveUp)
		w.after(2*every + orderWithin)
		if w.leaf(site, "web") != nil {
			t.Error("the pair from before the second one is still there")
		}
	})
	in(t, func(w *world) {
		w.many(27)
		w.after(settle + 2*every)
		w.after(time.Hour)
		w.authority.Steps = 55
		w.rekey()
		w.staysOpen(65 * every)
		w.rekey()
		w.staysOpen(20 * every)
	})
}

// A new pair that could not be written is no new pair, and the hour goes on.
func TestAPairThatIsNotWritten(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.broken("patch", "-web", 403)
		w.rekey()
		w.after(2 * every)
		closes := w.of(site).Closes
		w.after(50 * every)
		if h := w.of(site); h.Closes != closes || closes.IsZero() || h.Problem != certstatus.NoWrite {
			t.Errorf("it closed at %v and now it is %+v", closes, h)
		}
		w.start() // what was only in the memory is lost
		w.cluster.fails = nil
		w.authority.Allows = func(string, string) bool { return false }
		w.after(giveUp - 48*every)
		if w.leaf(site, "web") != nil {
			t.Error("the key that has leaked is still used")
		}
	})
}

// The last order of a day is not used up by the hour of a rekey. It is there
// for when somebody has repaired something.
func TestTheLastOrderOfTheDay(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.authority.Allows = func(string, string) bool { return false }
		w.rekey()
		w.after(12 * time.Hour)
		if h := w.of(site); h.Orders != mostADay-1 || w.leaf(site, "web") != nil {
			t.Errorf("it is %+v", h)
		}
		w.authority.Allows = nil
		w.record.Revision++ // any change
		w.after(2 * every)
		w.is(site, certstatus.Good, "")
	})
}

// The hour of the first rekey is still in the record, because the one who got
// the new pair ended before he could write that down. The pair is from after it.
func TestAnHourThatIsOver(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.dns.account[site] = ""
		w.rekey()
		w.after(50 * every)
		w.dns.account[site] = w.account.Address
		w.authority.Steps = 60 // three minutes
		w.after(6*every + 30*time.Second)
		w.is(site, certstatus.Ordering, "")
		w.broken("patch", "farcast-certificates", 500)
		w.after(4 * every)
		if h := w.of(site); h.Since.IsZero() || w.leaf(site, "web") == nil {
			t.Fatalf("it is %+v", h)
		}
		w.start()
		w.cluster.fails = nil
		w.authority.Allows = func(string, string) bool { return false }
		w.rekey()
		w.staysOpen(giveUp - every)
	})
}

// Somebody has emptied a Secret. Everybody in it gets a new certificate, and
// no look finds something in its own record that cannot be true.
func TestAnEmptiedSecret(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(second, "web")
		w.publish(shop, "web")
		w.after(settle + 2*every)
		w.secret("web").Data = nil
		w.secret("web").Metadata.ResourceVersion = w.cluster.version()
		w.after(every)
		if names := w.closedNow(); len(names) > 0 {
			t.Errorf("these have none: %v\n%s", names, w.log)
		}
		if strings.Contains(w.log.String(), "something in it is wrong") {
			t.Errorf("the log says:\n%s", w.log)
		}
	})
}

// A look with many orders is long, and further certificates become due in it.
// The record says nothing about DNS that nobody has seen.
func TestDueInTheMiddleOfALook(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 9 * time.Hour
		w.many(30)
		w.authority.Steps = 3
		w.after(settle + 20*every)
		w.orders(31)
		w.authority.Steps = 10
		w.after(time.Until(w.of(site).Renew.Time))
		for range 60 {
			w.after(every)
			for _, h := range w.status().Hostnames {
				if h.State == certstatus.WaitingForDNS && h.CAA == dnsrecords.Right && h.TXT == dnsrecords.Right {
					t.Fatalf("it is %+v", h)
				}
			}
		}
		w.orders(62)
	})
}

// `publish rm` waits until the record says that nothing is left to revoke, and
// then the Secret goes. So the record must be right at every moment.
func TestTheRecordInTheMiddleOfALook(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(second, "web")
		w.after(settle + 2*every)
		w.authority.Steps = 100
		asked := 0
		w.refuseRevocations(&asked)
		w.rekey()
		w.unpublish(second)
		for range 8 {
			w.after(every)
			if d := w.status(); d.Revision == w.record.Revision && w.left()["web/"+second].ToRevoke != 1 {
				t.Fatalf("the record says %+v", d.Applications)
			}
		}
		if asked == 0 {
			t.Error("nobody has tried to revoke it")
		}
	})
	t.Run("nobody knows", func(t *testing.T) {
		in(t, func(w *world) {
			w.publish(second, "web")
			w.after(settle + 2*every)
			before := w.record.Revision
			w.broken("get", "-web", 500)
			w.rekey()
			w.unpublish(second)
			w.after(every)
			if d := w.status(); d.Revision != w.record.Revision || len(d.Applications) != 1 || d.Applications[0].Revision != before {
				t.Errorf("the record says %+v", d)
			}
			w.cluster.fails = nil
			w.after(every)
			if d := w.status(); d.Applications[0].Revision != d.Revision {
				t.Errorf("the record says %+v", d.Applications)
			}
			w.broken("get", "-new", 500)
			w.publish("new.example", "new")
			w.after(every)
			if d := w.status(); len(d.Applications) != 2 || d.Applications[0].Application != "new" || d.Applications[0].Revision != 0 {
				t.Errorf("the record says %+v", d.Applications)
			}
		})
	})
	t.Run("a pair is taken away", func(t *testing.T) {
		in(t, func(w *world) {
			w.many(6)
			w.after(settle + 2*every)
			w.authority.Allows = func(h, _ string) bool { return h != site }
			w.rekey()
			w.after(55 * every)
			w.authority.Steps = 80
			for _, name := range []string{"x.example", "y.example", "z.example"} {
				w.publish(name, "new")
			}
			gone := false
			for range 30 {
				w.after(every)
				if h := w.of(site); w.leaf(site, "web") == nil {
					gone = true
					if h.Serial != "" || !h.Ends.IsZero() || !h.Closes.IsZero() {
						t.Fatalf("there is no pair, and it is %+v", h)
					}
				}
			}
			if !gone {
				t.Error("it was not taken away")
			}
		})
	})
}

// Closed applications are in the memory too. So their certificates are revoked
// also when the record was lost or cannot be read.
func TestAClosedApplicationIsNotForgotten(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(*world){
		"damaged":  func(w *world) { w.cluster.status.Data[certstatus.Key] = "{" },
		"emptied":  func(w *world) { w.cluster.status.Data[certstatus.Key] = emptyRecord(w.T) },
		"shut off": func(w *world) { w.broken("get", "farcast-certificates", 403) },
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.publish(shop, "shop")
				w.after(settle + 2*every)
				asked := 0
				w.refuseRevocations(&asked)
				w.rekey()
				w.after(3 * every)
				w.unpublish(site)
				w.after(2 * every)
				if w.left()["web/"+site].ToRevoke == 0 {
					t.Fatalf("the record says %+v", w.status().Applications)
				}
				lose(w)
				w.cluster.status.Metadata.ResourceVersion = w.cluster.version()
				if name != "shut off" {
					w.broken("get", "-web", 500) // for some minutes
					w.after(5 * every)
					w.cluster.fails = nil
				}
				w.after(2 * every)
				w.authority.Before = nil
				w.after(24 * time.Hour)
				if w.secret("web").Data[sitecert.FilesOf(site).Key] != nil {
					t.Error("its key is still there")
				}
				if !w.authority.Issued()[0].Revoked {
					t.Error("the certificate that has leaked is still good")
				}
			})
		})
	}
}

func emptyRecord(t *testing.T) string {
	raw, err := (&certstatus.Document{Version: certstatus.Version}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A new account or another rekey is a reason to try to revoke again.
func TestAChangeEndsThePauseOfARevocation(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		asked := 0
		w.refuseRevocations(&asked)
		w.rekey()
		w.after(45 * time.Hour)
		w.authority.Before = nil
		w.account = w.newAccount()
		w.record.ACMEAccount, w.dns.account[site] = w.account.Address, w.account.Address
		w.rekey()
		w.after(settle + changeOver + 5*every)
		w.revoked(true, true, false)
	})
}

// The record was written, and only the answer was lost. No order was made, so
// none has failed.
func TestTheAnswerToTheMarkIsLost(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		lost := false
		w.startBehind(func(call string, after bool) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if !after || lost || call != "patch status" {
				return nil
			}
			if d := w.status(); len(d.Hostnames) == 0 || d.Hostnames[0].State != certstatus.Ordering {
				return nil
			}
			lost = true
			return apiError(500)
		})
		w.after(settle + 3*every)
		if !lost {
			t.Fatal("nothing was lost")
		}
		w.is(site, certstatus.Good, "")
		if h := w.of(site); h.Orders != 1 {
			t.Errorf("it is %+v", h)
		}
	})
	// The same at the end of an order that has failed. Why it did is not lost.
	in(t, func(w *world) {
		w.authority.Allows = func(string, string) bool { return false }
		w.startBehind(func(call string, after bool) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if after || call != "patch status" || time.Since(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) > settle+90*time.Second {
				return nil
			}
			if d := w.status(); len(d.Hostnames) == 0 || d.Hostnames[0].State != certstatus.Ordering {
				return nil
			}
			return apiError(500)
		})
		w.after(settle + 4*every)
		if h := w.is(site, certstatus.WaitingToRetry, certstatus.Refused); h.Failures != 1 || h.Orders != 1 {
			t.Errorf("it is %+v", h)
		}
	})
}

// What was true at one application says nothing about the next.
func TestTheEntryOfAHostnameThatMoved(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(second, "web")
		w.after(settle + 2*every)
		w.unpublish(site)
		w.publish(site, "other")
		w.broken("get", "-other", 403)
		w.after(5 * every)
		if h := w.is(site, certstatus.WaitingToRetry, certstatus.NoWrite); h.Serial != "" || !h.Ends.IsZero() || h.Application != "other" || h.Orders != 1 {
			t.Errorf("it is %+v", h)
		}
	})
	// There and back again, and at the first one something is left to revoke.
	in(t, func(w *world) {
		w.publish(second, "web")
		w.publish(shop, "shop")
		w.after(settle + 2*every)
		asked := 0
		w.refuseRevocations(&asked)
		w.unpublish(second)
		w.publish(second, "shop")
		w.rekey()
		w.after(20 * every)
		if h := w.of(second); h.Rekey != 1 || h.ToRevoke != 0 || w.left()["web/"+second].ToRevoke != 1 {
			t.Errorf("it is %+v, and closed are %+v", h, w.left())
		}
		w.unpublish(second)
		w.publish(second, "web")
		w.after(20 * every)
		if h := w.of(second); h.Rekey != 0 || h.ToRevoke != 1 {
			t.Errorf("it is %+v", h)
		}
	})
}

// Who opens and closes a hostname again and again gets a line in the log when
// the list is full.
func TestAFullList(t *testing.T) {
	t.Parallel()
	full := func(w *world) {
		n := &note{Hostname: site}
		for i := range mostEarlier {
			n.add(w.leaf(site, "web"), strconv.Itoa(i), 0)
		}
		// As if there had been so many.
		h, _ := (&box{data: w.secret("web").Data}).read(site)
		h.note.Earlier = n.Earlier
		raw, err := h.note.write()
		if err != nil {
			t.Fatal(err)
		}
		w.secret("web").Data[sitecert.FilesOf(site).Note] = raw
	}
	in(t, func(w *world) { // the next one comes
		w.authority.Lasts = 30 * time.Hour
		w.after(settle + 2*every)
		full(w)
		w.after(time.Until(w.of(site).Renew.Time) + 5*every)
		if n := strings.Count(w.log.String(), "the oldest one is forgotten"); n != 1 {
			t.Errorf("the log says it %d times:\n%s", n, w.log)
		}
	})
	in(t, func(w *world) { // it is closed
		w.after(settle + 2*every)
		full(w)
		w.publish(second, "web")
		w.unpublish(site)
		w.after(2 * every)
		if n := strings.Count(w.log.String(), "the oldest one is forgotten"); n != 1 {
			t.Errorf("the log says it %d times:\n%s", n, w.log)
		}
	})
}
