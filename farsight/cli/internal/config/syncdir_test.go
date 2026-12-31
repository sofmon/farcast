package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// SyncInstance has the disk take the three names a record stands under, its
// own directory first, and stops at the first it does not take, in words that
// name no absolute path.
func TestSyncInstance(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := d.CreateInstance("atlas"); err != nil {
		t.Fatal(err)
	}
	want := []string{d.InstancePath("atlas"), filepath.Join(d.Path(), "instances"), d.Path()}
	for failing := range len(want) + 1 {
		var seen []string
		stop := ObserveSyncs(func(path string) error {
			seen = append(seen, path)
			if len(seen) == failing+1 {
				return &os.PathError{Op: "sync", Path: path, Err: syscall.EIO}
			}
			return nil
		})
		err := d.SyncInstance("atlas")
		stop()
		if failing == len(want) {
			if err != nil || fmt.Sprint(seen) != fmt.Sprint(want) {
				t.Errorf("SyncInstance = %v, of %q; want %q", err, seen, want)
			}
			continue
		}
		if !errors.Is(err, syscall.EIO) || strings.Contains(err.Error(), d.Path()) || len(seen) != failing+1 {
			t.Errorf("SyncInstance = %v after %d directories; want the fault at directory %d, with no absolute path", err, len(seen), failing+1)
		}
	}
	if err := d.SyncInstance("beacon"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("SyncInstance of no instance = %v", err)
	}
}

// A disk that cannot be asked for it is no error: there is no more to do.
func TestSyncDirPassesOverWhatNoDiskDoes(t *testing.T) {
	dir := t.TempDir()
	for _, row := range []struct {
		fault error
		want  error
	}{{syscall.EINVAL, nil}, {syscall.ENOTSUP, nil}, {syscall.ENOSYS, nil}, {syscall.EIO, syscall.EIO}, {syscall.EACCES, syscall.EACCES}, {nil, nil}} {
		stop := ObserveSyncs(func(string) error {
			if row.fault == nil {
				return nil
			}
			return &os.PathError{Op: "sync", Path: dir, Err: row.fault}
		})
		if err := SyncDir(dir); !errors.Is(err, row.want) || (err == nil) != (row.want == nil) {
			t.Errorf("SyncDir where the disk says %v = %v; want %v", row.fault, err, row.want)
		}
		stop()
	}
}
