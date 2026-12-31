package config

import (
	"errors"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
)

// syncObserver, when set, is told each directory SyncDir is asked for, and can
// fail it: the tests' way to a disk that does. Nil in product code.
var syncObserver atomic.Pointer[func(path string) error]

// ObserveSyncs calls f with every directory SyncDir has the disk take, before
// it does, until stop: an error f returns is SyncDir's. A test proves with it
// what was on the disk before something else was done.
func ObserveSyncs(f func(path string) error) (stop func()) {
	syncObserver.Store(&f)
	return func() { syncObserver.CompareAndSwap(&f, nil) }
}

// SyncDir has the disk take the names in the directory at path. A file's own
// Sync has it take what the file holds, and says nothing of its name, so
// after a power cut a rename, a new file or a removal can be undone until the
// directory was synced too. A system or a disk that cannot be asked for it
// (Windows, some network disks) is no error: there is no more to do there.
func SyncDir(path string) error {
	err := syncDir(path)
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) {
		return nil
	}
	return err
}

func syncDir(path string) error {
	if f := syncObserver.Load(); f != nil {
		if err := (*f)(path); err != nil {
			return err
		}
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	err = dir.Sync()
	if closed := dir.Close(); err == nil {
		err = closed
	}
	return err
}

// SyncInstance has the disk take the names instance name's record stands
// under: its own directory's, that one's in instances/, and that one's in the
// configuration directory. The record's bytes were synced when it was saved
// (stageFile). After it a power cut leaves the record as it was last saved.
func (d Dir) SyncInstance(name string) error {
	for _, dir := range []string{d.instanceDir(name), d.instancesDir(), string(d)} {
		if err := SyncDir(dir); err != nil {
			return d.fileErr("sync %s", dir, err)
		}
	}
	return nil
}
