package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/pricing"
)

// The plan of 'farcast publish add', its question, and every document that it
// writes (docs/design/concourse-publish-design.md, "The plan and the question").

// opening is what one 'publish add' writes. The plan renders it with fixed keys
// (planKeys) and the command with the ones that it made, so that both say the
// same but for the keys, the account's address and the day.
type opening struct {
	request  addRequest
	decision addDecision
	record   *routes.Document // as it was read
	version  string

	// Of a first site.
	address, addressName string
	since                time.Time
	entranceImage        string
	renewerImage         string
	newLease             bool // no entrance runs, so its keys are made new

	doorImage string
	keys      publishKeys
	credible  string // the renewer's credential for FatLine
}

func (o opening) at() appAt { return appAt{o.request.namespace, o.request.app} }

// part is the deployment that the application belongs to.
func (o opening) part() string { return o.decision.workload.state.PartOf }

// announcement is the first record that the command writes. The hostname is in the
// list of the former ones there: its DNS record may lead here from now on.
func (o opening) announcement() (*routes.Document, error) {
	var changes []routes.Change
	if o.decision.first {
		changes = append(changes,
			routes.Prepare(routes.Shared{
				DoorImage: o.doorImage, Address: o.address, AddressName: o.addressName,
				ACMEAccount: o.keys.account.Address, EntranceKey: o.keys.linePublic,
			}, o.since),
			routes.SetBudget(o.decision.budgetCents, o.decision.mbps))
	}
	return o.record.Next(append(changes, routes.Announce(o.request.hostname))...)
}

// path is where the hostname leads.
func (o opening) path() routes.Path {
	key := o.keys.doorPublic
	if to := pathsTo(o.record, o.at()); len(to) > 0 {
		key = to[0].DoorKey
	}
	return routes.Path{Path: "/", Namespace: o.request.namespace, Application: o.request.app,
		Origin: o.decision.workload.state.Origin, DoorKey: key, Kind: routes.KindPages}
}

// rules are the rules of the app's door: every hostname that the record leads to
// the application, and this one. now are the ones that are there, nil for none.
// A 'publish rekey' that is not finished has two of the entrance's keys in them,
// and both stay.
func (o opening) rules(record *routes.Document, now *doorrules.Rules) *doorrules.Rules {
	next := &doorrules.Rules{Version: doorrules.Version, EntranceKeys: []string{record.EntranceKey},
		Hostnames: []doorrules.Hostname{{Hostname: o.request.hostname, Kind: routes.KindPages}}}
	if now != nil && slices.Contains(now.EntranceKeys, record.EntranceKey) {
		next.EntranceKeys = slices.Clone(now.EntranceKeys)
	}
	for _, r := range record.Routes {
		for _, to := range r.Paths {
			if (appAt{to.Namespace, to.Application}) == o.at() && r.Hostname != o.request.hostname {
				next.Hostnames = append(next.Hostnames, doorrules.Hostname{Hostname: r.Hostname, Kind: to.Kind})
			}
		}
	}
	return next
}

// withDoor is the application with the app's door in its Pod, at the size that
// farcast gives every application and with one copy.
func (o opening) withDoor(record *routes.Document) ([]byte, error) {
	at := o.at()
	w, err := liveWorkload(at.namespace, at.app, o.decision.workload.state)
	if err != nil {
		return nil, err
	}
	one := 1
	w.CPUMilli, w.MemMiB, w.Replicas = 0, 0, &one
	w.Door = &translate.Door{Image: record.DoorImage, Replaced: record.Replaced}
	return translate.RenderWorkload(w)
}

func (o opening) admits() ([]byte, error) {
	return entrancePolicy(o.at(), o.decision.workload.state, o.decision.workload.state.Origin, false)
}

func (o opening) renewer(record *routes.Document) ([]byte, error) {
	return deploy.RenderRenewer(deploy.RenewerConfig{Image: o.renewerImage, Copies: 1, Replaced: record.Replaced})
}

func (o opening) entrance(record *routes.Document) ([]byte, error) {
	return deploy.RenderEntrance(deploy.EntranceConfig{Image: o.entranceImage, Copies: 1, Replaced: record.Replaced,
		Address: record.Address, AddressName: record.AddressName})
}

// withRenewer puts the certificate renewer into FatLine's policy, in the place of
// an entry that is there: its credential cannot be read back.
func withRenewer(doc *policy.Document, credential string, to authority.Authority) *policy.Document {
	next := &policy.Document{Version: doc.Version, Apps: slices.Clone(doc.Apps)}
	dropRenewer(next)
	next.Apps = append(next.Apps, policy.App{
		Name: deploy.Renewer, Namespace: routes.Namespace, CredentialSHA256: policy.HashCredential(credential),
		External: []parser.External{{Host: to.Host, Reason: "get and renew the certificates of public hostnames"}},
	})
	return next
}

// ---------------------------------------------------------------- the images

// publicImages are the images of the public parts. An instance whose first site
// is open has its door's image in the route record, and nothing is decided.
type publicImages struct {
	reg                     *registryAccess
	door, entrance, renewer imageDecision
}

func (i publicImages) all() []imageDecision {
	if i.reg == nil {
		return nil
	}
	return []imageDecision{i.door, i.entrance, i.renewer}
}

// decideImages decides the three images of a first site, as kernel deploy
// decides its one.
func (c *publishAddCommand) decideImages(ctx context.Context, env *Env, meta *config.InstanceMetadata, mode consentMode) (publicImages, error) {
	g, err := planGoogleFor(env.ConfigDir, meta, kube.Reader, planConsent(mode, kube.Reader), resourceRepository)
	if err != nil {
		return publicImages{}, err
	}
	reg, err := c.deployer.planRegistry(ctx, env, meta.Name, meta, g)
	if err != nil {
		return publicImages{}, err
	}
	return c.deployer.decidePublicImages(ctx, env, reg, meta)
}

// decidePublicImages decides the images of Concourse's three programs, by the
// rules and flags of every other image.
func (d *fatlineDeployer) decidePublicImages(ctx context.Context, env *Env, reg *registryAccess, meta *config.InstanceMetadata) (publicImages, error) {
	i := publicImages{reg: reg}
	for _, of := range []struct {
		component components.Component
		to        *imageDecision
	}{{components.ConcourseDoor, &i.door}, {components.ConcourseEntrance, &i.entrance}, {components.ConcourseRenewer, &i.renewer}} {
		var err error
		if *of.to, err = d.of(of.component).decideImage(ctx, env, reg, meta); err != nil {
			return publicImages{}, err
		}
	}
	return i, nil
}

// ---------------------------------------------------------------- the plan

// The sentences of the question. Each is a notice of the plan too, so whoever
// confirms a digest has been told the same.
const (
	msgAddPublic = "Everybody on the internet can then read what %s answers. Whoever finds a flaw in it can get at what it has stored, at its secrets and at %s."
	msgAddCode   = "Whoever can change the repository it comes from can change what visitors see, with the next 'farcast run'."
	msgAddPages  = "It serves pages and nothing else: no login, no form that sends something, no upload and no WebSocket. " +
		"Fonts, video and scripts from another site do not load. A search box and addresses like ?page=2 work."
	msgAddLinks    = "Strangers can send text into the application, in the addresses that they open. One that stores such text can be filled by them."
	msgAddRestarts = "%s restarts once, and goes back to one copy at the standard size. Do not run 'farcast run' for it at the same time."
	msgAddLogs     = "The name %s goes into public lists of certificates and stays there for good."
	// msgBelowToo is what a CAA record does besides (RFC 8659, section 3).
	msgBelowToo = "The CAA record of %s also counts for every name below it that has no CAA record of its own. No other certificate authority can make one for those any more."
	msgAddMoney = "What visitors download may cost %s a month at most, for all sites of the instance together. That is about %s GiB. " +
		"When it is used, everything public closes, and the private applications go on. At most a tenth of it goes in one day, and then everything public is closed until midnight UTC."
	msgAddStanding = "The public side costs about %s a month without a visitor: the visitors' entrance and the certificate renewer. " +
		"Its load balancer costs nothing more as long as the provider counts it with the one of the private tunnel."
	msgAddFlood   = "What strangers send to the address has no such limit. A flood of 1 gigabit a second could cost about $80 a day. Only 'farcast publish rm' ends that."
	msgAddKeys    = "The keys are made new. A key that an earlier publish command left on the instance, and that nothing uses, is deleted first."
	msgAddForeign = "This machine did not write the instance's route record as it is now. The address there is %s (%s), the account at the certificate authority is %s, and open are: %s."

	msgAddNeedsAddress = "the first public site of instance %q needs a public address, and this machine has none for it. " +
		"Run 'farcast publish add … --setup-only' first: it shows the block that reserves one, and takes the line that the block prints"
)

// hosts are the ones that FatLine lets the application reach, as a sentence
// says them.
func hosts(doc *policy.Document, at appAt) string {
	for _, a := range doc.Apps {
		if a.Namespace != at.namespace || a.Name != at.app || len(a.External) == 0 {
			continue
		}
		names := make([]string, len(a.External))
		for i, e := range a.External {
			names[i] = terminalText(e.Host)
		}
		return "the hosts it may reach (" + strings.Join(names, ", ") + ")"
	}
	return "the storage of its own, and at no host outside"
}

// plan is what the command does, rendered with fixed keys.
func (p preparedAdd) plan(meta *config.InstanceMetadata, options []plan.Option, images publicImages) (plan.Bound, error) {
	b := newBound("publish add", meta, "reader", p.side.uid)
	b.Options = options
	if len(p.refused) > 0 {
		for _, err := range p.refused {
			b.Blocked = append(b.Blocked, blockOf(err))
		}
		return b, nil
	}
	o, err := p.opening(meta, images)
	if err != nil {
		return b, err
	}
	if o.keys, err = planKeys(p.decision.authority); err != nil {
		return b, err
	}
	if o.credible, err = placeholderCredential(routes.Namespace, deploy.Renewer); err != nil {
		return b, err
	}
	// The day on which something was public first is the day of the run. A plan
	// that is confirmed after midnight is the same plan.
	o.since = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writes, err := o.facts(p)
	if err != nil {
		return b, err
	}

	b.Facts = append(b.Facts, p.routeFact(meta), p.budgetFact(), p.authorityFact())
	if decs := images.all(); decs != nil {
		for _, dec := range decs {
			b.Facts = append(b.Facts, dec.imageFact(meta))
		}
		b.Facts = append(b.Facts, registryFacts(meta, decs...)...)
	}
	if p.newAccount() {
		b.Facts = append(b.Facts, plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudPublicCA, Action: plan.CloudCreateAccountSecret, Target: p.decision.authority.Name})
	}
	b.Facts = append(b.Facts, writes...)
	account := p.account()
	if account == "" {
		account = placeholderAccount
	}
	for _, r := range recordsFor(p.request.hostname, o.addressOf(), p.decision.authority, account) {
		b.Facts = append(b.Facts, r)
	}
	for _, line := range p.sentences(meta) {
		b.Facts = append(b.Facts, noticeFact(line))
	}
	for _, dec := range images.all() {
		for _, line := range dec.said() {
			b.Facts = append(b.Facts, noticeFact(line))
		}
	}
	b.Facts = append(b.Facts, sourceNotices(images.all()...)...)
	return withIdentityRoute(b, meta), nil
}

// opening is what the command writes, as far as the preparation says it. The
// keys are missing.
func (p preparedAdd) opening(meta *config.InstanceMetadata, images publicImages) (opening, error) {
	o := opening{request: p.request, decision: p.decision, record: p.side.record, version: p.side.version, since: p.at, doorImage: p.side.record.DoorImage}
	if !p.decision.first {
		return o, nil
	}
	name, _ := addressName(p.side.record, meta.Public)
	known, _ := meta.Public.Of(name)
	if !known.Line {
		return o, withKind(kindNotFound, fmt.Errorf(msgAddNeedsAddress, meta.Name))
	}
	o.address, o.addressName = known.Address, known.Name
	o.doorImage, o.entranceImage, o.renewerImage = images.door.planTarget(), images.entrance.planTarget(), images.renewer.planTarget()
	o.newLease = !wantsCopy(p.side.entrance)
	return o, nil
}

// addressOf is the public address: the one of a first site, or the record's.
func (o opening) addressOf() string {
	if o.decision.first {
		return o.address
	}
	return o.record.Address
}

// newAccount reports whether the command opens an account at the certificate
// authority. One that a stopped command opened is taken, and accepts nothing
// again.
func (p preparedAdd) newAccount() bool { return p.decision.first && p.account() == "" }

// account is the address of the account that the instance has or is about to
// get, "" for one that is not open yet.
func (p preparedAdd) account() string {
	if a := p.side.record.ACMEAccount; a != "" {
		return a
	}
	return p.keys.waiting[p.decision.authority.Name].account.Address
}

func (p preparedAdd) routeFact(meta *config.InstanceMetadata) plan.PublicRouteFact {
	st := p.decision.workload.state
	return plan.PublicRouteFact{Type: plan.TypePublicRoute, Action: plan.PublicOpen, Hostname: p.request.hostname,
		Namespace: p.request.namespace, Application: p.request.app, Image: st.Images[p.request.app], Origin: st.Origin,
		Repository: repositoryHere(meta, p.request.namespace, st.Origin), Restarts: p.decision.workload.firstOfApp,
		OnlyOfApplication: p.decision.workload.firstOfApp, OnlyOfInstance: p.decision.first}
}

func (p preparedAdd) budgetFact() plan.PublicBudgetFact {
	state, reason := p.side.guard.site()
	was := p.side.record
	return plan.PublicBudgetFact{Type: plan.TypePublicBudget, BeforeCents: was.Budget.MonthlyUSDCents, BeforeMbps: was.Speed.TotalMbps,
		AfterCents: p.decision.budgetCents, AfterMbps: p.decision.mbps,
		Limit: strconv.FormatFloat(p.side.limit.amount, 'f', -1, 64), Fits: true, State: string(state), Reason: reason}
}

func (p preparedAdd) authorityFact() plan.CertificateAuthorityFact {
	a := p.decision.authority
	f := plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: a.Name, Browsers: a.Browsers, Account: plan.AccountKept, Address: p.account()}
	if p.newAccount() {
		f.Account, f.Terms = plan.AccountOpened, p.agreement
	}
	return f
}

// recordsFor are the three DNS records of a hostname.
func recordsFor(hostname, address string, a authority.Authority, account string) []plan.DNSRecordFact {
	value := dnsrecords.Value(a.Issuer, account)
	return []plan.DNSRecordFact{
		{Type: plan.TypeDNSRecord, Name: hostname, Record: "A", Value: address},
		{Type: plan.TypeDNSRecord, Name: hostname, Record: "CAA", Value: `0 issue "` + value + `"`},
		{Type: plan.TypeDNSRecord, Name: dnsrecords.TXTName(hostname), Record: "TXT", Value: value},
	}
}

// sentences are what the question says, in the ADR's order (decision 1).
func (p preparedAdd) sentences(meta *config.InstanceMetadata) []string {
	at := appAt{p.request.namespace, p.request.app}
	usd := float64(p.decision.budgetCents) / 100
	out := []string{fmt.Sprintf(msgAddPublic, at, hosts(p.policy, at)), msgAddCode, msgAddPages, msgAddLinks}
	if p.decision.workload.firstOfApp {
		out = append(out, fmt.Sprintf(msgAddRestarts, at))
	}
	out = append(out, fmt.Sprintf(msgAddLogs, p.request.hostname), fmt.Sprintf(msgBelowToo, p.request.hostname),
		fmt.Sprintf(msgAddMoney, money(costCurrency, p.decision.budgetCents), strconv.FormatFloat(usd/pricing.TrafficUSDPerGiB, 'f', 0, 64)))
	if p.decision.first {
		out = append(out, fmt.Sprintf(msgAddStanding, usdText(publicFloor().Total)))
	}
	out = append(out, msgAddFlood)
	if p.decision.workload.firstOfApp {
		out = append(out, msgAddKeys)
	}
	if p.decision.first {
		out = append(out, p.keys.strays(p.decision.authority.Name)...)
	}
	if line := p.foreign(meta); line != "" {
		out = append(out, line)
	}
	return out
}

// strangeRecord reports whether the route record names an address or an account
// that this machine does not know, so another machine wrote it. While nothing is
// open the address's name counts alone: its number is another one each time that
// it was given back and reserved again.
func strangeRecord(d *routes.Document, public *config.Public, account string) bool {
	known, here := public.Of(d.AddressName)
	if len(d.Routes) > 0 {
		here = known.Address == d.Address
	}
	return d.Address != "" && !here || d.ACMEAccount != "" && account != d.ACMEAccount
}

// foreign says that another machine wrote the route record, and what stands in
// it. It is "" for a record that names what this machine knows.
func (p preparedAdd) foreign(meta *config.InstanceMetadata) string {
	// Whoever has the key of the account made it, also when a command was stopped
	// before it could note the account.
	d, account := p.side.record, meta.Public.AccountHere()
	if p.keys.own != nil {
		account = d.ACMEAccount
	}
	if !strangeRecord(d, meta.Public, account) {
		return ""
	}
	open := make([]string, 0, len(d.Routes))
	for _, r := range d.Routes {
		for _, to := range r.Paths {
			open = append(open, r.Hostname+" to "+to.Namespace+"/"+to.Application)
		}
	}
	if len(open) == 0 {
		open = []string{"nothing"}
	}
	return fmt.Sprintf(msgAddForeign, d.Address, d.AddressName, cmp.Or(d.ACMEAccount, "none"), strings.Join(open, ", "))
}

// facts are the writes in their order, each as the plan shows it, and the keys
// that they need.
func (o opening) facts(p preparedAdd) ([]plan.Fact, error) {
	var out []plan.Fact
	var failed error
	apply := func(version string) func([]byte, error) {
		return func(stream []byte, err error) {
			var facts []plan.Fact
			if err == nil {
				facts, err = applyFactsAt(stream, version)
			}
			failed = errors.Join(failed, err)
			out = append(out, facts...)
		}
	}
	mint := func(what, subject string) {
		out = append(out, plan.MintFact{Type: plan.TypeMint, What: what, Subject: subject})
	}
	// A key is created and never applied: see opening.fresh.
	create := func(stream []byte, err error) {
		at := len(out)
		apply("")(stream, err)
		for i := at; i < len(out); i++ {
			f := out[i].(plan.WriteFact)
			f.Method, f.Force = plan.WriteCreate, false
			out[i] = f
		}
	}
	at := o.at()

	record, err := o.announcement()
	if err != nil {
		return nil, err
	}
	if p.newAccount() {
		mint(plan.MintAccountKey, p.decision.authority.Name)
	}
	apply(o.version)(routes.RenderConfigMap(record, o.version))
	if o.decision.first {
		mint(plan.MintLineKey, routes.Namespace+"/"+deploy.LineSecret)
		create(deploy.RenderLineKey(o.keys.line))
		apply("")(deploy.RenderAccount(order.Account{Address: record.ACMEAccount, Key: o.keys.account.Key}))
		mint(plan.MintEgressCredential, routes.Namespace+"/"+deploy.Renewer)
		apply(p.policyVersion)(fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, withRenewer(p.policy, o.credible, p.decision.authority), p.policyVersion))
		apply("")(deploy.RenderEgress(o.credible))
		empty, err := certstatus.EmptyConfigMap()
		if err != nil {
			return nil, err
		}
		out = append(out, kernelRecord{routes.CertificatesConfigMap, empty}.fact())
	}
	if o.decision.workload.firstOfApp {
		apply("")(deploy.RenderCertificate(at.namespace, at.app, o.part()))
		mint(plan.MintDoorKey, at.String())
		create(translate.RenderDoorKeySecret(at.namespace, at.app, o.part(), o.keys.door))
	}
	out = append(out, laterWrite(at.namespace, translate.DoorPrefix+at.app))
	if o.decision.workload.firstOfApp {
		apply("")(translate.RenderDoorService(at.namespace, at.app, o.part()))
		apply("")(o.withDoor(record))
	}
	apply("")(o.admits())
	if o.decision.first {
		if o.newLease {
			mint(plan.MintLeaseKeys, routes.Namespace)
			apply("")(deploy.RenderLeaseKeys(o.keys.lease))
		}
		apply("")(o.renewer(record))
		apply("")(o.entrance(record))
	}
	opened, err := record.Next(routes.Open(o.request.hostname, o.path()))
	if err != nil {
		return nil, err
	}
	apply("")(routes.RenderConfigMap(opened, ""))
	return out, failed
}

// ---------------------------------------------------------------- what is only seen

// publicDNS is what farcast asks DNS about a hostname.
type publicDNS interface {
	Addresses(ctx context.Context, hostname string) ([]netip.Addr, error)
	CAA(ctx context.Context, hostname string) (dnsrecords.Found, error)
	TXT(ctx context.Context, name string) ([]string, error)
}

// publicDNSDefault asks the servers of this machine. A variable, so no test of
// the package asks a real one.
var publicDNSDefault = func() (publicDNS, error) { return dnsrecords.System() }

const (
	msgSeenNoLook = "what DNS says about %s could not be looked up now"
	msgSeenNone   = "%s has no address in DNS now"
	msgSeenOurs   = "%s leads to this instance's address already"
	msgSeenOther  = "%s leads to %s now. When its A record names %s, nobody reaches under that name any more what is there today"
	msgSeenSix    = "it has an AAAA record too (%s). That one has to go, or visitors with IPv6 come out there and not here"
	msgSeenCAA    = "the CAA records at %s let other authorities make certificates for it. Replace them with the one above"
	msgSeenParent = "the CAA records at %s count for %s now. The one above, at the name itself, takes their place for it and for the names below it"
	msgSeenRests  = "today's part of this budget is used already. The site opens at midnight UTC"
)

// dnsWait is how long the look into DNS may take before the question comes
// without it.
const dnsWait = 20 * time.Second

// sees is what the question says beside the plan: what stands in DNS now, and
// the sum. Neither is bound, because both change while nobody does anything.
func (c *publishAddCommand) sees(ctx context.Context, p preparedAdd, meta *config.InstanceMetadata) []string {
	address := p.side.record.Address
	if p.decision.first {
		name, _ := addressName(p.side.record, meta.Public)
		known, _ := meta.Public.Of(name)
		address = known.Address
	}
	ctx, stop := context.WithTimeout(ctx, dnsWait)
	defer stop()
	dns, err := c.dns()
	if err != nil {
		dns = nil
	}
	out := dnsNow(ctx, dns, p.request.hostname, address, p.decision.authority.Issuer, p.account())
	out = append(out, p.decision.sum.said()...)
	if _, day := p.side.guard.cp.Public.UsedUSD(p.at); float64(p.decision.budgetCents)/1000 <= day {
		out = append(out, msgSeenRests)
	}
	return out
}

// dnsNow is what stands in DNS about a hostname, and what the new records
// change. dns is nil when this machine has nobody to ask.
func dnsNow(ctx context.Context, dns publicDNS, hostname, address, issuer, account string) []string {
	if dns == nil {
		return []string{fmt.Sprintf(msgSeenNoLook, hostname)}
	}
	var out []string
	switch found, err := dns.Addresses(ctx, hostname); {
	case err != nil:
		out = append(out, fmt.Sprintf(msgSeenNoLook, hostname))
	default:
		var four, six []string
		for _, a := range found {
			switch {
			case a.Is6():
				six = append(six, a.String())
			case a.String() != address:
				four = append(four, a.String())
			}
		}
		switch {
		case len(found) == 0:
			out = append(out, fmt.Sprintf(msgSeenNone, hostname))
		case len(four) > 0:
			out = append(out, fmt.Sprintf(msgSeenOther, hostname, strings.Join(four, ", "), address))
		case len(six) < len(found):
			out = append(out, fmt.Sprintf(msgSeenOurs, hostname))
		}
		if len(six) > 0 {
			out = append(out, fmt.Sprintf(msgSeenSix, strings.Join(six, ", ")))
		}
	}
	found, err := dns.CAA(ctx, hostname)
	switch {
	case err != nil:
		out = append(out, "its CAA records could not be looked up now")
	case len(found.Records) == 0:
	case !strings.EqualFold(found.At, hostname):
		out = append(out, fmt.Sprintf(msgSeenParent, terminalText(found.At), hostname))
	case dnsrecords.CheckCAA(found.Records, issuer, account) != dnsrecords.Right:
		out = append(out, fmt.Sprintf(msgSeenCAA, hostname))
	}
	return out
}
