package cli

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// rekeyer is a `publish rekey` command.
func (r *publishRig) rekeyer(t *testing.T, flags ...string) *publishRekeyCommand {
	t.Helper()
	c := withFlags(t, &publishRekeyCommand{}, flags...)
	c.publishSeams = r.seams()
	c.openProvider = providerOf(r.cloud)
	c.authorityAt = func(a authority.Authority, account string, key crypto.Signer) certificateAuthority {
		_, way := r.authority(t, a.Name)
		return order.New(a, account, key, way)
	}
	return c
}

func (r *publishRig) rekey(t *testing.T, flags ...string) answered {
	t.Helper()
	return r.run(t, output.ModeJSON, r.rekeyer(t, flags...), []string{writeName}, []string{"y\n", "y\n"})
}

// hasAccount reports whether the certificate renewer has the key of the account
// that the route record names.
func (r *publishRig) hasAccount(t *testing.T) bool {
	t.Helper()
	return string(r.secretIn(t, routes.Namespace, deploy.AccountSecret, "account")) == r.routes(t).ACMEAccount
}

func (r *publishRig) mustRekey(t *testing.T, flags ...string) publishRekeyResult {
	t.Helper()
	got := r.rekey(t, flags...)
	if got.err != nil {
		t.Fatalf("rekey: %v\n%s", got.err, got.stderr)
	}
	return printedAs[publishRekeyResult](t, got.stdout)
}

// opened is an instance whose first site was opened by `publish add`, so this
// machine has the account's key.
func opened(t *testing.T, flags ...string) *publishRig {
	t.Helper()
	r := newPublishRig(t).reserved(t)
	r.mustAdd(t, append(slices.Clone(addFlags), flags...)...)
	r.mark, r.cloud.asked = len(r.s.Requests()), 0
	return r
}

// losesKey takes the account's key off this machine.
func (r *publishRig) losesKey(t *testing.T) {
	t.Helper()
	if err := os.Remove(filepath.Join(r.dir.InstancePath(writeName), "concourse", config.PublicKeyFile)); err != nil {
		t.Fatal(err)
	}
}

const (
	// The renewer orders nothing without its record, so every rekey makes the
	// missing one. A record that is there stays.
	makesStatus   = "POST /api/v1/namespaces/farcast-system/configmaps/" + routes.CertificatesConfigMap
	writesPolicy  = "PATCH /api/v1/namespaces/farcast-system/configmaps/" + fldeploy.PolicyConfigMap
	writesEgress  = "PATCH /api/v1/namespaces/farcast-system/secrets/" + deploy.EgressSecret
	writesAccount = "PATCH /api/v1/namespaces/farcast-system/secrets/" + deploy.AccountSecret
)

// A plain rekey is one number in the route record. It asks no authority and
// reads no key of this machine, so a damaged file does not stop it.
func TestPublishRekey(t *testing.T) {
	r := opened(t)
	before := r.routes(t)
	if err := r.dir.SavePublicKey(writeName, config.PublicKeyFile, []byte("no key")); err != nil {
		t.Fatal(err)
	}
	args := []string{writeName}
	shown := r.run(t, output.ModeJSON, r.rekeyer(t, "--plan"), args, nil)
	if shown.err != nil || len(r.written()) > 0 {
		t.Fatalf("%v, and it wrote %v", shown.err, r.written())
	}
	c := r.rekeyer(t, "--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest)
	c.authorityAt = nil // the default would leave this machine
	got := r.run(t, output.ModeJSON, c, args, nil)
	if got.err != nil {
		t.Fatal(got.err)
	}
	after := r.routes(t)
	if after.Rekey != before.Rekey+1 || after.ACMEAccount != before.ACMEAccount || !slices.Equal(r.written(), []string{makesStatus, writesRoutes}) {
		t.Errorf("it wrote %v, and the record is %+v", r.written(), after)
	}
	if res := printedAs[publishRekeyResult](t, got.stdout); res.Rekey != after.Rekey || res.OldAccount != "" || !slices.Equal(res.Hostnames, []string{pubHost}) || len(res.DNS) > 0 {
		t.Errorf("the result is %+v", res)
	}

	r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
	human := r.run(t, output.ModeHuman, r.rekeyer(t), args, []string{"y\n"})
	if human.err != nil || r.s.Stored("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap) == nil {
		t.Errorf("%v, or the renewer's record was not made again", human.err)
	}
	for _, w := range []string{`Make all certificates of instance "` + writeName + `" new? [y/N]`, "An old certificate is taken away after an hour at the latest"} {
		if !strings.Contains(human.stderr, w) {
			t.Errorf("the question does not say %q:\n%s", w, human.stderr)
		}
	}
	if !strings.Contains(human.stdout, "An old certificate serves until the new one is there, for an hour at the latest") {
		t.Errorf("it says:\n%s", human.stdout)
	}

	// TechnoCore had closed everything. That is said, and what comes first.
	r.state, r.reason = "closed", kernel.StopReasonPublicMeter
	r.partsLook(t)
	human = r.run(t, output.ModeHuman, r.rekeyer(t), args, []string{"y\n"})
	if human.err != nil || !strings.Contains(human.stderr, "TechnoCore keeps everything public closed now (") ||
		!strings.Contains(human.stdout, reopeningAfter(writeName, kernel.StopReasonPublicMeter, true)+"\n") {
		t.Errorf("%v\n%s\n%s", human.err, human.stderr, human.stdout)
	}
}

// The new account is on this machine, in the record and with the renewer, and
// the old one is closed.
func TestPublishRekeyOfTheAccount(t *testing.T) {
	r := opened(t)
	before := r.routes(t)
	args := []string{writeName}
	shown := r.run(t, output.ModeJSON, r.rekeyer(t, "--account", "--plan"), args, nil)
	if shown.err != nil || len(r.written()) > 0 || r.cloud.asked > 0 {
		t.Fatalf("%v, it wrote %v and asked for %d one-time secrets", shown.err, r.written(), r.cloud.asked)
	}
	if files, err := r.dir.PublicKeys(writeName); err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
		t.Fatalf("a plan made the key files %v, %v", files, err)
	}
	got := r.run(t, output.ModeJSON, r.rekeyer(t, "--account", "--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest), args, nil)
	if got.err != nil {
		t.Fatal(got.err)
	}
	after := r.routes(t)
	ca, _ := r.authority(t, authority.Google)
	if after.ACMEAccount == before.ACMEAccount || after.Rekey != before.Rekey+1 || !ca.Closed(before.ACMEAccount) || ca.Closed(after.ACMEAccount) {
		t.Errorf("the record went from %+v to %+v", before, after)
	}
	if want := []string{makesStatus, writesRoutes, writesPolicy, writesEgress, writesAccount}; !slices.Equal(r.written(), want) {
		t.Errorf("it wrote %v, want %v", r.written(), want)
	}
	r.isOpen(t, pubHost)
	res := printedAs[publishRekeyResult](t, got.stdout)
	if res.OldAccount != oldClosed || res.Account != after.ACMEAccount || len(res.DNS) != 2 ||
		res.DNS[0].Record != "CAA" || res.DNS[1].Record != "TXT" || !strings.Contains(res.DNS[0].Value+res.DNS[1].Value, after.ACMEAccount) {
		t.Errorf("the result is %+v", res)
	}
	if strings.Contains(shown.stdout, "account/2") || !strings.Contains(shown.stdout, placeholderAccount) {
		t.Errorf("the plan names an account that is not there yet:\n%s", shown.stdout)
	}
}

// rekeyWrites is the number of writes to the cluster that replace the account of
// an open site.
const rekeyWrites = 5

// A command that ends before any of its writes is finished by the same one. No
// account is left that nobody can close, and the new one is never closed.
func TestAStoppedPublishRekey(t *testing.T) {
	finished := func(t *testing.T, r *publishRig, before string) {
		t.Helper()
		r.before = nil
		r.mustRekey(t, "--account")
		r.isOpen(t, pubHost)
		ca, _ := r.authority(t, authority.Google)
		now := r.routes(t).ACMEAccount
		if now == before || !ca.Closed(before) || ca.Closed(now) || r.cloud.asked > 1 {
			t.Errorf("the account went from %s (closed: %v) to %s (closed: %v), with %d one-time secrets", before, ca.Closed(before), now, ca.Closed(now), r.cloud.asked)
		}
		if n := r.routes(t).Rekey; n != 1 {
			t.Errorf("the record's number is %d", n)
		}
	}
	for n := range rekeyWrites {
		t.Run(fmt.Sprintf("before write %d", n+1), func(t *testing.T) {
			t.Parallel()
			r := opened(t)
			before := r.routes(t).ACMEAccount
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			r.stopAt(n, func(kubetest.Request) { stop() })
			env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
			env.In = types("y\n", "y\n")
			err := r.rekeyer(t, "--account").Run(ctx, env, []string{writeName})
			if err == nil || n > 0 && !strings.Contains(err.Error(), "The same command goes on from here") {
				t.Fatalf("it ended with %v", err)
			}
			finished(t, r, before)
		})
	}

	// The authority gives no answer about the new account, so nothing changes.
	t.Run("no answer about the new account", func(t *testing.T) {
		r := opened(t)
		before := r.routes(t).ACMEAccount
		ca, _ := r.authority(t, authority.Google)
		silentAt(ca, "/new-acct", http.StatusServiceUnavailable)
		got := r.rekey(t, "--account")
		if got.err == nil || !strings.Contains(got.err.Error(), "this machine cannot reach it") || !strings.Contains(got.err.Error(), "The same command goes on from here") || len(r.written()) != 1 || ca.Closed(before) {
			t.Fatalf("%v, and it wrote %v", got.err, r.written())
		}
		ca.Before, r.cloud.asked = nil, 0 // that one-time secret is used up, or lost
		finished(t, r, before)
	})
}

// silentAt keeps an authority from answering under a path, until ca.Before is nil
// again.
func silentAt(ca *ordertest.Authority, path string, status int) {
	ca.Before = func(w http.ResponseWriter, q *http.Request) bool {
		if strings.HasPrefix(q.URL.Path, path) {
			w.WriteHeader(status)
			return true
		}
		return false
	}
}

// An authority that says nothing about the old account holds up nothing. The
// command shows the new DNS records, the key stays, and whichever command comes
// next tries to close the account again.
func TestPublishRekeyWhenTheOldAuthoritySaysNothing(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		for _, next := range []string{"add", "rekey --account", "the first add after rm"} {
			t.Run(fmt.Sprintf("%d, then %s", status, next), func(t *testing.T) {
				t.Parallel()
				r := opened(t, "--authority", authority.GoogleStaging)
				first := r.routes(t).ACMEAccount
				ca, _ := r.authority(t, authority.GoogleStaging)
				silentAt(ca, "/acct/", status)
				got := r.rekey(t, "--account", "--authority", authority.Google)
				if got.err != nil || ca.Closed(first) || len(r.written()) != rekeyWrites {
					t.Fatalf("%v, and it wrote %v", got.err, r.written())
				}
				res := printedAs[publishRekeyResult](t, got.stdout)
				if res.OldAccount != oldSilent || len(res.DNS) != 2 || !strings.Contains(res.DNS[0].Value, r.routes(t).ACMEAccount) {
					t.Errorf("the result is %+v", res)
				}
				if !strings.Contains(got.stderr, "the account "+first+", which the instance does not use any more, may still be open") {
					t.Errorf("nobody is told of the old account:\n%s", got.stderr)
				}
				second := r.routes(t).ACMEAccount
				again := func() {
					t.Helper()
					var got answered
					switch next {
					case "add":
						if len(r.routes(t).Routes) > 1 {
							got = r.run(t, output.ModeJSON, r.remover(t, "--yes"), []string{writeName, "https://" + otherHost}, nil)
							if got.err != nil {
								t.Fatal(got.err)
							}
						}
						got = r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt)
					case "rekey --account":
						got = r.rekey(t, "--account")
					default:
						if got = r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
							t.Fatal(got.err)
						}
						r.reserved(t)
						got = r.add(t, addFlags...)
					}
					if got.err != nil {
						t.Fatalf("%s: %v", next, got.err)
					}
				}
				again()
				if ca.Closed(first) {
					t.Fatal("the authority was to be silent")
				}
				ca.Before = nil
				again()
				if files, err := r.dir.PublicKeys(writeName); !ca.Closed(first) || err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
					t.Errorf("closed: %v, and the key files are %v, %v", ca.Closed(first), files, err)
				}
				if now := r.routes(t).ACMEAccount; (now != second) != (next == "rekey --account") {
					t.Errorf("the account went from %s to %s", second, now)
				}
			})
		}
	}
}

// Another publish command in between wins. The next one of these goes on.
func TestPublishRekeyStopsWhenAnotherCommandWrites(t *testing.T) {
	for n := range rekeyWrites {
		t.Run(fmt.Sprintf("before write %d", n+1), func(t *testing.T) {
			r := opened(t)
			before := r.routes(t).ACMEAccount
			left := n
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if isWrite(q) {
					if left--; left == -1 {
						r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Former = append(d.Former, otherHost) })
					}
				}
				return 0, nil, false
			}
			got := r.rekey(t, "--account")
			if !errors.Is(got.err, errRecordMoved) {
				t.Errorf("it ended with %v", got.err)
			}
			if d := r.routes(t); !slices.Contains(d.Former, otherHost) {
				t.Errorf("it wrote over the other command's record: %+v", d)
			}
			r.before = nil
			r.mustRekey(t, "--account")
			r.isOpen(t, pubHost)
			ca, _ := r.authority(t, authority.Google)
			if now := r.routes(t).ACMEAccount; now == before || ca.Closed(now) || !ca.Closed(before) {
				t.Errorf("the account went from %s to %s", before, now)
			}
		})
	}
}

// A machine without the key replaces the account too, and says that the old one
// stays open. So does one whose authority says no.
func TestPublishRekeyThatCannotCloseTheOldAccount(t *testing.T) {
	t.Run("no key here", func(t *testing.T) {
		r := opened(t)
		before := r.routes(t).ACMEAccount
		r.losesKey(t)
		shown := r.run(t, output.ModeJSON, r.rekeyer(t, "--account", "--plan"), []string{writeName}, nil)
		if shown.err != nil || !strings.Contains(shown.stdout, `"account":"`+plan.AccountLeft+`"`) || !strings.Contains(shown.stdout, "The new CAA record is the cure") {
			t.Errorf("%v\n%s", shown.err, shown.stdout)
		}
		if res := r.mustRekey(t, "--account"); res.OldAccount != oldNoKey {
			t.Errorf("the result is %+v", res)
		}
		r.isOpen(t, pubHost)
		if ca, _ := r.authority(t, authority.Google); ca.Closed(before) || r.routes(t).ACMEAccount == before {
			t.Error("the account was closed without its key, or was not replaced")
		}
	})
	t.Run("the authority says no", func(t *testing.T) {
		r := opened(t)
		ca, _ := r.authority(t, authority.Google)
		ca.Before = func(w http.ResponseWriter, q *http.Request) bool {
			if !strings.HasPrefix(q.URL.Path, "/acct/") {
				return false
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"type":"urn:ietf:params:acme:error:malformed","status":403}`)
			return true
		}
		if res := r.mustRekey(t, "--account"); res.OldAccount != oldRefused {
			t.Errorf("the result is %+v", res)
		}
		r.isOpen(t, pubHost)
	})
}

// An instance that began with the authority for tests goes on with the real one,
// and never back.
func TestPublishRekeyToAnotherAuthority(t *testing.T) {
	r := opened(t, "--authority", authority.GoogleStaging)
	staging := r.routes(t).ACMEAccount
	if res := r.mustRekey(t, "--account", "--authority", authority.Google); res.Authority != authority.Google || res.OldAccount != oldClosed {
		t.Errorf("the result is %+v", res)
	}
	r.isOpen(t, pubHost)
	if ca, _ := r.authority(t, authority.GoogleStaging); !ca.Closed(staging) {
		t.Error("the account for tests is still open")
	}
	r.mark = len(r.s.Requests())
	if got := r.rekey(t, "--account", "--authority", authority.GoogleStaging); got.err == nil || !strings.Contains(got.err.Error(), "never goes back") || len(r.written()) > 0 {
		t.Errorf("back to the authority for tests: %v, and it wrote %v", got.err, r.written())
	}
}

// With nothing open there is only the account to replace. The next site takes the
// new one.
func TestPublishRekeyWithoutASite(t *testing.T) {
	r := opened(t)
	before := r.routes(t).ACMEAccount
	if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
		t.Fatal(got.err)
	}
	r.mark = len(r.s.Requests())
	if got := r.rekey(t); output.KindOf(got.err) != kindNotFound || len(r.written()) > 0 {
		t.Errorf("a plain rekey ended with %v and wrote %v", got.err, r.written())
	}
	r.losesKey(t)
	if res := r.mustRekey(t, "--account"); len(res.Hostnames)+len(res.DNS) > 0 || !slices.Equal(r.written(), []string{writesRoutes}) {
		t.Errorf("the result is %+v, and it wrote %v", res, r.written())
	}
	if r.routes(t).ACMEAccount == before {
		t.Error("the account is the same")
	}
	r.reserved(t)
	r.mustAdd(t, addFlags...)
	r.isOpen(t, pubHost)
}

func TestPublishRekeyRefuses(t *testing.T) {
	for _, c := range []struct {
		name  string
		flags []string
		edit  func(t *testing.T, r *publishRig)
		kind  string
		says  string
	}{
		{"nothing was ever public", nil, func(t *testing.T, r *publishRig) {
			empty, err := routes.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
			r.forgotten(t)
		}, kindNotFound, "nothing was ever public"},
		{"a route record that TechnoCore alone remembers", nil, func(t *testing.T, r *publishRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, kindDocumentUnreadable, "'farcast publish rm atlas --everything' closes everything public"},
		{"a route record that somebody deleted", nil, func(t *testing.T, r *publishRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		}, kindDocumentUnreadable, "'farcast publish rm atlas --everything' closes everything public"},
		{"no renewer", nil, func(t *testing.T, r *publishRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}, kindNotFound, "the old ones would stay in use"},
		{"--yes", []string{"--yes"}, nil, "usage", "cannot be run with --yes"},
		{"--authority alone", []string{"--authority", "google"}, nil, "usage", "needs --account"},
		{"an unknown authority", []string{"--account", "--authority", "somebody"}, nil, "usage", "google"},
		{"no reader", nil, func(t *testing.T, r *publishRig) {
			r.keep(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		}, kindCredentialMissing, "reader grant"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := opened(t)
			if c.edit != nil {
				c.edit(t, r)
			}
			r.mark = len(r.s.Requests())
			got := r.rekey(t, c.flags...)
			var usage *usageError
			kind := output.KindOf(classified(got.err))
			if errors.As(got.err, &usage) {
				kind = "usage"
			}
			if got.err == nil || kind != c.kind || !strings.Contains(got.err.Error(), c.says) || len(r.written()) > 0 {
				t.Errorf("%v (%s), and it wrote %v", got.err, kind, r.written())
			}
		})
	}
}

// Certificates that the new account cannot revoke are said beside the plan.
func TestPublishRekeySaysWhatNobodyCanRevoke(t *testing.T) {
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "api"))
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
		d.Revision++
		d.Routes = slices.DeleteFunc(d.Routes, func(r routes.Route) bool { return r.Hostname == otherHost })
		d.Former = []string{otherHost}
	})
	r.partsLook(t)
	const want = "1 certificate for closed hostnames of shop/api valid until "
	got := r.run(t, output.ModeHuman, r.rekeyer(t, "--account"), []string{writeName}, []string{"n\n"})
	if got.err != nil || !strings.Contains(got.stderr, want) || !strings.Contains(got.stderr, "A plain 'farcast publish rekey "+writeName+"' before this one") {
		t.Errorf("%v\n%s", got.err, got.stderr)
	}
	if got := r.run(t, output.ModeHuman, r.rekeyer(t), []string{writeName}, []string{"n\n"}); strings.Contains(got.stderr, want) {
		t.Errorf("a plain rekey says it too:\n%s", got.stderr)
	}
}
