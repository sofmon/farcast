package cost

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// An instance that publishes nothing has no public traffic, and no public part
// in any bill. ADR 0026 decision 10 must not have moved a cent of it. The
// tests in this file were written before the ledger learned about either, and
// every figure in the table was computed by the code as it was then.

// use is a stretch of metered hours that ends at the given hour of the period.
type use struct {
	endHour, hours, usdPerHour float64
	overhead                   bool
}

// billed is one confirmed window, in hours of the period.
type billed struct{ from, to, usd float64 }

// refusal is a bill the clamp refused.
type refusal struct{ from, expected, ratio float64 }

type unpublishedCase struct {
	name  string
	uses  []use
	bills []billed
	// exact marks a case whose amounts are sums of powers of two. No order of
	// addition rounds them, so they are compared to the last bit.
	exact bool

	confirmed, expected, total, calibration float64
	through                                 float64 // -1 when nothing is confirmed
	refusals                                []refusal
}

func hourOfPeriod(h float64) time.Time {
	return periodStart.Add(time.Duration(h * float64(time.Hour)))
}

// flat is n hours at one rate from the start of the period, metered an hour at
// a time.
func flat(usdPerHour float64, n int) []use {
	out := make([]use, 0, n)
	for i := range n {
		out = append(out, use{endHour: float64(i + 1), hours: 1, usdPerHour: usdPerHour})
	}
	return out
}

func unpublishedCases() []unpublishedCase {
	ten := flat(1, 10)

	// Two system Pods and the load balancer for three days and a half, with a
	// restart gap in the middle, at the rate card's own prices.
	var system []use
	for h := range 86 {
		system = append(system, use{endHour: float64(h + 1), hours: 1, usdPerHour: 0.025, overhead: true})
		if h < 50 || h >= 56 {
			system = append(system, use{endHour: float64(h + 1), hours: 1, usdPerHour: 2 * 0.0050625})
		}
	}
	system = append(system, use{endHour: 56, hours: 6.25, usdPerHour: 2 * 0.0050625})

	return []unpublishedCase{
		{
			name: "nothing at all", exact: true,
			confirmed: 0, expected: 0, total: 0, calibration: 1, through: -1,
		},
		{
			name: "no bill yet", uses: ten, exact: true,
			confirmed: 0, expected: 10, total: 10, calibration: 1, through: -1,
		},
		{
			name: "a bill equal to the model", uses: ten, bills: []billed{{0, 5, 5}}, exact: true,
			confirmed: 5, expected: 5, total: 10, calibration: 1, through: 5,
		},
		{
			name: "a dearer bill inside the clamp", uses: ten, bills: []billed{{0, 4, 6}}, exact: true,
			confirmed: 6, expected: 9, total: 15, calibration: 1.5, through: 4,
		},
		{
			name: "a cheaper bill inside the clamp", uses: ten, bills: []billed{{0, 4, 3}}, exact: true,
			confirmed: 3, expected: 4.5, total: 7.5, calibration: 0.75, through: 4,
		},
		{
			name: "a bill at the upper edge of the clamp", uses: ten, bills: []billed{{0, 4, 8}}, exact: true,
			confirmed: 8, expected: 12, total: 20, calibration: 2, through: 4,
		},
		{
			name: "a bill at the lower edge of the clamp", uses: ten, bills: []billed{{0, 4, 2}}, exact: true,
			confirmed: 2, expected: 3, total: 5, calibration: 0.5, through: 4,
		},
		{
			name: "a bill just above the clamp", uses: ten, bills: []billed{{0, 4, 8.125}}, exact: true,
			confirmed: 8.125, expected: 6, total: 14.125, calibration: 1, through: 4,
			refusals: []refusal{{0, 4, 2.03125}},
		},
		{
			name: "a bill just below the clamp", uses: ten, bills: []billed{{0, 4, 1.875}}, exact: true,
			confirmed: 4, expected: 6, total: 10, calibration: 1, through: 4,
			refusals: []refusal{{0, 4, 0.46875}},
		},
		{
			name: "a bill of nothing for hours that ran", uses: ten, bills: []billed{{0, 5, 0}}, exact: true,
			confirmed: 5, expected: 5, total: 10, calibration: 1, through: 5,
			refusals: []refusal{{0, 5, 0}},
		},
		{
			name: "a bill far above the clamp", uses: ten, bills: []billed{{0, 5, 500}}, exact: true,
			confirmed: 500, expected: 5, total: 505, calibration: 1, through: 5,
			refusals: []refusal{{0, 5, 100}},
		},
		{
			name: "a bill for hours in which nothing was metered", uses: ten, bills: []billed{{20, 24, 3}}, exact: true,
			confirmed: 3, expected: 10, total: 13, calibration: 1, through: 24,
		},
		{
			name: "a bill of nothing for such hours", uses: ten, bills: []billed{{20, 24, 0}}, exact: true,
			confirmed: 0, expected: 10, total: 10, calibration: 1, through: 24,
		},
		{
			name: "two bills that calibrate together", uses: flat(1, 12), bills: []billed{{0, 4, 4}, {4, 8, 6}}, exact: true,
			confirmed: 10, expected: 5, total: 15, calibration: 1.25, through: 8,
		},
		{
			name: "the same two, entered the other way round", uses: flat(1, 12), bills: []billed{{4, 8, 6}, {0, 4, 4}}, exact: true,
			confirmed: 10, expected: 5, total: 15, calibration: 1.25, through: 8,
		},
		{
			name: "one bill that calibrates and two the clamp refuses", uses: flat(2, 20), bills: []billed{{8, 12, 40}, {0, 4, 12}, {4, 8, 1}}, exact: true,
			confirmed: 60, expected: 24, total: 84, calibration: 1.5, through: 12,
			refusals: []refusal{{8, 8, 5}, {4, 8, 0.125}},
		},
		{
			name: "every hour billed", uses: ten, bills: []billed{{0, 5, 7}, {5, 24, 4}}, exact: true,
			confirmed: 11, expected: 0, total: 11, calibration: 1.1, through: 24,
		},
		{
			name: "a window that starts and ends inside an hour", uses: ten, bills: []billed{{0.5, 4.5, 6}}, exact: true,
			confirmed: 6, expected: 9, total: 15, calibration: 1.5, through: 4.5,
		},
		{
			name: "hours that began before the period", uses: []use{{endHour: 3, hours: 8, usdPerHour: 1}}, bills: []billed{{0, 2, 3}}, exact: true,
			confirmed: 3, expected: 1.5, total: 4.5, calibration: 1.5, through: 2,
		},
		{
			name: "overhead beside an application", uses: append(flat(0.5, 8), use{endHour: 8, hours: 8, usdPerHour: 0.25, overhead: true}), bills: []billed{{0, 4, 4.5}}, exact: true,
			confirmed: 4.5, expected: 4.5, total: 9, calibration: 1.5, through: 4,
		},
		{
			name: "a real instance with no bill", uses: system,
			confirmed: 0, expected: 3.023281249999997, total: 3.023281249999997, calibration: 1, through: -1,
		},
		{
			name: "a real instance with a bill for each day", uses: system, bills: []billed{{0, 24, 1.53}, {24, 48, 1.61}, {48, 72, 1.49}},
			confirmed: 4.63, expected: 0.8993776000197464, total: 5.529377600019746, calibration: 1.8289325877371654, through: 72,
		},
		{
			name: "a real instance with one day that cost far more", uses: system, bills: []billed{{0, 24, 1.53}, {24, 48, 9.99}},
			confirmed: 11.52, expected: 2.4270940836298895, total: 13.947094083629889, calibration: 1.8149466192170822, through: 48,
			refusals: []refusal{{24, 0.8429999999999999, 11.850533807829184}},
		},
		{
			name: "a real instance with one day far too cheap", uses: system, bills: []billed{{24, 48, 0.12}, {0, 24, 0.71}},
			confirmed: 1.553, expected: 1.1262985616844585, total: 2.6792985616844582, calibration: 0.8422301304863583, through: 48,
			refusals: []refusal{{24, 0.8429999999999999, 0.1423487544483986}},
		},
	}
}

func (c unpublishedCase) ledger(t *testing.T) *Ledger {
	t.Helper()
	l := newLedger(t)
	for _, u := range c.uses {
		d := time.Duration(u.hours * float64(time.Hour))
		if u.overhead {
			l.AccrueOverhead(hourOfPeriod(u.endHour), "carrier", u.usdPerHour, d)
		} else {
			l.Accrue(hourOfPeriod(u.endHour), "web", u.usdPerHour, d)
		}
	}
	for _, b := range c.bills {
		if _, err := l.Confirm(Confirmation{Start: hourOfPeriod(b.from), End: hourOfPeriod(b.to), USD: b.usd}); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// Every figure is what the ledger said before ADR 0026.
func TestNothingMovedForAnInstanceThatPublishesNothing(t *testing.T) {
	for _, c := range unpublishedCases() {
		t.Run(c.name, func(t *testing.T) {
			a := c.ledger(t).Accrued()
			same := func(got, want float64, what string) {
				t.Helper()
				if c.exact && got != want || !nearly(got, want) {
					t.Errorf("%s = %v, was %v", what, got, want)
				}
			}
			same(a.Confirmed, c.confirmed, "confirmed")
			same(a.Expected, c.expected, "expected")
			same(a.Total, c.total, "total")
			same(a.Calibration, c.calibration, "calibration")

			through := -1.0
			if !a.ConfirmedThrough.IsZero() {
				through = a.ConfirmedThrough.Sub(periodStart).Hours()
			}
			same(through, c.through, "confirmed through")
			if a.HasConfirmation != (len(c.bills) > 0) {
				t.Errorf("HasConfirmation = %v with %d bills", a.HasConfirmation, len(c.bills))
			}
			if len(a.Discrepancies) != len(c.refusals) {
				t.Fatalf("%d refused bills, were %d", len(a.Discrepancies), len(c.refusals))
			}
			for i, want := range c.refusals {
				d := a.Discrepancies[i]
				same(d.Confirmation.Start.Sub(periodStart).Hours(), want.from, "start of a refused bill")
				same(d.Expected, want.expected, "expected of a refused bill")
				same(d.Ratio, want.ratio, "ratio of a refused bill")
			}
		})
	}
}

// What is written and what is said must not have moved either: the checkpoint,
// the confirmations document (which holds the same type) and the sentence an
// operator reads about a refused bill.
func TestTheWordsAndTheStoredFormDidNotMove(t *testing.T) {
	var l *Ledger
	for _, c := range unpublishedCases() {
		if c.name == "one bill that calibrates and two the clamp refuses" {
			l = c.ledger(t)
		}
	}
	blob, err := json.Marshal(l.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	const stored = `{"version":1,"period_start":"2026-09-01T00:00:00Z","period_end":"2026-10-01T00:00:00Z",` +
		`"hourly":{"496728":2,"496729":2,"496730":2,"496731":2,"496732":2,"496733":2,"496734":2,"496735":2,"496736":2,"496737":2,` +
		`"496738":2,"496739":2,"496740":2,"496741":2,"496742":2,"496743":2,"496744":2,"496745":2,"496746":2,"496747":2},` +
		`"apps":{"web":40},"confirmations":[` +
		`{"Start":"2026-09-01T00:00:00Z","End":"2026-09-01T04:00:00Z","USD":12,"AsOf":"0001-01-01T00:00:00Z"},` +
		`{"Start":"2026-09-01T04:00:00Z","End":"2026-09-01T08:00:00Z","USD":1,"AsOf":"0001-01-01T00:00:00Z"},` +
		`{"Start":"2026-09-01T08:00:00Z","End":"2026-09-01T12:00:00Z","USD":40,"AsOf":"0001-01-01T00:00:00Z"}]}`
	if string(blob) != stored {
		t.Errorf("the checkpoint's ledger reads\n%s\nand was\n%s", blob, stored)
	}

	said := []string{
		"provider reported $40.00 for 2026-09-01T08:00:00Z–2026-09-01T12:00:00Z where the model expected $8.00 (ratio 5.00, outside [0.50, 2.00])",
		"provider reported $1.00 for 2026-09-01T04:00:00Z–2026-09-01T08:00:00Z where the model expected $8.00 (ratio 0.12, outside [0.50, 2.00])",
	}
	for i, d := range l.Accrued().Discrepancies {
		if d.String() != said[i] {
			t.Errorf("a refused bill reads\n%s\nand read\n%s", d, said[i])
		}
	}
}

// The table shows chosen ledgers. This compares any ledger with the arithmetic
// itself, copied from the code before ADR 0026.
func TestARandomUnpublishedLedgerAgreesWithTheOldArithmetic(t *testing.T) {
	for seed := range uint64(1000) {
		r := rand.New(rand.NewPCG(seed, 1))
		l := newLedger(t)
		for range r.IntN(40) {
			at, d := hourOfPeriod(r.Float64()*200), time.Duration(r.Float64()*float64(9*time.Hour))
			if r.IntN(4) == 0 {
				l.AccrueOverhead(at, "carrier", r.Float64(), d)
			} else {
				l.Accrue(at, "web", r.Float64()*2, d)
			}
		}
		for from := 0.0; from < 200; {
			to := from + 1 + r.Float64()*40
			if r.IntN(3) > 0 {
				expected := l.expectedIn(hourOfPeriod(from), hourOfPeriod(to))
				if _, err := l.Confirm(Confirmation{Start: hourOfPeriod(from), End: hourOfPeriod(to), USD: expected * r.Float64() * 3}); err != nil {
					t.Fatal(err)
				}
			}
			from = to
		}
		got, was := l.Accrued(), accruedBeforeADR0026(l)
		if !nearly(got.Confirmed, was.Confirmed) || !nearly(got.Expected, was.Expected) ||
			!nearly(got.Total, was.Total) || !nearly(got.Calibration, was.Calibration) ||
			got.HasConfirmation != was.HasConfirmation || got.ConfirmedThrough != was.ConfirmedThrough ||
			len(got.Discrepancies) != len(was.Discrepancies) {
			t.Fatalf("seed %d: the ledger says\n%+v\nand said\n%+v", seed, got, was)
		}
	}
}

// accruedBeforeADR0026 is Ledger.Accrued as it was, line for line without its
// comments. It is never to be brought up to date.
func accruedBeforeADR0026(l *Ledger) Accrual {
	a := Accrual{Calibration: 1}

	var confirmedTotal, expectedInConfirmed float64
	var calibratedFrom, calibratedTo float64
	for _, c := range l.confirmations {
		expected := l.expectedIn(c.Start, c.End)
		amount := c.USD
		if expected > 0 {
			if ratio := c.USD / expected; ratio < MinCalibration || ratio > MaxCalibration {
				amount = math.Max(c.USD, expected)
			} else {
				calibratedFrom += expected
				calibratedTo += c.USD
			}
		}

		confirmedTotal += amount
		expectedInConfirmed += expected
		if c.End.After(a.ConfirmedThrough) {
			a.ConfirmedThrough = c.End
		}
	}

	if calibratedFrom > 0 {
		a.Calibration = calibratedTo / calibratedFrom
	}

	rawExpected := l.expectedIn(l.periodStart, l.periodEnd) - expectedInConfirmed
	if rawExpected < 0 {
		rawExpected = 0
	}

	a.HasConfirmation = len(l.confirmations) > 0
	a.Confirmed = confirmedTotal
	a.Expected = rawExpected * a.Calibration
	a.Total = a.Confirmed + a.Expected
	a.Discrepancies = append([]Discrepancy(nil), l.discrepancies...)
	return a
}

// nearly is equality up to rounding. The ledger adds its hours in no fixed
// order, so the last bits of a sum are not the same twice.
func nearly(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(1, math.Abs(a), math.Abs(b))
}
