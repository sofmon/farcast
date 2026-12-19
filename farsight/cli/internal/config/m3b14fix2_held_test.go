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

// ADR 0024 M3b.14, fix round 2 (K-1): an abandon holds a root on the entry
// it checked (OpenPendingEntryToRemove) and hands it to RemovePendingIn,
// which removes that entry or nothing. On a pending/ other accounts can
// write (H7), another real directory renamed to pending/<name> after the
// root was opened, another pending entry included, is refused with
// ErrUnsafePath before anything is checked or removed, both entries and an
// unfinished hand-off's instance directory left byte for byte; with the
// root on the entry itself, RemovePendingIn removes as RemovePending does;
// and a directory with anything in it put at pending/<name> before the
// last removal is not emptied. RemovePending, which holds no root, is
// unchanged. Failures name paths relative to the config directory, never a
// key.

// m3b14fix2Held is OpenPendingEntryToRemove(name), which must open, closed
// when the test ends.
func m3b14fix2Held(t *testing.T, d Dir, name string) *os.Root {
	t.Helper()
	root, err := m3b14fix1Open(t, d, name)
	if err != nil {
		t.Fatalf("OpenPendingEntryToRemove: %v", err)
	}
	return root
}

// m3b14fix2Entries makes atlas's entry (m3b14fix1Entry: verified, its keys,
// a staged key and a stray file, on a pending/ at 0777), bravo's verified
// entry with its own staged key, and the empty instance directory an
// AdoptPending that stopped after its first step leaves for atlas, which
// RemovePending's removeUnrecorded takes. It returns atlas's entry's path
// and bravo's.
func m3b14fix2Entries(t *testing.T, d Dir) (atlas, bravo string) {
	t.Helper()
	verifiedEntry(t, d, "bravo")
	stageKey(t, d, "bravo")
	atlas = m3b14fix1Entry(t, d)
	must(t, os.MkdirAll(d.instanceDir("atlas"), 0o700))
	return atlas, d.pendingEntry("bravo")
}

// m3b14fix2RenameIn moves atlas aside, to atlas+".away", and renames bravo
// to atlas, as another account that can write pending/ does; it returns
// where atlas went.
func m3b14fix2RenameIn(t *testing.T, atlas, bravo string) string {
	t.Helper()
	away := atlas + ".away"
	must(t, os.Rename(atlas, away))
	must(t, os.Rename(bravo, atlas))
	return away
}

// bravo renamed to pending/atlas after the abandon's root was opened on
// atlas: RemovePendingIn refuses it with ErrUnsafePath, in words naming
// pending/atlas alone, and nothing under the config directory changes:
// bravo's keys, staged key and pending.yaml, atlas's, moved aside, and
// atlas's unfinished instance directory.
func TestRemovePendingInRemovesNoOtherEntry(t *testing.T) {
	d := pendingDir(t)
	atlas, bravo := m3b14fix2Entries(t, d)
	held := m3b14fix2Held(t, d, "atlas")
	m3b14fix2RenameIn(t, atlas, bravo)
	before := tree(t, string(d))
	err := d.RemovePendingIn("atlas", held)
	if !errors.Is(err, ErrUnsafePath) || !strings.Contains(errString(err), "pending/atlas is not the entry the abandon checked") {
		t.Errorf("RemovePendingIn of another entry renamed in = %v; want ErrUnsafePath naming pending/atlas", err)
	}
	if errors.Is(err, ErrNoPending) {
		t.Error("the refusal reads as no entry, which the abandon takes for a hand-off")
	}
	noAbsolutePath(t, "RemovePendingIn", d, err)
	m3b14Unchanged(t, "a refused RemovePendingIn", d, before)
}

// With the root on the entry itself, RemovePendingIn is RemovePending:
// everything removed, the unfinished instance directory first; stopped
// before each removal (removeFault), exactly the removals before the stop
// made, and a second call with the same root finishing; pending/atlas
// swapped for a link to another instance before each removal, which comes
// after its check, the link only unlinked, the entry emptied through its
// handle and the other instance untouched; a link in place of
// credentials.yaml refused with nothing removed; and pending/atlas gone,
// ErrNoPending.
func TestRemovePendingInWithItsEntry(t *testing.T) {
	t.Run("everything removed", func(t *testing.T) {
		d := pendingDir(t)
		atlas, bravo := m3b14fix2Entries(t, d)
		bravoBefore := tree(t, bravo)
		if err := d.RemovePendingIn("atlas", m3b14fix2Held(t, d, "atlas")); err != nil {
			t.Fatalf("RemovePendingIn = %v", err)
		}
		for _, p := range []string{atlas, d.instanceDir("atlas")} {
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s is still there: %v", d.rel(p), err)
			}
		}
		if !mapsEqual(bravoBefore, tree(t, bravo)) {
			t.Error("bravo's entry changed")
		}
	})
	order := []string{removeIdentity, removeCredentials, removeRecord, removeEntry}
	for i, step := range order {
		t.Run("stopped before "+step, func(t *testing.T) {
			d := pendingDir(t)
			atlas, _ := m3b14fix2Entries(t, d)
			held := m3b14fix2Held(t, d, "atlas")
			f := func(s string) error {
				if s == step {
					return errInjected
				}
				return nil
			}
			removeFault.Store(&f)
			t.Cleanup(func() { removeFault.Store(nil) })
			if err := d.RemovePendingIn("atlas", held); !errors.Is(err, errInjected) {
				t.Fatalf("RemovePendingIn = %v; want the injected stop", err)
			}
			removeFault.Store(nil)
			here := func(name string) bool {
				_, err := os.Lstat(filepath.Join(atlas, name))
				return err == nil
			}
			for j, gone := range []bool{!here(identitySubdir), !here(credentialsFile), !here(pendingFile)} {
				if gone != (j < i) {
					t.Errorf("a stop before %s: the removal %s happened %t; want %t", step, order[j], gone, j < i)
				}
			}
			if err := d.RemovePendingIn("atlas", held); err != nil {
				t.Fatalf("RemovePendingIn again: %v", err)
			}
			if _, err := os.Lstat(atlas); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the entry is still there: %v", err)
			}
		})
	}
	for _, step := range order {
		t.Run("a link swapped in before "+step, func(t *testing.T) {
			d := pendingDir(t)
			victim := m3b14fix1Victim(t, d)
			atlas, _ := m3b14fix2Entries(t, d)
			held := m3b14fix2Held(t, d, "atlas")
			before := tree(t, victim)
			moved := ""
			f := func(s string) error {
				if s == step && moved == "" {
					moved = m3b14fix1Swap(t, atlas, victim)
				}
				return nil
			}
			removeFault.Store(&f)
			t.Cleanup(func() { removeFault.Store(nil) })
			err := d.RemovePendingIn("atlas", held)
			removeFault.Store(nil)
			if moved == "" {
				t.Fatal("the swap was not made")
			}
			if err != nil {
				t.Errorf("RemovePendingIn = %v; want nil: it removes the entry it holds", err)
			}
			if changed := m3b14fix1Changed(before, tree(t, victim)); len(changed) != 0 {
				t.Errorf("the other instance changed: %v", changed)
			}
			if left, err := os.ReadDir(moved); err != nil || len(left) != 0 {
				t.Errorf("the held entry, moved aside, holds %d names (%v); want it emptied through its handle", len(left), err)
			}
			if _, err := os.Lstat(atlas); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the link at pending/atlas is still there: %v", err)
			}
		})
	}
	t.Run("a link in place of the key file", func(t *testing.T) {
		d := pendingDir(t)
		verifiedEntry(t, d, "atlas")
		target := filepath.Join(t.TempDir(), "elsewhere.yaml")
		must(t, os.WriteFile(target, []byte("keep"), 0o600))
		must(t, os.Symlink(target, filepath.Join(d.pendingEntry("atlas"), credentialsFile)))
		held := m3b14fix2Held(t, d, "atlas")
		before := tree(t, string(d))
		err := d.RemovePendingIn("atlas", held)
		if !errors.Is(err, ErrUnsafePath) {
			t.Errorf("RemovePendingIn = %v; want ErrUnsafePath", err)
		}
		noAbsolutePath(t, "RemovePendingIn's refusal", d, err)
		m3b14Unchanged(t, "a refused RemovePendingIn", d, before)
		if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
			t.Errorf("the link's target changed: %v", err)
		}
	})
	t.Run("the entry gone", func(t *testing.T) {
		d := pendingDir(t)
		atlas, _ := m3b14fix2Entries(t, d)
		held := m3b14fix2Held(t, d, "atlas")
		must(t, os.Rename(atlas, atlas+".away"))
		before := tree(t, string(d))
		err := d.RemovePendingIn("atlas", held)
		if !errors.Is(err, ErrNoPending) {
			t.Errorf("RemovePendingIn of an entry gone = %v; want ErrNoPending", err)
		}
		m3b14Unchanged(t, "RemovePendingIn of an entry gone", d, before)
	})
}

// bravo renamed to pending/atlas before the last removal, when atlas's
// files are gone: neither RemovePendingIn nor RemovePending empties it.
// The removal of pending/atlas, through pending/'s root, fails and is
// returned, bravo stays byte for byte, and atlas, moved aside, is left
// empty, its files removed through its handle.
func TestRemovalEmptiesNoDirectorySwappedInLast(t *testing.T) {
	for _, call := range []string{"RemovePendingIn", "RemovePending"} {
		t.Run(call, func(t *testing.T) {
			d := pendingDir(t)
			atlas, bravo := m3b14fix2Entries(t, d)
			held := m3b14fix2Held(t, d, "atlas")
			bravoBefore := tree(t, bravo)
			away := ""
			f := func(s string) error {
				if s == removeEntry && away == "" {
					away = m3b14fix2RenameIn(t, atlas, bravo)
				}
				return nil
			}
			removeFault.Store(&f)
			t.Cleanup(func() { removeFault.Store(nil) })
			var err error
			if call == "RemovePendingIn" {
				err = d.RemovePendingIn("atlas", held)
			} else {
				err = d.RemovePending("atlas")
			}
			removeFault.Store(nil)
			if away == "" {
				t.Fatal("the rename was not made")
			}
			if err == nil || errors.Is(err, ErrNoPending) {
				t.Errorf("%s with a directory with files put in place last = %v; want its removal's failure", call, err)
			}
			noAbsolutePath(t, call, d, err)
			after := tree(t, atlas)
			for p, v := range bravoBefore {
				if after[strings.Replace(p, bravo, atlas, 1)] != v {
					t.Errorf("bravo, renamed to pending/atlas, lost or changed %s", d.rel(p))
				}
			}
			if len(after) != len(bravoBefore) {
				t.Errorf("pending/atlas holds %d paths; want bravo's %d", len(after), len(bravoBefore))
			}
			if left, err := os.ReadDir(away); err != nil || len(left) != 0 {
				t.Errorf("atlas, moved aside, holds %d names (%v); want it emptied through its handle", len(left), err)
			}
		})
	}
}

// RemovePendingIn with no root removes nothing; RemovePending, which holds
// none, still takes a real directory renamed to pending/atlas before its
// own open, as the hand-off's callers, which checked a private entry,
// expect.
func TestRemovePendingHoldsNoRoot(t *testing.T) {
	t.Run("RemovePendingIn with no root", func(t *testing.T) {
		d := pendingDir(t)
		m3b14fix2Entries(t, d)
		before := tree(t, string(d))
		if err := d.RemovePendingIn("atlas", nil); err == nil {
			t.Error("RemovePendingIn with no root removed the entry")
		}
		m3b14Unchanged(t, "RemovePendingIn with no root", d, before)
	})
	t.Run("RemovePending", func(t *testing.T) {
		d := pendingDir(t)
		atlas, bravo := m3b14fix2Entries(t, d)
		away := m3b14fix2RenameIn(t, atlas, bravo)
		awayBefore := tree(t, away)
		if err := d.RemovePending("atlas"); err != nil {
			t.Fatalf("RemovePending = %v", err)
		}
		if _, err := os.Lstat(atlas); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("pending/atlas is still there: %v", err)
		}
		if !mapsEqual(awayBefore, tree(t, away)) {
			t.Error("atlas, moved aside, changed")
		}
	})
}
