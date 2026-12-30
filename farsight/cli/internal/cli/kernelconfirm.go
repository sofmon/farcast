package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// kernelConfirmCommand pushes the cloud provider's own figure for a closed
// window into an instance.
//
// This is channel B1 of [ADR 0009] decision 4: the operator's machine already
// holds the cloud credential, so it reads the bill and pushes the number. The
// kernel never holds a billing credential — reading billing in-cluster would
// need a grant scoped to a *billing account*, which spans every project the
// operator owns and not just FarCast's.
//
// [ADR 0009]: ../../../../docs/adr/0009-technocore-kernel-and-cost-metering.md
type kernelConfirmCommand struct {
	deployer fatlineDeployer
	from     string
	to       string

	// amount is tracked with an explicit "was it given" flag rather than a
	// sentinel value, because zero is a real answer: an idle window genuinely
	// cost nothing. A -1 sentinel only exists once SetFlags has run, so a
	// command constructed any other way would read "unspecified" as
	// "confirmed zero" — the same distinction the kernel keeps between no
	// confirmation and a confirmed zero, and it has to hold here too.
	amount    float64
	amountSet bool

	// publicCost is the part of the amount that is for data strangers sent to
	// the public address (ADR 0026 decision 10). It knows whether it was given
	// for the same reason: --public-cost 0 is an answer, and an instance that
	// has published needs one.
	publicCost optionalAmount
}

func (*kernelConfirmCommand) Name() string { return "confirm" }
func (*kernelConfirmCommand) Synopsis() string {
	return "Push the provider's confirmed cost for a closed window into an instance"
}

func (*kernelConfirmCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast kernel confirm <instance> --amount <n> [--public-cost <n>] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [-y] [--plan | --confirm <digest>]

Tell the kernel what the cloud provider actually charged for a window that has
closed.

The kernel meters continuously from declared resource requests — that figure is
'expected'. This command supplies 'confirmed': the provider's own number, which
arrives late, corrects the estimate and calibrates the model behind it. It
counts toward the total that is compared with the limit, so it can stop
applications. Its part for data that strangers sent to a public address can
only close that address.

Windows must not overlap. With no --from, this continues from the end of the
last window pushed for the current period (or the period's start); with no --to,
it ends at today's UTC midnight — so running this daily appends one window per
day without any bookkeeping on your part.

A mistake is corrected by entering exactly the same days again, with --from and
--to: the newer entry replaces the older. Which is newer is told by the clock of
the machine it was entered on. So a machine whose clock is more than 15 minutes
behind TechnoCore's last look enters nothing. An entry that a wrong clock dated
more than 15 minutes later than now can be corrected at once: TechnoCore uses no
entry before its time, so it never counted. One dated less far ahead may have
counted already, and its correction is dated one second after it.

A confirmation cannot switch the guard off. If it disagrees with the kernel's
own estimate for those days by more than a factor of two, the larger of the two
counts for them, the bill does not correct the estimate for other days, and the
kernel reports the disagreement.

An instance that has published an application needs a second amount.
--public-cost is the part of --amount for data that strangers sent to the
public address, in whole cents, and --public-cost 0 says none was. TechnoCore
cannot count or stop that data. That part counts in the total, and never toward
stopping an application, so --yes covers it only when it is 0. A bill that is
only for days before the first publishing needs none. On such an instance --yes
also refuses a bill of more than twice what TechnoCore counted for the
same days. On every instance --yes refuses a correction that lowers what counts
toward stopping an application, and any correction while TechnoCore's last look
is more than 15 minutes old: what it does now cannot be told then.

Each confirmation is dated the UTC day it is made. --plan prints what the
command would push, and changes nothing: the window, its amount, the entry it
replaces, the windows recorded after it, and the document it would apply, with
the plan's digest. It reads no cluster. --confirm <digest> does exactly the
plan with that digest, and refuses, having written nothing, if anything the
plan binds has changed since. Three things are in the document that the plan
does not hold: the time of the entry, which is the time it is applied; the time
of an entry for other days that the instance holds with the same amount, which
is the instance's; and the version of the document it is written over, which is
read just before. A plan made on one UTC day is not the next day's: its window's
default end and its date both move, so it is made again.

After the consent and before it writes, it reads what the instance has
published, what the kernel has counted, and the document of confirmed figures
that it writes over. It keeps a figure in that document that this machine's
record lacks and that the kernel had not taken at its last checkpoint. Where the
record has another figure for those days that the instance does not have, the
instance's stays. The result names both. Under --confirm such a figure is a
refusal, because what is written has to be what the plan bound. It also refuses
there, with nothing written, a missing --public-cost, a kernel too old for what
is entered, and days that overlap a figure of the instance without being the
same days. An entry in this machine's record that can never count, because
TechnoCore has taken a figure for days that overlap it, is taken out of the
record, and the command says so. A push with --confirm for other days leaves it,
because it writes what its plan bound. With no --from the command never corrects
a figure that another machine entered. A document that another machine changed
after it was read is not written over: the command says so, and is run again.

A push that fails puts this machine's record back as it was. The message says
when the kernel may have the figure all the same. Running the same command again
is safe: the same figure entered twice counts once.

` + warnsOfPublic + ` It looks
after the consent.

In a terminal it asks before it records anything, and opens the instance's
writer only after the yes. There --amount is in whole cents, so that the
question names what is written. --yes is the writer's consent, given up front:
a scheduled run, such as a daily push from cron, passes --yes. With neither a
terminal nor an answer it is refused. An empty window asks nothing and is no
error, so a daily push that runs twice stays quiet.

The writer applies as the route the instance's record names: on fallback 3
the installer's key in credentials.yaml (the Google-made key 'farcast
install --google-made-key' stored); on the certificate route this machine's
writer certificate, an mTLS exchange at Google's STS and then
generateAccessToken as the writer's account. Opening it on the certificate
route may renew its leaf on this machine.`)
}

// The texts of kernel confirm's question (ADR 0024 M3b.8): the writer opens
// only after a consent, and kernel confirm asked none before.
const (
	// msgKernelConfirmYes is the refusal with no terminal and no answer.
	msgKernelConfirmYes = "'farcast kernel confirm' needs a terminal to confirm, or --yes" + consentSuffix
	// msgConfirmQuestion is the question, from the plan: the amount with
	// its currency, the instance, and the window as from..to.
	msgConfirmQuestion = "Record %s as instance %q's confirmed spending for %s?"
)

func (c *kernelConfirmCommand) SetFlags(fs *flag.FlagSet) {
	fs.Func("amount", "what the provider charged for the window (required)", func(v string) error {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("want a number, got %q", v)
		}
		c.amount, c.amountSet = f, true
		return nil
	})
	fs.Var(&c.publicCost, "public-cost", "the part of --amount for data that strangers sent to the public address; 0 is an answer (required once the instance has published)")
	fs.StringVar(&c.from, "from", "", "window start, YYYY-MM-DD (default: where the last push ended)")
	fs.StringVar(&c.to, "to", "", "window end, YYYY-MM-DD exclusive (default: today, UTC)")
	c.deployer.setYesFlag(fs, "the writer's consent: skip the question, as a scheduled push does")
	c.deployer.consent.register(fs)
}

// The texts of kernel confirm.
const (
	// msgNothingToConfirm is the empty window's line, with its two dates.
	msgNothingToConfirm = "Nothing to confirm: the window from %s to %s is empty."
	// msgAmountNotFinite refuses NaN and ±Inf, which no bill holds and no
	// document of the kernel's can carry (A23-40).
	msgAmountNotFinite = "--amount must be a finite number, got %v"
	// msgAmountTooLarge refuses an amount of maxAmount or more, whose cents a
	// plan could not state (S-R5-3).
	msgAmountTooLarge = "--amount must be less than 10000000000000, got %v"
	// msgAmountNotCents refuses an amount with a part of a cent in a terminal:
	// a question names two decimals (ADR 0026 decision 10).
	msgAmountNotCents = "--amount %s is not a whole number of cents, so the question would name another sum than the one that is written. " +
		"Enter it in whole cents"
	// msgWindowNotStated refuses a recorded window whose amount a plan
	// could not state: the instance, the window, and the amount.
	msgWindowNotStated = "instance %q records the confirmed window %s..%s at %v, which is not a finite amount below 10000000000000; " +
		"a plan cannot state it in cents, so correct it in the instance's metadata.yaml"
)

// maxAmount bounds every amount kernel confirm states, --amount's and each
// recorded window's. Below it an amount's cents are an integer that a
// float64 holds exactly and an int64 holds on every platform, so a plan
// states, to the cent, the amount it pushes; far above it, cents() wraps,
// and the plan would show one amount and push another.
const maxAmount = 1e13

func (c *kernelConfirmCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	// A 403 the writer met says whose it was, once (A20-9).
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(err, meta) }()
	if len(args) != 1 {
		return usagef("kernel confirm takes one instance argument")
	}
	mode, digest, err := c.deployer.consent.mode(c.deployer.assumeYes)
	if err != nil {
		return err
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
	if !c.amountSet {
		return usagef("--amount is required (what the provider charged for the window)")
	}
	if math.IsNaN(c.amount) || math.IsInf(c.amount, 0) {
		return usagef(msgAmountNotFinite, c.amount)
	}
	if c.amount < 0 {
		return usagef("--amount must not be negative, got %v", c.amount)
	}
	if c.amount >= maxAmount {
		return usagef(msgAmountTooLarge, c.amount)
	}
	if err := c.checkPublicCost(meta.CostLimit.Currency, mode); err != nil {
		return err
	}

	now := c.deployer.now().UTC()
	p, b, err := c.plan(ctx, env, meta, now)
	if err != nil {
		// Under --confirm too: a recomputation that refuses is its own
		// answer, given before any digest is compared (A23-19).
		return err
	}
	switch mode {
	case consentPlan:
		return printPlan(env, b, now)
	case consentConfirm:
		// The empty window is compared too, before it says anything (A23-8).
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
	}
	printNotices(env.Err, b)
	if p.empty {
		// Not an error: a daily push that runs twice in one day has nothing
		// new to confirm, and failing would make a cron job noisy for doing
		// exactly the right thing.
		return env.Printer.Print(confirmResult{Instance: name, Confirmed: false})
	}
	// A writer this machine could not open is refused in the words its open
	// would give (writerReadyHere: the recorded endpoint, the record and
	// cluster-ca.crt as the writer's open checks them, the writer's route,
	// and, by a stat, its key), before the question and before anything is
	// opened (ADR 0024 M3b.8): its yes could not be carried out. The empty
	// window above opens no writer, and is not refused.
	if !planAnswer(mode) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	// The question, from the plan, before anything of the writer is opened
	// (ADR 0024 M3b.8). --yes and --confirm are their own answers.
	if mode == consentAsk {
		ok, err := c.ask(env, name, meta, p)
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
	// never left holding a confirmation the cluster never got, which the
	// next push would skip. Under --confirm it opens only after the
	// comparison.
	cl, err := c.deployer.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(mode, true)})
	if err != nil {
		return err
	}

	// What the instance has published, what its kernel counted and which figures
	// it holds decide whether this one can be used, and only the writer, just
	// opened, can read them on every instance (ADR 0026 decision 10). Before the
	// record changes, so every refusal here leaves nothing written.
	effect, err := c.examine(ctx, cl, meta, p, mode, c.deployer.now().UTC().Truncate(time.Second))
	if err != nil && effect.drop != nil {
		// The one refusal that changes the record, and says so.
		meta.Kernel.Confirmations = slices.DeleteFunc(meta.Kernel.Confirmations, p.same)
		meta.UpdatedAt = now
		if save := env.ConfigDir.SaveInstanceMetadata(name, meta); save != nil {
			return fmt.Errorf("take an entry that can never count out of the record: %w. Nothing was written to the instance", save)
		}
	}
	if err != nil {
		return err
	}
	warnOfPublic(ctx, env.Err, cl, kube.Writer, meta, c.deployer.now(), "")
	if effect.asks {
		ok, err := c.askLowering(env, meta, effect)
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted. Nothing was written.")
			return nil
		}
		if err := effect.passed(name, c.deployer.now().UTC()); err != nil {
			return err
		}
	}
	manifest, err := confirmationsManifestAt(name, effect.written, effect.version)
	if err != nil {
		return err
	}

	// Recorded before the apply, like every other thing this CLI changes in a
	// cluster: a confirmation the cluster has and local state does not is one
	// the next push would try to add again.
	previous, updated := meta.Kernel.Confirmations, meta.UpdatedAt
	meta.Kernel.Confirmations = effect.written
	meta.UpdatedAt = now
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return fmt.Errorf("record the confirmation before pushing it: %w", err)
	}

	if err := cl.ApplyAt(ctx, manifest, effect.version); err != nil {
		// Put local state back, whole: a recorded confirmation the cluster never
		// received would silently be skipped by the next push, and the window
		// would go unconfirmed forever. If the figure landed after all, the next
		// push finds it in the document and keeps it.
		meta.Kernel.Confirmations, meta.UpdatedAt = previous, updated
		return notPushed(err, p, env.ConfigDir.SaveInstanceMetadata(name, meta))
	}

	return env.Printer.Print(c.result(name, meta.CostLimit.Currency, p, effect))
}

// ask is kernel confirm's question in a terminal (ADR 0024 M3b.8), phrased
// from the plan p: the amount in the instance's currency, the window, the
// part strangers caused and that it does not count toward stopping an
// application, and the entry it replaces (ADR 0026 decision 10). With no
// terminal it is msgKernelConfirmYes, or for a part that --yes does not cover
// the refusal that --yes gets.
func (c *kernelConfirmCommand) ask(env *Env, name string, meta *config.InstanceMetadata, p preparedKernelConfirm) (bool, error) {
	if !isInteractive(env) {
		if c.publicCost.value > 0 {
			return false, usagef(msgPublicCostNeverYes)
		}
		return false, usagef(msgKernelConfirmYes)
	}
	if !wholeCents(c.amount) {
		return false, usagef(msgAmountNotCents, strconv.FormatFloat(c.amount, 'f', -1, 64))
	}
	c.sayBefore(env, meta.CostLimit.Currency, p)
	return newPrompter(env.In, env.Err).yesNo(fmt.Sprintf(msgConfirmQuestion, money(meta.CostLimit.Currency, cents(c.amount)), name, p.window()))
}

// preparedKernelConfirm is every decision kernel confirm executes, made once
// by its plan: interactive runs, --yes and --confirm all execute from it.
type preparedKernelConfirm struct {
	from, to time.Time
	// periodStart and periodEnd bound the period that the kernel accounts for.
	periodStart, periodEnd time.Time
	// empty is a window with nothing in it: the command says so and writes
	// nothing.
	empty bool
	// next is the new entry, and kept every window the record holds after the
	// push, next among them. It has no EnteredAt here: that is the time of the
	// push and not of the plan (keptAt).
	next config.KernelConfirmation
	kept []config.KernelConfirmation
	// replaces is this record's entry for the same days, nil for days that it
	// holds no entry for.
	replaces *config.KernelConfirmation
}

// window is the plan's days as every text names them.
func (p preparedKernelConfirm) window() string {
	return p.from.Format(time.DateOnly) + ".." + p.to.Format(time.DateOnly)
}

// same reports whether k is for exactly the plan's days.
func (p preparedKernelConfirm) same(k config.KernelConfirmation) bool {
	return k.Start.Equal(p.from) && k.End.Equal(p.to)
}

// plan is kernel confirm's plan (design §9.4, A23-40): it reads the record
// alone, never the cluster. Its facts are the confirmation, the part of it
// for data strangers sent when --public-cost was given, the entry it replaces
// when the record holds one for the same days (ADR 0026 decision 10), then the
// one ConfigMap it applies; an empty window has the confirmation and its line,
// and no write (A23-8). The day now falls on is bound, as the window's
// default end and as the confirmation's date (AsOf), so a plan does not
// outlive its UTC day. The instant of the entry is not bound, or no plan could
// be confirmed: the ConfigMap is rendered without it, and Run adds it. Its
// options are --amount as the number it parsed to, --from and --to as the days
// they resolve to, and --public-cost as given (A23-28). kernel confirm has no
// block: a window outside the period, or one that overlaps another, is a usage
// error.
func (c *kernelConfirmCommand) plan(_ context.Context, _ *Env, meta *config.InstanceMetadata, now time.Time) (preparedKernelConfirm, plan.Bound, error) {
	var p preparedKernelConfirm
	periodStart, periodEnd, err := cost.PeriodFor(now, limitPeriod(meta.CostLimit))
	if err != nil {
		return p, plan.Bound{}, err
	}
	p.periodStart, p.periodEnd = periodStart, periodEnd
	if p.from, err = c.resolveFrom(meta, periodStart); err != nil {
		return p, plan.Bound{}, err
	}
	if p.to, err = resolveDay(c.to, dayStart(now)); err != nil {
		return p, plan.Bound{}, usagef("--to: %v", err)
	}
	from, to := p.from.Format(time.DateOnly), p.to.Format(time.DateOnly)
	asOf := dayStart(now)

	b := newBound("kernel confirm", meta, "none", "")
	b.Options = []plan.Option{
		{Flag: "amount", Value: strconv.FormatFloat(c.amount, 'f', -1, 64)},
		{Flag: "from", Value: from},
		{Flag: "public-cost", Value: c.publicCost.String()},
		{Flag: "to", Value: to},
	}
	confirmation := plan.ConfirmationFact{
		Type: plan.TypeConfirmation, From: from, To: to, AmountCents: cents(c.amount), AsOfDay: asOf.Format(time.DateOnly),
	}

	if !p.to.After(p.from) {
		p.empty = true
		if confirmation.WindowsAfter, err = confirmationWindows(meta.Name, meta.Kernel.Confirmations); err != nil {
			return p, plan.Bound{}, err
		}
		b.Facts = []plan.Fact{confirmation, noticeFact(fmt.Sprintf(msgNothingToConfirm, from, to))}
		return p, withIdentityRoute(b, meta), nil
	}
	if p.from.Before(periodStart) || p.to.After(periodEnd) {
		return p, plan.Bound{}, usagef("the window %s..%s falls outside the current %s period (%s..%s); the kernel only accounts for the period it is in",
			from, to, limitPeriod(meta.CostLimit), periodStart.Format(time.DateOnly), periodEnd.Format(time.DateOnly))
	}

	// AsOf is the day, not the instant: it is informational, and a plan that
	// bound the instant would never be confirmed (design §9.4, the clock).
	p.next = config.KernelConfirmation{Start: p.from, End: p.to, USD: c.amount, AsOf: asOf, PublicUSD: c.publicCost.value}
	if p.kept, p.replaces, err = mergeConfirmations(meta.Kernel.Confirmations, p.next, periodStart, periodEnd); err != nil {
		return p, plan.Bound{}, err
	}
	manifest, err := confirmationsManifest(p.kept)
	if err != nil {
		return p, plan.Bound{}, err
	}
	writes, err := applyFacts(manifest)
	if err != nil {
		return p, plan.Bound{}, err
	}
	if confirmation.WindowsAfter, err = confirmationWindows(meta.Name, p.kept); err != nil {
		return p, plan.Bound{}, err
	}
	b.Facts = append(append([]plan.Fact{confirmation}, c.publicFacts(p)...), writes...)
	return p, withIdentityRoute(b, meta), nil
}

// confirmationsManifest is the ConfigMap that carries ks to the kernel.
func confirmationsManifest(ks []config.KernelConfirmation) ([]byte, error) {
	return kernel.RenderConfigMap(tcdeploy.DefaultNamespace, kernel.DefaultConfirmationsName, toCostConfirmations(ks))
}

// confirmationWindows is ks, the windows instance name records, as a plan
// binds them: days, and cents. A window whose amount is not finite and
// below maxAmount is refused: its cents could not be stated (S-R5-3).
func confirmationWindows(name string, ks []config.KernelConfirmation) ([]plan.ConfirmationWindow, error) {
	out := make([]plan.ConfirmationWindow, 0, len(ks))
	for _, k := range ks {
		from, to := k.Start.UTC().Format(time.DateOnly), k.End.UTC().Format(time.DateOnly)
		if math.IsNaN(k.USD) || math.IsInf(k.USD, 0) || math.Abs(k.USD) >= maxAmount {
			return nil, fmt.Errorf(msgWindowNotStated, name, from, to, k.USD)
		}
		out = append(out, plan.ConfirmationWindow{From: from, To: to, AmountCents: cents(k.USD)})
	}
	return out, nil
}

// resolveFrom continues from where the last push ended, so running this daily
// appends one window per day with no bookkeeping by the operator.
func (c *kernelConfirmCommand) resolveFrom(meta *config.InstanceMetadata, periodStart time.Time) (time.Time, error) {
	if c.from != "" {
		t, err := resolveDay(c.from, time.Time{})
		if err != nil {
			return time.Time{}, usagef("--from: %v", err)
		}
		return t, nil
	}
	latest := periodStart
	for _, k := range meta.Kernel.Confirmations {
		if !k.End.Before(periodStart) && k.End.After(latest) {
			latest = k.End
		}
	}
	return latest, nil
}

func resolveDay(v string, fallback time.Time) (time.Time, error) {
	if v == "" {
		return fallback, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("want YYYY-MM-DD, got %q", v)
	}
	return t.UTC(), nil
}

func dayStart(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// limitPeriod is the instance's limit period, defaulting to monthly for
// instances recorded before the field was written.
func limitPeriod(l config.CostLimit) string {
	if l.Period == "" {
		return cost.PeriodMonthly
	}
	return l.Period
}

// mergeConfirmations adds one window to the set, dropping anything from an
// earlier period and refusing an overlap. An entry for exactly the same days
// is replaced and returned: entering them again is how a mistake is corrected
// (ADR 0026 decision 10).
//
// Overlaps are refused here rather than left to the kernel because the kernel's
// only recourse is to skip the window silently — it cannot ask. Refusing at the
// point of entry means the operator finds out while they still have the invoice
// open.
func mergeConfirmations(existing []config.KernelConfirmation, next config.KernelConfirmation,
	periodStart, periodEnd time.Time) (merged []config.KernelConfirmation, replaced *config.KernelConfirmation, err error) {
	out := make([]config.KernelConfirmation, 0, len(existing)+1)
	for _, k := range existing {
		if k.End.Before(periodStart) || k.Start.After(periodEnd) {
			continue // a previous period's; the kernel would skip it anyway
		}
		if k.Start.Equal(next.Start) && k.End.Equal(next.End) {
			replaced = &k
			continue
		}
		if next.Start.Before(k.End) && k.Start.Before(next.End) {
			return nil, nil, usagef("the window %s..%s overlaps one already confirmed (%s..%s, %.2f); "+
				"confirmations must not overlap. To correct that one, enter exactly its days again",
				next.Start.Format(time.DateOnly), next.End.Format(time.DateOnly),
				k.Start.Format(time.DateOnly), k.End.Format(time.DateOnly), k.USD)
		}
		out = append(out, k)
	}
	out = append(out, next)
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, replaced, nil
}

func toCostConfirmations(ks []config.KernelConfirmation) []cost.Confirmation {
	out := make([]cost.Confirmation, 0, len(ks))
	for _, k := range ks {
		out = append(out, toCostConfirmation(k))
	}
	return out
}

func toCostConfirmation(k config.KernelConfirmation) cost.Confirmation {
	return cost.Confirmation{Start: k.Start, End: k.End, USD: k.USD, AsOf: k.AsOf, PublicUSD: k.PublicUSD, EnteredAt: k.EnteredAt}
}

type confirmResult struct {
	Instance  string    `json:"instance"`
	Confirmed bool      `json:"confirmed"`
	From      time.Time `json:"from,omitempty"`
	To        time.Time `json:"to,omitempty"`
	Amount    float64   `json:"amount,omitempty"`
	Currency  string    `json:"currency,omitempty"`
	Windows   int       `json:"windows,omitempty"`

	// EnteredAt is the entry's time. TechnoCore uses the entry from its first look
	// after it, and of two entries for the same days it uses the newer one. later
	// is a time that is not now, but after the entry that was replaced.
	EnteredAt time.Time `json:"entered_at,omitzero"`
	later     bool
	// LookedAt is when TechnoCore last looked at the instance, there with
	// Applications, and with LookStale, which is a look too long ago by this
	// machine's clock.
	LookedAt  time.Time `json:"looked_at,omitzero"`
	LookStale bool      `json:"look_stale,omitempty"`

	// The rest is ADR 0026 decision 10's, and absent from the result of a
	// first entry on an instance that never published. PublicCost is the part
	// of Amount for data strangers sent, there whenever it was given, 0
	// included.
	PublicCost *float64 `json:"public_cost,omitempty"`
	// Replaces is the entry for the same days that this one corrects.
	// AlreadyHeld is an entry that the instance held with the same amounts.
	Replaces    *replacedFigure `json:"replaces,omitempty"`
	AlreadyHeld bool            `json:"already_held,omitempty"`
	// Kept are figures that the instance held and this machine's record did not.
	// They were written again with this one. LeftOut are ones that the kernel
	// never takes, and Renewed is a document that nobody could read, written
	// anew.
	Kept    []keptFigure    `json:"kept,omitempty"`
	LeftOut []leftOutFigure `json:"left_out,omitempty"`
	Renewed bool            `json:"document_renewed,omitempty"`
	// Applications is what counts toward stopping applications without this
	// entry and with it, worked out by TechnoCore's own rules from its last
	// checkpoint and the figures it had not taken then.
	Applications *applicationsFigure `json:"applications,omitempty"`
	// ApplicationsIfTaken is the same if TechnoCore has taken, since that
	// checkpoint, the figures that are dated a little ahead.
	ApplicationsIfTaken *applicationsFigure `json:"applications_if_taken,omitempty"`
	// TrafficTakenOff is the public traffic that TechnoCore counted itself in
	// those days, as far as it is taken off Amount before the rest of Amount
	// corrects the estimate.
	TrafficTakenOff float64 `json:"traffic_taken_off,omitempty"`
	// Discrepancy is what the kernel will report of this entry when it
	// disagrees with the model beyond the clamp.
	Discrepancy string `json:"discrepancy,omitempty"`
}

func (r confirmResult) Human(w io.Writer) error {
	if !r.Confirmed {
		fprintf(w, "Nothing new to confirm for %q.\n", r.Instance)
		return nil
	}
	fprintf(w, "Confirmed %s %.2f for %s..%s on %q (%d window(s) pushed)\n",
		r.Currency, r.Amount, r.From.Format(time.DateOnly), r.To.Format(time.DateOnly), r.Instance, r.Windows)
	r.writePublic(w)
	fprintf(w, "\n"+textConfirmedCounts+"\n", plan.Time(r.EnteredAt))
	if r.Applications == nil {
		fprintf(w, "%s\n", textConfirmedLarger)
	}
	if r.PublicCost != nil && *r.PublicCost > 0 {
		fprintf(w, "%s\n", textConfirmedPublic)
	}
	return nil
}
