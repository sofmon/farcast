package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// Vectors made by running the commands themselves, against a config directory
// written for the test: 'instances', 'version', and the whole-command error
// envelope 'world' prints for an instance this machine does not hold. Every
// path in them is relative, so they are the same bytes on every machine.

func vectorConfigDir(t *testing.T) config.Dir {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "farcast"))
	if err := dir.Ensure(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeRecord writes an instance's metadata.yaml and nothing else. A record
// that names no routes is given the fallbacks (withFallbackRoutes).
func writeRecord(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
	t.Helper()
	withFallbackRoutes(meta)
	if err := dir.CreateInstance(meta.Name); err != nil {
		t.Fatal(err)
	}
	if err := dir.SaveInstanceMetadata(meta.Name, meta); err != nil {
		t.Fatal(err)
	}
}

func instancesVectorCommand() *instancesCommand {
	return &instancesCommand{
		now:   func() time.Time { return vectorNow.Add(123456789) },
		stamp: func() buildStamp { return vectorStamp },
	}
}

func runInstancesJSON(t *testing.T, dir config.Dir) []byte {
	t.Helper()
	env, out := testEnv(dir, output.ModeJSON)
	if err := instancesVectorCommand().Run(context.Background(), env, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestInstancesVectors(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		checkVector(t, "instances", "empty", runInstancesJSON(t, vectorConfigDir(t)))
	})
	t.Run("unreadable", func(t *testing.T) {
		dir := vectorConfigDir(t)
		meta := vectorMeta()
		meta.Keepers = append(meta.Keepers, config.Keeper{Device: "old-laptop", Revoked: true})
		writeRecord(t, dir, meta)
		// atlas's reader is granted, so its key is on this machine; instances
		// tells that by the file's presence, and never reads it.
		if err := dir.SaveReaderKey(meta.Name, []byte("not read"), []byte("not read")); err != nil {
			t.Fatal(err)
		}
		plain := &config.InstanceMetadata{Name: "lab", Provider: "gke", Project: "proj-lab", Region: "us-central1",
			Cluster: "farcast-lab", Status: config.InstanceProvisioning,
			CostLimit: config.CostLimit{Amount: 12.5, Currency: "USD", Period: "monthly"},
			Identity:  fallbackIdentity()}
		writeRecord(t, dir, plain)
		if err := dir.CreateInstance("broken"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir.InstancePath("broken"), "metadata.yaml"), []byte("name: [broken\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := dir.CreateInstance("empty"); err != nil { // a directory with no record in it
			t.Fatal(err)
		}
		got := runInstancesJSON(t, dir)
		if bytes.Contains(got, []byte(dir.Path())) {
			t.Fatalf("the listing names the config directory's absolute path:\n%s", got)
		}
		for _, secret := range []string{"proj-atlas", "proj-lab", "farcast-atlas", "203.0.113.7", "gke.goog", meta.Reader.Email, meta.Reader.KeyID} {
			if bytes.Contains(got, []byte(secret)) {
				t.Errorf("the listing carries %q:\n%s", secret, got)
			}
		}
		checkVector(t, "instances", "unreadable", got)
	})
	// ADR 0024 M3b.12, V1: one instance, then the pending installs and
	// device adds, a fresh one, a stale one, a device add, one whose
	// pending.yaml does not parse and one with no pending.yaml, by name, the
	// last two of different kinds. No pending entry's project or drawn ID is
	// carried. Another farcast is at work on comet, and on finch, which
	// cannot be read.
	t.Run("pending", func(t *testing.T) {
		dir := instancesPendingVectorDir(t)
		beingWorkedOn(t, dir, "comet")
		beingWorkedOn(t, dir, "finch")
		got := runInstancesJSON(t, dir)
		instancesLeakCheck(t, dir, got, vecCertSecrets(t))
		checkVector(t, "instances", "pending", got)
	})
	// V2: two records on the certificate route, one holding both roles and
	// its writer's anchor 30 days from its end, one holding the reader
	// alone; no pending entry. The identity store is told by stats. Another
	// farcast is at work on beacon.
	t.Run("certificate", func(t *testing.T) {
		dir, log, roleIDs := instancesCertificateVectorDir(t)
		beingWorkedOn(t, dir, "beacon")
		got := runInstancesJSON(t, dir)
		secrets := roleIDs
		for _, name := range []string{"atlas", "beacon"} {
			meta, err := dir.LoadInstanceMetadata(name)
			if err != nil {
				t.Fatal(err)
			}
			secrets = append(secrets, identitySecrets(meta)...)
		}
		instancesLeakCheck(t, dir, got, secrets)
		want := append(certificateStateCalls(true), certificateStateCalls(false)...)
		if calls := log.Calls(); !slices.Equal(calls, want) {
			t.Errorf("the identity store saw %+v; want %+v", calls, want)
		}
		checkVector(t, "instances", "certificate", got)
	})
	// What is left of installs and releases that stopped, and whether a cluster
	// may have been asked for: of a release whose cluster's delete failed,
	// beside an entry that was never recorded, it may; of a hand-off that
	// stopped, and of one whose release has only this machine left to do, none
	// was. The status alone tells none of it.
	t.Run("handoff", func(t *testing.T) {
		dir, secrets := instancesHandOffVectorDir(t)
		got := runInstancesJSON(t, dir)
		instancesLeakCheck(t, dir, got, secrets)
		checkVector(t, "instances", "handoff", got)
	})
}

// beingWorkedOn is dir with another farcast at work on name, until the test ends.
func beingWorkedOn(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	letGo, err := dir.LockRun(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(letGo)
}

// instancesLeakCheck fails t if the listing got carries the config
// directory's path, any of the fallback vectors' values, or any of extra.
func instancesLeakCheck(t *testing.T, dir config.Dir, got []byte, extra []string) {
	t.Helper()
	if bytes.Contains(got, []byte(dir.Path())) {
		t.Fatalf("the listing names the config directory's absolute path:\n%s", got)
	}
	meta := vectorMeta()
	for _, secret := range append([]string{"proj-atlas", "proj-lab", "farcast-atlas", "203.0.113.7", "gke.goog",
		meta.Reader.Email, meta.Reader.KeyID, strconv.FormatInt(fixtureProjectNumber, 10)}, extra...) {
		if secret != "" && bytes.Contains(got, []byte(secret)) {
			t.Errorf("the listing carries %q", printable(secret))
		}
	}
}

// identitySecrets are meta's identity values and the emails of its three
// accounts: what no listing or document may carry.
func identitySecrets(meta *config.InstanceMetadata) []string {
	var out []string
	for _, v := range identityValues(meta) {
		out = append(out, v[0])
	}
	if id := meta.Identity; id != nil {
		out = append(out, id.ProjectNumber)
		for _, acc := range []string{id.ReaderAccount, id.WriterAccount, id.NodeAccount} {
			if email, err := config.ServiceAccountEmail(acc, meta.Project); err == nil {
				out = append(out, email)
			}
		}
	}
	if meta.Reader != nil {
		out = append(out, meta.Reader.Email)
	}
	return out
}

func TestVersionVector(t *testing.T) {
	env, out := testEnv(config.Dir(t.TempDir()), output.ModeJSON)
	c := versionCommand{info: func() buildinfo.Info {
		return buildinfo.Info{Version: vectorStamp.Version, Commit: vectorStamp.Commit, Date: "2026-11-12T09:00:00Z"}
	}}
	if err := c.Run(context.Background(), env, nil); err != nil {
		t.Fatal(err)
	}
	// The app decodes {version, commit} and nothing else from 'farcast
	// version': the Go version, the OS and the architecture change with the
	// build, so the vector is those two fields as the command printed them.
	var full map[string]any
	if err := json.Unmarshal(out.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if full["version"] != vectorStamp.Version || full["commit"] != vectorStamp.Commit {
		t.Fatalf("version printed %s", out.Bytes())
	}
	checkVector(t, "version", "version", vectorBytes(t, versionStamp{Version: full["version"].(string), Commit: full["commit"].(string)}))
}

// versionStamp is the slice of 'farcast version' the app reads.
type versionStamp struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func (versionStamp) Human(w io.Writer) error { return nil }

// runRouter runs the whole CLI the way a process does, and returns stdout and
// the exit code.
func runRouter(t *testing.T, args ...string) ([]byte, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"farcast"}, args...), strings.NewReader(""), &out, &errb)
	return out.Bytes(), code
}

func TestWorldErrorVectors(t *testing.T) {
	t.Run("not_found", func(t *testing.T) {
		got, code := runRouter(t, "--config", vectorConfigDir(t).Path(), "-o", "json", "world", "nowhere")
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, got)
		}
		checkVector(t, "world", "error_not_found", got)
	})
}
