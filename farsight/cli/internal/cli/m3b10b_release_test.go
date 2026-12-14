package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.10, builder B: release through role tokens, and install's
// check of the key the key route opens (O1 (c)).

// m3b10bNothingDeleted is msgReleaseNothingDeleted's text, written out: what
// release says of every refusal it meets before its first delete once a
// storage read or the writer is resolved.
const m3b10bNothingDeleted = "release of %q stopped before anything was deleted (%s); " +
	"cluster %q was not deleted and may still be running and billing; the instance is kept"

// m3b10bNothingDeletedAgain is msgReleaseNothingDeletedAgain's text, written
// out: what release says of the same refusals on a record an earlier
// release already marked deleting (L-3, fix round 1).
const m3b10bNothingDeletedAgain = "release of %q stopped before this run deleted anything (%s); " +
	"an earlier release of it began, so cluster %q may already be deleted or may still be running and billing; the instance is kept"

// m3b10bAgain names a row of tests 14 and 15 by whether its record starts
// marked deleting, as an earlier release that began leaves it, and gives
// the wrap that row expects.
func m3b10bAgain(again bool) (string, string) {
	if again {
		return "; the record already deleting", m3b10bNothingDeletedAgain
	}
	return "", m3b10bNothingDeleted
}

// m3b10bMarkDeleting marks name's record deleting in dir, as a release that
// began and did not finish leaves it.
func m3b10bMarkDeleting(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		m.Status = config.InstanceDeleting
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// m3b10bKeyShape is kube's refusal of an installer key whose email is not of
// GenerateAccessTokenPath's shape, as a role source's resolution gives it.
const m3b10bKeyShape = "kube: the token source has no usable service account"

// openRegisteredProviders sets openProviderDefault, for the rest of the test,
// to registeredOpener: release's tests record an instance whose provider is
// a fake registered with planck (registerFake, registerProvider), and every
// release they run opens it through the seam (ADR 0024 M3b.10). A test of
// its own opener sets the command's field. Not for a parallel test:
// openProviderDefault is a package variable.
func openRegisteredProviders(t *testing.T) {
	t.Helper()
	prev := openProviderDefault
	openProviderDefault = registeredOpener
	t.Cleanup(func() { openProviderDefault = prev })
}

// registeredOpener opens the planck provider registered under the record's
// provider name, handing it no credential and resolving nothing, so no
// fixture key reaches kube. It refuses any source but the writer's with a
// consent given, the one release opens planck with, so every release test
// also shows the provider is opened as the writer after consent.
func registeredOpener(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
	if src.Kind() != sourceWriter || !src.Consent().Given() || src.scopes() != kube.ScopesRegistry {
		return nil, fmt.Errorf("test: planck was opened as %s; want the writer's, after consent, for Artifact Registry's scopes", m3b10bSource(src))
	}
	return planck.Open(meta.Provider, planck.Config{Project: meta.Project, Location: meta.Region})
}

// m3b10bSource is a role source as a journal records it: its kind, its
// consent's kind and its scopes.
func m3b10bSource(src roleSource) string {
	return fmt.Sprintf("%s/%d/%d", src.Kind(), src.Consent().Kind(), src.scopes())
}

// releaseOpener is a provider seam that records, in j, each source it is
// handed with how many answer bytes had been read then, and opens p.
func releaseOpener(p planck.Provider, j *teardownJournal, answered func() int) providerOpener {
	return func(_ *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		j.record(fmt.Sprintf("planck %s after %d", m3b10bSource(src), answered()))
		return p, nil
	}
}

// m3b10bStorageTokens sets storageTokensDefault, for the rest of the test,
// to record, in j, each source it resolves with how many answer bytes had
// been read then, and answer it with standInTokens.
func m3b10bStorageTokens(t *testing.T, j *teardownJournal, answered func() int) {
	t.Helper()
	prev := storageTokensDefault
	storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
		j.record(fmt.Sprintf("storage %s after %d", m3b10bSource(src), answered()))
		return standInTokens{}, nil
	}
	t.Cleanup(func() { storageTokensDefault = prev })
}

// m3b10bSteps is j's entries, in order.
func m3b10bSteps(j *teardownJournal) []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.steps)
}

// m3b10bRun is one release of "prod", recorded on the Google-made-key route
// (recordInstance), its teardown journaled.
type m3b10bRun struct {
	env     *Env
	errb    *bytes.Buffer
	dir     config.Dir
	fp      *fakeProvider
	journal *teardownJournal
	answers *m3b10cAnswers
	storage *fakeStorage
}

// newM3b10bRun records "prod" with a journaled provider and, with bucket, a
// bucket holding one object, journaled too, and every storage resolution
// journaled; asked makes the session a terminal whose line is answer.
func newM3b10bRun(t *testing.T, bucket, asked bool, answer string) *m3b10bRun {
	t.Helper()
	setInteractive(t, asked)
	env, _, errb, dir := newInstallEnv(t, output.ModeHuman)
	r := &m3b10bRun{env: env, errb: errb, dir: dir, fp: &fakeProvider{}, journal: &teardownJournal{}, answers: newM3b10cAnswers(answer)}
	recordInstance(t, dir, "prod", "gke")
	if bucket {
		r.storage = giveStorage(t, dir, "prod", 10)
		r.storage.journal = r.journal
	}
	m3b10bStorageTokens(t, r.journal, r.answers.bytesRead)
	env.In = r.answers
	return r
}

// command is release with r's journaled opener and the flags given.
func (r *m3b10bRun) command(yes, deleteData bool) *releaseCommand {
	return &releaseCommand{assumeYes: yes, deleteData: deleteData,
		openProvider: releaseOpener(journalingProvider{r.fp, r.journal}, r.journal, r.answers.bytesRead)}
}

// Test 10 (PLAN:682): release's writer opens only after the retyped name.
// A wrong name aborts with no provider opened and no storage resolved but
// the gate's read; the right name opens planck once, as the writer with the
// answered consent and Artifact Registry's scopes, after the answer; with a
// bucket and --delete-data the gate's read is the storage read's, before
// the answer, with no consent and Cloud Storage's scopes, and the bucket's
// delete the writer's, after the registry's delete, with the answered
// consent and Cloud Storage's scopes. --yes gives --yes's consent to both.
func TestM3b10bReleasesWriterOpensOnlyAfterTheRetype(t *testing.T) {
	read := fmt.Sprintf("storage %s/%d/%d after 0", sourceStorageRead, 0, kube.ScopesStorage)
	planckAs := func(k devicekey.ConsentKind, after int) string {
		return fmt.Sprintf("planck %s/%d/%d after %d", sourceWriter, k, kube.ScopesRegistry, after)
	}
	storageAs := func(k devicekey.ConsentKind, after int) string {
		return fmt.Sprintf("storage %s/%d/%d after %d", sourceWriter, k, kube.ScopesStorage, after)
	}
	answered := len("prod\n")
	for _, row := range []struct {
		name       string
		bucket     bool
		asked, yes bool
		answer     string
		deleteData bool
		want       []string
		released   bool
	}{
		{"a wrong name", false, true, false, "wrong\n", false, nil, false},
		{"a wrong name; a bucket", true, true, false, "wrong\n", true, []string{read}, false},
		{"the name", false, true, false, "prod\n", false,
			[]string{planckAs(devicekey.ConsentAnswered, answered), "cluster", "registry"}, true},
		{"the name; a bucket and --delete-data", true, true, false, "prod\n", true,
			[]string{read, planckAs(devicekey.ConsentAnswered, answered), "cluster", "registry", storageAs(devicekey.ConsentAnswered, answered), "bucket"}, true},
		{"--yes", false, false, true, "", false,
			[]string{planckAs(devicekey.ConsentYes, 0), "cluster", "registry"}, true},
		{"--yes; a bucket and --delete-data", true, false, true, "", true,
			[]string{read, planckAs(devicekey.ConsentYes, 0), "cluster", "registry", storageAs(devicekey.ConsentYes, 0), "bucket"}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10bRun(t, row.bucket, row.asked, row.answer)
			before := treeOf(t, r.dir.Path())
			err := r.command(row.yes, row.deleteData).Run(t.Context(), r.env, []string{"prod"})
			if err != nil {
				t.Fatalf("release: %s (kind %s)", m3b9dSaid(err), kindOf(classified(err)))
			}
			if got := m3b10bSteps(r.journal); !slices.Equal(got, row.want) {
				t.Errorf("release made\n  %q\nwant\n  %q", got, row.want)
			}
			exists, _ := r.dir.InstanceExists("prod")
			switch {
			case row.released && exists:
				t.Error("a release that went through kept the instance's record")
			case !row.released:
				if !strings.Contains(r.errb.String(), "Aborted.") {
					t.Error("a wrong name did not say Aborted.")
				}
				sameTree(t, "an aborted release", before, treeOf(t, r.dir.Path()))
			}
		})
	}
}

// m3b10bCertificateRecord is m3b9aRecord's "atlas" with its writer and its
// reader on the certificate route, the seams set over a federation fake
// (useCertificateSeams); with bucket its bucket is recorded on a datasphere
// fake registered for the test, whose factory counts its opens (opened),
// and without one the record names no storage. Its provider is a planck
// fake registered for the test, whose factory records each Config.
func m3b10bCertificateRecord(t *testing.T, bucket bool) (dir config.Dir, fp *fakeProvider, configs func() []planck.Config,
	opened *atomic.Int64, log *identityLog, fake *kubetest.Federation) {
	t.Helper()
	dir, _ = m3b9aRecord(t, config.RouteCertificate)
	fp = &fakeProvider{}
	var mu sync.Mutex
	var seen []planck.Config
	prov := fmt.Sprintf("m3b10b-planck-%d", providerSeq.Add(1))
	planck.Register(prov, func(cfg planck.Config) (planck.Provider, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, cfg)
		return fp, nil
	})
	opened = &atomic.Int64{}
	storageProv := fmt.Sprintf("m3b10b-storage-%d", dataCloudSeq.Add(1))
	datasphere.Register(storageProv, func(datasphere.Config) (datasphere.Provider, error) {
		opened.Add(1)
		return nil, errors.New("test: the bucket's provider was opened")
	})
	if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		m.Provider = prov
		if bucket {
			m.Storage.Provider = storageProv
		} else {
			m.Storage = nil
		}
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	if !bucket {
		if err := os.Remove(dir.InstanceKeyringPath("atlas")); err != nil {
			stepFailed(t, "os.Remove", err)
		}
	}
	fake = kubetest.NewFederation(t)
	log = useCertificateSeams(t, fake)
	configs = func() []planck.Config {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
	return dir, fp, configs, opened, log, fake
}

// Test 11 (D5): on the certificate route a recorded bucket is refused at
// release's gate, before the retyped name, under --yes and --delete-data
// too: the M3b.11 words of storage's reads inside msgReleaseNothingDeleted,
// naming the instance and its cluster, credential_missing, exit 1. Nothing
// is asked, credentials.yaml is not read, no provider is opened, no storage
// source resolved and the bucket's provider never opened, and the tree is
// as it was.
func TestM3b10bReleaseOnTheCertificateRouteWithABucketIsRefusedAtTheGate(t *testing.T) {
	want := fmt.Sprintf(m3b10bNothingDeleted, "atlas", m3b10aStorageRead, "farcast-atlas")
	for _, row := range []struct {
		name       string
		asked, yes bool
		deleteData bool
	}{
		{"--yes", false, true, false},
		{"--yes --delete-data", false, true, true},
		{"a terminal answering the name", true, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.asked)
			dir, _, configs, opened, _, fake := m3b10bCertificateRecord(t, true)
			tokens := recordStorageTokens(t)
			reads := observeConfigReads(t)
			answers := newM3b10cAnswers("atlas\n")
			env, _, _ := testEnvBoth(dir, output.ModeHuman)
			env.In = answers
			var opens m3b9aOpens
			c := &releaseCommand{assumeYes: row.yes, deleteData: row.deleteData, openProvider: opens.wrap(defaultProviderOpener)}
			before := treeOf(t, dir.Path())
			err := c.Run(t.Context(), env, []string{"atlas"})
			switch {
			case err == nil:
				t.Fatal("release with a bucket on the certificate route was not refused")
			case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
				t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), want)
			}
			if answers.bytesRead() != 0 {
				t.Errorf("the retyped name was read (%d bytes)", answers.bytesRead())
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Error("release read credentials.yaml on the certificate route")
			}
			if got := opens.got(); len(got) != 0 || len(configs()) != 0 {
				t.Errorf("release opened the provider: %v, planck saw %d configs", got, len(configs()))
			}
			if got := tokens.Resolutions(); len(got) != 0 || opened.Load() != 0 {
				t.Errorf("release resolved %v and opened the bucket's provider %d times", got, opened.Load())
			}
			if got := fake.Requests(); len(got) != 0 {
				t.Errorf("release sent %d requests to the federation", len(got))
			}
			sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
		})
	}
}

// Test 12: on the certificate route a record with no bucket is released as
// the federated writer, under --yes and after the retyped name: planck is
// opened through the real opener with the federated writer's token source
// for Artifact Registry's scopes alone, and no key; the writer's keys are
// opened once, with the run's consent, never before the answer; nothing is
// sent to the federation (the fake mints no token); the cluster is deleted
// once, the record removed, credentials.yaml never read, and the reader's
// line says what stays in Google.
func TestM3b10bReleaseOnTheCertificateRouteWithNoBucketIsTheFederatedWriter(t *testing.T) {
	line := fmt.Sprintf(msgReaderOnCertificateRoute, "atlas")
	for _, row := range []struct {
		name  string
		asked bool
		want  devicekey.ConsentKind
	}{
		{"--yes", false, devicekey.ConsentYes},
		{"a terminal's retyped name", true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.asked)
			dir, fp, configs, _, log, fake := m3b10bCertificateRecord(t, false)
			reads := observeConfigReads(t)
			answers := newM3b10cAnswers("atlas\n")
			var atAnswer []identityCall
			answered := false
			answers.at = func() { atAnswer, answered = writerCalls(log), true }
			env, out, errb := testEnvBoth(dir, output.ModeHuman)
			env.In = answers
			c := &releaseCommand{assumeYes: !row.asked, openProvider: defaultProviderOpener}
			if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
				t.Fatalf("release: %s (kind %s)\n%s", m3b9dSaid(err), kindOf(classified(err)), printable(errb.String()))
			}
			if answered != row.asked {
				t.Errorf("the retyped name was read %t; want %t", answered, row.asked)
			}
			if len(atAnswer) != 0 {
				t.Errorf("the writer was opened before the answer: %+v", atAnswer)
			}
			writerOpenedWith(t, row.name, log, row.want)
			got := configs()
			if len(got) != 1 {
				t.Fatalf("planck was opened %d times; want once", len(got))
			}
			rt, ok := got[0].Tokens.(*kube.RoleTokens)
			if !ok || rt == nil || !rt.Federated() || rt.Role() != kube.Writer || rt.Scopes() != kube.ScopesRegistry ||
				len(got[0].Credentials) != 0 || got[0].Ambient {
				t.Errorf("planck was opened with %T; want the federated writer's token source for Artifact Registry's scopes alone", got[0].Tokens)
			}
			if fp.deleteCalls != 1 {
				t.Errorf("the cluster was deleted %d times; want once", fp.deleteCalls)
			}
			if exists, _ := dir.InstanceExists("atlas"); exists {
				t.Error("the released instance's record was kept")
			}
			if !strings.Contains(out.String(), "  reader:      "+line+"\n") {
				t.Errorf("the result does not say %q of the reader:\n%s", line, printable(out.String()))
			}
			if got := fake.Requests(); len(got) != 0 {
				t.Errorf("release sent %d requests to the federation", len(got))
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Error("release read credentials.yaml on the certificate route")
			}
		})
	}
}

// m3b10bMode is one consent mode a release row runs in (F2, fix round 8):
// terminal is setInteractive's answer, yes is --yes, and json runs the
// command under -o json.
type m3b10bMode struct {
	name          string
	terminal, yes bool
	json          bool
}

// m3b10bModes are --yes, a terminal (named terminal), and neither a
// terminal nor --yes, in human output and under -o json.
func m3b10bModes(terminal string) []m3b10bMode {
	return []m3b10bMode{
		{name: "--yes", yes: true},
		{name: terminal, terminal: true},
		{name: "neither a terminal nor --yes"},
		{name: "neither a terminal nor --yes; -o json", json: true},
	}
}

// output is the mode's output mode.
func (m m3b10bMode) output() output.Mode {
	if m.json {
		return output.ModeJSON
	}
	return output.ModeHuman
}

// m3b10bCountBucketOpens re-registers name's recorded bucket in dir as ds
// under a provider of its own, whose factory counts its opens.
func m3b10bCountBucketOpens(t *testing.T, dir config.Dir, name string, ds *fakeStorage) *atomic.Int64 {
	t.Helper()
	var opens atomic.Int64
	prov := fmt.Sprintf("m3b10b-counted-bucket-%d", dataCloudSeq.Add(1))
	datasphere.Register(prov, func(datasphere.Config) (datasphere.Provider, error) {
		opens.Add(1)
		return ds, nil
	})
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		m.Storage.Provider = prov
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	return &opens
}

// Test 13 (D7): a writer's key this machine does not hold is refused before
// the gate and the retyped name, in the words its open would give
// (writerKeyHere), credential_missing, exit 1, under --yes, in a terminal,
// and (F2, fix round 8) with neither a terminal nor --yes, in human output
// and under -o json, alike: on the Google-made-key route a missing
// credentials.yaml, told by a stat (msgInstallerKeyMissing), with and
// without a bucket, and never inside the gate's msgReleaseNothingDeleted;
// on the certificate route a store holding no writer's keys, the writer's
// state alone asked. Nothing is asked, no storage source is resolved,
// planck is not opened, a recorded bucket's provider is opened 0 times, no
// credentials.yaml is read, and the tree is as it was.
func TestM3b10bReleaseRefusesAMissingWriterKeyBeforeTheRetype(t *testing.T) {
	for _, row := range []struct {
		name   string
		route  config.Route
		bucket bool
	}{
		{"google_made_key", config.RouteGoogleMadeKey, false},
		{"google_made_key; a bucket", config.RouteGoogleMadeKey, true},
		{"the certificate route", config.RouteCertificate, false},
	} {
		for _, mode := range m3b10bModes("a terminal") {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				journal := &teardownJournal{}
				answers := newM3b10cAnswers("atlas\nprod\n")
				var dir config.Dir
				var name, want string
				var log *identityLog
				var bucketOpens *atomic.Int64
				if row.route == config.RouteGoogleMadeKey {
					setInteractive(t, mode.terminal)
					_, _, _, dir = newInstallEnv(t, output.ModeHuman)
					name = "prod"
					recordInstance(t, dir, name, "gke")
					if row.bucket {
						bucketOpens = m3b10bCountBucketOpens(t, dir, name, giveStorage(t, dir, name, 10))
					}
					if err := os.Remove(installerKeyPath(dir, name)); err != nil {
						stepFailed(t, "os.Remove", err)
					}
					want = fmt.Sprintf(msgInstallerKeyMissing, name, name)
				} else {
					setInteractive(t, mode.terminal)
					dir, _, _, _, log, _ = m3b10bCertificateRecord(t, row.bucket)
					name = "atlas"
					idDir, err := dir.InstanceIdentityDir(name)
					if err != nil {
						stepFailed(t, "dir.InstanceIdentityDir", err)
					}
					store, err := devicekey.Open(idDir)
					if err != nil {
						stepFailed(t, "devicekey.Open", err)
					}
					if err := store.RemoveRole(devicekey.Writer); err != nil {
						stepFailed(t, "store.RemoveRole", err)
					}
					want = fmt.Sprintf(`instance %q's writer on the certificate route was not opened at the role's keys: this machine holds no keys for the role; `+deviceAddWriterAt,
						name, name)
				}
				m3b10bStorageTokens(t, journal, answers.bytesRead)
				env, _, _ := testEnvBoth(dir, mode.output())
				env.In = answers
				c := &releaseCommand{assumeYes: mode.yes, deleteData: true, openProvider: releaseOpener(&fakeProvider{}, journal, answers.bytesRead)}
				reads := observeConfigReads(t)
				before := treeOf(t, dir.Path())
				err := c.Run(t.Context(), env, []string{name})
				switch {
				case err == nil:
					t.Fatal("a writer this machine holds no key for was not refused")
				case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
					t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), printable(want))
				}
				if answers.bytesRead() != 0 {
					t.Errorf("the retyped name was read (%d bytes)", answers.bytesRead())
				}
				if got := m3b10bSteps(journal); len(got) != 0 {
					t.Errorf("release made %q", got)
				}
				for _, p := range reads() {
					if filepath.Base(p) == "credentials.yaml" {
						t.Errorf("release read %s", printable(p))
					}
				}
				if bucketOpens != nil && bucketOpens.Load() != 0 {
					t.Errorf("release opened the bucket's provider %d times; want 0", bucketOpens.Load())
				}
				if log != nil {
					if got := log.Calls(); !slices.Equal(got, m3b9cWriterState) {
						t.Errorf("the identity store saw %+v; want the writer's state alone, %+v", got, m3b9cWriterState)
					}
				}
				sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b10bParseFault is a credentials.yaml that does not parse, its key's
// bytes beside the fault (m3b2config_test.go's TestCredentialsParseFaultQuotesNoKey).
const m3b10bParseFault = "provider: gke\nservice_account_key: |\n  {\"private_key\": \"-----BEGIN PRIVATE KEY-----\\nMIIEvSECRETSECRET\"}\n bad: [\n"

// m3b10bKeyRows are installer keys release's writer cannot open: each
// writes credentials.yaml in dir for name, and says the refusal's inner
// words.
func m3b10bKeyRows() []struct {
	name  string
	write func(t *testing.T, dir config.Dir, name string) string
} {
	return []struct {
		name  string
		write func(t *testing.T, dir config.Dir, name string) string
	}{
		{"a blank key", func(t *testing.T, dir config.Dir, name string) string {
			installedBlank(t, dir, name, "")
			return fmt.Sprintf(msgInstallerKeyNone, name)
		}},
		{"a key of white space", func(t *testing.T, dir config.Dir, name string) string {
			installedBlank(t, dir, name, " \n\t")
			return fmt.Sprintf(msgInstallerKeyNone, name)
		}},
		{"a file that does not parse", func(t *testing.T, dir config.Dir, name string) string {
			if err := os.WriteFile(installerKeyPath(dir, name), []byte(m3b10bParseFault), 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
			_, err := loadInstallerKey(dir, name)
			if err == nil || !strings.Contains(err.Error(), "does not parse (a YAML syntax error at line 4") {
				t.Fatalf("loadInstallerKey = %s; want its refusal of the fault", m3b9dSaid(err))
			}
			return err.Error()
		}},
		{"a key of another shape", func(t *testing.T, dir config.Dir, name string) string {
			if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(m3b9cOtherShapeKey(t))}); err != nil {
				stepFailed(t, "dir.SaveInstanceCredentials", err)
			}
			return m3b10bKeyShape
		}},
	}
}

// m3b10bQuotesTheKey reports whether s quotes anything of the keys above.
func m3b10bQuotesTheKey(s string) bool {
	return strings.Contains(s, "SECRET") || strings.Contains(s, "PRIVATE") || strings.Contains(s, "example.com") || strings.Contains(s, "farcast-installer")
}

// Test 14 (D7): with no bucket recorded, an installer key the writer cannot
// open is found when the writer opens, after the retyped name or under
// --yes, through the real opener: a blank key, one of white space and a
// credentials.yaml that does not parse in loadInstallerKey's words, a key
// of another shape in kube's, each inside msgReleaseNothingDeleted, naming
// the instance and its cluster, credential_missing, quoting nothing of the
// file; on a record an earlier release already marked deleting (L-3, fix
// round 1), inside msgReleaseNothingDeletedAgain instead. planck is never
// opened, nothing is deleted, and metadata.yaml is byte for byte as it was:
// the status write comes after the open.
func TestM3b10bReleaseRefusesAnUnusableKeyAfterTheRetypeWithNothingChanged(t *testing.T) {
	for _, key := range m3b10bKeyRows() {
		for _, asked := range []bool{false, true} {
			for _, again := range []bool{false, true} {
				how := "--yes"
				if asked {
					how = "after the retype"
				}
				suffix, wrap := m3b10bAgain(again)
				t.Run(key.name+"; "+how+suffix, func(t *testing.T) {
					setInteractive(t, asked)
					fp := &fakeProvider{}
					prov, opened := countedProvider(t, fp)
					env, out, errb, dir := newInstallEnv(t, output.ModeHuman)
					recordInstance(t, dir, "prod", prov)
					if again {
						m3b10bMarkDeleting(t, dir, "prod")
					}
					inner := key.write(t, dir, "prod")
					answers := newM3b10cAnswers("prod\n")
					env.In = answers
					want := fmt.Sprintf(wrap, "prod", inner, "farcast-prod")
					before := treeOf(t, dir.Path())
					err := (&releaseCommand{assumeYes: !asked, openProvider: defaultProviderOpener}).Run(t.Context(), env, []string{"prod"})
					switch {
					case err == nil:
						t.Fatal("release with a key the writer cannot open was not refused")
					case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
						t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), printable(want))
					}
					if (answers.bytesRead() != 0) != asked {
						t.Errorf("the retyped name was read %d bytes; asked %t", answers.bytesRead(), asked)
					}
					if m3b10bQuotesTheKey(err.Error() + out.String() + errb.String()) {
						t.Error("release quoted the installer's key")
					}
					if n := opened.Load(); n != 0 || fp.deleteCalls != 0 || len(fp.regDeleted) != 0 {
						t.Errorf("planck was opened %d times, %d clusters and %d registries deleted", n, fp.deleteCalls, len(fp.regDeleted))
					}
					sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
				})
			}
		}
	}
}

// Test 15 (departure 9): with a bucket recorded, the gate reads the
// installer's key before the retyped name, as the storage read: a blank key
// is refused there in loadInstallerKey's words, before anything is resolved
// (fix round 7, M3), and a key of another shape, resolved for real, in
// kube's, before the bucket's provider is opened;
// each inside msgReleaseNothingDeleted, never inside "inspect the storage",
// credential_missing, with nothing read of the answer and nothing changed;
// on a record an earlier release already marked deleting (L-3, fix round
// 1), inside msgReleaseNothingDeletedAgain instead.
func TestM3b10bReleaseWithABucketReadsTheKeyBeforeTheRetype(t *testing.T) {
	for _, row := range []struct {
		name  string
		write func(t *testing.T, dir config.Dir, name string) string
		real  bool
		again bool
	}{
		{"a blank key", m3b10bKeyRows()[0].write, false, false},
		{"a key of another shape", m3b10bKeyRows()[3].write, true, false},
		{"a blank key", m3b10bKeyRows()[0].write, false, true},
		{"a key of another shape", m3b10bKeyRows()[3].write, true, true},
	} {
		for _, asked := range []bool{false, true} {
			how := "--yes"
			if asked {
				how = "a terminal"
			}
			suffix, wrap := m3b10bAgain(row.again)
			t.Run(row.name+"; "+how+suffix, func(t *testing.T) {
				setInteractive(t, asked)
				fp := &fakeProvider{}
				prov, opened := countedProvider(t, fp)
				env, out, errb, dir := newInstallEnv(t, output.ModeHuman)
				recordInstance(t, dir, "prod", prov)
				ds := giveStorage(t, dir, "prod", 10)
				var bucketOpens atomic.Int64
				storageProv := fmt.Sprintf("m3b10b-bucket-%d", dataCloudSeq.Add(1))
				datasphere.Register(storageProv, func(datasphere.Config) (datasphere.Provider, error) {
					bucketOpens.Add(1)
					return ds, nil
				})
				if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
					m.Storage.Provider = storageProv
					return nil
				}); err != nil {
					stepFailed(t, "dir.UpdateInstanceMetadata", err)
				}
				var journal *storageTokenJournal
				if row.real {
					prev := storageTokensDefault
					storageTokensDefault = resolveStorageTokens
					t.Cleanup(func() { storageTokensDefault = prev })
				} else {
					journal = recordStorageTokens(t)
				}
				if row.again {
					m3b10bMarkDeleting(t, dir, "prod")
				}
				inner := row.write(t, dir, "prod")
				answers := newM3b10cAnswers("prod\n")
				env.In = answers
				want := fmt.Sprintf(wrap, "prod", inner, "farcast-prod")
				before := treeOf(t, dir.Path())
				err := (&releaseCommand{assumeYes: !asked, deleteData: true, openProvider: defaultProviderOpener}).Run(t.Context(), env, []string{"prod"})
				switch {
				case err == nil:
					t.Fatal("release with a key the storage read cannot open was not refused")
				case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
					t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), printable(want))
				}
				if answers.bytesRead() != 0 {
					t.Errorf("the retyped name was read (%d bytes)", answers.bytesRead())
				}
				if journal != nil {
					if got := journal.Resolutions(); len(got) != 0 {
						t.Errorf("release resolved %v before it refused the blank key; want nothing", got)
					}
				}
				if m3b10bQuotesTheKey(err.Error() + out.String() + errb.String()) {
					t.Error("release quoted the installer's key")
				}
				if n := bucketOpens.Load(); n != 0 || opened.Load() != 0 || ds.deletes != 0 || ds.count() != 1 {
					t.Errorf("the bucket's provider was opened %d times, planck %d; %d bucket deletes, %d objects left",
						n, opened.Load(), ds.deletes, ds.count())
				}
				sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b10bMisnamedNoBucket records, in dir, "prod" and "staging" with
// recordInstance, which records no bucket, and makes prod's record name the
// instance "staging", with a valid identity, so that only the name's check
// can refuse it.
func m3b10bMisnamedNoBucket(t *testing.T, dir config.Dir) {
	t.Helper()
	recordInstance(t, dir, "prod", "gke")
	recordInstance(t, dir, "staging", "gke")
	if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
		m.Name = "staging"
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// m3b10bWriterOnUploadedKey records prod's writer, in dir, on the
// uploaded-key route, its reader on the fallback's, keeping the rest of the
// record, which still names the instance "staging".
func m3b10bWriterOnUploadedKey(t *testing.T, dir config.Dir) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteUploadedKey})
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if routeOf(meta, config.RoleWriter) != config.RouteUploadedKey {
		t.Fatal("prod's writer is not on the uploaded-key route; the row shows nothing")
	}
}

// Test 16 (departure 19): a record whose identity is valid and whose name
// field names another instance is refused before anything is read or opened,
// credential_missing, exit 1, in recordNamed's words, which quote the name
// given and the record's: the role sources would open the files of the
// instance the record names. Its records: prod's naming staging with no
// bucket (m3b10bMisnamedNoBucket); and (whole7 R7-1, fix round 7)
// m3b10aMisnamed's, a record that names a bucket, under a provider that
// counts its opens, as it is, with prod's credentials.yaml removed, and with
// prod's writer on the uploaded-key route. Each is released under --yes, in
// a terminal whose answer would retype "prod", and (F2, fix round 8) with
// neither a terminal nor --yes, in human output and under -o json. No
// credentials.yaml is read, no storage source is resolved and planck is not
// opened (the journal holds nothing); on the records that name a bucket,
// staging's bucket's provider is opened 0 times; nothing is read of the
// answer, nothing is printed on stdout or stderr, and the tree is as it was.
func TestM3b10bReleaseChecksTheRecordNamesTheInstance(t *testing.T) {
	const want = `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`
	for _, row := range []struct {
		name   string
		bucket bool
		edit   func(t *testing.T, dir config.Dir)
	}{
		{"no bucket", false, nil},
		{"a bucket", true, nil},
		{"a bucket; prod's credentials.yaml removed", true, func(t *testing.T, dir config.Dir) {
			if err := os.Remove(installerKeyPath(dir, "prod")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}},
		{"a bucket; prod's writer on the uploaded-key route", true, m3b10bWriterOnUploadedKey},
	} {
		for _, mode := range m3b10bModes("a terminal retyping prod") {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				env, out, errb, dir := newInstallEnv(t, mode.output())
				var opened *atomic.Int64
				if row.bucket {
					dir, opened = m3b10aMisnamed(t)
					env.ConfigDir = dir
				} else {
					m3b10bMisnamedNoBucket(t, dir)
				}
				if row.edit != nil {
					row.edit(t, dir)
				}
				meta, err := dir.LoadInstanceMetadata("prod")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				if meta.Name != "staging" || checkRecordIdentity("prod", meta) != nil || (meta.Storage != nil) != row.bucket {
					t.Fatal("prod's record does not name staging, its identity is refused, or its bucket is not as the row says; the test shows nothing")
				}
				answers := newM3b10cAnswers("prod\n")
				env.In = answers
				journal := &teardownJournal{}
				m3b10bStorageTokens(t, journal, answers.bytesRead)
				reads := observeConfigReads(t)
				before := treeOf(t, dir.Path())
				err = (&releaseCommand{assumeYes: mode.yes, openProvider: releaseOpener(&fakeProvider{}, journal, answers.bytesRead)}).Run(t.Context(), env, []string{"prod"})
				switch {
				case err == nil:
					t.Fatal("a record naming another instance was not refused")
				case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
					t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), want)
				}
				if got := m3b10bSteps(journal); len(got) != 0 {
					t.Errorf("release made %q", got)
				}
				for _, p := range reads() {
					if filepath.Base(p) == "credentials.yaml" {
						t.Errorf("release read %s", printable(p))
					}
				}
				if opened != nil && opened.Load() != 0 {
					t.Errorf("release opened staging's bucket's provider %d times; want 0", opened.Load())
				}
				if answers.bytesRead() != 0 {
					t.Errorf("the retyped name was read (%d bytes)", answers.bytesRead())
				}
				if out.Len() != 0 || errb.Len() != 0 || answers.shown() != "" {
					t.Errorf("release printed %d bytes and, on stderr, %q; want nothing", out.Len(), printable(errb.String()))
				}
				sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b10bInstallKey is installKeyJSON's key with edit applied to its fields.
func m3b10bInstallKey(t *testing.T, edit func(map[string]string)) string {
	t.Helper()
	b, err := installKeyJSON()
	if err != nil {
		t.Fatal("the test key could not be made")
	}
	var key map[string]string
	if err := json.Unmarshal(b, &key); err != nil {
		t.Fatal("the test key does not decode")
	}
	edit(key)
	out, err := json.Marshal(key)
	if err != nil {
		t.Fatal("the test key does not encode")
	}
	path := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal("the key file could not be written")
	}
	return path
}

// Test 42 (O1 (c), departure 21): install refuses, before it opens the
// provider or writes anything, a --credentials key the key route would
// refuse: an email that is not <id>@<project>.iam.gserviceaccount.com, a
// token_uri that is https and not Google's, and a universe other than
// googleapis.com, each in an otherwise valid key with a real RSA key. Each
// is a usage error, exit 2, naming the refused part and the key a
// --credentials file must hold (T-6, fix round 1), and neither the email
// nor any byte of the key; planck is never opened and the configuration
// directory is never written. A key of the service-account shape still
// gets past the check to the provider's open.
func TestM3b10bInstallRefusesAKeyTheKeyRouteRefuses(t *testing.T) {
	const shape = "<id>@<project>.iam.gserviceaccount.com"
	refused := func(part string) string {
		return "--credentials does not hold a key the instance's writer could open, so nothing was created: " +
			"kube: the token source has no usable " + part + "; nothing was sent; it must be a JSON key of a service account named " +
			shape + ", with its RSA private key, Google's token endpoint and Google's universe"
	}
	for _, row := range []struct {
		name string
		edit func(map[string]string)
		want string
	}{
		{"an email outside Google", func(k map[string]string) { k["client_email"] = "someone@example.com" }, refused("service account")},
		{"a default compute account", func(k map[string]string) {
			k["client_email"] = "123456789012-compute@developer.gserviceaccount.com"
		}, refused("service account")},
		{"a project part that is no project ID", func(k map[string]string) { k["client_email"] = m3b9cOtherShapeEmail }, refused("service account")},
		{"another token endpoint", func(k map[string]string) { k["token_uri"] = "https://oauth2.example.com/token" }, refused("token endpoint")},
		{"another universe", func(k map[string]string) { k["universe_domain"] = "example.com" }, refused("universe")},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := &fakeProvider{}
			prov, opened := countedProvider(t, f)
			path := m3b10bInstallKey(t, row.edit)
			for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
				env, out, errb, dir := newInstallEnv(t, mode)
				cmd := &installCommand{credentials: path, name: "prod", provider: prov, project: "proj-1", region: "us-central1", costLimit: 50, assumeYes: true}
				err := cmd.Run(t.Context(), env, nil)
				if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != row.want || exitCodeOf(err) != 2 {
					t.Errorf("mode %v: %s (exit %d); want the usage error %q", mode, m3b9dSaid(err), exitCodeOf(err), row.want)
				}
				said := out.String() + errb.String()
				if err != nil {
					said += err.Error()
				}
				// The shape the refusal names is no email of the key's.
				said = strings.ReplaceAll(said, shape, "")
				if strings.Contains(said, "@") || strings.Contains(said, "PRIVATE") || strings.Contains(said, "example.com") {
					t.Errorf("mode %v: the refusal quotes the key", mode)
				}
				if n := opened.Load(); n != 0 || f.created != nil {
					t.Errorf("mode %v: planck was opened %d times, a cluster created %t", mode, n, f.created != nil)
				}
				if _, err := os.Lstat(dir.Path()); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("mode %v: the configuration directory was written, or could not be told (%v)", mode, err != nil)
				}
			}
		})
	}
	t.Run("a key of the service-account shape", func(t *testing.T) {
		f := &fakeProvider{}
		prov, opened := countedProvider(t, f)
		env, _, _, _ := newInstallEnv(t, output.ModeJSON)
		cmd := &installCommand{credentials: installKey(t), name: "prod", provider: prov, project: "proj-1", region: "us-central1", costLimit: 50, assumeYes: true}
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		if opened.Load() != 1 {
			t.Errorf("planck was opened %d times; want once", opened.Load())
		}
	})
}

// Fix round 7, M3 (the order sweep): release checks its operand count before
// the instance's existence. Through the router in JSON mode
// (m3b10aRefusedThroughTheRouter), from an empty working directory, on
// m3b10aMisnamed's records, release of nope and prod is refused in the
// count's words, a usage error, exit 2; it prints exactly that, reads no
// credentials.yaml, resolves nothing, opens staging's bucket's provider 0
// times and leaves the tree as it was.
func TestM3b10bReleaseChecksItsOperandCountFirst(t *testing.T) {
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		m3b10aUsageRow("release of nope and prod", []string{"release", "nope", "prod"}, "release",
			"release takes one instance name; got 2 arguments"),
	})
}

// Fix round 7, M3 (the order sweep): release's storage gate comes before
// planKeeper. On keeperRelease's instance, whose keeper is enrolled on this
// machine, with its bucket holding one object and no --delete-data, release
// --yes is refused at the gate, a usage error, exit 2, saying the bucket
// still holds 1 object; the instance's ca.crt, which planKeeper reads
// through LoadInstanceCACert, is not read (the config package reads no
// file named ca.crt), nothing is printed on stdout after the keeper's
// enrolment, and the tree is as it was.
func TestM3b10bReleaseGatesBeforeItReadsTheKeeper(t *testing.T) {
	env, out, dir, ds := keeperRelease(t)
	ds.objects["obj-0"] = datasphere.Object{Name: "obj-0", Data: make([]byte, 10)}
	out.Reset()
	reads := observeConfigReads(t)
	before := treeOf(t, dir.Path())
	err := (&releaseCommand{assumeYes: true}).Run(t.Context(), env, []string{"prod"})
	if _, usage := errors.AsType[*usageError](err); err == nil || !usage || exitCodeOf(err) != 2 || !strings.HasPrefix(err.Error(), `"prod" still holds 1 object(s)`) {
		t.Fatalf("release of a bucket holding data with no --delete-data = %s (usage %t); want the gate's refusal, a usage error, exit 2", m3b9dSaid(err), usage)
	}
	for _, p := range reads() {
		if filepath.Base(p) == "ca.crt" {
			t.Errorf("release read %s before its gate refused", printable(p))
		}
	}
	if out.Len() != 0 {
		t.Errorf("release printed on stdout: %q", printable(out.String()))
	}
	sameTree(t, "a release refused at its gate", before, treeOf(t, dir.Path()))
}

// m3b10bRouted runs farcast's router on dir with args and in as its stdin,
// and gives what it printed on stdout and stderr, and its exit code.
func m3b10bRouted(t *testing.T, dir config.Dir, in *m3b10cAnswers, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(t.Context(), append([]string{"farcast", "--config", string(dir)}, args...), in, &out, &errb)
	return out.String(), errb.String(), code
}

// Fix round 8, N2 (F1): the gate's two disclosures come before the retyped
// name. On "prod" with a storage keyring and no recorded bucket, the
// warning that names the bucket to look for, and on "prod" whose recorded
// bucket is absent at the provider, the note that it no longer exists,
// each in its words exactly. In a terminal that retypes prod, stderr
// begins with the disclosure when the answer is first read, the question's
// summary following it, and holds the disclosure once; the release goes
// through, planck opened once and the cluster deleted once. Through the
// router with neither a terminal nor --yes, in human output and under -o
// json, stderr is exactly the disclosure and then the usage refusal,
// stdout is empty and the exit code 2; nothing of the answer is read,
// planck is not opened, and the tree is as it was. Fix round 9, P3 (R9-C6):
// under --yes, Run called directly, stderr begins with the disclosure in
// its words exactly and holds it once; nothing of the answer is read, and
// the release goes through, planck opened once and the cluster deleted
// once.
func TestM3b10bReleaseShowsTheGatesDisclosuresBeforeTheRetype(t *testing.T) {
	const refusal = "farcast release: refusing to destroy \"prod\" without confirmation; pass --yes\n" +
		"Run 'farcast help release' for usage.\n"
	for _, row := range []struct {
		name       string
		disclosure string
		record     func(t *testing.T, dir config.Dir)
	}{
		{"a keyring and no recorded bucket",
			"Warning: \"prod\" has a storage keyring but no recorded bucket, so its bucket cannot be found or deleted.\n" +
				"         Look for a bucket named farcast-prod-* in the cloud console.\n",
			func(t *testing.T, dir config.Dir) { giveKeyring(t, dir, "prod") }},
		{"a recorded bucket absent at the provider",
			"Note: the recorded storage bucket farcast-prod-0badc0de no longer exists; nothing to delete.\n",
			func(t *testing.T, dir config.Dir) { giveStorage(t, dir, "prod").absent = true }},
	} {
		for _, mode := range []m3b10bMode{
			{name: "a terminal retyping prod", terminal: true},
			{name: "neither a terminal nor --yes"},
			{name: "neither a terminal nor --yes; -o json", json: true},
			{name: "--yes", yes: true},
		} {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				f := &fakeProvider{}
				prov, opened := countedProvider(t, f)
				env, _, errb, dir := newInstallEnv(t, output.ModeHuman)
				recordInstance(t, dir, "prod", prov)
				row.record(t, dir)
				answers := newM3b10cAnswers("prod\n")
				if mode.yes {
					env.In = answers
					if err := (&releaseCommand{assumeYes: true}).Run(t.Context(), env, []string{"prod"}); err != nil {
						t.Fatalf("release --yes: %s (kind %s)", m3b9dSaid(err), kindOf(classified(err)))
					}
					if said := errb.String(); !strings.HasPrefix(said, row.disclosure) || strings.Count(said, row.disclosure) != 1 {
						t.Errorf("under --yes stderr held %q\nwant it to begin with %q, once", printable(said), printable(row.disclosure))
					}
					if answers.bytesRead() != 0 {
						t.Errorf("release --yes read %d bytes of the answer", answers.bytesRead())
					}
					if n := opened.Load(); n != 1 || f.deleteCalls != 1 {
						t.Errorf("planck was opened %d times and the cluster deleted %d times; want once each", n, f.deleteCalls)
					}
					return
				}
				if !mode.terminal {
					args := []string{"release", "prod"}
					if mode.json {
						args = append([]string{"-o", "json"}, args...)
					}
					before := treeOf(t, dir.Path())
					stdout, stderr, code := m3b10bRouted(t, dir, answers, args...)
					if want := row.disclosure + refusal; code != 2 || stdout != "" || stderr != want {
						t.Errorf("exit %d, stdout %q, stderr %q\nwant exit 2, no stdout, stderr %q", code, printable(stdout), printable(stderr), printable(want))
					}
					if answers.bytesRead() != 0 {
						t.Errorf("the retyped name was read (%d bytes)", answers.bytesRead())
					}
					if n := opened.Load(); n != 0 || f.deleteCalls != 0 {
						t.Errorf("planck was opened %d times and the cluster deleted %d times; want neither", n, f.deleteCalls)
					}
					sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
					return
				}
				var atAnswer string
				var asked bool
				answers.at = func() { atAnswer, asked = errb.String(), true }
				env.In = answers
				if err := (&releaseCommand{}).Run(t.Context(), env, []string{"prod"}); err != nil {
					t.Fatalf("release: %s (kind %s)", m3b9dSaid(err), kindOf(classified(err)))
				}
				rest, disclosed := strings.CutPrefix(atAnswer, row.disclosure)
				switch {
				case !asked:
					t.Error("release read no answer")
				case !disclosed || !strings.HasPrefix(rest, "About to PERMANENTLY destroy this instance:\n"):
					t.Errorf("when the retyped name was first read, stderr held %q\nwant it to begin with %q, the question's summary next",
						printable(atAnswer), printable(row.disclosure))
				}
				if n := strings.Count(errb.String(), row.disclosure); n != 1 {
					t.Errorf("release said its disclosure %d times; want once", n)
				}
				if n := opened.Load(); n != 1 || f.deleteCalls != 1 {
					t.Errorf("planck was opened %d times and the cluster deleted %d times; want once each", n, f.deleteCalls)
				}
			})
		}
	}
}

// Fix round 9, P3 (R9-C2): release's confirmation is whole when the retyped
// name is first read. Through releaseCommand.Run with --delete-data, in a
// terminal, on "prod" (recordInstance, its registry recorded) whose
// recorded bucket holds three objects and whose record names keepers on two
// other devices, stderr then is exactly: the summary, its registry line and
// its closing line; the storage line; the keepers-elsewhere line; and the
// prompt. Retyping prod releases it, the cluster and the bucket each deleted
// once and the record removed. A wrong name says "Aborted." after the
// prompt, deletes neither the cluster nor the bucket, which still holds its
// three objects, and leaves the tree as it was.
func TestM3b10bReleaseConfirmationIsWholeAtTheRetypedName(t *testing.T) {
	for _, row := range []struct {
		name, answer string
		released     bool
	}{
		{"prod retyped", "prod\n", true},
		{"a wrong name", "nope\n", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			f := &fakeProvider{}
			prov, _ := countedProvider(t, f)
			env, _, errb, dir := newInstallEnv(t, output.ModeHuman)
			recordInstance(t, dir, "prod", prov)
			ds := giveStorage(t, dir, "prod", 1024, 2048, 1)
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
				m.Keepers = append(m.Keepers, config.Keeper{Device: "laptop"}, config.Keeper{Device: "phone"})
			})
			answers := newM3b10cAnswers(row.answer)
			atRead, asked := "", false
			answers.at = func() { atRead, asked = errb.String(), true }
			env.In = answers
			before := treeOf(t, dir.Path())
			if err := withFlags(t, &releaseCommand{}, "--delete-data").Run(t.Context(), env, []string{"prod"}); err != nil {
				t.Fatalf("release --delete-data: %s (kind %s)", m3b9dSaid(err), kindOf(classified(err)))
			}
			want := "About to PERMANENTLY destroy this instance:\n" +
				"  name:      prod\n" +
				"  provider:  " + prov + "\n" +
				"  region:    us-central1\n" +
				"  cluster:   farcast-prod\n" +
				"  registry:  farcast-prod (and every image in it)\n" +
				"This deletes the cloud cluster and the instance's images, and cannot be undone.\n" +
				"  storage:     farcast-prod-0badc0de (3 objects, 3.0 KiB) — PERMANENTLY UNREADABLE after this\n" +
				"  keepers:     2 other device(s) hold this instance's bundle; release cannot reach them\n" +
				`Retype the instance name "prod" to confirm destruction: `
			if !asked || atRead != want {
				t.Errorf("when the retyped name was first read (%t), stderr held\n%q\nwant\n%q", asked, printable(atRead), printable(want))
			}
			exists, err := dir.InstanceExists("prod")
			if err != nil {
				stepFailed(t, "dir.InstanceExists", err)
			}
			if row.released {
				if f.deleteCalls != 1 || ds.deletes != 1 || exists {
					t.Errorf("retyping prod deleted the cluster %d times and the bucket %d times, and kept the record: %t; want each deleted once, the record removed",
						f.deleteCalls, ds.deletes, exists)
				}
				return
			}
			if f.deleteCalls != 0 || ds.deletes != 0 || len(ds.objects) != 3 {
				t.Errorf("a wrong name deleted the cluster %d times and the bucket %d times, leaving %d objects; want nothing deleted", f.deleteCalls, ds.deletes, len(ds.objects))
			}
			if said := errb.String(); said != want+"Aborted.\n" {
				t.Errorf("a wrong name said %q; want the confirmation, then Aborted.", printable(said))
			}
			sameTree(t, "an aborted release", before, treeOf(t, dir.Path()))
		})
	}
}

// Fix round 7, M3 (the order sweep): install checks the instance's name
// before it reads --credentials. With the name Bad_Name and --credentials
// naming an empty file, under --yes, in human output and in JSON, install
// is refused in validateInstanceName's words, a usage error, exit 2;
// nothing is printed, planck is never opened and the configuration
// directory is never written.
func TestM3b10bInstallChecksTheNameBeforeTheCredentials(t *testing.T) {
	const want = `instance name "Bad_Name" must start with a lowercase letter`
	empty := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal("the empty key file could not be written")
	}
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		f := &fakeProvider{}
		prov, opened := countedProvider(t, f)
		env, out, errb, dir := newInstallEnv(t, mode)
		cmd := &installCommand{credentials: empty, name: "Bad_Name", provider: prov, project: "proj-1", region: "us-central1", costLimit: 50, assumeYes: true}
		err := cmd.Run(t.Context(), env, nil)
		if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("mode %v: %s (exit %d); want the usage error %q", mode, m3b9dSaid(err), exitCodeOf(err), want)
		}
		if out.Len() != 0 || errb.Len() != 0 {
			t.Errorf("mode %v: install printed %d bytes and, on stderr, %q", mode, out.Len(), printable(errb.String()))
		}
		if n := opened.Load(); n != 0 {
			t.Errorf("mode %v: planck was opened %d times", mode, n)
		}
		if _, err := os.Lstat(dir.Path()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("mode %v: the configuration directory was written, or could not be told (%v)", mode, err != nil)
		}
	}
}

// Fix round 8, N4 (the mode sweep): release checks each of its steps before
// the retype in every consent mode, each run's Run called directly: in a
// terminal (setInteractive) whose answer, on stdin, would retype the name
// and one whose answer would not, under --yes, and with neither a terminal
// nor --yes, in human output and under -o json. On recordInstance's "prod":
// no operand, two, an instance with no record, a record naming another
// instance and no identity route, one naming another instance, and a
// writer on the uploaded-key route are refused in their words before
// anything is read. With a bucket recorded (giveStorage): on the
// certificate route ("atlas", m3b10bCertificateRecord) the gate's read is
// refused in msgStorageReadFromM3b11's words, inside
// msgReleaseNothingDeleted, before anything is resolved; on the
// Google-made-key route a blank installer key is refused inside it the
// same way; a token source that is refused is refused inside it after its
// resolution; a bucket another instance owns is refused in the gate's
// "inspect the storage" words, one whose listing fails in its "count the
// stored objects" words, and one holding data without --delete-data in the
// data gate's words, each after the storage read's resolution. In every
// row nothing else is printed, no byte of the answer is read, planck is
// never opened, nothing but the storage read is resolved, and the
// configuration directory is as it was.
func TestM3b10bReleaseChecksItsStepsBeforeTheRetypeInEveryMode(t *testing.T) {
	read := fmt.Sprintf("storage %s/%d/%d after 0", sourceStorageRead, 0, kube.ScopesStorage)
	type rig struct {
		dir  config.Dir
		name string
		ds   *fakeStorage
	}
	prodRig := func(bucket bool) func(t *testing.T) rig {
		return func(t *testing.T) rig {
			t.Helper()
			_, _, _, dir := newInstallEnv(t, output.ModeHuman)
			recordInstance(t, dir, "prod", "gke")
			r := rig{dir: dir, name: "prod"}
			if bucket {
				r.ds = giveStorage(t, dir, "prod", 10)
			}
			return r
		}
	}
	gone := func(t *testing.T, r rig, err error) m3b10cOutcome {
		t.Helper()
		meta, lerr := r.dir.LoadInstanceMetadata(r.name)
		if lerr != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", lerr)
		}
		w := releaseNothingDeleted(r.name, meta, err)
		return m3b10cRefusal(w.Error(), kindOf(classified(w)), exitCodeOf(w))
	}
	for _, row := range []struct {
		name    string
		args    []string
		rig     func(t *testing.T) rig
		prepare func(t *testing.T, r rig)
		steps   []string
		want    func(t *testing.T, r rig) m3b10cOutcome
	}{
		{"no operand", nil, prodRig(false), nil, nil,
			func(*testing.T, rig) m3b10cOutcome { return m3b10cUsage("release requires an instance name") }},
		{"two operands", []string{"prod", "prod"}, prodRig(false), nil, nil,
			func(*testing.T, rig) m3b10cOutcome {
				return m3b10cUsage("release takes one instance name; got 2 arguments")
			}},
		{"an instance with no record", []string{"nope"}, prodRig(false), nil, nil,
			func(*testing.T, rig) m3b10cOutcome { return m3b10cRefusal(`no such instance "nope"`, kindInternal, 1) }},
		{"a record naming staging and no identity route", []string{"prod"}, prodRig(false),
			func(t *testing.T, r rig) { m3b10cMisnamedNoIdentity(t, r.dir, "prod") }, nil,
			func(*testing.T, rig) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1)
			}},
		{"a record naming staging", []string{"prod"}, prodRig(false),
			func(t *testing.T, r rig) { m3b10cMisnamed(t, r.dir, "prod") }, nil,
			func(*testing.T, rig) m3b10cOutcome {
				return m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)
			}},
		{"a writer on the uploaded-key route", []string{"prod"}, prodRig(false),
			func(t *testing.T, r rig) { m3b10cWriterUploaded(t, r.dir, "prod") }, nil,
			func(*testing.T, rig) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)
			}},
		{"a bucket on the certificate route", []string{"atlas"},
			func(t *testing.T) rig {
				t.Helper()
				dir, _, _, _, _, _ := m3b10bCertificateRecord(t, true)
				return rig{dir: dir, name: "atlas"}
			}, nil, nil,
			func(t *testing.T, r rig) m3b10cOutcome {
				return gone(t, r, refuse(errCredentialMissing, msgStorageReadFromM3b11, "atlas"))
			}},
		{"a bucket and a blank installer key", []string{"prod"}, prodRig(true),
			func(t *testing.T, r rig) { installedBlank(t, r.dir, "prod", "") }, nil,
			func(t *testing.T, r rig) m3b10cOutcome {
				return gone(t, r, refuse(errCredentialMissing, msgInstallerKeyNone, "prod"))
			}},
		{"a bucket and a refused token source", []string{"prod"}, prodRig(true),
			func(t *testing.T, r rig) {
				prev := storageTokensDefault
				storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
					if _, err := prev(src); err != nil {
						return nil, err
					}
					return nil, errRefusingDefault
				}
				t.Cleanup(func() { storageTokensDefault = prev })
			}, []string{read},
			func(t *testing.T, r rig) m3b10cOutcome { return gone(t, r, errRefusingDefault) }},
		{"a bucket another instance owns", []string{"prod"}, prodRig(true),
			func(t *testing.T, r rig) { r.ds.instance = "staging" }, []string{read},
			func(t *testing.T, r rig) m3b10cOutcome {
				_, err := storage.Open(t.Context(), storage.Options{Dir: r.dir, Instance: "prod", Tokens: standInTokens{}, Role: storage.RoleRead, WithoutKeyring: true})
				if err == nil {
					t.Fatal("a bucket another instance owns opened")
				}
				return m3b10cRefusal(fmt.Sprintf("inspect the storage for %q: %v; re-run once it can be reached, or the bucket may be left behind", "prod", err), kindInternal, 1)
			}},
		{"a bucket whose listing fails", []string{"prod"}, prodRig(true),
			func(t *testing.T, r rig) { r.ds.listErr = errors.New("googleapi: Error 503: Backend Error") }, []string{read},
			func(t *testing.T, r rig) m3b10cOutcome {
				meta, err := r.dir.LoadInstanceMetadata("prod")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				_, err = datasphere.BucketUsage(t.Context(), r.ds, meta.Storage.Bucket)
				if err == nil {
					t.Fatal("the failing listing counted")
				}
				return m3b10cRefusal(fmt.Sprintf("count the stored objects for %q: %v; re-run once it can be reached", "prod", err), kindInternal, 1)
			}},
		{"a bucket holding data", []string{"prod"}, prodRig(true), nil, []string{read},
			func(*testing.T, rig) m3b10cOutcome {
				return m3b10cUsage(`"prod" still holds 1 object(s) (10 B) in storage bucket farcast-prod-0badc0de.` + "\n" +
					"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.\n" +
					"Copy it out first with 'farcast storage cp -r prod: <dir>', or pass --delete-data to destroy it with the instance.")
			}},
	} {
		for _, mode := range m3b10cModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				r := row.rig(t)
				answers := newM3b10cAnswers(mode.answer(r.name+"\n", "wrong\n"))
				journal := &teardownJournal{}
				m3b10bStorageTokens(t, journal, answers.bytesRead)
				if row.prepare != nil {
					row.prepare(t, r)
				}
				want := row.want(t, r)
				env, out, errb := testEnvBoth(r.dir, mode.output())
				env.In = answers
				c := withFlags(t, &releaseCommand{}, mode.flags()...)
				c.openProvider = releaseOpener(&fakeProvider{}, journal, answers.bytesRead)
				before := treeOf(t, r.dir.Path())
				err := c.Run(t.Context(), env, row.args)
				m3b10cEnded(t, row.name, err, out, errb, want)
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				if got := m3b10bSteps(journal); !slices.Equal(got, row.steps) {
					t.Errorf("%s made %q; want %q", row.name, got, row.steps)
				}
				sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// Fix round 8, N4 (the mode sweep): release's question names this
// machine's keeper and the instance's reader, each decided before the
// retype. In a terminal (setInteractive) whose answer, on stdin, would
// retype the name and one whose answer would not: on keeperRelease's
// "prod", a keeper enrolled here, stderr at the first read of the answer
// holds the keeper's line, and once the name is retyped its bundle.yaml
// and leaf.key are gone, while a wrong name leaves them; on
// m3b10bCertificateRecord's "atlas", its reader on the certificate route,
// stderr at the first read holds the reader's line,
// msgReaderOnCertificateRoute's words. Each line comes before the retype's
// question.
func TestM3b10bReleaseShowsTheKeeperAndTheReaderBeforeTheRetype(t *testing.T) {
	for _, consents := range []bool{true, false} {
		how := "a terminal that would decline"
		if consents {
			how = "a terminal that would consent"
		}
		t.Run("a keeper enrolled here; "+how, func(t *testing.T) {
			setInteractive(t, true)
			env, _, dir, _ := keeperRelease(t)
			answers := newM3b10cAnswers(map[bool]string{true: "prod\n", false: "wrong\n"}[consents])
			errb := &bytes.Buffer{}
			env.Err, env.Printer.Err = errb, errb
			env.In = answers
			said := ""
			answers.at = func() { said = errb.String() }
			if err := (&releaseCommand{}).Run(t.Context(), env, []string{"prod"}); err != nil {
				t.Fatalf("release: %s", m3b9dSaid(err))
			}
			line := "  keeper:      this machine's bundle and leaf key for \"prod\" — its ledger is kept\n"
			if i, q := strings.Index(said, line), strings.Index(said, "Retype the instance name"); i < 0 || q < i {
				t.Errorf("stderr at the first read of the answer was\n%s\nwant the keeper's line before the question", printable(said))
			}
			for _, f := range []string{"bundle.yaml", "leaf.key"} {
				_, err := os.Stat(filepath.Join(dir.KeeperDir("prod"), f))
				if gone := errors.Is(err, os.ErrNotExist); gone != consents {
					t.Errorf("%s gone %t after %s; want %t", f, gone, how, consents)
				}
			}
		})
		t.Run("a reader on the certificate route; "+how, func(t *testing.T) {
			setInteractive(t, true)
			dir, _, _, _, _, _ := m3b10bCertificateRecord(t, false)
			answers := newM3b10cAnswers(map[bool]string{true: "atlas\n", false: "wrong\n"}[consents])
			journal := &teardownJournal{}
			env, _, errb := testEnvBoth(dir, output.ModeHuman)
			env.In = answers
			said := ""
			answers.at = func() { said = errb.String() }
			c := &releaseCommand{openProvider: releaseOpener(&fakeProvider{}, journal, answers.bytesRead)}
			if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
				t.Fatalf("release: %s", m3b9dSaid(err))
			}
			line := "  reader:      " + fmt.Sprintf(msgReaderOnCertificateRoute, "atlas") + "\n"
			if i, q := strings.Index(said, line), strings.Index(said, "Retype the instance name"); i < 0 || q < i {
				t.Errorf("stderr at the first read of the answer was\n%s\nwant the reader's line before the question", printable(said))
			}
		})
	}
}

// Fix round 9, P4 (the dimension sweep, disclosures): under --delete-data,
// in a terminal that answers a wrong name, the keeper's line on
// keeperRelease's "prod" (a keeper enrolled here) and the reader's line on
// m3b10bCertificateRecord's "atlas" (its reader on the certificate route)
// are each said word for word before the retype's prompt, at the first read
// of the answer.
func TestM3b10bReleaseShowsTheKeeperAndTheReaderUnderDeleteData(t *testing.T) {
	t.Run("a keeper enrolled here", func(t *testing.T) {
		setInteractive(t, true)
		env, _, _, _ := keeperRelease(t)
		answers := newM3b10cAnswers("wrong\n")
		errb := &bytes.Buffer{}
		env.Err, env.Printer.Err = errb, errb
		env.In = answers
		said := ""
		answers.at = func() { said = errb.String() }
		if err := withFlags(t, &releaseCommand{}, "--delete-data").Run(t.Context(), env, []string{"prod"}); err != nil {
			t.Fatalf("release: %s", m3b9dSaid(err))
		}
		line := "  keeper:      this machine's bundle and leaf key for \"prod\" — its ledger is kept\n"
		if !strings.HasSuffix(said, line+"Retype the instance name \"prod\" to confirm destruction: ") {
			t.Errorf("stderr at the first read of the answer was\n%s\nwant the keeper's line, then the question", printable(said))
		}
	})
	t.Run("a reader on the certificate route", func(t *testing.T) {
		setInteractive(t, true)
		dir, _, _, _, _, _ := m3b10bCertificateRecord(t, false)
		answers := newM3b10cAnswers("wrong\n")
		journal := &teardownJournal{}
		env, _, errb := testEnvBoth(dir, output.ModeHuman)
		env.In = answers
		said := ""
		answers.at = func() { said = errb.String() }
		c := withFlags(t, &releaseCommand{}, "--delete-data")
		c.openProvider = releaseOpener(&fakeProvider{}, journal, answers.bytesRead)
		if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
			t.Fatalf("release: %s", m3b9dSaid(err))
		}
		line := "  reader:      " + fmt.Sprintf(msgReaderOnCertificateRoute, "atlas") + "\n"
		if !strings.HasSuffix(said, line+"Retype the instance name \"atlas\" to confirm destruction: ") {
			t.Errorf("stderr at the first read of the answer was\n%s\nwant the reader's line, then the question", printable(said))
		}
	})
}

// m3b10bCell is one cell of fix round 9's dimension sweep (P4) a release
// row runs in: --delete-data added, or an edit of prod's record made
// before the row's own preparation.
type m3b10bCell struct {
	name       string
	deleteData bool
	edit       func(t *testing.T, dir config.Dir)
}

// Fix round 9, P4 (the dimension sweep): release checks each of its steps
// before its retype under --delete-data and on each record its order
// depends on, in each mode of m3b10cModes, on recordInstance's "prod":
// with no bucket recorded and no keyring here unless the row or the cell
// says otherwise; the cells add --delete-data, a bucket (giveStorage, 10
// bytes) recorded with CreatedAt, one recorded without it, a keyring here
// (giveKeyring), or the writer on the certificate route (setTestRoutes, its
// store opened through useCertificateSeams). No operand, two and an
// instance with no record are refused in their words under --delete-data;
// a record naming another instance with no identity route, one naming
// another instance, a writer on the uploaded-key route and a missing
// credentials.yaml in theirs in each cell they can be made in; on the
// certificate route a record naming another instance whose identity
// config refuses, in msgIdentityRefused's words, and no writer keys, in
// theirs. A bucket on the certificate route, a blank
// installer key, a token source that refuses, a bucket another instance
// owns, and a listing that fails are each refused in msgReleaseNothingDeleted's
// wrap, or in the gate's own words, and a bucket holding data without
// --delete-data in the gate's usage words, under --delete-data where it
// applies and on a bucket recorded with or without CreatedAt, with or
// without a keyring here. In each of those rows nothing else is printed, no
// byte of the answer is read, the journal holds the storage read where the
// gate reads and nothing more, and the configuration directory is as it
// was. A keyring with no bucket recorded, a bucket gone at its provider,
// and an empty bucket each reach the retype: in a terminal that answers a
// wrong name stderr begins with the warning, the note, or the summary's
// first line, and ends with the retype's prompt and "Aborted.", all but
// "Aborted." said at the first read of the answer, the wrong name read; with neither a terminal nor --yes, in human output and under
// -o json, it is refused in the confirmation's words after the warning or
// the note; and nothing is
// deleted.
func TestM3b10bReleaseChecksItsStepsInEveryFlagAndRecord(t *testing.T) {
	read := fmt.Sprintf("storage %s/%d/%d after 0", sourceStorageRead, 0, kube.ScopesStorage)
	const warn = "Warning: \"prod\" has a storage keyring but no recorded bucket, so its bucket cannot be found or deleted.\n" +
		"         Look for a bucket named farcast-prod-* in the cloud console.\n"
	const note = "Note: the recorded storage bucket farcast-prod-0badc0de no longer exists; nothing to delete.\n"
	const prompt = "Retype the instance name \"prod\" to confirm destruction: "
	const refusedHere = `refusing to destroy "prod" without confirmation; pass --yes`
	cert := "the certificate route"
	var ds *fakeStorage
	bucket := func(t *testing.T, dir config.Dir) { ds = giveStorage(t, dir, "prod", 10) }
	noCreatedAt := func(t *testing.T, dir config.Dir) {
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
	}
	cells := []m3b10bCell{
		{name: "--delete-data", deleteData: true},
		{name: "a bucket recorded", edit: func(t *testing.T, dir config.Dir) { bucket(t, dir) }},
		{name: "a bucket recorded without CreatedAt", edit: func(t *testing.T, dir config.Dir) { bucket(t, dir); noCreatedAt(t, dir) }},
		{name: "a keyring here", edit: func(t *testing.T, dir config.Dir) { giveKeyring(t, dir, "prod") }},
		{name: cert, edit: func(t *testing.T, dir config.Dir) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
				setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate})
			})
		}},
	}
	gone := func(t *testing.T, dir config.Dir, err error) m3b10cOutcome {
		t.Helper()
		meta, lerr := dir.LoadInstanceMetadata("prod")
		if lerr != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", lerr)
		}
		w := releaseNothingDeleted("prod", meta, err)
		return m3b10cRefusal(w.Error(), kindOf(classified(w)), exitCodeOf(w))
	}
	is := func(names ...string) func(m3b10bCell) bool {
		return func(c m3b10bCell) bool { return slices.Contains(names, c.name) }
	}
	not := func(names ...string) func(m3b10bCell) bool {
		return func(c m3b10bCell) bool { return !slices.Contains(names, c.name) }
	}
	gateCells := is("--delete-data", "a keyring here", "a bucket recorded without CreatedAt")
	var refused error
	type row struct {
		name    string
		args    []string
		bucket  bool
		prepare func(t *testing.T, dir config.Dir)
		steps   []string
		asked   string
		want    func(t *testing.T, dir config.Dir, m m3b10cMode) m3b10cOutcome
		in      func(c m3b10bCell) bool
	}
	same := func(o m3b10cOutcome) func(*testing.T, config.Dir, m3b10cMode) m3b10cOutcome {
		return func(*testing.T, config.Dir, m3b10cMode) m3b10cOutcome { return o }
	}
	rows := []row{
		{name: "no operand", want: same(m3b10cUsage("release requires an instance name")), in: is("--delete-data")},
		{name: "two operands", args: []string{"prod", "prod"}, want: same(m3b10cUsage("release takes one instance name; got 2 arguments")), in: is("--delete-data")},
		{name: "an instance with no record", args: []string{"nope"}, want: same(m3b10cRefusal(`no such instance "nope"`, kindInternal, 1)), in: is("--delete-data")},
		{name: "a record naming staging and no identity route", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) { m3b10cMisnamedNoIdentity(t, dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1)), in: not(cert)},
		{name: "a record naming staging", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) { m3b10cMisnamed(t, dir, "prod") },
			want:    same(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)),
			in:      not()},
		{name: "a record naming staging whose identity config refuses", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
					m.Name = "staging"
					m.Identity.Pool = ""
					_, refused = config.CheckedIdentity(m)
				})
			},
			want: func(*testing.T, config.Dir, m3b10cMode) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgIdentityRefused, "prod", refused), kindCredentialMissing, 1)
			}, in: is(cert)},
		{name: "a writer on the uploaded-key route", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) { m3b10cWriterUploaded(t, dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)), in: not(cert)},
		{name: "no credentials.yaml", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) { m3b10cNoInstallerKey(t, dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1)), in: not(cert)},
		{name: "no writer keys", args: []string{"prod"},
			prepare: func(t *testing.T, dir config.Dir) { m3b10cRemoveWriterKeys(t, dir, "prod") },
			want:    same(m3b10cRefusal(m3b10cNoWriterKeys("prod"), kindCredentialMissing, 1)), in: is(cert)},
		{name: "a bucket on the certificate route", args: []string{"prod"}, bucket: true,
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				return gone(t, dir, refuse(errCredentialMissing, msgStorageReadFromM3b11, "prod"))
			}, in: is(cert)},
		{name: "a bucket and a blank installer key", args: []string{"prod"}, bucket: true,
			prepare: func(t *testing.T, dir config.Dir) { installedBlank(t, dir, "prod", "") },
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				return gone(t, dir, refuse(errCredentialMissing, msgInstallerKeyNone, "prod"))
			}, in: gateCells},
		{name: "a bucket and a refused token source", args: []string{"prod"}, steps: []string{read}, bucket: true,
			prepare: func(t *testing.T, dir config.Dir) {
				prev := storageTokensDefault
				storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
					if _, err := prev(src); err != nil {
						return nil, err
					}
					return nil, errRefusingDefault
				}
				t.Cleanup(func() { storageTokensDefault = prev })
			},
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				return gone(t, dir, errRefusingDefault)
			}, in: gateCells},
		{name: "a bucket another instance owns", args: []string{"prod"}, steps: []string{read}, bucket: true,
			prepare: func(t *testing.T, dir config.Dir) { ds.instance = "staging" },
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				_, err := storage.Open(t.Context(), storage.Options{Dir: dir, Instance: "prod", Tokens: standInTokens{}, Role: storage.RoleRead, WithoutKeyring: true})
				if err == nil {
					t.Fatal("a bucket another instance owns opened")
				}
				return m3b10cRefusal(fmt.Sprintf("inspect the storage for %q: %v; re-run once it can be reached, or the bucket may be left behind", "prod", err), kindInternal, 1)
			}, in: gateCells},
		{name: "a bucket whose listing fails", args: []string{"prod"}, steps: []string{read}, bucket: true,
			prepare: func(t *testing.T, dir config.Dir) { ds.listErr = errors.New("googleapi: Error 503: Backend Error") },
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				meta, err := dir.LoadInstanceMetadata("prod")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				_, err = datasphere.BucketUsage(t.Context(), ds, meta.Storage.Bucket)
				if err == nil {
					t.Fatal("the failing listing counted")
				}
				return m3b10cRefusal(fmt.Sprintf("count the stored objects for %q: %v; re-run once it can be reached", "prod", err), kindInternal, 1)
			}, in: gateCells},
		{name: "a bucket holding data", args: []string{"prod"}, steps: []string{read}, bucket: true,
			want: same(m3b10cUsage(`"prod" still holds 1 object(s) (10 B) in storage bucket farcast-prod-0badc0de.` + "\n" +
				"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.\n" +
				"Copy it out first with 'farcast storage cp -r prod: <dir>', or pass --delete-data to destroy it with the instance.")),
			in: is("a keyring here", "a bucket recorded without CreatedAt")},
		{name: "a keyring and no bucket recorded", args: []string{"prod"}, asked: warn,
			prepare: func(t *testing.T, dir config.Dir) { giveKeyring(t, dir, "prod") },
			in:      is("--delete-data", cert)},
		{name: "a bucket gone at its provider", args: []string{"prod"}, steps: []string{read}, asked: note, bucket: true,
			prepare: func(t *testing.T, dir config.Dir) { ds.absent = true }, in: gateCells},
		{name: "an empty bucket", args: []string{"prod"}, steps: []string{read}, asked: "About to PERMANENTLY destroy this instance:\n", bucket: true,
			prepare: func(t *testing.T, dir config.Dir) { clear(ds.objects) }, in: gateCells},
		{name: "no bucket recorded", args: []string{"prod"}, asked: "About to PERMANENTLY destroy this instance:\n",
			in: is("--delete-data", cert)},
	}
	for _, row := range rows {
		for _, c := range cells {
			if !row.in(c) {
				continue
			}
			if row.name == "a keyring and no bucket recorded" && c.name == "a keyring here" {
				continue
			}
			for _, mode := range m3b10cModes() {
				if row.asked != "" && (mode.yes || mode.consents) {
					continue
				}
				t.Run(row.name+"; "+c.name+"; "+mode.name, func(t *testing.T) {
					setInteractive(t, mode.terminal)
					_, _, _, dir := newInstallEnv(t, output.ModeHuman)
					recordInstance(t, dir, "prod", "gke")
					ds = nil
					if c.edit != nil {
						c.edit(t, dir)
					}
					if row.bucket && ds == nil {
						bucket(t, dir)
					}
					answers := newM3b10cAnswers(mode.answer("prod\n", "wrong\n"))
					journal := &teardownJournal{}
					m3b10bStorageTokens(t, journal, answers.bytesRead)
					if row.prepare != nil {
						row.prepare(t, dir)
					}
					var want m3b10cOutcome
					if row.asked == "" {
						want = row.want(t, dir, mode)
					}
					env, out, errb := testEnvBoth(dir, mode.output())
					env.In = answers
					flags := mode.flags()
					if c.deleteData {
						flags = append(flags, "--delete-data")
					}
					rc := withFlags(t, &releaseCommand{}, flags...)
					rc.openProvider = releaseOpener(&fakeProvider{}, journal, answers.bytesRead)
					atRead := ""
					answers.at = func() { atRead = errb.String() }
					before := treeOf(t, dir.Path())
					err := rc.Run(t.Context(), env, row.args)
					read := 0
					if row.asked != "" {
						shown := errb.String()
						switch {
						case mode.terminal:
							read = len("wrong\n")
							if err != nil || !strings.HasPrefix(shown, row.asked) || !strings.HasSuffix(shown, prompt+"Aborted.\n") || out.Len() != 0 ||
								atRead+"Aborted.\n" != shown {
								t.Errorf("%s = %s, printed %q and %q; want stderr from %q to the retype's prompt and Aborted.",
									row.name, m3b9dSaid(err), printable(out.String()), printable(shown), printable(row.asked))
							}
						default:
							want := m3b10cUsage(refusedHere)
							if row.asked != "About to PERMANENTLY destroy this instance:\n" {
								want.stderr = row.asked
							}
							m3b10cEnded(t, row.name, err, out, errb, want)
						}
					} else {
						m3b10cEnded(t, row.name, err, out, errb, want)
					}
					if n := answers.bytesRead(); n != read {
						t.Errorf("%s read %d bytes of the answer; want %d", row.name, n, read)
					}
					if got := m3b10bSteps(journal); !slices.Equal(got, row.steps) {
						t.Errorf("%s made %q; want %q", row.name, got, row.steps)
					}
					sameTree(t, row.name, before, treeOf(t, dir.Path()))
				})
			}
		}
	}
}
