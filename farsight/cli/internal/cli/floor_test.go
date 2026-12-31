package cli

import (
	"bytes"
	"math"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

func TestFloorNowCountsOnlyWhatIsDeployed(t *testing.T) {
	fresh := floorNow(&config.InstanceMetadata{})
	if len(fresh.Items) != 1 || fresh.Items[0].Name != "cluster" {
		t.Fatalf("a freshly installed instance's floor is %v, want just the cluster", fresh.Items)
	}
	if fresh.Total != emptyClusterMonthlyUSD {
		t.Errorf("total = %.2f, want %d", fresh.Total, emptyClusterMonthlyUSD)
	}

	// 192.0.2.0/24 is TEST-NET-1, reserved for documentation. A plausible
	// real address in a fixture is one a secret scan has to be taught to
	// ignore, and a scan with a standing exception is one nobody reads.
	full := &config.InstanceMetadata{
		FatLineDeployed: true,
		Carrier:         &config.Carrier{Endpoint: "192.0.2.10:8443"},
		Keyholder:       &config.Keyholder{Deployed: true},
		Kernel:          &config.Kernel{Deployed: true},
	}
	got := floorNow(full)
	if len(got.Items) != 5 {
		t.Fatalf("a fully provisioned instance has %d floor items, want 5: %v", len(got.Items), got.Items)
	}
	if got.Total <= fresh.Total {
		t.Errorf("a provisioned instance (%.2f) must cost more than an empty one (%.2f)", got.Total, fresh.Total)
	}
	// floorNow on a fully provisioned instance is floorFull.
	if math.Abs(got.Total-floorFull(full).Total) > 0.01 {
		t.Errorf("floorNow=%.2f floorFull=%.2f; they must agree once everything is deployed", got.Total, floorFull(full).Total)
	}
}

// The check that matters is against the FULLY PROVISIONED floor. An instance
// installed today runs almost nothing, so checking a limit against what is
// deployed at that moment would pass a figure the operator is guaranteed to
// breach two commands later.
func TestFloorFullIgnoresWhatIsDeployedYet(t *testing.T) {
	empty := floorFull(&config.InstanceMetadata{})
	provisioned := floorFull(&config.InstanceMetadata{
		FatLineDeployed: true,
		Carrier:         &config.Carrier{Endpoint: "192.0.2.10:8443"},
		Keyholder:       &config.Keyholder{Deployed: true},
		Kernel:          &config.Kernel{Deployed: true},
	})
	if math.Abs(empty.Total-provisioned.Total) > 0.01 {
		t.Errorf("floorFull changed with deployment state: %.2f vs %.2f", empty.Total, provisioned.Total)
	}
	if len(empty.Items) != 5 {
		t.Errorf("floorFull has %d items, want 5", len(empty.Items))
	}
}

// ADR 0009's own arithmetic: about $37 cluster + $18 carrier + the system
// tier. If this moves, a documented figure moved with it.
func TestTheFullFloorIsAboutSeventyThreeDollars(t *testing.T) {
	got := floorFull(&config.InstanceMetadata{}).Total
	if got < 65 || got > 85 {
		t.Errorf("the fully provisioned floor is $%.2f/mo; ADR 0009 says roughly $73", got)
	}
}

// Every line is derived from the manifests' own declared requests, so the
// number an operator is shown cannot drift from the workloads applied.
func TestTheKernelLineMatchesItsManifest(t *testing.T) {
	var kernel float64
	for _, it := range floorFull(&config.InstanceMetadata{}).Items {
		if it.Name == "technocore" {
			kernel = it.MonthlyUSD
		}
	}
	if math.Abs(kernel-kernelMonthlyUSD) > 0.01 {
		t.Errorf("floor prices the kernel at %.4f, the gate at %.4f", kernel, kernelMonthlyUSD)
	}
	if tcdeploy.Replicas != 1 {
		t.Errorf("the floor assumes one kernel replica, the manifest renders %d", tcdeploy.Replicas)
	}
}

// Amounts in cents add up to the total they are given: rounded down, and what
// is left goes to those that lost most.
func TestCentsAddingUp(t *testing.T) {
	for _, row := range []struct {
		name  string
		usd   []float64
		total int64
		want  []int64
	}{
		{"none", nil, 0, []int64{}},
		{"one", []float64{3.6956}, 370, []int64{370}},
		{"exact amounts stay as they are", []float64{37, 18.25, 0.5}, 5575, []int64{3700, 1825, 50}},
		{"the one that lost most", []float64{1.002, 1.007, 1.004}, 301, []int64{100, 101, 100}},
		{"the first of three alike", []float64{1.004, 1.004, 1.004}, 301, []int64{101, 100, 100}},
		{"an amount that no float holds", []float64{0.29, 0.29, 1.15}, 173, []int64{29, 29, 115}},
		{"a cent less than they are rounded down", []float64{1.001, 1, 1.002}, 299, []int64{100, 99, 100}},
		{"more left than there are amounts", []float64{1.001, 1.002}, 205, []int64{102, 103}},
	} {
		if got := centsAddingUp(row.usd, row.total); !slices.Equal(got, row.want) {
			t.Errorf("%s: %v of %d cents are %v; want %v", row.name, row.usd, row.total, got, row.want)
		}
	}
}

// The floor's lines add up to its total, and those that TechnoCore counts to
// what it counts, in the figures and as an operator reads them.
func TestFloorLinesAddUp(t *testing.T) {
	full := floorFull(&config.InstanceMetadata{})
	if got, want := full.lineCents(), []int64{3700, 1825, 1109, 739, 369}; !slices.Equal(got, want) {
		t.Errorf("the floor's lines are %v cents; want %v", got, want)
	}
	// All together the cent that is left would be the unmetered line's, and
	// the two others would come to 200 of 201.
	var first instanceFloor
	first.add("one", 1.004, "")
	first.addUnmetered("beside", 1.006, "")
	first.add("two", 1.004, "")
	if got, want := first.lineCents(), []int64{101, 100, 100}; !slices.Equal(got, want) {
		t.Errorf("the lines are %v cents; want %v, the metered ones 201 together", got, want)
	}

	usd := regexp.MustCompile(`~USD +([0-9]+)\.([0-9]{2})/mo`)
	draw := rand.New(rand.NewPCG(1, 2))
	for n := range 200 {
		f := instanceFloor{}
		if n > 0 { // none, then up to 11 lines
			f = floorFull(nil)
			for range draw.IntN(7) {
				f.add("shop/web", draw.Float64()*20, "")
			}
		}
		var total, metered int64
		for i, c := range f.lineCents() {
			total += c
			if !f.Items[i].Unmetered {
				metered += c
			}
			if math.Abs(float64(c)-f.Items[i].MonthlyUSD*100) >= 1 {
				t.Errorf("a line of %v is %d cents", f.Items[i].MonthlyUSD, c)
			}
		}
		if total != cents(f.Total) || metered != cents(f.Metered) {
			t.Fatalf("%d lines add up to %d cents, %d of them metered; the floor is %v, %v of it metered", len(f.Items), total, metered, f.Total, f.Metered)
		}
		var text bytes.Buffer
		f.print(&text, "USD")
		read := usd.FindAllStringSubmatch(text.String(), -1)
		var said []int64
		for _, m := range read {
			c, err := strconv.ParseInt(m[1]+m[2], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			said = append(said, c)
		}
		if len(said) != len(f.Items)+1 {
			t.Fatalf("the floor prints %d amounts for %d lines and a total:\n%s", len(said), len(f.Items), text.String())
		}
		for _, c := range said[:len(said)-1] {
			total -= c
		}
		if total != 0 || said[len(said)-1] != cents(f.Total) {
			t.Fatalf("the printed lines are %d cents short of the printed total:\n%s", total, text.String())
		}
	}
}

// A limit is compared with the floor in cents, which is what an operator is
// shown: USD 77.42 is not below a floor that is said to be USD 77.42.
func TestTheFloorIsComparedInCents(t *testing.T) {
	f := floorFull(&config.InstanceMetadata{})
	total, metered := float64(cents(f.Total))/100, float64(cents(f.Metered))/100
	if total >= f.Total || metered >= f.Metered {
		t.Fatalf("the floor %v, %v of it metered, no longer has a part of a cent to round away: take other amounts", f.Total, f.Metered)
	}
	for _, row := range []struct {
		amount float64
		below  bool
		meters string // what the warning says of what TechnoCore meters
	}{
		{total, false, ""},
		{total - 0.01, true, "clears what TechnoCore meters"},
		{metered, true, "clears what TechnoCore meters"},
		{metered - 0.01, true, "never stops the tunnel"},
		{0, false, ""},
		{math.MaxFloat64, false, ""},
		{math.Inf(1), false, ""},
		{math.NaN(), false, ""},
	} {
		var said bytes.Buffer
		limit := config.CostLimit{Amount: row.amount, Currency: "USD", Period: "monthly"}
		if got := warnIfBelowFloor(&said, limit, f, "x"); got != row.below || belowFloor(row.amount, f) != row.below || !strings.Contains(said.String(), row.meters) {
			t.Errorf("a limit of %v: warned %t, below %t; want %t and %q:\n%s", row.amount, got, belowFloor(row.amount, f), row.below, row.meters, said.String())
		}
		if got := floorCost(&config.InstanceMetadata{CostLimit: limit}, f).BelowFloor; got != row.below {
			t.Errorf("a plan's cost fact says a limit of %v is below the floor: %t; want %t", row.amount, got, row.below)
		}
	}
}

func TestWarnIfBelowFloorSaysWhatCannotBeMet(t *testing.T) {
	var buf bytes.Buffer
	limit := config.CostLimit{Amount: 30, Currency: "USD", Period: "monthly"}
	below := warnIfBelowFloor(&buf, limit, floorFull(&config.InstanceMetadata{}), "a fully provisioned instance")
	if !below {
		t.Fatal("USD 30 is below even the metered part of the floor and must be reported as such")
	}
	out := buf.String()
	for _, want := range []string{"below what", "limit", "cluster", "carrier", "total", "estimates"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning does not mention %q:\n%s", want, out)
		}
	}
	// It must say WHY the kernel cannot fix it, or the operator will assume
	// the shutdown will handle it.
	if !strings.Contains(out, "never stops the tunnel") {
		t.Error("the warning does not explain that a shutdown cannot reach the floor")
	}
}

// A limit between what the kernel meters and the modelled total is a different
// failure from one below both: the kernel would never act, because the line
// that puts the bill over is one it cannot see. Saying "the shutdown cannot
// reach the floor" there would be wrong — it never starts.
func TestWarnIfBelowFloorDistinguishesWhatTheKernelMeters(t *testing.T) {
	f := floorFull(&config.InstanceMetadata{})
	if f.Metered <= 0 || f.Metered >= f.Total {
		t.Fatalf("metered %.2f of %.2f: the cluster line must be the unmetered part", f.Metered, f.Total)
	}
	var metered float64
	for _, it := range f.Items {
		if it.Unmetered != (it.Name == "cluster") {
			t.Errorf("%s: unmetered = %v; only the modelled cluster line is outside the kernel's meter", it.Name, it.Unmetered)
		}
		if !it.Unmetered {
			metered += it.MonthlyUSD
		}
	}
	if math.Abs(metered-f.Metered) > 1e-9 {
		t.Errorf("Metered = %.4f, the metered lines sum to %.4f", f.Metered, metered)
	}

	var buf bytes.Buffer
	limit := config.CostLimit{Amount: (f.Metered + f.Total) / 2, Currency: "USD", Period: "monthly"}
	if !warnIfBelowFloor(&buf, limit, f, "a fully provisioned instance") {
		t.Fatal("a limit below the modelled total must still warn")
	}
	out := buf.String()
	if !strings.Contains(out, "clears what TechnoCore meters") || !strings.Contains(out, "cannot observe") {
		t.Errorf("the warning does not say the gap is the unmetered line:\n%s", out)
	}
	if strings.Contains(out, "never stops the tunnel") {
		t.Errorf("the warning describes a shutdown that would never start:\n%s", out)
	}
	for _, want := range []string{"metered by TechnoCore", "not metered by TechnoCore"} {
		if !strings.Contains(out, want) {
			t.Errorf("the lines do not say which are metered (%q):\n%s", want, out)
		}
	}
}

func TestWarnIfBelowFloorIsSilentWhenTheLimitClearsIt(t *testing.T) {
	var buf bytes.Buffer
	limit := config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}
	if warnIfBelowFloor(&buf, limit, floorFull(&config.InstanceMetadata{}), "x") {
		t.Error("a limit above the floor must not warn")
	}
	if buf.Len() != 0 {
		t.Errorf("wrote %q for a limit that clears the floor", buf.String())
	}
}

// A missing limit is install's problem, not the floor check's. Warning here
// would report a configuration error as a cost problem.
func TestWarnIfBelowFloorIgnoresAnAbsentLimit(t *testing.T) {
	var buf bytes.Buffer
	for _, amount := range []float64{0, -1} {
		if warnIfBelowFloor(&buf, config.CostLimit{Amount: amount, Currency: "USD"}, floorFull(&config.InstanceMetadata{}), "x") {
			t.Errorf("limit %v produced a floor warning", amount)
		}
	}
}

// Found by the 2026-09-01 runbook walk: the floor check was inside
// printSummary, which runs only when a human is being prompted. An unattended
// `install --yes` — the exact place a limit that cannot be met would sit
// unnoticed for months — never saw it.
//
// The earlier tests covered the function and not its placement, which is how a
// correct function ends up on a path nobody takes.
func TestTheFloorCheckRunsOnTheUnattendedInstallPath(t *testing.T) {
	src, err := os.ReadFile("install.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)

	call := strings.Index(body, "warnIfBelowFloor(")
	if call < 0 {
		t.Fatal("install.go no longer performs a floor check at all")
	}
	gate := strings.Index(body, "if !c.assumeYes {")
	if gate < 0 {
		t.Fatal("install.go no longer has a confirmation gate")
	}
	if call > gate {
		t.Error("the floor check happens after the --yes gate; an unattended install would skip it")
	}
	if strings.Contains(body[strings.Index(body, "func (c *installCommand) printSummary"):], "warnIfBelowFloor(") {
		t.Error("the floor check is back inside printSummary, which only runs when a human is prompted")
	}
}
