package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/technocore/kernel"
)

// looked is the look at the rig's instance as its reader takes it, and what a
// command prints of it.
func (r *publishRig) looked(t *testing.T) (publicLook, []string) {
	t.Helper()
	meta := r.kept(t)
	rd, err := publishReaderDefault(clusterRef{Dir: r.dir, Meta: meta, Identity: kube.Reader, Warn: t.Output()})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	k := warnOfPublic(t.Context(), &out, rd, kube.Reader, meta, r.now, "")
	if out.Len() == 0 {
		return k, nil
	}
	return k, strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

// warningsIn are the warnings in what a command said on stderr, and the rest.
func warningsIn(stderr string) (warnings []string, rest string) {
	// At a real terminal the answer to a question ends its line.
	stderr = strings.ReplaceAll(stderr, "]: warning: ", "]:\nwarning: ")
	for line := range strings.Lines(stderr) {
		if text, ok := strings.CutPrefix(line, "warning: "); ok {
			warnings = append(warnings, strings.TrimSuffix(text, "\n"))
		} else {
			rest += line
		}
	}
	return warnings, rest
}

// refused lets nobody read one ConfigMap.
func refused(r *checkRig, name string) {
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !strings.HasSuffix(q.Path, "/configmaps/"+name) {
			return 0, nil, false
		}
		return failedAt(http.StatusForbidden)
	}
}

// unreachable says in TechnoCore's last look what it could not read then.
func (r *checkRig) unreachable(t *testing.T, what ...string) {
	t.Helper()
	cp, err := kernel.DecodeCheckpoint([]byte(r.value(t, kernel.DefaultCheckpointName, kernel.CheckpointKey())))
	if err != nil {
		t.Fatal(err)
	}
	r.look(t, r.spent(t, 12), func(next *kernel.Checkpoint) {
		next.Last, next.Observed, next.Public = cp.Last, cp.Observed, cp.Public
		next.Observed.Incomplete, next.Observed.Unreachable = true, what
	})
}

// The look comes to one of five answers. Each is another one, and none is
// taken for "nothing is public".
func TestTheLookHasFiveAnswers(t *testing.T) {
	empty := func(t *testing.T, r *checkRig) {
		raw, err := routes.EmptyConfigMap()
		if err != nil {
			t.Fatal(err)
		}
		r.s.Put(json.RawMessage(raw))
	}
	never := func(t *testing.T) *checkRig { return &checkRig{publishRig: newPublishRig(t), dns: map[string]pubDNS{}} }
	said := map[publicAnswer]string{}
	for _, c := range []struct {
		name string
		rig  func(*testing.T) *checkRig
		edit func(*testing.T, *checkRig)
		want publicAnswer
		warn string // in the one warning, "" for none
	}{
		{"an empty record", never, nil, publicNever, ""},
		{"no record", never, func(_ *testing.T, r *checkRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		}, publicNever, ""},
		{"a site that works", newCheckRig, nil, publicOpen, ""},
		{"the last site is closed", newCheckRig, func(t *testing.T, r *checkRig) { r.remove(t); r.partsLook(t) }, publicNothingOpen, ""},
		{"the last site is closed, and its entrance still runs", newCheckRig, func(t *testing.T, r *checkRig) { r.remove(t); r.entrance(1) }, publicNothingOpen, ""},
		{"the last site is closed, and nobody knows the rest", newCheckRig, func(t *testing.T, r *checkRig) {
			r.remove(t)
			refused(r, kernel.DefaultCheckpointName)
		}, publicNothingOpen, ""},
		{"an empty record beside TechnoCore's book", newCheckRig, func(t *testing.T, r *checkRig) {
			empty(t, r)
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, publicLost, `the route record of instance "atlas": it cannot be used: `},
		{"an empty record beside an entrance", newCheckRig, func(t *testing.T, r *checkRig) { empty(t, r); r.forgotten(t) }, publicLost, "So somebody deleted the record"},
		{"a damaged record", newCheckRig, func(_ *testing.T, r *checkRig) {
			r.configMap(routes.ConfigMapName, routes.Key, `{"version":1,"revision":-4}`)
		}, publicLost, "'farcast publish rm atlas --everything' closes everything public and writes a new record."},
		{"a record of a newer farcast", newCheckRig, func(_ *testing.T, r *checkRig) { r.configMap(routes.ConfigMapName, routes.Key, `{"version":2}`) },
			publicNotRead, "or a newer one. Update farcast on this machine, and run the command again."},
		{"a reader that may not read it", newCheckRig, func(_ *testing.T, r *checkRig) { refused(r, routes.ConfigMapName) }, publicNotRead, "'farcast reader grant atlas'"},
		{"an empty record, and TechnoCore's checkpoint cannot be read", never, func(_ *testing.T, r *checkRig) { refused(r, kernel.DefaultCheckpointName) },
			publicNotRead, "so nobody knows whether that is so: read TechnoCore's checkpoint: "},
		{"an empty record, and nobody could look for an entrance", never, func(_ *testing.T, r *checkRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/namespaces/"+routes.Namespace+"/deployments") {
					return 0, nil, false
				}
				return failedAt(http.StatusForbidden)
			}
		}, publicNotRead, "so nobody knows whether that is so: "},
		{"an empty record, and the checkpoint is damaged", never, func(_ *testing.T, r *checkRig) {
			r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{")
		}, publicNotRead, "so nobody knows whether that is so: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.rig(t)
			if c.edit != nil {
				c.edit(t, r)
			}
			r.mark = len(r.s.Requests())
			k, warned := r.looked(t)
			if got := k.stands(); got != c.want {
				t.Errorf("it stands at %q", got)
			}
			for _, l := range k.lines() {
				if l.Warning != "" && !k.opened() {
					t.Errorf("nothing is open, and a line is a warning: %+v", l)
				}
			}
			if c.warn == "" && warned != nil || c.warn != "" && (len(warned) != 1 || !strings.HasPrefix(warned[0], "warning: ") || !strings.Contains(warned[0], c.warn)) {
				t.Errorf("it warns %q", warned)
			}
			// 'publish check' has a text of its own for each answer.
			got := r.check(t, output.ModeHuman)
			_, text, _ := strings.Cut(got.stdout, "\n")
			if c.want == publicNotRead && got.stdout == "" {
				text = got.err.Error()
			}
			for other, says := range said {
				if other != c.want && says == text {
					t.Errorf("%q and %q are said with the same words:\n%s", other, c.want, text)
				}
			}
			said[c.want] = text
		})
	}
	if len(said) != 5 {
		t.Errorf("the cases come to %d answers", len(said))
	}
}

// What a command warns of beside an open site: each thing once, in a sentence
// that stands alone and names the next step.
func TestWhatTheLookWarnsOf(t *testing.T) {
	const side, entrance, renewer, site = `the public side of instance "atlas": `, `the visitors' entrance of instance "atlas": `, `the certificate renewer of instance "atlas": `, `the certificate of https://site.example on instance "atlas": `
	const soon = "'farcast publish check atlas' says more."
	closed := func(reason string, copies int) func(*testing.T, *checkRig) {
		return func(t *testing.T, r *checkRig) {
			r.state, r.reason = "closed", reason
			r.entrance(copies)
			r.partsLook(t)
		}
	}
	for _, c := range []struct {
		name  string
		edit  func(*testing.T, *checkRig)
		kinds []publicWarning
		says  []string
	}{
		{"closed", closed(kernel.StopReasonPublicBudget, 0), []publicWarning{publicNotServed},
			[]string{side + "closed, so visitors cannot come in: the month's budget for public traffic was used. USD 0.00 of USD 10.00 are used this month. 'farcast publish budget atlas <USD a month>' opens it again."}},
		{"closed, and nobody has stopped the entrance yet", closed(kernel.StopReasonPublicBudget, 1), []publicWarning{publicNotServed}, []string{side}},
		{"closed, and TechnoCore has not seen the last change", func(t *testing.T, r *checkRig) {
			closed(kernel.StopReasonPublicBudget, 0)(t, r)
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased, p.Revision = 0, p.Revision-1 })
		}, []publicWarning{publicNotServed}, []string{entrance + "TechnoCore has stopped it, so visitors cannot come in. 'farcast publish budget atlas <USD a month>' opens it again."}},
		{"closed, and TechnoCore cannot read the record", func(t *testing.T, r *checkRig) {
			closed(kernel.StopReasonPublicBudget, 0)(t, r)
			r.sees(t, func(p *kernel.PublicObservation) {
				p.Leased, p.Revision, p.Problems = 0, p.Revision-1, []string{"no right to read it"}
			})
		}, []publicWarning{publicNotServed}, []string{entrance + "TechnoCore has stopped it, so visitors cannot come in. "}},
		{"closed by the meter", func(t *testing.T, r *checkRig) {
			r.ledger = func(l *kernel.PublicLedger) { l.StopSent, l.StopAllowed = 5<<20, 2<<20 }
			closed(kernel.StopReasonPublicMeter, 0)(t, r)
		}, []publicWarning{publicNotServed}, []string{"For one copy the count said 5.0 MiB, and it was allowed 2.0 MiB"}},
		{"closed by a count that nobody can believe", func(t *testing.T, r *checkRig) {
			r.ledger = func(l *kernel.PublicLedger) { l.StopSent, l.StopAllowed = 1<<64-1, 2<<20 }
			closed(kernel.StopReasonPublicMeter, 0)(t, r)
		}, []publicWarning{publicNotServed}, []string{"For one copy the count said a number that cannot be true, and it was allowed 2.0 MiB"}},
		{"closed, and TechnoCore is away since", func(t *testing.T, r *checkRig) {
			closed(kernel.StopReasonPublicBudget, 0)(t, r)
			r.now = r.now.Add(time.Hour)
			r.status(t, nil)
		}, []publicWarning{publicUnguarded, publicNotServed}, []string{side + "nobody guards it now. ", entrance + "TechnoCore has stopped it, so visitors cannot come in. "}},
		{"resting", func(t *testing.T, r *checkRig) {
			r.state = "resting"
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
		}, []publicWarning{publicResting}, []string{side + "today's part of the budget is used, so visitors cannot come in. It opens again at 2026-11-17T00:00:00Z. "}},
		{"resting, and the new day has begun", func(t *testing.T, r *checkRig) {
			r.now = time.Date(2026, 11, 16, 23, 59, 50, 0, time.UTC)
			r.state = "resting"
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
			r.now = r.now.Add(10 * time.Second)
			r.status(t, nil)
		}, []publicWarning{publicResting}, []string{side + "yesterday's part of the budget was used, so visitors cannot come in yet. The new day has begun, and TechnoCore opens the site at its next look. "}},
		{"resting, without a copy", func(t *testing.T, r *checkRig) {
			r.state = "resting"
			r.entrance(0)
			r.partsLook(t)
		}, []publicWarning{publicResting, publicNotServed}, []string{side, entrance + "it has no copy, so visitors cannot come in. "}},
		{"no entrance", func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, []publicWarning{publicNotServed}, []string{entrance + "it is not there, so visitors cannot come in. 'farcast redeploy atlas' brings it back."}},
		{"an entrance that never gets ready", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Entrance, 1, 0)
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
		}, []publicWarning{publicNotServed}, []string{entrance + "no copy is ready, so visitors cannot come in. " + soon}},
		{"an entrance without a lease", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
		}, []publicWarning{publicNotServed}, []string{side + "a copy of the visitors' entrance is ready, and TechnoCore lets it serve nobody, or not yet. USD 0.00 of USD 10.00 are used this month. " + soon}},
		{"an entrance that nobody could count", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Pods, p.Leased, p.EntranceRevision = 0, 0, 0 })
			r.unreachable(t, "farcast-system: no answer")
		}, []publicWarning{""}, []string{side + "TechnoCore could not see the visitors' entrance at its last look. "}},
		{"the same, and TechnoCore cannot read the record", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.Pods, p.Leased, p.Revision, p.Problems = 0, 0, p.Revision-1, []string{"no right to read it"}
			})
			r.unreachable(t, "farcast-system: no answer")
		}, nil, nil},
		{"another namespace that nobody could read", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
			r.unreachable(t, "farcast-system (deployments): no answer", "shop: no answer")
		}, []publicWarning{publicNotServed}, []string{side}},
		{"no lease, and the entrance cannot be read", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased = 0 })
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/namespaces/"+routes.Namespace+"/deployments") {
					return 0, nil, false
				}
				return failedAt(http.StatusInternalServerError)
			}
		}, []publicWarning{publicNotServed, ""}, []string{side + "TechnoCore lets no copy of the visitors' entrance serve now. ", entrance + "it could not be read: "}},
		{"TechnoCore has no keys", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.Leased, p.EntranceRevision, p.LeaseKeys = 0, 0, kernel.NoLeaseKeys
			})
		}, []publicWarning{publicNotServed}, []string{side + "TechnoCore has no keys for the visitors' entrance, so it lets it serve nobody. New keys need about a minute to arrive. USD 0.00 of USD 10.00 are used this month. " +
			"If this stays, 'farcast redeploy atlas' makes new ones for all parts."}},
		{"TechnoCore has no keys, and the last lease still lives", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.EntranceRevision, p.LeaseKeys = 0, kernel.NoLeaseKeys })
		}, []publicWarning{publicUnguarded}, []string{side + "open, and TechnoCore has no keys for the visitors' entrance. So it gives no new lease, and the site closes within some minutes. "}},
		{"TechnoCore has not looked since the last change", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.Leased, p.Revision = 0, p.Revision-1 })
		}, nil, nil},
		{"TechnoCore cannot read the record", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.Leased, p.Revision, p.Problems = 0, p.Revision-1, []string{"no right to read it"}
			})
		}, []publicWarning{publicNotServed}, []string{"lets no visitor in"}},
		{"a certificate that has ended", func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.Ends, h.Renew = certstatus.At(r.now), certstatus.At(r.now.AddDate(0, 0, -30))
			})
		}, []publicWarning{siteCertificate}, []string{site + "it ended at 2026-11-16T10:00:00Z. 'farcast redeploy atlas' starts the certificate renewer anew."}},
		{"a certificate that waits", func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				*h = certstatus.Hostname{Hostname: h.Hostname, State: certstatus.WaitingForDNS, Namespace: h.Namespace, Application: h.Application}
			})
		}, nil, nil},
		{"a certificate that a rekey took away", func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				*h = certstatus.Hostname{Hostname: h.Hostname, State: certstatus.WaitingToRetry, Problem: certstatus.Refused, Failed: certstatus.Refused, Failures: 3, Next: certstatus.At(r.now.Add(time.Hour)),
					Namespace: h.Namespace, Application: h.Application, CAA: h.CAA, TXT: h.TXT, Right: h.Right}
			})
		}, []publicWarning{siteCertificate}, []string{site + "there is none. The last try failed: the authority looked, "}},
		{"the same, while the renewer tries again", func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				*h = certstatus.Hostname{Hostname: h.Hostname, State: certstatus.Ordering, Failed: certstatus.Refused, Failures: 3,
					Namespace: h.Namespace, Application: h.Application, CAA: h.CAA, TXT: h.TXT, Right: h.Right}
			})
		}, []publicWarning{siteCertificate}, []string{site + "there is none. The renewer is ordering one. " + soon}},
		{"a certificate that a rekey will take away", func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Rekey++ })
			r.partsLook(t)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.Rekey--
				h.State, h.Problem, h.Failed, h.Failures = certstatus.WaitingToRetry, certstatus.Refused, certstatus.Refused, 1
				h.Closes, h.Next = certstatus.At(r.now.Add(10*time.Minute)), certstatus.At(r.now.Add(5*time.Minute))
			})
		}, []publicWarning{siteCertificate}, []string{"and takes it away at 2026-11-16T10:10:00Z also when there is no new one by then. The last try failed: "}},
		{"the second of two certificates has ended", func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
				second := d.Routes[0]
				second.Hostname = "two.example"
				d.Routes = append(d.Routes, second)
			})
			r.partsLook(t)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Hostnames = append(d.Hostnames, *h)
				h.Hostname, h.Ends, h.Renew = "two.example", certstatus.At(r.now), certstatus.At(r.now.AddDate(0, 0, -30))
			})
		}, []publicWarning{siteCertificate}, []string{"the certificate of https://two.example on instance \"atlas\": it ended at "}},
		{"no renewer", func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}, []publicWarning{renewerDown}, []string{renewer + "it is not there, so no certificate is renewed. 'farcast redeploy atlas' brings it back."}},
		{"no record of the renewer", func(_ *testing.T, r *checkRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		}, []publicWarning{renewerDown}, []string{renewer + "it runs, and its record is not there. "}},
		{"a silent renewer", func(t *testing.T, r *checkRig) {
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) {
				d.Looked = certstatus.At(r.now.Add(-20*time.Minute - time.Second))
			})
		}, []publicWarning{renewerDown}, []string{renewer + "it runs, and it has written nothing since 2026-11-16T09:39:59Z. 'farcast redeploy atlas' starts it anew."}},
		{"a renewer that is not silent yet", func(t *testing.T, r *checkRig) {
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) {
				d.Looked = certstatus.At(r.now.Add(-20 * time.Minute))
			})
		}, nil, nil},
		{"a site that was opened again, whose renewer starts", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			r.renewerPod(20 * time.Minute)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Looked, h.Hostname = certstatus.At(r.now.AddDate(0, -2, 0)), ""
			})
		}, nil, nil},
		{"a renewer that starts, and its Pods cannot be read", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Looked, h.Hostname = certstatus.At(r.now.AddDate(0, -2, 0)), ""
			})
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/pods") {
					return 0, nil, false
				}
				return failedAt(http.StatusInternalServerError)
			}
		}, []publicWarning{""}, []string{renewer + "no copy is ready, and it looked last at 2026-09-16T10:00:00Z. Nobody could see when it was started: "}},
		{"the same, with an empty record", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			empty, err := certstatus.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/pods") {
					return 0, nil, false
				}
				return failedAt(http.StatusInternalServerError)
			}
		}, []publicWarning{""}, []string{renewer + "no copy is ready, and its record is still empty. Nobody could see when it was started: "}},
		{"a renewer that gets no Pod", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			d := storedAs[map[string]any](t, r.s, "apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
			d["metadata"].(map[string]any)["creationTimestamp"] = "2026-11-16T09:39:59Z"
			r.s.Put(d)
			r.s.Remove("v1", "Pod", routes.Namespace, deploy.Renewer+"-1")
			empty, err := certstatus.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
		}, []publicWarning{renewerDown}, []string{renewer + "it has no Pod, and it has written nothing into its record yet. "}},
		{"a renewer that never came up", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			r.renewerPod(20*time.Minute + time.Second)
			empty, err := certstatus.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
		}, []publicWarning{renewerDown}, []string{renewer + "no copy is ready, and it has written nothing into its record yet. 'farcast redeploy atlas' starts it anew."}},
		{"a silent renewer that had plans", func(t *testing.T, r *checkRig) {
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Looked, h.State, h.TXT = certstatus.At(r.now.AddDate(0, 0, -40)), certstatus.WaitingForDNS, dnsrecords.Missing
				h.Begins, h.Ends, h.Renew = certstatus.At(r.now.AddDate(0, 0, -91)), certstatus.At(r.now.AddDate(0, 0, -1)), certstatus.At(r.now.AddDate(0, 0, -31))
			})
		}, []publicWarning{renewerDown, siteCertificate}, []string{renewer, site + "it ended at 2026-11-15T10:00:00Z, as the renewer saw it at 2026-10-07T10:00:00Z. 'farcast redeploy atlas' starts the certificate renewer anew."}},
		{"a renewer without a copy, whose last order failed", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 0, 0)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.State, h.Problem, h.Failures = certstatus.WaitingToRetry, certstatus.Refused, 3
				h.Begins, h.Ends, h.Renew, h.Serial = certstatus.Time{}, certstatus.Time{}, certstatus.Time{}, ""
			})
		}, []publicWarning{renewerDown}, []string{renewer + "it has no copy, so no certificate is renewed. "}},
		{"a renewer without a copy, which had plans a moment ago", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 0, 0)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Looked, h.State, h.TXT = certstatus.At(r.now.Add(-5*time.Minute)), certstatus.WaitingForDNS, dnsrecords.Missing
				h.Begins, h.Ends, h.Renew = certstatus.At(r.now.AddDate(0, 0, -91)), certstatus.At(r.now.AddDate(0, 0, -1)), certstatus.At(r.now.AddDate(0, 0, -31))
			})
		}, []publicWarning{renewerDown, siteCertificate}, []string{renewer + "it has no copy, so no certificate is renewed. ", site + "it ended at 2026-11-15T10:00:00Z, as the renewer saw it at 2026-11-16T09:55:00Z. 'farcast redeploy atlas' starts the certificate renewer anew."}},
		{"the renewer's record cannot be read", func(t *testing.T, r *checkRig) {
			r.scaled(t, deploy.Renewer, 1, 0)
			refused(r, routes.CertificatesConfigMap)
		}, []publicWarning{""}, []string{renewer + "no copy is ready, and the certificate renewer's record could not be read: "}},
		{"TechnoCore is away", func(t *testing.T, r *checkRig) { r.now = r.now.Add(time.Hour); r.status(t, nil) }, []publicWarning{publicUnguarded},
			[]string{side + "nobody guards it now. TechnoCore last looked at this instance at 2026-11-16T10:00:00Z. That is more than 15 minutes ago by this machine's clock: " +
				"either TechnoCore is away, or this clock is ahead. If TechnoCore is away, the last lease of the visitors' entrance has run out, and visitors cannot come in. 'farcast world atlas' shows whether TechnoCore runs."}},
		{"no TechnoCore", func(_ *testing.T, r *checkRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, kernel.DefaultCheckpointName)
		}, []publicWarning{publicUnguarded}, []string{side}},
		{"a TechnoCore from before", func(t *testing.T, r *checkRig) {
			r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) { cp.PublicVersion = 0; cp.Last = r.now })
		}, []publicWarning{publicUnguarded}, []string{side + "nobody guards it. TechnoCore is from before public sites. "}},
		{"a redeploy that did not end", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-time.Hour) })
		}, []publicWarning{redeployUnfinished}, []string{entrance + "since 2026-11-16T09:00:00Z it runs with keys from before the last 'farcast redeploy', so that command did not end. " +
			"The site closes some minutes after TechnoCore has started again. Run 'farcast redeploy atlas' again, and do not restart TechnoCore before that."}},
		{"a redeploy that did not end, and TechnoCore has started again", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.OldKeysSince, p.Leased, p.EntranceRevision = r.now.Add(-time.Hour), 0, 0
			})
		}, []publicWarning{publicNotServed, redeployUnfinished}, []string{side, "and gives it no lease. Run 'farcast redeploy atlas' again."}},
		{"a redeploy that did not end, and TechnoCore has started again", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince, p.EntranceRevision = r.now.Add(-time.Hour), 0 })
		}, []publicWarning{redeployUnfinished}, []string{"The site closes some minutes after TechnoCore has started again."}},
		{"a redeploy that did not end, and an entrance that nobody could count", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.OldKeysSince, p.Pods, p.Leased, p.EntranceRevision = r.now.Add(-time.Hour), 0, 0, 0
			})
			r.unreachable(t, "farcast-system: no answer")
		}, []publicWarning{"", redeployUnfinished}, []string{side, "The site closes some minutes after TechnoCore has started again. Run 'farcast redeploy atlas' again, and do not restart TechnoCore before that."}},
		{"a redeploy that did not end, and the site rests", func(t *testing.T, r *checkRig) {
			r.state = "resting"
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince, p.Leased = r.now.Add(-time.Hour), 0 })
		}, []publicWarning{publicResting, redeployUnfinished}, []string{side, "The site closes some minutes after TechnoCore has started again. Run 'farcast redeploy atlas' again, and do not restart TechnoCore before that."}},
		{"a redeploy under way, at TechnoCore's last look", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-6 * time.Minute) })
			r.now = r.now.Add(5 * time.Minute)
		}, nil, nil},
		{"nothing could be read but the record", func(_ *testing.T, r *checkRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) || !strings.Contains(q.Path, "/"+routes.Namespace+"/") {
					return 0, nil, false
				}
				return failedAt(http.StatusInternalServerError)
			}
		}, []publicWarning{""}, []string{side + "TechnoCore's checkpoint could not be read: "}},
		{"everything at once", func(t *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
			r.now = r.now.Add(time.Hour)
			r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
				d.Looked = certstatus.At(r.now.Add(-time.Hour))
				h.Ends, h.Renew = certstatus.At(r.now.Add(-time.Minute)), certstatus.At(r.now.AddDate(0, 0, -30))
			})
		}, []publicWarning{publicUnguarded, publicNotServed, renewerDown, siteCertificate}, []string{side, entrance, renewer, site}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCheckRig(t)
			c.edit(t, r)
			k, warned := r.looked(t)
			var kinds []publicWarning
			for _, l := range k.warnings() {
				kinds = append(kinds, l.Warning)
			}
			if !slices.Equal(kinds, c.kinds) || len(warned) != len(c.says) {
				t.Fatalf("it warns of %q:\n%s", kinds, strings.Join(warned, "\n"))
			}
			for i, w := range warned {
				if !strings.HasPrefix(w, "warning: the ") || !strings.Contains(w, c.says[i]) || !strings.HasSuffix(w, ".") || strings.Contains(w, "..") {
					t.Errorf("%s", w)
				}
			}

			// 'publish check' says the same in its report, word for word.
			res := r.checked(t)
			lines := slices.Clone(res.Checks)
			for _, h := range res.Hostnames {
				lines = append(lines, h.Checks...)
			}
			for _, l := range k.warnings() {
				if !slices.ContainsFunc(lines, func(in checkLine) bool {
					return in.What == l.What && in.State == l.State && in.Says == l.Says && in.Next == l.Next && in.Warning == l.Warning
				}) {
					t.Errorf("publish check does not say %+v", l)
				}
			}
			marked := func(l checkLine) bool { return l.Warning != "" }
			if n, want := len(slices.DeleteFunc(lines, func(l checkLine) bool { return !marked(l) })), len(slices.DeleteFunc(k.warnings(), func(l checkLine) bool { return !marked(l) })); n != want {
				t.Errorf("publish check marks %d lines as warnings, and there are %d", n, want)
			}
			if len(c.kinds) > 0 && res.Well {
				t.Error("and publish check calls it well")
			}
		})
	}
}

// Under --events a warning is a code and nothing else: no hostname, no
// application, no address.
func TestTheLookUnderEvents(t *testing.T) {
	r := newCheckRig(t)
	r.now = r.now.AddDate(0, 0, 81)
	k, _ := r.looked(t)
	if len(k.warnings()) != 3 {
		t.Fatalf("%+v", k.warnings())
	}
	l, out := testEventLog()
	k.warn(l)
	sayNotInFloor(l, msgPublicNotInFloor) // has no code
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Errorf("%q", lines)
	}
	for _, line := range lines {
		var got map[string]any
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		delete(got, "at")
		if fmt.Sprint(got) != "map[code:public_side command:install kind:warning schema:1]" {
			t.Errorf("%v", got)
		}
	}
}

// slowLooker answers nothing before its caller goes away.
type slowLooker struct {
	asked  int
	record time.Duration // the route record comes after that, or never
}

func (s *slowLooker) wait(ctx context.Context) error {
	s.asked++
	<-ctx.Done()
	return ctx.Err()
}
func (s *slowLooker) ConfigMapData(ctx context.Context, _, _ string) (map[string]string, string, bool, error) {
	if s.record > 0 {
		time.Sleep(s.record)
		return map[string]string{routes.Key: `{"version":1,"revision":2}`}, "2", true, nil
	}
	return nil, "", false, s.wait(ctx)
}
func (s *slowLooker) ConfigMapValue(ctx context.Context, _, _, _ string) (string, bool, error) {
	return "", false, s.wait(ctx)
}
func (s *slowLooker) NewestPod(ctx context.Context, _, _ string) (time.Time, bool, error) {
	return time.Time{}, false, s.wait(ctx)
}
func (s *slowLooker) Workloads(ctx context.Context, _ string) ([]cluster.Workload, error) {
	return nil, s.wait(ctx)
}

// A cluster that does not answer holds no command up for long, and a command
// that was stopped says nothing more.
func TestTheLookDoesNotWaitForLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		meta := &config.InstanceMetadata{Name: "atlas"}
		began := time.Now()
		k := warnOfPublic(t.Context(), &out, &slowLooker{}, kube.Reader, meta, began, "")
		if took := time.Since(began); took != publicLookWait {
			t.Errorf("it took %s", took)
		}
		if want := "warning: the route record of instance \"atlas\": it could not be read: the cluster did not answer in time. 'farcast publish check atlas' says more.\n"; k.stands() != publicNotRead || out.String() != want {
			t.Errorf("%q: %s", k.stands(), out.String())
		}

		// run reads the record for as long as it takes, and only then the limit
		// begins.
		began = time.Now()
		k = lookFor(t.Context(), publicLookWait, &slowLooker{record: time.Minute}, kube.Reader, meta, began)
		if took := time.Since(began); took != time.Minute+publicLookWait || k.recordErr != nil || !errors.Is(k.guardErr, context.DeadlineExceeded) {
			t.Errorf("run's look took %s: %v, %v", took, k.recordErr, k.guardErr)
		}

		out.Reset()
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if warnOfPublic(ctx, &out, &slowLooker{}, kube.Reader, meta, began, ""); out.Len() > 0 {
			t.Errorf("the command was stopped, and it says: %s", out.String())
		}
	})
}

// The renewer begins when a third of a certificate's life is left, and has a
// quarter of that time before anybody is told.
func TestWhenARenewalIsLate(t *testing.T) {
	end := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		lives  int     // days
		before float64 // days before the end from which on it is late
	}{{90, 22.5}, {47, 11.75}} {
		h := certstatus.Hostname{Ends: certstatus.At(end), Renew: certstatus.At(end.Add(-time.Duration(c.lives) * 24 * time.Hour / 3))}
		at := end.Add(-time.Duration(c.before * 24 * float64(time.Hour)))
		if renewalLate(h, at.Add(-time.Minute)) || !renewalLate(h, at.Add(time.Minute)) {
			t.Errorf("a certificate of %d days is not late from %s on", c.lives, at)
		}
	}
}

// A part that runs another image than the one this farcast carries is named, and
// never called older. One that the operator put there on purpose is not.
func TestPublishCheckNamesPartsThatDiffer(t *testing.T) {
	carrying := func(edit func(map[string]components.Artifact)) func(*checkRig) {
		return func(r *checkRig) {
			r.carries = newFakeCarried()
			for of, digest := range map[components.Component]string{components.ConcourseEntrance: "b", components.ConcourseRenewer: "d"} {
				a := r.carries.arts[of.Name]
				a.Manifest = sha(digest)
				r.carries.arts[of.Name] = a
			}
			door := r.carries.arts[components.ConcourseDoor.Name]
			_, door.Manifest, _ = strings.Cut(pubDoorImage, "@")
			r.carries.arts[components.ConcourseDoor.Name] = door
			edit(r.carries.arts)
		}
	}
	other := func(of ...components.Component) func(map[string]components.Artifact) {
		return func(arts map[string]components.Artifact) {
			for _, c := range of {
				a := arts[c.Name]
				a.Manifest = sha("9")
				arts[c.Name] = a
			}
		}
	}
	noted := func(t *testing.T, r *checkRig, origin string) {
		r.keep(t, func(m *config.InstanceMetadata) {
			m.SystemImages = map[string]config.SystemImage{components.ConcourseEntrance.Name: {Image: "registry.example/concourse-entrance@" + sha("b"), Origin: origin}}
		})
	}
	for _, c := range []struct {
		name   string
		edit   func(*testing.T, *checkRig)
		wanted string // the parts that it names, "" for no note
	}{
		{"the same ones", func(_ *testing.T, r *checkRig) { carrying(other())(r) }, ""},
		{"all others", func(_ *testing.T, r *checkRig) {
			carrying(other(components.ConcourseEntrance, components.ConcourseRenewer, components.ConcourseDoor))(r)
		}, "the visitors' entrance, the certificate renewer, the app's door of shop/web"},
		{"the door alone", func(_ *testing.T, r *checkRig) { carrying(other(components.ConcourseDoor))(r) }, "the app's door of shop/web"},
		{"a farcast that was built from source", func(_ *testing.T, r *checkRig) { r.carries = &fakeCarried{none: true} }, ""},
		{"one that the operator built", func(t *testing.T, r *checkRig) {
			carrying(other(components.ConcourseEntrance))(r)
			noted(t, r, config.OriginOperator)
		}, ""},
		{"one that the operator named", func(t *testing.T, r *checkRig) {
			carrying(other(components.ConcourseEntrance))(r)
			noted(t, r, config.OriginNamed)
		}, ""},
		{"one that another farcast put there", func(t *testing.T, r *checkRig) {
			carrying(other(components.ConcourseEntrance))(r)
			noted(t, r, config.OriginEmbedded)
		}, "the visitors' entrance"},
		{"another one than the operator built", func(t *testing.T, r *checkRig) {
			carrying(other(components.ConcourseRenewer))(r)
			r.keep(t, func(m *config.InstanceMetadata) {
				m.SystemImages = map[string]config.SystemImage{components.ConcourseRenewer.Name: {Image: "registry.example/concourse-renewer@" + sha("7"), Origin: config.OriginOperator}}
			})
		}, "the certificate renewer"},
		{"nothing is open", func(t *testing.T, r *checkRig) {
			carrying(other(components.ConcourseEntrance, components.ConcourseRenewer))(r)
			r.remove(t)
			r.partsLook(t)
			r.mark = len(r.s.Requests())
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCheckRig(t)
			c.edit(t, r)
			res := r.checked(t)
			i := slices.IndexFunc(res.Notes, func(n string) bool { return strings.Contains(n, "the image that this farcast carries") })
			switch {
			case c.wanted == "" && i >= 0:
				t.Errorf("it says %q", res.Notes[i])
			case c.wanted != "" && (i < 0 || !strings.Contains(res.Notes[i], "These do not: "+c.wanted+". ") || !strings.Contains(res.Notes[i], "'farcast redeploy atlas'")):
				t.Errorf("it says %q", res.Notes)
			}
			if !res.Well {
				t.Error("a part that differs is no fault, and it is not well")
			}
		})
	}
}

// Which reserved addresses an instance may still have, and which hostnames may
// lead to each.
func TestHeldAddresses(t *testing.T) {
	at := func(name, address string, line bool) config.PublicAddress {
		return config.PublicAddress{Name: name, Address: address, Line: line}
	}
	public := func(a ...config.PublicAddress) *config.Public { return &config.Public{Addresses: a} }
	record := func(open, former []string) *routes.Document {
		d := &routes.Document{Address: "203.0.113.10", AddressName: "one", Former: former}
		for _, h := range open {
			d.Routes = append(d.Routes, routes.Route{Hostname: h})
		}
		return d
	}
	for _, c := range []struct {
		name   string
		record *routes.Document
		public *config.Public
		want   []heldAddress
	}{
		{"nothing", &routes.Document{}, nil, nil},
		{"no record that can be used", nil, public(at("one", "203.0.113.10", false)), []heldAddress{{name: "one", address: "203.0.113.10"}}},
		{"open and former ones", record([]string{"a.example"}, []string{"b.example"}), nil,
			[]heldAddress{{"one", "203.0.113.10", true, []string{"a.example", "b.example"}, true}}},
		{"another one that a block was shown for", record(nil, []string{"b.example"}), public(at("one", "203.0.113.10", false), at("two", "", false)),
			[]heldAddress{{"one", "203.0.113.10", true, []string{"b.example"}, true}, {name: "two"}}},
		{"none that was ever open", record(nil, nil), nil, []heldAddress{{name: "one", address: "203.0.113.10", recorded: true}}},
		{"reserved anew, with a new number", record(nil, []string{"b.example"}), public(at("one", "203.0.113.77", true)),
			[]heldAddress{{"one", "203.0.113.77", true, []string{"b.example"}, true}}},
		{"reserved anew, and nobody said the number", record(nil, []string{"b.example"}), public(at("one", "", false)), []heldAddress{{name: "one", recorded: true}}},
		{"a line that no opening used, beside an open site", record([]string{"a.example"}, nil), public(at("one", "203.0.113.77", true)),
			[]heldAddress{{"one", "203.0.113.10", true, []string{"a.example"}, true}}},
	} {
		if got := heldAddresses(c.record, c.public); fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", c.want) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// A lost record does not hide behind the read that failed after it.
func TestTheLookKeepsWhy(t *testing.T) {
	r := newCheckRig(t)
	r.configMap(routes.ConfigMapName, routes.Key, "{")
	k, _ := r.looked(t)
	if k.record != nil || k.damaged == nil || k.recordErr != nil || errors.Is(k.damaged, errRecordGone) || k.status == nil || k.parts[deploy.Entrance].Ready != 1 {
		t.Errorf("%+v", k)
	}
}

// A good certificate stays good when the renewer has gone silent, and the line
// says how old that knowledge is.
func TestPublishCheckSaysWhenTheRenewerLooked(t *testing.T) {
	r := newCheckRig(t)
	const seen = ", as the renewer saw it at 2026-11-16T09:00:00Z"
	for _, silent := range []bool{false, true} {
		if silent {
			r.status(t, func(d *certstatus.Document, _ *certstatus.Hostname) { d.Looked = certstatus.At(r.now.Add(-time.Hour)) })
		}
		l := lineOf(t, r.checked(t).Hostnames[0].Checks, "certificate")
		if l.State != checkRight || l.Warning != "" || strings.HasSuffix(l.Says, seen) != silent {
			t.Errorf("silent %t: %+v", silent, l)
		}
	}
}

// The note about certificates that have to be revoked promises that the renewer
// goes on only when one is there that can.
func TestPublishCheckSaysWhetherTheRenewerRevokes(t *testing.T) {
	const left, goesOn = "1 certificate from before the last rekey still to be revoked.", " The renewer goes on by itself."
	for _, tc := range []struct {
		name, want string
		edit       func(t *testing.T, r *checkRig)
	}{
		{"it runs", left + goesOn, func(*testing.T, *checkRig) {}},
		{"it has no copy", left, func(t *testing.T, r *checkRig) { r.scaled(t, deploy.Renewer, 0, 0) }},
		{"it is not there", left, func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}},
		{"it cannot write", left, func(t *testing.T, r *checkRig) {
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
				h.ToRevoke, h.State, h.Problem = 1, certstatus.WaitingToRetry, certstatus.NoWrite
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCheckRig(t)
			r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) { h.ToRevoke = 1 })
			tc.edit(t, r)
			if notes := r.checked(t).Notes; !slices.Contains(notes, tc.want) {
				t.Errorf("notes %q", notes)
			}
		})
	}
}

// What the lines say after the last site was closed, or when nobody can say
// whether anything is open: no fault that is none, and nothing that is not known.
func TestTheLookWithNothingOpen(t *testing.T) {
	r := newCheckRig(t)
	r.remove(t)
	r.sees(t, func(p *kernel.PublicObservation) {
		p.Leased, p.Revision, p.Problems = 0, p.Revision-1, []string{"no right to read it"}
	})
	r.entrance(1)
	r.mark = len(r.s.Requests())
	if l := lineOf(t, r.checked(t).Checks, "public_side"); l.State != checkWaiting || strings.Contains(l.Says, "visitor") {
		t.Errorf("no visitor is to come in, and it says %+v", l)
	}
	r.now = r.now.Add(time.Hour)
	if l := lineOf(t, r.checked(t).Checks, "public_side"); l.State != checkUnknown || strings.Contains(l.Says, "visitors") || !strings.HasPrefix(l.Says, "TechnoCore last looked at this instance at ") {
		t.Errorf("TechnoCore is away, and it says %+v", l)
	}

	// The record was emptied, and nobody can look for the rest. A renewer that
	// still has something to revoke is not called superfluous.
	r = newCheckRig(t)
	empty, err := routes.EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	r.s.Put(json.RawMessage(empty))
	r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
	refused(r, kernel.DefaultCheckpointName)
	if l := lineOf(t, r.checked(t).Checks, "certificate_renewer"); l.State != checkWrong || !strings.Contains(l.Says, "although the route record names nothing public") {
		t.Errorf("%+v", l)
	}
	r.status(t, func(d *certstatus.Document, h *certstatus.Hostname) {
		h.Hostname = ""
		d.Applications = []certstatus.Application{{Namespace: "shop", Application: "web", Closed: []certstatus.Closed{{Hostname: pubHost, ToRevoke: 1, Until: certstatus.At(r.now.AddDate(0, 0, 60))}}}}
	})
	if l := lineOf(t, r.checked(t).Checks, "certificate_renewer"); l.State != checkWaiting || !strings.Contains(l.Says, "have to be revoked") {
		t.Errorf("%+v", l)
	}
	// Three days later it has revoked nothing.
	r.now = r.now.AddDate(0, 0, 3)
	r.scaled(t, deploy.Renewer, 1, 0)
	refusing := r.before
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !strings.HasSuffix(q.Path, "/pods") {
			return refusing(q)
		}
		return failedAt(http.StatusInternalServerError)
	}
	if l := lineOf(t, r.checked(t).Checks, "certificate_renewer"); l.State != checkUnknown || l.Next != "" ||
		!strings.HasPrefix(l.Says, "no copy is ready, and it looked last at 2026-11-16T10:00:00Z. Nobody could see when it was started: ") || !strings.HasSuffix(l.Says, ". Not revoked yet: 1 certificate of closed hostnames") {
		t.Errorf("nobody could see since when it runs: %+v", l)
	}
	r.before = refusing
	res := r.checked(t)
	if l := lineOf(t, res.Checks, "certificate_renewer"); l.State != checkWrong || l.Next != "'farcast logs atlas concourse-renewer --namespace farcast-system' shows what it writes" ||
		l.Says != "no copy is ready, and it has written nothing since 2026-11-16T10:00:00Z. Not revoked yet: 1 certificate of closed hostnames, good until 2027-01-15T10:00:00Z at the latest" {
		t.Errorf("%+v", l)
	}
	if !slices.Contains(res.Notes, "1 certificate from before the last rekey still to be revoked.") {
		t.Errorf("notes %q", res.Notes)
	}
	r.s.Remove("v1", "Pod", routes.Namespace, deploy.Renewer+"-1")
	made := storedAs[map[string]any](t, r.s, "apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
	made["metadata"].(map[string]any)["creationTimestamp"] = "2026-08-01T10:00:00Z"
	r.s.Put(made)
	if l := lineOf(t, r.checked(t).Checks, "certificate_renewer"); l.State != checkWrong || l.Next != "" || !strings.HasPrefix(l.Says, "it has no Pod, and it has written nothing since 2026-11-16T10:00:00Z.") {
		t.Errorf("there is no log to read: %+v", l)
	}
	r = newCheckRig(t)
	r.remove(t)
	r.partsLook(t)
	r.scaled(t, deploy.Renewer, 1, 1)
	r.mark = len(r.s.Requests())
	refused(r, routes.CertificatesConfigMap)
	if l := lineOf(t, r.checked(t).Checks, "certificate_renewer"); l.State != checkUnknown || !strings.Contains(l.Says, "Nobody knows whether certificates still have to be revoked: the certificate renewer's record could not be read: ") {
		t.Errorf("%+v", l)
	}
}

// A warning names 'publish check' only where that command would say more. It
// reads as the instance's reader, and refuses without one.
func TestWhenTheLookNamesPublishCheck(t *testing.T) {
	r := newCheckRig(t)
	warned := func(as kube.Identity) string {
		var out bytes.Buffer
		rd, err := publishReaderDefault(clusterRef{Dir: r.dir, Meta: r.kept(t), Identity: as, Warn: t.Output()})
		if err != nil {
			t.Fatal(err)
		}
		warnOfPublic(t.Context(), &out, rd, as, r.kept(t), r.now, "")
		return out.String()
	}
	refused(r, routes.ConfigMapName)
	if got := warned(kube.Reader); !strings.Contains(got, "'farcast reader grant atlas'") || strings.Contains(got, "publish check") {
		t.Errorf("as the reader: %s", got)
	}
	if got := warned(kube.Writer); !strings.HasPrefix(got, "warning: the route record of instance \"atlas\": it could not be read: ") || strings.Contains(got, "reader grant") || strings.Contains(got, "publish check") {
		t.Errorf("as the writer: %s", got)
	}
	r.before = nil
	r.scaled(t, deploy.Entrance, 1, 0)
	if got := warned(kube.Reader); !strings.Contains(got, "'farcast publish check atlas' says more.") {
		t.Errorf("as the reader: %s", got)
	}
	if got := warned(kube.Writer); !strings.HasSuffix(got, "no copy is ready, so visitors cannot come in.\n") {
		t.Errorf("as the writer: %s", got)
	}
}

// A site whose closing was stopped keeps its next step also while its
// certificate is renewed late.
func TestPublishCheckNamesAStoppedClosing(t *testing.T) {
	r := newCheckRig(t)
	r.visited = visited{stage: visitEnded}
	for _, left := range []int{80, 10, 0} { // days until the certificate ends
		r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
			h.State, h.Ends, h.Renew = certstatus.Ordering, certstatus.At(r.now.AddDate(0, 0, left)), certstatus.At(r.now.AddDate(0, 0, left-30))
		})
		if next := r.checked(t).Hostnames[0].Next; strings.HasPrefix(next, "If you began to close it, run 'farcast publish rm atlas https://site.example' again") != (left > 0) {
			t.Errorf("%d days before the end the next step is %q", left, next)
		}
	}
}
