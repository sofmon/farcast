package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 0024 M3b.4: given no --credentials, the harness, and the in-cluster
// datasphered, open the provider as Ambient, their environment's identity,
// which the provider refuses to reach unless told to. Given a key file, they
// open it as the key; a blank key file is refused rather than taken as none.
func TestOpenProviderRunsAsItsEnvironmentOnlyWithoutAKey(t *testing.T) {
	var errw strings.Builder
	if p, code := openProvider(options{provider: "gcs", project: "proj", location: "europe-west1"}, &errw); code != 0 || p == nil {
		t.Fatalf("without a key: code %d, %q; want a provider", code, errw.String())
	}

	key := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(key, []byte(`{"type":"service_account"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, code := openProvider(options{provider: "gcs", project: "proj", creds: key}, &errw); code != 0 || p == nil {
		t.Fatalf("with a key: code %d, %q; want a provider", code, errw.String())
	}

	blank := filepath.Join(t.TempDir(), "blank.json")
	if err := os.WriteFile(blank, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	errw.Reset()
	if p, code := openProvider(options{provider: "gcs", project: "proj", creds: blank}, &errw); code == 0 || p != nil {
		t.Fatalf("with a blank key: a provider; want a refusal")
	}
	if !strings.Contains(errw.String(), "blank") {
		t.Errorf("the refusal of a blank key says %q, want it to say the key is blank", errw.String())
	}
}
