package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// testDir returns a fresh config dir under a temp dir. It uses a subpath (not
// the 0755 temp dir itself) so Ensure can create it at 0700.
func testDir(t *testing.T) Dir {
	t.Helper()
	return Dir(filepath.Join(t.TempDir(), "cfg"))
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s perm = %#o, want %#o", path, got, want)
	}
}

func TestCreateInstanceReservesDirAndRejectsDuplicate(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	assertPerm(t, d.InstancePath("prod"), 0o700)

	if err := d.CreateInstance("prod"); err == nil {
		t.Fatal("expected CreateInstance to reject an existing instance")
	}
}

func TestInstanceMetadataRoundTrip(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	in := &InstanceMetadata{
		Name:      "prod",
		Provider:  "gke",
		Project:   "proj-1",
		Region:    "us-central1",
		Cluster:   "farcast-prod",
		Endpoint:  "uid.us-central1.gke.goog",
		Status:    InstanceRunning,
		CostLimit: CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		CreatedAt: time.Unix(1, 0).UTC(),
		UpdatedAt: time.Unix(2, 0).UTC(),
	}
	if err := d.SaveInstanceMetadata("prod", in); err != nil {
		t.Fatalf("SaveInstanceMetadata: %v", err)
	}
	assertPerm(t, filepath.Join(d.InstancePath("prod"), metadataFile), 0o600)

	out, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("LoadInstanceMetadata: %v", err)
	}
	if out.Cluster != "farcast-prod" || out.Status != InstanceRunning || out.CostLimit.Amount != 50 {
		t.Errorf("round-trip mismatch: %+v", out)
	}
}

func TestInstanceRegistryRoundTrip(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	in := &InstanceMetadata{
		Name:    "prod",
		Cluster: "farcast-prod",
		Status:  InstanceRunning,
		Registry: &Registry{
			Prefix:        "us-central1-docker.pkg.dev/proj-1/farcast-prod",
			Repository:    "farcast-prod",
			Location:      "us-central1",
			Puller:        "serviceAccount:n0de0account0abcdefghijklmnopq@proj-1.iam.gserviceaccount.com",
			FatLineDigest: "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline@sha256:abc",
		},
	}
	if err := d.SaveInstanceMetadata("prod", in); err != nil {
		t.Fatalf("SaveInstanceMetadata: %v", err)
	}
	out, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("LoadInstanceMetadata: %v", err)
	}
	if out.Registry == nil {
		t.Fatal("registry lost in the round trip")
	}
	if *out.Registry != *in.Registry {
		t.Errorf("registry round-trip mismatch:\n got %+v\nwant %+v", out.Registry, in.Registry)
	}
}

// Metadata written before instances owned a registry must still load — such an
// instance converges on its next connect rather than becoming unreadable.
func TestLoadInstanceMetadataWithoutRegistry(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("old"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	legacy := "name: old\nprovider: gke\nregion: us-central1\ncluster: farcast-old\nstatus: running\n"
	if err := d.writeInstanceFile("old", metadataFile, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	out, err := d.LoadInstanceMetadata("old")
	if err != nil {
		t.Fatalf("LoadInstanceMetadata: %v", err)
	}
	if out.Registry != nil {
		t.Errorf("registry = %+v, want nil for pre-registry metadata", out.Registry)
	}
	if out.Cluster != "farcast-old" {
		t.Errorf("cluster = %q", out.Cluster)
	}
}

func TestSaveInstanceSecretsAre0600(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if err := d.SaveInstanceCredentials("prod", &InstanceCredentials{Provider: "gke", ServiceAccountKey: `{"k":"v"}`}); err != nil {
		t.Fatalf("SaveInstanceCredentials: %v", err)
	}
	assertPerm(t, filepath.Join(d.InstancePath("prod"), credentialsFile), 0o600)

	creds, err := d.LoadInstanceCredentials("prod")
	if err != nil {
		t.Fatalf("LoadInstanceCredentials: %v", err)
	}
	if creds.Provider != "gke" || creds.ServiceAccountKey != `{"k":"v"}` {
		t.Errorf("credentials round-trip mismatch: %+v", creds)
	}
}

func TestInstanceExistsAndList(t *testing.T) {
	d := testDir(t)
	if exists, err := d.InstanceExists("nope"); err != nil || exists {
		t.Fatalf("InstanceExists(nope) = %v,%v; want false,nil", exists, err)
	}
	for _, n := range []string{"beta", "alpha"} {
		if err := d.CreateInstance(n); err != nil {
			t.Fatal(err)
		}
	}
	exists, err := d.InstanceExists("alpha")
	if err != nil || !exists {
		t.Fatalf("InstanceExists(alpha) = %v,%v; want true,nil", exists, err)
	}
	names, err := d.ListInstances()
	if err != nil {
		t.Fatalf("ListInstances: %v", err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Errorf("ListInstances = %v, want [alpha beta] sorted", names)
	}
}

func TestRemoveInstance(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("gone"); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveInstance("gone"); err != nil {
		t.Fatalf("RemoveInstance: %v", err)
	}
	if exists, _ := d.InstanceExists("gone"); exists {
		t.Error("instance should be gone after RemoveInstance")
	}
}

// The Phase 4.4 walk lost a record exactly this way: one command read the
// metadata, a second command wrote a field, and the first wrote its stale copy
// back over it. The write must be refused and the second command's field must
// survive.
func TestSaveInstanceMetadataRefusesToEraseAConcurrentWrite(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", Provider: "gke"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// "connect" reads the record.
	connect, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	// "toolchain" records the mirrored images while connect is still working.
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.Toolchain = &Toolchain{Builder: "registry/kaniko@sha256:aa", Fetcher: "registry/git@sha256:bb"}
		return nil
	}); err != nil {
		t.Fatalf("toolchain update: %v", err)
	}

	// connect finishes and writes back the copy it read before that. Both
	// changes must survive: they are different fields, so there is nothing to
	// choose between. Refusing here would leave a billable load balancer
	// unrecorded, which is the same class of loss the merge exists to prevent.
	connect.FatLineDeployed = true
	connect.UpdatedAt = time.Now().UTC()
	if err := d.SaveInstanceMetadata("prod", connect); err != nil {
		t.Fatalf("save after a concurrent write: %v", err)
	}

	got, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Toolchain == nil {
		t.Fatal("the toolchain record was erased by a stale write — this is the defect")
	}
	if !got.FatLineDeployed {
		t.Error("connect's own change was dropped by the merge")
	}
}

// Two commands moving the SAME field to different values is the one case the
// merge must not guess at.
func TestSaveInstanceMetadataRefusesARealCollision(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", Status: "running"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	mine, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.Status = "removed"
		return nil
	}); err != nil {
		t.Fatalf("other writer: %v", err)
	}

	mine.Status = "stopping"
	err = d.SaveInstanceMetadata("prod", mine)
	if !errors.Is(err, ErrMetadataConflict) {
		t.Fatalf("colliding save error = %v, want ErrMetadataConflict", err)
	}
	got, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != "removed" {
		t.Errorf("status = %q, want the other writer's %q left intact", got.Status, "removed")
	}
}

// The bucket is the case that matters most: losing its name loses the only
// local pointer to an instance's data, and it keeps billing regardless.
func TestSaveInstanceMetadataKeepsTheBucketThroughAConcurrentWrite(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	stale, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.Storage = &Storage{Bucket: "farcast-prod-abc123", Location: "us-central1", Provider: "gcs"}
		return nil
	}); err != nil {
		t.Fatalf("storage deploy: %v", err)
	}

	stale.Status = "running"
	if err := d.SaveInstanceMetadata("prod", stale); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Storage == nil || got.Storage.Bucket != "farcast-prod-abc123" {
		t.Fatalf("the bucket name was lost: %+v", got.Storage)
	}
}

func TestSaveInstanceMetadataRefusesAnUnreadFile(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// A fresh struct that never read what is already there.
	err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", Provider: "gke"})
	if !errors.Is(err, ErrMetadataConflict) {
		t.Fatalf("blind overwrite error = %v, want ErrMetadataConflict", err)
	}
}

// A command that saves more than once must not conflict with itself; several
// do (run, kernel meter, kernel confirm all save twice on one path).
func TestSaveInstanceMetadataTwiceInARow(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	m := &InstanceMetadata{Name: "prod"}
	for i, status := range []string{"running", "stopping", "removed"} {
		m.Status = status
		if err := d.SaveInstanceMetadata("prod", m); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	got, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != "removed" {
		t.Errorf("status = %q, want %q", got.Status, "removed")
	}
}

// A command that saves more than once is merged each time against what it
// wrote itself, whatever other commands write in between: only a field both
// moved is a conflict, and that one still is (B62).
func TestSaveInstanceMetadataTwiceWithOthersBetween(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateInstance("atlas"); err != nil {
		t.Fatal(err)
	}
	first := &InstanceMetadata{Name: "atlas", Status: InstanceProvisioning}
	if err := d.SaveInstanceMetadata("atlas", first); err != nil {
		t.Fatal(err)
	}
	other := func(change func(*InstanceMetadata)) {
		t.Helper()
		m, err := d.LoadInstanceMetadata("atlas")
		if err != nil {
			t.Fatal(err)
		}
		change(m)
		if err := d.SaveInstanceMetadata("atlas", m); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		name string
		mine func(t *testing.T) *InstanceMetadata
	}{
		{"the record's first writer", func(*testing.T) *InstanceMetadata { return first }},
		{"a command that read it", func(t *testing.T) *InstanceMetadata {
			m, err := d.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal(err)
			}
			return m
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			mine := row.mine(t)
			other(func(m *InstanceMetadata) { m.Region = "one-" + row.name })
			mine.Status = InstanceDeleting
			if err := d.SaveInstanceMetadata("atlas", mine); err != nil {
				t.Fatalf("the first save: %v", err)
			}
			other(func(m *InstanceMetadata) { m.Region = "two-" + row.name })
			mine.Status = InstanceError
			if err := d.SaveInstanceMetadata("atlas", mine); err != nil {
				t.Fatalf("the second save: %v", err)
			}
			got, err := d.LoadInstanceMetadata("atlas")
			if err != nil || got.Status != InstanceError || got.Region != "two-"+row.name {
				t.Errorf("the record holds status %q, region %q, %v; want both writers' last", got.Status, got.Region, err)
			}
			other(func(m *InstanceMetadata) { m.Status = InstanceRunning })
			mine.Status = InstanceProvisioning
			if err := d.SaveInstanceMetadata("atlas", mine); !errors.Is(err, ErrMetadataConflict) {
				t.Errorf("a field both moved: %v; want ErrMetadataConflict", err)
			}
		})
	}
}

func TestSaveInstanceMetadataIsAtomicAndPrivate(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	assertPerm(t, filepath.Join(d.InstancePath("prod"), "metadata.yaml"), 0o600)

	entries, err := os.ReadDir(d.InstancePath("prod"))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("left a temporary file behind: %s", e.Name())
		}
	}
}

// A keyring write replaces only the file its writer read. Rotate holds its
// keyring across a prompt and a network round trip; a 'farcast run' that minted
// a scope meanwhile — and handed it to the keyholder — would otherwise exist
// only in the replicas' memory.
func TestSaveInstanceKeyringRefusesAFileThatChanged(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.CreateInstanceKeyring("prod", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveInstanceKeyring("prod", []byte("first"), []byte("second")); err != nil {
		t.Fatalf("a write against the file as read: %v", err)
	}
	err := d.SaveInstanceKeyring("prod", []byte("first"), []byte("third"))
	if !errors.Is(err, ErrKeyringChanged) {
		t.Fatalf("a write against a file that changed = %v; want ErrKeyringChanged", err)
	}
	if got, _ := d.LoadInstanceKeyring("prod"); string(got) != "second" {
		t.Errorf("a refused write changed the file: %q", got)
	}
}

// The write is atomic: one that fails leaves the previous file whole. A
// truncate-then-write that failed half way left keys.yaml unparseable — every
// key this machine holds, gone.
func TestAFailedKeyringSaveLeavesThePreviousFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	d := Dir(t.TempDir())
	if err := d.CreateInstanceKeyring("prod", []byte("whole")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(d.InstanceKeyringPath("prod"))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := d.SaveInstanceKeyring("prod", []byte("whole"), []byte("replacement")); err == nil {
		t.Fatal("guard: a write into a read-only directory succeeded")
	}
	if got, err := os.ReadFile(d.InstanceKeyringPath("prod")); err != nil || string(got) != "whole" {
		t.Errorf("a failed save left %q (%v); want the previous file whole", got, err)
	}
	info, err := os.Stat(d.InstanceKeyringPath("prod"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("keyring mode %04o; want 0600", info.Mode().Perm())
	}
}

// The compare and the replace are one step. Two writers that read the same
// keyring used to both pass the compare, and the second rename dropped what
// the first wrote — a scope 'farcast run' had already handed to the keyholder.
func TestConcurrentKeyringWritersNeverBothWin(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.CreateInstanceKeyring("prod", []byte("read by both")); err != nil {
		t.Fatal(err)
	}
	const writers = 16
	errs := make(chan error, writers)
	var start sync.WaitGroup
	start.Add(1)
	for i := range writers {
		go func() {
			start.Wait()
			errs <- d.SaveInstanceKeyring("prod", []byte("read by both"), []byte(fmt.Sprintf("writer %d", i)))
		}()
	}
	start.Done()
	won := 0
	for range writers {
		err := <-errs
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrKeyringChanged):
			t.Errorf("a losing writer failed with %v; want ErrKeyringChanged", err)
		}
	}
	if won != 1 {
		t.Errorf("%d writers replaced a keyring they all read; exactly one may", won)
	}
}

// A linked keys.yaml would be replaced by a plain file, leaving the link's
// other end — often the copy being backed up — silently stale.
func TestAKeyringWriteRefusesALinkedFile(t *testing.T) {
	for name, link := range map[string]func(target, path string) error{
		"symlink":   os.Symlink,
		"hard link": os.Link,
	} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			if err := d.CreateInstanceKeyring("prod", []byte("original")); err != nil {
				t.Fatal(err)
			}
			path := d.InstanceKeyringPath("prod")
			elsewhere := filepath.Join(t.TempDir(), "backed-up-keys.yaml")
			if name == "symlink" {
				if err := os.Rename(path, elsewhere); err != nil {
					t.Fatal(err)
				}
				if err := link(elsewhere, path); err != nil {
					t.Fatal(err)
				}
			} else if err := link(path, elsewhere); err != nil {
				t.Fatal(err)
			}
			err := d.SaveInstanceKeyring("prod", []byte("original"), []byte("replacement"))
			if err == nil || !strings.Contains(err.Error(), "link") {
				t.Fatalf("a write over a %s = %v; want a refusal naming the link", name, err)
			}
			if got, _ := os.ReadFile(elsewhere); string(got) != "original" {
				t.Errorf("the link's other end holds %q", got)
			}
		})
	}
}

// Review 5, finding 9. The first keyring write never overwrites one that is
// there, and one that fails leaves no keys.yaml at all — not a truncated one
// the next attempt refuses to replace.
func TestCreateInstanceKeyringIsWholeOrAbsent(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.CreateInstanceKeyring("prod", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateInstanceKeyring("prod", []byte("second")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second create = %v; want ErrExist", err)
	}
	if got, _ := d.LoadInstanceKeyring("prod"); string(got) != "first" {
		t.Errorf("a refused create changed the keyring: %q", got)
	}
	if os.Geteuid() == 0 {
		return
	}
	e := Dir(t.TempDir())
	dir := filepath.Dir(e.InstanceKeyringPath("prod"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := e.CreateInstanceKeyring("prod", []byte("never")); err == nil {
		t.Fatal("guard: a create into a read-only directory succeeded")
	}
	if _, err := os.Lstat(e.InstanceKeyringPath("prod")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a failed create left a keys.yaml behind: %v", err)
	}
}

// The usage report reads the operator's leaf to name the operator's tunnel
// streams. It must not need the CA key to do it: a report has no business
// bringing the instance's crown jewel into memory.
func TestLoadOperatorLeafNeedsNoCAKey(t *testing.T) {
	d := testDir(t)
	if err := d.SaveInstanceMTLS("prod", MTLSMaterial{
		CACertPEM: []byte("ca"), CAKeyPEM: []byte("cakey"), ClientCertPEM: []byte("operator-leaf"),
		ClientKeyPEM: []byte("k"), ServerCertPEM: []byte("s"), ServerKeyPEM: []byte("sk"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(d.fatlineDir("prod"), caKeyFile)); err != nil {
		t.Fatal(err)
	}
	got, err := d.LoadOperatorLeaf("prod")
	if err != nil {
		t.Fatalf("LoadOperatorLeaf without a CA key: %v", err)
	}
	if string(got) != "operator-leaf" {
		t.Errorf("LoadOperatorLeaf = %q, want the operator's client certificate", got)
	}
	// The control: the loader that does read the CA key fails here, so the
	// assertion above is about the key's absence and not a vacuous pass.
	if _, err := d.LoadInstanceMTLS("prod"); err == nil {
		t.Error("LoadInstanceMTLS succeeded without a CA key; the test proves nothing")
	}
}

// A save that is cut short leaves an instance with no identity, whatever file
// it stopped at, and the next save writes the whole of one.
func TestSaveInstanceMTLSWritesTheCALast(t *testing.T) {
	m := MTLSMaterial{
		CACertPEM: []byte("ca"), CAKeyPEM: []byte("cakey"), ClientCertPEM: []byte("leaf"),
		ClientKeyPEM: []byte("k"), ServerCertPEM: []byte("s"), ServerKeyPEM: []byte("sk"),
	}
	for _, stopped := range []string{caKeyFile, clientCertFile, clientKeyFile, serverCertFile, serverKeyFile} {
		d := testDir(t)
		blocked := filepath.Join(d.fatlineDir("prod"), stopped)
		if err := os.MkdirAll(blocked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := d.SaveInstanceMTLS("prod", m); err == nil {
			t.Fatalf("%s: a directory in the file's place was written over", stopped)
		}
		if exists, err := d.InstanceMTLSExists("prod"); err != nil || exists {
			t.Errorf("%s: a save that stopped there left an identity: %t, %v", stopped, exists, err)
		}
		if err := os.Remove(blocked); err != nil {
			t.Fatal(err)
		}
		if err := d.SaveInstanceMTLS("prod", m); err != nil {
			t.Fatal(err)
		}
		if got, err := d.LoadInstanceMTLS("prod"); err != nil || !reflect.DeepEqual(got, m) {
			t.Errorf("%s: the next save is not the whole material: %v", stopped, err)
		}
	}
}

// A renewal replaces the four files of the two certificates and neither of the
// CA's. A save that cannot write one of them leaves every file as it was, and one
// that fails later leaves nothing behind.
func TestSaveRenewedLeaves(t *testing.T) {
	old := MTLSMaterial{
		CACertPEM: []byte("ca"), CAKeyPEM: []byte("cakey"), ClientCertPEM: []byte("leaf"),
		ClientKeyPEM: []byte("k"), ServerCertPEM: []byte("s"), ServerKeyPEM: []byte("sk"),
	}
	fresh := MTLSMaterial{
		CACertPEM: []byte("another ca"), ClientCertPEM: []byte("leaf 2"),
		ClientKeyPEM: []byte("k 2"), ServerCertPEM: []byte("s 2"), ServerKeyPEM: []byte("sk 2"),
	}
	d := testDir(t)
	if err := d.SaveInstanceMTLS("prod", old); err != nil {
		t.Fatal(err)
	}
	folder := d.fatlineDir("prod")
	names := func() (all []string) {
		entries, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			all = append(all, e.Name())
			if info, err := e.Info(); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s has the mode %v", e.Name(), info.Mode())
			}
		}
		return all
	}
	six := names()

	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	err := d.SaveRenewedLeaves("prod", fresh)
	if chmod := os.Chmod(folder, 0o700); chmod != nil {
		t.Fatal(chmod)
	}
	if err != nil { // a user without limits may write there all the same
		if got, err := d.LoadInstanceMTLS("prod"); err != nil || !reflect.DeepEqual(got, old) {
			t.Errorf("a save that failed changed something: %v", err)
		}
		if strings.Contains(err.Error(), string(d)) {
			t.Errorf("the error names a folder of this machine: %v", err)
		}
	}

	if err := d.SaveRenewedLeaves("prod", fresh); err != nil {
		t.Fatal(err)
	}
	want := fresh
	want.CACertPEM, want.CAKeyPEM = old.CACertPEM, old.CAKeyPEM
	if got, err := d.LoadInstanceMTLS("prod"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("after the renewal the material is %+v: %v", got, err)
	}
	if got := names(); !slices.Equal(got, six) {
		t.Errorf("the renewal left %v", got)
	}
	client, server, err := d.TunnelLeaves("prod")
	if err != nil || string(client) != "leaf 2" || string(server) != "s 2" {
		t.Errorf("the tunnel's certificates read %q and %q: %v", client, server, err)
	}

	// All are written before the first takes its place.
	first, last := filepath.Join(folder, clientCertFile), filepath.Join(folder, "no such folder", "z")
	if err := d.replaceFiles(map[string][]byte{first: []byte("newer"), last: nil}); err == nil {
		t.Error("a file was written into a folder that is not there")
	}
	if got, err := os.ReadFile(first); err != nil || string(got) != "leaf 2" {
		t.Errorf("the first file is %q, though the last could not be written: %v", got, err)
	}

	// Something else in the place of one of them.
	if err := os.RemoveAll(filepath.Join(folder, serverKeyFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, serverKeyFile, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveRenewedLeaves("prod", old); err == nil {
		t.Error("a folder in a file's place was written over")
	}
	left, err := filepath.Glob(filepath.Join(folder, ".tmp-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("a save that failed left %v, %v", left, err)
	}
	if _, _, err := d.TunnelLeaves("prod"); err == nil {
		t.Error("the certificates were read beside a file that is none")
	}
}

// ADR 0023 M2.6c (A26-2), mutation A26-2m's base: CheckInstanceMTLS finds
// what LoadInstanceMTLS would refuse for a file that is not there, without
// opening a file. Each missing file gives its own "read <file>: …" error,
// the file named relative to the config directory
// (instances/<name>/fatline/<file>), the one LoadInstanceMTLS gives it, and with several missing both name
// the same first one, so the two keep one order; a directory in place of a
// file is refused. It reads nothing: the read observer sees no path, and it
// passes with ca.key, client.key and server.key at mode 000, where
// LoadInstanceMTLS fails.
func TestCheckInstanceMTLSReadsNoKey(t *testing.T) {
	files := []string{caCertFile, caKeyFile, clientCertFile, clientKeyFile, serverCertFile, serverKeyFile}
	material := func(t *testing.T) (Dir, string) {
		t.Helper()
		d := testDir(t)
		if err := d.SaveInstanceMTLS("prod", MTLSMaterial{
			CACertPEM: []byte("ca"), CAKeyPEM: []byte("cakey"), ClientCertPEM: []byte("leaf"),
			ClientKeyPEM: []byte("k"), ServerCertPEM: []byte("s"), ServerKeyPEM: []byte("sk"),
		}); err != nil {
			t.Fatal(err)
		}
		return d, d.fatlineDir("prod")
	}
	// check is CheckInstanceMTLS under the read observer, which must see
	// nothing.
	check := func(t *testing.T, d Dir) error {
		t.Helper()
		reads := observeReads(t)
		err := d.CheckInstanceMTLS("prod")
		if got := reads(); len(got) != 0 {
			t.Errorf("CheckInstanceMTLS read %v", got)
		}
		return err
	}

	t.Run("all six present", func(t *testing.T) {
		d, _ := material(t)
		if err := check(t, d); err != nil {
			t.Fatalf("CheckInstanceMTLS with every file present = %v", err)
		}
	})

	seen := map[string]string{}
	for _, file := range files {
		t.Run("missing "+file, func(t *testing.T) {
			d, dir := material(t)
			if err := os.Remove(filepath.Join(dir, file)); err != nil {
				t.Fatal(err)
			}
			err := check(t, d)
			rel := "instances/prod/fatline/" + file
			if err == nil || !strings.HasPrefix(err.Error(), "read "+rel+": ") || !errors.Is(err, fs.ErrNotExist) ||
				strings.Contains(err.Error(), string(d)) {
				t.Fatalf("CheckInstanceMTLS without %s = %v; want read %s: …, not exist, naming no absolute path", file, err, rel)
			}
			_, loadErr := d.LoadInstanceMTLS("prod")
			if loadErr == nil || !strings.HasPrefix(loadErr.Error(), "read "+rel+": ") || !errors.Is(loadErr, fs.ErrNotExist) {
				t.Fatalf("LoadInstanceMTLS without %s = %v; the check's error is not the load's", file, loadErr)
			}
			if other, ok := seen[err.Error()]; ok {
				t.Errorf("a missing %s and a missing %s give one error: %v", file, other, err)
			}
			seen[err.Error()] = file
		})
	}

	// With every file from the i-th on removed, the check and the load both
	// name the i-th: they meet the files in one order.
	for i, first := range files {
		t.Run("missing from "+first, func(t *testing.T) {
			d, dir := material(t)
			for _, file := range files[i:] {
				if err := os.Remove(filepath.Join(dir, file)); err != nil {
					t.Fatal(err)
				}
			}
			err := check(t, d)
			_, loadErr := d.LoadInstanceMTLS("prod")
			want := "read instances/prod/fatline/" + first + ": "
			if err == nil || !strings.HasPrefix(err.Error(), want) || loadErr == nil || !strings.HasPrefix(loadErr.Error(), want) {
				t.Errorf("without %v: check = %v, load = %v; want both to name %s", files[i:], err, loadErr, first)
			}
		})
	}

	t.Run("a directory in place of client.key", func(t *testing.T) {
		d, dir := material(t)
		path := filepath.Join(dir, clientKeyFile)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		err := check(t, d)
		const want = "read instances/prod/fatline/client.key: "
		if err == nil || !strings.HasPrefix(err.Error(), want) || !errors.Is(err, errNotAFile) || strings.Contains(err.Error(), string(d)) {
			t.Fatalf("CheckInstanceMTLS with a directory for client.key = %v; want it refused, naming the path relative to the config directory", err)
		}
		if _, err := d.LoadInstanceMTLS("prod"); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("LoadInstanceMTLS with a directory for client.key = %v; want it refused", err)
		}
	})

	t.Run("keys at mode 000", func(t *testing.T) {
		d, dir := material(t)
		for _, file := range []string{caKeyFile, clientKeyFile, serverKeyFile} {
			path := filepath.Join(dir, file)
			if err := os.Chmod(path, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		}
		if err := check(t, d); err != nil {
			t.Fatalf("CheckInstanceMTLS with the keys unreadable = %v; it must open none of them", err)
		}
		// The control: the loader, which opens them, fails here, so the pass
		// above is about opening nothing and not a vacuous one.
		if _, err := d.LoadInstanceMTLS("prod"); err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("LoadInstanceMTLS with ca.key at mode 000 = %v; the test proves nothing (run as root?)", err)
		}
	})
}

// ADR 0023 M2.6d (A28-9): InstanceCAKeyExists is true only for a ca.key that
// is a regular file with something in it, and it opens nothing. A missing
// key, a missing fatline directory, a directory in the key's place and an
// empty key, which SaveInstanceMTLS writes for material with no CA key, are
// all no key; a key at mode 000 is one, and the read observer sees no path,
// where LoadInstanceMTLS fails on it. A stat that fails for another reason
// is an error, never "no key".
func TestInstanceCAKeyExistsReadsNoKey(t *testing.T) {
	material := func(t *testing.T, caKey []byte) (Dir, string) {
		t.Helper()
		d := testDir(t)
		if err := d.SaveInstanceMTLS("prod", MTLSMaterial{
			CACertPEM: []byte("ca"), CAKeyPEM: caKey, ClientCertPEM: []byte("leaf"),
			ClientKeyPEM: []byte("k"), ServerCertPEM: []byte("s"), ServerKeyPEM: []byte("sk"),
		}); err != nil {
			t.Fatal(err)
		}
		return d, filepath.Join(d.fatlineDir("prod"), caKeyFile)
	}
	// exists is InstanceCAKeyExists under the read observer, which must see
	// nothing.
	exists := func(t *testing.T, d Dir) (bool, error) {
		t.Helper()
		reads := observeReads(t)
		ok, err := d.InstanceCAKeyExists("prod")
		if got := reads(); len(got) != 0 {
			t.Errorf("InstanceCAKeyExists read %v", got)
		}
		return ok, err
	}

	for _, row := range []struct {
		name  string
		setup func(t *testing.T) Dir
		want  bool
	}{
		{"a key", func(t *testing.T) Dir {
			d, _ := material(t, []byte("cakey"))
			return d
		}, true},
		{"no ca.key", func(t *testing.T) Dir {
			d, path := material(t, []byte("cakey"))
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			return d
		}, false},
		{"no fatline directory", func(t *testing.T) Dir {
			d := testDir(t)
			if err := d.CreateInstance("prod"); err != nil {
				t.Fatal(err)
			}
			return d
		}, false},
		{"a directory in its place", func(t *testing.T) Dir {
			d, path := material(t, []byte("cakey"))
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			return d
		}, false},
		{"an empty ca.key", func(t *testing.T) Dir {
			d, _ := material(t, nil)
			return d
		}, false},
		{"a key at mode 000", func(t *testing.T) Dir {
			d, path := material(t, []byte("cakey"))
			if err := os.Chmod(path, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			// The control: the loader, which opens it, fails here, so a
			// pass below is about opening nothing and not a vacuous one.
			if _, err := d.LoadInstanceMTLS("prod"); err == nil || !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("LoadInstanceMTLS with ca.key at mode 000 = %v; the test proves nothing (run as root?)", err)
			}
			return d
		}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := row.setup(t)
			ok, err := exists(t, d)
			if err != nil || ok != row.want {
				t.Fatalf("InstanceCAKeyExists = %t, %v; want %t, nil", ok, err, row.want)
			}
		})
	}

	t.Run("a fatline directory it may not search", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root may search a directory at mode 000, so no stat fails here")
		}
		d, path := material(t, []byte("cakey"))
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		// The control, as the mode-000 row's: the loader fails here with
		// the permission error, so the stat below fails for the directory's
		// mode and not for a reason of its own. Root may search it, and then
		// the stat succeeds and this row would fail for the wrong reason.
		if _, err := d.LoadInstanceMTLS("prod"); err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("LoadInstanceMTLS under an unsearchable fatline directory = %v; the test proves nothing (run as root?)", err)
		}
		ok, err := exists(t, d)
		if ok || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "instances/prod/fatline/ca.key") ||
			strings.Contains(err.Error(), string(d)) {
			t.Fatalf("InstanceCAKeyExists under an unsearchable directory = %t, %v; want the stat's permission error, naming the key's path relative to the config directory", ok, err)
		}
	})
}

// TestSystemImagesRoundTrip: every origin, with every field a build records,
// reads back exactly (ADR 0023 decision 4).
func TestSystemImagesRoundTrip(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	const repo = "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/"
	digest := func(c byte) string { return "@sha256:" + strings.Repeat(string(c), 64) }
	built := time.Date(2026, 11, 13, 15, 58, 28, 0, time.UTC)
	in := &InstanceMetadata{
		Name: "prod",
		SystemImages: map[string]SystemImage{
			"fatline":     {Image: repo + "fatline" + digest('e'), Origin: OriginEmbedded, Go: "go1.27.4", Farcast: "v0.1.0"},
			"shrike":      {Image: repo + "shrike" + digest('f'), Origin: OriginOperator, Go: "go1.27.5", Farcast: "v0.1.0", BuiltAt: built, Source: "/Users/op/src/farcast"},
			"technocore":  {Image: repo + "technocore" + digest('d'), Origin: OriginDevelopment, Go: "go1.27.4", Farcast: "dev", BuiltAt: built, Source: "/work/farcast"},
			"datasphered": {Image: "registry.example/ds" + digest('c'), Origin: OriginNamed, Farcast: "v0.1.0"},
		},
	}
	if err := d.SaveInstanceMetadata("prod", in); err != nil {
		t.Fatalf("SaveInstanceMetadata: %v", err)
	}
	out, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("LoadInstanceMetadata: %v", err)
	}
	if len(out.SystemImages) != 4 {
		t.Fatalf("read back %d system images, want 4: %+v", len(out.SystemImages), out.SystemImages)
	}
	for name, want := range in.SystemImages {
		if got := out.SystemImages[name]; got != want {
			t.Errorf("%s round-tripped to %+v, want %+v", name, got, want)
		}
	}
	// A named or embedded image was never built here: no time is written for it.
	raw, err := os.ReadFile(filepath.Join(d.InstancePath("prod"), metadataFile))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "built_at"); n != 2 {
		t.Errorf("built_at written %d times, want only for the two builds:\n%s", n, raw)
	}
}

// A deploy of the keyholder and a hand-over of keys that meet each keep what
// they wrote, whichever saves first, and the higher generation stands. Two
// deploys that meet are a conflict, and so one's Applied never comes to stand
// beside the other's image.
func TestKeyholderMergesTheGenerationApart(t *testing.T) {
	at := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	deployed := Keyholder{Deployed: true, Image: "r/system/datasphered@sha256:" + strings.Repeat("0", 64), Replicas: 2, Scope: "apps", Generation: 3, RecordedAt: at}
	with := func(edit func(*Keyholder)) *Keyholder {
		k := deployed
		edit(&k)
		return &k
	}
	applied := with(func(k *Keyholder) { k.Applied = true })
	pushed := with(func(k *Keyholder) { k.Generation = 5 })
	other := with(func(k *Keyholder) {
		k.Image, k.RecordedAt = "r/system/datasphered@sha256:"+strings.Repeat("a", 64), at.Add(time.Minute)
	})
	for name, row := range map[string]struct {
		theirs, mine, want *Keyholder
	}{
		"keys pushed, then applied":        {pushed, applied, with(func(k *Keyholder) { k.Applied, k.Generation = true, 5 })},
		"applied, then keys pushed":        {applied, pushed, with(func(k *Keyholder) { k.Applied, k.Generation = true, 5 })},
		"two pushes, the lower one last":   {pushed, with(func(k *Keyholder) { k.Generation = 4 }), pushed},
		"two pushes, the higher one last":  {with(func(k *Keyholder) { k.Generation = 4 }), pushed, pushed},
		"nothing of mine":                  {pushed, &deployed, pushed},
		"applied, and another deploy came": {other, applied, nil},
		"deployed anew, and it is gone":    {nil, applied, nil},
	} {
		t.Run(name, func(t *testing.T) {
			d := testDir(t)
			if err := d.CreateInstance("prod"); err != nil {
				t.Fatal(err)
			}
			if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", Keyholder: &deployed}); err != nil {
				t.Fatal(err)
			}
			mine, err := d.LoadInstanceMetadata("prod")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
				m.Keyholder = row.theirs
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			mine.Keyholder = row.mine
			err = d.SaveInstanceMetadata("prod", mine)
			got, lerr := d.LoadInstanceMetadata("prod")
			if lerr != nil {
				t.Fatal(lerr)
			}
			if row.want == nil {
				if !errors.Is(err, ErrMetadataConflict) || !reflect.DeepEqual(got.Keyholder, row.theirs) {
					t.Errorf("the save says %v and leaves %+v; want a conflict and the other's", err, got.Keyholder)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got.Keyholder, row.want) {
				t.Errorf("the save says %v and leaves %+v; want %+v", err, got.Keyholder, row.want)
			}
		})
	}
}

// TestSystemImagesMergePerKey: two commands deploying different components at
// once each keep their own record, and only one key moved on both sides is a
// conflict, named by its key.
func TestSystemImagesMergePerKey(t *testing.T) {
	d := testDir(t)
	if err := d.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := d.CreateInstance("prod"); err != nil {
		t.Fatalf("create: %v", err)
	}
	old := SystemImage{Image: "r/system/fatline@sha256:" + strings.Repeat("0", 64), Origin: OriginEmbedded, Go: "go1.27.3", Farcast: "v1"}
	if err := d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", SystemImages: map[string]SystemImage{"fatline": old}}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// "kernel deploy" reads the record...
	kernel, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// ...while "redeploy" records a new FatLine.
	fatline := SystemImage{Image: "r/system/fatline@sha256:" + strings.Repeat("e", 64), Origin: OriginEmbedded, Go: "go1.27.4", Farcast: "v2"}
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.SystemImages["fatline"] = fatline
		return nil
	}); err != nil {
		t.Fatalf("redeploy's write: %v", err)
	}
	// kernel deploy writes back its stale copy with its own key added.
	technocore := SystemImage{Image: "r/system/technocore@sha256:" + strings.Repeat("e", 64), Origin: OriginEmbedded, Go: "go1.27.4", Farcast: "v2"}
	if kernel.SystemImages == nil {
		kernel.SystemImages = map[string]SystemImage{}
	}
	kernel.SystemImages["technocore"] = technocore
	if err := d.SaveInstanceMetadata("prod", kernel); err != nil {
		t.Fatalf("a write to another component conflicted: %v", err)
	}
	got, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.SystemImages["fatline"] != fatline {
		t.Errorf("redeploy's fatline record was lost: %+v", got.SystemImages["fatline"])
	}
	if got.SystemImages["technocore"] != technocore {
		t.Errorf("kernel deploy's technocore record was lost: %+v", got.SystemImages["technocore"])
	}

	// The same key moved differently on both sides is a real conflict.
	mine, err := d.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := d.UpdateInstanceMetadata("prod", func(m *InstanceMetadata) error {
		m.SystemImages["technocore"] = SystemImage{Image: "r/system/technocore@sha256:" + strings.Repeat("a", 64), Origin: OriginNamed}
		return nil
	}); err != nil {
		t.Fatalf("other writer: %v", err)
	}
	mine.SystemImages["technocore"] = SystemImage{Image: "r/system/technocore@sha256:" + strings.Repeat("b", 64), Origin: OriginOperator}
	err = d.SaveInstanceMetadata("prod", mine)
	if !errors.Is(err, ErrMetadataConflict) || !strings.Contains(err.Error(), "SystemImages[technocore]") {
		t.Fatalf("colliding save = %v, want ErrMetadataConflict naming SystemImages[technocore]", err)
	}
}
