package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"

	farcast "github.com/sofmon/farcast/sdk/go"
)

// lockedMark is the file that makes a folder read as locked storage, and
// readOnlyMark the one that makes it take no write and no delete. The sample
// board in testdata has the second: the program tidies what it keeps, and
// must never tidy a folder of the repository.
const (
	lockedMark   = "locked"
	readOnlyMark = "read-only"
)

// A folder is a pretended storage: a folder on this machine, laid out as the
// application's own part of storage is. It is for looking at the site, with a
// board, where no FarCast is. `farcast storage cp -r` writes the same layout,
// so a copy of a real board can be looked at too.
//
// It answers as storage does. A folder that is not there cannot be reached,
// and one that holds a file named "locked" is sealed: that is how to see what
// the board says when its storage is locked, without locking anything.
//
// It writes too, so that the form can be tried here. An object is one file,
// put in its place only when it is whole, as storage itself does. A folder
// that holds a file named "read-only" is only read.
type folder struct {
	dir string
}

var _ farcast.StorageAPI = folder{}

func (f folder) open() (*os.Root, error) {
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return nil, fmt.Errorf("%w: the folder cannot be opened", farcast.ErrStorageUnavailable)
	}
	if _, err := root.Lstat(lockedMark); err == nil {
		_ = root.Close()
		return nil, farcast.ErrStorageSealed
	}
	return root, nil
}

// writable opens the folder for a write or a delete.
func (f folder) writable(key string) (*os.Root, error) {
	if !validKey(key, false) || key == lockedMark || key == readOnlyMark {
		return nil, farcast.ErrInvalidKey
	}
	root, err := f.open()
	if err != nil {
		return nil, err
	}
	if _, err := root.Lstat(readOnlyMark); err == nil {
		_ = root.Close()
		return nil, fmt.Errorf("%w: the folder is only for reading", farcast.ErrPermission)
	}
	return root, nil
}

// validKey holds a key to what the keyholder would take: whole segments, and
// none that leads upwards.
func validKey(key string, prefix bool) bool {
	if prefix {
		key = strings.TrimSuffix(key, "/")
	}
	if key == "" {
		return prefix
	}
	for seg := range strings.SplitSeq(key, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, "\\\x00") {
			return false
		}
	}
	return true
}

func (f folder) Read(_ context.Context, key string) ([]byte, error) {
	if !validKey(key, false) {
		return nil, farcast.ErrInvalidKey
	}
	root, err := f.open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(key)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return nil, farcast.ErrObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%w: the folder cannot be read", farcast.ErrStorageUnavailable)
	}
	data, err := root.ReadFile(key)
	if err != nil {
		return nil, fmt.Errorf("%w: the folder cannot be read", farcast.ErrStorageUnavailable)
	}
	return data, nil
}

func (f folder) List(_ context.Context, prefix string) ([]string, error) {
	if !validKey(prefix, true) {
		return nil, farcast.ErrInvalidKey
	}
	root, err := f.open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	keys := []string{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasPrefix(name, prefix) && name != lockedMark && name != readOnlyMark && !strings.HasSuffix(name, ".part") {
			keys = append(keys, name)
		}
		return nil
	})
	if err != nil {
		// Never a part of the listing: "could not look" is not "nothing there".
		return nil, fmt.Errorf("%w: the folder cannot be listed", farcast.ErrStorageUnavailable)
	}
	sort.Strings(keys)
	return keys, nil
}

func (f folder) Write(_ context.Context, key string, data []byte) error {
	root, err := f.writable(key)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	fail := fmt.Errorf("%w: the folder cannot be written", farcast.ErrStorageUnavailable)
	if dir := path.Dir(key); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return fail
		}
	}
	// Under another name first: a reader never finds half an object.
	part := key + ".part"
	if err := root.WriteFile(part, data, 0o600); err != nil {
		return fail
	}
	if err := root.Rename(part, key); err != nil {
		_ = root.Remove(part)
		return fail
	}
	return nil
}

func (f folder) Delete(_ context.Context, key string) error {
	root, err := f.writable(key)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(key)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return farcast.ErrObjectNotFound
	}
	if err != nil || root.Remove(key) != nil {
		return fmt.Errorf("%w: the folder cannot be written", farcast.ErrStorageUnavailable)
	}
	return nil
}
