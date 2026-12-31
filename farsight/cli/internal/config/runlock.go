package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// The lock of a run (W10's S12). One farcast at a time works on one
// instance: whatever writes to Google for a name, or erases this machine's
// keys for it, holds that name's lock from the human's answer to its end. A
// terminal's run and the app's, or two of either, would otherwise each ask
// Google for a cluster, or one erase what the other still needs.
//
// It is an advisory flock on a file of its own, so the system frees it
// however its holder ends, a kill among it. It is one lock per name and not
// one per directory, because an install moves from pending/<name> to
// instances/<name> while it runs, and both may be there at once. The file is
// in the configuration directory itself, holds nothing, and says no more than
// the name, which those two directories say too.
//
// The holder removes the file while it still holds it, so a release and an
// abandon leave nothing of the name behind. A taker that opened the file
// before that holds the lock of a file with no name, which nobody else will
// open: it looks whether the path still names its file, and tries again where
// it does not. A run that was killed leaves the file, which says nothing: the
// next run takes it as it is, and removes it.

// ErrRunInProgress says that another farcast holds the name's lock.
var ErrRunInProgress = errors.New("another farcast is at work on this instance")

const (
	// runLockTries is how long LockRun tries. It never waits for a run to
	// end, which takes minutes: it only outlasts a look (RunInProgress),
	// which holds the lock for less than a millisecond.
	runLockTries = 250 * time.Millisecond
	// runLockEvery is how often it tries: often, because the app looks again
	// and again while a run goes on.
	runLockEvery = 2 * time.Millisecond
)

// runLockPath is the file of name's lock.
func (d Dir) runLockPath(name string) string {
	return filepath.Join(string(d), RunLockFile(name))
}

// RunLockFile is the name of the file of name's lock, in the configuration
// directory.
func RunLockFile(name string) string { return "run-" + name + ".lock" }

// LockRun takes name's lock for a run that will write to Google or erase
// keys for it, and gives the function that lets it go. Where another farcast
// holds it, it is ErrRunInProgress, and this run must change nothing. A
// second LockRun in one process is refused as one of another is, so a run
// takes it once.
//
// Where there is no configuration directory there is nothing of any name to
// work on, and no lock is made. Where the system, or the disk the directory
// is on, has no flock, there is none either, and two runs at once are told
// apart by the looks at the record alone, as before this lock. Where the disk
// only says that it could not lock, the lock's empty file stays, since another
// run may hold it. Any other failure refuses the run, in an error that names
// the file.
func (d Dir) LockRun(name string) (letGo func(), err error) {
	if !runLockNamed(name) {
		return nil, fmt.Errorf("a farcast can hold no lock for the name %q", name)
	}
	path := d.runLockPath(name)
	letGo, err = lockRun(path)
	if err != nil && !errors.Is(err, ErrRunInProgress) {
		return nil, d.fileErr("take the lock %s", path, err)
	}
	return letGo, err
}

// RunInProgress reports whether a farcast is at work on name now. It takes
// the lock as readers do, and lets it go at once, so it neither refuses a run
// that begins nor is seen as one by another look; it makes and removes
// nothing. What it cannot tell, a file it may not open among it, is false.
func (d Dir) RunInProgress(name string) bool {
	return runLockNamed(name) && runLockHeld(d.runLockPath(name))
}

// runLockNamed reports whether name can be in the name of a file. The rule
// for an instance's name (ValidateInstanceName) is stricter, and a command
// says for itself what it makes of a record under a name that breaks it.
func runLockNamed(name string) bool {
	return name != "" && filepath.Base(name) == name && !strings.ContainsAny(name, `/\`)
}
