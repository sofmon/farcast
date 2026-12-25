package cost

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"
)

// Money that strangers cause. An instance that publishes an application has
// two kinds of it, and [ADR 0026] decision 10 keeps them apart:
//
//   - traffic is what the public side sends. The kernel counts it, dearer than
//     Google bills it. As far as the month's budget for public traffic covers
//     it, it is part of every total. What is above that budget is in the total,
//     and it stops no application.
//   - the public part of a bill is what strangers sent to the public address.
//     Nothing in the instance can count or stop that. It is in the total, and
//     it stops no application either.
//
// So what strangers can add to the figure that stops the operator's own
// applications has an end that the operator chose: the budget. The two parts of
// the traffic are kept apart from the start and never worked out from their
// sum, because a number large enough would round everything beside it away.
//
// Neither kind says anything about what Pods cost, so neither may correct the model
// of Pods. An instance that publishes nothing has none of either, and its
// arithmetic is ledger.go's alone.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md

var (
	ErrPublicNegative  = errors.New("cost: the part of the bill for data sent to the public address is negative")
	ErrPublicAboveBill = errors.New("cost: the part of the bill for data sent to the public address is larger than the bill")
)

// AccrueTraffic records what the public side sent since the last look, already
// in dollars: what the month's budget for public traffic still covered, and
// what was above it. The budget is the caller's, and a later change of it moves
// nothing that was recorded before.
//
// It lands whole in the hour that holds now. The bytes are a difference between
// two counts and nothing says when in between they were sent, and spreading
// them back could put some into a period that has already closed.
func (l *Ledger) AccrueTraffic(now time.Time, covered, above float64) {
	if covered > 0 {
		l.traffic[hourKey(now)] += covered
	}
	if above > 0 {
		l.trafficAbove[hourKey(now)] += above
	}
}

// countedTraffic is public traffic in dollars, in its two parts.
type countedTraffic struct {
	covered float64 // by the month's budget, at the time
	above   float64
}

func (t countedTraffic) all() float64 { return t.covered + t.above }

// trafficIn is the counted traffic of the half-open window [start, end), cut
// into hours exactly as expectedIn cuts the model.
func (l *Ledger) trafficIn(start, end time.Time) countedTraffic {
	return countedTraffic{bucketsIn(l.traffic, start, end), bucketsIn(l.trafficAbove, start, end)}
}

// checkPublic refuses a public part that cannot be one. Written so that a part
// that is not a number is refused too: it would make every total not a number,
// and no such total ever reaches a limit.
func (c Confirmation) checkPublic() error {
	switch {
	case c.PublicUSD < 0:
		return ErrPublicNegative
	case c.PublicUSD <= c.USD:
		return nil
	}
	return ErrPublicAboveBill
}

// rest is what the bill says everything but strangers cost: all of the counted
// traffic comes off, whatever budget it was in. Traffic is counted high, so it
// can be more than the bill holds, and the rest is then nothing and never a
// credit.
func (c Confirmation) rest(traffic float64) float64 {
	return max(0, c.USD-c.PublicUSD-traffic)
}

// withoutStrangers is the bill without the part for data strangers sent. The
// counted traffic stays in: traffic counted high explains a small rest, and it
// does not explain a bill that is too small before anything is taken off it.
// That is a mistyped bill or a mistyped part, and the operator has to hear it.
func (c Confirmation) withoutStrangers() float64 { return c.USD - c.PublicUSD }

// public reports whether strangers are in the window at all.
func (c Confirmation) public(traffic float64) bool { return traffic > 0 || c.PublicUSD > 0 }

func (c Confirmation) sameWindow(o Confirmation) bool {
	return c.Start.Equal(o.Start) && c.End.Equal(o.End)
}

// corrects reports whether c replaces o: the same window, entered later. An
// entry another machine still sends is the older one and corrects nothing,
// in whatever order the two arrive.
func (c Confirmation) corrects(o Confirmation) bool {
	return c.sameWindow(o) && c.EnteredAt.After(o.EnteredAt)
}

// forget removes a recorded window, with what the clamp said of it.
func (l *Ledger) forget(c Confirmation) {
	var confirmations []Confirmation
	for _, o := range l.confirmations {
		if !c.sameWindow(o) {
			confirmations = append(confirmations, o)
		}
	}
	var discrepancies []Discrepancy
	for _, d := range l.discrepancies {
		if !c.sameWindow(d.Confirmation) {
			discrepancies = append(discrepancies, d)
		}
	}
	l.confirmations, l.discrepancies = confirmations, discrepancies
}

// publicWindows is what Accrued learns from the confirmed windows that hold
// traffic or a public part.
type publicWindows struct {
	parts   float64
	traffic countedTraffic
	raising []raisingWindow
}

// raisingWindow is one whose bill, without its strangers, is above the model.
type raisingWindow struct{ expected, rest float64 }

func (w raisingWindow) ratio() float64 { return w.rest / w.expected }

// add takes in one window and returns what it counts for the applications: the
// traffic that the budget covered, and the larger of the model and the rest of
// the bill.
//
// The public part and the traffic above the budget are added to the total
// alone. With them a window is never below its bill, and never below what this
// instance metered itself, however large a part somebody enters.
//
// A rest below the model says nothing: traffic counted high is expected to
// leave too little. One above the clamp counts and corrects nothing, as for
// any other bill.
func (p *publicWindows) add(c Confirmation, expected float64, traffic countedTraffic) float64 {
	p.parts += c.PublicUSD
	p.traffic.covered += traffic.covered
	p.traffic.above += traffic.above
	rest := c.rest(traffic.all())
	if w := (raisingWindow{expected, rest}); expected > 0 && rest > expected && w.ratio() <= MaxCalibration {
		p.raising = append(p.raising, w)
	}
	return traffic.covered + max(expected, rest)
}

// raise lets these windows into the calibration, which is the bills over the
// model for every window that calibrates.
//
// Each may raise it and none may lower it. An average alone would not do that:
// beside bills at 1.6 times the model, a window whose part was entered a
// little too large could come out at 1.1, pull the average down, and so hide
// more than itself in every hour that no bill covers yet. So the windows join
// from the highest down, and only while the next one is above what the others
// already say.
func (p *publicWindows) raise(from, to float64) (float64, float64) {
	sort.Slice(p.raising, func(i, j int) bool { return p.raising[i].ratio() > p.raising[j].ratio() })
	for _, w := range p.raising {
		calibration := 1.0
		if from > 0 {
			calibration = to / from
		}
		if w.ratio() <= calibration {
			break
		}
		from += w.expected
		to += w.rest
	}
	return from, to
}

// addPublic completes an accrual that so far holds no public part, and none of
// the traffic outside the confirmed windows.
//
// The total for the applications is finished first, and everything that stops
// none of them is added to it last. Taking that off the total again would lose
// all the rest in the rounding beside an amount large enough, and one mistyped
// bill or one absurd count would switch the guard off.
func (l *Ledger) addPublic(a *Accrual, p publicWindows) {
	traffic := l.trafficIn(l.periodStart, l.periodEnd)
	a.Traffic, a.TrafficAbove, a.PublicBilled = traffic.covered, traffic.above, p.parts
	a.TotalForApps = a.Total
	if traffic.all() <= 0 && a.PublicBilled <= 0 {
		return
	}
	// No calibration: a bill for Pods has nothing to say about bytes.
	a.Expected += max(0, traffic.covered-p.traffic.covered)
	a.TotalForApps = a.Confirmed + a.Expected

	a.Confirmed += a.PublicBilled + p.traffic.above
	a.Expected += max(0, traffic.above-p.traffic.above)
	a.Total = a.TotalForApps + (a.PublicBilled + a.TrafficAbove)
}

// describe is String for a window with strangers in it: their share of the
// bill is named, because the ratio is only about the rest.
func (d Discrepancy) describe() string {
	if left := d.Confirmation.withoutStrangers(); left < MinCalibration*d.Expected {
		return fmt.Sprintf("provider reported $%.2f for %s–%s; without $%.2f for data sent to the public address that is $%.2f, where the model expected $%.2f for everything but strangers",
			d.Confirmation.USD, d.Confirmation.Start.Format(time.RFC3339), d.Confirmation.End.Format(time.RFC3339),
			d.Confirmation.PublicUSD, left, d.Expected)
	}
	return fmt.Sprintf("provider reported $%.2f for %s–%s; without $%.2f for data sent to the public address and $%.2f for counted public traffic that is $%.2f, where the model expected $%.2f (ratio %.2f, above %.2f)",
		d.Confirmation.USD, d.Confirmation.Start.Format(time.RFC3339), d.Confirmation.End.Format(time.RFC3339),
		d.Confirmation.PublicUSD, d.Traffic, d.Confirmation.rest(d.Traffic), d.Expected, d.Ratio, MaxCalibration)
}

// holdsPublic reports whether a build that knows nothing of strangers would
// misread s.
func (s Snapshot) holdsPublic() bool {
	return len(s.Traffic) > 0 || len(s.TrafficAbove) > 0 || slices.ContainsFunc(s.Confirmations, func(c Confirmation) bool { return c.PublicUSD > 0 })
}

// trafficSnapshot is one part of the traffic in the form Snapshot keeps hours
// in, nil when there is none, so an instance that publishes nothing writes what
// it always wrote.
func trafficSnapshot(hours map[int64]float64) map[string]float64 {
	if len(hours) == 0 {
		return nil
	}
	out := make(map[string]float64, len(hours))
	for h, v := range hours {
		out[strconv.FormatInt(h, 10)] = v
	}
	return out
}

func restoreTraffic(into map[int64]float64, hours map[string]float64) error {
	for k, v := range hours {
		h, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			return fmt.Errorf("cost: restore: bad hour key %q in the public traffic: %w", k, err)
		}
		if v < 0 {
			return fmt.Errorf("cost: restore: negative public traffic %.4f in hour %s", v, k)
		}
		into[h] = v
	}
	return nil
}
