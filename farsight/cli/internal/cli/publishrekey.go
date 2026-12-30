package cli

import (
	"cmp"
	"context"
	"crypto"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// publishRekeyCommand has every certificate made new and the old ones revoked,
// and with --account it replaces the instance's account at the certificate
// authority too (docs/design/concourse-publish-design.md, "rekey").
type publishRekeyCommand struct {
	publishChange
	account   bool
	authority string

	authorityAt  func(a authority.Authority, account string, key crypto.Signer) certificateAuthority // default: certificateAuthorityDefault
	openProvider providerOpener                                                                      // default: openProviderDefault
}

func (*publishRekeyCommand) Name() string { return "rekey" }
func (*publishRekeyCommand) Synopsis() string {
	return "Make the certificates new, and revoke the old ones"
}

func (*publishRekeyCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast publish rekey <instance> [--account [--authority google]] [--plan | --confirm <digest>]

Have a new certificate with a new key made for every public hostname, and the
old ones revoked. The certificate renewer does that, usually within minutes, and
a site is served with its old certificate until then, for an hour or up to three.
Use it when somebody may have read a key.

  --account    replace the instance's account at the certificate authority too,
               for when its key may be known, or when this machine does not have
               it. All public hostnames are closed then until their CAA and TXT
               records name the new account
  --authority  where the new account is: google, for an instance that began with
               google-staging. There is no way back from google

In a terminal it asks, and it never takes --yes. --plan prints what it would do
and changes nothing. --confirm <digest> does exactly that plan.

It reads the cluster as the instance's reader, which 'farcast reader grant' must
have verified. ` + writerUsage + `

` + warnsOfPublic)
}

func (c *publishRekeyCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.account, "account", false, "replace the instance's account at the certificate authority too; all public hostnames are closed until their DNS records name the new one")
	fs.StringVar(&c.authority, "authority", "", "with --account: where the new account is (default: where it is now)")
	c.flags(fs)
}

const (
	msgPublishRekeyUsage   = "publish rekey takes one instance, like 'farcast publish rekey <instance>'"
	msgPublishRekeyAccount = "--authority says where a new account is, so it needs --account"

	msgRekeyNever     = "nothing was ever public on instance %q, so there is no certificate and no account to replace"
	msgRekeyNothing   = "nothing is public on instance %q, so there is no certificate to make new. With --account it makes a new account for the next site"
	msgRekeyNoRenewer = "the certificate renewer of instance %q has no copy running, so nobody would make the new certificates, and the old ones would stay in use. " +
		"'farcast redeploy %s' brings it back"
	msgRekeySilent = "the certificate renewer of instance %q has written nothing since %s, so nobody knows whether it would make the new certificates. " +
		"'farcast redeploy %s' starts it anew"

	msgRekeyCertificates = "The certificate renewer gets a new certificate with a new key for each of these: %s. The app's door takes it at once, and then the old one is revoked."
	msgRekeyHour         = "An old certificate is taken away after an hour at the latest, or up to three when many hostnames wait for their turn. A hostname whose new one is not there by then is closed until it is."
	msgRekeyNewAccount   = "The instance gets a new account at the certificate authority %s, with a new key."
	msgRekeyFinishes     = "An earlier command was stopped after it had recorded a new account. This one only finishes its work. If you want yet another account, run it once more afterwards."
	msgRekeyCloses       = "At the end the old account is closed there."
	msgRekeyLeft         = "The old account cannot be closed, because this machine does not have its key. The new CAA record is the cure: with it, the old account gets no certificate for a hostname any more."
	msgRekeyShut         = "All of these are closed until their CAA and TXT records name the new account: %s. Each opens some minutes after its DNS is right."
	msgRekeyNobody       = "No hostname is open now, so none closes."

	msgRekeyCannot = "the certificate renewer of instance %q cannot make certificates now: %s. A rekey would close every hostname an hour later. "

	msgSeenLost    = "%s for closed hostnames of %s/%s valid until %s at the latest. The new account cannot revoke them"
	msgSeenFirst   = ". A plain 'farcast publish rekey %s' before this one revokes those of them that the present account obtained"
	msgSeenShut    = "TechnoCore keeps everything public closed now (%s). This does not open it"
	msgSeenBlind   = "the certificate renewer's record could not be read, so this does not say which certificates of closed hostnames are still valid"
	msgSeenUnknown = "the certificate renewer's record could not be read, so nobody knows whether it can make new certificates now"
	msgSeenSilent  = "the certificate renewer has written nothing since %s. Until it works again, no hostname gets a certificate from the new account"
	msgSeenWaits   = "https://%s gets no new certificate now: %s. Without one it is closed after the hour"
	msgSeenDNS     = "one of its two DNS records is missing or wrong"
	msgSeenNoDNS   = "its DNS records could not be read from inside the instance"
	msgSeenToday   = "it has had its %d orders of today, and the next one can come after midnight UTC"
	msgSeenFailed  = "https://%s had no luck with its last order: %s. The next one comes at once. If it fails too, the hostname is closed after the hour"
	msgSeenStuck   = "https://%s keeps its old certificate, which is not revoked either: the certificate renewer cannot write a new one into the cluster. %s"

	// What brings back an application's certificate Secret and the renewer's right
	// to it. 'farcast redeploy' makes them again, and so does the first hostname of
	// an application.
	msgStuckOne  = "Run 'farcast redeploy %s': it makes the Secret for the certificate and the renewer's right to it again, and closes nothing. If that does not help, close the hostname with 'farcast publish rm' and open it again with 'farcast publish add'"
	msgStuckMany = "Run 'farcast redeploy %s': it makes the Secret for the certificate and the renewer's right to it again, and closes nothing. If that does not help: %s lead to the same application. Close all of them with 'farcast publish rm' first, and only then open them again with 'farcast publish add'"

	msgRekeyQuestion        = "Make all certificates of instance %q new?"
	msgRekeyAccountQuestion = "Replace the account of instance %q at the certificate authority?"
	msgRekeyFinishQuestion  = "Finish replacing the account of instance %q at the certificate authority?"

	msgRekeyUnfinished = "%w. The same command goes on from here"
)

func (c *publishRekeyCommand) Run(ctx context.Context, env *Env, args []string) error {
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	if mode == consentYes {
		return usagef(msgPublishYes, c.Name(), c.Name(), shownInstance(args))
	}
	if len(args) != 1 {
		return usagef("%s", msgPublishRekeyUsage)
	}
	if c.authority != "" {
		if !c.account {
			return usagef("%s", msgPublishRekeyAccount)
		}
		if _, err := authority.ByName(c.authority); err != nil {
			return usagef("%v", err)
		}
	}
	if c.authorityAt == nil {
		c.authorityAt = certificateAuthorityDefault
	}
	if c.openProvider == nil {
		c.openProvider = openProviderDefault
	}
	running := ""
	if c.account {
		running = "farcast publish rekey " + args[0] + " --account"
	}
	return c.run(ctx, env, c.Name(), args[0], mode, digest, func(ctx context.Context, rd publicReader, as kube.Identity, meta *config.InstanceMetadata) (changeOf, error) {
		p, err := c.prepare(ctx, env, rd, as, meta)
		if err != nil {
			return changeOf{}, err
		}
		b, err := p.plan(meta, []plan.Option{{Flag: "account", Value: strconv.FormatBool(c.account)}, {Flag: "authority", Value: c.authority}})
		return changeOf{running: running, b: b, refused: p.refused, seen: p.seen(meta.Name), questions: p.questions(meta.Name),
			do: func(ctx context.Context, cl publicWriter, mode consentMode) error {
				return c.rekey(ctx, env, meta, cl, p, writerConsent(mode, true))
			}}, err
	})
}

func (c *publishRekeyCommand) accounts() accountWork {
	return accountWork{authorityAt: c.authorityAt, openProvider: c.openProvider, now: c.now, sleep: c.sleep}
}

// preparedRekey is what one reading of the instance says about the command.
type preparedRekey struct {
	name      string // the instance's
	at        time.Time
	side      publicSide
	refused   []error
	renewer   cluster.DeploymentState
	status    *certstatus.Document
	statusErr error

	// Of --account alone.
	account   bool
	to        authority.Authority
	keys      accountKeys
	finishes  bool // an earlier one recorded the new account and was stopped
	agreement string
	policy    *policy.Document
	version   string // the policy's
}

func (c *publishRekeyCommand) prepare(ctx context.Context, env *Env, rd publicReader, as kube.Identity, meta *config.InstanceMetadata) (preparedRekey, error) {
	p := preparedRekey{name: meta.Name, account: c.account, at: c.now().UTC()}
	failed := func(err error) (preparedRekey, error) { return p, planRead(as, err, meta) }
	var err error
	if p.side, err = readPublicSide(ctx, rd, meta, as, p.at); err != nil {
		return p, err
	}
	record := p.side.record
	if record.ACMEAccount == "" {
		p.refused = []error{withKind(kindNotFound, fmt.Errorf(msgRekeyNever, meta.Name))}
		return p, nil
	}
	if !p.side.opened() && !c.account {
		p.refused = []error{withKind(kindNotFound, fmt.Errorf(msgRekeyNothing, meta.Name))}
		return p, nil
	}
	if p.side.opened() {
		if p.renewer, err = rd.DeploymentState(ctx, routes.Namespace, deploy.Renewer); err != nil {
			return failed(fmt.Errorf("read the certificate renewer: %w", err))
		}
		if !wantsCopy(p.renewer) {
			p.refused = append(p.refused, withKind(kindNotFound, fmt.Errorf(msgRekeyNoRenewer, meta.Name, meta.Name)))
		}
	}
	if p.to, err = authority.ByAccount(record.ACMEAccount); err != nil {
		return p, err
	}
	p.status, p.statusErr = readCertificates(ctx, rd)
	if !c.account {
		if since := p.silent(); since != "" {
			p.refused = append(p.refused, withKind(kindNotFound, fmt.Errorf(msgRekeySilent, meta.Name, since, meta.Name)))
		} else if line := p.cannotOrder(meta.Name); line != "" {
			p.refused = append(p.refused, withKind(kindClusterRejected, errors.New(line)))
		}
		return p, nil
	}

	if c.authority != "" && c.authority != p.to.Name {
		if p.to.Browsers {
			p.refused = append(p.refused, fmt.Errorf(msgPublicNoStaging, meta.Name))
			return p, nil
		}
		if p.to, err = authority.ByName(c.authority); err != nil {
			return p, err
		}
	}
	if p.keys, err = readAccountKeys(env.ConfigDir, meta.Name, record.ACMEAccount); err != nil || len(p.refused) > 0 {
		return p, err
	}
	if p.keys.unnamed != nil {
		has, err := authority.ByAccount(record.ACMEAccount)
		p.finishes = err == nil && has.Name == p.to.Name
	}
	if p.side.opened() {
		if p.policy, p.version, err = readEgressPolicyAt(ctx, rd); err != nil {
			return failed(err)
		}
	}
	if p.opensAccount() {
		p.agreement, err = c.accounts().terms(ctx, p.to)
	}
	return p, err
}

// silent is since when the certificate renewer says nothing, "" when it does or
// when it has only begun.
func (p preparedRekey) silent() string {
	if p.statusErr != nil || p.status.Looked.IsZero() || !p.side.opened() || p.at.Sub(p.status.Looked.Time) <= renewerSilent {
		return ""
	}
	return plan.Time(p.status.Looked.Time)
}

// accountRefused are the problems with the account itself. They stop every
// order, also when only one hostname has met them so far.
var accountRefused = []certstatus.Problem{certstatus.Account, certstatus.Agreement, certstatus.NoKey}

// cannotOrder says why the certificate renewer makes no certificates now, and is
// "" when nothing is known against it. A plain rekey would then close every
// hostname an hour later.
func (p preparedRekey) cannotOrder(name string) string {
	if p.statusErr != nil {
		return ""
	}
	for _, h := range p.status.Hostnames {
		if h.State == certstatus.WasClosed {
			continue
		}
		problem := h.Problem
		if slices.Contains(accountRefused, h.Failed) {
			problem = h.Failed
		}
		// An authority out of reach stops all orders too. But with a time for the
		// next try it is the pause of this one hostname, after an order that failed,
		// and a rekey ends that pause.
		if slices.Contains(accountRefused, problem) || problem == certstatus.NoWay && h.State == certstatus.WaitingToRetry && h.Next.IsZero() {
			w := problemWords[problem]
			return fmt.Sprintf(msgRekeyCannot, name, w.says) + strings.ReplaceAll(w.next, "%s", name)
		}
	}
	return ""
}

// waitingHostname is an open hostname whose new certificate may not come within
// the hour, and what is said about it.
type waitingHostname struct {
	Hostname string `json:"hostname"`
	Says     string `json:"says"`
}

// cannotWrite is the way out for a hostname whose certificate the renewer cannot
// write into the cluster.
func cannotWrite(instance string, record *routes.Document, hostname string) string {
	var all []string
	if to, open := pathOf(record, hostname); open {
		for _, p := range openPaths(record, "") {
			if p.at() == (openPath{to: to}).at() {
				all = append(all, p.hostname)
			}
		}
	}
	if len(all) < 2 {
		return fmt.Sprintf(msgStuckOne, instance)
	}
	slices.Sort(all)
	return fmt.Sprintf(msgStuckMany, instance, strings.Join(all, " and "))
}

// cannotNow are those hostnames, as the renewer sees them. One whose certificate
// is good is among them when an order for it would have to wait. For a new
// account only two things count: a certificate that cannot be written, and the
// orders of today. Everything else begins anew with it.
func (p preparedRekey) cannotNow() []waitingHostname {
	out := []waitingHostname{}
	if p.statusErr != nil {
		return out
	}
	wrong := func(s dnsrecords.State) bool { return s != "" && s != dnsrecords.Right }
	today, open := p.at.Format(time.DateOnly), p.hostnames()
	for _, h := range p.status.Hostnames {
		text, why := msgSeenWaits, ""
		switch {
		case !slices.Contains(open, h.Hostname):
		case h.State == certstatus.WaitingToRetry && h.Problem == certstatus.NoWrite:
			out = append(out, waitingHostname{h.Hostname, fmt.Sprintf(msgSeenStuck, h.Hostname, cannotWrite(p.name, p.side.record, h.Hostname))})
		case h.Day == today && h.Orders >= certstatus.OrdersADay:
			why = fmt.Sprintf(msgSeenToday, certstatus.OrdersADay)
		case p.account:
		case wrong(h.CAA) || wrong(h.TXT):
			why = msgSeenDNS
		case h.State == certstatus.WaitingForDNS:
			why = msgSeenNoDNS
		case h.State == certstatus.WaitingToRetry:
			if why = problemWords[h.Problem].says; !h.Next.IsZero() {
				text = msgSeenFailed
			}
		}
		if why != "" {
			out = append(out, waitingHostname{h.Hostname, fmt.Sprintf(text, h.Hostname, why)})
		}
	}
	return out
}

// opensAccount reports whether the authority has to open one. An account that a
// stopped command opened is taken, and accepts nothing again.
func (p preparedRekey) opensAccount() bool {
	return p.account && !p.finishes && p.keys.waiting[p.to.Name].account.Address == ""
}

// newAccount is the address of the account that the instance gets, as far as it
// is known.
func (p preparedRekey) newAccount() string {
	if p.finishes {
		return p.side.record.ACMEAccount
	}
	return p.keys.waiting[p.to.Name].account.Address
}

func (p preparedRekey) hostnames() []string {
	out := []string{}
	for _, r := range p.side.record.Routes {
		out = append(out, r.Hostname)
	}
	slices.Sort(out)
	return out
}

// next is the record that the command writes. account is "" for one that stays.
// One that only finishes raises the number and nothing else: that is what tells a
// second one that this one is at work.
func (p preparedRekey) next(account string) (*routes.Document, error) {
	if p.finishes {
		return p.side.record.Next()
	}
	return p.side.record.Next(routes.Rekey(account))
}

func (p preparedRekey) plan(meta *config.InstanceMetadata, options []plan.Option) (plan.Bound, error) {
	b := newBound("publish rekey", meta, "reader", p.side.uid)
	b.Options = options
	if len(p.refused) > 0 {
		for _, err := range p.refused {
			b.Blocked = append(b.Blocked, blockOf(err))
		}
		return b, nil
	}
	b.Facts = append(b.Facts, p.authorityFact())
	if p.opensAccount() {
		b.Facts = append(b.Facts, plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudPublicCA, Action: plan.CloudCreateAccountSecret, Target: p.to.Name})
	}
	facts, err := p.writes()
	if err != nil {
		return b, err
	}
	b.Facts = append(b.Facts, facts...)
	if p.account {
		account := p.newAccount()
		if account == "" {
			account = placeholderAccount
		}
		for _, r := range p.dns(account) {
			b.Facts = append(b.Facts, r)
		}
	}
	for _, line := range p.sentences() {
		b.Facts = append(b.Facts, noticeFact(line))
	}
	return withIdentityRoute(b, meta), nil
}

// dns are the records that change with the account. The A record stays.
func (p preparedRekey) dns(account string) (out []plan.DNSRecordFact) {
	for _, hostname := range p.hostnames() {
		out = append(out, recordsFor(hostname, p.side.record.Address, p.to, account)[1:]...)
	}
	return out
}

func (p preparedRekey) authorityFact() plan.CertificateAuthorityFact {
	f := plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: p.to.Name, Browsers: p.to.Browsers, Terms: p.agreement,
		Account: plan.AccountKept, Address: p.side.record.ACMEAccount}
	switch {
	case !p.account || p.finishes:
	case p.keys.own == nil:
		f.Account = plan.AccountLeft
	default:
		f.Account = plan.AccountReplaced
	}
	return f
}

// writes are every write to the cluster, in order. The new account's key and the
// renewer's credential are not made yet, so fixed ones stand in for them.
func (p preparedRekey) writes() ([]plan.Fact, error) {
	var out []plan.Fact
	var failed error
	add := func(version string) func([]byte, error) {
		return func(raw []byte, err error) {
			if err == nil && failed == nil {
				var facts []plan.Fact
				facts, err = applyFactsAt(raw, version)
				out = append(out, facts...)
			}
			if failed == nil {
				failed = err
			}
		}
	}
	keys, err := planKeys(p.to)
	if err != nil {
		return nil, err
	}
	account := ""
	if p.account {
		account = keys.account.Address
	}
	next, err := p.next(account)
	if err != nil {
		return nil, err
	}
	if p.side.opened() {
		empty, err := certstatus.EmptyConfigMap()
		if err != nil {
			return nil, err
		}
		out = append(out, kernelRecord{routes.CertificatesConfigMap, empty}.fact())
	}
	if p.opensAccount() {
		out = append(out, plan.MintFact{Type: plan.TypeMint, What: plan.MintAccountKey, Subject: p.to.Name})
	}
	add(p.side.version)(routes.RenderConfigMap(next, p.side.version))
	if p.account && p.side.opened() {
		out = append(out, plan.MintFact{Type: plan.TypeMint, What: plan.MintEgressCredential, Subject: routes.Namespace + "/" + deploy.Renewer})
		credential, err := placeholderCredential(routes.Namespace, deploy.Renewer)
		if err != nil {
			return nil, err
		}
		add(p.version)(fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, withRenewer(p.policy, credential, p.to), p.version))
		add("")(deploy.RenderEgress(credential))
		add("")(deploy.RenderAccount(order.Account{Address: next.ACMEAccount, Key: keys.account.Key}))
	}
	return out, failed
}

// sentences are what the question says, and notices of the plan.
func (p preparedRekey) sentences() []string {
	names := strings.Join(p.hostnames(), ", ")
	certificates := []string{fmt.Sprintf(msgRekeyCertificates, names), msgRekeyHour}
	if !p.account {
		return certificates
	}
	var out []string
	if p.finishes {
		out = append(out, msgRekeyFinishes)
		if old, had := p.replaced(); had && len(old) == 0 {
			out = append(out, msgRekeyLeft)
		}
	} else {
		out = append(out, fmt.Sprintf(msgRekeyNewAccount, p.to.Name))
		if p.keys.own == nil {
			out = append(out, msgRekeyLeft)
		} else {
			out = append(out, msgRekeyCloses)
		}
	}
	out = append(out, p.keys.strays(p.to.Name)...)
	if names == "" {
		return append(out, msgRekeyNobody)
	}
	return append(append(out, fmt.Sprintf(msgRekeyShut, names)), certificates...)
}

// seen is about certificates that nobody can revoke afterwards. It changes by
// itself, so it is beside the plan.
func (p preparedRekey) seen(name string) (out []string) {
	if len(p.refused) > 0 {
		return nil
	}
	if reason, shut := p.shut(); shut {
		out = append(out, fmt.Sprintf(msgSeenShut, kernel.StopReasonText(reason)))
	}
	if since := p.silent(); since != "" {
		out = append(out, fmt.Sprintf(msgSeenSilent, since))
	}
	for _, w := range p.cannotNow() {
		out = append(out, w.Says)
	}
	switch {
	case !p.account && p.statusErr != nil:
		return append(out, msgSeenUnknown)
	case !p.account || p.finishes:
		return out
	case p.statusErr != nil:
		return append(out, msgSeenBlind)
	}
	// Where the plain one would be refused, it is no advice.
	plain := p.side.opened() && wantsCopy(p.renewer) && p.silent() == "" && p.cannotOrder(name) == ""
	for _, a := range p.status.Applications {
		if a.StillGood > 0 {
			line := fmt.Sprintf(msgSeenLost, plural(a.StillGood, "certificate", "certificates"), a.Namespace, a.Application, plan.Time(a.GoodUntil.Time))
			if plain {
				line += fmt.Sprintf(msgSeenFirst, name)
			}
			out = append(out, line)
		}
	}
	return out
}

// shut reports whether TechnoCore keeps the public side closed, and why.
func (p preparedRekey) shut() (reason string, shut bool) {
	state, reason := p.side.guard.site()
	return reason, state == lease.Closed && p.side.opened()
}

func (p preparedRekey) questions(name string) []string {
	q := msgRekeyQuestion
	switch {
	case p.finishes:
		q = msgRekeyFinishQuestion
	case p.account:
		q = msgRekeyAccountQuestion
	}
	out := []string{fmt.Sprintf(q, name)}
	if p.agreement != "" {
		out = []string{fmt.Sprintf(msgAddAgreement, p.to.Name, p.agreement), out[0]}
	}
	return out
}

// rekey does it. With --account it follows the design's order: the new account,
// the record, the renewer's way out, the account's Secret, the key's lasting
// name, and the end of the old account.
func (c *publishRekeyCommand) rekey(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl publicWriter, p preparedRekey, consent roleConsent) error {
	work := &closing{cl: cl, meta: meta, now: c.now, sleep: c.sleep, record: p.side.record, say: func(format string, a ...any) { fprintf(env.Err, format+"\n", a...) }}
	r := publishRekeyResult{Instance: meta.Name, Authority: p.to.Name, Hostnames: p.hostnames(), Waiting: p.cannotNow(), DNS: []dnsRecord{}, account: p.account, unknown: p.statusErr != nil}
	if reason, shut := p.shut(); shut {
		r.shut = fmt.Sprintf("TechnoCore keeps everything public closed (%s). %s", kernel.StopReasonText(reason), reopeningAfter(meta.Name, reason, true))
	}
	if p.side.opened() {
		if _, err := work.makeStatus(ctx); err != nil {
			return err
		}
	}
	if p.account {
		old, err := c.replace(ctx, env, meta, work, p, consent)
		if err != nil {
			return inBothWords(err, func(err error) error { return fmt.Errorf(msgRekeyUnfinished, err) })
		}
		r.OldAccount = old
		for _, d := range p.dns(work.record.ACMEAccount) {
			r.DNS = append(r.DNS, dnsRecord{Name: d.Name, Record: d.Record, Value: d.Value})
		}
	} else {
		next, err := p.next("")
		if err != nil {
			return err
		}
		if err := work.writeRecord(ctx, next, p.side.version); err != nil {
			return err
		}
	}
	r.Rekey, r.Account = work.record.Rekey, work.record.ACMEAccount
	return env.Printer.Print(r)
}

// What became of the old account.
const (
	oldClosed  = "closed"
	oldRefused = "not_closed" // the authority said no
	oldSilent  = "no_answer"  // the authority said nothing, and the key stays here
	oldNoKey   = "key_missing"
)

// replaced are the accounts in whose place the new one comes, as far as this
// machine has their keys. had is false when there never was another one.
func (p preparedRekey) replaced() (old []accountKey, had bool) {
	if !p.finishes {
		if p.keys.own != nil {
			old = append(old, *p.keys.own)
		}
		return old, true
	}
	// The command that was stopped may have given the old key another name
	// already. Its lasting name says for certain which one it was.
	for _, k := range p.keys.left {
		if k.file == config.PublicKeyFile {
			return []accountKey{k}, true
		}
		if _, waits := config.AuthorityOfNewKey(k.file); !waits {
			old = append(old, k)
		}
	}
	// A first 'publish add' can be stopped at the same place, before anything was
	// ever replaced.
	return old, len(old) > 0 || p.side.record.Rekey > 0
}

// replace gives the instance the new account.
//
// The old account is closed after everything else. So a command that is stopped
// or overtaken before the record leaves an account that works. One that is
// stopped later leaves the new key under its first name, and the same command
// finishes. An authority that does not answer about the old account holds up
// nothing.
func (c *publishRekeyCommand) replace(ctx context.Context, env *Env, meta *config.InstanceMetadata, work *closing, p preparedRekey, consent roleConsent) (old string, err error) {
	keys, accounts := p.keys, c.accounts()
	var key accountKey
	if p.finishes {
		key = *keys.unnamed
	} else {
		if key, err = accounts.open(ctx, env, meta, &keys, p.to, p.agreement, consent); err != nil {
			return "", err
		}
		// This note comes before the record. Whoever replaces the account again from
		// another machine makes this one a replaced one, and then its key must not
		// come back.
		if err := keys.offer(env.ConfigDir, meta.Name, key); err != nil {
			return "", err
		}
	}
	next, err := p.next(key.account.Address)
	if err != nil {
		return "", err
	}
	if err := work.writeRecord(ctx, next, p.side.version); err != nil {
		return "", err
	}
	if err := updatePublic(env, meta, c.now(), func(public *config.Public) { public.Account = key.account.Address }); err != nil {
		return "", err
	}
	// The renewer's two halves come after the record. A command that is stopped
	// between them, or overtaken, would otherwise leave a renewer without a way out
	// under a record that nobody has to finish.
	if p.side.opened() {
		credential, err := madeCredential()
		if err != nil {
			return "", err
		}
		if err := work.openWayOut(ctx, credential, p.to); err != nil {
			return "", err
		}
		if err := work.giveAccount(ctx, key.account); err != nil {
			return "", err
		}
		// Another command may have put its account there a moment before.
		if err := work.ours(ctx); err != nil {
			return "", err
		}
	}
	if err := settleAccount(env.ConfigDir, meta.Name, key.account.Address); err != nil {
		return "", err
	}
	became := accounts.closeOthers(ctx, env, work)
	replaced, had := p.replaced()
	switch {
	case !had:
		return "", nil
	case len(replaced) == 0:
		return oldNoKey, nil
	}
	old = oldClosed
	for _, k := range replaced {
		switch now := cmp.Or(became[k.account.Address], oldSilent); {
		case now == oldSilent, now == oldRefused && old == oldClosed:
			old = now
		}
	}
	return old, nil
}

// publishRekeyResult is a rekey that began.
type publishRekeyResult struct {
	Instance string `json:"instance"`
	// Rekey is the record's number. 'publish check' says how far the renewer is.
	Rekey     int64  `json:"rekey"`
	Authority string `json:"authority"`
	Account   string `json:"account"`
	// OldAccount is what became of the replaced account: "closed", "not_closed",
	// "no_answer" or "key_missing", and "" when none was replaced.
	OldAccount string   `json:"old_account,omitempty"`
	Hostnames  []string `json:"hostnames"`
	// Waiting are those whose new certificate may not come within the hour.
	Waiting []waitingHostname `json:"waiting,omitempty"`
	// DNS are the records that have to be changed now.
	DNS []dnsRecord `json:"dns"`

	account bool
	unknown bool   // nobody could say which hostnames wait
	shut    string // why no site is open meanwhile, and what opens them
}

func (r publishRekeyResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	line := func(format string, a ...any) { fprintf(b, format+"\n", a...) }
	names := strings.Join(r.Hostnames, ", ")
	waiting := func() {
		for _, w := range r.Waiting {
			line("  %s.", w.Says)
		}
	}
	if !r.account {
		line("✓ the certificate renewer makes the certificates of instance %q new: %s.", r.Instance, names)
		line("  An old certificate serves until the new one is there, for an hour at the latest, or up to three when many hostnames wait for their turn. Then it is revoked.")
		waiting()
		if r.shut != "" {
			line("  %s", terminalText(r.shut))
		}
		if r.unknown {
			line("  " + msgSeenUnknown + ".")
		}
		line("'farcast publish check %s' says how far it is.", r.Instance)
		_, err := io.WriteString(w, b.String())
		return err
	}
	line("✓ instance %q has a new account at the certificate authority %s.", r.Instance, r.Authority)
	switch r.OldAccount {
	case oldClosed:
		line("  The old account is closed.")
	case oldRefused:
		line("  The authority did not close the old account. The new CAA records keep it out in any case.")
	case oldSilent:
		line("  The authority did not answer about the old account, which may still be open. The new CAA records keep it out. The next 'farcast publish add' or 'farcast publish rekey --account' tries to close it again.")
	case oldNoKey:
		line("  The old account is still open, because this machine does not have its key. The new CAA records keep it out.")
	}
	waiting()
	if len(r.DNS) > 0 {
		line("Closed until DNS is right: %s. Change these records at your DNS provider, and remove the ones that name the old account:", names)
		for _, d := range r.DNS {
			line("  %s %s %s", d.Name, d.Record, d.Value)
		}
		for _, h := range r.Hostnames {
			line(msgBelowToo, h)
		}
		if r.shut != "" {
			line("%s", terminalText(r.shut))
		}
		line("'farcast publish check %s' says how far it is.", r.Instance)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
