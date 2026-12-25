package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A carrier moves the board's objects between the FarCast's storage and the
// folder on this machine. Names are the ones below the application's own
// part of storage, such as board/shown/photos-for-five/2027-01-12-k7f2m9.
type carrier interface {
	// fetch copies everything below a place into a folder here, and leaves
	// what is there already as it is: an object is written once and never
	// changed.
	fetch(place, dir string) error
	// send copies a folder's files below a place, and leaves an object that
	// is there already as it is.
	send(dir, place string) error
	// remove deletes objects, in the order given. One that is not there is
	// deleted. It stops at the first that cannot be deleted.
	remove(keys []string) error
}

// A viaFarcast carries through the operator's own farcast, as the design's
// section 4 says: there is no way in for an administrator on the internet,
// and so none to break into. farcast asks before it uploads or deletes, once
// for each command, and the helper never answers for the operator.
type viaFarcast struct {
	farcast  string // the command
	instance string // the FarCast's own name
	app      string // the application's own part of storage, ending in "/"
	out      io.Writer
	run      func(name string, args ...string) error
}

func newViaFarcast(farcast, instance, app string, out io.Writer) *viaFarcast {
	v := &viaFarcast{farcast: farcast, instance: instance, app: app, out: out}
	v.run = func(name string, args ...string) error {
		cmd := exec.Command(name, args...)
		// The operator answers farcast's own questions themselves.
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return v
}

func (v *viaFarcast) at(key string) string { return v.instance + ":" + v.app + key }

func (v *viaFarcast) do(args ...string) error {
	_, _ = fmt.Fprintln(v.out, "\n> "+v.farcast+" "+strings.Join(args, " "))
	if err := v.run(v.farcast, args...); err != nil {
		return fmt.Errorf("%s %s: %w", v.farcast, strings.Join(args[:2], " "), err)
	}
	return nil
}

func (v *viaFarcast) fetch(place, dir string) error {
	return v.do("storage", "cp", "-r", "--skip-existing", v.at(place), dir)
}

func (v *viaFarcast) send(dir, place string) error {
	return v.do("storage", "cp", "-r", "--skip-existing", dir, v.at(place))
}

// removeAtOnce is how many objects one farcast command is asked to delete.
// farcast asks once for each command, and a "no" leaves every object of that
// command where it is. It deletes in the order it is given and stops at the
// first delete that fails (rmExact and deleteListed, in farcast's storage.go).
// Whoever needs objects to go together gives no more than this at once
// (clearNew).
const removeAtOnce = 200

func (v *viaFarcast) remove(keys []string) error {
	for len(keys) > 0 {
		n := min(len(keys), removeAtOnce)
		args := []string{"storage", "rm"}
		for _, key := range keys[:n] {
			args = append(args, v.at(key))
		}
		if err := v.do(args...); err != nil {
			return err
		}
		keys = keys[n:]
	}
	return nil
}

// An inFolder carries to a folder on this machine that stands in for
// storage: the one the site's program takes with -board. With it the helper
// can be tried where no FarCast is.
type inFolder struct{ dir string }

func (f inFolder) fetch(place, dir string) error { return copyTree(filepath.Join(f.dir, place), dir) }
func (f inFolder) send(dir, place string) error  { return copyTree(dir, filepath.Join(f.dir, place)) }

func (f inFolder) remove(keys []string) error {
	for _, key := range keys {
		if err := os.Remove(filepath.Join(f.dir, filepath.FromSlash(key))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// copyTree copies the files below one folder to the same places below
// another, and leaves a file that is there already as it is.
func copyTree(from, to string) error {
	err := filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(from, name)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if _, err := os.Lstat(target); err == nil {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return writeFile(target, data)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil // nothing is there to copy
	}
	return err
}

// writeFile writes a file that only its owner may read: what waits to be
// read was not shown to anybody yet.
func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o600)
}
