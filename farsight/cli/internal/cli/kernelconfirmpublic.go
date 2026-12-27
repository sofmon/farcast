package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
)

// What kernel confirm does with a bill that strangers had a part in, and with a
// figure entered again (ADR 0026 decision 10).
//
// The provider bills the operator for data that strangers send to the public
// address, and nothing in the instance can count or stop that data. Without a
// second amount such a bill would stop the operator's own applications. With
// one, a mistyped or careless amount could hide real spending from the guard.
// So the second amount is asked for wherever it can matter, and nothing that
// takes weight off the guard passes without a person's answer.

// optionalAmount is an amount flag that knows whether it was given, so that 0
// can be an answer.
type optionalAmount struct {
	set   bool
	value float64
}

func (a *optionalAmount) String() string {
	if a == nil || !a.set {
		return ""
	}
	return strconv.FormatFloat(a.value, 'f', -1, 64)
}

func (a *optionalAmount) Set(s string) error {
	v, err := parseAmount(s)
	if err != nil {
		return err
	}
	a.set, a.value = true, v
	return nil
}

const (
	msgPublicCostNotFinite = "--public-cost must be a finite number, got %v"
	msgPublicCostNegative  = "--public-cost must not be negative, got %v"
	msgPublicCostNotCents  = "--public-cost must be a whole number of cents, got %v"
	msgPublicCostAboveBill = "--public-cost %s is larger than --amount %s. It is the part of that bill for data that strangers sent to the public address"
	msgPublicCostNeverYes  = "a --public-cost above 0 does not count toward stopping an application, so --yes does not cover it; confirm it in a terminal" + consentSuffix

	msgConfirmUnread = "%w. What the instance has published, what its kernel counted and which figures it holds already decide whether this one can be used. Nothing was written"

	msgPublicCostMissing = "instance %q has published applications since %s, so its bill can hold data that strangers sent to the public address. " +
		"Say with --public-cost how much of the %s was for that; --public-cost 0 says none was. Nothing was written"
	msgPublicCostNoAddress = "instance %q has never published an application, so no part of its bill is for data that strangers sent to a public address. " +
		"Leave --public-cost out. Nothing was written"
	msgConfirmRecordLost = "the route record of instance %q says that nothing was ever public, and TechnoCore has seen that something was. " +
		"So somebody deleted it, and without it nobody can say whether this bill needs a second amount. 'farcast publish rm %s --everything' writes a new record. Then enter the bill again. Nothing was written"
	msgPublicCostTooEarly = "instance %q first published an application on %s, and the bill for %s is for days before that, " +
		"so no part of it is for data that strangers sent to the public address. Leave --public-cost out. Nothing was written"

	msgConfirmOldKernel = "the kernel of instance %q is older than this farcast and does not know that a bill can have a second amount: " +
		"it would count all of it toward stopping your applications. Run 'farcast kernel deploy %s', then this command again. Nothing was written"
	msgCorrectOldKernel = "the kernel of instance %q is older than this farcast and keeps the first figure it was given for any days, " +
		"so it would skip this correction and say nothing. Run 'farcast kernel deploy %s', then this command again. Nothing was written"
	msgConfirmNoCheckpoint = "the kernel of instance %q has written no checkpoint yet, so what this figure would change cannot be told. " +
		"It writes one within a few minutes of starting: run this command again then. Nothing was written"
	msgConfirmOtherPeriod = "the kernel of instance %q has not looked at the instance since this period began, so what this figure would change cannot be told. " +
		"Run this command again in a few minutes; if it says the same then, 'farcast costs %s' says when the kernel last looked. Nothing was written"

	msgConfirmTwiceYes = "the bill of %s for %s is more than twice the %s that TechnoCore counted for the same days, " +
		"and data that strangers sent to the public address can be the reason. --yes does not decide that, and nothing was written; confirm it in a terminal" + consentSuffix
	msgLoweringYes = "--yes does not cover this correction. %s " +
		"Nothing was written; confirm it in a terminal" + consentSuffix
	msgLoweringYesUnnamed = "--yes does not cover this correction. %s " +
		"Nothing was written; confirm it in a terminal"
	msgLoweringUnplanned = "instance %q holds %s for %s, and the plan, which reads this machine's record alone, could not say that this figure replaces it. " +
		"%s Confirm it in a terminal. Nothing was written"
	msgLoweringQuestion = "%s Record it?"

	// The end of the result: what a confirmed figure does.
	textConfirmedCounts = "TechnoCore uses this figure from its first look after %s.\n" +
		"A confirmed figure counts toward the total that is compared with the limit, so it can stop applications."
	// textConfirmedLarger is for a first entry on an instance that never
	// published, where nothing is compared before the push. Every other entry
	// gets textDiscrepancy when that is so.
	textConfirmedLarger = "When it is more than a factor of two away from TechnoCore's own estimate for these\n" +
		"days, the larger of the two counts for them."
	textConfirmedPublic = "The part for data that strangers sent can only close the public address."
	textDiscrepancy     = "The bill and TechnoCore's estimate for these days are more than a factor of two apart. " +
		"For these days the larger of the two counts, and the bill does not correct the estimate for other days: %s"
	textDiscrepancyPublic = "Without what strangers caused, the bill and TechnoCore's estimate for these days are more than a factor of two apart. " +
		"For these days the larger of the two counts, and the bill does not correct the estimate for other days: %s"

	textKept      = "%s, is kept. This machine's record did not hold it: another machine entered it, or a run here that ended with an error."
	textKeptOver  = "%s, is kept, and not the %s%s, that this machine's record held for those days: the instance's figure is the one that stays."
	textKeptAhead = " Its time is later than now, and TechnoCore uses no figure before its time."
	textLeftOut   = "%s for %s was in the document of confirmed figures and is left out: %s."
	textRecordOut = "%s for %s was in this machine's record and is taken out of it: %s."
	// reasonOverlapped is why such an entry can never count.
	reasonOverlapped = "TechnoCore has a figure for days that overlap these, and uses one figure for a day"
	textRenewed      = "The document of confirmed figures held nothing that TechnoCore or farcast can read, so it was written anew from this machine's record. " +
		"If another machine had entered a figure there that TechnoCore had not taken, enter it again."
	textCountsFrom = "This figure has the time %s, one second after the time of the one it replaces: " +
		"that one was not older by this machine's clock, and the newer one wins."
	textAgain = "The instance held this figure for these days already%s. Its time stays."
)

// checkPublicCost is what the flags alone say about --public-cost, before
// anything is read or opened. One above 0 is never covered by --yes: it is the
// one input that takes spending out of what the guard acts on.
func (c *kernelConfirmCommand) checkPublicCost(currency string, mode consentMode) error {
	v := c.publicCost.value
	switch {
	case !c.publicCost.set:
		return nil
	case !finite(v):
		return usagef(msgPublicCostNotFinite, v)
	case v < 0:
		return usagef(msgPublicCostNegative, v)
	case !wholeCents(v):
		return usagef(msgPublicCostNotCents, v)
	case v > c.amount:
		return usagef(msgPublicCostAboveBill, money(currency, cents(v)), money(currency, cents(c.amount)))
	case v > 0 && mode == consentYes:
		return usagef(msgPublicCostNeverYes)
	}
	return nil
}

// publicFacts are the plan's facts that the plan of an instance without a
// public side does not hold: the bill's two parts, when the second amount was
// given, and the entry this one replaces.
func (c *kernelConfirmCommand) publicFacts(p preparedKernelConfirm) []plan.Fact {
	var facts []plan.Fact
	if c.publicCost.set {
		public := cents(c.publicCost.value)
		facts = append(facts, plan.PublicCostFact{Type: plan.TypePublicCost, PublicCents: public, RestCents: cents(c.amount) - public})
	}
	if k := p.replaces; k != nil {
		facts = append(facts, plan.CorrectionFact{
			Type: plan.TypeCorrection, From: k.Start.UTC().Format(time.DateOnly), To: k.End.UTC().Format(time.DateOnly),
			OldAmountCents: cents(k.USD), OldPublicCents: cents(k.PublicUSD), OldEnteredAt: enteredAt(k.EnteredAt),
		})
	}
	return facts
}

// enteredAt is an entry's time as a plan binds it, "" for one that has none.
func enteredAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return plan.Time(t)
}

// enteredText ends a sentence that names an entry with when it was entered.
func enteredText(at string) string {
	if at == "" {
		return ", entered before farcast recorded the time"
	}
	return ", entered at " + terminalText(at)
}

// sayBefore prints, before the question, what the question alone would hide:
// what of the bill will not count toward stopping an application, and which
// entry is replaced.
func (c *kernelConfirmCommand) sayBefore(env *Env, currency string, p preparedKernelConfirm) {
	for _, f := range c.publicFacts(p) {
		if f, ok := f.(plan.PublicCostFact); ok {
			fprintln(env.Err, publicCostText(currency, f))
		}
	}
	if p.replaces != nil {
		k := toCostConfirmation(*p.replaces)
		fprintln(env.Err, fmt.Sprintf(textReplacesMine, figureText(currency, k), daysText(k), enteredText(enteredAt(k.EnteredAt))))
	}
}

// textReplacesMine names the entry that this machine's record holds, before the
// instance is read: it can hold another one, which the result names.
const textReplacesMine = "This replaces the %s that this machine's record holds for %s%s."

// publicCostText is the bill's two parts, in the question, the plan and the
// result alike.
func publicCostText(currency string, f plan.PublicCostFact) string {
	bill := moneyOf(currency, f.PublicCents+f.RestCents)
	if f.PublicCents == 0 {
		return fmt.Sprintf("No part of the %s is entered as data that strangers sent to the public address. It counts toward stopping applications, except public traffic above the month's budget.", bill)
	}
	return fmt.Sprintf("%s of the %s is for data that strangers sent to the public address. It counts in the total and never toward stopping an application. The other %s counts toward both, except public traffic above the month's budget.",
		moneyOf(currency, f.PublicCents), bill, moneyOf(currency, f.RestCents))
}

// replacesText is the entry that is replaced, in a question and in the result.
func replacesText(currency string, k cost.Confirmation) string {
	return fmt.Sprintf("This replaces the %s recorded for %s%s.", figureText(currency, k), daysText(k), enteredText(enteredAt(k.EnteredAt)))
}

// correctionText is textReplacesMine for a plan, which holds cents and names no
// currency.
func correctionText(currency string, f plan.CorrectionFact) string {
	old := moneyOf(currency, f.OldAmountCents)
	if f.OldPublicCents != 0 {
		old += fmt.Sprintf(" (%s of it for data that strangers sent to the public address)", moneyOf(currency, f.OldPublicCents))
	}
	return fmt.Sprintf(textReplacesMine, old, terminalText(f.From)+".."+terminalText(f.To), enteredText(f.OldEnteredAt))
}

// moneyOf is money, or the amount alone where the reader of a plan has no
// currency: the confirmation's facts name none.
func moneyOf(currency string, cents int64) string {
	if currency == "" {
		return amount(cents)
	}
	return money(currency, cents)
}

// keptAt is what the record holds after the push, with the time of the entry in
// the new one: the time that tells the kernel which of two entries for the same
// days is the newer.
func (p preparedKernelConfirm) keptAt(entered time.Time) []config.KernelConfirmation {
	kept := slices.Clone(p.kept)
	for i := range kept {
		if p.same(kept[i]) {
			kept[i].EnteredAt = entered
		}
	}
	return kept
}

// confirmEffect is what is written over the instance's figures, and what that
// does to them, as the kernel's own code tells it from its last checkpoint and
// the document it reads next.
type confirmEffect struct {
	// written is every window that the document and the record hold after the
	// push, and version the resourceVersion that the document was read at.
	written []config.KernelConfirmation
	version string
	// looked is when the kernel last looked at the instance, by its checkpoint,
	// and stale whether that is too long ago by this machine's clock.
	looked time.Time
	stale  bool
	// entered is the new entry's time (date).
	now, entered time.Time
	// horizon is the time up to which an entry can have been taken by the kernel
	// since its last checkpoint: confirmClockSlack beyond now, or beyond its last
	// look where this machine's clock is behind that.
	horizon time.Time
	// replaced is the figure there was for the same days, the instance's before
	// the record's. unnamed is one that the plan, which reads the record alone,
	// could not name. theirs is one that the instance holds. again is the same
	// figure as the new one. ahead is one whose time is later than now: it does
	// not count yet.
	replaced *cost.Confirmation
	unnamed  bool
	theirs   bool
	again    bool
	ahead    bool
	// kept are the instance's figures that the record did not hold, leftOut the
	// ones that the kernel never takes, and renewed a document that nobody could
	// read.
	kept    []keptEntry
	leftOut []leftOutFigure
	renewed bool
	// drop is, with a refusal, the record's entry for the refused days, which can
	// never count.
	drop *config.KernelConfirmation
	// figures is what counts toward stopping applications without this entry
	// and with it, nil for a first entry on an instance that never published.
	// taken is the same if the kernel has taken since its last look what is dated
	// a little ahead, nil when nothing is. later is the same from laterFrom on,
	// once the time of every figure has come, nil when none is dated ahead.
	figures     *applicationsFigure
	taken       *applicationsFigure
	later       *applicationsFigure
	laterFrom   time.Time
	discrepancy string
	// traffic is the public traffic counted in the same days that is taken off
	// the bill.
	traffic float64
	// asks is a correction that a terminal is asked about with the two figures.
	asks bool
}

// examine reads, as the writer, what the instance has published, what its
// kernel counted and which figures it holds, and refuses what the kernel could
// not use or would misread (ADR 0026 decision 10). The caller has the consent
// and has written nothing.
func (c *kernelConfirmCommand) examine(ctx context.Context, rd kernelStateReader, meta *config.InstanceMetadata,
	p preparedKernelConfirm, mode consentMode, entered time.Time) (confirmEffect, error) {
	record, err := publishedRecord(ctx, rd)
	if err != nil {
		return confirmEffect{}, err
	}
	b, err := readBooks(ctx, rd, meta, p)
	if err != nil {
		return confirmEffect{}, err
	}
	switch {
	case record != nil:
		// TechnoCore may remember an earlier day than a record that was written
		// anew.
		if b.cp.Public != nil {
			record.Since = earlierDay(record.Since, b.cp.Public.PublishedSince)
		}
	case sawPublic(b.cp):
		return confirmEffect{}, withKind(kindDocumentUnreadable, fmt.Errorf(msgConfirmRecordLost, meta.Name, meta.Name))
	case b.unread != nil:
		return confirmEffect{}, fmt.Errorf(msgConfirmUnread, b.unread)
	}
	published, err := c.examineRoutes(record, meta, p)
	if err != nil {
		return confirmEffect{}, err
	}
	return c.decide(meta, p, mode, entered, published, b)
}

// publishedRecord is the route record of an instance that has published, and nil
// for one that never has: that one has an empty record, or none if its kernel was
// never deployed. A record that cannot be read refuses: without it nobody can say
// whether the bill needs a second amount.
func publishedRecord(ctx context.Context, rd kernelStateReader) (*routes.Document, error) {
	data, _, found, err := readRoutesData(ctx, rd)
	if err != nil {
		return nil, fmt.Errorf(msgConfirmUnread, err)
	}
	if !found {
		return nil, nil
	}
	doc, err := parseRoutes(data)
	if err != nil {
		return nil, fmt.Errorf(msgConfirmUnread, err)
	}
	if !doc.EverPublished() {
		return nil, nil
	}
	return doc, nil
}

// earlierDay is the earlier of the two days, and day where other is none.
func earlierDay(day, other string) string {
	if _, err := time.Parse(time.DateOnly, other); err == nil && other < day {
		return other
	}
	return day
}

// examineRoutes reports whether the instance has ever published, and holds
// --public-cost against that.
func (c *kernelConfirmCommand) examineRoutes(doc *routes.Document, meta *config.InstanceMetadata, p preparedKernelConfirm) (bool, error) {
	if doc == nil {
		if c.publicCost.value > 0 {
			return false, usagef(msgPublicCostNoAddress, meta.Name)
		}
		return false, nil
	}
	// Parse has checked that it is a day. The bill's last day is the one before
	// p.to, so a bill that ends on the day of the first publishing holds none of
	// it.
	since, err := resolveDay(doc.Since, time.Time{})
	if err != nil {
		return true, fmt.Errorf(msgConfirmUnread, err)
	}
	switch needs := p.to.After(since); {
	case needs && !c.publicCost.set:
		return true, usagef(msgPublicCostMissing, meta.Name, doc.Since, money(meta.CostLimit.Currency, cents(c.amount)))
	case !needs && c.publicCost.value > 0:
		return true, usagef(msgPublicCostTooEarly, meta.Name, doc.Since, p.window())
	}
	return true, nil
}

// countedIn is what TechnoCore counted itself for the days [from, to): the Pods
// and the load balancers, and the public traffic, whether the month's budget
// covered it or not.
func countedIn(s cost.Snapshot, from, to time.Time) float64 {
	return usdIn(from, to, s.Hourly, s.Traffic, s.TrafficAbove)
}

// trafficTakenOff is how much of the public traffic TechnoCore counted in a
// bill's days is taken off that bill, never more than strangers' part leaves of
// it, before the rest corrects the estimate. A meter that was taken over could
// hide real spending there, so it is shown (ADR 0026 decision 10).
func trafficTakenOff(s cost.Snapshot, bill cost.Confirmation) float64 {
	return min(usdIn(bill.Start, bill.End, s.Traffic, s.TrafficAbove), max(bill.USD-bill.PublicUSD, 0))
}

// usdIn is the USD that each of hourly holds for [from, to), added up.
func usdIn(from, to time.Time, hourly ...map[string]float64) float64 {
	var usd float64
	for _, hours := range hourly {
		for key, v := range hours {
			h, err := strconv.ParseInt(key, 10, 64)
			if err != nil {
				continue // cost.Restore has refused such a ledger already
			}
			if at := time.Unix(h*3600, 0); !at.Before(from) && at.Before(to) {
				usd += v
			}
		}
	}
	return usd
}

// askLowering is the second question of a correction that lowers what counts
// toward stopping applications, or whose figures are old: the first was asked
// before the kernel's books could be read, and could not name them.
func (c *kernelConfirmCommand) askLowering(env *Env, meta *config.InstanceMetadata, e confirmEffect) (bool, error) {
	cur := meta.CostLimit.Currency
	if e.unnamed {
		fprintln(env.Err, replacesText(cur, *e.replaced))
	}
	if e.ahead {
		fprintln(env.Err, textDatedAhead)
	}
	return newPrompter(env.In, env.Err).yesNo(fmt.Sprintf(msgLoweringQuestion, e.does(cur)))
}

// replacedFigure is an entry that a correction replaced.
type replacedFigure struct {
	Amount     float64   `json:"amount"`
	PublicCost float64   `json:"public_cost,omitempty"`
	EnteredAt  time.Time `json:"entered_at,omitzero"`
	// DatedAhead is an entry whose time was later than now, so it never counted.
	DatedAhead bool `json:"dated_ahead,omitempty"`
}

// applicationsFigure is what counts toward stopping applications, without the
// entry and with it.
type applicationsFigure struct {
	Before float64 `json:"before"`
	After  float64 `json:"after"`
}

// result is what a push that landed did.
func (c *kernelConfirmCommand) result(name, currency string, p preparedKernelConfirm, e confirmEffect) confirmResult {
	r := confirmResult{
		Instance: name, Confirmed: true,
		From: p.from, To: p.to, Amount: c.amount,
		Currency: currency, Windows: len(e.written), LeftOut: e.leftOut, Renewed: e.renewed,
		Applications: e.figures, ApplicationsIfTaken: e.taken, TrafficTakenOff: e.traffic, Discrepancy: e.discrepancy,
		EnteredAt: e.entered, AlreadyHeld: e.again, LookStale: e.stale,
	}
	if e.stale || e.figures != nil {
		r.LookedAt = e.looked
	}
	if c.publicCost.set {
		r.PublicCost = &c.publicCost.value
	}
	if k := e.replaced; k != nil && !e.again {
		r.Replaces = &replacedFigure{Amount: k.USD, PublicCost: k.PublicUSD, EnteredAt: k.EnteredAt, DatedAhead: e.ahead}
	}
	for _, k := range e.kept {
		f := keptFigure{recordedFigure: recordedFigureOf(k.Confirmation), DatedAhead: k.EnteredAt.After(e.now)}
		if k.mine != nil {
			mine := recordedFigureOf(*k.mine)
			f.RecordHeld = &mine
		}
		r.Kept = append(r.Kept, f)
	}
	r.later = !e.again && e.entered.After(e.now)
	return r
}

// writePublic is the part of the result that a first entry on an instance that
// never published does not have.
func (r confirmResult) writePublic(w io.Writer) {
	if r.PublicCost != nil {
		public := cents(*r.PublicCost)
		fprintf(w, "  %s\n", publicCostText(r.Currency, plan.PublicCostFact{PublicCents: public, RestCents: cents(r.Amount) - public}))
	}
	if k := r.Replaces; k != nil {
		said := replacesText(r.Currency, cost.Confirmation{Start: r.From, End: r.To, USD: k.Amount, PublicUSD: k.PublicCost, EnteredAt: k.EnteredAt})
		if k.DatedAhead {
			said += " " + textDatedAhead
		}
		fprintf(w, "  %s\n", said)
	}
	if r.AlreadyHeld {
		fprintf(w, "  "+textAgain+"\n", enteredText(enteredAt(r.EnteredAt)))
	}
	for _, k := range r.Kept {
		named := keptText(r.Currency, []keptEntry{{Confirmation: k.confirmation()}})
		said := fmt.Sprintf(textKept, named)
		if mine := k.RecordHeld; mine != nil {
			said = fmt.Sprintf(textKeptOver, named, figureText(r.Currency, mine.confirmation()), enteredText(enteredAt(mine.EnteredAt)))
		}
		if k.DatedAhead {
			said += textKeptAhead
		}
		fprintf(w, "  %s\n", said)
	}
	for _, k := range r.LeftOut {
		said := textLeftOut
		if k.Recorded {
			said = textRecordOut
		}
		fprintf(w, "  "+said+"\n", figureText(r.Currency, k.confirmation()), daysText(k.confirmation()), k.Reason)
	}
	if r.Renewed {
		fprintf(w, "  %s\n", textRenewed)
	}
	if cents(r.TrafficTakenOff) > 0 {
		fprintf(w, "  TechnoCore counted public traffic in those days itself, and takes %s of it off this bill before the bill corrects its estimate.\n",
			money(r.Currency, cents(r.TrafficTakenOff)))
	}
	if f := r.Applications; f != nil && cents(f.Before) != cents(f.After) {
		fprintf(w, "  By TechnoCore's last look, what counts toward stopping applications goes from %s to %s.\n", money(r.Currency, cents(f.Before)), money(r.Currency, cents(f.After)))
	}
	if f := r.ApplicationsIfTaken; f != nil && cents(f.Before) != cents(f.After) {
		fprintf(w, "  If it has taken since that look what is dated a little ahead, that goes from %s to %s.\n", money(r.Currency, cents(f.Before)), money(r.Currency, cents(f.After)))
	}
	if r.Discrepancy != "" {
		said := textDiscrepancy
		if r.TrafficTakenOff > 0 || r.PublicCost != nil && *r.PublicCost > 0 {
			said = textDiscrepancyPublic
		}
		fprintf(w, "  "+said+"\n", r.Discrepancy)
	}
	if r.later {
		fprintf(w, "  "+textCountsFrom+"\n", plan.Time(r.EnteredAt))
	}
	if r.LookStale {
		fprintf(w, "  %s\n", lookText(r.LookedAt))
	}
}
