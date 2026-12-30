package cli

import (
	"context"
	"crypto"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/policy"
)

// farcast publish (ADR 0026): the operator opens an application to the internet,
// and nobody else does. docs/design/concourse-publish-design.md says how the
// five commands are built.

// newPublishCommand builds the `farcast publish` group.
func newPublishCommand() Command {
	subs := NewRegistry()
	subs.Register(&publishAddCommand{})
	subs.Register(&publishCheckCommand{})
	subs.Register(&publishBudgetCommand{})
	subs.Register(&publishRekeyCommand{})
	subs.Register(&publishRmCommand{})
	return &group{
		name:     "publish",
		synopsis: "Open an application to the internet, and close it (add, check, budget, rekey, rm)",
		subs:     subs,
		usage: `
Usage: farcast publish <add|check|budget|rekey|rm> <instance> [flags]

Open an application to everybody on the internet, and close it again. Only the
operator does that. An application cannot ask for it, and its repository cannot
either.

Subcommands:
  add     Open a hostname that leads to an application
  check   Say how everything public stands, and what DNS needs
  budget  Change what the public side may cost a month, or open it again
  rekey   Make the certificates new, and revoke the old ones
  rm      Close a hostname

Visitors do not come through FatLine, the private door of the instance. They
come to Concourse, the public one, which shares no address, no key and no
program with it. What they download has a budget of its own inside the
instance's cost limit. When the budget is used, the public side closes and the
private applications go on.`,
	}
}

// The refusals that the commands of the group share.
const (
	// msgPublishYes refuses --yes: the command, twice, and the instance.
	msgPublishYes = "publish %s cannot be run with --yes: it changes what everybody on the internet can reach or what that may cost; " +
		"confirm it in a terminal, or review 'farcast publish %s %s … --plan' and pass --confirm <digest>"
	// msgPublishNeedsReader is a run without a reader that 'reader grant' has
	// verified: the command, the instance, the reader's state, and what to do.
	msgPublishNeedsReader = "publish %s reads the instance's cluster as its reader before it asks anything, " +
		"and instance %q's reader is %s: %s. --yes does not get past this"
)

// publishYesUsage is the help of a --yes that is refused.
const publishYesUsage = "refused: publish changes what everybody on the internet can reach or what that may cost, " +
	"so it asks in a terminal, or takes --plan and then --confirm <digest>"

// publishReaderDefault opens the instance's reader. A variable, so no test of
// the package reaches a cluster through it but one that it started
// (refusingdefaults_test.go).
var publishReaderDefault = func(r clusterRef) (publicReader, error) {
	cl, err := openReader(r)
	if err != nil {
		return nil, err
	}
	return cl, nil
}

// requirePublishReader refuses a run on an instance whose reader 'reader grant'
// has not verified, in every mode. Other commands show a summary from the record
// then, and read the cluster after the yes. A question that says "the cluster
// was not read" is not enough for opening something to the internet.
func requirePublishReader(dir config.Dir, meta *config.InstanceMetadata, command string) error {
	state, err := ungrantedReader(dir, meta)
	if err != nil || state == "" {
		return err
	}
	return refuse(errCredentialMissing, msgPublishNeedsReader, command, meta.Name, strings.ReplaceAll(state, "_", " "), readerRemedy(state, meta))
}

// publishBudget is an amount in USD a month as a flag or an argument gives it,
// in cents. It is read as text, because a number that is rounded somewhere on
// the way is not what the operator wrote.
func publishBudget(v string) (int64, error) {
	units, rest, dot := strings.Cut(strings.TrimSpace(v), ".")
	digits := func(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
	if !digits(units) || dot && (!digits(rest) || len(rest) > 2) {
		return 0, errors.New("a budget is an amount in USD a month with at most two decimals, like 10 or 12.50")
	}
	if len(rest) == 1 {
		rest += "0"
	}
	n, err := strconv.ParseInt(units+(rest + "00")[:2], 10, 64)
	switch {
	case err != nil || n > routes.MaxMonthlyUSDCents:
		return 0, fmt.Errorf("a budget is at most USD %s a month", amount(routes.MaxMonthlyUSDCents))
	case n == 0:
		return 0, errors.New("a budget is above zero. 'farcast publish rm' closes a site")
	}
	return n, nil
}

// publishSpeed is --mbps.
func publishSpeed(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > routes.MaxTotalMbps {
		return 0, fmt.Errorf("a speed is a whole number of megabits a second from 1 to %d", routes.MaxTotalMbps)
	}
	return n, nil
}

// publishAddCommand is `farcast publish add`.
//
// It has two halves. The first runs when nothing is public on the instance: it
// has the operator reserve the public address, with a block for Cloud Shell. The
// second opens the hostname. Everything that would stop the second is refused
// before the first shows its block, because an address costs money from the
// moment it is reserved.
type publishAddCommand struct {
	deployer fatlineDeployer // the images, the plan's answers, --source and --embedded

	app       string
	authority string
	budget    int64
	mbps      int

	setupOnly    bool
	address      string // --address-line
	addressGiven bool

	newReader   func(clusterRef) (publicReader, error)                                              // default: publishReaderDefault
	newWriter   func(clusterRef) (publicWriter, error)                                              // default: publishWriterDefault
	authorityAt func(a authority.Authority, account string, key crypto.Signer) certificateAuthority // default: certificateAuthorityDefault
	dns         func() (publicDNS, error)                                                           // default: publicDNSDefault
	interactive func(*Env) bool                                                                     // default: isInteractive
	random      io.Reader                                                                           // default: crypto/rand
	sleep       func(context.Context, time.Duration) error                                          // default: sleepContext
}

func (*publishAddCommand) Name() string     { return "add" }
func (*publishAddCommand) Synopsis() string { return "Open a hostname that leads to an application" }

func (*publishAddCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast publish add <instance> https://<hostname> --app <namespace>/<application>
                           [--budget <USD a month>] [--mbps <n>] [--authority google|google-staging]
                           [--setup-only] [--address-line <line>|-]
                           [--source <dir> | --embedded] [--plan | --confirm <digest>]

Open a hostname to everybody on the internet. It leads to one application that
runs already.

The first site of an instance needs a public address, which costs about $0.24 a
day while nothing uses it. farcast does not reserve it. It shows a block that a
project Owner pastes into Cloud Shell, and the block prints one line to paste
back. Before the block is shown, everything is refused that would stop the
publish later.

  --budget        the most that what visitors download may cost in a month, in
                  USD, for all sites together. The first site needs it. When it
                  is used, everything public closes, and the private
                  applications go on. At most a tenth of it goes in one day,
                  and then everything public is closed until midnight UTC
  --mbps          the most that all visitors together download at a time, in
                  megabits a second (10 when the first site names none)
  --authority     where the certificates come from: google, or google-staging
                  for a trial, whose certificates no browser accepts
  --setup-only    do only the part with the address, for a script: it prints the
                  block, or saves the line that --address-line gives
  --address-line  the line that the block printed, or - to read it from stdin

In a terminal it asks, and it never takes --yes. --plan prints what it would do
and changes nothing. --confirm <digest> does exactly that plan. Neither shows the
block: 'farcast publish add … --setup-only' does.

To say what is under the hostname today, it asks the DNS servers that this
machine's /etc/resolv.conf names about it, also with --plan. For the first site
it also asks the certificate authority for its agreement, without a word about
the instance.

It reads the cluster as the instance's reader, which 'farcast reader grant' must
have verified. ` + writerUsage + `

` + warnsOfPublic)
}

func (c *publishAddCommand) SetFlags(fs *flag.FlagSet) {
	c.budget, c.mbps, c.address, c.addressGiven = 0, 0, "", false
	fs.StringVar(&c.app, "app", "", "the application that visitors reach, as `<namespace>/<application>`")
	fs.Func("budget", "the most that what visitors download may cost in a month, in `USD`, for all sites together", func(v string) (err error) {
		c.budget, err = publishBudget(v)
		return err
	})
	fs.Func("mbps", "the most that all visitors together download at a time, in `megabits` a second (default 10)", func(v string) (err error) {
		c.mbps, err = publishSpeed(v)
		return err
	})
	fs.StringVar(&c.authority, "authority", "", "where the certificates come from: google (default), or google-staging, whose certificates no browser accepts")
	fs.BoolVar(&c.setupOnly, "setup-only", false, "do only the part with the public address: print the block, or save the line that --address-line gives")
	fs.Func("address-line", "the `line` that the address block printed, or - to read it from stdin", func(v string) error {
		c.address, c.addressGiven = v, true
		return nil
	})
	fs.StringVar(&c.deployer.sourceDir, "source", "", "farcast checkout to build the images of the public parts from with this machine's Go; recorded as operator-built")
	c.deployer.setEmbeddedFlag(fs)
	c.deployer.setYesFlag(fs, publishYesUsage)
	c.deployer.consent.register(fs)
}

func (c *publishAddCommand) ensureDefaults() {
	c.deployer.component = components.ConcourseEntrance
	c.deployer.ensureDefaults()
	if c.newReader == nil {
		c.newReader = publishReaderDefault
	}
	if c.newWriter == nil {
		c.newWriter = publishWriterDefault
	}
	if c.authorityAt == nil {
		c.authorityAt = certificateAuthorityDefault
	}
	if c.dns == nil {
		c.dns = publicDNSDefault
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
	if c.interactive == nil {
		c.interactive = isInteractive
	}
	if c.random == nil {
		c.random = rand.Reader
	}
}

const (
	msgPublishAddUsage    = "publish add takes an instance and an address, like 'farcast publish add <instance> https://site.example --app <namespace>/<application>'"
	msgPublishAddTerminal = "'farcast publish add … --setup-only' does the part with the public address without a terminal. The rest needs one to confirm" + consentSuffix
	msgPublishAddHalves   = "--setup-only and --address-line are for the part with the public address, and --plan and --confirm never do that part. Run it first, and then --plan"
	msgPublishAddStdin    = "--address-line - reads the line from a pipe or a file, and stdin is a terminal here: give the line itself, or leave the flag out and paste it when you are asked"
)

// request reads the line's arguments and flags, before anything of the instance
// is read.
func (c *publishAddCommand) request(args []string) (addRequest, error) {
	if len(args) != 2 {
		return addRequest{}, usagef("%s", msgPublishAddUsage)
	}
	target, err := routes.ParseURL(args[1])
	if err != nil {
		return addRequest{}, usagef("%v", err)
	}
	if c.app == "" {
		return addRequest{}, usagef("publish add needs --app <namespace>/<application>, the application that %s leads to", target.Hostname)
	}
	r := addRequest{hostname: target.Hostname, authority: c.authority, budgetCents: c.budget, mbps: c.mbps}
	if r.namespace, r.app, err = checkPublicApp(c.app); err != nil {
		return addRequest{}, usagef("%v", err)
	}
	if c.authority != "" && !slices.Contains(authority.Names(), c.authority) {
		return addRequest{}, usagef("--authority is one of %s", strings.Join(authority.Names(), ", "))
	}
	return r, nil
}

func (c *publishAddCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	mode, digest, err := c.deployer.consent.mode(c.deployer.assumeYes)
	if err != nil {
		return err
	}
	if mode == consentYes {
		return usagef(msgPublishYes, c.Name(), c.Name(), shownInstance(args))
	}
	r, err := c.request(args)
	if err != nil {
		return err
	}
	c.ensureDefaults()
	switch {
	case planAnswer(mode) && (c.setupOnly || c.addressGiven):
		return usagef("%s", msgPublishAddHalves)
	case c.address == stdinAnswer && isTerminal(env.In):
		return usagef("%s", msgPublishAddStdin)
	case mode == consentAsk && !c.setupOnly && !c.interactive(env):
		return usagef(msgPublishAddTerminal)
	}
	if err := c.deployer.checkImageFlags(); err != nil {
		return err
	}
	if err := c.partsHere(ctx); err != nil {
		return err
	}

	name := args[0]
	meta, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return err
	}
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	defer func() { err = writerRefused(err, meta) }()
	if !planAnswer(mode) {
		// The address costs money from the paste on. So a machine that could
		// not go on after it is refused here.
		if err := googleWriterRefused(name, meta); err != nil {
			return err
		}
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	if err := requirePublishReader(env.ConfigDir, meta, c.Name()); err != nil {
		return err
	}
	rd, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	p, err := c.prepare(ctx, env, rd, kube.Reader, meta, r)
	if err != nil {
		return err
	}
	warnOfPublic(ctx, env.Err, rd, kube.Reader, meta, c.deployer.now(), "")
	switch {
	case planAnswer(mode):
		if len(p.refused) == 0 && p.needsAddress(meta) {
			p.refused = []error{withKind(kindNotFound, fmt.Errorf(msgAddNeedsAddress, name))}
		}
	case len(p.refused) > 0:
		return p.refused[0]
	case c.setupOnly || c.addressGiven || p.needsAddress(meta):
		done, err := c.addressHalf(ctx, env, meta, p)
		if err != nil || done {
			return err
		}
		// The operator was in Cloud Shell meanwhile.
		if p, err = c.prepare(ctx, env, rd, kube.Reader, meta, r); err != nil {
			return err
		}
	}

	var images publicImages
	var seen []string
	if len(p.refused) == 0 {
		if p.decision.first {
			if images, err = c.decideImages(ctx, env, meta, mode); err != nil {
				return err
			}
		}
		seen = c.sees(ctx, p, meta)
	}
	options := c.options(r)
	b, err := p.plan(meta, options, images)
	if err != nil {
		return err
	}
	switch mode {
	case consentPlan:
		return printPlanSeen(env, b, c.deployer.now(), seen)
	case consentConfirm:
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
		printNotices(env.Err, b)
	default:
		if len(p.refused) > 0 {
			return p.refused[0]
		}
		for _, dec := range images.all() {
			if err := dec.skewRefusal(c.deployer.embedded); err != nil {
				return err
			}
		}
		if ok, err := c.asks(env, meta, p, b, images, seen); err != nil || !ok {
			if costs := p.stillCosts(meta); costs != "" {
				fprintln(env.Err, costs)
			}
			return err
		}
	}
	if open, err := c.goes(ctx, env, meta, r, b, images, mode); err != nil {
		if costs := p.stillCosts(meta); costs != "" && !open {
			return inBothWords(err, func(err error) error {
				if strings.HasSuffix(err.Error(), ".") {
					return fmt.Errorf("%w %s", err, costs)
				}
				return fmt.Errorf("%w. %s", err, costs)
			})
		}
		return err
	}
	return nil
}

// goes is what the yes was for.
func (c *publishAddCommand) goes(ctx context.Context, env *Env, meta *config.InstanceMetadata, r addRequest, b plan.Bound, images publicImages, mode consentMode) (open bool, err error) {
	cl, err := openConfirmed(ctx, env, meta, b, mode, writerConsent(mode, true), c.newWriter)
	if err != nil {
		return false, err
	}
	p, err := c.again(ctx, env, meta, cl, r, b.Options, images, b, mode)
	if err != nil {
		return false, err
	}
	return c.opens(ctx, env, meta, cl, p, images, mode)
}

// options are the flags that the plan binds, as the command read them.
func (c *publishAddCommand) options(r addRequest) []plan.Option {
	budget, mbps := "", ""
	if r.budgetCents != 0 {
		budget = amount(r.budgetCents)
	}
	if r.mbps != 0 {
		mbps = strconv.Itoa(r.mbps)
	}
	return sortedOptions([]plan.Option{
		{Flag: "app", Value: r.at()},
		{Flag: "authority", Value: r.authority},
		{Flag: "budget", Value: budget},
		{Flag: "embedded", Value: strconv.FormatBool(c.deployer.embedded)},
		{Flag: "mbps", Value: mbps},
		{Flag: "source", Value: c.deployer.sourceDir},
	})
}

// shownInstance is the instance as a usage error may show it: the first
// argument when it is an instance's name.
func shownInstance(args []string) string {
	if len(args) > 0 && validateInstanceName(args[0]) == nil {
		return args[0]
	}
	return "<instance>"
}

// partsHere refuses a farcast that could not put the public parts into a
// cluster: one whose carried parts it must not push, or one built from source
// with no checkout and no Go to compile them.
func (c *publishAddCommand) partsHere(ctx context.Context) error {
	d := &c.deployer
	if err := d.precheck(); err != nil || d.prechecks() {
		return err
	}
	source, err := d.findSource(d.sourceDir)
	if err != nil {
		return fmt.Errorf("this farcast does not carry the public parts, and there is no farcast checkout to build them from: %w. "+
			"Run it from a checkout, pass --source <dir>, or use a release of farcast", err)
	}
	if _, err := d.findToolchain(ctx, nil, source); err != nil {
		return fmt.Errorf("this farcast does not carry the public parts, and this machine has no Go to build them with: %w", err)
	}
	return nil
}

// preparedAdd is what one reading of the instance says about the request.
type preparedAdd struct {
	request  addRequest
	side     publicSide
	decision addDecision
	keys     accountKeys
	refused  []error
	at       time.Time

	// policy is FatLine's, at policyVersion. It says which hosts the application
	// may reach, and a first site adds the certificate renewer to it.
	policy        *policy.Document
	policyVersion string
	// agreement is the link to what a new account accepts.
	agreement string
}

// prepare reads the instance once, as the identity as, and decides. It changes
// nothing.
func (c *publishAddCommand) prepare(ctx context.Context, env *Env, rd publicReader, as kube.Identity, meta *config.InstanceMetadata, r addRequest) (preparedAdd, error) {
	p := preparedAdd{request: r, at: c.deployer.now().UTC()}
	var err error
	if p.side, err = readPublicSide(ctx, rd, meta, as, p.at); err != nil {
		return p, err
	}
	app, err := rd.DeploymentState(ctx, r.namespace, r.app)
	if err != nil {
		return p, planRead(as, fmt.Errorf("read the application %s: %w", r.at(), err), meta)
	}
	// Only a first site uses these keys, so a damaged file does not keep another
	// hostname from being opened.
	if p.keys, err = readAccountKeys(env.ConfigDir, meta.Name, p.side.record.ACMEAccount); err != nil && !p.side.opened() {
		return p, err
	}
	if p.decision, p.refused = p.side.decideAdd(meta.Name, r, app, p.keys, p.at); len(p.refused) > 0 {
		return p, nil
	}
	if p.decision.sum, err = p.side.addSum(ctx, rd, meta, r, p.decision); err != nil {
		return p, err
	}
	if err := sumRefusal(meta.Name, p.decision.sum, "--budget "); err != nil {
		p.refused = append(p.refused, err)
		return p, nil
	}
	if p.policy, p.policyVersion, err = readEgressPolicyAt(ctx, rd); err != nil {
		return p, planRead(as, err, meta)
	}
	if p.newAccount() {
		p.agreement, err = c.accounts().terms(ctx, p.decision.authority)
	}
	return p, err
}
