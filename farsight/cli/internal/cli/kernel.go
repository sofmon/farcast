package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	pbuild "github.com/sofmon/farcast/planck/build"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// newKernelCommand builds the `farcast kernel` group.
func newKernelCommand() Command {
	subs := NewRegistry()
	subs.Register(&kernelDeployCommand{})
	subs.Register(&kernelConfirmCommand{})
	subs.Register(&kernelMeterCommand{})
	return &group{
		name:     "kernel",
		synopsis: "The in-cluster kernel that enforces the cost limit (deploy, confirm, meter)",
		subs:     subs,
		usage: `
Usage: farcast kernel <deploy|confirm|meter> [flags] [arguments]

TechnoCore, the kernel: it watches what an instance runs, meters what that
costs, and enforces the instance's cost limit.

It stops applications, and before them the public address of an instance that
publishes something. The tunnel and the key holder are classified last-to-die: stopping them would make storage impossible to unseal
while the instance carried on billing, which trades recovery for a fraction of
the bill.`,
	}
}

type kernelDeployCommand struct {
	deployer   fatlineDeployer
	image      string
	namespaces string
	// adapt lets the kernel change what applications reserve. Off by
	// default, and rendered as an argument on the workload, so the answer to
	// "is this kernel allowed to resize my applications" is visible in the
	// cluster rather than only in whoever ran this command.
	//
	// It, the interval and the cooldown are recorded and carried forward: a
	// redeploy that does not name them keeps what the kernel was deployed
	// with. Before that, every 'kernel deploy' — an image bump, a changed
	// limit — silently switched adapting off.
	adapt    optionalBool
	interval optionalDuration
	cooldown optionalDuration
	// costLimit is a new cost limit in the record's currency and period (ADR
	// 0026 decision 10). Not given, the deploy renders the recorded one, which
	// is a change too when the kernel has another (planLimit).
	costLimit optionalAmount

	// newPlanReader opens what the plan reads the cluster through under
	// --plan, --confirm and in a terminal (ADR 0024 M3b.8, N1): the
	// instance's reader (ADR 0023 M2.6, A23-20), openReaderDefault when
	// unset, and never the writer. A --yes run, and an interactive one on an
	// instance with no reader route after its yes, read through the writer
	// they opened instead (design §7.3).
	newPlanReader func(clusterRef) (kernelDeployReader, error)
}

// kernelPlanReader is what kernel deploy's plan reads the cluster through
// (A23-20): the namespaces the instance has, farcast-system's uid, which the
// plan binds as its target, the cost limit the kernel was given, and, where
// the deploy gives it another, TechnoCore's checkpoint (ADR 0026 decision 10),
// and of what is public the route record alone.
// The reader is it under --plan, --confirm and in a terminal, and the writer, a
// clusterApplier, under --yes and on the summary path after its yes (ADR 0024
// M3b.8).
type kernelPlanReader interface {
	Namespaces(ctx context.Context) ([]string, error)
	preflighter
	configMapReader
	configMapDataReader
	kernelArgsReader
}

// kernelDeployReader is what the command opens: its plan's reader, and what the
// look at the public side, which is beside the plan, reads too. install makes
// the plan without a cluster, and takes no look.
type kernelDeployReader interface {
	kernelPlanReader
	publicLooker
}

// ensureDefaults sets the deployer's seams, and the plan's reader seam, that
// a test left unset.
func (c *kernelDeployCommand) ensureDefaults() {
	c.deployer.ensureDefaults()
	if c.newPlanReader == nil {
		c.newPlanReader = func(r clusterRef) (kernelDeployReader, error) {
			// A refusal returns a nil reader, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openReaderDefault(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
}

// optionalBool is a boolean flag that knows whether it was given, so an
// absent flag can mean "as before" rather than "false". Bare --adapt still
// means true.
type optionalBool struct{ set, value bool }

func (b *optionalBool) String() string {
	if b == nil {
		return "false"
	}
	return strconv.FormatBool(b.value)
}

func (b *optionalBool) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	b.set, b.value = true, v
	return nil
}

func (b *optionalBool) IsBoolFlag() bool { return true }

// optionalDuration is a duration flag that knows whether it was given.
type optionalDuration struct {
	set   bool
	value time.Duration
}

func (d *optionalDuration) String() string {
	if d == nil || !d.set {
		return ""
	}
	return d.value.String()
}

func (d *optionalDuration) Set(s string) error {
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	d.set, d.value = true, v
	return nil
}

func (*kernelDeployCommand) Name() string { return "deploy" }
func (*kernelDeployCommand) Synopsis() string {
	return "Deploy the kernel that meters this instance and enforces its cost limit"
}

func (*kernelDeployCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast kernel deploy <instance> [--technocore-image REF@sha256:… | --source DIR | --embedded]
                              [--namespaces a,b] [--adapt[=false]] [--adapt-cooldown D] [--interval D]
                              [--cost-limit <n>] [-y] [--plan | --confirm <digest>]

Deploy TechnoCore into an instance. It also creates the builder's
ServiceAccount, so the push grant can name it by its uid before the first
build. And where they are missing it first creates, empty, the two records
that only the operator's commands write: farcast-routes, what is published,
and technocore-confirmed, the figures of 'farcast kernel confirm'. Records
that are there stay as they are.

Its image is the one this farcast carries, pushed into the instance's own
registry when the version tag does not already hold it. --technocore-image
deploys a digest-pinned image as given; --source builds one from a farcast
checkout with this machine's Go and records it as operator-built, which later
deploys keep until --embedded or --source. A release farcast replaces an image
another farcast version deployed only with --embedded.

It meters what the instance costs from the resource requests its workloads
declare — the quantity GKE Autopilot actually bills — warns at 50%, 75% and 90%
of the limit, and stops applications when the limit is reached.

It stops APPLICATIONS, and before them, at 90% of the limit, the public address
of an instance that publishes something. The tunnel and the key holder are
last-to-die and a cost shutdown never touches them.

The kernel holds one key at most, for its talk with the public address once
the instance publishes an application, and no key to any data; it reads no
billing credential. Its permissions are: in each namespace it meters, list
pods and their metrics, list deployments and scale them, and patch them —
which it does only to resize applications with --adapt; in farcast-system,
create ConfigMaps (Kubernetes cannot pin a create to a name, so the two
records above are there before the kernel gets this right), maintain its
ledger and usage ConfigMaps, read the confirmations and namespaces ConfigMaps
the operator writes and the record of what is published, and read the fatline
and concourse-entrance Services to see which load balancers the instance pays
for.

--cost-limit changes the instance's cost limit, in the currency and period it
was installed with: a whole number of cents, and at least 0.01. A deploy
without it sets the limit this machine records. The kernel can have another
one, from a deploy that failed or from another machine, so every deploy reads
the kernel's own first, from TechnoCore's Deployment in farcast-system. The
instance's reader makes that read for a plan, and for the questions that follow
one; the writer makes it under --yes, and after the yes on an instance with no
reader route. Just before the apply the writer reads it once more, and the
deploy is refused when it changed meanwhile.

A deploy that changes the kernel's limit or the recorded one says so in a
fact of its plan and in a question of its own, and --yes refuses it. It says
what the new limit stops at once, from what the kernel has counted and the bills
in this machine's record: at 90% of it the public address closes, and at 100%
applications stop. When the kernel
last looked more than 15 minutes ago, or never, that is not known, and it says
so. The record on this machine changes only once the deploy has landed. After
a failure the message says which limit the kernel has, or that it is not known.

` + warnsOfPublic + ` In a
terminal that comes before the question, or after the yes on an instance with
no reader route.

--adapt lets it resize applications to what they use (ADR 0016); it is off by
default and shows on the workload as an argument. --adapt-cooldown sets how
long a resized workload is left alone (default 6h, 1m–720h), and --interval
how often it reconciles (default 30s, 5s–5m), each in whole seconds. All
three are recorded and carried forward: a redeploy that does not name them
keeps what was deployed. --adapt=false turns adapting off; =0 restores a
duration's default. Values below the defaults exist for walking a behaviour
in minutes. A plan refuses a recorded duration that is not whole seconds,
which an earlier farcast could record; either flag replaces it.

It reads the namespaces the instance has and decides the image before it
asks anything with a reader route, and after the yes on an instance with
none (install's record). It reads the instance's recorded registry as the
instance's reader, once 'farcast reader grant' has verified it and granted
it the registry; where no reader may, the plan looks nothing up there, keeps
a recorded build as recorded and pushes the image this farcast carries, and
the writer looks them up after the yes, stopping before anything is pushed
if a kept build is gone. --yes, and the yes on an instance with no reader
route, read it as the writer. It ensures the registry, pushes and builds
only once the deploy is confirmed, as the writer. On an instance that
records no registry, its plan names one to be created: nothing is looked
up, the image is pushed or built, and the registry is created only once the
deploy is confirmed, in every run, before anything is pushed.

` + askUsage + `
` + googleRouteUsage + `

` + writerUsage + `

--plan prints what the deploy would do, and changes nothing: its cost
against the cost limit and the instance's floor, the image and where it
comes from, the kernel's settings, the registry calls, each document it
would apply, and what it would print, with the plan's digest. It reads the
cluster as the instance's reader, which 'farcast reader grant' must have
verified read-only (there is no fallback to the installer's account), and
the registry the record names as that reader, or nothing there where it may
not read it; it opens no writer. A namespace that
does not exist is a block: the plan says so, and its --confirm refuses it.
A limit below the floor is no block: the plan states it, and confirming the
plan consents to it, as --yes does. While something is public, the floor has
the parts that serve visitors too.
With the reader on the certificate route (ADR 0024), its token is an mTLS
exchange at Google's STS presenting the reader's leaf certificate, then
IAM Credentials' generateAccessToken, before the API server; opening the
reader's keys may renew its leaf in this machine's identity store, which
changes nothing in the cloud or the cluster. Its Google reads are the
reader's whatever the writer's route.

--confirm <digest> does exactly the plan with that digest, asking nothing,
and refuses, having written nothing, if anything it binds has changed since.
It recomputes the plan as the reader, and opens the writer only after the
comparison, refusing if the writer reaches another cluster than the one the
plan read. Its plan is the consent to replacing an image another farcast
version deployed; --yes never is, and never implies --embedded.`)
}

// The texts of kernel deploy's gates and notices (ADR 0023 M2.6, A23-38):
// the refusals without a terminal and without --yes, which name the plan's
// route, and the lines the plan carries as notices.
const (
	// msgKernelBelowFloorYes is the limit, its period and the floor.
	msgKernelBelowFloorYes = "the cost limit %s/%s is below this instance's floor of ~%s/mo; pass --yes to deploy the kernel anyway" + consentSuffix
	// msgKernelCostYes is the kernel's monthly cost.
	msgKernelCostYes = "deploying the kernel adds ~$%s/month of standing compute; pass --yes to confirm" + consentSuffix
	// msgKernelNoLimit is a record that holds no cost limit.
	msgKernelNoLimit = "instance %q has no cost limit recorded; the kernel would meter it and never act"
	// msgNoSuchNamespace is the block of a plan that would meter namespaces
	// the instance does not have, joined by ", ".
	msgNoSuchNamespace = "cannot meter %s: no such namespace in this instance.\n" +
		"The kernel binds a role in every namespace it meters, so each one has to exist before it " +
		"deploys.\nDeploy into it with 'farcast run', which creates the namespace it is given."
	msgNoLongerMetering = "no longer metering %q: the namespace does not exist in this instance any more."
	msgCooldownRecorded = "The adapt cooldown %s is recorded; it takes effect only with --adapt."
	msgValidationValues = "These are validation values, below the kernel's defaults; '--interval=0 --adapt-cooldown=0' restores them."
	// msgKernelKnobNotWhole is a plan's refusal of a recorded knob that is
	// not a whole number of seconds (wholeSecondKnobs): the instance, the
	// knob, its value, and the flag that replaces it.
	msgKernelKnobNotWhole = "instance %q's record holds the kernel's %s as %s, which is not a whole number of seconds, " +
		"and a plan states it in seconds; pass --%s in whole seconds (0 restores the default) to replace it"
)

func (c *kernelDeployCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.image, "technocore-image", "", imageFlagUsage("TechnoCore", components.TechnoCore))
	fs.StringVar(&c.namespaces, "namespaces", "", "comma-separated namespaces to meter (default: farcast-system)")
	fs.StringVar(&c.deployer.sourceDir, "source", "", "farcast checkout to build TechnoCore's image from with this machine's Go; recorded as operator-built")
	c.deployer.setEmbeddedFlag(fs)
	fs.Var(&c.adapt, "adapt", "let the kernel resize applications to what they actually use (off by default; recorded)")
	fs.Var(&c.cooldown, "adapt-cooldown", "how long a resized application is left alone (default 6h; 0 restores it; recorded)")
	fs.Var(&c.interval, "interval", "how often the kernel reconciles (default 30s; 0 restores it; recorded)")
	fs.Var(&c.costLimit, "cost-limit", "a new cost limit, in the instance's currency and period (default: the recorded one); never covered by --yes")
	c.deployer.setYesFlag(fs, "the writer's consent: skip the cost confirmation and, for --source or a source build, the build confirmation; never implies --embedded")
	c.deployer.consent.register(fs)
}

// existingNamespaces is the set of namespaces the instance actually has.
func existingNamespaces(ctx context.Context, cl interface {
	Namespaces(context.Context) ([]string, error)
}) (map[string]bool, error) {
	have, err := cl.Namespaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the instance's namespaces: %w", err)
	}
	set := make(map[string]bool, len(have))
	for _, n := range have {
		set[n] = true
	}
	return set, nil
}

// partitionByExistence splits names into those the cluster has and those it
// does not, preserving order.
func partitionByExistence(present map[string]bool, names []string) (have, missing []string) {
	for _, n := range names {
		if present[n] {
			have = append(have, n)
			continue
		}
		missing = append(missing, n)
	}
	return have, missing
}

// prepare is what Run sets before it decides anything: the deployer's
// component and image flag, then the unset seams, and the event log. The
// component is set first, because ensureDefaults takes none for FatLine.
func (c *kernelDeployCommand) prepare(env *Env) {
	c.deployer.component = components.TechnoCore
	c.deployer.fatlineImage = c.image
	c.ensureDefaults()
	c.deployer.events = env.Events
}

func (c *kernelDeployCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	// A 403 the writer met says whose it was, once (A20-9); one a plan's
	// reader met says so already (A23-22), and writerRefused leaves it.
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(inOwnWords(err), meta) }()
	if len(args) != 1 {
		return usagef("kernel deploy takes one instance argument")
	}
	mode, digest, err := c.deployer.consent.mode(c.deployer.assumeYes)
	if err != nil {
		return err
	}
	name := args[0]
	c.prepare(env)
	if err := c.deployer.checkImageFlags(); err != nil {
		return err
	}
	// Before the record is read: a farcast whose carried components it must
	// not push is refused before anything is asked or called, in every mode,
	// --plan included, before any plan is computed (A23-10).
	if err := c.deployer.precheck(); err != nil {
		return err
	}

	meta, err = env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	// A record a release left at status deleting is refused next, from the
	// record alone, in every mode, --plan and --confirm included, before
	// anything is read, opened or asked (ADR 0024 M3b.13, fix round 1): the
	// deploy ensures the registry, which that release deleted or is to
	// delete.
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	// The kernel needs no tunnel of its own — it talks to the API server, not
	// through FatLine. But an instance with no FatLine has no workloads worth
	// metering yet, and deploying a cost enforcer before there is anything to
	// enforce against is a standing charge for nothing.
	if !meta.FatLineDeployed {
		return fmt.Errorf("instance %q is not connected; run 'farcast connect %s' first — "+
			"there is nothing to meter yet", name, name)
	}
	if meta.CostLimit.Amount <= 0 {
		return fmt.Errorf(msgKernelNoLimit, name)
	}
	if err := c.checkCostLimit(env, meta, mode); err != nil {
		return err
	}
	// What the kernel runs with is checked from the flags and the record
	// alone, before anything is opened, read or built: a value outside the
	// kernel's bounds is a usage error (A23-18).
	knobs, err := c.knobs(meta)
	if err != nil {
		return err
	}
	if planAnswer(mode) {
		if err := wholeSecondKnobs(name, knobs); err != nil {
			return err
		}
	}

	// Settle the metered list against what the instance actually has, before
	// anything is built: the plan's first read.
	//
	// deploy renders a RoleBinding into every metered namespace and the API
	// server rejects one for a namespace that is not there — but it rejected
	// it at the apply, which is after the kernel's image has been compiled and
	// pushed into the instance's registry. On the Phase 4.4 walk a namespace
	// that did not exist yet cost a build and a registry write before anything
	// said so. One API call settles it instead, before anything is asked,
	// built or written.
	//
	// Who reads it, and when the writer opens (ADR 0024 M3b.8): the plan,
	// then the question, then the writer.
	//
	// --plan and --confirm read it as the instance's reader, which must be
	// one 'reader grant' has verified (A23-21): the writer is never opened
	// for a plan, and under --confirm only after the comparison (A23-23).
	// So does an interactive run (N1): its plan is printed, asked, and only
	// then is the writer opened, its preflight compared with the plan's
	// farcast-system as --confirm compares it. On an instance with no reader
	// route it prints a summary from the record instead, asks, and reads as
	// the writer after the yes (askSummary). One with no terminal is refused
	// before anything is opened. A --yes run opens the writer first and
	// reads as it (ADR 0023 M2.5).
	//
	// Every run but --plan and --confirm, in a terminal or not and --yes
	// alike, is refused first, before the reader's gate, any question and
	// anything opened, where the record's writer may not make the command's
	// Google calls (googleWriterRefused; since ADR 0024 M3b.11 the
	// certificate route passes it): no question is asked that its yes could
	// not carry out. --plan reads Google as the reader, or reads nothing
	// there (planGoogleFor), and --confirm meets the writer's own refusal
	// where it opens, after the comparison.
	if !planAnswer(mode) {
		if err := googleWriterRefused(name, meta); err != nil {
			return err
		}
	}
	// In a terminal, a writer this machine could not open is refused next
	// (writerReadyHere), before the reader's gate, its reads, the summary
	// and the question, on both interactive paths: one whose recorded
	// endpoint, record or cluster-ca.crt the writer's open refuses, one on a
	// route this machine does not open, and one whose key this machine does
	// not hold, told by a stat. So no question is asked that its yes could
	// not carry out for those reasons; a key present but unusable is found
	// only when the writer opens, after the yes.
	if mode == consentAsk && isInteractive(env) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	checked := env.Events.checking(mode)
	ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Warn: env.Err}
	var cl clusterApplier
	var rd kernelDeployReader
	as := kube.Reader
	// failed is a failure before the apply: once a yes was given, it says too
	// that a cost limit which was to change did not (limitUnsent).
	var p preparedKernelDeploy
	answered := false
	failed := func(err error) error {
		if !answered {
			return err
		}
		return c.limitUnsent(meta, p.limit, err)
	}
	switch {
	case mode == consentAsk && !isInteractive(env):
		// --cost-limit with another amount than the recorded was refused above.
		return c.costRefusal(env, meta, kernelCost(meta, floorFull(meta)))
	case mode == consentYes:
		ref.Identity, ref.Consent = kube.Writer, writerConsent(mode, true)
		if cl, err = c.deployer.newCluster(ref); err != nil {
			return err
		}
		rd, as = cl, kube.Writer
	case mode == consentAsk && askSummary(meta):
		if cl, err = c.summarized(ctx, env, meta, knobs); err != nil || cl == nil {
			return err
		}
		rd, as, answered = cl, kube.Writer, true
	default:
		if err := requireGrantedReader(env.ConfigDir, meta, "kernel deploy", mode); err != nil {
			return err
		}
		ref.Identity = kube.Reader
		if rd, err = c.newPlanReader(ref); err != nil {
			return err
		}
	}

	// No plan ensures a registry (ADR 0024 M3b.9): a record that names none
	// is planned with one to be created, which the ensure after consent
	// creates, below, in every mode.
	// Who makes the plan's Google reads (ADR 0024 M3b.11): the writer, with
	// the run's consent, where it reads the cluster (--yes, and the summary
	// path after its yes); otherwise the reader, where it may read the
	// registry, or nobody (planGoogleFor).
	g, err := planGoogleFor(env.ConfigDir, meta, as, planConsent(mode, as), resourceRepository)
	if err != nil {
		return failed(err)
	}
	var b plan.Bound
	if p, b, err = c.plan(ctx, env, meta, rd, knobs, as, g); err != nil {
		if !planAnswer(mode) {
			return failed(p.refusal(env, c.deployer.embedded, err))
		}
		return err
	}
	// Before the question: a redeploy that did not end is hidden until TechnoCore
	// starts again, and this command starts it again.
	// With --cost-limit it is another command, which the end quote tells apart.
	look := warnOfPublic(ctx, env.Err, rd, as, meta, c.deployer.now(), "farcast kernel deploy "+name+"'")
	if look.unknown() && !slices.Contains(p.notices, msgPublicNotInFloor) {
		sayNotInFloor(env.Err, msgPublicNotInFloor) // the plan took a lost record for one that was never used
	}
	switch mode {
	case consentPlan:
		return printPlan(env, b, c.deployer.now())
	case consentConfirm:
		if err := checked(confirmPlan(b, digest)); err != nil {
			return err
		}
	default:
		if len(b.Blocked) > 0 {
			return failed(refuseBlocked(b))
		}
	}
	// A limit that the kernel does not have is no part of what --yes covers,
	// and is refused before anything is said, ensured, pushed or built.
	if mode == consentYes {
		if err := c.limitRefusal(p.limit.fact); err != nil {
			return err
		}
	}
	// What the plan says, once: before anything is asked or, under
	// --confirm, right after the comparison (A23-26). An interactive or
	// --yes run refuses a version skew there, before the image's own lines
	// (A25-23); under --confirm the plan is the consent to the replacement.
	if err := p.say(env, c.deployer.embedded || mode == consentConfirm); err != nil {
		return failed(err)
	}
	switch {
	case mode == consentConfirm:
		answered = true
		if cl, err = openConfirmed(ctx, env, meta, b, mode, writerConsent(mode, true), c.deployer.newCluster); err != nil {
			return failed(err)
		}
	case mode == consentYes:
		if proceed, err := c.consented(env, meta, p); err != nil || !proceed {
			return err
		}
	case cl != nil:
		// The summary path, whose cost was asked before the writer opened:
		// what is left to ask is a changed limit, now that the kernel's own
		// and what it counted could be read, and the build, asked from the
		// real plan. A floor that has the public parts was not shown yet.
		if p.floor.Total > floorFull(meta).Total {
			warnIfBelowFloor(env.Err, c.limited(meta).CostLimit, p.floor, "this instance fully provisioned, with what is public on it,")
		}
		ok, err := limitConsent(env, name, p.limit.fact)
		if err != nil {
			return failed(err)
		}
		if !ok {
			fprintln(env.Err, "Aborted. Nothing was written.")
			return nil
		}
		if err := c.deployer.buildConsent(env, p.image); err != nil {
			return failed(err)
		}
	default:
		// An interactive run's plan, read as the reader and printed: its
		// questions, then the writer, whose cluster must be the one the
		// plan read.
		proceed, err := c.consented(env, meta, p)
		if !proceed {
			return err
		}
		answered = true
		if err != nil {
			return failed(err)
		}
		if cl, err = openConfirmed(ctx, env, meta, b, mode, writerConsent(mode, true), c.deployer.newCluster); err != nil {
			return failed(err)
		}
	}

	// A registry that moved since the plan is refused in the words of who
	// was shown the plan (answeredIn): none on the summary path.
	r, _, err := c.apply(ctx, env, cl, name, meta, p, answeredIn(mode, as == kube.Reader), writerConsent(mode, true))
	if err != nil {
		return err // apply says itself what became of the limit
	}
	return env.Printer.Print(r)
}

// apply executes the plan's decisions after its consent, through cl, the
// writer opened with it, m being in whose words it refuses what changed
// after the plan (changedAfterPlan): the registry ensure the plan bound, as
// the writer, then the image the plan decided, as the ensure returned it
// (rebased onto a registry the plan created, ADR 0024 M3b.9), pushed or
// built and never looked up again (A23-34); a last look at the limits the
// plan read; the record, the apply and its record; and the wait for the
// kernel's Pod. It returns the result, and
// whether the Pod was seen ready in time, which a kernel applied and
// recorded need not be. Its failures name nothing to run (remedied): Run
// adds kernel deploy's own.
func (c *kernelDeployCommand) apply(ctx context.Context, env *Env, cl clusterApplier, name string, meta *config.InstanceMetadata, p preparedKernelDeploy,
	m consentMode, consent roleConsent) (_ kernelDeployResult, ready bool, err error) {
	defer func() { err = withoutPlanAgain(err) }()
	// unsent is a failure before the apply, which says too that a cost limit
	// that was to change did not (limitUnsent).
	unsent := func(err error) (kernelDeployResult, bool, error) {
		return kernelDeployResult{}, false, inBothWords(withoutPlanAgain(err), func(err error) error { return c.limitUnsent(meta, p.limit, err) })
	}
	reg, decs, err := c.deployer.realizeRegistry(ctx, env, name, meta, p.reg, m, consent, p.image)
	if err != nil {
		return unsent(err)
	}
	resolved, err := c.deployer.realizeAndNote(ctx, env, reg, decs[0])
	if err != nil {
		return unsent(err)
	}
	img := resolved.Ref
	// The questions and the push take minutes, and another deploy can have
	// given the kernel another limit meanwhile. So the limits the plan read
	// are compared once more, last, and before the record says anything.
	if moved, err := c.limitStill(ctx, env, cl, name, meta, p.limit, m); err != nil {
		return unsent(err)
	} else if moved != nil {
		return kernelDeployResult{}, false, moved
	}
	manifests, err := kernelManifests(p.config(c.limited(meta), img), p.reader)
	if err != nil {
		return unsent(err)
	}

	// Recorded BEFORE the apply, like every other billable thing this CLI
	// creates: a workload running in a cluster that local state does not know
	// about is one nobody will think to tear down.
	var confirmations []config.KernelConfirmation
	if meta.Kernel != nil {
		// Carried, not dropped: 'kernel confirm' writes the whole set it
		// holds, so a redeploy that forgot it would have the next confirm
		// erase every figure before it from the cluster too.
		confirmations = meta.Kernel.Confirmations
	}
	meta.Kernel = &config.Kernel{
		Deployed: true, Image: img, Replicas: tcdeploy.Replicas,
		Namespaces:    p.namespaces,
		Limit:         meta.CostLimit.Amount, // a new one only once it has landed, below
		Currency:      meta.CostLimit.Currency,
		Period:        meta.CostLimit.Period,
		Adapt:         p.knobs.Adapt,
		Interval:      p.knobs.Interval,
		AdaptCooldown: p.knobs.AdaptCooldown,
		Confirmations: confirmations,
		RecordedAt:    time.Now().UTC(),
	}
	recordSystemImage(meta, components.TechnoCore.Name, resolved.Record)
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return unsent(fmt.Errorf("record the kernel before deploying it: %w", err))
	}

	if isInteractive(env) || env.Verbose {
		fprintf(env.Err, "Deploying the kernel to %q…\n", name)
	}
	deployed := env.Events.step(phaseDeploy, partTechnoCore)
	// First the records, then the stream, whose Role gives the kernel the right
	// to make a ConfigMap of any name.
	madeRoutes, err := createKernelRecords(ctx, cl)
	if madeRoutes {
		sayRoutesRemade(ctx, env, cl, name, p.limit.kernel.present, c.deployer.now())
	}
	if err == nil {
		err = cl.Apply(ctx, manifests)
	}
	if err != nil {
		said := ""
		if p.limit.fact != nil {
			said = ". " + c.limitAfterFailure(ctx, cl, meta)
		}
		return kernelDeployResult{}, false, withRemedy(fmt.Errorf("deploy the kernel: %w", err), " — 'farcast run' and 'farcast build' stay refused until a kernel deploy applies"+said)
	}
	// Only now may anything spend: the record above is written before the
	// apply so a failed one can be torn down, and a gate that read it would
	// let run and build bill with no kernel there to count them.
	meta.Kernel.Applied = true
	hadLimit, hadUnknown, saidLimit := p.limit.replaced(meta)
	recorded := meta.CostLimit
	meta.CostLimit = c.limited(meta).CostLimit
	meta.Kernel.Limit = meta.CostLimit.Amount
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		err = fmt.Errorf("the kernel was applied but recording it failed: %w", err)
		if said := c.limitUnrecorded(ctx, env, cl, name, meta.CostLimit, recorded); said != "" {
			err = withRemedy(err, ". "+said)
		}
		return kernelDeployResult{}, false, err
	}
	_ = deployed(nil)
	waited := env.Events.beating(phaseRolloutWait, partTechnoCore, fatlineRolloutTimeout)
	if err := waited(cl.RolloutStatus(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, fatlineRolloutTimeout)); err != nil {
		// The workload is applied and recorded; a rollout that has not settled
		// yet is not a reason to make the operator think nothing happened.
		if env.Events != nil {
			env.Events.warn(warnRolloutUnfinished, warningOf{})
		} else {
			fprintf(env.Err, "Warning: the kernel did not report ready in time: %s\n", terminalText(err.Error()))
		}
	} else {
		ready = true
	}

	return kernelDeployResult{
		Instance: name, Image: img, Replicas: tcdeploy.Replicas,
		Namespaces: p.namespaces, Namespace: tcdeploy.DefaultNamespace,
		ServiceAccount: tcdeploy.DefaultName,
		CostLimit:      costLimitResult(meta.CostLimit), PreviousLimit: hadLimit, PreviousUnknown: hadUnknown, PreviousRecorded: saidLimit,
		Floor:          p.floor.Total,
		Adapt:          p.knobs.Adapt,
		Interval:       effective(p.knobs.Interval, kernel.DefaultInterval),
		AdaptCooldown:  effective(p.knobs.AdaptCooldown, kernel.DefaultCooldown),
		Reader:         p.reader,
		ReaderBindings: readerBindingsFor(p.reader, p.namespaces),
	}, ready, nil
}

// knobs is what the kernel runs with beyond its limit and namespaces: each
// flag when given, what was deployed before when not. A value outside the
// kernel's bounds is a usage error.
func (c *kernelDeployCommand) knobs(meta *config.InstanceMetadata) (kernelKnobs, error) {
	knobs := kernelKnobs{}
	if meta.Kernel != nil {
		knobs = kernelKnobs{Adapt: meta.Kernel.Adapt, Interval: meta.Kernel.Interval, AdaptCooldown: meta.Kernel.AdaptCooldown}
	}
	if c.adapt.set {
		knobs.Adapt = c.adapt.value
	}
	if c.interval.set {
		knobs.Interval = c.interval.value
	}
	if c.cooldown.set {
		knobs.AdaptCooldown = c.cooldown.value
	}
	if knobs.Interval < 0 || knobs.AdaptCooldown < 0 {
		return kernelKnobs{}, usagef("--interval and --adapt-cooldown must not be negative")
	}
	if err := kernel.CheckInterval(knobs.Interval); err != nil {
		return kernelKnobs{}, usagef("--interval: %v", err)
	}
	if err := kernel.CheckCooldown(knobs.AdaptCooldown); err != nil {
		return kernelKnobs{}, usagef("--adapt-cooldown: %v", err)
	}
	// Whole seconds, as the plan states them (kernel_settings): a flag that
	// is not is refused in every mode (ADR 0023 M2.6c).
	if c.interval.set && c.interval.value%time.Second != 0 {
		return kernelKnobs{}, usagef("--interval: %s is not a whole number of seconds", c.interval.value)
	}
	if c.cooldown.set && c.cooldown.value%time.Second != 0 {
		return kernelKnobs{}, usagef("--adapt-cooldown: %s is not a whole number of seconds", c.cooldown.value)
	}
	return knobs, nil
}

// wholeSecondKnobs is a plan's refusal of knobs it cannot state as they
// are (ADR 0023 M2.6c): the kernel_settings fact binds the interval and the
// cooldown in seconds, so one that is not a whole number of them — only the
// record can hold one now, as kernel deploy recorded what it was given
// before — would be shown other than it is applied. An interactive or --yes
// run, which shows no fact, deploys it as recorded.
func wholeSecondKnobs(name string, k kernelKnobs) error {
	for _, knob := range []struct {
		what, flag string
		d          time.Duration
	}{{"interval", "interval", k.Interval}, {"adapt cooldown", "adapt-cooldown", k.AdaptCooldown}} {
		if knob.d%time.Second != 0 {
			return fmt.Errorf(msgKernelKnobNotWhole, name, knob.what, knob.d, knob.flag)
		}
	}
	return nil
}

// preparedKernelDeploy is every decision kernel deploy executes, made once
// by its plan (ADR 0023 M2.6, A23-38): interactive runs, --yes and --confirm
// all execute from it.
type preparedKernelDeploy struct {
	// namespaces is what the kernel meters: the requested ones, and the
	// recorded ones the instance still has.
	namespaces []string
	knobs      kernelKnobs
	// reader is the reader bound beside the kernel in every metered
	// namespace, or "", and readerWarning the line saying why none is when
	// the record cannot be rendered from (meteredReaderNote).
	reader, readerWarning string
	// notices are the kernel's own lines, in today's words: a metered
	// namespace dropped, and the knobs.
	notices []string
	// reg is the registry the plan read; image is TechnoCore's image as it
	// decided it.
	reg   *registryAccess
	image imageDecision
	// cost is the plan's cost fact, which the question is asked from, and floor
	// what the whole instance costs before any application.
	cost  plan.CostFact
	floor instanceFloor
	// limit is the cost limit the kernel has, and the change of one, if any.
	limit limitChange
}

// config is the kernel's workload, rendered over img, with the limit meta
// holds (limited).
func (p preparedKernelDeploy) config(meta *config.InstanceMetadata, img string) tcdeploy.Config {
	return tcdeploy.Config{
		Image:        img,
		Instance:     meta.Name,
		Meter:        p.namespaces,
		CostLimit:    meta.CostLimit.Amount,
		CostCurrency: meta.CostLimit.Currency,
		CostPeriod:   meta.CostLimit.Period,
		Adapt:        p.knobs.Adapt,
		// The cooldown only means something with adapting on; recorded
		// either way, rendered only then.
		AdaptCooldown: adaptOnly(p.knobs),
		Interval:      p.knobs.Interval,
	}
}

// plan is kernel deploy's plan (design §9.4, A23-38). It reads the cluster
// through rd: the instance's namespaces, then farcast-system's uid, which it
// binds as its target. A requested namespace the instance does not have
// blocks it, and nothing more is read, Google included (A23-18). Otherwise
// it reads the registry the record names as g says (planRegistry, A23-24;
// ADR 0024 M3b.11): the reader's before consent, the writer's after it, or
// nothing (unread); or plans one to be created on a record that names none
// (ADR 0024 M3b.9), and decides TechnoCore's image (decideImage). Its facts
// are the cost, with whether the limit is below the instance's floor (a
// fact, never a block); a changed cost limit, the kernel's own or the
// recorded one, and what it stops now (planLimit); the image; the kernel's
// settings; the registry's cloud facts; the two records it creates where they
// are missing (kernelRecordFacts); each document of the stream it would apply,
// rendered over the image it names; and its notices, the registry's own
// when it is to be created (msgRegistryToCreate) or unread
// (msgRegistryUnread).
//
// rd is what it reads the cluster through, as (ADR 0024 M3b.8): under
// --plan, --confirm and in a terminal the reader, and its errors are the
// reader's (planRead); under --yes and on the summary path after its yes,
// the writer. It reads no terminal, and writes nothing: no plan ensures a
// registry (ADR 0024 M3b.9).
//
// On an error the prepared decisions hold what was decided before it, so an
// interactive or --yes run says what it always said first (refusal).
func (c *kernelDeployCommand) plan(ctx context.Context, env *Env, meta *config.InstanceMetadata, rd kernelPlanReader,
	knobs kernelKnobs, as kube.Identity, g planGoogle) (preparedKernelDeploy, plan.Bound, error) {
	name := meta.Name
	p := preparedKernelDeploy{knobs: knobs}
	present, err := existingNamespaces(ctx, rd)
	if err != nil {
		return p, plan.Bound{}, planRead(as, err, meta)
	}
	uid, err := rd.NamespaceUID(ctx, tcdeploy.DefaultNamespace)
	if err != nil {
		return p, plan.Bound{}, planRead(as, fmt.Errorf("read the uid of the instance's %s namespace: %w", tcdeploy.DefaultNamespace, err), meta)
	}
	b := newBound("kernel deploy", meta, "reader", uid)
	b.Options = c.options()

	// What --namespaces names is this operator's input for this run, so a
	// name that does not exist is a mistake worth stopping for.
	requested := parseNamespaces(c.namespaces)
	if _, missing := partitionByExistence(present, requested); len(missing) > 0 {
		b.Blocked = []plan.Block{blockOf(fmt.Errorf(msgNoSuchNamespace, strings.Join(missing, ", ")))}
		return p, b, nil
	}

	// What is ALREADY metered is carried forward, because seeding from
	// --namespaces alone would silently drop every namespace `kernel meter`
	// had added — so a routine redeploy (an image bump, a changed limit) would
	// stop counting every application on the instance, and nothing would say
	// so. Found on the 4.2 walk, immediately after fixing the gap that made
	// the list matter at all.
	//
	// A carried namespace that has since been deleted is dropped rather than
	// refused. Refusing would mean an operator who removed an application
	// namespace without 'kernel meter --remove' could no longer deploy the
	// kernel at all — trading a defect for a worse one. Nothing runs in a
	// namespace that does not exist, so dropping it cannot under-meter
	// anything; it is said out loud so the list does not shrink silently.
	p.namespaces = requested
	if meta.Kernel != nil {
		kept, gone := partitionByExistence(present, meta.Kernel.Namespaces)
		for _, n := range gone {
			p.notices = append(p.notices, fmt.Sprintf(msgNoLongerMetering, n))
		}
		p.namespaces = unionNamespaces(requested, kept)
	}
	if !knobs.Adapt && knobs.AdaptCooldown != 0 {
		p.notices = append(p.notices, fmt.Sprintf(msgCooldownRecorded, knobs.AdaptCooldown))
	}
	if (knobs.Interval != 0 && knobs.Interval < kernel.DefaultInterval) || (knobs.AdaptCooldown != 0 && knobs.AdaptCooldown < kernel.DefaultCooldown) {
		p.notices = append(p.notices, msgValidationValues)
	}

	if p.limit, err = c.planLimit(ctx, rd, meta); err != nil {
		return p, plan.Bound{}, planRead(as, err, meta)
	}
	// Never a reason to stop: this command is what gives TechnoCore the right to
	// read the record.
	record, _, unread := readRoutes(ctx, rd)
	if unread != nil {
		p.notices = append(p.notices, msgPublicNotInFloor)
	}
	p.floor = withPublicFloor(floorFull(meta), record)
	if p.reg, err = c.deployer.planRegistry(ctx, env, name, meta, g); err != nil {
		return p, plan.Bound{}, err
	}
	if p.image, err = c.deployer.decideImage(ctx, env, p.reg, meta); err != nil {
		return p, plan.Bound{}, err
	}
	if notice := p.reg.registryNotice(meta); notice != "" {
		p.notices = append(p.notices, notice)
	}

	// The reader is bound in every metered namespace too, when 'reader grant'
	// recorded that scope (design §7.2).
	p.reader, p.readerWarning = meteredReaderNote(env, name, meta)
	manifests, err := kernelManifests(p.config(c.limited(meta), p.image.planTarget()), p.reader)
	if err != nil {
		return p, plan.Bound{}, err
	}
	writes, err := applyFacts(manifests)
	if err != nil {
		return p, plan.Bound{}, err
	}
	records, err := kernelRecordFacts()
	if err != nil {
		return p, plan.Bound{}, err
	}
	p.cost = kernelCost(c.limited(meta), p.floor)

	facts := []plan.Fact{p.cost}
	if p.limit.fact != nil {
		facts = append(facts, *p.limit.fact)
	}
	facts = append(facts, p.image.imageFact(meta), plan.KernelSettingsFact{
		Type: plan.TypeKernelSettings, Adapt: knobs.Adapt,
		AdaptCooldownS: int64(knobs.AdaptCooldown / time.Second), IntervalS: int64(knobs.Interval / time.Second),
		Namespaces: slices.Clone(p.namespaces), Reader: p.reader, ReaderBindingsCreated: readerBindingsFor(p.reader, p.namespaces),
	})
	facts = append(facts, registryFacts(meta, p.image)...)
	facts = append(facts, records...)
	facts = append(facts, writes...)
	for _, line := range p.notices {
		facts = append(facts, noticeFact(line))
	}
	for _, line := range p.image.said() {
		facts = append(facts, noticeFact(line))
	}
	if p.readerWarning != "" {
		facts = append(facts, noticeFact(p.readerWarning))
	}
	b.Facts = append(facts, sourceNotices(p.image)...)
	return p, withIdentityRoute(b, meta), nil
}

// options are kernel deploy's behaviour flags as its plan binds them
// (A23-28): the image flags, --namespaces as given, and --adapt,
// --adapt-cooldown, --interval and --cost-limit as given, or "" when not, since
// their effective values are the kernel_settings and the cost facts'.
func (c *kernelDeployCommand) options() []plan.Option {
	adapt := ""
	if c.adapt.set {
		adapt = c.adapt.String()
	}
	return sortedOptions(append(c.deployer.imageOptions(),
		plan.Option{Flag: "adapt", Value: adapt},
		plan.Option{Flag: "adapt-cooldown", Value: c.cooldown.String()},
		plan.Option{Flag: "cost-limit", Value: c.costLimit.String()},
		plan.Option{Flag: "interval", Value: c.interval.String()},
		plan.Option{Flag: "namespaces", Value: c.namespaces}))
}

// say prints, outside a plan, what the plan says (A23-26): the kernel's own
// lines, then the image's, then the reader's warning, each once and through
// terminalText. A version-skew refusal the image stands for (embedded is
// --embedded, or true under --confirm) ends it before the image's lines
// (imageDecision.say, A25-23), and is returned.
func (p preparedKernelDeploy) say(env *Env, embedded bool) error {
	for _, line := range p.notices {
		planNotice(env.Err, terminalText(line))
	}
	if err := p.image.say(env, embedded); err != nil {
		return err
	}
	if p.readerWarning != "" {
		planNotice(env.Err, terminalText(p.readerWarning))
	}
	return nil
}

// refusal is how an interactive or --yes run refuses a plan it could not
// make: what the plan said up to the error, or a version skew it stands for
// (say), then the error.
func (p preparedKernelDeploy) refusal(env *Env, embedded bool, err error) error {
	if skew := p.say(env, embedded); skew != nil {
		return skew
	}
	return err
}

// consented is an interactive or --yes run's consent to its plan (A23-38):
// a changed cost limit, which --yes never reaches (limitRefusal); the cost,
// asked from the plan's cost fact; then the build question when the image is
// built from source. A version skew was refused before any (say). A declined
// limit or cost is no error, as a cost never was; a declined build is.
func (c *kernelDeployCommand) consented(env *Env, meta *config.InstanceMetadata, p preparedKernelDeploy) (bool, error) {
	ok, err := limitConsent(env, meta.Name, p.limit.fact)
	if err == nil && ok {
		ok, err = c.confirmCost(env, c.limited(meta), p.floor, p.cost, p.namespaces)
	}
	if err != nil {
		return false, err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return false, nil
	}
	return true, c.deployer.buildConsent(env, p.image)
}

// kernelManifests is the one stream 'kernel deploy' applies: TechnoCore's
// workload, then the seed of the namespace list the kernel re-reads. The
// builder's ServiceAccount (pbuild.RenderServiceAccount, the document every
// build applies first) is the stream's second document, right after the
// Namespace TechnoCore's workload begins with and before any TechnoCore
// object (ADR 0023 M2.8, design §33 A33-20): the push grant names it by its
// uid, which exists only once the account does, and with no account before
// the first build that build would fail at its push, billed. The kernel
// does not need it, so an apply of it that fails stops the stream before
// TechnoCore's workload, its RoleBindings and the seed change. The seed
// comes last, after the RoleBindings the workload holds, for meterManifest's
// reason: a stream stopped between them must not leave the kernel told to
// meter a namespace it cannot read (TestTheMeteredListIsAppliedAfterItsBindings).
//
// The seed holds the same namespaces the workload's own bindings cover, for
// the non-empty cfg.Meter kernel deploy always passes (parseNamespaces starts
// it with farcast-system); an empty one would seed an empty list while the
// workload still bound farcast-system. Without it the two views start disagreeing: the workload can list them and
// the kernel has not been told they exist, so nothing in them is counted until
// the first 'kernel meter'.
//
// With a readerEmail, a binding of the reader's rule set in every metered
// namespace (renderReaderBinding) follows the workload, and the seed still
// comes after them: world reads the list as the reader, so a stream stopped
// between them must not name a namespace the reader cannot read either. An
// empty readerEmail, an instance whose reader was never granted the metered
// scope, adds none.
func kernelManifests(cfg tcdeploy.Config, readerEmail string) ([]byte, error) {
	workload, err := tcdeploy.Render(cfg)
	if err != nil {
		return nil, err
	}
	namespace, rest, ok := bytes.Cut(workload, []byte("\n---\n"))
	if !ok || !bytes.HasPrefix(namespace, []byte("apiVersion: v1\nkind: Namespace\n")) {
		return nil, errors.New("kernel deploy: TechnoCore's stream does not begin with its Namespace, which the builder's ServiceAccount follows")
	}
	manifests := slices.Concat(namespace, []byte("\n---\n"), pbuild.RenderServiceAccount(), []byte("---\n"), rest)
	if readerEmail != "" {
		for _, ns := range cfg.Meter {
			b, err := renderReaderBinding(readerEmail, ns)
			if err != nil {
				return nil, err
			}
			manifests = append(manifests, []byte("---\n")...)
			manifests = append(manifests, b...)
		}
	}
	seed, err := kernel.RenderNamespacesConfigMap(tcdeploy.DefaultNamespace, kernel.DefaultNamespacesName, cfg.Meter)
	if err != nil {
		return nil, err
	}
	manifests = append(manifests, []byte("---\n")...)
	return append(manifests, seed...), nil
}

// kernelKnobs is what the kernel runs with beyond its limit and namespaces.
type kernelKnobs struct {
	Adapt         bool
	Interval      time.Duration
	AdaptCooldown time.Duration
}

func adaptOnly(k kernelKnobs) time.Duration {
	if !k.Adapt {
		return 0
	}
	return k.AdaptCooldown
}

// effective names the duration the kernel actually uses.
func effective(d, def time.Duration) string {
	if d == 0 {
		return def.String() + " (default)"
	}
	return d.String()
}

// unionNamespaces merges two metered sets, sorted and deduplicated. Metering
// only ever widens here: narrowing it is `kernel meter --remove`, which is an
// explicit act rather than a side effect of redeploying.
func unionNamespaces(a, b []string) []string {
	set := map[string]bool{}
	for _, ns := range append(append([]string{}, a...), b...) {
		if ns = strings.TrimSpace(ns); ns != "" {
			set[ns] = true
		}
	}
	out := make([]string, 0, len(set))
	for ns := range set {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

// parseNamespaces splits the --namespaces flag, defaulting to FarCast's own.
func parseNamespaces(flagValue string) []string {
	// farcast-system always: every fetch and build Job runs there, and a
	// kernel told to meter only applications would leave those uncounted —
	// the same reason 'kernel meter' refuses to remove it.
	out := []string{tcdeploy.DefaultNamespace}
	for _, ns := range strings.Split(flagValue, ",") {
		if ns = strings.TrimSpace(ns); ns != "" && !slices.Contains(out, ns) {
			out = append(out, ns)
		}
	}
	return out
}

// requireKernel refuses to spend on an instance nothing is metering.
//
// A namespace the kernel does not meter has no expected spend (ADR 0009
// decision 4) and cannot be stopped by a cost shutdown — the kernel's grant is
// bound per metered namespace — so a workload there is outside the limit
// entirely. There is no override: the limit is mandatory (AGENTS.md), and the
// kernel that enforces it is a few dollars a month.
//
// It requires a kernel whose apply succeeded, not merely one recorded: the
// record is written before the apply, and a deploy that failed there leaves
// one behind.
func requireKernel(name string, meta *config.InstanceMetadata, what string) error {
	if meta.Kernel != nil && meta.Kernel.Deployed && meta.Kernel.Applied {
		return nil
	}
	return fmt.Errorf("instance %q has no kernel, so nothing would count %s against its cost limit; "+
		"run 'farcast kernel deploy %s' first", name, what, name)
}

// costWhatKernel is the kernel's standing cost, as its cost fact names it.
const costWhatKernel = "the kernel"

// kernelCost is kernel deploy's cost fact (A23-33): the kernel's replica,
// standing, against the instance's cost limit, and the instance's floor
// fully provisioned (floor), with whether the limit is below it. Below
// the floor is a fact the operator consents to by confirming, as --yes
// deploys past it, never a block. The question and the refusals are asked
// from it, so they say what the plan binds.
func kernelCost(meta *config.InstanceMetadata, floor instanceFloor) plan.CostFact {
	return withStanding(floorCost(meta, floor), standingLine{monthlyUSD: kernelMonthlyUSD, cost: plan.StandingCost{
		Name: floorTechnoCore, What: costWhatKernel, Replicas: tcdeploy.Replicas,
		CPUMilli: int64(tcdeploy.RequestCPUMilli), MemMiB: int64(tcdeploy.RequestMemMiB)}})
}

// kernelCostQuestion is the cost gate's question, from the cost fact, in
// exact cents, and against the limit l the deploy sets, which has every digit
// it was given (exactAmount): the fact's cents may be rounded.
func kernelCostQuestion(name string, l config.CostLimit, f plan.CostFact, namespaces []string) string {
	k := f.Standing[0]
	return fmt.Sprintf("\nDeploying the kernel to %q runs %d replica continuously (~$%s/month estimated) and\n"+
		"meters %s.\nOnce running it will stop applications, never the tunnel or the key holder, if\nspending reaches %s.",
		name, k.Replicas, amount(k.MonthCents), listText(namespaces), limitText(l, l.Amount))
}

// confirmCost is kernel deploy's cost gate, asked from the plan's cost fact
// f. --yes proceeds; a session with no terminal and no --yes is a usage
// error (kernelCostUsage), which names the plan's route (costRefusal, which
// refuses such a run before anything is opened).
func (c *kernelDeployCommand) confirmCost(env *Env, meta *config.InstanceMetadata, floor instanceFloor, f plan.CostFact, namespaces []string) (bool, error) {
	// The floor is shown whether or not the operator is being prompted: a
	// limit that cannot be met is a configuration mistake, and the moment the
	// enforcer is deployed is the last moment it is cheap to notice.
	warnIfBelowFloor(env.Err, meta.CostLimit, floor, "this instance fully provisioned")

	if c.deployer.assumeYes {
		return true, nil
	}
	if !isInteractive(env) {
		return false, kernelCostUsage(meta.CostLimit, f)
	}
	fprintln(env.Err, kernelCostQuestion(meta.Name, meta.CostLimit, f, namespaces))
	return newPrompter(env.In, env.Err).yesNo("Deploy it?")
}

// costRefusal is the refusal of a run with no terminal and no --yes (ADR
// 0024 M3b.8): the floor's warning, then the cost gate's usage error
// (kernelCostUsage), from the cost fact f and the record, which alone give
// it, before anything is opened, read or sent; the writer is opened only
// after a consent.
func (c *kernelDeployCommand) costRefusal(env *Env, meta *config.InstanceMetadata, f plan.CostFact) error {
	if warnIfBelowFloor(env.Err, meta.CostLimit, floorFull(meta), "this instance fully provisioned") {
		sayNotInFloor(env.Err, msgPublicNotLooked)
	}
	return kernelCostUsage(meta.CostLimit, f)
}

// kernelCostUsage is the cost gate's usage error without a terminal and
// without --yes, from the limit l and the cost fact f: below the floor or not.
// Each names the plan's route on every record: since ADR 0024 M3b.9 one that
// names no registry has a plan too (a registry to be created).
func kernelCostUsage(l config.CostLimit, f plan.CostFact) error {
	if f.BelowFloor {
		return usagef(msgKernelBelowFloorYes, terminalText(l.Currency)+" "+exactAmount(l.Amount), terminalText(l.Period), money(f.Currency, f.FloorMonthCents))
	}
	return usagef(msgKernelCostYes, amount(f.Standing[0].MonthCents))
}

// summarized is an interactive run on an instance with no reader route
// (ADR 0024 M3b.8, N1; askSummary). Run has refused a writer whose key
// this machine does not hold before it, by a stat (writerReadyHere). It
// prints what the deploy will do from the record and the flags alone
// (saySummary): its cost; the kernel's settings over the namespaces asked for
// and recorded, none of them checked against the cluster, which was not read;
// that nobody looked at what is public (msgPublicNotLooked); that
// --cost-limit changes the recorded limit, which Run asks about once the
// writer has read the kernel's own (msgLimitSummary); and on a record that
// names no image registry the notice that it is created after the yes
// (msgRegistryToCreate, ADR 0024 M3b.9). Then it asks the cost question,
// and opens the writer only after the yes (ConsentAnswered), returning it;
// Run computes the plan as the writer then, and refuses a block found there
// with nothing written. A no is no error, and returns no writer, having
// opened nothing and sent nothing, Google included: the registry ensure
// runs after the plan, after the yes.
func (c *kernelDeployCommand) summarized(ctx context.Context, env *Env, meta *config.InstanceMetadata, knobs kernelKnobs) (clusterApplier, error) {
	namespaces := parseNamespaces(c.namespaces)
	if meta.Kernel != nil {
		namespaces = unionNamespaces(namespaces, meta.Kernel.Namespaces)
	}
	reader, _ := meteredReaderNote(env, meta.Name, meta)
	cost := kernelCost(c.limited(meta), floorFull(meta))
	facts := []plan.Fact{cost, plan.KernelSettingsFact{
		Type: plan.TypeKernelSettings, Adapt: knobs.Adapt,
		AdaptCooldownS: int64(knobs.AdaptCooldown / time.Second), IntervalS: int64(knobs.Interval / time.Second),
		Namespaces: namespaces, Reader: reader, ReaderBindingsCreated: readerBindingsFor(reader, namespaces),
	}, noticeFact(msgPublicNotLooked)}
	if c.changesLimit(meta) {
		facts = append(facts, noticeFact(fmt.Sprintf(msgLimitSummary, limitText(meta.CostLimit, meta.CostLimit.Amount), limitText(meta.CostLimit, c.costLimit.value))))
	}
	saySummary(env, meta, append(facts, summaryRegistryNotice(meta)...))
	ok, err := c.confirmCost(env, c.limited(meta), floorFull(meta), cost, namespaces)
	if err != nil {
		return nil, err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil, nil
	}
	cl, err := c.deployer.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(consentAsk, true)})
	if err != nil {
		return nil, c.limitUnsent(meta, limitChange{}, err)
	}
	return cl, nil
}

type kernelDeployResult struct {
	Instance       string          `json:"instance"`
	Image          string          `json:"image"`
	Replicas       int             `json:"replicas"`
	Namespaces     []string        `json:"namespaces"`
	Namespace      string          `json:"namespace,omitempty"`
	ServiceAccount string          `json:"service_account,omitempty"`
	CostLimit      costLimitResult `json:"cost_limit"`
	// PreviousLimit is the limit the kernel had when this deploy gave it
	// another, and PreviousUnknown that it had one farcast could not read.
	// PreviousRecorded is what this machine's record said when this deploy
	// changed it. Each is absent when it says nothing.
	PreviousLimit    *costLimitResult `json:"previous_cost_limit,omitempty"`
	PreviousUnknown  bool             `json:"previous_cost_limit_unknown,omitempty"`
	PreviousRecorded *costLimitResult `json:"previous_recorded_cost_limit,omitempty"`
	Floor            float64          `json:"instance_floor_monthly_usd"`
	Adapt            bool             `json:"adapt"`
	Interval         string           `json:"interval"`
	AdaptCooldown    string           `json:"adapt_cooldown"`
	// Reader is the reader bound in ReaderBindings, every metered namespace;
	// both are empty unless 'reader grant' recorded the metered scope.
	Reader         string   `json:"reader,omitempty"`
	ReaderBindings []string `json:"reader_bindings_created,omitempty"`
}

func (r kernelDeployResult) Human(w io.Writer) error {
	fprintf(w, "Kernel deployed to %q (%d replica)\n", r.Instance, r.Replicas)
	fprintf(w, "  image      %s\n", r.Image)
	fprintf(w, "  meters     %s\n", strings.Join(r.Namespaces, ", "))
	limit := func(l costLimitResult) string { return limitText(config.CostLimit(l), l.Amount) }
	fprintf(w, "  limit      %s", limit(r.CostLimit))
	switch {
	case r.PreviousLimit != nil:
		fprintf(w, ", changed from %s", limit(*r.PreviousLimit))
	case r.PreviousUnknown:
		fprintf(w, "; which one the kernel had before is not known")
	}
	fprintln(w)
	if said := r.PreviousRecorded; said != nil && (r.PreviousLimit == nil || *r.PreviousLimit != *said) {
		fprintf(w, "  record     said %s until now\n", limit(*said))
	}
	fprintf(w, "  floor      ~%s %.2f/mo fully provisioned (estimated)\n", r.CostLimit.Currency, r.Floor)
	fprintf(w, "  interval   %s\n", r.Interval)
	if r.Adapt {
		fprintf(w, "  adapting   on, cooldown %s\n", r.AdaptCooldown)
	} else {
		fprintf(w, "  adapting   off\n")
	}
	printReaderBindings(w, r.Reader, r.ReaderBindings)
	fprintf(w, "\nIt stops applications, and before them what serves visitors. The tunnel and the\nkey holder are last-to-die:\n")
	fprintf(w, "stopping them would make storage impossible to unseal while the instance kept\n")
	fprintf(w, "billing.\n")
	return nil
}
