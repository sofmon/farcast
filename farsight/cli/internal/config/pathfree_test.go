package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// absPathIn returns the first absolute path msg holds: a slash that begins
// msg, or follows a space, a colon, a quote, a parenthesis, a bracket, a
// comma or an equals sign, and is followed by a character other than a
// space. A name relative to the config directory, such as
// instances/prod/metadata.yaml, has a letter before each of its slashes.
func absPathIn(msg string) (string, bool) {
	for i := 0; i < len(msg); i++ {
		if msg[i] != '/' || (i > 0 && !strings.ContainsRune(" \t\n:\"'([,=", rune(msg[i-1]))) {
			continue
		}
		if i+1 < len(msg) && msg[i+1] != ' ' {
			end := strings.IndexAny(msg[i:], " :\"')]\n,")
			if end < 0 {
				return msg[i:], true
			}
			return msg[i : i+end], true
		}
	}
	return "", false
}

// assertPathFree holds err to what reaches farcast's output from config: it
// names rel, a file relative to the config directory, and neither the config
// directory's path, nor that path with its links resolved, nor the home
// directory, nor any absolute path. A *fs.PathError or an *os.LinkError in
// its chain names its files relative to the config directory too, so a
// caller that unwraps one prints no more than the error does. err matches
// each of is.
func assertPathFree(t *testing.T, d Dir, err error, rel string, is ...error) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	msg := err.Error()
	forbidden := []string{string(d)}
	if filepath.IsAbs(string(d)) {
		forbidden = append(forbidden, filepath.Dir(string(d)))
		if real, rerr := filepath.EvalSymlinks(filepath.Dir(string(d))); rerr == nil {
			forbidden = append(forbidden, real)
		}
	}
	if home, herr := os.UserHomeDir(); herr == nil && len(home) > 1 {
		forbidden = append(forbidden, home)
	}
	for _, f := range forbidden {
		if strings.Contains(msg, f) {
			t.Errorf("%q holds %q", msg, f)
		}
	}
	if p, ok := absPathIn(msg); ok {
		t.Errorf("%q holds the absolute path %q", msg, p)
	}
	if !strings.Contains(msg, rel) {
		t.Errorf("%q does not name %q", msg, rel)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		if filepath.IsAbs(pe.Path) || strings.Contains(pe.Path, string(d)) {
			t.Errorf("%q: its *fs.PathError names %q", msg, pe.Path)
		}
		if pe.Err == nil {
			t.Errorf("%q: its *fs.PathError holds no system error", msg)
		}
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		for _, p := range []string{le.Old, le.New} {
			if filepath.IsAbs(p) || strings.Contains(p, string(d)) {
				t.Errorf("%q: its *os.LinkError names %q", msg, p)
			}
		}
	}
	for _, want := range is {
		if !errors.Is(err, want) {
			t.Errorf("%q: not %v", msg, want)
		}
	}
}

// chmodFor sets path's mode until the test ends, then gives it 0700 back,
// so the temporary directory's removal can reach what is inside it.
func chmodFor(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// must fails the test on err.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// pathCase is one of config's errors that can reach farcast's output: the
// state it is made in, the call that gives it, the name it is to give the
// file, relative to the config directory, and what it matches.
type pathCase struct {
	name string
	// modes is a case that withholds a permission, which root is not
	// refused, so it is skipped for root.
	modes bool
	run   func(t *testing.T, d Dir) error
	rel   string
	is    []error
}

// inst is d with the instance prod, its directory and nothing in it.
func inst(t *testing.T, d Dir) string {
	t.Helper()
	must(t, d.CreateInstance("prod"))
	return d.InstancePath("prod")
}

// keyring is d with prod's keyring, holding data.
func keyring(t *testing.T, d Dir, data string) string {
	t.Helper()
	inst(t, d)
	must(t, d.CreateInstanceKeyring("prod", []byte(data)))
	return d.InstanceKeyringPath("prod")
}

func configPathCases() []pathCase {
	return []pathCase{
		// config.go
		{name: "Ensure, a config directory that cannot be made", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, filepath.Dir(string(d)), 0o500)
			return d.Ensure()
		}, rel: "config directory", is: []error{fs.ErrPermission}},
		{name: "CheckPerms, a widened config directory", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			chmodFor(t, string(d), 0o755)
			return d.CheckPerms()
		}, rel: "config directory"},
		{name: "CheckPerms, no config directory", run: func(t *testing.T, d Dir) error {
			return d.CheckPerms()
		}, rel: "config directory", is: []error{fs.ErrNotExist}},
		{name: "Load, config.yaml that cannot be read", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(filepath.Join(string(d), fileName), 0o700))
			_, err := Load(d)
			return err
		}, rel: "config.yaml"},
		{name: "Load, config.yaml that does not parse", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.WriteFile(filepath.Join(string(d), fileName), []byte("default_output: [\n"), 0o600))
			_, err := Load(d)
			return err
		}, rel: "config.yaml"},
		{name: "Save, config.yaml that cannot be written", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(filepath.Join(string(d), fileName), 0o700))
			return (&Config{}).Save(d)
		}, rel: "config.yaml"},

		// instance.go
		{name: "InstanceExists, instances/ that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			chmodFor(t, d.instancesDir(), 0)
			_, err := d.InstanceExists("prod")
			return err
		}, rel: "instances/prod", is: []error{fs.ErrPermission}},
		{name: "CreateInstance, instances/ that cannot be made", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.WriteFile(d.instancesDir(), nil, 0o600))
			return d.CreateInstance("prod")
		}, rel: "instances"},
		{name: "CreateInstance, a name that exists", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			return d.CreateInstance("prod")
		}, rel: "instances/prod"},
		{name: "CreateInstance, an instance that cannot be made", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			chmodFor(t, d.instancesDir(), 0o500)
			return d.CreateInstance("prod")
		}, rel: "instances/prod", is: []error{fs.ErrPermission}},
		{name: "RemoveInstance, a file that cannot be removed", modes: true, run: func(t *testing.T, d Dir) error {
			sub := filepath.Join(inst(t, d), "sub")
			must(t, os.Mkdir(sub, 0o700))
			must(t, os.WriteFile(filepath.Join(sub, "f"), nil, 0o600))
			chmodFor(t, sub, 0o500)
			return d.RemoveInstance("prod")
		}, rel: "instances/prod/sub", is: []error{fs.ErrPermission}},
		{name: "RemoveInstanceState with a file that cannot be removed", modes: true, run: func(t *testing.T, d Dir) error {
			sub := filepath.Join(inst(t, d), "sub")
			must(t, os.Mkdir(sub, 0o700))
			must(t, os.WriteFile(filepath.Join(sub, "f"), nil, 0o600))
			chmodFor(t, sub, 0o500)
			return d.RemoveInstanceState("prod")
		}, rel: "instances/prod/sub", is: []error{fs.ErrPermission}},
		{name: "RemoveInstanceState with a link in place of the instance", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			must(t, os.Symlink(t.TempDir(), d.InstancePath("prod")))
			return d.RemoveInstanceState("prod")
		}, rel: "instances/prod", is: []error{ErrUnsafePath}},
		{name: "InstanceIdentityDirToRemove with a link in place of identity", run: func(t *testing.T, d Dir) error {
			must(t, os.Symlink(t.TempDir(), filepath.Join(inst(t, d), identitySubdir)))
			_, err := d.InstanceIdentityDirToRemove("prod")
			return err
		}, rel: "instances/prod/identity", is: []error{ErrUnsafePath}},
		{name: "ListInstances, instances/ that cannot be listed", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.WriteFile(d.instancesDir(), nil, 0o600))
			_, err := d.ListInstances()
			return err
		}, rel: "instances"},
		{name: "SaveInstanceMetadata, a record this command never read", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			must(t, d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"}))
			return d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"})
		}, rel: "instances/prod/metadata.yaml", is: []error{ErrMetadataConflict}},
		{name: "SaveInstanceMetadata, a record that cannot be read", run: func(t *testing.T, d Dir) error {
			must(t, os.Mkdir(filepath.Join(inst(t, d), metadataFile), 0o700))
			return d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"})
		}, rel: "instances/prod/metadata.yaml"},
		{name: "SaveInstanceMetadata, a field both writers moved", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			must(t, d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod", Region: "us-central1"}))
			first, err := d.LoadInstanceMetadata("prod")
			must(t, err)
			second, err := d.LoadInstanceMetadata("prod")
			must(t, err)
			first.Region = "europe-west4"
			must(t, d.SaveInstanceMetadata("prod", first))
			second.Region = "asia-east1"
			return d.SaveInstanceMetadata("prod", second)
		}, rel: "instances/prod/metadata.yaml", is: []error{ErrMetadataConflict}},
		{name: "SaveInstanceMetadata, a record that cannot be written", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, inst(t, d), 0o500)
			return d.SaveInstanceMetadata("prod", &InstanceMetadata{Name: "prod"})
		}, rel: "instances/prod/metadata.yaml", is: []error{fs.ErrPermission}},
		{name: "LoadInstanceMetadata, no record", run: func(t *testing.T, d Dir) error {
			_, err := d.LoadInstanceMetadata("prod")
			return err
		}, rel: "instances/prod/metadata.yaml", is: []error{ErrNoInstanceRecord, fs.ErrNotExist}},
		{name: "LoadInstanceMetadata, a record that cannot be read", run: func(t *testing.T, d Dir) error {
			must(t, os.Mkdir(filepath.Join(inst(t, d), metadataFile), 0o700))
			_, err := d.LoadInstanceMetadata("prod")
			return err
		}, rel: "instances/prod/metadata.yaml"},
		{name: "LoadInstanceMetadata, a record that does not parse", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), metadataFile), []byte("name: [\n"), 0o600))
			_, err := d.LoadInstanceMetadata("prod")
			return err
		}, rel: "instances/prod/metadata.yaml"},
		{name: "LoadInstanceCredentials, no credentials", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadInstanceCredentials("prod")
			return err
		}, rel: "instances/prod/credentials.yaml", is: []error{fs.ErrNotExist}},
		{name: "LoadInstanceCredentials, credentials that do not parse", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), credentialsFile), []byte("service_account_key: [\n"), 0o600))
			_, err := d.LoadInstanceCredentials("prod")
			return err
		}, rel: "instances/prod/credentials.yaml"},
		{name: "LoadInstanceCredentials, a blank key", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), credentialsFile), []byte("provider: gke\n"), 0o600))
			_, err := d.LoadInstanceCredentials("prod")
			return err
		}, rel: "instances/prod/credentials.yaml", is: []error{ErrNoServiceAccountKey}},
		{name: "SaveInstanceCredentials, no instance", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			return d.SaveInstanceCredentials("prod", &InstanceCredentials{Provider: "gke", ServiceAccountKey: "{}"})
		}, rel: "instances/prod/credentials.yaml", is: []error{fs.ErrNotExist}},
		{name: "ListKeepers, keepers/ that cannot be listed", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.WriteFile(d.KeepersPath(), nil, 0o600))
			_, err := d.ListKeepers()
			return err
		}, rel: "keepers"},
		{name: "InstanceCredentialsExist, an instance that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, inst(t, d), 0)
			_, err := d.InstanceCredentialsExist("prod")
			return err
		}, rel: "instances/prod/credentials.yaml", is: []error{fs.ErrPermission}},
		{name: "InstanceKeyringExists, datasphere/ that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			ds := filepath.Join(inst(t, d), datasphereSubdir)
			must(t, os.Mkdir(ds, 0o700))
			chmodFor(t, ds, 0)
			_, err := d.InstanceKeyringExists("prod")
			return err
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "LoadInstanceKeyring, a widened keyring", run: func(t *testing.T, d Dir) error {
			chmodFor(t, keyring(t, d, "keys"), 0o644)
			_, err := d.LoadInstanceKeyring("prod")
			return err
		}, rel: "instances/prod/datasphere/keys.yaml"},
		{name: "LoadInstanceKeyring, no keyring", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadInstanceKeyring("prod")
			return err
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrNotExist}},
		{name: "LoadInstanceKeyring, a keyring that cannot be read", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, keyring(t, d, "keys"), 0o200)
			_, err := d.LoadInstanceKeyring("prod")
			return err
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "CreateInstanceKeyring, datasphere/ that cannot be made", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), datasphereSubdir), nil, 0o600))
			return d.CreateInstanceKeyring("prod", []byte("keys"))
		}, rel: "instances/prod/datasphere"},
		{name: "CreateInstanceKeyring, a lock that cannot be taken", modes: true, run: func(t *testing.T, d Dir) error {
			ds := filepath.Join(inst(t, d), datasphereSubdir)
			must(t, os.Mkdir(ds, 0o700))
			chmodFor(t, ds, 0o500)
			return d.CreateInstanceKeyring("prod", []byte("keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "CreateInstanceKeyring, a keyring that is there", run: func(t *testing.T, d Dir) error {
			keyring(t, d, "keys")
			return d.CreateInstanceKeyring("prod", []byte("other keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrExist}},
		{name: "CreateInstanceKeyring, a keyring that cannot be written", modes: true, run: func(t *testing.T, d Dir) error {
			ds := filepath.Join(inst(t, d), datasphereSubdir)
			must(t, os.Mkdir(ds, 0o700))
			must(t, os.WriteFile(filepath.Join(ds, keyringFile+".lock"), nil, 0o600))
			chmodFor(t, ds, 0o500)
			return d.CreateInstanceKeyring("prod", []byte("keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "SaveInstanceKeyring, datasphere/ that cannot be made", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), datasphereSubdir), nil, 0o600))
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere"},
		{name: "SaveInstanceKeyring, a lock that cannot be taken", modes: true, run: func(t *testing.T, d Dir) error {
			ds := filepath.Join(inst(t, d), datasphereSubdir)
			must(t, os.Mkdir(ds, 0o700))
			chmodFor(t, ds, 0o500)
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "SaveInstanceKeyring, no keyring to replace", run: func(t *testing.T, d Dir) error {
			must(t, os.Mkdir(filepath.Join(inst(t, d), datasphereSubdir), 0o700))
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrNotExist}},
		{name: "SaveInstanceKeyring, a keyring that is a link", run: func(t *testing.T, d Dir) error {
			path := keyring(t, d, "keys")
			must(t, os.Rename(path, path+".real"))
			must(t, os.Symlink(path+".real", path))
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml"},
		{name: "SaveInstanceKeyring, a keyring that cannot be read", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, keyring(t, d, "keys"), 0o200)
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "SaveInstanceKeyring, a keyring that changed", run: func(t *testing.T, d Dir) error {
			keyring(t, d, "keys")
			return d.SaveInstanceKeyring("prod", []byte("other keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{ErrKeyringChanged}},
		{name: "SaveInstanceKeyring, a keyring that cannot be written", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, filepath.Dir(keyring(t, d, "keys")), 0o500)
			return d.SaveInstanceKeyring("prod", []byte("keys"), []byte("new keys"))
		}, rel: "instances/prod/datasphere/keys.yaml", is: []error{fs.ErrPermission}},
		{name: "InstanceMTLSExists, fatline/ that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			fl := filepath.Join(inst(t, d), fatlineSubdir)
			must(t, os.Mkdir(fl, 0o700))
			chmodFor(t, fl, 0)
			_, err := d.InstanceMTLSExists("prod")
			return err
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrPermission}},
		{name: "InstanceCAKeyExists, fatline/ that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			fl := filepath.Join(inst(t, d), fatlineSubdir)
			must(t, os.Mkdir(fl, 0o700))
			chmodFor(t, fl, 0)
			_, err := d.InstanceCAKeyExists("prod")
			return err
		}, rel: "instances/prod/fatline/ca.key", is: []error{fs.ErrPermission}},
		{name: "SaveInstanceMTLS, fatline/ that cannot be made", run: func(t *testing.T, d Dir) error {
			must(t, os.WriteFile(filepath.Join(inst(t, d), fatlineSubdir), nil, 0o600))
			return d.SaveInstanceMTLS("prod", MTLSMaterial{})
		}, rel: "instances/prod/fatline"},
		{name: "SaveInstanceMTLS, a file that cannot be written", modes: true, run: func(t *testing.T, d Dir) error {
			fl := filepath.Join(inst(t, d), fatlineSubdir)
			must(t, os.Mkdir(fl, 0o700))
			chmodFor(t, fl, 0o500)
			return d.SaveInstanceMTLS("prod", MTLSMaterial{})
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrPermission}},
		{name: "LoadInstanceCACert, no CA certificate", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadInstanceCACert("prod")
			return err
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrNotExist}},
		{name: "LoadOperatorLeaf, no leaf", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadOperatorLeaf("prod")
			return err
		}, rel: "instances/prod/fatline/client.crt", is: []error{fs.ErrNotExist}},
		{name: "LoadDialIdentity, no material", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadDialIdentity("prod")
			return err
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrNotExist}},
		{name: "LoadInstanceMTLS, no material", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadInstanceMTLS("prod")
			return err
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrNotExist}},
		{name: "CheckInstanceMTLS, no material", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			return d.CheckInstanceMTLS("prod")
		}, rel: "instances/prod/fatline/ca.crt", is: []error{fs.ErrNotExist}},
		{name: "CheckInstanceMTLS, a directory in a file's place", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			must(t, d.SaveInstanceMTLS("prod", MTLSMaterial{}))
			key := filepath.Join(d.fatlineDir("prod"), clientKeyFile)
			must(t, os.Remove(key))
			must(t, os.Mkdir(key, 0o700))
			return d.CheckInstanceMTLS("prod")
		}, rel: "instances/prod/fatline/client.key", is: []error{errNotAFile}},

		// reader.go
		{name: "PromoteNextReaderKey, no next key", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			return d.PromoteNextReaderKey("prod")
		}, rel: "instances/prod/reader.key.next", is: []error{fs.ErrNotExist}},
		{name: "PromoteNextReaderKey, a rename that fails", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			must(t, d.SaveNextReaderKey("prod", []byte("key"), []byte("cert")))
			key := filepath.Join(d.InstancePath("prod"), readerKeyFile)
			must(t, os.Mkdir(key, 0o700))
			must(t, os.WriteFile(filepath.Join(key, "f"), nil, 0o600))
			return d.PromoteNextReaderKey("prod")
		}, rel: "instances/prod/reader.key"},
		{name: "LoadReaderKey, no key", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadReaderKey("prod")
			return err
		}, rel: "instances/prod/reader.key", is: []error{fs.ErrNotExist}},
		{name: "LoadReaderCert, no certificate", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadReaderCert("prod")
			return err
		}, rel: "instances/prod/reader.crt", is: []error{fs.ErrNotExist}},
		{name: "LoadNextReaderKey, no next key", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadNextReaderKey("prod")
			return err
		}, rel: "instances/prod/reader.key.next", is: []error{fs.ErrNotExist}},
		{name: "LoadNextReaderCert, no next certificate", run: func(t *testing.T, d Dir) error {
			inst(t, d)
			_, err := d.LoadNextReaderCert("prod")
			return err
		}, rel: "instances/prod/reader.crt.next", is: []error{fs.ErrNotExist}},
		{name: "ReaderKeyExists, an instance that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, inst(t, d), 0)
			_, err := d.ReaderKeyExists("prod")
			return err
		}, rel: "instances/prod/reader.key", is: []error{fs.ErrPermission}},
		{name: "NextReaderKeyExists, an instance that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			chmodFor(t, inst(t, d), 0)
			_, err := d.NextReaderKeyExists("prod")
			return err
		}, rel: "instances/prod/reader.key.next", is: []error{fs.ErrPermission}},
		{name: "SaveReaderKey, no instance", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			return d.SaveReaderKey("prod", []byte("key"), []byte("cert"))
		}, rel: "instances/prod/reader.key", is: []error{fs.ErrNotExist}},
		{name: "SaveClusterCA, no instance", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			return d.SaveClusterCA("prod", []byte("pem"))
		}, rel: "instances/prod/cluster-ca.crt", is: []error{fs.ErrNotExist}},
		{name: "LoadClusterCA, a CA that cannot be read", run: func(t *testing.T, d Dir) error {
			must(t, os.Mkdir(filepath.Join(inst(t, d), clusterCAFile), 0o700))
			_, _, err := d.LoadClusterCA("prod")
			return err
		}, rel: "instances/prod/cluster-ca.crt"},

		// pending.go
		{name: "PendingExists, pending/ that is a link", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			elsewhere := filepath.Join(filepath.Dir(string(d)), "elsewhere")
			must(t, os.Mkdir(elsewhere, 0o700))
			must(t, os.Symlink(elsewhere, d.PendingDir()))
			_, err := d.PendingExists("prod")
			return err
		}, rel: "pending", is: []error{ErrUnsafePath}},
		{name: "PendingExists, pending/ that is a file", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.WriteFile(d.PendingDir(), nil, 0o600))
			_, err := d.PendingExists("prod")
			return err
		}, rel: "pending", is: []error{ErrUnsafePath}},
		{name: "PendingExists, a widened pending/", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			chmodFor(t, d.PendingDir(), 0o755)
			_, err := d.PendingExists("prod")
			return err
		}, rel: "pending", is: []error{ErrUnsafePath}},
		{name: "PendingExists, a config directory that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			chmodFor(t, string(d), 0)
			_, err := d.PendingExists("prod")
			return err
		}, rel: "pending", is: []error{fs.ErrPermission}},
		{name: "InstanceIdentityDir, identity/ that is a link", run: func(t *testing.T, d Dir) error {
			elsewhere := filepath.Join(filepath.Dir(string(d)), "elsewhere")
			must(t, os.Mkdir(elsewhere, 0o700))
			must(t, os.Symlink(elsewhere, filepath.Join(inst(t, d), identitySubdir)))
			_, err := d.InstanceIdentityDir("prod")
			return err
		}, rel: "instances/prod/identity", is: []error{ErrUnsafePath}},
		{name: "LoadPending, pending.yaml that is a link", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			path := filepath.Join(d.pendingEntry("prod"), pendingFile)
			must(t, os.Rename(path, path+".real"))
			must(t, os.Symlink(path+".real", path))
			_, err := d.LoadPending("prod")
			return err
		}, rel: "pending/prod/pending.yaml", is: []error{ErrUnsafePath}},
		{name: "LoadPending, an entry that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			chmodFor(t, d.pendingEntry("prod"), 0)
			_, err := d.LoadPending("prod")
			return err
		}, rel: "pending/prod/pending.yaml", is: []error{fs.ErrPermission}},
		{name: "LoadPending, pending.yaml that cannot be read", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			chmodFor(t, filepath.Join(d.pendingEntry("prod"), pendingFile), 0o200)
			_, err := d.LoadPending("prod")
			return err
		}, rel: "pending/prod/pending.yaml", is: []error{fs.ErrPermission}},
		{name: "LoadPending, pending.yaml that does not parse", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.WriteFile(filepath.Join(d.pendingEntry("prod"), pendingFile), []byte("kind: [\n"), 0o600))
			_, err := d.LoadPending("prod")
			return err
		}, rel: "pending/prod/pending.yaml"},
		{name: "LoadPending, a record naming another instance", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.WriteFile(filepath.Join(d.pendingEntry("prod"), pendingFile), mustMarshal(t, validPending("other")), 0o600))
			_, err := d.LoadPending("prod")
			return err
		}, rel: "pending/prod/pending.yaml", is: []error{ErrPendingRecord}},
		{name: "CreatePending, instances/ that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			chmodFor(t, d.instancesDir(), 0)
			return d.CreatePending("prod", validPending("prod"))
		}, rel: "instances/prod", is: []error{fs.ErrPermission}},
		{name: "CreatePending, pending/ that cannot be made", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			chmodFor(t, string(d), 0o500)
			return d.CreatePending("prod", validPending("prod"))
		}, rel: "pending", is: []error{fs.ErrPermission}},
		{name: "CreatePending, an entry that cannot be made", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			chmodFor(t, d.PendingDir(), 0o500)
			return d.CreatePending("prod", validPending("prod"))
		}, rel: "pending/prod", is: []error{fs.ErrPermission}},
		{name: "ListPending, pending/ that cannot be listed", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			chmodFor(t, d.PendingDir(), 0o300)
			_, err := d.ListPending()
			return err
		}, rel: "pending", is: []error{fs.ErrPermission}},
		{name: "ListPending, an entry that is a link", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, os.Mkdir(d.PendingDir(), 0o700))
			elsewhere := filepath.Join(filepath.Dir(string(d)), "elsewhere")
			must(t, os.Mkdir(elsewhere, 0o700))
			must(t, os.Symlink(elsewhere, d.pendingEntry("prod")))
			_, err := d.ListPending()
			return err
		}, rel: "pending/prod", is: []error{ErrUnsafePath}},
		{name: "PendingOnly, an instance that cannot be searched", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			chmodFor(t, d.instancesDir(), 0)
			return d.PendingOnly("prod")
		}, rel: "instances/prod/metadata.yaml", is: []error{fs.ErrPermission}},
		{name: "RemovePending, an entry that cannot be removed", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			id := filepath.Join(d.pendingEntry("prod"), identitySubdir)
			must(t, os.Mkdir(id, 0o700))
			must(t, os.WriteFile(filepath.Join(id, "key"), nil, 0o600))
			chmodFor(t, id, 0o500)
			return d.RemovePending("prod")
		}, rel: "pending/prod/identity", is: []error{fs.ErrPermission}},
		{name: "RemovePending, an instance that cannot be checked", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.Mkdir(d.instancesDir(), 0o700))
			chmodFor(t, d.instancesDir(), 0)
			return d.RemovePending("prod")
		}, rel: "instances/prod", is: []error{fs.ErrPermission}},
		{name: "RemovePending, an instance that cannot be listed", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.MkdirAll(d.instanceDir("prod"), 0o700))
			chmodFor(t, d.instanceDir("prod"), 0o300)
			return d.RemovePending("prod")
		}, rel: "instances/prod", is: []error{fs.ErrPermission}},
		{name: "RemovePending, an unfinished record that cannot be removed", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			must(t, d.CreatePending("prod", validPending("prod")))
			must(t, os.MkdirAll(d.instanceDir("prod"), 0o700))
			must(t, os.WriteFile(filepath.Join(d.instanceDir("prod"), recordTempPrefix+"1"), nil, 0o600))
			chmodFor(t, d.instanceDir("prod"), 0o500)
			return d.RemovePending("prod")
		}, rel: "instances/prod/" + recordTempPrefix + "1", is: []error{fs.ErrPermission}},
		{name: "AdoptPending, an instance directory holding something", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			verifiedEntry(t, d, "atlas")
			must(t, d.CreateInstance("atlas"))
			must(t, os.WriteFile(filepath.Join(d.instanceDir("atlas"), "other"), nil, 0o600))
			return d.AdoptPending("atlas", adoptMeta("atlas"))
		}, rel: "instances/atlas", is: []error{ErrInstanceRecorded}},
		{name: "ResumeAdoption, an identity/ in both", run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			verifiedEntry(t, d, "atlas")
			resume := stopBefore(t, adoptIdentity)
			if err := d.AdoptPending("atlas", adoptMeta("atlas")); !errors.Is(err, errInjected) {
				t.Fatalf("AdoptPending = %v, want the injected stop", err)
			}
			resume()
			must(t, os.Mkdir(filepath.Join(d.instanceDir("atlas"), identitySubdir), 0o700))
			return d.ResumeAdoption("atlas")
		}, rel: "instances/atlas/identity"},
		{name: "ResumeAdoption, keys that cannot be moved", modes: true, run: func(t *testing.T, d Dir) error {
			must(t, d.Ensure())
			verifiedEntry(t, d, "atlas")
			resume := stopBefore(t, adoptIdentity)
			if err := d.AdoptPending("atlas", adoptMeta("atlas")); !errors.Is(err, errInjected) {
				t.Fatalf("AdoptPending = %v, want the injected stop", err)
			}
			resume()
			chmodFor(t, d.instanceDir("atlas"), 0o500)
			return d.ResumeAdoption("atlas")
		}, rel: "instances/atlas/identity", is: []error{fs.ErrPermission}},
	}
}

// Every config error that can reach farcast's output names its file relative
// to the config directory, with the system's error alone: never the config
// directory's path, which lies under the operator's home directory, nor any
// other absolute path (the ADR 0024 M3b.8 sweep, the design's §20, V6).
// Each keeps its kind: what it matched by errors.Is before, it still
// matches.
func TestConfigErrorsNameNoAbsolutePath(t *testing.T) {
	root := os.Geteuid() == 0
	for _, c := range configPathCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.modes && root {
				t.Skip("root is refused no permission")
			}
			d := testDir(t)
			assertPathFree(t, d, c.run(t, d), c.rel, c.is...)
		})
	}
}

// A config directory given as a relative path (--config ./cfg) is held to
// the same: its errors name the file relative to it, not to the working
// directory.
func TestConfigErrorsNameNoPathOfARelativeConfigDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	d := Dir("cfg")
	_, err := d.LoadInstanceMetadata("prod")
	assertPathFree(t, d, err, "instances/prod/metadata.yaml", ErrNoInstanceRecord, fs.ErrNotExist)
	if strings.Contains(err.Error(), "cfg/") {
		t.Errorf("%q names the config directory", err)
	}
}

// absPathIn finds what it is for, and passes a name relative to the config
// directory.
func TestAbsPathIn(t *testing.T) {
	for msg, want := range map[string]bool{
		"read /Users/op/Library/farcast/config.yaml: denied":     true,
		"open instances/prod/metadata.yaml: no such file":        false,
		"keyring \"/tmp/x\" is mode 0644":                        true,
		"/var/folders/x/cfg is a symbolic link":                  true,
		"the config directory is too permissive (0755)":          false,
		"rename pending/atlas/identity instances/atlas/identity": false,
		"lstat (/private/var/x): denied":                         true,
	} {
		if _, got := absPathIn(msg); got != want {
			t.Errorf("absPathIn(%q) = %v, want %v", msg, got, want)
		}
	}
}
