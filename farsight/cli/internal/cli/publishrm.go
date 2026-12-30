package cli

import (
	"cmp"
	"context"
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
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// publishRmCommand is `farcast publish rm`: it closes a hostname, and finishes
// what an earlier command left behind.
//
// It has to get through whatever else is wrong, because it is what ends a flood.
// So it takes --yes, it needs neither TechnoCore nor the entrance nor the key of
// the account, and what cannot be read before the question is said and stops
// nothing.
type publishRmCommand struct {
	assumeYes  bool
	everything bool
	consent    consentFlags
	publishSeams
}

func (*publishRmCommand) Name() string     { return "rm" }
func (*publishRmCommand) Synopsis() string { return "Close a hostname" }

func (*publishRmCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast publish rm <instance> https://<hostname> [--yes] [--plan | --confirm <digest>]
       farcast publish rm <instance> --everything [--yes] [--plan | --confirm <digest>]

Close a hostname, or with --everything all of them. Visitors reach nothing there
from then on.

An application that no hostname leads to any more restarts once without the
app's door, and its certificate and keys are deleted. With the last hostname the
visitors' entrance, its load balancer and the certificate renewer go too. The
reserved address stays and costs about $0.24 a day from then on. 'farcast
publish check' prints the block that gives it back.

It also finishes what an earlier publish command left behind. When something
goes wrong or takes too long, the same command goes on from there.

--everything also works when the instance's route record is damaged, or deleted,
or from a newer farcast. It is the way out then: it stops what visitors come in
through, and writes a new record in which nothing is open.

In a terminal it asks first. --yes is the writer's consent and skips the
question. --plan prints what it would do and changes nothing, and --confirm
<digest> does exactly that plan. Both read the cluster as the instance's reader,
and so does a terminal's question where 'farcast reader grant' has verified one.
` + writerUsage + `

` + warnsOfPublic + ` Under
--yes, and where no reader may read the cluster, that comes after the closing.`)
}

func (c *publishRmCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, writerYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, writerYesUsage)
	fs.BoolVar(&c.everything, "everything", false, "close every hostname, also when the route record cannot be read")
	c.consent.register(fs)
}

const (
	msgPublishRmUsage = "publish rm takes an instance and an address, like 'farcast publish rm <instance> https://site.example', " +
		"or an instance and --everything"
	msgPublishRmTerminal = "'farcast publish rm' needs a terminal to confirm, or --yes" + consentSuffix

	msgRmClose        = "Close https://%s? Visitors reach nothing there from then on"
	msgRmCloseAll     = "Close everything that is public on instance %q? Visitors reach nothing there from then on"
	msgRmRestarts     = ", and %s once"
	msgRmLeftovers    = "https://%s is not open. Look for what an earlier command left behind, and take it away?"
	msgRmLeftoversAll = "Nothing is open on instance %q. Look for what an earlier command left behind, and take it away?"
	msgRmUnread       = "Instance %q's reader is %s, so nothing was read and farcast cannot say %s. After your yes it reads the cluster as the writer."
	msgRmUnreadAsk    = "Close %s and what follows from it?"
	msgRmReadFailed   = "%w. Nothing was changed. '%s --yes' closes it without this look"
	msgRmNever        = "Nothing was ever public on instance %q, so there is nothing to close."
	msgRmNoticeRecord = "The instance's route record cannot be used: %s. A new one takes its place, and nothing is open in it. " +
		"Nobody can say for certain which hostnames were open"
	msgRmNotice       = "It also finishes what an earlier publish command left behind. An application that has the app's door and that no hostname leads to restarts once without it."
	msgRmNoticeClosed = "https://%s is not open on this instance. Its name is kept in the list of those whose DNS records may still lead here."
	msgRmNoticeLast   = "Nothing is public on the instance afterwards. The visitors' entrance, its load balancer and the certificate renewer stop. " +
		"The reserved address stays, and costs " + addressCost + " from then on. 'farcast publish check %s' prints the block that gives it back."
	msgRmNotClosed  = "%s is not closed: %w"
	msgRmHalf       = "%s is not closed: %w. Visitors may be kept out of %s already. The same command goes on from here"
	msgRmUnknown    = "nobody knows whether %s is closed: %w. The same command goes on from here"
	msgRmUnfinished = "%s is closed, and something is left to do. The same command goes on from here. %w"
	msgRmOpenAgain  = "farcast closed %s, and nobody knows whether it is still closed: %w. 'farcast publish check %s' says what is open now"
	msgRmEntrance   = "Nothing is public on the instance now. The visitors' entrance and its load balancer may still run, and cost about %s a month until the same command has stopped them."
)

func (c *publishRmCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	hostname := "" // everything
	switch {
	case c.everything && len(args) == 1:
	case c.everything || len(args) != 2:
		return usagef("%s", msgPublishRmUsage)
	default:
		at := args[1]
		if !strings.Contains(at, "://") {
			at = "https://" + at
		}
		target, err := routes.ParseURL(at)
		if err != nil {
			return usagef("%v", err)
		}
		hostname = target.Hostname
	}
	c.ensureDefaults()

	meta, err := loadRecord(env.ConfigDir, args[0])
	if err != nil {
		return err
	}
	if err := recordNamed(meta, args[0]); err != nil {
		return err
	}
	defer func() { err = writerRefused(err, meta) }()
	if !planAnswer(mode) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	if mode == consentAsk && !c.interactive(env) {
		return usagef(msgPublishRmTerminal)
	}

	var b plan.Bound
	looked := false
	if mode != consentYes {
		state, err := ungrantedReader(env.ConfigDir, meta)
		switch {
		case err != nil:
			return err
		case state != "" && planAnswer(mode):
			return requireGrantedReader(env.ConfigDir, meta, "publish rm", mode)
		case state != "":
			unsaid := "what is open"
			if hostname != "" {
				unsaid = "where https://" + hostname + " leads"
			}
			fprintf(env.Err, msgRmUnread+"\n", meta.Name, strings.ReplaceAll(state, "_", " "), unsaid)
			if ok, err := c.ask(env, fmt.Sprintf(msgRmUnreadAsk, whatCloses(meta.Name, hostname))); err != nil || !ok {
				return err
			}
		default:
			var done bool
			if b, done, err = c.shown(ctx, env, meta, hostname, mode, digest); err != nil || done {
				return err
			}
			looked = true
		}
	}

	ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(mode, true)}
	cl, err := c.newWriter(ref)
	if err != nil {
		return err
	}
	uid, err := preflightUID(ctx, cl)
	if err != nil {
		return err
	}
	if err := confirmedCluster(mode, meta, b, uid); err != nil {
		return err
	}
	work := &closing{cl: cl, meta: meta, now: c.now, sleep: c.sleep,
		say: func(format string, a ...any) { fprintf(env.Err, format+"\n", a...) }}
	left := work.run(ctx, hostname)
	if err := c.answer(ctx, env, meta, hostname, work, left); err != nil || looked {
		return err
	}
	// Nobody looked before. A closing does not wait for that.
	warnOfPublic(ctx, env.Err, cl, kube.Writer, meta, c.now(), "")
	return nil
}

// whatCloses names what a run closes: a hostname, or everything when it is "".
func whatCloses(instance, hostname string) string {
	if hostname == "" {
		return fmt.Sprintf("everything public on instance %q", instance)
	}
	return "https://" + hostname
}

func (c *publishRmCommand) ask(env *Env, question string) (bool, error) {
	ok, err := newPrompter(env.In, env.Err).yesNo(question)
	if err == nil && !ok {
		fprintln(env.Err, msgChangeAborted)
	}
	return ok, err
}

// shown reads the instance as its reader, and then prints the plan, compares it
// with the digest, or shows it and asks. done says that the command ends here.
func (c *publishRmCommand) shown(ctx context.Context, env *Env, meta *config.InstanceMetadata, hostname string, mode consentMode, digest string) (b plan.Bound, done bool, err error) {
	rd, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return b, true, err
	}
	p, err := c.prepare(ctx, rd, meta, hostname)
	if err != nil {
		// The writer is stopped by the same record, so its yes helps only where a
		// read failed.
		if k := kindOf(classified(err)); mode == consentAsk && k != kindDocumentUnreadable && k != kindVersionSkew {
			line := "farcast publish rm " + meta.Name + " --everything"
			if hostname != "" {
				line = "farcast publish rm " + meta.Name + " https://" + hostname
			}
			err = inBothWords(err, func(err error) error { return fmt.Errorf(msgRmReadFailed, err, line) })
		}
		return b, true, err
	}
	if b, err = p.plan(meta); err != nil {
		return b, true, err
	}
	running := ""
	if c.everything {
		running = "farcast publish rm " + meta.Name + " --everything"
	}
	warnOfPublic(ctx, env.Err, rd, kube.Reader, meta, c.now(), running)
	switch mode {
	case consentPlan:
		return b, true, printPlanSeen(env, b, c.now(), p.seen)
	case consentConfirm:
		if err := confirmPlan(b, digest); err != nil {
			return b, true, err
		}
	}
	if !p.record.EverPublished() {
		return b, true, env.Printer.Print(newRmResult(meta.Name, hostname, true))
	}
	if mode == consentConfirm {
		return b, false, nil
	}
	printFacts(env.Err, meta.Name, b.Facts)
	for _, s := range p.seen {
		fprintln(env.Err, terminalText(s))
	}
	ok, err := c.ask(env, p.question(meta.Name))
	return b, !ok, err
}

// preparedRm is what the instance's reader sees before a closing. It is a
// preview: the closing itself reads everything again, as the writer, and also
// what the reader may not see.
type preparedRm struct {
	hostname string // "" for everything
	at       time.Time
	uid      string
	record   *routes.Document
	damaged  error            // why the record of the instance is not the one in record
	next     *routes.Document // the record that would be written, nil for an instance with nothing ever public
	version  string

	closes []openPath // the open hostnames that it closes

	entrance, renewer cluster.DeploymentState
	policy            []byte // FatLine's policy without the renewer, nil when nothing goes out of it
	policyVersion     string
	// private are the applications that no hostname leads to afterwards, as far
	// as the reader sees them.
	private []privateApp
	// seen is what is said beside the plan.
	seen []string
}

type privateApp struct {
	at    appAt
	state cluster.DeploymentState
}

// prepare reads the instance. The record has to be read. Of everything else, what
// cannot be read is said beside the plan.
func (c *publishRmCommand) prepare(ctx context.Context, rd publicReader, meta *config.InstanceMetadata, hostname string) (preparedRm, error) {
	p := preparedRm{hostname: hostname, at: c.now()}
	failed := func(err error) (preparedRm, error) { return p, planRead(kube.Reader, err, meta) }
	var err error
	if p.uid, err = rd.NamespaceUID(ctx, routes.Namespace); err != nil {
		return failed(fmt.Errorf("read the instance's cluster: %w", err))
	}
	data, version, found, err := readRoutesData(ctx, rd)
	if err != nil {
		return failed(err)
	}
	p.version = version
	unread := func(what string, err error) {
		if err != nil {
			p.seen = append(p.seen, fmt.Sprintf("%s could not be read, so this does not say what becomes of it: %s", what, planRead(kube.Reader, err, meta)))
		}
	}
	var noEntrance error
	p.entrance, noEntrance = rd.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	unread("the visitors' entrance", noEntrance)
	var noGuard error
	switch p.record, p.damaged, noGuard = recordBeside(ctx, rd, data, found, p.entrance.Present, p.at); {
	case p.damaged != nil && hostname != "":
		return p, recordRefusal(p.damaged, meta.Name)
	case p.damaged != nil:
		p.record = rescuedRecord(ctx, rd, meta, data, p.at)
	case !p.record.EverPublished() && (noEntrance != nil || noGuard != nil):
		return failed(fmt.Errorf("%w: %w", errNeverUnsure, cmp.Or(noEntrance, noGuard)))
	case !p.record.EverPublished():
		return p, nil
	}
	p.closes = openPaths(p.record, hostname)
	if p.next, err = recordWithout(p.record, hostname); err != nil {
		return p, err
	}
	p.renewer, err = rd.DeploymentState(ctx, routes.Namespace, deploy.Renewer)
	unread("the certificate renewer", err)
	doc, version, err := readEgressPolicyAt(ctx, rd)
	if unread("FatLine's policy", err); err == nil && dropRenewer(doc) {
		if p.policy, err = fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, doc, version); err != nil {
			return p, err
		}
		p.policyVersion = version
	}
	status, err := readCertificates(ctx, rd)
	unread("the certificate renewer's record", err)
	if err == nil {
		p.sayCertificates(status)
	}
	p.findPrivate(ctx, rd, meta, status, unread)
	return p, ctx.Err()
}

// sayCertificates says until when what is closed has a certificate.
func (p *preparedRm) sayCertificates(status *certstatus.Document) {
	for _, h := range status.Hostnames {
		if (p.hostname == "" || h.Hostname == p.hostname) && p.at.Before(h.Ends.Time) {
			p.seen = append(p.seen, fmt.Sprintf("the certificate of %s stays valid until %s. farcast deletes its key from the instance", h.Hostname, plan.Time(h.Ends.Time)))
		}
	}
}

// findPrivate looks for the applications that lose their app's door.
func (p *preparedRm) findPrivate(ctx context.Context, rd publicReader, meta *config.InstanceMetadata, status *certstatus.Document, unread func(string, error)) {
	found := map[appAt]bool{}
	take := func(at appAt) {
		if found[at] || len(pathsTo(p.next, at)) > 0 {
			return
		}
		found[at] = true
		st, err := rd.DeploymentState(ctx, at.namespace, at.app)
		unread("the application "+at.String(), err)
		p.private = append(p.private, privateApp{at, st})
	}
	for _, at := range appsOf(p.closes) {
		take(at)
	}
	if status != nil {
		for _, a := range status.Applications {
			take(appAt{a.Namespace, a.Application})
		}
	}
	args, _, err := rd.ContainerArgs(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, tcdeploy.DefaultName)
	unread("TechnoCore's settings", err)
	listed, err := kernelNamespaces(ctx, rd)
	unread("the list of namespaces that TechnoCore meters", err)
	present, err := existingNamespaces(ctx, rd)
	unread("the instance's namespaces", err)
	there, _ := partitionByExistence(present, meteredWith(meta, args, listed))
	for _, ns := range there {
		running, err := rd.Workloads(ctx, ns)
		unread("what runs in the namespace "+ns, err)
		for _, w := range running {
			if w.Kind == "Deployment" && slices.ContainsFunc(w.Containers, func(k cluster.WorkloadContainer) bool { return k.Name == translate.DoorContainer }) {
				take(appAt{w.Namespace, w.Name})
			}
		}
	}
	slices.SortFunc(p.private, func(a, b privateApp) int { return compareApps(a.at, b.at) })
}

// lastOfApp reports whether nothing leads to the application afterwards, and
// restarts whether its Pod is replaced for that.
func (p preparedRm) lastOfApp(at appAt) bool { return len(pathsTo(p.next, at)) == 0 }

func (p preparedRm) state(at appAt) cluster.DeploymentState {
	for _, a := range p.private {
		if a.at == at {
			return a.state
		}
	}
	return cluster.DeploymentState{}
}

func (p preparedRm) restarts(at appAt) bool {
	return p.lastOfApp(at) && p.state(at).HasDoor() && !stoppedApplication(p.state(at))
}

func (p preparedRm) question(instance string) string {
	// The applications that restart: those that the hostname leads to, or all
	// that are found.
	apps := appsOf(p.closes)
	q := fmt.Sprintf(msgRmClose, p.hostname)
	switch {
	case p.hostname == "" && len(p.closes) == 0 && p.damaged == nil:
		return fmt.Sprintf(msgRmLeftoversAll, instance)
	case p.hostname == "":
		q, apps = fmt.Sprintf(msgRmCloseAll, instance), nil
		for _, a := range p.private {
			apps = append(apps, a.at)
		}
	case len(p.closes) == 0:
		return fmt.Sprintf(msgRmLeftovers, p.hostname)
	}
	var restart []string
	for _, at := range apps {
		if p.restarts(at) {
			restart = append(restart, at.String())
		}
	}
	switch len(restart) {
	case 0:
	case 1:
		q += fmt.Sprintf(msgRmRestarts, restart[0]+" restarts")
	default:
		q += fmt.Sprintf(msgRmRestarts, strings.Join(restart, ", ")+" restart")
	}
	return q + "."
}

// plan is the closing as far as the reader can foresee it, in the order of its
// writes.
func (p *preparedRm) plan(meta *config.InstanceMetadata) (plan.Bound, error) {
	b := newBound("publish rm", meta, "reader", p.uid)
	b.Options = []plan.Option{{Flag: "everything", Value: strconv.FormatBool(p.hostname == "")}}
	if p.next == nil {
		b.Facts = append(b.Facts, noticeFact(fmt.Sprintf(msgRmNever, meta.Name)))
		return withIdentityRoute(b, meta), nil
	}
	var err error
	writes := func(stream []byte, version string, rendered error) {
		if err == nil {
			err = rendered
		}
		if err != nil {
			return
		}
		var facts []plan.Fact
		facts, err = applyFactsAt(stream, version)
		b.Facts = append(b.Facts, facts...)
	}
	last := len(p.next.Routes) == 0
	if p.damaged != nil {
		b.Facts = append(b.Facts, noticeFact(fmt.Sprintf(msgRmNoticeRecord, terminalText(p.damaged.Error()))))
	}
	shut := map[appAt]bool{}
	for _, c := range p.closes {
		at := c.at()
		b.Facts = append(b.Facts, plan.PublicRouteFact{
			Type: plan.TypePublicRoute, Action: plan.PublicClose, Hostname: c.hostname, Namespace: at.namespace, Application: at.app,
			Image: p.state(at).Images[at.app], Origin: c.to.Origin, Repository: repositoryHere(meta, at.namespace, c.to.Origin),
			Restarts: p.restarts(at), OnlyOfApplication: p.lastOfApp(at), OnlyOfInstance: last,
		})
		if p.lastOfApp(at) && !shut[at] {
			shut[at] = true
			raw, rendered := entrancePolicy(at, p.state(at), c.to.Origin, true)
			writes(raw, "", rendered)
		}
	}
	raw, rendered := routes.RenderConfigMap(p.next, p.version)
	writes(raw, p.version, rendered)
	if last && p.entrance.Present {
		raw, rendered := entranceOff(p.entrance, p.next.Replaced)
		writes(raw, "", rendered)
	}
	led := appsOf(p.closes)
	for _, at := range led {
		b.Facts = append(b.Facts, laterWrite(at.namespace, translate.DoorPrefix+at.app))
	}
	for _, a := range p.private {
		if a.state.HasDoor() {
			if !slices.Contains(led, a.at) {
				if routes.ValidOrigin(a.state.Origin) {
					raw, rendered := entrancePolicy(a.at, a.state, a.state.Origin, true)
					writes(raw, "", rendered)
				}
				b.Facts = append(b.Facts, laterWrite(a.at.namespace, translate.DoorPrefix+a.at.app))
			}
			raw, refused := withoutDoor(a.at, a.state)
			if refused != nil {
				b.Facts = append(b.Facts, noticeFact(fmt.Errorf(msgDoorStays, a.at, refused).Error()))
				continue
			}
			writes(raw, "", nil)
		}
		names, rendered := translate.NamesOfPublished(a.at.app)
		if rendered != nil {
			continue
		}
		for _, name := range []string{names.DoorKeySecret, names.CertificateSecret} {
			b.Facts = append(b.Facts, plan.WriteFact{Type: plan.TypeWrite, API: "v1", Kind: "Secret", Namespace: a.at.namespace, Name: name, Method: plan.WriteDelete})
		}
	}
	if last && wantsCopy(p.renewer) {
		raw, rendered := renewerOff(p.renewer, p.next.Replaced)
		writes(raw, "", rendered)
	}
	if last && p.policy != nil {
		writes(p.policy, p.policyVersion, nil)
	}
	if err != nil {
		return plan.Bound{}, err
	}
	for _, r := range recordsToRemove(p.next, p.hostname, p.closes, p.damaged) {
		b.Facts = append(b.Facts, r)
	}
	if p.hostname != "" && len(p.closes) == 0 {
		b.Facts = append(b.Facts, noticeFact(fmt.Sprintf(msgRmNoticeClosed, p.hostname)))
	}
	if last {
		b.Facts = append(b.Facts, noticeFact(fmt.Sprintf(msgRmNoticeLast, meta.Name)))
	}
	b.Facts = append(b.Facts, noticeFact(msgRmNotice))
	return withIdentityRoute(b, meta), nil
}

// laterWrite is the write of the door's rules. The reader may not read them, so
// the plan names them and holds no digest of what they become.
func laterWrite(namespace, name string) plan.WriteFact {
	return plan.WriteFact{Type: plan.TypeWrite, API: "v1", Kind: "ConfigMap", Namespace: namespace, Name: name, Method: plan.WriteApply, Force: true}
}

// repositoryHere is the repository that this machine deployed the origin from,
// "" when its record does not say so.
func repositoryHere(meta *config.InstanceMetadata, namespace, origin string) string {
	d, ok := meta.Deployments[namespace]
	if !ok {
		return ""
	}
	// The record does not hold the path of the manifest. One that is not at the
	// usual place gives another origin, and then nobody can tell.
	if o, err := routes.Origin(meta.Name, namespace, d.Repository, ""); err != nil || o != origin {
		return ""
	}
	return d.Repository
}

// standingTXT is the TXT record that allows the certificates of hostname. ok is
// false on an instance that has no account.
func standingTXT(record *routes.Document, hostname string) (plan.DNSRecordFact, bool) {
	a, err := authority.ByAccount(record.ACMEAccount)
	if err != nil {
		return plan.DNSRecordFact{}, false
	}
	return plan.DNSRecordFact{Type: plan.TypeDNSRecord, Name: dnsrecords.TXTName(hostname), Record: "TXT", Value: dnsrecords.Value(a.Issuer, record.ACMEAccount)}, true
}

// recordsToRemove are the TXT records that a closing leaves without a purpose.
// When everything closes they are those of the hostnames that were open, or of
// every hostname that a damaged record still named.
func recordsToRemove(next *routes.Document, hostname string, closes []openPath, damaged error) []plan.DNSRecordFact {
	names := []string{hostname}
	if hostname == "" {
		names = nil
		for _, c := range closes {
			names = append(names, c.hostname)
		}
		if damaged != nil {
			names = next.Former
		}
	}
	var out []plan.DNSRecordFact
	for _, name := range names {
		if r, ok := standingTXT(next, name); ok {
			r.Remove = true
			out = append(out, r)
		}
	}
	return out
}

// answer says what was done, and what was not.
func (c *publishRmCommand) answer(ctx context.Context, env *Env, meta *config.InstanceMetadata, hostname string, work *closing, left error) error {
	if work.was.never {
		return env.Printer.Print(newRmResult(meta.Name, hostname, true))
	}
	if work.record == nil {
		text, args := msgRmNotClosed, []any{whatCloses(meta.Name, hostname), left}
		var half []string
		for at := range work.shut {
			half = append(half, at.String())
		}
		slices.Sort(half)
		switch {
		case !work.was.read:
			text = msgRmUnknown
		case !work.was.open:
			text = msgRmUnfinished
		case unknownRecord(left):
			text = msgRmUnknown
		case len(half) > 0:
			text, args = msgRmHalf, append(args, strings.Join(half, ", "))
		}
		return withKind(kindOf(classified(left)), fmt.Errorf(text, args...))
	}
	now := work.record
	if errors.Is(left, errRecordMoved) {
		// Another command wrote the record after this one, and may have opened the
		// hostname again. The same command would close that.
		var err error
		if now, err = work.present(ctx); err != nil || len(openPaths(now, hostname)) > 0 {
			return withKind(kindOf(classified(left)), fmt.Errorf(msgRmOpenAgain, whatCloses(meta.Name, hostname), left, meta.Name))
		}
	}
	r := newRmResult(meta.Name, hostname, false)
	for _, p := range work.was.paths {
		r.Closed = append(r.Closed, closedHostname{Hostname: p.hostname, Application: p.at().String()})
	}
	if r.NewRecord = work.was.damaged != nil; r.NewRecord {
		r.why = work.was.damaged.Error()
	}
	for _, at := range work.was.away {
		r.TakenAway = append(r.TakenAway, at.String())
	}
	for _, at := range work.was.kept {
		r.CertificateLeft = append(r.CertificateLeft, at.String())
	}
	for _, a := range work.was.good {
		r.ValidCertificates = append(r.ValidCertificates, validCertificates{Application: a.Namespace + "/" + a.Application, Count: a.StillGood, Until: plan.Time(a.GoodUntil.Time)})
	}
	for _, txt := range recordsToRemove(work.record, hostname, work.was.paths, work.was.damaged) {
		r.RemoveDNS = append(r.RemoveDNS, dnsRecord{Name: txt.Name, Record: txt.Record, Value: txt.Value})
	}
	for _, open := range now.Routes {
		r.StillOpen = append(r.StillOpen, open.Hostname)
	}
	if len(r.StillOpen) == 0 {
		r.EntranceLeft = !work.entranceOff
		r.Address, r.AddressName = now.Address, now.AddressName
		// The block has to be pasted again before the next opening: nobody knows
		// whether the address is still there then.
		if meta.Public != nil {
			if _, err := env.ConfigDir.UpdateInstanceMetadata(meta.Name, func(m *config.InstanceMetadata) error {
				if m.Public != nil {
					m.Public.ForgetLine(r.AddressName)
				}
				return nil
			}); err != nil {
				left = errors.Join(left, fmt.Errorf("note on this machine that the address is not used any more: %w", err))
			}
		}
	}
	if err := env.Printer.Print(r); err != nil {
		return err
	}
	if left == nil {
		return nil
	}
	return withKind(kindOf(classified(left)), fmt.Errorf(msgRmUnfinished, whatCloses(meta.Name, hostname), left))
}

// publishRmResult is what a closing did.
type publishRmResult struct {
	Instance string `json:"instance"`
	// Hostname is the one that was asked for, "" for everything.
	Hostname string `json:"hostname"`
	// Closed are the hostnames that were open.
	Closed []closedHostname `json:"closed"`
	// NewRecord says that the route record could not be used, and that a new one
	// took its place. Then Closed is empty, because nobody knows.
	NewRecord bool `json:"new_record"`
	// TakenAway are the applications that have no app's door, certificate and key
	// any more. CertificateLeft are those that still have the certificate,
	// because it has to be revoked first.
	TakenAway       []string `json:"taken_away"`
	CertificateLeft []string `json:"certificate_left"`
	// ValidCertificates are those of closed hostnames that have not ended.
	ValidCertificates []validCertificates `json:"valid_certificates"`
	// RemoveDNS are the records that should go.
	RemoveDNS []dnsRecord `json:"remove_dns"`
	StillOpen []string    `json:"still_open"`
	// EntranceLeft says that nothing is open any more, and that the visitors'
	// entrance may run all the same. Then it costs money, and the same command
	// stops it.
	EntranceLeft bool `json:"entrance_left"`
	// Address is the reserved one, when nothing is open any more and it only
	// costs money.
	Address     string `json:"address,omitempty"`
	AddressName string `json:"address_name,omitempty"`

	never bool
	why   string
}

type closedHostname struct {
	Hostname    string `json:"hostname"`
	Application string `json:"application"`
}

// newRmResult has its lists there and empty, so a script never meets a null.
func newRmResult(instance, hostname string, never bool) publishRmResult {
	return publishRmResult{Instance: instance, Hostname: hostname, never: never, Closed: []closedHostname{}, TakenAway: []string{}, CertificateLeft: []string{},
		RemoveDNS: []dnsRecord{}, StillOpen: []string{}, ValidCertificates: []validCertificates{}}
}

type validCertificates struct {
	Application string `json:"application"`
	Count       int    `json:"count"`
	Until       string `json:"until"`
}

type dnsRecord struct {
	Name   string `json:"name"`
	Record string `json:"record"`
	Value  string `json:"value"`
}

func (r publishRmResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	line := func(format string, a ...any) { fprintf(b, format+"\n", a...) }
	switch {
	case r.never:
		line(msgRmNever, r.Instance)
	case r.NewRecord:
		line("✓ Everything public is closed on instance %q.", r.Instance)
		line("  Its route record could not be used: %s.", terminalText(r.why))
		line("  There is a new one now, with nothing open in it.")
		if r.Address == "" {
			line("  It named no reserved address. If the instance has one, it goes on costing " + addressCost + ".")
		}
	case len(r.Closed) == 0 && r.Hostname == "":
		line("Nothing was open on instance %q.", r.Instance)
	case len(r.Closed) == 0:
		line("https://%s was not open on instance %q.", r.Hostname, r.Instance)
	}
	for _, c := range r.Closed {
		line("✓ https://%s is closed on instance %q. It led to %s.", c.Hostname, r.Instance, c.Application)
	}
	if len(r.TakenAway) > 0 {
		line("  %s: no app's door, no certificate and no key any more.", strings.Join(r.TakenAway, ", "))
	}
	if len(r.CertificateLeft) > 0 {
		line("  %s: no app's door any more. The certificate is still there, because it has to be revoked first.", strings.Join(r.CertificateLeft, ", "))
	}
	if len(r.TakenAway)+len(r.CertificateLeft)+len(r.Closed) == 0 && !r.never {
		line("  Nothing of an earlier command was left in an application.")
	}
	for _, v := range r.ValidCertificates {
		line("  %s for closed hostnames of %s valid until %s at the latest.", plural(v.Count, "certificate", "certificates"), v.Application, v.Until)
	}
	if len(r.RemoveDNS) > 0 {
		line("  Remove %s, and the A record of the name too:", map[bool]string{true: "this DNS record", false: "these DNS records"}[len(r.RemoveDNS) == 1])
	}
	for _, d := range r.RemoveDNS {
		line("    %s %s %q", d.Name, d.Record, d.Value)
	}
	if len(r.StillOpen) > 0 {
		line("  Still open: %s.", strings.Join(r.StillOpen, ", "))
	}
	switch {
	case r.EntranceLeft:
		line("  "+msgRmEntrance, usdText(publicFloor().Total))
	case r.Address != "":
		line("  Nothing is public on the instance now. The reserved address %s stays, and costs "+addressCost+".", r.Address)
		line("  'farcast publish check %s' prints the block that gives it back.", r.Instance)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
