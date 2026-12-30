package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/pricing"
	"github.com/sofmon/farcast/technocore/tier"
)

// lister is the slice of the cluster client a listing needs.
type lister interface {
	Workloads(ctx context.Context, namespace string) ([]cluster.Workload, error)
}

type psCommand struct {
	all       bool
	namespace string

	// newCluster opens the cluster as the instance's reader (ADR 0023 M2.4).
	newCluster func(clusterRef) (publicLooker, error)
	now        func() time.Time // time.Now when unset
}

func (*psCommand) Name() string     { return "ps" }
func (*psCommand) Synopsis() string { return "List running applications" }

func (*psCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ps <instance> [--namespace <name>] [--all]

List what is running in an instance, across every namespace its kernel meters.

By default this shows applications. --all adds FarCast's own components. A cost
shutdown stops none of them but the visitors' entrance.

An application at 0/n is stopped rather than broken: that is what a protective
shutdown leaves behind, and it is deliberate. For a part that serves visitors, a
line below the list says why it has no copy.

An application that is open to the internet has its public address in its row.
One that is public and is not in this list is named below it, because another
machine may have deployed it.
` + warnsOfPublic)
}

func (c *psCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.all, "all", false, "include FarCast's own components")
	fs.BoolVar(&c.all, "a", false, "include FarCast's own components")
	fs.StringVar(&c.namespace, "namespace", "", "list only this namespace")
}

func (c *psCommand) ensureDefaults() {
	if c.newCluster == nil {
		c.newCluster = func(r clusterRef) (publicLooker, error) {
			// A refusal returns a nil reader, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openCluster(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
	if c.now == nil {
		c.now = time.Now
	}
}

func (c *psCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("ps takes one instance argument")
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
	namespaces := c.namespacesOf(meta)
	if len(namespaces) == 0 {
		return fmt.Errorf("instance %q meters no namespaces; 'farcast run %s <repo>' deploys one", name, name)
	}

	cl, err := c.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	res := psResult{Instance: name, Currency: currencyOf(meta)}
	var first error
	var unread []string // the namespaces that could not be listed
	for _, ns := range namespaces {
		workloads, err := cl.Workloads(ctx, ns)
		if err != nil {
			// One namespace refusing must not hide the rest, for the same
			// reason the kernel's own meter tolerates it — but the report has
			// to say the picture is partial, because the namespace it could
			// not read may hold the thing the operator is looking for.
			err = readerRefused(fmt.Errorf("%s: %w", ns, err), meta)
			res.Unreadable = append(res.Unreadable, err.Error())
			unread = append(unread, ns)
			if first == nil {
				first = err
			}
			continue
		}
		for _, w := range workloads {
			t := tier.Of(w.Labels)
			if !c.all && ns == deploy.DefaultNamespace {
				continue
			}
			res.Apps = append(res.Apps, psApp{
				Namespace: w.Namespace, Name: w.Name,
				Ready: w.Ready, Desired: w.Desired,
				Tier: string(t), Image: strings.Join(w.Images, ", "),
				Age:  since(w.CreatedAt),
				door: slices.ContainsFunc(w.Containers, func(c cluster.WorkloadContainer) bool { return c.Name == translate.DoorContainer }),
			})
			usd, whole := workloadMonthlyUSD(w)
			res.MonthlyUSD += usd
			if !whole {
				res.UnreadableRequests = append(res.UnreadableRequests, w.Namespace+"/"+w.Name)
			}
		}
	}
	// Nothing read at all is a failure, not an empty listing: its envelope
	// carries the first namespace's error, and so its kind (A18-11). A
	// partial read stays a listing that says it is partial.
	if len(res.Unreadable) == len(namespaces) {
		return first
	}
	sort.Slice(res.Apps, func(i, j int) bool {
		if res.Apps[i].Namespace != res.Apps[j].Namespace {
			return res.Apps[i].Namespace < res.Apps[j].Namespace
		}
		return res.Apps[i].Name < res.Apps[j].Name
	})
	sort.Strings(res.UnreadableRequests)
	res.MonthlyPartial = len(res.UnreadableRequests) > 0 || len(res.Unreadable) > 0
	k := lookBeside(ctx, cl, kube.Reader, meta, c.now())
	if err := ctx.Err(); err != nil {
		return err // the command was stopped, and that is no news of the public side
	}
	res.addPublic(&k, namespaces, c.namespace, unread)
	if err := env.Printer.Print(res); err != nil {
		return err
	}
	k.warn(env.Err)
	return nil
}

// workloadMonthlyUSD is the standing cost of a listed workload: its desired
// copies times what one of its Pods requests, every container counted (ADR
// 0026: a published application's Pod carries the app's door as well). The
// containers are added up before they are priced, because the provider's floor
// is per Pod: two small containers together may clear it, and each of them
// raised to it would cost more than anyone is charged.
//
// whole is false when a request is missing from the sum, one that does not
// parse or one that is not there at all. Every workload FarCast writes
// carries both requests, so a 0 is not a container that is free but one whose
// size this answer does not say. What could be read is still counted. A
// stopped workload costs nothing whatever it requests, so it is always whole.
func workloadMonthlyUSD(w cluster.Workload) (usd float64, whole bool) {
	if w.Desired <= 0 {
		return 0, true
	}
	var cpuMilli, memMiB int64
	whole = len(w.Containers) > 0
	for _, ct := range w.Containers {
		if ct.Unreadable || ct.Requests.CPUMilli == 0 || ct.Requests.MemMiB == 0 {
			whole = false
		}
		cpuMilli += ct.Requests.CPUMilli
		memMiB += ct.Requests.MemMiB
	}
	return pricing.WorkloadMonthlyUSD(w.Desired, int(cpuMilli), int(memMiB)), whole
}

// namespacesOf is what to look in: the kernel's metered list, which is exactly
// what a deployment adds itself to.
func (c *psCommand) namespacesOf(meta *config.InstanceMetadata) []string {
	if c.namespace != "" {
		return []string{c.namespace}
	}
	var out []string
	if meta.Kernel != nil {
		out = append(out, meta.Kernel.Namespaces...)
	}
	if !containsString(out, deploy.DefaultNamespace) {
		out = append(out, deploy.DefaultNamespace)
	}
	return out
}

func currencyOf(meta *config.InstanceMetadata) string {
	if meta.CostLimit.Currency != "" {
		return meta.CostLimit.Currency
	}
	return "USD"
}

// since is a compact age, for a listing where a column is worth more than a
// timestamp.
func since(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func containsString(hay []string, needle string) bool {
	for _, h := range hay {
		if h == needle {
			return true
		}
	}
	return false
}

type psApp struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Ready     int    `json:"ready"`
	Desired   int    `json:"desired"`
	Tier      string `json:"tier"`
	Image     string `json:"image"`
	Age       string `json:"age,omitempty"`
	// PublicAt are the addresses that lead visitors to it.
	PublicAt []string `json:"public_at,omitempty"`
	// DoorAlone is true when it has the app's door and no address leads to it.
	DoorAlone bool `json:"door_alone,omitempty"`
	door      bool
}

type psResult struct {
	Instance   string   `json:"instance"`
	Apps       []psApp  `json:"apps"`
	Unreadable []string `json:"unreadable,omitempty"`
	MonthlyUSD float64  `json:"monthly_usd"`
	// MonthlyPartial is true when MonthlyUSD leaves something out, and the
	// real cost may be higher: a request of a workload in UnreadableRequests,
	// or a namespace in Unreadable.
	MonthlyPartial bool `json:"monthly_usd_partial,omitempty"`
	// UnreadableRequests is the running workloads, "<namespace>/<name>", whose
	// requests could not all be read.
	UnreadableRequests []string `json:"unreadable_requests,omitempty"`
	Currency           string   `json:"currency"`
	psPublic
}

// Human is the listing for a terminal. A workload's namespace and name, in
// its row and where its requests could not be read, and each namespace it
// could not read, are the cluster's words, the last its API server's own
// refusal: each goes through terminalText, as world's and instances' rows do,
// and --json carries them as they came. The tier is a closed set, and the age
// this machine's.
func (r psResult) Human(w io.Writer) error {
	if len(r.Apps) == 0 {
		fprintf(w, "Nothing is running in %q.\n", r.Instance)
	} else {
		fprintf(w, "%-22s %-18s %-7s %-8s %s\n", "NAMESPACE", "NAME", "READY", "TIER", "AGE")
		for _, a := range r.Apps {
			ready := fmt.Sprintf("%d/%d", a.Ready, a.Desired)
			age := a.Age
			if len(a.PublicAt) > 0 {
				age = fmt.Sprintf("%-4s public at %s", age, strings.Join(a.PublicAt, ", "))
			}
			fprintf(w, "%-22s %-18s %-7s %-8s %s\n", terminalText(a.Namespace), terminalText(a.Name), ready, a.Tier, age)
		}
		var stopped int
		for _, a := range r.Apps {
			if a.Desired == 0 && !servesVisitors(a) {
				stopped++
			}
		}
		if stopped > 0 {
			fprintf(w, "\n%s at 0 replicas. A protective shutdown scales to zero and never back:\n",
				plural(stopped, "application is", "applications are"))
			fprintf(w, "bringing an application back up is not the kernel's decision to make.\n")
		}
	}
	r.writePublic(w)
	if len(r.UnreadableRequests) > 0 {
		names := make([]string, len(r.UnreadableRequests))
		for i, u := range r.UnreadableRequests {
			names[i] = terminalText(u)
		}
		fprintf(w, "\nCould not read all CPU and memory requests of %s.\n", strings.Join(names, ", "))
		fprintf(w, "The monthly figure in --output json is partial: the real cost may be higher.\n")
	}
	for _, u := range r.Unreadable {
		fprintf(w, "\nCould not read %s\n", terminalText(u))
	}
	if len(r.Unreadable) > 0 {
		fprintf(w, "This listing is partial.\n")
	}
	return nil
}
