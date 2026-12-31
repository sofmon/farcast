package cli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// install --plan and --confirm (the wizard's W4,
// docs/design/install-wizard-design.md §5.6): a verified pending install, or
// a hand-off that stopped, planned as the instance's reader, and done only
// if the plan has the digest the operator was shown. An instance whose create
// did not finish is planned too, with what installfinish.go says of it, and so
// is one whose cluster is up and that lacks another part of a whole FarCast.
//
// The plan is of the whole, or of what is left of it (installwholeplan.go);
// here is what the cluster adds to it: this machine's files, and one read at
// the provider, whether a cluster of the instance's name is there. It writes
// nothing but the reader's renewed leaf, as every plan on the certificate
// route may. --confirm computes it again, compares, looks at the files once
// more, and then goes on in the functions a terminal's yes goes on in
// (handOff, provisionRecorded), with the writer opened for the first time
// there, and after the cluster in the run of the whole (installwholerun.go).
// The setup's line is not asked for: the plan binds it, as a keyed hash, so
// no document of it says the project's number.
//
// This file imports no devicekey: the keys are found and read by install.go's
// installKeys.

// installPlanCommand is the command install's plans bind, --abandon's among
// them.
const installPlanCommand = "install"

// installAfterCompare is nil outside the package's tests, which set it to
// act between --confirm's comparison and its second look at this machine's
// files.
var installAfterCompare func()

// The plan's blocks. Each says what to do next, and none names an account,
// a project's number, or what Google said beyond its status code.
const (
	msgPlanNotVerified = "instance %q's pending install is not verified yet, so there is nothing to plan: " +
		"'farcast install --name %s --verify-only --coordinates <line>' verifies its setup"
	msgPlanKeyRoute = "instance %q's install takes its writer from a Google-made key, which has no plan: " +
		"'farcast install --name %s --coordinates <line>' goes on with it at a terminal"
	msgPlanNoKey = "instance %q's pending install holds no plan key, so no plan can bind the line it was verified with: " +
		"'farcast install --name %s --abandon' removes it, to begin again"
	msgPlanNoKeyHandOff = "instance %q's pending install holds no plan key, so no plan can bind the line it was verified with: " +
		"'farcast install --name %s --coordinates <line> --yes' makes its cluster and image registry alone, without one"

	// msgPlanReaderRefused is a reader Google gave no token: kube's words,
	// which name a step and a status.
	msgPlanReaderRefused = "instance %q's reader was refused before it could look for its cluster: %w"
	msgPlanReadForbidden = "Google did not let instance %q's reader look for its cluster, which the setup grants it: " +
		"a grant can take minutes to take effect, so try again in a few minutes, and if it is refused still, paste the setup's block again"
	msgPlanReadUnauthorized = "Google gave instance %q's reader a token and did not accept it when the reader looked for its cluster: try again"
	// msgPlanReadRefused is Google's refusal of what was asked for, which a
	// create would ask for too: the region, a code and the way out.
	msgPlanReadRefused = "Google refused to look for instance %q's cluster in region %s (%s), so it would not make one there either: " +
		"if the region is not one of its regions, %s"

	// A cluster found under the name, by its name, its region and why it
	// stands in the way. It is not this install's: neither a pending install
	// nor a hand-off that stopped has asked for a cluster yet, and beside an
	// instance that has, it is said of a foreign one alone, whose nodes run as
	// another account. So its kind is cluster_foreign. Of any other beside such
	// an instance, one that names no account among them, msgPlanClusterAsked is
	// said (installfinish.go).
	msgPlanClusterUnusable = "a cluster named %q, the name this install needs, is in region %s already and cannot be used: %s. " +
		"This install did not make it and will not touch it. Look at it in the provider's console: " +
		"if nobody needs it, delete it there and try this install again; otherwise %s, under another name"
	msgPlanClusterLater = "a cluster named %q, the name this install needs, is in region %s already, and %s: " +
		"try this install again later, and look at the cluster in the provider's console if that does not change"

	// The ways out of an install, as msgPlanReadRefused and
	// msgPlanClusterUnusable end: a pending install is abandoned, and one that
	// stopped in its hand-off is released, which deletes nothing in the cloud,
	// so that a cluster that is in the way stays (endHandOff). An instance that
	// asked for its cluster is kept beside one that is not its own (askedKept):
	// a release would delete the cluster of the record's name.
	installWayOut = "'farcast install --name %s --abandon' removes this install, and another can begin"
	handOffWayOut = "'farcast release %s' releases this install and deletes nothing in the cloud, and another can begin"
	askedKept     = "leave this install as it is, since releasing it would delete that cluster, and begin another"
)

// The plan's failures, which are no blocks: nothing was learned, so there is
// nothing to confirm.
const (
	msgPlanUnread         = "instance %q's cluster could not be looked for as its reader: %w; this run created nothing: run it again"
	msgPlanNoClusterRead  = "provider %q cannot say what a create of instance %q's cluster would meet, so farcast cannot plan this install; this run created nothing"
	msgPlanInstallChanged = "instance %q's install changed on this machine after its plan was compared, so this run recorded and created nothing"
	msgConfirmStopped     = "instance %q's install was stopped before it went on (%w): this run created nothing, so confirm its plan again, or plan it again"
)

// The plan's notices, which --confirm prints on stderr once its plan matched.
const (
	msgPlanNodes = "The cluster's nodes run as this instance's own node account, and the cluster is asked to send the provider its system logs only."
	msgPlanAdopt = "A cluster named %q already runs in region %s as this install asks for one: this install takes it and makes none. " +
		"This farcast cannot tell what else wrote to it."
	msgPlanStarting = "A cluster named %q is in region %s already and is still being created or changed: this install waits for it, " +
		"and takes it only if it then runs as this install asks for one."
	msgPlanBilling = "Billing starts when the cluster is created and runs until 'farcast release %s' deletes it."
)

// planBlocked is a refusal a plan carries as its block, and does not fail
// with (blockOf).
type planBlocked struct{ err error }

func (e *planBlocked) Error() string { return e.err.Error() }
func (e *planBlocked) Unwrap() error { return e.err }

// stateBlock is a planBlocked of an install that is not in a state a plan
// goes on from.
func stateBlock(format string, a ...any) error {
	return &planBlocked{withKind(kindInstallState, fmt.Errorf(format, a...))}
}

// credentialRefused reports whether err's kind says that a credential is
// missing, has ended or was refused, which blocks a plan. Any other error, no
// answer among them, says nothing of the credential, and fails it.
func credentialRefused(err error) bool {
	switch kindOf(classified(err)) {
	case kindCredentialMissing, kindCredentialExpired, kindCredentialRefused, kindUnauthorized, kindForbidden:
		return true
	}
	return false
}

// keysBlock is err, a refusal of this machine's keys, as a planBlocked where
// credentialRefused says so, and as it is otherwise.
func keysBlock(err error) error {
	if credentialRefused(err) {
		return &planBlocked{err}
	}
	return err
}

// installWork is what an install's plan is of.
type installWork struct {
	name string
	// st is the name's state as the plan read it, which --confirm compares
	// with this machine's files once more before it acts.
	st nameState
	// recorded is a hand-off that stopped: there is a record, and its
	// pending entry beside it, whole or not. It is set too where asked is, and
	// for an instance whose cluster is up (stateRecorded, wholeOf).
	recorded bool
	// asked is an instance whose create did not finish: there is a record and
	// no entry, and an earlier run may have asked for its cluster. What is said
	// of a cluster goes by mayHaveAsked, which knows one case more.
	asked bool
	// meta is the record: a stopped hand-off's own, or the one the hand-off
	// of st's entry would write, but created when the entry was. Before the
	// entry is known to be verified it holds the target's fields alone.
	meta *config.InstanceMetadata
	// setup holds the values the setup was made from: the entry, or what a
	// stopped hand-off's record keeps of it.
	setup *config.Pending
	// ends are the anchors' ends, which the record keeps.
	ends map[string]time.Time
}

// mayHaveAsked reports whether an earlier run may have asked for the cluster:
// asked, and a hand-off whose record says so, which is one whose entry came
// back after it was removed. A release of that one deletes the cluster of its
// name as any other does (handOffUnfinished).
func (w *installWork) mayHaveAsked() bool { return w.asked || w.recorded && cloudRecorded(w.meta) }

// planned is install --plan and --confirm <digest> on c.name, whose state
// is st: its plan, printed, or compared and done.
func (c *installCommand) planned(ctx context.Context, env *Env, m consentMode, digest string, st nameState) error {
	w, err := wholeOf(env.ConfigDir, c.name, st)
	if err != nil {
		return err
	}
	parts := c.preparedParts(env)
	checked := env.Events.checking(m)
	p, b, err := w.whole(ctx, env, parts)
	if err != nil {
		return err
	}
	if m == consentPlan {
		return printWholePlan(env, b, time.Now())
	}
	if err := checked(confirmPlan(b, digest)); err != nil {
		return err
	}
	return w.confirmed(ctx, env, &wholeRun{env: env, c: parts, p: p, b: b, mode: m, consent: writerConsent(m, false)})
}

// planOf is the install st says name is. A name with nothing to go on with is
// refused as every run of install refuses it, and a record that is no
// hand-off's as --coordinates does; one being released is planned, blocked.
func planOf(dir config.Dir, name string, st nameState) (*installWork, error) {
	if err := nameRefused(name, st); err != nil {
		return nil, err
	}
	switch st.state() {
	case statePending:
		p := st.p
		return &installWork{name: name, st: st, setup: p, meta: &config.InstanceMetadata{Name: name, Provider: p.Provider, Project: p.Project,
			ProjectOrigin: p.ProjectOrigin, Region: p.Region, Cluster: clusterPrefix + name, CostLimit: p.CostLimit, CreatedAt: p.CreatedAt}}, nil
	case stateHandOffUnfinished:
		meta, err := loadRecord(dir, name)
		if err != nil {
			return nil, err
		}
		if err := recordNamed(meta, name); err != nil {
			return nil, err
		}
		if meta.Status != config.InstanceProvisioning && meta.Status != config.InstanceDeleting {
			return nil, withKind(kindNameTaken, fmt.Errorf(msgInstallRecorded, name, name))
		}
		return &installWork{name: name, st: st, recorded: true, meta: meta, setup: setupOfRecord(meta)}, nil
	case stateCreateUnfinished:
		return &installWork{name: name, st: st, recorded: true, asked: true, meta: st.unfinished, setup: setupOfRecord(st.unfinished)}, nil
	}
	return nil, noPendingInstall(name)
}

// setupOfRecord is the pending install meta was handed off from, as far as
// its record keeps it, which is all its setup is rendered from (renderSetup)
// and no plan key.
func setupOfRecord(meta *config.InstanceMetadata) *config.Pending {
	id := meta.Identity
	return &config.Pending{
		Kind: config.PendingInstall, Name: meta.Name, Provider: meta.Provider, Project: meta.Project, ProjectOrigin: meta.ProjectOrigin,
		Region: meta.Region, CostLimit: meta.CostLimit, CreatedAt: meta.CreatedAt, State: config.PendingVerified,
		Route: routeOf(meta, config.RoleWriter), ProjectNumber: id.ProjectNumber,
		Draw: config.PendingDraw{Pool: id.Pool, ReaderProvider: roleProvider(id, config.RoleReader), WriterProvider: roleProvider(id, config.RoleWriter),
			ReaderAccount: id.ReaderAccount, WriterAccount: id.WriterAccount, NodeAccount: id.NodeAccount, ConditionTitle: id.ConditionTitle},
	}
}

// begunAt is when a pending install was begun, as its plans bind it: "" for
// the zero time, which is what a created_at that is no time loads as, and no
// time the entry gave.
func begunAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return plan.Time(t)
}

// bound is w's plan of facts, made with the cluster read as identity, which
// found uid. err is what making it met: a planBlocked is the plan's block,
// which leaves it no facts, and any other fails it.
func (w *installWork) bound(identity, uid string, facts []plan.Fact, err error) (plan.Bound, error) {
	b := newBound(installPlanCommand, w.meta, identity, uid)
	// --abandon is the one flag beside --plan and --confirm that changes
	// what install does; its value is known here.
	b.Options = []plan.Option{{Flag: "abandon", Value: "false"}}
	b.Target.CreatedAt = begunAt(w.meta.CreatedAt)
	var blocked *planBlocked
	switch {
	case errors.As(err, &blocked):
		b.Blocked = []plan.Block{blockOf(blocked.err)}
		return b, nil
	case err != nil:
		return plan.Bound{}, err
	}
	b.Facts = facts
	return withIdentityRoute(b, w.meta), nil
}

// ready checks what this machine knows of w, sends nothing, and leaves w
// with the record its hand-off would write. It returns this machine's keys.
func (w *installWork) ready(dir config.Dir) (installKeys, error) {
	if err := w.stateBlocked(); err != nil {
		return installKeys{}, err
	}
	keys, err := openInstallKeys(dir, w.name, w.recorded)
	if err != nil {
		return installKeys{}, keysBlock(err)
	}
	if w.ends, err = keys.anchorEnds(time.Now()); err != nil {
		return installKeys{}, keysBlock(err)
	}
	if !w.recorded {
		meta, err := handOffMeta(w.st.p, w.ends, w.st.p.CreatedAt)
		if err != nil {
			return installKeys{}, err
		}
		w.meta = meta
	}
	return keys, nil
}

// clusterFacts is what is made with the cluster: the setup, the cluster, its
// registry and the region, and what is said of them.
func (w *installWork) clusterFacts(ctx context.Context, keys installKeys) (facts, notices []plan.Fact, err error) {
	setup, err := w.setupFact(keys)
	if err != nil {
		return nil, nil, err
	}
	action, found, err := w.cluster(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	cat, _ := planck.RegionsOf(w.meta.Provider)
	_, listed := cat.Region(w.meta.Region)
	facts = []plan.Fact{
		setup,
		plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudContainer, Action: action, Target: w.meta.Cluster},
	}
	facts = append(facts, registryFacts(w.meta)...)
	facts = append(facts, plan.RegionFact{Type: plan.TypeRegion, Region: w.meta.Region, InCatalogue: listed})
	if w.asked {
		notices = append(notices, noticeFact(unfinishedNotice(w.meta.Status)))
	}
	notices = append(notices, noticeFact(msgPlanNodes))
	if found != "" {
		notices = append(notices, noticeFact(found))
	}
	if texts := regionTexts(w.meta.Provider, w.meta.Region); len(texts) > 0 {
		for _, text := range texts {
			notices = append(notices, noticeFact(text))
		}
		if !w.recorded {
			// An abandon takes no hand-off that stopped.
			notices = append(notices, noticeFact(fmt.Sprintf(msgRegionKept, w.name)))
		}
	}
	return facts, notices, nil
}

// stateBlocked is the block of a plan of an install that --confirm would not
// go on with, told from its files alone.
func (w *installWork) stateBlocked() error {
	name, route, p := w.name, w.setup.Route, w.st.p
	if w.recorded {
		if err := releasingRefused(name, w.meta); err != nil {
			return &planBlocked{withKind(kindInstallState, err)}
		}
	}
	switch {
	case route == config.RouteGoogleMadeKey:
		return stateBlock(msgPlanKeyRoute, name, name)
	case route != config.RouteCertificate && w.recorded:
		return &planBlocked{writerRouteRefused(w.meta)}
	case route != config.RouteCertificate:
		return stateBlock(msgPendingRouteNotResumed, name, route, name)
	case p != nil && p.State != config.PendingVerified:
		return stateBlock(msgPlanNotVerified, name, name)
	case p != nil && p.PlanKey == "" && w.recorded:
		return stateBlock(msgPlanNoKeyHandOff, name, name)
	case p != nil && p.PlanKey == "":
		return stateBlock(msgPlanNoKey, name, name)
	}
	return nil
}

// setupFact binds the setup the install was verified with: its block, which
// is the one --setup-only prints, by its digest; and its line, rebuilt from
// the entry with the project's number, by its HMAC under the entry's plan
// key, which nobody can try numbers against. Where a hand-off stopped after
// it removed pending.yaml the key is gone, and the record, whose number the
// writer is opened with, is all there is.
func (w *installWork) setupFact(keys installKeys) (plan.SetupFact, error) {
	roles, err := pendingRoles(keys.store)
	if err != nil {
		return plan.SetupFact{}, fmt.Errorf(errSetupUnrendered, w.name, w.name)
	}
	doc, err := renderSetup(w.setup, roles)
	if err != nil {
		return plan.SetupFact{}, err
	}
	f := plan.SetupFact{Type: plan.TypeSetup, SHA256: doc.SHA256, ProjectOrigin: doc.ProjectOrigin}
	if p := w.st.p; p != nil {
		want := wantOfPending(p).line
		want.Number = p.ProjectNumber
		line, err := want.Line()
		if err != nil {
			return plan.SetupFact{}, fmt.Errorf(errPendingDraw, w.name, w.name)
		}
		if f.LineHMAC, err = config.PlanLineHMAC(p.PlanKey, line); err != nil {
			return plan.SetupFact{}, err
		}
	}
	return f, nil
}

// cluster asks the provider, as the instance's reader, what a create of the
// cluster would meet, and says what --confirm then does with it: the cloud
// fact's action, and a notice of a cluster that is there already. One a
// create would refuse, or wait for in vain, is a planBlocked.
func (w *installWork) cluster(ctx context.Context, keys installKeys) (action, notice string, err error) {
	found, err := w.readCluster(ctx, keys)
	if err != nil {
		return "", "", err
	}
	name, region, why := w.meta.Cluster, terminalText(w.meta.Region), found.Why
	if why == "" {
		why = "it is in a state this farcast does not know"
	}
	asked := w.mayHaveAsked()
	switch found.State {
	case planck.ClusterAbsent:
		return plan.CloudCreateCluster, "", nil
	case planck.ClusterAdoptable:
		if asked {
			return plan.CloudAdoptCluster, fmt.Sprintf(msgPlanAdoptAsked, name, region), nil
		}
		return plan.CloudAdoptCluster, fmt.Sprintf(msgPlanAdopt, name, region), nil
	case planck.ClusterStarting:
		return plan.CloudAdoptCluster, fmt.Sprintf(msgPlanStarting, name, region), nil
	case planck.ClusterFailed, planck.ClusterOther, planck.ClusterForeign:
		// A foreign one was not asked for by an earlier run either.
		if asked && found.State != planck.ClusterForeign {
			return "", "", &planBlocked{withKind(kindClusterFailed, fmt.Errorf(msgPlanClusterAsked, name, region, why, w.name))}
		}
		otherwise := w.wayOut()
		if asked {
			otherwise = askedKept
		}
		return "", "", &planBlocked{withKind(kindClusterForeign, fmt.Errorf(msgPlanClusterUnusable, name, region, why, otherwise))}
	}
	return "", "", &planBlocked{withKind(kindClusterRejected, fmt.Errorf(msgPlanClusterLater, name, region, why))}
}

// wayOut is how this install is left for another.
func (w *installWork) wayOut() string {
	if w.mayHaveAsked() {
		return fmt.Sprintf(finishWayOut, w.name)
	}
	if w.recorded {
		return fmt.Sprintf(handOffWayOut, w.name)
	}
	return fmt.Sprintf(installWayOut, w.name)
}

// readCluster is the plan's one read at the provider. The reader's token is
// asked for before it, since a client that is given none reports the
// provider's refusal of the call and not why there was no token. A provider
// that cannot be asked fails the plan: what a create would meet is never
// guessed.
func (w *installWork) readCluster(ctx context.Context, keys installKeys) (planck.ClusterFinding, error) {
	none := planck.ClusterFinding{}
	reader, err := keys.reader(w.meta)
	if err != nil {
		return none, keysBlock(err)
	}
	prov, tokens, err := providerAs(reader, w.meta.Provider, w.meta.Project, w.meta.Region)
	if err != nil {
		return none, fmt.Errorf(msgPlanUnread, w.name, err)
	}
	clusters, ok := prov.(planck.ClusterReader)
	if !ok {
		return none, fmt.Errorf(msgPlanNoClusterRead, w.meta.Provider, w.name)
	}
	spec, err := clusterSpec(w.meta)
	if err != nil {
		return none, err
	}
	if _, _, err := tokens.Token(ctx); err != nil {
		if credentialRefused(err) {
			return none, &planBlocked{fmt.Errorf(msgPlanReaderRefused, w.name, err)}
		}
		return none, fmt.Errorf(msgPlanUnread, w.name, err)
	}
	found, err := clusters.ReadCluster(ctx, spec)
	if err != nil {
		return none, w.clusterUnread(ctx, err)
	}
	return found, nil
}

// clusterUnread is err, ReadCluster's, in farcast's own words: Google's name
// the project by its number in some, and a plan goes further than a
// terminal. A refusal of the reader, and of what was asked for, is a
// planBlocked with its kind; no answer, or one that says nothing of either,
// is a failure. A call its context or its own bound ended is told by the
// context and by the status code: the client's error matches no context
// error.
func (w *installWork) clusterUnread(ctx context.Context, err error) error {
	code := status.Code(err)
	failed := func(kind, why string) error {
		return withKind(kind, fmt.Errorf(msgPlanUnread, w.name, errors.New(why)))
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), code == codes.DeadlineExceeded:
		return failed(kindTimeout, "Google did not answer in time")
	case ctx.Err() != nil, errors.Is(err, context.Canceled), code == codes.Canceled:
		return failed(kindClusterUnreachable, "the run was stopped while it waited for Google")
	case errors.Is(err, planck.ErrReadForbidden):
		return &planBlocked{withKind(kindForbidden, fmt.Errorf(msgPlanReadForbidden, w.name))}
	case errors.Is(err, planck.ErrReadUnauthorized):
		return &planBlocked{withKind(kindUnauthorized, fmt.Errorf(msgPlanReadUnauthorized, w.name))}
	}
	switch code {
	case codes.Unavailable:
		return failed(kindClusterUnreachable, "Google could not be reached")
	case codes.InvalidArgument, codes.NotFound, codes.OutOfRange, codes.FailedPrecondition, codes.Unimplemented:
		return &planBlocked{withKind(kindClusterRejected,
			fmt.Errorf(msgPlanReadRefused, w.name, terminalText(w.meta.Region), code, w.wayOut()))}
	}
	return failed(kindInternal, fmt.Sprintf("its answer could not be used (%s)", code))
}

// confirmed does w, whose plan run was made from is the one agreed to, by
// --confirm or at a terminal: under --confirm the notices and the floor's
// warning, which --plan has as facts and a question said; this machine's
// files once more, as another farcast may have changed them since; then the
// resume's own steps after its consent; and run, the parts after the cluster.
// Where the cluster is up already there is only run.
func (w *installWork) confirmed(ctx context.Context, env *Env, run *wholeRun) error {
	dir, name := env.ConfigDir, w.name
	if run.mode == consentConfirm {
		printNotices(env.Err, run.b)
		warnFloor(env.Err, w.meta.CostLimit.Amount)
	}
	if installAfterCompare != nil {
		installAfterCompare()
	}
	if !w.unchanged(dir) {
		if run.mode == consentAsk {
			return askChanged(dir, name)
		}
		return changedAfterPlan(run.mode, fmt.Sprintf(msgPlanInstallChanged, name))
	}
	// A stopped run hands nothing off and asks for nothing: its create would
	// fail at once, and leave a record of a create that did not finish.
	if err := ctx.Err(); err != nil {
		if run.mode == consentAsk {
			return fmt.Errorf(msgAskStopped, name, err, name)
		}
		return fmt.Errorf(msgConfirmStopped, name, err)
	}
	consent, interactive := run.consent, isInteractive(env)
	if w.st.state() == stateRecorded {
		return run.goOn(ctx)
	}
	if w.asked {
		return provisionAsked(ctx, env, interactive, w.meta, consent, true, run.afterCluster())
	}
	if w.recorded {
		if err := env.Events.step(phaseHandOff, "")(dir.ResumeAdoption(name)); err != nil {
			return handOffStopped(w.meta, err)
		}
		return provisionRecorded(ctx, env, interactive, name, consent, run.afterCluster())
	}
	if _, err := verifiedStore(dir, name); err != nil {
		return err
	}
	return handOff(ctx, env, interactive, w.st.p, w.ends, consent, run.afterCluster())
}

// unchanged reports whether this machine's files still say what w was planned
// from: the name's state, its pending entry and its record.
func (w *installWork) unchanged(dir config.Dir) bool {
	now, err := readNameState(dir, w.name)
	if err != nil || now.state() != w.st.state() || now.entry != w.st.entry {
		return false
	}
	if w.st.p != nil && !sameEntry(now.p, w.st.p) {
		return false
	}
	if !w.recorded {
		return true
	}
	meta, err := loadRecord(dir, w.name)
	return err == nil && reflect.DeepEqual(meta, w.meta)
}
