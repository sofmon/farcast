//go:build unix

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// ADR 0024 M3b.14, fix round 1 (D-1): an abandon acts on a pending/ other
// accounts can write (H7), so RemovePending makes every removal in the entry
// through handles on the real directories, never through pending/<name> by
// path again. A symbolic link to another instance, put at pending/<name>
// after its checks (removeFault runs exactly there), redirects none of its
// removals: the other instance's keys, key file and record stay whole, the
// real entry, moved aside, is emptied through its handle, and the link is
// only unlinked. pending/ itself swapped before the last removal, the entry
// removed is still the one it opened. Failures name paths, never a key.

// m3b14fix1Victim makes instances/prod as another instance's directory: its
// record, its identity/ with a key, its Google-made key, and a pending.yaml
// a removal by path would reach; it returns the directory.
func m3b14fix1Victim(t *testing.T, d Dir) string {
	t.Helper()
	victim := filepath.Join(string(d), "instances", "prod")
	if err := os.MkdirAll(filepath.Join(victim, identitySubdir, "writer"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		filepath.Join(identitySubdir, "writer", "leaf.key"): "prod's leaf key",
		credentialsFile: "prod's Google-made key",
		metadataFile:    "prod's record",
		pendingFile:     "not prod's",
	} {
		if err := os.WriteFile(filepath.Join(victim, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return victim
}

// m3b14fix1Entry makes atlas's entry at verified with its keys, a staged
// key and, beside them, a stray metadata.yaml, which RemovePending's last
// removal takes, on a pending/ at 0777; it returns the entry's path.
func m3b14fix1Entry(t *testing.T, d Dir) string {
	t.Helper()
	verifiedEntry(t, d, "atlas")
	stageKey(t, d, "atlas")
	entry := filepath.Join(d.PendingDir(), "atlas")
	if err := os.WriteFile(filepath.Join(entry, metadataFile), []byte("stray"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d.PendingDir(), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.PendingDir(), 0o700) })
	return entry
}

// m3b14fix1Swap moves p aside, to p+".away", and puts a symbolic link to
// target in its place, as another account that can write p's directory
// does; it returns where p went.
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

// m3b14fix1Changed is the paths whose entry differs between two tree
// results, sorted; never their contents.
func m3b14fix1Changed(before, after map[string]string) []string {
	var out []string
	for p, b := range before {
		if a, ok := after[p]; !ok || a != b {
			out = append(out, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// RemovePending with pending/atlas swapped for a link to instances/prod
// before each of its removals: it returns nil, prod is untouched, the real
// entry is empty, and pending/atlas, the link, is gone.
func TestRemovePendingFollowsNoSwappedEntry(t *testing.T) {
	for _, step := range []string{removeIdentity, removeCredentials, removeRecord, removeEntry} {
		t.Run("swapped before "+step, func(t *testing.T) {
			d := pendingDir(t)
			victim := m3b14fix1Victim(t, d)
			entry := m3b14fix1Entry(t, d)
			before := tree(t, victim)
			moved := ""
			f := func(s string) error {
				if s == step && moved == "" {
					moved = m3b14fix1Swap(t, entry, victim)
				}
				return nil
			}
			removeFault.Store(&f)
			t.Cleanup(func() { removeFault.Store(nil) })
			err := d.RemovePending("atlas")
			removeFault.Store(nil)
			if moved == "" {
				t.Fatal("the swap was not made")
			}
			if err != nil {
				t.Errorf("RemovePending = %v; want nil: it removes the entry it opened", err)
			}
			noAbsolutePath(t, "RemovePending", d, err)
			if changed := m3b14fix1Changed(before, tree(t, victim)); len(changed) != 0 {
				t.Errorf("the other instance changed: %v", changed)
			}
			if left, err := os.ReadDir(moved); err != nil || len(left) != 0 {
				t.Errorf("the real entry, moved aside, holds %d names (%v); want it emptied through its handle", len(left), err)
			}
			if _, err := os.Lstat(entry); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the link at pending/atlas is still there: %v", err)
			}
		})
	}
}

// pending/ itself swapped for a link to a decoy holding an empty atlas/
// before RemovePending's last removal: the entry it removes is the one it
// opened, in the real pending/, and the decoy is untouched.
func TestRemovePendingRemovesTheEntryItOpened(t *testing.T) {
	d := pendingDir(t)
	m3b14fix1Entry(t, d)
	decoy := filepath.Join(filepath.Dir(string(d)), "decoy")
	if err := os.MkdirAll(filepath.Join(decoy, "atlas"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "keep"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := tree(t, decoy)
	moved := ""
	f := func(s string) error {
		if s == removeEntry && moved == "" {
			moved = m3b14fix1Swap(t, d.PendingDir(), decoy)
		}
		return nil
	}
	removeFault.Store(&f)
	t.Cleanup(func() { removeFault.Store(nil) })
	err := d.RemovePending("atlas")
	removeFault.Store(nil)
	if moved == "" {
		t.Fatal("the swap was not made")
	}
	if err != nil {
		t.Errorf("RemovePending = %v; want nil", err)
	}
	if changed := m3b14fix1Changed(before, tree(t, decoy)); len(changed) != 0 {
		t.Errorf("the decoy changed: %v", changed)
	}
	if _, err := os.Lstat(filepath.Join(moved, "atlas")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the entry RemovePending opened is still there: %v", err)
	}
}
