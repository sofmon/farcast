package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Each command that puts up a part of the instance names its standing line
// with the floor's word for it, at the floor's own figure, and together they
// name every line of the floor. An application is no line of the floor, so
// its line in run's plan has no name.
func TestStandingLinesCarryTheFloorsNames(t *testing.T) {
	meta := &config.InstanceMetadata{Name: "atlas", CostLimit: config.CostLimit{Amount: 100, Currency: "USD", Period: "monthly"}}
	floor := map[string]floorItem{}
	var names []string
	for _, it := range floorFull(meta).Items {
		floor[it.Name] = it
		names = append(names, it.Name)
	}
	var named []string
	for command, f := range map[string]plan.CostFact{
		"install": wholeCost(meta, []string{floorCluster}), "connect": connectCost(meta), "kernel deploy": kernelCost(meta, floorFull(meta)), "storage deploy": keyholderCost(meta, floorFull(meta)),
	} {
		sum := 0.0
		for _, s := range f.Standing {
			it, ok := floor[s.Name]
			if !ok || s.MonthCents != cents(it.MonthlyUSD) {
				t.Errorf("%s's line %+v is not the floor's line %q at %.4f", command, s, it.Name, it.MonthlyUSD)
			}
			named = append(named, s.Name)
			sum += it.MonthlyUSD
		}
		if len(f.Standing) == 0 || f.StandingMonthCents != cents(sum) {
			t.Errorf("%s's %d lines come to %d cents a month; want %d", command, len(f.Standing), f.StandingMonthCents, cents(sum))
		}
	}
	slices.Sort(names)
	slices.Sort(named)
	if !slices.Equal(named, names) {
		t.Errorf("the commands' lines are named %q; the floor's are %q", named, names)
	}

	// On a cluster without bursting support every part that runs Pods costs
	// more, and install's plan says how much for each. connect's and kernel
	// deploy's own plans do not.
	for _, s := range wholeCost(meta, wholeParts).Standing {
		var most *int64
		if s.CPUMilli > 0 {
			most = ptr(cents(float64(s.Replicas) * pricing.PodMonthlyUSDNoBursting(int(s.CPUMilli), int(s.MemMiB))))
		}
		if !reflect.DeepEqual(s.MaxMonthCents, most) {
			t.Errorf("the most of install's line %s is not that of its Pods on such a cluster", s.Name)
		}
	}
	for _, s := range append(connectCost(meta).Standing, kernelCost(meta, floorFull(meta)).Standing...) {
		if s.MaxMonthCents != nil {
			t.Errorf("the line %s of its own command says a most", s.Name)
		}
	}

	apps := parser.Manifest{Apps: []parser.App{{Name: "web"}, {Name: "api"}, {Name: "fatline"}}}
	f := deployCost(meta, floorNow(meta), apps, publicApps{})
	for _, s := range f.Standing {
		if s.Name != "" {
			t.Errorf("run's line for the application %q is named %q; want no name", s.What, s.Name)
		}
	}
	if want := cents(3 * appMonthlyUSD(false)); len(f.Standing) != 3 || f.StandingMonthCents != want {
		t.Errorf("run's %d lines come to %d cents a month; want 3 and %d", len(f.Standing), f.StandingMonthCents, want)
	}
	if f := buildCost(meta); len(f.Standing) != 0 || f.StandingMonthCents != 0 || f.Standing == nil {
		t.Errorf("build leaves nothing standing, and its fact says %+v", f)
	}
}

// The sum of the lines is rounded once, from the amounts before rounding, as
// the floor's total is: the lines of the whole floor come to the floor to
// the cent, whatever the rounded lines add up to.
func TestStandingSumIsRoundedOnce(t *testing.T) {
	thirds := withStanding(plan.CostFact{}, standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.004})
	if got := []int64{thirds.Standing[0].MonthCents, thirds.Standing[1].MonthCents, thirds.Standing[2].MonthCents, thirds.StandingMonthCents}; !slices.Equal(got, []int64{100, 100, 100, 301}) {
		t.Errorf("three lines of 1.004 and their sum are %v cents; want 100 each and 301", got)
	}
	meta := &config.InstanceMetadata{Name: "atlas"}
	var whole []standingLine
	for _, it := range floorFull(meta).Items {
		whole = append(whole, standingLine{it.MonthlyUSD, plan.StandingCost{Name: it.Name}})
	}
	if f := withStanding(fullFloorCost(meta), whole...); f.StandingMonthCents != f.FloorMonthCents {
		t.Errorf("the floor's own lines come to %d cents a month and the floor is %d", f.StandingMonthCents, f.FloorMonthCents)
	}
}

// Every cost fact farcast plans passes withStanding last: in every plan
// vector the sum is there, and is the lines' to within their rounding.
func TestEveryPlanVectorsCostFactHasItsSum(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "plan", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]bool{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Bound struct {
				Command string
				Stage   string
				Facts   []json.RawMessage
			}
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, raw := range doc.Bound.Facts {
			var f plan.CostFact
			var word struct{ Type string }
			if err := json.Unmarshal(raw, &word); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			if word.Type != plan.TypeCost {
				continue
			}
			var keys map[string]json.RawMessage
			for _, into := range []any{&f, &keys} {
				if err := json.Unmarshal(raw, into); err != nil {
					t.Fatalf("%s: %v", file, err)
				}
			}
			commands[doc.Bound.Command+" "+doc.Bound.Stage] = true
			var sum int64
			for _, s := range f.Standing {
				sum += s.MonthCents
			}
			_, said := keys["standing_month_cents"]
			if off := f.StandingMonthCents - sum; !said || max(off, -off) > int64(len(f.Standing)) {
				t.Errorf("%s: %d lines of %d cents a month in all, and standing_month_cents is %d (there: %t)", file, len(f.Standing), sum, f.StandingMonthCents, said)
			}
		}
	}
	want := []string{"build ", "connect ", "install ", "kernel deploy ", "run deploy", "run fetch", "storage deploy "}
	got := []string{}
	for c := range commands {
		got = append(got, c)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the vectors hold cost facts of %q; want %q", got, want)
	}
}
