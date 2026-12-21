package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The install walk of 2026-12-21 (J1): an instance named farcast-<x>
// installed and could not be released. planck names the instance's image
// registry farcast- and the instance's name, but keeps a name that already
// begins with farcast- whole, and reads the instance back from the registry
// by trimming farcast-, so release's ownership check expected a shorter name
// than the registry's label carried and refused the delete, stranding the
// registry and the bucket. No instance name begins with farcast- now, in
// config's copy of install's rule as in install's own (a cli test holds the
// two to agree), and every path config builds from a name refuses one.

// reservedNames are names that pass every clause of the rule but the
// reserved prefix: the shortest, one with a hyphen after it, and the
// longest.
var reservedNames = []string{"farcast-a", "farcast-atlas", "farcast-prod-1", "farcast-" + strings.Repeat("a", MaxInstanceName-len("farcast-"))}

// ValidateInstanceName refuses a name that begins with farcast-, in words
// that quote the name and say why; a name holding farcast as a whole, run
// on with no hyphen, or later than its start, it takes.
func TestValidateInstanceNameRefusesTheReservedPrefix(t *testing.T) {
	if ReservedInstancePrefix != "farcast-" {
		t.Fatalf("ReservedInstancePrefix = %q; the cluster's and the registry's prefix is farcast-", ReservedInstancePrefix)
	}
	for _, name := range reservedNames {
		want := fmt.Sprintf(`instance name %q must not begin with "farcast-": FarCast puts that prefix on the instance's cluster and image registry names itself`, name)
		if err := ValidateInstanceName(name); err == nil || err.Error() != want {
			t.Errorf("ValidateInstanceName(%q) = %v; want %q", name, err, want)
		}
	}
	for _, name := range []string{"atlas", "farcast", "farcastatlas", "farcast1", "my-farcast-atlas", strings.Repeat("a", MaxInstanceName)} {
		if err := ValidateInstanceName(name); err != nil {
			t.Errorf("ValidateInstanceName(%q) = %v; want it taken", name, err)
		}
	}
	// The earlier clauses come first: a name that breaks one of them is
	// refused in its words, not the prefix's.
	for name, want := range map[string]string{
		"farcast-":  "must not end with a hyphen",
		"farcast-A": "has an invalid character",
		"farcast-" + strings.Repeat("a", MaxInstanceName): "is too long",
	} {
		if err := ValidateInstanceName(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateInstanceName(%q) = %v; want it refused as %q", name, err, want)
		}
	}
}

// Every function of the pending store and every identity path refuses a
// name that begins with farcast- before it builds a path from it, as it
// refuses every name install refuses: an entry and an instance directory
// planted under that name, as an earlier farcast could have made them, are
// never read, changed or removed, and ListPending passes over the entry.
// So no key is made, moved or erased under such a name.
func TestPendingAndIdentityPathsRefuseTheReservedPrefix(t *testing.T) {
	d := pendingDir(t)
	for _, name := range reservedNames {
		for _, p := range []string{filepath.Join(d.PendingDir(), name, identitySubdir), filepath.Join(d.instanceDir(name), identitySubdir)} {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(d.PendingDir(), name, pendingFile), mustMarshal(t, validPending("atlas")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d.instanceDir(name), metadataFile), []byte("name: "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, string(d))
	reads := observeReads(t)
	for _, name := range reservedNames {
		p := validPending(name)
		calls := map[string]error{
			"CreatePending":          d.CreatePending(name, p),
			"SavePending":            d.SavePending(name, p),
			"RemovePending":          d.RemovePending(name),
			"PendingOnly":            d.PendingOnly(name),
			"SavePendingCredentials": d.SavePendingCredentials(name, &InstanceCredentials{Provider: "gke", ServiceAccountKey: "{}"}),
			"AdoptPending":           d.AdoptPending(name, &InstanceMetadata{Name: name, Status: InstanceProvisioning, Identity: validIdentity()}),
			"ResumeAdoption":         d.ResumeAdoption(name),
			"RemoveInstanceState":    d.RemoveInstanceState(name),
		}
		_, calls["LoadPending"] = d.LoadPending(name)
		_, calls["LoadPendingToRemove"] = d.LoadPendingToRemove(name)
		_, calls["PendingExists"] = d.PendingExists(name)
		_, calls["PendingCredentialsExist"] = d.PendingCredentialsExist(name)
		_, calls["PendingIdentityDir"] = d.PendingIdentityDir(name)
		_, calls["PendingIdentityDirToRemove"] = d.PendingIdentityDirToRemove(name)
		_, calls["InstanceIdentityDir"] = d.InstanceIdentityDir(name)
		_, calls["InstanceIdentityDirToRemove"] = d.InstanceIdentityDirToRemove(name)
		root, err := d.OpenPendingEntryToRemove(name)
		if root != nil {
			_ = root.Close()
		}
		calls["OpenPendingEntryToRemove"] = err
		want := fmt.Sprintf("instance name %q must not begin with", name)
		for call, err := range calls {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s(%q) = %v; want the name refused for its prefix", call, name, err)
			}
		}
	}
	if got := reads(); len(got) != 0 {
		t.Errorf("a refused name read %d files", len(got))
	}
	if after := tree(t, string(d)); !reflect.DeepEqual(before, after) {
		t.Error("a refused name changed the config dir")
	}
	if pending, err := d.ListPending(); err != nil || len(pending) != 0 {
		t.Errorf("ListPending = %v, %v; want the entries under the reserved prefix passed over", pending, err)
	}
	// ListInstances lists every directory, as it lists any name: the
	// commands that load a record refuse one under this prefix (cli's
	// checkRecordIdentity).
	if names, err := d.ListInstances(); err != nil || !slices.Equal(names, slices.Sorted(slices.Values(reservedNames))) {
		t.Errorf("ListInstances = %v, %v; want every instance directory", names, err)
	}
}
