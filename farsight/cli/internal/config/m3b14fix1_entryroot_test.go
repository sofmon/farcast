//go:build unix

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 0024 M3b.14, fix round 1 (D-1): OpenPendingEntryToRemove gives the
// abandon a root on the real pending/<name>/, with RemovePending's checks,
// whatever the mode; removals through it act on the directory it opened,
// whatever is put at pending/<name> later. Both refuse a directory swapped
// in between their Lstat and their open (os.SameFile), for pending/ and for
// the entry, with nothing removed.

// m3b14fix1Open is OpenPendingEntryToRemove(name), the root closed when the
// test ends.
func m3b14fix1Open(t *testing.T, d Dir, name string) (*os.Root, error) {
	t.Helper()
	root, err := d.OpenPendingEntryToRemove(name)
	if root != nil {
		t.Cleanup(func() { _ = root.Close() })
	}
	return root, err
}

// The root is the entry's own directory on a pending/ and an entry at 0777;
// removals through it, made after pending/atlas was swapped for a link to
// instances/prod, act on the real entry, moved aside, and prod is untouched.
func TestOpenPendingEntryToRemoveActsOnTheEntryItOpened(t *testing.T) {
	d := pendingDir(t)
	victim := m3b14fix1Victim(t, d)
	entry := m3b14fix1Entry(t, d)
	if err := os.Chmod(entry, 0o777); err != nil {
		t.Fatal(err)
	}
	root, err := m3b14fix1Open(t, d, "atlas")
	if err != nil {
		t.Fatalf("OpenPendingEntryToRemove of a widened entry = %v", err)
	}
	want, err := os.Lstat(entry)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := root.Stat("."); err != nil || !os.SameFile(want, got) {
		t.Fatalf("the root is not the entry's directory: %v", err)
	}
	before := tree(t, victim)
	moved := m3b14fix1Swap(t, entry, victim)
	for _, name := range []string{identitySubdir, credentialsFile, pendingFile, metadataFile} {
		if err := root.RemoveAll(name); err != nil {
			t.Errorf("remove %s through the root: %v", name, err)
		}
	}
	if changed := m3b14fix1Changed(before, tree(t, victim)); len(changed) != 0 {
		t.Errorf("the other instance changed: %v", changed)
	}
	if left, err := os.ReadDir(moved); err != nil || len(left) != 0 {
		t.Errorf("the real entry holds %d names (%v); want it emptied through the root", len(left), err)
	}
}

// OpenPendingEntryToRemove refuses, with nothing changed: no pending/ and
// no entry (ErrNoPending); a symbolic link or a file in place of pending/
// or the entry (ErrUnsafePath, as the link or the file it is); and a name
// 'farcast install' refuses. No refusal names an absolute path.
func TestOpenPendingEntryToRemoveRefusals(t *testing.T) {
	file := func(t *testing.T, p string) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, p string) {
		t.Helper()
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.MkdirAll(filepath.Join(elsewhere, "atlas", identitySubdir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, d Dir)
		want  error
		words string
	}{
		{"no pending/", func(*testing.T, Dir) {}, ErrNoPending, ""},
		{"no entry", func(t *testing.T, d Dir) { must(t, os.Mkdir(d.PendingDir(), 0o700)) }, ErrNoPending, ""},
		{"a link in place of pending/", func(t *testing.T, d Dir) { link(t, d.PendingDir()) }, ErrUnsafePath, "pending is a symbolic link"},
		{"a link in place of the entry", func(t *testing.T, d Dir) {
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			link(t, d.pendingEntry("atlas"))
		}, ErrUnsafePath, "pending/atlas is a symbolic link"},
		{"a file in place of pending/", func(t *testing.T, d Dir) { file(t, d.PendingDir()) }, ErrUnsafePath, "pending is not a directory"},
		{"a file in place of the entry", func(t *testing.T, d Dir) {
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			file(t, d.pendingEntry("atlas"))
		}, ErrUnsafePath, "pending/atlas is not a directory"},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := pendingDir(t)
			row.setup(t, d)
			before := tree(t, string(d))
			root, err := m3b14fix1Open(t, d, "atlas")
			if root != nil || !errors.Is(err, row.want) || !strings.Contains(errString(err), row.words) {
				t.Errorf("OpenPendingEntryToRemove = %v; want %v saying %q", err, row.want, row.words)
			}
			if errors.Is(row.want, ErrNoPending) && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("no entry is not fs.ErrNotExist too: %v", err)
			}
			noAbsolutePath(t, "the refusal", d, err)
			m3b14Unchanged(t, "a refused open", d, before)
		})
	}
	d := pendingDir(t)
	for _, name := range hostileNames {
		if root, err := m3b14fix1Open(t, d, name); root != nil || err == nil || !strings.Contains(err.Error(), "instance name") {
			t.Errorf("OpenPendingEntryToRemove(%q) = %v; want the name refused", name, err)
		}
	}
}

// errString is err's text, "" for none.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// pending/ or the entry swapped between the check's Lstat and the open
// (removalOpenFault): for a relative link to another entry, for another
// entry renamed into its place, and pending/ for a link to a decoy. Both
// RemovePending and OpenPendingEntryToRemove refuse with ErrUnsafePath, and
// nothing under the config directory or in the decoy changes.
func TestRemovalRootsRefuseADirectorySwappedBeforeTheirOpen(t *testing.T) {
	for _, row := range []struct {
		name string
		at   func(d Dir) string
		swap func(t *testing.T, d Dir, decoy string)
	}{
		{"the entry for a link to another entry", func(d Dir) string { return d.pendingEntry("atlas") }, func(t *testing.T, d Dir, _ string) {
			m3b14fix1Swap(t, d.pendingEntry("atlas"), "bravo")
		}},
		{"the entry for another entry renamed in", func(d Dir) string { return d.pendingEntry("atlas") }, func(t *testing.T, d Dir, _ string) {
			must(t, os.Rename(d.pendingEntry("atlas"), d.pendingEntry("atlas")+".away"))
			must(t, os.Rename(d.pendingEntry("bravo"), d.pendingEntry("atlas")))
		}},
		{"pending/ for a link to a decoy", func(d Dir) string { return d.PendingDir() }, func(t *testing.T, d Dir, decoy string) {
			m3b14fix1Swap(t, d.PendingDir(), decoy)
		}},
	} {
		for _, call := range []string{"RemovePending", "OpenPendingEntryToRemove"} {
			t.Run(row.name+" "+call, func(t *testing.T) {
				d := pendingDir(t)
				verifiedEntry(t, d, "atlas")
				verifiedEntry(t, d, "bravo")
				stageKey(t, d, "bravo")
				decoy := filepath.Join(filepath.Dir(string(d)), "decoy")
				must(t, os.MkdirAll(filepath.Join(decoy, "atlas", identitySubdir, "writer"), 0o700))
				for _, f := range []string{filepath.Join(identitySubdir, "writer", "leaf.key"), credentialsFile, pendingFile} {
					must(t, os.WriteFile(filepath.Join(decoy, "atlas", f), []byte("the decoy's"), 0o600))
				}
				// What is on disk once the swap is made is what must stay.
				var after map[string]string
				f := func(path string) {
					if path == row.at(d) && after == nil {
						row.swap(t, d, decoy)
						after = tree(t, filepath.Dir(string(d)))
					}
				}
				removalOpenFault.Store(&f)
				t.Cleanup(func() { removalOpenFault.Store(nil) })
				var err error
				if call == "RemovePending" {
					err = d.RemovePending("atlas")
				} else {
					_, err = m3b14fix1Open(t, d, "atlas")
				}
				removalOpenFault.Store(nil)
				if after == nil {
					t.Fatal("the swap was not made")
				}
				if !errors.Is(err, ErrUnsafePath) {
					t.Errorf("%s = %v; want ErrUnsafePath", call, err)
				}
				noAbsolutePath(t, call, d, err)
				if changed := m3b14fix1Changed(after, tree(t, filepath.Dir(string(d)))); len(changed) != 0 {
					t.Errorf("%s changed %v", call, changed)
				}
			})
		}
	}
}
