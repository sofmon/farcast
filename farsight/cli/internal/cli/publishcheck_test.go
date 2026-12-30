package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/technocore/kernel"
)

// checkRig is an instance with one public hostname where everything is right.
type checkRig struct {
	*publishRig
	dns     map[string]pubDNS // by hostname
	visited visited
	carries *fakeCarried // nil for a farcast that was built from source

	mu     sync.Mutex // the hostnames are visited side by side
	at     []string   // where the visits went
	serial string     // the certificate from the test side that the last one was to accept
}

func newCheckRig(t *testing.T) *checkRig {
	t.Helper()
	r := &checkRig{publishRig: newPublishRig(t), dns: map[string]pubDNS{}}
	r.site(t, webAt(t, pubHost, "web"))
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
		d.ACMEAccount, d.Address = "https://dv.acme-v02.api.pki.goog/account/one", pubNumber
	})
	r.partsLook(t)
	record := r.routes(t)
	r.keep(t, func(m *config.InstanceMetadata) {
		m.Public = &config.Public{Account: record.ACMEAccount, Addresses: []config.PublicAddress{{Name: record.AddressName, Address: record.Address, ShownAt: r.now}}}
	})
	r.dns[pubHost] = r.rightDNS(t)
	r.status(t, nil)
	r.renewerPod(48 * time.Hour)
	r.visited = visited{stage: visitAnswered, serial: "ab12", ends: r.now.AddDate(0, 0, 80), status: 200}
	r.mark = len(r.s.Requests())
	return r
}

func (r *checkRig) rightDNS(t *testing.T) pubDNS {
	t.Helper()
	record := r.routes(t)
	value := dnsrecords.Value("pki.goog", record.ACMEAccount)
	return pubDNS{addresses: []netip.Addr{netip.MustParseAddr(record.Address)}, caa: dnsrecords.Found{At: pubHost, Records: []dnsrecords.CAA{{Tag: "issue", Value: value}}}, txt: []string{value}}
}

// status writes the renewer's record with a good certificate, changed by edit.
func (r *checkRig) status(t *testing.T, edit func(*certstatus.Document, *certstatus.Hostname)) {
	t.Helper()
	record := r.routes(t)
	d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: record.Revision, Account: record.ACMEAccount}
	h := certstatus.Hostname{Hostname: pubHost, State: certstatus.Good, Namespace: "shop", Application: "web", CAA: dnsrecords.Right, TXT: dnsrecords.Right, Right: certstatus.At(r.now.Add(-time.Hour)),
		Begins: certstatus.At(r.now.AddDate(0, 0, -10)), Ends: certstatus.At(r.now.AddDate(0, 0, 80)), Renew: certstatus.At(r.now.AddDate(0, 0, 50)), Serial: "ab12", Rekey: record.Rekey}
	if edit != nil {
		edit(d, &h)
	}
	if h.Hostname != "" {
		d.Hostnames = append(d.Hostnames, h)
	}
	raw, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
}

// sees writes a look of TechnoCore at the public side, changed by edit.
func (r *checkRig) sees(t *testing.T, edit func(*kernel.PublicObservation)) {
	t.Helper()
	r.partsLook(t)
	raw := r.value(t, kernel.DefaultCheckpointName, kernel.CheckpointKey())
	cp, err := kernel.DecodeCheckpoint([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	r.look(t, r.spent(t, 12), func(next *kernel.Checkpoint) {
		next.Last, next.Observed, next.Public = cp.Last, cp.Observed, cp.Public
		edit(next.Observed.Public)
	})
}

// renewerPod is the certificate renewer's one Pod, made that long ago.
func (r *checkRig) renewerPod(age time.Duration) {
	r.s.Put(map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{
		"name": deploy.Renewer + "-1", "namespace": routes.Namespace, "creationTimestamp": r.now.Add(-age).UTC().Format(time.RFC3339),
		"labels": map[string]any{"app.kubernetes.io/name": deploy.Renewer}}})
}

// scaled gives one of Concourse's Deployments so many copies, and so many of
// them ready.
func (r *checkRig) scaled(t *testing.T, name string, desired, ready int) {
	t.Helper()
	d := storedAs[map[string]any](t, r.s, "apps/v1", "Deployment", routes.Namespace, name)
	d["spec"].(map[string]any)["replicas"] = desired
	d["status"] = map[string]any{"replicas": desired, "readyReplicas": ready, "availableReplicas": ready}
	r.s.Put(d)
}

// Addresses, CAA and TXT are what DNS says about each hostname.
func (r *checkRig) Addresses(ctx context.Context, h string) ([]netip.Addr, error) {
	return r.dns[h].Addresses(ctx, h)
}
func (r *checkRig) CAA(ctx context.Context, h string) (dnsrecords.Found, error) {
	return r.dns[h].CAA(ctx, h)
}
func (r *checkRig) TXT(ctx context.Context, name string) ([]string, error) {
	return r.dns[strings.TrimPrefix(name, "_validation-persist.")].TXT(ctx, name)
}

func (r *checkRig) check(t *testing.T, mode output.Mode) answered {
	t.Helper()
	c := &publishCheckCommand{dns: func() (publicDNS, error) { return r, nil }, now: func() time.Time { return r.now }}
	if r.carries != nil {
		c.carried = r.carries
	}
	c.visit = func(_ context.Context, hostname, address, serial string) visited {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.serial = serial
		r.at = append(r.at, hostname+" at "+address)
		return r.visited
	}
	got := r.run(t, mode, c, []string{writeName}, nil)
	for _, q := range r.s.Requests()[r.mark:] {
		if isWrite(q) || q.As == "writer" {
			t.Fatalf("it sent %s %s as the %s", q.Method, q.Path, q.As)
		}
	}
	return got
}

func (r *checkRig) checked(t *testing.T) publishCheckResult {
	t.Helper()
	got := r.check(t, output.ModeJSON)
	if got.err != nil {
		t.Fatal(got.err)
	}
	return printedAs[publishCheckResult](t, got.stdout)
}

func lineOf(t *testing.T, lines []checkLine, what string) checkLine {
	t.Helper()
	i := slices.IndexFunc(lines, func(l checkLine) bool { return l.What == what })
	if i < 0 {
		t.Fatalf("no line about %s in %+v", what, lines)
	}
	return lines[i]
}

func TestPublishCheckOfASiteThatWorks(t *testing.T) {
	r := newCheckRig(t)
	res := r.checked(t)
	if len(res.Hostnames) != 1 || !res.Well || !res.Hostnames[0].Serves || res.Hostnames[0].Next != "" || res.Authority != authority.Google || res.Address != pubNumber {
		t.Fatalf("%+v", res)
	}
	for _, l := range slices.Concat(res.Checks, res.Hostnames[0].Checks) {
		if l.State != checkRight || l.Next != "" || l.Record != nil {
			t.Errorf("%+v", l)
		}
	}
	if len(res.Notes)+len(res.GiveBack) != 0 {
		t.Errorf("notes %q, and to give back %v", res.Notes, res.GiveBack)
	}
	if !slices.Equal(r.at, []string{pubHost + " at " + pubNumber}) {
		t.Errorf("it visited %v", r.at)
	}
	got := r.check(t, output.ModeHuman)
	for _, w := range []string{"✓ public side: open. USD 0.00 of USD 10.00 are used this month.", "https://site.example leads to shop/web", "✓ A record: it leads to " + pubNumber, "✓ certificate: good until ", "✓ a visit: the site answers (200)"} {
		if !strings.Contains(got.stdout, w) {
			t.Errorf("it does not say %q:\n%s", w, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "Next:") {
		t.Errorf("nothing is wrong, and it names a next step:\n%s", got.stdout)
	}
}

// Each thing that can be wrong with one hostname has a line that says so, and a
// next step.
func TestWhatPublishCheckFinds(t *testing.T) {
	addr := func(as ...string) (out []netip.Addr) {
		for _, a := range as {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	dns := func(edit func(*pubDNS)) func(*testing.T, *checkRig) {
		return func(_ *testing.T, r *checkRig) { d := r.dns[pubHost]; edit(&d); r.dns[pubHost] = d }
	}
	status := func(edit func(*checkRig, *certstatus.Document, *certstatus.Hostname)) func(*testing.T, *checkRig) {
		return func(t *testing.T, r *checkRig) {
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) { edit(r, d, h) })
		}
	}
	none := func(h *certstatus.Hostname, s certstatus.State) {
		*h = certstatus.Hostname{Hostname: h.Hostname, State: s, Namespace: h.Namespace, Application: h.Application, CAA: h.CAA, TXT: h.TXT, Right: h.Right}
	}
	visit := func(v visited) func(*testing.T, *checkRig) {
		return func(_ *testing.T, r *checkRig) { r.visited = v }
	}
	for _, c := range []struct {
		name, what, state, says, next string
		serves                        bool
		edit                          func(*testing.T, *checkRig)
	}{
		{"no address", "a_record", checkWrong, "there is none", "at your DNS provider", false, dns(func(d *pubDNS) { d.addresses = nil })},
		{"another address", "a_record", checkWrong, "it leads to 198.51.100.7", "at your DNS provider", false, dns(func(d *pubDNS) { d.addresses = addr("198.51.100.7") })},
		{"two addresses", "a_record", checkWrong, "a second one that leads to 198.51.100.7", "at your DNS provider", false, dns(func(d *pubDNS) { d.addresses = append(d.addresses, addr("198.51.100.7")...) })},
		{"an IPv6 address", "aaaa_record", checkWrong, "2001:db8::1", "Remove the AAAA record", false, dns(func(d *pubDNS) { d.addresses = append(d.addresses, addr("2001:db8::1")...) })},
		{"DNS is silent", "a_record", checkUnknown, "could not be looked up", "", false, dns(func(d *pubDNS) { d.err = errors.New("no") })},
		{"no CAA", "caa_record", checkWrong, "there is none", "at your DNS provider", true, dns(func(d *pubDNS) { d.caa = dnsrecords.Found{} })},
		{"the parent's CAA", "caa_record", checkWrong, "another authority make certificates too (it stands at example)", "at your DNS provider", true, dns(func(d *pubDNS) {
			d.caa = dnsrecords.Found{At: "example", Records: []dnsrecords.CAA{{Tag: "issue", Value: "ca.example"}}}
		})},
		{"another account's TXT", "txt_record", checkWrong, "names another account", "at your DNS provider", true, dns(func(d *pubDNS) { d.txt = []string{"pki.goog; accounturi=https://dv.acme-v02.api.pki.goog/account/two"} })},
		{"a second TXT for all names", "txt_record", checkRight, "take it away", "", true, dns(func(d *pubDNS) { d.txt = append(d.txt, d.txt[0]+"; policy=wildcard") })},

		{"the renewer has let it go", "certificate", checkWaiting, "has not seen this hostname yet", "", false, func(t *testing.T, r *checkRig) {
			r.visited = visited{stage: visitEnded}
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				*h = certstatus.Hostname{Hostname: h.Hostname, State: certstatus.WasClosed, Day: r.now.UTC().Format(time.DateOnly), Orders: 1}
			})
		}},
		{"the renewer does not know it", "certificate", checkWaiting, "has not seen this hostname yet", "", false, func(t *testing.T, r *checkRig) {
			r.visited = visited{stage: visitEnded}
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) { h.Hostname = "" })
		}},
		{"waits for DNS", "certificate", checkWaiting, "it sees missing for the CAA record, and no answer for the TXT record", "orders the certificate by itself", true, status(func(_ *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			none(h, certstatus.WaitingForDNS)
			h.CAA, h.TXT = dnsrecords.Missing, ""
		})},
		{"settles", "certificate", checkWaiting, "Both DNS records are right since", "", true, status(func(_ *checkRig, _ *certstatus.Document, h *certstatus.Hostname) { none(h, certstatus.Settling) })},
		{"is ordered", "certificate", checkWaiting, "is ordering one", "", true, status(func(_ *checkRig, _ *certstatus.Document, h *certstatus.Hostname) { none(h, certstatus.Ordering) })},
		{"was refused", "certificate", checkWrong, "says that this account may not have a certificate for the hostname. It goes on at ", "only a newer farcast knows", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			none(h, certstatus.WaitingToRetry)
			h.Problem, h.Next = certstatus.Refused, certstatus.At(r.now.Add(time.Hour))
		})},
		{"ended", "certificate", checkWrong, "it ended at", "'farcast redeploy atlas' starts the certificate renewer anew", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.Ends = certstatus.At(r.now.Add(-time.Hour))
		})},
		{"near its end, and the renewer does nothing", "certificate", checkWrong, "good until 2026-12-08T09:00:00Z. A new one was due from 2026-11-08T10:00:00Z, and there is none", "'farcast redeploy atlas' starts the certificate renewer anew", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.Ends, h.Renew = certstatus.At(r.now.AddDate(0, 0, 22).Add(-time.Hour)), certstatus.At(r.now.AddDate(0, 0, -8))
		})},
		{"near its end, and DNS is not right", "certificate", checkWrong, "it sees right for the CAA record, and missing for the TXT record. A new one was due from ", "orders the certificate by itself", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.State, h.TXT = certstatus.WaitingForDNS, dnsrecords.Missing
			h.Ends, h.Renew = certstatus.At(r.now.AddDate(0, 0, 10)), certstatus.At(r.now.AddDate(0, 0, -20))
		})},
		{"it is being renewed, in time", "certificate", checkRight, "good until 2026-12-15T10:00:00Z. The renewer is ordering one", "", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.State, h.Ends, h.Renew = certstatus.Ordering, certstatus.At(r.now.AddDate(0, 0, 29)), certstatus.At(r.now.AddDate(0, 0, -1))
		})},
		{"the renewer's record is gone", "certificate", checkUnknown, "the certificate renewer's record is not there", "", true, func(_ *testing.T, r *checkRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		}},
		{"the renewer is silent", "certificate", checkUnknown, "has written nothing since", "", true, status(func(r *checkRig, d *certstatus.Document, h *certstatus.Hostname) {
			none(h, certstatus.Ordering)
			d.Looked = certstatus.At(r.now.Add(-time.Hour))
		})},
		{"a rekey is under way", "certificate", checkWaiting, "from before the last rekey", "", true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) { h.Rekey-- })
		}},
		{"a rekey that the renewer has not seen", "certificate", checkWaiting, ", from before the last rekey. The renewer replaces it", "", true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Rekey, h.Rekey, h.ToRevoke = h.Rekey-1, h.Rekey-1, 1
			})
		}},
		{"a rekey whose new certificate is in use", "certificate", checkWaiting, "good until 2027-02-04T10:00:00Z. Not revoked yet: 1 older certificate, from before the last rekey", "", true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Rekey, h.Rekey, h.ToRevoke = h.Rekey, h.Rekey-1, 1
			})
		}},
		{"a rekey, and the renewer cannot read what is there", "certificate", checkWrong, "from before the last rekey. It stays in use, and nobody revokes it, for as long as the renewer cannot write", fmt.Sprintf(msgStuckOne, writeName), true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Rekey, h.State, h.Problem, h.Rekey = h.Rekey, certstatus.WaitingToRetry, certstatus.NoWrite, h.Rekey-1
			})
		}},
		{"a second rekey, and the renewer cannot read what is there", "certificate", checkWrong, "good until 2027-02-04T10:00:00Z. The renewer cannot read or write the application's certificates. So nobody can say now whether this one is from before the last rekey", fmt.Sprintf(msgStuckOne, writeName), true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey += 2 })
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Rekey, h.State, h.Problem, h.Rekey, h.ToRevoke = h.Rekey, certstatus.WaitingToRetry, certstatus.NoWrite, h.Rekey-2, 1
			})
		}},
		{"a rekey that DNS keeps from its end", "certificate", checkWaiting, "and takes it away at 2026-11-16T10:55:00Z also when there is no new one by then. The renewer waits for DNS: it sees right for the CAA record, and missing", "orders the certificate by itself", true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Rekey, h.ToRevoke = h.Rekey, 1
				h.State, h.TXT, h.Rekey = certstatus.WaitingForDNS, dnsrecords.Missing, h.Rekey-1
				h.Since, h.Closes = certstatus.At(r.now.Add(-5*time.Minute)), certstatus.At(r.now.Add(55*time.Minute))
			})
		}},
		{"it cannot be written", "certificate", checkWrong, "could not be written into the cluster, so nothing is ordered", "If it stays so: " + fmt.Sprintf(msgStuckOne, writeName), true, status(func(_ *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.State, h.Problem = certstatus.WaitingToRetry, certstatus.NoWrite
		})},
		{"it cannot be written, and another hostname leads there", "certificate", checkWrong, "could not be written into the cluster", "site.example and www.site.example lead to the same application. Close all of them", true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
				d.Routes = append(d.Routes, d.Routes[0])
				d.Routes[1].Hostname = "www." + pubHost
			})
			r.partsLook(t)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.State, h.Problem = certstatus.WaitingToRetry, certstatus.NoWrite
			})
		}},
		{"a rekey under way that cannot be written", "certificate", checkWrong, "from before the last rekey. It stays in use, and nobody revokes it, for as long as the renewer cannot write. The last try failed", fmt.Sprintf(msgStuckOne, writeName), true, func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.State, h.Problem, h.Rekey = certstatus.WaitingToRetry, certstatus.NoWrite, h.Rekey-1
				h.Since, h.Closes = certstatus.At(r.now.Add(-5*time.Minute)), certstatus.At(r.now.Add(55*time.Minute))
			})
		}},
		{"a failed renewal, days before the end", "certificate", checkWrong, "good until 2026-11-19T10:00:00Z. The last try failed: the authority has a new agreement", "'farcast publish rekey atlas --account' shows it", true, status(func(r *checkRig, _ *certstatus.Document, h *certstatus.Hostname) {
			h.State, h.Problem, h.Ends = certstatus.WaitingToRetry, certstatus.Agreement, certstatus.At(r.now.AddDate(0, 0, 3))
		})},
		{"the instance does not see the CAA record", "certificate", checkWaiting, "opens the hostname only while the CAA record is right, and inside the instance it is not, or not yet: it sees missing", "", true, status(func(_ *checkRig, _ *certstatus.Document, h *certstatus.Hostname) { h.CAA = dnsrecords.Missing })},
		{"a new hostname and no renewer", "certificate", checkUnknown, "it does not work now", "", true, func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) { h.Hostname = "" })
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}},

		{"no application", "application", checkWrong, "it is not there", "farcast run", true, func(_ *testing.T, r *checkRig) { r.s.Remove("apps/v1", "Deployment", "shop", "web") }},
		{"no door", "application", checkWrong, "without the app's door", "farcast run", true, func(t *testing.T, r *checkRig) { r.app(shopWeb(t, nil)) }},
		{"stopped", "application", checkWrong, "it is stopped", "farcast run", true, func(t *testing.T, r *checkRig) {
			r.app(shopWeb(t, func(d map[string]any) {
				spec := d["spec"].(map[string]any)
				spec["replicas"] = 0
				pod := spec["template"].(map[string]any)["spec"].(map[string]any)
				pod["containers"] = append(pod["containers"].([]any), map[string]any{"name": "farcast-door", "image": pubDoorImage})
			}))
		}},

		{"nobody at the address", "answer", checkWrong, "nobody answers at " + pubNumber, "'farcast publish rm atlas https://site.example' again", false, visit(visited{stage: visitNobody})},
		{"no certificate comes", "answer", checkWrong, "ends before a certificate comes", "'farcast publish rm atlas https://site.example' again", false, visit(visited{stage: visitEnded})},
		{"a wrong certificate", "answer", checkWrong, "no browser accepts", "again", false, visit(visited{stage: visitUntrusted, serial: "ab12"})},
		{"no answer", "answer", checkWrong, "no answer comes after it", "again", false, visit(visited{stage: visitSilent})},
		{"the door does not know it", "answer", checkWrong, "does not have this hostname", "again", false, visit(visited{stage: visitAnswered, status: 421})},
		{"not available", "answer", checkWrong, "(503)", "'farcast logs atlas web --namespace shop' shows", false, visit(visited{stage: visitAnswered, status: 503})},
		{"an error of the application", "answer", checkWrong, "with an error (500)", "'farcast logs atlas web --namespace shop' shows", false, visit(visited{stage: visitAnswered, status: 500})},
		{"a page that is not there", "answer", checkRight, "the site answers (404)", "", true, visit(visited{stage: visitAnswered, status: 404})},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCheckRig(t)
			c.edit(t, r)
			res := r.checked(t)
			h := res.Hostnames[0]
			l := lineOf(t, h.Checks, c.what)
			if res.Well != (c.state == checkRight) {
				t.Errorf("well is %v", res.Well)
			}
			if l.State != c.state || !strings.Contains(l.Says, c.says) || c.next == "" && l.Next != "" || !strings.Contains(l.Next, c.next) {
				t.Errorf("%+v", l)
			}
			if h.Serves != c.serves {
				t.Errorf("serves is %v", h.Serves)
			}
			// The step stands under the hostname, also while the site is still open.
			if h.Next != l.Next {
				t.Errorf("the next step is %q", h.Next)
			}
			if wrongDNS := c.state == checkWrong && strings.HasSuffix(c.what, "_record") && c.what != "aaaa_record"; wrongDNS != (l.Record != nil) {
				t.Errorf("the record that it has to be is %+v", l.Record)
			}
		})
	}
}

// Every word that the renewer can write has the operator's words here.
func TestPublishCheckKnowsEveryWord(t *testing.T) {
	for _, p := range certstatus.Problems() {
		if problemWords[p].says == "" {
			t.Errorf("nothing about the problem %q", p)
		}
	}
	for _, s := range dnsrecords.States() {
		if txtWords[s] == "" && s != dnsrecords.OtherAuthority {
			t.Errorf("nothing about a TXT record that is %q", s)
		}
		if caaWords[s] == "" && s != dnsrecords.Wildcard && s != dnsrecords.Expired {
			t.Errorf("nothing about a CAA record that is %q", s)
		}
	}
	for what := range checkNames {
		if checkNames[what] == "" {
			t.Errorf("no name for %q", what)
		}
	}
}

// A site from the test side is right when it shows the certificate that the
// renewer got, although no browser accepts it.
func TestPublishCheckOnTheTestSide(t *testing.T) {
	r := newCheckRig(t)
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
		d.ACMEAccount = "https://dv.acme-v02.test-api.pki.goog/account/one"
	})
	r.partsLook(t)
	r.status(t, nil)
	r.dns[pubHost] = r.rightDNS(t)
	res := r.checked(t)
	h := res.Hostnames[0]
	if l := lineOf(t, h.Checks, "answer"); l.State != checkRight || !strings.Contains(l.Says, "(200), with a certificate from the test side") || r.serial != "ab12" || res.Authority != authority.GoogleStaging {
		t.Errorf("%+v", res)
	}
	if h.Serves || res.Well || !strings.Contains(h.Next, "'farcast publish rekey atlas --account --authority google' gets those that browsers accept") {
		t.Errorf("no browser accepts it, and it says %+v", h)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "This machine did not write") {
		t.Errorf("the account is another, and it says %q", res.Notes)
	}
	r.visited.status = 500
	if l := lineOf(t, r.checked(t).Hostnames[0].Checks, "answer"); l.State != checkWrong || !strings.Contains(l.Says, "(500)") {
		t.Errorf("the application fails, and it says %+v", l)
	}
	r.visited = visited{stage: visitUntrusted, serial: "cd"}
	if l := lineOf(t, r.checked(t).Hostnames[0].Checks, "answer"); l.State != checkWrong {
		t.Errorf("another certificate comes, and it says %+v", l)
	}
}

// What all hostnames share.
func TestPublishCheckOfWhatIsShared(t *testing.T) {
	for _, c := range []struct {
		name, what, state, says, next string
		edit                          func(*testing.T, *checkRig)
	}{
		{"closed by the budget", "public_side", checkWrong, "closed, so visitors cannot come in: the month's budget for public traffic was used", "'farcast publish budget atlas <USD a month>' opens it again", func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicBudget
			r.partsLook(t)
		}},
		{"closed by the meter", "public_side", checkWrong, "For one copy the count said 5.0 MiB, and it was allowed 2.0 MiB", "first run 'farcast redeploy atlas', then 'farcast publish rekey atlas'", func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicMeter
			r.ledger = func(l *kernel.PublicLedger) { l.StopSent, l.StopAllowed = 5<<20, 2<<20 }
			r.partsLook(t)
		}},
		{"closed by the limit", "public_side", checkWrong, "closed, so visitors cannot come in: the instance reached 90%", "--cost-limit", func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicLimit
			r.partsLook(t)
		}},
		{"resting", "public_side", checkWaiting, "today's part of the budget is used, so visitors cannot come in. It opens again at ", "with at least USD 50.01 opens it at once", func(t *testing.T, r *checkRig) {
			r.state, r.ledger = "resting", func(l *kernel.PublicLedger) { l.MonthUSD, l.DayUSD = 5, 5 }
			r.partsLook(t)
		}},
		{"a TechnoCore from before", "public_side", checkWrong, "nobody guards it", "'farcast kernel deploy atlas' brings a newer one", func(t *testing.T, r *checkRig) {
			r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) { cp.PublicVersion = 0; cp.Last = r.now })
		}},
		{"stopped by the meter", "visitors_entrance", checkWrong, "TechnoCore has stopped it", "first run 'farcast redeploy atlas', then 'farcast publish rekey atlas'", func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicMeter
			r.entrance(0)
			r.partsLook(t)
		}},
		{"stopped by the limit", "visitors_entrance", checkWrong, "TechnoCore has stopped it", "--cost-limit", func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicLimit
			r.entrance(0)
			r.partsLook(t)
		}},
		{"an entrance with the record before", "visitors_entrance", checkWaiting, "has not said yet that it knows the last change", "", func(t *testing.T, r *checkRig) {
			r.partsLook(t)
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++ })
			r.sees(t, func(p *kernel.PublicObservation) { p.EntranceRevision-- })
		}},
		{"an entrance that nobody lets in", "public_side", checkWaiting, "a copy of the visitors' entrance is ready, and TechnoCore lets it serve nobody, or not yet", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
		}},
		{"an entrance that is not ready", "public_side", checkWaiting, "It does so when a copy of it runs", "", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Entrance, 1, 0)
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
		}},
		{"no copy is ready", "visitors_entrance", checkWaiting, "no copy is ready, so visitors cannot come in", "", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Entrance, 1, 0)
		}},
		{"no copy", "visitors_entrance", checkWrong, "it has no copy, so visitors cannot come in", "'farcast publish budget atlas <USD a month>' starts it again", func(_ *testing.T, r *checkRig) {
			r.entrance(0)
		}},
		{"TechnoCore cannot read the record", "public_side", checkWrong, "has not seen the last change yet, and lets no visitor in", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.Leased, p.Revision, p.Problems = 0, p.Revision-1, []string{"no right to read it"}
			})
		}},
		{"a redeploy that did not end", "visitors_entrance", checkWrong, "since 2026-11-16T09:49:59Z it runs with keys from before the last 'farcast redeploy'", "Run 'farcast redeploy atlas' again, and do not restart TechnoCore before that", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-10*time.Minute - time.Second) })
		}},
		{"what was sent this month, without what a lease still allows", "public_side", checkRight, "open. USD 2.50 of USD 10.00 are used this month", "", func(t *testing.T, r *checkRig) {
			r.ledger = func(l *kernel.PublicLedger) {
				l.MonthUSD, l.Pods = 2.5, []*kernel.PublicPod{{UID: "one", High: 8 << 30, Until: r.now.Add(time.Minute)}}
				if month, _ := l.UsedUSD(r.now); month < 3 {
					t.Fatalf("the lease allows nothing: USD %.2f", month)
				}
			}
			r.partsLook(t)
		}},
		{"a new month, before TechnoCore's next look", "public_side", checkRight, "open. USD 0.00 of USD 10.00 are used this month", "", func(t *testing.T, r *checkRig) {
			r.ledger = func(l *kernel.PublicLedger) { l.Month, l.MonthUSD = "2026-10", 2.5 }
			r.partsLook(t)
		}},
		{"an entrance that TechnoCore cannot ask without keys", "visitors_entrance", checkRight, "it runs", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.EntranceRevision, p.LeaseKeys = 0, kernel.NoLeaseKeys })
		}},
		{"an entrance without a lease, which has said nothing", "visitors_entrance", checkRight, "it runs", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased, p.EntranceRevision = 0, 0 })
		}},
		{"an entrance that does not answer", "visitors_entrance", checkWaiting, "it runs, and at TechnoCore's last look it gave no usable answer, or had not read the route record yet", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.EntranceRevision = 0 })
		}},
		{"a redeploy that is under way", "visitors_entrance", checkRight, "it runs", "", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-10 * time.Minute) })
		}},
		{"TechnoCore is away", "public_side", checkUnknown, "nobody guards it now", "farcast world atlas", func(t *testing.T, r *checkRig) { r.now = r.now.Add(time.Hour) }},
		{"TechnoCore has not looked", "public_side", checkWaiting, "has not seen the last change yet", "", func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++ })
		}},
		{"no entrance", "visitors_entrance", checkWrong, "it is not there", "farcast redeploy atlas", func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}},
		{"no renewer", "certificate_renewer", checkWrong, "it is not there", "farcast redeploy atlas", func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}},
		{"a renewer without a copy", "certificate_renewer", checkWrong, "it has no copy, so no certificate is renewed", "farcast redeploy atlas", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 0, 0)
		}},
		{"a renewer without its record", "certificate_renewer", checkWrong, "it runs, and its record is not there", "'farcast redeploy atlas' makes it again", func(_ *testing.T, r *checkRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		}},
		{"a renewer with an empty record", "certificate_renewer", checkWaiting, "it runs, and it has not looked yet", "", func(t *testing.T, r *checkRig) {
			r.renewerPod(time.Minute)
			empty, err := certstatus.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
		}},
		{"a renewer that never gets ready", "certificate_renewer", checkWrong, "no copy is ready, and it has written nothing since 2026-11-16T09:00:00Z", "farcast redeploy atlas", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) { d.Looked = certstatus.At(r.now.Add(-time.Hour)) })
		}},
		{"a renewer that starts", "certificate_renewer", checkWaiting, "no copy is ready, and it looked last at ", "", func(t *testing.T, r *checkRig) { r.scaled(t, deploy.Renewer, 1, 0) }},
		{"a renewer that has only begun, beside an old record", "certificate_renewer", checkWaiting, "it runs, and it looked last at 2026-09-16T10:00:00Z", "", func(t *testing.T, r *checkRig) {
			r.renewerPod(time.Minute)
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) {
				d.Looked = certstatus.At(r.now.AddDate(0, -2, 0))
			})
		}},
		{"a silent renewer", "certificate_renewer", checkWrong, "has written nothing since", "farcast redeploy atlas", func(t *testing.T, r *checkRig) {
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) { d.Looked = certstatus.At(r.now.Add(-time.Hour)) })
		}},
		{"a damaged status", "certificate_renewer", checkUnknown, "cannot be used", "", func(_ *testing.T, r *checkRig) { r.configMap(routes.CertificatesConfigMap, certstatus.Key, "{") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCheckRig(t)
			c.edit(t, r)
			l := lineOf(t, r.checked(t).Checks, c.what)
			if l.State != c.state || !strings.Contains(l.Says, c.says) || c.next == "" && l.Next != "" || !strings.Contains(l.Next, c.next) {
				t.Errorf("%+v", l)
			}
		})
	}

	// A record that is of no use, or gone, while the parts are there.
	for _, c := range []struct {
		name, record, kind, says, next string
	}{
		{"damaged", `{"version":1,"revision":-4}`, kindDocumentUnreadable, "it cannot be used: ", "'farcast publish rm atlas --everything' closes everything public and writes a new record"},
		{"gone", "", kindDocumentUnreadable, "somebody deleted the record", "'farcast publish rm atlas --everything' closes everything public and writes a new record"},
		{"from a newer farcast", `{"version":2}`, kindVersionSkew, "or a newer one.\n", "Update farcast"},
	} {
		r := newCheckRig(t)
		r.configMap(routes.ConfigMapName, routes.Key, c.record)
		if c.record == "" {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		}
		got := r.check(t, output.ModeHuman)
		if output.KindOf(classified(got.err)) != c.kind || !strings.Contains(got.stdout, map[string]string{kindDocumentUnreadable: "✗", kindVersionSkew: "?"}[c.kind]+" route record: ") || !strings.Contains(got.stdout, c.says) || !strings.Contains(got.stdout, "    Next: "+c.next) || len(r.at) > 0 {
			t.Errorf("%s: it ends with %v (%s), visits %v and says:\n%s", c.name, got.err, output.KindOf(classified(got.err)), r.at, got.stdout)
		}
		for _, w := range []string{"? public side: TechnoCore called it open at its last look", "visitors' entrance: 1 of 1 copies ready"} {
			if !strings.Contains(got.stdout, w) {
				t.Errorf("%s: it does not say %q:\n%s", c.name, w, got.stdout)
			}
		}
		if strings.Contains(got.stdout, "nothing uses it") || strings.Contains(got.stdout, "Nothing was ever public") {
			t.Errorf("%s: it says that nothing is there:\n%s", c.name, got.stdout)
		}
	}
}

// The record is empty and the visitors' entrance is gone. What TechnoCore knows
// decides then, and where nobody can ask it, nobody knows.
func TestPublishCheckWithoutTheRecordAndTheEntrance(t *testing.T) {
	lost := func(t *testing.T) *checkRig {
		r := newCheckRig(t)
		empty, err := routes.EmptyConfigMap()
		if err != nil {
			t.Fatal(err)
		}
		r.s.Put(json.RawMessage(empty))
		r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		return r
	}
	r := lost(t)
	if got := r.check(t, output.ModeHuman); got.err == nil || !strings.Contains(got.stdout, "'farcast publish rm atlas --everything' closes everything public and writes a new record") {
		t.Errorf("TechnoCore remembers it, and it ended with %v:\n%s", got.err, got.stdout)
	}
	for name, spoil := range map[string]func(*checkRig){
		"a damaged checkpoint": func(r *checkRig) { r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{") },
		"no answer": func(r *checkRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/configmaps/"+kernel.DefaultCheckpointName) {
					return 0, nil, false
				}
				return failedAt(http.StatusForbidden)
			}
		},
	} {
		r := lost(t)
		spoil(r)
		res := r.checked(t)
		at := slices.IndexFunc(res.Checks, func(l checkLine) bool { return l.What == "route_record" })
		if at < 0 || res.Checks[at].State != checkUnknown || res.Well || !slices.ContainsFunc(res.Checks, func(l checkLine) bool { return l.What == "public_side" && l.State == checkUnknown }) {
			t.Errorf("%s: %+v", name, res)
		}
		if got := r.check(t, output.ModeHuman); strings.Contains(got.stdout, "Nothing was ever public") || !strings.Contains(got.stdout, "nobody knows whether that is so") {
			t.Errorf("%s: it says\n%s", name, got.stdout)
		}
	}
}

// Once nothing is public, the address costs money for nothing.
func TestPublishCheckGivesTheAddressBack(t *testing.T) {
	closed := func(t *testing.T) *checkRig {
		r := newCheckRig(t)
		r.remove(t)
		r.partsLook(t)
		r.dns[pubHost] = pubDNS{}
		r.mark = len(r.s.Requests())
		return r
	}
	r := closed(t)
	got := r.check(t, output.ModeHuman)
	if got.err != nil {
		t.Fatal(got.err)
	}
	for _, w := range []string{"Nothing is public on the instance now.", "To give it back, paste the block below", "begins with --setup-only again", "\nsh -s <<", "\nsite.example\n"} {
		if !strings.Contains(got.stdout, w) {
			t.Errorf("it does not say %q:\n%s", w, got.stdout)
		}
	}
	if len(r.at) > 0 {
		t.Errorf("it visited %v", r.at)
	}

	r.dns[pubHost] = r.rightDNS(t)
	res := r.checked(t)
	if len(res.GiveBack) != 1 || res.GiveBack[0].Block != "" || !slices.Equal(res.GiveBack[0].LeadHere, []string{pubHost}) {
		t.Errorf("a name still leads there, and it offers %+v", res.GiveBack)
	}
	r.dns[pubHost] = pubDNS{err: errors.New("no")}
	res = r.checked(t)
	if len(res.GiveBack) != 1 || res.GiveBack[0].Block == "" || !slices.Equal(res.GiveBack[0].NotLookedUp, []string{pubHost}) {
		t.Errorf("nobody could look the name up, and it offers %+v", res.GiveBack)
	}

	// Another address that this machine asked for, which nothing uses.
	r.keep(t, func(m *config.InstanceMetadata) { m.Public.Show("qother1", r.now) })
	res = r.checked(t)
	if len(res.GiveBack) != 2 || res.GiveBack[1].AddressName != "qother1" || !strings.Contains(res.GiveBack[1].Block, "is not known here") {
		t.Errorf("it offers %+v", res.GiveBack)
	}

	// It was given back and reserved anew: the number is another one, or nobody
	// has said it yet. No other machine did that.
	r = closed(t)
	name := r.routes(t).AddressName
	r.keep(t, func(m *config.InstanceMetadata) { m.Public.Show(name, r.now) })
	res = r.checked(t)
	if len(res.GiveBack) != 1 || res.GiveBack[0].Address != "" || strings.Contains(res.GiveBack[0].Block, "OURS=") || len(res.Notes) != 0 {
		t.Errorf("its number is not known, and it offers %+v and notes %q", res.GiveBack, res.Notes)
	}
	r.keep(t, func(m *config.InstanceMetadata) { m.Public.TakeLine(name, "203.0.113.9") })
	res = r.checked(t)
	if len(res.GiveBack) != 1 || res.GiveBack[0].Address != "203.0.113.9" || !strings.Contains(res.GiveBack[0].Block, "OURS='203.0.113.9'") || len(res.Notes) != 0 {
		t.Errorf("it has another number, and it offers %+v and notes %q", res.GiveBack, res.Notes)
	}

	// TechnoCore had closed the site before the last hostname went. Nothing is
	// wrong then.
	r = newCheckRig(t)
	r.state, r.reason = "closed", kernel.StopReasonPublicBudget
	r.remove(t)
	r.partsLook(t)
	r.mark = len(r.s.Requests())
	res = r.checked(t)
	if l := lineOf(t, res.Checks, "public_side"); l.State != checkRight || l.Next != "" || !strings.Contains(l.Says, "nothing is public. TechnoCore had closed it before") || !res.Well {
		t.Errorf("%+v", res)
	}

	// The load balancer is gone and its Service is still there, as after every
	// last `publish rm`. Or TechnoCore could not look. The address is offered.
	carrier := func(state kernel.CarrierState) publishCheckResult {
		r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) {
			cp.Last, cp.Observed.PublicCarrier = r.now, string(state)
			cp.Observed.Public = &kernel.PublicObservation{Revision: r.routes(t).Revision}
		})
		return r.checked(t)
	}
	for _, state := range []kernel.CarrierState{"", kernel.CarrierInternal, kernel.CarrierUnobserved} {
		if res := carrier(state); len(res.GiveBack) != 1 || !res.Well {
			t.Errorf("TechnoCore says %q of the load balancer: it offers %+v, well %v", state, res.GiveBack, res.Well)
		}
	}
	// The load balancer alone is still there.
	res = carrier(kernel.CarrierLoadBalancer)
	if l := lineOf(t, res.Checks, "visitors_entrance"); l.State != checkWrong || !strings.Contains(l.Says, "its load balancer is still there") || len(res.GiveBack) != 0 {
		t.Errorf("%+v", res)
	}

	// Nobody could see whether anything was ever public, so nobody says that
	// nothing uses an address.
	r = closed(t)
	none, err := routes.EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	r.s.Put(json.RawMessage(none))
	r.forgotten(t)
	r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !strings.HasSuffix(q.Path, "/namespaces/"+routes.Namespace+"/deployments") {
			return 0, nil, false
		}
		return failedAt(http.StatusForbidden)
	}
	if res := r.checked(t); len(res.GiveBack) != 0 || !slices.Contains(res.Notes, msgCheckHeld) {
		t.Errorf("it offers %+v and notes %q", res.GiveBack, res.Notes)
	}

	r = closed(t)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !strings.HasSuffix(q.Path, "/namespaces/"+routes.Namespace+"/deployments") {
			return 0, nil, false
		}
		return failedAt(http.StatusInternalServerError)
	}
	if res := r.checked(t); len(res.GiveBack) != 0 || !slices.Contains(res.Notes, msgCheckHeld) {
		t.Errorf("nobody could see whether it is used: it offers %+v and notes %q", res.GiveBack, res.Notes)
	}

	// The parts still run, so the address is in use.
	r = newCheckRig(t)
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Routes, d.Former = nil, []string{pubHost} })
	r.partsLook(t)
	res = r.checked(t)
	if len(res.GiveBack) != 0 || !strings.Contains(lineOf(t, res.Checks, "visitors_entrance").Next, "'farcast publish rm atlas --everything'") {
		t.Errorf("%+v", res)
	}

	// An instance that never published, before and after its address was asked for.
	fresh := &checkRig{publishRig: newPublishRig(t), dns: map[string]pubDNS{}}
	if got := fresh.check(t, output.ModeHuman); got.err != nil || !strings.Contains(got.stdout, "Nothing was ever public") || strings.Contains(got.stdout, "public side:") {
		t.Errorf("%v\n%s", got.err, got.stdout)
	}
	fresh.keep(t, func(m *config.InstanceMetadata) { m.Public = &config.Public{}; m.Public.Show("qfirst1", fresh.now) })
	if res := fresh.checked(t); len(res.GiveBack) != 1 || !strings.Contains(res.GiveBack[0].Block, "'qfirst1'") {
		t.Errorf("it offers %+v", res.GiveBack)
	}
}

func TestPublishCheckNeedsAReader(t *testing.T) {
	r := newCheckRig(t)
	r.keep(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
	if got := r.check(t, output.ModeHuman); kindOf(classified(got.err)) != kindCredentialMissing || strings.Contains(got.err.Error(), "--yes") || len(r.at) > 0 {
		t.Errorf("%v", got.err)
	}
	var usage *usageError
	if got := r.run(t, output.ModeHuman, &publishCheckCommand{}, nil, nil); !errors.As(got.err, &usage) {
		t.Errorf("%v", got.err)
	}
}

// The visit itself, to servers on this machine.
func TestVisit(t *testing.T) {
	site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.URL.Path != "/" || r.Method != http.MethodGet {
			t.Errorf("it asked for %s %s%s", r.Method, r.Host, r.URL.Path)
		}
		w.WriteHeader(http.StatusTeapot)
	}))
	site.Config.ErrorLog = log.New(io.Discard, "", 0)
	site.StartTLS()
	defer site.Close()
	at, roots := site.Listener.Addr().String(), x509.NewCertPool()
	roots.AddCert(site.Certificate())

	v := visit(t.Context(), "example.com", at, roots, "")
	if v.stage != visitAnswered || v.status != http.StatusTeapot || !v.ends.Equal(site.Certificate().NotAfter) || v.serial != site.Certificate().SerialNumber.Text(16) {
		t.Errorf("%+v", v)
	}
	if v := visit(t.Context(), "example.com", at, x509.NewCertPool(), ""); v.stage != visitUntrusted || v.serial == "" {
		t.Errorf("an unknown authority: %+v", v)
	}
	if v := visit(t.Context(), "other.example", at, roots, ""); v.stage != visitUntrusted {
		t.Errorf("another name: %+v", v)
	}
	// A certificate from the test side is taken by its serial number, and only
	// for its own hostname.
	if again := visit(t.Context(), "example.com", at, x509.NewCertPool(), v.serial); again != v {
		t.Errorf("the certificate that was meant: %+v", again)
	}
	if v := visit(t.Context(), "example.com", at, x509.NewCertPool(), "ab12"); v.stage != visitUntrusted {
		t.Errorf("another serial number: %+v", v)
	}
	if v := visit(t.Context(), "other.example", at, x509.NewCertPool(), v.serial); v.stage != visitUntrusted {
		t.Errorf("the serial number under another name: %+v", v)
	}

	// One that takes the connection and does what each case says.
	answering := func(do func(net.Conn)) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				do(c)
				_ = c.Close()
			}
		}()
		return l.Addr().String()
	}
	if v := visit(t.Context(), "example.com", answering(func(net.Conn) {}), roots, ""); v.stage != visitEnded {
		t.Errorf("a line that ends: %+v", v)
	}
	silent := answering(func(c net.Conn) {
		line := tls.Server(c, site.TLS)
		_ = line.HandshakeContext(t.Context())
		_, _ = line.Read(make([]byte, 1024))
	})
	if v := visit(t.Context(), "example.com", silent, roots, ""); v.stage != visitSilent || v.serial == "" {
		t.Errorf("no answer: %+v", v)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := l.Addr().String()
	_ = l.Close()
	if v := visit(t.Context(), "example.com", gone, roots, ""); v.stage != visitNobody {
		t.Errorf("nobody there: %+v", v)
	}
}
