package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/fatline/deploy"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// The run of the whole FarCast (the wizard's W5b,
// docs/design/install-wizard-design.md §5.14): what 'install --confirm', or a
// terminal's yes to the same plan (installask.go), does after the cluster, or
// on an instance whose cluster is up. It does the
// decisions its plan prepared (installwholeplan.go), in this order: FatLine
// with its address, the reader, TechnoCore, DataSphere, the reader's read of
// the bucket. Then it waits for DataSphere's replicas to answer, and opens the
// storage where the plan holds that (storageopen.go).
//
// It asks nothing and plans no part a second time. Each part is handed the
// record as this machine has it then, never a copy of the plan's, and begins
// only with the consent to a plan that was shown. A stop undoes nothing: the
// record says what is up, and the next plan is of the rest.
//
// This file imports no devicekey, as installplan.go does not.

// The parts as a stop names them, where a document's word would say too
// little.
const (
	atWhatIsThere  = "the look at what is there already"
	atFatLine      = "FatLine and its load balancer"
	atReader       = "the reader"
	atTechnoCore   = "TechnoCore"
	atDataSphere   = "DataSphere"
	atReadersRead  = "the reader's read of the bucket"
	atStorageWait  = "the wait for DataSphere to answer"
	atStorageOpen  = "the opening of the storage"
	msgWholeNoPlan = "a part of the whole FarCast was begun without a plan that somebody saw and agreed to"
)

// A stop, in the one place that words it (stopped): where it stopped and
// why, what is up and bills, and the way on.
const (
	msgWholeStopped = "instance %q's install stopped at %s: %w. %s"
	msgWholeLeft    = "%s. What this run had begun may bill too. %s%s, and " + msgWholeGiveUp
	// msgWholeNothingLeft is a stop once every part is recorded: a plan would
	// have nothing to say, and the storage may still be to open.
	msgWholeNothingLeft = "Every part is made and recorded, and bills, so there is nothing left to plan: " +
		"'farcast storage unseal %s' opens the storage if it is sealed, and to give the instance up " + msgWholeGiveUp
	msgWholeGiveUp = "'farcast release %s' deletes what was created and prints the block that removes the instance's setup"
	// msgWholeBucketPolicy comes before the way on where the bucket's policy
	// was refused, which a person can write in the run's place.
	msgWholeBucketPolicy = "A project Owner can make the keyholder's grant on the bucket: 'farcast storage deploy %s --plan' prints the commands. After it, "
	// msgWholeReleased takes the cluster and the refusal (releasedMeanwhile).
	msgWholeReleased = "the instance of cluster %q was released while this run was making its parts, so this run stopped: %w; " +
		"then look in the provider's console: a cluster, an image registry or a bucket that is still there bills until it is deleted"
)

// What the run finds changed under it (changedAfterPlan).
const (
	msgWholeRecordMoved  = "instance %q's record no longer names the project, the region and the cluster that this run began with"
	msgWholeNotRecorded  = "FatLine is deployed and its load balancer bills, and instance %q's record does not say so, so nothing was made after them"
	msgWholeClusterMoved = "the namespace %s of instance %q is not the one this run began in, so nothing more was written to it"
	msgWholeCAMoved      = "instance %q's CA on this machine is not the one its FatLine was deployed with, so DataSphere was not deployed"
)

// msgWholeStorageLate is a wait for DataSphere's replicas that reached its
// bound, which is no failure: the bound, and the last try's cause.
const msgWholeStorageLate = "Warning: DataSphere is deployed, and its replicas did not all answer within %s: %s\n"

// wholeRun is one run of the whole.
type wholeRun struct {
	env *Env
	c   wholeCommands
	// p is what the plan b prepared, and consent the writer's, which mode
	// gave once b's digest was the one the operator was shown: --confirm, or
	// a terminal's yes.
	p       preparedWhole
	b       plan.Bound
	mode    consentMode
	consent roleConsent

	// region and endpoint are the cluster's, as the run made it or found it
	// recorded.
	region, endpoint string
	// uid is farcast-system's, once inCluster settled it; "" before that, and
	// where the namespace is not there yet.
	uid string
	// ca is the CA certificate that FatLine's part deployed; nil where that
	// part is none of the run's.
	ca []byte
	// keyholder is DataSphere's keyholder as the result says it (partUp and
	// its like), from the wait for it on.
	keyholder string
}

// wholePart is one part of the run: whether the plan holds it, its name in
// the event lines and in a stop, and the work.
type wholePart struct {
	planned  bool
	line, at string
	do       func(context.Context, *config.InstanceMetadata) error
}

// afterCluster is the afterCluster of a run that has just made the cluster,
// or taken the one there: the parts after it.
func (r *wholeRun) afterCluster() afterCluster {
	return afterCluster{whole: true, do: func(ctx context.Context, got installResult) error {
		r.region, r.endpoint = got.Region, got.Endpoint
		return r.rest(ctx)
	}}
}

// goOn is the run on an instance whose cluster is up. Before its first part
// it looks at what is there: that the cluster answers its writer, which is
// the one way from unreachable back to running; that it is the cluster the
// plan read; and that a tunnel that is recorded answers, so that a run
// stopped by a silent one stops there again, and not after its other work.
func (r *wholeRun) goOn(ctx context.Context) error {
	r.region, r.endpoint = r.p.work.meta.Region, r.p.work.meta.Endpoint
	if err := r.part(ctx, wholePart{true, "", atWhatIsThere, r.whatIsThere}); err != nil {
		return err
	}
	return r.rest(ctx)
}

// rest does the plan's parts after the cluster, waits for DataSphere's
// replicas, opens the storage, and prints the result.
func (r *wholeRun) rest(ctx context.Context) error {
	for _, part := range []wholePart{
		{r.p.connect != nil, partFatLine, atFatLine, r.fatline},
		{r.p.reader != nil || r.p.readRepository, partReader, atReader, r.reader},
		{r.p.kernel != nil, partTechnoCore, atTechnoCore, r.kernel},
		{r.p.storage != nil, partDatasphered, atDataSphere, r.storage},
		{r.p.readBucket, partReader, atReadersRead, func(ctx context.Context, meta *config.InstanceMetadata) error {
			return r.readersGrant(ctx, meta, resourceBucket)
		}},
		{true, partDatasphered, atStorageWait, r.wait},
	} {
		if err := r.part(ctx, part); err != nil {
			return err
		}
	}
	return r.part(ctx, wholePart{r.opens(), partDatasphered, atStorageOpen, r.open})
}

// opens reports, once the replicas were waited for, whether the run opens the
// storage: its plan holds that, and every replica answered.
func (r *wholeRun) opens() bool { return r.p.opens && r.keyholder != partStarting }

// part does p where the plan holds it, on the record as it is now, and
// words its stop.
func (r *wholeRun) part(ctx context.Context, p wholePart) error {
	if !p.planned {
		return nil
	}
	if !answeredConsent(r.consent) {
		return withKind(kindInternal, errors.New(msgWholeNoPlan))
	}
	r.env.Events.atPart(p.line)
	if r.env.Events == nil && (isInteractive(r.env) || r.env.Verbose) { // its phases say it instead
		fprintf(r.env.Err, "Next: %s…\n", p.at)
	}
	meta, err := r.record()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = p.do(ctx, meta)
	}
	if err != nil {
		return r.stopped(p, meta, err)
	}
	return nil
}

// record is the instance's record as this machine has it now. The parts
// write through copies of their own, so it is read again for each of them.
// One that a release marked or removed is refused, and so is one that is no
// longer of the instance the plan was made of.
func (r *wholeRun) record() (*config.InstanceMetadata, error) {
	was := r.p.work.meta
	meta, err := loadRecord(r.env.ConfigDir, was.Name)
	if err != nil {
		return nil, err
	}
	if err := releasingRefused(was.Name, meta); err != nil {
		return nil, err
	}
	number := func(m *config.InstanceMetadata) string {
		if m.Identity == nil {
			return ""
		}
		return m.Identity.ProjectNumber
	}
	if meta.Name != was.Name || meta.Project != was.Project || meta.Cluster != was.Cluster || number(meta) != number(was) ||
		meta.Region != r.region || meta.Endpoint != r.endpoint {
		return nil, changedAfterPlan(r.mode, fmt.Sprintf(msgWholeRecordMoved, was.Name))
	}
	return meta, nil
}

// stopped is err, p's failure on the record meta, as a run of the whole says
// it. The kind is the cause's own, and the cause stands without what its own
// command would have said to run next: whichever part stopped, the way on is
// the install itself (createWayOn), and release gives up.
func (r *wholeRun) stopped(p wholePart, meta *config.InstanceMetadata, err error) error {
	dir, name := r.env.ConfigDir, r.p.work.name
	if released := releasedMeanwhile(dir, r.p.work.meta, err, msgWholeReleased); released != nil {
		return released
	}
	err = withoutPlanAgain(err)
	if p.line != partReader { // its own code says it of its apply, and a 403 after that is the reader's
		err = writerRefused(err, meta)
	}
	now, loadErr := loadRecord(dir, name)
	if loadErr != nil {
		now = r.p.work.meta // the cluster was up when it was written, at least
	}
	if len(missingParts(now)) == 0 {
		return fmt.Errorf(msgWholeStopped, name, p.at, err, fmt.Sprintf(msgWholeNothingLeft, name, name))
	}
	first := ""
	if p.line == partDatasphered && storage.BucketCreated(now) && bucketPolicyRefused(err) {
		first = fmt.Sprintf(msgWholeBucketPolicy, name)
	}
	return fmt.Errorf(msgWholeStopped, name, p.at, err, fmt.Sprintf(msgWholeLeft, upAndBills(now), first, createWayOn(now), name))
}

// bucketPolicyRefused reports whether err is a write of the bucket's policy
// that Google refused, or did not settle: DataSphere's part changes no other
// policy, and asks the bucket nothing else once it is made.
func bucketPolicyRefused(err error) bool {
	return errors.Is(err, datasphere.ErrPolicyUnconfirmed) || errors.Is(err, datasphere.ErrPolicyRejected) || errors.Is(err, datasphere.ErrPermissionDenied)
}

// upAndBills names the parts that meta shows up and that bill, which the
// reader does not. The cluster is among them whatever the record says: a run
// that has none stops in the cluster's own words.
func upAndBills(meta *config.InstanceMetadata) string {
	words := map[string]string{floorCarrier: "the load balancer", floorFatLine: "FatLine", floorTechnoCore: "TechnoCore", floorKeyholder: "DataSphere's keyholder"}
	missing := missingParts(meta)
	up := []string{"The cluster"}
	for _, part := range wholeParts {
		if words[part] != "" && !slices.Contains(missing, part) {
			up = append(up, words[part])
		}
	}
	if len(up) == 1 {
		return up[0] + " is up and bills"
	}
	return andWords(up) + " are up and bill"
}

// andWords is one or more words as a sentence lists them.
func andWords(words []string) string {
	last := len(words) - 1
	if last == 0 {
		return words[0]
	}
	return strings.Join(words[:last], ", ") + " and " + words[last]
}

// writer opens the instance's writer in the cluster for one part, with open,
// that part's own seam, and holds the cluster to the one the run is in.
func (r *wholeRun) writer(ctx context.Context, meta *config.InstanceMetadata, open func(clusterRef) (clusterApplier, error)) (clusterApplier, error) {
	cl, uid, err := openReadyAt(ctx, r.env, meta, r.consent, open)
	if err != nil {
		return nil, err
	}
	return cl, r.inCluster(uid)
}

// inCluster settles uid as farcast-system's, the first that is one, and
// refuses any other from then on.
func (r *wholeRun) inCluster(uid string) error {
	if r.uid != "" && r.uid != uid {
		return changedAfterPlan(r.mode, fmt.Sprintf(msgWholeClusterMoved, tcdeploy.DefaultNamespace, r.p.work.name))
	}
	r.uid = uid
	return nil
}

// whatIsThere is goOn's look.
func (r *wholeRun) whatIsThere(ctx context.Context, meta *config.InstanceMetadata) error {
	env, name := r.env, meta.Name
	p, _, err := openProviderAsWriter(env, meta, r.consent)
	if err != nil {
		return err
	}
	switch healthy, err := recordHealth(ctx, env, p, meta); {
	case err != nil:
		return err
	case !healthy:
		return withKind(kindClusterUnreachable, fmt.Errorf(msgInstallUnreachable, name, name))
	}
	if r.p.clusterRead {
		if _, err := openConfirmed(ctx, env, meta, r.b, r.mode, r.consent, r.c.connect.newCluster); err != nil {
			return err
		}
		if err := r.inCluster(r.p.systemUID); err != nil {
			return err
		}
	}
	if r.p.connect != nil || meta.Carrier == nil {
		return nil // FatLine's part dials the tunnel it makes
	}
	id, err := env.ConfigDir.LoadDialIdentity(name)
	if err != nil {
		return fmt.Errorf("load identity for %q: %w", name, err)
	}
	return r.answers(ctx, meta, config.MTLSMaterial{CACertPEM: id.CACertPEM, ClientCertPEM: id.ClientCertPEM, ClientKeyPEM: id.ClientKeyPEM})
}

// answers dials the tunnel at the recorded address, waiting for it as a first
// 'farcast connect' does.
func (r *wholeRun) answers(ctx context.Context, meta *config.InstanceMetadata, mtls config.MTLSMaterial) error {
	_, err := r.c.connect.status(ctx, r.env, meta.Name, meta, mtls, true)
	return err
}

// fatline is FatLine's part: 'connect' from its mint to a tunnel that
// answers. Its apply makes farcast-system, so the namespace is settled after
// it, for every part that follows. The record is read once more: one that
// another farcast wrote over meanwhile may not hold what was made, and
// TechnoCore is never deployed on an instance that says it has no FatLine.
func (r *wholeRun) fatline(ctx context.Context, meta *config.InstanceMetadata) error {
	name := meta.Name
	cl, err := r.writer(ctx, meta, r.c.connect.newCluster)
	if err != nil {
		return err
	}
	mtls, err := r.c.connect.bootstrap(ctx, r.env, cl, name, meta, *r.p.connect, r.mode)
	if err != nil {
		return err
	}
	r.ca = mtls.CACertPEM
	recorded, err := r.record()
	if err != nil {
		return err
	}
	if !recorded.FatLineDeployed || recorded.Carrier == nil || recorded.Carrier.Endpoint == "" {
		return withKind(kindRecordUnreadable, fmt.Errorf(msgWholeNotRecorded, name))
	}
	uid, err := cl.NamespaceUID(ctx, deploy.DefaultNamespace)
	if err != nil {
		return fmt.Errorf("read the uid of the instance's %s namespace: %w", deploy.DefaultNamespace, err)
	}
	if err := r.inCluster(uid); err != nil {
		return err
	}
	return r.answers(ctx, recorded, mtls)
}

// reader is the reader's part: 'reader grant' whole, or its grant on the
// registry alone.
func (r *wholeRun) reader(ctx context.Context, meta *config.InstanceMetadata) error {
	p := r.p.reader
	if p == nil {
		return r.readersGrant(ctx, meta, resourceRepository)
	}
	// Opened before anything is applied, as 'reader grant' does: one that
	// could never verify the grant is refused first.
	v, err := r.c.reader.newReader(clusterRef{Dir: r.env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: r.env.Err})
	if err != nil {
		return err
	}
	cl, err := r.writer(ctx, meta, r.c.reader.newApplier)
	if err != nil {
		return writerRefused(err, meta)
	}
	recorded, err := r.c.reader.grant(ctx, r.env, meta.Name, meta, *p, v, cl, r.consent)
	if err != nil {
		return err
	}
	return r.readersGrant(ctx, recorded, p.grants...)
}

// readersGrant grants the reader its read of res at Google, and proves it.
func (r *wholeRun) readersGrant(ctx context.Context, meta *config.InstanceMetadata, res ...readerResource) error {
	_, err := r.c.reader.grantGoogleReads(ctx, r.env, meta, r.p.readerEmail, r.consent, res)
	return err
}

// kernel is TechnoCore's part. A Pod that is late is a warning, which apply
// gives, and the run goes on.
func (r *wholeRun) kernel(ctx context.Context, meta *config.InstanceMetadata) error {
	cl, err := r.writer(ctx, meta, r.c.kernel.deployer.newCluster)
	if err != nil {
		return err
	}
	_, _, err = r.c.kernel.apply(ctx, r.env, cl, meta.Name, meta, *r.p.kernel, r.mode, r.consent)
	return err
}

// storage is DataSphere's part. The CA its leaf is issued from is decided
// again, since the plan could only stand something in its place where
// FatLine's part minted it, and must be the one FatLine serves with.
func (r *wholeRun) storage(ctx context.Context, meta *config.InstanceMetadata) error {
	p := *r.p.storage
	want := r.ca
	if want == nil {
		want = p.identity.caCertPEM
	}
	id, err := decideIdentity(r.env, meta.Name, true)
	if err != nil {
		return err
	}
	if !bytes.Equal(id.caCertPEM, want) {
		return changedAfterPlan(r.mode, fmt.Sprintf(msgWholeCAMoved, meta.Name))
	}
	p.identity = id

	cl, err := r.writer(ctx, meta, r.c.storage.deployer.newCluster)
	if err != nil {
		return err
	}
	ps, err := r.c.storage.pinStoreOf(clusterRef{Dir: r.env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: r.env.Err, Consent: r.consent}, cl)
	if err != nil {
		return fmt.Errorf("the key pin could not be reached, so nothing was deployed: %w", err)
	}
	if r.env.Events != nil {
		mint := r.c.storage.ensureStorage
		r.c.storage.ensureStorage = func(ctx context.Context, env *Env, instance string, consent roleConsent) error {
			quiet := *env
			quiet.Err = planSaidIt{env.Err}
			return mint(ctx, &quiet, instance, consent)
		}
	}
	_, err = r.c.storage.deploy(ctx, r.env, meta, cl, ps, p, r.mode, true)
	return err
}

// planSaidIt is stderr under --events while the bucket and its keyring are
// made. What the mint says of them (reportSession) the plan held, as facts and
// notices, so it is dropped; its warnings are not.
type planSaidIt struct{ err io.Writer }

func (w planSaidIt) Write(text []byte) (int, error) {
	if bytes.HasPrefix(text, []byte("Warning: ")) {
		return w.err.Write(text)
	}
	return len(text), nil
}

// wait waits for DataSphere's replicas to answer. It is a part of every run:
// each leaves a keyholder, and one that an earlier run left was never seen to
// answer. Replicas that are late are a warning and no failure, since nothing
// is left to make. It ends a run that opens no storage.
func (r *wholeRun) wait(ctx context.Context, meta *config.InstanceMetadata) error {
	answer, err := waitForStorage(ctx, r.env, meta.Name, nil)
	if err != nil {
		return err
	}
	r.keyholder = map[storageSeen]string{storageNotSeen: partStarting, storageSealed: partSealed, storageUnsealed: partUp}[answer.seen]
	switch {
	case answer.seen != storageNotSeen:
	case r.env.Events != nil:
		r.env.Events.warn(warnRolloutUnfinished, warningOf{})
	default:
		fprintf(r.env.Err, msgWholeStorageLate, waitWords(storageWaitBound), terminalText(answer.cause.Error()))
	}
	if r.opens() {
		return nil
	}
	return r.finish(ctx, meta)
}

// finish looks at TechnoCore once more and prints the result.
func (r *wholeRun) finish(ctx context.Context, meta *config.InstanceMetadata) error {
	seen := map[string]string{floorKeyholder: r.keyholder}
	if !r.kernelUp(ctx, meta) {
		seen[floorTechnoCore] = partStarting
	}
	meta, err := r.record()
	if err != nil {
		return err
	}
	return r.env.Printer.Print(installResultOf(r.env.ConfigDir, meta, seen))
}

// kernelUp looks once, with no wait, whether TechnoCore's Pod is up. Not to
// see it is an answer: its apply is recorded, whatever the look meets.
func (r *wholeRun) kernelUp(ctx context.Context, meta *config.InstanceMetadata) bool {
	cl, err := r.writer(ctx, meta, r.c.kernel.deployer.newCluster)
	return err == nil && cl.RolloutStatus(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, 0) == nil
}
