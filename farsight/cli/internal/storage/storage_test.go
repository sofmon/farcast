package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// The ensure path is the only place in the CLI where getting the ORDER wrong
// costs the operator something no re-run can recover: a billable bucket under
// a 32-bit random name that exists nowhere else, or — worse — real data
// abandoned behind a freshly minted name nothing points at any more. These
// tests drive that ordering against an in-memory provider; nothing here
// touches a cloud.

// fakeProvider is an in-memory datasphere.Provider.
//
// EnsureBucket does one thing a plain stub cannot: it reads the instance's
// metadata.yaml at the moment it is called. That is what makes
// record-before-create observable rather than assumed — the record either was
// already on disk when the create was attempted, or it was not.
type fakeProvider struct {
	mu      sync.Mutex
	objects map[string]datasphere.Object

	// dir and instance let EnsureBucket look at local state as it stood when
	// the create was attempted.
	dir      config.Dir
	instance string

	// ensureErrs is consumed one per EnsureBucket call; a nil entry (or an
	// exhausted list) succeeds.
	ensureErrs []error

	ensured     []datasphere.BucketSpec
	recorded    []*config.Storage // metadata.yaml's storage block, per call
	validateErr error
	validated   []datasphere.BucketRef
}

func newFakeProvider(dir config.Dir, instance string) *fakeProvider {
	return &fakeProvider{objects: map[string]datasphere.Object{}, dir: dir, instance: instance}
}

func (f *fakeProvider) Name() string { return "fake" }

func (f *fakeProvider) Validate(_ context.Context, ref datasphere.BucketRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.validated = append(f.validated, ref)
	return f.validateErr
}

func (f *fakeProvider) EnsureBucket(_ context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured = append(f.ensured, spec)

	// The record as it stood at create time. Captured here rather than after
	// the call because "before" is the whole property under test.
	var snapshot *config.Storage
	if meta, err := f.dir.LoadInstanceMetadata(f.instance); err == nil {
		snapshot = meta.Storage
	}
	f.recorded = append(f.recorded, snapshot)

	if len(f.ensureErrs) > 0 {
		err := f.ensureErrs[0]
		f.ensureErrs = f.ensureErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	return &datasphere.Bucket{Ref: datasphere.BucketRef{Name: spec.Name, Location: spec.Location, Instance: spec.Instance}}, nil
}

func (f *fakeProvider) DeleteBucket(context.Context, datasphere.BucketRef) error { return nil }

func (f *fakeProvider) Put(_ context.Context, _ string, obj datasphere.Object) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[obj.Name] = obj
	return nil
}

func (f *fakeProvider) Get(_ context.Context, _, name string) (*datasphere.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	obj, ok := f.objects[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", datasphere.ErrObjectNotFound, name)
	}
	return &obj, nil
}

func (f *fakeProvider) List(_ context.Context, _, prefix string) ([]datasphere.ObjectInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []datasphere.ObjectInfo
	for name, obj := range f.objects {
		if strings.HasPrefix(name, prefix) {
			out = append(out, datasphere.ObjectInfo{Name: name, Size: int64(len(obj.Data)), Meta: obj.Meta})
		}
	}
	return out, nil
}

func (f *fakeProvider) Delete(_ context.Context, _, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, name)
	return nil
}

func (f *fakeProvider) PutStream(ctx context.Context, bucket string, obj datasphere.StreamObject) error {
	data, err := io.ReadAll(obj.Data)
	if err != nil {
		return err
	}
	return f.Put(ctx, bucket, datasphere.Object{Name: obj.Name, Data: data, Meta: obj.Meta})
}

func (f *fakeProvider) GetStream(ctx context.Context, bucket, name string, offset, length int64) (io.ReadCloser, error) {
	obj, err := f.Get(ctx, bucket, name)
	if err != nil {
		return nil, err
	}
	if offset > int64(len(obj.Data)) {
		offset = int64(len(obj.Data))
	}
	data := obj.Data[offset:]
	if length >= 0 && length < int64(len(data)) {
		data = data[:length]
	}
	return io.NopCloser(strings.NewReader(string(data))), nil
}

// registerFake registers f under a name unique to this test and returns the
// COMPUTE provider name an instance should record to reach it.
//
// The compute-to-storage table is extended rather than overwritten: pointing
// the shipped "gke" entry at a fake would let one test's plumbing leak into
// another's, and the table's contents are themselves part of what the ensure
// path reads.
func registerFake(t *testing.T, f *fakeProvider) string {
	t.Helper()
	suffix := strings.ReplaceAll(t.Name(), "/", "-")
	storageName := "ds-fake-" + suffix
	computeName := "compute-fake-" + suffix
	datasphere.Register(storageName, func(datasphere.Config) (datasphere.Provider, error) { return f, nil })
	storageProviders[computeName] = storageName
	t.Cleanup(func() { delete(storageProviders, computeName) })
	return computeName
}

// installerWriter is the identity a record install writes names for its
// writer: the Google-made-key route, the one route whose Google calls Open
// makes with the installer's key (ADR 0024 M3b.7).
func installerWriter() *config.Identity {
	return &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}}}
}

// recordInstance writes an installed instance to local state, as install would.
func recordInstance(t *testing.T, dir config.Dir, name, provider string, store *config.Storage) {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	meta := &config.InstanceMetadata{
		Name:     name,
		Provider: provider,
		Project:  "proj-1",
		Region:   "us-central1",
		Cluster:  "farcast-" + name,
		Status:   config.InstanceRunning,
		Storage:  store,
		Identity: installerWriter(),
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatalf("SaveInstanceMetadata: %v", err)
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: provider, ServiceAccountKey: standInKey}); err != nil {
		t.Fatalf("SaveInstanceCredentials: %v", err)
	}
}

// standInKey is recordInstance's installer key: not blank, which
// config.LoadInstanceCredentials refuses, and not a key; the fakes never
// read it.
const standInKey = `{"type":"service_account","note":"a stand-in; no test parses it"}`

// ADR 0024 M3b.2: an instance whose credentials.yaml holds a blank key, or
// one of white space, is refused before any provider opens, with
// config.ErrNoServiceAccountKey under Open's own "load credentials for"
// words, so the adapter never reads an empty credential as "use Application
// Default Credentials".
func TestOpenRefusesABlankInstallerKey(t *testing.T) {
	for _, row := range []struct{ name, key string }{{"blank", ""}, {"white space", " \n\t"}} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			opened := 0
			suffix := strings.ReplaceAll(t.Name(), "/", "-")
			storageName, computeName := "ds-blank-key-"+suffix, "compute-blank-key-"+suffix
			datasphere.Register(storageName, func(datasphere.Config) (datasphere.Provider, error) {
				opened++
				return newFakeProvider(dir, "prod"), nil
			})
			storageProviders[computeName] = storageName
			t.Cleanup(func() { delete(storageProviders, computeName) })
			recordInstance(t, dir, "prod", computeName, nil)
			if err := dir.SaveInstanceCredentials("prod", &config.InstanceCredentials{Provider: computeName, ServiceAccountKey: row.key}); err != nil {
				t.Fatal(err)
			}
			session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
			if session != nil || !errors.Is(err, config.ErrNoServiceAccountKey) || !strings.HasPrefix(err.Error(), `load credentials for "prod": `) {
				t.Errorf("Open = %v, %v; want the blank key refused under Open's words", session != nil, err)
			}
			if opened != 0 {
				t.Errorf("the provider was opened %d times with no key", opened)
			}
			if s := loadStorage(t, dir, "prod"); s != nil {
				t.Errorf("a refused Open recorded storage: %+v", s)
			}
		})
	}
}

// ADR 0024 M3b.2 (the fix round's S3): a credentials.yaml that does not
// parse is refused before any provider opens, under Open's own "load
// credentials for" words, quoting no byte of the file: the YAML library's
// text would quote the lines around the fault, which hold the installer's
// private key.
func TestOpenQuotesNoKeyOfACredentialsFileThatDoesNotParse(t *testing.T) {
	const secret = "MIIEvSECRETSECRET"
	dir := newTestDir(t)
	opened := 0
	storageName, computeName := "ds-parse-fault", "compute-parse-fault"
	datasphere.Register(storageName, func(datasphere.Config) (datasphere.Provider, error) {
		opened++
		return newFakeProvider(dir, "prod"), nil
	})
	storageProviders[computeName] = storageName
	t.Cleanup(func() { delete(storageProviders, computeName) })
	recordInstance(t, dir, "prod", computeName, nil)
	body := "provider: " + computeName + "\nservice_account_key: |\n  {\"private_key\": \"-----BEGIN PRIVATE KEY-----\\n" + secret + "\"}\n bad: [\n"
	if err := os.WriteFile(filepath.Join(dir.InstancePath("prod"), "credentials.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if session != nil || err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "PRIVATE") ||
		!strings.HasPrefix(err.Error(), `load credentials for "prod": parse `) {
		t.Errorf("Open = %v, %v; want the fault refused, quoting none of the file", session != nil, err)
	}
	if opened != 0 {
		t.Errorf("the provider was opened %d times", opened)
	}
}

// newTestDir returns a config dir inside a fresh temp dir (not the 0755 temp
// dir itself, so Ensure creates it 0700).
func newTestDir(t *testing.T) config.Dir {
	t.Helper()
	return config.Dir(filepath.Join(t.TempDir(), "cfg"))
}

// ensuredBucket is the storage block of an already-created bucket.
func ensuredBucket(name, provider string) *config.Storage {
	return &config.Storage{
		Bucket:     name,
		Location:   "us-central1",
		Provider:   provider,
		RecordedAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
		CreatedAt:  time.Date(2026, 8, 1, 0, 0, 1, 0, time.UTC),
	}
}

func loadStorage(t *testing.T, dir config.Dir, name string) *config.Storage {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatalf("LoadInstanceMetadata: %v", err)
	}
	return meta.Storage
}

// ---------------------------------------------------------------- record before create

// The bucket's name carries 32 bits of randomness that exist nowhere else once
// minted, and the name is deliberately not re-derivable from the instance. A
// bucket created before its name is recorded is therefore billable storage
// nobody is watching, under a name nobody can reconstruct — the exact failure
// the ordering exists to make impossible.
func TestEnsureRecordsTheBucketNameBeforeCreatingIt(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(f.ensured) != 1 {
		t.Fatalf("EnsureBucket called %d times, want 1", len(f.ensured))
	}
	recorded := f.recorded[0]
	if recorded == nil {
		t.Fatal("metadata.yaml held no storage block when EnsureBucket was called; the name would be unrecoverable if the create had succeeded and the CLI died")
	}
	if recorded.Bucket != f.ensured[0].Name {
		t.Errorf("recorded bucket %q != the bucket being created %q", recorded.Bucket, f.ensured[0].Name)
	}
	if recorded.RecordedAt.IsZero() {
		t.Error("recorded_at must be stamped when the name is minted")
	}
	// Recorded as an intent only: created_at is what later forbids re-minting.
	if !recorded.CreatedAt.IsZero() {
		t.Errorf("created_at = %v at create time, want zero — the bucket did not exist yet", recorded.CreatedAt)
	}
	if recorded.Provider != "ds-fake-"+t.Name() {
		t.Errorf("recorded storage provider = %q, want the storage provider the ensure used", recorded.Provider)
	}

	after := loadStorage(t, dir, "prod")
	if after.CreatedAt.IsZero() {
		t.Error("created_at must be stamped once the bucket exists")
	}
	if after.Bucket != session.Bucket || session.Bucket != f.ensured[0].Name {
		t.Errorf("record %q, session %q, created %q — all three must agree", after.Bucket, session.Bucket, f.ensured[0].Name)
	}
	if !session.BucketCreated {
		t.Error("BucketCreated must be reported so the caller can say so exactly once")
	}
}

// A create that fails must leave the record behind, because the record is the
// only way back to the name.
func TestEnsureKeepsTheRecordWhenTheCreateFails(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	f.ensureErrs = []error{errors.New("503 backend error")}
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	_, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err == nil {
		t.Fatal("Open should fail when the create fails")
	}
	recorded := loadStorage(t, dir, "prod")
	if recorded == nil || recorded.Bucket != f.ensured[0].Name {
		t.Fatalf("record = %+v, want the name the failed create used", recorded)
	}
	if !recorded.CreatedAt.IsZero() {
		t.Error("created_at must stay empty when the create failed")
	}
}

// ---------------------------------------------------------------- ErrNotOwned, name not yet used

// While created_at is empty the recorded name is only an intent, so a
// collision in the cloud's global namespace is resolved by minting another —
// bounded, so three collisions in 32 bits of entropy stop and let a human look
// rather than spinning.
func TestEnsureMintsANewNameOnErrNotOwnedBeforeTheBucketExists(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	f.ensureErrs = []error{
		fmt.Errorf("%w: bucket is not ours", datasphere.ErrNotOwned),
		fmt.Errorf("%w: bucket is not ours", datasphere.ErrNotOwned),
		nil,
	}
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(f.ensured) != 3 {
		t.Fatalf("EnsureBucket called %d times, want 3 (two refusals, then the one that took)", len(f.ensured))
	}
	names := map[string]bool{}
	for i, spec := range f.ensured {
		if names[spec.Name] {
			t.Errorf("attempt %d reused the refused name %q instead of minting", i+1, spec.Name)
		}
		names[spec.Name] = true
		// Every attempt must be recorded before it is tried, not just the first.
		if f.recorded[i] == nil || f.recorded[i].Bucket != spec.Name {
			t.Errorf("attempt %d: record = %+v, want %q recorded first", i+1, f.recorded[i], spec.Name)
		}
	}

	winner := f.ensured[2].Name
	recorded := loadStorage(t, dir, "prod")
	if recorded.Bucket != winner {
		t.Errorf("record names %q, want the bucket that actually succeeded (%q)", recorded.Bucket, winner)
	}
	if session.Bucket != winner {
		t.Errorf("session bucket = %q, want %q", session.Bucket, winner)
	}
	if recorded.CreatedAt.IsZero() {
		t.Error("created_at must be stamped for the bucket that succeeded")
	}
}

func TestEnsureBoundsTheMintRetryLoop(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	notOwned := fmt.Errorf("%w: bucket is not ours", datasphere.ErrNotOwned)
	f.ensureErrs = []error{notOwned, notOwned, notOwned, notOwned, notOwned}
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	_, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err == nil {
		t.Fatal("Open should fail once the attempts are exhausted")
	}
	if !errors.Is(err, datasphere.ErrNotOwned) {
		t.Errorf("err = %v, want it to carry ErrNotOwned", err)
	}
	if !strings.Contains(err.Error(), "3 attempts") {
		t.Errorf("err = %v, want it to say how many attempts were made", err)
	}
	if len(f.ensured) != maxMintAttempts {
		t.Errorf("EnsureBucket called %d times, want the bound of %d", len(f.ensured), maxMintAttempts)
	}
}

// ---------------------------------------------------------------- ErrNotOwned, the bucket has held data

// The case this whole branch exists for.
//
// Once created_at is set the bucket was ensured successfully at least once, so
// ErrNotOwned no longer means "someone else got that name first" — it means
// something changed under a name that has held the operator's data. Minting a
// replacement here would silently abandon that data in a bucket nothing points
// at any more: still billing, still readable to whoever now owns it, and
// unfindable from local state because the name's random suffix existed only in
// the record that was just overwritten. Stopping is the only safe answer.
func TestEnsureRefusesToMintPastErrNotOwnedOnceTheBucketHasHeldData(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	f.ensureErrs = []error{fmt.Errorf("%w: labels name another instance", datasphere.ErrNotOwned)}
	provider := registerFake(t, f)
	recorded := ensuredBucket("farcast-prod-0badc0de", "")
	recordInstance(t, dir, "prod", provider, recorded)

	_, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err == nil {
		t.Fatal("Open must fail rather than mint a replacement bucket")
	}
	if !errors.Is(err, datasphere.ErrNotOwned) {
		t.Errorf("err = %v, want it to carry ErrNotOwned", err)
	}
	if !strings.Contains(err.Error(), "farcast-prod-0badc0de") {
		t.Errorf("err = %v, must name the bucket the operator has to go and look at", err)
	}
	if !strings.Contains(err.Error(), "Inspect it") {
		t.Errorf("err = %v, must tell the operator to inspect the bucket before anything else", err)
	}

	if len(f.ensured) != 1 {
		t.Fatalf("EnsureBucket called %d times, want exactly 1 — a second call means a name was minted past the refusal", len(f.ensured))
	}
	after := loadStorage(t, dir, "prod")
	if after.Bucket != "farcast-prod-0badc0de" {
		t.Errorf("recorded bucket = %q, want it untouched; rewriting it loses the only pointer to the data", after.Bucket)
	}
	if !after.CreatedAt.Equal(recorded.CreatedAt) {
		t.Errorf("created_at = %v, want it untouched (%v)", after.CreatedAt, recorded.CreatedAt)
	}
}

// ---------------------------------------------------------------- convergence

// Any failure that is not a proven ownership refusal keeps the record, so the
// next run ensures the SAME name rather than minting a second billable bucket.
func TestEnsureConvergesAfterAPlainFailure(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	f.ensureErrs = []error{errors.New("429 rate limited")}
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	if _, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true}); err == nil {
		t.Fatal("the first Open should fail")
	}
	first := loadStorage(t, dir, "prod")
	if first == nil || first.Bucket == "" {
		t.Fatal("the record must survive a plain failure")
	}

	// Re-run: the fake's error list is spent, so the same name now takes.
	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if len(f.ensured) != 2 {
		t.Fatalf("EnsureBucket called %d times over two runs, want 2", len(f.ensured))
	}
	if f.ensured[1].Name != first.Bucket {
		t.Errorf("re-run ensured %q, want the recorded name %q — a new name is a second billable bucket", f.ensured[1].Name, first.Bucket)
	}
	if session.Bucket != first.Bucket {
		t.Errorf("session bucket = %q, want %q", session.Bucket, first.Bucket)
	}
	if loadStorage(t, dir, "prod").CreatedAt.IsZero() {
		t.Error("created_at must be stamped once the re-run succeeds")
	}
}

// The recorded bucket is proved to be this instance's before any Store exists
// to write through it, so tampered local metadata cannot point writes at a
// stranger's bucket.
func TestOpenValidatesTheRecordedBucketBeforeBuildingAStore(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	f.validateErr = fmt.Errorf("%w: bucket belongs to someone else", datasphere.ErrNotOwned)
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))

	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err == nil {
		t.Fatalf("Open must fail when the recorded bucket does not validate; got %+v", session)
	}
	if !strings.Contains(err.Error(), "did not validate") {
		t.Errorf("err = %v, want a validation failure", err)
	}
	if len(f.validated) != 1 || f.validated[0].Instance != "prod" {
		t.Errorf("validated = %+v, want one check carrying the instance from the local record", f.validated)
	}
	// The keyring is created after validation, so a refused bucket leaves none.
	if exists, _ := dir.InstanceKeyringExists("prod"); exists {
		t.Error("no keyring should be minted for a bucket that did not validate")
	}
}

// ---------------------------------------------------------------- what Mint gates

// A read-only command must not be able to provision anything: a mistyped
// instance name is a typo, not a request for a bucket and a keyring.
func TestOpenWithoutMintCreatesNothing(t *testing.T) {
	t.Run("no bucket", func(t *testing.T) {
		dir := newTestDir(t)
		f := newFakeProvider(dir, "prod")
		provider := registerFake(t, f)
		recordInstance(t, dir, "prod", provider, nil)

		_, err := Open(context.Background(), Options{Dir: dir, Instance: "prod"})
		if err == nil || !strings.Contains(err.Error(), "no storage yet") {
			t.Fatalf("err = %v, want a refusal naming the missing storage", err)
		}
		if len(f.ensured) != 0 {
			t.Errorf("EnsureBucket called %d times, want 0", len(f.ensured))
		}
		if loadStorage(t, dir, "prod") != nil {
			t.Error("no bucket name should be minted or recorded without Mint")
		}
		if exists, _ := dir.InstanceKeyringExists("prod"); exists {
			t.Error("no keyring should be minted without Mint")
		}
	})

	t.Run("no keyring", func(t *testing.T) {
		dir := newTestDir(t)
		f := newFakeProvider(dir, "prod")
		provider := registerFake(t, f)
		recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))

		_, err := Open(context.Background(), Options{Dir: dir, Instance: "prod"})
		if err == nil || !strings.Contains(err.Error(), "no storage keyring yet") {
			t.Fatalf("err = %v, want a refusal naming the missing keyring", err)
		}
		if exists, _ := dir.InstanceKeyringExists("prod"); exists {
			t.Error("the keyring must not be created by a command that only reads")
		}
		// An already-created bucket is used, not re-ensured: a write call per
		// command would spend money to learn nothing.
		if len(f.ensured) != 0 {
			t.Errorf("EnsureBucket called %d times for an already-created bucket, want 0", len(f.ensured))
		}
	})
}

// WithoutKeyring is what release's teardown gate and a totals-only usage
// report use. It is not a convenience: an operator who has lost keys.yaml can
// no longer read a byte of their data but can still be billed for it, and must
// still be able to see that and stop it.
func TestOpenWithoutKeyringGivesAProviderAndNoStore(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))

	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", WithoutKeyring: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if session.Provider == nil {
		t.Error("a keyringless session must still carry the provider — that is what counts the bytes being billed")
	}
	if session.Store != nil {
		t.Error("no Store may exist without a keyring; a Store is the only path to plaintext")
	}
	if session.Bucket != "farcast-prod-0badc0de" {
		t.Errorf("bucket = %q, want the recorded one", session.Bucket)
	}
	if exists, _ := dir.InstanceKeyringExists("prod"); exists {
		t.Error("WithoutKeyring must not mint a keyring")
	}
	if session.KeyringMinted {
		t.Error("KeyringMinted must be false")
	}
}

// ---------------------------------------------------------------- the keyring

// keys.yaml is the file whose loss is the permanent loss of everything the
// bucket holds, so its modes are not housekeeping and overwriting it is the
// key-loss catastrophe in one command.
func TestOpenMintsTheKeyringUnderStrictPermissions(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, nil)

	session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !session.KeyringMinted {
		t.Error("KeyringMinted must be reported so the caller can print the key-loss warning exactly once")
	}
	if session.Store == nil {
		t.Fatal("a minted keyring must yield a Store")
	}

	path := dir.InstanceKeyringPath("prod")
	assertPerm(t, filepath.Dir(path), 0o700)
	assertPerm(t, path, 0o600)

	// The refusal is the point: this file is never overwritten, only merged.
	err = dir.CreateInstanceKeyring("prod", []byte("version: 1\n"))
	if err == nil {
		t.Fatal("CreateInstanceKeyring must refuse to overwrite an existing keyring")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("err = %v, want an already-exists refusal", err)
	}
	before, err := dir.LoadInstanceKeyring("prod")
	if err != nil {
		t.Fatalf("LoadInstanceKeyring: %v", err)
	}
	if _, err := datasphere.ParseKeyring(before); err != nil {
		t.Errorf("the refused write must leave the keyring intact: %v", err)
	}

	// A second Open loads what is there rather than minting again.
	again, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Mint: true})
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	if again.KeyringMinted {
		t.Error("the second Open must load the keyring, not mint one")
	}
	after, err := dir.LoadInstanceKeyring("prod")
	if err != nil {
		t.Fatalf("LoadInstanceKeyring: %v", err)
	}
	if string(before) != string(after) {
		t.Error("an Open that loads an existing keyring must not rewrite it")
	}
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

// A half-written record — storage recorded but with no bucket name — must be
// treated as no storage at all. Reading it as present hands every Store an
// empty bucket name and pushes the failure out to the provider, where it reads
// as a cloud problem rather than as local state that never finished.
func TestAnEmptyBucketNameCountsAsNoStorage(t *testing.T) {
	dir := config.Dir(t.TempDir())
	if err := os.Chmod(string(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	const name = "prod"
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal(err)
	}
	provider := newFakeProvider(dir, name)
	providerName := "ds-halfwritten-" + t.Name()
	datasphere.Register(providerName, func(datasphere.Config) (datasphere.Provider, error) { return provider, nil })

	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Region: "us-central1", Status: "running",
		Storage:  &config.Storage{Provider: providerName, Location: "us-central1"},
		Identity: installerWriter(),
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal(err)
	}

	session, err := Open(context.Background(), Options{Dir: dir, Instance: name, Mint: true})
	if err != nil {
		t.Fatalf("Open with Mint did not converge a half-written record: %v", err)
	}
	if session.Bucket == "" {
		t.Fatal("the session carries an empty bucket name")
	}
	got, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Storage.Bucket == "" {
		t.Error("the minted bucket was not recorded")
	}
}

// The application scope exists from the moment the keyring does.
//
// It used to be minted at the first unseal, which left a window in which
// nothing owned "app/": anything written there landed in the MASTER key space,
// and the scope then took ownership of the prefix and those objects stopped
// being reachable by their own names. The Phase 4.3 walk fell into it, because
// the documented way to mint a bucket was to write an object and "app/" is the
// documented place to write one.
//
// Closing the window is the fix. An unseal-time check was the alternative and
// was rejected: unseal deliberately touches no cloud, so a check that listed
// the bucket would either break recovery or silently skip itself.
func TestTheApplicationScopeIsMintedWithTheKeyring(t *testing.T) {
	dir := config.Dir(t.TempDir())
	if err := os.Chmod(string(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	const name = "prod"
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal(err)
	}
	provider := newFakeProvider(dir, name)
	providerName := "ds-scope-at-mint-" + t.Name()
	datasphere.Register(providerName, func(datasphere.Config) (datasphere.Provider, error) { return provider, nil })

	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Region: "us-central1", Status: "running",
		Storage:  &config.Storage{Provider: providerName, Location: "us-central1"},
		Identity: installerWriter(),
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal(err)
	}

	session, err := Open(context.Background(), Options{Dir: dir, Instance: name, Mint: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !session.KeyringMinted {
		t.Fatal("this test is meant to exercise a freshly minted keyring")
	}

	// A freshly minted keyring carries NO scopes, and that is the point.
	//
	// It used to carry one shared "app" scope so that "app/" had an owner
	// before anything could be written there (ADR 0008 decision 9). ADR 0018
	// decision 5 mints one scope per application instead, at the moment the
	// application is deployed — which closes the same window per application,
	// and closes it better: there is no shared application prefix for an
	// object to be stranded under in the first place.
	if got := len(session.Keyring.Scopes()); got != 0 {
		t.Errorf("a freshly minted keyring carries %d scope(s), want none", got)
	}

	// An application's scope is minted with the application, and the first
	// write into its subtree goes to that scope rather than to master.
	scope, err := datasphere.NewAppScope("apps", "web")
	if err != nil {
		t.Fatal(err)
	}
	grown, err := session.Keyring.AddScope(scope)
	if err != nil {
		t.Fatal(err)
	}
	session.Keyring = grown
	store, err := session.StoreFor(scope.Prefix + "hello")
	if err != nil {
		t.Fatal(err)
	}
	if store == session.Store {
		t.Error("a write into an application's own subtree routed to the master key space")
	}
}

// ---------------------------------------------------------------- bucket IAM

// grantsProvider is a fakeProvider with datasphere.BucketGrants, logging
// every call in order, so that a test sees the labels proved before the
// policy is read or written.
type grantsProvider struct {
	*fakeProvider
	log         []string
	state       datasphere.GrantState
	sharedRoles []string
	changed     bool
}

func (g *grantsProvider) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	g.log = append(g.log, "Validate "+ref.Name+" "+ref.Instance+" "+ref.Location)
	return g.fakeProvider.Validate(ctx, ref)
}

func (g *grantsProvider) GrantState(_ context.Context, bucket string, roles []string, member, shared string) (datasphere.GrantState, datasphere.GrantState, []string, error) {
	g.log = append(g.log, "GrantState "+bucket+" "+strings.Join(roles, ",")+" "+member+" "+shared)
	return g.state, datasphere.GrantPresent, g.sharedRoles, nil
}

func (g *grantsProvider) EnsureGrant(_ context.Context, bucket string, roles []string, member, shared string) (bool, error) {
	g.log = append(g.log, "EnsureGrant "+bucket+" "+strings.Join(roles, ",")+" "+member+" "+shared)
	return g.changed, nil
}

// registerProvider registers p under a name unique to this test, as
// registerFake does, and records each Config its factory is given.
func registerProvider(t *testing.T, p datasphere.Provider, configs *[]datasphere.Config) string {
	t.Helper()
	suffix := strings.ReplaceAll(t.Name(), "/", "-")
	storageName := "ds-grants-" + suffix
	computeName := "compute-grants-" + suffix
	datasphere.Register(storageName, func(cfg datasphere.Config) (datasphere.Provider, error) {
		*configs = append(*configs, cfg)
		return p, nil
	})
	storageProviders[computeName] = storageName
	t.Cleanup(func() { delete(storageProviders, computeName) })
	return computeName
}

// TestOpenBucketGrantsUsesTheInstallerKeyAlone: the bucket IAM helper opens
// the provider with the key it is given, refuses a blank one before any
// provider is opened (so no Application Default Credentials), and opens no
// keyring, ensures no bucket and changes no record (design §33, A33-14).
func TestOpenBucketGrantsUsesTheInstallerKeyAlone(t *testing.T) {
	dir := newTestDir(t)
	g := &grantsProvider{fakeProvider: newFakeProvider(dir, "prod")}
	var configs []datasphere.Config
	provider := registerProvider(t, g, &configs)
	store := ensuredBucket("farcast-prod-0badc0de", "")
	store.Location = "europe-west1"
	recordInstance(t, dir, "prod", provider, store)
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(string(dir), "instances", "prod", "metadata.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	for _, blank := range []string{"", " \n\t"} {
		if _, err := OpenBucketGrants(meta, blank); err == nil {
			t.Errorf("a blank key %q opened the provider", blank)
		}
	}
	if len(configs) != 0 {
		t.Fatalf("a blank key opened the provider %d time(s)", len(configs))
	}

	grants, err := OpenBucketGrants(meta, `{"type":"service_account"}`)
	if err != nil {
		t.Fatalf("OpenBucketGrants: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("the provider was opened %d times, want once", len(configs))
	}
	if c := configs[0]; string(c.Credentials) != `{"type":"service_account"}` || c.Project != "proj-1" || c.Location != "us-central1" {
		t.Errorf("the provider was opened with %s; want the key, the project and the region", c)
	}
	if _, _, _, err := grants.State(context.Background(), "farcast-prod-0badc0de", []string{"r"}, "m", "s"); err != nil {
		t.Fatal(err)
	}
	if want := "Validate farcast-prod-0badc0de prod europe-west1"; len(g.log) == 0 || g.log[0] != want {
		t.Errorf("the first call is %q, want %q: the bucket's recorded location", g.log, want)
	}

	if exists, _ := dir.InstanceKeyringExists("prod"); exists {
		t.Error("OpenBucketGrants made a keyring")
	}
	if len(g.ensured) != 0 {
		t.Errorf("OpenBucketGrants ensured a bucket: %+v", g.ensured)
	}
	after, err := os.ReadFile(filepath.Join(string(dir), "instances", "prod", "metadata.yaml"))
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("OpenBucketGrants changed the record (%v)", err)
	}
}

// TestOpenBucketGrantsRefusesAProviderWithoutIt: a storage provider that
// cannot read or change a bucket's IAM is ErrNoBucketGrants.
func TestOpenBucketGrantsRefusesAProviderWithoutIt(t *testing.T) {
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	provider := registerFake(t, f)
	recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBucketGrants(meta, `{"type":"service_account"}`); !errors.Is(err, ErrNoBucketGrants) {
		t.Errorf("OpenBucketGrants = %v, want ErrNoBucketGrants", err)
	}
	if len(f.validated) != 0 {
		t.Errorf("a provider without bucket IAM was asked to validate %+v", f.validated)
	}
}

// TestBucketGrantsProveTheLabelsFirst: State and Ensure each prove the
// bucket's ownership labels name this instance before its policy is read or
// written, so a record edited to name another instance's bucket reaches no
// IAM call; an empty name, which Validate would read as a credentials probe,
// is refused before any call.
func TestBucketGrantsProveTheLabelsFirst(t *testing.T) {
	dir := newTestDir(t)
	g := &grantsProvider{fakeProvider: newFakeProvider(dir, "prod"), state: datasphere.GrantMissing,
		sharedRoles: []string{"r2"}, changed: true}
	var configs []datasphere.Config
	provider := registerProvider(t, g, &configs)
	recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatal(err)
	}
	grants, err := OpenBucketGrants(meta, `{"type":"service_account"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	roles := []string{"r1", "r2"}

	state, shared, sharedRoles, err := grants.State(ctx, "farcast-prod-0badc0de", roles, "member", "shared")
	if err != nil || state != datasphere.GrantMissing || shared != datasphere.GrantPresent || !slices.Equal(sharedRoles, []string{"r2"}) {
		t.Errorf("State = %s, %s, %q, %v", state, shared, sharedRoles, err)
	}
	changed, err := grants.Ensure(ctx, "farcast-prod-0badc0de", roles, "member", "shared")
	if err != nil || !changed {
		t.Errorf("Ensure = %v, %v", changed, err)
	}
	want := []string{
		"Validate farcast-prod-0badc0de prod us-central1",
		"GrantState farcast-prod-0badc0de r1,r2 member shared",
		"Validate farcast-prod-0badc0de prod us-central1",
		"EnsureGrant farcast-prod-0badc0de r1,r2 member shared",
	}
	if !slices.Equal(g.log, want) {
		t.Errorf("calls:\n  %q\nwant\n  %q", g.log, want)
	}

	g.log = nil
	g.validateErr = fmt.Errorf("%w: labelled for another instance", datasphere.ErrNotOwned)
	// The refusal is ErrBucketUnproven too (design §33, A33-27), which adds
	// nothing to its text: storage deploy tells it from a refused write by it.
	if _, _, _, err := grants.State(ctx, "farcast-other-0badc0de", roles, "member", "shared"); !errors.Is(err, datasphere.ErrNotOwned) ||
		!errors.Is(err, ErrBucketUnproven) ||
		err.Error() != `the recorded storage bucket for "prod" did not validate: datasphere: bucket is not this instance's: labelled for another instance` {
		t.Errorf("State of another instance's bucket = %v; want the validation's refusal", err)
	}
	if _, err := grants.Ensure(ctx, "farcast-other-0badc0de", roles, "member", "shared"); !errors.Is(err, datasphere.ErrNotOwned) || !errors.Is(err, ErrBucketUnproven) {
		t.Errorf("Ensure of another instance's bucket = %v; want the validation's refusal", err)
	}
	if want := []string{"Validate farcast-other-0badc0de prod us-central1", "Validate farcast-other-0badc0de prod us-central1"}; !slices.Equal(g.log, want) {
		t.Errorf("calls %q, want the validations alone", g.log)
	}

	g.log, g.validateErr = nil, nil
	if _, _, _, err := grants.State(ctx, "", roles, "member", "shared"); err == nil {
		t.Error("State read a bucket with no name")
	}
	if _, err := grants.Ensure(ctx, "", roles, "member", "shared"); err == nil {
		t.Error("Ensure wrote a bucket with no name")
	}
	if len(g.log) != 0 {
		t.Errorf("an empty bucket name reached %q", g.log)
	}
}
