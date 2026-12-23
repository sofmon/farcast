package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// configMapReader is the slice of the cluster client a cost report needs.
type configMapReader interface {
	ConfigMapValue(ctx context.Context, namespace, name, key string) (string, bool, error)
}

type costsCommand struct {
	// newCluster opens the cluster as the instance's reader (ADR 0023 M2.4).
	newCluster func(clusterRef) (configMapReader, error)
}

func (*costsCommand) Name() string { return "costs" }
func (*costsCommand) Synopsis() string {
	return "Show spending and distance to the cost limit"
}

func (*costsCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast costs <instance>

What the instance has spent this period, broken down by application, and how
far it is from its limit.

Two figures, not one (ADR 0009). 'expected' is metered locally from Pod
requests in real time and is what protective action fires on. 'confirmed' is
the provider's own number for a window that has closed, arrives about a day
later, and never drives an action — it corrects 'expected' and calibrates the
model behind it, within a clamp.

Every figure comes from the kernel's own checkpoint rather than being modelled
again here, so what is shown is what enforcement is acting on. It is as recent
as the last checkpoint, and says when that was.

The load-balancer carrier is metered as instance overhead: it counts against
the limit and is shown on its own, never inside an application's share,
because no application can be stopped to remove it. Some charges the kernel
cannot see from inside the cluster at all — carrier data, bucket storage and
operations, registry storage — and the report names them every time; only
'confirmed' catches those.

Applications are named by namespace and name, as the kernel keys them. A
figure with no namespace was accrued before the kernel recorded namespaces,
and is shown as it was kept. It also lists the applications the kernel has
stopped to contain cost, as it last recorded them, and says when it has
reached the instance floor: every application stopped and spending still
over, with the levers that remain — which the kernel names and never takes.`)
}

func (c *costsCommand) SetFlags(*flag.FlagSet) {}

func (c *costsCommand) ensureDefaults() {
	if c.newCluster == nil {
		c.newCluster = func(r clusterRef) (configMapReader, error) {
			// A refusal returns a nil reader, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openCluster(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
}

func (c *costsCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("costs takes one instance argument")
	}
	name := args[0]
	c.ensureDefaults()

	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	if meta.Kernel == nil || !meta.Kernel.Deployed {
		return fmt.Errorf("instance %q has no kernel, so nothing is metering it; run 'farcast kernel deploy %s'", name, name)
	}

	cl, err := c.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	raw, found, err := cl.ConfigMapValue(ctx, deploy.DefaultNamespace, kernel.DefaultCheckpointName, kernel.CheckpointKey())
	if err != nil {
		return readerRefused(fmt.Errorf("read the kernel's ledger: %w", err), meta)
	}
	if !found {
		return fmt.Errorf("the kernel in %q has not checkpointed yet; it writes one within a few minutes of starting", name)
	}
	cp, ledger, err := decodeCheckpoint(raw)
	if err != nil {
		return err
	}

	accrual := ledger.Accrued()
	start, end := ledger.Period()
	now := time.Now().UTC()

	// Assessed against the limit the KERNEL holds, not the one recorded here.
	// When they differ the cluster is still acting on its own, and a report
	// that quietly used the local figure would describe an enforcement that
	// is not happening.
	limit := cp.Observed.Limit
	if limit <= 0 {
		limit = meta.CostLimit.Amount
	}
	res := costsResult{
		Instance: name, Currency: currencyOf(meta), Region: meta.Region,
		Period: meta.CostLimit.Period, PeriodStart: start, PeriodEnd: end,
		Expected: accrual.Expected, Confirmed: accrual.Confirmed, Total: accrual.Total,
		HasConfirmation: accrual.HasConfirmation, ConfirmedThrough: accrual.ConfirmedThrough,
		Calibration: accrual.Calibration,
		// Projected as the kernel projects it: a GPU window that is open now
		// closes in minutes or hours, and its rate is not the month's.
		Assessment:    cost.Assess(accrual.Total, limit, cp.Observed.RateHourlyUSD-cp.Observed.Windows, now, end),
		Observed:      cp.Observed,
		ObservedAgo:   since(cp.Observed.At),
		RecordedLimit: meta.CostLimit.Amount,
		Apps:          appSpend(ledger.ByApp()),
		Overhead:      overheadSpend(ledger.ByOverhead()),
		RecordsStops:  cp.RecordsStops(),
		Stops:         cp.Stops,
		Floor:         cp.Floor,
	}
	for _, d := range accrual.Discrepancies {
		res.Discrepancies = append(res.Discrepancies, d.String())
	}
	return env.Printer.Print(res)
}

// decodeCheckpoint reads the kernel's checkpoint the one way 'costs' and
// 'world' both read it: decoded by the kernel's own decoder, its version
// checked against the range this build reads, and its ledger restored
// through the validating path.
//
// A version this build does not read is marked version_skew, and a value that
// is not a checkpoint at all document_unreadable — the read returned
// something, and it was not what the kernel writes. An older kernel's checkpoint is read:
// its spending is keyed by bare name, and it records no stops.
func decodeCheckpoint(raw string) (kernel.Checkpoint, *cost.Ledger, error) {
	cp, err := kernel.DecodeCheckpoint([]byte(raw))
	if errors.Is(err, kernel.ErrCheckpointVersion) {
		return cp, nil, withKind(kindVersionSkew, fmt.Errorf(
			"the kernel wrote ledger version %d and this build reads versions %d to %d; one of them is older than the other",
			cp.Version, kernel.OldestCheckpointVersion, kernel.CheckpointVersion))
	}
	if err != nil {
		return cp, nil, withKind(kindDocumentUnreadable, fmt.Errorf("decode the kernel's ledger: %w", err))
	}
	ledger, err := cost.Restore(cp.Ledger)
	if err != nil {
		return cp, nil, fmt.Errorf("restore the kernel's ledger: %w", err)
	}
	return cp, ledger, nil
}

// legacyNote is what a figure the kernel keyed by bare name says: it was
// accrued before the kernel recorded namespaces, and which namespace ran it
// was never written down.
const legacyNote = "accrued before the kernel recorded namespaces"

// appSpend splits the ledger's keys into namespace and name. A bare key —
// from a kernel older than namespaced spending, carried into this period —
// keeps an empty namespace and says why, rather than being given one.
func appSpend(byApp map[string]float64) []appCost {
	out := make([]appCost, 0, len(byApp))
	for key, usd := range byApp {
		ns, name, qualified := kernel.SplitAppKey(key)
		if name == "" {
			name = "(unattributed)"
		}
		c := appCost{Namespace: ns, Name: name, USD: usd}
		if !qualified {
			c.Note = legacyNote
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].USD != out[j].USD {
			return out[i].USD > out[j].USD
		}
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// appCost is one application's accrual: by namespace and name, or by name
// alone with a note when the kernel accrued it before recording namespaces.
type appCost struct {
	Namespace string  `json:"namespace"`
	Name      string  `json:"name"`
	USD       float64 `json:"usd"`
	Note      string  `json:"note,omitempty"`
}

// label is the application as the report names it.
func (c appCost) label() string {
	if c.Namespace == "" {
		return c.Name
	}
	return kernel.AppKey(c.Namespace, c.Name)
}

// overheadSpend is the instance-level charges, which no namespace owns.
func overheadSpend(byItem map[string]float64) []overheadCost {
	out := make([]overheadCost, 0, len(byItem))
	for name, usd := range byItem {
		out = append(out, overheadCost{Name: name, USD: usd})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].USD != out[j].USD {
			return out[i].USD > out[j].USD
		}
		return out[i].Name < out[j].Name
	})
	return out
}

type overheadCost struct {
	Name string  `json:"name"`
	USD  float64 `json:"usd"`
}

type costsResult struct {
	Instance string `json:"instance"`
	Currency string `json:"currency"`
	// Region is carried so the report can say when its prices are not this
	// instance's prices.
	Region      string    `json:"region,omitempty"`
	Period      string    `json:"period,omitempty"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`

	Expected         float64   `json:"expected"`
	Confirmed        float64   `json:"confirmed"`
	Total            float64   `json:"total"`
	HasConfirmation  bool      `json:"has_confirmation"`
	ConfirmedThrough time.Time `json:"confirmed_through,omitzero"`
	Calibration      float64   `json:"calibration"`

	Assessment    cost.Assessment    `json:"assessment"`
	Observed      kernel.Observation `json:"observed"`
	ObservedAgo   string             `json:"observed_ago,omitempty"`
	RecordedLimit float64            `json:"recorded_limit,omitempty"`

	Apps []appCost `json:"apps,omitempty"`
	// Overhead is the instance-level spending no application owns — today the
	// load-balancer carrier.
	Overhead      []overheadCost `json:"overhead,omitempty"`
	Discrepancies []string       `json:"discrepancies,omitempty"`

	// RecordsStops is false for a checkpoint from a kernel that kept no
	// record of its stops: there, no stops listed is not "none were made".
	RecordsStops bool `json:"records_stops"`
	// Stops are the applications the kernel scaled to zero, as it last
	// recorded them, each with its reason: "cost_guard", or "longest_window"
	// for a GPU window that outlived its bound. A record ends when the kernel next sees the
	// workload running again or gone, so one brought back since the
	// checkpoint can still be listed.
	Stops []kernel.Stop `json:"stops,omitempty"`
	// Floor is set when the kernel has reached the instance floor.
	Floor *kernel.Floor `json:"floor,omitempty"`
}

func (r costsResult) Human(w io.Writer) error {
	cur := r.Currency
	fprintf(w, "Spending in %q", r.Instance)
	if r.Period != "" {
		fprintf(w, " — %s period", r.Period)
	}
	fprintf(w, ", %s to %s\n\n", r.PeriodStart.Format("2006-01-02"), r.PeriodEnd.Format("2006-01-02"))

	fprintf(w, "  expected   %s %8.2f  metered locally from Pod requests, in real time\n", cur, r.Expected)
	if r.HasConfirmation {
		fprintf(w, "  confirmed  %s %8.2f  the provider's own figure, through %s\n",
			cur, r.Confirmed, r.ConfirmedThrough.Format("2006-01-02 15:04"))
	} else {
		// Never printed as a confirmed zero. A missing feed and a period that
		// genuinely cost nothing look identical in a number and are not the
		// same thing (ADR 0009 decision 5).
		fprintf(w, "  confirmed  %8s      the provider has confirmed nothing yet\n", "—")
	}
	fprintf(w, "  total      %s %8.2f  what enforcement compares against the limit\n", cur, r.Total)

	a := r.Assessment
	if a.Limit > 0 {
		fprintf(w, "  limit      %s %8.2f  %.0f%% of it, %s\n", cur, a.Limit, a.Fraction*100, a.Level.String())
		fprintf(w, "  remaining  %s %8.2f\n", cur, max(a.Limit-a.Total, 0))
	} else {
		fprintf(w, "  limit      none recorded — nothing will be stopped\n")
	}

	if r.RecordedLimit > 0 && a.Limit > 0 && r.RecordedLimit != a.Limit {
		fprintf(w, "\nThe kernel is enforcing %s %.2f; this machine has %s %.2f recorded.\n",
			cur, a.Limit, cur, r.RecordedLimit)
		fprintf(w, "The cluster acts on its own until 'farcast kernel deploy %s' redeploys it.\n", r.Instance)
	}

	fprintf(w, "\n  rate       %s %.4f/hour across %s",
		cur, r.Observed.RateHourlyUSD, plural(r.Observed.Pods, "pod", "pods"))
	if r.Observed.Overhead > 0 {
		fprintf(w, " and the carrier")
	}
	if c := regionCaveat(r.Region); c != "" {
		fprintf(w, ", %s", c)
	}
	if r.ObservedAgo != "" {
		fprintf(w, ", observed %s ago", r.ObservedAgo)
	}
	fprintln(w)

	if r.Observed.Windows > 0 {
		fprintf(w, "             %s %.4f of it is an open GPU window, which the projection leaves out\n", cur, r.Observed.Windows)
	}

	if a.ProjectedOver {
		fprintf(w, "\nOn course to reach the limit on %s, at %s %.2f for the period.\n",
			a.ProjectedAt.Format("2006-01-02 15:04"), cur, a.Projected)
		fprintf(w, "That is a warning and nothing acts on it: a projection is not spending.\n")
	}

	if len(r.Apps) > 0 {
		fprintf(w, "\nBy application:\n")
		legacy := false
		for _, app := range r.Apps {
			mark := ""
			if app.Namespace == "" {
				mark, legacy = "  *", true
			}
			fprintf(w, "  %-32s %s %8.2f%s\n", app.label(), cur, app.USD, mark)
		}
		if legacy {
			fprintf(w, "  * %s; which namespace ran it was not recorded.\n", legacyNote)
		}
		// Attribution is always local. The provider bills an instance, not an
		// application, so `confirmed` cannot be broken down and saying which
		// figure this is matters.
		fprintf(w, "\nAttribution is from 'expected' only — the provider bills the instance, not\n")
		fprintf(w, "the applications in it, so a confirmed total can never be split this way.\n")
	}
	r.writeStops(w)

	if len(r.Overhead) > 0 {
		fprintf(w, "\nInstance overhead (never attributed to an application):\n")
		for _, o := range r.Overhead {
			fprintf(w, "  %-24s %s %8.2f\n", o.Name, cur, o.USD)
		}
	}
	if r.Observed.Carrier == string(kernel.CarrierUnobserved) {
		fprintf(w, "\nThe kernel could not read the carrier's Service, so it is billing it as present.\n")
	}

	// Always printed. A figure that looks complete is the failure this guards
	// against: these charges reach the bill and never reach 'expected'.
	fprintf(w, "\nNot metered — the kernel cannot see these from inside the cluster:\n")
	for _, fact := range notMeteredFacts() {
		fprintf(w, "  %s\n", fact)
	}
	fprintf(w, "'confirmed' is what catches them.\n")

	if r.Observed.UnknownGPUs > 0 {
		fprintf(w, "\n%s of a kind the kernel has no price for, billed as the dearest machine it knows.\n",
			plural(r.Observed.UnknownGPUs, "GPU pod is", "GPU pods are"))
	}
	if r.Observed.Unclassified > 0 {
		fprintf(w, "\n%s carry no tier label and are protected from a cost shutdown as a result.\n",
			plural(r.Observed.Unclassified, "pod", "pods"))
	}
	if r.Observed.Incomplete {
		fprintf(w, "\nThe kernel could not read every namespace it meters:\n")
		for _, u := range r.Observed.Unreachable {
			fprintf(w, "  %s\n", u)
		}
		fprintf(w, "These figures are a floor, not a total.\n")
	}
	for _, d := range r.Discrepancies {
		fprintf(w, "\nBilling disagrees with the model beyond the clamp; the estimate stands: %s\n", d)
	}
	if r.Calibration != 0 && r.Calibration != 1 {
		fprintf(w, "\nThe local model is calibrated by %.3f against confirmed figures.\n", r.Calibration)
	}
	return nil
}

// writeStops says what the kernel stopped and whether it is at the floor.
func (r costsResult) writeStops(w io.Writer) {
	cur := r.Currency
	if !r.RecordsStops {
		fprintf(w, "\nThis kernel keeps no record of what it stops: an application it stopped\n")
		fprintf(w, "shows as stopped with no reason. 'farcast kernel deploy %s' updates it.\n", r.Instance)
		return
	}
	// Only a record whose reason is the cost guard is listed as the cost
	// guard's, as 'world' labels only those. A reason a later kernel writes is
	// shown as it is written, not put under a heading that would misattribute
	// it.
	var guard, windows, other []kernel.Stop
	for _, s := range r.Stops {
		switch s.Reason {
		case kernel.StopReasonCostGuard:
			guard = append(guard, s)
		case kernel.StopReasonLongestWindow:
			windows = append(windows, s)
		default:
			other = append(other, s)
		}
	}
	if len(guard) > 0 {
		fprintf(w, "\nStopped by the cost guard, as the kernel last recorded it:\n")
		for _, s := range guard {
			fprintf(w, "  %-32s since %s, saving %s %.4f/hour\n",
				kernel.AppKey(s.Namespace, s.Deployment), s.At.UTC().Format("2006-01-02 15:04"), cur, s.HourlyUSD)
		}
		fprintf(w, "The kernel never starts them again; bringing one back is yours to decide.\n")
	}
	if len(windows) > 0 {
		fprintf(w, "\nGPU windows the kernel closed because they ran past the longest one you allow:\n")
		for _, s := range windows {
			fprintf(w, "  %-32s at %s\n", kernel.AppKey(s.Namespace, s.Deployment), s.At.UTC().Format("2006-01-02 15:04"))
		}
		fprintf(w, "AllThing closes its own windows, so this one did not: look at 'farcast ai status %s'.\n", r.Instance)
	}
	if len(other) > 0 {
		fprintf(w, "\nStopped by the kernel for a reason this build does not know:\n")
		for _, s := range other {
			fprintf(w, "  %-32s since %s, reason %q\n",
				kernel.AppKey(s.Namespace, s.Deployment), s.At.UTC().Format("2006-01-02 15:04"), terminalText(s.Reason))
		}
	}
	if f := r.Floor; f != nil {
		levers := make([]string, 0, len(f.Levers))
		for _, l := range f.Levers {
			levers = append(levers, kernel.LeverText(l))
		}
		fprintf(w, "\nAt the instance floor since %s: every application is\n", f.Since.UTC().Format("2006-01-02 15:04"))
		fprintf(w, "stopped and spending is still over the limit. Still burning %s %.4f/hour.\n", cur, f.HourlyUSD)
		fprintf(w, "What is left is to %s.\n", strings.Join(levers, ", or "))
		fprintf(w, "The kernel names what is left and leaves it to you.\n")
	}
}
