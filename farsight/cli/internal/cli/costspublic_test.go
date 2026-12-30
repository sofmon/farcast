package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
)

// costsOf is what costs prints over checkpoint.
func costsOf(t *testing.T, checkpoint string, mode output.Mode) string {
	t.Helper()
	return costsBeside(t, "", checkpoint, mode)
}

// costsBeside is costsOf on an instance with this route record.
func costsBeside(t *testing.T, record, checkpoint string, mode output.Mode) string {
	t.Helper()
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43")
	env, out := testEnv(dir, mode)
	c := &costsCommand{}
	f := costsReader(t, checkpoint)
	if record != "" {
		f.configMaps[routes.Namespace+"/"+routes.ConfigMapName+"/"+routes.Key] = record
	}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(t.Context(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// floodedNovember has 100 counted for applications, 9 of traffic within the
// month's budget and 2 above it, and a bill of 60 for one day, 50 of it for
// data strangers sent, with 3 of the traffic on that day.
func floodedNovember(t *testing.T) cost.Snapshot {
	t.Helper()
	return november(t, func(l *cost.Ledger) {
		l.AccrueTraffic(day("2026-11-08").Add(time.Hour), 6, 2)
		l.AccrueTraffic(day("2026-11-05").Add(time.Hour), 3, 0)
		if _, err := l.Confirm(costEntry(entry(5, 6, 60, 50, planNow))); err != nil {
			t.Fatal(err)
		}
	})
}

// ADR 0026 decision 10: the total can pass the limit while applications keep
// running, and costs must say so, with the amount and the lever, and show both
// levels, what the public address sent and was sent, and why it is closed.
func TestCostsShowsThePublicSide(t *testing.T) {
	raw := checkpointOf(t, floodedNovember(t), func(cp *kernel.Checkpoint) {
		cp.Observed.Limit, cp.Observed.Level, cp.Observed.AppsLevel = 130, cost.LevelReached.String(), cost.LevelWarn75.String()
		cp.Observed.PublicCarrier = string(kernel.CarrierLoadBalancer)
		cp.Observed.Public = &kernel.PublicObservation{State: "closed", Reason: kernel.StopReasonPublicMeter, Since: day("2026-11-09").Add(8 * time.Hour),
			StopSentBytes: 123456789, StopAllowedBytes: 1000000, BudgetUSD: 6, Month: "2026-11", MonthUSD: 8, MonthOver: 2, SilentSeconds: 95,
			Problems: []string{"one problem in a sentence", "another\x1b[31m"}}
		cp.Stops = []kernel.Stop{{Namespace: "farcast-system", Deployment: "concourse-entrance", Reason: kernel.StopReasonPublicMeter, At: day("2026-11-09")},
			{Namespace: "shop", Deployment: "odd", Reason: "gremlins", At: day("2026-11-09")}}
	})
	l, err := cost.Restore(floodedNovember(t))
	if err != nil {
		t.Fatal(err)
	}
	a := l.Accrued()
	if a.Total <= 130 || a.TotalForApps >= 130 {
		t.Fatalf("the fixture's totals are %v and %v", a.Total, a.TotalForApps)
	}

	human := costsOf(t, raw, output.ModeHuman)
	for _, want := range []string{
		"all of it; at 90% of the limit the public address closes\n",
		"% of the limit, 75%; this alone decides whether applications are stopped\n",
		"\nThe total is USD " + amount(cents(a.Total-130)) + " over the limit, and your applications keep running: USD " + amount(cents(a.Total-a.TotalForApps)) + " of it\n",
		"take the public load balancer away: that is 'farcast publish rm' with --everything.\n",
		"\nThe public address: closed since 2026-11-09 08:00, because " + kernel.StopReasonText(kernel.StopReasonPublicMeter) + ". It stays closed until you open it again.\n",
		"  for one Pod the count said 117.7 MiB, and it was allowed 976.6 KiB\n",
		"of the month's budget of USD 6.00 for public traffic; USD 2.00 of it above the budget\n",
		"  traffic    USD     9.00  ", "  off bills  USD     3.00  ", "  above it   USD     2.00  ", "  strangers  USD    50.00  ",
		"did not answer for 1m35s today\n", "  one problem in a sentence\n",
		"\nStopped because the public address closed, as the kernel last recorded it:\n  farcast-system/concourse-entrance ",
		`reason "gremlins"`,
	} {
		if !strings.Contains(human, want) {
			t.Errorf("costs does not say %q:\n%s", want, human)
		}
	}
	if strings.Contains(human, "\x1b") || strings.Contains(human, "ingress") {
		t.Errorf("costs passes a control character on, or says ingress:\n%s", human)
	}

	var res struct {
		Public   *publicCosts       `json:"public"`
		Observed kernel.Observation `json:"observed"`
	}
	if err := json.Unmarshal([]byte(costsOf(t, raw, output.ModeJSON)), &res); err != nil {
		t.Fatal(err)
	}
	want := publicCosts{Traffic: 9, TrafficAbove: 2, Billed: 50, TakenOff: 3, ForApps: a.TotalForApps, AppsLevel: "75%", OverLimit: a.Total - 130, Lever: kernel.LeverPublicCarrier}
	if res.Public == nil || *res.Public != want || res.Observed.Public == nil || res.Observed.Public.StopSentBytes != 123456789 {
		t.Errorf("the document's public part is %+v; want %+v", res.Public, want)
	}

	// With no load balancer left there is no lever to name.
	gone := costsOf(t, checkpointOf(t, floodedNovember(t), func(cp *kernel.Checkpoint) {
		cp.Observed.Limit, cp.Observed.Level, cp.Observed.AppsLevel = 130, cost.LevelReached.String(), cost.LevelWarn75.String()
	}), output.ModeHuman)
	if !strings.Contains(gone, "There is no public load balancer left to take away.\n") || strings.Contains(gone, "publish rm") || !strings.Contains(gone, "nothing is published now.\n") {
		t.Errorf("costs names a lever that is not there:\n%s", gone)
	}
}

// Traffic is taken off a bill once, and never more of it than the bill has
// beside the strangers' part.
func TestTrafficTakenOffIsNeverMoreThanTheBill(t *testing.T) {
	s := november(t, nil)
	s.Traffic = map[string]float64{fmt.Sprint(day("2026-11-05").Add(10*time.Hour).Unix() / 3600): 9}
	for _, row := range []struct{ usd, public, want float64 }{{20, 0, 9}, {5, 0, 5}, {20, 15, 5}, {20, 20, 0}} {
		if got := trafficTakenOff(s, costEntry(entry(5, 6, row.usd, row.public, planNow))); got != row.want {
			t.Errorf("of a bill of %v, %v of it strangers', %v is taken off; want %v", row.usd, row.public, got, row.want)
		}
	}
}

// What is left to say of an instance whose kernel says nothing of a public
// address now: a bill's part for strangers, and a month's traffic with no
// budget behind it.
func TestCostsShowsWhatIsLeftOfThePublicSide(t *testing.T) {
	billed := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(entry(5, 6, 60, 50, planNow.Add(-time.Hour)))); err != nil {
			t.Fatal(err)
		}
	})
	if got := costsOf(t, checkpointOf(t, billed, nil), output.ModeHuman); !strings.Contains(got, "  strangers  USD    50.00  ") {
		t.Errorf("costs leaves out a bill's part for strangers:\n%s", got)
	}
	got := costsOf(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
		cp.Observed.Public = &kernel.PublicObservation{State: "closed", Reason: kernel.StopReasonPublicBudget, Month: "2026-11", MonthUSD: 1.5}
	}), output.ModeHuman)
	if !strings.Contains(got, "\n  2026-11    USD     1.50  of the month's budget of USD 0.00 for public traffic") {
		t.Errorf("costs leaves out a month's traffic with no budget:\n%s", got)
	}
}

func TestCostsShowsAnOpenAndARestingAddress(t *testing.T) {
	for _, tc := range []struct {
		state        string
		pods, leased int
		want         string
	}{
		{"open", 1, 1, "\nThe public address: open\n"},
		{"open", 1, 0, "\nThe public address: open, but no copy of the visitors' entrance may serve now.\n"},
		{"open", 0, 0, "\nThe public address: open, but no copy of the visitors' entrance is running, so nobody is served.\n"},
		{"resting", 1, 0, "\nThe public address: resting until midnight UTC, because a tenth of the month's budget was used in one day.\n"},
	} {
		got := costsOf(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
			cp.Observed.Public = &kernel.PublicObservation{State: tc.state, BudgetUSD: 10, Month: "2026-11", MonthUSD: 1.5, Day: "2026-11-09", DayUSD: 0.75, Pods: tc.pods, Leased: tc.leased}
		}), output.ModeHuman)
		if !strings.Contains(got, tc.want) || strings.Contains(got, "above") || strings.Contains(got, "over the limit") {
			t.Errorf("a %s address with %d Pods, %d with a lease:\n%s", tc.state, tc.pods, tc.leased, got)
		}
		if !strings.Contains(got, "\n  2026-11-09  USD     0.75  of it on that day;") {
			t.Errorf("costs does not say what the day used:\n%s", got)
		}
	}
}

// The kernel's two empty states are not the same. One has read that nothing is
// published. The other could not read it, and says why: then costs says that it
// is not known, and an instance that never published keeps the report it had.
func TestCostsSaysWhenItIsNotKnownWhatIsPublished(t *testing.T) {
	const problem = "TechnoCore could not read the route record"
	unread := &kernel.PublicObservation{Problems: []string{problem}}
	never := checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Observed.Public = unread })
	human := costsOf(t, never, output.ModeHuman)
	if !strings.Contains(human, "\nThe kernel does not know whether anything is published:\n  "+problem+"\n") {
		t.Errorf("costs does not say what could not be read:\n%s", human)
	}
	for _, no := range []string{"nothing is published now", "for apps", "the public address closes", "The public address", "strangers"} {
		if strings.Contains(human, no) {
			t.Errorf("costs says %q of an instance that is not known to publish anything:\n%s", no, human)
		}
	}
	if doc := costsOf(t, never, output.ModeJSON); strings.Contains(doc, `"total_for_applications"`) || !strings.Contains(doc, problem) {
		t.Errorf("the document has a public part, or does not say why it is not known:\n%s", doc)
	}

	// A bill with a part for strangers is a public side, whatever could be read.
	billed := checkpointOf(t, floodedNovember(t), func(cp *kernel.Checkpoint) { cp.Observed.Public = unread })
	if human := costsOf(t, billed, output.ModeHuman); !strings.Contains(human, "\nThe public address: not known.\n") || !strings.Contains(human, "  "+problem) ||
		strings.Contains(human, "nothing is published now") || strings.Contains(human, "does not know whether") {
		t.Errorf("costs of a public side whose record cannot be read:\n%s", human)
	}
	// A kernel that has a public side and read that no route is left does know.
	none := checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
		cp.Public, cp.Observed.Public = new(kernel.PublicLedger), &kernel.PublicObservation{Problems: []string{"another problem"}}
	})
	if human := costsBeside(t, recordOf(t), none, output.ModeHuman); !strings.Contains(human, "\nThe public address: nothing is published now.\n") || !strings.Contains(human, "  another problem\n") {
		t.Errorf("costs of an instance whose last route is gone:\n%s", human)
	}
}

// With public traffic, neither of the two figures is what its old label said:
// the kernel counts the traffic beside the Pods, and on the days with a bill it
// uses the higher figure and not always the provider's own. And the address's
// own traffic is not among what nobody meters.
func TestCostsNamesTheFiguresOfAPublishedInstanceAsTheyAre(t *testing.T) {
	closed := func(reason string, since time.Time) string {
		return costsOf(t, checkpointOf(t, floodedNovember(t), func(cp *kernel.Checkpoint) {
			cp.Observed.Public = &kernel.PublicObservation{State: "closed", Reason: reason, Since: since, Month: "2026-11", StopSentBytes: 1<<64 - 1, StopAllowedBytes: 375_000_000}
		}), output.ModeHuman)
	}
	human := closed(kernel.StopReasonPublicBudget, day("2026-10-14"))
	for _, want := range []string{
		"  metered by the kernel, in real time: Pods, load balancers and public traffic\n", "  the days with a bill, as the kernel counts them, through ",
		"\n  data that strangers send to the public address\n", "\n  data through the operator's own load balancer (", "\n  bucket storage and operations\n",
		"closed since 2026-10-14 00:00, because the month's budget for public traffic was used. It stays closed until you open it again, also in a new month.\n",
	} {
		if !strings.Contains(human, want) {
			t.Errorf("costs does not say %q:\n%s", want, human)
		}
	}
	for _, no := range []string{"the provider's own figure", "from Pod requests, in", "data through the carrier", "count said"} {
		if strings.Contains(human, no) {
			t.Errorf("costs still says %q:\n%s", no, human)
		}
	}
	if human := closed(kernel.StopReasonPublicMeter, day("2026-11-09")); !strings.Contains(human, "  for one Pod the count said a number that cannot be true, and it was allowed 357.6 MiB\n") || strings.Contains(human, "new month") {
		t.Errorf("costs repeats a number no Pod can send:\n%s", human)
	}
}

// Only the kernel's own level "limit reached", with a level for the applications
// that this build knows and that is below it, is the total alone. A load balancer
// that could not be looked at may still be there, so it is still the lever.
func TestCostsSaysTheTotalAloneOnlyWhenItIs(t *testing.T) {
	const says = "and your applications keep running"
	reached := cost.LevelReached.String()
	for _, tc := range []struct {
		whole, apps string
		want        bool
	}{
		{reached, cost.LevelWarn90.String(), true},
		{reached, reached, false},
		{reached, "a later level", false},
		{cost.LevelWarn90.String(), cost.LevelOK.String(), false},
	} {
		got := costsOf(t, checkpointOf(t, floodedNovember(t), func(cp *kernel.Checkpoint) {
			cp.Observed.Limit, cp.Observed.Level, cp.Observed.AppsLevel = 130, tc.whole, tc.apps
			cp.Observed.PublicCarrier = string(kernel.CarrierUnobserved)
		}), output.ModeHuman)
		if strings.Contains(got, says) != tc.want {
			t.Errorf("whole %q, applications %q: says so is %v; want %v:\n%s", tc.whole, tc.apps, !tc.want, tc.want, got)
		}
		if tc.want && !strings.Contains(got, "take the public load balancer away") {
			t.Errorf("costs names no lever for a load balancer that could not be looked at:\n%s", got)
		}
	}
}

// An instance that never published sees the report it always saw: this is what
// costs printed of it before ADR 0026 P2, and its document has no public part.
func TestCostsOfAnInstanceThatNeverPublishedHasNoNewLine(t *testing.T) {
	raw := checkpointOf(t, november(t, nil), nil)
	human := costsOf(t, raw, output.ModeHuman)
	for _, no := range []string{"public", "for apps", "strangers"} {
		if strings.Contains(human, no) {
			t.Errorf("costs says %q of an instance that never published:\n%s", no, human)
		}
	}
	if !strings.Contains(human, "what enforcement compares against the limit\n") {
		t.Errorf("the total's line changed:\n%s", human)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(costsOf(t, raw, output.ModeJSON)), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["public"]; ok {
		t.Errorf("the document has a public part: %v", doc["public"])
	}

	// What went wrong is said on every instance.
	broken := costsOf(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
		cp.Observed.ConfirmationsErr, cp.Observed.PublicCarrier = "the kernel's own sentence", string(kernel.CarrierUnobserved)
	}), output.ModeHuman)
	for _, want := range []string{"\nthe kernel's own sentence.\n", "could not read the public address's Service, so it is billing a load balancer as present.\n"} {
		if !strings.Contains(broken, want) {
			t.Errorf("costs does not say %q:\n%s", want, broken)
		}
	}
}
