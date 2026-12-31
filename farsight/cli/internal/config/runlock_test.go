//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// runLockDir is a configuration directory with nothing in it.
func runLockDir(t *testing.T) Dir {
	t.Helper()
	d := Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := os.Mkdir(d.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// locked is LockRun, where nothing holds name.
func locked(t *testing.T, d Dir, name string) (letGo func()) {
	t.Helper()
	letGo, err := d.LockRun(name)
	if err != nil {
		t.Fatalf("LockRun(%s) = %v", name, err)
	}
	return letGo
}

// noRunLocks fails t if a lock's file is left in d.
func noRunLocks(t *testing.T, d Dir) {
	t.Helper()
	if left, err := filepath.Glob(filepath.Join(d.Path(), "*.lock")); err != nil || len(left) != 0 {
		t.Errorf("%d locks are left on the disk, %v", len(left), err)
	}
}

// A second run on one name is told at once that another holds it, a look sees
// it, and neither touches another name's. The file says nothing but the name,
// is private to its owner, and goes with its holder.
func TestLockRun(t *testing.T) {
	d := runLockDir(t)
	if d.RunInProgress("atlas") {
		t.Error("a farcast is seen at work where there is no lock")
	}
	noRunLocks(t, d) // a look makes none
	letGo := locked(t, d, "atlas")
	info, err := os.Lstat(filepath.Join(d.Path(), "run-atlas.lock"))
	if err != nil || info.Mode() != 0o600 || info.Size() != 0 {
		t.Errorf("the lock's file is %v, %v; want an empty file only its owner may read", info, err)
	}
	began := time.Now()
	if _, err := d.LockRun("atlas"); !errors.Is(err, ErrRunInProgress) {
		t.Errorf("a second LockRun = %v; want ErrRunInProgress", err)
	}
	if took := time.Since(began); took < runLockTries || took > 5*time.Second {
		t.Errorf("a second LockRun gave up after %v; want it to try for %v and wait for nothing", took, runLockTries)
	}
	if !d.RunInProgress("atlas") || d.RunInProgress("beacon") {
		t.Errorf("seen at work: atlas %t, beacon %t; want atlas alone", d.RunInProgress("atlas"), d.RunInProgress("beacon"))
	}
	locked(t, d, "beacon")()
	locked(t, d, "farcast-atlas")() // a name that install refuses, which a record may have
	letGo()
	if d.RunInProgress("atlas") {
		t.Error("a farcast that ended is seen at work")
	}
	noRunLocks(t, d)
	locked(t, d, "atlas")()
	noRunLocks(t, d)

	// A hand that takes the file away frees the name, and the run that had it
	// does not take the next one's away with it.
	letGo = locked(t, d, "atlas")
	if err := os.Remove(d.runLockPath("atlas")); err != nil {
		t.Fatal(err)
	}
	next := locked(t, d, "atlas")
	letGo()
	if !d.RunInProgress("atlas") {
		t.Error("a run that ended took the next one's lock away")
	}
	next()
	noRunLocks(t, d)
}

// What is no lock of a name is neither taken nor followed: a name that is
// none, a symbolic link in the file's place, and a configuration directory
// that is not there, where there is nothing to work on.
func TestLockRunTakesNothingElse(t *testing.T) {
	d := runLockDir(t)
	for _, name := range []string{"", "../atlas", "a/b", "/", `a\b`} {
		if _, err := d.LockRun(name); err == nil || errors.Is(err, ErrRunInProgress) || d.RunInProgress(name) {
			t.Errorf("LockRun(%q) = %v", name, err)
		}
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(elsewhere, d.runLockPath("atlas")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.LockRun("atlas"); !errors.Is(err, syscall.ELOOP) || errors.Is(err, ErrRunInProgress) {
		t.Errorf("LockRun through a link = %v; want it refused", err)
	}
	if _, err := os.Lstat(elsewhere); !errors.Is(err, fs.ErrNotExist) || d.RunInProgress("atlas") {
		t.Errorf("a link was followed: %v", err)
	}
	none := Dir(filepath.Join(t.TempDir(), "none"))
	locked(t, none, "atlas")()
	if _, err := os.Lstat(none.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a configuration directory was made: %v", err)
	}
}

// A disk that has no locks says so in more than one way, and a run there works
// with none, as before there was one. It leaves no file where the disk does not
// know the call, and an empty one where it only says that it could not lock,
// which the next run takes as it is. What says nothing of the disk refuses the
// run, and names the file.
func TestLockRunOnADiskWithNoLocks(t *testing.T) {
	for _, row := range []struct {
		fault       error
		none, stays bool
	}{
		{fault: syscall.ENOTSUP, none: true}, {fault: syscall.EOPNOTSUPP, none: true}, {fault: syscall.ENOSYS, none: true},
		{fault: syscall.ENOLCK, none: true, stays: true}, {fault: syscall.EINVAL, none: true, stays: true},
		{fault: syscall.EIO}, {fault: syscall.EACCES}, {fault: syscall.EBADF},
	} {
		t.Run(row.fault.Error(), func(t *testing.T) {
			d := runLockDir(t)
			saved := flock
			flock = func(int, int) error { return row.fault }
			t.Cleanup(func() { flock = saved })
			letGo, err := d.LockRun("atlas")
			if d.RunInProgress("atlas") {
				t.Error("a farcast is seen at work")
			}
			if row.none {
				if err != nil {
					t.Fatalf("LockRun = %v; want no lock and no refusal", err)
				}
				left := func() {
					t.Helper()
					if !row.stays {
						noRunLocks(t, d)
					} else if info, err := os.Lstat(d.runLockPath("atlas")); err != nil || info.Size() != 0 {
						t.Errorf("the lock's file is %v, %v; want it left, and empty", info, err)
					}
				}
				left()
				locked(t, d, "atlas")() // nothing is held, so a second one is not refused
				letGo()
				left()
				flock = saved // the disk has locks again
				letGo = locked(t, d, "atlas")
				if !d.RunInProgress("atlas") {
					t.Error("a run that took the file that was left is not seen at work")
				}
				letGo()
				noRunLocks(t, d)
				return
			}
			if !errors.Is(err, row.fault) || errors.Is(err, ErrRunInProgress) || !strings.Contains(err.Error(), RunLockFile("atlas")) || strings.Contains(err.Error(), d.Path()) {
				t.Errorf("LockRun = %v; want the fault, and the file by its name", err)
			}
		})
	}
}

// A disk that says once that it could not lock ends no other run's protection:
// the run that was told so goes on without a lock, and the file stays that of
// the run that holds it, which is still seen at work and refuses the next one.
func TestLockRunLeavesTheFileOfARunThatHoldsIt(t *testing.T) {
	for _, fault := range []error{syscall.ENOLCK, syscall.EINVAL} {
		t.Run(fault.Error(), func(t *testing.T) {
			d := runLockDir(t)
			letGo := locked(t, d, "atlas")
			saved := flock
			t.Cleanup(func() { flock = saved })
			flock = func(int, int) error { return fault }
			second := locked(t, d, "atlas")
			flock = saved
			if !d.RunInProgress("atlas") {
				t.Error("the run that holds the lock is not seen at work any more")
			}
			if _, err := d.LockRun("atlas"); !errors.Is(err, ErrRunInProgress) {
				t.Errorf("a third LockRun = %v; want ErrRunInProgress", err)
			}
			second() // it holds nothing, and lets nothing go
			if !d.RunInProgress("atlas") {
				t.Error("a run without a lock let another one's go")
			}
			letGo()
			noRunLocks(t, d)
		})
	}
}

// Runs that begin and end at every moment never hold one name together,
// though each removes the file that the next one may have opened. Each holds
// it long enough for another to come.
func TestLockRunIsHeldByOne(t *testing.T) {
	d := runLockDir(t)
	var holding, took atomic.Int32
	var wg sync.WaitGroup
	until := time.Now().Add(time.Second)
	for range 8 {
		wg.Go(func() {
			for time.Now().Before(until) {
				letGo, err := d.LockRun("atlas")
				if errors.Is(err, ErrRunInProgress) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				if n := holding.Add(1); n != 1 {
					t.Errorf("%d runs hold it at once", n)
				}
				took.Add(1)
				time.Sleep(200 * time.Microsecond)
				holding.Add(-1)
				letGo()
			}
		})
	}
	wg.Wait()
	if took.Load() < 50 {
		t.Errorf("it was taken %d times in a second", took.Load())
	}
	noRunLocks(t, d)
}

// The other process of these tests: the test binary run again, which does what
// runLockChild says to the configuration directory it is given.
const runLockChild = "FARCAST_TEST_RUN_LOCK_CHILD"

func runLockProcess(t *testing.T, does string, d Dir) (said *bufio.Scanner, kill func()) {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestRunLockAcrossProcesses$")
	c.Env = append(os.Environ(), runLockChild+"="+does, runLockChild+"_DIR="+d.Path())
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	kill = sync.OnceFunc(func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	})
	t.Cleanup(kill)
	return bufio.NewScanner(out), kill
}

// Between processes: the lock of one is seen and is not taken by another; one
// that is killed frees it, whose file the next run takes and removes; and a
// process that looks without end keeps no run from beginning.
func TestRunLockAcrossProcesses(t *testing.T) {
	switch d := Dir(os.Getenv(runLockChild + "_DIR")); os.Getenv(runLockChild) {
	case "holds":
		if _, err := d.LockRun("atlas"); err != nil {
			t.Fatal(err)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		return
	case "looks":
		fmt.Println("looks")
		for until := time.Now().Add(time.Minute); time.Now().Before(until); {
			d.RunInProgress("atlas")
		}
		return
	}
	t.Run("killed", func(t *testing.T) {
		d := runLockDir(t)
		said, kill := runLockProcess(t, "holds", d)
		if !said.Scan() || said.Text() != "held" {
			t.Fatalf("the other process says %q", said.Text())
		}
		if _, err := d.LockRun("atlas"); !errors.Is(err, ErrRunInProgress) || !d.RunInProgress("atlas") {
			t.Errorf("beside a run in another process LockRun = %v, seen at work: %t", err, d.RunInProgress("atlas"))
		}
		kill()
		if _, err := os.Lstat(d.runLockPath("atlas")); err != nil || d.RunInProgress("atlas") {
			t.Errorf("after the kill the file is %v, and it is seen at work: %t; want the file and no run", err, d.RunInProgress("atlas"))
		}
		// Looks at once do not take one another for a run.
		var wg sync.WaitGroup
		var seen atomic.Int32
		for range 4 {
			wg.Go(func() {
				for range 2000 {
					if d.RunInProgress("atlas") {
						seen.Add(1)
					}
				}
			})
		}
		wg.Wait()
		if n := seen.Load(); n != 0 {
			t.Errorf("%d looks beside others saw a run where there is none", n)
		}
		locked(t, d, "atlas")()
		noRunLocks(t, d)
	})
	t.Run("looked at", func(t *testing.T) {
		d := runLockDir(t)
		said, _ := runLockProcess(t, "looks", d)
		if !said.Scan() || said.Text() != "looks" {
			t.Fatalf("the other process says %q", said.Text())
		}
		for i := range 300 {
			letGo, err := d.LockRun("atlas")
			if err != nil {
				t.Fatalf("run %d was refused beside a look: %v", i, err)
			}
			letGo()
			if d.RunInProgress("atlas") {
				t.Fatalf("after run %d another look is taken for a run", i)
			}
		}
	})
}
