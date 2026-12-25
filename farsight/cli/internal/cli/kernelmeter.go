package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// kernelMeterCommand adds a namespace to what the kernel meters.
//
// Two things have to happen for a namespace to be counted, and doing only one
// is worse than doing neither: the kernel needs a RoleBinding to list pods
// there, and it needs to be told the namespace exists. A namespace with a
// binding and no listing is invisible; one listed without a binding makes
// every tick report an unreachable namespace. This command does both, in one
// apply, so they cannot come apart.
type kernelMeterCommand struct {
	deployer fatlineDeployer
	remove   bool
}

func (*kernelMeterCommand) Name() string { return "meter" }
func (*kernelMeterCommand) Synopsis() string {
	return "Report or change the namespaces the kernel meters"
}

func (*kernelMeterCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast kernel meter <instance> [namespace...] [--remove] [-y] [--plan | --confirm <digest>]

With no namespace, report what the kernel is metering.

With namespaces, start metering them: each gets a RoleBinding letting the
kernel list pods and deployments there, and all of them are written to the
list the kernel re-reads on every reconcile. The kernel is NOT restarted —
it is a single replica with a Recreate strategy, so restarting it would stop
the cost meter at exactly the moment new spending starts.

Metering a namespace is what makes the applications in it count against the
instance's cost limit. A namespace nobody meters holds workloads that run,
bill, and are attributed to nothing.

--remove stops metering a namespace. The kernel's RoleBinding is left in
place: this command does not delete cluster objects, and the kernel's grant
reads nothing without the listing. If 'farcast reader grant' bound the
reader there, its farcast-reader RoleBinding stays too, and still lets the
reader read that namespace's workloads, pods and logs. Removing the
namespace removes both.

Once 'farcast reader grant' has recorded its scope, each namespace this
command starts metering also gets a farcast-reader RoleBinding, and the
result names it ('farcast reader grant' explains).

--plan prints what the command would change, and changes nothing: the
namespaces it starts or stops metering, each document it would apply, and
what it would print, with the plan's digest. It reads no cluster.
--confirm <digest> does exactly the plan with that digest, and refuses,
having written nothing, if anything the plan binds has changed since. Both
need namespaces: with none, the command only reports.

In a terminal it asks before it changes anything, and opens the instance's
writer only after the yes. --yes is the writer's consent, given up front: a
script or a scheduled run passes it, or --plan and then --confirm <digest>.
With neither a terminal nor an answer it is refused. A report, and a request
to meter only namespaces already metered, ask nothing and need no answer;
--remove always writes the list and asks, even when it stops metering none
of the namespaces it names.

The writer applies as the route the instance's record names: on fallback 3
the installer's key in credentials.yaml (the Google-made key 'farcast
install --google-made-key' stored); on the certificate route this machine's
writer certificate, an mTLS exchange at Google's STS and then
generateAccessToken as the writer's account. Opening it on the certificate
route may renew its leaf on this machine.`)
}

// The texts of kernel meter's question (ADR 0024 M3b.8): the writer opens
// only after a consent, and kernel meter asked none before.
const (
	// msgKernelMeterYes is the refusal with no terminal and no answer.
	msgKernelMeterYes = "'farcast kernel meter' needs a terminal to confirm, or --yes" + consentSuffix
	// msgMeterQuestion and msgUnmeterQuestion are the question, phrased
	// from the plan: the namespaces it starts metering, or, with --remove,
	// stops metering, joined by ", ", and the instance; msgMeterBindsReader
	// ends the first when the plan binds the reader beside the kernel, which
	// it does in those namespaces alone. msgUnmeterNoneQuestion is --remove's
	// question when the instance meters none of the namespaces given: the
	// instance, and those namespaces.
	msgMeterQuestion       = "Meter namespace(s) %s on instance %q%s?"
	msgUnmeterQuestion     = "Stop metering namespace(s) %s on instance %q?"
	msgMeterBindsReader    = " and bind its reader there"
	msgUnmeterNoneQuestion = "Instance %q meters none of %s; write its metered list again, unchanged?"
)

// The texts of kernel meter's plan (A23-8, A23-39).
const (
	msgMeterPlanNeedsNamespaces = "kernel meter --plan and --confirm need namespaces to add or remove; with none it only reports what is metered"
	// msgMeterStopsCounting is --remove's notice, with the namespaces
	// joined by ", ".
	msgMeterStopsCounting = "the cost guard stops counting %s against the instance's cost limit"
	// msgAlreadyMetering is the no-op's line, with the namespaces joined by
	// ", ".
	msgAlreadyMetering = "Already metering %s."
	// msgReaderBindingStays is what a removal leaves behind on an instance
	// that records a reader: the result's three lines, and a plan's notice.
	msgReaderBindingStays = "If 'reader grant' bound the reader there, its farcast-reader RoleBinding stays\n" +
		"too, and still lets the reader read that namespace's workloads, pods and logs\n" +
		"until the namespace is deleted."
)

func (c *kernelMeterCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.remove, "remove", false, "stop metering the named namespaces")
	c.deployer.setYesFlag(fs, "the writer's consent: skip the question, as a script or a scheduled run does")
	c.deployer.consent.register(fs)
}

func (c *kernelMeterCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	// A 403 the writer met says whose it was, once (A20-9).
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(err, meta) }()
	if len(args) == 0 {
		return usagef("kernel meter takes an instance, then any namespaces to add or remove")
	}
	mode, digest, err := c.deployer.consent.mode(c.deployer.assumeYes)
	if err != nil {
		return err
	}
	if planAnswer(mode) && len(args) == 1 {
		return usagef(msgMeterPlanNeedsNamespaces)
	}
	name := args[0]
	c.deployer.ensureDefaults()

	meta, err = env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	if meta.Kernel == nil || !meta.Kernel.Deployed {
		return fmt.Errorf("instance %q has no kernel; run 'farcast kernel deploy %s' first", name, name)
	}

	requested := args[1:]
	if len(requested) == 0 {
		return env.Printer.Print(meterResult{
			Instance: name, Metered: append([]string(nil), meta.Kernel.Namespaces...),
		})
	}
	for _, ns := range requested {
		if err := validNamespace(ns); err != nil {
			return usagef("namespace %q: %v", ns, err)
		}
		if !c.remove && ns == tcdeploy.DefaultNamespace {
			// It is already in the workload's own bindings, and adding it
			// here would suggest it is optional.
			return usagef("%q is metered by the kernel's own deployment and does not need adding", ns)
		}
		if c.remove && ns == tcdeploy.DefaultNamespace {
			return usagef("refusing to stop metering %q; the instance's own components live there and would stop being counted",
				tcdeploy.DefaultNamespace)
		}
	}

	p, b, err := c.plan(ctx, env, meta, requested)
	if err != nil {
		return err
	}
	switch mode {
	case consentPlan:
		return printPlan(env, b, c.deployer.now())
	case consentConfirm:
		// The no-op is compared too, before it says anything (A23-8).
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
	}
	// What the command printed while it worked, once, from the plan
	// (A23-26).
	for _, line := range p.printed {
		planNotice(env.Err, terminalText(line))
	}
	if p.noop {
		return env.Printer.Print(meterResult{Instance: name, Metered: p.next})
	}
	// A writer this machine could not open is refused in the words its open
	// would give (writerReadyHere: the recorded endpoint, the record and
	// cluster-ca.crt as the writer's open checks them, the writer's route,
	// and, by a stat, its key), before the question and before anything is
	// opened (ADR 0024 M3b.8): its yes could not be carried out. The report
	// and the no-op above open no writer, and are not refused.
	if !planAnswer(mode) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	// The question, from the plan, before anything of the writer is opened
	// (ADR 0024 M3b.8). --yes and --confirm are their own answers.
	if mode == consentAsk {
		ok, err := c.ask(env, name, p, requested)
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
	}

	// The writer is opened only after the consent, and before the record
	// changes (ADR 0023 M2.5, A20-10): opening sends nothing, so an instance
	// this machine cannot write as is refused with its record as it was, and
	// never left naming namespaces the cluster was not told to meter. Under
	// --confirm it opens only after the comparison.
	cl, err := c.deployer.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(mode, true)})
	if err != nil {
		return err
	}

	// Recorded before the apply, like every other thing this CLI changes in a
	// cluster: a namespace the cluster meters and local state does not know
	// about is one the next change would silently drop.
	meta.Kernel.Namespaces = p.next
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return fmt.Errorf("record the metered namespaces before applying them: %w", err)
	}

	if err := cl.Apply(ctx, p.manifest); err != nil {
		meta.Kernel.Namespaces = p.previous
		if saveErr := env.ConfigDir.SaveInstanceMetadata(name, meta); saveErr != nil {
			return fmt.Errorf("apply the metered namespaces: %w (and local state could not be rolled back: %v)", err, saveErr)
		}
		return fmt.Errorf("apply the metered namespaces: %w", err)
	}

	return env.Printer.Print(meterResult{
		Instance: name, Metered: p.next, Added: p.added, Removed: removedFrom(p.previous, p.next),
		BindingsLeft: c.remove,
		// No record says where a reader binding was added, so with a reader
		// recorded the result says one may stay.
		ReaderBindingMayStay: c.remove && meta.Reader != nil,
		Reader:               p.reader, ReaderBindings: readerBindingsFor(p.reader, p.added),
	})
}

// ask is kernel meter's question in a terminal (ADR 0024 M3b.8), phrased
// from the plan p: the namespaces it starts metering (p.added), never one
// requested that is metered already, and whether it binds the reader in
// them (p.reader); with --remove, the namespaces it stops metering, never
// one requested that is not metered, or, when it stops metering none of
// those requested, that it writes the list unchanged
// (msgUnmeterNoneQuestion). With no terminal it is msgKernelMeterYes.
func (c *kernelMeterCommand) ask(env *Env, name string, p preparedKernelMeter, requested []string) (bool, error) {
	if !isInteractive(env) {
		return false, usagef(msgKernelMeterYes)
	}
	var question string
	switch removed := removedFrom(p.previous, p.next); {
	case !c.remove:
		binds := ""
		if p.reader != "" {
			binds = msgMeterBindsReader
		}
		question = fmt.Sprintf(msgMeterQuestion, strings.Join(p.added, ", "), name, binds)
	case len(removed) > 0:
		question = fmt.Sprintf(msgUnmeterQuestion, strings.Join(removed, ", "), name)
	default:
		question = fmt.Sprintf(msgUnmeterNoneQuestion, name, strings.Join(requested, ", "))
	}
	return newPrompter(env.In, env.Err).yesNo(question)
}

// preparedKernelMeter is every decision kernel meter executes, made once by
// its plan: interactive runs, --yes and --confirm all execute from it.
type preparedKernelMeter struct {
	// previous is what the record meters now, next what it meters after,
	// and added the namespaces that need a binding.
	previous, next, added []string
	// noop is a request that changes nothing: the command says so and
	// writes nothing.
	noop bool
	// reader is the reader bound beside the kernel in added, or "".
	reader   string
	manifest []byte
	// printed is what the command prints on stderr outside a plan, in
	// today's words: the no-op's line and the reader's warning. The plan's
	// other notices restate the result, which says them itself.
	printed []string
}

// plan is kernel meter's plan (design §9.4, A23-39): it reads the record
// alone, never the cluster. Its facts are the meter fact, then a write for
// each document of the stream, then its notices; a no-op has the meter fact
// and its line, and no write (A23-8). kernel meter has no block.
func (c *kernelMeterCommand) plan(_ context.Context, env *Env, meta *config.InstanceMetadata, requested []string) (preparedKernelMeter, plan.Bound, error) {
	b := newBound("kernel meter", meta, "none", "")
	b.Options = []plan.Option{{Flag: "remove", Value: strconv.FormatBool(c.remove)}}

	var p preparedKernelMeter
	p.previous = append([]string(nil), meta.Kernel.Namespaces...)
	p.next, p.added = applyMeterChange(p.previous, requested, c.remove)
	meter := plan.MeterFact{Type: plan.TypeMeter, BindingsCreated: p.added, MeteredAfter: p.next}
	if c.remove {
		meter.Remove = slices.Clone(requested)
		meter.BindingsLeft = removedFrom(p.previous, p.next)
	} else {
		meter.Add = slices.Clone(requested)
	}
	joined := strings.Join(requested, ", ")

	if len(p.added) == 0 && !c.remove && sameSet(p.previous, p.next) {
		p.noop = true
		already := fmt.Sprintf(msgAlreadyMetering, joined)
		p.printed = []string{already}
		b.Facts = []plan.Fact{meter, noticeFact(already)}
		return p, withIdentityRoute(b, meta), nil
	}

	// The reader is bound beside the kernel in each namespace metered from
	// now on, when 'reader grant' recorded that scope (design §7.2).
	var warning string
	if len(p.added) > 0 {
		p.reader, warning = meteredReaderNote(env, meta.Name, meta)
	}
	meter.Reader = p.reader
	meter.ReaderBindingsCreated = readerBindingsFor(p.reader, p.added)
	manifest, err := meterManifest(p.next, p.added, p.reader)
	if err != nil {
		return preparedKernelMeter{}, plan.Bound{}, err
	}
	writes, err := applyFacts(manifest)
	if err != nil {
		return preparedKernelMeter{}, plan.Bound{}, err
	}
	p.manifest = manifest

	b.Facts = append([]plan.Fact{meter}, writes...)
	if c.remove {
		b.Facts = append(b.Facts, noticeFact(fmt.Sprintf(msgMeterStopsCounting, joined)))
		if meta.Reader != nil {
			b.Facts = append(b.Facts, noticeFact(msgReaderBindingStays))
		}
	}
	if warning != "" {
		b.Facts = append(b.Facts, noticeFact(warning))
		p.printed = append(p.printed, warning)
	}
	return p, withIdentityRoute(b, meta), nil
}

// meterManifest is one apply stream: a RoleBinding for each newly metered
// namespace, then the list the kernel reads. They go together on purpose —
// applied separately, a failure between them leaves the kernel told to meter a
// namespace it has no permission to read. The stream is applied in its order
// and stops at the first document that fails, so the list comes only after
// every binding it names. No apply is atomic.
//
// With a readerEmail, each added namespace's kernel binding is followed by a
// binding of the reader's rule set there (renderReaderBinding), still before
// the list: world reads the list as the reader, so a stream stopped between
// the two must not name a namespace the reader cannot read either. An empty
// readerEmail, an instance whose reader was never granted the metered scope,
// adds none.
func meterManifest(all, added []string, readerEmail string) ([]byte, error) {
	var buf bytes.Buffer
	for _, ns := range added {
		b, err := tcdeploy.RenderNamespaceBinding(ns, "", "")
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteString("---\n")
		if readerEmail == "" {
			continue
		}
		rb, err := renderReaderBinding(readerEmail, ns)
		if err != nil {
			return nil, err
		}
		buf.Write(rb)
		buf.WriteString("---\n")
	}
	cm, err := kernel.RenderNamespacesConfigMap(tcdeploy.DefaultNamespace, kernel.DefaultNamespacesName, all)
	if err != nil {
		return nil, err
	}
	buf.Write(cm)
	return buf.Bytes(), nil
}

// applyMeterChange returns the new metered set and the namespaces that are
// newly added (and therefore need a binding).
func applyMeterChange(current, requested []string, remove bool) (next, added []string) {
	set := map[string]bool{}
	for _, ns := range current {
		set[ns] = true
	}
	for _, ns := range requested {
		if remove {
			delete(set, ns)
			continue
		}
		if !set[ns] {
			added = append(added, ns)
		}
		set[ns] = true
	}
	for ns := range set {
		next = append(next, ns)
	}
	sort.Strings(next)
	sort.Strings(added)
	return next, added
}

func removedFrom(before, after []string) []string {
	keep := map[string]bool{}
	for _, ns := range after {
		keep[ns] = true
	}
	var out []string
	for _, ns := range before {
		if !keep[ns] {
			out = append(out, ns)
		}
	}
	sort.Strings(out)
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, s := range a {
		seen[s] = true
	}
	for _, s := range b {
		if !seen[s] {
			return false
		}
	}
	return true
}

// validNamespace enforces the DNS-label shape Kubernetes requires, so a typo
// fails here rather than as a rejected apply.
func validNamespace(s string) error {
	if s == "" {
		return fmt.Errorf("must not be empty")
	}
	if len(s) > 63 {
		return fmt.Errorf("must be at most 63 characters")
	}
	if strings.HasPrefix(s, "kube-") {
		return fmt.Errorf("the managed namespaces are out of bounds (ADR 0003)")
	}
	for i := range len(s) {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
		case ch == '-' && i != 0 && i != len(s)-1:
		default:
			return fmt.Errorf("must be a DNS label: lowercase letters, digits and interior hyphens")
		}
	}
	return nil
}

type meterResult struct {
	Instance     string   `json:"instance"`
	Metered      []string `json:"metered"`
	Added        []string `json:"added,omitempty"`
	Removed      []string `json:"removed,omitempty"`
	BindingsLeft bool     `json:"-"`
	// ReaderBindingMayStay is set on a removal from an instance that records
	// a reader: a farcast-reader RoleBinding added there earlier stays too,
	// and unlike the kernel's it still grants reads without the listing.
	ReaderBindingMayStay bool `json:"-"`
	// Reader is the reader bound in ReaderBindings, the namespaces where this
	// run added its binding; both are empty unless 'reader grant' recorded
	// the metered scope.
	Reader         string   `json:"reader,omitempty"`
	ReaderBindings []string `json:"reader_bindings_created,omitempty"`
}

func (r meterResult) Human(w io.Writer) error {
	if len(r.Metered) == 0 {
		fprintf(w, "%q meters nothing, which means nothing is counted against its cost limit.\n", r.Instance)
		return nil
	}
	fprintf(w, "%q meters:\n", r.Instance)
	for _, ns := range r.Metered {
		switch {
		case meteredContains(r.Added, ns):
			fprintf(w, "  %-24s (added)\n", ns)
		default:
			fprintf(w, "  %s\n", ns)
		}
	}
	for _, ns := range r.Removed {
		fprintf(w, "  %-24s (no longer metered)\n", ns)
	}
	if len(r.Removed) > 0 && r.BindingsLeft {
		fprintf(w, "\nThe kernel's RoleBinding is still present in %s. It grants nothing that is\n",
			strings.Join(r.Removed, ", "))
		fprintf(w, "read any more, and deleting the namespace removes it.\n")
		if r.ReaderBindingMayStay {
			fprintln(w, msgReaderBindingStays)
		}
	}
	if len(r.Added) > 0 {
		fprintf(w, "\nThe kernel picks these up on its next reconcile. It was not restarted.\n")
	}
	printReaderBindings(w, r.Reader, r.ReaderBindings)
	return nil
}

// readerBindingsFor is the namespaces a stream bound the reader in: every one
// of namespaces when it carried a reader, none otherwise.
func readerBindingsFor(readerEmail string, namespaces []string) []string {
	if readerEmail == "" || len(namespaces) == 0 {
		return nil
	}
	return append([]string(nil), namespaces...)
}

// printReaderBindings names each reader binding a command added, one line
// each after a blank one, so a binding that the reader's recorded scope
// consented to is never added silently.
func printReaderBindings(w io.Writer, reader string, namespaces []string) {
	if len(namespaces) > 0 {
		fprintln(w)
	}
	for _, ns := range namespaces {
		fprintf(w, msgReaderBinding+"\n", reader, ns)
	}
}

func meteredContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
