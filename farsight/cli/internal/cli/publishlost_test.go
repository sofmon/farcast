package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
)

// losesAnswer lets the write number n of the route record happen and answers it
// with status, once. unread keeps the command from reading the record after it.
func (r *publishRig) losesAnswer(t *testing.T, n, status int, unread bool) {
	t.Helper()
	lost := false
	answer := fmt.Appendf(nil, `{"kind":"Status","apiVersion":"v1","status":"Failure","code":%d,"message":"no"}`, status)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
			return 0, nil, false
		}
		if !isWrite(q) {
			return http.StatusInternalServerError, answer, lost && unread
		}
		if n--; n != -1 {
			return 0, nil, false
		}
		var sent struct{ Data map[string]string }
		if err := yaml.Unmarshal(q.Body, &sent); err != nil {
			t.Error(err)
		}
		r.record(t, sent.Data[routes.Key])
		lost = true
		return status, answer, true
	}
}

// The cluster writes the route record, and the answer is lost. After a 503 the
// write is sent again, and the cluster refuses the second one because of the
// first. The command says what is, and not what the last answer was.
func TestPublishWhenTheAnswerOfTheRecordIsLost(t *testing.T) {
	reserved := func(t *testing.T) *publishRig { return newPublishRig(t).reserved(t) }
	was := func(t *testing.T) *publishRig { return opened(t) }
	for _, c := range []struct {
		name   string
		rig    func(t *testing.T) *publishRig
		n      int // the write of the record whose answer is lost
		run    func(t *testing.T, r *publishRig) answered
		done   func(t *testing.T, r *publishRig) bool
		unsure string // what it says when nobody can tell
	}{
		{"add, the first record", reserved, 0, func(t *testing.T, r *publishRig) answered { return r.add(t, addFlags...) },
			func(t *testing.T, r *publishRig) bool { return len(r.routes(t).Routes) == 1 }, "nobody knows whether it was written"},
		{"add, the route", reserved, 1, func(t *testing.T, r *publishRig) answered { return r.add(t, addFlags...) },
			func(t *testing.T, r *publishRig) bool { return len(r.routes(t).Routes) == 1 }, "nobody knows whether " + pubURL + " is open: "},
		{"rm", was, 0, func(t *testing.T, r *publishRig) answered {
			return r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
		}, func(t *testing.T, r *publishRig) bool { return len(r.routes(t).Routes) == 0 }, "nobody knows whether " + pubURL + " is closed: "},
		{"budget", was, 0, func(t *testing.T, r *publishRig) answered { return r.setBudget(t, "20") },
			func(t *testing.T, r *publishRig) bool { return r.routes(t).Budget.MonthlyUSDCents == 2000 }, "nobody knows whether it was written"},
		{"rekey", was, 0, func(t *testing.T, r *publishRig) answered { return r.rekey(t) },
			func(t *testing.T, r *publishRig) bool { return r.routes(t).Rekey == 1 }, "nobody knows whether it was written"},
		{"rekey of the account", was, 0, func(t *testing.T, r *publishRig) answered { return r.rekey(t, "--account") },
			func(t *testing.T, r *publishRig) bool {
				ca, _ := r.authority(t, authority.Google)
				return slices.Equal(ca.StillOpen(), []string{r.routes(t).ACMEAccount})
			}, "The same command goes on from here"},
	} {
		for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable} {
			t.Run(fmt.Sprintf("%s, %d", c.name, status), func(t *testing.T) {
				t.Parallel()
				r := c.rig(t)
				r.losesAnswer(t, c.n, status, false)
				if got := c.run(t, r); got.err != nil {
					t.Fatalf("%v\n%s", got.err, got.stderr)
				}
				if !c.done(t, r) {
					t.Errorf("the record is %+v", r.routes(t))
				}
			})
		}
		// After the 503 the write is sent again, and the answer is a 409 that the
		// first one caused.
		for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable} {
			t.Run(fmt.Sprintf("%s, %d, and nobody can read it", c.name, status), func(t *testing.T) {
				t.Parallel()
				r := c.rig(t)
				r.losesAnswer(t, c.n, status, true)
				got := c.run(t, r)
				if got.err == nil || !strings.Contains(got.err.Error(), c.unsure) || !strings.Contains(got.err.Error(), "'farcast publish check "+writeName+"' says what is open") {
					t.Fatalf("it ended with %v", got.err)
				}
				for _, claim := range []string{"is not open", "is not closed", "another 'farcast publish'"} {
					if strings.Contains(got.err.Error(), claim) {
						t.Errorf("it says %q, which nobody knows: %v", claim, got.err)
					}
				}
			})
		}
	}

	// The cluster is still at work with a write that nobody waits for any more.
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("the write comes through after the first look, and after the second one %v", late), func(t *testing.T) {
			r := reserved(t)
			var sent string
			n, reads := 1, 0
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
					return 0, nil, false
				}
				if d := sentRecord(t, q); d != nil {
					if n--; n != -1 {
						return 0, nil, false
					}
					raw, err := d.Marshal()
					if err != nil {
						t.Error(err)
					}
					sent = string(raw)
					return http.StatusGatewayTimeout, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":504,"message":"no"}`), true
				}
				if sent != "" {
					if reads++; reads == 2 && !late {
						r.record(t, sent)
					}
				}
				return 0, nil, false
			}
			got := r.add(t, addFlags...)
			switch {
			case !late && (got.err != nil || len(r.routes(t).Routes) != 1):
				t.Errorf("it ended with %v, and the record is %+v", got.err, r.routes(t))
			case late && (got.err == nil || !strings.Contains(got.err.Error(), "nobody knows whether "+pubURL+" is open: ") ||
				!strings.Contains(got.err.Error(), "the write may still come through") || strings.Contains(got.err.Error(), "is not open")):
				t.Errorf("it ended with %v", got.err)
			}
		})
	}

	// Somebody stops the command while the answer is on its way. The site is open
	// then, and the command says so.
	t.Run("stopped at the same moment", func(t *testing.T) {
		r := reserved(t)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		r.losesAnswer(t, 1, http.StatusInternalServerError, false)
		loses := r.before
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			status, answer, handled := loses(q)
			if handled {
				stop()
			}
			return status, answer, handled
		}
		env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
		env.In = types("y\n", "y\n", "y\n")
		err := r.adder(t, addFlags...).Run(ctx, env, addArgs)
		if err == nil || strings.Contains(err.Error(), "is not open") || len(r.routes(t).Routes) != 1 {
			t.Errorf("it ended with %v, and the record is %+v", err, r.routes(t))
		}
	})
}

// No account stays open at the authority that the instance does not use and that
// this machine could have closed. Its key is here until then.
func TestPublishRekeyLeavesNoAccountBehind(t *testing.T) {
	onlyOne := func(t *testing.T, r *publishRig, besides ...string) {
		t.Helper()
		r.isOpen(t, pubHost)
		ca, _ := r.authority(t, authority.Google)
		want := append([]string{r.routes(t).ACMEAccount}, besides...)
		slices.Sort(want)
		if got := ca.StillOpen(); !slices.Equal(got, want) {
			t.Errorf("the open accounts are %v, want %v", got, want)
		}
		if files, err := r.dir.PublicKeys(writeName); err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
			t.Errorf("the key files are %v, %v", files, err)
		}
	}
	// byAnother is another machine's `rekey --account`. It has no key of this one.
	byAnother := func(t *testing.T, r *publishRig) string {
		t.Helper()
		ca, _ := r.authority(t, authority.Google)
		theirs := ca.OpenFor(accountAt(t, authority.Google, "1").Key)
		r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Rekey++; d.ACMEAccount = theirs })
		return theirs
	}

	for _, key := range []bool{true, false} {
		t.Run(fmt.Sprintf("overtaken just before the record, with the old key %v", key), func(t *testing.T) {
			r := opened(t)
			first := r.routes(t).ACMEAccount
			var besides []string
			if !key {
				r.losesKey(t)
				besides = []string{first} // told at that time: nobody can close it
			}
			theirs := ""
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if theirs == "" && isWrite(q) && strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
					theirs = byAnother(t, r)
				}
				return 0, nil, false
			}
			if got := r.rekey(t, "--account"); got.err == nil || theirs == "" {
				t.Fatalf("it was not overtaken: %v", got.err)
			}
			r.before = nil

			// The plan names the account that it closes on the way.
			ca, _ := r.authority(t, authority.Google)
			mine := slices.DeleteFunc(ca.StillOpen(), func(a string) bool { return a == theirs || a == first })
			shown := r.run(t, output.ModeJSON, r.rekeyer(t, "--account", "--plan"), []string{writeName}, nil)
			if shown.err != nil || len(mine) != 1 || !strings.Contains(shown.stdout, fmt.Sprintf(msgAuthorityStray, mine[0])) {
				t.Errorf("%v, and %v is not in the plan:\n%s", shown.err, mine, shown.stdout)
			}
			r.mustRekey(t, "--account")
			onlyOne(t, r, append(besides, theirs)...) // theirs is told now: its key is not here
		})
	}
	t.Run("another hostname in between", func(t *testing.T) {
		r := opened(t)
		first := r.routes(t).ACMEAccount
		r.losesKey(t)
		r.stopAt(1, func(kubetest.Request) {})
		if got := r.rekey(t, "--account"); got.err == nil {
			t.Fatal("it was not stopped")
		}
		r.before = nil
		if got := r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt); got.err != nil {
			t.Fatal(got.err)
		}
		r.mustRekey(t, "--account")
		r.isOpen(t, pubHost, otherHost)
		ca, _ := r.authority(t, authority.Google)
		if got, want := ca.StillOpen(), []string{first, r.routes(t).ACMEAccount}; !slices.Equal(got, want) {
			t.Errorf("the open accounts are %v, want %v", got, want)
		}
	})
	t.Run("another machine replaced the one whose key is here", func(t *testing.T) {
		r := opened(t)
		theirs := byAnother(t, r)
		r.mustRekey(t, "--account")
		onlyOne(t, r, theirs)
	})
	t.Run("the authority gives no answer", func(t *testing.T) {
		r := opened(t)
		first := r.routes(t).ACMEAccount
		byAnother(t, r)
		ca, _ := r.authority(t, authority.Google)
		ca.Before = func(w http.ResponseWriter, q *http.Request) bool {
			if strings.HasPrefix(q.URL.Path, "/acct/") {
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
			return false
		}
		if got := r.rekey(t, "--account"); got.err != nil || !strings.Contains(got.stderr, "the account "+first+", which the instance does not use any more, may still be open") || len(ca.StillOpen()) != 3 {
			t.Errorf("it ended with %v, and %v are open", got.err, ca.StillOpen())
		}
		if k, err := readAccountKeys(r.dir, writeName, r.routes(t).ACMEAccount); err != nil || len(k.left) != 1 || k.left[0].account.Address != first {
			t.Errorf("the key that could close it is gone: %+v, %v", k, err)
		}
	})
}

// A renewer that can order nothing would let every certificate go after an hour.
func TestPublishRekeyWhenTheRenewerCannotOrder(t *testing.T) {
	says := func(t *testing.T, r *publishRig, h certstatus.Hostname) {
		t.Helper()
		if h.Hostname = pubHost; h.State != certstatus.WasClosed {
			h.Namespace, h.Application = "shop", "web"
		}
		if h.State == certstatus.Good {
			h.Begins, h.Ends, h.Renew, h.Serial = certstatus.At(r.now.AddDate(0, 0, -30)), certstatus.At(r.now.AddDate(0, 0, 60)), certstatus.At(r.now.AddDate(0, 0, 30)), "ab"
		}
		d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: r.routes(t).Revision, Account: r.routes(t).ACMEAccount, Hostnames: []certstatus.Hostname{h}}
		raw, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
		r.mark = len(r.s.Requests())
	}
	type stands struct {
		name string
		h    certstatus.Hostname
	}
	stops := []stands{{"no way", certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: certstatus.NoWay}}}
	for _, problem := range accountRefused {
		// As the renewer writes it: at once, in the pause after a failed order, and
		// for a certificate that is still good while its renewal failed.
		pause := certstatus.At(planNow.Add(9 * time.Minute))
		stops = append(stops,
			stands{string(problem), certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: problem}},
			stands{string(problem) + ", in the pause after an order", certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: problem, Failed: problem, Next: pause}},
			stands{string(problem) + ", at a renewal", certstatus.Hostname{State: certstatus.Good, Failed: problem, Next: pause}})
	}
	for _, c := range stops {
		t.Run(c.name, func(t *testing.T) {
			r := opened(t)
			says(t, r, c.h)
			got := r.rekey(t)
			if output.KindOf(got.err) != kindClusterRejected || !strings.Contains(got.err.Error(), "A rekey would close every hostname an hour later. ") ||
				!strings.Contains(got.err.Error(), "'farcast publish rekey "+writeName+" --account'") || len(r.written()) > 0 {
				t.Errorf("it ended with %v and wrote %v", got.err, r.written())
			}
			r.mustRekey(t, "--account") // the cure
			r.isOpen(t, pubHost)
		})
	}
	t.Run("only a closed hostname", func(t *testing.T) {
		r := opened(t)
		says(t, r, certstatus.Hostname{State: certstatus.WasClosed, Failed: certstatus.Account})
		if got := r.rekey(t); got.err != nil {
			t.Error(got.err)
		}
	})
	t.Run("the renewer says nothing any more", func(t *testing.T) {
		r := opened(t)
		says(t, r, certstatus.Hostname{State: certstatus.Good})
		r.now = r.now.Add(renewerSilent + time.Minute)
		if got := r.rekey(t); output.KindOf(got.err) != kindNotFound || !strings.Contains(got.err.Error(), "'farcast redeploy "+writeName+"' starts it anew") || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
		got := r.run(t, output.ModeHuman, r.rekeyer(t, "--account"), []string{writeName}, []string{"y\n", "y\n"})
		if got.err != nil || !strings.Contains(got.stderr, "the certificate renewer has written nothing since ") {
			t.Errorf("with a new account it ended with %v\n%s", got.err, got.stderr)
		}
	})
	// What one hostname waits for is said beside the question and in the result.
	today := planNow.UTC().Format(time.DateOnly)
	waits := func(why string) string { return fmt.Sprintf(msgSeenWaits, pubHost, why) }
	usedUp := waits(fmt.Sprintf(msgSeenToday, certstatus.OrdersADay))
	pause := certstatus.At(planNow.Add(9 * time.Minute))
	for name, c := range map[string]struct {
		h             certstatus.Hostname
		says, account string // the second for a new account
	}{
		"nobody could ask its DNS":     {certstatus.Hostname{State: certstatus.WaitingForDNS}, waits(msgSeenNoDNS), ""},
		"waits for DNS":                {certstatus.Hostname{State: certstatus.WaitingForDNS, CAA: dnsrecords.Missing, TXT: dnsrecords.Right}, waits(msgSeenDNS), ""},
		"good, and the TXT is gone":    {certstatus.Hostname{State: certstatus.Good, CAA: dnsrecords.Right, TXT: dnsrecords.Missing}, waits(msgSeenDNS), ""},
		"good, and the CAA is wrong":   {certstatus.Hostname{State: certstatus.Good, CAA: dnsrecords.OtherAuthority, TXT: dnsrecords.Right}, waits(msgSeenDNS), ""},
		"good, after today's orders":   {certstatus.Hostname{State: certstatus.Good, Day: today, Orders: certstatus.OrdersADay}, usedUp, usedUp},
		"refused":                      {certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: certstatus.Refused, Next: pause}, fmt.Sprintf(msgSeenFailed, pubHost, problemWords[certstatus.Refused].says), ""},
		"the pause of one hostname":    {certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: certstatus.NoWay, Next: pause}, fmt.Sprintf(msgSeenFailed, pubHost, problemWords[certstatus.NoWay].says), ""},
		"it cannot be written":         {certstatus.Hostname{State: certstatus.WaitingToRetry, Problem: certstatus.NoWrite}, fmt.Sprintf(msgSeenStuck, pubHost, fmt.Sprintf(msgStuckOne, writeName)), fmt.Sprintf(msgSeenStuck, pubHost, fmt.Sprintf(msgStuckOne, writeName))},
		"good, after yesterday's":      {certstatus.Hostname{State: certstatus.Good, Day: "2026-01-01", Orders: certstatus.OrdersADay}, "", ""},
		"good, and nobody asked yet":   {certstatus.Hostname{State: certstatus.Good}, "", ""},
		"good, and both records right": {certstatus.Hostname{State: certstatus.Good, CAA: dnsrecords.Right, TXT: dnsrecords.Right, Day: today, Orders: 1}, "", ""},
	} {
		for _, account := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a new account %v", name, account), func(t *testing.T) {
				r := opened(t)
				says(t, r, c.h)
				flags, want := []string{}, c.says
				if account {
					flags, want = []string{"--account"}, c.account
				}
				shown := r.run(t, output.ModeJSON, r.rekeyer(t, append(flags, "--plan")...), []string{writeName}, nil)
				got := r.run(t, output.ModeJSON, r.rekeyer(t, append(flags, "--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest)...), []string{writeName}, nil)
				if got.err != nil {
					t.Fatal(got.err)
				}
				var lines []string
				for _, w := range printedAs[publishRekeyResult](t, got.stdout).Waiting {
					if w.Hostname != pubHost {
						t.Errorf("it waits: %+v", w)
					}
					lines = append(lines, w.Says)
				}
				if strings.Join(lines, " ") != want {
					t.Errorf("the result says %q, want %q", lines, want)
				}
				human := r.run(t, output.ModeHuman, r.rekeyer(t, flags...), []string{writeName}, []string{"y\n", "y\n"})
				_, asked := warningsIn(human.stderr)
				for at, text := range map[string]string{"the question": asked, "the result": human.stdout} {
					if human.err != nil || want != "" && !strings.Contains(text, want) || want == "" && strings.Contains(text, "https://"+pubHost+" ") {
						t.Errorf("%v, and %s says:\n%s", human.err, at, text)
					}
				}
			})
		}
	}
	t.Run("its record is damaged", func(t *testing.T) {
		r := opened(t)
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, "{")
		if got := r.run(t, output.ModeHuman, r.rekeyer(t), []string{writeName}, []string{"y\n"}); got.err != nil || !strings.Contains(got.stderr, msgSeenUnknown) ||
			!strings.Contains(got.stdout, msgSeenUnknown) {
			t.Errorf("it ended with %v\n%s\n%s", got.err, got.stderr, got.stdout)
		}
	})
}

// What the command asked about may change before the yes. It reads all of it
// again then, and writes nothing.
func TestPublishReadsAgainAfterTheYes(t *testing.T) {
	afterwards := func(t *testing.T, r *publishRig, changes func()) {
		t.Helper()
		done := false
		r.mark = len(r.s.Requests())
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.As == "writer" && !done {
				done = true
				changes()
			}
			return 0, nil, false
		}
	}
	t.Run("the renewer lost the account's key", func(t *testing.T) {
		r := opened(t)
		afterwards(t, r, func() {
			d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: r.routes(t).Revision, Account: r.routes(t).ACMEAccount,
				Hostnames: []certstatus.Hostname{{Hostname: pubHost, Namespace: "shop", Application: "web", State: certstatus.WaitingToRetry, Problem: certstatus.NoKey}}}
			raw, err := d.Marshal()
			if err != nil {
				t.Error(err)
			}
			r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
		})
		if got := r.rekey(t); got.err == nil || !strings.Contains(got.err.Error(), "cannot make certificates now") || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
	t.Run("another machine set another budget", func(t *testing.T) {
		r := opened(t)
		afterwards(t, r, func() {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
				d.Revision, d.Budget.MonthlyUSDCents, d.Budget.Raised = d.Revision+1, 1500, d.Budget.Raised+1
			})
		})
		if got := r.setBudget(t, "20"); got.err == nil || !strings.Contains(got.err.Error(), msgAddMoved) || len(r.written()) > 0 || r.routes(t).Budget.MonthlyUSDCents != 1500 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
}

// A `rekey --account` that ends before the record leaves the old account open, so
// everything else goes on with it. One that ends later leaves a record that says
// so, and what cannot go on refuses.
func TestPublishAfterAHalfRekey(t *testing.T) {
	other := []string{writeName, "https://" + otherHost}
	stopped := func(t *testing.T, r *publishRig, write int) {
		t.Helper()
		r.stopAt(write, func(kubetest.Request) {})
		if got := r.rekey(t, "--account"); got.err == nil {
			t.Fatal("it was not stopped")
		}
		r.before = nil
	}
	works := func(t *testing.T, r *publishRig) {
		t.Helper()
		ca, _ := r.authority(t, authority.Google)
		if now := r.routes(t).ACMEAccount; ca.Closed(now) || !r.hasAccount(t) {
			t.Errorf("the record names %s, closed: %v. The renewer has it: %v", now, ca.Closed(now), r.hasAccount(t))
		}
	}

	noted := func(t *testing.T, r *publishRig) {
		t.Helper()
		if is, want := r.kept(t).Public.Account, r.routes(t).ACMEAccount; is == "" || is != want {
			t.Errorf("this machine notes the account %q, and the record names %q", is, want)
		}
	}

	t.Run("before the record", func(t *testing.T) {
		r := opened(t)
		before := r.routes(t).ACMEAccount
		stopped(t, r, 1)
		got := r.run(t, output.ModeHuman, r.adder(t, "--app", pubAppAt), other, []string{"y\n"})
		if got.err != nil || r.routes(t).ACMEAccount != before || strings.Contains(got.stderr, "This machine did not write") {
			t.Fatalf("it ended with %v\n%s", got.err, got.stderr)
		}
		r.isOpenOnly(t, otherHost)
		works(t, r)
		r.mustRekey(t, "--account")
		works(t, r)
		if ca, _ := r.authority(t, authority.Google); len(ca.StillOpen()) != 1 {
			t.Errorf("the open accounts are %v", ca.StillOpen())
		}
	})
	for write := 2; write < rekeyWrites; write++ {
		t.Run(fmt.Sprintf("after the record, before write %d", write+1), func(t *testing.T) {
			r := opened(t)
			stopped(t, r, write)
			r.mark = len(r.s.Requests())
			if got := r.addAt(t, other, "--app", pubAppAt); got.err == nil || !strings.Contains(got.err.Error(), "it only finishes its work") || len(r.written()) > 0 {
				t.Fatalf("it ended with %v and wrote %v", got.err, r.written())
			}
			r.mustRekey(t, "--account")
			if got := r.addAt(t, other, "--app", pubAppAt); got.err != nil {
				t.Fatal(got.err)
			}
			r.isOpen(t, pubHost, otherHost)
			works(t, r)
		})
	}

	// Two commands that finish the same one: the renewer's two halves have to come
	// from one of them.
	t.Run("two at once", func(t *testing.T) {
		r := opened(t)
		stopped(t, r, 2)
		var other answered
		ran := false
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if !ran && strings.HasSuffix(q.Path, "/configmaps/"+fldeploy.PolicyConfigMap) && isWrite(q) {
				ran = true
				other = r.rekey(t, "--account")
			}
			return 0, nil, false
		}
		got := r.rekey(t, "--account")
		if !ran || other.err != nil || !errors.Is(got.err, errRecordMoved) {
			t.Errorf("the one in between ended with %v, and the other one with %v", other.err, got.err)
		}
		r.isOpen(t, pubHost)
		works(t, r)
	})

	// The key of the recorded account is here, and this machine's note of the
	// account is not. That is no record of another machine, and the note comes back.
	t.Run("without this machine's note of the account", func(t *testing.T) {
		r := opened(t)
		r.keep(t, func(m *config.InstanceMetadata) { m.Public.Account = "" })
		got := r.run(t, output.ModeHuman, r.adder(t, "--app", pubAppAt), other, []string{"y\n"})
		if got.err != nil || strings.Contains(got.stderr, "This machine did not write") {
			t.Fatalf("it ended with %v\n%s", got.err, got.stderr)
		}
		noted(t, r)
	})
	t.Run("the next first site without this machine's note of the account", func(t *testing.T) {
		r := opened(t)
		if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
			t.Fatal(got.err)
		}
		r.reserved(t).keep(t, func(m *config.InstanceMetadata) { m.Public.Account = "" })
		r.mustAdd(t, addFlags...)
		noted(t, r)
	})

	// The old account could not be closed, and then the last site went. The next
	// first site closes it.
	t.Run("the first site after it", func(t *testing.T) {
		r := opened(t)
		first := r.routes(t).ACMEAccount
		ca, _ := r.authority(t, authority.Google)
		silentAt(ca, "/acct/", http.StatusServiceUnavailable)
		r.mustRekey(t, "--account")
		ca.Before = nil
		if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
			t.Fatal(got.err)
		}
		r.reserved(t)
		shown := r.run(t, output.ModeJSON, r.adder(t, append(slices.Clone(addFlags), "--plan")...), addArgs, nil)
		if shown.err != nil || !strings.Contains(shown.stdout, fmt.Sprintf(msgAuthorityStray, first)) {
			t.Errorf("%v, and the plan does not name the account that is closed:\n%s", shown.err, shown.stdout)
		}
		r.mustAdd(t, addFlags...)
		works(t, r)
		if files, err := r.dir.PublicKeys(writeName); !ca.Closed(first) || err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
			t.Errorf("closed: %v, and the key files are %v, %v", ca.Closed(first), files, err)
		}
	})
	t.Run("to another authority", func(t *testing.T) {
		r := opened(t, "--authority", authority.GoogleStaging)
		stopped(t, r, 2)
		if res := r.mustRekey(t, "--account", "--authority", authority.Google); res.OldAccount != oldClosed {
			t.Errorf("the result is %+v", res)
		}
		works(t, r)
		if ca, _ := r.authority(t, authority.GoogleStaging); len(ca.StillOpen()) != 0 {
			t.Errorf("open on the test side are %v", ca.StillOpen())
		}
		if files, err := r.dir.PublicKeys(writeName); err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
			t.Errorf("the key files are %v, %v", files, err)
		}
	})
}

// Somebody deleted everything that says that something was public, and the first
// site gets its certificates from another authority. The account from before is
// closed first.
func TestPublishAddAtAnotherAuthorityClosesTheAccountBefore(t *testing.T) {
	r := opened(t, "--authority", authority.GoogleStaging)
	before := r.routes(t).ACMEAccount
	if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
		t.Fatal(got.err)
	}
	r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
	r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
	empty, err := routes.EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	r.s.Put(json.RawMessage(empty))
	r.forgotten(t)
	r.reserved(t)
	shown := r.run(t, output.ModeJSON, r.adder(t, append(slices.Clone(addFlags), "--plan")...), addArgs, nil)
	if shown.err != nil || !strings.Contains(shown.stdout, fmt.Sprintf(msgAuthorityStray, before)) {
		t.Errorf("%v, and the plan does not name the account:\n%s", shown.err, shown.stdout)
	}
	r.mustAdd(t, addFlags...)
	if ca, _ := r.authority(t, authority.GoogleStaging); !ca.Closed(before) {
		t.Error("the account from before is open, and its key is gone")
	}
}

// What the authority says to the end of an account decides what farcast claims.
func TestPublishRekeySaysWhatBecameOfTheOldAccount(t *testing.T) {
	for problem, want := range map[string]string{
		"unauthorized":       "It may be closed already",
		"userActionRequired": "It may still be open, and farcast cannot close it any more",
		"malformed":          "It may still be open, and farcast cannot close it any more",
	} {
		t.Run(problem, func(t *testing.T) {
			r := opened(t)
			ca, _ := r.authority(t, authority.Google)
			ca.Before = func(w http.ResponseWriter, q *http.Request) bool {
				if !strings.HasPrefix(q.URL.Path, "/acct/") {
					return false
				}
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprintf(w, `{"type":"urn:ietf:params:acme:error:%s","status":403}`, problem)
				return true
			}
			if got := r.rekey(t, "--account"); got.err != nil || !strings.Contains(got.stderr, want) {
				t.Errorf("it ended with %v and said:\n%s", got.err, got.stderr)
			}
		})
	}
}

func TestPublishWithADamagedKeyFile(t *testing.T) {
	r := opened(t)
	if err := r.dir.SavePublicKey(writeName, config.PublicKeyFile, []byte("not a key")); err != nil {
		t.Fatal(err)
	}
	if got := r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt); got.err != nil {
		t.Errorf("another hostname, which needs no key: %v", got.err)
	}
	if got := r.rekey(t, "--account"); got.err == nil || !strings.Contains(got.err.Error(), "move it away and run the command again") {
		t.Errorf("rekey --account ended with %v", got.err)
	}
	r.losesKey(t)
	r.mustRekey(t, "--account")
}

// `rm` closes the application to visitors before it writes the record. When that
// write did not come through, the site is open as before.
func TestPublishRmThatCannotWriteTheRecord(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int // 0 for a command that somebody stops
		says   string
	}{
		{"the cluster refuses it", http.StatusForbidden, pubURL + " is not closed: "},
		{"nobody knows the answer", http.StatusInternalServerError, "nobody knows whether " + pubURL + " is closed: "},
		{"stopped by somebody", 0, "nobody knows whether " + pubURL + " is closed: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := opened(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			refused := false
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if refused || sentRecord(t, q) == nil {
					return 0, nil, false
				}
				if refused = true; r.admits(t, "web") {
					t.Error("the policy admits visitors while the record is written")
				}
				if c.status == 0 {
					cancel()
				}
				status := cmp.Or(c.status, http.StatusInternalServerError)
				return status, fmt.Appendf(nil, `{"kind":"Status","apiVersion":"v1","status":"Failure","code":%d,"message":"no"}`, status), true
			}
			env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
			err := r.remover(t, "--yes").Run(ctx, env, rmArgs)
			if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "kept out") {
				t.Errorf("it ended with %v", err)
			}
			r.before = nil
			r.isOpen(t, pubHost)
			if !r.admits(t, "web") {
				t.Error("it says that the site is not closed, and nobody gets in")
			}
		})
	}
	t.Run("and the policy cannot be written either", func(t *testing.T) {
		r := opened(t)
		n := 0
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if isWrite(q) {
				n++
			}
			return http.StatusForbidden, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":403,"message":"no"}`), isWrite(q) && n > 1
		}
		got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
		if got.err == nil || !strings.Contains(got.err.Error(), pubURL+" is not closed: ") || !strings.Contains(got.err.Error(), "Visitors may be kept out of "+pubAppAt+" already. The same command goes on from here") {
			t.Errorf("it ended with %v", got.err)
		}
		r.before = nil
		if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil || len(r.routes(t).Routes) != 0 {
			t.Errorf("the same command: %v, %+v", got.err, r.routes(t))
		}
	})
}

// The words of a second `rm` go by what the route record says, and not by what
// this run did itself.
func TestPublishRmOfWhatIsClosedAlready(t *testing.T) {
	refuses := func(r *publishRig, write bool) {
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			return http.StatusForbidden, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":403,"message":"no"}`),
				isWrite(q) == write && strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName)
		}
	}
	for _, c := range []struct {
		name        string
		open, write bool // the site is open, and the record's write is refused and not its reading
		says        string
	}{
		{"closed, and the record cannot be written", false, true, pubURL + " is closed, and something is left to do. The same command goes on from here"},
		{"closed, and nobody can read the record", false, false, "nobody knows whether " + pubURL + " is closed: "},
		{"open, and nobody can read the record", true, false, "nobody knows whether " + pubURL + " is closed: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := opened(t)
			if !c.open {
				if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
					t.Fatal(got.err)
				}
			}
			refuses(r, c.write)
			if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err == nil || !strings.Contains(got.err.Error(), c.says) || strings.Contains(got.err.Error(), "is not closed") {
				t.Errorf("it ended with %v", got.err)
			}
		})
	}
	t.Run("a damaged record that cannot be written", func(t *testing.T) {
		r := opened(t)
		r.configMap(routes.ConfigMapName, routes.Key, "{")
		refuses(r, true)
		got := r.run(t, output.ModeJSON, r.remover(t, "--yes", "--everything"), []string{writeName}, nil)
		if got.err == nil || !strings.Contains(got.err.Error(), "is not closed: ") || strings.Contains(got.err.Error(), "Another command") {
			t.Errorf("it ended with %v", got.err)
		}
	})
}

// Another command opens a second hostname of the same application while `rm`
// closes the first one. Its policy is opened again, and more than once if need
// be. When that fails, the command says what helps.
func TestPublishRmLetsTheVisitorsOfAnotherHostnameIn(t *testing.T) {
	for _, fails := range []int{0, 1, 3} {
		t.Run(fmt.Sprintf("%d writes fail", fails), func(t *testing.T) {
			r := opened(t)
			opens, n := true, fails
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if d := sentRecord(t, q); d != nil && opens {
					opens = false
					r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
						other := d.Routes[0]
						other.Hostname = otherHost
						d.Revision, d.Routes = d.Revision+1, append([]routes.Route{other}, d.Routes...)
					})
				} else if !opens && n > 0 && isWrite(q) && strings.Contains(q.Path, "/networkpolicies/") {
					n--
					return http.StatusInternalServerError, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":500,"message":"no"}`), true
				}
				return 0, nil, false
			}
			got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
			if _, open := pathOf(r.routes(t), otherHost); !open {
				t.Error("the other hostname is closed too")
			}
			if stays := fails == 3; stays != !r.admits(t, "web") || (got.err != nil) != stays ||
				stays && !strings.Contains(got.err.Error(), "visitors are kept out of "+pubAppAt+", and a hostname leads there") {
				t.Errorf("it ended with %v, and visitors come in: %v", got.err, r.admits(t, "web"))
			}
		})
	}
}

// sentRecord is the route record in a write of it, nil for any other request.
func sentRecord(t *testing.T, q kubetest.Request) *routes.Document {
	t.Helper()
	if !isWrite(q) || !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
		return nil
	}
	var sent struct{ Data map[string]string }
	if err := yaml.Unmarshal(q.Body, &sent); err != nil {
		t.Fatal(err)
	}
	d, err := routes.Parse([]byte(sent.Data[routes.Key]))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Two commands that open the same hostname announce it with the same words. The
// one whose write the cluster refused was not the one that wrote them.
func TestPublishAddDoesNotTakeAnothersRecordForItsOwn(t *testing.T) {
	r := opened(t)
	first := true
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if d := sentRecord(t, q); d != nil && first {
			first = false
			raw, err := d.Marshal()
			if err != nil {
				t.Error(err)
			}
			r.record(t, string(raw)) // the other one was a moment faster
			r.mark = len(r.s.Requests())
		}
		return 0, nil, false
	}
	got := r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt)
	if !errors.Is(got.err, errRecordMoved) || strings.Contains(got.err.Error(), "is not open") || len(r.written()) > 1 {
		t.Errorf("it ended with %v and wrote %v", got.err, r.written())
	}
}

// The answer of a write is lost, and then another command writes on top of it.
// Nobody can say from the record whether the first write came through.
func TestPublishWhenAnotherCommandWritesOnALostAnswer(t *testing.T) {
	covers := func(r *publishRig, n int) {
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			d := sentRecord(t, q)
			if d == nil {
				return 0, nil, false
			}
			if n--; n != -1 {
				return 0, nil, false
			}
			d.Revision, d.Budget.MonthlyUSDCents = d.Revision+1, d.Budget.MonthlyUSDCents+100
			raw, err := d.Marshal()
			if err != nil {
				t.Error(err)
			}
			r.record(t, string(raw))
			return http.StatusInternalServerError, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":500,"message":"no"}`), true
		}
	}
	const covered = "Another command wrote the record at the same moment"
	r := newPublishRig(t).reserved(t)
	covers(r, 1)
	if got := r.add(t, addFlags...); got.err == nil || !strings.Contains(got.err.Error(), covered) || !strings.Contains(got.err.Error(), "nobody knows whether "+pubURL+" is open: ") || strings.Contains(got.err.Error(), "is not open") {
		t.Errorf("add ended with %v", got.err)
	}
	r = opened(t)
	covers(r, 0)
	// The hostname is gone from the record that the other command wrote.
	if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err == nil || !strings.Contains(got.err.Error(), covered) || !strings.Contains(got.err.Error(), pubURL+" is closed, and something is left to do. ") {
		t.Errorf("rm ended with %v", got.err)
	}
}
