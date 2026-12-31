package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

// ADR 0024 M3b.10, builder E: no storage write before consent, for every
// storage and secret command that writes and for release (test 37); the
// two scans that hold who reads the installer's key and what datasphere is
// opened with (test 39); and the step's texts and Usage, word for word
// (tests 40 and 41). No failure message here quotes a path, an email, a key
// or a drawn ID: what a command said is shown through printable. No test
// here reaches the GCS adapter: every record a session opens names a
// journaled fake registered for the test, and no test opens /dev/tty.

// m3b10eEvent is one thing a run did that TestNoStorageWriteBeforeConsent
// watches, in the order it did it: a resolution of the storage token seam
// ("storage"), an open of release's provider seam ("planck"), or one of
// Google's writes: a bucket ensured (EnsureBucket), an object written (Put;
// PutStream, which is also rekey's rewrite), an object or the bucket
// deleted (Delete, DeleteBucket), the cluster or the registry deleted
// (DeleteCluster, DeleteRegistry). A resolution or an open carries its role
// source's kind, its consent's kind and its scopes. Answered says the run's
// last answer had been read when it was made.
type m3b10eEvent struct {
	What     string
	Kind     roleSourceKind
	Consent  devicekey.ConsentKind
	Scopes   kube.Scopes
	Answered bool
}

func (e m3b10eEvent) String() string {
	when := "before the answer"
	if e.Answered {
		when = "after the answer"
	}
	if e.What == "storage" || e.What == "planck" {
		return fmt.Sprintf("%s %s/%d/%d %s", e.What, e.Kind, e.Consent, e.Scopes, when)
	}
	return e.What + " " + when
}

// m3b10eJournal is every event of one run, in order; answered says whether
// the run's last answer has been read.
type m3b10eJournal struct {
	mu       sync.Mutex
	events   []m3b10eEvent
	answered func() bool
}

func (j *m3b10eJournal) add(e m3b10eEvent) {
	e.Answered = j.answered != nil && j.answered()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, e)
}

// source journals a resolution or an open of src, as what.
func (j *m3b10eJournal) source(what string, src roleSource) {
	j.add(m3b10eEvent{What: what, Kind: src.Kind(), Consent: src.Consent().Kind(), Scopes: src.scopes()})
}

// write journals one of Google's writes.
func (j *m3b10eJournal) write(op string) { j.add(m3b10eEvent{What: op}) }

func (j *m3b10eJournal) got() []m3b10eEvent {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.events)
}

// m3b10eStorageTokens sets storageTokensDefault, for the rest of the test,
// to journal each resolution in j and then answer it: with resolveStorageTokens
// when resolve (the certificate route, whose federated writer resolves
// against a loopback federation and sends nothing), and with standInTokens
// otherwise, so no fixture key reaches kube.
func m3b10eStorageTokens(t *testing.T, j *m3b10eJournal, resolve bool) {
	t.Helper()
	prev := storageTokensDefault
	storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
		j.source("storage", src)
		if resolve {
			return resolveStorageTokens(src)
		}
		return standInTokens{}, nil
	}
	t.Cleanup(func() { storageTokensDefault = prev })
}

// m3b10eCloud is a storage provider whose every write is journaled before
// it is made of the provider it wraps.
type m3b10eCloud struct {
	datasphere.Provider
	j *m3b10eJournal
}

func (c m3b10eCloud) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	c.j.write("EnsureBucket")
	return c.Provider.EnsureBucket(ctx, spec)
}

func (c m3b10eCloud) Put(ctx context.Context, bucket string, obj datasphere.Object) error {
	c.j.write("Put")
	return c.Provider.Put(ctx, bucket, obj)
}

func (c m3b10eCloud) PutStream(ctx context.Context, bucket string, obj datasphere.StreamObject) error {
	c.j.write("PutStream")
	return c.Provider.PutStream(ctx, bucket, obj)
}

func (c m3b10eCloud) Delete(ctx context.Context, bucket, name string) error {
	c.j.write("Delete")
	return c.Provider.Delete(ctx, bucket, name)
}

func (c m3b10eCloud) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	c.j.write("DeleteBucket")
	return c.Provider.DeleteBucket(ctx, ref)
}

// m3b10eCloudFor registers inner, journaled in j, under a name unique to the
// test, and records it as name's storage provider in dir; with unrecorded
// the record names that provider and no bucket, so the writer's open mints
// one and records it.
func m3b10eCloudFor(t *testing.T, dir config.Dir, name string, inner datasphere.Provider, j *m3b10eJournal, unrecorded bool) {
	t.Helper()
	provider := fmt.Sprintf("m3b10e-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(datasphere.Config) (datasphere.Provider, error) { return m3b10eCloud{Provider: inner, j: j}, nil })
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		if unrecorded || m.Storage == nil {
			m.Storage = &config.Storage{}
		}
		m.Storage.Provider = provider
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// m3b10eProvider is release's planck provider, its deletes journaled.
type m3b10eProvider struct {
	*fakeProvider
	j *m3b10eJournal
}

func (p m3b10eProvider) DeleteCluster(ctx context.Context, ref planck.ClusterRef) error {
	p.j.write("DeleteCluster")
	return p.fakeProvider.DeleteCluster(ctx, ref)
}

func (p m3b10eProvider) DeleteRegistry(ctx context.Context, ref planck.RegistryRef) error {
	p.j.write("DeleteRegistry")
	return p.fakeProvider.DeleteRegistry(ctx, ref)
}

// m3b10eOpener is release's provider seam: each open journaled with its
// source, then made by inner, whose *fakeProvider is answered journaled.
func m3b10eOpener(j *m3b10eJournal, inner providerOpener) providerOpener {
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		j.source("planck", src)
		p, err := inner(meta, src)
		if err != nil {
			return nil, err
		}
		fp, ok := p.(*fakeProvider)
		if !ok {
			return nil, fmt.Errorf("test: the provider seam answered a %T, not a *fakeProvider", p)
		}
		return m3b10eProvider{fakeProvider: fp, j: j}, nil
	}
}

// m3b10eSetup is what a subject's setup is handed for one row: the output
// mode; the run's answers, read as stdin or, for secret set, as the
// controlling terminal; whether a controlling terminal opens (secret set);
// the row's flags; and the journal.
type m3b10eSetup struct {
	mode     output.Mode
	answers  *m3b10cAnswers
	terminal bool
	flags    []string
	j        *m3b10eJournal
}

// stdin is what a subject reading its answers on stdin is handed for the
// row: its answers; or, under --output json, a character device
// (devNullTerminal), which isTerminal takes for a terminal, so that with
// isInteractive at its default only the JSON rule can refuse the run (S-1,
// fix round 1).
func (s m3b10eSetup) stdin(t *testing.T) io.Reader {
	t.Helper()
	if s.mode == output.ModeJSON {
		return devNullTerminal(t)
	}
	return s.answers
}

// m3b10eRun is a subject set up for one row: its configuration directory,
// the run, the certificate route's identity log (nil on the
// Google-made-key route), and, when set, what a run given consent must
// have left behind.
type m3b10eRun struct {
	dir   config.Dir
	run   func(ctx context.Context) error
	log   *identityLog
	after func(t *testing.T, what string)
}

// m3b10eSubject is one command TestNoStorageWriteBeforeConsent holds, on
// one record: its answers that consent and decline; how many storage reads
// it makes before its question (R, sourceStorageRead), in every row that
// reaches its question or its refusal; how many times a run given consent
// resolves the storage writer and opens planck as the writer; and the
// Google writes such a run makes, each op's count.
type m3b10eSubject struct {
	name    string
	yes, no string
	reads   int
	writer  int
	planck  int
	writes  map[string]int
	setup   func(t *testing.T, s m3b10eSetup) m3b10eRun
}

// m3b10eKeyringMinted fails t unless name's keyring is in dir.
func m3b10eKeyringMinted(t *testing.T, what string, dir config.Dir, name string) {
	t.Helper()
	ok, err := dir.InstanceKeyringExists(name)
	if err != nil || !ok {
		t.Errorf("%s left no keyring on this machine; want it minted after the consent", what)
	}
}

// m3b10eUpload is storage cp's upload to "prod" on the Google-made-key
// route, newDataEnv's, its keyring not yet minted: of one file, to a record
// that names its storage provider and no bucket, so the writer's open
// records a bucket in metadata.yaml and mints keys.yaml; or, with recursive,
// of a directory of two files, to the recorded bucket, recorded without its
// CreatedAt, so the writer's open mints keys.yaml (since the operator's
// decision D8, fix round 9, an upload to a created bucket with no keyring
// here is refused before its question).
func m3b10eUpload(recursive bool) func(t *testing.T, s m3b10eSetup) m3b10eRun {
	return func(t *testing.T, s m3b10eSetup) m3b10eRun {
		t.Helper()
		env, _, _, dir, f := newDataEnv(t, s.mode)
		m3b10eCloudFor(t, dir, "prod", f, s.j, !recursive)
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
		m3b10eStorageTokens(t, s.j, false)
		env.In = s.stdin(t)
		src, dst, flags := m3b10cLocal(t, "q3.csv", []byte("quarterly\n")), "prod:app/q3.csv", s.flags
		if recursive {
			src, dst, flags = t.TempDir(), "prod:app/reports/", append([]string{"-r"}, s.flags...)
			for _, name := range []string{"a.csv", "b.csv"} {
				if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o600); err != nil {
					t.Fatal("a local file could not be written")
				}
			}
		}
		cmd := withFlags(t, &storageCpCommand{}, flags...)
		return m3b10eRun{dir: dir,
			run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{src, dst}) },
			after: func(t *testing.T, what string) {
				t.Helper()
				m3b10eKeyringMinted(t, what, dir, "prod")
				if recursive {
					return
				}
				meta, err := dir.LoadInstanceMetadata("prod")
				if err != nil || meta.Storage == nil || meta.Storage.Bucket == "" || meta.Storage.CreatedAt.IsZero() {
					t.Errorf("%s left the record naming no created bucket; want one minted and recorded after the consent", what)
				}
			}}
	}
}

// m3b10eCertificateUpload is storage cp's upload of one file to "atlas", on
// the certificate route (googleRouteRecord's), its storage resolved for
// real over a loopback federation that sends nothing.
func m3b10eCertificateUpload(t *testing.T, s m3b10eSetup) m3b10eRun {
	t.Helper()
	dir, _ := m3b9aRecord(t, config.RouteCertificate)
	m3b10eCloudFor(t, dir, "atlas", newDataCloud("atlas"), s.j, false)
	m3b10eStorageTokens(t, s.j, true)
	log := useCertificateSeams(t, kubetest.NewFederation(t))
	env, _, _ := testEnvBoth(dir, s.mode)
	env.In = s.stdin(t)
	src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
	cmd := withFlags(t, &storageCpCommand{}, s.flags...)
	return m3b10eRun{dir: dir, log: log,
		run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{src, "atlas:app/q3.csv"}) }}
}

// m3b10eSecretSet is secret set --from-file of apps/api's TOKEN: on
// newDataEnv's "prod", the application's scope minted; or, with
// certificate, on googleRouteRecord's "atlas", resolved for real over a
// loopback federation. Its question is asked on the controlling terminal,
// the run's answers, when it opens (terminal); stdin is never read.
func m3b10eSecretSet(certificate bool) func(t *testing.T, s m3b10eSetup) m3b10eRun {
	return func(t *testing.T, s m3b10eSetup) m3b10eRun {
		t.Helper()
		var env *Env
		var dir config.Dir
		var inner datasphere.Provider
		var log *identityLog
		name := "prod"
		if certificate {
			name = "atlas"
			dir, _ = m3b9aRecord(t, config.RouteCertificate)
			m3b10cAddScope(t, dir, name, "apps", "api")
			inner = newDataCloud(name)
			log = useCertificateSeams(t, kubetest.NewFederation(t))
			env, _, _ = testEnvBoth(dir, s.mode)
		} else {
			var f *dataCloud
			env, _, _, dir, f = newDataEnv(t, s.mode)
			mintAppScopes(t, env, "apps", "api")
			inner = f
		}
		m3b10eCloudFor(t, dir, name, inner, s.j, false)
		m3b10eStorageTokens(t, s.j, certificate)
		env.In = strings.NewReader("")
		if s.terminal {
			controllingTerminalFor(t, s.answers, nil)
		} else {
			controllingTerminalFor(t, nil, errNoControllingTerminal)
		}
		value := m3b10cLocal(t, "value", []byte("s3cret"))
		cmd := withFlags(t, &secretSetCommand{}, append([]string{"--from-file", value}, s.flags...)...)
		return m3b10eRun{dir: dir, log: log,
			run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{name, "apps/api", "TOKEN"}) }}
	}
}

// m3b10eRm is storage rm on newDataEnv's "prod", seeded with a/1, a/2 and
// b/1: of the key a/1, or, with recursive, of the prefix a/.
func m3b10eRm(recursive bool) func(t *testing.T, s m3b10eSetup) m3b10eRun {
	return func(t *testing.T, s m3b10eSetup) m3b10eRun {
		t.Helper()
		env, _, _, dir, f := newDataEnv(t, s.mode)
		seedData(t, dataSession(t, env), map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2"), "b/1": []byte("3")})
		m3b10eCloudFor(t, dir, "prod", f, s.j, false)
		m3b10eStorageTokens(t, s.j, false)
		env.In = s.stdin(t)
		flags, operand := s.flags, "prod:a/1"
		if recursive {
			flags, operand = append([]string{"-r"}, s.flags...), "prod:a/"
		}
		cmd := withFlags(t, &storageRmCommand{}, flags...)
		return m3b10eRun{dir: dir, run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{operand}) }}
	}
}

// m3b10eSecretRm is secret rm of apps/api's TOKEN, stored, on newDataEnv's
// "prod".
func m3b10eSecretRm(t *testing.T, s m3b10eSetup) m3b10eRun {
	t.Helper()
	env, _, _, dir, f := newDataEnv(t, s.mode)
	mintAppScopes(t, env, "apps", "api")
	const key = "app/apps/api/secrets/TOKEN"
	if err := spaceFor(t, dataSession(t, env), key).Write(t.Context(), key, []byte("hunter2")); err != nil {
		stepFailed(t, "store.Write", err)
	}
	m3b10eCloudFor(t, dir, "prod", f, s.j, false)
	m3b10eStorageTokens(t, s.j, false)
	env.In = s.stdin(t)
	cmd := withFlags(t, &secretRmCommand{}, s.flags...)
	return m3b10eRun{dir: dir, run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{"prod", "apps/api", "TOKEN"}) }}
}

// m3b10eRekey is storage key rekey of rekeyInstance's "prod" (demo/alpha's
// and demo/beta's objects, and one the master wrote under alpha's prefix),
// rotated, its keyholder's replicas holding the new keys: three objects to
// rewrite.
func m3b10eRekey(t *testing.T, s m3b10eSetup) m3b10eRun {
	t.Helper()
	env, _, dir, f, before := rekeyInstance(t)
	master, err := datasphere.NewStore(f, testBucket, before)
	if err != nil {
		stepFailed(t, "datasphere.NewStore", err)
	}
	if err := master.Write(t.Context(), "app/demo/alpha/legacy", []byte("written by the operator before alpha existed")); err != nil {
		stepFailed(t, "master.Write", err)
	}
	kh := &fakeStateKeyholder{phase: "unsealed"}
	mustRotate(t, env, "prod", kh)
	env.Printer.Mode = s.mode
	m3b10eCloudFor(t, dir, "prod", f, s.j, false)
	m3b10eStorageTokens(t, s.j, false)
	env.In = s.stdin(t)
	cmd := withFlags(t, &keyRekeyCommand{}, s.flags...)
	cmd.newKeyholder = openerFor(kh)
	return m3b10eRun{dir: dir, run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{"prod"}) }}
}

// m3b10eRelease is release of recordInstance's "prod" on the Google-made-key
// route, its provider a journaled fake: with no bucket (sizes nil), with an
// empty bucket (sizes empty), or with a bucket holding sizes' objects, under
// --delete-data.
func m3b10eRelease(sizes []int) func(t *testing.T, s m3b10eSetup) m3b10eRun {
	return func(t *testing.T, s m3b10eSetup) m3b10eRun {
		t.Helper()
		env, _, _, dir := newInstallEnv(t, s.mode)
		fp := &fakeProvider{}
		recordInstance(t, dir, "prod", registerFake(t, fp))
		flags := s.flags
		if sizes != nil {
			if len(sizes) > 0 {
				flags = append([]string{"--delete-data"}, flags...)
			}
			m3b10eCloudFor(t, dir, "prod", giveStorage(t, dir, "prod", sizes...), s.j, false)
		}
		m3b10eStorageTokens(t, s.j, false)
		env.In = s.stdin(t)
		cmd := withFlags(t, &releaseCommand{}, flags...)
		cmd.openProvider = m3b10eOpener(s.j, func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil })
		return m3b10eRun{dir: dir, run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{"prod"}) }}
	}
}

// m3b10eCertificateRelease is release of "atlas" on the certificate route,
// its record naming no bucket (m3b10bCertificateRecord's), planck opened
// through the real opener with the federated writer, over a loopback
// federation that sends nothing.
func m3b10eCertificateRelease(t *testing.T, s m3b10eSetup) m3b10eRun {
	t.Helper()
	dir, _, _, _, log, _ := m3b10bCertificateRecord(t, false)
	m3b10eStorageTokens(t, s.j, true)
	env, _, _ := testEnvBoth(dir, s.mode)
	env.In = s.stdin(t)
	cmd := withFlags(t, &releaseCommand{}, s.flags...)
	cmd.openProvider = m3b10eOpener(s.j, defaultProviderOpener)
	return m3b10eRun{dir: dir, log: log, run: func(ctx context.Context) error { return cmd.Run(ctx, env, []string{"atlas"}) }}
}

// m3b10eSubjects are the commands that write storage or tear an instance
// down, each on the records test 37 runs it on.
func m3b10eSubjects() []m3b10eSubject {
	teardown := map[string]int{"DeleteCluster": 1, "DeleteRegistry": 1}
	withBucket := map[string]int{"DeleteCluster": 1, "DeleteRegistry": 1, "DeleteBucket": 1}
	return []m3b10eSubject{
		{name: "storage cp; an upload of one file; the record naming no bucket", yes: "y\n", no: "n\n", writer: 1,
			writes: map[string]int{"EnsureBucket": 1, "PutStream": 1}, setup: m3b10eUpload(false)},
		{name: "storage cp -r; an upload of two files", yes: "y\n", no: "n\n", writer: 1,
			writes: map[string]int{"EnsureBucket": 1, "PutStream": 2}, setup: m3b10eUpload(true)},
		{name: "storage cp; an upload on the certificate route", yes: "y\n", no: "n\n", writer: 1,
			writes: map[string]int{"EnsureBucket": 1, "PutStream": 1}, setup: m3b10eCertificateUpload},
		{name: "secret set --from-file", yes: "y\n", no: "n\n", writer: 1,
			writes: map[string]int{"EnsureBucket": 1, "Put": 1}, setup: m3b10eSecretSet(false)},
		{name: "secret set --from-file on the certificate route", yes: "y\n", no: "n\n", writer: 1,
			writes: map[string]int{"EnsureBucket": 1, "Put": 1}, setup: m3b10eSecretSet(true)},
		{name: "storage rm; one key", yes: "1\n", no: "9\n", reads: 1, writer: 1,
			writes: map[string]int{"Delete": 1}, setup: m3b10eRm(false)},
		{name: "storage rm -r", yes: "2\n", no: "9\n", reads: 1, writer: 1,
			writes: map[string]int{"Delete": 2}, setup: m3b10eRm(true)},
		{name: "secret rm", yes: "TOKEN\n", no: "NOPE\n", reads: 1, writer: 1,
			writes: map[string]int{"Delete": 1}, setup: m3b10eSecretRm},
		{name: "storage key rekey", yes: "y\n", no: "n\n", reads: 1, writer: 1,
			writes: map[string]int{"PutStream": 3}, setup: m3b10eRekey},
		{name: "release; no bucket", yes: "prod\n", no: "wrong\n", planck: 1,
			writes: teardown, setup: m3b10eRelease(nil)},
		{name: "release; an empty bucket", yes: "prod\n", no: "wrong\n", writer: 1, planck: 1,
			writes: withBucket, setup: m3b10eRelease([]int{})},
		{name: "release --delete-data; a bucket holding data", yes: "prod\n", no: "wrong\n", writer: 1, planck: 1,
			writes: withBucket, setup: m3b10eRelease([]int{10})},
		{name: "release; no bucket; on the certificate route", yes: "atlas\n", no: "wrong\n", planck: 1,
			writes: teardown, setup: m3b10eCertificateRelease},
	}
}

// m3b10eRow is one way test 37 runs a subject: its answer, when it asks
// (decline or consent); whether a terminal is there (isInteractive, and
// secret set's controlling terminal); --output json, which leaves
// isInteractive at its default and, for a subject that reads stdin, hands
// it a character device (m3b10eSetup.stdin); --yes; the writer's consent
// the row gives (0 for none); and whether it is refused as a usage error,
// exit 2.
type m3b10eRow struct {
	name     string
	answer   func(s m3b10eSubject) string
	terminal bool
	json     bool
	yes      bool
	consent  devicekey.ConsentKind
	usage    bool
}

func m3b10eRows() []m3b10eRow {
	return []m3b10eRow{
		{name: "answered no", answer: func(s m3b10eSubject) string { return s.no }, terminal: true},
		{name: "no terminal", usage: true},
		{name: "--output json without --yes", terminal: true, json: true, usage: true},
		{name: "--yes", yes: true, consent: devicekey.ConsentYes},
		{name: "answered yes", answer: func(s m3b10eSubject) string { return s.yes }, terminal: true, consent: devicekey.ConsentAnswered},
	}
}

// m3b10eHolds fails t unless the run's events keep test 37's rules: every
// storage read (sourceStorageRead) is resolved with no consent and Cloud
// Storage's scopes, before any answer, as many times as s reads; no other
// kind but the writer's is resolved, and planck is opened as the writer
// alone; a row that gives no consent resolves no writer, opens no planck
// and makes no Google write; and a row that gives it resolves the storage
// writer and opens planck s's number of times, at most once each, each
// with the row's consent and its consumer's scopes (Cloud Storage's for
// storage, Artifact Registry's for planck), and makes exactly s's writes,
// every writer and every write after its last answer when it asks.
func m3b10eHolds(t *testing.T, what string, s m3b10eSubject, row m3b10eRow, events []m3b10eEvent) {
	t.Helper()
	asks := row.answer != nil
	reads, storageW, planckW := 0, 0, 0
	writes := map[string]int{}
	writer := func(e m3b10eEvent, scopes kube.Scopes) {
		switch {
		case row.consent == 0:
			t.Errorf("%s opened the writer (%s), giving no consent", what, e)
		case e.Consent != row.consent || e.Scopes != scopes:
			t.Errorf("%s opened the writer as %s; want consent %d and scopes %d", what, e, row.consent, scopes)
		case asks && !e.Answered:
			t.Errorf("%s opened the writer (%s) before its last answer was read", what, e)
		}
	}
	for _, e := range events {
		switch e.What {
		case "storage":
			switch e.Kind {
			case sourceStorageRead:
				reads++
				if e.Consent != 0 || e.Scopes != kube.ScopesStorage || e.Answered {
					t.Errorf("%s resolved the storage read as %s; want it with no consent and Cloud Storage's scopes, before any answer", what, e)
				}
			case sourceWriter:
				storageW++
				writer(e, kube.ScopesStorage)
			default:
				t.Errorf("%s resolved the storage token seam as %s; want the storage read or the writer", what, e)
			}
		case "planck":
			planckW++
			if e.Kind != sourceWriter {
				t.Errorf("%s opened planck as %s; want the writer", what, e)
			}
			writer(e, kube.ScopesRegistry)
		default:
			writes[e.What]++
			switch {
			case row.consent == 0:
				t.Errorf("%s made %s, giving no consent", what, e)
			case asks && !e.Answered:
				t.Errorf("%s made %s", what, e)
			}
		}
	}
	wantReads := s.reads
	if row.yes {
		// Under --yes a delete reads as the writer, in its one session (ADR
		// 0024 M3b.11, E2).
		wantReads = 0
	}
	if reads != wantReads {
		t.Errorf("%s resolved the storage read %d times; want %d, before its question", what, reads, wantReads)
	}
	if row.consent == 0 {
		if storageW+planckW != 0 || len(writes) != 0 {
			t.Errorf("%s resolved the storage writer %d times, opened planck %d times and made %v; want none of them, giving no consent",
				what, storageW, planckW, writes)
		}
		return
	}
	if storageW != s.writer || planckW != s.planck {
		t.Errorf("%s resolved the storage writer %d times and opened planck %d times; want %d and %d, at most once per consumer",
			what, storageW, planckW, s.writer, s.planck)
	}
	if !maps.Equal(writes, s.writes) {
		t.Errorf("%s made %v; want %v, after its consent", what, writes, s.writes)
	}
}

// Test 37 (ADR 0024 M3b.10; beside TestNoGoogleWriteBeforeConsent): no
// storage write before consent. Each command that writes storage or tears
// an instance down (storage cp's upload of one file and of a directory,
// secret set --from-file, storage rm of one key and of a prefix, secret rm,
// storage key rekey, and release with no bucket, with an empty bucket and
// with a bucket holding data under --delete-data), on the Google-made-key
// route, and storage cp's upload, secret set and release with no bucket on
// the certificate route too, is run answered no (secret set on its
// controlling terminal), with no terminal, under --output json without
// --yes, under --yes, and answered yes. Every resolution of the storage
// token seam, every open of release's provider seam, and every Google write
// (a bucket ensured, an object written, rewritten or deleted, the bucket,
// the cluster or the registry deleted) is journaled with whether the last
// answer had been read; and the configuration directory, where a bucket's
// mint is recorded in metadata.yaml and the keyring minted as keys.yaml, is
// read as the answer starts to be read. Before the last answer no writer
// is resolved or opened, no Google write is made and nothing local has
// changed; answered no, with no terminal or under --output json without
// --yes, none of them is at all, nothing local changes, and the latter two
// are usage errors that read no answer; under --yes or answered yes, the
// storage writer and planck are each opened at most once, with that consent
// (ConsentYes, ConsentAnswered) and their consumer's scopes (Cloud
// Storage's, Artifact Registry's), and the command's writes are made, after
// the answer when it asks. Every storage read is resolved with no consent
// and Cloud Storage's scopes before any answer, the deletes' but under
// --yes, which read as the writer (ADR 0024 M3b.11, E2); release's
// recordInstance records no reader, so its count is the writer's, after
// the answer, in the session the bucket is deleted through (N11). On the
// certificate route the
// writer's keys are not opened before the last answer, never in a row that
// gives no consent, and once, with the row's consent, in one that gives it.
func TestNoStorageWriteBeforeConsent(t *testing.T) {
	for _, s := range m3b10eSubjects() {
		for _, row := range m3b10eRows() {
			what := s.name + "; " + row.name
			t.Run(what, func(t *testing.T) {
				if !row.json {
					setInteractive(t, row.terminal)
				}
				asks := row.answer != nil
				// A row that does not ask still has a consenting line waiting,
				// which it must never read.
				line := s.yes
				if asks {
					line = row.answer(s)
				}
				answers := newM3b10cAnswers(line)
				j := &m3b10eJournal{answered: func() bool { return asks && answers.bytesRead() >= len(line) }}
				mode := output.ModeHuman
				if row.json {
					mode = output.ModeJSON
				}
				var flags []string
				if row.yes {
					flags = []string{"--yes"}
				}
				r := s.setup(t, m3b10eSetup{mode: mode, answers: answers, terminal: row.terminal, flags: flags, j: j})
				before := treeOf(t, r.dir.Path())
				var atAnswer map[string]string
				var writersAtAnswer []identityCall
				answers.at = func() {
					atAnswer = treeOf(t, r.dir.Path())
					if r.log != nil {
						writersAtAnswer = writerCalls(r.log)
					}
				}

				err := r.run(t.Context())
				switch {
				case row.usage && exitCodeOf(err) != 2:
					t.Errorf("%s = %s (exit %d); want a usage error, exit 2", what, m3b9dSaid(err), exitCodeOf(err))
				case !row.usage && err != nil:
					t.Fatalf("%s: %s (kind %s)", what, m3b9dSaid(err), kindOf(classified(err)))
				}
				switch {
				case asks && (atAnswer == nil || answers.bytesRead() != len(line)):
					t.Errorf("%s read %d bytes of its answer; want its question asked and all %d read", what, answers.bytesRead(), len(line))
				case !asks && answers.bytesRead() != 0:
					t.Errorf("%s read %d bytes of its terminal; want no question asked", what, answers.bytesRead())
				}
				m3b10eHolds(t, what, s, row, j.got())
				if asks && atAnswer != nil {
					sameTree(t, what+", before its last answer", before, atAnswer)
				}
				if row.consent == 0 {
					sameTree(t, what, before, treeOf(t, r.dir.Path()))
				} else if r.after != nil {
					r.after(t, what)
				}
				if r.log == nil {
					return
				}
				if len(writersAtAnswer) != 0 {
					t.Errorf("%s opened the writer's keys before its last answer: %+v", what, writersAtAnswer)
				}
				if row.consent == 0 {
					noWriterOpened(t, what, r.log)
				} else {
					writerOpenedWith(t, what, r.log, row.consent)
				}
			})
		}
	}
}

// installerKeyScanDir is the tree the installer-key scan holds: the shipped
// files under farsight/cli/ (planckScanFiles), farcast's command and the
// CLI's own packages, config's among them, where credentials.yaml is read.
//
// The watched names, and how each counts (ADR 0024 M3b.10, §4.1): a
// selector's name for LoadInstanceCredentials, InstanceCredentialsExist and
// a read of ServiceAccountKey; a bare identifier for loadInstallerKey; and a
// composite literal's key for a write of ServiceAccountKey. Since M3b.11
// (§5's reader-key watch) the scan watches reader.key too, the credential
// every storage and plan read presents on the uploaded-key route: a
// selector's name for LoadReaderKey.
const (
	watchLoadCredentials  = "LoadInstanceCredentials"
	watchInstallerKey     = "loadInstallerKey"
	watchKeyRead          = "ServiceAccountKey read"
	watchKeyWritten       = "ServiceAccountKey written"
	watchCredentialsExist = "InstanceCredentialsExist"
	watchReaderKey        = "LoadReaderKey"
)

// installerKeyRule is one site a watched name may be at: the name, the
// site as "<path>:<function>", and, for an exception that expires, the
// step that removes it and why ("" for a site that stays).
type installerKeyRule struct {
	watch, site, until string
}

// installerKeyAllowed are the sites that may read or write the installer's
// key (ADR 0024 M3b.10, §4.1). Each that expires must still hold: an entry
// whose site no longer does is stale, and the scan says so.
var installerKeyAllowed = []installerKeyRule{
	{watchLoadCredentials, "farsight/cli/internal/cli/clusterref.go:loadInstallerKey", ""},
	{watchInstallerKey, "farsight/cli/internal/cli/identity.go:installerKeyCredential", ""},
	{watchKeyRead, "farsight/cli/internal/config/instance.go:Dir.LoadInstanceCredentials", ""},
	{watchKeyRead, "farsight/cli/internal/cli/identity.go:installerKeyCredential", ""},
	// ADR 0024 M3b.14 (H2): fallback 3's Google-made key, staged in the
	// pending entry, from which the hand-off moves it into the instance.
	{watchKeyWritten, "farsight/cli/internal/cli/install.go:stageGoogleMadeKey", ""},
	{watchKeyWritten, "farsight/cli/internal/rehearsal/layout.go:makeLayout", ""},
	{watchCredentialsExist, "farsight/cli/internal/cli/identity.go:writerKeyHere", ""},
	// ADR 0024 M3b.12: instances tells the roles this machine holds keys
	// for by stats, credentials.yaml's among them (heldRoles).
	{watchCredentialsExist, "farsight/cli/internal/cli/instances.go:installerKeyHere", ""},
	{watchReaderKey, "farsight/cli/internal/cli/identity.go:uploadedReaderCredential", ""},
	{watchReaderKey, "farsight/cli/internal/cli/readerinit.go:renderReaderScript", ""},
}

// installerKeyFloor are the sites the scan must see, or it is not seeing the
// calls: loadInstallerKey's call in installerKeyCredential,
// LoadInstanceCredentials' in loadInstallerKey, and, since ADR 0024 M3b.11,
// LoadReaderKey's in uploadedReaderCredential, the reader's open on the
// uploaded-key route.
var installerKeyFloor = []installerKeyRule{
	installerKeyAllowed[0],
	installerKeyAllowed[1],
	{watchReaderKey, "farsight/cli/internal/cli/identity.go:uploadedReaderCredential", ""},
}

// installerKeyBroken is the scan's words for a site no rule allows: the
// reader's key has its own.
func installerKeyBroken(watch string) string {
	if watch == watchReaderKey {
		return "only the reader's open and reader init's script read reader.key"
	}
	return "only the role sources read the installer's key, and only install and the rehearsal write it"
}

// installerKeySite is one place a file names a watched name: the name, the
// function it is in (Recv.Name for a method, without its star, and
// "<file scope>" outside any function) and its line.
type installerKeySite struct {
	watch, fn string
	line      int
}

// installerKeySites lists each place file names a watched name. The scan
// has no type information, so any selector of a watched selector name
// counts (a call, a method value, a method expression, on any type), and
// any bare identifier of loadInstallerKey (a call, a value, a local
// alias's right-hand side) but a composite literal's key; ServiceAccountKey
// as a composite literal's key is a write. A declaration is never a site: a
// function's or a method's own name, a struct field's, a parameter's, a
// var's or a const's, a type's, or a name a := declares. Comments and
// string literals hold no identifiers.
func installerKeySites(fset *token.FileSet, file *ast.File) []installerKeySite {
	declared := map[*ast.Ident]bool{}
	keys := map[*ast.Ident]bool{}
	sels := map[*ast.Ident]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			declared[n.Name] = true
		case *ast.Field:
			for _, id := range n.Names {
				declared[id] = true
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				declared[id] = true
			}
		case *ast.TypeSpec:
			declared[n.Name] = true
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, x := range n.Lhs {
					if id, ok := x.(*ast.Ident); ok {
						declared[id] = true
					}
				}
			}
		case *ast.KeyValueExpr:
			if id, ok := n.Key.(*ast.Ident); ok {
				keys[id] = true
			}
		case *ast.SelectorExpr:
			sels[n.Sel] = true
		}
		return true
	})
	var sites []installerKeySite
	for _, decl := range file.Decls {
		fn := "<file scope>"
		if d, ok := decl.(*ast.FuncDecl); ok {
			fn = d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				fn = installerKeyReceiver(d.Recv.List[0].Type) + "." + fn
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			at := func(watch string) {
				sites = append(sites, installerKeySite{watch: watch, fn: fn, line: fset.Position(n.Pos()).Line})
			}
			switch n := n.(type) {
			case *ast.SelectorExpr:
				switch n.Sel.Name {
				case watchLoadCredentials, watchCredentialsExist, watchReaderKey:
					at(n.Sel.Name)
				case "ServiceAccountKey":
					at(watchKeyRead)
				}
			case *ast.KeyValueExpr:
				if id, ok := n.Key.(*ast.Ident); ok && id.Name == "ServiceAccountKey" {
					at(watchKeyWritten)
				}
			case *ast.Ident:
				if n.Name == watchInstallerKey && !declared[n] && !keys[n] && !sels[n] {
					at(watchInstallerKey)
				}
			}
			return true
		})
	}
	return sites
}

// installerKeyReceiver is a method receiver's type name, without its star
// or its type parameters.
func installerKeyReceiver(x ast.Expr) string {
	for {
		switch e := x.(type) {
		case *ast.StarExpr:
			x = e.X
		case *ast.IndexExpr:
			x = e.X
		case *ast.IndexListExpr:
			x = e.X
		case *ast.Ident:
			return e.Name
		default:
			return "?"
		}
	}
}

// staleInstallerKeyRules are the exceptions of installerKeyAllowed that
// expire and that the scan no longer saw: each must go, at its step.
func staleInstallerKeyRules(seen map[[2]string]bool) []installerKeyRule {
	var stale []installerKeyRule
	for _, r := range installerKeyAllowed {
		if r.until != "" && !seen[[2]string{r.watch, r.site}] {
			stale = append(stale, r)
		}
	}
	return stale
}

// Test 39, the installer-key scan (ADR 0024 M3b.10, §4.1; M3b.11): only the
// writer's open reads the installer's key. The scan parses every shipped
// file under farsight/cli/ and holds each place it names
// LoadInstanceCredentials, loadInstallerKey, InstanceCredentialsExist or
// ServiceAccountKey to the sites installerKeyAllowed names: config's own
// load, loadInstallerKey's call of it, the writer on the Google-made-key
// route after consent (installerKeyCredential), writerKeyHere's stat and,
// since M3b.12, instances' (installerKeyHere), and install's and the
// rehearsal's writes. Since M3b.11 the plan's and the
// storage reads' role sources are the reader's, and read it nowhere; and
// the scan holds LoadReaderKey, the read of reader.key, to the reader's
// open on the uploaded-key route (uploadedReaderCredential) and reader
// init's script (renderReaderScript), each of which stays. Every other site
// fails; a site that expires must still hold, or the scan says to remove
// it. It must parse at least 100 files and see the sites installerKeyFloor
// names: loadInstallerKey's call in installerKeyCredential,
// LoadInstanceCredentials' in loadInstallerKey and LoadReaderKey's in
// uploadedReaderCredential.
func TestOnlyTheRoleSourcesReadTheInstallerKey(t *testing.T) {
	root := ambientScanRoot(t)
	files, err := planckScanFiles(root)
	if err != nil {
		t.Fatal("the walk of the module failed (its error, which names a path, is not quoted)")
	}
	if len(files) < 100 {
		t.Fatalf("the scan found %d shipped files under %s, want at least 100: it is not walking the tree", len(files), planckScanDir)
	}
	allowed := map[[2]string]bool{}
	for _, r := range installerKeyAllowed {
		allowed[[2]string{r.watch, r.site}] = true
	}
	seen := map[[2]string]bool{}
	fset := token.NewFileSet()
	for _, rel := range files {
		file, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s does not parse (its error, which names its absolute path, is not quoted)", rel)
		}
		for _, s := range installerKeySites(fset, file) {
			k := [2]string{s.watch, rel + ":" + s.fn}
			seen[k] = true
			if !allowed[k] {
				t.Errorf("%s:%d: %s in %s: %s", rel, s.line, s.watch, s.fn, installerKeyBroken(s.watch))
			}
		}
	}
	for _, r := range staleInstallerKeyRules(seen) {
		t.Errorf("%s no longer names %s; remove it from installerKeyAllowed (%s)", r.site, r.watch, r.until)
	}
	for _, r := range installerKeyFloor {
		if !seen[[2]string{r.watch, r.site}] {
			t.Errorf("the scan did not see %s in %s: it is not seeing the calls", r.watch, r.site)
		}
	}
}

// The installer-key scan's self-test: every form §4.1 names is seen, under
// the function it is in, and nothing else is: a call, a method value and a
// method expression of LoadInstanceCredentials; loadInstallerKey called in
// a closure, in another function and through a local alias; a selector read
// of ServiceAccountKey, a literal's key, the two together, and a read on
// another type, which counts, the scan having no types; a call and a method
// value of LoadReaderKey (ADR 0024 M3b.11, §5), and not LoadNextReaderKey;
// and none of a doc comment, a string literal, or the declarations of each
// name. A site of LoadReaderKey no rule allows is told in its own words. An
// exception that expires is stale once its site is not seen, and one that
// stays never is: since ADR 0024 M3b.14, whose install's write of the key
// stays (fallback 3's stage), none expires, so with nothing seen none is
// stale, and with every site seen none is either.
func TestTheInstallerKeyScanSeesEveryForm(t *testing.T) {
	var expiring []string
	every := map[[2]string]bool{}
	for _, r := range installerKeyAllowed {
		every[[2]string{r.watch, r.site}] = true
		if r.until != "" {
			expiring = append(expiring, r.watch+" in "+r.site)
		}
	}
	var stale []string
	for _, r := range staleInstallerKeyRules(map[[2]string]bool{}) {
		stale = append(stale, r.watch+" in "+r.site)
	}
	if len(expiring) != 0 || !slices.Equal(stale, expiring) {
		t.Errorf("with nothing seen the stale exceptions are %q; want those that expire, %q, and none expires", stale, expiring)
	}
	if got := staleInstallerKeyRules(every); len(got) != 0 {
		t.Errorf("with every site seen %d exceptions are stale; want none", len(got))
	}

	for name, c := range map[string]struct {
		src  string
		want []string // each site, as "<watch> in <function>"
	}{
		"a call of LoadInstanceCredentials":       {"func f(d config.Dir) { d.LoadInstanceCredentials(n) }\n", []string{"LoadInstanceCredentials in f"}},
		"its method value":                        {"func f(d config.Dir) { g := d.LoadInstanceCredentials; g(n) }\n", []string{"LoadInstanceCredentials in f"}},
		"its method expression":                   {"var g = config.Dir.LoadInstanceCredentials\n", []string{"LoadInstanceCredentials in <file scope>"}},
		"in a method, named without its star":     {"func (c *installCommand) Run() { c.dir.LoadInstanceCredentials(n) }\n", []string{"LoadInstanceCredentials in installCommand.Run"}},
		"loadInstallerKey in a closure":           {"func f() { g := func() { loadInstallerKey(d, n) }; g() }\n", []string{"loadInstallerKey in f"}},
		"loadInstallerKey in another function":    {"func f() {}\nfunc h() { _, _ = loadInstallerKey(d, n) }\n", []string{"loadInstallerKey in h"}},
		"loadInstallerKey through a local alias":  {"func f() { k := loadInstallerKey; k(d, n) }\n", []string{"loadInstallerKey in f"}},
		"a selector read of ServiceAccountKey":    {"func f(c *config.InstanceCredentials) string { return c.ServiceAccountKey }\n", []string{"ServiceAccountKey read in f"}},
		"a literal's key":                         {"var c = config.InstanceCredentials{ServiceAccountKey: k}\n", []string{"ServiceAccountKey written in <file scope>"}},
		"the two together":                        {"func f(c T) T { return T{ServiceAccountKey: c.ServiceAccountKey} }\n", []string{"ServiceAccountKey written in f", "ServiceAccountKey read in f"}},
		"ServiceAccountKey on another type":       {"func f(o other.Thing) string { return o.ServiceAccountKey }\n", []string{"ServiceAccountKey read in f"}},
		"a stat of credentials.yaml":              {"func (Dir) g() { d.InstanceCredentialsExist(n) }\n", []string{"InstanceCredentialsExist in Dir.g"}},
		"a doc comment and a string literal":      {"// f: LoadInstanceCredentials loadInstallerKey ServiceAccountKey InstanceCredentialsExist\nfunc f() { _ = \"LoadInstanceCredentials loadInstallerKey ServiceAccountKey InstanceCredentialsExist\" }\n", nil},
		"loadInstallerKey's declaration":          {"func loadInstallerKey() {}\n", nil},
		"LoadInstanceCredentials' declaration":    {"func (Dir) LoadInstanceCredentials() {}\n", nil},
		"InstanceCredentialsExist's declaration":  {"func (Dir) InstanceCredentialsExist() {}\n", nil},
		"ServiceAccountKey's declaration":         {"type T struct{ ServiceAccountKey string }\n", nil},
		"a parameter named loadInstallerKey":      {"func f(loadInstallerKey func()) {}\n", nil},
		"another package's name for the same key": {"func f(x T) { _ = x.CheckServiceAccountKey; _ = ErrNoServiceAccountKey }\n", nil},
		"a call of LoadReaderKey":                 {"func (c *readerGrantCommand) Run() { _, _ = c.dir.LoadReaderKey(n) }\n", []string{"LoadReaderKey in readerGrantCommand.Run"}},
		"LoadReaderKey's method value":            {"func f(d config.Dir) { g := d.LoadReaderKey; _, _ = g(n) }\n", []string{"LoadReaderKey in f"}},
		"LoadReaderKey's declaration":             {"func (Dir) LoadReaderKey(name string) ([]byte, error) { return nil, nil }\n", nil},
		"the next reader key is not reader.key":   {"func f(d config.Dir) { _, _ = d.LoadNextReaderKey(n) }\n", nil},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "planted.go", "package x\n"+c.src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, m3b9dSaid(err))
		}
		var got []string
		for _, s := range installerKeySites(fset, file) {
			got = append(got, s.watch+" in "+s.fn)
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(c.want))
		if !slices.Equal(got, want) {
			t.Errorf("%s: the scan finds %q; want %q", name, got, want)
		}
	}
	for watch, want := range map[string]string{
		watchReaderKey:       "only the reader's open and reader init's script read reader.key",
		watchLoadCredentials: "only the role sources read the installer's key, and only install and the rehearsal write it",
		watchKeyWritten:      "only the role sources read the installer's key, and only install and the rehearsal write it",
	} {
		if got := installerKeyBroken(watch); got != want {
			t.Errorf("a site of %s no rule allows is told %q; want %q", watch, got, want)
		}
	}
}

// datasphereImportPath is datasphere's import path, the one way into its
// adapters (they are internal to datasphere).
const datasphereImportPath = "github.com/sofmon/farcast/datasphere"

// Test 39, the datasphere.Open scan (ADR 0024 M3b.10, §4.2): every
// datasphere.Open farcast makes hands datasphere a role's token source, never
// a key. The scan parses every shipped file under farsight/cli/ and holds
// each call of datasphere.Open, under any name datasphere is imported as, to
// a datasphere.Config literal with Tokens: and no Credentials:
// (configOpenSites); a config it cannot see, a datasphere.Config literal
// with a key anywhere, and a reference to datasphere.Open that is not a
// direct call fail. No file is allowed. It must parse at least 100 files and
// find exactly two calls keeping the rule, both in storage.go of the storage
// package: Open's and OpenBucketGrants'.
func TestEveryDatasphereOpenHandsATokenSource(t *testing.T) {
	root := ambientScanRoot(t)
	files, err := planckScanFiles(root)
	if err != nil {
		t.Fatal("the walk of the module failed (its error, which names a path, is not quoted)")
	}
	if len(files) < 100 {
		t.Fatalf("the scan found %d shipped files under %s, want at least 100: it is not walking the tree", len(files), planckScanDir)
	}
	fset := token.NewFileSet()
	calls, total := map[string]int{}, 0
	for _, rel := range files {
		file, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s does not parse (its error, which names its absolute path, is not quoted)", rel)
		}
		sites, n := configOpenSites(fset, file, datasphereImportPath)
		calls[rel] += n
		total += n
		for _, s := range sites {
			t.Errorf("%s:%s: every datasphere.Open farcast makes hands datasphere a role's token source and no key", rel, s)
		}
	}
	const stg = "farsight/cli/internal/storage/storage.go"
	if total != 2 || calls[stg] != 2 {
		t.Errorf("the scan found %d calls keeping the rule, %d of them in %s; want exactly storage.Open's and OpenBucketGrants': it is not seeing the calls",
			total, calls[stg], stg)
	}
}

// The datasphere.Open scan's self-test: the planck scan's forms
// (TestThePlanckOpenScanSeesEveryForm), under datasphere's import, are each
// seen, and nothing else is.
func TestTheDatasphereOpenScanSeesEveryForm(t *testing.T) {
	const imp = "import \"github.com/sofmon/farcast/datasphere\"\n"
	for name, c := range map[string]struct {
		src          string
		sites, calls int
	}{
		"a role's token source":           {imp + "func f() { datasphere.Open(n, datasphere.Config{Project: p, Tokens: t}) }\n", 0, 1},
		"a key":                           {imp + "func f() { datasphere.Open(n, datasphere.Config{Credentials: k}) }\n", 1, 0},
		"a key beside a token source":     {imp + "func f() { datasphere.Open(n, datasphere.Config{Tokens: t, Credentials: k}) }\n", 1, 0},
		"neither":                         {imp + "func f() { datasphere.Open(n, datasphere.Config{Project: p}) }\n", 1, 0},
		"an unkeyed literal":              {imp + "func f() { datasphere.Open(n, datasphere.Config{p, l, nil, t}) }\n", 1, 0},
		"a config built elsewhere":        {imp + "func f() { cfg := datasphere.Config{Tokens: t}; datasphere.Open(n, cfg) }\n", 1, 0},
		"a pointer's value":               {imp + "func f() { datasphere.Open(n, *&datasphere.Config{Tokens: t}) }\n", 1, 0},
		"another type's literal":          {imp + "func f() { datasphere.Open(n, other.Config{Tokens: t}) }\n", 1, 0},
		"too few arguments":               {imp + "func f() { datasphere.Open(n) }\n", 1, 0},
		"a function value":                {imp + "var open = datasphere.Open\n", 1, 0},
		"a local alias":                   {imp + "func f() { o := datasphere.Open; o(n, datasphere.Config{Tokens: t}) }\n", 1, 0},
		"a parenthesised call":            {imp + "func f() { (datasphere.Open)(n, datasphere.Config{Tokens: t}) }\n", 1, 0},
		"a call in a closure":             {imp + "var g = func() { datasphere.Open(n, datasphere.Config{Credentials: k}) }\n", 1, 0},
		"a key in a literal outside":      {imp + "var cfg = datasphere.Config{Credentials: k}\n", 1, 0},
		"a keyed call and a literal":      {imp + "var cfg = datasphere.Config{Credentials: k}\nfunc f() { datasphere.Open(n, datasphere.Config{Credentials: k}) }\n", 2, 0},
		"an aliased import, a key":        {"import d \"github.com/sofmon/farcast/datasphere\"\nfunc f() { d.Open(n, d.Config{Credentials: k}) }\n", 1, 0},
		"an aliased import, a source":     {"import d \"github.com/sofmon/farcast/datasphere\"\nfunc f() { d.Open(n, d.Config{Tokens: t}) }\n", 0, 1},
		"an aliased import's value":       {"import d \"github.com/sofmon/farcast/datasphere\"\nvar open = d.Open\n", 1, 0},
		"a dot import, a key":             {"import . \"github.com/sofmon/farcast/datasphere\"\nfunc f() { Open(n, Config{Credentials: k}) }\n", 1, 0},
		"a dot import, a source":          {"import . \"github.com/sofmon/farcast/datasphere\"\nfunc f() { Open(n, Config{Tokens: t}) }\n", 0, 1},
		"a dot import's value":            {"import . \"github.com/sofmon/farcast/datasphere\"\nvar open = Open\n", 1, 0},
		"a dot import, another's Open":    {"import . \"github.com/sofmon/farcast/datasphere\"\nimport \"os\"\nfunc f() { os.Open(n) }\n", 0, 0},
		"a blank import":                  {"import _ \"github.com/sofmon/farcast/datasphere\"\nfunc f() { os.Open(n) }\n", 0, 0},
		"another package's Open":          {imp + "import \"os\"\nfunc f() { os.Open(n); x.Open(n, datasphere.Config{Credentials: k}) }\n", 1, 0},
		"another package's Config":        {imp + "func f() { _ = planck.Config{Credentials: k} }\n", 0, 0},
		"no import of datasphere":         {"func f() { datasphere.Open(n, datasphere.Config{Credentials: k}) }\n", 0, 0},
		"both imports, each name counted": {imp + "import d \"github.com/sofmon/farcast/datasphere\"\nfunc f() { datasphere.Open(n, d.Config{Tokens: t}); d.Open(n, datasphere.Config{Credentials: k}) }\n", 1, 1},
		// As the planck scan's row: a Tokens key whose value is nil is left
		// to datasphere's Config.Check, which refuses a config with no key,
		// no token source and no Ambient.
		"a nil token source, left to datasphere's Config.Check": {imp + "func f() { datasphere.Open(n, datasphere.Config{Tokens: nil}) }\n", 0, 1},
		// planck's Open is not datasphere's.
		"planck's Open": {imp + "import \"github.com/sofmon/farcast/planck\"\nfunc f() { planck.Open(n, planck.Config{Credentials: k}) }\n", 0, 0},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "planted.go", "package x\n"+c.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, m3b9dSaid(err))
		}
		if sites, calls := configOpenSites(fset, file, datasphereImportPath); len(sites) != c.sites || calls != c.calls {
			t.Errorf("%s: the scan finds %d sites (%q) and %d calls keeping the rule, want %d and %d", name, len(sites), sites, calls, c.sites, c.calls)
		}
	}
}

// Test 40: the step's texts, word for word, each written out here rather than
// taken from the constant it pins, and each formatted message with its verbs
// and arguments: storage.Open's refusal of a read with its reader on no
// route farcast reads storage as (ADR 0024 M3b.11); storage cp's and secret set's refusals with no terminal and their
// questions, both of which say a bucket missing at Google is created, and
// secret set's that stdin may carry the value; what --force replaces; secret
// set's refusal on a machine that holds no keyring; storage cp's refusals of
// an upload of what is not a regular file, of a link to a directory in its
// tree, of a key datasphere would refuse, of a key the instance's own key
// space alone holds under an application's prefix, with its remedy as a shell
// line, bare and quoted, and as the remedy for a key a shell line cannot show
// as it is, which is pinned on its own too, with rmRemedy's three forms, of a
// key both key spaces hold, of one file to the whole bucket, and of an upload
// on a machine that holds no keyring for an instance whose bucket was created
// (msgUploadNoKeyring, fix round 9), a plain error, exit 1, kind internal;
// storage cp's download refusals: its wrap of a listing that failed, which
// keeps the failure it wraps, a key held in two key spaces, a key datasphere
// would refuse, in the form that says to pass -r for a key ending in "/", two
// keys written to one local path, two keys that are one file on this machine,
// a key whose local path another key needs as a directory, a key whose local
// path is a directory, a key whose local path lies under a file, the warning
// on a key whose path climbs out of a destination named with '..', a
// destination whose path through its last '..' does not exist, a destination
// of one key ending in a separator, alone or followed by '.', with no
// directory there, an empty destination, and the whole bucket without -r;
// rekey's refusal of a keyring changed since its listing, naming the operand
// as given; storage rm's and secret rm's refusals of a keyring changed since
// their reads; storage rm's refusals of an operand that is not a whole key,
// usage errors, exit 2, in the form that says to pass -r for a key ending in
// "/" and in the form for the whole bucket without -r, the key "", whatever
// datasphere said, and its wrap of a listing that failed, which names the
// prefix whose listing failed and keeps the failure it wraps, exit 1, and its
// kind, internal when it names none; release's wrap of what it kept, and its
// wrap on a record an earlier release already marked deleting, each of which
// keeps the refusal it wraps and its kind; install's refusal of a key the
// writer could not open, which names the key it must be; the writer's --yes
// usage; the storage reads' Usage paragraph; storage's three refusals of its
// options; and storage.Open's refusal of a session that needs a keyring this
// machine does not hold for an instance whose bucket was created
// (storage.KeyringNotHereError, fix round 9), which the cli kinds internal,
// exit 1, as it kinded the read refusal it replaces for such a bucket.
func TestM3b10eTexts(t *testing.T) {
	for _, row := range []struct{ name, got, want string }{
		{"storage.ErrReaderRoute", storage.ErrReaderRoute.Error(), "reader is on no route farcast reads storage as; nothing was read"},
		{"msgStorageCpYes", msgStorageCpYes, "'farcast storage cp' needs a terminal to confirm an upload, or --yes"},
		{"msgStorageCpQuestion", fmt.Sprintf(msgStorageCpQuestion, "2 file(s), 1.5 KiB", "prod:app/reports/", "prod"),
			`Upload 2 file(s), 1.5 KiB to prod:app/reports/, as instance "prod"'s writer? Before the first upload its storage bucket is ensured, ` +
				`and created if its record names none or it is missing at Google, and this machine's keyring is created if it holds none.`},
		{"msgSecretSetYes", msgSecretSetYes,
			"'farcast secret set' asks on the controlling terminal, never on stdin, which may carry the value; " +
				"with no controlling terminal, or with --output json, pass --yes"},
		{"msgSecretSetQuestion", fmt.Sprintf(msgSecretSetQuestion, appRef{"apps", "api"}, "TOKEN", 6, "prod"),
			`Store apps/api's secret "TOKEN", 6 bytes, in instance "prod"'s storage, as the instance's writer? ` +
				`Before the write its storage bucket is ensured, and created if its record names none or it is missing at Google.`},
		{"msgForceReplacesObject", msgForceReplacesObject,
			" With --force, a destination that already exists is replaced, and what it held cannot be recovered: soft delete is disabled on the bucket."},
		{"msgForceReplacesSecret", msgForceReplacesSecret,
			" With --force, a secret of that name that already exists is replaced, and what it held cannot be recovered."},
		{"msgSecretSetNoKeyring", fmt.Sprintf(msgSecretSetNoKeyring, "prod", appRef{"apps", "api"}, "prod"),
			`this machine holds no storage keyring for instance "prod", so apps/api's scope cannot be checked and nothing was created; ` +
				`copy the keyring here with 'farcast storage key import', or, if the instance's storage was never deployed, run 'farcast storage deploy prod'`},
		{"msgNotARegularFile", fmt.Sprintf(msgNotARegularFile, "./exports/pipe"),
			"./exports/pipe is not a regular file; storage cp uploads regular files only"},
		{"msgLinkToADirectory", fmt.Sprintf(msgLinkToADirectory, "./exports/sub"),
			"./exports/sub is a link to a directory; storage cp -r does not follow it"},
		{"msgUploadInvalidKey", fmt.Sprintf(msgUploadInvalidKey, "prod:app/reports/", datasphere.ValidateKey("app/reports/")),
			`refusing to upload to prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was opened`},
		{"msgUploadHeldElsewhere", fmt.Sprintf(msgUploadHeldElsewhere, "prod:app/demo/alpha/legacy", "the instance's own key space",
			"scope app-demo-alpha", "farcast storage rm prod:app/demo/alpha/legacy"),
			"refusing to upload to prod:app/demo/alpha/legacy: the instance's own key space holds it already, and this upload would " +
				"write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. Download it if it " +
				"is wanted, then remove it with farcast storage rm prod:app/demo/alpha/legacy"},
		{"msgUploadHeldElsewhere; a quoted remedy", fmt.Sprintf(msgUploadHeldElsewhere, "prod:app/demo/alpha/q3 report.csv",
			"the instance's own key space", "scope app-demo-alpha", "farcast storage rm 'prod:app/demo/alpha/q3 report.csv'"),
			"refusing to upload to prod:app/demo/alpha/q3 report.csv: the instance's own key space holds it already, and this upload " +
				"would write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. Download it " +
				"if it is wanted, then remove it with farcast storage rm 'prod:app/demo/alpha/q3 report.csv'"},
		{"msgUploadHeldElsewhere; the untypable remedy", fmt.Sprintf(msgUploadHeldElsewhere, `"prod:app/demo/alpha/\x1b[2J"`,
			"the instance's own key space", "scope app-demo-alpha", "farcast storage rm; its key holds a character a shell line cannot show as it is"),
			`refusing to upload to "prod:app/demo/alpha/\x1b[2J": the instance's own key space holds it already, and this upload ` +
				"would write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. Download it " +
				"if it is wanted, then remove it with farcast storage rm; its key holds a character a shell line cannot show as it is"},
		{"msgRmRemedyUntypable", msgRmRemedyUntypable, "farcast storage rm; its key holds a character a shell line cannot show as it is"},
		{"rmRemedy; a bare word", rmRemedy("prod", "app/demo/alpha/legacy"), "farcast storage rm prod:app/demo/alpha/legacy"},
		{"rmRemedy; a quoted word", rmRemedy("prod", "app/demo/alpha/it's.csv"), `farcast storage rm 'prod:app/demo/alpha/it'\''s.csv'`},
		{"rmRemedy; a key no shell line can show", rmRemedy("prod", "app/demo/alpha/\x1b[2J"),
			"farcast storage rm; its key holds a character a shell line cannot show as it is"},
		{"msgUploadHeldTwice", fmt.Sprintf(msgUploadHeldTwice, "prod:app/demo/alpha/legacy", "the instance's own key space",
			"scope app-demo-alpha", "scope app-demo-alpha"),
			"refusing to upload to prod:app/demo/alpha/legacy: the instance's own key space and scope app-demo-alpha both hold it " +
				"already, and an upload writes only scope app-demo-alpha's copy; nothing was uploaded. Neither copy can be downloaded " +
				"or removed apart: storage rm of the key deletes both"},
		{"msgUploadToTheBucket", fmt.Sprintf(msgUploadToTheBucket, "prod:"),
			"refusing to upload a file to prod: without a key; a file is one object, so name its key after the colon; nothing was opened"},
		{"msgUploadNoKeyring", fmt.Sprintf(msgUploadNoKeyring, "prod"),
			`this machine holds no storage keyring for instance "prod", whose storage bucket was created, so nothing was uploaded; ` +
				`copy the instance's keyring here with 'farcast storage key import': a keyring made here would hide every object the bucket already holds`},
		{"msgCpListingFailed", fmt.Errorf(msgCpListingFailed, "prod:app/x/", errors.New("the listing's failure")).Error(),
			"cp -r of prod:app/x/ could not list every object under it, so nothing was downloaded: the listing's failure"},
		{"msgDownloadHeldTwice", fmt.Sprintf(msgDownloadHeldTwice, "prod:app/demo/alpha/legacy", "the instance's own key space", "scope app-demo-alpha"),
			"prod:app/demo/alpha/legacy is held in two key spaces, the instance's own key space and scope app-demo-alpha, " +
				"and a download writes one file per key; nothing was downloaded"},
		{"msgDownloadInvalidKey", fmt.Sprintf(msgDownloadInvalidKey, "prod:a//b", datasphere.ValidateKey("a//b")),
			"refusing to download prod:a//b: datasphere: invalid object key: must not contain an empty segment; nothing was read"},
		{"msgDownloadPrefixWithoutR", fmt.Sprintf(msgDownloadPrefixWithoutR, "prod:app/reports/", datasphere.ValidateKey("app/reports/")),
			`refusing to download prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was read; ` +
				`to download everything under a prefix, pass -r`},
		{"msgDownloadOneTarget", fmt.Sprintf(msgDownloadOneTarget, "prod:notes/./a", "prod:notes/a", "out/a"),
			"prod:notes/./a and prod:notes/a would both be written to out/a, and a download writes one file per object; " +
				"nothing was downloaded. Download one of the two on its own, to another path"},
		{"msgDownloadSameFile", fmt.Sprintf(msgDownloadSameFile, "prod:notes/Report.csv", "prod:notes/report.csv", "out/report.csv", 1),
			"prod:notes/Report.csv and prod:notes/report.csv are one file on this machine, out/report.csv, and a download writes " +
				"one file per object; it stopped there, after 1 object(s) were downloaded. Download one of the two on its own, to another path"},
		{"msgDownloadFileAndDirectory", fmt.Sprintf(msgDownloadFileAndDirectory, "prod:notes/x", "out/x", "prod:notes/x/y"),
			"prod:notes/x would be written to out/x, which prod:notes/x/y needs as a directory, and a local path cannot be both; " +
				"nothing was downloaded. Download one of the two on its own, to another path"},
		{"msgDownloadOntoADirectory", fmt.Sprintf(msgDownloadOntoADirectory, "prod:notes/a", "out/a", 0),
			"prod:notes/a would be written to out/a, which is a directory, and an object is downloaded to a file; it stopped there, " +
				"after 0 object(s) were downloaded. Download it on its own, to another path"},
		{"msgDownloadUnderAFile", fmt.Sprintf(msgDownloadUnderAFile, "prod:notes/x/y", "out/x", 1),
			"prod:notes/x/y would be written under out/x, which is a file, and a local path cannot be both; it stopped there, " +
				"after 1 object(s) were downloaded. Download it on its own, to another path"},
		{"msgDownloadClimbsATypedRoot", fmt.Sprintf(msgDownloadClimbsATypedRoot, "notes/../l2/x", "out/lnk/../l2"),
			`skipping "notes/../l2/x": its path climbs out of out/lnk/../l2, and from a destination named with '..' a climb is not followed`},
		{"msgDownloadMissingBeforeDotDot", fmt.Sprintf(msgDownloadMissingBeforeDotDot, "missing/../out", "missing/.."),
			"refusing to download to missing/../out: missing/.. does not exist, and a download makes no directory that a '..' " +
				"after it climbs out of; nothing was read"},
		{"msgDownloadNoSuchDirectory", fmt.Sprintf(msgDownloadNoSuchDirectory, "newdir/."),
			"refusing to download to newdir/.: a destination ending in a separator, alone or followed by '.', names a directory, " +
				"and there is no directory there; nothing was read"},
		{"msgDownloadEmptyDestination", msgDownloadEmptyDestination,
			"refusing to download to an empty path; name the file or directory to download to, or . for the working directory; " +
				"nothing was read"},
		{"msgDownloadBucketWithoutR", fmt.Sprintf(msgDownloadBucketWithoutR, "prod:"),
			"refusing to download all of prod: without -r; nothing was read"},
		{"msgRekeyKeyringChanged", fmt.Sprintf(msgRekeyKeyringChanged, "prod", "prod:app/x/"),
			`instance "prod"'s storage keyring changed between the listing and the writer's open; nothing was rewritten; ` +
				`run 'farcast storage key rekey prod:app/x/' again`},
		{"msgRmKeyringChanged", fmt.Sprintf(msgRmKeyringChanged, "prod"),
			`instance "prod"'s storage keyring changed between the listing and the writer's open; nothing was deleted; ` +
				`run the same 'farcast storage rm' again`},
		{"msgSecretRmKeyringChanged", fmt.Sprintf(msgSecretRmKeyringChanged, "prod"),
			`instance "prod"'s storage keyring changed between the secret's check and the writer's open; nothing was deleted; ` +
				`run the same 'farcast secret rm' again`},
		{"msgRmInvalidKey", fmt.Sprintf(msgRmInvalidKey, "prod:a//b", datasphere.ValidateKey("a//b")),
			"refusing to delete prod:a//b: datasphere: invalid object key: must not contain an empty segment; nothing was read or deleted"},
		{"msgRmPrefixWithoutR", fmt.Sprintf(msgRmPrefixWithoutR, "prod:app/reports/", datasphere.ValidateKey("app/reports/")),
			`refusing to delete prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was read or deleted; ` +
				`to delete everything under a prefix, pass -r`},
		{"msgRmListingFailed", fmt.Errorf(msgRmListingFailed, "prod:app/x/", errors.New("the listing's failure")).Error(),
			"rm -r of prod:app/x/ could not list every object under it, so nothing was asked or deleted: the listing's failure"},
		{"msgRmBucketWithoutR", fmt.Sprintf(msgRmBucketWithoutR, "prod:"),
			"refusing to delete all of prod: without -r; nothing was read or deleted"},
		{"msgGoogleMadeKeyUnusable", fmt.Sprintf(msgGoogleMadeKeyUnusable, "kube: the token source has no usable service account; nothing was sent"),
			"--google-made-key does not hold a key the instance's writer could open, so nothing was sent: " +
				"kube: the token source has no usable service account; nothing was sent; it must be a JSON key of the writer account " +
				"the block's last steps name, with its RSA private key, Google's token endpoint and Google's universe"},
		{"writerYesUsage", writerYesUsage, "the writer's consent: skip the question, as a script does"},
		{"installYesUsage", installYesUsage, "the writer's consent, as a script gives it: makes the cluster and its image registry alone, and asks nothing; never taken with --google-made-key"},
		{"storageReadUsage", storageReadUsage,
			"It reads the bucket as the instance's reader, once 'farcast reader grant' has\n" +
				"verified it and granted it the bucket: reader.key on the uploaded-key route,\n" +
				"and on the certificate route this machine's reader certificate, exchanged at\n" +
				"Google's STS, which may renew its leaf in this machine's identity store.\n" +
				"Where no reader may read the bucket it is refused, naming what remains; with\n" +
				"--yes it reads as the instance's writer instead: the installer's key in\n" +
				"credentials.yaml on the Google-made-key route, this machine's writer\n" +
				"certificate on the certificate route."},
		{"storage.ErrNoTokens", storage.ErrNoTokens.Error(),
			"storage: a session needs its role's token source, and none was given; farcast hands storage a role's token source, " +
				"never a key's bytes, and never opens it as Application Default Credentials"},
		{"storage.ErrNoRole", storage.ErrNoRole.Error(), "storage: a session needs its role, the reads' or the writer's"},
		{"storage.ErrMintNeedsWriter", storage.ErrMintNeedsWriter.Error(), "storage: only the writer creates a bucket or a keyring"},
		{"storage.KeyringNotHereError", (&storage.KeyringNotHereError{Instance: "prod"}).Error(),
			`this machine holds no storage keyring for instance "prod", whose storage bucket was created; ` +
				`copy the instance's keyring here with 'farcast storage key import'`},
	} {
		if row.got != row.want {
			t.Errorf("%s\n got %q\nwant %q", row.name, row.got, row.want)
		}
	}

	// msgUploadNoKeyring is a plain error, and storage.KeyringNotHereError
	// is kinded internal, exit 1, as the read refusal it replaces was.
	for name, err := range map[string]error{
		"msgUploadNoKeyring":           fmt.Errorf(msgUploadNoKeyring, "prod"),
		"storage.KeyringNotHereError":  &storage.KeyringNotHereError{Instance: "prod"},
		"the read refusal it replaces": fmt.Errorf("instance %q has no storage keyring yet; a command that writes will create it", "prod"),
	} {
		if _, usage := errors.AsType[*usageError](err); usage || exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal {
			t.Errorf("%s: a usage error %t, exit %d, kind %s; want a plain error, exit 1, kind internal",
				name, usage, exitCodeOf(err), kindOf(classified(err)))
		}
	}

	// release's wrap keeps the words and the kind of what it wraps (%w).
	inner := refuse(errCredentialMissing, msgGoogleUploadedKey, "atlas")
	wrapped := fmt.Errorf(msgReleaseNothingDeleted, "atlas", inner, "farcast-atlas")
	const want = `release of "atlas" stopped before anything was deleted (instance "atlas"'s Google API calls on the uploaded-key route ` +
		`are not made before M3b.17; the installer's key was not read); cluster "farcast-atlas" was not deleted and may still be ` +
		`running and billing; the instance is kept`
	switch {
	case wrapped.Error() != want:
		t.Errorf("msgReleaseNothingDeleted\n got %q\nwant %q", wrapped.Error(), want)
	case !errors.Is(wrapped, inner) || kindOf(classified(wrapped)) != kindCredentialMissing:
		t.Errorf("msgReleaseNothingDeleted lost what it wraps: kind %s", kindOf(classified(wrapped)))
	}
	// And on a record an earlier release already marked deleting (L-3).
	again := fmt.Errorf(msgReleaseNothingDeletedAgain, "atlas", inner, "farcast-atlas")
	const wantAgain = `release of "atlas" stopped before this run deleted anything (instance "atlas"'s Google API calls on the ` +
		`uploaded-key route are not made before M3b.17; the installer's key was not read); an earlier release of it began, so ` +
		`cluster "farcast-atlas" may already be deleted or may still be running and billing; the instance is kept`
	switch {
	case again.Error() != wantAgain:
		t.Errorf("msgReleaseNothingDeletedAgain\n got %q\nwant %q", again.Error(), wantAgain)
	case !errors.Is(again, inner) || kindOf(classified(again)) != kindCredentialMissing:
		t.Errorf("msgReleaseNothingDeletedAgain lost what it wraps: kind %s", kindOf(classified(again)))
	}

	// rekey's refusal: plan_changed after a terminal's yes, internal under
	// --yes, each naming the operand as given. storage rm's and secret rm's
	// map their kinds as rekey's does.
	for _, row := range []struct {
		m    consentMode
		kind string
	}{{consentAsk, kindPlanChanged}, {consentYes, kindInternal}} {
		err := rekeyKeyringChanged(row.m, "prod", "prod:app/x/")
		if err.Error() != fmt.Sprintf(msgRekeyKeyringChanged, "prod", "prod:app/x/") || kindOf(classified(err)) != row.kind {
			t.Errorf("rekeyKeyringChanged(%d) = %q, kind %s; want kind %s", row.m, err.Error(), kindOf(classified(err)), row.kind)
		}
		err = rmKeyringChanged(row.m, "prod")
		if err.Error() != fmt.Sprintf(msgRmKeyringChanged, "prod") || kindOf(classified(err)) != row.kind {
			t.Errorf("rmKeyringChanged(%d) = %q, kind %s; want kind %s", row.m, err.Error(), kindOf(classified(err)), row.kind)
		}
		err = secretRmKeyringChanged(row.m, "prod")
		if err.Error() != fmt.Sprintf(msgSecretRmKeyringChanged, "prod") || kindOf(classified(err)) != row.kind {
			t.Errorf("secretRmKeyringChanged(%d) = %q, kind %s; want kind %s", row.m, err.Error(), kindOf(classified(err)), row.kind)
		}
	}

	// storage rm's refusals of an operand that is not a whole key: usage
	// errors, exit 2, the form that says to pass -r for a key ending in "/",
	// and the whole bucket's, the key "", whatever datasphere said of it.
	for _, row := range []struct{ key, want string }{
		{"app/reports/", fmt.Sprintf(msgRmPrefixWithoutR, "prod:app/reports/", datasphere.ValidateKey("app/reports/"))},
		{"a//b", fmt.Sprintf(msgRmInvalidKey, "prod:a//b", datasphere.ValidateKey("a//b"))},
		{"", fmt.Sprintf(msgRmBucketWithoutR, "prod:")},
	} {
		err := rmInvalidKey("prod", row.key, datasphere.ValidateKey(row.key))
		if _, usage := errors.AsType[*usageError](err); !usage || exitCodeOf(err) != 2 || err.Error() != row.want {
			t.Errorf("rmInvalidKey(%q) = %q, exit %d, a usage error %t; want %q, a usage error, exit 2",
				row.key, err.Error(), exitCodeOf(err), usage, row.want)
		}
	}
	// And its wrap of a listing that failed: the prefix that failed, the
	// failure kept with its kind, internal when it names none, exit 1.
	// storage cp's download wraps a listing that failed as rm -r does,
	// keeping the failure.
	failure := errors.New("the listing's failure")
	if err := fmt.Errorf(msgCpListingFailed, "prod:app/x/", failure); !errors.Is(err, failure) {
		t.Errorf("msgCpListingFailed's wrap = %q, which does not keep the failure it wraps", err.Error())
	}
	for _, row := range []struct {
		inner error
		kind  string
	}{{failure, kindInternal}, {withKind(kindForbidden, failure), kindForbidden}} {
		err := rmListingFailed("prod", &listingError{prefix: "app/x/", err: row.inner})
		const want = "rm -r of prod:app/x/ could not list every object under it, so nothing was asked or deleted: the listing's failure"
		if err.Error() != want || !errors.Is(err, failure) || exitCodeOf(err) != 1 || kindOf(classified(err)) != row.kind {
			t.Errorf("rmListingFailed = %q, exit %d, kind %s, carrying the failure %t; want %q, exit 1, kind %s, carrying it",
				err.Error(), exitCodeOf(err), kindOf(classified(err)), errors.Is(err, failure), want, row.kind)
		}
	}
}

// m3b10eFlat is s with its white space collapsed: a Usage is hard-wrapped
// in the source, and a paragraph is compared as one line.
func m3b10eFlat(s string) string { return strings.Join(strings.Fields(s), " ") }

// m3b10eUsages is every Usage the CLI prints, a group's included, by the
// command's path.
func m3b10eUsages(c Command, path string, out map[string]string) {
	out[path] = c.Usage()
	if g, ok := c.(*group); ok {
		for _, sub := range g.subs.Commands() {
			m3b10eUsages(sub, path+" "+sub.Name(), out)
		}
	}
}

// Test 41: each Usage the step changed says who writes, who reads, and when,
// word for word once its hard wrapping is collapsed: storage cp's upload
// and secret set's consent, with their --yes lines as the flag blocks align
// them; storage rm's, secret rm's and rekey's two sessions, and the key
// spaces storage rm reads and deletes in, when it asks, the operands and
// listings it refuses before it asks, and its --yes line as its flag block
// aligns it; rekey's listing, its keyholder's
// check through FatLine and what it does with nothing to rewrite; release's
// writer, its stat and its gate; storage ls's, storage usage's and secret
// ls's reads; storage ls's listing under an application's prefix, which
// lists that application's key space alone; and the storage group's help
// paragraph, word for word; and storage cp's paragraph on overwrites,
// streaming and a failed download, which says, per object, that an object
// whose download fails leaves its target as it was, and that the objects
// downloaded before it stay, and so does a directory made on the way to a
// target, the two sentences its Usage ends with (fix rounds 7 and 8); and,
// in storage cp's consent paragraph, that its keyring is created only where
// the record names no bucket that was created, and that on a machine that
// holds no keyring for an instance whose bucket was created an upload is
// refused, naming 'farcast storage key import' (fix round 9). No Usage the
// CLI prints still says credentials "all come from" the recorded instance,
// that a failed download "leaves nothing at the destination", "writes no
// file at the destination" or "leaves no file at its target", or that
// "this machine's keyring, created then if it holds none, and the check"
// come after the yes.
func TestM3b10eUsageSaysWhoWritesAndWhen(t *testing.T) {
	// ADR 0024 M3b.11: the reads are the reader's.
	const read = "It reads the bucket as the instance's reader, once 'farcast reader grant' has verified it and granted it the " +
		"bucket: reader.key on the uploaded-key route, and on the certificate route this machine's reader certificate, " +
		"exchanged at Google's STS, which may renew its leaf in this machine's identity store. Where no reader may read " +
		"the bucket it is refused, naming what remains; with --yes it reads as the instance's writer instead: the " +
		"installer's key in credentials.yaml on the Google-made-key route, this machine's writer certificate on the " +
		"certificate route."
	usages := map[string]string{}
	for _, c := range defaultRegistry().Commands() {
		m3b10eUsages(c, c.Name(), usages)
	}
	for _, row := range []struct {
		path  string
		says  string
		lines []string
	}{
		{"storage cp", "An upload writes to Google as the instance's writer, and only after its consent: the question in a terminal, " +
			"which names how many files and bytes are uploaded and where, or --yes. With neither, an upload that has a file " +
			"to send is refused before anything is opened, and with --output json it never asks, so such an upload needs " +
			"--yes; an upload of an empty directory writes nothing and needs neither. Nothing is opened before the yes: the " +
			"instance's bucket, created then if its record names none or it is missing, this machine's keyring, created " +
			"then if it holds none and the record names no bucket that was created, and the check that a destination " +
			"already exists all come after it. On a machine that holds no keyring for an instance whose bucket was created, " +
			"an upload is refused before anything is opened, since a keyring made here would hide every object the bucket " +
			"already holds: copy the instance's keyring here first with 'farcast storage key import'. The writer is the " +
			"installer's key in credentials.yaml on an instance installed with a Google-made key, and, on the certificate " +
			"route, this machine's writer certificate, exchanged only after the yes. A download needs no consent: it reads " +
			"the bucket as the instance's reader, once 'farcast reader grant' has verified it and granted it the bucket: " +
			"reader.key on the uploaded-key route, and on the certificate route this machine's reader certificate, " +
			"exchanged at Google's STS, which may renew its leaf in this machine's identity store. Where no reader may read " +
			"the bucket a download is refused, naming what remains; with --yes it reads as the instance's writer instead: " +
			"the installer's key in credentials.yaml on the Google-made-key route, this machine's writer certificate on the " +
			"certificate route.",
			[]string{"  -y, --yes             The writer's consent to an upload: skip the question, as a script does;",
				"                        a download reads as the writer where the reader may not read the bucket"}},
		{"storage cp", "cp never overwrites silently, in either direction: the remote side has no undelete, and the local side " +
			"is somebody's file. Objects stream, so size is not a consideration. An object whose download fails leaves its " +
			"target as it was: each object is staged beside its target and renamed only once its last byte authenticates. The " +
			"objects downloaded before it stay, and so does a directory made on the way to a target.", nil},
		{"secret set", "The write is the instance's writer's, and only after its consent: a question asked on this machine's " +
			"controlling terminal, never on stdin, which may carry the value, or --yes. --from-file only says where the value comes " +
			"from; it is not consent. With no controlling terminal, or with --output json, it needs --yes. The value, the " +
			"application's scope in this machine's keyring and the name are checked before it asks, and a run refused before the " +
			"question creates nothing, no bucket and no keyring; whether a secret of that name exists is read after the yes, as the " +
			"writer. The writer is the installer's key in credentials.yaml on an instance installed with a Google-made key, and, on " +
			"the certificate route, this machine's writer certificate, exchanged only after the yes.",
			[]string{"  -y, --yes              The writer's consent: skip the question, as a script does"}},
		{"storage rm", "Every rm that finds an object asks, one key's too: it lists what goes and you type the number of objects, or " +
			"pass --yes. It reads each key in every key space that can hold it, and with -r every object under each prefix, " +
			"the instance's own key space included, so an object written before an application's scope existed is listed " +
			"and deleted too. A key that holds no object is named and skipped, and with nothing found rm says so and asks " +
			"nothing. Without -r each operand must be a whole key: one that is not, a prefix ending in / among them, is " +
			"refused before anything is read. With -r, rm is refused before it asks if anything under a prefix cannot be " +
			"listed. With --yes it reads and deletes as the instance's writer, in one session. Otherwise, before it asks it " +
			"reads the bucket as the instance's reader, where 'farcast reader grant' has verified it and granted it the " +
			"bucket; where no reader may, the bucket is read as the writer only after a first question, then listed and " +
			"counted. A machine that cannot open the writer is refused before anything is read. The deletes are made as the " +
			"instance's writer only after the answer, each in the key space that listed it, and nothing is deleted if the " +
			"storage keyring changed since the reader's listing.",
			[]string{"  -y, --yes         Skip the confirmation (required when non-interactive and an object is found)"}},
		{"secret rm", "With --yes it checks that the secret exists and deletes it as the instance's writer, in one session. " +
			"Otherwise, before it asks it reads whether the secret exists as the instance's reader, where 'farcast reader " +
			"grant' has verified it and granted it the bucket; where no reader may, the name is typed first, and only then " +
			"the writer checks that the secret exists and deletes it. A machine that cannot open the writer is refused " +
			"before anything is read. The delete is made as the instance's writer only after the name is typed or --yes.", nil},
		{"storage key rekey", "With --yes it lists and rewrites as the instance's writer, in one session. Otherwise the listing is read first " +
			"as the instance's reader, where 'farcast reader grant' has verified it and granted it the bucket; where no " +
			"reader may, the bucket is read as the writer only after a first question, then listed and counted before " +
			"'Proceed'. With a keyholder deployed, its check is made through FatLine over the keyring that listed. A " +
			"machine that cannot open the writer is refused before anything is read. The rewrites are made as the " +
			"instance's writer only after 'Proceed' or --yes. --dry-run reads as the instance's reader alone and never " +
			"opens the writer: with no reader that may read the bucket it is refused, --yes or not. With nothing to rewrite " +
			"it asks nothing more.", nil},
		{"release", "Provider, project and region come from the recorded instance — release takes no cloud flags, only the instance " +
			"name. It destroys as the instance's writer, opened only after the retyped name or --yes: on an instance " +
			"installed with a Google-made key the installer's key in credentials.yaml, whose presence is told by a stat " +
			"before the question and which is read only after it; and on the certificate route this machine's writer " +
			"certificate, exchanged only after the retyped name or --yes. However release is answered, the writer counts a " +
			"recorded bucket's objects after the answer and before anything is deleted. Before the question the instance's " +
			"reader counts them, where 'farcast reader grant' has verified it and granted it the bucket; where no reader " +
			"may, or the reader's count fails, the question says that the bucket was not counted. Where the question named " +
			"no stored data and the writer then finds some, or finds a bucket that was not there, release stops with " +
			"nothing deleted, with --delete-data too.", nil},
		{"storage ls", read, []string{"  -y, --yes      Read as the instance's writer where its reader may not read the bucket"}},
		{"storage ls", "List the logical keys stored under a prefix, sorted. Under an application's prefix it lists that " +
			"application's key space alone: an object the instance's own key space holds there, written before the application's " +
			"scope existed, is listed from a prefix above the application's, and storage rm -r and storage cp -r of the prefix " +
			"take it too.", nil},
		{"storage usage", read, []string{"  -y, --yes   Read as the instance's writer where its reader may not read the bucket"}},
		{"secret ls", read, []string{"  -y, --yes   Read as the instance's writer where its reader may not read the bucket"}},
		{"storage", "ls, usage, cp and rm run on this machine against the recorded bucket, so they need no tunnel and no running " +
			"cluster. Provider, project and region come from the recorded instance: there are no cloud flags and no " +
			"--bucket. ls, usage, cp's downloads and rm's listing read the bucket as the instance's reader, once 'farcast " +
			"reader grant' has verified it and granted it the bucket; where no reader may read it, ls, usage and cp's " +
			"downloads are refused, naming what remains, and with --yes read as the instance's writer instead, and rm reads " +
			"as the writer only after its consent. cp's uploads and rm's deletes are the instance's writer's, after each " +
			"command's consent. deploy writes the keyholder into the running cluster; state, unseal and seal reach it " +
			"through FatLine. key list, export and import manage this machine's keyring; key rotate and key pin write the " +
			"in-cluster key pin as the instance's writer and reach the keyholder through FatLine; key rekey reads the " +
			"bucket as rm reads it and rewrites it as the instance's writer.", nil},
	} {
		usage, ok := usages[row.path]
		if !ok {
			t.Errorf("the CLI has no command %q", row.path)
			continue
		}
		if !strings.Contains(m3b10eFlat(usage), row.says) {
			t.Errorf("%s's Usage does not say, its wrapping collapsed:\n%s", row.path, row.says)
		}
		for _, line := range row.lines {
			if !slices.Contains(strings.Split(usage, "\n"), line) {
				t.Errorf("%s's Usage has no line %q", row.path, line)
			}
		}
	}
	const failed = "An object whose download fails leaves its target as it was: each object is staged beside its target and " +
		"renamed only once its last byte authenticates. The objects downloaded before it stay, and so does a directory made " +
		"on the way to a target."
	if !strings.HasSuffix(m3b10eFlat(usages["storage cp"]), failed) {
		t.Errorf("storage cp's Usage does not end, its wrapping collapsed, with:\n%s", failed)
	}
	for path, usage := range usages {
		if strings.Contains(m3b10eFlat(usage), "credentials all come from") {
			t.Errorf("%s's Usage still says credentials all come from the recorded instance", path)
		}
		if strings.Contains(m3b10eFlat(usage), "leaves nothing at the destination") {
			t.Errorf("%s's Usage still says a failed download leaves nothing at the destination", path)
		}
		if strings.Contains(m3b10eFlat(usage), "writes no file at the destination") {
			t.Errorf("%s's Usage still says a failed download writes no file at the destination", path)
		}
		if strings.Contains(m3b10eFlat(usage), "leaves no file at its target") {
			t.Errorf("%s's Usage still says a failed download leaves no file at its target", path)
		}
		if strings.Contains(m3b10eFlat(usage), "this machine's keyring, created then if it holds none, and the check") {
			t.Errorf("%s's Usage still says an upload creates this machine's keyring whenever it holds none", path)
		}
	}
	if len(usages) < 40 {
		t.Errorf("the walk found %d Usages; it is not walking the command tree", len(usages))
	}
}

// Fix round 9, P3 (R9-C4): -y is --yes's other spelling for storage cp,
// secret set and release, as toolchain's is
// (TestM3b9cToolchainUsageSaysItAsksFirst). Each command's flags hold both
// "yes" and "y", each with its usage exactly: writerYesUsage for storage cp
// and secret set, and release's own, "skip the confirmation prompt". The two
// share one binding: setting -y on a fresh command sets its assumeYes and
// none of its other flags.
func TestM3b10eYIsTheSameConsentAsYes(t *testing.T) {
	cp, ss, re := &storageCpCommand{}, &secretSetCommand{}, &releaseCommand{}
	for _, row := range []struct {
		name  string
		cmd   Command
		usage string
		state func() string
	}{
		{"storage cp", cp, writerYesUsage, func() string {
			return fmt.Sprintf("yes %t recursive %t force %t skip-existing %t", cp.assumeYes, cp.recursive, cp.force, cp.skipExisting)
		}},
		{"secret set", ss, writerYesUsage, func() string {
			return fmt.Sprintf("yes %t from-file %q raw %t force %t", ss.assumeYes, ss.fromFile, ss.raw, ss.force)
		}},
		{"release", re, "skip the confirmation prompt", func() string {
			return fmt.Sprintf("yes %t delete-data %t", re.assumeYes, re.deleteData)
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			fs := commandFlags(row.cmd)
			for _, name := range []string{"yes", "y"} {
				if f := fs.Lookup(name); f == nil || f.Usage != row.usage {
					t.Errorf("%s's -%s is not there with the usage %q", row.name, name, row.usage)
				}
			}
			before := row.state()
			if err := fs.Set("y", "true"); err != nil {
				t.Fatalf("%s: -y could not be set: %s", row.name, printable(err.Error()))
			}
			want := strings.Replace(before, "yes false", "yes true", 1)
			if got := row.state(); !strings.HasPrefix(before, "yes false ") || got != want {
				t.Errorf("%s with -y set is %q; want %q", row.name, got, want)
			}
		})
	}
}

// Fix round 9, P3 (R9-C4): through farcast's router, with no terminal, -y
// is the writer's consent, and each run goes through. storage cp -y of one
// file to prod:app/q3.csv, on newM3b10cRig's prod with its keyring here,
// prints that it uploaded it, exit 0 and nothing on stderr; no byte of the
// answer is read, the writer is resolved once, with ConsentYes, and the
// bucket holds the file's bytes. secret set -y of apps/api's TOKEN, its
// value on stdin and no controlling terminal, prints that it stored it, exit
// 0 and nothing on stderr; the terminal is never opened, the writer is
// resolved once, with ConsentYes, and the bucket holds the value. release -y
// of prod prints that it released it, exit 0; planck is opened once, as the
// writer with ConsentYes, the cluster is deleted once, and the record is
// removed.
func TestM3b10eYThroughTheRouterIsTheWritersConsent(t *testing.T) {
	t.Run("storage cp -y", func(t *testing.T) {
		setInteractive(t, false)
		answers := newM3b10cAnswers("")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
		out, errOut, code := m3b10iRun(r.dir, answers, "storage", "cp", "-y", src, "prod:app/q3.csv")
		if code != 0 || out != "✓ uploaded 1 object(s) (10 B)\n" || errOut != "" {
			t.Errorf("storage cp -y: exit %d, stdout %q, stderr %q; want exit 0, the upload's result alone", code, printable(out), printable(errOut))
		}
		if n := answers.bytesRead(); n != 0 {
			t.Errorf("storage cp -y read %d bytes of the answer", n)
		}
		m3b10cOneWriter(t, "storage cp -y", r.tokens.Resolutions(), devicekey.ConsentYes, false)
		if got, ok := m3b10cStored(t, r.env, "app/q3.csv"); !ok || got != "quarterly\n" {
			t.Errorf("storage cp -y stored %q (%t); want the file's bytes", printable(got), ok)
		}
	})
	t.Run("secret set -y", func(t *testing.T) {
		setInteractive(t, false)
		tty := newM3b10cAnswers("y\n")
		r, _, _ := m3b10cSecretRig(t, output.ModeHuman, "", tty)
		term := controllingTerminalFor(t, nil, errNoControllingTerminal)
		out, errOut, code := m3b10iRun(r.dir, strings.NewReader("s3cret\n"), "secret", "set", "-y", "prod", "apps/api", "TOKEN")
		if code != 0 || !strings.HasPrefix(out, "✓ stored TOKEN for apps/api (6 bytes, ") || errOut != "" {
			t.Errorf("secret set -y: exit %d, stdout %q, stderr %q; want exit 0, the stored secret's result alone", code, printable(out), printable(errOut))
		}
		if n := term.opened.Load(); n != 0 || tty.bytesRead() != 0 {
			t.Errorf("secret set -y asked for the terminal %d times and read %d bytes of it; want neither", n, tty.bytesRead())
		}
		m3b10cOneWriter(t, "secret set -y", r.tokens.Resolutions(), devicekey.ConsentYes, false)
		if got, ok := m3b10cStored(t, r.env, "app/apps/api/secrets/TOKEN"); !ok || got != "s3cret" {
			t.Errorf("secret set -y stored %d bytes (%t); want the value", len(got), ok)
		}
	})
	t.Run("release -y", func(t *testing.T) {
		setInteractive(t, false)
		f := &fakeProvider{}
		prov, opened := countedProvider(t, f)
		_, _, _, dir := newInstallEnv(t, output.ModeHuman)
		recordInstance(t, dir, "prod", prov)
		var mu sync.Mutex
		var consents []devicekey.ConsentKind
		prev := openProviderDefault
		openProviderDefault = func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
			mu.Lock()
			consents = append(consents, src.Consent().Kind())
			mu.Unlock()
			return prev(meta, src)
		}
		t.Cleanup(func() { openProviderDefault = prev })
		out, errOut, code := m3b10iRun(dir, newM3b10cAnswers(""), "release", "-y", "prod")
		if code != 0 || !strings.HasPrefix(out, `✓ instance "prod" released`+"\n") {
			t.Errorf("release -y: exit %d, stdout %q, stderr %q; want exit 0, released", code, printable(out), printable(errOut))
		}
		exists, err := dir.InstanceExists("prod")
		if err != nil {
			stepFailed(t, "dir.InstanceExists", err)
		}
		mu.Lock()
		got := slices.Clone(consents)
		mu.Unlock()
		if n := opened.Load(); n != 1 || !slices.Equal(got, []devicekey.ConsentKind{devicekey.ConsentYes}) || f.deleteCalls != 1 || exists {
			t.Errorf("release -y opened planck %d times with consents %v, deleted the cluster %d times, and kept the record: %t; want planck once with ConsentYes, the cluster deleted once, the record removed",
				n, got, f.deleteCalls, exists)
		}
	})
}

// Fix round 9, P4 (the dimension sweep, spellings): each flag with two
// spellings of the commands M3b.10 touched is one binding. For storage cp's
// -r and --recursive and -y and --yes, storage ls's -l and --long, storage
// rm's -r and --recursive and -y and --yes, and the -y and --yes of secret
// set, secret rm, storage key rekey, release, toolchain, storage deploy and
// install: both spellings are there, with one usage, and setting either
// changes that field of the command alone, judged on a state string of the
// command's own flag fields. The global -o and --output, as the root
// registers them and as a command does: both are there, with one usage,
// and setting either to json sets the output alone.
func TestM3b10eEverySpellingIsOneBinding(t *testing.T) {
	type spelled struct {
		name        string
		cmd         func() (Command, func() string)
		short, long string
		usage       string
		field       string
	}
	cp := func() (Command, func() string) {
		c := &storageCpCommand{}
		return c, func() string {
			return fmt.Sprintf("recursive %t force %t skip-existing %t yes %t", c.recursive, c.force, c.skipExisting, c.assumeYes)
		}
	}
	ls := func() (Command, func() string) {
		c := &storageLsCommand{}
		return c, func() string { return fmt.Sprintf("long %t tokens %t explain %t", c.long, c.tokens, c.explain) }
	}
	rm := func() (Command, func() string) {
		c := &storageRmCommand{}
		return c, func() string { return fmt.Sprintf("recursive %t yes %t", c.recursive, c.assumeYes) }
	}
	ss := func() (Command, func() string) {
		c := &secretSetCommand{}
		return c, func() string {
			return fmt.Sprintf("yes %t from-file %q raw %t force %t", c.assumeYes, c.fromFile, c.raw, c.force)
		}
	}
	srm := func() (Command, func() string) {
		c := &secretRmCommand{}
		return c, func() string { return fmt.Sprintf("yes %t", c.assumeYes) }
	}
	rk := func() (Command, func() string) {
		c := &keyRekeyCommand{}
		return c, func() string { return fmt.Sprintf("yes %t dry-run %t", c.assumeYes, c.dryRun) }
	}
	re := func() (Command, func() string) {
		c := &releaseCommand{}
		return c, func() string { return fmt.Sprintf("yes %t delete-data %t", c.assumeYes, c.deleteData) }
	}
	tc := func() (Command, func() string) {
		c := &toolchainCommand{}
		return c, func() string { return fmt.Sprintf("yes %t builder %q fetcher %q", c.assumeYes, c.builder, c.fetcher) }
	}
	sd := func() (Command, func() string) {
		c := &storageDeployCommand{}
		return c, func() string {
			return fmt.Sprintf("yes %t embedded %t grant-bucket %t image %q source %q plan %t confirm %t", c.deployer.assumeYes, c.deployer.embedded,
				c.grantBucket, c.image, c.deployer.sourceDir, c.deployer.consent.plan, c.deployer.consent.confirmGiven)
		}
	}
	in := func() (Command, func() string) {
		c := &installCommand{}
		return c, func() string {
			return fmt.Sprintf("yes %t name %q provider %q project %q new-project %t region %q setup-only %t coordinates %q abandon %t google-made-key %q cost-limit %v",
				c.assumeYes, c.name, c.provider, c.project, c.newProject, c.region, c.setupOnly, c.coordinates, c.abandon, c.googleMadeKey, c.costLimit)
		}
	}
	for _, row := range []spelled{
		{"storage cp", cp, "r", "recursive", "copy a directory or prefix", "recursive"},
		{"storage cp", cp, "y", "yes", writerYesUsage, "yes"},
		{"storage ls", ls, "l", "long", "show size and age", "long"},
		{"storage rm", rm, "r", "recursive", "delete everything under a prefix", "recursive"},
		{"storage rm", rm, "y", "yes", "skip the confirmation", "yes"},
		{"secret set", ss, "y", "yes", writerYesUsage, "yes"},
		{"secret rm", srm, "y", "yes", "skip the confirmation", "yes"},
		{"storage key rekey", rk, "y", "yes", "skip the confirmation", "yes"},
		{"release", re, "y", "yes", "skip the confirmation prompt", "yes"},
		{"toolchain", tc, "y", "yes", writerYesUsage, "yes"},
		{"storage deploy", sd, "y", "yes",
			"the writer's consent: skip the cost confirmation and, for --source or a source build, the build confirmation; never implies --embedded", "yes"},
		{"install", in, "y", "yes", installYesUsage, "yes"},
	} {
		for _, spelling := range []string{row.short, row.long} {
			t.Run(row.name+"; "+spelling, func(t *testing.T) {
				cmd, state := row.cmd()
				fs := commandFlags(cmd)
				for _, name := range []string{row.short, row.long} {
					if f := fs.Lookup(name); f == nil || f.Usage != row.usage {
						t.Errorf("%s's %s is not there with the usage %q", row.name, name, row.usage)
					}
				}
				before := state()
				if err := fs.Set(spelling, "true"); err != nil {
					t.Fatalf("%s: %s could not be set: %s", row.name, spelling, printable(err.Error()))
				}
				want := strings.Replace(before, row.field+" false", row.field+" true", 1)
				if got := state(); !strings.Contains(before, row.field+" false") || got != want {
					t.Errorf("%s with %s set is %q; want %q", row.name, spelling, got, want)
				}
			})
		}
	}
	for _, where := range []string{"the root", "a command"} {
		for _, spelling := range []string{"o", "output"} {
			t.Run("-o and --output; "+where+"; "+spelling, func(t *testing.T) {
				var opts globalOpts
				opts.output = "human"
				fs := flag.NewFlagSet("test", flag.ContinueOnError)
				fs.SetOutput(io.Discard)
				if where == "the root" {
					opts.registerRoot(fs)
				} else {
					opts.registerCommon(fs)
				}
				for _, name := range []string{"o", "output"} {
					if f := fs.Lookup(name); f == nil || f.Usage != outputUsage {
						t.Errorf("%s's %s is not there with the usage %q", where, name, outputUsage)
					}
				}
				before := opts
				if err := fs.Set(spelling, "json"); err != nil {
					t.Fatalf("%s could not be set: %s", spelling, printable(err.Error()))
				}
				want := before
				want.output = "json"
				if opts != want {
					t.Errorf("%s with %s json is %+v; want %+v", where, spelling, opts, want)
				}
			})
		}
	}
}
