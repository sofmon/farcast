package kernel

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/technocore/pricing"
)

// PublicVersion is the version of [ADR 0026] decision 10's rules this kernel
// keeps. Every checkpoint says it, also on an instance that publishes nothing:
// `farcast publish` refuses an instance whose kernel says none, because such a
// kernel would never stop the visitors' entrance.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
const PublicVersion = 1

const (
	// maxSendBytesPerSecond is 7 Gbps, about what one machine can send at
	// Google (ADR 0026, *What the research found*, 1). It is the most that is
	// ever believed of the separate meter's count.
	maxSendBytesPerSecond = 7_000_000_000 / 8
	// leastBelieved is the shortest time that bound is worked out for: two
	// answers can come seconds apart.
	leastBelieved = time.Minute

	// meterTolerance and one part in meterShare of what its leases explain is how
	// much more than those leases one Pod may send in a day (ADR 0026 decision
	// 10). What the machine answers by itself is in the meter's count and in no
	// lease, and some of it grows with the traffic: the acknowledgements to the
	// doors alone are about 2 to 3%. Both numbers are first guesses.
	meterTolerance = 1 << 30
	meterShare     = 10

	// mostPerLease is more than any one lease allows: ten minutes at the highest
	// speed.
	mostPerLease = lease.MaxSpeedMbps * 1_000_000 / 8 * 600

	// goneKept is how long the book of a Pod that is gone stays, for a Pod that
	// was only thought to be gone. Its bytes would otherwise be charged again.
	goneKept    = time.Hour
	maxGoneKept = 32
)

// PublicLedger is what the kernel knows of the public side: the budget month,
// the day, and a book for each Pod of the visitors' entrance.
//
// It is apart from the cost ledger, because a budget month is not the ledger's
// period: that may be a day, and a new one must not refill the budget. It holds
// no hostname.
type PublicLedger struct {
	// Published says that the route record held a route when it was last read.
	Published bool  `json:"published,omitempty"`
	Revision  int64 `json:"revision,omitempty"`
	// PublishedSince is the day of the first `farcast publish add`, as the record
	// says it. When the record is lost, the new one takes it from here, because a
	// bill for that day or a later one needs a second amount.
	PublishedSince string `json:"published_since,omitempty"`
	// BudgetUSD is the amount for a month, and Raised the number beside it, both
	// as last read. A higher Raised is the operator asking to open the site.
	BudgetUSD float64 `json:"month_budget,omitempty"`
	Raised    int64   `json:"raised,omitempty"`

	// State is a lease.State, or empty while nothing is published. A closed
	// site stays closed when the month turns.
	State  lease.State `json:"state,omitempty"`
	Reason string      `json:"reason,omitempty"` // why it is closed, a StopReason…
	Since  time.Time   `json:"since,omitzero"`
	// After a stop because of the meter: what one Pod sent, as its meter or its
	// entrance says, and what its leases allowed.
	StopSent    uint64 `json:"stop_sent_bytes,omitempty"`
	StopAllowed uint64 `json:"stop_allowed_bytes,omitempty"`
	// Stopped are the public workloads this kernel has stopped since the site
	// closed, as "<namespace>/<name>". One that runs again was started by
	// somebody: see leftAlone.
	Stopped []string `json:"stopped,omitempty"`

	// MonthUSD is everything that was charged to the month, and MonthOver the
	// part of it that the budget of that moment did not cover.
	Month      string  `json:"month"` // 2026-12, UTC
	MonthBytes uint64  `json:"month_bytes,omitempty"`
	MonthUSD   float64 `json:"month_spent,omitempty"`
	MonthOver  float64 `json:"month_over,omitempty"`
	Day        string  `json:"day"` // 2026-12-24, UTC
	DayUSD     float64 `json:"day_spent,omitempty"`
	// SilentSeconds add up while a Pod runs and its meter does not answer, over
	// all Pods of the day.
	SilentSeconds float64 `json:"silent_seconds,omitempty"`

	Pods []*PublicPod `json:"pods,omitempty"` // by UID
}

// A checkpoint whose public side no kernel wrote. Like a cost ledger that cannot
// be read it is a failure: from zero, the budget would be full again.
var (
	errPublicLedger = errors.New("kernel: the stored budget of the public side has a negative amount")
	errPublicBooks  = errors.New("kernel: the stored budget of the public side has a book that belongs to no Pod")
)

func (g *PublicLedger) check() error {
	switch {
	case g == nil:
		return nil
	case g.MonthUSD < 0, g.MonthOver < 0, g.DayUSD < 0, g.SilentSeconds < 0:
		return errPublicLedger
	case slices.ContainsFunc(g.Pods, func(p *PublicPod) bool { return p == nil || p.UID == "" }):
		return errPublicBooks
	}
	return nil
}

func (g *PublicLedger) closed() bool { return g != nil && g.State == lease.Closed }

// roll starts a new day and a new month at midnight UTC, and reports that the
// stored day was still to come.
//
// A clock that is less than a day behind changes nothing. When the stored day is
// further ahead than that, one of the two clocks was wrong, and nobody here can
// tell which. The book then takes this clock's day and month and keeps every
// amount: nothing is refilled, and the next midnight turns as it should.
//
// This does not prevent everything. One look with a clock that is ahead begins
// the next day, and perhaps the next month, before its time, and the first look
// after a clock that was more than a day behind begins today again. Each fills
// the budget once.
func (g *PublicLedger) roll(now time.Time) (ahead bool) {
	const monthOnly = "2006-01"
	now = now.UTC()
	month, day := now.Format(monthOnly), now.Format(time.DateOnly)
	if tomorrow := now.AddDate(0, 0, 1); g.Day > tomorrow.Format(time.DateOnly) || g.Month > tomorrow.Format(monthOnly) {
		g.Month, g.Day = month, day
		return true
	}
	if month > g.Month {
		g.Month, g.MonthBytes, g.MonthUSD, g.MonthOver = month, 0, 0, 0
	}
	if day > g.Day {
		g.Day, g.DayUSD, g.SilentSeconds = day, 0, 0
		for _, p := range g.Pods {
			p.turn()
		}
	}
	return false
}

// spending is public traffic in dollars: what the month's budget still covered,
// and what was above it. Only the first counts toward stopping an application
// (ADR 0026 decision 10), so the two are never added up on the way to the cost
// ledger.
type spending struct{ covered, above float64 }

func (s *spending) add(o spending) { s.covered, s.above = s.covered+o.covered, s.above+o.above }

// charge brings what p was charged up to total, and returns the dollars that
// adds. Charged only ever goes up, so nothing is charged twice, whatever is
// learned later and in whatever order.
func (g *PublicLedger) charge(p *PublicPod, total uint64) (s spending) {
	bytes := less(total, p.Charged)
	if bytes == 0 {
		return s
	}
	p.Charged = total
	usd := pricing.TrafficUSD(bytes)
	s.covered = usd
	if left := max(0, g.BudgetUSD-g.MonthUSD); usd > left {
		s = spending{covered: left, above: usd - left}
	}
	g.MonthBytes = plus(g.MonthBytes, bytes)
	g.MonthUSD += usd
	g.MonthOver += s.above
	g.DayUSD += usd
	return s
}

// dayLeft and monthLeft are what may still be spent, in bytes. A day may use a
// tenth of the month's budget.
func (g *PublicLedger) dayLeft() uint64   { return bytesFor(g.BudgetUSD/10 - g.DayUSD) }
func (g *PublicLedger) monthLeft() uint64 { return bytesFor(g.BudgetUSD - g.MonthUSD) }

// bytesFor is what usd buys, rounded down.
func bytesFor(usd float64) uint64 {
	if usd <= 0 {
		return 0
	}
	return uint64(usd / pricing.TrafficUSD(1<<30) * (1 << 30))
}

// UsedUSD is what a budget has to cover at now before there is anything left to
// send: what the month and the day were charged, what the Pods may have sent and
// nobody has charged yet, and the smallest lease that TechnoCore gives. A site
// opens on a budget above month, and rests until midnight UTC when a tenth of
// the budget is not above day.
//
// `farcast publish` asks this before it writes a budget, because a budget that
// is used up already opens nothing.
func (g *PublicLedger) UsedUSD(now time.Time) (month, day float64) {
	least := uint64(leastAllowance)
	if g == nil {
		return pricing.TrafficUSD(least), pricing.TrafficUSD(least)
	}
	for _, p := range g.Pods {
		least = plus(least, p.owed())
	}
	month, day = pricing.TrafficUSD(least), pricing.TrafficUSD(least)
	now = now.UTC()
	if now.Format("2006-01") <= g.Month {
		month += g.MonthUSD
	}
	if now.Format(time.DateOnly) <= g.Day {
		day += g.DayUSD
	}
	return month, day
}

// unspentUSD is what the public side may still spend this month. The rest of the
// instance must not count on it.
func (g *PublicLedger) unspentUSD() float64 {
	if g == nil || !g.Published {
		return 0
	}
	return max(0, g.BudgetUSD-g.MonthUSD)
}

// set moves the site to another state and reports whether that changed anything.
func (g *PublicLedger) set(state lease.State, reason string, now time.Time) bool {
	if g.State == state && g.Reason == reason {
		return false
	}
	if g.State != state {
		// What was stopped before belongs to a state that is over.
		g.Stopped = nil
	}
	g.State, g.Reason, g.Since = state, reason, now
	g.StopSent, g.StopAllowed = 0, 0
	return true
}

// reopen forgets why the site was closed, because the operator decided. What the
// Pods sent stays charged. What they sent beyond their leases is no reason to
// close again: only what comes on top of it is.
func (g *PublicLedger) reopen(now time.Time) {
	g.set(lease.Open, "", now)
	g.SilentSeconds = 0
	for _, p := range g.Pods {
		p.excuse()
		p.Forgiven = true
	}
}

func (g *PublicLedger) pod(uid string) *PublicPod {
	for _, p := range g.Pods {
		if p.UID == uid {
			return p
		}
	}
	return nil
}

// PublicPod is the kernel's book for one Pod of the visitors' entrance: what its
// two counters said, and what TechnoCore allowed it.
//
// An entrance's count begins at zero with every start of its program (Boot), and
// an allowance is a total since then. So everything about the current start is in
// the entrance's own numbers, and what earlier starts of the same Pod used is
// added up beside it.
//
// Sums and differences here stop at the ends of a uint64 and never wrap round:
// the numbers come from a program that strangers write to.
type PublicPod struct {
	UID string `json:"uid"`

	Boot lease.Boot `json:"boot,omitzero"`
	Said PublicSaid `json:"said,omitzero"`
	// FirstNumber is the grant number Boot reported when TechnoCore first saw
	// it: 0, or that of a grant this book does not know. Any higher one is a
	// grant from this book.
	FirstNumber uint64 `json:"first_number,omitempty"`
	// Base is what Boot had taken before the first grant from this book, and
	// Taken the last count that is believed. Before is what the Pod's earlier
	// starts used of their leases.
	Base   uint64 `json:"base,omitempty"`
	Taken  uint64 `json:"taken,omitempty"`
	Before uint64 `json:"taken_before,omitempty"`

	// Meter is the separate meter's last count as it came, Sent the sum of what
	// was believed of it, and the other three when that was: the time, the start
	// of the entrance, and how much of what the entrance had taken is in it.
	Meter      uint64     `json:"meter,omitempty"`
	Sent       uint64     `json:"sent,omitempty"`
	MeterAt    time.Time  `json:"meter_at,omitzero"`
	MeterBoot  lease.Boot `json:"meter_boot,omitzero"`
	MeterTaken uint64     `json:"meter_taken,omitempty"`

	// The last grant, written down before it was sent: its number, the total it
	// allows, how many of those bytes were new, its speed, and when.
	Number  uint64    `json:"grant,omitempty"`
	Total   uint64    `json:"grant_total,omitempty"`
	Size    uint64    `json:"grant_size,omitempty"`
	Speed   uint64    `json:"grant_mbps,omitempty"`
	Granted time.Time `json:"granted_at,omitzero"`
	// High is the highest total Boot may have used: that of the last grant, or
	// of an earlier and higher one until a report shows that the last has
	// arrived. After Until nothing is sent under any of them.
	High  uint64    `json:"allowed,omitempty"`
	Until time.Time `json:"live_until,omitzero"`

	// OldKeysSince is since when a program of the Pod does not have the newest
	// set of keys. While the Pod does not answer, what was known before stays.
	OldKeysSince time.Time `json:"old_keys_since,omitzero"`

	// Tail is the rest of an earlier start's last lease while nobody knows
	// whether it was used: the next answer of the meter settles that. Excused is
	// what the meter counted and no lease here can explain, without that being a
	// reason to stop.
	Tail    uint64 `json:"unknown,omitempty"`
	Excused uint64 `json:"excused,omitempty"`
	// DayStart is counted() when the day began. What the leases explain on top of
	// it is this day's.
	DayStart uint64 `json:"day_start,omitempty"`
	// Forgiven is a Pod from before the operator last opened the site.
	Forgiven bool `json:"forgiven,omitempty"`

	Charged uint64 `json:"charged,omitempty"`
	// Gone is when the Pod was first not there. All it may have sent is charged
	// then.
	Gone time.Time `json:"gone,omitzero"`
}

// PublicSaid is an entrance's last usable report, as it came. The next one is
// compared with it and never with what the book believes.
type PublicSaid struct {
	Number      uint64 `json:"grant,omitempty"`
	Taken       uint64 `json:"taken,omitempty"`
	Connections uint64 `json:"connections,omitempty"`
	Refused     uint64 `json:"refused,omitempty"`
}

func (p *PublicPod) lastReport() lease.Report {
	return lease.Report{Boot: p.Boot, GrantNumber: p.Said.Number, Taken: p.Said.Taken,
		Connections: p.Said.Connections, Refused: p.Said.Refused}
}

// counted is the entrance's own total over all its starts.
func (p *PublicPod) counted() uint64 { return plus(p.Before, less(p.Taken, p.Base)) }

// total is what the Pod has sent as far as anyone has said: the higher of the
// two counts.
func (p *PublicPod) total() uint64 { return max(p.counted(), p.Sent) }

// leased is every byte that the Pod's leases explain. Of a start that has ended,
// only what it used counts. allowed is that, and what is excused.
func (p *PublicPod) leased() uint64  { return plus(plus(p.Before, p.Tail), less(p.High, p.Base)) }
func (p *PublicPod) allowed() uint64 { return plus(p.leased(), p.Excused) }

// turn begins a new day in the book. What the meter counted before and nothing
// explains is excused: it adds up from day to day, and an honest site would
// otherwise close within a week.
func (p *PublicPod) turn() {
	p.excuse()
	p.DayStart = p.counted()
}

// excuse makes the meter's count so far no reason to stop. It is compared with
// what the entrance has taken and not with what it may still take: a lease that
// is not used up would hide the difference until it ends, and it would then
// count for the wrong day. None of this changes what is charged.
func (p *PublicPod) excuse() {
	p.Excused = plus(p.Excused, less(p.Sent, plus(plus(p.counted(), p.Tail), p.Excused)))
}

// possible is the most the Pod can have sent. The two counts are not always from
// the same moment, so what the entrance took since the meter last answered comes
// on top of the meter's. So does the rest of a lease, unless the lease had ended
// when the meter last answered: then its count has everything.
func (p *PublicPod) possible() uint64 {
	sent := max(p.counted(), plus(p.Sent, less(p.counted(), p.MeterTaken)))
	if p.MeterAt.Before(p.Until) {
		sent = plus(sent, less(p.High, p.Taken))
	}
	return plus(sent, p.Tail)
}

// owed is what the Pod may have sent, or may still send, that is not charged.
func (p *PublicPod) owed() uint64 { return less(p.possible(), p.Charged) }

// claim is a count that cannot be true, or that is above what was allowed. Sent
// is the number as it came.
type claim struct{ sent, allowed uint64 }

// answers is what one Pod's two counters said at a look. A nil one did not
// answer.
type answers struct {
	report *lease.Report
	meter  *lease.Meter
	// asked is before the questions left, and answered after both answers came.
	asked, answered time.Time
	// started is when the Pod did, and born the earliest it can have sent
	// anything of this month's.
	started, born time.Time
	// lease is what one lease allows at the speed in the route record, 0 when
	// that cannot be read.
	lease uint64
}

// settle takes in what the Pod said, and says which of the two answers is
// usable. A wrong is a reason to stop the Pod.
func (p *PublicPod) settle(a answers) (reported, metered bool, wrong *claim) {
	r := a.report
	reported = r != nil && r.Follows(p.lastReport())
	restarted := reported && r.Boot != p.Boot
	boot, counted := p.Boot, p.counted()
	if restarted {
		boot = r.Boot
	}
	// How far the meter was ahead of the entrance at its last answer. It only grows,
	// because the meter counts everything the entrance does.
	ahead := less(p.Sent, p.MeterTaken)

	rebuilt := false
	switch {
	case a.meter == nil:
	case a.meter.Sent >= p.Meter:
		metered = true
	case boot != p.MeterBoot:
		// Kubernetes may rebuild a Pod's network, and its counters begin at
		// zero again. Then its programs have started again too.
		metered, rebuilt = true, true
	default:
		// Fewer bytes than before from the same network: this is no count.
	}

	// The order matters. A meter that still counts says whether the starts that
	// had ended by the last look used up their allowance, and nothing of a start
	// that ended just now: it may have been asked first. A meter that began at
	// zero says nothing about any of them.
	if metered && !rebuilt {
		wrong = p.meterSaid(a, p.Meter)
	}
	var late uint64 // see below
	if reported {
		if restarted {
			if metered && !rebuilt {
				p.settleTail(0)
			}
			if p.Boot == (lease.Boot{}) && r.GrantNumber > 0 {
				// A Pod without a book that has had a lease: a kernel that lost its
				// checkpoint may have given it, and it may still run. It is charged
				// as it is used, and is no reason to stop.
				p.Excused = plus(p.Excused, a.lease)
			}
			p.restart(*r)
		}
		if w := p.entranceSaid(*r, a.asked); wrong == nil {
			wrong = w
		}
		if !restarted && metered && !rebuilt {
			taken := less(p.counted(), counted)
			late = min(taken, less(plus(ahead, p.counted()), p.Sent))
			p.settleTail(min(taken, atSpeed(p.Speed, a.answered.Sub(a.asked)+time.Second)))
		}
	}
	if rebuilt {
		// Nobody can say any more what the earlier starts did with the rest of
		// their allowance, so it counts as used. Some of it the old network may
		// have counted already. That is charged twice, and is no reason to stop.
		// So does what the entrance took since the old network's last count.
		since, rest := less(p.counted(), p.MeterTaken), p.Tail
		p.Before, p.Tail = plus(p.Before, rest), 0
		p.Sent = max(plus(p.Sent, plus(since, rest)), p.counted())
		p.Excused = plus(p.Excused, min(plus(since, rest), less(p.Sent, p.allowed())))
		if w := p.meterSaid(a, 0); wrong == nil {
			wrong = w
		}
	}
	if metered {
		// The two answers are not from one moment. A meter that is less far ahead
		// than before has answered first, and what the entrance took after that is
		// late: it is not in the meter's count yet. If the Pod is gone at the next
		// look, nobody can ask again, and possible has to know.
		p.MeterBoot, p.MeterTaken = boot, less(p.counted(), late)
	}
	return reported, metered, wrong
}

// meterSaid takes in the separate meter's count. from is where it began.
//
// It is believed only up to what a machine can send in the time since the last
// answer. One absurd number would otherwise use up the month's budget, and stand
// in the total of the whole instance for the rest of the month.
//
// The first answer covers the Pod's whole life. No more of it is charged than
// can have been sent since the month began, but a number that the whole life
// explains is not false.
func (p *PublicPod) meterSaid(a answers, from uint64) (wrong *claim) {
	first := p.MeterAt.IsZero()
	since, alive := p.MeterAt, p.MeterAt
	if first {
		since, alive = a.born, a.started
	}
	more := less(a.meter.Sent, from)
	believed := min(more, canSend(a.answered.Sub(since)))

	p.Meter, p.MeterAt = a.meter.Sent, a.asked
	p.Sent = plus(p.Sent, believed)
	if first {
		// Sent before the kernel first looked. It is charged. Whether a lease
		// allowed it, a kernel that lost its checkpoint cannot know.
		p.Excused = plus(p.Excused, believed)
	}
	if more > canSend(a.answered.Sub(alive)) {
		return &claim{sent: a.meter.Sent, allowed: p.allowed()}
	}
	return nil
}

// canSend is the most that one machine sends in that time.
func canSend(in time.Duration) uint64 {
	return uint64(max(in, leastBelieved).Seconds()) * maxSendBytesPerSecond
}

// settleTail uses a new answer of the meter: what it counted and the entrance
// never reported, the starts that ended have sent, as far as their leases reach.
// It needs a report from the same look, because what the current start took since
// its last one is unreported too.
//
// taken is what that report added, as far as it can be younger than the meter's
// answer. The two answers are not from one moment. If the meter answered first,
// some of taken is not in its count yet, and hides as much of what the earlier
// starts sent. That much of the rest is excused, and no more than an entrance
// can take at its speed between the two answers: more would be excused on its
// word alone, and one that was taken over could save it up and send it later.
//
// One case stays uncharged. The meter answers, the old start sends some more and
// ends, and the new one answers in the same look: if the Pod is gone at the next
// look, the bytes of those moments are in nobody's count.
func (p *PublicPod) settleTail(taken uint64) {
	used := min(p.Tail, less(p.Sent, plus(p.counted(), p.Excused)))
	p.Before = plus(p.Before, used)
	p.Excused = plus(p.Excused, min(p.Tail-used, taken))
	p.Tail = 0
}

// restart begins the book of a new start of the entrance's program. Grants to
// the one before are void: the entrance refuses them.
func (p *PublicPod) restart(r lease.Report) {
	p.Before = p.counted()
	p.Tail = plus(p.Tail, less(p.High, p.Taken))
	p.Boot, p.FirstNumber = r.Boot, r.GrantNumber
	p.Base, p.Taken, p.High = r.Taken, r.Taken, r.Taken
	p.Number, p.Total, p.Size, p.Speed = 0, 0, 0, 0
	p.Granted, p.Until = time.Time{}, time.Time{}
}

// entranceSaid takes in the entrance's own report, which was asked for at asked.
//
// An honest entrance never takes more than it was allowed, so its count is
// believed only up to that.
func (p *PublicPod) entranceSaid(r lease.Report, asked time.Time) (wrong *claim) {
	p.Said = PublicSaid{Number: r.GrantNumber, Taken: r.Taken, Connections: r.Connections, Refused: r.Refused}
	if p.Number == 0 || r.GrantNumber <= p.FirstNumber {
		// No grant from this book is in force yet. What was taken before is
		// where the next total begins, and the meter says what of it to charge.
		p.Base, p.Taken = r.Taken, r.Taken
		p.High = max(p.High, p.Taken)
	} else {
		if r.Taken > p.High {
			wrong = &claim{sent: r.Taken, allowed: p.High}
		}
		p.Taken = max(p.Taken, min(r.Taken, p.High))
		if r.GrantNumber >= p.Number {
			// The last grant has arrived, so no earlier one counts any more.
			p.High = max(p.Taken, p.Total)
		}
	}
	if !asked.Before(p.Until) {
		p.High = p.Taken
	}
	if wrong == nil && (p.nextNumber(r) == 0 || plus(r.Taken, mostPerLease) == math.MaxUint64) {
		// After such a number there is no room for another grant, or for a byte in
		// one. No entrance gets there by counting, so this is a reason to stop also
		// at the first look.
		wrong = &claim{sent: r.Taken, allowed: p.allowed()}
	}
	return wrong
}

// nextNumber is above every grant the entrance or this book knows, and 0 when
// there is none above them.
func (p *PublicPod) nextNumber(r lease.Report) uint64 { return max(r.GrantNumber, p.Number) + 1 }

// overspent reports that the Pod sent more than its leases explain and the day's
// tolerance covers.
func (p *PublicPod) overspent() *claim {
	today := less(p.leased(), p.DayStart)
	if p.Sent > plus(p.allowed(), meterTolerance+today/meterShare) {
		return &claim{sent: p.Sent, allowed: p.allowed()}
	}
	return nil
}

// grant writes g into the book as given: size bytes more than the entrance has
// taken. It counts from before it is sent, because nobody can say later whether
// one that failed has arrived.
func (p *PublicPod) grant(g lease.Grant, size uint64, now, until time.Time) {
	p.Number, p.Total, p.Size, p.Speed, p.Granted = g.Number, g.Allowed, size, g.SpeedMbps, now
	p.High = max(p.High, g.Allowed)
	if until.After(p.Until) {
		p.Until = until
	}
}

// live reports whether the Pod may still send under a lease.
func (p *PublicPod) live(now time.Time) bool { return p.High > p.Taken && now.Before(p.Until) }

// plus and less stop at the ends of a uint64.
func plus(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

func less(a, b uint64) uint64 { return a - min(a, b) }
