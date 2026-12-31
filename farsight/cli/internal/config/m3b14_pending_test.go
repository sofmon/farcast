package config

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ADR 0024 M3b.14, builder B (T-B1): the project's shapes install checks;
// fallback 3's Google-made key staged in the pending entry and moved by the
// hand-off (H2); RemovePending's order; the abandon's reads whatever the
// mode (H7); and a Google-made-key writer's record checked all or nothing
// (H8). Failures name fields and counts, never a drawn value.

// m3b14Number is the fixtures' project number.
const m3b14Number = "123456789012"

// m3b14KeyText is a stand-in for a Google-made key's JSON: config stores
// it and never reads it.
const m3b14KeyText = `{"type":"service_account","client_email":"stand-in"}`

// fb3Pending is a fallback-3 pending install of name at verified: the
// three accounts and the title drawn, no pool and no provider.
func fb3Pending(name string) *Pending {
	p := validPending(name)
	p.Route, p.State, p.ProjectNumber = RouteGoogleMadeKey, PendingVerified, m3b14Number
	p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider = "", "", ""
	return p
}

// fb3Identity is the identity install records on fallback 3 (§3.6): all
// five values, the writer on google_made_key and the reader on none.
func fb3Identity() *Identity {
	return &Identity{
		ProjectNumber: m3b14Number, ReaderAccount: shortID('1'), WriterAccount: shortID('2'),
		NodeAccount: shortID('3'), ConditionTitle: shortID('4'),
		Roles: []DeviceRole{{Role: RoleWriter, Route: RouteGoogleMadeKey}, {Role: RoleReader, Route: RouteNone}},
	}
}

// fb3Meta is the record a fallback-3 install hands fb3Pending(name) to.
func fb3Meta(name string) *InstanceMetadata {
	m := adoptMeta(name)
	m.Identity = fb3Identity()
	return m
}

// stageKey stages the stand-in key in name's entry and returns the staged
// file's bytes.
func stageKey(t *testing.T, d Dir, name string) []byte {
	t.Helper()
	if err := d.SavePendingCredentials(name, &InstanceCredentials{Provider: "gke", ServiceAccountKey: m3b14KeyText}); err != nil {
		t.Fatalf("SavePendingCredentials: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(d.PendingDir(), name, credentialsFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// stagedEntry is a fallback-3 pending install of name at verified, its key
// staged; it returns the staged file's bytes.
func stagedEntry(t *testing.T, d Dir, name string) []byte {
	t.Helper()
	if err := d.CreatePending(name, fb3Pending(name)); err != nil {
		t.Fatal(err)
	}
	return stageKey(t, d, name)
}

// keyHandedOver checks name's fallback-3 hand-off is whole: the record, the
// staged key in the instance byte for byte at 0600 and nowhere else, and no
// pending entry.
func keyHandedOver(t *testing.T, d Dir, name string, key []byte) {
	t.Helper()
	meta, err := d.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatalf("the record: %v", err)
	}
	if !sameIdentity(meta.Identity, fb3Identity()) {
		t.Error("the record's identity is not fallback 3's")
	}
	inst := filepath.Join(d.InstancePath(name), credentialsFile)
	got, err := os.ReadFile(inst)
	if err != nil || !bytes.Equal(got, key) {
		t.Errorf("the instance's credentials.yaml is not the staged key, byte for byte: %v", err)
	}
	assertPerm(t, inst, 0o600)
	c, err := d.LoadInstanceCredentials(name)
	if err != nil || c.ServiceAccountKey != m3b14KeyText {
		t.Errorf("the moved key does not load as the staged one: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(d.PendingDir(), name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the pending entry is still there: %v", err)
	}
}

// m3b14Unchanged fails t when the config directory's tree differs from
// before.
func m3b14Unchanged(t *testing.T, what string, d Dir, before map[string]string) {
	t.Helper()
	if after := tree(t, string(d)); !mapsEqual(before, after) {
		t.Errorf("%s changed the config directory", what)
	}
}

// noAbsolutePath fails t when err's text names the config directory's
// absolute path.
func noAbsolutePath(t *testing.T, what string, d Dir, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), string(d)) {
		t.Errorf("%s names the config directory's absolute path", what)
	}
}

// T-B1: CheckProjectID and CheckProjectNumber take Google's project-ID shape
// and 1 to 20 digits, and their refusals name the shape, never the value.
func TestM3b14CheckProjectIDAndNumber(t *testing.T) {
	for _, row := range []struct {
		id string
		ok bool
	}{
		{"proj-test1", true}, {"a12345", true}, {"a" + strings.Repeat("b", 29), true},
		{"", false}, {"a1234", false}, {"a" + strings.Repeat("b", 30), false}, {"1project", false},
		{"Project-one", false}, {"proj-", false}, {"proj_test1", false}, {"proj-test1\n", false}, {" proj-test1", false},
	} {
		err := CheckProjectID(row.id)
		if (err == nil) != row.ok {
			t.Errorf("CheckProjectID of a %d-byte value = %v; want ok %t", len(row.id), err, row.ok)
		}
		if err != nil {
			if row.id != "" && strings.Contains(err.Error(), row.id) {
				t.Error("CheckProjectID's refusal quotes the value")
			}
			if err.Error() != "is not a Google Cloud project ID: "+shapeProject {
				t.Errorf("CheckProjectID refused in other words: %q", err)
			}
		}
	}
	for _, row := range []struct {
		n  string
		ok bool
	}{
		{"0", true}, {"1", true}, {m3b14Number, true}, {strings.Repeat("9", 20), true},
		{"", false}, {strings.Repeat("9", 21), false}, {"12a", false}, {"-1", false}, {"1 2", false},
		{m3b14Number + "\n", false}, {" " + m3b14Number, false}, {"１２", false},
	} {
		err := CheckProjectNumber(row.n)
		if (err == nil) != row.ok {
			t.Errorf("CheckProjectNumber of a %d-byte value = %v; want ok %t", len(row.n), err, row.ok)
		}
		if err != nil {
			if row.n != "" && strings.Contains(err.Error(), strings.TrimSpace(row.n)) {
				t.Error("CheckProjectNumber's refusal quotes the value")
			}
			if err.Error() != "is not a project number: 1 to 20 digits" {
				t.Errorf("CheckProjectNumber refused in other words: %q", err)
			}
		}
	}
}

// T-B1: SavePendingCredentials writes the key, whole, at 0600, into an
// entry that is there and private; it refuses no entry, a widened pending/
// or entry, a symbolic link in place of the entry or of credentials.yaml,
// and no key, changing nothing; and its errors name paths relative to the
// config directory.
func TestSavePendingCredentials(t *testing.T) {
	t.Run("staged", func(t *testing.T) {
		d := pendingDir(t)
		got := stagedEntry(t, d, "atlas")
		path := filepath.Join(d.PendingDir(), "atlas", credentialsFile)
		assertPerm(t, path, 0o600)
		if !bytes.Contains(got, []byte("service_account_key")) || !bytes.Contains(got, []byte("provider: gke")) {
			t.Error("the staged file is not the key's YAML")
		}
		ok, err := d.PendingCredentialsExist("atlas")
		if !ok || err != nil {
			t.Errorf("PendingCredentialsExist of a staged key = %v, %v", ok, err)
		}
		// Staged again, it is replaced whole, still at 0600.
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if again := stageKey(t, d, "atlas"); !bytes.Equal(again, got) {
			t.Error("a key staged again is not the same file")
		}
		assertPerm(t, path, 0o600)
	})
	key := &InstanceCredentials{Provider: "gke", ServiceAccountKey: m3b14KeyText}
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, d Dir)
		key   *InstanceCredentials
		want  error
	}{
		{"no entry", func(t *testing.T, d Dir) {}, key, ErrNoPending},
		{"a widened pending dir", func(t *testing.T, d Dir) {
			if err := os.Chmod(d.PendingDir(), 0o755); err != nil {
				t.Fatal(err)
			}
		}, key, ErrUnsafePath},
		{"a widened entry", func(t *testing.T, d Dir) {
			if err := os.Chmod(filepath.Join(d.PendingDir(), "atlas"), 0o750); err != nil {
				t.Fatal(err)
			}
		}, key, ErrUnsafePath},
		{"a link in place of the key file", func(t *testing.T, d Dir) {
			target := filepath.Join(t.TempDir(), "elsewhere.yaml")
			if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(d.PendingDir(), "atlas", credentialsFile)); err != nil {
				t.Fatal(err)
			}
		}, key, ErrUnsafePath},
		{"a directory in place of the key file", func(t *testing.T, d Dir) {
			if err := os.Mkdir(filepath.Join(d.PendingDir(), "atlas", credentialsFile), 0o700); err != nil {
				t.Fatal(err)
			}
		}, key, ErrUnsafePath},
		{"a link in place of the entry", func(t *testing.T, d Dir) {
			entry := filepath.Join(d.PendingDir(), "atlas")
			moved := filepath.Join(t.TempDir(), "atlas")
			if err := os.Rename(entry, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, entry); err != nil {
				t.Fatal(err)
			}
		}, key, ErrUnsafePath},
		{"no key", func(t *testing.T, d Dir) {}, nil, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := pendingDir(t)
			if row.name != "no entry" {
				if err := d.CreatePending("atlas", fb3Pending("atlas")); err != nil {
					t.Fatal(err)
				}
			}
			row.setup(t, d)
			before := tree(t, string(d))
			err := d.SavePendingCredentials("atlas", row.key)
			switch {
			case err == nil:
				t.Fatal("SavePendingCredentials went through")
			case row.want != nil && !errors.Is(err, row.want):
				t.Errorf("SavePendingCredentials = %v; want %v", err, row.want)
			}
			noAbsolutePath(t, "SavePendingCredentials' refusal", d, err)
			if strings.Contains(err.Error(), m3b14KeyText) {
				t.Error("the refusal quotes the key")
			}
			m3b14Unchanged(t, "a refused SavePendingCredentials", d, before)
		})
	}
}

// T-B1: a fallback-3 entry, its key staged, is handed off whole: AdoptPending
// moves the key into the instance, byte for byte, after the record and
// before the entry goes. Stopped before each of its steps (create, record,
// credentials, remove), it leaves the key in exactly one place, and
// AdoptPending again (no record yet) or ResumeAdoption (a record) finishes
// it; a ResumeAdoption that is itself stopped is run again.
func TestAdoptPendingMovesTheStagedKey(t *testing.T) {
	t.Run("not stopped", func(t *testing.T) {
		d := pendingDir(t)
		key := stagedEntry(t, d, "atlas")
		if err := d.AdoptPending("atlas", fb3Meta("atlas")); err != nil {
			t.Fatalf("AdoptPending: %v", err)
		}
		keyHandedOver(t, d, "atlas", key)
	})
	for _, step := range []string{adoptCreate, adoptRecord, adoptCredentials, adoptRemove} {
		t.Run("stopped before "+step, func(t *testing.T) {
			d := pendingDir(t)
			key := stagedEntry(t, d, "atlas")
			clear := stopBefore(t, step)
			if err := d.AdoptPending("atlas", fb3Meta("atlas")); !errors.Is(err, errInjected) {
				t.Fatalf("AdoptPending = %v; want the injected stop", err)
			}
			clear()
			_, inEntry := os.Lstat(filepath.Join(d.PendingDir(), "atlas", credentialsFile))
			_, inInstance := os.Lstat(filepath.Join(d.InstancePath("atlas"), credentialsFile))
			moved := step == adoptRemove
			if (inEntry == nil) == moved || (inInstance == nil) != moved {
				t.Fatalf("after a stop before %s the key is in the entry %t and in the instance %t; want it in one place",
					step, inEntry == nil, inInstance == nil)
			}
			_, recErr := os.Lstat(filepath.Join(d.InstancePath("atlas"), metadataFile))
			recorded := step == adoptCredentials || step == adoptRemove
			if (recErr == nil) != recorded {
				t.Fatalf("after a stop before %s the record is there %t; want %t", step, recErr == nil, recorded)
			}
			if !recorded {
				if err := d.AdoptPending("atlas", fb3Meta("atlas")); err != nil {
					t.Fatalf("AdoptPending again: %v", err)
				}
			} else {
				clear := stopBefore(t, adoptRemove)
				if err := resumed(t, d); !errors.Is(err, errInjected) {
					t.Fatalf("ResumeAdoption = %v; want the injected stop", err)
				}
				clear()
				if err := resumed(t, d); err != nil {
					t.Fatalf("ResumeAdoption: %v", err)
				}
			}
			keyHandedOver(t, d, "atlas", key)
		})
	}
}

// T-B1: the hand-off refuses, with nothing changed, a key in the wrong
// place: a writer on google_made_key whose entry stages no key; a staged key
// beside a writer on the certificate route; an entry not verified while it
// stages a key, by AdoptPending and, beside its record, by ResumeAdoption;
// a key in both the entry and the instance (ResumeAdoption);
// a staged key under a record whose writer is not on google_made_key
// (ResumeAdoption); and a key in an entry with no pending.yaml beside a
// record (onlyRemovalLeft).
func TestTheHandOffRefusesAKeyOutOfPlace(t *testing.T) {
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, d Dir)
		run   func(d Dir) error
		words string
		want  error
	}{
		{"a Google-made-key writer and no staged key", func(t *testing.T, d Dir) {
			if err := d.CreatePending("atlas", fb3Pending("atlas")); err != nil {
				t.Fatal(err)
			}
		}, func(d Dir) error { return d.AdoptPending("atlas", fb3Meta("atlas")) },
			`adopt instance "atlas"'s pending entry: its writer is on google_made_key, and the entry holds no credentials.yaml`, nil},
		{"a staged key and a certificate writer", func(t *testing.T, d Dir) {
			verifiedEntry(t, d, "atlas")
			stageKey(t, d, "atlas")
		}, func(d Dir) error { return d.AdoptPending("atlas", adoptMeta("atlas")) },
			`adopt instance "atlas"'s pending entry: it holds a credentials.yaml, and its writer is not on google_made_key`, nil},
		{"a staged key before verified", func(t *testing.T, d Dir) {
			p := fb3Pending("atlas")
			p.State = PendingCoordinatesReceived
			if err := d.CreatePending("atlas", p); err != nil {
				t.Fatal(err)
			}
			stageKey(t, d, "atlas")
		}, func(d Dir) error { return d.AdoptPending("atlas", fb3Meta("atlas")) }, "", ErrPendingUnverified},
		{"a staged key before verified beside its record", func(t *testing.T, d Dir) {
			stagedEntry(t, d, "atlas")
			stopBefore(t, adoptCredentials)
			if err := d.AdoptPending("atlas", fb3Meta("atlas")); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			adoptFault.Store(nil)
			editPending(func(p *Pending) { p.State = PendingCoordinatesReceived })(t, d)
		}, func(d Dir) error { return resumed(t, d) }, "", ErrPendingUnverified},
		{"a key in the entry and the instance", func(t *testing.T, d Dir) {
			stagedEntry(t, d, "atlas")
			stopBefore(t, adoptCredentials)
			if err := d.AdoptPending("atlas", fb3Meta("atlas")); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			adoptFault.Store(nil)
			if err := d.SaveInstanceCredentials("atlas", &InstanceCredentials{Provider: "gke", ServiceAccountKey: "other"}); err != nil {
				t.Fatal(err)
			}
		}, func(d Dir) error { return resumed(t, d) },
			`resume instance "atlas"'s hand-off: both its pending entry and the instance hold a credentials.yaml, and neither is moved over the other`, nil},
		{"a staged key under a certificate record", func(t *testing.T, d Dir) {
			verifiedEntry(t, d, "atlas")
			stopBefore(t, adoptIdentity)
			if err := d.AdoptPending("atlas", adoptMeta("atlas")); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			adoptFault.Store(nil)
			stageKey(t, d, "atlas")
		}, func(d Dir) error { return resumed(t, d) },
			`resume instance "atlas"'s hand-off: its pending entry holds a credentials.yaml, and its record's writer is not on google_made_key`, nil},
		// Nothing has moved when the keys that cannot be are found.
		{"a staged key to move, and keys in the entry and the instance", func(t *testing.T, d Dir) {
			verifiedEntry(t, d, "atlas")
			editPending(func(p *Pending) { p.Draw.WriterProvider = "" })(t, d)
			stageKey(t, d, "atlas")
			m := adoptMeta("atlas")
			m.Identity.Roles[1] = DeviceRole{Role: RoleWriter, Route: RouteGoogleMadeKey}
			stopBefore(t, adoptCredentials)
			if err := d.AdoptPending("atlas", m); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			adoptFault.Store(nil)
			if err := os.Mkdir(filepath.Join(d.InstancePath("atlas"), identitySubdir), 0o700); err != nil {
				t.Fatal(err)
			}
		}, func(d Dir) error { return resumed(t, d) }, "instances/atlas/identity is there already, and the entry's keys are not moved over it", nil},
		{"a staged key and no pending.yaml beside the record", func(t *testing.T, d Dir) {
			stagedEntry(t, d, "atlas")
			stopBefore(t, adoptCredentials)
			if err := d.AdoptPending("atlas", fb3Meta("atlas")); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			adoptFault.Store(nil)
			if err := os.Remove(filepath.Join(d.PendingDir(), "atlas", pendingFile)); err != nil {
				t.Fatal(err)
			}
		}, func(d Dir) error { return resumed(t, d) }, "the entry still holds a credentials.yaml with no pending record beside it", nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := pendingDir(t)
			row.setup(t, d)
			before := tree(t, string(d))
			err := row.run(d)
			switch {
			case err == nil:
				t.Fatal("the hand-off went through")
			case row.want != nil && !errors.Is(err, row.want):
				t.Errorf("refused with %v; want %v", err, row.want)
			case row.words != "" && !strings.Contains(err.Error(), row.words):
				t.Errorf("refused in other words: %q", err)
			}
			noAbsolutePath(t, "the refusal", d, err)
			m3b14Unchanged(t, "a refused hand-off", d, before)
		})
	}
}

// T-B1: RemovePending removes identity/, then credentials.yaml, then
// pending.yaml, then the entry: stopped before each (removeFault), it never
// leaves keys or a key file beside no pending.yaml, and RemovePending again
// finishes. It refuses a symbolic link, a directory or a FIFO in place of
// credentials.yaml, with nothing removed and the link's target untouched.
func TestRemovePendingRemovesTheKeysFirst(t *testing.T) {
	entryWithEverything := func(t *testing.T) (Dir, string) {
		t.Helper()
		d := pendingDir(t)
		verifiedEntry(t, d, "atlas")
		stageKey(t, d, "atlas")
		return d, filepath.Join(d.PendingDir(), "atlas")
	}
	order := []string{removeIdentity, removeCredentials, removeRecord, removeEntry}
	for i, step := range order {
		t.Run("stopped before "+step, func(t *testing.T) {
			d, entry := entryWithEverything(t)
			f := func(s string) error {
				if s == step {
					return errInjected
				}
				return nil
			}
			removeFault.Store(&f)
			t.Cleanup(func() { removeFault.Store(nil) })
			if err := d.RemovePending("atlas"); !errors.Is(err, errInjected) {
				t.Fatalf("RemovePending = %v; want the injected stop", err)
			}
			removeFault.Store(nil)
			here := func(name string) bool {
				_, err := os.Lstat(filepath.Join(entry, name))
				return err == nil
			}
			ids, key, record := here(identitySubdir), here(credentialsFile), here(pendingFile)
			if !record && (ids || key) {
				t.Errorf("a stop before %s left identity/ %t and credentials.yaml %t beside no pending.yaml", step, ids, key)
			}
			// What is gone is exactly what comes before the step.
			for j, gone := range []bool{!ids, !key, !record} {
				if gone != (j < i) {
					t.Errorf("a stop before %s: the removal %s happened %t; want %t", step, order[j], gone, j < i)
				}
			}
			if err := d.RemovePending("atlas"); err != nil {
				t.Fatalf("RemovePending again: %v", err)
			}
			if _, err := os.Lstat(entry); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the entry is still there: %v", err)
			}
		})
	}
	for _, row := range []struct {
		name string
		put  func(t *testing.T, p string) string // returns a target that must stay
	}{
		{"a link", func(t *testing.T, p string) string {
			target := filepath.Join(t.TempDir(), "elsewhere.yaml")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			return target
		}},
		{"a directory", func(t *testing.T, p string) string {
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
		{"a FIFO", m3b14Fifo},
	} {
		t.Run(row.name+" in place of the key file", func(t *testing.T) {
			d := pendingDir(t)
			verifiedEntry(t, d, "atlas")
			target := row.put(t, filepath.Join(d.PendingDir(), "atlas", credentialsFile))
			before := tree(t, string(d))
			done := make(chan error, 1)
			go func() { done <- d.RemovePending("atlas") }()
			select {
			case err := <-done:
				if !errors.Is(err, ErrUnsafePath) {
					t.Errorf("RemovePending = %v; want ErrUnsafePath", err)
				}
				noAbsolutePath(t, "RemovePending's refusal", d, err)
			case <-time.After(10 * time.Second):
				t.Fatal("RemovePending did not return in 10 s: it opened the FIFO")
			}
			m3b14Unchanged(t, "a refused RemovePending", d, before)
			if target != "" {
				if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
					t.Errorf("the link's target changed: %v", err)
				}
			}
		})
	}
}

// T-B1 (H7): LoadPendingToRemove and PendingIdentityDirToRemove accept a
// pending/ and an entry other accounts can reach, which LoadPending and
// PendingIdentityDir still refuse; and refuse a symbolic link or a
// non-directory in place of pending/, the entry or identity/, and anything
// but a file in place of pending.yaml. PendingCredentialsExist reads as
// they do.
func TestTheAbandonsReadsTakeAWidenedEntry(t *testing.T) {
	for _, mode := range []fs.FileMode{0o755, 0o777} {
		for _, which := range []string{"pending dir", "entry", "both"} {
			t.Run(which+" at "+mode.String(), func(t *testing.T) {
				d := pendingDir(t)
				want := fb3Pending("atlas")
				if err := d.CreatePending("atlas", want); err != nil {
					t.Fatal(err)
				}
				stageKey(t, d, "atlas")
				entry := filepath.Join(d.PendingDir(), "atlas")
				for _, p := range map[string][]string{"pending dir": {d.PendingDir()}, "entry": {entry}, "both": {d.PendingDir(), entry}}[which] {
					if err := os.Chmod(p, mode); err != nil {
						t.Fatal(err)
					}
				}
				got, err := d.LoadPendingToRemove("atlas")
				if err != nil || !samePending(got, want) {
					t.Errorf("LoadPendingToRemove = %v; want the entry as written", err)
				}
				idDir, err := d.PendingIdentityDirToRemove("atlas")
				if err != nil || idDir != filepath.Join(entry, identitySubdir) {
					t.Errorf("PendingIdentityDirToRemove = %v", err)
				}
				if ok, err := d.PendingCredentialsExist("atlas"); !ok || err != nil {
					t.Errorf("PendingCredentialsExist = %v, %v", ok, err)
				}
				if _, err := d.LoadPending("atlas"); !errors.Is(err, ErrUnsafePath) {
					t.Errorf("LoadPending of a widened entry = %v; want ErrUnsafePath", err)
				}
				if _, err := d.PendingIdentityDir("atlas"); !errors.Is(err, ErrUnsafePath) {
					t.Errorf("PendingIdentityDir of a widened entry = %v; want ErrUnsafePath", err)
				}
			})
		}
	}
	link := func(t *testing.T, p string) {
		t.Helper()
		moved := filepath.Join(t.TempDir(), filepath.Base(p))
		if err := os.Rename(p, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, p); err != nil {
			t.Fatal(err)
		}
	}
	file := func(t *testing.T, p string) {
		t.Helper()
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		name               string
		at                 func(d Dir) string
		put                func(t *testing.T, p string)
		load, ids, creds   bool // which reads it refuses
		identityDirPresent bool
	}{
		{"a link in place of the pending dir", func(d Dir) string { return d.PendingDir() }, link, true, true, true, false},
		{"a link in place of the entry", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas") }, link, true, true, true, false},
		{"a file in place of the entry", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas") }, file, true, true, true, false},
		{"a link in place of identity", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas", identitySubdir) }, link, false, true, false, true},
		{"a file in place of identity", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas", identitySubdir) }, file, false, true, false, true},
		{"a link in place of pending.yaml", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas", pendingFile) }, link, true, false, false, false},
		{"a link in place of the key file", func(d Dir) string { return filepath.Join(d.PendingDir(), "atlas", credentialsFile) }, link, false, false, true, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := pendingDir(t)
			if err := d.CreatePending("atlas", fb3Pending("atlas")); err != nil {
				t.Fatal(err)
			}
			stageKey(t, d, "atlas")
			if row.identityDirPresent {
				if err := os.Mkdir(filepath.Join(d.PendingDir(), "atlas", identitySubdir), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			row.put(t, row.at(d))
			_, err := d.LoadPendingToRemove("atlas")
			if refused := errors.Is(err, ErrUnsafePath); refused != row.load {
				t.Errorf("LoadPendingToRemove = %v; want refused %t", err, row.load)
			}
			_, err = d.PendingIdentityDirToRemove("atlas")
			if refused := errors.Is(err, ErrUnsafePath); refused != row.ids {
				t.Errorf("PendingIdentityDirToRemove = %v; want refused %t", err, row.ids)
			}
			_, err = d.PendingCredentialsExist("atlas")
			if refused := errors.Is(err, ErrUnsafePath); refused != row.creds {
				t.Errorf("PendingCredentialsExist = %v; want refused %t", err, row.creds)
			}
		})
	}
	t.Run("a FIFO in place of pending.yaml", func(t *testing.T) {
		d := pendingDir(t)
		if err := d.CreatePending("atlas", fb3Pending("atlas")); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(d.PendingDir(), "atlas", pendingFile)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		m3b14Fifo(t, p)
		done := make(chan error, 1)
		go func() {
			_, err := d.LoadPendingToRemove("atlas")
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrUnsafePath) {
				t.Errorf("LoadPendingToRemove of a FIFO = %v; want ErrUnsafePath", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("LoadPendingToRemove did not return in 10 s: it opened the FIFO")
		}
	})
	t.Run("no entry", func(t *testing.T) {
		d := pendingDir(t)
		if _, err := d.LoadPendingToRemove("atlas"); !errors.Is(err, ErrNoPending) {
			t.Errorf("LoadPendingToRemove of no entry = %v; want ErrNoPending", err)
		}
		if ok, err := d.PendingCredentialsExist("atlas"); ok || err != nil {
			t.Errorf("PendingCredentialsExist of no entry = %v, %v", ok, err)
		}
		if ok, err := d.PendingCredentialsExist("../x"); ok || err == nil {
			t.Error("PendingCredentialsExist took a name install refuses")
		}
		if _, err := d.PendingIdentityDirToRemove("../x"); err == nil {
			t.Error("PendingIdentityDirToRemove took a name install refuses")
		}
	})
}

// T-B1 (H8, T-partial): a writer on google_made_key names none of the
// three accounts and the condition's title, or all four and the project's
// number too; one that names some is refused, naming the first it lacks and
// no value. The project's number alone, which a plan's fixtures record
// beside the route, is taken. The rule is the writer's on google_made_key
// alone.
func TestCheckedIdentityTakesAFallback3WriterWhole(t *testing.T) {
	meta := func(id *Identity) *InstanceMetadata { return &InstanceMetadata{Name: "atlas", Identity: id} }
	if _, err := CheckedIdentity(meta(fb3Identity())); err != nil {
		t.Errorf("a fallback-3 writer naming all five is refused: %v", err)
	}
	routeOnly := &Identity{Roles: []DeviceRole{{Role: RoleWriter, Route: RouteGoogleMadeKey}, {Role: RoleReader, Route: RouteNone}}}
	if _, err := CheckedIdentity(meta(routeOnly)); err != nil {
		t.Errorf("a fallback-3 writer naming none of the five is refused: %v", err)
	}
	withNumber := &Identity{ProjectNumber: m3b14Number, Roles: routeOnly.Roles}
	if _, err := CheckedIdentity(meta(withNumber)); err != nil {
		t.Errorf("a fallback-3 writer naming the project's number alone is refused: %v", err)
	}
	fields := []struct {
		field string
		clear func(id *Identity)
	}{
		{"identity.reader_account", func(id *Identity) { id.ReaderAccount = "" }},
		{"identity.writer_account", func(id *Identity) { id.WriterAccount = "" }},
		{"identity.node_account", func(id *Identity) { id.NodeAccount = "" }},
		{"identity.condition_title", func(id *Identity) { id.ConditionTitle = "" }},
		{"identity.project_number", func(id *Identity) { id.ProjectNumber = "" }},
	}
	for _, f := range fields {
		t.Run("without "+f.field, func(t *testing.T) {
			id := fb3Identity()
			f.clear(id)
			_, err := CheckedIdentity(meta(id))
			if !errors.Is(err, ErrIdentityRecord) || !strings.Contains(err.Error(), "needs "+f.field+" too") {
				t.Fatalf("CheckedIdentity = %v; want ErrIdentityRecord naming %s", err, f.field)
			}
			for _, v := range []string{m3b14Number, shortID('1'), shortID('2'), shortID('3'), shortID('4')} {
				if strings.Contains(err.Error(), v) {
					t.Error("the refusal quotes a value")
				}
			}
		})
		if f.field == "identity.project_number" {
			continue // the number alone is taken (above)
		}
		t.Run("with "+f.field+" alone", func(t *testing.T) {
			id := &Identity{Roles: routeOnly.Roles}
			whole := fb3Identity()
			switch f.field {
			case "identity.reader_account":
				id.ReaderAccount = whole.ReaderAccount
			case "identity.writer_account":
				id.WriterAccount = whole.WriterAccount
			case "identity.node_account":
				id.NodeAccount = whole.NodeAccount
			case "identity.condition_title":
				id.ConditionTitle = whole.ConditionTitle
			}
			if _, err := CheckedIdentity(meta(id)); !errors.Is(err, ErrIdentityRecord) {
				t.Errorf("a fallback-3 writer naming %s alone = %v; want ErrIdentityRecord", f.field, err)
			}
		})
	}
	// Another fallback's writer, and a reader on google_made_key, are not
	// held to it.
	for _, route := range []Route{RouteUploadedKey, RouteNone} {
		id := fb3Identity()
		id.WriterAccount = ""
		id.Roles = []DeviceRole{{Role: RoleWriter, Route: route}, {Role: RoleReader, Route: RouteGoogleMadeKey}}
		if _, err := CheckedIdentity(meta(id)); err != nil {
			t.Errorf("a writer on %s naming four of the five is refused: %v", route, err)
		}
	}
}
