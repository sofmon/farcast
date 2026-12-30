package cli

import (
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
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/planck/translate"
)

// publishCheckCommand says how everything public stands: what the instance says,
// what DNS says, and what a visitor gets (docs/design/concourse-publish-design.md,
// "check"). It changes nothing.
type publishCheckCommand struct {
	newReader func(clusterRef) (publicReader, error)                              // default: publishReaderDefault
	dns       func() (publicDNS, error)                                           // default: publicDNSDefault
	visit     func(ctx context.Context, hostname, address, serial string) visited // default: visitDefault
	now       func() time.Time                                                    // default: time.Now
	carried   carriedComponents                                                   // default: packageCarried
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

// visitsAtOnce is how many hostnames are looked at together.
const visitsAtOnce = 8

const (
	msgPublishCheckUsage = "publish check takes one instance, like 'farcast publish check <instance>'"

	// msgCheckNeedsReader is the instance, its reader's state, and what to do.
	msgCheckNeedsReader = "publish check reads the instance's cluster as its reader, and instance %q's reader is %s: %s"

	msgCheckForeign = "This machine did not write the instance's route record as it is now: the address there is %s, and the account at the certificate authority is %s. " +
		"Compare both with the machine that wrote them before you change DNS."
	msgCheckStoppedRm = "If you began to close it, run 'farcast publish rm %s https://%s' again. If it is to stay open, do the same, and then open it with 'farcast publish add'"
	msgCheckHeld      = "This instance may still have a reserved address that costs money. Nobody could see whether something uses it, so no block is shown that gives it back."
	msgCheckLogs      = "'farcast logs %s %s --namespace %s' shows what the application writes"
	msgCheckDiffers   = "Not every part runs the image that this farcast carries. These do not: %s. Nothing here says which of the two is newer. 'farcast redeploy %s' brings the ones of this farcast, with --embedded when another version of farcast put these there."
	msgCheckTestSide  = "These certificates are for tests. 'farcast publish rekey %s --account --authority google' gets those that browsers accept"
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
	if c.carried == nil {
		c.carried = packageCarried{}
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
	k := &publicCheck{rd: rd, visit: c.visit, carried: c.carried}
	if dns, err := c.dns(); err == nil {
		k.dns = dns
	}
	if err := k.read(ctx, meta, c.now()); err != nil {
		return err
	}
	r := k.result(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := env.Printer.Print(r); err != nil {
		return err
	}
	return k.damaged
}

// publicCheck is the look that every command takes, and what this one alone
// looks at besides.
type publicCheck struct {
	publicLook

	rd      publicReader
	dns     publicDNS // nil when this machine has nobody to ask
	visit   func(ctx context.Context, hostname, address, serial string) visited
	carried carriedComponents

	authority   authority.Authority
	authorityOK bool

	apps map[string]namespaceLook
}

// namespaceLook is what runs in one namespace.
type namespaceLook struct {
	running map[string]cluster.Workload
	err     error
}

// read reads the cluster. The route record has to be read.
func (k *publicCheck) read(ctx context.Context, meta *config.InstanceMetadata, now time.Time) error {
	if _, err := k.rd.NamespaceUID(ctx, routes.Namespace); err != nil {
		return planRead(kube.Reader, fmt.Errorf("read the instance's cluster: %w", err), meta)
	}
	k.publicLook = lookAtPublic(ctx, k.rd, kube.Reader, meta, now)
	switch {
	case k.recordErr != nil:
		return planRead(kube.Reader, k.recordErr, meta)
	case k.record == nil:
		return nil
	}
	if a, err := authority.ByAccount(k.record.ACMEAccount); err == nil {
		k.authority, k.authorityOK = a, true
	}
	k.apps = map[string]namespaceLook{}
	for _, r := range k.record.Routes {
		for _, p := range r.Paths {
			if _, read := k.apps[p.Namespace]; !read {
				running, err := deploymentsIn(ctx, k.rd, p.Namespace)
				k.apps[p.Namespace] = namespaceLook{running, err}
			}
		}
	}
	return ctx.Err()
}

func (k *publicCheck) result(ctx context.Context) publishCheckResult {
	r := publishCheckResult{Instance: k.meta.Name, CheckedAt: plan.Time(k.now), Checks: []checkLine{}, Hostnames: []checkedHostname{}, Notes: []string{}, GiveBack: []addressReturn{}}
	if k.damaged == nil {
		r.Ever = k.record.EverPublished()
		r.Address, r.AddressName = k.record.Address, k.record.AddressName
		if k.authorityOK {
			r.Authority = k.authority.Name
		}
	}
	if l, there := k.recordLine(); there {
		r.Checks = append(r.Checks, l)
	}
	if k.stands() != publicNever {
		r.Checks = append(r.Checks, k.lines()...)
	}
	if p := k.seen(); p != nil {
		for _, s := range p.Problems {
			r.Notes = append(r.Notes, "TechnoCore says: "+terminalText(s))
		}
	}
	if k.damaged != nil {
		return r
	}
	if others := k.differing(); len(others) > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf(msgCheckDiffers, strings.Join(others, ", "), k.meta.Name))
	}
	if line := k.foreign(); line != "" {
		r.Notes = append(r.Notes, line)
	}
	r.Notes = append(r.Notes, k.toRevoke()...)
	r.Hostnames = make([]checkedHostname, len(k.record.Routes))
	atOnce(len(r.Hostnames), func(i int) { r.Hostnames[i] = k.hostname(ctx, k.record.Routes[i]) })
	r.GiveBack = k.giveBack(ctx)
	if held := heldAddresses(k.record, k.meta.Public); len(held) > 0 && (k.stands() == publicNotRead || !k.opened() && k.partsErr != nil && held[0].recorded) {
		r.Notes = append(r.Notes, msgCheckHeld)
	}
	r.Well = !slices.ContainsFunc(r.Checks, notRight) &&
		!slices.ContainsFunc(r.Hostnames, func(h checkedHostname) bool { return !h.Serves || slices.ContainsFunc(h.Checks, notRight) })
	return r
}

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

// differing are the public parts that do not run the image which this farcast
// carries, as a sentence names them.
func (k *publicCheck) differing() []string {
	if !k.opened() {
		return nil
	}
	var out []string
	add := func(name string, of components.Component, images ...string) {
		if !slices.Contains(out, name) && slices.ContainsFunc(images, func(image string) bool { return differs(k.carried, k.meta, of, image) }) {
			out = append(out, name)
		}
	}
	add("the visitors' entrance", components.ConcourseEntrance, k.parts[deploy.Entrance].Images...)
	add("the certificate renewer", components.ConcourseRenewer, k.parts[deploy.Renewer].Images...)
	for _, r := range k.record.Routes {
		for _, p := range r.Paths {
			for _, c := range k.apps[p.Namespace].running[p.Application].Containers {
				if c.Name == translate.DoorContainer {
					add("the app's door of "+appAt{p.Namespace, p.Application}.String(), components.ConcourseDoor, c.Image)
				}
			}
		}
	}
	return out
}

// foreign is what the record names and this machine did not write.
func (k *publicCheck) foreign() string {
	d := k.record
	if !strangeRecord(d, k.meta.Public, k.meta.Public.AccountHere()) {
		return ""
	}
	return fmt.Sprintf(msgCheckForeign, d.Address, terminalText(d.ACMEAccount))
}

// toRevoke says what is still good and should not be.
func (k *publicCheck) toRevoke() []string {
	if k.statusErr != nil {
		return nil
	}
	var out []string
	n, goesOn := 0, !k.statusOld() && k.parts[deploy.Renewer].Desired > 0
	for _, h := range k.status.Hostnames {
		n += h.ToRevoke
		goesOn = goesOn && h.Problem != certstatus.NoWrite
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
		line := fmt.Sprintf("%s from before the last rekey still to be revoked.", plural(n, "certificate", "certificates"))
		if goesOn {
			line += " The renewer goes on by itself."
		}
		out = append(out, line)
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
	application := k.application(ctx, at)
	answer := k.answer(ctx, r.Hostname, at)
	h.Checks = slices.Concat(records, []checkLine{certificate, application, answer})

	// A certificate that is only renewed late lets visitors in all the same.
	others := slices.Concat(k.lines(), records, []checkLine{k.certificateLine(r.Hostname), application})
	if notRight(answer) && answer.Next == "" && !slices.ContainsFunc(others, notRight) {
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

	project string
	problem string
}

// giveBack finds the addresses that nothing uses: the instance's own while
// nothing is public, and every other that this machine showed a block for.
func (k *publicCheck) giveBack(ctx context.Context) []addressReturn {
	out := []addressReturn{}
	if k.stands() == publicNotRead {
		return out // nobody knows whether something uses them
	}
	inUse := k.opened() || k.partsErr != nil || k.parts[deploy.Entrance].Desired > 0 || k.balanced()
	for _, held := range heldAddresses(k.record, k.meta.Public) {
		if held.recorded && inUse {
			continue
		}
		a := addressReturn{AddressName: held.name, Address: held.address, project: k.meta.Project}
		k.lookWhoLeads(ctx, &a, held.names)
		out = append(out, a.withBlock(k.meta, held))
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

func (a addressReturn) withBlock(meta *config.InstanceMetadata, held heldAddress) addressReturn {
	a.LeadHere, a.NotLookedUp = append([]string{}, a.LeadHere...), append([]string{}, a.NotLookedUp...)
	if len(a.LeadHere) > 0 {
		return a
	}
	block, err := setupblock.ReturnAddress(setupblock.Instance{Project: meta.Project},
		setupblock.PublicAddress{Name: held.name, Region: meta.Region, Address: held.address}, held.names, held.namesKnown)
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
	fprintf(b, "%s%s %s: %s.\n", indent, checkMarks[l.State], checkNames[l.What], strings.TrimSuffix(l.Says, "."))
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
