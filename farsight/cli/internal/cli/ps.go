package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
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
	newCluster func(clusterRef) (lister, error)
}

func (*psCommand) Name() string     { return "ps" }
func (*psCommand) Synopsis() string { return "List running applications" }

func (*psCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ps <instance> [--namespace <name>] [--all]

List what is running in an instance, across every namespace its kernel meters.

By default this shows applications. --all adds FarCast's own components. A cost
shutdown never stops those, except the models AllThing runs on a GPU (tier
"elective"), which it stops first.

Replicas at 0/n are stopped rather than broken: that is what a protective
shutdown leaves behind, and it is deliberate.`)
}

func (c *psCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.all, "all", false, "include FarCast's own components")
	fs.BoolVar(&c.all, "a", false, "include FarCast's own components")
	fs.StringVar(&c.namespace, "namespace", "", "list only this namespace")
}

func (c *psCommand) ensureDefaults() {
	if c.newCluster == nil {
		c.newCluster = func(r clusterRef) (lister, error) {
			// A refusal returns a nil lister, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openCluster(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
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
	for _, ns := range namespaces {
		workloads, err := cl.Workloads(ctx, ns)
		if err != nil {
			// One namespace refusing must not hide the rest, for the same
			// reason the kernel's own meter tolerates it — but the report has
			// to say the picture is partial, because the namespace it could
			// not read may hold the thing the operator is looking for.
			err = readerRefused(fmt.Errorf("%s: %w", ns, err), meta)
			res.Unreadable = append(res.Unreadable, err.Error())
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
				Age: since(w.CreatedAt),
			})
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
	res.MonthlyUSD = pricing.WorkloadMonthlyUSD(res.replicas(), translate.RequestCPUMilli, translate.RequestMemMiB)
	return env.Printer.Print(res)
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
}

type psResult struct {
	Instance   string   `json:"instance"`
	Apps       []psApp  `json:"apps"`
	Unreadable []string `json:"unreadable,omitempty"`
	MonthlyUSD float64  `json:"monthly_usd"`
	Currency   string   `json:"currency"`
}

// replicas counts what WorkloadMonthlyUSD can price: Pods billed by their
// requests. A model on a GPU is billed by its machine and is up for minutes,
// so it has no monthly figure to add here; 'farcast costs' has what it spent.
func (r psResult) replicas() int {
	var n int
	for _, a := range r.Apps {
		if a.Tier != string(tier.Elective) {
			n += a.Desired
		}
	}
	return n
}

// Human is the listing for a terminal. A workload's namespace and name, and
// each namespace it could not read, are the cluster's words, the last its
// API server's own refusal: each goes through terminalText, as world's and
// instances' rows do, and --json carries them as they came. The tier is a
// closed set, and the age this machine's.
func (r psResult) Human(w io.Writer) error {
	if len(r.Apps) == 0 {
		fprintf(w, "Nothing is running in %q.\n", r.Instance)
	} else {
		fprintf(w, "%-22s %-18s %-7s %-8s %s\n", "NAMESPACE", "NAME", "READY", "TIER", "AGE")
		for _, a := range r.Apps {
			ready := fmt.Sprintf("%d/%d", a.Ready, a.Desired)
			fprintf(w, "%-22s %-18s %-7s %-8s %s\n", terminalText(a.Namespace), terminalText(a.Name), ready, a.Tier, a.Age)
		}
		var stopped int
		for _, a := range r.Apps {
			// A model at zero is at rest: that is where every window ends.
			if a.Desired == 0 && a.Tier != string(tier.Elective) {
				stopped++
			}
		}
		if stopped > 0 {
			fprintf(w, "\n%s at 0 replicas. A protective shutdown scales to zero and never back:\n",
				plural(stopped, "application is", "applications are"))
			fprintf(w, "bringing an application back up is not the kernel's decision to make.\n")
		}
	}
	for _, u := range r.Unreadable {
		fprintf(w, "\nCould not read %s\n", terminalText(u))
	}
	if len(r.Unreadable) > 0 {
		fprintf(w, "This listing is partial.\n")
	}
	return nil
}
