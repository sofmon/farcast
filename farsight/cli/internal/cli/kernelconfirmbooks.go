package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// What an instance holds of the provider's figures, and what kernel confirm
// writes over it (ADR 0026 decision 10).
//
// Two places hold figures. The kernel reads the document farcast writes at
// every look, so an entry counts from the next look on. Its own checkpoint is
// what farcast can read of that, and it is written every few minutes, and not
// at all while the kernel is away. An entry can so be in force and in no
// checkpoint. A command that read the checkpoint alone would lower a figure
// that nobody told it of, and drop the entry of another machine. So both are
// read, and everything is decided by the kernel's own code over the two.

const (
	msgConfirmDocumentVersion = "the document of confirmed figures on instance %q (" + confirmedWhere + ") is in version %d, and this farcast writes version %d: " +
		"a newer farcast wrote it. Writing over it would lose what it holds. " + msgUpdateFarcast + ". Nothing was written"
	msgConfirmDocumentFigure = "the document of confirmed figures on instance %q (" + confirmedWhere + ") holds a figure that 'farcast kernel confirm' does not write: %s for %s. " +
		"farcast does not drop it and cannot record it. Run this command again once TechnoCore has taken it. Nothing was written"
	msgConfirmDocumentPlace = "the document of confirmed figures on instance %q (" + confirmedWhere + ") has the version %q, which farcast cannot write back to say what it read. Nothing was written"

	msgConfirmOverlaps = "instance %q already holds %s for %s, and those days overlap %s without being the same days. " +
		"TechnoCore uses one figure for a day, so only one of the two could count. To correct that figure, enter exactly its days again; " +
		"to add days, start after it with --from. Nothing was written"
	msgRecordOverlaps = "instance %q holds %s for %s, and no checkpoint of TechnoCore's that farcast read holds it yet. " +
		"This machine's record holds %s for %s, days that overlap them, and farcast cannot tell which of the two is right. " +
		"Run this command again once TechnoCore has taken the first. Nothing was written"
	// msgRecordNeverCounts is msgConfirmOverlaps for days that this machine's
	// record holds too: a run here ended between the record and the push, and
	// another machine entered other days that overlap them.
	msgRecordNeverCounts = "instance %q holds %s for %s, and those days overlap %s without being the same days. TechnoCore uses one figure for a day, " +
		"so the %s that this machine's record held for %s can never count, and it was taken out of the record. Nothing was written to the instance. " +
		"To correct the instance's figure, enter exactly its days again"
	msgKeptUnplanned = "instance %q holds what this plan does not: %s. The plan's document would lose it. " +
		"Confirm this in a terminal, which keeps it. For days that this machine's record does not name, a new plan can be confirmed too, once TechnoCore's checkpoint holds the figure. " +
		"Nothing was written"

	msgConfirmClockBehind = "the clock of instance %q was at %s when TechnoCore last looked, and this machine's clock says %s, so this machine's clock is behind. " +
		"The time of an entry says which of two figures for the same days is the newer one. Set this machine's clock right, then run this command again. Nothing was written"

	// What a correction does to what counts: the sentences of msgLoweringYes,
	// msgLoweringUnplanned and msgLoweringQuestion.
	textLowers      = "This correction lowers %s."
	textLowersNow   = "what counts toward stopping applications from %s to %s"
	textLowersLater = "what would count toward stopping applications from %s on, when the time of every figure has come: by what is counted now, from %s to %s"
	textLowersTaken = "what counts toward stopping applications, if TechnoCore has taken since its last look what is dated a little ahead, from %s to %s"
	textStaleTakes  = "By that look, this correction takes what counts toward stopping applications from %s to %s."

	// msgDefaultCorrects refuses a correction that nobody gave the days of: the
	// first of them, the days, the instance and its figure.
	msgDefaultCorrects = "with no --from, this command starts where this machine's record ends, on %s. Instance %q already holds %s for exactly the days %s, and this machine's record does not. " +
		"To correct that figure, name its days with --from and --to. To enter other days, start after them. Nothing was written"
	// msgAheadPassed refuses a yes that came too late: the days, and the time of
	// the entry they have.
	msgAheadPassed = "the figure that the instance holds for %s has the time %s, and that time came close or passed while the question waited. " +
		"TechnoCore may have taken that figure, so what this one changes is no longer what you were told. Nothing was written; run this command again"

	// A checkpoint that is no longer fresh, before such a correction and in every
	// result.
	textStaleLook = "TechnoCore last looked at this instance at %s. That is more than %d minutes ago by this machine's clock: " +
		"either TechnoCore is away, or this clock is ahead."
	textNoLook = "TechnoCore's checkpoint does not say when it last looked at this instance."

	msgPushUnknown = "push the confirmation: %w. The kernel may have this figure all the same. %s. " +
		"Run the same command again, with --from %s and --to %s: it reads first what the instance holds, and the same figure entered twice counts once"
	msgPushRefused  = "push the confirmation: %w. This figure was refused. %s"
	msgPushConflict = "push the confirmation: %w. The figures that the instance holds changed after this command read them, so this write was refused. %s. " +
		"Run the same command again: it reads them anew"
	textRecordAsBefore = "This machine's record is as it was before"
	textRecordHolds    = "This machine's record holds the figure, because it could not be put back (%v)"

	textDatedAhead = "That time is later than now. TechnoCore uses no figure before its time, so the old one never counted."
)

// confirmedWhere is the ConfigMap of the confirmed figures, as the refusals
// name it.
const confirmedWhere = deploy.DefaultNamespace + "/" + kernel.DefaultConfirmationsName

// confirmClockSlack is how far ahead of this machine's clock an entry can be
// dated and still have been taken by the kernel since its last checkpoint. Two
// machines' clocks differ a little, and the checkpoint is a few minutes old. So
// an entry within it is treated as one that counts, and is replaced by one
// dated a second after it; one beyond it has not counted yet. It is the age at
// which a checkpoint is stale: a kernel that is running has written one since.
const confirmClockSlack = checkpointStaleAfter

// instanceBooks is what the cluster holds of the provider's figures, read once
// and before anything is decided.
type instanceBooks struct {
	// found, unread and cp are the kernel's checkpoint: whether there is one,
	// why it cannot be read, and what it says.
	found  bool
	unread error
	cp     kernel.Checkpoint
	// ledger is the checkpoint's when current, which is when it is of the
	// period that the bill is of, and otherwise one of that period with nothing
	// in it.
	ledger  cost.Snapshot
	current bool

	// document is the figures that the kernel reads at its next look, and
	// version the resourceVersion they were read at, "" for a document that is
	// not there. unusable is one that no kernel can read either.
	document []cost.Confirmation
	version  string
	unusable bool
}

// readBooks reads the kernel's checkpoint, and the document last: it is the one
// that is written over.
func readBooks(ctx context.Context, rd kernelStateReader, meta *config.InstanceMetadata, p preparedKernelConfirm) (instanceBooks, error) {
	var b instanceBooks
	raw, found, err := rd.ConfigMapValue(ctx, deploy.DefaultNamespace, kernel.DefaultCheckpointName, kernel.CheckpointKey())
	if err != nil {
		return b, fmt.Errorf(msgConfirmUnread, fmt.Errorf("read the kernel's ledger: %w", err))
	}
	if b.found = found; found {
		b.cp, _, b.unread = decodeCheckpoint(raw)
		s := b.cp.Ledger
		if b.current = b.unread == nil && !p.from.Before(s.PeriodStart) && !p.to.After(s.PeriodEnd); b.current {
			b.ledger = s
		}
	}
	if !b.current {
		empty, err := cost.NewLedger(p.periodStart, p.periodEnd)
		if err != nil {
			return b, err
		}
		b.ledger = empty.Snapshot()
	}

	data, version, found, err := rd.ConfigMapData(ctx, deploy.DefaultNamespace, kernel.DefaultConfirmationsName)
	if err != nil {
		return b, fmt.Errorf(msgConfirmUnread, fmt.Errorf("read the confirmed figures that the instance holds: %w", err))
	}
	if !found {
		return b, nil
	}
	b.version = version
	// The kernel's own reader decides what is in it.
	b.document, err = (&kernel.ConfigMapConfirmations{Client: readConfigMap(data)}).Load(ctx)
	if err == nil {
		return b, nil
	}
	if v := documentVersion(data[kernel.ConfirmationsKey()]); v > kernel.ConfirmationsVersion {
		// A kernel of that version reads it, and this farcast does not know what
		// it would lose.
		return b, withKind(kindVersionSkew, fmt.Errorf(msgConfirmDocumentVersion, meta.Name, v, kernel.ConfirmationsVersion))
	}
	b.unusable = true
	return b, nil
}

// readConfigMap is a ConfigMap's data that was read already, for the kernel's
// own reader of it.
type readConfigMap map[string]string

func (m readConfigMap) GetConfigMap(context.Context, string, string) (*tkube.ConfigMap, error) {
	return &tkube.ConfigMap{Data: m}, nil
}

func (readConfigMap) SaveConfigMap(context.Context, string, tkube.ConfigMap) error {
	return errors.New("cli: the confirmed figures are read here, and never written")
}

// documentVersion is the version that a document names, whatever else is in
// it, and 0 for one that names none.
func documentVersion(raw string) int {
	var doc struct {
		Version int `json:"version"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return 0
	}
	return doc.Version
}

// unfit is why the checkpoint cannot tell what a figure changes, and nil when
// it can.
func (b instanceBooks) unfit(name string, published bool) error {
	switch {
	case !b.found:
		return withKind(kindNotCheckpointed, fmt.Errorf(msgConfirmNoCheckpoint, name))
	case b.unread != nil:
		return fmt.Errorf(msgConfirmUnread, b.unread)
	case b.cp.PublicVersion < kernel.PublicVersion && published:
		return withKind(kindVersionSkew, fmt.Errorf(msgConfirmOldKernel, name, name))
	case b.cp.PublicVersion < kernel.PublicVersion:
		return withKind(kindVersionSkew, fmt.Errorf(msgCorrectOldKernel, name, name))
	case !b.current:
		return fmt.Errorf(msgConfirmOtherPeriod, name, name)
	}
	return nil
}

// held are the kernel's own figures, as of its last checkpoint.
func (b instanceBooks) held() []cost.Confirmation { return b.ledger.Confirmations }

// inForce is every figure that the instance holds, the newest for any days, as
// the kernel's ledger has them once it has read the document and the time of
// each has come. leftOut are the document's that it never takes. A figure of a
// period that is over is in neither: nothing counts it any more.
func (b instanceBooks) inForce(p preparedKernelConfirm, horizon time.Time) (figures []cost.Confirmation, leftOut []leftOutFigure, err error) {
	l, err := cost.Restore(b.ledger)
	if err != nil {
		return nil, nil, fmt.Errorf(msgConfirmUnread, fmt.Errorf("restore the kernel's ledger: %w", err))
	}
	document := slices.Clone(b.document)
	slices.SortStableFunc(document, func(x, y cost.Confirmation) int { // what is dated ahead is taken last
		return boolCompare(x.EnteredAt.After(horizon), y.EnteredAt.After(horizon))
	})
	for _, k := range document {
		if k.End.After(k.Start) && !k.End.After(p.periodStart) {
			continue
		}
		_, err := l.Confirm(k)
		switch {
		case err == nil, errors.Is(err, cost.ErrWindowOverlaps) && slices.ContainsFunc(l.Snapshot().Confirmations, sameDaysAs(k)):
			// Taken, or older than the one that is held for the same days.
		case errors.Is(err, cost.ErrWindowOverlaps):
			leftOut = append(leftOut, leftOutFigure{recordedFigure: recordedFigureOf(k), Reason: reasonOverlapped})
		case errors.Is(err, cost.ErrWindowOutsidePeriod):
			leftOut = append(leftOut, leftOutFigure{recordedFigure: recordedFigureOf(k), Reason: "its days are not all in the current period"})
		default:
			leftOut = append(leftOut, leftOutFigure{recordedFigure: recordedFigureOf(k), Reason: fmt.Sprintf("TechnoCore cannot use it (%v)", err)})
		}
	}
	return l.Snapshot().Confirmations, leftOut, nil
}

func boolCompare(x, y bool) int {
	switch {
	case x == y:
		return 0
	case y:
		return -1
	}
	return 1
}

func sameDaysAs(k cost.Confirmation) func(cost.Confirmation) bool {
	return func(o cost.Confirmation) bool { return k.Start.Equal(o.Start) && k.End.Equal(o.End) }
}

func overlaps(x, y cost.Confirmation) bool { return x.Start.Before(y.End) && y.Start.Before(x.End) }

func sameFigure(x, y cost.Confirmation) bool { return x.USD == y.USD && x.PublicUSD == y.PublicUSD }

// decide holds the plan against what the instance holds, and refuses what the
// kernel could not use or would misread. What it returns is what is written and
// what that does (ADR 0026 decision 10).
func (c *kernelConfirmCommand) decide(meta *config.InstanceMetadata, p preparedKernelConfirm, mode consentMode,
	entered time.Time, published bool, b instanceBooks) (confirmEffect, error) {
	e := confirmEffect{version: b.version, renewed: b.unusable, now: entered, entered: entered}
	horizon := entered.Add(confirmClockSlack)
	if err := b.clock(&e, meta.Name, horizon); err != nil {
		return e, err
	}
	if e.looked.After(entered) {
		// This clock is behind, by less than what is refused. Whether the kernel
		// can have taken an entry since is told by its own clock.
		horizon = e.looked.Add(confirmClockSlack)
	}
	e.horizon = horizon
	inForce, leftOut, err := b.inForce(p, horizon)
	if err != nil {
		return e, err
	}
	e.leftOut = leftOut
	next := toCostConfirmation(p.next)
	e.date(p, next, inForce, horizon)
	corrects := e.replaced != nil && (e.ahead || !sameFigure(*e.replaced, next))

	if c.from == "" && e.unnamed && corrects {
		// A daily run's bill is for the days since the last one. It must not take
		// the place of another machine's bill, which can be for more days.
		return e, usagef(msgDefaultCorrects, p.from.Format(time.DateOnly), meta.Name, figureText(meta.CostLimit.Currency, *e.replaced), p.window())
	}

	// The checkpoint is needed for a bill that strangers can have a part in, and
	// for a correction. The same figure again is none, for a run whose answer was
	// lost is repeated like that, unless the one there does not count yet: this
	// one counts at once, and can lower what an older one makes count until then.
	unfit := b.unfit(meta.Name, published)
	if unfit != nil && (published || corrects) {
		return e, unfit
	}
	for _, k := range inForce {
		if !overlaps(k, next) || sameDaysAs(next)(k) {
			continue
		}
		return e, b.overlapped(&e, meta, p, k)
	}
	if counted := countedIn(b.ledger, p.from, p.to); mode == consentYes && published && c.amount > 2*counted {
		cur := meta.CostLimit.Currency
		return e, usagef(msgConfirmTwiceYes, money(cur, cents(c.amount)), p.window(), money(cur, cents(counted)))
	}
	if err := b.keep(&e, meta, p, mode, inForce); err != nil {
		return e, err
	}
	if mode == consentConfirm && len(e.kept) > 0 {
		// What is written has to be what the plan bound.
		return e, withKind(kindPlanChanged, fmt.Errorf(msgKeptUnplanned, meta.Name, keptText(meta.CostLimit.Currency, e.kept)))
	}
	if unfit != nil || !published && e.replaced == nil {
		return e, nil
	}
	if err := e.compare(b, next); err != nil {
		return e, err
	}
	if !corrects {
		return e, nil
	}
	return e, e.lowering(meta, p, mode)
}

// clock refuses a machine whose clock is behind the instance's by more than
// two clocks differ. The kernel keeps the newer of two entries and skips the
// other without a word, so an entry with a time from the past could be dropped,
// and every other machine's would look as if it were dated ahead. A clock that
// is ahead cannot be told from a kernel that is away: both leave a checkpoint
// that looks old, which is said.
func (b instanceBooks) clock(e *confirmEffect, name string, horizon time.Time) error {
	if !b.found || b.unread != nil {
		return nil
	}
	e.looked, e.stale = checkpointFreshness(b.cp, e.now)
	at := e.looked
	for _, k := range b.held() { // the kernel takes no entry before its time
		if k.EnteredAt.After(at) {
			at = k.EnteredAt
		}
	}
	if at.After(horizon) {
		return fmt.Errorf(msgConfirmClockBehind, name, plan.Time(at), plan.Time(e.now))
	}
	return nil
}

// overlapped refuses days that overlap k, an entry of the instance's for other
// days. Where this machine's record holds an entry for exactly the refused days
// and the kernel has taken k, the record's can never count: it goes, or the
// plan would refuse k's own days for it, and k could not be corrected here.
func (b instanceBooks) overlapped(e *confirmEffect, meta *config.InstanceMetadata, p preparedKernelConfirm, k cost.Confirmation) error {
	cur := meta.CostLimit.Currency
	if p.replaces == nil {
		return fmt.Errorf(msgConfirmOverlaps, meta.Name, figureText(cur, k), daysText(k), p.window())
	}
	mine := toCostConfirmation(*p.replaces)
	if !b.neverCounts(mine) {
		return fmt.Errorf(msgRecordOverlaps, meta.Name, figureText(cur, k), daysText(k), figureText(cur, mine), daysText(mine))
	}
	e.drop = p.replaces
	return fmt.Errorf(msgRecordNeverCounts, meta.Name, figureText(cur, k), daysText(k), p.window(), figureText(cur, mine), daysText(mine))
}

// neverCounts reports whether k is an entry that the kernel can never take: it
// has taken one for days that overlap k's and are not the same days, and it
// uses one figure for a day.
func (b instanceBooks) neverCounts(k cost.Confirmation) bool {
	return slices.ContainsFunc(b.held(), func(o cost.Confirmation) bool { return overlaps(o, k) && !sameDaysAs(k)(o) })
}

// passed refuses the yes to the second question when the instance's entry that
// is replaced was dated ahead and no longer is: the kernel may have taken it
// while the question waited, and would then skip this one, which is the older of
// the two.
func (e *confirmEffect) passed(name string, now time.Time) error {
	if !e.ahead || !e.theirs || e.replaced.EnteredAt.After(now.Add(confirmClockSlack)) {
		return nil
	}
	return fmt.Errorf(msgAheadPassed, daysText(*e.replaced), plan.Time(e.replaced.EnteredAt))
}

// date finds the figure that the new entry replaces, and gives the entry its
// time.
//
// What is replaced is the instance's figure for the same days, and this
// machine's own record only where the instance holds none: a record can hold a
// figure that never got there. The same figure again changes nothing, so it
// keeps the time it has: a later one would only wait for a clock that is ahead.
// Any other is entered now, or a second after the entry it replaces when the
// other machine's clock is a little ahead of this one.
func (e *confirmEffect) date(p preparedKernelConfirm, next cost.Confirmation, inForce []cost.Confirmation, horizon time.Time) {
	if p.replaces != nil {
		mine := toCostConfirmation(*p.replaces)
		e.replaced = &mine
	}
	if i := slices.IndexFunc(inForce, sameDaysAs(next)); i >= 0 {
		theirs := inForce[i]
		// The plan reads the record alone.
		e.unnamed = e.replaced == nil || !sameFigure(*e.replaced, theirs)
		e.replaced, e.theirs = &theirs, true
		e.again = sameFigure(theirs, next) && !theirs.EnteredAt.IsZero() && !theirs.EnteredAt.After(horizon)
	}
	switch k := e.replaced; {
	case k == nil:
	case e.again:
		e.entered = k.EnteredAt
	case k.EnteredAt.After(horizon):
		e.ahead = true
	case !e.entered.After(k.EnteredAt):
		e.entered = k.EnteredAt.UTC().Truncate(time.Second).Add(time.Second)
	}
}

// keep puts together what is written: this machine's record with the new entry,
// and every figure of the instance's that would be lost without it. The kernel
// reads nothing but that document, so a figure left out of it before the kernel
// took it would be gone, and nobody would hear of it. An older entry in it does
// no harm to one that the kernel holds. A newer one corrects it, so where the
// record has a newer one that the instance does not, the instance's stays: that
// is the one that stays, and no answer of a person's was to this change. An
// entry of the record's that can never count is not written again, but for a
// digest's run, which writes what the plan bound: the kernel skips it.
func (b instanceBooks) keep(e *confirmEffect, meta *config.InstanceMetadata, p preparedKernelConfirm, mode consentMode, inForce []cost.Confirmation) error {
	cur := meta.CostLimit.Currency
	next := toCostConfirmation(p.next)
	for _, k := range p.keptAt(e.entered) {
		mine := toCostConfirmation(k)
		if p.same(k) || !b.neverCounts(mine) {
			e.written = append(e.written, k)
			continue
		}
		if mode == consentConfirm {
			// The document holds it again, so it is not named as left out.
			e.written = append(e.written, k)
			e.leftOut = slices.DeleteFunc(e.leftOut, func(o leftOutFigure) bool { return sameDaysAs(mine)(o.confirmation()) })
			continue
		}
		// The document can hold it too, from an earlier push. It is named once.
		f := leftOutFigure{recordedFigure: recordedFigureOf(mine), Reason: reasonOverlapped, Recorded: true}
		e.leftOut = slices.DeleteFunc(e.leftOut, func(o leftOutFigure) bool { return sameDaysAs(mine)(o.confirmation()) })
		e.leftOut = append(e.leftOut, f)
	}
	for _, k := range inForce {
		if sameDaysAs(next)(k) {
			continue
		}
		i := slices.IndexFunc(e.written, func(o config.KernelConfirmation) bool { return sameDaysAs(k)(toCostConfirmation(o)) })
		held := slices.ContainsFunc(b.held(), func(o cost.Confirmation) bool { return sameDaysAs(k)(o) && !k.EnteredAt.After(o.EnteredAt) })
		if i < 0 {
			if held {
				continue
			}
			for _, r := range toCostConfirmations(e.written) {
				if overlaps(r, k) {
					return fmt.Errorf(msgRecordOverlaps, meta.Name, figureText(cur, k), daysText(k), figureText(cur, r), daysText(r))
				}
			}
			if math.Abs(k.USD) >= maxAmount || !dayStart(k.Start).Equal(k.Start) || !dayStart(k.End).Equal(k.End) {
				return withKind(kindDocumentUnreadable, fmt.Errorf(msgConfirmDocumentFigure, meta.Name, figureText(cur, k), daysText(k)))
			}
			e.kept = append(e.kept, keptEntry{Confirmation: k})
			e.written = append(e.written, asRecorded(k))
			continue
		}
		switch mine := toCostConfirmation(e.written[i]); {
		case sameFigure(mine, k):
			// Entered on both machines. The instance's time stays: a later one can
			// be from a clock that is ahead, and the kernel would wait for it.
			e.written[i].EnteredAt = k.EnteredAt
		case held && !mine.EnteredAt.After(k.EnteredAt):
		default:
			e.kept = append(e.kept, keptEntry{k, &mine})
			e.written[i] = asRecorded(k)
		}
	}
	slices.SortFunc(e.written, func(x, y config.KernelConfirmation) int { return x.Start.Compare(y.Start) })
	return nil
}

// keptEntry is a figure of the instance's that is written again, and mine the
// other figure that this machine's record held for the same days, nil for none.
type keptEntry struct {
	cost.Confirmation
	mine *cost.Confirmation
}

// asRecorded is an entry of the instance's as the record holds it.
func asRecorded(k cost.Confirmation) config.KernelConfirmation {
	return config.KernelConfirmation{Start: k.Start, End: k.End, USD: k.USD, AsOf: k.AsOf, PublicUSD: k.PublicUSD, EnteredAt: k.EnteredAt}
}

// compare works out what counts toward stopping applications without this entry
// and with it. Both come from the ledger's own arithmetic on the kernel's last
// checkpoint and the document it reads next: a public part of one dollar can
// move the figure by more than a dollar, because the rest of the bill also
// corrects the estimate for the days that no bill covers yet.
func (e *confirmEffect) compare(b instanceBooks, next cost.Confirmation) error {
	written := toCostConfirmations(e.written)
	// An entry counts from its time on. The new one is compared all the same:
	// date can give it a time a little later than now.
	at := e.now
	if e.looked.After(at) {
		at = e.looked
	}
	ahead := func(k cost.Confirmation) bool { return k.EnteredAt.After(at) && !k.EnteredAt.Equal(e.entered) }
	ledger := func(looks ...[]cost.Confirmation) (*cost.Ledger, error) {
		l, err := cost.Restore(b.ledger)
		if err != nil {
			return nil, fmt.Errorf(msgConfirmUnread, fmt.Errorf("restore the kernel's ledger: %w", err))
		}
		for _, look := range looks {
			for _, k := range look {
				// The kernel skips a figure it cannot use and goes on, and so does
				// this.
				_, _ = l.Confirm(k)
			}
		}
		return l, nil
	}
	forApps := func(l *cost.Ledger) float64 { return l.Accrued().TotalForApps }

	now := slices.DeleteFunc(slices.Clone(b.document), ahead)
	before, err := ledger(now)
	if err != nil {
		return err
	}
	after, err := ledger(now, slices.DeleteFunc(slices.Clone(written), ahead))
	if err != nil {
		return err
	}
	e.figures = &applicationsFigure{Before: forApps(before), After: forApps(after)}
	// An entry dated up to the horizon can have been taken since the checkpoint,
	// and count already while one that is dated later does not.
	beyond := func(k cost.Confirmation) bool { return k.EnteredAt.After(e.horizon) && !k.EnteredAt.Equal(e.entered) }
	since := slices.DeleteFunc(slices.Clone(b.document), beyond)
	if len(since) != len(now) {
		taken, err := ledger(now, since)
		if err != nil {
			return err
		}
		then, err := ledger(now, since, slices.DeleteFunc(slices.Clone(written), beyond))
		if err != nil {
			return err
		}
		e.taken = &applicationsFigure{Before: forApps(taken), After: forApps(then)}
	}
	e.traffic = trafficTakenOff(b.ledger, next)
	for _, d := range after.Accrued().Discrepancies {
		if sameDaysAs(next)(d.Confirmation) {
			e.discrepancy = d.String()
		}
	}
	for _, k := range slices.Concat(b.document, written) {
		if ahead(k) && k.EnteredAt.After(e.laterFrom) {
			e.laterFrom = k.EnteredAt
		}
	}
	if e.laterFrom.IsZero() {
		return nil
	}
	// A figure that does not count yet would once its time has come: the one that
	// is replaced, or one for other days.
	with, err := ledger(now, b.document)
	if err != nil {
		return err
	}
	without, err := ledger(now, written)
	if err != nil {
		return err
	}
	e.later = &applicationsFigure{Before: forApps(with), After: forApps(without)}
	return nil
}

// lowering refuses a correction that takes weight off the guard without a
// person's answer to the two figures (ADR 0026 decision 10), and says when to
// ask for it. So does a correction whose two figures are from a checkpoint that
// is no longer fresh: what it does now is not known.
//
// A first entry may lower the estimate: that is what it is for, within the
// clamp, and --yes covers it as it always has.
func (e *confirmEffect) lowering(meta *config.InstanceMetadata, p preparedKernelConfirm, mode consentMode) error {
	cur := meta.CostLimit.Currency
	does := e.does(cur)
	switch {
	case does == "":
	case mode == consentYes && e.unnamed:
		return usagef(msgLoweringYesUnnamed, does) // a digest is refused too, next
	case mode == consentYes:
		return usagef(msgLoweringYes, does)
	case mode == consentConfirm && e.unnamed:
		return fmt.Errorf(msgLoweringUnplanned, meta.Name, figureText(cur, *e.replaced), p.window(), does)
	case mode == consentAsk:
		e.asks = true
	}
	return nil
}

// does says what the correction lowers, with the figures, and whether they are
// old. It is "" for one that lowers nothing by a fresh checkpoint.
func (e *confirmEffect) does(currency string) string {
	var parts, said []string
	lower := func(f *applicationsFigure) bool { return f != nil && cents(f.After) < cents(f.Before) }
	if f := e.figures; lower(f) {
		parts = append(parts, fmt.Sprintf(textLowersNow, money(currency, cents(f.Before)), money(currency, cents(f.After))))
	}
	if f := e.taken; lower(f) && (e.later == nil || cents(f.Before) != cents(e.later.Before) || cents(f.After) != cents(e.later.After)) {
		parts = append(parts, fmt.Sprintf(textLowersTaken, money(currency, cents(f.Before)), money(currency, cents(f.After))))
	}
	if f := e.later; lower(f) {
		parts = append(parts, fmt.Sprintf(textLowersLater, plan.Time(e.laterFrom), money(currency, cents(f.Before)), money(currency, cents(f.After))))
	}
	if e.stale {
		said = append(said, lookText(e.looked))
	}
	switch f := e.figures; {
	case len(parts) > 0:
		said = append(said, fmt.Sprintf(textLowers, strings.Join(parts, ", and ")))
	case e.stale:
		said = append(said, fmt.Sprintf(textStaleTakes, money(currency, cents(f.Before)), money(currency, cents(f.After))))
	}
	return strings.Join(said, " ")
}

// lookText is what is said of a checkpoint that is no longer fresh.
func lookText(looked time.Time) string {
	if looked.IsZero() {
		return textNoLook
	}
	return fmt.Sprintf(textStaleLook, plan.Time(looked), int(checkpointStaleAfter/time.Minute))
}

// figureText is a figure that the instance or the record holds. It is never
// rounded: these texts say what is kept, dropped or replaced.
func figureText(currency string, k cost.Confirmation) string {
	exact := func(v float64) string {
		if wholeCents(v) {
			return money(currency, cents(v))
		}
		return terminalText(currency) + " " + strconv.FormatFloat(v, 'f', -1, 64)
	}
	if k.PublicUSD == 0 {
		return exact(k.USD)
	}
	return fmt.Sprintf("%s (%s of it for data that strangers sent to the public address)", exact(k.USD), exact(k.PublicUSD))
}

// daysText is an entry's days as every text names them, and its exact times
// for one that is not of whole days, which farcast never writes.
func daysText(k cost.Confirmation) string {
	layout := time.DateOnly
	if !dayStart(k.Start).Equal(k.Start) || !dayStart(k.End).Equal(k.End) {
		layout = time.RFC3339Nano
	}
	return k.Start.UTC().Format(layout) + ".." + k.End.UTC().Format(layout)
}

// keptText names the figures that are kept, or would be.
func keptText(currency string, kept []keptEntry) string {
	var out []string
	for _, k := range kept {
		out = append(out, figureText(currency, k.Confirmation)+" for "+daysText(k.Confirmation)+enteredText(enteredAt(k.EnteredAt)))
	}
	return strings.Join(out, "; ")
}

// confirmationsManifestAt is the ConfigMap that carries ks, to be written over
// the one that was read at version, "" for none. The API server answers 409
// when another machine wrote it since, and writes nothing, so two machines at
// once cannot drop each other's figure. One that was not there has no version,
// and the API server cannot be told "only if it is still not there".
func confirmationsManifestAt(name string, ks []config.KernelConfirmation, version string) ([]byte, error) {
	manifest, err := confirmationsManifest(ks)
	if err != nil || version == "" {
		return manifest, err
	}
	const metadata = "\nmetadata:\n"
	quotable := !strings.ContainsFunc(version, func(r rune) bool { return r < 0x20 || r > 0x7e || r == '"' || r == '\\' })
	if !quotable || bytes.Count(manifest, []byte(metadata)) != 1 {
		return nil, fmt.Errorf(msgConfirmDocumentPlace, name, version)
	}
	return bytes.Replace(manifest, []byte(metadata), []byte(metadata+`  resourceVersion: "`+version+"\"\n"), 1), nil
}

// notPushed is what a push that failed says: whether the figure can be there
// all the same, and what to do. recordErr is why the record could not be put
// back, nil when it was.
func notPushed(err error, p preparedKernelConfirm, recordErr error) error {
	record := textRecordAsBefore
	if recordErr != nil {
		record = fmt.Sprintf(textRecordHolds, recordErr)
	}
	var answer *kube.APIError
	switch {
	case errors.Is(err, tkube.ErrConflict):
		return fmt.Errorf(msgPushConflict, err, record)
	case errors.Is(err, kube.ErrRefusedDocument),
		errors.As(err, &answer) && answer.Status.Code >= http.StatusBadRequest && answer.Status.Code < http.StatusInternalServerError:
		return fmt.Errorf(msgPushRefused, err, record)
	}
	// No answer, or a server's own failure: the write can have landed.
	return fmt.Errorf(msgPushUnknown, err, record, p.from.Format(time.DateOnly), p.to.Format(time.DateOnly))
}

// recordedFigure is a figure in the result: one that was kept, or left out.
type recordedFigure struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Amount     float64   `json:"amount"`
	PublicCost float64   `json:"public_cost,omitempty"`
	EnteredAt  time.Time `json:"entered_at,omitzero"`
}

func recordedFigureOf(k cost.Confirmation) recordedFigure {
	return recordedFigure{From: k.Start, To: k.End, Amount: k.USD, PublicCost: k.PublicUSD, EnteredAt: k.EnteredAt}
}

// keptFigure is one that the instance held, the record did not, and the push
// kept.
type keptFigure struct {
	recordedFigure
	// DatedAhead is one whose time is later than now, so it does not count yet.
	DatedAhead bool `json:"dated_ahead,omitempty"`
	// RecordHeld is the other figure that this machine's record held for the
	// same days.
	RecordHeld *recordedFigure `json:"record_held,omitempty"`
}

func (f recordedFigure) confirmation() cost.Confirmation {
	return cost.Confirmation{Start: f.From, End: f.To, USD: f.Amount, PublicUSD: f.PublicCost, EnteredAt: f.EnteredAt}
}

// leftOutFigure is one that the document held and the kernel never takes, with
// why. Recorded is one that this machine's record held.
type leftOutFigure struct {
	recordedFigure
	Reason   string `json:"reason"`
	Recorded bool   `json:"recorded,omitempty"`
}
