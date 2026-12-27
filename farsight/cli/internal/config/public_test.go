package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPublicAddressesAreKept(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 12, n, 9, 0, 0, 0, time.UTC) }
	of := func(p *Public, name string) PublicAddress {
		t.Helper()
		a, ok := p.Of(name)
		if !ok {
			t.Fatalf("the address %s is not known", name)
		}
		return a
	}
	p := &Public{}
	if _, shown := p.LastShown(); shown {
		t.Error("an address was shown before any was")
	}
	p.Learn("known", "192.0.2.1") // from the route record alone, never shown here
	if _, shown := p.LastShown(); shown {
		t.Error("an address that this machine never showed counts as shown")
	}

	p.Show("first", day(1))
	p.Show("second", day(2))
	if last, ok := p.LastShown(); !ok || last.Name != "second" {
		t.Errorf("the last one shown is %+v", last)
	}
	p.Show("first", day(3))
	if last, _ := p.LastShown(); last.Name != "first" || len(p.Addresses) != 3 {
		t.Errorf("shown again, the last one is %+v of %+v", last, p.Addresses)
	}

	// A number from a line stays until it is used. What the route record says
	// is older than what the block printed.
	p.TakeLine("first", "192.0.2.2")
	p.Learn("first", "192.0.2.3")
	if a := of(p, "first"); a.Address != "192.0.2.2" || !a.Line {
		t.Errorf("the line's number was replaced: %+v", a)
	}
	p.TakeLine("first", "192.0.2.4")
	if a := of(p, "first"); a.Address != "192.0.2.4" || !a.Line {
		t.Errorf("a newer line was not taken: %+v", a)
	}
	p.ForgetLine("first")
	if a := of(p, "first"); a.Address != "192.0.2.4" || a.Line {
		t.Errorf("the used line is %+v, want its number and no line", a)
	}
	p.Learn("first", "192.0.2.5")
	if a := of(p, "first"); a.Address != "192.0.2.5" || a.Line {
		t.Errorf("the record's number was not taken after the line was used: %+v", a)
	}
	p.ForgetLine("nobody")
	if len(p.Addresses) != 3 {
		t.Errorf("forgetting a line made an address: %+v", p.Addresses)
	}

	// An instance that never published has none of it.
	var none *Public
	if _, ok := none.Of("first"); ok {
		t.Error("an address of nothing")
	}
	if _, ok := none.LastShown(); ok {
		t.Error("an address shown for nothing")
	}
}

func TestPublicIsInTheRecord(t *testing.T) {
	d := testDir(t)
	want := &Public{Account: "https://acme.example/account/1", Addresses: []PublicAddress{
		{Name: "n1", ShownAt: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC), Address: "192.0.2.1", Line: true}, {Name: "n2", Address: "192.0.2.2"},
	}}
	if err := d.CreateInstance("atlas"); err != nil {
		t.Fatal(err)
	}
	meta := &InstanceMetadata{Name: "atlas", Public: want}
	if err := d.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal(err)
	}
	got, err := d.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal(err)
	}
	if got.Public == nil || got.Public.Account != want.Account || !slices.Equal(got.Public.Addresses, want.Addresses) {
		t.Errorf("the record came back as %+v, want %+v", got.Public, want)
	}
	raw, err := os.ReadFile(filepath.Join(d.InstancePath("atlas"), metadataFile))
	if err != nil {
		t.Fatal(err)
	}
	// The second one was never shown, and says no such day.
	if n := strings.Count(string(raw), "shown_at"); n != 1 {
		t.Errorf("the record names %d days, want 1:\n%s", n, raw)
	}
}

func TestPublicKeyFiles(t *testing.T) {
	d := testDir(t)
	if err := d.CreateInstance("atlas"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(d.InstancePath("atlas"), publicSubdir)
	google := NewPublicKeyFile("google")
	if files, err := d.PublicKeys("atlas"); err != nil || len(files) != 0 {
		t.Fatalf("PublicKeys before the first = %v, %v", files, err)
	}
	if _, found, err := d.LoadPublicKey("atlas", PublicKeyFile); err != nil || found {
		t.Fatalf("LoadPublicKey before the first = %v, %v", found, err)
	}
	if _, err := os.Lstat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("reading made the folder: %v", err)
	}

	for file, data := range map[string]string{google: "NEW", NewPublicKeyFile("google-staging"): "TEST", PublicKeyFile: "OLD"} {
		if err := d.SavePublicKey("atlas", file, []byte(data)); err != nil {
			t.Fatal(err)
		}
		assertPerm(t, filepath.Join(folder, file), 0o600)
	}
	assertPerm(t, folder, 0o700)
	want := []string{PublicKeyFile, google, NewPublicKeyFile("google-staging")}
	if files, err := d.PublicKeys("atlas"); err != nil || !slices.Equal(files, want) {
		t.Errorf("PublicKeys = %v, %v, want %v", files, err, want)
	}

	// The new account's key gets the lasting name when the one before has another.
	if err := d.KeepPublicKey("atlas", google); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a key took the place of another one: %v", err)
	}
	for _, want := range []string{"account.old.1.key", "account.old.2.key"} {
		if now, err := d.RetirePublicKey("atlas", PublicKeyFile); err != nil || now != want {
			t.Fatalf("the replaced key went to %q, %v, want %q", now, err, want)
		}
		if data, _, err := d.LoadPublicKey("atlas", want); err != nil || string(data) != "OLD" {
			t.Errorf("%s holds %q, %v", want, data, err)
		}
		if err := d.SavePublicKey("atlas", PublicKeyFile, []byte("OLD")); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{PublicKeyFile, "account.old.1.key", "account.old.2.key"} {
		if err := d.DropPublicKey("atlas", file); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.RetirePublicKey("atlas", PublicKeyFile); err == nil {
		t.Error("a key that is not there was replaced")
	}
	if err := d.KeepPublicKey("atlas", google); err != nil {
		t.Fatal(err)
	}
	if data, found, err := d.LoadPublicKey("atlas", PublicKeyFile); err != nil || !found || string(data) != "NEW" {
		t.Errorf("the kept key is %q, %v, %v", data, found, err)
	}
	if _, found, err := d.LoadPublicKey("atlas", google); err != nil || found {
		t.Errorf("the key is still under its first name: %v, %v", found, err)
	}
	if err := d.KeepPublicKey("atlas", google); err == nil {
		t.Error("a key that is not there was kept")
	}

	// A new key never takes the place of another one.
	if err := d.CreatePublicKey("atlas", google, []byte("FIRST")); err != nil {
		t.Fatal(err)
	}
	assertPerm(t, filepath.Join(folder, google), 0o600)
	if err := d.CreatePublicKey("atlas", google, []byte("SECOND")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second new key: %v", err)
	}
	if data, _, err := d.LoadPublicKey("atlas", google); err != nil || string(data) != "FIRST" {
		t.Errorf("after the second new key the file holds %q, %v", data, err)
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 3 {
		t.Errorf("the folder holds %v, %v", entries, err)
	}

	// Dropping one leaves the others, and what is not there is no error.
	for range 2 {
		if err := d.DropPublicKey("atlas", google); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := d.PublicKeys("atlas"); err != nil || !slices.Equal(files, []string{PublicKeyFile, NewPublicKeyFile("google-staging")}) {
		t.Errorf("after dropping one: %v, %v", files, err)
	}
	if err := d.DropPublicKey("atlas", "../metadata.yaml"); err == nil {
		t.Error("a file that is no key was dropped")
	}

	if err := d.SavePublicKey("atlas", google, nil); err == nil {
		t.Error("a file with no key in it was written")
	}
	if err := d.SavePublicKey("nowhere", google, []byte("K")); err == nil {
		t.Error("a key was written for an instance that is not here")
	}
	for _, bad := range []string{"", "account", "../metadata.yaml", "account.new..key", "account.new.Google.key", "account.new.google.key.old", "account.new.google-.key", "account.key\n"} {
		if err := d.SavePublicKey("atlas", bad, []byte("K")); err == nil {
			t.Errorf("a key was written to %q", bad)
		}
		if _, _, err := d.LoadPublicKey("atlas", bad); err == nil {
			t.Errorf("a key was read from %q", bad)
		}
		if _, waits := AuthorityOfNewKey(bad); waits {
			t.Errorf("%q names an authority", bad)
		}
	}
	if of, waits := AuthorityOfNewKey(NewPublicKeyFile("google-staging")); !waits || of != "google-staging" {
		t.Errorf("AuthorityOfNewKey = %q, %v", of, waits)
	}
	if _, waits := AuthorityOfNewKey(PublicKeyFile); waits {
		t.Error("the recorded account's key counts as one that waits")
	}
}

// A key that others could have read, or that leads somewhere else, is not used.
func TestPublicKeyFilesAreRefusedWhenOthersReachThem(t *testing.T) {
	for name, spoil := range map[string]func(folder, file string) error{
		"a file that others can read":  func(_, file string) error { return os.Chmod(file, 0o640) },
		"a folder that others can use": func(folder, _ string) error { return os.Chmod(folder, 0o750) },
		"a file that is a link": func(folder, file string) error {
			return errors.Join(os.Rename(file, folder+"-key"), os.Symlink(folder+"-key", file))
		},
		"a folder that is a link": func(folder, _ string) error {
			return errors.Join(os.Rename(folder, folder+"-moved"), os.Symlink(folder+"-moved", folder))
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := testDir(t)
			if err := d.CreateInstance("atlas"); err != nil {
				t.Fatal(err)
			}
			if err := d.SavePublicKey("atlas", PublicKeyFile, []byte("K")); err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(d.InstancePath("atlas"), publicSubdir)
			if err := spoil(folder, filepath.Join(folder, PublicKeyFile)); err != nil {
				t.Fatal(err)
			}
			data, found, err := d.LoadPublicKey("atlas", PublicKeyFile)
			if !errors.Is(err, ErrUnsafePath) || found || data != nil {
				t.Errorf("LoadPublicKey = %q, %v, %v, want ErrUnsafePath", data, found, err)
			}
			if err != nil && strings.Contains(err.Error(), d.Path()) {
				t.Errorf("the refusal names a path of this machine: %v", err)
			}
		})
	}
}
