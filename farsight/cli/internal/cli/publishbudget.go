package cli

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// publishBudgetCommand changes the month's budget for public traffic, and asks
// TechnoCore to open a closed site again (docs/design/concourse-publish-design.md,
// "budget").
type publishBudgetCommand struct {
	publishChange
	mbps int
}

func (*publishBudgetCommand) Name() string     { return "budget" }
func (*publishBudgetCommand) Synopsis() string { return "Change what public traffic may cost" }

func (*publishBudgetCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast publish budget <instance> <USD a month> [--mbps <megabits>] [--plan | --confirm <digest>]

Change the most that what visitors download may cost in a month, for all sites of
the instance together, and how fast they may all download together.

This is also what opens a site again that TechnoCore has closed. The amount may
be the same as before, but it has to be above what this month has used already.
A site that rests for today opens at midnight UTC without it, or at once when a
tenth of the new amount is above what today has used.

In a terminal it asks, and it never takes --yes. --plan prints what it would do
and changes nothing. --confirm <digest> does exactly that plan. To close a site
use 'farcast publish rm'.

It reads the cluster as the instance's reader, which 'farcast reader grant' must
have verified. ` + writerUsage + `

` + warnsOfPublic)
}

func (c *publishBudgetCommand) SetFlags(fs *flag.FlagSet) {
	c.mbps = 0
	fs.Func("mbps", "the most that all visitors together download at a time, in `megabits` a second (default: as it is)", func(v string) (err error) {
		c.mbps, err = publishSpeed(v)
		return err
	})
	c.flags(fs)
}

const (
	msgPublishBudgetUsage = "publish budget takes an instance and an amount, like 'farcast publish budget <instance> 20'"

	msgBudgetNothing    = "nothing is public on instance %q, so there is no budget to change. 'farcast publish add' takes --budget for the first site"
	msgBudgetNoEntrance = "the visitors' entrance of instance %q is not there, although something is public. 'farcast redeploy %s' brings it back"

	msgBudgetStarts = "The visitors' entrance has no copy. It is started again, once TechnoCore keeps the public side open."
	msgBudgetMeter  = "TechnoCore closed the public side because %s%s. " +
		"Somebody may have taken the visitors' entrance over. So first run 'farcast redeploy %s', then 'farcast publish rekey %s', and then this command."
	msgBudgetSilent = "TechnoCore closed the public side because %s, so nobody could check what the visitors' entrance says that it sent. " +
		"If that happens again, run 'farcast redeploy %s'."
	msgSeenUsed       = "%s of the public budget are used or promised to visitors this month, %s of it today"
	msgBudgetQuestion = "Set the public budget of instance %q to %s a month, at most %d megabits a second?"
	msgBudgetReopen   = " Everything public opens again."
	msgBudgetTomorrow = " Everything public opens again at midnight UTC, because today's part of this budget is used already."
	msgBudgetSet      = "the public budget of instance %q is %s a month now"
)

func (c *publishBudgetCommand) Run(ctx context.Context, env *Env, args []string) error {
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	if mode == consentYes {
		return usagef(msgPublishYes, c.Name(), c.Name(), shownInstance(args))
	}
	if len(args) != 2 {
		return usagef("%s", msgPublishBudgetUsage)
	}
	amountCents, err := publishBudget(args[1])
	if err != nil {
		return usagef("%v", err)
	}
	name := args[0]
	return c.run(ctx, env, c.Name(), name, mode, digest, func(ctx context.Context, rd publicReader, as kube.Identity, meta *config.InstanceMetadata) (changeOf, error) {
		p, err := prepareBudget(ctx, rd, as, meta, amountCents, c.mbps, c.now().UTC())
		if err != nil {
			return changeOf{}, err
		}
		b, err := p.plan(meta, c.options())
		return changeOf{running: "farcast publish budget " + name, b: b, refused: p.refused, seen: p.seen(), questions: []string{p.question(meta.Name)},
			do: func(ctx context.Context, cl publicWriter, _ consentMode) error { return c.raise(ctx, env, meta, cl, p) }}, err
	})
}

// options are the flags that the plan binds. The amount is in the budget's fact.
func (c *publishBudgetCommand) options() []plan.Option {
	mbps := ""
	if c.mbps != 0 {
		mbps = strconv.Itoa(c.mbps)
	}
	return []plan.Option{{Flag: "mbps", Value: mbps}}
}

// preparedBudget is what one reading of the instance says about the amount.
type preparedBudget struct {
	side    publicSide
	cents   int64
	mbps    int
	at      time.Time
	sum     publicSum // of a budget that goes up
	refused []error
}

// prepareBudget reads the instance once and decides. A number is good for one
// opening, so whatever would keep the site closed is refused before it is
// written.
func prepareBudget(ctx context.Context, rd publicReader, as kube.Identity, meta *config.InstanceMetadata, budgetCents int64, mbps int, now time.Time) (preparedBudget, error) {
	p := preparedBudget{cents: budgetCents, at: now}
	var err error
	if p.side, err = readPublicSide(ctx, rd, meta, as, now); err != nil {
		return p, err
	}
	p.mbps = cmp.Or(mbps, p.side.record.Speed.TotalMbps)
	p.refused = p.side.guardRefusals(meta.Name, now)
	switch {
	case !p.side.opened():
		p.refused = append(p.refused, withKind(kindNotFound, fmt.Errorf(msgBudgetNothing, meta.Name)))
	case !p.side.entrance.Present:
		p.refused = append(p.refused, withKind(kindNotFound, fmt.Errorf(msgBudgetNoEntrance, meta.Name, meta.Name)))
	default:
		if err := p.side.usedRefusal(budgetCents, "", now); err != nil {
			p.refused = append(p.refused, err)
		}
	}
	if len(p.refused) > 0 || !p.goesUp() {
		return p, nil
	}
	if p.sum, err = p.side.sumWith(ctx, rd, meta, budgetCents, ""); err != nil {
		return p, err
	}
	if err := sumRefusal(meta.Name, p.sum, ""); err != nil {
		p.refused = append(p.refused, err)
	}
	return p, nil
}

func (p preparedBudget) goesUp() bool { return p.cents > p.side.record.Budget.MonthlyUSDCents }

func (p preparedBudget) next() (*routes.Document, error) {
	return p.side.record.Next(routes.SetBudget(p.cents, p.mbps))
}

func (p preparedBudget) plan(meta *config.InstanceMetadata, options []plan.Option) (plan.Bound, error) {
	b := newBound("publish budget", meta, "reader", p.side.uid)
	b.Options = options
	if len(p.refused) > 0 {
		for _, err := range p.refused {
			b.Blocked = append(b.Blocked, blockOf(err))
		}
		return b, nil
	}
	state, reason := p.side.guard.site()
	was := p.side.record
	b.Facts = append(b.Facts, plan.PublicBudgetFact{Type: plan.TypePublicBudget,
		BeforeCents: was.Budget.MonthlyUSDCents, BeforeMbps: was.Speed.TotalMbps, AfterCents: p.cents, AfterMbps: p.mbps,
		Limit: strconv.FormatFloat(p.side.limit.amount, 'f', -1, 64), Fits: p.goesUp(), State: string(state), Reason: reason})
	next, err := p.next()
	if err != nil {
		return b, err
	}
	write := func(version string, raw []byte, err error) error {
		if err != nil {
			return err
		}
		facts, err := applyFactsAt(raw, version)
		b.Facts = append(b.Facts, facts...)
		return err
	}
	raw, err := routes.RenderConfigMap(next, p.side.version)
	if err := write(p.side.version, raw, err); err != nil {
		return b, err
	}
	if !wantsCopy(p.side.entrance) {
		raw, err := entranceOn(p.side.entrance, next)
		if err := write("", raw, err); err != nil {
			return b, err
		}
	}
	for _, line := range p.sentences(meta.Name) {
		b.Facts = append(b.Facts, noticeFact(line))
	}
	return withIdentityRoute(b, meta), nil
}

// sentences are what the question says, and notices of the plan.
func (p preparedBudget) sentences(name string) []string {
	usd := float64(p.cents) / 100
	out := []string{fmt.Sprintf(msgAddMoney, money(costCurrency, p.cents), strconv.FormatFloat(usd/pricing.TrafficUSDPerGiB, 'f', 0, 64)), msgAddFlood}
	if !wantsCopy(p.side.entrance) {
		out = append(out, msgBudgetStarts)
	}
	state, reason := p.side.guard.site()
	if state != lease.Closed {
		return out
	}
	switch why := kernel.StopReasonText(reason); reason {
	case kernel.StopReasonPublicMeter:
		out = append(out, fmt.Sprintf(msgBudgetMeter, why, stopNumbers(p.side.guard, reason), name, name))
	case kernel.StopReasonPublicMeterSilent:
		out = append(out, fmt.Sprintf(msgBudgetSilent, why, name))
	}
	return out
}

// seen is what changes while nobody does anything, so it is beside the plan.
func (p preparedBudget) seen() []string {
	if len(p.refused) > 0 {
		return nil
	}
	month, day := p.side.guard.cp.Public.UsedUSD(p.at)
	out := []string{fmt.Sprintf(msgSeenUsed, usdText(month), usdText(day))}
	if p.goesUp() {
		out = append(out, p.sum.said()...)
	}
	if p.rests() {
		out = append(out, msgSeenRests)
	}
	return out
}

// rests reports whether today's part of the new budget, a tenth, is used.
func (p preparedBudget) rests() bool {
	_, day := p.side.guard.cp.Public.UsedUSD(p.at)
	return float64(p.cents)/1000 <= day
}

func (p preparedBudget) question(name string) string {
	q := fmt.Sprintf(msgBudgetQuestion, name, money(costCurrency, p.cents), p.mbps)
	if state, _ := p.side.guard.site(); state == lease.Closed {
		if p.rests() {
			return q + msgBudgetTomorrow
		}
		q += msgBudgetReopen
	}
	return q
}

// entranceOn is the visitors' entrance with one copy, from the image that it has.
func entranceOn(st cluster.DeploymentState, record *routes.Document) ([]byte, error) {
	return deploy.RenderEntrance(deploy.EntranceConfig{Image: st.Images[deploy.EntranceContainer], Copies: 1, Replaced: record.Replaced,
		Address: record.Address, AddressName: record.AddressName})
}

// raise writes the budget, waits until TechnoCore has seen it, and starts the
// entrance if it has no copy.
func (c *publishBudgetCommand) raise(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl publicWriter, p preparedBudget) error {
	next, err := p.next()
	if err != nil {
		return err
	}
	work := &closing{cl: cl, meta: meta, now: c.now, sleep: c.sleep, say: func(format string, a ...any) { fprintf(env.Err, format+"\n", a...) }}
	if err := work.writeRecord(ctx, next, p.side.version); err != nil {
		return err
	}
	set := fmt.Sprintf(msgBudgetSet, meta.Name, money(costCurrency, p.cents))
	work.say("%s. Waiting until TechnoCore has seen it (up to %d minutes)", set, minutes(p.side.interval+time.Minute))
	if err := work.weighed(ctx, p.side.interval); err != nil {
		return inBothWords(err, func(err error) error { return fmt.Errorf("%s, but %w", set, err) })
	}
	st, err := cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	if err != nil {
		return fmt.Errorf("%s. Read the visitors' entrance: %w", set, err)
	}
	if !wantsCopy(st) {
		raw, err := entranceOn(st, next)
		if err == nil {
			err = work.ours(ctx)
		}
		if err == nil {
			err = cl.Apply(ctx, raw)
		}
		if err != nil {
			return fmt.Errorf("%s. Start the visitors' entrance again: %w", set, err)
		}
		work.say("the visitors' entrance starts. Waiting until it lets somebody in (up to %d minutes)", minutes(servedWait))
	}

	state, wrong := work.ends(ctx, set)
	r := publishBudgetResult{Instance: meta.Name, MonthlyUSD: amount(p.cents), Mbps: p.mbps, siteState: state, Hostnames: []string{}}
	for _, route := range next.Routes {
		r.Hostnames = append(r.Hostnames, route.Hostname)
	}
	slices.Sort(r.Hostnames)
	if err := env.Printer.Print(r); err != nil {
		return err
	}
	return wrong
}

// publishBudgetResult is a budget that was changed.
type publishBudgetResult struct {
	Instance   string `json:"instance"`
	MonthlyUSD string `json:"monthly_usd"`
	Mbps       int    `json:"mbps"`
	siteState
	Hostnames []string `json:"hostnames"` // everything that the budget is for
}

func (r publishBudgetResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	fprintf(b, "✓ the public budget of instance %q is USD %s a month now, at most %d megabits a second.\n", r.Instance, r.MonthlyUSD, r.Mbps)
	names := strings.Join(r.Hostnames, ", ")
	switch r.State {
	case string(lease.Open):
		fprintf(b, "Open: %s.\n", names)
	case string(lease.Resting):
		fprintf(b, "Today's part of it is used, so %s opens at %s.\n", names, r.OpensAt)
	default:
		fprintf(b, "Nobody is served yet: %s.\n", names)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
