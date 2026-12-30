package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/technocore/kernel"
)

// budget is a `publish budget` command.
func (r *publishRig) budget(t *testing.T, flags ...string) *publishBudgetCommand {
	t.Helper()
	c := withFlags(t, &publishBudgetCommand{}, flags...)
	c.publishSeams = r.seams()
	return c
}

func (r *publishRig) setBudget(t *testing.T, usd string, flags ...string) answered {
	t.Helper()
	return r.run(t, output.ModeJSON, r.budget(t, flags...), []string{writeName, usd}, []string{"y\n"})
}

// closedSite is an instance whose site TechnoCore has closed: the entrance has
// no copy. It opens again when the number goes up, unless stays is true.
func closedSite(t *testing.T, reason string, stays bool) *publishRig {
	t.Helper()
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	record := r.routes(t)
	raw, err := deploy.RenderEntrance(deploy.EntranceConfig{Image: "registry.example/concourse-entrance@" + sha("b"), Copies: 0, Address: record.Address, AddressName: record.AddressName})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.writer(t).Apply(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	r.state, r.reason = "closed", reason
	r.waited = func() {
		if !stays && r.routes(t).Budget.Raised > record.Budget.Raised {
			r.state, r.reason = "", ""
		}
		r.partsLook(t)
	}
	r.partsLook(t)
	r.mark = len(r.s.Requests())
	return r
}

const (
	writesRoutes   = "PATCH /api/v1/namespaces/farcast-system/configmaps/farcast-routes"
	writesEntrance = "PATCH /apis/apps/v1/namespaces/farcast-system/deployments/concourse-entrance"
)

// On an open site the amount is one write. The plan says it, and --confirm does
// it.
func TestPublishBudgetOfAnOpenSite(t *testing.T) {
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "web"))
	args := []string{writeName, "20.50"}
	shown := r.run(t, output.ModeJSON, r.budget(t, "--mbps", "50", "--plan"), args, nil)
	if shown.err != nil || len(r.written()) > 0 {
		t.Fatalf("%v, and it wrote %v", shown.err, r.written())
	}
	got := r.run(t, output.ModeJSON, r.budget(t, "--mbps", "50", "--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest), args, nil)
	if got.err != nil {
		t.Fatal(got.err)
	}
	if !slices.Equal(r.written(), []string{writesRoutes}) {
		t.Errorf("it wrote %v", r.written())
	}
	if d := r.routes(t); d.Budget.MonthlyUSDCents != 2050 || d.Speed.TotalMbps != 50 || len(d.Routes) != 2 {
		t.Errorf("the record is %+v", d)
	}
	res := printedAs[publishBudgetResult](t, got.stdout)
	if res.MonthlyUSD != "20.50" || res.Mbps != 50 || res.State != "open" || !slices.Equal(res.Hostnames, []string{otherHost, pubHost}) {
		t.Errorf("the result is %+v", res)
	}

	// Without --mbps the speed stays. In a terminal it asks.
	got = r.run(t, output.ModeHuman, r.budget(t), []string{writeName, "15"}, []string{"y\n"})
	if got.err != nil || r.routes(t).Speed.TotalMbps != 50 {
		t.Fatalf("%v, %+v", got.err, r.routes(t))
	}
	for _, w := range []string{`Set the public budget of instance "atlas" to USD 15.00 a month, at most 50 megabits a second? [y/N]`, "about 146 GiB", "no such limit", "USD 0.00 of the public budget are used or promised to visitors this month"} {
		if !strings.Contains(got.stderr, w) {
			t.Errorf("it does not say %q:\n%s", w, got.stderr)
		}
	}
	if strings.Contains(got.stderr, "opens again") {
		t.Error("nothing was closed, and it says that something opens")
	}
	for _, w := range []string{"is USD 15.00 a month now, at most 50 megabits", "Open: other.example, site.example."} {
		if !strings.Contains(got.stdout, w) {
			t.Errorf("it does not say %q:\n%s", w, got.stdout)
		}
	}
	r.mark = len(r.s.Requests())
	if got := r.run(t, output.ModeHuman, r.budget(t), []string{writeName, "16"}, []string{"n\n"}); got.err != nil || got.stdout != "" || len(r.written()) > 0 {
		t.Errorf("after a no it ended with %v and wrote %v", got.err, r.written())
	}
}

// A closed site opens again: TechnoCore first, and then the entrance with the
// image that it had.
func TestPublishBudgetOpensAClosedSite(t *testing.T) {
	r := closedSite(t, kernel.StopReasonPublicBudget, false)
	args := []string{writeName, "20"}
	shown := r.run(t, output.ModeJSON, r.budget(t, "--plan"), args, nil)
	if shown.err != nil {
		t.Fatal(shown.err)
	}
	if n := strings.Count(shown.stdout, `"concourse-entrance"`); n == 0 || !strings.Contains(shown.stdout, "It is started again") {
		t.Errorf("the plan does not name the entrance:\n%s", shown.stdout)
	}
	got := r.setBudget(t, "20")
	if got.err != nil {
		t.Fatal(got.err)
	}
	want := []string{writesRoutes, "PATCH /apis/networking.k8s.io/v1/namespaces/farcast-system/networkpolicies/concourse-entrance", writesEntrance, "PATCH /api/v1/namespaces/farcast-system/services/concourse-entrance"}
	if !slices.Equal(r.written(), want) {
		t.Errorf("it wrote %v", r.written())
	}
	d := storedAs[storedDeployment](t, r.s, "apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
	if r.copies(t, deploy.Entrance) != 1 || d.Spec.Template.Spec.Containers[0].Image != "registry.example/concourse-entrance@"+sha("b") {
		t.Errorf("the entrance is %+v", d)
	}
	if res := printedAs[publishBudgetResult](t, got.stdout); res.State != "open" {
		t.Errorf("the result is %+v", res)
	}
	if !strings.Contains(got.stderr, "Everything public opens again. [y/N]") || !strings.Contains(got.stderr, "the month's budget for public traffic was used") {
		t.Errorf("it does not say what is closed and why:\n%s", got.stderr)
	}
}

// A command that is stopped is finished by the same one. One that another
// command overtook starts nothing.
func TestAStoppedPublishBudget(t *testing.T) {
	for n := range 4 {
		r := closedSite(t, kernel.StopReasonPublicBudget, false)
		ctx, stop := context.WithCancel(t.Context())
		r.stopAt(n, func(kubetest.Request) { stop() })
		env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
		env.In = types("y\n")
		if err := r.budget(t).Run(ctx, env, []string{writeName, "20"}); err == nil {
			t.Fatalf("stopped before write %d, it ended well", n+1)
		}
		r.before = nil
		if got := r.setBudget(t, "20"); got.err != nil || r.copies(t, deploy.Entrance) != 1 {
			t.Errorf("stopped before write %d, the next one ended with %v", n+1, got.err)
		}
	}

	r := closedSite(t, kernel.StopReasonPublicBudget, false)
	looked := r.waited
	r.waited = func() {
		r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++ })
		looked()
	}
	if got := r.setBudget(t, "20"); !errors.Is(got.err, errRecordMoved) || r.copies(t, deploy.Entrance) != 0 {
		t.Errorf("after another command it ended with %v, and the entrance has %d copies", got.err, r.copies(t, deploy.Entrance))
	}
}

func TestHowAPublishBudgetEnds(t *testing.T) {
	t.Run("TechnoCore keeps it closed", func(t *testing.T) {
		r := closedSite(t, kernel.StopReasonPublicLimit, true)
		got := r.setBudget(t, "20")
		if output.KindOf(got.err) != kindClusterRejected || !strings.Contains(got.err.Error(), "the instance reached 90% of its cost limit") || !slices.Equal(r.written(), []string{writesRoutes}) {
			t.Errorf("%v, and it wrote %v", got.err, r.written())
		}
	})
	t.Run("TechnoCore does not look", func(t *testing.T) {
		r := closedSite(t, kernel.StopReasonPublicBudget, false)
		r.waited = nil
		got := r.setBudget(t, "20")
		if output.KindOf(got.err) != kindTimeout || !strings.Contains(got.err.Error(), "TechnoCore has not looked") || !slices.Equal(r.written(), []string{writesRoutes}) {
			t.Errorf("%v, and it wrote %v", got.err, r.written())
		}
	})
	t.Run("a closed one, and today's part of the new budget is used", func(t *testing.T) {
		r := closedSite(t, kernel.StopReasonPublicBudget, false)
		r.ledger = func(l *kernel.PublicLedger) { l.MonthUSD, l.DayUSD = 5, 5 }
		r.partsLook(t)
		r.mark = len(r.s.Requests())
		got := r.run(t, output.ModeHuman, r.budget(t), []string{writeName, "20"}, []string{"n\n"})
		if got.err != nil || !strings.Contains(got.stderr, "opens again at midnight UTC, because today's part of this budget is used already. [y/N]") {
			t.Errorf("%v\n%s", got.err, got.stderr)
		}
	})
	t.Run("it rests for today", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		r.state = "resting"
		r.ledger = func(l *kernel.PublicLedger) { l.MonthUSD, l.DayUSD = 5, 5 }
		r.partsLook(t)
		got := r.run(t, output.ModeHuman, r.budget(t), []string{writeName, "20"}, []string{"y\n"})
		if got.err != nil || !strings.Contains(got.stdout, "Today's part of it is used, so site.example opens at ") || !strings.Contains(got.stderr, "The site opens at midnight UTC") {
			t.Errorf("%v\n%s%s", got.err, got.stderr, got.stdout)
		}
	})
}

// After a stop because of the meter, the operator hears what to do before they
// open the site again. The reason is a part of the plan.
func TestPublishBudgetAfterAStopByTheMeter(t *testing.T) {
	r := closedSite(t, kernel.StopReasonPublicMeter, false)
	r.ledger = func(l *kernel.PublicLedger) { l.StopSent, l.StopAllowed = 5<<20, 2<<20 }
	r.partsLook(t)
	args := []string{writeName, "20"}
	shown := r.run(t, output.ModeJSON, r.budget(t, "--plan"), args, nil)
	for _, w := range []string{"For one copy the count said 5.0 MiB, and it was allowed 2.0 MiB", "'farcast redeploy atlas', then 'farcast publish rekey atlas'"} {
		if !strings.Contains(shown.stdout, w) {
			t.Errorf("the plan does not say %q:\n%s", w, shown.stdout)
		}
	}
	r.reason = kernel.StopReasonPublicMeterSilent
	r.partsLook(t)
	got := r.run(t, output.ModeJSON, r.budget(t, "--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest), args, nil)
	if kindOf(classified(got.err)) != kindPlanChanged || len(r.written()) > 0 {
		t.Errorf("for another reason the plan ended with %v and wrote %v", got.err, r.written())
	}
	if got := r.setBudget(t, "20"); got.err != nil || !strings.Contains(got.stderr, "nobody could check") {
		t.Errorf("%v\n%s", got.err, got.stderr)
	}
}

// Whatever would keep the site closed is refused before the number is used up.
func TestPublishBudgetRefuses(t *testing.T) {
	used := func(r *publishRig, usd float64) {
		r.ledger = func(l *kernel.PublicLedger) { l.MonthUSD = usd }
	}
	for _, c := range []struct {
		name, usd string
		edit      func(t *testing.T, r *publishRig)
		kind      string
		says      []string
	}{
		{"nothing is public", "20", func(t *testing.T, r *publishRig) { r.record(t, r.openRecord(t)) }, kindNotFound, []string{"nothing is public on instance \"atlas\""}},
		{"no entrance", "20", func(_ *testing.T, r *publishRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, kindNotFound, []string{"'farcast redeploy atlas'"}},
		{"used already", "12.34", func(t *testing.T, r *publishRig) { used(r, 12.34); r.partsLook(t) }, "",
			[]string{"a budget of USD 12.34 would open nothing: this month, USD 12.34 of it is used or promised to visitors already", "The smallest one that opens the site is 12.35"}},
		{"above the limit", "60", nil, "", []string{"come to USD 146.25 a month", "take a budget of at most USD 48.75 (48.75)"}},
		{"no TechnoCore", "20", func(_ *testing.T, r *publishRig) { r.s.Remove("apps/v1", "Deployment", routes.Namespace, "technocore") }, kindKernelAbsent, []string{"has no TechnoCore"}},
		{"TechnoCore stopped looking", "20", func(_ *testing.T, r *publishRig) { r.now = r.now.Add(time.Hour) }, kindNotCheckpointed, []string{"nobody guards"}},
		{"being released", "20", func(t *testing.T, r *publishRig) {
			r.keep(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}, "", []string{"release"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			if c.edit != nil {
				c.edit(t, r)
			}
			r.mark = len(r.s.Requests())
			got := r.setBudget(t, c.usd)
			if got.err == nil || c.kind != "" && output.KindOf(got.err) != c.kind {
				t.Fatalf("it ended with %v (%s)", got.err, output.KindOf(got.err))
			}
			for _, w := range c.says {
				if !strings.Contains(got.err.Error(), w) {
					t.Errorf("it does not say %q: %v", w, got.err)
				}
			}
			for _, q := range r.s.Requests()[r.mark:] {
				if q.As == "writer" {
					t.Fatalf("it asked %s %s as the writer", q.Method, q.Path)
				}
			}
		})
	}

	t.Run("words", func(t *testing.T) {
		r := newPublishRig(t)
		for _, args := range [][]string{{writeName}, {writeName, "0"}, {writeName, "ten"}, {writeName, "1.234"}, {writeName, "10", "20"}} {
			var usage *usageError
			if got := r.run(t, output.ModeHuman, r.budget(t), args, []string{"y\n"}); !errors.As(got.err, &usage) {
				t.Errorf("%v ends with %v", args, got.err)
			}
		}
		for _, lines := range [][]string{nil, {"y\n"}} {
			flags := []string{"--yes"}
			if lines == nil {
				flags = nil
			}
			var usage *usageError
			if got := r.run(t, output.ModeHuman, r.budget(t, flags...), []string{writeName, "20"}, lines); !errors.As(got.err, &usage) {
				t.Errorf("%v with no terminal or with --yes ends with %v", flags, got.err)
			}
		}
	})

	// An amount that goes down is never held to the sum, whatever else runs.
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	r.app(deployment("shop", "big", 1, nil, nil, map[string]any{"name": "big", "image": "x", "resources": requestsFor("4000m", "16Gi")}))
	if got := r.setBudget(t, "5"); got.err != nil {
		t.Errorf("a lower budget: %v", got.err)
	}
	if got := r.setBudget(t, "6"); got.err == nil {
		t.Error("a higher budget was not held to the limit")
	}
}
