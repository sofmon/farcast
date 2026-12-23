package cost

import (
	"math"
	"testing"
	"time"
)

func within(t *testing.T, got, want, by float64, what string) {
	t.Helper()
	if math.Abs(got-want) > by {
		t.Errorf("%s = %.6f, want %.6f", what, got, want)
	}
}

// A charge lands at once and in the period it was made in, even in its first
// minutes: spread over the time it stands for, part would fall before it.
func TestAChargeLandsWholeInThePeriodItWasMadeIn(t *testing.T) {
	l := newLedger(t)
	from, _ := l.Period()
	l.Charge(from.Add(time.Minute), "farcast-system/gpu", 0.11)
	l.Charge(from.Add(time.Minute), "farcast-system/gpu", 0)
	l.Charge(from.Add(time.Minute), "farcast-system/gpu", -1)
	within(t, l.Accrued().Total, 0.11, 1e-9, "total")
	within(t, l.ByApp()["farcast-system/gpu"], 0.11, 1e-9, "the application's share")
	if l.Windows() != 0 {
		t.Error("a charge is not a window until it is noted as one")
	}
	l.NoteWindow(0.11)
	within(t, l.Accrued().Total, 0.11, 1e-9, "the total after noting it")
	back, err := Restore(l.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	within(t, back.Windows(), 0.11, 1e-9, "after a restart")
	bad := l.Snapshot()
	bad.Windows = -1
	if _, err := Restore(bad); err == nil {
		t.Error("a negative figure was restored")
	}
}

// Standing and Uncounted answer one question together: what will the total be
// at the end of the period, with a charge in it that the meter cannot see?
// Each case accrues a month in which the bill really was the model plus the
// charge.
func TestUncountedIsWhatTheTotalIsStillMissing(t *testing.T) {
	const model, fee = 0.10, 0.05 // per hour
	month := func() (l *Ledger, from, end time.Time) {
		l = newLedger(t)
		from, end = l.Period()
		return l, from, end
	}
	accrue := func(l *Ledger, from time.Time, days int) time.Time {
		now := from
		for range days * 24 {
			now = now.Add(time.Hour)
			l.Accrue(now, "a", model, time.Hour)
		}
		return now
	}

	l, from, end := month()
	total := end.Sub(from).Hours()
	within(t, l.Uncounted(fee, from), 0, 0, "at the start: nothing yet")
	within(t, l.Standing(model, fee), model+fee, 1e-9, "an hour to come")
	now := accrue(l, from, 10)
	within(t, l.Uncounted(fee, now), fee*240, 1e-9, "ten days in with no bill")

	// A bill for the first five days holds their fee, and the calibration taken
	// from it has put the next five days' into the estimate.
	bill := func(l *Ledger, from time.Time, days int) {
		h := float64(days * 24)
		if _, err := l.Confirm(Confirmation{Start: from, End: from.AddDate(0, 0, days), USD: (model + fee) * h}); err != nil {
			t.Fatal(err)
		}
	}
	bill(l, from, 5)
	within(t, l.Uncounted(fee, now), 0, 1e-6, "once billed")
	within(t, l.Standing(model, fee), model+fee, 1e-6, "an hour to come, with the fee in the calibration")
	within(t, l.Accrued().Total, (model+fee)*240, 1e-6, "test setup: the total holds ten days of the fee")

	// The property: the total, plus the hours to come, plus what is uncounted,
	// is the bill the month will end with.
	within(t, l.Accrued().Total+l.Standing(model, fee)*(total-240)+l.Uncounted(fee, now), (model+fee)*total, 1e-6, "the month")

	// A provider that reports far too little corrects nothing: the total kept
	// the model's figure, and the fee is still missing from it.
	low, from, _ := month()
	now = accrue(low, from, 10)
	if d, err := low.Confirm(Confirmation{Start: from, End: from.AddDate(0, 0, 5), USD: 0.01}); err != nil || d == nil {
		t.Fatalf("test setup: the clamp accepted it (%v, %v)", d, err)
	}
	within(t, low.Uncounted(fee, now), fee*240, 1e-9, "after a bill the clamp refused")

	// A bill that is dearer than the model and the fee together. The total
	// grows by that from here on, whatever makes it so.
	high, from, end := month()
	now = accrue(high, from, 10)
	if _, err := high.Confirm(Confirmation{Start: from, End: from.AddDate(0, 0, 5), USD: 1.9 * model * 120}); err != nil {
		t.Fatal(err)
	}
	within(t, high.Uncounted(fee, now), 0, 1e-9, "a calibration larger than the fee")
	within(t, high.Uncounted(0, now), 0, 0, "no charge")
	before := high.Accrued().Total
	accrue(high, now, 1)
	within(t, high.Standing(model, fee)*24, high.Accrued().Total-before, 1e-9, "a day of it")
	// And one that is cheaper takes nothing off.
	cheap, from, _ := month()
	accrue(cheap, from, 10)
	if _, err := cheap.Confirm(Confirmation{Start: from, End: from.AddDate(0, 0, 5), USD: 0.6 * model * 120}); err != nil {
		t.Fatal(err)
	}
	within(t, cheap.Standing(model, fee), model+fee, 1e-9, "after a cheaper bill")
	within(t, cheap.Standing(-0.01, 0), 0, 0, "a rate that rounding took below nothing")
	// Past the end nothing is added.
	within(t, high.Uncounted(fee, end.Add(time.Hour)), high.Uncounted(fee, end), 1e-9, "after the period")
}
