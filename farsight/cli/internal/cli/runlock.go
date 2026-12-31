package cli

import (
	"errors"
	"fmt"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// One farcast at a time works on one instance (the install wizard's W10,
// step S12): the runs of install, install --abandon and release that write to
// Google for a name, or erase this machine's keys for it, hold that name's
// lock (config's LockRun) from the human's answer to their end, and look at
// what is on this machine only once they hold it. The answer is --confirm,
// --yes, with the line that it may still read from stdin, or a terminal's
// yes. A question on the screen holds nothing, so one that waits over night
// keeps nobody out, and no plan, check, setup shown again, verification or
// read takes it.
//
// The looks that such a run makes at the record and the entry stay (stillPending,
// unchanged, stillPlanned): what changed while a question waited is told by
// them, and so is everything where the system has no such lock.

const (
	// msgRunInProgress refuses a run beside another one, which this one has
	// changed nothing of.
	msgRunInProgress = "another farcast is still working on instance %q, so this one did nothing for it: that one finishes, and records what it did. " +
		"'farcast instances' says when it is done"
	// msgRunNotHeld refuses a run whose lock could not be taken for another
	// reason: the instance, the lock's file and why. A run under sudo that was
	// killed leaves such a file, which no other user may open.
	msgRunNotHeld = "this run could not make sure that no other farcast works on instance %q, so it did nothing for it: its lock, %s in farcast's configuration directory, " +
		"could not be taken (%s). If that file is there and no farcast is at work on this machine, remove it and try again: there is nothing in it"
)

// lockRun is a variable so that a test can have a system with no such lock.
var lockRun = config.Dir.LockRun

// holdRun has this run hold name's lock until done is called. Called again
// while it is held, as where a command goes on in another's code, it holds
// nothing more, and its done lets nothing go: the lock is the outermost's.
func (e *Env) holdRun(name string) (done func(), err error) {
	if e.holds == name {
		return func() {}, nil
	}
	letGo, err := lockRun(e.ConfigDir, name)
	switch {
	case errors.Is(err, config.ErrRunInProgress):
		return nil, withKind(kindRunInProgress, fmt.Errorf(msgRunInProgress, name))
	case err != nil:
		return nil, fmt.Errorf(msgRunNotHeld, name, config.RunLockFile(name), localWords(err))
	}
	e.holds = name
	return func() {
		e.holds = ""
		letGo()
	}, nil
}
