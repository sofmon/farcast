//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// flock is a variable so that a test can have a disk that answers it otherwise.
var flock = syscall.Flock

// noLocksHere reports whether err, flock's, says that the disk has no locks.
// Disks say it in more than one way: that the call is not supported, that a
// file of theirs takes none (EINVAL), or, of a network disk, that its service
// for them does not answer (ENOLCK).
func noLocksHere(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOLCK)
}

// lockRun takes the exclusive lock of the file at path, which it makes where
// there is none, trying for runLockTries.
func lockRun(path string) (letGo func(), err error) {
	for until := time.Now().Add(runLockTries); ; time.Sleep(runLockEvery) {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			if _, none := os.Stat(filepath.Dir(path)); errors.Is(none, fs.ErrNotExist) {
				return func() {}, nil
			}
			return nil, err
		}
		err = flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil && namesFile(path, f) {
			return func() {
				if namesFile(path, f) { // unless a hand took it away meanwhile
					_ = os.Remove(path)
				}
				_ = f.Close()
			}, nil
		}
		_ = f.Close() // which frees the lock of a file that lost its name
		switch {
		case noLocksHere(err):
			// The file goes only where no run can hold it, because the disk does
			// not know the call. The other two answers can be a moment's, as of a
			// network disk whose service did not answer once, and then the file
			// may be another run's, which nobody would see at work any more. An
			// empty one that stays does no harm: the next run takes it as it is.
			if errors.Is(err, errors.ErrUnsupported) {
				_ = os.Remove(path)
			}
			return func() {}, nil
		case err != nil && !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR):
			return nil, err
		case time.Now().After(until):
			return nil, ErrRunInProgress
		}
	}
}

// runLockHeld reports whether a run holds the exclusive lock of the file at
// path.
func runLockHeld(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // which lets the lock go
	return errors.Is(flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// namesFile reports whether path still names the open file f.
func namesFile(path string, f *os.File) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}
	there, err := os.Lstat(path)
	return err == nil && os.SameFile(held, there)
}
