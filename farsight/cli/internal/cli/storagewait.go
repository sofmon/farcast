package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// The wait for a new FarCast's storage (the wizard's W5b). A replica of the
// keyholder listens only once it has read the bucket as itself, and until its
// grant on the bucket has spread at Google it restarts on a refusal. So
// after a first deploy, replicas that answer show that DataSphere's part of an
// install works. After a later one they may be the replicas of the deploy
// before it, still up while the new ones start: an answer says that they
// answer, and not which deploy made them. They answer sealed, and nothing here
// holds a key: the opening comes after it (storageopen.go).

// Variables for the package's tests.
var (
	// storageWaitBound is how long the replicas have to answer: the time a
	// grant takes to spread, and on top of it the back-off of a Pod that
	// crashed until then.
	storageWaitBound = 15 * time.Minute
	// storageWaitPause is the pause between two tries. In whole seconds, as
	// a line of the log tells it.
	storageWaitPause = 10 * time.Second
	// storageTryBound ends a try that hangs, well inside the two minutes
	// after which the app says it has heard nothing.
	storageTryBound = time.Minute
	// storageWaitClock is the wait's clock.
	storageWaitClock = wallSettleClock
)

const (
	// msgStorageSpreading is said once, at the first try that did not pass:
	// the bound.
	msgStorageSpreading = "DataSphere's replicas do not all answer yet, most likely because their grant on the bucket is still spreading at Google. " +
		"That typically takes 2 minutes, and can take 7 minutes or longer; waiting up to %s.\n"
	msgStorageWaitStopped = "stopped waiting for DataSphere's replicas to answer: %w"
	msgStorageNoReplicas  = "instance %q's record names no keyholder, so no replica of DataSphere can answer"
	msgStorageNoTunnel    = "instance %q's record names no address, so DataSphere's replicas cannot be reached"
	msgStorageIdentity    = "this machine's identity for the tunnel of %q cannot be used: %w"
	msgStorageRefused     = "this machine's certificate was refused on the way to DataSphere's replicas: %w"
	msgStorageOtherName   = "DataSphere's replica %d answers for another instance than %q"
)

// storageSeen is what a wait saw of an instance's keyholder.
type storageSeen int

const (
	// storageNotSeen: not every replica answered in time. They may yet.
	storageNotSeen storageSeen = iota
	// storageSealed: every replica answers, and none holds a key.
	storageSealed
	// storageUnsealed: every replica answers, and one or more hold keys.
	storageUnsealed
)

// storageAnswer is a wait's end. cause is why the last try did not pass, and
// nil unless seen is storageNotSeen. It can carry a replica's words, so
// whoever prints it makes them safe (terminalText).
type storageAnswer struct {
	seen  storageSeen
	cause error
}

// waitForStorage waits until every replica of instance name's keyholder
// answers over the tunnel, all in one try, and says whether they hold keys.
// Not to see that in time is an answer and no error. An error is what no
// waiting changes: a record or an identity on this machine that no replica can
// be asked with, a refusal of this machine's certificate, a replica that says
// it is another instance's, or the end of ctx.
//
// open reaches the replicas; nil dials them, as every storage command does.
// Each try opens a new tunnel, since the last one may be what failed. No
// failure names a command to run: that is the caller's to say.
func waitForStorage(ctx context.Context, env *Env, name string, open keyholderOpener) (storageAnswer, error) {
	if open == nil {
		open = openKeyholderDefault
	}
	clock, pause := storageWaitClock(), storageWaitPause
	until := clock.now().Add(storageWaitBound)
	bounded, cancel := context.WithTimeout(ctx, storageWaitBound)
	defer cancel()

	answered := env.Events.step(phaseStorageWait, partDatasphered)
	var cause error
	for attempt := 1; ; attempt++ {
		seen, final, err := askStorage(bounded, env, name, open)
		switch {
		case err == nil:
			return storageAnswer{seen: seen}, answered(nil)
		case ctx.Err() != nil:
			return storageAnswer{}, fmt.Errorf(msgStorageWaitStopped, ctx.Err())
		case final:
			return storageAnswer{}, err
		}
		// The try that the bound cut short says nothing of the replicas.
		if cause == nil || bounded.Err() == nil {
			cause = err
		}
		if !clock.now().Add(pause).Before(until) {
			return storageAnswer{cause: cause}, nil
		}
		env.Events.wait(phaseStorageWait, partDatasphered, eventWaited{attempt: attempt, retryIn: pause, until: until})
		if attempt == 1 && env.Events == nil {
			fprintf(env.Err, msgStorageSpreading, waitWords(storageWaitBound))
		}
		if err := clock.sleep(ctx, pause); err != nil {
			return storageAnswer{}, fmt.Errorf(msgStorageWaitStopped, err)
		}
	}
}

// askStorage is one try: every replica the record names now, asked for its
// state and nothing else. final marks an error that no later try changes. A
// replica that did not answer does not keep the others from being asked, one
// of which may say something final.
func askStorage(ctx context.Context, env *Env, name string, open keyholderOpener) (_ storageSeen, final bool, _ error) {
	replicas, err := storageReplicas(env.ConfigDir, name)
	if err != nil {
		return storageNotSeen, true, err
	}
	ctx, cancel := context.WithTimeout(ctx, storageTryBound)
	defer cancel()
	client, done, err := open(ctx, env, name)
	if err != nil {
		if certificateRefused(err) {
			return storageNotSeen, true, storageCertificateRefused(err)
		}
		return storageNotSeen, false, withoutTunnelAdvice(err)
	}
	defer done()

	seen := storageSealed
	var silent error
	for i := range replicas {
		st, err := client.State(ctx, i)
		switch {
		case certificateRefused(err):
			return storageNotSeen, true, storageCertificateRefused(err)
		case err != nil:
			if silent == nil {
				silent = err
			}
		case st.Instance != name:
			return storageNotSeen, true, withKind(kindTunnelUnreachable, fmt.Errorf(msgStorageOtherName, i, name))
		case !st.Sealed():
			seen = storageUnsealed
		}
	}
	if silent != nil {
		return storageNotSeen, false, silent
	}
	return seen, false, nil
}

// storageReplicas is how many replicas the record of name gives its
// keyholder, or why this machine can ask none of them, however long it waits.
// It is read for every try: a release may have begun meanwhile, or another
// farcast have deployed another number.
func storageReplicas(dir config.Dir, name string) (int, error) {
	meta, err := loadRecord(dir, name)
	if err != nil {
		return 0, err
	}
	if err := checkRecordIdentity(name, meta); err != nil {
		return 0, err
	}
	if err := releasingRefused(name, meta); err != nil {
		return 0, err
	}
	if meta.Keyholder == nil || !meta.Keyholder.Deployed {
		return 0, fmt.Errorf(msgStorageNoReplicas, name)
	}
	if meta.Carrier == nil || meta.Carrier.Endpoint == "" {
		return 0, withKind(kindNotConnected, fmt.Errorf(msgStorageNoTunnel, name))
	}
	if err := storageIdentity(dir, name); err != nil {
		return 0, withKind(kindRecordUnreadable, fmt.Errorf(msgStorageIdentity, name, err))
	}
	return replicaCount(meta), nil
}

// storageIdentity is why this machine's files for the tunnel of name cannot
// be dialled with, or nil. The dial reads them itself, and its failure would
// look like a tunnel that does not answer yet. It opens the three files a dial
// uses, and never the CA's key.
func storageIdentity(dir config.Dir, name string) error {
	if err := dir.CheckInstanceMTLS(name); err != nil {
		return err
	}
	id, err := dir.LoadDialIdentity(name)
	if err != nil {
		return err
	}
	_, err = clientIdentity(config.MTLSMaterial{
		CACertPEM: id.CACertPEM, ClientCertPEM: id.ClientCertPEM, ClientKeyPEM: id.ClientKeyPEM,
	}, name)
	return err
}

// certificateRefused reports whether err is the far side's refusal of the
// certificate this machine presented, FatLine's or a replica's: a TLS alert
// about a certificate. In TLS 1.3 a server sends one only after this machine
// has verified the server's own, and no wait gives this machine another.
func certificateRefused(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "remote error" && strings.Contains(op.Err.Error(), "certificate")
}

func storageCertificateRefused(err error) error {
	return withKind(kindTunnelUnreachable, fmt.Errorf(msgStorageRefused, withoutTunnelAdvice(err)))
}
