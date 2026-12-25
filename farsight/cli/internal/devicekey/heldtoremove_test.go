//go:build unix

package devicekey

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// HeldToRemove reports, for install --abandon's plan (the install wizard's
// design, §5.7), whether the erase would take anything of a role. It must
// count whatever Erase removes of that role, and open no file.

// held is HeldToRemove of both roles on the store at dir, opened for a
// removal.
func held(t *testing.T, dir string) (reader, writer bool) {
	t.Helper()
	s, err := OpenForRemoval(dir)
	if err != nil {
		t.Fatalf("OpenForRemoval: %v", err)
	}
	if reader, err = s.HeldToRemove(Reader); err != nil {
		t.Fatalf("HeldToRemove(reader) = %v", err)
	}
	if writer, err = s.HeldToRemove(Writer); err != nil {
		t.Fatalf("HeldToRemove(writer) = %v", err)
	}
	return reader, writer
}

// A store both roles were enrolled in holds both, whatever its mode, with
// every file in it unreadable or a FIFO, which an open would block on; each
// role goes with its own directory; and an erased store that is still there
// holds none.
func TestHeldToRemoveCountsWhatEraseTakes(t *testing.T) {
	_, dir, _ := enrolBoth(t)
	for _, mode := range []fs.FileMode{0o700, 0o755, 0o777} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		if r, w := held(t, dir); !r || !w {
			t.Errorf("at %v the store holds reader %t, writer %t; want both", mode, r, w)
		}
	}
	for _, role := range []string{"reader", "writer"} {
		files, err := os.ReadDir(filepath.Join(dir, role))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			p := filepath.Join(dir, role, f.Name())
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(p, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	if r, w := held(t, dir); !r || !w {
		t.Errorf("with a FIFO in each file's place the store holds reader %t, writer %t; want both", r, w)
	}
	if err := os.RemoveAll(filepath.Join(dir, "writer")); err != nil {
		t.Fatal(err)
	}
	if r, w := held(t, dir); !r || w {
		t.Errorf("with writer/ gone the store holds reader %t, writer %t; want the reader alone", r, w)
	}
	if err := os.RemoveAll(filepath.Join(dir, "reader")); err != nil {
		t.Fatal(err)
	}
	if r, w := held(t, dir); r || w {
		t.Errorf("an empty store holds reader %t, writer %t", r, w)
	}
}

// What a stopped write or renewal leaves counts as its role's, each under
// the name the package itself gives it, and nothing else does; and Erase
// removes every one of them.
func TestHeldToRemoveCountsLeftovers(t *testing.T) {
	for _, row := range []struct {
		name           string
		reader, writer bool
	}{
		{stagedDirName(Reader), true, false}, {oldDirName(Reader), true, false}, {tmpPrefix + roleDirName(Reader) + "-" + randomSuffix(), true, false},
		{stagedDirName(Writer), false, true}, {oldDirName(Writer), false, true}, {tmpPrefix + stagedDirName(Writer) + "-" + randomSuffix(), false, true},
		{"notes", false, false}, {"readers", false, false}, {tmpPrefix + "notes", false, false},
	} {
		dir := filepath.Join(t.TempDir(), "identity")
		if err := os.MkdirAll(filepath.Join(dir, row.name), 0o700); err != nil {
			t.Fatal(err)
		}
		if r, w := held(t, dir); r != row.reader || w != row.writer {
			t.Errorf("a store of %s holds reader %t, writer %t; want %t, %t", row.name, r, w, row.reader, row.writer)
		}
		s, err := OpenForRemoval(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Erase(); err != nil {
			t.Errorf("Erase of a store of %s = %v", row.name, err)
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("Erase left a store of %s", row.name)
		}
	}
}

// No role is refused; a store that is gone, a link in its place and one that
// cannot be listed are errors, so that the caller does not say nothing is
// there.
func TestHeldToRemoveRefusals(t *testing.T) {
	s, dir, _ := enrolBoth(t)
	if _, err := s.HeldToRemove(Role(0)); err == nil {
		t.Error("HeldToRemove of no role is not refused")
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		if h, err := s.HeldToRemove(Reader); err == nil || h {
			t.Errorf("HeldToRemove of a store it cannot list = %t, %v; want an error", h, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	moved := dir + ".moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if h, err := s.HeldToRemove(Reader); err == nil || h {
		t.Errorf("HeldToRemove of a store that is gone = %t, %v; want an error", h, err)
	}
	if err := os.Symlink(moved, dir); err != nil {
		t.Fatal(err)
	}
	if h, err := s.HeldToRemove(Reader); err == nil || h {
		t.Errorf("HeldToRemove through a link = %t, %v; want an error", h, err)
	}
}
