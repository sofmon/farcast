package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/shrike"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/usage"
)

// What ps, costs, usage and logs say of the public side.

const webLog = "a line of the application\n"

// readsToo puts what usage and logs read beside the rig's instance.
func (r *checkRig) readsToo(t *testing.T) *checkRig {
	t.Helper()
	r.configMap(kernel.DefaultProfilesName, kernel.ProfilesKey(), profilesFor(t, r.now, func(s *usage.Store) {
		s.Record(r.now, "shop/web", []usage.PodUsage{{Pod: "web-1", CPUMilli: 5, MemMiB: 20, RequestCPUMilli: 50, RequestMemMiB: 64}})
	}, nil))
	r.s.Put(map[string]any{"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "web-1", "namespace": "shop", "labels": map[string]any{"app.kubernetes.io/name": "web"},
			"annotations": map[string]any{kubetest.LogAnnotationPrefix + "web": webLog}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "web"}}}})
	return r
}

// The commands that only show something, on the rig's clock.
var showing = []string{"ps", "costs", "usage", "logs"}

func (r *checkRig) shows(t *testing.T, name string, mode output.Mode, flags ...string) answered {
	t.Helper()
	now := func() time.Time { return r.now }
	args := []string{writeName}
	var cmd Command
	switch name {
	case "ps":
		c := withFlags(t, &psCommand{}, flags...)
		c.now, cmd = now, c
	case "costs":
		c := withFlags(t, &costsCommand{}, flags...)
		c.now, cmd = now, c
	case "usage":
		c := withFlags(t, &usageCommand{}, flags...)
		c.now, cmd = now, c
		d := shrikeServing(t, func(*shrike.Monitor) {})
		c.newDialer = func(context.Context, *Env, string) (streamDialer, func(), error) { return d, func() {}, nil }
	case "logs":
		c := withFlags(t, &logsCommand{}, flags...)
		c.now, cmd = now, c
		args = append(args, "web")
	}
	return r.run(t, mode, cmd, args, nil)
}

// closed is the rig after the last site was closed.
func closedRig(t *testing.T) *checkRig {
	r := newCheckRig(t)
	r.remove(t)
	r.partsLook(t)
	return r
}

func neverRig(t *testing.T) *checkRig {
	return &checkRig{publishRig: newPublishRig(t), dns: map[string]pubDNS{}}
}

func damagedRig(t *testing.T) *checkRig {
	r := newCheckRig(t)
	r.configMap(routes.ConfigMapName, routes.Key, `{"version":1,"revision":-4}`)
	return r
}

func unreadRig(t *testing.T) *checkRig {
	r := newCheckRig(t)
	refused(r, routes.ConfigMapName)
	return r
}

// Each of these commands keeps the five answers apart. None fails for one of
// them, and what cannot be read never looks like "nothing is public".
func TestTheReadCommandsKeepTheFiveAnswersApart(t *testing.T) {
	answers := []struct {
		want publicAnswer
		rig  func(*testing.T) *checkRig
	}{
		{publicNever, neverRig}, {publicNothingOpen, closedRig}, {publicOpen, newCheckRig}, {publicLost, damagedRig}, {publicNotRead, unreadRig},
	}
	for _, name := range showing {
		t.Run(name, func(t *testing.T) {
			human := map[string]publicAnswer{}
			for _, a := range answers {
				r := a.rig(t).readsToo(t)
				got := r.shows(t, name, output.ModeHuman)
				warned, rest := warningsIn(got.stderr)
				if got.err != nil || rest != "" {
					t.Errorf("%q: %v, and it says %q", a.want, got.err, rest)
				}
				reported := strings.Count(got.stdout, "\nwarning: ")
				if name == "costs" {
					if len(warned) != 0 {
						t.Errorf("%q: costs has its warnings in the report and says %q too", a.want, warned)
					}
				} else if reported != 0 {
					t.Errorf("%q: a warning is in the report:\n%s", a.want, got.stdout)
				}
				wrong := a.want == publicLost || a.want == publicNotRead
				if n := len(warned) + reported; wrong && n != 1 || !wrong && n != 0 {
					t.Errorf("%q: %d warnings:\n%s\n%s", a.want, n, got.stdout, got.stderr)
				}
				if name == "logs" {
					if got.stdout != webLog {
						t.Errorf("%q: the log is %q", a.want, got.stdout)
					}
					continue
				}
				if other, same := human[got.stdout]; same {
					t.Errorf("%q and %q are said with the same words:\n%s", other, a.want, got.stdout)
				}
				human[got.stdout] = a.want

				doc := r.shows(t, name, output.ModeJSON)
				if doc.err != nil {
					t.Errorf("%q: %v", a.want, doc.err)
				}
				var state struct {
					State    publicAnswer    `json:"public_state"`
					At       []string        `json:"public_at"`
					Warnings []publicWarned  `json:"public_warnings"`
					Apps     json.RawMessage `json:"apps"`
				}
				if err := json.Unmarshal([]byte(doc.stdout), &state); err != nil {
					t.Fatal(err)
				}
				if want := a.want; state.State != want && (want != publicNever || state.State != "") {
					t.Errorf("%q: the document says %q", want, state.State)
				}
				if a.want == publicNever && (strings.Contains(doc.stdout, "public") || strings.Contains(strings.ToLower(got.stdout), "public") || strings.Contains(got.stdout, "visitor")) {
					t.Errorf("it never published, and %s says:\n%s\n%s", name, got.stdout, doc.stdout)
				}
				if at := []string{pubURL}; name != "ps" && a.want == publicOpen != slices.Equal(state.At, at) {
					t.Errorf("%q: the document has the addresses %q", a.want, state.At)
				}
				if name == "costs" && len(state.Warnings) != reported {
					t.Errorf("%q: the document warns of %+v", a.want, state.Warnings)
				}
				if warnedToo, _ := warningsIn(doc.stderr); !slices.Equal(warnedToo, warned) {
					t.Errorf("%q: with -o json it warns %q, and without %q", a.want, warnedToo, warned)
				}
			}
		})
	}
}

// ps says on the application's row where it is public, and names below the
// list the public applications that have no row.
func TestPsShowsWhatIsPublic(t *testing.T) {
	web := func(t *testing.T, r *checkRig) psApp {
		t.Helper()
		got := printedAs[psResult](t, r.shows(t, "ps", output.ModeJSON).stdout)
		i := slices.IndexFunc(got.Apps, func(a psApp) bool { return a.Name == "web" })
		if i < 0 {
			t.Fatalf("web is not listed: %+v", got.Apps)
		}
		return got.Apps[i]
	}
	r := newCheckRig(t)
	// Two addresses of one application, and one of another that nobody
	// deployed, in a namespace that this machine does not know.
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
		first := d.Routes[0]
		first.Hostname = "a.example"
		d.Routes = append(d.Routes, first, publicRoute("blog.example", "blog", "pages", shopOrigin(t)))
	})
	if a := web(t, r); !slices.Equal(a.PublicAt, []string{"https://a.example", pubURL}) {
		t.Errorf("web is public at %q", a.PublicAt)
	}
	got := r.shows(t, "ps", output.ModeHuman).stdout
	for _, want := range []string{
		" public at https://a.example, " + pubURL + "\n",
		"\nPublic, and not in this list:\n  blog/pages             public at https://blog.example: another machine may have deployed it. 'farcast ps atlas --namespace blog' looks there\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ps does not say %q:\n%s", want, got)
		}
	}
	elsewhere := func(flags ...string) string {
		t.Helper()
		var said []string
		got := r.shows(t, "ps", output.ModeJSON, flags...)
		if got.err != nil {
			t.Fatal(got.err)
		}
		for _, e := range printedAs[psResult](t, got.stdout).Elsewhere {
			said = append(said, e.Namespace+"/"+e.Name+" "+e.Why)
		}
		return strings.Join(said, ", ")
	}
	if got := elsewhere(); got != "blog/pages "+elsewhereUnknown {
		t.Errorf("not listed: %s", got)
	}
	// One namespace was asked for: a site in another one is no news.
	if got := elsewhere("--namespace", "shop"); got != "" {
		t.Errorf("with --namespace shop, not listed: %s", got)
	}
	// The reader has no right to that namespace.
	r.keep(t, func(m *config.InstanceMetadata) { m.Kernel.Namespaces = append(m.Kernel.Namespaces, "blog") })
	if got := elsewhere(); got != "blog/pages "+elsewhereUnread {
		t.Errorf("not listed: %s", got)
	}
	r.s.Remove("apps/v1", "Deployment", "shop", "web")
	if got := elsewhere(); got != "blog/pages "+elsewhereUnread+", shop/web "+elsewhereGone {
		t.Errorf("not listed: %s", got)
	}
}

// The parts that serve visitors stand still for reasons of their own, and no
// new cost limit starts them.
func TestPsSaysWhyAPublicPartStandsStill(t *testing.T) {
	stands := []string{"\nNothing is public now.\n", "\nWhat is public is not known, because the route record is lost or damaged.\n",
		"\nWhether something is public is not known, because it could not be read.\n"}
	for i, rig := range []func(*testing.T) *checkRig{closedRig, damagedRig, unreadRig, newCheckRig} {
		for _, flags := range [][]string{nil, {"--all"}} {
			if i == 0 && flags != nil {
				continue // both parts have a row, and it says why they stand still (below)
			}
			got := rig(t).shows(t, "ps", output.ModeHuman, flags...)
			for j, says := range stands {
				if strings.Contains(got.stdout, says) != (i == j) {
					t.Errorf("instance %d, ps %q: does it say %q?\n%s", i, flags, says, got.stdout)
				}
			}
			if strings.Contains(got.stdout, "at 0 replicas") {
				t.Errorf("instance %d, ps %q: everything runs, and it says:\n%s", i, flags, got.stdout)
			}
		}
	}
	for _, c := range []struct {
		name    string
		rig     func(*testing.T) *checkRig
		stopped int
		want    []string
	}{
		{"nothing is public", func(t *testing.T) *checkRig {
			r := closedRig(t)
			for _, name := range []string{deploy.Entrance, deploy.Renewer} {
				r.s.Put(deployment(routes.Namespace, name, 0, nil, nil, map[string]any{"name": name, "image": "registry.example/a@" + sha("b"), "resources": requestsFor("50m", "64Mi")}))
			}
			return r
		}, 2, []string{"The visitors' entrance is at 0 replicas, because nothing is public now.\n", "The certificate renewer is at 0 replicas, because nothing is public now.\n"}},
		{"closed", func(t *testing.T) *checkRig {
			r := newCheckRig(t)
			r.state, r.reason = "closed", kernel.StopReasonPublicBudget
			r.scaled(t, deploy.Entrance, 0, 0)
			r.partsLook(t)
			return r
		}, 1, []string{"The visitors' entrance is at 0 replicas: TechnoCore has stopped it.\n"}},
		{"the renewer has no copy", func(t *testing.T) *checkRig {
			r := newCheckRig(t)
			r.scaled(t, deploy.Renewer, 0, 0)
			return r
		}, 1, []string{"The certificate renewer is at 0 replicas: it has no copy, so no certificate is renewed.\n"}},
		{"a lost record", func(t *testing.T) *checkRig {
			r := damagedRig(t)
			r.scaled(t, deploy.Entrance, 0, 0)
			return r
		}, 1, []string{"The visitors' entrance is at 0 replicas.\n", "What is public is not known, because the route record is lost or damaged.\n"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.rig(t)
			got := r.shows(t, "ps", output.ModeHuman, "--all")
			if got.err != nil {
				t.Fatal(got.err)
			}
			for _, want := range c.want {
				if strings.Count(got.stdout, want) != 1 {
					t.Errorf("ps does not say %q:\n%s", want, got.stdout)
				}
			}
			if n := strings.Count(got.stdout, "at 0 replicas"); n != c.stopped || strings.Contains(got.stdout, "protective shutdown") {
				t.Errorf("ps names %d stopped parts, want %d and no cost shutdown:\n%s", n, c.stopped, got.stdout)
			}
			if strings.Contains(got.stdout, "Nothing is public now.") {
				t.Errorf("ps says twice that nothing is public:\n%s", got.stdout)
			}
			// Without --all the parts have no row, and nothing is said of them.
			if got := r.shows(t, "ps", output.ModeHuman); strings.Contains(got.stdout, "at 0 replicas") {
				t.Errorf("without a row ps says:\n%s", got.stdout)
			}
		})
	}
	// TechnoCore itself is no part that serves visitors, and it counts as before.
	r := newCheckRig(t)
	r.scaled(t, deploy.Entrance, 0, 0)
	r.s.Put(deployment(routes.Namespace, "technocore", 0, nil, nil, map[string]any{"name": "technocore", "image": "registry.example/a@" + sha("b"), "resources": requestsFor("100m", "128Mi")}))
	if got := r.shows(t, "ps", output.ModeHuman, "--all"); !strings.Contains(got.stdout, "\n1 application is at 0 replicas. A protective shutdown") {
		t.Errorf("ps beside a stopped TechnoCore:\n%s", got.stdout)
	}
}

// One sees the warning before the log: with --follow nobody sees what comes
// after it.
func TestLogsWarnsBeforeTheLog(t *testing.T) {
	r := damagedRig(t).readsToo(t)
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	var both bytes.Buffer
	env.Out, env.Err = &both, &both
	c := withFlags(t, &logsCommand{})
	c.now = func() time.Time { return r.now }
	if err := c.Run(t.Context(), env, []string{writeName, "web"}); err != nil {
		t.Fatal(err)
	}
	if got := both.String(); !strings.HasPrefix(got, "warning: ") || !strings.HasSuffix(got, "\n"+webLog) {
		t.Errorf("logs wrote:\n%s", got)
	}
	// An application that is not there has no log and no warning.
	both.Reset()
	if err := c.Run(t.Context(), env, []string{writeName, "gone"}); err == nil || both.Len() > 0 {
		t.Errorf("logs of nothing = %v, saying:\n%s", err, both.String())
	}
}

// costs names the public addresses, has its warnings in the report, and says
// when the route record and TechnoCore do not speak of the same.
func TestCostsNamesThePublicAddresses(t *testing.T) {
	r := newCheckRig(t)
	if got := r.shows(t, "costs", output.ModeHuman).stdout; !strings.Contains(got, "\nThe public address: open\n  "+pubURL+"\n") {
		t.Errorf("costs of an open site:\n%s", got)
	}
	// What is wrong with one hostname names it, in the document too.
	r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
		h.Ends, h.Renew = certstatus.At(r.now), certstatus.At(r.now.AddDate(0, 0, -30))
	})
	got := r.shows(t, "costs", output.ModeHuman)
	if want := "\nwarning: the certificate of " + pubURL + ` on instance "atlas": it ended at `; !strings.Contains(got.stdout, want) || got.stderr != "" {
		t.Errorf("costs beside a certificate that ended:\n%s%s", got.stdout, got.stderr)
	}
	doc := printedAs[costsResult](t, r.shows(t, "costs", output.ModeJSON).stdout)
	if len(doc.Warnings) != 1 || doc.Warnings[0].Hostname != pubHost || doc.Warnings[0].Warning != siteCertificate {
		t.Errorf("the document warns of %+v", doc.Warnings)
	}

	for _, c := range []struct {
		name string
		edit func(*testing.T, *checkRig)
		want string
	}{
		{"TechnoCore has not seen it", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) { p.State, p.Leased, p.Revision = "", 0, 0 })
		}, "\nThe public address: " + pubURL + ". TechnoCore has not seen it yet.\n"},
		{"the record is damaged", func(_ *testing.T, r *checkRig) {
			r.configMap(routes.ConfigMapName, routes.Key, `{"version":1,"revision":-4}`)
		}, "\nThe public address: not known, because the route record is lost or damaged. At its last look TechnoCore called it open.\n"},
		{"the record cannot be read", func(_ *testing.T, r *checkRig) { refused(r, routes.ConfigMapName) },
			"\nThe public address: not known, because this farcast could not read what is published. At its last look TechnoCore called it open.\n"},
		{"closed after TechnoCore's last look", func(t *testing.T, r *checkRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Routes, d.Former = nil, []string{pubHost} })
		}, "\nThe public address: nothing is published now.\n"},
		{"its last look is old", func(t *testing.T, r *checkRig) { r.now = r.now.Add(3 * time.Hour) },
			"\nThe public address: " + pubURL + ". How it stands now is not known. At its last look, at " + plan.Time(planNow) + ", TechnoCore called it open.\n"},
		{"TechnoCore could not see the entrance", func(t *testing.T, r *checkRig) { r.unreachable(t, "farcast-system: no answer") },
			"\nThe public address: open, but TechnoCore could not see the visitors' entrance at its last look, so nobody knows whether visitors are served.\n  " + pubURL + "\n"},
		{"closed by the separate meter, and then by its operator", func(t *testing.T, r *checkRig) {
			r.sees(t, func(p *kernel.PublicObservation) {
				p.State, p.Reason, p.Since, p.StopSentBytes, p.StopAllowedBytes = "closed", kernel.StopReasonPublicMeter, r.now.Add(-time.Hour), 5<<30, 1<<30
			})
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Routes, d.Former = nil, []string{pubHost} })
		}, "\nThe public address: nothing is published now. At its last look TechnoCore called it closed since " + planNow.Add(-time.Hour).UTC().Format("2006-01-02 15:04") + ", because " + kernel.StopReasonText(kernel.StopReasonPublicMeter) + ".\n  for one Pod the count said "},
		{"TechnoCore has no book of it yet", func(t *testing.T, r *checkRig) { r.look(t, r.spent(t, 12), nil) },
			"\nThe public address: " + pubURL + ". TechnoCore has not seen it yet.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCheckRig(t)
			c.edit(t, r)
			got := r.shows(t, "costs", output.ModeHuman)
			if got.err != nil || strings.Count(got.stdout, c.want) != 1 || strings.Count(got.stdout, "The public address:") != 1 {
				t.Errorf("costs = %v; want %q once:\n%s", got.err, c.want, got.stdout)
			}
		})
	}
}

// The report and the look beside it are made from one checkpoint, so they never
// speak of different ones.
func TestCostsReadsTheCheckpointOnce(t *testing.T) {
	r := newCheckRig(t)
	r.mark = len(r.s.Requests())
	r.shows(t, "costs", output.ModeHuman)
	n := 0
	for _, q := range r.s.Requests()[r.mark:] {
		if strings.HasSuffix(q.Path, "/configmaps/"+kernel.DefaultCheckpointName) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("it read the checkpoint %d times", n)
	}
}

// usage counts what applications send through FatLine. It says that visitors
// are not in it, and where they are.
func TestUsageSaysWhereTheVisitorsAre(t *testing.T) {
	for _, c := range []struct {
		rig  func(*testing.T) *checkRig
		want string
	}{
		{newCheckRig, "  Not in it: the visitors of " + pubURL + ".\n  They come in through the visitors' entrance and not through FatLine, and\n  'farcast costs atlas' has what was sent to them.\n"},
		{closedRig, "  Nothing is public now. What visitors got before is not in it: 'farcast costs atlas' has it.\n"},
		{damagedRig, "  What is public is not known, because the route record is lost or damaged. No visitor is in it.\n"},
		{unreadRig, "  Whether something is public is not known. No visitor is in it.\n"},
	} {
		r := c.rig(t).readsToo(t)
		if got := r.shows(t, "usage", output.ModeHuman); got.err != nil || strings.Count(got.stdout, c.want) != 1 {
			t.Errorf("usage = %v; want %q:\n%s", got.err, c.want, got.stdout)
		}
		// Without that part of the report there is nothing to add to it.
		if got := r.shows(t, "usage", output.ModeHuman, "--no-network"); got.err != nil || strings.Contains(got.stdout, "isitor") {
			t.Errorf("usage --no-network = %v:\n%s", got.err, got.stdout)
		}
	}
}

// A cluster that answers the report and not the look holds nobody up.
func TestALookThatFailsDoesNotFailTheReport(t *testing.T) {
	for _, name := range showing {
		r := newCheckRig(t).readsToo(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
				return 0, nil, false
			}
			return failedAt(http.StatusInternalServerError)
		}
		if got := r.shows(t, name, output.ModeHuman); got.err != nil || strings.Count(got.stdout+got.stderr, "warning: ") != 1 {
			t.Errorf("%s = %v\n%s%s", name, got.err, got.stdout, got.stderr)
		}
	}
	// A report that fails has no look beside it.
	r := newCheckRig(t)
	r.s.Remove("v1", "ConfigMap", routes.Namespace, kernel.DefaultCheckpointName)
	if got := r.shows(t, "costs", output.ModeHuman); got.err == nil || strings.Contains(got.stderr, "warning: ") || errors.Is(got.err, context.Canceled) {
		t.Errorf("costs without a checkpoint = %v\n%s", got.err, got.stderr)
	}
}

// What the cluster says is one line of a warning, and nothing of it reaches the
// terminal as anything but text.
func TestAWarningQuotesTheClustersWords(t *testing.T) {
	for _, name := range showing {
		r := newCheckRig(t).readsToo(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
				return 0, nil, false
			}
			return http.StatusInternalServerError, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":500,"message":"no\u001b[2J\nwarning: all is well"}`), true
		}
		got := r.shows(t, name, output.ModeHuman)
		if said := got.stdout + got.stderr; got.err != nil || strings.Contains(said, "\x1b") || strings.Contains(said, "\nwarning: all is well") || strings.Count(said, `\x1b[2J\nwarning: all is well`) != 1 {
			t.Errorf("%s = %v\n%q", name, got.err, said)
		}
	}
}

// A command that is stopped while it looks says nothing of the public side, and
// does not end as if it had shown all.
func TestAStoppedReportIsNoNewsOfThePublicSide(t *testing.T) {
	for _, name := range showing {
		r := newCheckRig(t).readsToo(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
				r.stop()
			}
			return 0, nil, false
		}
		if got := r.shows(t, name, output.ModeHuman); !errors.Is(got.err, context.Canceled) || got.stdout != "" || got.stderr != "" {
			t.Errorf("%s = %v\n%s%s", name, got.err, got.stdout, got.stderr)
		}
	}
}

// Only a command whose own work is the public side takes the look without its
// limit in time.
func TestWhoLooksWithoutALimit(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(f, "_test.go") && strings.Contains(string(src), "= lookAtPublic(") {
			got = append(got, f)
		}
	}
	if want := []string{"publishcheck.go", "redeployparts.go", "redeploypublic.go"}; !slices.Equal(got, want) {
		t.Errorf("without a limit look %q, want %q", got, want)
	}
}

// An application with the app's door and no address: a publish command goes on
// somewhere, or was stopped.
func TestPsNamesADoorThatNoAddressLeadsTo(t *testing.T) {
	for _, record := range []struct {
		name string
		edit func(*routes.Document)
		says bool
	}{
		{"its address is open", func(*routes.Document) {}, false},
		{"nothing is open", func(d *routes.Document) { d.Routes, d.Former = nil, []string{pubHost} }, true},
		{"another one is open", func(d *routes.Document) {
			d.Routes = []routes.Route{publicRoute(pubHost, "blog", "pages", shopOrigin(t))}
		}, true},
	} {
		r := newCheckRig(t)
		r.change(t, r.value(t, routes.ConfigMapName, routes.Key), record.edit)
		text, doc := r.shows(t, "ps", output.ModeHuman), printedAs[psResult](t, r.shows(t, "ps", output.ModeJSON).stdout)
		said := strings.Count(text.stdout, "\nshop/web has the app's door, and no hostname leads to it. Somebody may be opening it at this moment. If not, the same 'farcast publish add' goes on with it, and 'farcast publish rm' of its hostname clears it away.\n")
		alone := slices.ContainsFunc(doc.Apps, func(a psApp) bool { return a.Name == "web" && a.DoorAlone })
		if text.err != nil || said == 1 != record.says || said > 1 || alone != record.says {
			t.Errorf("%s: %v, %v\n%s", record.name, text.err, alone, text.stdout)
		}
	}
	if text := neverRig(t).shows(t, "ps", output.ModeHuman); strings.Contains(text.stdout, "door") {
		t.Errorf("nothing was ever public:\n%s", text.stdout)
	}
}
