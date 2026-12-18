//go:build unix

package config

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ADR 0024 M3b.13's groundwork in config (the build spec's §2.6, T0):
// release's record goes last. RemoveInstanceState removes everything in an
// instance's directory but metadata.yaml, InstanceIdentityDirToRemove gives
// the erase its store's path whatever its mode, and cloud_deleted is the mark
// a release that stopped after its cloud deletes leaves on the record.

// m3b13aRecord saves name's record, marked as a release that deleted its
// cloud resources leaves it, and returns its bytes on disk.
func m3b13aRecord(t *testing.T, d Dir, name string) []byte {
	t.Helper()
	must(t, d.SaveInstanceMetadata(name, &InstanceMetadata{
		Name: name, Provider: "gke", Project: "proj-1", Region: "us-central1",
		Cluster: "farcast-" + name, Status: InstanceDeleting, CloudDeleted: true,
		CostLimit: CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		CreatedAt: time.Unix(1, 0).UTC(), UpdatedAt: time.Unix(2, 0).UTC(),
	}))
	b, err := os.ReadFile(filepath.Join(d.InstancePath(name), metadataFile))
	must(t, err)
	return b
}

// m3b13aWrite writes a file of its own at p, making its directory.
func m3b13aWrite(t *testing.T, p string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0o700))
	must(t, os.WriteFile(p, []byte("x\n"), 0o600))
}

// m3b13aEntries is the sorted names in dir.
func m3b13aEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// m3b13aRecordWhole fails unless name's metadata.yaml holds want, byte for
// byte, and loads as the marked record.
func m3b13aRecordWhole(t *testing.T, d Dir, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(d.InstancePath(name), metadataFile))
	if err != nil {
		t.Fatalf("the record is gone: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the record's bytes changed:\n%s\nwant\n%s", got, want)
	}
	m, err := d.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatalf("the record does not load: %v", err)
	}
	if !m.CloudDeleted || m.Status != InstanceDeleting {
		t.Errorf("the record loads with cloud_deleted %v and status %q; want true and %q", m.CloudDeleted, m.Status, InstanceDeleting)
	}
}

// RemoveInstanceState removes every entry of the instance's directory but
// metadata.yaml, which it leaves byte for byte and loadable: the device keys'
// identity/, at a widened mode too, the keyrings, the credentials, a
// temporary file of a record whose write did not finish, a FIFO, which it
// does not open, and a symbolic link, which it unlinks without following.
// A widened instances/ and instance directory do not stop it, and a second
// run finds nothing left to remove.
func TestRemoveInstanceStateKeepsTheRecordAlone(t *testing.T) {
	d := testDir(t)
	dir := inst(t, d)
	record := m3b13aRecord(t, d, "prod")
	for _, f := range []string{
		"identity/reader/anchor.key", "identity/reader/leaf.crt", "identity/writer/leaf.key",
		"fatline/ca.key", "datasphere/keyring.json", "credentials.yaml", recordTempPrefix + "42",
	} {
		m3b13aWrite(t, filepath.Join(dir, filepath.FromSlash(f)))
	}
	must(t, os.Chmod(filepath.Join(dir, identitySubdir), 0o755))
	must(t, syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600))
	outside := t.TempDir()
	m3b13aWrite(t, filepath.Join(outside, "keep", "anchor.key"))
	must(t, os.Symlink(filepath.Join(outside, "keep"), filepath.Join(dir, "linked")))
	must(t, os.Chmod(d.instancesDir(), 0o755))
	must(t, os.Chmod(dir, 0o755))

	done := make(chan error, 1)
	go func() { done <- d.RemoveInstanceState("prod") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RemoveInstanceState: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RemoveInstanceState did not return in 10 s: it opened the FIFO")
	}
	if got := m3b13aEntries(t, dir); !slices.Equal(got, []string{metadataFile}) {
		t.Errorf("the instance's directory holds %q; want the record alone", got)
	}
	m3b13aRecordWhole(t, d, "prod", record)
	if _, err := os.Lstat(filepath.Join(outside, "keep", "anchor.key")); err != nil {
		t.Errorf("the removal followed the symbolic link to what it names: %v", err)
	}
	if err := d.RemoveInstanceState("prod"); err != nil {
		t.Errorf("a second RemoveInstanceState: %v", err)
	}
	m3b13aRecordWhole(t, d, "prod", record)
}

// RemoveInstanceState refuses a symbolic link or a non-directory in place of
// instances/ or the instance's directory with ErrUnsafePath, named relative
// to the config directory, and removes nothing, here or where the link
// points; a name 'farcast install' would refuse it refuses before it builds
// any path; and an instance with no directory, or no instances/, holds
// nothing to remove.
func TestRemoveInstanceStateRefusesALinkInPlace(t *testing.T) {
	// elsewhere is a directory shaped like an instance's, with a record and
	// keys, that a link in place of instances/<name>/ or instances/ names.
	elsewhere := func(t *testing.T) (string, map[string]string) {
		t.Helper()
		root := t.TempDir()
		m3b13aWrite(t, filepath.Join(root, "prod", metadataFile))
		m3b13aWrite(t, filepath.Join(root, "prod", "identity", "writer", "leaf.key"))
		m3b13aWrite(t, filepath.Join(root, "prod", "credentials.yaml"))
		return root, tree(t, root)
	}
	t.Run("a link in place of the instance's directory", func(t *testing.T) {
		d := testDir(t)
		must(t, d.Ensure())
		must(t, os.Mkdir(d.instancesDir(), 0o700))
		root, before := elsewhere(t)
		must(t, os.Symlink(filepath.Join(root, "prod"), d.InstancePath("prod")))
		assertPathFree(t, d, d.RemoveInstanceState("prod"), "instances/prod", ErrUnsafePath)
		if after := tree(t, root); !mapsEqual(before, after) {
			t.Errorf("the removal reached through the link: %v; want %v", after, before)
		}
	})
	t.Run("a link in place of instances", func(t *testing.T) {
		d := testDir(t)
		must(t, d.Ensure())
		root, before := elsewhere(t)
		must(t, os.Symlink(root, d.instancesDir()))
		assertPathFree(t, d, d.RemoveInstanceState("prod"), "instances", ErrUnsafePath)
		if after := tree(t, root); !mapsEqual(before, after) {
			t.Errorf("the removal reached through the link: %v; want %v", after, before)
		}
	})
	t.Run("a file in place of the instance's directory", func(t *testing.T) {
		d := testDir(t)
		must(t, d.Ensure())
		m3b13aWrite(t, d.InstancePath("prod"))
		assertPathFree(t, d, d.RemoveInstanceState("prod"), "instances/prod", ErrUnsafePath)
		if _, err := os.Lstat(d.InstancePath("prod")); err != nil {
			t.Errorf("the file in place of the instance's directory is gone: %v", err)
		}
	})
	t.Run("a name install refuses", func(t *testing.T) {
		d := testDir(t)
		dir := inst(t, d)
		m3b13aWrite(t, filepath.Join(dir, "credentials.yaml"))
		before := tree(t, string(d))
		for _, name := range []string{"", ".", "..", "../prod", "prod/identity", "Prod", "prod-"} {
			err := d.RemoveInstanceState(name)
			if err == nil || errors.Is(err, ErrUnsafePath) {
				t.Errorf("RemoveInstanceState(%q) = %v; want the name refused", name, err)
			}
		}
		if after := tree(t, string(d)); !mapsEqual(before, after) {
			t.Errorf("a refused name removed something: %v; want %v", after, before)
		}
	})
	t.Run("nothing there", func(t *testing.T) {
		d := testDir(t)
		if err := d.RemoveInstanceState("prod"); err != nil {
			t.Errorf("with no instances/: %v", err)
		}
		inst(t, d)
		if err := d.RemoveInstanceState("other"); err != nil {
			t.Errorf("with no instance directory: %v", err)
		}
	})
}

// An entry RemoveInstanceState cannot remove (a 0500 directory holding a
// file) is an error naming that entry relative to the config directory,
// fs.ErrPermission. It does not stop the other entries, before it or after
// it, and the record is left byte for byte and loadable.
func TestRemoveInstanceStateFailureLeavesTheRecordLoadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes what a directory's mode closes")
	}
	d := testDir(t)
	dir := inst(t, d)
	record := m3b13aRecord(t, d, "prod")
	for _, f := range []string{"aaa/key", "identity/writer/leaf.key", "sub/f", "zzz/key"} {
		m3b13aWrite(t, filepath.Join(dir, filepath.FromSlash(f)))
	}
	chmodFor(t, filepath.Join(dir, "sub"), 0o500)
	assertPathFree(t, d, d.RemoveInstanceState("prod"), "instances/prod/sub", fs.ErrPermission)
	if got, want := m3b13aEntries(t, dir), []string{metadataFile, "sub"}; !slices.Equal(got, want) {
		t.Errorf("the instance's directory holds %q; want %q: a failing entry stops no other", got, want)
	}
	m3b13aRecordWhole(t, d, "prod", record)
}

// InstanceIdentityDirToRemove gives InstanceIdentityDir's path, needing
// nothing there; it accepts instances/, the instance's directory and
// identity/ at a mode other accounts can reach, which InstanceIdentityDir
// refuses; and it refuses a symbolic link or a non-directory in place of
// any of them, with ErrUnsafePath named relative to the config directory,
// and a name 'farcast install' would refuse.
func TestInstanceIdentityDirToRemove(t *testing.T) {
	want := func(d Dir, name string) string { return filepath.Join(string(d), "instances", name, "identity") }
	t.Run("nothing there", func(t *testing.T) {
		d := testDir(t)
		if got, err := d.InstanceIdentityDirToRemove("atlas"); err != nil || got != want(d, "atlas") {
			t.Errorf("InstanceIdentityDirToRemove = %q, %v; want %q", got, err, want(d, "atlas"))
		}
	})
	t.Run("widened modes", func(t *testing.T) {
		for _, mode := range []fs.FileMode{0o755, 0o750, 0o705, 0o777} {
			d := testDir(t)
			dir := inst(t, d)
			m3b13aWrite(t, filepath.Join(dir, "identity", "writer", "leaf.key"))
			for _, p := range []string{d.instancesDir(), dir, filepath.Join(dir, identitySubdir)} {
				must(t, os.Chmod(p, mode))
			}
			if _, err := d.InstanceIdentityDir("prod"); !errors.Is(err, ErrUnsafePath) {
				t.Errorf("at %04o, InstanceIdentityDir = %v; want ErrUnsafePath, the contrast this test rests on", mode, err)
			}
			if got, err := d.InstanceIdentityDirToRemove("prod"); err != nil || got != want(d, "prod") {
				t.Errorf("at %04o, InstanceIdentityDirToRemove = %q, %v; want %q", mode, got, err, want(d, "prod"))
			}
		}
	})
	for _, c := range []struct {
		name  string
		plant func(t *testing.T, d Dir, target string)
		rel   string
	}{
		{"a link in place of identity", func(t *testing.T, d Dir, target string) {
			must(t, os.Symlink(target, filepath.Join(inst(t, d), identitySubdir)))
		}, "instances/prod/identity"},
		{"a link in place of the instance's directory", func(t *testing.T, d Dir, target string) {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			must(t, os.Symlink(target, d.InstancePath("prod")))
		}, "instances/prod"},
		{"a link in place of instances", func(t *testing.T, d Dir, target string) {
			must(t, d.Ensure())
			must(t, os.Symlink(target, d.instancesDir()))
		}, "instances"},
		{"a file in place of identity", func(t *testing.T, d Dir, _ string) {
			m3b13aWrite(t, filepath.Join(inst(t, d), identitySubdir))
		}, "instances/prod/identity"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := testDir(t)
			target := t.TempDir()
			m3b13aWrite(t, filepath.Join(target, "prod", "identity", "writer", "leaf.key"))
			c.plant(t, d, target)
			got, err := d.InstanceIdentityDirToRemove("prod")
			assertPathFree(t, d, err, c.rel, ErrUnsafePath)
			if got != "" {
				t.Errorf("a refusal gave the path %q", got)
			}
		})
	}
	t.Run("a name install refuses", func(t *testing.T) {
		d := testDir(t)
		for _, name := range []string{"", "..", "../atlas", "atlas/identity", "Atlas"} {
			if got, err := d.InstanceIdentityDirToRemove(name); err == nil || errors.Is(err, ErrUnsafePath) || got != "" {
				t.Errorf("InstanceIdentityDirToRemove(%q) = %q, %v; want the name refused", name, got, err)
			}
		}
	})
}

// cloud_deleted round-trips with the status it is read with, is omitted
// from the file when false, and is merged like any other field: a release
// that marks the record after another command wrote it keeps both changes.
func TestCloudDeletedRoundTrips(t *testing.T) {
	d := testDir(t)
	inst(t, d)
	path := filepath.Join(d.InstancePath("prod"), metadataFile)
	m3b13aRecord(t, d, "prod")
	raw, err := os.ReadFile(path)
	must(t, err)
	if !strings.Contains(string(raw), "\ncloud_deleted: true\n") {
		t.Errorf("the marked record's file holds no cloud_deleted: true:\n%s", raw)
	}
	m, err := d.LoadInstanceMetadata("prod")
	must(t, err)
	if !m.CloudDeleted || m.Status != InstanceDeleting {
		t.Fatalf("loaded cloud_deleted %v, status %q; want true, %q", m.CloudDeleted, m.Status, InstanceDeleting)
	}

	m.CloudDeleted = false
	must(t, d.SaveInstanceMetadata("prod", m))
	raw, err = os.ReadFile(path)
	must(t, err)
	if strings.Contains(string(raw), "cloud_deleted") {
		t.Errorf("an unmarked record's file names cloud_deleted:\n%s", raw)
	}
	m, err = d.LoadInstanceMetadata("prod")
	must(t, err)
	if m.CloudDeleted {
		t.Error("an unmarked record loads marked")
	}

	release, err := d.LoadInstanceMetadata("prod")
	must(t, err)
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.Region = "europe-west4"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release.CloudDeleted = true
	must(t, d.SaveInstanceMetadata("prod", release))
	m, err = d.LoadInstanceMetadata("prod")
	must(t, err)
	if !m.CloudDeleted || m.Region != "europe-west4" {
		t.Errorf("after the merge, cloud_deleted %v and region %q; want true and europe-west4", m.CloudDeleted, m.Region)
	}
}
