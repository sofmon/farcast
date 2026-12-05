package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The config directory lies under the operator's home directory, whose path
// names the operator's account on this machine, and config's errors reach
// farcast's output, the documents 'instances' and 'world' print, and the
// app. So no error of this package carries an absolute path: each names its
// file relative to the config directory (instances/<name>/metadata.yaml),
// with the system's error alone (permission denied), never the os package's
// own text, which quotes the path it was given (the ADR 0024 M3b.8 sweep,
// the design's §20, V6).
//
// An error that came from the os package keeps what its callers read it
// by: errors.Is (fs.ErrNotExist, fs.ErrPermission, fs.ErrExist) matches as
// it did, and errors.As finds the *fs.PathError, or the *os.LinkError,
// naming the same relative path around the same system error.

// Names an error gives in place of a path relative to the config directory
// that would not be one: the config directory itself, and a directory above
// it, where creating the config directory can fail.
const (
	relConfigDir = "the config directory"
	relAbove     = "a directory above the config directory"
)

// rel is path's name relative to d, for an error's text. path is one this
// package built from d.
func (d Dir) rel(path string) string {
	r, err := filepath.Rel(filepath.Clean(string(d)), filepath.Clean(path))
	switch {
	case err != nil, r == "..", strings.HasPrefix(r, ".."+string(filepath.Separator)):
		return relAbove
	case r == ".":
		return relConfigDir
	}
	return filepath.ToSlash(r)
}

// relPath is err, an error the os package returned for a path under d, with
// that path relative to d: a *fs.PathError or an *os.LinkError keeps its
// type, its operation and its system error, so its text is the os
// package's with the relative name, and os.IsNotExist reads it as it did.
// Any other error is returned as it is: no other error this package wraps
// names a path.
func (d Dir) relPath(err error) error {
	switch e := err.(type) {
	case *fs.PathError:
		return &fs.PathError{Op: e.Op, Path: d.rel(e.Path), Err: e.Err}
	case *os.LinkError:
		return &os.LinkError{Op: e.Op, Old: d.rel(e.Old), New: d.rel(e.New), Err: e.Err}
	}
	return err
}

// fileError is an error about a file under the config directory: what was
// being done to it, in words whose one %s is its name relative to the
// config directory, and the system's error alone. It unwraps to a
// *fs.PathError naming the same relative path around that system error.
type fileError struct {
	what string
	pe   *fs.PathError
}

func (e *fileError) Error() string { return e.what + ": " + e.pe.Err.Error() }
func (e *fileError) Unwrap() error { return e.pe }

// fileErr is err, which an operation on path under d returned, as a
// fileError: format, with path's relative name in its one %s, then the
// system's error alone. The system's error is a *fs.PathError's or an
// *os.LinkError's Err, or err itself (a lock's errno); the operation is
// theirs, or format's first word.
func (d Dir) fileErr(format, path string, err error) error {
	r := d.rel(path)
	op, sys := strings.Fields(format)[0], err
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		op, sys = pe.Op, pe.Err
	case errors.As(err, &le):
		op, sys = le.Op, le.Err
	}
	return &fileError{what: fmt.Sprintf(format, r), pe: &fs.PathError{Op: op, Path: r, Err: sys}}
}

// readFile is the package's readFile, told to the observer as it is, with
// an error's path relative to d.
func (d Dir) readFile(path string) ([]byte, error) {
	b, err := readFile(path)
	if err != nil {
		return nil, d.relPath(err)
	}
	return b, nil
}

// statExists reports whether path, under d, is there: absent is false and
// no error, and any other stat error is returned with its path relative to
// d.
func (d Dir) statExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, d.relPath(err)
	}
	return true, nil
}
