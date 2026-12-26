package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// The opening of a new FarCast's storage: the last step of the run of the
// whole (installwholerun.go), where its plan deployed the keyholder. It gives
// the replicas this machine's working keys as 'farcast storage unseal' does,
// but only to one that holds none, being new or restarted
// (handOverOptions.fresh). A storage that somebody sealed on purpose stays
// sealed.
//
// Not to get it open is a warning and no failure: every part is made then,
// and 'farcast storage unseal' does the same without the cloud.

// storageOpenBound is how long the replicas have to open. A variable for the
// package's tests. Its pause, the bound of one try and its clock are the
// wait's (storagewait.go).
var storageOpenBound = 5 * time.Minute

const (
	// msgOpenAgain is said once, at the first try that did not pass.
	msgOpenAgain   = "DataSphere's replicas are not all open yet; trying again for up to %s.\n"
	msgOpenStopped = "stopped opening the storage: %w"

	msgOpenHeld      = "Warning: somebody sealed the storage of %q on purpose (replica %d%s), so this install left it sealed.\n"
	msgOpenNot       = "Warning: the storage of %q is not open: %s\n"
	msgOpenPartly    = "Warning: the storage of %q is open on %d of %d replicas: %s\n"
	msgOpenUnchecked = "Warning: the storage of %q is open, but whether every replica of its last deploy is up could not be checked, " +
		"and a replica that is still to be replaced comes back sealed: %s\n"

	msgOpenBound       = "not every replica was open within %s: %s"
	msgOpenScopesMoved = "the applications in this machine's keyring are not the ones the plan named, so no key was sent"
	msgOpenSealedAgain = "replica %d is sealed again"
	msgOpenReplacing   = "the cluster is still replacing the replicas of the last deploy, and each new one comes up sealed"
)

// errStorageNotOpen ends the opening's phase without its end.
var errStorageNotOpen = errors.New("cli: the storage was not opened")

// storageOpening is what a run's opening has come to, over all its tries.
type storageOpening struct {
	// open says that every replica holds this machine's keys, and that none
	// is still to be replaced; unchecked is why the latter is not known, or
	// nil.
	open      bool
	unchecked error
	// why is why open is false.
	why string
	// seen is the last answer of each replica that gave one, and total how
	// many there are. want is what each reports once it is open.
	seen  map[int]keyholder.State
	total int
	want  map[string][]string
}

// count is how many replicas serve, and how many of them hold this machine's
// keys.
func (o storageOpening) count() (serving, open int) {
	for _, st := range o.seen {
		if !st.Sealed() {
			serving++
			if sameKeys(st.Keys, o.want) {
				open++
			}
		}
	}
	return serving, open
}

// held is the first replica that somebody sealed on purpose, or -1.
func (o storageOpening) held() int {
	for i := range o.total {
		if o.seen[i].Phase == string(dskeyholder.PhaseOperatorHold) {
			return i
		}
	}
	return -1
}

// open opens the storage, tells how that ended, and ends the run. An error is
// a stop: the end of ctx, a refusal of this machine's certificate, or a
// record that is no longer this run's.
func (r *wholeRun) open(ctx context.Context, meta *config.InstanceMetadata) error {
	done := r.env.Events.beating(phaseStorageUnseal, partDatasphered, storageOpenBound)
	got, err := r.openStorage(ctx)
	if err != nil {
		return done(err)
	}
	if got.open {
		_ = done(nil)
	} else {
		_ = done(errStorageNotOpen)
	}
	switch serving, _ := got.count(); {
	case got.open:
		r.keyholder = partUp
	case serving > 0, len(got.seen) == 0 && r.keyholder == partUp: // up is what the wait saw
		r.keyholder = partStarting
	default:
		r.keyholder = partSealed
	}
	r.sayOpening(got)
	return r.finish(ctx, meta)
}

// sayOpening warns of what o left open: as a code alone under --events, and
// otherwise with the reason, which can carry a replica's words.
func (r *wholeRun) sayOpening(o storageOpening) {
	name, held := r.p.work.name, o.held()
	_, open := o.count()
	switch {
	case o.open && o.unchecked == nil:
	case o.open && r.env.Events != nil:
		r.env.Events.warn(warnRolloutUnfinished, warningOf{})
	case o.open:
		fprintf(r.env.Err, msgOpenUnchecked, name, terminalText(o.unchecked.Error()))
	case r.env.Events != nil:
		r.env.Events.warn(warnStorageNotOpened, warningOf{})
	case held >= 0:
		reason := o.seen[held].HoldReason
		if reason != "" {
			reason = ": " + terminalText(reason)
		}
		fprintf(r.env.Err, msgOpenHeld, name, held, reason)
	case open > 0:
		fprintf(r.env.Err, msgOpenPartly, name, open, o.total, terminalText(o.why))
	default:
		fprintf(r.env.Err, msgOpenNot, name, terminalText(o.why))
	}
}

// openStorage tries until every replica is open, a try says that no other
// will change its answer, or the bound is reached.
func (r *wholeRun) openStorage(ctx context.Context) (storageOpening, error) {
	clock, pause := storageWaitClock(), storageWaitPause
	until := clock.now().Add(storageOpenBound)
	bounded, cancel := context.WithTimeout(ctx, storageOpenBound)
	defer cancel()

	o := storageOpening{seen: map[int]keyholder.State{}}
	for attempt := 1; ; attempt++ {
		why, final, err := r.openOnce(bounded, &o)
		switch {
		case ctx.Err() != nil:
			return o, fmt.Errorf(msgOpenStopped, ctx.Err())
		case err != nil:
			return o, err
		case o.open:
			return o, nil
		case final:
			o.why = why
			return o, nil
		}
		// The try that the bound cut short says nothing of the replicas.
		if o.why == "" || bounded.Err() == nil {
			o.why = why
		}
		if !clock.now().Add(pause).Before(until) {
			o.why = fmt.Sprintf(msgOpenBound, waitWords(storageOpenBound), o.why)
			return o, nil
		}
		if attempt == 1 && r.env.Events == nil {
			fprintf(r.env.Err, msgOpenAgain, waitWords(storageOpenBound))
		}
		if err := clock.sleep(ctx, pause); err != nil {
			return o, fmt.Errorf(msgOpenStopped, err)
		}
	}
}

// openOnce is one try, over a tunnel of its own. Everything that decides it
// is read again: the record, for a release or another run may have changed
// it, and the keyring, whose applications must be those the operator agreed
// to. why is why the storage is not open, and final that no later try will
// change that; an error is a stop.
//
// The keyholder has the last word on what a replica is: each is asked once
// more after the push.
func (r *wholeRun) openOnce(ctx context.Context, o *storageOpening) (why string, final bool, _ error) {
	env, name := r.env, r.p.work.name
	if _, err := storageReplicas(env.ConfigDir, name); err != nil {
		return "", false, err
	}
	meta, err := r.record()
	if err != nil {
		return "", false, err
	}
	keys, err := keyringOf(env, name)
	if err != nil {
		return err.Error(), true, nil
	}
	if !slices.Equal(keyringApplications(keys), r.p.applications) {
		return msgOpenScopesMoved, true, nil
	}

	ctx, cancel := context.WithTimeout(ctx, storageTryBound)
	defer cancel()
	client, done, err := openKeyholderDefault(ctx, env, name)
	switch {
	case certificateRefused(err):
		return "", false, storageCertificateRefused(err)
	case err != nil:
		return withoutTunnelAdvice(err).Error(), false, nil
	}
	defer done()
	res := handOverKeys(ctx, env, meta, reuseKeyholder(client), keys, handOverOptions{unseal: true, fresh: true})
	if res.RecordErr != nil {
		if env.Events != nil {
			env.Events.warn(warnNotRecorded, warningOf{})
		} else {
			fprintf(env.Err, "Warning: %s\n", terminalText(res.RecordErr.Error()))
		}
	}

	o.total, o.want = res.Total, heldKeys(keys)
	var silent error
	sealed, other := -1, false
	for i := range o.total {
		st, err := client.State(ctx, i)
		switch {
		case certificateRefused(err):
			return "", false, storageCertificateRefused(err)
		case err != nil:
			if silent == nil {
				silent = err
			}
			continue
		case st.Sealed():
			sealed = i
		case !sameKeys(st.Keys, o.want):
			other = true
		}
		o.seen[i] = st
	}

	redeployed := r.p.storage.keyholderDeployed
	switch {
	case o.held() >= 0:
		return fmt.Sprintf(msgFreshHeld, o.held()), true, nil
	case res.Problem != "":
		return res.Problem, true, nil
	case res.Behind != "":
		return res.Behind, true, nil
	case res.Declined != nil && sealed >= 0:
		return res.Declined.Error(), true, nil
	case silent != nil:
		return withoutTunnelAdvice(silent).Error(), false, nil
	case sealed >= 0:
		return sealedStill(res, sealed), false, nil
	case other:
		// The rest of a deploy replaces it, where there is one.
		return msgFreshServing, !redeployed, nil
	case !redeployed:
		o.open = true
		return "", false, nil
	}
	settled, err := r.settled(ctx, meta)
	o.open, o.unchecked = settled || err != nil, err
	return msgOpenReplacing, false, nil
}

// sealedStill is why replica i is sealed after res: what kept the keys from
// it, or that it took them and restarted.
func sealedStill(res handOverResult, i int) string {
	for _, row := range res.Rows {
		if row.Ordinal == i && row.Error != "" {
			return row.Error
		}
	}
	return fmt.Sprintf(msgOpenSealedAgain, i)
}

// settled looks once whether the cluster has replaced every replica that the
// last deploy replaces. It replaces one after another, and waits for each
// until it is open, so all of them can be open before the last one restarts.
func (r *wholeRun) settled(ctx context.Context, meta *config.InstanceMetadata) (bool, error) {
	cl, err := r.writer(ctx, meta, r.c.storage.deployer.newCluster)
	if err != nil {
		return false, err
	}
	return cl.StatefulSetSettled(ctx, tcdeploy.DefaultNamespace, dsdeploy.DefaultName)
}
