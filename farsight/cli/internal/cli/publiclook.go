package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// One look at the public side of an instance, for every command that shows it or
// changes it (docs/design/concourse-p310-design.md). What the look found is said
// in lines. 'farcast publish check' prints all of them, and the other commands
// print those that are warnings, so no two commands say different things about
// one instance.

// publicLooker is what the look reads.
type publicLooker interface {
	configMapDataReader
	configMapReader
	lister
	NewestPod(ctx context.Context, namespace, deployment string) (made time.Time, found bool, err error)
}

// publicLook is what the instance says about its public side. A field with an
// error beside it is not known.
type publicLook struct {
	as   kube.Identity // who looked
	meta *config.InstanceMetadata
	now  time.Time

	record    *routes.Document // nil when there is none that can be used
	version   string           // the resourceVersion at which it was read
	recordErr error            // it could not be read. Then nothing else was
	damaged   error            // it was read and cannot be used

	guard    guardLook
	guardErr error

	parts    map[string]cluster.Workload // the Deployments of farcast-system, by name
	partsErr error

	// status is what the certificate renewer says. It is empty when nobody asked
	// for it, because nothing was ever public, and when it could not be read.
	status      *certstatus.Document
	statusThere bool // its ConfigMap is there
	statusErr   error
	// renewerSince is when the renewer that is there now was started. It is read
	// only when its record is old, or still empty.
	renewerSince    time.Time
	renewerSinceErr error
	renewerNoPod    bool

	running string // the command that warns (said)
}

// lookAtPublic takes the look. It never fails: what could not be read is in it.
func lookAtPublic(ctx context.Context, rd publicLooker, as kube.Identity, meta *config.InstanceMetadata, now time.Time) publicLook {
	return lookFor(ctx, 0, rd, as, meta, now)
}

// lookFor is that look with rest as the longest time for all that it reads after
// the route record, or 0.
func lookFor(ctx context.Context, rest time.Duration, rd publicLooker, as kube.Identity, meta *config.InstanceMetadata, now time.Time) publicLook {
	k := publicLook{as: as, meta: meta, now: now.UTC(), status: &certstatus.Document{Version: certstatus.Version}}
	data, version, found, err := readRoutesData(ctx, rd)
	if err != nil {
		k.recordErr = err
		return k
	}
	k.version = version
	if rest > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, rest)
		defer stop()
	}
	k.guard, k.guardErr = readGuard(ctx, rd, k.now)
	k.parts, k.partsErr = deploymentsIn(ctx, rd, routes.Namespace)
	_, entrance := k.parts[deploy.Entrance]
	k.record, k.damaged = usableRecord(data, found, entrance, k.guard)
	renewer, runs := k.parts[deploy.Renewer]
	if k.record != nil && (runs || k.record.EverPublished()) {
		status, there, err := lookAtCertificates(ctx, rd)
		if k.statusThere, k.statusErr = there, err; err == nil {
			k.status = status
		}
	}
	if k.statusThere && k.statusErr == nil && k.statusOld() && renewer.Desired > 0 {
		// The record outlives the last closing, and may be weeks old when a site
		// opens again. A renewer that has only begun is not a silent one.
		made, found, err := rd.NewestPod(ctx, routes.Namespace, deploy.Renewer)
		if k.renewerSince, k.renewerSinceErr = made, err; err == nil && !found {
			k.renewerSince, k.renewerNoPod = renewer.CreatedAt, true
		}
	}
	return k
}

// deploymentsIn are the Deployments in a namespace, by name.
func deploymentsIn(ctx context.Context, rd lister, namespace string) (map[string]cluster.Workload, error) {
	list, err := rd.Workloads(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := map[string]cluster.Workload{}
	for _, w := range list {
		if w.Kind == "Deployment" {
			out[w.Name] = w
		}
	}
	return out, nil
}

// publicAnswer is what the look comes to. No command makes two of them into one.
type publicAnswer string

const (
	publicNever       publicAnswer = "never_published"
	publicNothingOpen publicAnswer = "nothing_open" // something was public once
	publicOpen        publicAnswer = "open"         // the record has a route
	publicLost        publicAnswer = "lost"         // or damaged
	publicNotRead     publicAnswer = "not_read"
)

// stands is how the public side stands, as far as the look could see.
func (k *publicLook) stands() publicAnswer {
	switch {
	case k.recordErr != nil, k.damaged != nil && kindOf(classified(k.damaged)) == kindVersionSkew:
		return publicNotRead
	case k.damaged != nil:
		return publicLost
	case k.opened():
		return publicOpen
	case k.record.EverPublished():
		return publicNothingOpen
	case k.unsure() != nil:
		return publicNotRead
	}
	return publicNever
}

// unknown reports whether nobody knows what is public.
func (k *publicLook) unknown() bool {
	is := k.stands()
	return is == publicLost || is == publicNotRead
}

// opened reports whether anything is public, as far as the record can be read.
func (k *publicLook) opened() bool { return k.record != nil && len(k.record.Routes) > 0 }

// unsure is why an empty record cannot be believed: nobody could look for the
// rest of a public side.
func (k *publicLook) unsure() error { return cmp.Or(k.guardErr, k.guard.unread, k.partsErr) }

// ---------------------------------------------------------------- the lines

// What a line says about its subject.
const (
	checkRight   = "right"
	checkWrong   = "wrong"     // somebody has to do something
	checkWaiting = "waiting"   // it goes on by itself
	checkUnknown = "not_known" // it could not be read
)

// publicWarning is what is wrong with the public side, for a line that every
// command prints. One that could not be read has none, and is printed too.
type publicWarning string

const (
	publicNotServed    publicWarning = "public_not_served" // visitors cannot come in
	publicResting      publicWarning = "public_resting"    // until midnight UTC
	siteCertificate    publicWarning = "site_certificate"  // it has ended, or is near its end
	renewerDown        publicWarning = "renewer_down"
	publicUnguarded    publicWarning = "public_unguarded"
	redeployUnfinished publicWarning = "redeploy_unfinished"
	publicRecordLost   publicWarning = "public_record_lost"
)

// checkLine is one thing that was looked at.
type checkLine struct {
	What  string `json:"what"`
	State string `json:"state"`
	Says  string `json:"says"`
	Next  string `json:"next,omitempty"`
	// Warning is there when every other command says this too.
	Warning publicWarning `json:"warning,omitempty"`
	// Record is the DNS record that is missing or wrong, as it has to be.
	Record *dnsRecord `json:"record,omitempty"`

	hostname string // that a certificate is for
}

func notRight(l checkLine) bool { return l.State != checkRight }

const (
	// renewerSilent is how long the certificate renewer may say nothing. It
	// writes at the first look after 10 minutes, a look comes every minute, and
	// one that revokes certificates can take 5.
	renewerSilent = 20 * time.Minute
	// redeployTakes is how long an entrance may run without the newest keys
	// before a redeploy counts as stopped.
	redeployTakes = 10 * time.Minute
	// publicLookWait is how long a command waits for the look when its own work
	// is something else.
	publicLookWait = 5 * time.Second
)

const (
	msgCheckDamaged = "it cannot be used: %v. While it is so, TechnoCore gives no new lease, and visitors soon get in nowhere"
	msgCheckNewer   = "this farcast cannot read it: %s"
	msgCheckWayOut  = "'farcast publish rm %s --everything' closes everything public and writes a new record"
	// The next step for a TechnoCore that says nothing, and for a line without
	// a step of its own in a command that shows something else.
	msgCheckRecordNext = "'farcast world %s' shows whether TechnoCore runs"
	msgCheckMore       = "'farcast publish check %s' says more"
	msgCheckLeftover   = "'farcast publish rm %s --everything' takes away what an earlier command left behind. If you are opening a site, the same 'farcast publish add' goes on"
	msgCheckUnguarded  = "nobody guards it now. %s If TechnoCore is away, the last lease of the visitors' entrance has run out, and visitors cannot come in"
	msgCheckNoRenewer  = "%s, so no certificate is renewed"
	msgCheckNoStatus   = "its record is not there. It orders no certificate without that"
	msgCheckOldKeys    = "since %s it runs with keys from before the last 'farcast redeploy', so that command did not end"
	msgCheckOldKeysEnd = ". The site closes some minutes after TechnoCore has started again"
	msgCheckNoLease    = ". TechnoCore does not have those keys any more, or not yet the new ones, and gives it no lease"
	msgCheckNoKeys     = "TechnoCore has no keys for the visitors' entrance, so it lets it serve nobody. New keys need about a minute to arrive"
	msgCheckKeysGone   = "open, and TechnoCore has no keys for the visitors' entrance. So it gives no new lease, and the site closes within some minutes. New keys need about a minute to arrive"
	msgCheckNewKeys    = "If this stays, 'farcast redeploy %s' makes new ones for all parts"
	msgCheckAgainNow   = "Run 'farcast redeploy %s' again"
	msgCheckNoRestart  = ", and do not restart TechnoCore before that"
	msgCheckRestart    = "'farcast redeploy %s' starts it anew"
	msgCheckOverdue    = ". A new one was due from %s, and there is none"
)

// recordLine is about a route record that nobody can go by, and there is none
// for any other.
func (k *publicLook) recordLine() (l checkLine, there bool) {
	l = checkLine{What: "route_record", State: checkUnknown}
	switch stands := k.stands(); {
	case stands == publicLost:
		l.State, l.Warning = checkWrong, publicRecordLost
		l.Says, l.Next = fmt.Sprintf(msgCheckDamaged, k.damaged), fmt.Sprintf(msgCheckWayOut, k.meta.Name)
	case stands != publicNotRead:
		return checkLine{}, false
	case k.recordErr != nil:
		l.Says = "it could not be read: " + k.failed(k.recordErr)
	case k.damaged != nil:
		// The refusal ends with the next step, which has its own place here.
		l.Says, l.Next = fmt.Sprintf(msgCheckNewer, strings.TrimSuffix(k.damaged.Error(), ". "+msgUpdateFarcast)), msgUpdateFarcast
	default:
		l.Says = errNeverUnsure.Error() + ": " + k.failed(k.unsure())
	}
	return l, true
}

// failed is a read that failed, as a line says it.
func (k *publicLook) failed(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "the cluster did not answer in time"
	}
	return planRead(k.as, err, k.meta).Error()
}

// lines are about what all public hostnames share.
func (k *publicLook) lines() []checkLine {
	out := append([]checkLine{k.publicSide()}, k.partLines()...)
	if !k.opened() {
		for i := range out {
			out[i].Warning = ""
		}
	}
	return out
}

// seen is TechnoCore's last look at the public side, nil when there is none that
// counts now.
func (k *publicLook) seen() *kernel.PublicObservation {
	if k.guardErr != nil || !k.guard.found || k.guard.unread != nil || k.guard.stale {
		return nil
	}
	return k.guard.cp.Observed.Public
}

// blind reports whether TechnoCore could not list the Pods at its last look.
// Then it counts none of them and no lease, and that says nothing.
func (k *publicLook) blind() bool { return k.guard.blind() }

func (g guardLook) blind() bool {
	return slices.ContainsFunc(g.cp.Observed.Unreachable, func(s string) bool { return strings.HasPrefix(s, routes.Namespace+": ") })
}

// publicSide is what TechnoCore said last about everything public together.
func (k *publicLook) publicSide() checkLine {
	l := checkLine{What: "public_side", State: checkUnknown}
	switch {
	case k.guardErr != nil:
		l.Says = "TechnoCore's checkpoint could not be read: " + k.failed(k.guardErr)
		return l
	case !k.guard.found:
		l.Says, l.Next, l.Warning = "TechnoCore has not written down yet how it stands", fmt.Sprintf(msgCheckRecordNext, k.meta.Name), publicUnguarded
		return l
	case k.guard.unread != nil:
		l.Says = "TechnoCore's checkpoint cannot be used: " + k.guard.unread.Error()
		return l
	case k.guard.stale:
		l.Says, l.Next, l.Warning = lookText(k.guard.at), fmt.Sprintf(msgCheckRecordNext, k.meta.Name), publicUnguarded
		if k.record == nil || k.opened() {
			l.Says = fmt.Sprintf(msgCheckUnguarded, l.Says)
		}
		return l
	}
	seen := k.guard.cp.Observed.Public
	state, reason := k.guard.site()
	// A copy that is ready and has no lease lets nobody in. One that is not
	// ready has a line of its own.
	none := seen == nil || seen.Leased == 0
	shut := none && !k.blind() && (k.partsErr != nil || k.parts[deploy.Entrance].Ready > 0)
	switch {
	case k.opened() && k.guard.cp.PublicVersion < kernel.PublicVersion:
		l.State, l.Says, l.Warning = checkWrong, "nobody guards it. TechnoCore is from before public sites", publicUnguarded
		l.Next = fmt.Sprintf("'farcast kernel deploy %s' brings a newer one", k.meta.Name)
		return l
	case k.record != nil && (seen == nil || seen.Revision < k.record.Revision):
		l.State, l.Says = checkWaiting, "TechnoCore has not seen the last change yet"
		if k.opened() && shut && seen != nil && len(seen.Problems) > 0 {
			// It may never see it: it says itself what is in its way.
			l.State, l.Says, l.Warning = checkWrong, l.Says+", and lets no visitor in", publicNotServed
		}
	case k.record != nil && !k.opened():
		l.State, l.Says = checkRight, "nothing is public"
		if state == lease.Closed {
			l.Says += ". TechnoCore had closed it before (" + terminalText(kernel.StopReasonText(reason)) + "), and the next 'farcast publish add' has it open again"
		}
		return l
	case state == lease.Closed:
		l.State, l.Says, l.Warning = checkWrong, "closed, so visitors cannot come in: "+terminalText(kernel.StopReasonText(reason))+stopNumbers(k.guard, reason), publicNotServed
		l.Next = reopening(k.meta.Name, reason)
	case k.record == nil:
		l.Says = "TechnoCore called it " + string(cmp.Or(state, "not public")) + " at its last look"
	case state == lease.Resting:
		l.State, l.Warning = checkWaiting, publicResting
		until := nextDay(k.guard.at)
		if !k.now.Before(until) {
			l.Says = "yesterday's part of the budget was used, so visitors cannot come in yet. The new day has begun, and TechnoCore opens the site at its next look"
			break
		}
		l.Says = "today's part of the budget is used, so visitors cannot come in. It opens again at " + plan.Time(until)
		_, day := k.guard.cp.Public.UsedUSD(k.guard.at)
		l.Next = fmt.Sprintf("'farcast publish budget %s <USD a month>' with at least %s opens it at once", k.meta.Name, money(costCurrency, smallestAbove(10*day)))
	case none && k.blind():
		l.State, l.Says = checkUnknown, "TechnoCore could not see the visitors' entrance at its last look"
	case shut && seen != nil && seen.LeaseKeys == kernel.NoLeaseKeys:
		l.State, l.Says, l.Warning = checkWaiting, msgCheckNoKeys, publicNotServed
		l.Next = fmt.Sprintf(msgCheckNewKeys, k.meta.Name)
	case shut && k.partsErr != nil:
		l.State, l.Says, l.Warning = checkWaiting, "TechnoCore lets no copy of the visitors' entrance serve now", publicNotServed
	case shut:
		l.State, l.Says, l.Warning = checkWaiting, "a copy of the visitors' entrance is ready, and TechnoCore lets it serve nobody, or not yet", publicNotServed
	case state != lease.Open || none:
		l.State, l.Says = checkWaiting, "TechnoCore has not let the visitors' entrance in yet. It does so when a copy of it runs"
	case seen.LeaseKeys == kernel.NoLeaseKeys:
		l.State, l.Says, l.Warning = checkWaiting, msgCheckKeysGone, publicUnguarded
		l.Next = fmt.Sprintf(msgCheckNewKeys, k.meta.Name)
	default:
		l.State, l.Says = checkRight, "open"
	}
	if p := k.guard.cp.Public; k.record != nil && p != nil && k.record.Budget.MonthlyUSDCents > 0 {
		// What the month was charged, as 'farcast costs' has it. UsedUSD adds what
		// live leases still allow, which decides whether a budget opens a site.
		month := 0.0
		if k.now.Format("2006-01") <= p.Month {
			month = p.MonthUSD
		}
		l.Says += fmt.Sprintf(". %s of %s are used this month", usdText(month), money(costCurrency, k.record.Budget.MonthlyUSDCents))
	}
	return l
}

// stopNumbers are the two numbers that made the separate meter close the site.
func stopNumbers(g guardLook, reason string) string {
	if reason != kernel.StopReasonPublicMeter || g.cp.Public == nil {
		return ""
	}
	return fmt.Sprintf(". For one copy the count said %s, and it was allowed %s", sentText(g.cp.Public.StopSent), sentText(g.cp.Public.StopAllowed))
}

// reopening is how a closed site is opened again.
func reopening(name, reason string) string {
	budget := fmt.Sprintf("'farcast publish budget %s <USD a month>'", name)
	switch reason {
	case kernel.StopReasonPublicMeter:
		return fmt.Sprintf("Somebody may have taken the visitors' entrance over. So first run 'farcast redeploy %s', then 'farcast publish rekey %s', and then %s", name, name, budget)
	case kernel.StopReasonPublicMeterSilent:
		return fmt.Sprintf("%s opens it again. If this happens a second time, run 'farcast redeploy %s'", budget, name)
	case kernel.StopReasonPublicLimit:
		return fmt.Sprintf("Raise the limit with 'farcast kernel deploy %s --cost-limit <USD>', and then %s opens it again", name, budget)
	}
	return budget + " opens it again"
}

// reopeningAfter is reopening in the result of a command that has done one of its
// steps: 'farcast redeploy', or 'farcast publish rekey' when rekeyed.
func reopeningAfter(name, reason string, rekeyed bool) string {
	if reason != kernel.StopReasonPublicMeter {
		return reopening(name, reason)
	}
	if rekeyed {
		return fmt.Sprintf("Somebody may have taken the visitors' entrance over. If you ran 'farcast redeploy %s' before this command, 'farcast publish budget %s <USD a month>' comes next. If not, run it now, then this command again, and then that one", name, name)
	}
	return fmt.Sprintf("Somebody may have taken the visitors' entrance over, and it is replaced now. So run 'farcast publish rekey %s' next, and then 'farcast publish budget %s <USD a month>'", name, name)
}

// partLines are the two parts that every public hostname needs. When nothing is
// public they are named only while they still run.
func (k *publicLook) partLines() []checkLine {
	var out []checkLine
	for _, part := range []struct {
		what, deployment string
		line             func(checkLine, cluster.Workload) checkLine
	}{
		{"visitors_entrance", deploy.Entrance, k.entranceLine},
		{"certificate_renewer", deploy.Renewer, k.renewerLine},
	} {
		l := checkLine{What: part.what, State: checkRight}
		w, there := k.parts[part.deployment]
		switch {
		case k.partsErr != nil:
			l.State, l.Says = checkUnknown, "it could not be read: "+k.failed(k.partsErr)
		case k.record == nil:
			l.State, l.Says = checkUnknown, fmt.Sprintf("%d of %d copies ready", w.Ready, w.Desired)
		case !k.opened() && w.Desired == 0 && (part.deployment != deploy.Entrance || !k.balanced()):
			continue
		case !k.opened():
			l = k.leftRunning(l, part.deployment)
		case !there:
			l.State, l.Says, l.Next = checkWrong, "it is not there", fmt.Sprintf("'farcast redeploy %s' brings it back", k.meta.Name)
			l = consequence(l, part.deployment)
		default:
			l = part.line(l, w)
		}
		out = append(out, l)
	}
	return out
}

// consequence is what follows from a part that does not run.
func consequence(l checkLine, deployment string) checkLine {
	if deployment == deploy.Entrance {
		l.Says, l.Warning = l.Says+", so visitors cannot come in", publicNotServed
	} else {
		l.Says, l.Warning = fmt.Sprintf(msgCheckNoRenewer, l.Says), renewerDown
	}
	return l
}

// balanced reports whether TechnoCore sees a load balancer for visitors. After
// the last `publish rm` the Service is still there without one ("internal"). When
// TechnoCore could not look, nobody says that there is one: the block that gives
// the address back looks for itself, and keeps an address that is in use.
func (k *publicLook) balanced() bool {
	return k.seen() != nil && k.guard.cp.Observed.PublicCarrier == string(kernel.CarrierLoadBalancer)
}

// entranceLine is about an entrance that is there, beside an open route.
func (k *publicLook) entranceLine(l checkLine, w cluster.Workload) checkLine {
	switch state, reason := k.guard.site(); {
	case w.Desired == 0 && state == lease.Closed:
		l.State, l.Says, l.Next = checkWrong, "TechnoCore has stopped it", reopening(k.meta.Name, reason)
		if k.publicSide().Warning != publicNotServed {
			// Else that line says that visitors cannot come in, and why.
			l = consequence(l, deploy.Entrance)
		}
	case w.Desired == 0:
		l.State, l.Says, l.Next = checkWrong, "it has no copy", fmt.Sprintf("'farcast publish budget %s <USD a month>' starts it again", k.meta.Name)
		l = consequence(l, deploy.Entrance)
	case w.Ready == 0:
		l.State, l.Says = checkWaiting, "no copy is ready"
		l = consequence(l, deploy.Entrance)
	case k.redeployStopped():
		l.State, l.Warning = checkWrong, redeployUnfinished
		l.Says, l.Next = fmt.Sprintf(msgCheckOldKeys, plan.Time(k.seen().OldKeysSince)), fmt.Sprintf(msgCheckAgainNow, k.meta.Name)
		switch {
		case state == lease.Open && k.seen().Leased == 0 && !k.blind():
			l.Says += msgCheckNoLease
		case state != lease.Closed:
			l.Says, l.Next = l.Says+msgCheckOldKeysEnd, l.Next+msgCheckNoRestart
		}
	case k.entranceBehind() && k.seen().EntranceRevision == 0:
		l.State, l.Says = checkWaiting, "it runs, and at TechnoCore's last look it gave no usable answer, or had not read the route record yet. If that stays, its lease ends within some minutes, and visitors cannot come in"
	case k.entranceBehind():
		l.State, l.Says = checkWaiting, "it runs, and has not said yet that it knows the last change. It reads that by itself, usually within a minute"
	default:
		l.Says = "it runs"
	}
	return l
}

// entranceBehind reports whether a visitors' entrance works with an older record
// than this one. TechnoCore asks it, and cannot when it has no keys itself.
func (k *publicLook) entranceBehind() bool {
	p := k.seen()
	return p != nil && p.Leased > 0 && p.LeaseKeys != kernel.NoLeaseKeys && p.Revision >= k.record.Revision && p.EntranceRevision < uint64(k.record.Revision)
}

// redeployStopped reports whether an entrance runs for too long with keys that
// are not the newest. The time is TechnoCore's own.
func (k *publicLook) redeployStopped() bool {
	p := k.seen()
	return p != nil && !p.OldKeysSince.IsZero() && k.guard.at.Sub(p.OldKeysSince) > redeployTakes
}

// leftRunning is a part that still runs although nothing is public.
func (k *publicLook) leftRunning(l checkLine, deployment string) checkLine {
	toRevoke, until := 0, time.Time{}
	for _, a := range k.status.Applications {
		for _, c := range a.Closed {
			toRevoke += c.ToRevoke
			if c.Until.After(until) {
				until = c.Until.Time
			}
		}
	}
	switch {
	case deployment == deploy.Renewer && toRevoke > 0 && k.renewerSilent():
		// Neither 'redeploy' nor 'rm' brings it back while nothing is open.
		l.State, l.Says = checkWrong, fmt.Sprintf("%s, and it has written nothing since %s. Not revoked yet: %s of closed hostnames, good until %s at the latest",
			k.renewerRuns(), plan.Time(k.status.Looked.Time), plural(toRevoke, "certificate", "certificates"), plan.Time(until))
		if !k.renewerNoPod {
			l.Next = fmt.Sprintf("'farcast logs %s %s --namespace %s' shows what it writes", k.meta.Name, deploy.Renewer, routes.Namespace)
		}
		return l
	case deployment == deploy.Renewer && toRevoke > 0 && k.renewerSinceErr != nil:
		l.State, l.Says = checkUnknown, fmt.Sprintf("%s. Not revoked yet: %s of closed hostnames", k.renewerStart(), plural(toRevoke, "certificate", "certificates"))
		return l
	case deployment == deploy.Renewer && toRevoke > 0:
		l.State, l.Says = checkWaiting, "it still runs, because certificates of closed hostnames have to be revoked"
	case deployment == deploy.Renewer && k.statusErr != nil:
		l.State, l.Says = checkUnknown, "it still runs although nothing is public. Nobody knows whether certificates still have to be revoked: "+k.statusFailed()
	case k.stands() == publicNotRead:
		l.State, l.Says = checkWrong, "it still runs although the route record names nothing public, and it costs money"
	default:
		l.State, l.Says = checkWrong, "it still runs although nothing is public, and it costs money"
	}
	if w := k.parts[deployment]; w.Desired == 0 {
		l.Says = "its load balancer is still there although nothing is public, and it costs money"
	}
	l.Next = fmt.Sprintf(msgCheckLeftover, k.meta.Name)
	return l
}

// renewerRuns is what is there of a certificate renewer that should run.
func (k *publicLook) renewerRuns() string {
	switch {
	case k.parts[deploy.Renewer].Ready > 0:
		return "it runs"
	case k.renewerNoPod:
		return "it has no Pod"
	}
	return "no copy is ready"
}

// renewerStart is what is said when its record is old, or still empty, and
// nobody could see whether it has only begun.
func (k *publicLook) renewerStart() string {
	looked := "its record is still empty"
	if !k.status.Looked.IsZero() {
		looked = "it looked last at " + plan.Time(k.status.Looked.Time)
	}
	return fmt.Sprintf("%s, and %s. Nobody could see when it was started: %s", k.renewerRuns(), looked, k.failed(k.renewerSinceErr))
}

// renewerLine is about a certificate renewer that is there, beside an open route.
func (k *publicLook) renewerLine(l checkLine, w cluster.Workload) checkLine {
	runs, ready := k.renewerRuns(), checkRight
	if w.Ready == 0 {
		ready = checkWaiting
	}
	switch {
	case w.Desired == 0:
		l.State, l.Says, l.Next = checkWrong, "it has no copy", fmt.Sprintf("'farcast redeploy %s' brings it back", k.meta.Name)
		return consequence(l, deploy.Renewer)
	case k.statusErr != nil:
		l.State, l.Says = checkUnknown, runs+", and "+k.statusFailed()
	case !k.statusThere:
		l.State, l.Says, l.Warning = checkWrong, runs+", and "+msgCheckNoStatus, renewerDown
		l.Next = fmt.Sprintf("'farcast redeploy %s' makes it again", k.meta.Name)
	case k.statusOld() && k.renewerSinceErr != nil:
		l.State, l.Says = checkUnknown, k.renewerStart()
	case k.renewerSilent():
		l.State, l.Says, l.Warning = checkWrong, runs+", and it has written nothing into its record yet", renewerDown
		if !k.status.Looked.IsZero() {
			l.Says = runs + ", and it has written nothing since " + plan.Time(k.status.Looked.Time)
		}
		l.Next = fmt.Sprintf(msgCheckRestart, k.meta.Name)
	case k.status.Looked.IsZero():
		l.State, l.Says = checkWaiting, runs+", and it has not looked yet"
	default:
		l.State, l.Says = ready, runs+", and it looked last at "+plan.Time(k.status.Looked.Time)
		if k.statusOld() {
			l.State = checkWaiting // it has only begun
		}
	}
	return l
}

// statusOld reports whether the renewer's record says how things were, and not
// how they are.
func (k *publicLook) statusOld() bool { return k.now.Sub(k.status.Looked.Time) > renewerSilent }

// renewerSilent reports whether the renewer writes nothing although it had the
// time to.
func (k *publicLook) renewerSilent() bool {
	return k.statusOld() && k.renewerSinceErr == nil && k.now.Sub(k.renewerSince) > renewerSilent
}

// renewerWorks reports whether nothing is known against the renewer.
func (k *publicLook) renewerWorks() bool {
	return !slices.ContainsFunc(k.partLines(), func(l checkLine) bool { return l.What == "certificate_renewer" && l.State == checkWrong })
}

// statusFailed is why the renewer's record says nothing.
func (k *publicLook) statusFailed() string {
	if k.statusThere { // it was read, and cannot be used
		return k.statusErr.Error()
	}
	return "the certificate renewer's record could not be read: " + k.failed(k.statusErr)
}

// certificate is about the certificate of one public hostname.
func (k *publicLook) certificate(hostname string) checkLine {
	l := k.certificateLine(hostname)
	l.hostname = hostname
	h, _ := k.status.Of(hostname)
	works := k.renewerWorks()
	now := works && !k.statusOld() // what its record says holds now
	switch {
	case h.Ends.IsZero():
		if now && orderFailed(h) {
			l.Warning = siteCertificate
		}
	case !k.now.Before(h.Ends.Time), renewalLate(h, k.now):
		if k.now.Before(h.Ends.Time) {
			l.Says += fmt.Sprintf(msgCheckOverdue, plan.Time(h.Renew.Time))
		}
		l.State, l.Warning = checkWrong, siteCertificate
		if !works || now && h.State == certstatus.Good {
			// The renewer does nothing about it, and nothing else says why.
			l.Next = "'farcast redeploy " + k.meta.Name + "' starts the certificate renewer anew"
		}
	case now && !h.Closes.IsZero() && h.State == certstatus.WaitingToRetry && h.Problem != certstatus.NoWrite:
		// A rekey takes this one away soon, and the new one does not come.
		l.Warning = siteCertificate
	}
	return l
}

// orderFailed reports whether the renewer got no certificate when it tried last.
func orderFailed(h certstatus.Hostname) bool {
	return h.State == certstatus.WaitingToRetry || h.Failures > 0
}

// renewalLate reports whether a quarter of the time for renewing a certificate
// is over. That time begins when a third of the certificate's life is left, so
// for one of 90 days this is 22 days before its end, and for one of 47 days 12.
func renewalLate(h certstatus.Hostname, now time.Time) bool {
	return !now.Before(h.Renew.Add(h.Ends.Sub(h.Renew.Time) / 4))
}

// certificateLine is what the renewer says about a hostname.
func (k *publicLook) certificateLine(hostname string) checkLine {
	l := checkLine{What: "certificate", State: checkUnknown}
	switch {
	case k.statusErr != nil:
		l.Says = k.statusFailed()
		return l
	case !k.statusThere:
		l.Says = "the certificate renewer's record is not there, and nothing else says it"
		return l
	}
	h, known := k.status.Of(hostname)
	good, works := known && k.now.Before(h.Ends.Time), k.renewerWorks()
	old := k.statusOld() || !works
	switch {
	case !known || h.State == certstatus.WasClosed:
		l.State, l.Says = checkWaiting, "the certificate renewer has not seen this hostname yet"
		if !works {
			l.State, l.Says = checkUnknown, "the certificate renewer has not seen this hostname, and it does not work now"
		}
		return l
	case good:
		l.State, l.Says = checkRight, "good until "+plan.Time(h.Ends.Time)
	case !h.Ends.IsZero():
		l.State, l.Says = checkWrong, "it ended at "+plan.Time(h.Ends.Time)
	case old:
		l.Says = "the certificate renewer has written nothing since " + plan.Time(k.status.Looked.Time)
		return l
	case orderFailed(h):
		l.State, l.Says = checkWaiting, "there is none"
	default:
		l.State, l.Says = checkWaiting, "there is none yet"
	}
	if old {
		// What the renewer was about to do then says nothing about now.
		l.Says += ", as the renewer saw it at " + plan.Time(k.status.Looked.Time)
		return l
	}
	stuck := h.State == certstatus.WaitingToRetry && h.Problem == certstatus.NoWrite
	switch replaced := h.Closes.IsZero() && h.ToRevoke > 0 && k.status.Rekey >= k.record.Rekey; {
	case !good || h.Rekey >= k.record.Rekey:
	case replaced && stuck:
		// The count is from before the renewer was stuck.
		l.State = checkWaiting
		l.Says += ". The renewer cannot read or write the application's certificates. So nobody can say now whether this one is from before the last rekey, and whether the older ones are revoked"
	case replaced:
		// The new one is in use. The renewer counts a rekey as done only when
		// nothing is left to revoke, 10 minutes later or more.
		l.State = checkWaiting
		l.Says += ". Not revoked yet: " + plural(h.ToRevoke, "older certificate", "older certificates") + ", from before the last rekey"
	default:
		l.State = checkWaiting
		switch l.Says += ", from before the last rekey"; {
		case stuck:
			l.Says += ". It stays in use, and nobody revokes it, for as long as the renewer cannot write"
		case h.Closes.IsZero():
			l.Says += ". The renewer replaces it"
		default:
			l.Says += ". The renewer replaces it, and takes it away at " + plan.Time(h.Closes.Time) + " also when there is no new one by then"
		}
	}
	switch h.State {
	case certstatus.Good:
		if good && h.CAA != "" && h.CAA != dnsrecords.Right {
			l.State = checkWaiting
			l.Says += ". The visitors' entrance opens the hostname only while the CAA record is right, and inside the instance it is not, or not yet: " + k.renewerSees(h)
		}
		return l
	case certstatus.WaitingForDNS:
		l.State = checkWaiting
		l.Says += ". The renewer waits for DNS: " + k.renewerSees(h)
		l.Next = cmp.Or(l.Next, "When DNS is right, the renewer orders the certificate by itself some minutes later")
	case certstatus.Settling:
		l.Says += ". Both DNS records are right since " + plan.Time(h.Right.Time) + ", and the renewer gives the authority some minutes to see them too"
	case certstatus.WaitingForTurn:
		l.Says += ". The renewer orders for other hostnames first"
	case certstatus.Ordering:
		l.Says += ". The renewer is ordering one"
	case certstatus.WaitingToRetry:
		p := problemWords[h.Problem]
		l.State, l.Says, l.Next = checkWrong, l.Says+". The last try failed: "+p.says, strings.ReplaceAll(p.next, "%s", k.meta.Name)
		if stuck {
			l.Next = "If it stays so: " + cannotWrite(k.meta.Name, k.record, hostname)
		}
	}
	if !h.Next.IsZero() && h.Next.After(k.now) {
		l.Says += ". It goes on at " + plan.Time(h.Next.Time)
	}
	return l
}

// renewerSees is what DNS shows inside the instance. It can differ from what
// this machine sees.
func (k *publicLook) renewerSees(h certstatus.Hostname) string {
	word := func(s dnsrecords.State) string {
		return strings.ReplaceAll(string(cmp.Or(s, "no answer")), "_", " ")
	}
	return "it sees " + word(h.CAA) + " for the CAA record, and " + word(h.TXT) + " for the TXT record"
}

// problemWords is the renewer's closed list of problems in the operator's words.
var problemWords = map[certstatus.Problem]struct{ says, next string }{
	certstatus.NoWay:          {"the certificate authority cannot be reached. FatLine does not let the renewer through yet, or the authority is down", "The renewer tries again by itself. If a 'farcast publish rekey %s --account' was stopped, run it again: it finishes its work"},
	certstatus.NoMethod:       {"the authority does not offer to check this hostname by its standing TXT record", "The authority may have changed how it checks. Look for a newer farcast"},
	certstatus.Refused:        {"the authority looked, and says that this account may not have a certificate for the hostname", "When both records are right here, the authority may still see an older answer for some hours. If it stays so for a day, it may want another form of the TXT record, which only a newer farcast knows"},
	certstatus.TheirDNS:       {"the authority got no answer from the DNS servers of the hostname", "If it stays so, ask your DNS provider"},
	certstatus.Account:        {"the authority does not accept this instance's account or its key", "'farcast publish rekey %s --account' makes a new account. All DNS records change with it"},
	certstatus.Agreement:      {"the authority has a new agreement, and a human has to accept it", "'farcast publish rekey %s --account' shows it and makes a new account. All DNS records change with it"},
	certstatus.NoKey:          {"the renewer does not have the key of the account that the route record names. Kubernetes brings it a minute or two after farcast has written it", "If it stays so, 'farcast publish rekey %s --account' makes a new account. All DNS records change with it"},
	certstatus.TooMany:        {"the authority says that there were too many orders", ""},
	certstatus.OwnLimit:       {"the renewer has used up the orders that it allows itself in a day", ""},
	certstatus.TooSlow:        {"the authority did not finish in time", ""},
	certstatus.BadCertificate: {"what the authority sent is not a certificate that a browser accepts for this hostname", "If it stays so, look for a newer farcast"},
	certstatus.NoWrite:        {"the certificate could not be written into the cluster, so nothing is ordered", ""},
	certstatus.Other:          {"something else went wrong", "If it stays so, 'farcast redeploy %s' starts the renewer anew"},
}

// ---------------------------------------------------------------- the warnings

// warnings are the lines that every command prints which shows the instance or
// changes it. There is none where nothing is public. Of the things that could
// not be read, the first one stands for all.
func (k *publicLook) warnings() []checkLine {
	switch k.stands() {
	case publicNever, publicNothingOpen:
		return nil
	case publicLost, publicNotRead:
		l, _ := k.recordLine()
		return []checkLine{l}
	}
	lines := k.lines()
	for _, r := range k.record.Routes {
		if l := k.certificate(r.Hostname); l.Warning != "" {
			lines = append(lines, l)
		}
	}
	var out []checkLine
	unknown := false
	for _, l := range lines {
		if l.Warning == "" {
			if l.State != checkUnknown || unknown {
				continue
			}
			unknown = true
		}
		out = append(out, l)
	}
	return out
}

// more is the next step of a warning that has none of its own. It is "" where
// 'publish check' would not say more: it needs the instance's reader, and ends
// with the same refusal when that one may not read the route record.
func (k *publicLook) more() string {
	if k.as != kube.Reader || k.recordErr != nil && !errors.Is(k.recordErr, context.DeadlineExceeded) {
		return ""
	}
	return fmt.Sprintf(msgCheckMore, k.meta.Name)
}

// warning is the line as a sentence that stands alone. more is what it ends with
// when the line has no next step.
func (l checkLine) warning(instance, more string) string {
	what := fmt.Sprintf("the %s of instance %q", checkNames[l.What], instance)
	if l.hostname != "" {
		what = fmt.Sprintf("the %s of https://%s on instance %q", checkNames[l.What], l.hostname, instance)
	}
	out := fmt.Sprintf("%s: %s.", what, strings.TrimSuffix(l.Says, "."))
	if next := cmp.Or(l.Next, more); next != "" {
		out += " " + next + "."
	}
	return out
}

// said are the warnings in words, one sentence each. A command is not told to
// run itself: a warning whose next step begins with it is left out.
func (k *publicLook) said() []string {
	var out []string
	for _, l := range k.warnings() {
		if _, next, _ := strings.Cut(l.Next, "'"); k.running == "" || !strings.HasPrefix(next, k.running) {
			out = append(out, l.warning(k.meta.Name, k.more()))
		}
	}
	return out
}

// publicWarned is a warning in a document in which no other line says which
// hostname it is about.
type publicWarned struct {
	checkLine
	Hostname string `json:"hostname,omitempty"`
}

func (k *publicLook) warned() []publicWarned {
	var out []publicWarned
	for _, l := range k.warnings() {
		out = append(out, publicWarned{checkLine: l, Hostname: l.hostname})
	}
	return out
}

// publicShown is how the public side stands, in the document of a command that
// shows something else. It is empty on an instance that never published.
type publicShown struct {
	State     publicAnswer `json:"public_state,omitempty"`
	Addresses []string     `json:"public_at,omitempty"`
}

func (k *publicLook) shown() publicShown {
	s := publicShown{State: k.stands()}
	switch s.State {
	case publicNever:
		return publicShown{}
	case publicOpen:
		for _, r := range k.record.Routes {
			s.Addresses = append(s.Addresses, "https://"+r.Hostname)
		}
	}
	return s
}

// warn prints the warnings, one line each. Under --events a line has only a
// code, because no line there may name a hostname.
func (k *publicLook) warn(w io.Writer) {
	events := eventsOf(w)
	for _, sentence := range k.said() {
		if events != nil {
			events.warn(warnPublicSide, warningOf{})
			continue
		}
		fprintf(w, "warning: %s\n", terminalText(sentence))
	}
}

// warnsOfPublic is what the help of these commands says of it.
const warnsOfPublic = `When visitors cannot come in, or something else is wrong with what is public on
the instance, a warning on stderr says so.`

// lookBeside is the look of a command whose work is something else. It waits
// only so long, and what it finds, or cannot read, does not stop the command.
func lookBeside(ctx context.Context, rd publicLooker, as kube.Identity, meta *config.InstanceMetadata, now time.Time) publicLook {
	in, stop := context.WithTimeout(ctx, publicLookWait)
	defer stop()
	return lookAtPublic(in, rd, as, meta, now)
}

// warnOfPublic takes that look and prints its warnings at once. running is the
// command, as a line names it when it is the next step, or "".
func warnOfPublic(ctx context.Context, w io.Writer, rd publicLooker, as kube.Identity, meta *config.InstanceMetadata, now time.Time, running string) publicLook {
	k := lookBeside(ctx, rd, as, meta, now)
	k.running = running
	if ctx.Err() == nil { // else the command itself was stopped
		k.warn(w)
	}
	return k
}

// ---------------------------------------------------------------- the images

// differs reports whether a public part runs another image than the one that this
// farcast carries. Two digests say no more than that: nothing here knows which
// is newer. A farcast that was built from source carries none. An image that the
// operator built or named for the part is there on purpose.
func differs(carried carriedComponents, meta *config.InstanceMetadata, of components.Component, image string) bool {
	has, ok := carried.Lookup(of.Name)
	if !carried.Embedded() || !ok || strings.HasSuffix(image, "@"+has.Manifest) {
		return false
	}
	noted := meta.SystemImages[of.Name]
	return noted.Image != image || noted.Origin != config.OriginOperator && noted.Origin != config.OriginNamed
}

// ---------------------------------------------------------------- the address

// heldAddress is a reserved address that the instance may still have, and the
// hostnames that may still lead to it.
type heldAddress struct {
	name, address string // address is "" when nobody here knows the number
	recorded      bool   // the route record names it
	names         []string
	// namesKnown says that these are all. Else the block that gives the address
	// back says that nobody knows them.
	namesKnown bool
}

// heldAddresses are the one that the route record names, and every other that
// this machine showed a block for. Hostnames lead only to the first, those that
// are open and those that were. Without its number nobody can see whether they
// still do, so then they count as not known.
func heldAddresses(d *routes.Document, public *config.Public) []heldAddress {
	var out []heldAddress
	if d != nil && d.AddressName != "" {
		a := heldAddress{name: d.AddressName, address: d.Address, recorded: true}
		// This machine may have reserved it anew since the last site closed. Then
		// it has another number, or one that nobody has said yet.
		if known, here := public.Of(d.AddressName); here && len(d.Routes) == 0 && (known.Line || known.Address == "") {
			a.address = known.Address
		}
		if a.address != "" {
			for _, r := range d.Routes {
				a.names = append(a.names, r.Hostname)
			}
			a.names = append(a.names, d.Former...)
			a.namesKnown = len(a.names) > 0
		}
		out = append(out, a)
	}
	if public == nil {
		return out
	}
	for _, a := range public.Addresses {
		if len(out) == 0 || out[0].name != a.Name {
			out = append(out, heldAddress{name: a.Name, address: a.Address})
		}
	}
	return out
}
