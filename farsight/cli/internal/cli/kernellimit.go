package cli

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// kernel deploy and the cost limit (ADR 0026 decision 10). --cost-limit is the
// one way to change the limit install set. Until it, an instance at 90% of its
// limit could open its public address again only in a new month.
//
// The limit is what TechnoCore stops things by, so a change is asked on its own
// and --yes never covers it, a higher one no more than a lower one.
//
// A change is told from the cluster and not from this machine's record alone.
// The two can differ: a deploy that failed behind the kernel's Deployment, a
// record that could not be saved, another machine. Every deploy renders a
// limit, so every deploy that is planned reads which one the kernel has first.

const (
	msgCostLimitNotPositive = `--cost-limit must be > 0 (no default, no "unlimited")`
	msgCostLimitTooSmall    = "--cost-limit must be at least 0.01, got %v"
	msgCostLimitTooLarge    = "--cost-limit must be less than 10000000000000, got %v"
	msgCostLimitNotCents    = "--cost-limit must be a whole number of cents, got %v"

	// msgCostLimitNeverYes refuses --cost-limit under --yes, and with no
	// terminal to ask at, before anything is opened: the recorded limit, and
	// the one given.
	msgCostLimitNeverYes = "--cost-limit changes the cost limit from %s, which this machine's record says, to %s. " +
		"The limit decides what TechnoCore stops, so --yes does not cover that; confirm it in a terminal" + consentSuffix
	// msgKernelLimitNeverYes refuses under --yes a deploy that would give the
	// kernel another limit than it has: the kernel's, the recorded one, and
	// keepLimit's sentence.
	msgKernelLimitNeverYes = "the kernel has the cost limit %s, and this deploy would set %s, which this machine's record says. " +
		"The limit decides what TechnoCore stops, so --yes does not cover that, and nothing was written (%s). Confirm the change in a terminal" + consentSuffix
	// msgKernelLimitUnknownYes is it when the kernel's limit is not known:
	// limitNotStated's sentence, and the limit the deploy would set.
	msgKernelLimitUnknownYes = "which cost limit the kernel has is not known: %s. This deploy would set %s. " +
		"The limit decides what TechnoCore stops, so --yes does not cover that, and nothing was written; confirm it in a terminal" + consentSuffix

	// msgLimitNotStated is an unknown limit: the currency and the period.
	msgLimitNotStated = "its Deployment states no limit in %s/%s that farcast can read"
	// msgKeepLimit and msgKeepLimitNot are keepLimit's: the amount, and the
	// kernel's limit.
	msgKeepLimit    = "to keep the kernel's limit, give --cost-limit %s"
	msgKeepLimitNot = "no --cost-limit keeps the kernel's limit of %s: it takes whole cents only, and less than 10000000000000"

	// The change's own question: the instance, and the old and the new limit,
	// or the new one alone.
	msgCostLimitQuestion        = "Change the cost limit of %q from %s to %s?"
	msgCostLimitRecordQuestion  = "Change the cost limit in this machine's record of %q from %s to %s?"
	msgCostLimitUnknownQuestion = "Which cost limit the kernel has now is not known. Set the cost limit of %q to %s?"

	// msgLimitSummary is the summary's notice, before the cluster is read: the
	// recorded limit and the new one.
	msgLimitSummary = "this machine's record says the cost limit %s, and this deploy sets %s; " +
		"which one the kernel has is read after your yes, and the change is a question of its own then"

	// The refusals of a deploy whose plan's limits are no longer the ones
	// there: the old one and the new one, of the kernel or of the record.
	msgLimitMoved       = "the kernel's cost limit changed while this command ran, from %s to %s; nothing was written to the cluster"
	msgLimitRecordMoved = "the cost limit in this machine's record changed while this command ran, from %s to %s; nothing was written to the cluster"

	// What a deploy that failed says about the limit, after its own error,
	// when it was to change one. Before anything was applied, from what the
	// plan read: the kernel's limit, where it is known, and the recorded one.
	msgLimitUnsent        = "Nothing was written to the cluster, so the cost limit did not change: the kernel had %s when this command read it, and this machine's record says %s"
	msgLimitUnsentNone    = "Nothing was written to the cluster, so the cost limit did not change: the instance has no kernel, and this machine's record says %s"
	msgLimitUnsentUnknown = "Nothing was written to the cluster, so the cost limit did not change. Which one the kernel has is not known, and this machine's record says %s"
	// After an apply that failed, from the Deployment read again: the limit it
	// has now, the one it was to have, and the recorded one. msgLimitLanded is
	// said too when the record's save fails after the apply landed; it ends
	// with the flag that names the limit, where the record does not.
	msgLimitLanded     = "The kernel's Deployment has the cost limit %s now, and this machine's record says %s. Run 'farcast kernel deploy' again%s"
	msgLimitOther      = "The kernel's Deployment has the cost limit %s, not %s, and this machine's record says %s"
	msgLimitNone       = "The instance has no kernel, so nothing acts on a cost limit there, and this machine's record says %s"
	msgLimitUnread     = "Which cost limit the kernel has is not known: its Deployment could not be read. This machine's record says %s. The next 'farcast kernel deploy' reads it again before it changes anything"
	msgLimitUnreadable = "Which cost limit the kernel has is not known: %s. This machine's record says %s"
)

// limitReadTimeout bounds the read behind the message of a failed apply. That
// read is made after a Ctrl-C too, so nothing else would end it.
const limitReadTimeout = 10 * time.Second

// kernelArgsReader reads the arguments a container was given, and whether its
// Deployment is there (cluster.Client.ContainerArgs).
type kernelArgsReader interface {
	ContainerArgs(ctx context.Context, namespace, deployment, container string) (args []string, found bool, err error)
}

// checkCostLimit is what the flags and the record alone say about
// --cost-limit: the checks install makes of the same amount, that it is whole
// cents, which install does not ask, and that a change has a way to be asked.
// The recorded amount given again is no change of the record, whatever it is.
func (c *kernelDeployCommand) checkCostLimit(env *Env, meta *config.InstanceMetadata, mode consentMode) error {
	v := c.costLimit.value
	switch {
	case !c.costLimit.set:
		return nil
	case !finite(v):
		return usagef("%s", msgCostLimitNotFinite)
	case v <= 0:
		return usagef("%s", msgCostLimitNotPositive)
	case v >= maxAmount:
		return usagef(msgCostLimitTooLarge, v)
	case !c.changesLimit(meta):
		return nil
	case v < 0.01:
		return usagef(msgCostLimitTooSmall, exactAmount(v))
	case !wholeCents(v):
		return usagef(msgCostLimitNotCents, exactAmount(v))
	case mode == consentYes || mode == consentAsk && !isInteractive(env):
		return usagef(msgCostLimitNeverYes, limitText(meta.CostLimit, meta.CostLimit.Amount), limitText(meta.CostLimit, v))
	}
	return nil
}

// changesLimit reports whether this deploy changes the recorded limit.
func (c *kernelDeployCommand) changesLimit(meta *config.InstanceMetadata) bool {
	return c.costLimit.set && c.costLimit.value != meta.CostLimit.Amount
}

// limited is meta as the deploy leaves it: with the new limit, for what is
// rendered, compared and asked. It is a copy to read from, and is never saved:
// the record keeps the old limit until the deploy has landed.
func (c *kernelDeployCommand) limited(meta *config.InstanceMetadata) *config.InstanceMetadata {
	if !c.changesLimit(meta) {
		return meta
	}
	m := *meta
	m.CostLimit.Amount = c.costLimit.value
	return &m
}

// wholeCents reports whether v is a whole number of cents: the amount that a
// text with two decimals names is v itself.
func wholeCents(v float64) bool { return math.Abs(v) < maxAmount && float64(cents(v))/100 == v }

// exactAmount is a limit with nothing rounded: two decimals where they are all
// of it, and otherwise every digit it has. No two limits share a text.
func exactAmount(v float64) string {
	if wholeCents(v) {
		return amount(cents(v))
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// limitText is v as a limit in l's currency and period: "USD 50.00/monthly".
func limitText(l config.CostLimit, v float64) string {
	return limitOf(l.Currency, exactAmount(v), l.Period)
}

func limitOf(currency, amount, period string) string {
	return terminalText(currency) + " " + terminalText(amount) + "/" + terminalText(period)
}

// kernelLimit is the limit the kernel in the cluster has, by its Deployment.
type kernelLimit struct {
	read    bool // the cluster answered
	present bool // there is a Deployment
	known   bool // and it states a limit in the record's currency and period
	amount  float64
}

// readKernelLimit reads it through rd, one GET of TechnoCore's Deployment. Its
// arguments are what the kernel enforces, whatever an earlier checkpoint or
// this machine's record says.
func readKernelLimit(ctx context.Context, rd kernelArgsReader, meta *config.InstanceMetadata) (kernelLimit, error) {
	args, found, err := rd.ContainerArgs(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, tcdeploy.DefaultName)
	if err != nil {
		return kernelLimit{}, err
	}
	return kernelLimitIn(args, found, meta), nil
}

// kernelLimitIn is the limit in TechnoCore's own arguments, found saying that
// its Deployment is there.
func kernelLimitIn(args []string, found bool, meta *config.InstanceMetadata) kernelLimit {
	k := kernelLimit{read: true, present: found}
	if !found {
		return k
	}
	// The kernel's own defaults, for a record or an argument that names none.
	const currency, period = "USD", "monthly"
	if cmp.Or(argValue(args, "cost-currency"), currency) != cmp.Or(meta.CostLimit.Currency, currency) ||
		cmp.Or(argValue(args, "cost-period"), period) != cmp.Or(meta.CostLimit.Period, period) {
		return k // an amount of something else: no two of them compare
	}
	if v, err := strconv.ParseFloat(argValue(args, "cost-limit"), 64); err == nil && finite(v) && v > 0 {
		k.known, k.amount = true, v
	}
	return k
}

// argValue is the value of the flag name in args, as Go's flag package, which
// the kernel parses them with, takes it: the last one counts, with one dash or
// two, and with its value behind "=" or in the next argument.
func argValue(args []string, name string) string {
	value := ""
	for i, a := range args {
		flag, ok := strings.CutPrefix(a, "-")
		if !ok {
			continue
		}
		flag = strings.TrimPrefix(flag, "-")
		if v, ok := strings.CutPrefix(flag, name+"="); ok {
			value = v
		} else if flag == name && i+1 < len(args) {
			value = args[i+1]
		}
	}
	return value
}

// limitChange is the plan's part on the limit: the one the kernel has, and the
// change this deploy makes, nil when it makes none. recorded is the record's
// limit as the plan read it.
type limitChange struct {
	kernel   kernelLimit
	recorded config.CostLimit
	fact     *plan.CostLimitFact
}

// planLimit reads the kernel's limit through rd, in every deploy, and says what
// this one changes: the kernel's limit, the recorded one, or both. An instance
// with no kernel has nothing to change but its record.
//
// Where the kernel gets another limit, it reads TechnoCore's checkpoint too,
// and says what the new one does to what runs now. A bill that 'kernel confirm'
// has just entered is in no checkpoint for some minutes and counts from the
// kernel's next look on, so the ones in this machine's record are counted too.
// A checkpoint that is not there, or that this build cannot use, is no refusal:
// the limit can be changed all the same, and the plan says that it cannot tell.
func (c *kernelDeployCommand) planLimit(ctx context.Context, rd kernelPlanReader, meta *config.InstanceMetadata) (limitChange, error) {
	k, err := readKernelLimit(ctx, rd, meta)
	if err != nil {
		return limitChange{}, fmt.Errorf("read the kernel's cost limit: %w", err)
	}
	out := limitChange{kernel: k, recorded: meta.CostLimit}
	wanted := c.limited(meta).CostLimit.Amount
	has := k.known && k.amount == wanted
	if (has || !k.present) && !c.changesLimit(meta) {
		return out, nil
	}
	f := plan.CostLimitFact{
		Type: plan.TypeCostLimit, Currency: meta.CostLimit.Currency, Period: meta.CostLimit.Period, Kernel: plan.KernelLimitNone,
		NewAmount: exactAmount(wanted), RecordedAmount: exactAmount(meta.CostLimit.Amount), Counted: plan.CountedUnread,
	}
	out.fact = &f
	switch {
	case k.known:
		f.Kernel, f.OldAmount = plan.KernelLimitRead, exactAmount(k.amount)
	case k.present:
		f.Kernel = plan.KernelLimitUnknown
	}
	if has {
		return out, nil // only the record moves
	}

	raw, found, err := rd.ConfigMapValue(ctx, tcdeploy.DefaultNamespace, kernel.DefaultCheckpointName, kernel.CheckpointKey())
	if err != nil {
		return limitChange{}, fmt.Errorf("read the kernel's ledger: %w", err)
	}
	if !found {
		// A kernel that has stored nothing may have counted something.
		if !k.present {
			f.Counted = plan.CountedNothing
		}
		return out, nil
	}
	cp, ledger, err := decodeCheckpoint(raw)
	if err != nil {
		return out, nil
	}
	public := cp.Observed.Public
	// However old the look is: only the operator opens a closed one again.
	f.PublicStaysClosed = public != nil && public.State == string(lease.Closed)
	now := c.deployer.now().UTC()
	looked, stale := checkpointFreshness(cp, now)
	if stale {
		// Whatever its period: what the kernel charges for the time since is in
		// no figure that can be read now.
		f.Counted = plan.CountedStale
		if !looked.IsZero() {
			f.LookedAt = plan.Time(looked)
		}
		return out, nil
	}
	_, end := ledger.Period()
	if !now.Before(end) {
		// The kernel starts a new period at its next look, whatever this one
		// came to.
		f.Counted = plan.CountedNothing
		return out, nil
	}
	if meta.Kernel != nil {
		for _, bill := range toCostConfirmations(meta.Kernel.Confirmations) {
			// The kernel takes no entry before its time, and the ledger refuses
			// what does not count: an older entry than its own for the same days,
			// and days of another period. One from well before the kernel's last
			// look that the kernel does not hold never reached the instance.
			if !bill.EnteredAt.After(now) && bill.EnteredAt.After(looked.Add(-checkpointStaleAfter)) {
				_, _ = ledger.Confirm(bill)
			}
		}
	}
	accrued := ledger.Accrued()
	whole := cost.Assess(accrued.Total, wanted, 0, now, end).Level
	apps := cost.Assess(accrued.TotalForApps, wanted, 0, now, end).Level
	f.Counted, f.Level, f.AppsLevel = plan.CountedRead, whole.String(), apps.String()
	f.StopsApplications = apps.Acts()
	f.ClosesPublic = public != nil && whole.ClosesPublic() && (public.State == string(lease.Open) || public.State == string(lease.Resting))
	return out, nil
}

// costLimitLines is the change in the plan and before the question alike.
func costLimitLines(f plan.CostLimitFact) []string {
	limit := func(amount string) string { return limitOf(f.Currency, amount, f.Period) }
	wanted, recorded := limit(f.NewAmount), limit(f.RecordedAmount)
	var lines []string
	switch f.Kernel {
	case plan.KernelLimitRead:
		if f.OldAmount == f.NewAmount {
			return []string{
				"cost limit: the kernel has " + wanted + " already, so its limit does not change",
				"  this machine's record says " + recorded + ", and it takes the kernel's limit once the deploy has landed",
			}
		}
		lines = []string{fmt.Sprintf("cost limit: from %s to %s", limit(f.OldAmount), wanted)}
		if f.RecordedAmount != f.OldAmount {
			lines = append(lines, fmt.Sprintf("  the kernel has %s now, and this machine's record says %s", limit(f.OldAmount), recorded))
		}
		if f.RecordedAmount == f.NewAmount {
			lines = append(lines, "  "+keepLimit(f))
		}
	case plan.KernelLimitNone:
		lines = []string{
			fmt.Sprintf("cost limit: from %s to %s", recorded, wanted),
			"  the instance has no kernel yet, so " + recorded + " is what this machine's record says",
		}
	default:
		lines = []string{
			"cost limit: to " + wanted + "; which one the kernel has now is not known",
			"  " + limitNotStated(f.Currency, f.Period) + "; this machine's record says " + recorded,
		}
	}
	switch f.Counted {
	case plan.CountedRead:
		lines = append(lines, fmt.Sprintf("  of the new limit, by TechnoCore's last look and the bills in this machine's record, "+
			"all that is counted is %s, and what counts toward stopping applications is %s", levelText(f.Level), levelText(f.AppsLevel)))
		if f.ClosesPublic {
			lines = append(lines, "  it closes the public address: visitors reach nothing you have published until you open it again")
		}
	case plan.CountedNothing:
		lines = append(lines, "  TechnoCore has counted nothing against it in this period yet, so it stops nothing now")
	case plan.CountedStale:
		looked := "TechnoCore last looked at " + terminalText(f.LookedAt)
		if f.LookedAt == "" {
			looked = "TechnoCore's checkpoint does not say when it last looked"
		}
		lines = append(lines, "  "+looked+", so what the new limit stops now is not known",
			"  at its next look it can charge the time since its last one, and that can stop applications")
	default:
		return append(lines, "  what TechnoCore has counted is not known, so nothing here says whether the new limit stops anything now")
	}
	if f.PublicStaysClosed {
		lines = append(lines, "  the public address is closed, and no limit opens it again: that takes 'farcast publish budget'")
	}
	switch {
	case f.Counted != plan.CountedRead:
	case f.StopsApplications:
		lines = append(lines, "  it stops your applications, the most expensive first, and TechnoCore never starts them again")
	default:
		lines = append(lines, "  it stops no application now")
	}
	return lines
}

// limitNotStated is why the kernel's limit is not known.
func limitNotStated(currency, period string) string {
	return fmt.Sprintf(msgLimitNotStated, terminalText(currency), terminalText(period))
}

// keepLimit says how a deploy keeps the limit f's kernel has. One that is not
// whole cents, or that --cost-limit refuses for its size, cannot be given.
func keepLimit(f plan.CostLimitFact) string {
	if v, err := strconv.ParseFloat(f.OldAmount, 64); err != nil || !wholeCents(v) {
		return fmt.Sprintf(msgKeepLimitNot, limitOf(f.Currency, f.OldAmount, f.Period))
	}
	return fmt.Sprintf(msgKeepLimit, terminalText(f.OldAmount))
}

// levelText is a level of the limit in words.
func levelText(level string) string {
	switch level {
	case cost.LevelOK.String():
		return "less than half"
	case cost.LevelReached.String():
		return "all of it or more"
	}
	return terminalText(level) + " or more"
}

// limitRefusal is the refusal of a --yes run whose plan changes the limit, nil
// when it changes none. checkCostLimit has refused one that changes the record,
// so what is left is a kernel with another limit than the recorded one, or with
// one that is not known.
func (c *kernelDeployCommand) limitRefusal(f *plan.CostLimitFact) error {
	if f == nil {
		return nil
	}
	wanted := limitOf(f.Currency, f.NewAmount, f.Period)
	if f.Kernel != plan.KernelLimitRead {
		return usagef(msgKernelLimitUnknownYes, limitNotStated(f.Currency, f.Period), wanted)
	}
	return usagef(msgKernelLimitNeverYes, limitOf(f.Currency, f.OldAmount, f.Period), wanted, keepLimit(*f))
}

// limitConsent asks the change's own question, from the plan's fact, and is
// yes with nothing asked when no limit changes. It runs in a terminal alone:
// every other run was refused before it, or is confirmed by its digest.
func limitConsent(env *Env, name string, f *plan.CostLimitFact) (bool, error) {
	if f == nil {
		return true, nil
	}
	for _, line := range costLimitLines(*f) {
		fprintln(env.Err, line)
	}
	return newPrompter(env.In, env.Err).yesNo(limitQuestion(name, *f))
}

// limitQuestion names exactly what the yes does.
func limitQuestion(name string, f plan.CostLimitFact) string {
	limit := func(amount string) string { return limitOf(f.Currency, amount, f.Period) }
	switch {
	case f.Kernel == plan.KernelLimitUnknown:
		return fmt.Sprintf(msgCostLimitUnknownQuestion, name, limit(f.NewAmount))
	case f.Kernel == plan.KernelLimitNone:
		return fmt.Sprintf(msgCostLimitQuestion, name, limit(f.RecordedAmount), limit(f.NewAmount))
	case f.OldAmount == f.NewAmount:
		return fmt.Sprintf(msgCostLimitRecordQuestion, name, limit(f.RecordedAmount), limit(f.NewAmount))
	}
	return fmt.Sprintf(msgCostLimitQuestion, name, limit(f.OldAmount), limit(f.NewAmount))
}

// limitStill reads the kernel's limit and the record's once more, after the
// last thing before the apply that takes time, and refuses in moved, in the
// words of who was shown the plan (changedAfterPlan), when either is not the
// one the plan l read. A deploy that landed meanwhile, from another terminal
// or another machine, is not overwritten by a yes that never named its limit.
// What is left between this read and the kernel's Deployment is the record's
// save and the few documents before it in the stream: one that lands in those
// seconds is overwritten (docs/backlog.md, B237).
func (c *kernelDeployCommand) limitStill(ctx context.Context, env *Env, rd kernelArgsReader, name string, meta *config.InstanceMetadata, l limitChange, m consentMode) (moved, err error) {
	k, err := readKernelLimit(ctx, rd, meta)
	if err != nil {
		return nil, fmt.Errorf("read the kernel's cost limit once more before the deploy: %w", err)
	}
	if k != l.kernel {
		return changedAfterPlan(m, fmt.Sprintf(msgLimitMoved, kernelLimitText(l.recorded, l.kernel), kernelLimitText(l.recorded, k))), nil
	}
	now, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return nil, err
	}
	if now.CostLimit != l.recorded {
		return changedAfterPlan(m, fmt.Sprintf(msgLimitRecordMoved, limitText(l.recorded, l.recorded.Amount), limitText(now.CostLimit, now.CostLimit.Amount))), nil
	}
	return nil, nil
}

// kernelLimitText is the kernel's limit k as a refusal names it, l being the
// record's, whose currency and period a known one has.
func kernelLimitText(l config.CostLimit, k kernelLimit) string {
	switch {
	case !k.present:
		return "none, with no kernel there,"
	case !k.known:
		return "one that farcast cannot read"
	}
	return limitText(l, k.amount)
}

// limitUnsent is err, a failure after a yes and before the apply, with what it
// leaves of a limit that was to change: all of it. l is what the plan read of
// the kernel's own, and its zero value a plan that did not come to it.
func (c *kernelDeployCommand) limitUnsent(meta *config.InstanceMetadata, l limitChange, err error) error {
	if err == nil || l.fact == nil && !c.changesLimit(meta) {
		return err
	}
	recorded := limitText(meta.CostLimit, meta.CostLimit.Amount)
	switch {
	case l.kernel.known:
		return fmt.Errorf("%w. "+msgLimitUnsent, err, limitText(meta.CostLimit, l.kernel.amount), recorded)
	case l.kernel.read && !l.kernel.present:
		return fmt.Errorf("%w. "+msgLimitUnsentNone, err, recorded)
	}
	return fmt.Errorf("%w. "+msgLimitUnsentUnknown, err, recorded)
}

// limitAfterFailure says which limit the kernel has after an apply that failed,
// from its Deployment read once more, now, and from nothing older. The apply
// stops at its first failure, so the kernel may have the new limit while
// something after it is missing; an apply whose answer was lost may have
// landed; and an earlier deploy may have given it the new limit already. A
// Ctrl-C that ended the apply does not end this read.
func (c *kernelDeployCommand) limitAfterFailure(ctx context.Context, rd kernelArgsReader, meta *config.InstanceMetadata) string {
	recorded, wanted := limitText(meta.CostLimit, meta.CostLimit.Amount), c.limited(meta).CostLimit.Amount
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limitReadTimeout)
	defer cancel()
	k, err := readKernelLimit(ctx, rd, meta)
	switch {
	case err != nil:
		return fmt.Sprintf(msgLimitUnread, recorded)
	case !k.present:
		return fmt.Sprintf(msgLimitNone, recorded)
	case !k.known:
		return fmt.Sprintf(msgLimitUnreadable, limitNotStated(meta.CostLimit.Currency, meta.CostLimit.Period), recorded)
	case k.amount != wanted:
		return fmt.Sprintf(msgLimitOther, limitText(meta.CostLimit, k.amount), limitText(meta.CostLimit, wanted), recorded)
	}
	return c.limitLanded(meta)
}

// limitUnrecorded says which limits the kernel and the record have after a
// deploy that landed and could not be recorded, and "" when the two are one:
// set is the one this deploy gave the kernel, was the record's before. The
// record is read again, for what kept it from being saved can be another deploy
// on this machine, which recorded a limit of its own. Either of the two can have
// been the last to reach the kernel then, so its limit is read again too.
func (c *kernelDeployCommand) limitUnrecorded(ctx context.Context, env *Env, rd kernelArgsReader, name string, set, was config.CostLimit) string {
	if now, err := env.ConfigDir.LoadInstanceMetadata(name); err == nil {
		if now.CostLimit != was {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limitReadTimeout)
			defer cancel()
			recorded := limitText(now.CostLimit, now.CostLimit.Amount)
			switch k, err := readKernelLimit(ctx, rd, now); {
			case err != nil:
				return fmt.Sprintf(msgLimitUnread, recorded)
			case !k.present:
				return fmt.Sprintf(msgLimitNone, recorded)
			case !k.known:
				return fmt.Sprintf(msgLimitUnreadable, limitNotStated(now.CostLimit.Currency, now.CostLimit.Period), recorded)
			default:
				set.Amount = k.amount
			}
		}
		was = now.CostLimit
	}
	if was == set {
		return ""
	}
	with := ""
	if c.costLimit.set {
		with = " with --cost-limit " + exactAmount(set.Amount)
	}
	return fmt.Sprintf(msgLimitLanded, limitText(set, set.Amount), limitText(was, was.Amount), with)
}

// limitLanded says that the kernel has the limit this deploy sets and that the
// record does not follow yet, or says the same.
func (c *kernelDeployCommand) limitLanded(meta *config.InstanceMetadata) string {
	wanted, with := c.limited(meta).CostLimit.Amount, ""
	if c.changesLimit(meta) {
		with = " with --cost-limit " + exactAmount(wanted)
	}
	return fmt.Sprintf(msgLimitLanded, limitText(meta.CostLimit, wanted), limitText(meta.CostLimit, meta.CostLimit.Amount), with)
}

// replaced is what a deploy that landed put the new limit in the place of: the
// limit the kernel had, or that it had one that is not known, and the one meta,
// still the old record, says. Each is empty where nothing changed.
func (l limitChange) replaced(meta *config.InstanceMetadata) (kernel *costLimitResult, unknown bool, recorded *costLimitResult) {
	f := l.fact
	if f == nil {
		return nil, false, nil
	}
	old := costLimitResult(meta.CostLimit)
	if f.RecordedAmount != f.NewAmount {
		recorded = ptr(old)
	}
	if f.Kernel == plan.KernelLimitRead && f.OldAmount != f.NewAmount {
		old.Amount = l.kernel.amount
		kernel = &old
	}
	return kernel, f.Kernel == plan.KernelLimitUnknown, recorded
}
