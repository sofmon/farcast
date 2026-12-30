package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// What 'farcast publish' reads before it decides anything, and what stops it
// (ADR 0026 decision 1, docs/design/concourse-publish-design.md).

// publicReader is what 'farcast publish' reads of the cluster.
type publicReader interface {
	preflighter
	kernelStateReader
	kernelArgsReader
	standingReader
	DeploymentState(ctx context.Context, namespace, name string) (cluster.DeploymentState, error)
	WhyNotReady(ctx context.Context, namespace, application string) (cluster.NotReady, bool, error)
	NewestPod(ctx context.Context, namespace, deployment string) (made time.Time, found bool, err error)
}

var _ publicReader = (*cluster.Client)(nil)

// publicSide is the public side of an instance as one command read it, once and
// before it decided anything.
type publicSide struct {
	as      kube.Identity
	uid     string           // farcast-system's
	record  *routes.Document // an empty one when there is none
	version string           // the record's resourceVersion, "" when there is none

	limit    kernelLimit // TechnoCore's own
	dollars  bool        // it counts in USD a month
	interval time.Duration
	metered  []string // the namespaces that TechnoCore was told to meter, sorted
	guard    guardLook

	entrance cluster.DeploymentState
}

// guardLook is TechnoCore's last look at the instance, as its checkpoint has it.
type guardLook struct {
	found  bool
	unread error // why a checkpoint that is there cannot be used
	cp     kernel.Checkpoint
	ledger *cost.Ledger
	at     time.Time
	stale  bool
}

// site is how the public side stood at that look, "" while nothing was public.
func (g guardLook) site() (state lease.State, reason string) {
	if g.cp.Public == nil {
		return "", ""
	}
	return g.cp.Public.State, g.cp.Public.Reason
}

// sawPublic reports whether TechnoCore has ever seen something public. It keeps a
// ledger for that from the first route record that says so, or from the first
// entrance that runs. Beside an empty record that says that the real one was lost.
func (g guardLook) sawPublic() bool { return sawPublic(g.cp) }

func sawPublic(cp kernel.Checkpoint) bool { return cp.Public != nil }

func readGuard(ctx context.Context, rd configMapReader, now time.Time) (guardLook, error) {
	raw, found, err := rd.ConfigMapValue(ctx, tcdeploy.DefaultNamespace, kernel.DefaultCheckpointName, kernel.CheckpointKey())
	if err != nil {
		return guardLook{}, fmt.Errorf("read TechnoCore's checkpoint: %w", err)
	}
	g := guardLook{found: found}
	if !found {
		return g, nil
	}
	if g.cp, g.ledger, g.unread = decodeCheckpoint(raw); g.unread == nil {
		g.at, g.stale = checkpointFreshness(g.cp, now)
	}
	return g, nil
}

// readPublicSide reads all of it. An error is a read that failed, or a route
// record that this farcast cannot use. Nothing is decided on a part of it.
func readPublicSide(ctx context.Context, rd publicReader, meta *config.InstanceMetadata, as kube.Identity, now time.Time) (publicSide, error) {
	s := publicSide{as: as}
	failed := func(err error) (publicSide, error) { return publicSide{}, planRead(as, err, meta) }
	var err error
	if s.uid, err = rd.NamespaceUID(ctx, routes.Namespace); err != nil {
		return failed(fmt.Errorf("read the instance's cluster: %w", err))
	}
	data, version, recorded, err := readRoutesData(ctx, rd)
	if err != nil {
		return failed(err)
	}
	s.version = version
	args, found, err := rd.ContainerArgs(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, tcdeploy.DefaultName)
	if err != nil {
		return failed(fmt.Errorf("read TechnoCore's settings: %w", err))
	}
	s.limit = kernelLimitIn(args, found, meta)
	s.dollars = cmp.Or(argValue(args, "cost-currency"), costCurrency) == costCurrency && cmp.Or(argValue(args, "cost-period"), costPeriod) == costPeriod
	if s.interval, err = time.ParseDuration(argValue(args, "interval")); err != nil || s.interval <= 0 {
		s.interval = kernel.DefaultInterval
	}
	listed, err := kernelNamespaces(ctx, rd)
	if err != nil {
		return failed(fmt.Errorf("read which namespaces TechnoCore meters: %w", err))
	}
	s.metered = meteredWith(&config.InstanceMetadata{}, args, listed)
	if s.guard, err = readGuard(ctx, rd, now); err != nil {
		return failed(err)
	}
	if s.entrance, err = rd.DeploymentState(ctx, routes.Namespace, deploy.Entrance); err != nil {
		return failed(fmt.Errorf("read the visitors' entrance: %w", err))
	}
	if s.record, err = usableRecord(data, recorded, s.entrance.Present, s.guard); err != nil {
		return publicSide{}, recordRefusal(err, meta.Name)
	}
	return s, nil
}

// opened reports whether anything is public now.
func (s publicSide) opened() bool { return len(s.record.Routes) > 0 }

// routeOf is the open route of hostname.
func (s publicSide) routeOf(hostname string) (routes.Path, bool) { return pathOf(s.record, hostname) }

// The refusals. Each is a whole answer: what is so, and what to run.
const (
	msgPublicNoKernel = "instance %q has no TechnoCore, so nobody would close a public site when it costs too much. " +
		"'farcast kernel deploy %s' brings it"
	msgPublicOldKernel = "TechnoCore on instance %q is from before public sites and does not guard one. " +
		"'farcast kernel deploy %s' brings a newer one"
	msgPublicNoLook = "TechnoCore on instance %q has not written down yet what the instance costs. " +
		"It does so within a few minutes of its start. 'farcast world %s' shows whether it runs"
	msgPublicStale = "nobody guards instance %q's costs now. %s 'farcast world %s' shows whether TechnoCore runs"
	msgPublicLimit = "TechnoCore on instance %q has no cost limit in USD a month that farcast can read, and a public budget is a part of one. " +
		"'farcast kernel deploy %s' gives it the instance's limit"
	msgPublicNoRecord = "instance %q has no route record yet. 'farcast kernel deploy %s' makes the empty one"
	msgPublicNearFull = "instance %q has already spent %s of its limit of %s this month. At 90%% TechnoCore closes everything public, " +
		"so a site would not open. 'farcast kernel deploy %s --cost-limit <USD>' raises the limit"

	msgPublicOpenAlready = "%s is open already, and leads to %s/%s. 'farcast publish check %s' says how it stands"
	msgPublicStopped     = "%s has no copy running. Start it with 'farcast run', and run this command again"
	msgPublicUnmetered   = "TechnoCore on instance %q does not watch the namespace %s, so it could not stop what runs there. " +
		"'farcast kernel meter %s %s' has it do so"
	msgPublicOtherOrigin = "the namespace %s already has a public application from another repository, or from another deployment of the same one: %s. " +
		"A namespace belongs to one. 'farcast publish rm %s %s' closes that one"
	msgPublicTooMany = "instance %q has %d hostnames that are open or were open before, and at most %d are allowed. " +
		"The ones from before are forgotten when nothing is public and the instance gets another address"

	msgPublicStaging = "instance %q has its certificates from google-staging, which is for tests and which no browser accepts. " +
		"'farcast publish rekey %s --account --authority google' changes that for the whole instance"
	msgPublicNoStaging = "instance %q has its certificates from google, and never goes back to the test side. " +
		"Run the same command without --authority"
	msgPublicHalfRekey = "an earlier 'farcast publish rekey %s --account' was stopped after it had recorded a new account, and the certificate renewer may not have it yet. " +
		"Then no hostname gets a certificate. Run it again first: it only finishes its work"
	msgPublicNoAccountKey = "the key of instance %q's account at the certificate authority is not on this machine, and opening the first site needs it. " +
		"Run this command on the machine that has it, or make a new account with 'farcast publish rekey %s --account'"

	msgPublicBudgetNeeded = "the first public site of instance %q needs a budget: --budget <USD a month> is the most that what visitors download may cost. " +
		"--budget 10 is a good start"
	msgPublicBudgetSet = "instance %q has a public budget already: %s a month and %d megabits a second, for all its sites together. " +
		"Leave out --budget and --mbps here, and change them with 'farcast publish budget %s <USD a month>'"
	msgPublicBudgetUsed = "a budget of %s would open nothing: this month, %s of it is used or promised to visitors already. " +
		"The smallest one that opens the site is %s%s"
	msgPublicClosed = "the public side of instance %q is closed (%s), so another hostname would not open it. " +
		"'farcast publish budget %s <USD a month>' opens it again"
	msgPublicNoEntrance = "the visitors' entrance of instance %q has no copy, so another hostname would lead nowhere. " +
		"'farcast publish budget %s <USD a month>' starts it again"
	msgPublicSum = "the instance's standing costs and a public budget of %s come to %s a month, and at most %s, 90%% of the limit of %s, are allowed:\n%s" +
		"Either raise the limit to at least %s with 'farcast kernel deploy %s --cost-limit %s', or %s"
)

// guardRefusals is why TechnoCore could not guard a public site now, for every
// command that opens one. It is in the order in which the operator can answer.
func (s publicSide) guardRefusals(name string, now time.Time) []error {
	g := s.guard
	switch {
	case !s.limit.present:
		return []error{withKind(kindKernelAbsent, fmt.Errorf(msgPublicNoKernel, name, name))}
	case !g.found:
		return []error{withKind(kindNotCheckpointed, fmt.Errorf(msgPublicNoLook, name, name))}
	case g.unread != nil:
		return []error{fmt.Errorf("TechnoCore's checkpoint cannot be used: %w", g.unread)}
	case g.cp.PublicVersion < kernel.PublicVersion:
		return []error{withKind(kindVersionSkew, fmt.Errorf(msgPublicOldKernel, name, name))}
	}
	var refused []error
	if g.stale {
		refused = append(refused, withKind(kindNotCheckpointed, fmt.Errorf(msgPublicStale, name, lookText(g.at), name)))
	}
	if !s.limit.known || !s.dollars {
		return append(refused, fmt.Errorf(msgPublicLimit, name, name))
	}
	if s.version == "" {
		refused = append(refused, withKind(kindNotFound, fmt.Errorf(msgPublicNoRecord, name, name)))
	}
	// A month that is over says nothing about this one.
	if _, end := g.ledger.Period(); now.Before(end) {
		spent := g.ledger.Accrued().Total
		if cost.Assess(spent, s.limit.amount, 0, now, end).Level.ClosesPublic() {
			refused = append(refused, fmt.Errorf(msgPublicNearFull, name, usdText(spent), usdText(s.limit.amount), name))
		}
	}
	return refused
}

// usdText is an amount in USD as a refusal says it.
func usdText(v float64) string { return money(costCurrency, cents(v)) }

// addRequest is what the operator asked 'publish add' for.
type addRequest struct {
	hostname       string
	namespace, app string
	authority      string // "" when none was named
	budgetCents    int64  // 0 when none was named
	mbps           int    // 0 when none was named
}

func (r addRequest) at() string { return r.namespace + "/" + r.app }

// defaultMbps is the speed of an instance's first site when none is named, and
// defaultAuthority where its certificates come from (ADR 0026 choices 1 and 3).
const (
	defaultMbps      = 10
	defaultAuthority = authority.Google
)

// addDecision is what 'publish add' does, by the request and by what the
// instance has. It is worth something only without a refusal.
type addDecision struct {
	first       bool // nothing is public yet
	authority   authority.Authority
	budgetCents int64
	mbps        int
	workload    addWorkload
	sum         publicSum
}

// addWorkload is the application as it runs now.
type addWorkload struct {
	state cluster.DeploymentState
	// firstOfApp says that no hostname leads to it yet, so its Pod gets the
	// app's door and restarts.
	firstOfApp bool
}

// decideAdd is what stops the request, in the order in which the operator can
// answer it, and what it does when nothing stops it. app is the application's
// Deployment, and keys are this machine's keys at the certificate authority.
// The sum is not made here, because it needs a read of every application
// (sumRefusal).
func (s publicSide) decideAdd(name string, r addRequest, app cluster.DeploymentState, keys accountKeys, now time.Time) (addDecision, []error) {
	d := addDecision{first: !s.opened(), workload: addWorkload{state: app, firstOfApp: true}}
	if at, open := s.routeOf(r.hostname); open {
		return d, []error{fmt.Errorf(msgPublicOpenAlready, r.hostname, at.Namespace, at.Application, name)}
	}
	refused := s.guardRefusals(name, now)
	refused = append(refused, s.applicationRefusals(name, r, app)...)

	for _, open := range s.record.Routes {
		for _, p := range open.Paths {
			if p.Namespace == r.namespace && p.Application == r.app {
				d.workload.firstOfApp = false
			}
		}
	}
	if n := s.hostnamesWith(r.hostname); n > routes.MaxRoutes {
		refused = append(refused, fmt.Errorf(msgPublicTooMany, name, n-1, routes.MaxRoutes))
	}

	var err error
	if d.authority, err = s.authorityFor(name, r.authority); err != nil {
		refused = append(refused, err)
	}
	if d.first && s.record.ACMEAccount != "" && keys.own == nil {
		refused = append(refused, withKind(kindCredentialMissing, fmt.Errorf(msgPublicNoAccountKey, name, name)))
	}

	if !d.first && keys.unnamed != nil {
		refused = append(refused, fmt.Errorf(msgPublicHalfRekey, name))
	}

	d.budgetCents, d.mbps = s.record.Budget.MonthlyUSDCents, s.record.Speed.TotalMbps
	if d.first {
		d.budgetCents, d.mbps = r.budgetCents, cmp.Or(r.mbps, defaultMbps)
	}
	return d, append(refused, s.budgetRefusals(name, r, now)...)
}

// hostnamesWith counts the hostnames that the record would remember with this
// one.
func (s publicSide) hostnamesWith(hostname string) int {
	n := len(s.record.Routes) + len(s.record.Former)
	if !slices.Contains(s.record.Former, hostname) {
		n++
	}
	return n
}

// applicationRefusals is why the application cannot be public as it runs now.
func (s publicSide) applicationRefusals(name string, r addRequest, app cluster.DeploymentState) []error {
	w, err := liveWorkload(r.namespace, r.app, app)
	switch {
	case err != nil && !app.Present:
		return []error{withKind(kindNotFound, err)}
	case err != nil:
		return []error{err}
	}
	var refused []error
	if stoppedApplication(app) {
		refused = append(refused, fmt.Errorf(msgPublicStopped, r.at()))
	}
	if s.limit.present && !slices.Contains(s.metered, r.namespace) {
		refused = append(refused, fmt.Errorf(msgPublicUnmetered, name, r.namespace, name, r.namespace))
	}
	for _, open := range s.record.In(r.namespace) {
		if open.Origin != w.Origin {
			refused = append(refused, fmt.Errorf(msgPublicOtherOrigin, r.namespace, open.URL, name, open.URL))
			break
		}
	}
	return refused
}

// authorityFor is where the instance's certificates come from: what the account
// in the record says, and for an instance without one what the operator named.
func (s publicSide) authorityFor(name, named string) (authority.Authority, error) {
	if s.record.ACMEAccount == "" {
		return authority.ByName(cmp.Or(named, defaultAuthority))
	}
	has, err := authority.ByAccount(s.record.ACMEAccount)
	switch {
	case err != nil:
		return authority.Authority{}, err
	case named == "" || named == has.Name:
		return has, nil
	case has.Browsers:
		return authority.Authority{}, fmt.Errorf(msgPublicNoStaging, name)
	}
	return authority.Authority{}, fmt.Errorf(msgPublicStaging, name, name)
}

// budgetRefusals is what stops the budget that was named, or that nobody named.
func (s publicSide) budgetRefusals(name string, r addRequest, now time.Time) []error {
	has := s.record.Budget.MonthlyUSDCents
	switch {
	case s.opened():
		if r.budgetCents != 0 && r.budgetCents != has || r.mbps != 0 && r.mbps != s.record.Speed.TotalMbps {
			return []error{fmt.Errorf(msgPublicBudgetSet, name, money(costCurrency, has), s.record.Speed.TotalMbps, name)}
		}
		if state, reason := s.guard.site(); state == lease.Closed {
			return []error{fmt.Errorf(msgPublicClosed, name, terminalText(kernel.StopReasonText(reason)), name)}
		}
		if !wantsCopy(s.entrance) {
			return []error{fmt.Errorf(msgPublicNoEntrance, name, name)}
		}
	case r.budgetCents == 0:
		return []error{usagef(msgPublicBudgetNeeded, name)}
	default:
		if err := s.usedRefusal(r.budgetCents, "--budget ", now); err != nil {
			return []error{err}
		}
	}
	return nil
}

// usedRefusal is the refusal of a budget that this month has used already. The
// flag is how this command names a budget.
func (s publicSide) usedRefusal(budgetCents int64, flag string, now time.Time) error {
	if used, _ := s.guard.cp.Public.UsedUSD(now); float64(budgetCents)/100 <= used {
		return fmt.Errorf(msgPublicBudgetUsed, money(costCurrency, budgetCents), usdText(used), flag, amount(smallestAbove(used)))
	}
	return nil
}

// smallestAbove is the smallest whole number of cents that is above usd.
func smallestAbove(usd float64) int64 { return int64(math.Floor(usd*100)) + 1 }

// sumRefusal is the refusal of a budget that does not fit below the limit. The
// flag is how this command names a budget.
func sumRefusal(name string, sum publicSum, flag string) error {
	if sum.fits() {
		return nil
	}
	var lines strings.Builder
	sum.parts().print(&lines, costCurrency)
	lower := "make room by removing an application: no budget fits below this limit"
	if most := sum.largestBudget(); most > 0 {
		lower = "take a budget of at most " + money(costCurrency, most) + " (" + flag + amount(most) + ")"
	}
	limit := sum.smallestLimit()
	return fmt.Errorf(msgPublicSum, money(costCurrency, sum.budgetCents), usdText(sum.total()), usdText(sum.limit*publicShare), usdText(sum.limit),
		lines.String(), usdText(limit), name, amount(cents(limit)), lower)
}

// addSum reads every application of the instance and adds up what it costs with
// the public side. Only a decision without a refusal comes here.
func (s publicSide) addSum(ctx context.Context, rd standingReader, meta *config.InstanceMetadata, r addRequest, d addDecision) (publicSum, error) {
	return s.sumWith(ctx, rd, meta, d.budgetCents, r.at(), r.namespace)
}

// sumWith is that sum for any budget. deployed is the application that the
// command deploys anew, "" for none, and more are namespaces that nothing else
// names yet.
func (s publicSide) sumWith(ctx context.Context, rd standingReader, meta *config.InstanceMetadata, budgetCents int64, deployed string, more ...string) (publicSum, error) {
	namespaces := slices.Compact(slices.Sorted(slices.Values(append(meteredWith(meta, nil, s.metered), more...))))
	standing, err := standingWithPublic(ctx, rd, meta, namespaces, deployed, s.as)
	if err != nil {
		return publicSum{}, err
	}
	return publicSum{standing: standing, budgetCents: budgetCents, limit: s.limit.amount}, nil
}

// checkPublicApp reads what --app names. The names are checked before anything
// is read, because the record could never hold a wrong one.
func checkPublicApp(at string) (namespace, app string, err error) {
	namespace, app, ok := strings.Cut(at, "/")
	switch {
	case !ok || namespace == "" || app == "" || strings.Contains(app, "/"):
		return "", "", errors.New("--app names an application as <namespace>/<application>")
	case namespace == routes.Namespace || strings.HasPrefix(namespace, "kube-"):
		return "", "", fmt.Errorf("the namespace %s holds parts of the system, and nothing in it can be public", terminalText(namespace))
	case strings.HasPrefix(app, routes.ReservedPrefix):
		return "", "", fmt.Errorf("the application name %s begins with %q, which only FarCast's own parts have", terminalText(app), routes.ReservedPrefix)
	case len(app) > routes.MaxApplicationName:
		return "", "", fmt.Errorf("the application name %s has %d characters. One with more than %d cannot be public", terminalText(app), len(app), routes.MaxApplicationName)
	}
	for _, part := range []string{namespace, app} {
		if err := translate.ValidName(part); err != nil {
			return "", "", fmt.Errorf("--app names an application as <namespace>/<application>, and %s %w", terminalText(part), err)
		}
	}
	return namespace, app, nil
}
