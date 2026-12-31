package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/deploy"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// One plan of the whole FarCast (the wizard's W5b,
// docs/design/install-wizard-design.md §5.14): the cluster, FatLine with its
// load balancer, the reader, TechnoCore and DataSphere, or those of them that
// the instance's record does not show up yet (installwhole.go). It is the
// four commands' own plans, each made from a copy of the record as the parts
// before it will leave it, and joined into one list of facts under one
// digest; and, where it deploys the keyholder, the opening of the storage. The
// run (installwholerun.go) executes the decisions prepared here and plans no
// part a second time.
//
// No plan here names the project's number, as none of install's does. This
// file imports no devicekey, as installplan.go does not.

// costWhatWholeCluster is the cluster's line in the whole plan, where the
// instance's other parts have lines of their own: emptyClusterMonthlyUSD's,
// a modelled figure.
const costWhatWholeCluster = "the cluster itself (modelled, not measured)"

// numberPlaceholder stands in a plan where the project's number does.
const numberPlaceholder = "farcast-placeholder:project_number"

// The whole plan's blocks and failures.
const (
	msgWholeRoutes = "instance %q's reader or writer is not on the certificate route, so install cannot finish it: " +
		"'farcast connect %s', 'farcast reader init %s' with the steps it prints, 'farcast kernel deploy %s' and 'farcast storage deploy %s' do, " +
		"and each deploy has its own plan"
	// msgWholeReaderFirst is an instance whose cluster may hold what only a
	// reader can tell, and that has none granted.
	msgWholeReaderFirst = "instance %q's record names a kernel, a bucket or a keyholder, and shows no reader granted that could look at them, " +
		"so install cannot plan what is still missing: 'farcast reader grant %s' grants one, " +
		"and after it 'farcast install --name %s' plans the rest; without a terminal both take --plan and then --confirm"
	msgWholeNamespaceMoved = "the namespace %s of instance %q was replaced while its plan was made; this run changed nothing: try again"
)

// The whole plan's notices.
const (
	msgWholeLate = "Not known yet: %s. The provider gives them, or farcast draws them, while the run is under way. " +
		"farcast uses only what this run has made or this plan names, and stops otherwise."
	msgWholeNumber = "This plan does not show the project's number: " + numberPlaceholder + " stands for it, " +
		"and the run uses the number that this machine keeps for the instance."
	msgWholeNotCounted = "No figure here counts what depends on use: the images in the registry, what the bucket stores, and traffic."
	msgWholeBills      = "This instance bills already, and does until 'farcast release %s' deletes it."
	msgWholeAdopted    = "The cluster that is there bills already, or does as soon as it runs, until 'farcast release %s' deletes it."
	// msgWholeBucket, msgWholeKeyring and msgWholeKeyLoss are what the run's
	// mint would say of the bucket and the keyring it makes (reportSession):
	// under --events nobody sees that.
	msgWholeBucket  = "The bucket is made with soft delete disabled, by design: a delete there is immediate and final."
	msgWholeKeyring = "The keyring that opens the storage is made on this machine alone, as keys.yaml in the instance's directory. " +
		"Once it is there, copy that directory somewhere offline, as for the instance's CA key."
	msgWholeKeyLoss = "WARNING: " + datasphere.KeyLossWarning
	// What is said of the opening of the storage: where the keys go and who
	// runs the machines there, that a new FarCast has none to send, and that a
	// restart locks a replica again.
	msgWholeUnseal = "Opening the storage: the working keys go from this machine, over the instance's own tunnel, " +
		"into the memory of DataSphere's keyholder in the cluster, and are written nowhere there. " +
		"The provider runs the machines that memory is in. " +
		"The master keys, which the working keys are made from, are not sent."
	msgWholeUnsealNone = "A new FarCast has no application yet, so no working key is sent now: " +
		"the keyholder is opened empty, and 'farcast run' sends it each application's."
	// msgWholeUnsealLate is msgWholeUnsealNone where the cluster is up already:
	// an application that ran before there was a keyholder has no identity in
	// the storage.
	msgWholeUnsealLate = "No application has working keys yet, so none is sent now: " +
		"the keyholder is opened empty, and 'farcast run' sends it each application's. " +
		"An application that runs already needs 'farcast run' once more before it can use the storage."
	msgWholeRelock = "A replica that restarts is locked again. 'farcast storage unseal %s' opens it."
	// msgWholeKeysElsewhere is a keyholder that this machine cannot open.
	msgWholeKeysElsewhere = "The storage keys of %q are not on this machine, so this install cannot open the storage. " +
		"'farcast storage key import' brings them from the machine that has them, and then 'farcast storage unseal %s' opens it."
)

// wholeCommands are the four commands whose plans the whole is made of, with
// none of their flags given.
type wholeCommands struct {
	connect *connectCommand
	reader  *readerGrantCommand
	kernel  *kernelDeployCommand
	storage *storageDeployCommand
}

func newWholeCommands() wholeCommands {
	return wholeCommands{connect: newConnectCommand(), reader: &readerGrantCommand{}, kernel: &kernelDeployCommand{}, storage: &storageDeployCommand{}}
}

// prepare gives each command its defaults. The whole applies the keyholder's
// bucket grant itself, so its plan always holds it.
func (c wholeCommands) prepare(env *Env) {
	c.connect.prepare(env)
	c.reader.prepare(env)
	c.kernel.prepare(env)
	c.storage.prepare(env)
	c.storage.grantBucket = true
}

// deployers are the three of the commands that deploy an image.
func (c wholeCommands) deployers() []*fatlineDeployer {
	return []*fatlineDeployer{&c.connect.fatlineDeployer, &c.kernel.deployer, &c.storage.deployer}
}

// wholeImages are the components whose images the whole deploys: FatLine with
// Shrike beside it, TechnoCore and the keyholder.
var wholeImages = []components.Component{components.FatLine, components.Shrike, components.TechnoCore, components.Datasphered}

// precheck refuses a farcast whose carried components it must not push, or
// that carries some and not all that the whole deploys, before anything is
// planned: a cluster made first would bill for nothing. Only a release that
// was not built whole lacks one, and decideCarried would refuse it at that
// part.
func (c wholeCommands) precheck() error {
	for _, d := range c.deployers() {
		if err := d.precheck(); err != nil {
			return &notReleaseError{strings.TrimSuffix(err.Error(), msgOrSource) + msgMadeNothing}
		}
		if !d.carried.Embedded() {
			continue
		}
		for _, image := range wholeImages {
			if _, ok := d.carried.Lookup(image.Name); !ok {
				return &notReleaseError{fmt.Sprintf(msgNotAllCarried, image.Name) + msgMadeNothing}
			}
		}
	}
	return nil
}

// msgNotAllCarried is a farcast that carries FarCast's components without the
// one named.
const msgNotAllCarried = "this farcast carries FarCast's components without its %s, so it was not built whole: use a release farcast that carries them all"

// What a farcast that carries no components lacks to build them.
const (
	msgInstallNoSource = "this farcast was built from source and carries no images of FarCast's parts, and there is no farcast checkout here to build them from" +
		msgMadeNothing + ": run it from a checkout, or use a release farcast"
	msgInstallNoGo = "this farcast was built from source and must compile FarCast's parts, and it found no Go here that it can use%s" +
		msgMadeNothing + ": install Go, or use a release farcast"
	// msgMadeNothing is in every refusal of a farcast that cannot make the
	// parts. install --check, which never makes anything, leaves it out.
	msgMadeNothing = "; this run made nothing"
)

// Where this farcast has FarCast's own parts from (partsVerdict), as install
// --check says it.
const (
	partsCarried      = "carried"       // it carries them, as a release does
	partsNotRelease   = "not_release"   // it carries them, and precheck refuses them: one is missing, or they are not to be pushed
	partsFromCheckout = "from_checkout" // it carries none, and there is a checkout here to compile them from
	partsNoSource     = "no_source"     // it carries none, and there is no checkout here
)

// partsVerdict says whether this farcast can make FarCast's parts, as one of
// the parts* words: with the checkout it would compile them from for
// partsFromCheckout, and with the refusal for partsNotRelease and
// partsNoSource. install --check gives the word, and a new install and every
// plan of the whole refuse by the same rule. It reads this machine's files
// alone and runs nothing, so whether there is a Go to compile with is
// canMake's to say.
func (c wholeCommands) partsVerdict() (verdict, checkout string, refusal error) {
	d := &c.connect.fatlineDeployer
	if d.carried.Embedded() {
		if err := c.precheck(); err != nil {
			return partsNotRelease, "", err
		}
		return partsCarried, "", nil
	}
	checkout, err := d.findSource("")
	if err != nil {
		return partsNoSource, "", errors.New(msgInstallNoSource)
	}
	return partsFromCheckout, checkout, nil
}

// canMake refuses a farcast that cannot make FarCast's parts: one that
// partsVerdict refuses, or one that must compile them and has no Go for it. A
// new install asks before it makes a key, since its plan comes only once the
// setup is made and pasted.
func (c wholeCommands) canMake(ctx context.Context) error {
	verdict, checkout, err := c.partsVerdict()
	if err != nil || verdict != partsFromCheckout {
		return err
	}
	if _, err := c.connect.findToolchain(ctx, os.Environ(), checkout); err != nil {
		return fmt.Errorf(msgInstallNoGo, " ("+terminalText(err.Error())+")")
	}
	return nil
}

// preparedWhole is what the plan of the whole decided, for the run. A part
// that is nil or false is none of the plan's. It holds no copy of the
// record: work.meta is the record as this machine has it, or as the hand-off
// would write it.
type preparedWhole struct {
	// work is the install the plan is of, with the state of its name as the
	// plan read it and this machine's anchors' ends.
	work *installWork
	// missing are the parts the record does not show up, as missingParts
	// names and orders them. The cluster is made or taken where it holds
	// floorCluster.
	missing []string
	// clusterRead says that the plan read the cluster, as the instance's
	// reader; systemUID is farcast-system's uid as it was read then, which
	// the plan binds, and "" where the namespace is not there or was not
	// read.
	clusterRead bool
	systemUID   string
	// connect is FatLine and its load balancer, a first deploy or a resume.
	connect *preparedConnect
	// reader is the reader's RBAC, its verification and its read of the
	// registry (reader.grants).
	reader *preparedReaderGrant
	// readRepository is the grant of the registry alone, in the reader's
	// place: a reader that is granted, whose read of it is not recorded.
	readRepository bool
	kernel         *preparedKernelDeploy
	// storage's identity is the one FatLine's part decided, or this
	// machine's. Where that part mints it, the run decides it again after
	// that part and before this one.
	storage *preparedStorageDeploy
	// readBucket is the reader's grant on the bucket, made last: on the
	// bucket the run makes, or on the one the record names.
	readBucket bool
	// readerEmail is the reader that every grant above is made to; "" where
	// there is none.
	readerEmail string
	// opens is the opening of the storage, the run's last step, and
	// applications those whose keys go with it. Only a plan that deploys the
	// keyholder holds it: to open any other is 'storage unseal'.
	opens        bool
	applications []string
}

// wholeOf is the install of name that its whole plan is of: what planOf
// knows, and an instance whose cluster is up and that lacks another part. A
// name with nothing missing is refused, whatever its identities' routes, and
// so is a record that is no running instance's.
func wholeOf(dir config.Dir, name string, st nameState) (*installWork, error) {
	if st.state() != stateRecorded {
		return planOf(dir, name, st)
	}
	taken := nameRefused(name, st)
	meta, err := loadRecord(dir, name)
	if err != nil {
		return nil, taken
	}
	if recordNamed(meta, name) != nil {
		return nil, taken
	}
	switch {
	case meta.Status != config.InstanceRunning && meta.Status != config.InstanceUnreachable:
		return nil, taken
	case len(missingParts(meta)) == 0:
		return nil, withKind(kindNameTaken, fmt.Errorf(msgInstallWhole, name, name, name))
	}
	return &installWork{name: name, st: st, recorded: true, meta: meta, setup: setupOfRecord(meta)}, nil
}

// certificateRoutes reports whether both of meta's roles are on the
// certificate route, the one that install makes a whole FarCast on.
func certificateRoutes(meta *config.InstanceMetadata) bool {
	return routeOf(meta, config.RoleWriter) == config.RouteCertificate && routeOf(meta, config.RoleReader) == config.RouteCertificate
}

// readerReads reports whether meta shows its reader verified, on the scope
// farcast grants now, which is when a plan may read the cluster.
func readerReads(meta *config.InstanceMetadata) bool {
	return meta.Reader != nil && !meta.Reader.GrantedAt.IsZero() && meta.Reader.Scope == readerScopeMetered
}

// whole is the plan of every part w lacks: the decisions prepared for the
// run, and the bound facts. A blocked plan holds no facts and prepares
// nothing. It reads this machine's files; at the provider, while the cluster
// is missing, whether one is there; and, only as a reader that is granted,
// what the four commands' plans read there and in the cluster. It writes
// nothing but the reader's renewed leaf.
//
// The plan says that it read the cluster only once it did, so one blocked
// before that never says that the namespace farcast-system is absent.
func (w *installWork) whole(ctx context.Context, env *Env, c wholeCommands) (preparedWhole, plan.Bound, error) {
	if err := c.precheck(); err != nil {
		return preparedWhole{}, plan.Bound{}, err
	}
	u := wholeBuild{env: env, c: c, p: preparedWhole{work: w}}
	err := u.build(ctx)
	identity := "none"
	if u.p.clusterRead {
		identity = "reader"
	}
	b, err := w.bound(identity, u.p.systemUID, append(u.facts, u.notices...), err)
	if err != nil {
		return preparedWhole{}, plan.Bound{}, err
	}
	if len(b.Blocked) > 0 {
		// A part's block can carry the provider's words, which may name the
		// project by its number.
		if id := w.meta.Identity; id != nil && id.ProjectNumber != "" {
			b.Blocked[0].Message = strings.ReplaceAll(b.Blocked[0].Message, id.ProjectNumber, numberPlaceholder)
		}
		return preparedWhole{}, b, nil
	}
	return u.p, b, nil
}

// wholeReady checks what this machine knows of w before anything is sent. An
// instance whose cluster is up must be one that install can finish: both
// roles on the certificate route, and their keys here.
func (w *installWork) wholeReady(env *Env) (installKeys, error) {
	if w.st.state() != stateRecorded {
		return w.ready(env.ConfigDir)
	}
	name := w.name
	if !certificateRoutes(w.meta) {
		return installKeys{}, stateBlock(msgWholeRoutes, name, name, name, name, name)
	}
	if err := writerReadyHere(env, w.meta); err != nil {
		return installKeys{}, keysBlock(err)
	}
	keys, err := openInstallKeys(env.ConfigDir, name, true)
	if err != nil {
		return installKeys{}, keysBlock(err)
	}
	if w.ends, err = keys.anchorEnds(time.Now()); err != nil {
		return installKeys{}, keysBlock(err)
	}
	return keys, nil
}

// wholeBuild makes one plan of the whole. The parts' plans are given copies
// of the record, each made and dropped in the method that prepares the part:
// none is saved, kept, or shown to planGoogleFor, which asks what the record
// itself says that the reader may read.
type wholeBuild struct {
	env *Env
	c   wholeCommands
	p   preparedWhole
	// kernelReads and storageReads are what TechnoCore's and DataSphere's
	// plans read the cluster through, and repository and bucket who reads
	// those at the provider.
	kernelReads        kernelPlanReader
	storageReads       keyholderPlanReader
	repository, bucket planGoogle
	// ca is the instance's CA for the keyholder's leaf: FatLine's part's, or
	// this machine's.
	ca func() (identityDecision, error)
	// facts and notices are the parts' so far, each stated once; numbered
	// says that one of them held the project's number.
	facts, notices []plan.Fact
	numbered       bool
}

// lacks reports whether the record does not show one of parts up.
func (u *wholeBuild) lacks(parts ...string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(u.p.missing, part) })
}

// build prepares each missing part in the run's order: the cluster, FatLine
// with its address, the reader, TechnoCore, DataSphere, the reader's read of
// the bucket, and the opening of the storage.
func (u *wholeBuild) build(ctx context.Context) error {
	w := u.p.work
	keys, err := w.wholeReady(u.env)
	if err != nil {
		return err
	}
	u.p.missing = missingParts(w.meta)
	u.facts = []plan.Fact{wholeCost(w.meta, u.p.missing)}
	if err := u.open(ctx); err != nil {
		return err
	}
	if u.lacks(floorCluster) {
		facts, notices, err := w.clusterFacts(ctx, keys)
		if err != nil {
			return err
		}
		u.add(facts...)
		u.add(notices...)
	}
	if u.lacks(floorCluster, floorCarrier, floorFatLine) {
		if err := u.fatline(ctx); err != nil {
			return err
		}
	}
	if err := u.reader(ctx); err != nil {
		return err
	}
	if u.lacks(floorTechnoCore) {
		if err := u.kernel(ctx); err != nil {
			return err
		}
	}
	if u.lacks(floorKeyholder) {
		if err := u.storage(ctx); err != nil {
			return err
		}
	}
	if err := u.readersBucket(); err != nil {
		return err
	}
	if err := u.opening(); err != nil {
		return err
	}
	u.lastNotices()
	return nil
}

// open settles who reads for the parts' plans. A reader that is granted
// reads the cluster, and at the provider what the record shows it may; it
// reads farcast-system's uid first, which every part's plan must meet again.
// Before that nobody reads. Where FatLine was never deployed, or the record
// names no kernel, bucket or keyholder, the cluster holds nothing of theirs
// (firstDeploys): a bucket alone is what 'storage cp' makes. Otherwise what it
// holds cannot be told, and the plan is blocked.
func (u *wholeBuild) open(ctx context.Context) error {
	meta, name := u.p.work.meta, u.p.work.name
	if !readerReads(meta) || u.lacks(floorCluster) {
		if meta.FatLineDeployed && (meta.Kernel != nil || meta.Keyholder != nil || meta.Storage != nil && meta.Storage.Bucket != "") {
			return stateBlock(msgWholeReaderFirst, name, name, name)
		}
		u.kernelReads, u.storageReads = firstDeploys{}, firstDeploys{}
		u.repository = planGoogle{who: googleUnread, state: readerNotGranted, res: resourceRepository}
		u.bucket = planGoogle{who: googleUnread, state: readerNotGranted, res: resourceBucket}
		return nil
	}
	var err error
	if u.repository, err = planGoogleFor(u.env.ConfigDir, meta, kube.Reader, roleConsent{}, resourceRepository); err != nil {
		return keysBlock(err)
	}
	if u.bucket, err = planGoogleFor(u.env.ConfigDir, meta, kube.Reader, roleConsent{}, resourceBucket); err != nil {
		return keysBlock(err)
	}
	ref := clusterRef{Dir: u.env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: u.env.Err}
	if u.kernelReads, err = u.c.kernel.newPlanReader(ref); err != nil {
		return keysBlock(err)
	}
	if u.storageReads, err = u.c.storage.newPlanReader(ref); err != nil {
		return keysBlock(err)
	}
	uid, err := u.kernelReads.NamespaceUID(ctx, tcdeploy.DefaultNamespace)
	if err != nil {
		return keysBlock(planRead(kube.Reader, fmt.Errorf("read the uid of the instance's %s namespace: %w", tcdeploy.DefaultNamespace, err), meta))
	}
	u.p.clusterRead, u.p.systemUID = true, uid
	return nil
}

// fatline prepares FatLine and its load balancer: 'connect' as a first deploy
// or, where FatLine is up and its address is not recorded, as a resume. The
// identity it decided is the keyholder's too, over the placeholder CA where
// it is to be minted, which no run can deploy.
func (u *wholeBuild) fatline(ctx context.Context) error {
	name, ahead := u.p.work.name, *u.p.work.meta
	if ahead.Carrier != nil && ahead.Carrier.Endpoint == "" {
		ahead.Carrier = nil
	}
	id, err := decideIdentity(u.env, name, false)
	if err != nil {
		return keysBlock(err)
	}
	reg, err := u.c.connect.registryForPlan(ctx, u.env, name, &ahead, consentPlan, installPlanCommand, u.repository)
	if err != nil {
		return keysBlock(err)
	}
	p, b, err := u.c.connect.plan(ctx, u.env, &ahead, id, reg)
	if err := u.join(b, err, reg, &ahead); err != nil {
		return err
	}
	u.p.connect = &p
	u.ca = func() (identityDecision, error) {
		return identityDecision{mint: id.mint, caCertPEM: placeholderMTLS(name, id).CACertPEM}, nil
	}
	return nil
}

// reader prepares the reader: 'reader grant' whole where it is not granted,
// and its read of the registry alone where only that is not recorded. The
// registry is the recorded one, or the one that the cluster's and FatLine's
// parts ensure before it. A record that names none beside a FatLine that is
// up is no run's of farcast: the plan after this one grants it there.
func (u *wholeBuild) reader(ctx context.Context) error {
	ahead := *u.p.work.meta
	if u.p.connect != nil && registryPrefix(&ahead) == "" {
		ahead.Registry = &config.Registry{Prefix: registryTarget(&ahead)}
	}
	if !u.p.clusterRead {
		p, b, err := u.c.reader.plan(ctx, u.env, &ahead)
		if err := u.join(b, err, nil, &ahead); err != nil {
			return err
		}
		u.p.reader, u.p.readerEmail = &p, p.email
		return nil
	}
	if recorded, granted, _ := readerTarget(&ahead, resourceRepository); recorded == "" || recorded == granted {
		return nil
	}
	u.p.readRepository = true
	return u.grants(&ahead, resourceRepository)
}

// kernel prepares TechnoCore, with the reader bound beside it as its own
// part leaves it.
func (u *wholeBuild) kernel(ctx context.Context) error {
	name, ahead := u.p.work.name, *u.p.work.meta
	reader := *ahead.Reader
	reader.Scope = readerScopeMetered
	ahead.FatLineDeployed, ahead.Reader = true, &reader
	if ahead.CostLimit.Amount <= 0 {
		return fmt.Errorf(msgKernelNoLimit, name)
	}
	knobs, err := u.c.kernel.knobs(&ahead)
	if err != nil {
		return err
	}
	if err := wholeSecondKnobs(name, knobs); err != nil {
		return err
	}
	p, b, err := u.c.kernel.plan(ctx, u.env, &ahead, u.kernelReads, knobs, kube.Reader, u.repository)
	if err := u.join(b, err, p.reg, &ahead); err != nil {
		return err
	}
	u.p.kernel = &p
	return nil
}

// storage prepares DataSphere: the bucket and its keyring, the keyholder, and
// the keyholder's grant on the bucket.
func (u *wholeBuild) storage(ctx context.Context) error {
	name, ahead := u.p.work.name, *u.p.work.meta
	ahead.FatLineDeployed = true
	ca := u.ca
	if ca == nil {
		ca = func() (identityDecision, error) { return decideIdentity(u.env, name, true) }
	}
	p, b, err := u.c.storage.plan(ctx, u.env, &ahead, u.storageReads, kube.Reader, u.repository, u.bucket, ca)
	if err := u.join(b, err, p.reg, &ahead); err != nil {
		return err
	}
	u.p.storage = &p
	return nil
}

// readersBucket prepares the reader's grant on the bucket: the one that
// DataSphere's part makes, or the one the record names where it does not show
// the reader granted it.
func (u *wholeBuild) readersBucket() error {
	ahead := *u.p.work.meta
	if s := u.p.storage; s != nil && s.mintsStorage {
		ahead.Storage = &config.Storage{Bucket: s.bucket}
	} else if recorded, granted, _ := readerTarget(&ahead, resourceBucket); recorded == granted {
		return nil
	}
	u.p.readBucket = true
	return u.grants(&ahead, resourceBucket)
}

// opening prepares the opening of a storage that this plan deploys, with the
// keys that are on this machine, or that DataSphere's part makes here. A
// plan with neither holds none, and says so.
func (u *wholeBuild) opening() error {
	if u.p.storage == nil {
		return nil
	}
	if !u.mintsKeyring() {
		name := u.p.work.name
		if held, err := instanceKeyringExists(u.env, name); err != nil || !held {
			return err
		}
		keys, err := keyringOf(u.env, name)
		if err != nil {
			return err
		}
		u.p.applications = keyringApplications(keys)
	}
	u.p.opens = true
	u.add(plan.UnsealFact{Type: plan.TypeUnseal, Component: components.Datasphered.Name, Replicas: keyholderReplicas, Applications: u.p.applications})
	return nil
}

// keyringApplications names each application that keys has working keys for,
// sorted, as 'farcast secret' names it. A scope that is no application's goes
// by its own name.
func keyringApplications(keys datasphere.Keyring) []string {
	var names []string
	for _, s := range keys.Scopes() {
		name := s.Name
		if ns, app, ok := datasphere.ParseAppScopePrefix(s.Prefix); ok {
			name = appRef{ns, app}.String()
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// mintsKeyring reports whether DataSphere's part makes the instance's keyring.
func (u *wholeBuild) mintsKeyring() bool {
	return slices.ContainsFunc(u.facts, func(f plan.Fact) bool {
		mint, ok := factValue(f).(plan.MintFact)
		return ok && mint.What == plan.MintKeyring
	})
}

// grants adds the reader's grant on what ahead names as res.
func (u *wholeBuild) grants(ahead *config.InstanceMetadata, res readerResource) error {
	if u.p.readerEmail == "" {
		email, err := grantableReader(u.env.ConfigDir, ahead)
		if err != nil {
			return keysBlock(err)
		}
		u.p.readerEmail = email
	}
	u.add(readerGrantFacts(ahead, u.p.readerEmail, []readerResource{res})...)
	return nil
}

// join adds the plan b that a part's command made from ahead, or carries its
// block or its error, err. reg is the registry it read, whose notice is said
// without the remedy: this plan grants the reader that read itself.
func (u *wholeBuild) join(b plan.Bound, err error, reg *registryAccess, ahead *config.InstanceMetadata) error {
	var noCheckout noCheckoutError
	switch {
	case errors.As(err, &noCheckout):
		return errors.New(msgInstallNoSource)
	case err != nil:
		return keysBlock(err)
	case len(b.Blocked) > 0:
		return &planBlocked{withKind(b.Blocked[0].Kind, errors.New(b.Blocked[0].Message))}
	case u.p.clusterRead && b.ClusterIdentity == "reader" && b.Target.SystemNamespaceUID != u.p.systemUID:
		return fmt.Errorf(msgWholeNamespaceMoved, tcdeploy.DefaultNamespace, u.p.work.name)
	}
	for _, f := range b.Facts {
		switch v := factValue(f).(type) {
		case plan.NoticeFact:
			if reg != nil && reg.unread {
				v.Text = strings.TrimSuffix(v.Text, fmt.Sprintf(msgRegistryUnreadRemedy, unreadRemedy(reg.unreadState, ahead)))
				f = v
			}
		case plan.ImageFact:
			// The part's own command says so when it builds, which would be
			// after the cluster was made.
			if v.Source != nil && v.Source.GoPath == "" {
				return fmt.Errorf(msgInstallNoGo, "")
			}
		}
		u.add(f)
	}
	return nil
}

// add adds facts, leaving out each that is stated already, as the namespace
// and the registry are that several parts apply and ensure. It leaves out a
// part's cost and the writer's route, which the whole states itself, and
// takes the project's number out of a grant's principals.
func (u *wholeBuild) add(facts ...plan.Fact) {
	for _, f := range facts {
		into := &u.facts
		switch v := factValue(f).(type) {
		case plan.CostFact, plan.IdentityRouteFact:
			continue
		case plan.NoticeFact:
			into = &u.notices
		case plan.GrantFact:
			v.Principal, v.SharedPrincipal = u.withoutNumber(v.Principal), u.withoutNumber(v.SharedPrincipal)
			f = v
		}
		if !slices.ContainsFunc(*into, func(said plan.Fact) bool { return reflect.DeepEqual(factValue(said), factValue(f)) }) {
			*into = append(*into, f)
		}
	}
}

// withoutNumber is principal with the project's number as its placeholder.
func (u *wholeBuild) withoutNumber(principal string) string {
	number, err := recordedProjectNumber(u.p.work.meta)
	if err != nil || number == 0 {
		return principal // principals are made from that number alone
	}
	shown := strings.Replace(principal, "/projects/"+strconv.FormatInt(number, 10)+"/", "/projects/"+numberPlaceholder+"/", 1)
	u.numbered = u.numbered || shown != principal
	return shown
}

// lastNotices adds what is said of the whole: the bucket and the keyring
// where they are made, the opening of the storage, the values that come late,
// the project's number, what no figure counts, and the bill.
func (u *wholeBuild) lastNotices() {
	if s := u.p.storage; s != nil && s.mintsStorage {
		u.add(noticeFact(msgWholeBucket))
	}
	if u.mintsKeyring() {
		u.add(noticeFact(msgWholeKeyring), noticeFact(msgWholeKeyLoss))
	}
	switch name := u.p.work.name; {
	case u.p.opens:
		u.add(noticeFact(msgWholeUnseal))
		switch {
		case len(u.p.applications) > 0:
		case u.lacks(floorCluster):
			u.add(noticeFact(msgWholeUnsealNone))
		default:
			u.add(noticeFact(msgWholeUnsealLate))
		}
		u.add(noticeFact(fmt.Sprintf(msgWholeRelock, name)))
	case u.p.storage != nil:
		u.add(noticeFact(fmt.Sprintf(msgWholeKeysElsewhere, name, name)))
	}
	var late []string
	if u.lacks(floorCluster) {
		late = append(late, "the cluster's endpoint")
	}
	if u.lacks(floorCarrier) {
		late = append(late, "the load balancer's address")
	}
	if s := u.p.storage; s != nil && s.mintsStorage {
		late = append(late, "the bucket's name")
	}
	if s := u.p.storage; s != nil && s.grant.pending() {
		late = append(late, "the ID of the keyholder's ServiceAccount")
	}
	if len(late) > 0 {
		u.add(noticeFact(fmt.Sprintf(msgWholeLate, strings.Join(late, ", "))))
	}
	if u.numbered {
		u.add(noticeFact(msgWholeNumber))
	}
	u.add(noticeFact(msgWholeNotCounted))
	bill := msgWholeBills
	switch clusterAction(u.facts) {
	case plan.CloudCreateCluster:
		bill = msgPlanBilling
	case plan.CloudAdoptCluster:
		bill = msgWholeAdopted
	}
	u.add(noticeFact(fmt.Sprintf(bill, u.p.work.name)))
}

// clusterAction is what a plan of facts does about the cluster:
// plan.CloudCreateCluster, plan.CloudAdoptCluster, or "" for one that is up.
func clusterAction(facts []plan.Fact) string {
	for _, f := range facts {
		if c, ok := factValue(f).(plan.CloudFact); ok && (c.Action == plan.CloudCreateCluster || c.Action == plan.CloudAdoptCluster) {
			return c.Action
		}
	}
	return ""
}

// podsMost is the most that the Pods of a part cost a month: what they cost
// on a cluster without bursting support, where Autopilot raises every small
// Pod to a higher floor. That is a property of the cluster, so it holds for
// all of them or for none.
var podsMost = map[string]float64{
	floorFatLine:    deploy.DefaultReplicas * pricing.PodMonthlyUSDNoBursting(deploy.PodRequestCPUMilli, deploy.PodRequestMemMiB),
	floorKeyholder:  keyholderMonthlyUSDMax,
	floorTechnoCore: tcdeploy.Replicas * pricing.PodMonthlyUSDNoBursting(tcdeploy.RequestCPUMilli, tcdeploy.RequestMemMiB),
}

// wholeMost is the most that the whole FarCast costs a month, whatever of it
// is up already, rounded once from the amounts before rounding, as a plan's
// own most is (withStanding). A part that runs none of FarCast's Pods costs
// what it costs.
func wholeMost() int64 {
	sum := 0.0
	for _, it := range floorFull(nil).Items {
		if most, ok := podsMost[it.Name]; ok {
			sum += most
		} else {
			sum += it.MonthlyUSD
		}
	}
	return cents(sum)
}

// wholeCost is the plan's one cost fact: a line for each of missing that
// bills, as its own command's plan words it, and with the most it may cost
// where it runs Pods, against the limit and the floor of the whole FarCast.
// The reader has none, as it bills nothing.
func wholeCost(meta *config.InstanceMetadata, missing []string) plan.CostFact {
	worded := map[string]plan.StandingCost{floorCluster: {Name: floorCluster, What: costWhatWholeCluster, Replicas: 1}}
	for _, f := range []plan.CostFact{connectCost(meta), kernelCost(meta, floorFull(meta)), keyholderCost(meta, floorFull(meta))} {
		for _, line := range f.Standing {
			worded[line.Name] = line
		}
	}
	floor := floorFull(meta)
	var lines []standingLine
	for _, it := range floor.Items {
		if slices.Contains(missing, it.Name) {
			lines = append(lines, standingLine{monthlyUSD: it.MonthlyUSD, mostUSD: podsMost[it.Name], unmetered: it.Unmetered, cost: worded[it.Name]})
		}
	}
	return withStanding(floorCost(meta, floor), lines...)
}

// firstDeploys stands for the cluster in the plans of TechnoCore and
// DataSphere on an instance that has neither yet, whose reader cannot look:
// farcast-system, which FatLine's part makes, and nothing of theirs in it.
// It knows only what those plans ask today, and fails any other read. Where
// it is wrong after all, the run meets that before it writes: it reads the
// pin, the route record and the kernel's limit again.
type firstDeploys struct{}

var errFirstDeploysRead = errors.New("cli: a plan of the whole read what no first deploy has an answer for")

func (firstDeploys) Namespaces(context.Context) ([]string, error) {
	return []string{tcdeploy.DefaultNamespace}, nil
}

func (firstDeploys) NamespaceUID(_ context.Context, name string) (string, error) {
	if name != tcdeploy.DefaultNamespace {
		return "", errFirstDeploysRead
	}
	return "", nil
}

func (firstDeploys) ConfigMapData(_ context.Context, namespace, name string) (map[string]string, string, bool, error) {
	if namespace != tcdeploy.DefaultNamespace || name != dsdeploy.PinConfigMapName("") && name != routes.ConfigMapName {
		return nil, "", false, errFirstDeploysRead
	}
	return nil, "", false, nil
}

// ContainerArgs is no kernel yet, so ConfigMapValue, which reads what one
// counted, is asked nothing.
func (firstDeploys) ContainerArgs(_ context.Context, namespace, deployment, _ string) ([]string, bool, error) {
	if namespace != tcdeploy.DefaultNamespace || deployment != tcdeploy.DefaultName {
		return nil, false, errFirstDeploysRead
	}
	return nil, false, nil
}

func (firstDeploys) ConfigMapValue(context.Context, string, string, string) (string, bool, error) {
	return "", false, errFirstDeploysRead
}

func (firstDeploys) GetMeta(_ context.Context, k kube.Kind, namespace, name string) (kube.Object, error) {
	if k.Kind != "ServiceAccount" || namespace != tcdeploy.DefaultNamespace || name != dsdeploy.DefaultName {
		return kube.Object{}, errFirstDeploysRead
	}
	return kube.Object{}, tkube.ErrNotFound
}

// wholePlanResult is a plan of the whole as it is printed: planResult's
// document, and for a human a head in plain words before the facts, which
// stand under headings. The head is made from the facts, and adds to them only
// what the whole may cost at most and what no plan can know of the bill.
type wholePlanResult struct{ planResult }

// printWholePlan prints the plan b of the whole, as printPlan prints any
// other command's.
func printWholePlan(env *Env, b plan.Bound, now time.Time) error {
	r, err := newPlanResult(env, b, now)
	if err != nil {
		return err
	}
	return env.Printer.Print(wholePlanResult{r})
}

func (r wholePlanResult) Human(w io.Writer) error {
	b := r.typed
	if len(b.Blocked) > 0 {
		return r.planResult.Human(w)
	}
	lines := append(wholeHead(b), "")
	lines = append(lines, wholeDetail(b)...)
	for _, l := range append(lines, "", "digest: "+r.Digest, r.confirm) {
		fprintln(w, l)
	}
	return nil
}

// wholeDetail is every fact of the plan b of the whole, under headings.
func wholeDetail(b plan.Bound) []string {
	lines := append(append([]string{"Every detail:"}, planHeader(b)...), "")
	keys, minted := placeholderKeyLabels(b.Facts)
	said := ""
	for i, f := range b.Facts {
		if heading := wholeHeading(f); heading != "" && heading != said {
			lines = append(lines, "", heading)
			said = heading
		}
		lines = append(lines, planFactLines(b, f, keys, minted[i])...)
	}
	return lines
}

// wholeHeading is the heading f stands under when it is a part's first fact,
// or "".
func wholeHeading(f plan.Fact) string {
	switch f := factValue(f).(type) {
	case plan.CloudFact:
		if f.Action == plan.CloudCreateCluster || f.Action == plan.CloudAdoptCluster {
			return "The cluster:"
		}
	case plan.ImageFact:
		switch f.Component {
		case components.FatLine.Name:
			return "FatLine and its load balancer:"
		case components.TechnoCore.Name:
			return "TechnoCore:"
		case components.Datasphered.Name:
			return "DataSphere:"
		}
	case plan.CostLimitFact:
		return "TechnoCore:"
	case plan.ReaderFact:
		return "The reader:"
	case plan.ReaderGrantFact:
		if f.Resource == plan.ReaderGrantBucket {
			return "The reader's read of the bucket:"
		}
		return "The reader:"
	case plan.UnsealFact:
		return "Opening the storage:"
	case plan.IdentityRouteFact:
		return "The whole run:"
	}
	return ""
}

// wholeHead is the head of the plan b of the whole: its parts, what they cost,
// and the limit.
func wholeHead(b plan.Bound) []string {
	return append(append(wholePartLines(b), wholeCostLines(b)...), wholeLimitLine(b))
}

// wholePartLines is a line for each part that the plan b of the whole holds,
// with what the part costs a month.
func wholePartLines(b plan.Bound) []string {
	const registryRead = "The reader's read of the image registry"
	said := map[string]string{
		floorCluster:    "The cluster, which everything else runs on",
		floorCarrier:    "The load balancer, the public address the instance is reached at",
		floorFatLine:    "FatLine, the private door at that address, which opens only to this instance's certificates, and its monitor Shrike",
		partReader:      "",
		floorTechnoCore: "TechnoCore, which watches the spending",
		floorKeyholder:  "DataSphere's keyholder, which the storage is opened with",
	}
	opens := false
	for _, f := range b.Facts {
		switch f := factValue(f).(type) {
		case plan.UnsealFact:
			opens = true
		case plan.CloudFact:
			if f.Action == plan.CloudAdoptCluster {
				said[floorCluster] = "The cluster, one that is there already"
			}
		case plan.ReaderFact:
			said[partReader] = "The reader, an identity that looks and changes nothing"
		case plan.ReaderGrantFact:
			switch {
			case said[partReader] == registryRead && f.Resource == plan.ReaderGrantBucket:
				said[partReader] = "The reader's reads of the image registry and of the bucket"
			case said[partReader] == "" && f.Resource == plan.ReaderGrantRepository:
				said[partReader] = registryRead
			case said[partReader] == "":
				said[partReader] = "The reader's read of the bucket"
			}
		}
	}
	cost := costOf(b)
	price := map[string]string{partReader: "costs nothing"}
	for _, line := range cost.Standing {
		price[line.Name] = monthly(cost, line.MonthCents, line.MaxMonthCents)
	}
	var lines []string
	for _, part := range wholeParts {
		if said[part] != "" && price[part] != "" {
			lines = append(lines, said[part]+": "+price[part])
		}
	}
	if opens { // after the keyholder's, the last of the parts
		lines = append(lines, "Opening the storage, with keys from this machine: costs nothing")
	}
	return lines
}

// costOf is b's cost fact.
func costOf(b plan.Bound) plan.CostFact {
	var cost plan.CostFact
	for _, f := range b.Facts {
		if f, ok := factValue(f).(plan.CostFact); ok {
			cost = f
		}
	}
	return cost
}

// monthly is cents a month in cost's currency, and most where there is one
// that is more.
func monthly(cost plan.CostFact, cents int64, most *int64) string {
	s := money(cost.Currency, cents) + " a month"
	if most != nil && *most > cents {
		s += ", at most " + money(cost.Currency, *most) + " a month"
	}
	return s
}

// msgWholeEstimates is said under the sums, with clusterFeeMonthlyUSD.
const msgWholeEstimates = "These are estimates from published prices, not a bill. " +
	"If this billing account also runs another cluster, Google adds its fee, about USD %d a month."

// wholeCostLines is what the parts of the plan b of the whole add up to, where
// they are not all of it; what the whole costs, and at most, whatever of it is
// up already; whose prices they are, when not the region's own; and that they
// are estimates.
func wholeCostLines(b plan.Bound) []string {
	cost := costOf(b)
	var lines []string
	if len(cost.Standing) < len(floorFull(nil).Items) {
		lines = append(lines, "These parts together: "+monthly(cost, cost.StandingMonthCents, cost.StandingMaxMonthCents))
	}
	lines = append(lines, "The whole FarCast, with no application on it: "+monthly(cost, cost.FloorMonthCents, ptr(wholeMost())))
	if elsewhere := regionCaveat(b.Target.Region); elsewhere != "" {
		lines = append(lines, "These amounts are "+elsewhere)
	}
	return append(lines, fmt.Sprintf(msgWholeEstimates, clusterFeeMonthlyUSD))
}

// wholeLimitLine is the cost limit that the plan b of the whole is held to,
// and what a low one means.
func wholeLimitLine(b plan.Bound) string {
	cost := costOf(b)
	limit := "Your cost limit: " + money(cost.Currency, cost.LimitCents) + "/" + terminalText(cost.Period)
	if cost.BelowFloor {
		limit += ", which is less than the whole costs"
	}
	// TechnoCore compares what the month has cost so far, so it is reached
	// some days before the month's end, and not at once.
	if cost.LimitCents < cents(floorFull(nil).Metered) {
		limit += ", and so low that it can be reached before the month ends with no application running"
	}
	return limit
}
