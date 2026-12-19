//go:build unix

package devicekey

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// ADR 0024 M3b.14, fix round 1 (D-1): OpenForRemovalIn opens a store that
// is a name in a root its caller holds, install --abandon's pending entry,
// and every check and removal of that store goes through the root. A link
// put in place of the directory the root was opened on redirects nothing:
// Erase, RemoveRole and AnchorToRemove act on the directory the root opened,
// and another store the link points at is untouched. A link put in place of
// the store itself is refused. Failures name roles and paths, never a key
// or an ID.

// m3b14fix1Stores enrols a store at <base>/entry/identity and another at
// <base>/other/identity, opens a root on <base>/entry, closed when the test
// ends, and gives the base, the root and the first store's identities.
func m3b14fix1Stores(t *testing.T) (base string, root *os.Root, ids []Identity) {
	t.Helper()
	base = t.TempDir()
	for _, d := range []string{"entry", "other"} {
		if err := os.Mkdir(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
		_, got, err := Enrol(rand.Reader, filepath.Join(base, d, "identity"), []Role{Reader, Writer}, t0)
		if err != nil {
			t.Fatalf("Enrol: %v", err)
		}
		if d == "entry" {
			ids = got
		}
	}
	root, err := os.OpenRoot(filepath.Join(base, "entry"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return base, root, ids
}

// m3b14fix1Swap moves p aside, to p+".away", and puts a symbolic link to
// target in its place; it returns where p went.
func m3b14fix1Swap(t *testing.T, p, target string) string {
	t.Helper()
	moved := p + ".away"
	if err := os.Rename(p, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	return moved
}

// With <base>/entry swapped for a link to <base>/other after the root was
// opened, before the store is opened or used: OpenForRemovalIn opens the
// store in the root's directory, even where the path now leads nowhere;
// AnchorToRemove reads that store's anchors; RemoveRole and Erase remove
// that store; and the other store is untouched.
func TestOpenForRemovalInActsOnTheOpenedDirectory(t *testing.T) {
	for _, row := range []struct {
		name   string
		target func(base string) string
		before bool // swapped before OpenForRemovalIn, else after it
	}{
		{"to another store, after the open", func(base string) string { return filepath.Join(base, "other") }, false},
		{"to another store, before the open", func(base string) string { return filepath.Join(base, "other") }, true},
		{"to nothing, before the open", func(base string) string { return filepath.Join(base, "absent") }, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			base, root, ids := m3b14fix1Stores(t)
			other := snapshot(t, filepath.Join(base, "other"))
			entry := filepath.Join(base, "entry")
			var moved string
			if row.before {
				moved = m3b14fix1Swap(t, entry, row.target(base))
			}
			s, err := OpenForRemovalIn(root, "identity")
			if err != nil {
				t.Fatalf("OpenForRemovalIn: %v", err)
			}
			if !row.before {
				moved = m3b14fix1Swap(t, entry, row.target(base))
			}
			for _, ident := range ids {
				der, id, err := s.AnchorToRemove(ident.Role())
				if err != nil || !bytes.Equal(der, ident.AnchorDER()) || !id.Equal(ident.ID()) {
					t.Errorf("AnchorToRemove(%s) is not the opened store's anchor: %v", ident.Role(), err)
				}
			}
			if err := s.RemoveRole(Writer); err != nil {
				t.Errorf("RemoveRole(Writer): %v", err)
			}
			if _, err := os.Lstat(filepath.Join(moved, "identity", "writer")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the opened store's writer/ is there after RemoveRole: %v", err)
			}
			if err := s.Erase(); err != nil {
				t.Errorf("Erase: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(moved, "identity")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the opened store is there after Erase: %v", err)
			}
			if after := snapshot(t, filepath.Join(base, "other")); !sameFiles(other, after) || len(after) == 0 {
				t.Errorf("the other store changed: %d files before, %d after", len(other), len(after))
			}
			// Erased already: again is no error.
			if err := s.Erase(); err != nil {
				t.Errorf("Erase of an erased store: %v", err)
			}
		})
	}
}

// With identity itself swapped for a link to the other store after
// OpenForRemovalIn, Erase, RemoveRole and AnchorToRemove refuse it as
// ErrUnsafeMode, and neither the other store nor the store moved aside
// changes.
func TestOpenForRemovalInRefusesALinkInPlaceOfTheStore(t *testing.T) {
	base, root, _ := m3b14fix1Stores(t)
	s, err := OpenForRemovalIn(root, "identity")
	if err != nil {
		t.Fatalf("OpenForRemovalIn: %v", err)
	}
	moved := m3b14fix1Swap(t, filepath.Join(base, "entry", "identity"), filepath.Join(base, "other", "identity"))
	other, aside := snapshot(t, filepath.Join(base, "other")), snapshot(t, moved)
	if err := s.Erase(); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("Erase through a link = %v; want ErrUnsafeMode", err)
	}
	if err := s.RemoveRole(Writer); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("RemoveRole through a link = %v; want ErrUnsafeMode", err)
	}
	if _, _, err := s.AnchorToRemove(Reader); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("AnchorToRemove through a link = %v; want ErrUnsafeMode", err)
	}
	if after := snapshot(t, filepath.Join(base, "other")); !sameFiles(other, after) {
		t.Error("the other store changed")
	}
	if after := snapshot(t, moved); !sameFiles(aside, after) {
		t.Error("the store moved aside changed")
	}
}

// OpenForRemovalIn: a name not there is fs.ErrNotExist alone, which the
// abandon takes as no store; a link or a file in its place is ErrUnsafeMode;
// no root, and a name that is not one path element, are refused, and not as
// fs.ErrNotExist. A store whose directory went before Erase is erased
// already. Its key-opening methods still refuse a widened store.
func TestOpenForRemovalInRefusals(t *testing.T) {
	base, root, _ := m3b14fix1Stores(t)
	if s, err := OpenForRemovalIn(root, "absent"); s != nil || !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsafeMode) {
		t.Errorf("OpenForRemovalIn of a missing name = %v; want fs.ErrNotExist alone", err)
	}
	if err := os.Symlink(filepath.Join(base, "other", "identity"), filepath.Join(base, "entry", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "entry", "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "file"} {
		if s, err := OpenForRemovalIn(root, name); s != nil || !errors.Is(err, ErrUnsafeMode) {
			t.Errorf("OpenForRemovalIn of a %s = %v; want ErrUnsafeMode", name, err)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", "../other"} {
		if s, err := OpenForRemovalIn(root, name); s != nil || err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("OpenForRemovalIn(%q) = %v; want a refusal that is not fs.ErrNotExist", name, err)
		}
	}
	if s, err := OpenForRemovalIn(nil, "identity"); s != nil || err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenForRemovalIn with no root = %v; want a refusal", err)
	}

	s, err := OpenForRemovalIn(root, "identity")
	if err != nil {
		t.Fatalf("OpenForRemovalIn: %v", err)
	}
	if err := os.Chmod(filepath.Join(base, "entry", "identity"), 0o755); err != nil {
		t.Fatal(err)
	}
	reads := recordReads(s)
	if _, err := s.OpenForRead(rand.Reader, fresh); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("OpenForRead on a widened store = %v; want ErrUnsafeMode", err)
	}
	if len(*reads) != 0 {
		t.Errorf("the refused open read %v", *reads)
	}
	s.hooks.readFile = nil
	if err := os.RemoveAll(filepath.Join(base, "entry", "identity")); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(); err != nil {
		t.Errorf("Erase of a store already gone = %v; want nil", err)
	}
}
