package kernel

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/technocore/pricing"
	"github.com/sofmon/farcast/technocore/tier"
)

// A window is the time one of AllThing's GPU workloads is up: the gateway
// raises the Deployment for scheduled work and sets it to zero again
// ([ADR 0025]). The kernel plans none and starts none. What it does with one
// is meter it, keep it out of a projection it would make meaningless, and stop
// it when it outlives the longest window the operator accepted.
//
// [ADR 0025]: ../../docs/adr/0025-allthing-depths-and-scheduled-windows.md

// LongestWindowAnnotation is on an elective Deployment, not on its Pods. It
// holds a duration ("2h"), or AlwaysOn. `farcast` renders it, and the gateway's
// Role reaches a Deployment's scale alone, so what bounds a window is outside
// the hands of what opens it.
const (
	LongestWindowAnnotation = "farcast.sofmon.com/longest-window"
	// AlwaysOn is the annotation of a Deployment the operator accepted as
	// always on. No bound applies to it but the cost limit, and its cost is
	// inside the projection.
	AlwaysOn = "none"
	// DefaultLongestWindow applies when the annotation is missing, or says
	// something this build cannot read.
	DefaultLongestWindow = 2 * time.Hour
)

// longestWindow reads the annotation.
func longestWindow(annotations map[string]string) (bound time.Duration, always bool) {
	v := annotations[LongestWindowAnnotation]
	if v == AlwaysOn {
		return 0, true
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d, false
	}
	return DefaultLongestWindow, false
}

// Up is an elective Deployment the kernel has seen above zero, since when. It
// is kept in the checkpoint: a kernel that restarted and began the count again
// would let a window run for two bounds.
//
// The count ends on a tick that sees the Deployment at zero. A window that
// closed and one that opened between the same two ticks are counted as one,
// and the second is then stopped early rather than late. AllThing leaves a
// pause between windows on one Deployment for that reason.
type Up struct {
	Namespace  string    `json:"namespace"`
	Deployment string    `json:"deployment"`
	Since      time.Time `json:"since"`
}

// Overdue is an elective Deployment that has stood above zero for longer than
// its bound.
type Overdue struct {
	Target Target
	Since  time.Time
	Bound  time.Duration
}

// observeWindows marks what each metered Pod is to the projection, follows how
// long every elective Deployment has been up, and charges each GPU Pod's start.
func (r *Reconciler) observeWindows(rep *Report, now time.Time) {
	always := map[string]bool{} // by Pod: namespace/name
	for _, t := range rep.Targets {
		if t.Tier != tier.Elective {
			continue
		}
		bound, forever := longestWindow(t.Annotations)
		up, running := r.followUp(t, now)
		if forever {
			for _, p := range t.pods {
				always[p] = true
			}
			continue
		}
		if running && now.Sub(up.Since) >= bound {
			rep.Overdue = append(rep.Overdue, Overdue{Target: t, Since: up.Since, Bound: bound})
		}
	}
	// An elective Pod that no Deployment claims is a window too: only a
	// Deployment the operator accepted can say that something is always on.
	for i := range rep.Workloads {
		w := &rep.Workloads[i]
		if w.Tier == tier.Elective && !always[w.Namespace+"/"+w.Name] {
			w.Window = true
			rep.RateWindowsUSD += w.HourlyUSD
		} else {
			rep.RateStandingUSD += w.HourlyUSD
		}
	}
	r.forgetGone(*rep)
}

// followUp records since when a Deployment has been above zero.
func (r *Reconciler) followUp(t Target, now time.Time) (Up, bool) {
	i := slices.IndexFunc(r.Up, func(u Up) bool { return u.Namespace == t.Namespace && u.Deployment == t.Name })
	switch {
	case t.Replicas == 0:
		if i >= 0 {
			r.Up = slices.Delete(r.Up, i, i+1)
		}
		return Up{}, false
	case i >= 0:
		return r.Up[i], true
	}
	// First seen up. Its oldest Pod may be older than this tick: the kernel
	// was down, or it lost the checkpoint.
	since := now
	if !t.oldest.IsZero() && t.oldest.Before(since) {
		since = t.oldest
	}
	u := Up{Namespace: t.Namespace, Deployment: t.Name, Since: since}
	r.Up = append(r.Up, u)
	slices.SortFunc(r.Up, func(a, b Up) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Deployment, b.Deployment))
	})
	return u, true
}

// forgetGone drops the records of Deployments and Pods that are gone. As with
// the stops, a namespace that could not be read says nothing, and one the
// kernel no longer meters is forgotten whole.
func (r *Reconciler) forgetGone(rep Report) {
	metered := map[string]bool{}
	for _, ns := range rep.Metered {
		metered[ns] = true
	}
	deployed := map[string]bool{}
	for _, t := range rep.Targets {
		deployed[t.Namespace+"/"+t.Name] = true
	}
	r.Up = nilIfEmpty(slices.DeleteFunc(r.Up, func(u Up) bool {
		return !metered[u.Namespace] || rep.listed[u.Namespace] && !deployed[u.Namespace+"/"+u.Deployment]
	}))
	r.Started = nilIfEmpty(slices.DeleteFunc(r.Started, func(key string) bool {
		ns, _, _ := strings.Cut(key, "/")
		return !metered[ns] || rep.read[ns] && !rep.present[key]
	}))
}

func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

// chargeStarts bills each GPU Pod once for the machine time the meter cannot
// see: the boot before the Pod is on the machine, and the wait before an empty
// one is removed.
//
// It is charged when the Pod is first seen on a machine, by the Pod's UID, and
// the UIDs are checkpointed in the same document as the ledger. So a restart
// either remembers both the charge and the Pod, or neither.
func (r *Reconciler) chargeStarts(rep *Report, now time.Time) {
	for _, w := range rep.Workloads {
		if !w.GPU || w.HourlyUSD <= 0 || slices.Contains(r.Started, w.key) {
			continue
		}
		usd := w.HourlyUSD * pricing.StartCharge.Hours()
		r.Ledger.Charge(now, AppKey(w.Namespace, w.App), usd)
		if w.Window {
			r.Ledger.NoteWindow(usd)
		}
		r.Started = append(r.Started, w.key)
		rep.StartsUSD += usd
		rep.Starts++
	}
	slices.Sort(r.Started)
}

// StopOverdue scales to zero every elective Deployment that has outlived its
// bound, and records why.
//
// Unlike Shutdown it needs no limit reached: the operator accepted a longest
// window when they accepted the model, and this is what holds it when the
// gateway that should have closed the window does not. Like Shutdown it writes
// a zero and nothing else, and it can only reach the elective tier.
func (r *Reconciler) StopOverdue(ctx context.Context, rep Report, now time.Time) ShutdownResult {
	out := ShutdownResult{At: now, Unclassified: rep.Unclassified}
	for _, o := range rep.Overdue {
		if o.Target.Tier != tier.Elective {
			continue
		}
		r.stop(ctx, o.Target, StopReasonLongestWindow, now, &out)
	}
	return out
}
