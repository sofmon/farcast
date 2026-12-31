package cli

import (
	"cmp"
	"io"
	"math"
	"slices"
	"sort"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/pricing"
)

// emptyClusterMonthlyUSD is what an Autopilot cluster costs before FarCast
// runs anything on it: the managed workloads Google schedules and bills for.
//
// It is ADR 0003 §1's modelled figure, not a measured one, and it dominates
// the floor — which is why every figure derived from it is presented as an
// estimate and why ADR 0009 decision 10 makes reconciling against one real
// invoice a phase deliverable rather than a nice-to-have.
const emptyClusterMonthlyUSD = 37

// clusterFeeMonthlyUSD is Google's fee for a cluster, USD 0.10 an hour, which
// its free tier waives for a billing account's first one (ADR 0003, finding
// 1). It is no line of the floor: farcast cannot see whether another cluster
// has taken the waiver.
const clusterFeeMonthlyUSD = 73

// kernelMonthlyUSD is the kernel's own standing compute, derived from the
// requests its manifest declares so the two cannot disagree. It lives here
// rather than beside the command because it is one line of the floor below,
// and a second copy of the arithmetic is how the prompt and the breakdown
// would eventually quote different numbers.
var kernelMonthlyUSD = pricing.WorkloadMonthlyUSD(tcdeploy.Replicas,
	tcdeploy.RequestCPUMilli, tcdeploy.RequestMemMiB)

// instanceFloor is the standing monthly cost of an instance's own machinery —
// what it costs with no application running at all.
//
// It exists because a cost limit below the floor is not a limit: TechnoCore
// would reach it before a single application started, stop everything it is
// allowed to stop, and still be over. That is a configuration mistake, and it
// should be caught when the number is chosen rather than discovered at 90%.
type instanceFloor struct {
	Items []floorItem
	Total float64
	// Metered is the part of Total TechnoCore counts against the limit; the
	// rest is a modelled line it cannot observe.
	Metered float64
}

type floorItem struct {
	Name       string
	MonthlyUSD float64
	Why        string
	// Unmetered marks a line TechnoCore does not count.
	Unmetered bool
	// Public marks the visitors' entrance, which TechnoCore stops at 90% of the
	// limit, and Apps the applications, which it stops at the limit. It never
	// stops any other line.
	Public, Apps bool
}

// The floor's words for its lines, which a cost fact's standing lines carry
// as their names.
const (
	floorCluster    = "cluster"
	floorCarrier    = "carrier"
	floorFatLine    = "fatline"
	floorKeyholder  = "keyholder"
	floorTechnoCore = "technocore"
)

func (f instanceFloor) print(w io.Writer, currency string) {
	each := f.lineCents()
	order := make([]int, len(f.Items))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return f.Items[order[i]].MonthlyUSD > f.Items[order[j]].MonthlyUSD })
	for _, i := range order {
		fprintf(w, "  %-14s ~%s %6s/mo  %s\n", f.Items[i].Name, currency, amount(each[i]), f.Items[i].Why)
	}
	fprintf(w, "  %-14s ~%s %6s/mo\n", "total", currency, amount(cents(f.Total)))
}

// lineCents is each of f's lines in cents, in f's order, so that they add up:
// all of them to f.Total in cents, and those that TechnoCore counts to
// f.Metered in cents. Lines rounded each on its own come to a cent or so
// beside their total, and whoever adds them up finds farcast wrong. So a line
// can be a cent beside what it is said to cost alone: TechnoCore is USD 3.69
// of the whole FarCast, and USD 3.70 in its own plan.
func (f instanceFloor) lineCents() []int64 {
	var counted, rest []float64
	for _, it := range f.Items {
		if it.Unmetered {
			rest = append(rest, it.MonthlyUSD)
		} else {
			counted = append(counted, it.MonthlyUSD)
		}
	}
	metered := cents(f.Metered)
	countedCents, restCents := centsAddingUp(counted, metered), centsAddingUp(rest, cents(f.Total)-metered)
	out := make([]int64, 0, len(f.Items))
	for _, it := range f.Items {
		from := &countedCents
		if it.Unmetered {
			from = &restCents
		}
		out = append(out, (*from)[0])
		*from = (*from)[1:]
	}
	return out
}

// centsAddingUp is usd in cents, in order and together exactly total, which is
// their sum in cents, give or take a cent or so: each is rounded down, and the
// cents that are left go one by one to those that lost most by it, the first
// of two alike first. Where total is less than that, the cents are taken from
// those that lost least.
func centsAddingUp(usd []float64, total int64) []int64 {
	out, lost, order := make([]int64, len(usd)), make([]float64, len(usd)), make([]int, len(usd))
	left := total
	for i, v := range usd {
		down := math.Floor(v * 100)
		out[i], lost[i], order[i] = int64(down), v*100-down, i
		left -= out[i]
	}
	if len(usd) == 0 {
		return out
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(lost[b], lost[a]) })
	step := int64(1)
	if left < 0 {
		step = -1
		slices.Reverse(order)
	}
	for i := 0; left != 0; i++ {
		out[order[i%len(order)]] += step
		left -= step
	}
	return out
}

// floorNow is the standing cost of what this instance actually runs today.
func floorNow(meta *config.InstanceMetadata) instanceFloor {
	f := instanceFloor{}
	f.addUnmetered(floorCluster, emptyClusterMonthlyUSD, "Autopilot cluster (ADR 0003, modelled, unverified, not metered by TechnoCore)")
	if meta.Carrier != nil && meta.Carrier.Endpoint != "" {
		f.add(floorCarrier, pricing.CarrierMonthlyUSD, "the public mTLS load balancer (ADR 0005), metered by TechnoCore")
	}
	if meta.FatLineDeployed {
		f.add(floorFatLine, pricing.WorkloadMonthlyUSD(fldeploy.DefaultReplicas,
			fldeploy.PodRequestCPUMilli, fldeploy.PodRequestMemMiB),
			"the tunnel and its Shrike monitor, two replicas (ADR 0009 decision 11)")
	}
	if meta.Keyholder != nil && meta.Keyholder.Deployed {
		f.add(floorKeyholder, pricing.WorkloadMonthlyUSD(keyholderReplicas,
			dsdeploy.RequestCPUMilli, dsdeploy.RequestMemMiB), "storage's key holder, two replicas (ADR 0008 decision 6)")
	}
	if meta.Kernel != nil && meta.Kernel.Deployed {
		f.add(floorTechnoCore, pricing.WorkloadMonthlyUSD(tcdeploy.Replicas,
			tcdeploy.RequestCPUMilli, tcdeploy.RequestMemMiB), "the kernel itself, one replica")
	}
	return f
}

// floorFull is the standing cost of a fully provisioned instance: connected,
// with storage, with a kernel.
//
// This is the figure a cost limit has to clear, not floorNow. An instance
// installed today has almost nothing running and a floor of about the cluster
// fee alone — checking against that would pass a limit the operator is
// guaranteed to breach two commands later.
func floorFull(meta *config.InstanceMetadata) instanceFloor {
	f := instanceFloor{}
	f.addUnmetered(floorCluster, emptyClusterMonthlyUSD, "Autopilot cluster (ADR 0003, modelled, unverified, not metered by TechnoCore)")
	f.add(floorCarrier, pricing.CarrierMonthlyUSD, "the public mTLS load balancer (ADR 0005), metered by TechnoCore")
	f.add(floorFatLine, pricing.WorkloadMonthlyUSD(fldeploy.DefaultReplicas,
		fldeploy.PodRequestCPUMilli, fldeploy.PodRequestMemMiB),
		"the tunnel and its Shrike monitor, two replicas (ADR 0009 decision 11)")
	f.add(floorKeyholder, pricing.WorkloadMonthlyUSD(keyholderReplicas,
		dsdeploy.RequestCPUMilli, dsdeploy.RequestMemMiB), "storage's key holder, two replicas (ADR 0008 decision 6)")
	f.add(floorTechnoCore, pricing.WorkloadMonthlyUSD(tcdeploy.Replicas,
		tcdeploy.RequestCPUMilli, tcdeploy.RequestMemMiB), "the kernel itself, one replica")
	return f
}

func (f *instanceFloor) add(name string, usd float64, why string) {
	f.Items = append(f.Items, floorItem{Name: name, MonthlyUSD: usd, Why: why})
	f.Total += usd
	f.Metered += usd
}

// with is f with the lines of more after its own.
func (f instanceFloor) with(more instanceFloor) instanceFloor {
	f.Items = slices.Clone(f.Items)
	for _, it := range more.Items {
		f.Items = append(f.Items, it)
		f.Total += it.MonthlyUSD
		if !it.Unmetered {
			f.Metered += it.MonthlyUSD
		}
	}
	return f
}

// stops is what TechnoCore may stop of it: the visitors' entrance, and the
// applications. The rest of Metered runs on. That is the other meaning of the
// word floor, TechnoCore's own.
func (f instanceFloor) stops() (public, apps float64) {
	for _, it := range f.Items {
		switch {
		case it.Public:
			public += it.MonthlyUSD
		case it.Apps:
			apps += it.MonthlyUSD
		}
	}
	return public, apps
}

// addUnmetered adds a line TechnoCore cannot observe and so never counts.
func (f *instanceFloor) addUnmetered(name string, usd float64, why string) {
	f.Items = append(f.Items, floorItem{Name: name, MonthlyUSD: usd, Why: why, Unmetered: true})
	f.Total += usd
}

// belowFloor reports whether amount is a limit, and below what f comes to:
// the one comparison that the warning, install --check's below_floor and every
// cost fact share. No limit at all is not below it: that is another refusal's
// to say.
func belowFloor(amount float64, f instanceFloor) bool {
	return amount > 0 && lessInCents(amount, f.Total)
}

// lessInCents reports whether a is less than b where both are in cents, as an
// operator is shown them: the floor's USD 77.42375 is said to be 77.42, so a
// limit of 77.42 is not below it. It rounds as cents does, and makes no
// integer of the amount: a limit too large for one could come out below zero.
func lessInCents(a, b float64) bool { return math.Round(a*100) < math.Round(b*100) }

// warnIfBelowFloor tells the operator when a limit cannot be met, and says by
// how much and out of what.
//
// It warns rather than refuses. The figures are a model of a published rate
// card (ADR 0009 decisions 4 and 10), the cluster line dominates and has never
// been checked against an invoice, and a tool that refused a limit on the
// strength of its own unverified arithmetic would be claiming more certainty
// than it has. Refusing would also be the wrong shape for the one case where a
// low limit is deliberate: an operator who intends to tear the instance down
// within the month.
//
// It reports whether the limit is below the floor (belowFloor), so a caller
// can decide whether to gate on it. Under --events it says its code instead
// of the text.
func warnIfBelowFloor(w io.Writer, limit config.CostLimit, f instanceFloor, what string) bool {
	if !belowFloor(limit.Amount, f) {
		return false
	}
	if l := eventsOf(w); l != nil {
		l.warn(warnBelowFloor, warningOf{})
		return true
	}
	fprintf(w, "\nThe cost limit is below what %s costs standing still.\n", what)
	fprintf(w, "  limit          %s\n", limitText(limit, limit.Amount))
	f.print(w, limit.Currency)
	public, apps := f.stops()
	closes := limit.Amount * publicShare
	switch {
	case lessInCents(limit.Amount, f.Metered-public-apps):
		fprintf(w, "\nTechnoCore would reach the limit before a single application ran, stop every\n"+
			"application it is allowed to stop, and still be over — it never stops the tunnel\n"+
			"or the key holder, because that would make storage impossible to unseal while the\n"+
			"instance kept billing.\n")
	case public > 0 && closes < f.Metered:
		running := "no application running at all"
		if closes >= f.Metered-apps {
			running = "these applications running"
		}
		fprintf(w, "\nTechnoCore closes everything public when the spending reaches 90%% of the limit. That\n"+
			"would happen before the month ends, with %s. Then visitors\n"+
			"cannot come in.\n", running)
		if closes+(f.Metered-public)*(1-closes/f.Metered) >= limit.Amount {
			fprintf(w, "What runs on would still reach the limit. TechnoCore then stops every application too.\n")
		}
	case lessInCents(limit.Amount, f.Metered):
		fprintf(w, "\nWith these applications running, TechnoCore would reach the limit before the month\n"+
			"ends, and stop them.\n")
	default:
		fprintf(w, "\nThe limit clears what TechnoCore meters standing still (~%s %.2f) but not the\n"+
			"modelled cluster line, which it cannot observe. If that line is real, the bill\n"+
			"passes the limit with nothing TechnoCore counts — and nothing it can stop.\n",
			limit.Currency, f.Metered)
	}
	fprintf(w, "These are estimates from published prices, not a bill; the cluster line dominates\n"+
		"and is the least certain of them.\n")
	return true
}
