package cost

import (
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// sent is counted public traffic, in dollars, at an hour of the period.
type sent struct{ at, usd float64 }

// bill is one entry an operator makes, in hours of the period. entered orders
// the entries for one window; zero is an entry from before ADR 0026.
type bill struct {
	from, to, usd, public float64
	entered               int
}

func (b bill) confirmation() Confirmation {
	c := Confirmation{Start: hourOfPeriod(b.from), End: hourOfPeriod(b.to), USD: b.usd, PublicUSD: b.public}
	if b.entered != 0 {
		c.EnteredAt = periodEnd.Add(time.Duration(b.entered) * time.Minute)
	}
	return c
}

// published is an instance that publishes something: what it metered, what it
// sent while the month's budget covered it and what beyond, and what it was
// billed.
type published struct {
	uses        []use
	sent, above []sent
	bills       []bill
}

// ledger builds it. Entries that a recorded one keeps out are skipped, as the
// kernel skips them at every look.
func (p published) ledger(t *testing.T) *Ledger {
	t.Helper()
	l := unpublishedCase{uses: p.uses}.ledger(t)
	for _, s := range p.sent {
		l.AccrueTraffic(hourOfPeriod(s.at), s.usd, 0)
	}
	for _, s := range p.above {
		l.AccrueTraffic(hourOfPeriod(s.at), 0, s.usd)
	}
	for _, b := range p.bills {
		if _, err := l.Confirm(b.confirmation()); err != nil && !errors.Is(err, ErrWindowOverlaps) {
			t.Fatal(err)
		}
	}
	return l
}

// Ten hours at $1, a bill for the first four, so six that no bill covers. Every
// figure is worked out by hand from ADR 0026 decision 10.
func TestAWindowWithStrangersInIt(t *testing.T) {
	cases := []struct {
		name                       string
		sent, above                []sent
		bills                      []bill
		confirmed, expected, total float64
		forApps, calibration       float64
		refused                    int
	}{
		{name: "traffic that no bill covers is in the total as counted",
			sent:     []sent{{8, 3}},
			expected: 13, total: 13, forApps: 13, calibration: 1},
		{name: "a bill's calibration does not touch it",
			sent: []sent{{8, 3}}, bills: []bill{{to: 4, usd: 6}},
			confirmed: 6, expected: 9 + 3, total: 18, forApps: 18, calibration: 1.5},
		{name: "traffic counted dearer than it was billed is no correction and no discrepancy",
			sent: []sent{{1, 2}}, bills: []bill{{to: 4, usd: 4.5}},
			confirmed: 2 + 4, expected: 6, total: 12, forApps: 12, calibration: 1},
		{name: "a bill smaller than the traffic alone",
			sent: []sent{{1, 5}}, bills: []bill{{to: 4, usd: 1}},
			confirmed: 5 + 4, expected: 6, total: 15, forApps: 15, calibration: 1, refused: 1},
		{name: "what the traffic leaves can raise the estimate",
			sent: []sent{{1, 1}}, bills: []bill{{to: 4, usd: 7}},
			confirmed: 7, expected: 9, total: 16, forApps: 16, calibration: 1.5},
		{name: "a flood is in the total and in nothing the applications answer for",
			bills:     []bill{{to: 4, usd: 84, public: 80}},
			confirmed: 84, expected: 6, total: 90, forApps: 10, calibration: 1},
		{name: "the part and the traffic both come off before the correction",
			sent: []sent{{1, 1}}, bills: []bill{{to: 4, usd: 57, public: 50}},
			confirmed: 57, expected: 9, total: 66, forApps: 16, calibration: 1.5},
		{name: "a rest above the clamp counts, corrects nothing and is reported",
			sent: []sent{{1, 1}}, bills: []bill{{to: 4, usd: 64, public: 50}},
			confirmed: 64, expected: 6, total: 70, forApps: 20, calibration: 1, refused: 1},
		{name: "a rest at the clamp's edge still corrects",
			bills:     []bill{{to: 4, usd: 58, public: 50}},
			confirmed: 58, expected: 12, total: 70, forApps: 20, calibration: 2},
		{name: "a part that takes the whole bill leaves what was metered",
			sent: []sent{{1, 1}}, bills: []bill{{to: 4, usd: 80, public: 80}},
			confirmed: 80 + 1 + 4, expected: 6, total: 91, forApps: 11, calibration: 1, refused: 1},
		{name: "hours in which only strangers cost anything",
			sent: []sent{{21, 2}}, bills: []bill{{from: 20, to: 24, usd: 9, public: 4}},
			confirmed: 9, expected: 10, total: 19, forApps: 15, calibration: 1},
		{name: "beside an ordinary bill it raises the estimate they share",
			bills:     []bill{{to: 4, usd: 3}, {from: 4, to: 8, usd: 15, public: 10}},
			confirmed: 3 + 15, expected: 2, total: 20, forApps: 10, calibration: 1},
		{name: "a bill that leaves less than the others say lowers it as far as that: 6 and 4.50 for the model's 8",
			bills:     []bill{{to: 4, usd: 6}, {from: 4, to: 8, usd: 14.5, public: 10}},
			confirmed: 6 + 14.5, expected: 2.625, total: 23.125, forApps: 13.125, calibration: 1.3125},
		{name: "traffic alone, counted high, does not: 6.50 less 2, and it counts as estimated",
			sent: []sent{{5, 2}}, bills: []bill{{to: 4, usd: 6}, {from: 4, to: 8, usd: 6.5}},
			confirmed: 6 + 6.5, expected: 3, total: 15.5, forApps: 15.5, calibration: 1.5},
		{name: "a rest below the model raises a lower estimate: 2 and 3 for the model's 8",
			bills:     []bill{{to: 4, usd: 2}, {from: 4, to: 8, usd: 13, public: 10}},
			confirmed: 2 + 14, expected: 1.25, total: 17.25, forApps: 7.25, calibration: 0.625},
		{name: "below that estimate too it counts as estimated: 3 and not 2.50",
			sent: []sent{{5, 2}}, bills: []bill{{to: 4, usd: 3}, {from: 4, to: 8, usd: 4.5}},
			confirmed: 3 + 2 + 4, expected: 1.5, total: 10.5, forApps: 10.5, calibration: 0.75},
		{name: "two dear public windows say what they cost together: 4.50 and 6 for the model's 8",
			bills:     []bill{{to: 4, usd: 14.5, public: 10}, {from: 4, to: 8, usd: 16, public: 10}},
			confirmed: 14.5 + 16, expected: 2.625, total: 33.125, forApps: 13.125, calibration: 1.3125},
		{name: "a quiet one beside a dear one counts as estimated: 6 and 4 for the model's 8",
			bills:     []bill{{to: 4, usd: 16, public: 10}, {from: 4, to: 8, usd: 13, public: 10}},
			confirmed: 16 + 14, expected: 2.5, total: 32.5, forApps: 12.5, calibration: 1.25},
		{name: "traffic alone makes a day a quiet one: 4.50 less 2",
			sent: []sent{{5, 2}}, bills: []bill{{to: 4, usd: 16, public: 10}, {from: 4, to: 8, usd: 4.5}},
			confirmed: 16 + 2 + 4, expected: 2.5, total: 24.5, forApps: 14.5, calibration: 1.25},
		{name: "and never below the model: 13 less 10 is 3, and it counts as 4",
			bills:     []bill{{to: 4, usd: 6}, {from: 4, to: 8, usd: 13, public: 10}},
			confirmed: 6 + 14, expected: 2.5, total: 22.5, forApps: 12.5, calibration: 1.25},
		{name: "all three: 6 for 4, a quiet 2 at 1, and 4 for 2",
			bills:     []bill{{to: 4, usd: 6}, {from: 4, to: 6, usd: 11, public: 10}, {from: 6, to: 8, usd: 14, public: 10}},
			confirmed: 6 + 12 + 14, expected: 3, total: 35, forApps: 6 + 2 + 4 + 3, calibration: 1.5},
		{name: "a bill too small before anything comes off it softens nothing",
			bills:     []bill{{to: 4, usd: 16, public: 10}, {from: 4, to: 8, usd: 11, public: 10}},
			confirmed: 16 + 14, expected: 3, total: 33, forApps: 13, calibration: 1.5, refused: 1},
		{name: "nor does one above the clamp move it",
			bills:     []bill{{to: 4, usd: 16, public: 10}, {from: 4, to: 8, usd: 19, public: 10}},
			confirmed: 16 + 19, expected: 3, total: 38, forApps: 6 + 9 + 3, calibration: 1.5, refused: 1},

		// Traffic above the month's budget. The applications' $10 of Pods and the
		// $2 that the budget covered never move, whatever comes on top.
		{name: "traffic above the budget is in the total and stops no application",
			sent: []sent{{8, 2}}, above: []sent{{8, 30}},
			expected: 10 + 2 + 30, total: 42, forApps: 12, calibration: 1},
		{name: "with no traffic inside the budget at all",
			above:    []sent{{8, 30}},
			expected: 40, total: 40, forApps: 10, calibration: 1},
		{name: "a bill's calibration does not touch it either",
			above: []sent{{8, 30}}, bills: []bill{{to: 4, usd: 6}},
			confirmed: 6, expected: 9 + 30, total: 45, forApps: 15, calibration: 1.5},
		{name: "a bill that the traffic and the model already explain: 10.50 is less than 2, 5 and 4",
			sent: []sent{{1, 2}}, above: []sent{{1, 5}}, bills: []bill{{to: 4, usd: 10.5}},
			confirmed: 2 + 5 + 4, expected: 6, total: 17, forApps: 12, calibration: 1},
		{name: "what both leave of the bill can raise the estimate: 13 less 2 and 5 is 6 for the model's 4",
			sent: []sent{{1, 2}}, above: []sent{{1, 5}}, bills: []bill{{to: 4, usd: 13}},
			confirmed: 13, expected: 9, total: 22, forApps: 2 + 6 + 9, calibration: 1.5},
		{name: "beside a public part, each comes off once: 63 less 50, 2 and 5 is 6",
			sent: []sent{{1, 2}}, above: []sent{{1, 5}}, bills: []bill{{to: 4, usd: 63, public: 50}},
			confirmed: 63, expected: 9, total: 72, forApps: 2 + 6 + 9, calibration: 1.5},
		{name: "some of it in the window and some after",
			sent: []sent{{1, 2}, {8, 1}}, above: []sent{{1, 5}, {8, 7}}, bills: []bill{{to: 4, usd: 13}},
			confirmed: 13, expected: 9 + 1 + 7, total: 30, forApps: 2 + 6 + 9 + 1, calibration: 1.5},
		{name: "a bill smaller than it leaves the model's figure, and is reported",
			above: []sent{{1, 50}}, bills: []bill{{to: 4, usd: 1}},
			confirmed: 50 + 4, expected: 6, total: 60, forApps: 10, calibration: 1, refused: 1},
		{name: "a rest above the clamp counts for the applications without it: 25 less 2 and 5 is 18",
			sent: []sent{{1, 2}}, above: []sent{{1, 5}}, bills: []bill{{to: 4, usd: 25}},
			confirmed: 25, expected: 6, total: 31, forApps: 2 + 18 + 6, calibration: 1, refused: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := published{uses: flat(1, 10), sent: c.sent, above: c.above, bills: c.bills}.ledger(t).Accrued()
			closeTo(t, a.Confirmed, c.confirmed, "confirmed")
			closeTo(t, a.Expected, c.expected, "expected")
			closeTo(t, a.Total, c.total, "total")
			closeTo(t, a.TotalForApps, c.forApps, "total for the applications")
			closeTo(t, a.Calibration, c.calibration, "calibration")
			var traffic, above, parts float64
			for _, s := range c.sent {
				traffic += s.usd
			}
			for _, s := range c.above {
				above += s.usd
			}
			for _, b := range c.bills {
				parts += b.public
			}
			closeTo(t, a.Traffic, traffic, "traffic")
			closeTo(t, a.TrafficAbove, above, "traffic above the budget")
			closeTo(t, a.PublicBilled, parts, "public part of the bills")
			if len(a.Discrepancies) != c.refused {
				t.Errorf("%d discrepancies, want %d: %v", len(a.Discrepancies), c.refused, a.Discrepancies)
			}
		})
	}
}

// Choices 13 of ADR 0026, as the kernel will ask it: a flood bill closes the
// site and stops no private application.
func TestAFloodClosesTheSiteAndStopsNoApplication(t *testing.T) {
	const limit = 100.0
	level := func(total float64) Level { return Assess(total, limit, 0, hourOfPeriod(10), periodEnd).Level }

	flood := published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 300, public: 295}}}.ledger(t).Accrued()
	if !level(flood.Total).ClosesPublic() {
		t.Errorf("a total of $%.2f against $%.0f leaves the site open", flood.Total, limit)
	}
	if level(flood.TotalForApps).Acts() {
		t.Errorf("a bill for strangers' data stops applications: $%.2f counts for them", flood.TotalForApps)
	}

	// The same bill without the second amount is an ordinary one, and does.
	ordinary := published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 300}}}.ledger(t).Accrued()
	if !level(ordinary.TotalForApps).Acts() {
		t.Errorf("an ordinary bill of $300 counts only $%.2f for the applications", ordinary.TotalForApps)
	}
}

// The same for what the kernel counts itself. Whatever number the separate meter
// gives, the applications answer for no more of it than the budget covered.
func TestNoCountedTrafficAboveTheBudgetReachesTheApplications(t *testing.T) {
	for _, usd := range []float64{1e3, 1e17, math.MaxFloat64} {
		for _, bills := range [][]bill{nil, {{to: 4, usd: 5}}, {{to: 4, usd: 5, public: 1}}} {
			p := published{uses: flat(1, 30), sent: []sent{{2, 7}}, bills: bills}
			without := p.ledger(t).Accrued()
			p.above = []sent{{2, usd}, {25, usd}}
			a := p.ledger(t).Accrued()
			closeTo(t, a.TotalForApps, without.TotalForApps, "what the applications answer for")
			if !Assess(a.Total, 100, 0, now, end).Level.ClosesPublic() {
				t.Errorf("$%g above the budget leaves the site open (total %v)", usd, a.Total)
			}
		}
	}
}

func TestThePublicSideClosesAtNinetyPercent(t *testing.T) {
	for l, want := range map[Level]bool{
		LevelOK: false, LevelWarn50: false, LevelWarn75: false, LevelWarn90: true, LevelReached: true,
	} {
		if l.ClosesPublic() != want {
			t.Errorf("%v closes the public side: %v, want %v", l, !want, want)
		}
	}
	// And only the public side, still.
	if LevelWarn90.Acts() {
		t.Error("90% must not stop an application")
	}
}

// Traffic belongs to the instance: naming it as an application would let a
// shutdown go looking for it.
func TestTrafficIsNoApplicationAndNoOverhead(t *testing.T) {
	l := newLedger(t)
	l.AccrueTraffic(hourOfPeriod(1), 2, 3)
	l.AccrueTraffic(hourOfPeriod(1), 0, 0)
	l.AccrueTraffic(hourOfPeriod(1), -5, -5)
	l.AccrueTraffic(hourOfPeriod(1), math.NaN(), math.NaN())
	l.AccrueTraffic(periodStart.Add(-time.Minute), 50, 50)
	l.AccrueTraffic(periodEnd, 50, 50)
	if len(l.ByApp()) != 0 || len(l.ByOverhead()) != 0 {
		t.Errorf("traffic was attributed: %v, %v", l.ByApp(), l.ByOverhead())
	}
	a := l.Accrued()
	if a.Traffic != 2 || a.TrafficAbove != 3 || a.Total != 5 || a.TotalForApps != 2 || a.Expected != 5 {
		t.Errorf("$2 of traffic and $3 above the budget read %+v", a)
	}
}

func TestAPublicPartThatCannotBeOneIsRefused(t *testing.T) {
	l := newLedger(t)
	accrueHours(l, "web", 1, 10)
	good := bill{to: 4, usd: 10, public: 5, entered: 1}
	if _, err := l.Confirm(good.confirmation()); err != nil {
		t.Fatal(err)
	}
	before := l.Accrued()

	for name, c := range map[string]struct {
		b    bill
		want error
	}{
		"negative":              {bill{to: 4, usd: 10, public: -0.01, entered: 2}, ErrPublicNegative},
		"larger than the bill":  {bill{to: 4, usd: 10, public: 10.01, entered: 2}, ErrPublicAboveBill},
		"part of no bill":       {bill{to: 4, usd: 0, public: 1, entered: 2}, ErrPublicAboveBill},
		"not a number":          {bill{to: 4, usd: 10, public: math.NaN(), entered: 2}, ErrPublicAboveBill},
		"a negative bill first": {bill{to: 4, usd: -1, public: -2, entered: 2}, ErrAmountNegative},
	} {
		if _, err := l.Confirm(c.b.confirmation()); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// Each of them claims to correct the good entry. None may have removed it.
	sameAccrual(t, l.Accrued(), before, "after five refused corrections")

	if _, err := l.Confirm(bill{to: 4, usd: 10, public: 10, entered: 3}.confirmation()); err != nil {
		t.Errorf("a bill that is all for strangers' data is refused: %v", err)
	}
}

// A part takes itself out of the applications' total and nothing else, however
// large it is. Taking it off the finished total would lose everything beside
// it in the rounding, and a mistyped bill would switch the guard off.
func TestAnAbsurdPartCannotHideWhatTheInstanceMetered(t *testing.T) {
	for _, usd := range []float64{1e6, 1e17, 1e20, math.MaxFloat64} {
		a := published{
			uses: flat(1, 30), sent: []sent{{2, 7}},
			bills: []bill{{to: 4, usd: usd, public: usd}, {from: 4, to: 8, usd: usd, public: usd}},
		}.ledger(t).Accrued()
		closeTo(t, a.TotalForApps, 37, "what the applications answer for")
		if got := Assess(a.TotalForApps, 30, 0, now, end).Level; !got.Acts() {
			t.Errorf("a part of %g switches the guard off (%v)", usd, got)
		}
		if got := Assess(a.Total, 30, 0, now, end).Level; !got.ClosesPublic() {
			t.Errorf("a part of %g leaves the site open (%v)", usd, got)
		}
	}
}

// A part does more than take itself away when its bill had raised the
// estimate: that raise shrinks with it, because it was made from the same
// money. It stops where it began. Nothing below what the ledger said before
// anybody entered the bill can be reached this way.
func TestAPartAlsoTakesBackWhatItsBillAddedToTheEstimate(t *testing.T) {
	forApps := func(bills ...bill) float64 {
		return published{uses: flat(1, 10), bills: bills}.ledger(t).Accrued().TotalForApps
	}
	closeTo(t, forApps(), 10, "with no bill")
	closeTo(t, forApps(bill{to: 4, usd: 6}), 6+1.5*6, "with a bill of $6 for hours metered at $4")
	closeTo(t, forApps(bill{to: 4, usd: 6, public: 1}), 5+1.25*6, "with $1 of it for strangers' data")
	closeTo(t, forApps(bill{to: 4, usd: 6, public: 2}), 10, "with $2 of it")
	closeTo(t, forApps(bill{to: 4, usd: 6, public: 6}), 10, "with all of it")
}

// The same days entered again.

func TestALaterEntryReplacesTheSameWindow(t *testing.T) {
	wrong := bill{to: 4, usd: 84, entered: 1}
	right := bill{to: 4, usd: 84, public: 80, entered: 2}
	other := bill{from: 4, to: 8, usd: 5, entered: 1}

	l := published{uses: flat(1, 10), bills: []bill{wrong, other}}.ledger(t)
	if a := l.Accrued(); len(a.Discrepancies) != 1 || a.TotalForApps < 84 {
		t.Fatalf("test setup: the wrong entry reads %+v", a)
	}
	d, err := l.Confirm(right.confirmation())
	if err != nil || d != nil {
		t.Fatalf("the correction was answered %v, %v", d, err)
	}
	// Its discrepancy went with it, and the other window did not.
	want := published{uses: flat(1, 10), bills: []bill{right, other}}.ledger(t).Accrued()
	sameAccrual(t, l.Accrued(), want, "after the correction")
	if len(l.confirmations) != 2 {
		t.Errorf("%d windows are recorded, want 2", len(l.confirmations))
	}

	// And a correction that is itself refused by the clamp is reported once.
	again := bill{to: 4, usd: 84, public: 60, entered: 3}
	if d, err := l.Confirm(again.confirmation()); err != nil || d == nil || d.Confirmation.PublicUSD != 60 {
		t.Fatalf("the second correction was answered %v, %v", d, err)
	}
	if ds := l.Accrued().Discrepancies; len(ds) != 1 || ds[0].Confirmation.PublicUSD != 60 {
		t.Errorf("discrepancies after two corrections: %v", ds)
	}
}

// The kernel offers every entry at every look, and more than one machine may
// send them. Only a later entry for exactly the same days changes anything.
func TestNothingElseReplacesARecordedWindow(t *testing.T) {
	recorded := bill{from: 4, to: 8, usd: 20, public: 15, entered: 5}
	l := published{uses: flat(1, 10), bills: []bill{recorded}}.ledger(t)
	before := l.Accrued()
	for name, b := range map[string]bill{
		"itself":                           recorded,
		"another amount entered then":      {from: 4, to: 8, usd: 9, entered: 5},
		"an older entry":                   {from: 4, to: 8, usd: 9, entered: 4},
		"an entry from before ADR 0026":    {from: 4, to: 8, usd: 9},
		"later, for a longer window":       {from: 4, to: 9, usd: 9, entered: 6},
		"later, for a shorter window":      {from: 4, to: 7, usd: 9, entered: 6},
		"later, for a window shifted by 1": {from: 5, to: 9, usd: 9, entered: 6},
		"later, for a window around it":    {from: 0, to: 24, usd: 9, entered: 6},
	} {
		if d, err := l.Confirm(b.confirmation()); !errors.Is(err, ErrWindowOverlaps) || d != nil {
			t.Errorf("%s: answered %v, %v", name, d, err)
		}
	}
	sameAccrual(t, l.Accrued(), before, "after eight entries that change nothing")

	// Two entries from before ADR 0026 keep today's answer.
	old := published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 4}}}.ledger(t)
	if _, err := old.Confirm(bill{to: 4, usd: 5}.confirmation()); !errors.Is(err, ErrWindowOverlaps) {
		t.Errorf("a second entry with no time was answered %v", err)
	}
	// But one of today's is corrected by one that has a time.
	if _, err := old.Confirm(bill{to: 4, usd: 5, entered: 1}.confirmation()); err != nil {
		t.Errorf("an entry from before ADR 0026 cannot be corrected: %v", err)
	}
}

// The same instants written in another time zone are the same window.
func TestACorrectionFindsItsWindowInAnyTimeZone(t *testing.T) {
	l := published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 50, entered: 1}}}.ledger(t)
	c := bill{to: 4, usd: 4, entered: 2}.confirmation()
	zone := time.FixedZone("elsewhere", 3*3600)
	c.Start, c.End, c.EnteredAt = c.Start.In(zone), c.End.In(zone), c.EnteredAt.In(zone)
	if _, err := l.Confirm(c); err != nil {
		t.Fatal(err)
	}
	if a := l.Accrued(); len(a.Discrepancies) != 0 || len(l.confirmations) != 1 {
		t.Errorf("the older entry or its discrepancy is still there: %+v", a)
	}
}

// A restarted kernel must know which entry is the newer one, or the older one
// another machine still sends would win at its first look.
func TestAReplacedWindowStaysReplacedOverARestart(t *testing.T) {
	older := bill{to: 4, usd: 84, entered: 1}
	newer := bill{to: 4, usd: 84, public: 80, entered: 2}
	for name, order := range map[string][]bill{
		"the newer arrives second": {older, newer},
		"the newer arrives first":  {newer, older},
	} {
		t.Run(name, func(t *testing.T) {
			l := published{uses: flat(1, 10), sent: []sent{{1, 1}}, bills: order}.ledger(t)
			want := published{uses: flat(1, 10), sent: []sent{{1, 1}}, bills: []bill{newer}}.ledger(t).Accrued()
			sameAccrual(t, l.Accrued(), want, "before the restart")

			back := throughJSON(t, l)
			sameAccrual(t, back.Accrued(), want, "after the restart")
			if _, err := back.Confirm(older.confirmation()); !errors.Is(err, ErrWindowOverlaps) {
				t.Errorf("after the restart the older entry was answered %v", err)
			}
			if _, err := back.Confirm(newer.confirmation()); !errors.Is(err, ErrWindowOverlaps) {
				t.Errorf("after the restart the recorded entry was answered %v", err)
			}
			sameAccrual(t, back.Accrued(), want, "after both were sent again")

			newest := bill{to: 4, usd: 12, public: 6, entered: 3}
			if _, err := back.Confirm(newest.confirmation()); err != nil {
				t.Errorf("after the restart a correction was answered %v", err)
			}
			sameAccrual(t, back.Accrued(),
				published{uses: flat(1, 10), sent: []sent{{1, 1}}, bills: []bill{newest}}.ledger(t).Accrued(), "after the correction")
		})
	}
}

// What is stored.

// The names are read by the next kernel and by farcast, and the two new ones
// are absent wherever there is nothing to say: an older reader of the same
// document, and the operator's own record, see what they always saw.
func TestWhatIsStoredOfStrangers(t *testing.T) {
	marshal := func(v any) string {
		t.Helper()
		blob, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(blob)
	}
	c := bill{to: 4, usd: 12, public: 6, entered: 3}.confirmation()
	const stored = `{"Start":"2026-09-01T00:00:00Z","End":"2026-09-01T04:00:00Z","USD":12,"AsOf":"0001-01-01T00:00:00Z",` +
		`"public_usd":6,"entered_at":"2026-10-01T00:03:00Z"}`
	if got := marshal(c); got != stored {
		t.Errorf("a confirmation is stored as\n%s\nwant\n%s", got, stored)
	}

	l := newLedger(t)
	l.AccrueTraffic(hourOfPeriod(1), 0.5, 0)
	if got := marshal(l.Snapshot()); !strings.Contains(got, `"traffic":{"496729":0.5}`) || strings.Contains(got, "traffic_above") {
		t.Errorf("the ledger is stored as %s", got)
	}
	l.AccrueTraffic(hourOfPeriod(2), 0, 0.25)
	if got := marshal(l.Snapshot()); !strings.Contains(got, `"traffic":{"496729":0.5},"traffic_above":{"496730":0.25}`) {
		t.Errorf("the ledger is stored as %s", got)
	}
	if got := marshal(newLedger(t).Snapshot()); strings.Contains(got, "traffic") {
		t.Errorf("a ledger with no traffic names it: %s", got)
	}

	// The snapshot is a copy: what the caller does to it is not the ledger's.
	s := l.Snapshot()
	s.Traffic["496729"] = 99
	closeTo(t, l.Accrued().Traffic, 0.5, "traffic after the caller changed the snapshot")
}

func TestRestoreRefusesCorruptPublicFigures(t *testing.T) {
	base := func() Snapshot {
		return published{uses: flat(1, 4), sent: []sent{{1, 1}}, above: []sent{{1, 1}}, bills: []bill{{to: 2, usd: 9, public: 5, entered: 1}}}.ledger(t).Snapshot()
	}
	if _, err := Restore(base()); err != nil {
		t.Fatalf("test setup: %v", err)
	}
	for name, corrupt := range map[string]func(*Snapshot){
		"negative traffic":              func(s *Snapshot) { s.Traffic["496729"] = -1 },
		"an hour that is not a number":  func(s *Snapshot) { s.Traffic["noon"] = 1 },
		"negative traffic above":        func(s *Snapshot) { s.TrafficAbove["496729"] = -1 },
		"a part larger than its bill":   func(s *Snapshot) { s.Confirmations[0].PublicUSD = 9.5 },
		"a negative part":               func(s *Snapshot) { s.Confirmations[0].PublicUSD = -1 },
		"the same entry recorded twice": func(s *Snapshot) { s.Confirmations = append(s.Confirmations, s.Confirmations[0]) },
	} {
		s := base()
		corrupt(&s)
		if _, err := Restore(s); err == nil {
			t.Errorf("%s was restored", name)
		}
	}
}

// The sentence says why the ratio is not simply the bill over the model.
func TestARefusedBillNamesWhatWasTakenOffIt(t *testing.T) {
	a := published{uses: flat(1, 10), sent: []sent{{1, 0.75}}, above: []sent{{1, 0.25}}, bills: []bill{{to: 4, usd: 64, public: 50}}}.ledger(t).Accrued()
	const want = "provider reported $64.00 for 2026-09-01T00:00:00Z–2026-09-01T04:00:00Z; without $50.00 for data sent to the public address " +
		"and $1.00 for counted public traffic that is $13.00, where the model expected $4.00 (ratio 3.25, above 2.00)"
	if got := a.Discrepancies[0].String(); got != want {
		t.Errorf("it reads\n%s\nwant\n%s", got, want)
	}

	// Too little for the Pods before any traffic comes off is a bill or a part
	// that somebody mistyped, and it says so without a ratio.
	a = published{uses: flat(1, 10), sent: []sent{{1, 1}}, bills: []bill{{to: 4, usd: 86, public: 85}}}.ledger(t).Accrued()
	const small = "provider reported $86.00 for 2026-09-01T00:00:00Z–2026-09-01T04:00:00Z; without $85.00 for data sent to the public address " +
		"that is $1.00, where the model expected $4.00 for everything but strangers"
	if got := a.Discrepancies[0].String(); got != small {
		t.Errorf("it reads\n%s\nwant\n%s", got, small)
	}
}

// A build from before ADR 0026 does not know traffic, and would read a total
// without it. It refuses a version it does not know, so a ledger that holds any
// says another one, and every other ledger keeps the bytes it always had.
func TestALedgerWithStrangersSaysAnotherVersion(t *testing.T) {
	for name, c := range map[string]struct {
		p    published
		want int
	}{
		"nothing public":  {published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 5}}}, 1},
		"public and zero": {published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 5, entered: 1}}}, 1},
		"traffic":         {published{uses: flat(1, 10), sent: []sent{{1, 1}}}, 2},
		"traffic above":   {published{uses: flat(1, 10), above: []sent{{1, 1}}}, 2},
		"a public part":   {published{uses: flat(1, 10), bills: []bill{{to: 4, usd: 9, public: 5}}}, 2},
	} {
		s := c.p.ledger(t).Snapshot()
		if s.Version != c.want {
			t.Errorf("%s: version %d, want %d", name, s.Version, c.want)
		}
		if _, err := Restore(s); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Properties, over ledgers nobody chose.

// anyPublished makes an instance up: hours, traffic and, for most windows of
// the first 200 hours, one to three entries.
func anyPublished(t *testing.T, r *rand.Rand) published {
	t.Helper()
	var p published
	for range r.IntN(30) {
		p.uses = append(p.uses, use{endHour: r.Float64() * 260, hours: r.Float64() * 9, usdPerHour: r.Float64() * 2, overhead: r.IntN(4) == 0})
	}
	for range r.IntN(12) {
		p.sent = append(p.sent, sent{at: r.Float64() * 260, usd: r.ExpFloat64()})
	}
	for range r.IntN(3) * r.IntN(4) {
		p.above = append(p.above, sent{at: r.Float64() * 260, usd: r.ExpFloat64() * 3})
	}
	metered := published{uses: p.uses, sent: p.sent, above: p.above}.ledger(t)
	for from := 0.0; from < 200; {
		b := bill{from: from, to: from + 5 + r.Float64()*60}
		from = b.to
		if r.IntN(5) == 0 {
			continue
		}
		for i := range 1 + r.IntN(3) {
			b.entered = i + r.IntN(2)*10
			b.usd = metered.expectedIn(hourOfPeriod(b.from), hourOfPeriod(b.to)) * r.Float64() * 2.6
			b.public = 0
			if r.IntN(3) > 0 {
				b.usd += metered.trafficIn(hourOfPeriod(b.from), hourOfPeriod(b.to)).all() * r.Float64() * 1.5
			}
			if r.IntN(2) == 0 {
				b.public = r.ExpFloat64() * 20
				b.usd += b.public
			}
			p.bills = append(p.bills, b)
		}
	}
	return p
}

// eachPublished runs a property over many of them.
func eachPublished(t *testing.T, check func(t *testing.T, r *rand.Rand, p published)) {
	t.Helper()
	for seed := range uint64(600) {
		r := rand.New(rand.NewPCG(seed, 26))
		p := anyPublished(t, r)
		check(t, r, p)
		if t.Failed() {
			t.Fatalf("seed %d: %+v", seed, p)
		}
	}
}

// The arithmetic as the ADR has it, one sentence at a time. The calibration is
// worked out as an average of ratios, each weighed by its window's model.
func TestAnyPublishedLedgerAgreesWithTheDecision(t *testing.T) {
	eachPublished(t, func(t *testing.T, _ *rand.Rand, p published) {
		l := p.ledger(t)
		a := l.Accrued()

		var bills, parts, closedForApps, model, traffic, over, from, to float64
		var public [][3]float64
		refused := 0
		for _, c := range l.confirmations {
			expected, covered, above := l.expectedIn(c.Start, c.End), bucketsIn(l.traffic, c.Start, c.End), bucketsIn(l.trafficAbove, c.Start, c.End)
			bills += c.USD
			parts += c.PublicUSD
			model += expected
			traffic += covered
			over += above
			if covered == 0 && above == 0 && c.PublicUSD == 0 {
				switch {
				case expected > 0 && (c.USD < expected/2 || c.USD > expected*2):
					closedForApps += max(c.USD, expected)
					refused++
				case expected > 0:
					from, to = from+expected, to+c.USD
					closedForApps += c.USD
				default:
					closedForApps += c.USD
				}
				continue
			}
			rest := max(0, c.USD-c.PublicUSD-covered-above)
			closedForApps += covered + max(expected, rest)
			if expected > 0 && (rest > expected*2 || c.USD-c.PublicUSD < expected/2) {
				refused++
			} else if expected > 0 {
				public = append(public, [3]float64{expected, rest / expected, max(1, c.withoutStrangers()/expected)})
			}
		}
		ordinary := 1.0
		if from > 0 {
			ordinary = to / from
		}
		calibration, weight := ordinary*from, from
		for _, w := range public {
			calibration, weight = calibration+max(w[1], min(ordinary, w[2]))*w[0], weight+w[0]
		}
		if weight > 0 {
			calibration /= weight
		} else {
			calibration = 1
		}
		whole, wholeAbove := bucketsIn(l.traffic, periodStart, periodEnd), bucketsIn(l.trafficAbove, periodStart, periodEnd)
		open := max(0, l.expectedIn(periodStart, periodEnd)-model)*calibration + max(0, whole-traffic)

		same := func(got, want float64, what string) {
			t.Helper()
			if !nearly(got, want) {
				t.Errorf("%s = %v, want %v", what, got, want)
			}
		}
		same(a.Calibration, calibration, "calibration")
		same(a.Expected, open+wholeAbove-over, "expected")
		same(a.Confirmed, closedForApps+parts+over, "confirmed")
		same(a.PublicBilled, parts, "public part of the bills")
		same(a.Traffic, whole, "traffic")
		same(a.TrafficAbove, wholeAbove, "traffic above the budget")
		same(a.TotalForApps, closedForApps+open, "total for the applications")
		if len(a.Discrepancies) != refused {
			t.Errorf("%d discrepancies, want %d", len(a.Discrepancies), refused)
		}

		// The total is never below the bills and what they do not cover.
		if a.Total < bills+a.Expected-1e-9 {
			t.Errorf("the total %v is below the bills %v and the open hours %v", a.Total, bills, a.Expected)
		}
		// The total for the applications is the total less what stops none of
		// them, to the last bit, because that is what is added last.
		if a.Total != a.TotalForApps+(a.PublicBilled+a.TrafficAbove) {
			t.Errorf("total %v is not %v and the parts %v and %v", a.Total, a.TotalForApps, a.PublicBilled, a.TrafficAbove)
		}
		// Traffic is never lost to a part or a bill.
		if a.TotalForApps < a.Traffic-1e-9 {
			t.Errorf("the total for the applications %v is below the traffic %v", a.TotalForApps, a.Traffic)
		}
	})
}

// How far a bill with strangers in it moves the estimate (decision 10). Every
// ledger is compared with the same one before any such bill was entered. It takes
// the estimate below what the others say only as far as the bill without its
// public part says so, and never its own hours below TechnoCore's own count. And
// it says no more than its own hours do: it raises the estimate by at most what
// that amount is above it, spread over every hour that a bill corrects.
func TestABillWithStrangersSaysOnlyWhatItsOwnHoursDo(t *testing.T) {
	checked, raised, softened := 0, 0, 0
	eachPublished(t, func(t *testing.T, _ *rand.Rand, p published) {
		l := p.ledger(t)
		with := l.Accrued()
		ordinary := *l
		var public []Confirmation
		var hours, covered, weight, left float64
		for _, c := range slices.Clone(l.confirmations) {
			model, traffic := l.expectedIn(c.Start, c.End), l.trafficIn(c.Start, c.End).all()
			covered += model
			if model > 0 && !c.outsideClamp(model, traffic) {
				weight += model
				left += c.rest(traffic)
			}
			if c.public(traffic) {
				public = append(public, c)
				hours += model
				ordinary.forget(c)
			}
		}
		without := ordinary.Accrued()
		// What the others say of every hour that a bill corrects, less what the
		// public ones, without their parts, leave of that.
		least := without.Calibration * weight
		for _, c := range public {
			if model := l.expectedIn(c.Start, c.End); model > 0 && !c.outsideClamp(model, l.trafficIn(c.Start, c.End).all()) {
				least -= max(0, without.Calibration*model-max(model, c.withoutStrangers()))
			}
		}
		if with.Calibration*weight < least-1e-9 {
			t.Errorf("bills with strangers in them lower the calibration from %v to %v, and without the public parts they say %v", without.Calibration, with.Calibration, least/weight)
		}
		fell := max(0, without.Calibration-with.Calibration)
		if with.Calibration*weight < left-1e-9 {
			t.Errorf("the calibration %v makes %v of the hours that bills correct, and those bills leave %v for the applications", with.Calibration, with.Calibration*weight, left)
		}
		// The hours they cover were estimated with the calibration, and are now
		// counted at what they metered or were billed at.
		over := max(0, without.Calibration-1)*hours + fell*(l.expectedIn(l.periodStart, l.periodEnd)-covered)
		if with.TotalForApps < without.TotalForApps-over-1e-9 {
			t.Errorf("bills with strangers in them lower what counts for the applications from %v to %v", without.TotalForApps, with.TotalForApps)
		}

		for _, c := range public {
			checked++
			model := l.expectedIn(c.Start, c.End)
			others := *l
			others.forget(c)
			before := others.Accrued().Calibration
			switch by := with.Calibration - before; {
			case by > 1e-9:
				raised++
				if most := (max(model, c.withoutStrangers()) - before*model) / weight; by > most+1e-9 {
					t.Errorf("the bill %+v raises the calibration by %v, and its own hours are worth %v", c, by, most)
				}
			case by < -1e-9:
				softened++
			}
		}
	})
	if checked < 400 || raised < 40 || softened < 40 {
		t.Errorf("only %d public windows were checked, %d raised the calibration and %d softened it", checked, raised, softened)
	}
}

// The example the operator decided this rule on (2026-12-25). An instance is
// installed at 22:00 with a limit of $107. The bill for its first two hours is
// $0.48, about twice what TechnoCore counted. Every later day costs $2.90 as
// counted, and has a few visitors. The month costs about $85, so nothing may be
// stopped, whether the site opens on the first day or the second, and whether
// bills come two, five or ten days late.
func TestOneShortDearDayDoesNotSpeakForTheMonth(t *testing.T) {
	const day, perHour, limit = 24, 2.9 / 24, 107
	for _, opens := range []int{0, 1} {
		for _, late := range []int{2, 5, 10} {
			p := published{uses: []use{{endHour: day, hours: 2, usdPerHour: perHour}}, bills: []bill{{to: day, usd: 0.48}}}
			for d := range 30 {
				if d >= opens {
					p.sent = append(p.sent, sent{at: float64(d*day + 23), usd: 0.05})
				}
				if d > 0 {
					p.uses = append(p.uses, use{endHour: float64((d + 1) * day), hours: day, usdPerHour: perHour})
				}
				if d > 0 && d < 30-late {
					p.bills = append(p.bills, bill{from: float64(d * day), to: float64((d + 1) * day), usd: 2.9 + 0.005})
				}
			}
			a := p.ledger(t).Accrued()
			if a.Calibration <= 1 || a.Calibration > 1.007 {
				t.Errorf("open from day %d, bills %d days late: one dear day of two hours takes the calibration to %v", opens+1, late, a.Calibration)
			}
			if a.TotalForApps < 84.4 || a.TotalForApps > 86.3 {
				t.Errorf("open from day %d, bills %d days late: the month counts $%.2f for the applications", opens+1, late, a.TotalForApps)
			}
			if got := Assess(a.TotalForApps, limit, 0, hourOfPeriod(30*day), periodEnd).Level; got.Acts() {
				t.Errorf("open from day %d, bills %d days late: applications are stopped (%v)", opens+1, late, got)
			}
		}
	}
}

// The same example with a flood in it. The bill for days 2 to 8 holds an amount
// for data that strangers sent, entered as the public part. It is in the total,
// and the applications are counted to the cent as without it.
func TestAFloodDoesNotLetADearDaySpeakForTheMonth(t *testing.T) {
	const day, perHour, limit = 24, 2.9 / 24, 107
	var quiet Accrual
	for i, flood := range []float64{0, 5, 20, 80} {
		p := published{uses: []use{{endHour: day, hours: 2, usdPerHour: perHour}}, bills: []bill{
			{to: day, usd: 0.48}, {from: day, to: 8 * day, usd: 7*2.905 + flood, public: flood}}}
		for d := 1; d < 30; d++ {
			p.uses = append(p.uses, use{endHour: float64((d + 1) * day), hours: day, usdPerHour: perHour})
			p.sent = append(p.sent, sent{at: float64(d*day + 23), usd: 0.05})
		}
		a := p.ledger(t).Accrued()
		if i == 0 {
			quiet = a
		}
		closeTo(t, a.TotalForApps, quiet.TotalForApps, "total for the applications")
		closeTo(t, a.Total, quiet.Total+flood, "total")
		if got := Assess(a.TotalForApps, limit, 0, hourOfPeriod(30*day), periodEnd).Level; got.Acts() {
			t.Errorf("a flood of $%v on the bill stops applications at $%.2f", flood, a.TotalForApps)
		}
	}
}

// A flood on any bill that strangers are in already, and the same amount in its
// public part: nothing that counts for the applications moves.
func TestAFloodOnABillMovesNothingForTheApplications(t *testing.T) {
	checked := 0
	eachPublished(t, func(t *testing.T, r *rand.Rand, p published) {
		l := p.ledger(t)
		for _, c := range slices.Clone(l.confirmations) {
			if !c.public(l.trafficIn(c.Start, c.End).all()) {
				continue
			}
			checked++
			before := l.Accrued()
			flood := r.Float64() * 80
			more := c
			more.USD, more.PublicUSD, more.EnteredAt = c.USD+flood, c.PublicUSD+flood, periodEnd.AddDate(1, 0, 0)
			flooded := p.ledger(t)
			if _, err := flooded.Confirm(more); err != nil {
				t.Fatal(err)
			}
			after := flooded.Accrued()
			closeTo(t, after.TotalForApps, before.TotalForApps, "total for the applications")
			closeTo(t, after.Calibration, before.Calibration, "calibration")
		}
	})
	if checked < 400 {
		t.Errorf("only %d bills were checked", checked)
	}
}

// Raising the part of one bill, with everything else as it was.
//
// In the hours the bill covers, the applications' share never rises and never
// falls by more than the part did. The estimate for the hours no bill covers
// follows the same way down, with three exceptions, and all count more and not
// less: a bill the clamp refused may come back inside it and correct the
// estimate, an ordinary bill becomes one that may no longer lower it, and a
// bill whose part leaves too little of it no longer softens what dearer days
// say.
func TestRaisingAPartNeverRaisesWhatCountsForTheApplications(t *testing.T) {
	var fell, returned, ordinary, refused int
	eachPublished(t, func(t *testing.T, r *rand.Rand, p published) {
		recorded := p.ledger(t).confirmations
		if len(recorded) == 0 {
			return
		}
		c := recorded[r.IntN(len(recorded))]
		c.EnteredAt = periodEnd.AddDate(1, 0, 0)
		less, more := c, c
		less.PublicUSD, more.PublicUSD = r.Float64()*c.USD, c.USD
		if r.IntN(3) == 0 {
			less.PublicUSD = 0
		}
		if r.IntN(2) == 0 {
			more.PublicUSD = less.PublicUSD + r.Float64()*(c.USD-less.PublicUSD)
		}
		by := more.PublicUSD - less.PublicUSD

		accrued := func(c Confirmation) (*Ledger, Accrual) {
			l := p.ledger(t)
			if _, err := l.Confirm(c); err != nil {
				t.Fatal(err)
			}
			return l, l.Accrued()
		}
		l, before := accrued(less)
		_, after := accrued(more)
		expected, traffic := l.expectedIn(c.Start, c.End), l.trafficIn(c.Start, c.End).all()

		wasOrdinary := !less.public(traffic)
		cameBack := less.rest(traffic) > MaxCalibration*expected && more.rest(traffic) <= MaxCalibration*expected
		tooSmall := !less.outsideClamp(expected, traffic) && more.withoutStrangers() < MinCalibration*expected

		// The hours the bills cover: what is not an estimate and not a part.
		closed := func(a Accrual) float64 { return a.TotalForApps - a.Expected }
		fall := closed(before) - closed(after)
		if wasOrdinary && c.USD < expected {
			// An ordinary bill below the model had lowered these hours. With a
			// part in it, it no longer may.
			ordinary++
			if fall > 1e-9 || fall < c.USD-expected-1e-9 {
				t.Errorf("a part of %v in an ordinary bill %+v moves its hours by %v", by, c, -fall)
			}
			return
		}
		if fall < -1e-9 || fall > by+1e-9 {
			t.Errorf("raising the part of %+v by %v takes %v off its hours", c, by, fall)
		}

		switch {
		case cameBack:
			returned++
		case tooSmall:
			refused++
		case wasOrdinary:
			ordinary++
		default:
			fell++
			if after.Calibration > before.Calibration+1e-9 {
				t.Errorf("raising the part of %+v by %v raises the calibration from %v to %v", c, by, before.Calibration, after.Calibration)
			}
			if after.TotalForApps > before.TotalForApps+1e-9 {
				t.Errorf("raising the part of %+v by %v raises what counts for the applications from %v to %v", c, by, before.TotalForApps, after.TotalForApps)
			}
		}
	})
	if fell < 100 || returned < 5 || ordinary < 40 || refused < 40 {
		t.Errorf("the cases were hardly met: %d ordinary falls, %d came back inside the clamp, %d ordinary bills, %d became too small", fell, returned, ordinary, refused)
	}
}

// Entries reach a kernel in the order of a document that several machines
// write, and older ones keep arriving. Only what they say may matter.
func TestTheOrderOfEntriesDoesNotMatter(t *testing.T) {
	eachPublished(t, func(t *testing.T, r *rand.Rand, p published) {
		// Two entries of one window made at the same moment have no order, so
		// the first to arrive stands. Give every entry a moment of its own.
		for i := range p.bills {
			p.bills[i].entered = p.bills[i].entered*100 + i + 1
		}
		want := p.ledger(t).Accrued()
		other := p
		other.bills = append(slices.Clone(p.bills), p.bills...)
		r.Shuffle(len(other.bills), func(i, j int) { other.bills[i], other.bills[j] = other.bills[j], other.bills[i] })
		sameAccrual(t, other.ledger(t).Accrued(), want, "in another order, everything twice")
	})
}

func TestAnyPublishedLedgerSurvivesARestart(t *testing.T) {
	eachPublished(t, func(t *testing.T, _ *rand.Rand, p published) {
		l := p.ledger(t)
		sameAccrual(t, throughJSON(t, l).Accrued(), l.Accrued(), "after a restart")
	})
}

func throughJSON(t *testing.T, l *Ledger) *Ledger {
	t.Helper()
	blob, err := json.Marshal(l.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var s Snapshot
	if err := json.Unmarshal(blob, &s); err != nil {
		t.Fatal(err)
	}
	back, err := Restore(s)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

// sameAccrual compares two accruals. Discrepancies are listed in the order the
// bills came in, which a restart does not keep, so they are compared by window.
func sameAccrual(t *testing.T, got, want Accrual, when string) {
	t.Helper()
	for _, f := range []struct {
		name      string
		got, want float64
	}{
		{"confirmed", got.Confirmed, want.Confirmed},
		{"expected", got.Expected, want.Expected},
		{"total", got.Total, want.Total},
		{"total for the applications", got.TotalForApps, want.TotalForApps},
		{"traffic", got.Traffic, want.Traffic},
		{"traffic above the budget", got.TrafficAbove, want.TrafficAbove},
		{"public part", got.PublicBilled, want.PublicBilled},
		{"calibration", got.Calibration, want.Calibration},
	} {
		if !nearly(f.got, f.want) {
			t.Errorf("%s: %s = %v, want %v", when, f.name, f.got, f.want)
		}
	}
	if got.HasConfirmation != want.HasConfirmation || !got.ConfirmedThrough.Equal(want.ConfirmedThrough) {
		t.Errorf("%s: confirmed %v through %v, want %v through %v", when,
			got.HasConfirmation, got.ConfirmedThrough, want.HasConfirmation, want.ConfirmedThrough)
	}
	byWindow := func(ds []Discrepancy) []Discrepancy {
		ds = slices.Clone(ds)
		slices.SortFunc(ds, func(a, b Discrepancy) int { return a.Confirmation.Start.Compare(b.Confirmation.Start) })
		return ds
	}
	g, w := byWindow(got.Discrepancies), byWindow(want.Discrepancies)
	if len(g) != len(w) {
		t.Errorf("%s: %d discrepancies, want %d", when, len(g), len(w))
		return
	}
	for i := range g {
		if !g[i].Confirmation.sameWindow(w[i].Confirmation) || !g[i].Confirmation.EnteredAt.Equal(w[i].Confirmation.EnteredAt) ||
			g[i].Confirmation.USD != w[i].Confirmation.USD || g[i].Confirmation.PublicUSD != w[i].Confirmation.PublicUSD ||
			!nearly(g[i].Expected, w[i].Expected) || !nearly(g[i].Ratio, w[i].Ratio) || !nearly(g[i].Traffic, w[i].Traffic) {
			t.Errorf("%s: discrepancy %+v, want %+v", when, g[i], w[i])
		}
	}
}
