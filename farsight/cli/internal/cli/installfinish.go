package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// An instance whose create did not finish (the wizard's W6,
// docs/design/install-wizard-design.md §5.11): a record at provisioning or
// error with no pending entry beside it, which a create that failed, was
// stopped or reached its bound leaves, and on a Google-made key a "no" to the
// cost question of a hand-off that had stopped. 'install --coordinates' goes
// on with it here, and at a terminal, on the certificate route, asks about the
// whole; that question, which the name alone asks too (installask.go), and
// --plan and --confirm go on with it in installplan.go, with what is said of
// such an instance here.
//
// Its cluster may be there, or still being made, and bill: no text here says
// that there is none. A create that finds one under the name takes it once it
// reads back as asked (planck's CreateCluster), so a second try never makes a
// second cluster.
//
// Another farcast on this machine may still be waiting for the same create:
// the two look alike in the record, and the lock that the other one holds
// tells them apart (holdRun). A plan and a question that find it held say what
// they always do, and the run after them is refused. Where the system has no
// such lock, and for what changed while a question waited, the
// record is read again after the consent, before the writer opens, and one
// that says anything else than what was agreed to is refused; and what a run
// saves after its create is merged into the record as it is then (config's
// mergeOntoNewer).

const (
	// msgInstallUnfinished is install's refusal of the name with no flag that
	// goes on with it: the instance, the way on, and release.
	msgInstallUnfinished = "instance %q already exists, and its create did not finish, unless another farcast on this machine is still waiting for its cluster: " +
		"%s, and 'farcast release %s' deletes what was created and releases it; this run made nothing"
	// createWayOnPlan and createWayOnLine are createWayOn's.
	createWayOnPlan = "'farcast install --name %s' goes on with it at a terminal, or with --plan and then --confirm"
	createWayOnLine = "'farcast install --name %s --coordinates <line>' finishes it"

	// msgUnfinishedProvisioning and msgUnfinishedError are what is said of
	// such an instance before anything is agreed to: a plan's notice, whose
	// status keeps its digest from confirming the plan of the same record
	// beside its entry, or at the other status; and --coordinates' line
	// before the cost question.
	msgUnfinishedProvisioning = "This instance's create did not finish: it is recorded as provisioning, so Google may still be making its cluster. " +
		msgUnfinishedBoth
	msgUnfinishedError = "This instance's create did not finish: it is recorded as error, since the run that asked for its cluster failed or was stopped. " +
		msgUnfinishedBoth
	msgUnfinishedBoth = "The cluster may be there already, and bill. If another farcast on this machine is still waiting for it, let that one finish."

	// msgPlanAdoptAsked, msgPlanClusterAsked and finishWayOut stand in such
	// an instance's plan for msgPlanAdopt, msgPlanClusterUnusable and
	// handOffWayOut: the cluster is most likely its own, so release, which
	// deletes the cluster of that name, is the way out. A foreign one
	// (planck.ClusterForeign) is not, and keeps msgPlanClusterUnusable.
	msgPlanAdoptAsked = "A cluster named %q runs in region %s as this install asks for one, most likely the one an earlier run of it asked for: " +
		"this install takes it and makes none."
	msgPlanClusterAsked = "a cluster named %q is in region %s and cannot be used: %s. " +
		"An earlier run of this install most likely made it, but farcast cannot tell: if it may be another's, look at it in the provider's console first. " +
		"'farcast release %s' deletes it with what else was created, and prints the block that removes the setup; a new install can then begin"
	finishWayOut = "'farcast release %s' releases this instance, and another can begin"

	// msgFinishDeclined is a "no" to the cost question, which leaves the
	// record as it was.
	msgFinishDeclined = "instance %q stays as it was recorded, and its cluster may be there and bill: %s, " +
		"and 'farcast release %s' deletes what was created and releases it"
	// msgCreateMoved is a record another farcast went on with while this run
	// waited, outside --confirm, whose words are msgPlanInstallChanged's.
	msgCreateMoved = "instance %q's record changed on this machine while this run waited, so this run asked for no cluster and saved nothing: " +
		"'farcast instances' shows what is there now"
	// msgNotAsked is a record that could not be made to say, and to keep, that
	// its cluster is asked for.
	msgNotAsked = "instance %q's record could not say that its cluster is asked for (%s), so this run asked for no cluster: %s, " +
		"and 'farcast release %s' releases it"
	// msgRecordNotWhole is a record that no cluster can be asked for from,
	// which no second try mends.
	msgRecordNotWhole = "%w; this run asked for no cluster: 'farcast release %s' releases the instance"

	// msgAskedCluster stands for msgAdoptedCluster where an earlier run asked
	// for the cluster.
	msgAskedCluster = "Cluster %q was there already, most likely from an earlier run of this install, and this instance uses it.\n"
	// msgCreateReleased is a run whose instance was released while its
	// cluster was made. The release may have looked for the cluster before it
	// was there, and one that finished has no record left to find it by.
	msgCreateReleased = "cluster %q came up while its instance was being released, so this run stopped: %w; " +
		"then look for the cluster in the provider's console: one that is still there bills until it is deleted"
	// msgAskedReleased is the same where the create failed, was stopped or
	// reached its bound.
	msgAskedReleased = "cluster %q was asked for and had not come up when its instance was released, so this run stopped: %w; " +
		"then look for the cluster in the provider's console: one that is there bills until it is deleted"
	// msgForeignReleased is msgAskedReleased where the cluster is not this
	// install's, so none was asked for. Its kind is the release's refusal's:
	// what there is to know is that the instance is on its way out.
	msgForeignReleased = "a cluster named %q, which this install did not make, was in the way, and its instance was released meanwhile, so this run stopped: %w"
	// msgCreateForeign is a create refused by a cluster that is not this
	// install's, or stopped while it waited for one: what ended it, and the
	// way on once it is gone. It is never said of a cluster that the same run
	// made, whatever that one reads back as (planck.ErrClusterForeign), nor of
	// one that names no account beside an install that has asked for its own.
	// msgForeignUnfinished is the same at --confirm's bound. Both are
	// cluster_foreign, as msgPlanClusterUnusable is, and not
	// create_unfinished: the cluster that may still come up is another's.
	msgCreateForeign     = "provisioning failed: %w. " + foreignWayOut
	msgForeignUnfinished = "a cluster named %q was there already, and was not ready %s after this run found it, so it stopped waiting. " + foreignWayOut
	foreignWayOut        = "This install did not make that cluster and has not touched it. Look at it in the provider's console: " +
		"if nobody needs it, delete it there, and %s; otherwise leave this install as it is, since releasing it would delete that cluster, " +
		"and begin another, under another name"
)

// withUnfinished is st, a name's state with no pending entry, holding the
// record where that says its create did not finish. A record that cannot be
// read, or that every command refuses (recordNamed), is left to what st says
// of it without: an instance, which no run of install goes on with.
func (st nameState) withUnfinished(dir config.Dir, name string) nameState {
	if !st.recorded {
		return st
	}
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil || recordNamed(meta, name) != nil {
		return st
	}
	if meta.Status == config.InstanceProvisioning || meta.Status == config.InstanceError {
		st.unfinished = meta
	}
	return st
}

// createWayOn is how the instance meta records is gone on with where its
// install has not finished. A Google-made key has no plan.
func createWayOn(meta *config.InstanceMetadata) string {
	if routeOf(meta, config.RoleWriter) == config.RouteCertificate {
		return fmt.Sprintf(createWayOnPlan, meta.Name)
	}
	return fmt.Sprintf(createWayOnLine, meta.Name)
}

// createUnfinished refuses a run of install on such an instance that does not
// go on with it: name_taken where the run would begin an install, and
// install_state where it asks for a step such an instance is past, as a
// hand-off that stopped is.
func (c *installCommand) createUnfinished(meta *config.InstanceMetadata) error {
	kind := kindNameTaken
	if c.verifyOnly || c.setupOnly || c.newProject || c.hasKey() {
		kind = kindInstallState
	}
	return withKind(kind, unfinishedError(meta))
}

func unfinishedError(meta *config.InstanceMetadata) error {
	return fmt.Errorf(msgInstallUnfinished, meta.Name, createWayOn(meta), meta.Name)
}

// nameRecorded refuses a name that another farcast recorded an instance
// under, or went on with, while this run was under way.
func nameRecorded(dir config.Dir, name string) error {
	if st, err := readNameState(dir, name); err == nil && st.state() == stateCreateUnfinished {
		return withKind(kindNameTaken, unfinishedError(st.unfinished))
	}
	return withKind(kindNameTaken, fmt.Errorf(msgInstallRecorded, name, name))
}

// unfinishedNotice is what is said of such an instance, recorded at status.
func unfinishedNotice(status string) string {
	if status == config.InstanceError {
		return msgUnfinishedError
	}
	return msgUnfinishedProvisioning
}

// keyNotTaken refuses --google-made-key on a recorded instance, whose writer
// is settled.
func (c *installCommand) keyNotTaken(meta *config.InstanceMetadata) error {
	switch {
	case !c.hasKey():
		return nil
	case routeOf(meta, config.RoleWriter) == config.RouteGoogleMadeKey:
		return usagef(msgGoogleMadeKeyHeldRecord, meta.Name)
	}
	return usagef(msgGoogleMadeKeyRecordRoute, meta.Name)
}

// finishCreate is --coordinates on an instance whose create did not finish,
// on either route: the line held to the record; then, on the certificate
// route at a terminal, the question of the whole (askWhole). Otherwise what
// this machine knows of the writer, the floor, the consent, and, if the
// record is still the one that was read, the create. There is no hand-off left
// to finish, and a "no" writes nothing.
func (c *installCommand) finishCreate(ctx context.Context, env *Env, interactive bool, prompt *prompter, st nameState) error {
	w, err := planOf(env.ConfigDir, c.name, st)
	if err != nil {
		return err
	}
	meta := w.meta
	if err := c.keyNotTaken(meta); err != nil {
		return err
	}
	if !interactive && !c.assumeYes {
		return usagef("%s", msgProvisionNeedsYes)
	}
	if _, err := clusterSpec(meta); err != nil {
		return fmt.Errorf(msgRecordNotWhole, err, w.name)
	}
	if _, err := c.checkCoordinates(ctx, env, wantOfRecord(meta, meta.Identity)); err != nil {
		return err
	}
	if c.asksWhole(interactive, routeOf(meta, config.RoleWriter)) {
		return c.askWhole(ctx, env, prompt)
	}
	if err := writerHere(env.ConfigDir, meta); err != nil {
		return err
	}
	planNotice(env.Err, unfinishedNotice(meta.Status))
	warnFloor(env.Err, meta.CostLimit.Amount)
	consent, ok, err := c.costGate(env, interactive, prompt, summaryOfRecord(meta))
	if err != nil || !ok {
		if err == nil {
			fprintf(env.Err, msgFinishDeclined+"\n", w.name, createWayOn(meta), w.name)
		}
		return err
	}
	done, err := env.holdRun(w.name)
	if err != nil {
		return err
	}
	defer done()
	if !w.unchanged(env.ConfigDir) {
		return createMoved(w.name, consent)
	}
	return provisionAsked(ctx, env, interactive, meta, consent, true, printInstalled(env))
}

// createMoved refuses a create whose record is no longer the one consent was
// given over: another farcast went on with the instance, released it, or
// changed it.
func createMoved(name string, consent roleConsent) error {
	if consent.Confirmed() {
		return changedAfterPlan(consentConfirm, fmt.Sprintf(msgPlanInstallChanged, name))
	}
	return withKind(kindInstallState, fmt.Errorf(msgCreateMoved, name))
}

// recordAsked writes down that meta's cluster is asked for, right before it is:
// the record says provisioning and cluster_asked, and the disk has it
// (config's SyncInstance). So whatever ends the run from here on, a power cut among it,
// leaves a record that says a cluster may be there, and no release takes the
// instance for one that never asked (handOffUnfinished). A save that fails, or
// a disk that does not take it, asks for nothing. A save that conflicts, or
// finds nothing to save to, is a record another farcast moved on or released in
// the meantime; so is one whose status is another once it is saved, since a
// save is merged onto what another wrote.
func recordAsked(dir config.Dir, meta *config.InstanceMetadata, consent roleConsent) error {
	unsaid := func(err error) error {
		return fmt.Errorf(msgNotAsked, meta.Name, localWords(err), createWayOn(meta), meta.Name)
	}
	if meta.Status != config.InstanceProvisioning || !meta.ClusterAsked {
		meta.Status, meta.ClusterAsked, meta.UpdatedAt = config.InstanceProvisioning, true, time.Now().UTC()
		switch err := dir.SaveInstanceMetadata(meta.Name, meta); {
		case errors.Is(err, config.ErrMetadataConflict), errors.Is(err, fs.ErrNotExist):
			return createMoved(meta.Name, consent)
		case err != nil:
			return unsaid(err)
		}
		if err := releasingRefused(meta.Name, meta); err != nil {
			return err
		}
		if meta.Status != config.InstanceProvisioning {
			return createMoved(meta.Name, consent)
		}
	}
	if err := dir.SyncInstance(meta.Name); err != nil {
		return unsaid(err)
	}
	return nil
}

// createReleased ends a run whose cluster is there, where the instance is
// being released or its record is gone: with err, the refusal the run
// met, where it is that one, and otherwise with what the record on disk says
// now, since a release can mark it at any moment. It is nil for an instance
// nobody released, whatever err is.
func createReleased(dir config.Dir, meta *config.InstanceMetadata, err error) error {
	return releasedMeanwhile(dir, meta, err, msgCreateReleased)
}

// releasedMeanwhile is createReleased in text's words, which take the
// cluster and the refusal.
func releasedMeanwhile(dir config.Dir, meta *config.InstanceMetadata, err error, text string) error {
	released := func(err error) bool {
		return errors.Is(err, errReleasing) || errors.Is(err, config.ErrNoInstanceRecord)
	}
	if !released(err) {
		now, loadErr := loadRecord(dir, meta.Name)
		if err = loadErr; err == nil {
			err = releasingRefused(meta.Name, now)
		}
	}
	if !released(err) {
		return nil
	}
	return fmt.Errorf(text, meta.Cluster, err)
}
