package kernel

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/technocore/tier"
)

// Why the kernel closes the public side and stops its workloads (ADR 0026
// decision 10). They are in the stop records and in the published state, and
// StopReasonText says them in words.
const (
	// StopReasonPublicLimit: the whole instance reached 90% of its cost limit.
	StopReasonPublicLimit = "public_limit"
	// StopReasonPublicBudget: the month's budget for public traffic is used.
	StopReasonPublicBudget = "public_budget"
	// StopReasonPublicMeter: a Pod of the visitors' entrance sent more than its
	// leases allowed, or gave a number that cannot be true.
	StopReasonPublicMeter = "public_meter"
	// StopReasonPublicMeterSilent: the separate meter did not answer for ten
	// minutes of one day.
	StopReasonPublicMeterSilent = "public_meter_silent"
)

// StopReasonText is a reason as a report says it. One this build does not know is
// returned as written.
func StopReasonText(reason string) string {
	switch reason {
	case StopReasonCostGuard:
		return "the cost limit was reached"
	case StopReasonPublicLimit:
		return "the instance reached 90% of its cost limit"
	case StopReasonPublicBudget:
		return "the month's budget for public traffic was used"
	case StopReasonPublicMeter:
		return "the visitors' entrance sent more than TechnoCore allowed, by its own count or by the separate meter's"
	case StopReasonPublicMeterSilent:
		return "the separate meter did not answer for 10 minutes of one day"
	default:
		return reason
	}
}

// publicStopReason is why nothing public may run now, and "" while it may.
func (r *Reconciler) publicStopReason(rep Report) string {
	switch {
	case r.public.closed():
		return r.public.Reason
	case rep.Assessment.Level.ClosesPublic():
		return StopReasonPublicLimit
	}
	return ""
}

// PublicMustStop reports that the public side is closed, or that the whole total
// has reached 90% of the limit. StopPublic refuses otherwise.
func (r *Reconciler) PublicMustStop(rep Report) bool { return r.publicStopReason(rep) != "" }

// StopPublic stops every public workload, and no application.
//
// It runs at 90% of the whole total. At 100% everything stoppable stops in one
// pass, so a site that stopped only then would have protected nothing (ADR 0026
// decision 10). It also runs while the site is closed for any other reason, at
// every look: only `farcast publish budget` opens it again, and an entrance that
// somebody started by hand is stopped again. While the route record cannot be
// read, that has to wait (leftAlone).
//
// A site that rests until midnight is not stopped. Its entrance keeps running
// without a lease.
func (r *Reconciler) StopPublic(ctx context.Context, rep Report, now time.Time) (ShutdownResult, error) {
	reason := r.publicStopReason(rep)
	if reason == "" {
		return ShutdownResult{}, fmt.Errorf("%w of the public side, which is not closed (%.0f%% of the limit)",
			ErrNotAuthorised, rep.Assessment.Fraction*100)
	}
	out := ShutdownResult{At: now}
	for i := range rep.Targets {
		t := &rep.Targets[i]
		if t.Tier != tier.Public || t.Replicas <= 0 || r.leftAlone(rep, *t) {
			continue
		}
		if r.stop(ctx, *t, reason, now, &out) {
			// Shutdown may follow in the same look, with the same report. It
			// must not stop this one again and give another reason.
			t.Replicas = 0
		}
	}
	return out, nil
}

// leftAlone reports that t may run on although the site is closed. This kernel
// had stopped it and somebody has started it again, and this look could not read
// whether the operator has opened the site. Nothing here ever starts a workload,
// so a stop now would undo `farcast publish budget` for good: the next look
// would open a site whose entrance is at zero.
//
// It costs nothing to wait, because a closed site gets no lease. A Pod that
// sends without one gives the reason public_meter, and with that reason, or at
// 90% of the limit, nothing waits.
func (r *Reconciler) leftAlone(rep Report, t Target) bool {
	return rep.recordUnread && !rep.Assessment.Level.ClosesPublic() &&
		r.public.closed() && r.public.Reason != StopReasonPublicMeter &&
		slices.Contains(r.public.Stopped, AppKey(t.Namespace, t.Name))
}

// rememberPublicStop keeps what leftAlone asks for. The stop record is no help
// there: it is gone as soon as the workload runs again.
func (r *Reconciler) rememberPublicStop(t Target) {
	key := AppKey(t.Namespace, t.Name)
	if t.Tier == tier.Public && r.public != nil && !slices.Contains(r.public.Stopped, key) {
		r.public.Stopped = append(r.public.Stopped, key)
	}
}

// explainEntrance says what the state of the site alone would not: an entrance
// that is left running, and one that is stopped while the site is open.
func (r *Reconciler) explainEntrance(rep Report, l *publicLook) {
	for _, t := range rep.Targets {
		switch {
		case t.Tier == tier.Public && t.Replicas > 0 && r.leftAlone(rep, t):
			l.problem(fmt.Sprintf("the site is closed and %s runs again. TechnoCore cannot read whether you have opened the site, so it leaves it running without a lease until it can", t.Name))
		case t.Namespace == DefaultNamespace && t.Name == EntranceName && t.Replicas == 0 && l.Published && (l.State == lease.Open || l.State == lease.Resting):
			l.problem(fmt.Sprintf("the site is %s, but its entrance is stopped, so nobody can reach it. `farcast publish budget` starts it", l.State))
		}
	}
}
