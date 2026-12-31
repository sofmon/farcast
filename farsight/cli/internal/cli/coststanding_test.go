package cli

import (
	"encoding/json"
	"fmt"
	"math"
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

// The sum of a cost fact is rounded once, from the amounts before rounding,
// and its lines add up to it; so does the most of a fact that has one, where
// a line without a most counts as it is. The lines of the whole floor are the
// floor's own, line by line.
func TestStandingLinesAddUp(t *testing.T) {
	lines := func(f plan.CostFact) (month []int64, most []string) {
		for _, s := range f.Standing {
			month = append(month, s.MonthCents)
			said := "none"
			if s.MaxMonthCents != nil {
				said = fmt.Sprint(*s.MaxMonthCents)
			}
			most = append(most, said)
		}
		return month, most
	}
	alike := withStanding(plan.CostFact{}, standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.004})
	if month, _ := lines(alike); !slices.Equal(month, []int64{101, 100, 100}) || alike.StandingMonthCents != 301 || alike.StandingMaxMonthCents != nil {
		t.Errorf("three lines of 1.004 are %v of %d cents; want 101, 100 and 100 of 301, and no most", month, alike.StandingMonthCents)
	}
	// 1.004 + 2.004 + 2.004 is 5.012, so the two mosts share 501 - 101.
	mixed := withStanding(plan.CostFact{StandingMaxMonthCents: ptr(int64(7))},
		standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.004, mostUSD: 2.004}, standingLine{monthlyUSD: 1.004, mostUSD: 2.004})
	if month, most := lines(mixed); !slices.Equal(month, []int64{101, 100, 100}) || !slices.Equal(most, []string{"none", "200", "200"}) ||
		mixed.StandingMaxMonthCents == nil || *mixed.StandingMaxMonthCents != 501 {
		t.Errorf("with two mosts of 2.004 the lines are %v, at most %q, of %+v", month, most, mixed)
	}
	// 3 x 2.004 is 6.012, and three mosts of 200 would be a cent short of it.
	line := standingLine{monthlyUSD: 1, mostUSD: 2.004}
	mosts := withStanding(plan.CostFact{}, line, line, line)
	if month, most := lines(mosts); !slices.Equal(month, []int64{100, 100, 100}) || !slices.Equal(most, []string{"201", "200", "200"}) ||
		mosts.StandingMaxMonthCents == nil || *mosts.StandingMaxMonthCents != 601 {
		t.Errorf("with three mosts of 2.004 the lines are %v, at most %q, of %+v; want 201, 200 and 200 of 601", month, most, mosts)
	}
	// The lines that TechnoCore counts come to 201 by themselves, as in the
	// floor, though the line it does not count lost more to the rounding.
	counted := withStanding(plan.CostFact{}, standingLine{monthlyUSD: 1.004}, standingLine{monthlyUSD: 1.006, unmetered: true}, standingLine{monthlyUSD: 1.004})
	if month, _ := lines(counted); !slices.Equal(month, []int64{101, 100, 100}) {
		t.Errorf("two metered lines of 1.004 and one of 1.006 that is not are %v; want 101, 100 and 100", month)
	}
	if f := withStanding(plan.CostFact{StandingMonthCents: 7, StandingMaxMonthCents: ptr(int64(7))}); f.StandingMonthCents != 0 || f.StandingMaxMonthCents != nil || f.Standing == nil {
		t.Errorf("a fact with no line is %+v", f)
	}

	meta := &config.InstanceMetadata{Name: "atlas"}
	whole := wholeCost(meta, wholeParts)
	month, most := lines(whole)
	if !slices.Equal(month, floorFull(meta).lineCents()) || whole.StandingMonthCents != whole.FloorMonthCents {
		t.Errorf("the whole's lines are %v of %d cents; the floor's are %v of %d", month, whole.StandingMonthCents, floorFull(meta).lineCents(), whole.FloorMonthCents)
	}
	if want := []string{"none", "none", "1982", "1982", "991"}; !slices.Equal(most, want) || whole.StandingMaxMonthCents == nil ||
		*whole.StandingMaxMonthCents != 10480 || wholeMost() != 10480 {
		t.Errorf("the whole's lines cost at most %q, and %v and %d together; want %q and 10480", most, whole.StandingMaxMonthCents, wholeMost(), want)
	}
	// TechnoCore is a cent more where it stands alone.
	if f := kernelCost(meta, floorFull(meta)); f.Standing[0].MonthCents != 370 || f.StandingMonthCents != 370 || month[4] != 369 {
		t.Errorf("TechnoCore is %d cents in its own plan and %d in the whole; want 370 and 369", f.Standing[0].MonthCents, month[4])
	}
}

// costAddsUp fails t unless f's lines add up to its sums, to the cent, and the
// line of each part is within a cent of its price in the floor. An application
// has no name, and its price is not looked at.
func costAddsUp(t *testing.T, where string, f plan.CostFact) {
	t.Helper()
	price := map[string]float64{}
	for _, it := range floorFull(nil).Items {
		price[it.Name] = it.MonthlyUSD
	}
	var sum, most int64
	hasMost := false
	for _, s := range f.Standing {
		if usd, ok := price[s.Name]; s.Name != "" && (!ok || math.Abs(float64(s.MonthCents)-usd*100) >= 1) {
			t.Errorf("%s: the line %q is %d cents; the floor has %.4f for it", where, s.Name, s.MonthCents, usd)
		}
		sum += s.MonthCents
		if s.MaxMonthCents == nil {
			most += s.MonthCents
			continue
		}
		hasMost = true
		most += *s.MaxMonthCents
	}
	if sum != f.StandingMonthCents {
		t.Errorf("%s: %d lines add up to %d cents a month, and standing_month_cents is %d", where, len(f.Standing), sum, f.StandingMonthCents)
	}
	if (f.StandingMaxMonthCents != nil) != hasMost || hasMost && *f.StandingMaxMonthCents != most {
		t.Errorf("%s: at their most the lines add up to %d cents a month (one has a most: %t), and standing_max_month_cents is not that", where, most, hasMost)
	}
}

// Every cost fact farcast plans passes withStanding last: in every plan
// vector the two sums are there, and are the lines', to the cent.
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
			for _, key := range []string{"standing_month_cents", "standing_max_month_cents"} {
				if _, said := keys[key]; !said {
					t.Errorf("%s: the cost fact has no %s", file, key)
				}
			}
			costAddsUp(t, file, f)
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
