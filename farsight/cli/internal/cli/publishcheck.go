package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/kernel"
)

// publishCheckCommand says how everything public stands: what the instance says,
// what DNS says, and what a visitor gets (docs/design/concourse-publish-design.md,
// "check"). It changes nothing.
type publishCheckCommand struct {
	newReader func(clusterRef) (publicReader, error)                              // default: publishReaderDefault
	dns       func() (publicDNS, error)                                           // default: publicDNSDefault
	visit     func(ctx context.Context, hostname, address, serial string) visited // default: visitDefault
	now       func() time.Time                                                    // default: time.Now
}

func (*publishCheckCommand) Name() string { return "check" }
func (*publishCheckCommand) Synopsis() string {
	return "Say how everything public stands, and what is missing"
}
func (*publishCheckCommand) SetFlags(fs *flag.FlagSet) {}

func (*publishCheckCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast publish check <instance>

Say for each public hostname what is right, what is missing and what to do next:
its DNS records, its certificate, its application, and what a visitor gets.

It reads the cluster as the instance's reader, which 'farcast reader grant' must
have verified, and changes nothing. From this machine it asks DNS about each
hostname, and opens one connection to each at the instance's public address, as
a browser would. DNS can look different to a visitor for some hours. What could
not be read is said to be not known.

When nothing is public, it prints the block that gives the reserved address
back. That address costs money for as long as it is held.`)
}

// What a line of the check says about its subject.
const (
	checkRight   = "right"
	checkWrong   = "wrong"     // somebody has to do something
	checkWaiting = "waiting"   // it goes on by itself
	checkUnknown = "not_known" // it could not be read
)

// checkLine is one thing that was looked at.
type checkLine struct {
	What  string `json:"what"`
	State string `json:"state"`
	Says  string `json:"says"`
	Next  string `json:"next,omitempty"`
	// Record is the DNS record that is missing or wrong, as it has to be.
	Record *dnsRecord `json:"record,omitempty"`
}

// checkedHostname is one public hostname.
type checkedHostname struct {
	Hostname    string `json:"hostname"`
	Application string `json:"application"`
	// Serves says that a visitor whose DNS is like this machine's gets the site
	// now.
	Serves bool        `json:"serves"`
	Checks []checkLine `json:"checks"`
	Next   string      `json:"next,omitempty"`
}

// renewerSilent is how long the certificate renewer may say nothing. It writes
// at least every 10 minutes.
const renewerSilent = 15 * time.Minute

// visitsAtOnce is how many hostnames are looked at together.
const visitsAtOnce = 8

const (
	msgPublishCheckUsage = "publish check takes one instance, like 'farcast publish check <instance>'"

	// msgCheckNeedsReader is the instance, its reader's state, and what to do.
	msgCheckNeedsReader = "publish check reads the instance's cluster as its reader, and instance %q's reader is %s: %s"

	msgCheckDamaged = "it cannot be used: %v. While it is so, TechnoCore gives no new lease, and visitors soon get in nowhere"
	msgCheckNewer   = "this farcast cannot read it: %v"
	msgCheckWayOut  = "'farcast publish rm %s --everything' closes everything public and writes a new record"
	msgCheckForeign = "This machine did not write the instance's route record as it is now: the address there is %s, and the account at the certificate authority is %s. " +
		"Compare both with the machine that wrote them before you change DNS."
	msgCheckRecordNext = "'farcast world %s' shows whether TechnoCore runs"
	msgCheckStoppedRm  = "If you began to close it, run 'farcast publish rm %s https://%s' again. If it is to stay open, do the same, and then open it with 'farcast publish add'"
	msgCheckLogs       = "'farcast logs %s %s --namespace %s' shows what the application writes"
	msgCheckLeftover   = "'farcast publish rm %s --everything' takes away what an earlier command left behind. If you are opening a site, the same 'farcast publish add' goes on"
	msgCheckTestSide   = "These certificates are for tests. 'farcast publish rekey %s --account --authority google' gets those that browsers accept"
)

func (c *publishCheckCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("%s", msgPublishCheckUsage)
	}
	if c.newReader == nil {
		c.newReader = publishReaderDefault
	}
	if c.dns == nil {
		c.dns = publicDNSDefault
	}
	if c.visit == nil {
		c.visit = visitDefault
	}
	if c.now == nil {
		c.now = time.Now
	}
	meta, err := loadRecord(env.ConfigDir, args[0])
	if err != nil {
		return err
	}
	if state, err := ungrantedReader(env.ConfigDir, meta); err != nil {
		return err
	} else if state != "" {
		return refuse(errCredentialMissing, msgCheckNeedsReader, meta.Name, strings.ReplaceAll(state, "_", " "), readerRemedy(state, meta))
	}
	rd, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	k := &publicCheck{rd: rd, meta: meta, now: c.now().UTC(), visit: c.visit}
	if dns, err := c.dns(); err == nil {
		k.dns = dns
	}
	damaged, err := k.read(ctx)
	if err != nil {
		return err
	}
	r := k.result(ctx, damaged)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := env.Printer.Print(r); err != nil {
		return err
	}
	return damaged
}

// publicCheck is one look at the public side. A field with an error beside it
// is not known.
type publicCheck struct {
	rd    publicReader
	meta  *config.InstanceMetadata
	now   time.Time
	dns   publicDNS // nil when this machine has nobody to ask
	visit func(ctx context.Context, hostname, address, serial string) visited

	record      *routes.Document
	authority   authority.Authority
	authorityOK bool

	guard    guardLook
	guardErr error

	parts    map[string]cluster.Workload // of farcast-system, by name
	partsErr error

	status    *certstatus.Document
	statusErr error

	apps map[string]namespaceLook
}

// namespaceLook is what runs in one namespace.
type namespaceLook struct {
	running map[string]cluster.Workload
	err     error
}

// read reads the cluster. The route record has to be read. damaged is one that
// is there and that this farcast cannot use.
func (k *publicCheck) read(ctx context.Context) (damaged, err error) {
	failed := func(err error) (error, error) { return nil, planRead(kube.Reader, err, k.meta) }
	if _, err := k.rd.NamespaceUID(ctx, routes.Namespace); err != nil {
		return failed(fmt.Errorf("read the instance's cluster: %w", err))
	}
	data, _, found, err := readRoutesData(ctx, k.rd)
	if err != nil {
		return failed(err)
	}
	k.guard, k.guardErr = readGuard(ctx, k.rd, k.now)
	k.parts, k.partsErr = k.workloads(ctx, routes.Namespace)
	_, entrance := k.parts[deploy.Entrance]
	if k.record, damaged = usableRecord(data, found, entrance, k.guard); k.record == nil {
		return damaged, nil
	}
	if a, err := authority.ByAccount(k.record.ACMEAccount); err == nil {
		k.authority, k.authorityOK = a, true
	}
	k.status, k.statusErr = readCertificates(ctx, k.rd)
	k.apps = map[string]namespaceLook{}
	for _, r := range k.record.Routes {
		for _, p := range r.Paths {
			if _, read := k.apps[p.Namespace]; !read {
				running, err := k.workloads(ctx, p.Namespace)
				k.apps[p.Namespace] = namespaceLook{running, err}
			}
		}
	}
	return damaged, ctx.Err()
}

func (k *publicCheck) workloads(ctx context.Context, namespace string) (map[string]cluster.Workload, error) {
	list, err := k.rd.Workloads(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := map[string]cluster.Workload{}
	for _, w := range list {
		if w.Kind == "Deployment" {
			out[w.Name] = w
		}
	}
	return out, nil
}

// opened reports whether anything is public, as far as the record can be read.
func (k *publicCheck) opened() bool { return k.record != nil && len(k.record.Routes) > 0 }

func (k *publicCheck) result(ctx context.Context, damaged error) publishCheckResult {
	r := publishCheckResult{Instance: k.meta.Name, CheckedAt: plan.Time(k.now), Checks: []checkLine{}, Hostnames: []checkedHostname{}, Notes: []string{}, GiveBack: []addressReturn{}}
	if damaged != nil {
		l := checkLine{What: "route_record", State: checkWrong, Says: fmt.Sprintf(msgCheckDamaged, damaged), Next: fmt.Sprintf(msgCheckWayOut, k.meta.Name)}
		if kindOf(classified(damaged)) == kindVersionSkew {
			l.Says, l.Next = fmt.Sprintf(msgCheckNewer, damaged), msgUpdateFarcast
		}
		r.Checks = append(r.Checks, l)
	} else {
		r.Ever = k.record.EverPublished()
		r.Address, r.AddressName = k.record.Address, k.record.AddressName
		if k.authorityOK {
			r.Authority = k.authority.Name
		}
	}
	// An empty record is believed only where the rest could be asked too.
	unsure := damaged == nil && !r.Ever && cmp.Or(k.guardErr, k.guard.unread, k.partsErr) != nil
	if unsure {
		r.Checks = append(r.Checks, checkLine{What: "route_record", State: checkUnknown, Says: errNeverUnsure.Error()})
	}
	if damaged != nil || r.Ever || unsure {
		r.Checks = append(r.Checks, k.publicSide())
		r.Checks = append(r.Checks, k.partLines()...)
	}
	if p := k.guard.cp.Observed.Public; k.guard.found && k.guard.unread == nil && !k.guard.stale && p != nil {
		for _, s := range p.Problems {
			r.Notes = append(r.Notes, "TechnoCore says: "+terminalText(s))
		}
	}
	if damaged != nil {
		return r
	}
	if line := k.foreign(); line != "" {
		r.Notes = append(r.Notes, line)
	}
	r.Notes = append(r.Notes, k.toRevoke()...)
	r.Hostnames = make([]checkedHostname, len(k.record.Routes))
	atOnce(len(r.Hostnames), func(i int) { r.Hostnames[i] = k.hostname(ctx, k.record.Routes[i]) })
	r.GiveBack = k.giveBack(ctx)
	r.Well = !slices.ContainsFunc(r.Checks, notRight) &&
		!slices.ContainsFunc(r.Hostnames, func(h checkedHostname) bool { return !h.Serves || slices.ContainsFunc(h.Checks, notRight) })
	return r
}

func notRight(l checkLine) bool { return l.State != checkRight }

// atOnce does n things, a few of them at a time.
func atOnce(n int, do func(int)) {
	var all sync.WaitGroup
	turn := make(chan struct{}, visitsAtOnce)
	for i := range n {
		turn <- struct{}{}
		all.Go(func() {
			defer func() { <-turn }()
			do(i)
		})
	}
	all.Wait()
}

// foreign is what the record names and this machine did not write.
func (k *publicCheck) foreign() string {
	d := k.record
	if !strangeRecord(d, k.meta.Public, k.meta.Public.AccountHere()) {
		return ""
	}
	return fmt.Sprintf(msgCheckForeign, d.Address, terminalText(d.ACMEAccount))
}

// publicSide is what TechnoCore said last about everything public together.
func (k *publicCheck) publicSide() checkLine {
	l := checkLine{What: "public_side", State: checkUnknown}
	switch {
	case k.guardErr != nil:
		l.Says = "TechnoCore's checkpoint could not be read: " + planRead(kube.Reader, k.guardErr, k.meta).Error()
		return l
	case !k.guard.found:
		l.Says, l.Next = "TechnoCore has not written down yet how it stands", fmt.Sprintf(msgCheckRecordNext, k.meta.Name)
		return l
	case k.guard.unread != nil:
		l.Says = "TechnoCore's checkpoint cannot be used: " + k.guard.unread.Error()
		return l
	case k.guard.stale:
		l.Says, l.Next = "nobody guards it now. "+lookText(k.guard.at), fmt.Sprintf(msgCheckRecordNext, k.meta.Name)
		return l
	}
	seen := k.guard.cp.Observed.Public
	state, reason := k.guard.site()
	switch {
	case k.opened() && k.guard.cp.PublicVersion < kernel.PublicVersion:
		l.State, l.Says = checkWrong, "nobody guards it. TechnoCore is from before public sites"
		l.Next = fmt.Sprintf("'farcast kernel deploy %s' brings a newer one", k.meta.Name)
		return l
	case k.record != nil && (seen == nil || seen.Revision < k.record.Revision):
		l.State, l.Says = checkWaiting, "TechnoCore has not seen the last change yet"
	case k.record != nil && !k.opened():
		l.State, l.Says = checkRight, "nothing is public"
		if state == lease.Closed {
			l.Says += ". TechnoCore had closed it before (" + terminalText(kernel.StopReasonText(reason)) + "), and the next 'farcast publish add' has it open again"
		}
		return l
	case state == lease.Closed:
		l.State, l.Says = checkWrong, "closed: "+terminalText(kernel.StopReasonText(reason))+stopNumbers(k.guard, reason)
		l.Next = reopening(k.meta.Name, reason)
	case k.record == nil:
		l.Says = "TechnoCore called it " + string(cmp.Or(state, "not public")) + " at its last look"
	case state == lease.Resting:
		l.State, l.Says = checkWaiting, fmt.Sprintf("today's part of the budget is used. It opens again at %s", plan.Time(nextDay(k.now)))
		_, day := k.guard.cp.Public.UsedUSD(k.now)
		l.Next = fmt.Sprintf("'farcast publish budget %s <USD a month>' with at least %s opens it at once", k.meta.Name, money(costCurrency, smallestAbove(10*day)))
	case state != lease.Open || seen == nil || seen.Leased == 0:
		l.State, l.Says = checkWaiting, "TechnoCore has not let the visitors' entrance in yet. It does so when a copy of it runs"
	default:
		l.State, l.Says = checkRight, "open"
	}
	if k.record != nil && k.guard.cp.Public != nil && k.record.Budget.MonthlyUSDCents > 0 {
		month, _ := k.guard.cp.Public.UsedUSD(k.now)
		l.Says += fmt.Sprintf(". %s of %s are used this month", usdText(month), money(costCurrency, k.record.Budget.MonthlyUSDCents))
	}
	return l
}

// stopNumbers are the two numbers that made the separate meter close the site.
func stopNumbers(g guardLook, reason string) string {
	if reason != kernel.StopReasonPublicMeter || g.cp.Public == nil {
		return ""
	}
	return fmt.Sprintf(". One copy sent %s, and it was allowed %s", humanBytes(int64(g.cp.Public.StopSent)), humanBytes(int64(g.cp.Public.StopAllowed)))
}

// reopening is how a closed site is opened again.
func reopening(name, reason string) string {
	budget := fmt.Sprintf("'farcast publish budget %s <USD a month>'", name)
	switch reason {
	case kernel.StopReasonPublicMeter:
		return fmt.Sprintf("Somebody may have taken the visitors' entrance over. So first run 'farcast redeploy %s', then 'farcast publish rekey %s', and then %s", name, name, budget)
	case kernel.StopReasonPublicMeterSilent:
		return fmt.Sprintf("%s opens it again. If this happens a second time, run 'farcast redeploy %s'", budget, name)
	case kernel.StopReasonPublicLimit:
		return fmt.Sprintf("Raise the limit with 'farcast kernel deploy %s --cost-limit <USD>', and then %s opens it again", name, budget)
	}
	return budget + " opens it again"
}

// partLines are the two parts that every public hostname needs. When nothing is
// public they are named only while they still run.
func (k *publicCheck) partLines() []checkLine {
	var out []checkLine
	for _, p := range []struct{ what, name, deployment string }{
		{"visitors_entrance", "the visitors' entrance", deploy.Entrance},
		{"certificate_renewer", "the certificate renewer", deploy.Renewer},
	} {
		l := checkLine{What: p.what, State: checkRight}
		w, there := k.parts[p.deployment]
		redeploy := fmt.Sprintf("'farcast redeploy %s' brings it back", k.meta.Name)
		switch {
		case k.partsErr != nil:
			l.State, l.Says = checkUnknown, p.name+" could not be read: "+planRead(kube.Reader, k.partsErr, k.meta).Error()
		case k.record == nil:
			l.State, l.Says = checkUnknown, fmt.Sprintf("%d of %d copies ready", w.Ready, w.Desired)
		case !k.opened() && w.Desired == 0 && (p.deployment != deploy.Entrance || !k.balanced()):
			continue
		case !k.opened():
			l = k.leftRunning(l, p.deployment)
		case !there:
			l.State, l.Says, l.Next = checkWrong, "it is not there", redeploy
		case w.Desired == 0 && p.deployment == deploy.Entrance:
			l.State, l.Says, l.Next = checkWrong, "it has no copy", fmt.Sprintf("'farcast publish budget %s <USD a month>' starts it again", k.meta.Name)
			if state, reason := k.guard.site(); state == lease.Closed {
				l.Says, l.Next = "TechnoCore has stopped it", reopening(k.meta.Name, reason)
			}
		case w.Desired == 0:
			l.State, l.Says, l.Next = checkWrong, "it has no copy", redeploy
		case w.Ready == 0:
			l.State, l.Says = checkWaiting, "no copy is ready yet"
		case p.deployment == deploy.Renewer:
			l = k.renewerLine(l)
		case k.entranceBehind():
			l.State, l.Says = checkWaiting, "it runs, and has not said yet that it knows the last change. It reads that by itself, usually within a minute"
		default:
			l.Says = "it runs"
		}
		out = append(out, l)
	}
	return out
}

// seen is TechnoCore's last look at the public side, nil when there is none that
// counts now.
func (k *publicCheck) seen() *kernel.PublicObservation {
	if k.guardErr != nil || !k.guard.found || k.guard.unread != nil || k.guard.stale {
		return nil
	}
	return k.guard.cp.Observed.Public
}

// balanced reports whether TechnoCore sees a load balancer for visitors. After
// the last `publish rm` the Service is still there without one ("internal"). When
// TechnoCore could not look, nobody says that there is one: the block that gives
// the address back looks for itself, and keeps an address that is in use.
func (k *publicCheck) balanced() bool {
	return k.seen() != nil && k.guard.cp.Observed.PublicCarrier == string(kernel.CarrierLoadBalancer)
}

// entranceBehind reports whether a visitors' entrance works with an older record
// than this one. TechnoCore asks it.
func (k *publicCheck) entranceBehind() bool {
	p := k.seen()
	return p != nil && p.Pods > 0 && p.Revision >= k.record.Revision && p.EntranceRevision < uint64(k.record.Revision)
}

// leftRunning is a part that still runs although nothing is public.
func (k *publicCheck) leftRunning(l checkLine, deployment string) checkLine {
	if deployment == deploy.Renewer && k.statusErr == nil && slices.ContainsFunc(k.status.Applications, func(a certstatus.Application) bool { return len(a.Closed) > 0 }) {
		l.State, l.Says = checkWaiting, "it still runs, because certificates of closed hostnames have to be revoked"
	} else {
		l.State, l.Says = checkWrong, "it still runs although nothing is public, and it costs money"
	}
	if w := k.parts[deployment]; w.Desired == 0 {
		l.Says = "its load balancer is still there although nothing is public, and it costs money"
	}
	l.Next = fmt.Sprintf(msgCheckLeftover, k.meta.Name)
	return l
}

func (k *publicCheck) renewerLine(l checkLine) checkLine {
	switch {
	case k.statusErr != nil:
		l.State, l.Says = checkUnknown, k.statusErr.Error()
	case k.status.Looked.IsZero():
		l.State, l.Says = checkWaiting, "it runs, and has not looked yet"
	case k.renewerSilent():
		l.State, l.Says = checkWrong, "it runs, and has written nothing since "+plan.Time(k.status.Looked.Time)
		l.Next = fmt.Sprintf("'farcast redeploy %s' starts it anew", k.meta.Name)
	default:
		l.Says = "it runs, and looked last at " + plan.Time(k.status.Looked.Time)
	}
	return l
}

func (k *publicCheck) renewerSilent() bool {
	return k.now.Sub(k.status.Looked.Time) > renewerSilent
}

// toRevoke says what is still good and should not be.
func (k *publicCheck) toRevoke() []string {
	if k.statusErr != nil {
		return nil
	}
	var out []string
	n := 0
	for _, h := range k.status.Hostnames {
		n += h.ToRevoke
	}
	for _, a := range k.status.Applications {
		for _, c := range a.Closed {
			n += c.ToRevoke
		}
		if a.StillGood > 0 {
			out = append(out, fmt.Sprintf("%s for closed hostnames of %s/%s valid until %s at the latest.",
				plural(a.StillGood, "certificate", "certificates"), a.Namespace, a.Application, plan.Time(a.GoodUntil.Time)))
		}
	}
	if n > 0 {
		out = append(out, fmt.Sprintf("%s from before the last rekey still to be revoked. The renewer goes on by itself.", plural(n, "certificate", "certificates")))
	}
	return out
}

// hostname looks at one public hostname.
func (k *publicCheck) hostname(ctx context.Context, r routes.Route) checkedHostname {
	h := checkedHostname{Hostname: r.Hostname}
	at := appAt{r.Paths[0].Namespace, r.Paths[0].Application}
	h.Application = at.String()

	records := k.records(ctx, r.Hostname)
	certificate := k.certificate(r.Hostname)
	answer := k.answer(ctx, r.Hostname, at)
	h.Checks = slices.Concat(records, []checkLine{certificate, k.application(ctx, at), answer})

	if notRight(answer) && answer.Next == "" && !notRight(k.publicSide()) && !slices.ContainsFunc(k.partLines(), notRight) && !slices.ContainsFunc(h.Checks[:len(h.Checks)-1], notRight) {
		// Everything is there and nobody gets in: the first thing that a closing
		// takes away is the way to the application.
		h.Checks[len(h.Checks)-1].Next = fmt.Sprintf(msgCheckStoppedRm, k.meta.Name, r.Hostname)
	}
	real := !k.authorityOK || k.authority.Browsers
	h.Serves = real && !notRight(answer) && !slices.ContainsFunc(records, func(l checkLine) bool {
		return notRight(l) && (l.What == "a_record" || l.What == "aaaa_record")
	})
	if h.Next = nextStep(h.Checks); h.Next == "" && !real {
		h.Next = fmt.Sprintf(msgCheckTestSide, k.meta.Name)
	}
	return h
}

// nextStep is what the operator does first: about something that is wrong, and
// else about something that waits.
func nextStep(lines []checkLine) string {
	for _, state := range []string{checkWrong, checkWaiting} {
		for _, l := range lines {
			if l.State == state && l.Next != "" {
				return l.Next
			}
		}
	}
	return ""
}

const (
	msgCheckSetDNS    = "Set the DNS records that are shown as wrong, at your DNS provider"
	msgCheckNoDNS     = "it could not be looked up from this machine"
	msgCheckNoAccount = "the account in the route record is at no certificate authority that this farcast knows"
)

// records asks DNS about a hostname, from this machine.
func (k *publicCheck) records(ctx context.Context, hostname string) []checkLine {
	ctx, stop := context.WithTimeout(ctx, dnsWait)
	defer stop()
	want := recordsFor(hostname, k.record.Address, k.authority, k.record.ACMEAccount)
	line := func(what string, state, says string, i int) checkLine {
		l := checkLine{What: what, State: state, Says: says}
		if state == checkWrong {
			l.Next, l.Record = msgCheckSetDNS, &dnsRecord{Name: want[i].Name, Record: want[i].Record, Value: want[i].Value}
		}
		return l
	}
	if k.dns == nil {
		return []checkLine{line("a_record", checkUnknown, msgCheckNoDNS, 0), line("caa_record", checkUnknown, msgCheckNoDNS, 1), line("txt_record", checkUnknown, msgCheckNoDNS, 2)}
	}
	var out []checkLine
	found, err := k.dns.Addresses(ctx, hostname)
	four, six, ours := split(found, k.record.Address)
	switch {
	case err != nil:
		out = append(out, line("a_record", checkUnknown, msgCheckNoDNS, 0))
	case !ours && len(four) == 0:
		out = append(out, line("a_record", checkWrong, "there is none", 0))
	case !ours:
		out = append(out, line("a_record", checkWrong, "it leads to "+strings.Join(four, ", "), 0))
	case len(four) > 0:
		out = append(out, line("a_record", checkWrong, "there is a second one that leads to "+strings.Join(four, ", ")+", and some visitors come out there", 0))
	default:
		out = append(out, line("a_record", checkRight, "it leads to "+k.record.Address, 0))
	}
	if len(six) > 0 {
		out = append(out, checkLine{What: "aaaa_record", State: checkWrong, Says: "there is one that leads to " + strings.Join(six, ", ") + ". Visitors with IPv6 come out there and not here",
			Next: "Remove the AAAA record at your DNS provider"})
	}
	if !k.authorityOK {
		return append(out, line("caa_record", checkUnknown, msgCheckNoAccount, 1), line("txt_record", checkUnknown, msgCheckNoAccount, 2))
	}

	if caa, err := k.dns.CAA(ctx, hostname); err != nil {
		out = append(out, line("caa_record", checkUnknown, msgCheckNoDNS, 1))
	} else {
		state := dnsrecords.CheckCAA(caa.Records, k.authority.Issuer, k.record.ACMEAccount)
		says, where := caaWords[state], checkWrong
		if state == dnsrecords.Right {
			where = checkRight
		}
		if len(caa.Records) > 0 && !strings.EqualFold(caa.At, hostname) {
			says += " (it stands at " + terminalText(caa.At) + ")"
		}
		out = append(out, line("caa_record", where, says, 1))
	}
	if txt, err := k.dns.TXT(ctx, dnsrecords.TXTName(hostname)); err != nil {
		out = append(out, line("txt_record", checkUnknown, msgCheckNoDNS, 2))
	} else {
		state, wildcard := dnsrecords.CheckTXT(txt, k.authority.Issuer, k.record.ACMEAccount, k.now)
		says, where := txtWords[state], checkWrong
		if state == dnsrecords.Right {
			where = checkRight
		}
		if wildcard {
			says += ". A second one has policy=wildcard. Nothing needs it, and whoever steals the account's key could use it for every name below this one, so take it away"
		}
		out = append(out, line("txt_record", where, says, 2))
	}
	return out
}

// split sorts addresses: the others of IPv4, those of IPv6, and whether ours is
// among them.
func split(found []netip.Addr, address string) (four, six []string, ours bool) {
	for _, a := range found {
		switch {
		case a.Is6():
			six = append(six, a.String())
		case a.String() == address:
			ours = true
		default:
			four = append(four, a.String())
		}
	}
	return four, six, ours
}

var caaWords = map[dnsrecords.State]string{
	dnsrecords.Right:          "it allows this instance's account alone",
	dnsrecords.Missing:        "there is none, so every authority may make a certificate for the name. The visitors' entrance opens it only with this record",
	dnsrecords.OtherAuthority: "it lets another authority make certificates too",
	dnsrecords.OtherAccount:   "it names another account at the authority, or none",
	dnsrecords.Unreadable:     "it is damaged, or has a condition that this farcast does not know",
}

var txtWords = map[dnsrecords.State]string{
	dnsrecords.Right:        "it names this instance's account",
	dnsrecords.Missing:      "there is none for this authority, so it makes no certificate",
	dnsrecords.OtherAccount: "it names another account",
	dnsrecords.Wildcard:     "it covers every name below this one too, which nothing needs",
	dnsrecords.Expired:      "it has an end, and that has passed",
	dnsrecords.Unreadable:   "it is damaged",
}

// certificate is what the renewer says about a hostname.
func (k *publicCheck) certificate(hostname string) checkLine {
	l := checkLine{What: "certificate", State: checkUnknown}
	if k.statusErr != nil {
		l.Says = k.statusErr.Error()
		return l
	}
	h, known := k.status.Of(hostname)
	good := known && k.now.Before(h.Ends.Time)
	switch {
	case !known || h.State == certstatus.WasClosed:
		l.State, l.Says = checkWaiting, "the certificate renewer has not seen this hostname yet"
		if slices.ContainsFunc(k.partLines(), func(l checkLine) bool { return l.What == "certificate_renewer" && l.State == checkWrong }) {
			l.State, l.Says = checkUnknown, "the certificate renewer has not seen this hostname, and it does not work now"
		}
		return l
	case good:
		l.State, l.Says = checkRight, "good until "+plan.Time(h.Ends.Time)
	case !h.Ends.IsZero():
		l.State, l.Says = checkWrong, "it ended at "+plan.Time(h.Ends.Time)
	case k.renewerSilent():
		l.Says = "the certificate renewer has written nothing since " + plan.Time(k.status.Looked.Time)
		return l
	default:
		l.State, l.Says = checkWaiting, "there is none yet"
	}
	stuck := h.State == certstatus.WaitingToRetry && h.Problem == certstatus.NoWrite
	if good && h.Rekey < k.record.Rekey {
		l.State = checkWaiting
		switch l.Says += ", from before the last rekey"; {
		case stuck:
			l.Says += ". It stays in use, and nobody revokes it, for as long as the renewer cannot write"
		case h.Closes.IsZero():
			l.Says += ". The renewer replaces it"
		default:
			l.Says += ". The renewer replaces it, and takes it away at " + plan.Time(h.Closes.Time) + " also when there is no new one by then"
		}
	}
	switch h.State {
	case certstatus.Good:
		if good && h.CAA != "" && h.CAA != dnsrecords.Right {
			l.State = checkWaiting
			l.Says += ". The visitors' entrance opens the hostname only while the CAA record is right, and inside the instance it is not, or not yet: " + k.renewerSees(h)
		}
		return l
	case certstatus.WaitingForDNS:
		l.State = checkWaiting
		if !good && !h.Ends.IsZero() {
			l.State = checkWrong
		}
		l.Says += ". The renewer waits for DNS: " + k.renewerSees(h)
		l.Next = cmp.Or(l.Next, "When DNS is right, the renewer orders the certificate by itself some minutes later")
	case certstatus.Settling:
		l.Says += ". Both DNS records are right since " + plan.Time(h.Right.Time) + ", and the renewer gives the authority some minutes to see them too"
	case certstatus.WaitingForTurn:
		l.Says += ". The renewer orders for other hostnames first"
	case certstatus.Ordering:
		l.Says += ". The renewer is ordering one"
	case certstatus.WaitingToRetry:
		p := problemWords[h.Problem]
		l.State, l.Says, l.Next = checkWrong, l.Says+". The last try failed: "+p.says, strings.ReplaceAll(p.next, "%s", k.meta.Name)
		if stuck {
			l.Next = "If it stays so: " + cannotWrite(k.record, hostname)
		}
	}
	if !h.Next.IsZero() && h.Next.After(k.now) {
		l.Says += ". It goes on at " + plan.Time(h.Next.Time)
	}
	return l
}

// renewerSees is what DNS shows inside the instance. It can differ from what
// this machine sees.
func (k *publicCheck) renewerSees(h certstatus.Hostname) string {
	word := func(s dnsrecords.State) string {
		return strings.ReplaceAll(string(cmp.Or(s, "no answer")), "_", " ")
	}
	return "it sees " + word(h.CAA) + " for the CAA record, and " + word(h.TXT) + " for the TXT record"
}

// problemWords is the renewer's closed list of problems in the operator's words.
var problemWords = map[certstatus.Problem]struct{ says, next string }{
	certstatus.NoWay:          {"the certificate authority cannot be reached. FatLine does not let the renewer through yet, or the authority is down", "The renewer tries again by itself. If a 'farcast publish rekey %s --account' was stopped, run it again: it finishes its work"},
	certstatus.NoMethod:       {"the authority does not offer to check this hostname by its standing TXT record", "The authority may have changed how it checks. Look for a newer farcast"},
	certstatus.Refused:        {"the authority looked, and says that this account may not have a certificate for the hostname", "When both records are right here, the authority may still see an older answer for some hours. If it stays so for a day, it may want another form of the TXT record, which only a newer farcast knows"},
	certstatus.TheirDNS:       {"the authority got no answer from the DNS servers of the hostname", "If it stays so, ask your DNS provider"},
	certstatus.Account:        {"the authority does not accept this instance's account or its key", "'farcast publish rekey %s --account' makes a new account. All DNS records change with it"},
	certstatus.Agreement:      {"the authority has a new agreement, and a human has to accept it", "'farcast publish rekey %s --account' shows it and makes a new account. All DNS records change with it"},
	certstatus.NoKey:          {"the renewer does not have the key of the account that the route record names. Kubernetes brings it a minute or two after farcast has written it", "If it stays so, 'farcast publish rekey %s --account' makes a new account. All DNS records change with it"},
	certstatus.TooMany:        {"the authority says that there were too many orders", ""},
	certstatus.OwnLimit:       {"the renewer has used up the orders that it allows itself in a day", ""},
	certstatus.TooSlow:        {"the authority did not finish in time", ""},
	certstatus.BadCertificate: {"what the authority sent is not a certificate that a browser accepts for this hostname", "If it stays so, look for a newer farcast"},
	certstatus.NoWrite:        {"the certificate could not be written into the cluster, so nothing is ordered", ""},
	certstatus.Other:          {"something else went wrong", "If it stays so, 'farcast redeploy %s' starts the renewer anew"},
}

// application is what a hostname leads to.
func (k *publicCheck) application(ctx context.Context, at appAt) checkLine {
	l := checkLine{What: "application", State: checkWrong}
	in := k.apps[at.namespace]
	if in.err != nil {
		l.State, l.Says = checkUnknown, "it could not be read: "+planRead(kube.Reader, in.err, k.meta).Error()
		return l
	}
	w, there := in.running[at.app]
	run := "'farcast run' with its repository deploys it again"
	switch {
	case !there:
		l.Says, l.Next = "it is not there", run
	case !slices.ContainsFunc(w.Containers, func(c cluster.WorkloadContainer) bool { return c.Name == translate.DoorContainer }):
		l.Says, l.Next = "it runs without the app's door, so no visitor comes in", run
	case w.Desired == 0:
		l.Says, l.Next = "it is stopped", run
	case w.Ready == 0:
		l.Says = "no copy is ready"
		if why, found, err := k.rd.WhyNotReady(ctx, at.namespace, at.app); err == nil && found {
			l.Says += notReadyText(why)
		}
		l.Next = fmt.Sprintf("'farcast logs %s %s --namespace %s' shows what it writes", k.meta.Name, at.app, at.namespace)
	default:
		l.State, l.Says = checkRight, fmt.Sprintf("%d of %d copies ready, with the app's door", w.Ready, w.Desired)
	}
	return l
}

// notReadyText is why a Pod with an app's door is not ready, as the end of a
// sentence.
func notReadyText(why cluster.NotReady) string {
	switch {
	case why.DoorAlone && why.AppLast != "":
		return fmt.Sprintf(": the application ends again and again (%s)", why.AppLast)
	case why.DoorAlone:
		return fmt.Sprintf(": the application does not answer on port %d", applicationPort)
	case why.Container != "" && why.Reason != "":
		return fmt.Sprintf(": the container %s waits (%s)", terminalText(why.Container), why.Reason)
	case why.Reason != "":
		return ": its Pod waits (" + why.Reason + ")"
	}
	return ""
}

// answer visits a hostname at the instance's address.
func (k *publicCheck) answer(ctx context.Context, hostname string, at appAt) checkLine {
	l := checkLine{What: "answer", State: checkWrong}
	serial := ""
	if k.statusErr == nil && k.authorityOK && !k.authority.Browsers {
		status, _ := k.status.Of(hostname)
		serial = status.Serial
	}
	v := k.visit(ctx, hostname, k.record.Address, serial)
	switch {
	case v.stage == visitNobody:
		l.Says = "nobody answers at " + k.record.Address
	case v.stage == visitEnded:
		l.Says = "the connection ends before a certificate comes"
	case v.stage == visitUntrusted:
		l.Says = "a certificate comes that no browser accepts for this hostname"
	case v.stage == visitSilent:
		l.Says = "the certificate is good, and no answer comes after it"
	case v.status == 421:
		l.Says = "the app's door does not have this hostname, or not yet"
	case v.status >= 500:
		l.Says = fmt.Sprintf("the application answers with an error (%d)", v.status)
		if v.status == http.StatusServiceUnavailable {
			l.Says = "the site says that it is not available (503). The application does not answer, or says so itself"
		}
		l.Next = fmt.Sprintf(msgCheckLogs, k.meta.Name, at.app, at.namespace)
	case serial != "":
		l.State, l.Says = checkRight, fmt.Sprintf("the site answers (%d), with a certificate from the test side, which no browser accepts", v.status)
	default:
		l.State, l.Says = checkRight, fmt.Sprintf("the site answers (%d), with a certificate until %s", v.status, plan.Time(v.ends))
	}
	return l
}

// ---------------------------------------------------------------- the address

// addressReturn is a reserved address that nothing uses, and the block that
// gives it back.
type addressReturn struct {
	AddressName string `json:"address_name"`
	Address     string `json:"address,omitempty"`
	// LeadHere are the names whose A record still leads to it. There is no block
	// then, because whoever gets the address next would get their visitors.
	LeadHere []string `json:"lead_here"`
	// NotLookedUp are those that this machine could not look up. The block looks
	// for itself.
	NotLookedUp []string `json:"not_looked_up"`
	Block       string   `json:"block,omitempty"`
	SHA256      string   `json:"sha256,omitempty"`

	project    string
	namesKnown bool
	problem    string
}

// giveBack finds the addresses that nothing uses: the instance's own while
// nothing is public, and every other that this machine showed a block for.
func (k *publicCheck) giveBack(ctx context.Context) []addressReturn {
	out := []addressReturn{}
	w := k.parts[deploy.Entrance]
	if d := k.record; d.AddressName != "" && !k.opened() && k.partsErr == nil && w.Desired == 0 && !k.balanced() {
		a, names := addressReturn{AddressName: d.AddressName, Address: d.Address, namesKnown: len(d.Former) > 0}, d.Former
		// This machine may have reserved it anew since the last site closed. Then
		// it has another number, or one that nobody has said yet.
		if known, here := k.meta.Public.Of(d.AddressName); here && (known.Line || known.Address == "") {
			a.Address = known.Address
		}
		if a.Address == "" {
			a.namesKnown, names = false, nil
		}
		k.lookWhoLeads(ctx, &a, names)
		out = append(out, k.withBlock(a, names))
	}
	if k.meta.Public == nil {
		return out
	}
	for _, a := range k.meta.Public.Addresses {
		if a.Name != k.record.AddressName {
			out = append(out, k.withBlock(addressReturn{AddressName: a.Name, Address: a.Address}, nil))
		}
	}
	return out
}

func (k *publicCheck) lookWhoLeads(ctx context.Context, a *addressReturn, names []string) {
	ctx, stop := context.WithTimeout(ctx, dnsWait)
	defer stop()
	type look struct {
		ours bool
		err  error
	}
	looks := make([]look, len(names))
	atOnce(len(names), func(i int) {
		if k.dns == nil {
			looks[i].err = errors.New(msgCheckNoDNS)
			return
		}
		found, err := k.dns.Addresses(ctx, names[i])
		_, _, ours := split(found, a.Address)
		looks[i] = look{ours, err}
	})
	for i, l := range looks {
		switch {
		case l.err != nil:
			a.NotLookedUp = append(a.NotLookedUp, names[i])
		case l.ours:
			a.LeadHere = append(a.LeadHere, names[i])
		}
	}
}

func (k *publicCheck) withBlock(a addressReturn, names []string) addressReturn {
	a.project = k.meta.Project
	a.LeadHere, a.NotLookedUp = append([]string{}, a.LeadHere...), append([]string{}, a.NotLookedUp...)
	if len(a.LeadHere) > 0 {
		return a
	}
	block, err := setupblock.ReturnAddress(setupblock.Instance{Project: k.meta.Project},
		setupblock.PublicAddress{Name: a.AddressName, Region: k.meta.Region, Address: a.Address}, names, a.namesKnown)
	if err != nil {
		// setupblock's own words name its fields, which nobody outside knows.
		a.problem = "the block cannot be made, because this machine's record of the instance does not hold its project and its region"
		return a
	}
	a.Block, a.SHA256 = block.Text, block.SHA256
	return a
}

// ---------------------------------------------------------------- the answer

// publishCheckResult is one look at everything public.
type publishCheckResult struct {
	Instance  string `json:"instance"`
	CheckedAt string `json:"checked_at"`
	// Well says that everything here is right, so a script need not read the
	// rest: nothing is wrong, waits or is unknown, and every hostname serves.
	Well bool `json:"well"`
	// Ever says that something is or was public here.
	Ever        bool   `json:"ever_published"`
	Address     string `json:"address"`
	AddressName string `json:"address_name"`
	Authority   string `json:"authority"`
	// Checks are about what all hostnames share.
	Checks    []checkLine       `json:"checks"`
	Hostnames []checkedHostname `json:"hostnames"`
	Notes     []string          `json:"notes"`
	// GiveBack are the reserved addresses that nothing uses.
	GiveBack []addressReturn `json:"give_back"`
}

const (
	msgCheckHead    = "The public side of instance %q, looked at from this machine at %s."
	msgCheckNever   = "Nothing was ever public on instance %q."
	msgCheckNothing = "Nothing is public on the instance now."
	msgCheckReturn  = "The reserved address %s in project %s costs " + addressCost + ", and nothing uses it. To give it back, paste the block below into Cloud Shell as a project Owner (sha256 %s)."
	msgCheckAgain   = "If it was given back already, there is nothing to do. After the paste, the next 'farcast publish add' begins with --setup-only again."
	msgCheckKeep    = "The reserved address %s costs " + addressCost + ", and nothing uses it. It cannot be given back yet: these names still lead to it, and whoever gets it next would get their visitors: %s. Remove their A records first, and then run this command again."
	msgCheckNoBlock = "The reserved address %s costs money, and %s."
	msgCheckNotLook = "This machine could not look up %s. The block looks again itself, and stops if one of them still leads there."
)

var checkMarks = map[string]string{checkRight: "✓", checkWrong: "✗", checkWaiting: "…", checkUnknown: "?"}

var checkNames = map[string]string{
	"route_record": "route record", "public_side": "public side", "visitors_entrance": "visitors' entrance", "certificate_renewer": "certificate renewer",
	"a_record": "A record", "aaaa_record": "AAAA record", "caa_record": "CAA record", "txt_record": "TXT record",
	"certificate": "certificate", "application": "application", "answer": "a visit",
}

func (r publishCheckResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	line := func(format string, a ...any) { fprintf(b, format+"\n", a...) }
	line(msgCheckHead, r.Instance, r.CheckedAt)
	for _, l := range r.Checks {
		l.print(b, "", true)
	}
	for _, h := range r.Hostnames {
		line("")
		line("https://%s leads to %s", h.Hostname, h.Application)
		for _, l := range h.Checks {
			l.print(b, "  ", false)
		}
		if h.Next != "" {
			line("  Next: %s.", h.Next)
		}
	}
	if len(r.Hostnames) == 0 && !slices.ContainsFunc(r.Checks, func(l checkLine) bool { return l.What == "route_record" }) {
		if r.Ever {
			line(msgCheckNothing)
		} else {
			line(msgCheckNever, r.Instance)
		}
	}
	if len(r.Notes) > 0 {
		line("")
	}
	for _, n := range r.Notes {
		line("%s", n)
	}
	for _, a := range r.GiveBack {
		line("")
		a.print(b)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func (l checkLine) print(b *strings.Builder, indent string, next bool) {
	fprintf(b, "%s%s %s: %s.\n", indent, checkMarks[l.State], checkNames[l.What], l.Says)
	if l.Record != nil {
		fprintf(b, "%s    It has to be: %s %s %s\n", indent, l.Record.Name, l.Record.Record, l.Record.Value)
	}
	if next && l.Next != "" {
		fprintf(b, "%s    Next: %s.\n", indent, l.Next)
	}
}

// print begins the block at column 0, as every block that a human pastes.
func (a addressReturn) print(b *strings.Builder) {
	name := a.AddressName
	if a.Address != "" {
		name = a.Address + " (" + a.AddressName + ")"
	}
	switch {
	case len(a.LeadHere) > 0:
		fprintf(b, msgCheckKeep+"\n", name, strings.Join(a.LeadHere, ", "))
	case a.Block == "":
		fprintf(b, msgCheckNoBlock+"\n", name, a.problem)
	default:
		fprintf(b, msgCheckReturn+"\n"+msgCheckAgain+"\n", name, a.project, a.SHA256)
		if len(a.NotLookedUp) > 0 {
			fprintf(b, msgCheckNotLook+"\n", strings.Join(a.NotLookedUp, ", "))
		}
		b.WriteString("\n" + a.Block)
	}
}
