package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// The public side in 'farcast redeploy' (docs/design/concourse-p310-design.md,
// "redeploy"): what one reading of it says, when it is left alone, and what the
// plan and the question say. redeployparts.go does the work.

// publicPart is the public side of the instance as one reading has it, and what
// a redeploy does about it. The zero value is one that nobody looked at.
type publicPart struct {
	look *publicLook
	uid  string // farcast-system's, as the reader that looked read it

	unlooked *unlooked    // why the reader did not look before the question
	left     *leftAlone   // why everything stays as it is
	work     *publicWork  // what is replaced, nil when that is nothing
	images   publicImages // of work
}

// unlooked is an instance whose reader could not look before the question.
type unlooked struct {
	because string // the same at every run, because a plan binds it
	err     error  // what else there is to say, nil for nothing
	remedy  string
}

// leftAlone is a public side that the command does not touch.
type leftAlone struct {
	because string // the same at every run, because a plan binds it
	says    string // because with what changes from run to run
	kind    string
	err     error // what could not be read, nil when that is not the reason
	fine    bool  // nothing is wrong with it, so the command ends with 0
}

// publicWork is what a redeploy replaces, as one reading has it.
type publicWork struct {
	record        *routes.Document
	version       string // the record's
	to            authority.Authority
	policy        *policy.Document // FatLine's
	policyVersion string

	apps  []publishedApp
	doors []appAt // with the app's door, and without a hostname

	status            bool // the renewer's record is there
	entrance, renewer runningPart
	balancer          bool // the entrance has a load balancer
	keyless           bool // TechnoCore has no keys, so visitors cannot come in
	state             lease.State
	reason            string // of a closed one
}

// publishedApp is an application that a hostname leads to.
type publishedApp struct {
	at   appAt
	st   cluster.DeploymentState
	skip error // why it is not touched
}

// runningPart is one of the two parts that every public hostname needs.
type runningPart struct {
	there  bool
	copies int
	image  string
}

func partOf(w cluster.Workload, there bool, container string) runningPart {
	p := runningPart{there: there, copies: w.Desired}
	for _, c := range w.Containers {
		if c.Name == container {
			p.image = c.Image
		}
	}
	return p
}

// missing are the parts that have to be brought back. Nobody but farcast sets
// the renewer's number of copies, so none beside an open route means missing.
// TechnoCore stops the entrance, so that one is only missing when it is not
// there.
func (w *publicWork) missing() (entrance, renewer bool) {
	return !w.entrance.there, !w.renewer.there || w.renewer.copies == 0
}

// copies is with how many copies the entrance is applied. This command starts no
// entrance that is stopped.
func (w *publicWork) copies() int {
	switch {
	case w.entrance.there:
		return min(w.entrance.copies, 1)
	case w.state == lease.Open, w.state == lease.Resting:
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- the texts

const (
	msgPublicUnlooked = "Whether something is public on instance %q was not read, because %s. If something is, it stays as it is"
	msgPublicNothing  = "Nothing is public on instance %q, so the private tunnel is all there is to redeploy"
	msgPublicLeft     = "The public side of instance %q stays as it is: %s"
	msgPublicLeftOver = "Nothing is public on instance %q, and yet there %s: %s. This command does not update them. " +
		"'farcast publish rm %s --everything' takes them away. If somebody is opening a site at this moment, or was stopped at it, the same 'farcast publish add' goes on"

	msgPublicLeftRecord = "its route record cannot be used. 'farcast publish check %s' says why"
	msgPublicLeftRead   = "it could not be read"
	msgPublicNoFatline  = "without the instance's registry its images cannot be brought there. Run the same command without --fatline-image when the registry can be read again"

	// The reasons in TechnoCore's checkpoint.
	msgPublicNoGuard  = "TechnoCore has not written down yet how the instance stands. 'farcast world %s' shows whether it runs, and 'farcast kernel deploy %s' brings it"
	msgPublicBadGuard = "TechnoCore's checkpoint cannot be used"
	msgPublicDamaged  = msgPublicBadGuard + ": %v. A TechnoCore that runs writes a new one within some minutes, so run the same command again then. " +
		"If it stays, 'farcast logs %s %s --namespace %s' shows why TechnoCore does not start"
	msgPublicOther     = msgPublicBadGuard + ": %v. Run the same command with the farcast that brought this TechnoCore"
	msgPublicAwayGuard = "TechnoCore has not looked at the instance for more than %d minutes. 'farcast world %s' shows whether it runs, and 'farcast kernel deploy %s' brings it back"
	msgPublicOldGuard  = "TechnoCore is from before this farcast, and could not say whether new keys have arrived. Run 'farcast kernel deploy %s', and then 'farcast redeploy %s' again"
	msgPublicNotYet    = "TechnoCore has not looked at the public side since something changed there. Run the same command again in a minute"

	msgPublicAnew = "Then everything public starts anew, one part after the other: the certificate renewer, the app's door in every public application, and the visitors' entrance. " +
		"The old copy of an application or of the entrance serves visitors until the new one is ready. Do not run 'farcast run' or 'farcast publish' at the same time"
	msgPublicBlind   = "Their Services, Secrets and policies are written anew too. They were not looked at, because the instance's reader may not read them"
	msgPublicTakes   = "This can take half an hour or more. When it is stopped on the way, the same command does everything again. When the new visitors' entrance does not start, the old one is put back"
	msgPublicStays   = "%s is stopped. It gets the new door and stays stopped"
	msgPublicSkips   = "Left out: %s"
	msgPublicHalting = "The visitors' entrance is stopped. It gets the new image and stays stopped"
	msgPublicRecord  = "The certificate renewer's record is not there, and it is made again"
	msgPublicKeyless = "TechnoCore has no keys for the visitors' entrance now, and without them visitors cannot come in. It gets new ones"
	msgPublicStrange = "%s has the image %s now, and gets %s. Nothing here says which of the two is newer"
	msgPublicBrings  = "Brought back because they are not there: %s"
	msgPublicShared  = "The load balancer costs nothing more as long as the provider counts it with the one of the private tunnel"
	msgPublicNoCopy  = "The visitors' entrance comes back without a copy, because TechnoCore keeps the public side closed (%s). %s"
	msgPublicThen    = "Somebody may have taken the visitors' entrance over. After this command run 'farcast publish rekey %s', and then 'farcast publish budget %s <USD a month>'"
	msgPublicNoState = "The visitors' entrance comes back without a copy, because nobody knows whether TechnoCore keeps the public side closed. 'farcast publish budget %s <USD a month>' starts it"

	// msgDoorAlone is about an application that has the app's door while no
	// hostname leads to it.
	msgDoorAlone = "%s has the app's door, and no hostname leads to it. This command does not touch it. " +
		"If somebody is opening it at this moment, wait until that is done, because this command would stop it. If not, " + msgDoorNext

	msgDoorNowhere = "%s has the app's door, and no hostname leads to it. Somebody may be opening it at this moment. If not, "
	msgDoorNext    = "the same 'farcast publish add' goes on with it, and 'farcast publish rm' of its hostname clears it away"
)

// ---------------------------------------------------------------- one reading

// publicLister is what a redeploy reads of the public side on every path.
type publicLister interface {
	publicLooker
	kernelArgsReader
	Namespaces(context.Context) ([]string, error)
}

// publicReadWait is how long one reading may take. A cluster that does not
// answer must not keep the private tunnel from its new certificates. A first
// guess.
const publicReadWait = time.Minute

// publicBefore reads the public side before the question, as the instance's
// reader. Nothing that goes wrong here keeps the private tunnel from its new
// certificates. reg is nil when the registry cannot be read.
func (c *redeployCommand) publicBefore(ctx context.Context, env *Env, meta *config.InstanceMetadata, reg *registryAccess) publicPart {
	ctx, stop := context.WithTimeout(ctx, c.readWait)
	defer stop()
	cannot := func(because string, err error, remedy string) publicPart {
		return publicPart{unlooked: &unlooked{because: because, err: err, remedy: remedy}}
	}
	again := "Run the command again when it can"
	state, err := ungrantedReader(env.ConfigDir, meta)
	switch {
	case err != nil:
		return cannot("this machine could not tell how its reader stands", err, again)
	case state != "":
		return cannot("its reader is "+strings.ReplaceAll(state, "_", " "), nil, upperFirst(readerRemedy(state, meta)))
	}
	rd, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return cannot("its reader could not be opened", err, again)
	}
	uid, err := rd.NamespaceUID(ctx, routes.Namespace)
	if err != nil {
		err = planRead(kube.Reader, fmt.Errorf("read the instance's cluster: %w", err), meta)
		return cannot("its reader could not read the cluster", err, again)
	}
	p := c.readPublic(ctx, rd, kube.Reader, meta)
	p.uid = uid
	if p.work != nil && reg == nil {
		p.work, p.left = nil, &leftAlone{because: msgPublicNoFatline, says: msgPublicNoFatline, kind: kindCredentialMissing}
	}
	if p.look.stands() == publicOpen {
		if p.work != nil {
			p.look.running = "farcast redeploy " + meta.Name + "'"
		}
		p.look.warn(env.Err)
	}
	return p
}

// readPublic is one reading of the public side. What fails in it is a reason to
// leave the public side alone, and no error.
func (c *redeployCommand) readPublic(ctx context.Context, rd publicReader, as kube.Identity, meta *config.InstanceMetadata) publicPart {
	k := lookAtPublic(ctx, rd, as, meta, c.now())
	p := publicPart{look: &k}
	switch k.stands() {
	case publicNever:
		return p
	case publicLost, publicNotRead:
		p.left = k.leftRecord()
		return p
	case publicNothingOpen:
		p.left = k.leftOver(ctx, rd)
		return p
	}
	err := k.partsErr
	if err == nil && !k.statusThere {
		err = k.statusErr
	}
	if err != nil {
		p.left = k.leftUnread(err)
		return p
	}
	if p.left = unguarded(meta, as, k.record, k.guard, k.guardErr); p.left != nil {
		return p
	}
	if p.work, err = k.workOf(ctx, rd); err != nil {
		p.work, p.left = nil, k.leftUnread(err)
	}
	return p
}

// leftRecord is a route record that nobody can go by.
func (k *publicLook) leftRecord() *leftAlone {
	l, _ := k.recordLine()
	left := &leftAlone{because: fmt.Sprintf(msgPublicLeftRecord, k.meta.Name), says: strings.TrimSuffix(l.warning(k.meta.Name, ""), "."), kind: kindDocumentUnreadable}
	if k.damaged != nil {
		left.kind = kindOf(classified(k.damaged))
		return left
	}
	left.err = errors.Join(k.recordErr, k.unsure())
	left.because, left.kind = msgPublicLeftRead, kindOf(classified(left.err))
	return left
}

// leftUnread is a public side of which something that is needed could not be
// read.
func (k *publicLook) leftUnread(err error) *leftAlone {
	err = planRead(k.as, err, k.meta)
	return &leftAlone{because: msgPublicLeftRead, says: msgPublicLeftRead + ": " + k.failed(err), kind: kindOf(classified(err)), err: err}
}

// leftOver is what still runs although nothing is open, nil when that is
// nothing.
func (k *publicLook) leftOver(ctx context.Context, rd publicLister) *leftAlone {
	doors, err := doorsAlone(ctx, rd, k.as, k.meta, k.record)
	if err = errors.Join(k.partsErr, err); err != nil {
		return k.leftUnread(err)
	}
	var what []string
	switch {
	case k.parts[deploy.Entrance].Desired > 0:
		what = append(what, "the visitors' entrance")
	case k.balanced():
		what = append(what, "a load balancer for visitors")
	}
	if k.parts[deploy.Renewer].Desired > 0 {
		what = append(what, "the certificate renewer")
	}
	for _, at := range doors {
		what = append(what, "the app's door in "+at.String())
	}
	if len(what) == 0 {
		return nil
	}
	is := "is"
	if len(what) > 1 {
		is = "are"
	}
	says := fmt.Sprintf(msgPublicLeftOver, k.meta.Name, is, strings.Join(what, ", "), k.meta.Name)
	return &leftAlone{because: says, says: says, fine: true}
}

// unguarded is why TechnoCore could not take over new keys now, nil when it
// could. Without it the site would close some minutes after the keys changed. A
// public side that is replaced up to there would start twice.
func unguarded(meta *config.InstanceMetadata, as kube.Identity, record *routes.Document, g guardLook, err error) *leftAlone {
	left := func(kind, format string, a ...any) *leftAlone {
		says := fmt.Sprintf(format, a...)
		return &leftAlone{because: says, says: says, kind: kind}
	}
	name, seen := meta.Name, g.cp.Observed.Public
	switch {
	case err != nil:
		err = planRead(as, err, meta)
		return &leftAlone{because: msgPublicLeftRead, says: msgPublicLeftRead + ": " + err.Error(), kind: kindOf(classified(err)), err: err}
	case !g.found:
		return left(kindNotCheckpointed, msgPublicNoGuard, name, name)
	case g.unread != nil:
		l := left(kindOf(classified(g.unread)), msgPublicBadGuard)
		if l.says = fmt.Sprintf(msgPublicDamaged, g.unread, name, tcdeploy.DefaultName, tcdeploy.DefaultNamespace); l.kind == kindVersionSkew {
			l.says = fmt.Sprintf(msgPublicOther, g.unread)
		}
		return l
	case g.stale:
		return left(kindNotCheckpointed, msgPublicAwayGuard, minutes(checkpointStaleAfter), name, name)
	case g.cp.PublicVersion < kernel.PublicVersion,
		seen != nil && seen.LeaseKeys == "" && (seen.State != "" || seen.Revision >= record.Revision):
		// It names its keys, or says that it has none, from the first look at a
		// route on.
		return left(kindVersionSkew, msgPublicOldGuard, name, name)
	case seen == nil, seen.LeaseKeys == "":
		return left(kindNotCheckpointed, msgPublicNotYet)
	}
	return nil
}

// workOf reads what is replaced. Beside k it needs FatLine's policy and every
// application that a hostname leads to.
func (k *publicLook) workOf(ctx context.Context, rd publicReader) (*publicWork, error) {
	entrance, there := k.parts[deploy.Entrance]
	w := &publicWork{record: k.record, version: k.version, status: k.statusThere,
		entrance: partOf(entrance, there, deploy.EntranceContainer)}
	renewer, there := k.parts[deploy.Renewer]
	w.renewer = partOf(renewer, there, deploy.RenewerContainer)
	w.state, w.reason = k.guard.site()
	carrier := k.guard.cp.Observed.PublicCarrier
	w.balancer = carrier == string(kernel.CarrierLoadBalancer) || carrier == string(kernel.CarrierUnobserved)
	w.keyless = k.guard.cp.Observed.Public.LeaseKeys == kernel.NoLeaseKeys

	var err error
	if w.to, err = authority.ByAccount(k.record.ACMEAccount); err != nil {
		return nil, err
	}
	if w.policy, w.policyVersion, err = readEgressPolicyAt(ctx, rd); err != nil {
		return nil, err
	}
	for _, at := range appsOf(openPaths(k.record, "")) {
		st, err := rd.DeploymentState(ctx, at.namespace, at.app)
		if err != nil {
			return nil, fmt.Errorf("read the application %s: %w", at, err)
		}
		a := publishedApp{at: at, st: st}
		_, a.skip = withNewDoor(k.record, at, st)
		w.apps = append(w.apps, a)
	}
	if w.doors, err = doorsAlone(ctx, rd, k.as, k.meta, k.record); err != nil {
		return nil, err
	}
	return w, nil
}

// withNewDoor is a published application as it runs, with the door that the
// record names. The number of copies is left out, so one that is stopped stays
// stopped. An error says why farcast does not touch it.
func withNewDoor(record *routes.Document, at appAt, st cluster.DeploymentState) (translate.Workload, error) {
	w, err := liveWorkload(at.namespace, at.app, st)
	if err != nil {
		return w, err
	}
	if !slices.ContainsFunc(pathsTo(record, at), func(p routes.Path) bool { return p.Origin == st.Origin }) {
		return w, fmt.Errorf("%s comes from another repository, or from another deployment of the same one, than the one that was opened. "+
			"'farcast publish rm' closes its hostname, and 'farcast publish add' opens it for the new one", at)
	}
	w.Door = &translate.Door{Image: record.DoorImage, Replaced: record.Replaced}
	return w, nil
}

// doorsAlone are the applications that have the app's door while no hostname
// leads to them. Somebody is opening them, or stopped doing so.
func doorsAlone(ctx context.Context, rd publicLister, as kube.Identity, meta *config.InstanceMetadata, record *routes.Document) ([]appAt, error) {
	present, err := existingNamespaces(ctx, rd)
	if err != nil {
		return nil, err
	}
	args, _, err := rd.ContainerArgs(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, tcdeploy.DefaultName)
	if err != nil {
		return nil, fmt.Errorf("read TechnoCore's settings: %w", err)
	}
	listed, err := kernelNamespaces(ctx, rd)
	if err != nil {
		return nil, fmt.Errorf("read which namespaces TechnoCore meters: %w", err)
	}
	// Nothing is opened in a namespace that TechnoCore does not meter.
	there, _ := partitionByExistence(present, meteredWith(&config.InstanceMetadata{}, args, listed))
	var out []appAt
	for _, ns := range there {
		deployments, err := deploymentsIn(ctx, rd, ns)
		if err != nil {
			err = fmt.Errorf("list the workloads in %q: %w", ns, err)
			if as == kube.Reader {
				err = &readerPhaseError{namespaceRefused(err, meta.Name, ns, meta)}
			}
			return nil, err
		}
		for _, w := range deployments {
			at := appAt{ns, w.Name}
			if len(pathsTo(record, at)) == 0 && slices.ContainsFunc(w.Containers, func(c cluster.WorkloadContainer) bool { return c.Name == translate.DoorContainer }) {
				out = append(out, at)
			}
		}
	}
	slices.SortFunc(out, compareApps)
	return out, nil
}

// ---------------------------------------------------------------- the plan

// identity is who read the cluster for the plan.
func (p publicPart) identity() (identity, uid string) {
	if p.look == nil {
		return "none", ""
	}
	return "reader", p.uid
}

// facts are what the plan says about the public side.
func (p publicPart) facts(meta *config.InstanceMetadata) ([]plan.Fact, error) {
	switch {
	case p.work != nil:
		return p.work.facts(meta, p.images)
	case p.look != nil && p.left == nil:
		return []plan.Fact{noticeFact(fmt.Sprintf(msgPublicNothing, meta.Name))}, nil
	}
	if line := p.sentence(meta); line != "" {
		return []plan.Fact{noticeFact(line)}, nil
	}
	return nil, nil
}

// sentence is what is said about a public side that this command does not touch,
// "" when there is nothing to say.
func (p publicPart) sentence(meta *config.InstanceMetadata) string {
	switch {
	case p.unlooked != nil:
		return fmt.Sprintf(msgPublicUnlooked, meta.Name, p.unlooked.because)
	case p.left != nil && p.left.fine:
		return p.left.because
	case p.left != nil:
		return fmt.Sprintf(msgPublicLeft, meta.Name, p.left.because)
	}
	return ""
}

// seen is what is said beside the plan, because it can be another thing at the
// next run.
func (p publicPart) seen() []string {
	switch {
	case p.unlooked != nil && p.unlooked.err != nil:
		return []string{p.unlooked.err.Error()}
	case p.left != nil && p.left.says != p.left.because:
		return []string{p.left.says}
	}
	return nil
}

// facts are the plan of what is replaced, rendered with fixed keys.
func (w *publicWork) facts(meta *config.InstanceMetadata, images publicImages) ([]plan.Fact, error) {
	var out []plan.Fact
	restarts := func(component string) {
		out = append(out, plan.RestartFact{Type: plan.TypeRestart, Component: component, Because: plan.RestartReplaced})
	}
	for _, a := range w.apps {
		if a.skip == nil && !stoppedApplication(a.st) {
			restarts(a.at.String())
		}
	}
	entranceGone, renewerGone := w.missing()
	if !renewerGone {
		restarts(deploy.Renewer)
	}
	if !entranceGone && w.copies() > 0 {
		restarts(deploy.Entrance)
	}
	for _, r := range w.runs(images) {
		out = append(out, r.fact(meta))
	}
	writes, err := w.writes(images)
	if err != nil {
		return nil, err
	}
	out = append(out, writes...)
	if cost, there := w.cost(meta); there {
		out = append(out, cost)
	}
	for _, line := range w.sentences(meta, images) {
		out = append(out, noticeFact(line))
	}
	return out, nil
}

// writes are every write in its order, and the keys that they need.
func (w *publicWork) writes(images publicImages) ([]plan.Fact, error) {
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
	next, err := w.record.Next(routes.Replace(images.door.planTarget()))
	if err != nil {
		return nil, err
	}
	keys, err := planKeys(w.to)
	if err != nil {
		return nil, err
	}
	credential, err := placeholderCredential(routes.Namespace, deploy.Renewer)
	if err != nil {
		return nil, err
	}

	apply(w.version)(routes.RenderConfigMap(next, w.version))
	if !w.status {
		empty, err := certstatus.EmptyConfigMap()
		if err != nil {
			return nil, err
		}
		out = append(out, kernelRecord{routes.CertificatesConfigMap, empty}.fact())
	}
	mint(plan.MintEgressCredential, routes.Namespace+"/"+deploy.Renewer)
	apply(w.policyVersion)(fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, withRenewer(w.policy, credential, w.to), w.policyVersion))
	apply("")(deploy.RenderEgress(credential))
	apply("")(deploy.RenderRenewer(deploy.RenewerConfig{Image: images.renewer.planTarget(), Copies: 1, Replaced: next.Replaced}))
	for _, a := range w.apps {
		if a.skip != nil {
			continue
		}
		app, err := withNewDoor(next, a.at, a.st)
		if err != nil {
			return nil, err
		}
		apply("")(deploy.RenderCertificate(a.at.namespace, a.at.app, app.Deployment))
		apply("")(translate.RenderWorkload(app))
		apply("")(translate.RenderDoorService(a.at.namespace, a.at.app, app.Deployment))
	}
	mint(plan.MintLeaseKeys, routes.Namespace)
	apply("")(deploy.RenderLeaseKeys(keys.lease))
	apply("")(entranceAnew(next, images.entrance.planTarget(), w.copies()))
	return out, failed
}

func entranceAnew(record *routes.Document, image string, copies int) ([]byte, error) {
	return deploy.RenderEntrance(deploy.EntranceConfig{Image: image, Copies: copies, Replaced: record.Replaced,
		Address: record.Address, AddressName: record.AddressName})
}

// cost is what comes back and costs money, when something does. The load
// balancer is no line of it: an instance that can be redeployed has one for its
// tunnel, and the provider's price for that one covers both.
func (w *publicWork) cost(meta *config.InstanceMetadata) (f plan.CostFact, there bool) {
	entranceGone, renewerGone := w.missing()
	var lines []standingLine
	for _, it := range publicFloor().Items {
		c := plan.StandingCost{Name: it.Name, What: it.Why, Replicas: 1}
		switch {
		case it.Name == floorEntrance && entranceGone && w.copies() > 0:
			c.CPUMilli = int64(deploy.EntranceRequestCPUMilli + deploy.MeterRequestCPUMilli)
			c.MemMiB = int64(deploy.EntranceRequestMemMiB + deploy.MeterRequestMemMiB)
		case it.Name == floorRenewer && renewerGone:
			c.CPUMilli, c.MemMiB = int64(deploy.RenewerRequestCPUMilli), int64(deploy.RenewerRequestMemMiB)
		default:
			continue
		}
		lines = append(lines, standingLine{monthlyUSD: pricing.PodMonthlyUSD(int(c.CPUMilli), int(c.MemMiB)), cost: c})
	}
	if lines == nil {
		return f, false
	}
	return withStanding(floorCost(meta, floorFull(meta).with(publicFloor())), lines...), true
}

// sentences are what the plan and the question say in words.
func (w *publicWork) sentences(meta *config.InstanceMetadata, images publicImages) []string {
	out := []string{msgPublicAnew, msgPublicTakes, msgPublicBlind}
	for _, a := range w.apps {
		switch {
		case a.skip != nil:
			out = append(out, fmt.Sprintf(msgPublicSkips, a.skip))
		case stoppedApplication(a.st):
			out = append(out, fmt.Sprintf(msgPublicStays, a.at))
		}
	}
	entranceGone, renewerGone := w.missing()
	var back []string
	if entranceGone {
		back = append(back, "the visitors' entrance")
	}
	if renewerGone {
		back = append(back, "the certificate renewer")
	}
	if !w.balancer {
		back = append(back, "the load balancer for visitors")
	}
	if back != nil {
		out = append(out, fmt.Sprintf(msgPublicBrings, strings.Join(back, ", ")))
	}
	if !w.balancer {
		out = append(out, msgPublicShared)
	}
	switch {
	case entranceGone && w.state == lease.Closed:
		next := reopening(meta.Name, w.reason)
		if w.reason == kernel.StopReasonPublicMeter {
			next = fmt.Sprintf(msgPublicThen, meta.Name, meta.Name) // this command is its first step
		}
		out = append(out, fmt.Sprintf(msgPublicNoCopy, terminalText(kernel.StopReasonText(w.reason)), next))
	case entranceGone && w.copies() == 0:
		out = append(out, fmt.Sprintf(msgPublicNoState, meta.Name))
	case w.copies() == 0:
		out = append(out, msgPublicHalting)
	}
	if w.keyless {
		out = append(out, msgPublicKeyless)
	}
	if !w.status {
		out = append(out, msgPublicRecord)
	}
	for _, r := range w.runs(images) {
		gets := r.dec.planTarget()
		if r.dec.builds() {
			gets = "a source build of " + terminalText(r.dec.source.dir)
		}
		if r.image != "" && r.image != gets && r.image != meta.SystemImages[r.dec.component.Name].Image {
			out = append(out, fmt.Sprintf(msgPublicStrange, r.what, terminalText(r.image), gets))
		}
	}
	for _, at := range w.doors {
		out = append(out, fmt.Sprintf(msgDoorAlone, at))
	}
	return out
}

// runningImage is one of the three images as it runs now, and what takes its
// place.
type runningImage struct {
	what, image string
	dec         imageDecision
}

func (w *publicWork) runs(images publicImages) []runningImage {
	return []runningImage{
		{"The app's door", w.record.DoorImage, images.door},
		{"The visitors' entrance", w.entrance.image, images.entrance},
		{"The certificate renewer", w.renewer.image, images.renewer},
	}
}

// fact is the image in the plan. What runs today is what the cluster says: this
// machine notes an image when it is pushed, and the command may have stopped
// before anything ran with it.
func (r runningImage) fact(meta *config.InstanceMetadata) plan.ImageFact {
	f := r.dec.imageFact(meta)
	noted := f.Current
	if f.Current = nil; r.image != "" {
		f.Current = &plan.ImageCurrent{Image: r.image}
	}
	if noted != nil && noted.Image == r.image {
		f.Current = noted
	}
	return f
}

const (
	msgRedeployQuestion = "Re-apply FatLine's workload now?"
	msgRedeployAll      = "Re-apply FatLine's workload now, and then start everything public anew?"
	msgRedeployCosts    = "Re-apply FatLine's workload now, and then start everything public anew? What comes back costs about %s a month."
)

// asks shows what the command does about the public side, and returns the
// question.
func (p publicPart) asks(w io.Writer, meta *config.InstanceMetadata) (string, error) {
	if p.work == nil {
		if line := p.sentence(meta); line != "" {
			for _, s := range append([]string{line + "."}, p.seen()...) {
				fprintln(w, terminalText(s))
			}
		}
		return msgRedeployQuestion, nil
	}
	facts, err := p.facts(meta)
	if err != nil {
		return "", err
	}
	printFacts(w, meta.Name, facts)
	if cost, there := p.work.cost(meta); there {
		return fmt.Sprintf(msgRedeployCosts, money(cost.Currency, cost.StandingMonthCents)), nil
	}
	return msgRedeployAll, nil
}

// upperFirst is s as the beginning of a sentence.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
