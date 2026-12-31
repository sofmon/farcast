package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.10, fix round 10, Q1 (the operator's decision D9, "Keyring
// before bucket"): on a writer's mint, with no keyring on this machine and
// no created bucket recorded on entry, Open creates and saves the keyring
// before the provider is opened and before anything is sent, and only then
// records or creates the bucket. A call that fails after it created the
// keyring, the bucket or both is a *CreatedThenFailedError, and the retry
// uses what it created.

// errM3b10x503 is the error a provider's Validate answers when its call
// failed.
var errM3b10x503 = errors.New("gcs: inspect bucket: 503 Service Unavailable")

// m3b10xProvider is a fakeProvider that notes, at each EnsureBucket,
// whether this machine held prod's keyring then; that may cancel the open's
// context once the bucket is made, as a Ctrl-C there would; and whose
// Validate answers with the context's error after its own, as an HTTP
// client would. atEnsure and atValidate, when set, run at those calls;
// forced, when set, accompanies each bucket EnsureBucket makes, as the
// adapter reports a forced retention window.
type m3b10xProvider struct {
	*fakeProvider
	cancel       context.CancelFunc
	heldAtEnsure []bool
	atEnsure     func()
	atValidate   func()
	forced       error
}

func (p *m3b10xProvider) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	held, err := p.dir.InstanceKeyringExists(p.instance)
	p.heldAtEnsure = append(p.heldAtEnsure, err == nil && held)
	if p.atEnsure != nil {
		p.atEnsure()
	}
	b, err := p.fakeProvider.EnsureBucket(ctx, spec)
	if p.cancel != nil {
		p.cancel()
	}
	if err == nil && p.forced != nil {
		return b, p.forced
	}
	return b, err
}

func (p *m3b10xProvider) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	if p.atValidate != nil {
		p.atValidate()
	}
	if err := p.fakeProvider.Validate(ctx, ref); err != nil {
		return err
	}
	return ctx.Err()
}

// m3b10xRig is prod on the Google-made-key route with store as its storage
// block, and no keyring, its storage an m3b10xProvider registered under a
// name unique to the test, whose factory notes, at each Config it is
// handed, whether this machine held prod's keyring then. atConfig, when set,
// runs at each: after Open read the record, and before anything is made.
type m3b10xRig struct {
	dir          config.Dir
	p            *m3b10xProvider
	heldAtConfig []bool
	atConfig     func()
	record       string
}

func newM3b10xRig(t *testing.T, store *config.Storage) *m3b10xRig {
	t.Helper()
	dir := newTestDir(t)
	r := &m3b10xRig{dir: dir, p: &m3b10xProvider{fakeProvider: newFakeProvider(dir, "prod")}}
	suffix := fmt.Sprintf("%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), registerSeq.Add(1))
	storageName, computeName := "ds-m3b10x-"+suffix, "compute-m3b10x-"+suffix
	datasphere.Register(storageName, func(datasphere.Config) (datasphere.Provider, error) {
		held, err := dir.InstanceKeyringExists("prod")
		r.heldAtConfig = append(r.heldAtConfig, err == nil && held)
		if r.atConfig != nil {
			r.atConfig()
		}
		return r.p, nil
	})
	storageProviders[computeName] = storageName
	t.Cleanup(func() { delete(storageProviders, computeName) })
	recordInstance(t, dir, "prod", computeName, store)
	r.record = filepath.Join(dir.InstancePath("prod"), "metadata.yaml")
	return r
}

// open is Open of prod in r's directory with opt's role and flags.
func (r *m3b10xRig) open(ctx context.Context, opt Options) (*Session, error) {
	opt.Dir, opt.Instance, opt.Tokens = r.dir, "prod", standInTokens{}
	return Open(ctx, opt)
}

// keyring is prod's keys.yaml as it stands, nil when there is none.
func (r *m3b10xRig) keyring(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(r.dir.InstanceKeyringPath("prod"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("keys.yaml could not be read back: %s", pathless(err))
	}
	return b
}

// recordBytes is prod's metadata.yaml as it stands.
func (r *m3b10xRig) recordBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(r.record)
	if err != nil {
		t.Fatal("the record could not be read back")
	}
	return b
}

// m3b10xMint is the writer's mint.
var m3b10xMint = Options{Role: RoleWriter, Mint: true}

// m3b10xFailed fails t unless err is a *CreatedThenFailedError naming prod,
// whose text is its Err's and whose Err's text is want, created as
// keyringMinted and bucketCreated say, in us-central1; and returns it.
func m3b10xFailed(t *testing.T, what string, session *Session, err error, want string, keyringMinted, bucketCreated bool) *CreatedThenFailedError {
	t.Helper()
	failed, ok := errors.AsType[*CreatedThenFailedError](err)
	if session != nil || !ok {
		t.Fatalf("%s = %t, %q; want a *CreatedThenFailedError", what, session != nil, pathless(err))
	}
	if failed.Err == nil || failed.Error() != failed.Err.Error() || failed.Err.Error() != want {
		t.Errorf("%s failed in\n %q\nwant its Err's words\n %q", what, pathless(err), want)
	}
	if failed.Instance != "prod" || failed.Location != "us-central1" ||
		failed.KeyringMinted != keyringMinted || failed.BucketCreated != bucketCreated {
		t.Errorf("%s said instance %q, location %q, keyring minted %t, bucket created %t; want prod, us-central1, %t and %t",
			what, failed.Instance, failed.Location, failed.KeyringMinted, failed.BucketCreated, keyringMinted, bucketCreated)
	}
	return failed
}

// m3b10xKeyMaterial is every key's material keys.yaml holds, as the file
// spells it.
func m3b10xKeyMaterial(t *testing.T, keysYAML []byte) []string {
	t.Helper()
	var out []string
	for _, m := range regexp.MustCompile(`(?m)^\s*key: (\S+)$`).FindAllSubmatch(keysYAML, -1) {
		out = append(out, string(m[1]))
	}
	if len(out) == 0 {
		t.Fatal("keys.yaml holds no key")
	}
	return out
}

// A writer's first mint, on a record that names no bucket and with no
// keyring here, whose Validate fails, as a 503 and as the context cancelled
// right after EnsureBucket, is a *CreatedThenFailedError: its text is its
// Err's, in today's words ("the recorded storage bucket for "prod" did not
// validate: …"), with the keyring minted and the bucket created, the
// recorded bucket and us-central1. Neither its text nor its formatting
// holds any key material keys.yaml holds. keys.yaml is here and the record
// names the bucket with its CreatedAt. The retry, with Validate healthy,
// opens a session with a Store, minting and creating nothing: keys.yaml's
// bytes are as the first call left them, and the session's keyring is that
// one.
func TestOpenFirstMintThatFailsAtValidateSaysWhatItCreated(t *testing.T) {
	for _, way := range []string{"a 503", "the context cancelled after EnsureBucket"} {
		t.Run(way, func(t *testing.T) {
			r := newM3b10xRig(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cause := "gcs: inspect bucket: 503 Service Unavailable"
			if way == "a 503" {
				r.p.validateErr = errM3b10x503
			} else {
				r.p.cancel, cause = cancel, "context canceled"
			}
			session, err := r.open(ctx, m3b10xMint)
			what := "the first mint stopped by " + way
			failed := m3b10xFailed(t, what, session, err, `the recorded storage bucket for "prod" did not validate: `+cause, true, true)
			recorded := loadStorage(t, r.dir, "prod")
			if recorded == nil || recorded.Bucket == "" || failed.Bucket != recorded.Bucket || recorded.CreatedAt.IsZero() {
				t.Errorf("%s named bucket %q; want the recorded one, with its CreatedAt set", what, failed.Bucket)
			}
			keys := r.keyring(t)
			if keys == nil {
				t.Fatalf("%s left no keys.yaml", what)
			}
			said := err.Error() + "\n" + fmt.Sprintf("%+v", *failed)
			for _, material := range m3b10xKeyMaterial(t, keys) {
				if strings.Contains(said, material) {
					t.Errorf("%s's error holds key material", what)
				}
			}

			r.p.validateErr, r.p.cancel = nil, nil
			again, err := r.open(context.Background(), m3b10xMint)
			if err != nil {
				t.Fatalf("the retry after %s = %s; want a session", way, pathless(err))
			}
			if again.KeyringMinted || again.BucketCreated || again.Store == nil {
				t.Errorf("the retry after %s: keyring minted %t, bucket created %t, Store %t; want a Store and nothing new",
					way, again.KeyringMinted, again.BucketCreated, again.Store != nil)
			}
			if !bytes.Equal(r.keyring(t), keys) {
				t.Errorf("the retry after %s changed keys.yaml", way)
			}
			parsed, perr := datasphere.ParseKeyring(keys)
			if perr != nil {
				t.Fatalf("keys.yaml does not parse: %s", pathless(perr))
			}
			got, gerr := again.Keyring.ActiveKEK()
			want, werr := parsed.ActiveKEK()
			if gerr != nil || werr != nil || got.ID != want.ID {
				t.Errorf("the retry after %s opened another keyring than keys.yaml's", way)
			}
		})
	}
}

// CreatedThenFailedError carries what the call created and the failure,
// and nothing else: its fields are exactly Instance, Bucket and Location
// (strings), KeyringMinted and BucketCreated (bools), Notices ([]string)
// and Err (error), so none of them is a keyring.
func TestCreatedThenFailedErrorCarriesNoKeyring(t *testing.T) {
	want := []string{"Instance string", "Bucket string", "Location string", "KeyringMinted bool", "BucketCreated bool",
		"Notices []string", "Err error"}
	typ := reflect.TypeFor[CreatedThenFailedError]()
	var got []string
	for f := range typ.Fields() {
		got = append(got, f.Name+" "+f.Type.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("CreatedThenFailedError's fields are\n %q\nwant\n %q", got, want)
	}
}

// A writer's first mint whose EnsureBucket reports a forced retention
// window and whose Validate then fails is a *CreatedThenFailedError whose
// Notices are that report's text, alone.
func TestOpenFirstMintThatFailsCarriesItsNotices(t *testing.T) {
	r := newM3b10xRig(t, nil)
	forced := fmt.Errorf("%w: a 7-day window is set by the organization", datasphere.ErrRetentionForced)
	r.p.forced = forced
	r.p.validateErr = errM3b10x503
	session, err := r.open(context.Background(), m3b10xMint)
	failed := m3b10xFailed(t, "the first mint with a notice", session, err,
		`the recorded storage bucket for "prod" did not validate: gcs: inspect bucket: 503 Service Unavailable`, true, true)
	if !slices.Equal(failed.Notices, []string{forced.Error()}) {
		t.Errorf("the first mint with a notice carried notices %q; want %q", failed.Notices, []string{forced.Error()})
	}
}

// The keyring comes before anything is sent: on a writer's mint with no
// keyring here, on a record that names no bucket and on one whose bucket is
// recorded without CreatedAt, keys.yaml is here when the provider's factory
// is handed its one Config and at the one EnsureBucket; and the call reads
// no keys.yaml back.
func TestOpenMintsTheKeyringBeforeAnythingIsSent(t *testing.T) {
	for _, row := range []struct {
		name  string
		store *config.Storage
	}{
		{"no bucket recorded", nil},
		{"a bucket recorded without CreatedAt", m3b10wIntent()},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10xRig(t, row.store)
			reads := observeReads(t)
			session, err := r.open(context.Background(), m3b10xMint)
			if err != nil {
				t.Fatalf("the mint on %s = %s; want a session", row.name, pathless(err))
			}
			if !session.KeyringMinted || !session.BucketCreated {
				t.Errorf("the mint on %s: keyring minted %t, bucket created %t; want both", row.name, session.KeyringMinted, session.BucketCreated)
			}
			if !slices.Equal(r.heldAtConfig, []bool{true}) || !slices.Equal(r.p.heldAtEnsure, []bool{true}) {
				t.Errorf("the mint on %s: keys.yaml here at each Config %v and at each EnsureBucket %v; want here at one of each",
					row.name, r.heldAtConfig, r.p.heldAtEnsure)
			}
			if slices.Contains(reads(), r.dir.InstanceKeyringPath("prod")) {
				t.Errorf("the mint on %s read keys.yaml back", row.name)
			}
		})
	}
}

// A writer's mint whose keyring cannot be written, with prod's datasphere
// directory at mode 0500, fails in today's words for it, the keyring's
// create naming its file relative to the configuration directory, and is
// not a *CreatedThenFailedError. The provider's factory is never handed a
// Config, nothing is ensured or validated, no keys.yaml is made and the
// record's bytes are as they were.
func TestOpenMintWhoseKeyringCannotBeWrittenSendsNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a directory of mode 0500")
	}
	r := newM3b10xRig(t, nil)
	ds := filepath.Dir(r.dir.InstanceKeyringPath("prod"))
	if err := os.MkdirAll(ds, 0o700); err != nil {
		t.Fatal("the datasphere directory could not be made")
	}
	if err := os.Chmod(ds, 0o500); err != nil {
		t.Fatal("the datasphere directory could not be made read-only")
	}
	t.Cleanup(func() { _ = os.Chmod(ds, 0o700) })
	before := r.recordBytes(t)
	session, err := r.open(context.Background(), m3b10xMint)
	const want = `create the storage keyring for "prod": lock instances/prod/datasphere/keys.yaml: permission denied`
	if _, wrapped := errors.AsType[*CreatedThenFailedError](err); session != nil || err == nil || err.Error() != want || wrapped {
		t.Errorf("the mint with keys.yaml unwritable = %t, %q (a CreatedThenFailedError %t); want\n %q", session != nil, pathless(err), wrapped, want)
	}
	if len(r.heldAtConfig) != 0 || len(r.p.ensured) != 0 || len(r.p.validated) != 0 {
		t.Errorf("the mint with keys.yaml unwritable opened the provider %d times, ensured %d and validated %d; want none",
			len(r.heldAtConfig), len(r.p.ensured), len(r.p.validated))
	}
	if r.keyring(t) != nil {
		t.Error("the mint with keys.yaml unwritable made a keys.yaml")
	}
	if !bytes.Equal(r.recordBytes(t), before) {
		t.Error("the mint with keys.yaml unwritable changed the record")
	}
}

// A writer's first mint on a record that names no bucket, whose
// EnsureBucket fails (a plain failure), is a *CreatedThenFailedError in
// today's words ("ensure storage for "prod": …"), with the keyring minted
// and no bucket created, naming the bucket the record now names without
// CreatedAt; keys.yaml is here. The retry ensures that bucket again,
// creates it, and opens a session with a Store on the keyring the first
// call made, minting none: keys.yaml's bytes are as they were.
func TestOpenFirstMintWhoseEnsureFailsKeepsItsKeyring(t *testing.T) {
	r := newM3b10xRig(t, nil)
	r.p.ensureErrs = []error{errors.New("429 rate limited")}
	session, err := r.open(context.Background(), m3b10xMint)
	failed := m3b10xFailed(t, "the first mint whose ensure failed", session, err, `ensure storage for "prod": 429 rate limited`, true, false)
	recorded := loadStorage(t, r.dir, "prod")
	if recorded == nil || recorded.Bucket == "" || failed.Bucket != recorded.Bucket || !recorded.CreatedAt.IsZero() {
		t.Errorf("the first mint whose ensure failed named bucket %q; want the one the record names, without CreatedAt", failed.Bucket)
	}
	keys := r.keyring(t)
	if keys == nil {
		t.Fatal("the first mint whose ensure failed left no keys.yaml")
	}

	again, err := r.open(context.Background(), m3b10xMint)
	if err != nil {
		t.Fatalf("the retry = %s; want a session", pathless(err))
	}
	if again.KeyringMinted || !again.BucketCreated || again.Store == nil || again.Bucket != recorded.Bucket {
		t.Errorf("the retry: keyring minted %t, bucket created %t, Store %t, the recorded bucket %t; want the bucket created on the keyring here",
			again.KeyringMinted, again.BucketCreated, again.Store != nil, again.Bucket == recorded.Bucket)
	}
	if !bytes.Equal(r.keyring(t), keys) {
		t.Error("the retry changed keys.yaml")
	}
}

// A writer's first mint on a record that names no bucket, whose recording
// of the bucket's name fails after the keyring was made (prod's instance
// directory at mode 0500, its datasphere directory writable), is a
// *CreatedThenFailedError in today's words ("record the storage bucket for
// "prod": …"), with the keyring minted, no bucket created and none named;
// nothing is ensured, the record names no bucket and keys.yaml is here.
// With the directory writable again, the retry records and creates the
// bucket on that keyring, minting none: keys.yaml's bytes are as they were.
func TestOpenFirstMintWhoseRecordCannotBeSavedKeepsItsKeyring(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a directory of mode 0500")
	}
	r := newM3b10xRig(t, nil)
	if err := os.MkdirAll(filepath.Dir(r.dir.InstanceKeyringPath("prod")), 0o700); err != nil {
		t.Fatal("the datasphere directory could not be made")
	}
	inst := r.dir.InstancePath("prod")
	if err := os.Chmod(inst, 0o500); err != nil {
		t.Fatal("the instance's directory could not be made read-only")
	}
	t.Cleanup(func() { _ = os.Chmod(inst, 0o700) })
	session, err := r.open(context.Background(), m3b10xMint)
	failed, ok := errors.AsType[*CreatedThenFailedError](err)
	if session != nil || !ok {
		t.Fatalf("the first mint whose record could not be saved = %t, %q; want a *CreatedThenFailedError", session != nil, pathless(err))
	}
	if !strings.HasPrefix(failed.Err.Error(), `record the storage bucket for "prod": `) || failed.Error() != failed.Err.Error() ||
		!failed.KeyringMinted || failed.BucketCreated || failed.Bucket != "" {
		t.Errorf("the first mint whose record could not be saved = %q, keyring minted %t, bucket created %t, bucket named %t; "+
			"want the record's words, the keyring minted and no bucket", pathless(err), failed.KeyringMinted, failed.BucketCreated, failed.Bucket != "")
	}
	if len(r.p.ensured) != 0 || loadStorage(t, r.dir, "prod") != nil {
		t.Errorf("the first mint whose record could not be saved ensured %d buckets or recorded one", len(r.p.ensured))
	}
	keys := r.keyring(t)
	if keys == nil {
		t.Fatal("the first mint whose record could not be saved left no keys.yaml")
	}

	if err := os.Chmod(inst, 0o700); err != nil {
		t.Fatal("the instance's directory could not be made writable again")
	}
	again, err := r.open(context.Background(), m3b10xMint)
	if err != nil {
		t.Fatalf("the retry = %s; want a session", pathless(err))
	}
	if again.KeyringMinted || !again.BucketCreated || again.Store == nil {
		t.Errorf("the retry: keyring minted %t, bucket created %t, Store %t; want the bucket created on the keyring here",
			again.KeyringMinted, again.BucketCreated, again.Store != nil)
	}
	if !bytes.Equal(r.keyring(t), keys) {
		t.Error("the retry changed keys.yaml")
	}
}

// With a keyring here, a writer's mint whose bucket is created and then
// fails Validate is a *CreatedThenFailedError in today's words, with the
// bucket created and no keyring minted, and keys.yaml's bytes are as they
// were. With a keyring here and the bucket created before the call, the
// same failure is today's error itself, not a *CreatedThenFailedError: the
// call created nothing.
func TestOpenWithAKeyringHereSaysOnlyTheBucketItCreated(t *testing.T) {
	const want = `the recorded storage bucket for "prod" did not validate: gcs: inspect bucket: 503 Service Unavailable`
	for _, row := range []struct {
		name    string
		store   *config.Storage
		created bool
	}{
		{"no bucket recorded", nil, true},
		{"a bucket recorded without CreatedAt", m3b10wIntent(), true},
		{"a created bucket", ensuredBucket("farcast-prod-0badc0de", ""), false},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10xRig(t, row.store)
			mintKeyring(t, r.dir, "prod")
			keys := r.keyring(t)
			r.p.validateErr = errM3b10x503
			session, err := r.open(context.Background(), m3b10xMint)
			what := "the mint with a keyring here on " + row.name
			if row.created {
				failed := m3b10xFailed(t, what, session, err, want, false, true)
				if failed.Bucket == "" {
					t.Errorf("%s named no bucket", what)
				}
			} else if _, wrapped := errors.AsType[*CreatedThenFailedError](err); session != nil || err == nil || err.Error() != want || wrapped {
				t.Errorf("%s = %t, %q (a CreatedThenFailedError %t); want\n %q", what, session != nil, pathless(err), wrapped, want)
			}
			if !bytes.Equal(r.keyring(t), keys) {
				t.Errorf("%s changed keys.yaml", what)
			}
		})
	}
}

// The keyring's stat failing (prod's datasphere directory made, then
// unsearchable): on a record whose bucket was created, a writer's mint,
// the writer and a read, and on a record that names no bucket and on one
// whose bucket is recorded without CreatedAt, a writer's mint, each fail
// with the stat's error, in its words, naming keys.yaml relative to the
// configuration directory (fs.ErrPermission), which is neither a
// *KeyringNotHereError nor a *CreatedThenFailedError. The provider's
// factory is never handed a Config, nothing is ensured or validated, and
// the record's bytes are as they were.
func TestOpenKeyringStatThatFailsSendsNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches a directory of mode 000, so the stat would not fail")
	}
	const want = "stat instances/prod/datasphere/keys.yaml: permission denied"
	created := func() *config.Storage { return ensuredBucket("farcast-prod-0badc0de", "") }
	for _, row := range []struct {
		name  string
		store func() *config.Storage
		opt   Options
	}{
		{"a created bucket; the writer's mint", created, m3b10xMint},
		{"a created bucket; the writer", created, Options{Role: RoleWriter}},
		{"a created bucket; a read", created, Options{Role: RoleRead}},
		{"no bucket recorded; the writer's mint", func() *config.Storage { return nil }, m3b10xMint},
		{"a bucket recorded without CreatedAt; the writer's mint", m3b10wIntent, m3b10xMint},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10xRig(t, row.store())
			ds := filepath.Dir(r.dir.InstanceKeyringPath("prod"))
			if err := os.MkdirAll(ds, 0o700); err != nil {
				t.Fatal("the datasphere directory could not be made")
			}
			if err := os.Chmod(ds, 0); err != nil {
				t.Fatal("the datasphere directory could not be made unsearchable")
			}
			t.Cleanup(func() { _ = os.Chmod(ds, 0o700) })
			before := r.recordBytes(t)
			session, err := r.open(context.Background(), row.opt)
			_, notHere := errors.AsType[*KeyringNotHereError](err)
			_, wrapped := errors.AsType[*CreatedThenFailedError](err)
			if session != nil || !errors.Is(err, fs.ErrPermission) || err.Error() != want || notHere || wrapped {
				t.Errorf("%s with the stat failing = %t, %q (not here %t, wrapped %t); want the stat's error\n %q",
					row.name, session != nil, pathless(err), notHere, wrapped, want)
			}
			if len(r.heldAtConfig) != 0 || len(r.p.ensured) != 0 || len(r.p.validated) != 0 {
				t.Errorf("%s with the stat failing opened the provider %d times, ensured %d and validated %d; want none",
					row.name, len(r.heldAtConfig), len(r.p.ensured), len(r.p.validated))
			}
			if !bytes.Equal(r.recordBytes(t), before) {
				t.Errorf("%s with the stat failing changed the record", row.name)
			}
		})
	}
}

// Reads mint nothing. With no keyring here, a read and the writer's open
// without a mint, of a record whose bucket is recorded without CreatedAt,
// are each refused in the old words, word for word, neither a
// *KeyringNotHereError nor a *CreatedThenFailedError, having handed the
// factory one Config and validated once; a read of a record that names no
// bucket is refused as having no storage yet. No keys.yaml is made and the
// record's bytes are as they were. With a keyring here, a read of a created
// bucket opens a session with a Store, minting and creating nothing.
func TestOpenReadsAreUnchangedByTheMint(t *testing.T) {
	const old = `instance "prod" has no storage keyring yet; a command that writes will create it`
	for _, row := range []struct {
		name  string
		store *config.Storage
		opt   Options
		want  string
	}{
		{"a read of a bucket recorded without CreatedAt", m3b10wIntent(), Options{Role: RoleRead}, old},
		{"the writer without a mint on a bucket recorded without CreatedAt", m3b10wIntent(), Options{Role: RoleWriter}, old},
		{"a read of a record that names no bucket", nil, Options{Role: RoleRead}, `instance "prod" has no storage yet; a command that writes will create it`},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10xRig(t, row.store)
			before := r.recordBytes(t)
			session, err := r.open(context.Background(), row.opt)
			_, notHere := errors.AsType[*KeyringNotHereError](err)
			_, wrapped := errors.AsType[*CreatedThenFailedError](err)
			if session != nil || err == nil || err.Error() != row.want || notHere || wrapped {
				t.Errorf("%s = %t, %q (not here %t, wrapped %t); want\n %q", row.name, session != nil, pathless(err), notHere, wrapped, row.want)
			}
			if row.store != nil && (len(r.heldAtConfig) != 1 || len(r.p.validated) != 1 || len(r.p.ensured) != 0) {
				t.Errorf("%s opened the provider %d times, validated %d and ensured %d; want one Config and one Validate",
					row.name, len(r.heldAtConfig), len(r.p.validated), len(r.p.ensured))
			}
			if r.keyring(t) != nil {
				t.Errorf("%s made a keys.yaml", row.name)
			}
			if !bytes.Equal(r.recordBytes(t), before) {
				t.Errorf("%s changed the record", row.name)
			}
		})
	}

	t.Run("a keyring here; a read of a created bucket", func(t *testing.T) {
		r := newM3b10xRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
		mintKeyring(t, r.dir, "prod")
		session, err := r.open(context.Background(), Options{Role: RoleRead})
		if err != nil {
			t.Fatalf("a read with a keyring here = %s; want a session", pathless(err))
		}
		if session.Store == nil || session.KeyringMinted || session.BucketCreated {
			t.Errorf("a read with a keyring here: Store %t, keyring minted %t, bucket created %t; want a Store and nothing new",
				session.Store != nil, session.KeyringMinted, session.BucketCreated)
		}
	})
}

// openKeyring never mints. On a writer's mint, with a keyring here, of a
// record whose bucket is recorded without CreatedAt, whose keys.yaml is
// removed during EnsureBucket, the call fails with *KeyringNotHereError's
// words for prod, as a *CreatedThenFailedError with the bucket created and
// no keyring minted, and no keys.yaml is made. On a read of a record whose
// bucket is recorded without CreatedAt, with no keyring here, whose record
// another writer confirms (its CreatedAt set) during Validate, the read is
// a *KeyringNotHereError for prod, in its words, and no keys.yaml is made.
// On a read of a record whose bucket was created, with a keyring here,
// whose keys.yaml and metadata.yaml are both removed during Validate, the
// read is a *KeyringNotHereError for prod, in its words.
func TestOpenKeyringNeverMintsAfterTheProviderIsOpened(t *testing.T) {
	t.Run("keys.yaml removed during the call", func(t *testing.T) {
		r := newM3b10xRig(t, m3b10wIntent())
		mintKeyring(t, r.dir, "prod")
		r.p.atEnsure = func() {
			if err := os.Remove(r.dir.InstanceKeyringPath("prod")); err != nil {
				t.Error("keys.yaml could not be removed")
			}
		}
		session, err := r.open(context.Background(), m3b10xMint)
		_ = m3b10xFailed(t, "the mint whose keys.yaml went away", session, err, m3b10wNotHere, false, true)
		if _, notHere := errors.AsType[*KeyringNotHereError](err); !notHere {
			t.Errorf("the mint whose keys.yaml went away = %q; want a *KeyringNotHereError under it", pathless(err))
		}
		if r.keyring(t) != nil {
			t.Error("the mint whose keys.yaml went away made a keys.yaml")
		}
	})

	t.Run("a read whose record another writer confirms", func(t *testing.T) {
		r := newM3b10xRig(t, m3b10wIntent())
		r.p.atValidate = func() {
			meta, err := r.dir.LoadInstanceMetadata("prod")
			if err != nil {
				t.Error("the record could not be loaded")
				return
			}
			meta.Storage.CreatedAt = time.Date(2026, 8, 1, 0, 0, 1, 0, time.UTC)
			if err := r.dir.SaveInstanceMetadata("prod", meta); err != nil {
				t.Error("the record could not be saved")
			}
		}
		session, err := r.open(context.Background(), Options{Role: RoleRead})
		notHere, ok := errors.AsType[*KeyringNotHereError](err)
		if session != nil || !ok || notHere.Instance != "prod" || err.Error() != m3b10wNotHere {
			t.Errorf("the read of a record confirmed meanwhile = %t, %q; want\n %q", session != nil, pathless(err), m3b10wNotHere)
		}
		if r.keyring(t) != nil {
			t.Error("the read of a record confirmed meanwhile made a keys.yaml")
		}
	})

	t.Run("a read whose keys.yaml and record go away", func(t *testing.T) {
		r := newM3b10xRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
		mintKeyring(t, r.dir, "prod")
		r.p.atValidate = func() {
			if os.Remove(r.dir.InstanceKeyringPath("prod")) != nil || os.Remove(r.record) != nil {
				t.Error("keys.yaml or the record could not be removed")
			}
		}
		session, err := r.open(context.Background(), Options{Role: RoleRead})
		notHere, ok := errors.AsType[*KeyringNotHereError](err)
		if session != nil || !ok || notHere.Instance != "prod" || err.Error() != m3b10wNotHere {
			t.Errorf("the read whose keys.yaml and record went away = %t, %q; want\n %q", session != nil, pathless(err), m3b10wNotHere)
		}
	})
}
