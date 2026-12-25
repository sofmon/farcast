package kernel

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sofmon/farcast/technocore/tier"
)

// ErrNotAuthorised is returned when Shutdown is called against an assessment
// that does not authorise action.
//
// It is an error rather than a quiet no-op on purpose. [ADR 0009] decision 9
// says warn on a projection, act on an accrual — so a caller that reaches for
// a shutdown on a forecast has a bug, and a bug that stops an operator's
// applications should be impossible to overlook.
//
// [ADR 0009]: ../../docs/adr/0009-technocore-kernel-and-cost-metering.md
var ErrNotAuthorised = errors.New("kernel: the cost assessment does not authorise a shutdown")

// StopFailure records a target that could not be stopped.
type StopFailure struct {
	Target Target
	Err    error
}

// ShutdownResult is what a protective shutdown did.
type ShutdownResult struct {
	At      time.Time
	Stopped []Target
	Failed  []StopFailure

	// AtFloor is set when there was nothing left to stop and spending is
	// still over the limit. What remains is the instance's own standing
	// cost, and the levers that would reduce it — dropping the load-balancer
	// carrier, releasing the instance — destroy operator-visible capability
	// or data. Decision 8 says a kernel reports that rather than taking
	// either, so this field is the report.
	AtFloor bool

	// Unclassified is how many workloads carried no tier label and were
	// therefore protected rather than stopped. A non-zero value means the
	// shutdown was less effective than the operator may expect, and saying
	// so is the point.
	Unclassified int

	// Recorded says this shutdown changed what the checkpoint must carry: it
	// stopped something, or it found the floor for the first time. A caller
	// saves the checkpoint at once when it is set, so a restart straight
	// after a stop cannot forget why the application is stopped.
	Recorded bool
}

// StoppedUSDPerHour is the burn rate this shutdown removed.
func (r ShutdownResult) StoppedUSDPerHour() float64 {
	var sum float64
	for _, t := range r.Stopped {
		sum += t.HourlyUSD
	}
	return sum
}

// Shutdown stops everything stoppable: the public side first, and then every
// application, most expensive first.
//
// It is authorised by what counts for the applications, and not by the whole
// total. The difference is what strangers cost: the part of a bill for data they
// sent to the public address, and traffic above the month's budget for it. That
// closes the site and stops no application (ADR 0026 decision 10).
//
// Not "enough to get under the limit": by the time this runs the limit has
// already been reached, so the money is spent and every further dollar is an
// over-limit dollar. Ordering still matters because a shutdown is not atomic —
// if only some scale calls succeed, the ones that did should be the ones that
// were costing the most.
//
// It scales to zero and never to anything else. Bringing an operator's
// application back up is not a kernel's decision, and nothing here can make
// it: a `confirmed` correction that dropped accrued spend below the limit
// would leave the applications stopped and the operator informed, which is
// the right way round.
func (r *Reconciler) Shutdown(ctx context.Context, rep Report, now time.Time) (ShutdownResult, error) {
	if !rep.AppsAssessment.Level.Acts() {
		return ShutdownResult{}, fmt.Errorf("%w (level %v, %.0f%% of the limit)",
			ErrNotAuthorised, rep.AppsAssessment.Level, rep.AppsAssessment.Fraction*100)
	}

	out := ShutdownResult{At: now, Unclassified: rep.Unclassified}
	// Targets only: instance overhead — the carrier — is never one, and the
	// kernel has no write on Services to stop it with.
	for _, t := range rep.Stoppable() {
		reason := StopReasonCostGuard
		if public := r.publicStopReason(rep); t.Tier == tier.Public && public != "" {
			reason = public
		}
		r.stop(ctx, t, reason, now, &out)
	}

	// The floor is reached when nothing was available to stop, not when
	// nothing was stopped successfully: a failed scale call is a problem to
	// report, not evidence that the instance has run out of options.
	//
	// And never on a partial picture. A namespace the kernel could not read
	// may hold the very workloads it would be claiming to have run out of
	// ways to stop.
	out.AtFloor = rep.Complete() && len(rep.Stoppable()) == 0
	if out.AtFloor {
		if r.Floor == nil {
			r.Floor = &Floor{Since: now}
			out.Recorded = true
		}
		r.Floor.HourlyUSD = rep.FloorHourlyUSD()
		r.Floor.Levers = floorLevers(rep)
	}
	return out, nil
}

// stop scales one workload to zero, records why, and reports whether it did.
func (r *Reconciler) stop(ctx context.Context, t Target, reason string, now time.Time, out *ShutdownResult) bool {
	// Belt and braces. Every caller already filters, and this is the last
	// line before an irreversible call against a live cluster — the one
	// place where a refactor upstream turning "app" into "everything"
	// would take the tunnel down with it.
	if !t.Tier.Stoppable() {
		return false
	}
	if err := r.Cluster.Scale(ctx, t.Namespace, t.Name, 0); err != nil {
		out.Failed = append(out.Failed, StopFailure{Target: t, Err: err})
		return false
	}
	out.Stopped = append(out.Stopped, t)
	// Recorded in the kernel's own state, never on the Deployment: an
	// annotation would be a second write to the workload — a full-body
	// audit entry the provider keeps for 400 days (ADR 0019) — outside
	// the verb set ADR 0009 decision 3 grants.
	r.recordStop(t, reason, now)
	r.rememberPublicStop(t)
	out.Recorded = true
	return true
}

// Protected lists the workloads a shutdown may not touch, for a report that
// explains what is still running and why.
func (rep Report) Protected() []Target {
	var out []Target
	for _, t := range rep.Targets {
		if !t.Tier.Stoppable() {
			out = append(out, t)
		}
	}
	return out
}

// AtFloor reports that every stoppable workload is already stopped and
// spending is still over the limit.
func (rep Report) AtFloor() bool {
	return rep.AppsAssessment.Level.Acts() && rep.Complete() && len(rep.Stoppable()) == 0
}

// SystemProtected is the reason the floor exists, stated as a number: what the
// protected Pods still burn after every application is stopped.
func (rep Report) SystemProtected() float64 {
	var sum float64
	for _, w := range rep.Workloads {
		if w.Tier == tier.System || w.Tier == tier.Kernel {
			sum += w.HourlyUSD
		}
	}
	return sum
}

// FloorHourlyUSD is what still burns once every application is stopped: the
// protected Pods, and overhead no shutdown can reach (decision 8).
func (rep Report) FloorHourlyUSD() float64 { return rep.SystemProtected() + rep.RateOverheadUSD }
