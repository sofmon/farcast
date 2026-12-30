package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// What costs says of the public side (ADR 0026 decision 10). There are two
// levels: the whole total, which closes the public address at 90% of the limit,
// and what counts for the applications, which alone stops them. So the total can
// pass the limit while applications keep running, and a report that did not say
// so would look like a guard that failed.

// publicCosts is that part of the report, absent while nothing was ever
// published.
type publicCosts struct {
	// Traffic is what the public address sent in the period within its month's
	// budget, TrafficAbove what it sent beyond it, both as TechnoCore counted
	// them, and Billed the part of the confirmed bills for data that strangers
	// sent to it. All three are in the total already.
	Traffic      float64 `json:"traffic"`
	TrafficAbove float64 `json:"traffic_above_budget"`
	Billed       float64 `json:"billed_from_strangers"`
	// TakenOff is how much of the counted traffic was taken off the confirmed
	// bills before they corrected the estimate.
	TakenOff float64 `json:"traffic_taken_off_bills,omitempty"`
	// ForApps is the total without the last two, and AppsLevel the level that
	// alone stops applications, as the kernel holds it.
	ForApps   float64 `json:"total_for_applications"`
	AppsLevel string  `json:"applications_level"`
	// OverLimit is how far the total is over the limit while the applications
	// keep running, and Lever what ends the spending behind it, one of the
	// kernel's lever names, which it names and never takes. Lever is absent
	// where there is no public load balancer to take away.
	OverLimit float64 `json:"over_limit,omitempty"`
	Lever     string  `json:"lever,omitempty"`
}

// publicCostsOf is the report's public part from one checkpoint, or nil on an
// instance that never published. A kernel that only could not read what is
// published has no such part either: nothing says that anything ever was.
func publicCostsOf(cp kernel.Checkpoint, a cost.Accrual, limit float64) *publicCosts {
	seen := cp.Public != nil || cp.Observed.Public != nil && cp.Observed.Public.State != ""
	if !seen && a.Traffic == 0 && a.TrafficAbove == 0 && a.PublicBilled == 0 {
		return nil
	}
	p := &publicCosts{Traffic: a.Traffic, TrafficAbove: a.TrafficAbove, Billed: a.PublicBilled,
		ForApps: a.TotalForApps, AppsLevel: cp.Observed.LevelForApps()}
	for _, bill := range cp.Ledger.Confirmations {
		p.TakenOff += trafficTakenOff(cp.Ledger, bill)
	}
	if totalAloneAtLimit(cp.Observed) {
		p.OverLimit = max(a.Total-limit, 0)
		if c := cp.Observed.PublicCarrier; c == string(kernel.CarrierLoadBalancer) || c == string(kernel.CarrierUnobserved) {
			p.Lever = kernel.LeverPublicCarrier
		}
	}
	return p
}

// routesUnread reports a kernel that has never read what is published and says
// why. Its empty state means that it does not know, not that nothing is.
func routesUnread(cp kernel.Checkpoint) bool {
	o := cp.Observed.Public
	return cp.Public == nil && o != nil && o.State == "" && len(o.Problems) > 0
}

// readOnce gives the look the checkpoint that the report was made from, so the
// two never speak of different ones.
type readOnce struct {
	publicLooker
	checkpoint string
}

func (r readOnce) ConfigMapValue(ctx context.Context, namespace, name, key string) (string, bool, error) {
	if namespace == tcdeploy.DefaultNamespace && name == kernel.DefaultCheckpointName && key == kernel.CheckpointKey() {
		return r.checkpoint, true, nil
	}
	return r.publicLooker.ConfigMapValue(ctx, namespace, name, key)
}

// totalAloneAtLimit reports whether the instance's whole total is at its limit
// and what counts for the applications is not, by the kernel's own two levels.
// Then TechnoCore stops no application. A level this build does not know is not
// taken for one below the limit.
func totalAloneAtLimit(o kernel.Observation) bool {
	apps := o.LevelForApps()
	return o.Level == cost.LevelReached.String() && apps != o.Level && levelOf(apps) != stateUnknown
}

// writePublicTotals is the public part's lines among the totals.
func (r costsResult) writePublicTotals(w io.Writer) {
	p, cur := r.Public, r.Currency
	if p == nil {
		return
	}
	of := ""
	if l := r.Assessment.Limit; l > 0 {
		of = fmt.Sprintf("%.0f%% of the limit, ", p.ForApps/l*100)
	}
	fprintf(w, "  for apps   %s %8.2f  %s%s; this alone decides whether applications are stopped\n", cur, p.ForApps, of, terminalText(p.AppsLevel))
	if !totalAloneAtLimit(r.Observed) {
		return
	}
	fprintf(w, "\nThe total is %s %.2f over the limit, and your applications keep running: %s %.2f of it\n", cur, p.OverLimit, cur, max(r.Total-p.ForApps, 0))
	fprintf(w, "is for data that strangers sent to the public address, or for its traffic above the\n")
	fprintf(w, "month's budget, and neither counts toward stopping them.\n")
	if p.Lever == "" {
		fprintf(w, "There is no public load balancer left to take away.\n")
		return
	}
	fprintf(w, "Data that strangers send costs money even while the address is closed. What ends it is to\n")
	fprintf(w, "%s: that is 'farcast publish rm' with --everything.\n", kernel.LeverText(p.Lever))
}

// called is how TechnoCore had it at its last look, in a sentence, or "".
func (r costsResult) called() string {
	o := r.Observed.Public
	if o == nil || o.State == "" {
		return ""
	}
	at, why := "", ""
	if r.stale {
		at = ", at " + plan.Time(r.Observed.At) + ","
	}
	if o.State == string(lease.Closed) {
		why = closedBecause(o)
	}
	return fmt.Sprintf(" At its last look%s TechnoCore called it %s%s.", at, terminalText(o.State), why)
}

// closedBecause is since when and why TechnoCore keeps the public side closed.
func closedBecause(o *kernel.PublicObservation) string {
	since := ""
	if !o.Since.IsZero() {
		since = " since " + o.Since.UTC().Format("2006-01-02 15:04")
	}
	return fmt.Sprintf("%s, because %s", since, terminalText(kernel.StopReasonText(o.Reason)))
}

// writeAddresses is the line about the public address where TechnoCore's word is
// not enough: the route record says something else, or that word is old. It
// reports whether there is one. TechnoCore takes a record that nobody can use
// for none, or has not seen the last change.
func (r costsResult) writeAddresses(w io.Writer) bool {
	state := ""
	if r.Observed.Public != nil {
		state = r.Observed.Public.State
	}
	switch {
	case r.State == publicLost:
		fprintf(w, "\nThe public address: not known, because the route record is lost or damaged.%s\n", r.called())
	case r.State == publicNotRead:
		fprintf(w, "\nThe public address: not known, because this farcast could not read what is published.%s\n", r.called())
	case r.State == publicNothingOpen:
		before := ""
		if state == string(lease.Closed) {
			before = r.called()
		}
		fprintf(w, "\nThe public address: nothing is published now.%s\n", before)
	case r.State == publicOpen && state == "":
		fprintf(w, "\nThe public address: %s. TechnoCore has not seen it yet.\n", strings.Join(r.Addresses, ", "))
	case r.State == publicOpen && r.stale:
		fprintf(w, "\nThe public address: %s. How it stands now is not known.%s\n", strings.Join(r.Addresses, ", "), r.called())
	default:
		return false
	}
	return true
}

// writeState is the line where they do say the same.
func (r costsResult) writeState(w io.Writer, o *kernel.PublicObservation) {
	switch o.State {
	case "":
		if r.routesUnread {
			fprintf(w, "\nThe public address: not known.\n")
			break
		}
		fprintf(w, "\nThe public address: nothing is published now.\n")
	case string(lease.Open):
		switch {
		case r.blind:
			fprintf(w, "\nThe public address: open, but TechnoCore could not see the visitors' entrance at its last look, so nobody knows whether visitors are served.\n")
		case o.Pods == 0:
			fprintf(w, "\nThe public address: open, but no copy of the visitors' entrance is running, so nobody is served.\n")
		case o.Leased == 0:
			fprintf(w, "\nThe public address: open, but no copy of the visitors' entrance may serve now.\n")
		default:
			fprintf(w, "\nThe public address: open\n")
		}
	case string(lease.Resting):
		fprintf(w, "\nThe public address: resting until midnight UTC, because a tenth of the month's budget was used in one day.\n")
	case string(lease.Closed):
		fprintf(w, "\nThe public address: closed%s. It stays closed until you open it again", closedBecause(o))
		if o.Reason == kernel.StopReasonPublicBudget {
			fprintf(w, ", also in a new month")
		}
		fprintln(w, ".")
	default:
		fprintf(w, "\nThe public address: %s\n", terminalText(o.State))
	}
}

// writePublic is the state of the public side.
func (r costsResult) writePublic(w io.Writer) {
	if r.Public == nil {
		r.writeAddresses(w)
		return
	}
	p, cur := r.Public, r.Currency
	o := r.Observed.Public
	if o == nil {
		o = &kernel.PublicObservation{}
	}
	if !r.writeAddresses(w) {
		r.writeState(w, o)
		if len(r.Addresses) > 0 {
			fprintf(w, "  %s\n", strings.Join(r.Addresses, ", "))
		}
	}
	if o.Reason == kernel.StopReasonPublicMeter {
		fprintf(w, "  for one Pod the count said %s, and it was allowed %s\n", sentText(o.StopSentBytes), sentText(o.StopAllowedBytes))
	}
	if o.BudgetUSD > 0 || o.MonthUSD > 0 {
		fprintf(w, "  %-9s  %s %8.2f  of the month's budget of %s %.2f for public traffic", terminalText(o.Month), cur, o.MonthUSD, cur, o.BudgetUSD)
		if o.MonthOver > 0 {
			fprintf(w, "; %s %.2f of it above the budget", cur, o.MonthOver)
		}
		fprintln(w)
	}
	if o.DayUSD > 0 {
		fprintf(w, "  %-9s  %s %8.2f  of it on that day; a tenth of the month's budget in one day makes the address rest\n", terminalText(o.Day), cur, o.DayUSD)
	}
	fprintf(w, "  traffic    %s %8.2f  counted in this period, within the month's budget\n", cur, p.Traffic)
	if p.TrafficAbove > 0 {
		fprintf(w, "  above it   %s %8.2f  counted in this period, and never toward stopping applications\n", cur, p.TrafficAbove)
	}
	if p.Billed > 0 {
		fprintf(w, "  strangers  %s %8.2f  billed for data that strangers sent to it, and never toward stopping applications\n", cur, p.Billed)
	}
	if cents(p.TakenOff) > 0 {
		fprintf(w, "  off bills  %s %8.2f  of the counted traffic was taken off the confirmed bills before they corrected the estimate\n", cur, p.TakenOff)
	}
	if o.SilentSeconds > 0 {
		fprintf(w, "  the separate meter did not answer for %s today\n", time.Duration(o.SilentSeconds*float64(time.Second)).Round(time.Second))
	}
	for _, problem := range o.Problems {
		fprintf(w, "  %s\n", terminalText(problem))
	}
}

// sentText is a number of bytes as a program said it. No Pod sends a pebibyte
// between two looks, so such a number is not repeated as if it were one.
func sentText(n uint64) string {
	if n >= 1<<50 {
		return "a number that cannot be true"
	}
	return humanBytes(int64(n))
}

// writeUnusable says what the kernel could not read or use: on every instance,
// and only when something is wrong.
func (r costsResult) writeUnusable(w io.Writer) {
	if r.Public == nil && r.routesUnread {
		fprintf(w, "\nThe kernel does not know whether anything is published:\n")
		for _, problem := range r.Observed.Public.Problems {
			fprintf(w, "  %s\n", terminalText(problem))
		}
	}
	if r.Observed.PublicCarrier == string(kernel.CarrierUnobserved) {
		fprintf(w, "\nThe kernel could not read the public address's Service, so it is billing a load balancer as present.\n")
	}
	if e := r.Observed.ConfirmationsErr; e != "" {
		fprintf(w, "\n%s.\n", terminalText(e)) // a whole sentence of the kernel's own
	}
}
