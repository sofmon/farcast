package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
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
)

// ADR 0024 M3b.10, builder C: storage cp's upload (D1) and secret set (D2)
// write as the instance's writer, and only after their consent. cp asks its
// question on stdin in a terminal, or takes --yes; secret set asks on the
// controlling terminal, never on stdin, which may carry the value, or takes
// --yes. Nothing of the instance's storage is opened before the yes, and
// what each checks before it asks, it checks with nothing of Google. No
// failure message here quotes a path, an email, a key or a drawn ID: what a
// command said is shown through printable. No test here reaches the GCS
// adapter: every record a writer opens names a journaled fake registered
// for the test, and no test opens /dev/tty.

// The new texts, word for word, written out rather than taken from the
// constants, so a change of their words fails (T-10).
const (
	m3b10cCpYes        = "'farcast storage cp' needs a terminal to confirm an upload, or --yes"
	m3b10cSecretSetYes = "'farcast secret set' asks on the controlling terminal, never on stdin, which may carry the value; " +
		"with no controlling terminal, or with --output json, pass --yes"
	m3b10cForceObject = " With --force, a destination that already exists is replaced, and what it held cannot be recovered: " +
		"soft delete is disabled on the bucket."
	m3b10cForceSecret = " With --force, a secret of that name that already exists is replaced, and what it held cannot be recovered."
)

// m3b10cCpQuestion is storage cp's question, word for word, for an upload
// of summary to dst on instance.
func m3b10cCpQuestion(summary, dst, instance string) string {
	return fmt.Sprintf("Upload %s to %s, as instance %q's writer? Before the first upload its storage bucket is ensured, "+
		"and created if its record names none or it is missing at Google, and this machine's keyring is created if it holds none.",
		summary, dst, instance)
}

// m3b10cSecretQuestion is secret set's question, word for word.
func m3b10cSecretQuestion(app, name string, size int, instance string) string {
	return fmt.Sprintf("Store %s's secret %q, %d bytes, in instance %q's storage, as the instance's writer? "+
		"Before the write its storage bucket is ensured, and created if its record names none or it is missing at Google.",
		app, name, size, instance)
}

// m3b10cAnswers is a terminal's lines, read as stdin or as the controlling
// terminal: it counts the bytes read, calls at once before the first read,
// and records what is written to it and whether it was closed.
type m3b10cAnswers struct {
	mu      sync.Mutex
	r       *strings.Reader
	read    int
	at      func()
	written bytes.Buffer
	closed  bool
}

func newM3b10cAnswers(lines string) *m3b10cAnswers {
	return &m3b10cAnswers{r: strings.NewReader(lines)}
}

func (a *m3b10cAnswers) Read(p []byte) (int, error) {
	a.mu.Lock()
	at := a.at
	a.at = nil
	a.mu.Unlock()
	if at != nil {
		at()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n, err := a.r.Read(p)
	a.read += n
	return n, err
}

func (a *m3b10cAnswers) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.written.Write(p)
}

func (a *m3b10cAnswers) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	return nil
}

// bytesRead is how many bytes of the lines were read.
func (a *m3b10cAnswers) bytesRead() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.read
}

// shown is what was written to it.
func (a *m3b10cAnswers) shown() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.written.String()
}

func (a *m3b10cAnswers) wasClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

// m3b10cTerminal is the controlling terminal as a test sets it: how many
// times it was opened.
type m3b10cTerminal struct{ opened atomic.Int64 }

// controllingTerminalFor sets controllingTerminalDefault, for the rest of the
// test, to answer from tty, counting each open; tty nil opens nothing and
// refuses with err.
func controllingTerminalFor(t *testing.T, tty *m3b10cAnswers, err error) *m3b10cTerminal {
	t.Helper()
	term := &m3b10cTerminal{}
	prev := controllingTerminalDefault
	controllingTerminalDefault = func() (io.ReadWriteCloser, error) {
		term.opened.Add(1)
		if tty == nil {
			return nil, err
		}
		return tty, nil
	}
	t.Cleanup(func() { controllingTerminalDefault = prev })
	return term
}

// m3b10cCall is one call the journaled cloud saw, and how many bytes of
// the answers had been read when it was made.
type m3b10cCall struct {
	Op       string
	Answered int
}

// m3b10cCloud is dataCloud journaled: each call a storage session makes of
// it, and each Config its factory was handed.
type m3b10cCloud struct {
	*dataCloud
	answered func() int

	mu      sync.Mutex
	calls   []m3b10cCall
	configs []datasphere.Config
}

func (c *m3b10cCloud) note(op string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := 0
	if c.answered != nil {
		a = c.answered()
	}
	c.calls = append(c.calls, m3b10cCall{op, a})
}

// seen is every call so far.
func (c *m3b10cCloud) seen() []m3b10cCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

// opened is every Config the factory was handed.
func (c *m3b10cCloud) opened() []datasphere.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.configs)
}

func (c *m3b10cCloud) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	c.note("Validate")
	return c.dataCloud.Validate(ctx, ref)
}

func (c *m3b10cCloud) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	c.note("EnsureBucket")
	return c.dataCloud.EnsureBucket(ctx, spec)
}

func (c *m3b10cCloud) List(ctx context.Context, bucket, prefix string) ([]datasphere.ObjectInfo, error) {
	c.note("List")
	return c.dataCloud.List(ctx, bucket, prefix)
}

func (c *m3b10cCloud) Put(ctx context.Context, bucket string, obj datasphere.Object) error {
	c.note("Put")
	return c.dataCloud.Put(ctx, bucket, obj)
}

func (c *m3b10cCloud) PutStream(ctx context.Context, bucket string, obj datasphere.StreamObject) error {
	c.note("PutStream")
	return c.dataCloud.PutStream(ctx, bucket, obj)
}

func (c *m3b10cCloud) Get(ctx context.Context, bucket, name string) (*datasphere.Object, error) {
	c.note("Get")
	return c.dataCloud.Get(ctx, bucket, name)
}

func (c *m3b10cCloud) Delete(ctx context.Context, bucket, name string) error {
	c.note("Delete")
	return c.dataCloud.Delete(ctx, bucket, name)
}

func (c *m3b10cCloud) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	c.note("DeleteBucket")
	return c.dataCloud.DeleteBucket(ctx, ref)
}

// journalCloud registers a journaled cloud over f, under a name unique to
// the test, and records it as name's storage provider in dir; each call is
// journaled with answered's count.
func journalCloud(t *testing.T, dir config.Dir, name string, f *dataCloud, answered func() int) *m3b10cCloud {
	t.Helper()
	c := &m3b10cCloud{dataCloud: f, answered: answered}
	provider := fmt.Sprintf("m3b10c-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(cfg datasphere.Config) (datasphere.Provider, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.configs = append(c.configs, cfg)
		return c, nil
	})
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.Storage.Provider = provider
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return c
}

// m3b10cRig is newDataEnv's "prod" on the Google-made-key route, its
// storage a journaled cloud, every resolution of the storage token seam
// journaled; both count the answers read from answers.
type m3b10cRig struct {
	env      *Env
	out, err *bytes.Buffer
	dir      config.Dir
	cloud    *m3b10cCloud
	tokens   *storageTokenJournal
	answers  *m3b10cAnswers
}

func newM3b10cRig(t *testing.T, mode output.Mode, answers *m3b10cAnswers) *m3b10cRig {
	t.Helper()
	env, out, errb, dir, f := newDataEnv(t, mode)
	count := func() int { return answers.bytesRead() }
	r := &m3b10cRig{env: env, out: out, err: errb, dir: dir, answers: answers}
	r.cloud = journalCloud(t, dir, "prod", f, count)
	r.tokens = recordStorageTokensCounting(t, count)
	env.In = answers
	return r
}

// m3b10cAddScope adds the application scope ns/app to instance's keyring in
// dir, as deploying the application would.
func m3b10cAddScope(t *testing.T, dir config.Dir, instance, ns, app string) {
	t.Helper()
	data, err := dir.LoadInstanceKeyring(instance)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceKeyring", err)
	}
	keyring, err := datasphere.ParseKeyring(data)
	if err != nil {
		stepFailed(t, "datasphere.ParseKeyring", err)
	}
	scope, err := datasphere.NewAppScope(ns, app)
	if err != nil {
		stepFailed(t, "datasphere.NewAppScope", err)
	}
	grown, err := keyring.AddScope(scope)
	if err != nil {
		stepFailed(t, "keyring.AddScope", err)
	}
	encoded, err := grown.Marshal()
	if err != nil {
		stepFailed(t, "keyring.Marshal", err)
	}
	if err := dir.SaveInstanceKeyring(instance, data, encoded); err != nil {
		stepFailed(t, "dir.SaveInstanceKeyring", err)
	}
}

// m3b10cLocal writes data to a fresh file and returns its path.
func m3b10cLocal(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal("a local file could not be written")
	}
	return path
}

// m3b10cKeyFilesRead fails t if reads saw name's credentials.yaml or its
// keys.yaml read.
func m3b10cKeyFilesRead(t *testing.T, what string, dir config.Dir, name string, reads []string) {
	t.Helper()
	if slices.Contains(reads, installerKeyPath(dir, name)) {
		t.Errorf("%s read credentials.yaml", what)
	}
	if slices.Contains(reads, dir.InstanceKeyringPath(name)) {
		t.Errorf("%s read keys.yaml", what)
	}
}

// m3b10cOneWriter fails t unless the journal saw exactly one resolution, the
// writer's, with consent k and Cloud Storage's scopes, made after the first
// answer byte when answered.
func m3b10cOneWriter(t *testing.T, what string, got []storageResolution, k devicekey.ConsentKind, answered bool) {
	t.Helper()
	if len(got) != 1 || got[0].Kind != sourceWriter || got[0].Consent != k || got[0].Scopes != kube.ScopesStorage ||
		(answered && got[0].Answered == 0) || (!answered && got[0].Answered != 0) {
		t.Errorf("%s resolved %v; want once, the writer with consent %d and Cloud Storage's scopes, %s the answer", what, got, k,
			map[bool]string{true: "after", false: "with no"}[answered])
	}
}

// m3b10cAfterTheAnswer fails t unless every call in calls was made after
// the first answer byte was read, and at least one was made.
func m3b10cAfterTheAnswer(t *testing.T, what string, calls []m3b10cCall) {
	t.Helper()
	if len(calls) == 0 {
		t.Errorf("%s made no call of the bucket", what)
	}
	for _, c := range calls {
		if c.Answered == 0 {
			t.Errorf("%s made %s before the answer was read; the calls were %v", what, c.Op, calls)
			return
		}
	}
}

// Test 17 (D1): with no terminal and no --yes an upload is refused, a
// usage error, exit 2, in msgStorageCpYes's words, through the router as a
// script runs it, in either output mode: nothing is resolved, the bucket is
// never called, neither credentials.yaml nor keys.yaml is read, and nothing
// changes. The refusal comes before the writer's key is looked at: with
// credentials.yaml deleted it is still msgStorageCpYes, not
// msgInstallerKeyMissing (credential_missing, exit 1). In human output
// isInteractive is set to say no terminal; under --output json it is left
// at its default and stdin is a character device (devNullTerminal), which
// isTerminal takes for a terminal, so the refusal there is --output json's
// alone. This machine holds prod's keyring (fixtureKeyringHere): with none
// here for its created bucket, the upload is refused before, in
// msgUploadNoKeyring's words (TestM3b10iUploadRefusesWithNoKeyringForACreatedBucket).
func TestM3b10cStorageCpUploadNeedsATerminalOrYes(t *testing.T) {
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		for _, deleted := range []bool{false, true} {
			name := m3b8cModeName(mode)
			if deleted {
				name += "; credentials.yaml deleted"
			}
			t.Run(name, func(t *testing.T) {
				stdin := io.Reader(strings.NewReader(""))
				if mode == output.ModeJSON {
					stdin = devNullTerminal(t)
				} else {
					setInteractive(t, false)
				}
				r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
				fixtureKeyringHere(t, r.dir, "prod")
				if deleted {
					if err := os.Remove(installerKeyPath(r.dir, "prod")); err != nil {
						t.Fatal("credentials.yaml could not be removed")
					}
				}
				src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
				before := treeOf(t, r.dir.Path())
				reads := observeConfigReads(t)
				args := []string{"farcast", "--config", string(r.dir), "storage", "cp", src, "prod:app/q3.csv"}
				if mode == output.ModeJSON {
					args = append(args[:3:3], append([]string{"-o", "json"}, args[3:]...)...)
				}
				var outb, errb bytes.Buffer
				code := run(context.Background(), args, stdin, &outb, &errb)
				out, errOut := outb.String(), errb.String()
				if code != 2 || out != "" || !strings.Contains(errOut, m3b10cCpYes) {
					t.Errorf("exit %d, stdout of %d bytes, stderr %q; want exit 2 and %q", code, len(out), printable(errOut), m3b10cCpYes)
				}
				if got := r.tokens.Resolutions(); len(got) != 0 {
					t.Errorf("an upload with neither resolved %v; want nothing", got)
				}
				if got := r.cloud.seen(); len(got) != 0 {
					t.Errorf("an upload with neither called the bucket: %v", got)
				}
				m3b10cKeyFilesRead(t, "an upload with neither", r.dir, "prod", reads())
				sameTree(t, "an upload with neither", before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// Test 18: answered no in a terminal, an upload asks its question, word for
// word, on stderr, prints "Aborted." and returns no error, having written
// nothing: nothing is resolved, the bucket is never called, and nothing in
// the configuration directory changes, so no keyring is minted and the
// bucket's CreatedAt is not stamped. Its record names a bucket recorded
// without CreatedAt, with no keyring here, where a yes would mint the
// keyring (since the operator's decision D8, fix round 9, an upload to a
// created bucket with no keyring here is refused before its question); that
// no bucket is minted before or without consent on a record that names none
// is test 37's (TestNoStorageWriteBeforeConsent, its upload "the record
// naming no bucket").
func TestM3b10cStorageCpUploadAnsweredNoWritesNothing(t *testing.T) {
	setInteractive(t, true)
	answers := newM3b10cAnswers("n\n")
	r := newM3b10cRig(t, output.ModeHuman, answers)
	m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
	src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
	before := treeOf(t, r.dir.Path())

	err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, []string{src, "prod:app/q3.csv"})
	if err != nil {
		t.Fatalf("answered no: %s", m3b9dSaid(err))
	}
	question := m3b10cCpQuestion("1 file(s), 10 B", "prod:app/q3.csv", "prod") + " [y/N]: "
	if answers.bytesRead() == 0 || r.err.String() != question+"Aborted.\n" || r.out.Len() != 0 {
		t.Errorf("answered no, %d answer bytes read, stderr %q, %d bytes on stdout; want the question, then Aborted.",
			answers.bytesRead(), printable(r.err.String()), r.out.Len())
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("answered no, the upload resolved %v; want nothing", got)
	}
	if got := r.cloud.seen(); len(got) != 0 {
		t.Errorf("answered no, the upload called the bucket: %v", got)
	}
	sameTree(t, "an upload answered no", before, treeOf(t, r.dir.Path()))
}

// Test 19: after a terminal's yes, or under --yes, an upload resolves the
// writer once, with that consent (ConsentAnswered, ConsentYes) and Cloud
// Storage's scopes, and only after the answer; every call of the bucket
// comes after it; the object is written, and the keyring this machine did
// not hold is minted, with the key-loss warning. Under --yes no question is
// printed and nothing is read. The question names the upload, and under
// --force it ends by saying what --force may destroy, which it says only
// then. The record names a bucket recorded without CreatedAt: since the
// operator's decision D8 (fix round 9) no keyring is minted here for one
// that was created.
func TestM3b10cStorageCpUploadWritesAsTheWriterAfterTheYes(t *testing.T) {
	for _, row := range []struct {
		name  string
		flags []string
		asked bool
		force bool
		want  devicekey.ConsentKind
	}{
		{"a terminal's yes", nil, true, false, devicekey.ConsentAnswered},
		{"--yes", []string{"--yes"}, false, false, devicekey.ConsentYes},
		{"--force; a terminal's yes", []string{"--force"}, true, true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			answers := newM3b10cAnswers("y\n")
			r := newM3b10cRig(t, output.ModeHuman, answers)
			m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
			if row.force {
				seedData(t, dataSession(t, r.env), map[string][]byte{"app/q3.csv": []byte("first")})
				if _, err := os.Stat(r.dir.InstanceKeyringPath("prod")); err != nil {
					t.Fatal("seeding minted no keyring")
				}
			}
			calls := len(r.cloud.seen())
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))

			err := withFlags(t, &storageCpCommand{}, row.flags...).Run(t.Context(), r.env, []string{src, "prod:app/q3.csv"})
			if err != nil {
				t.Fatalf("%s: %s\n%s", row.name, m3b9dSaid(err), printable(r.err.String()))
			}
			question := m3b10cCpQuestion("1 file(s), 10 B", "prod:app/q3.csv", "prod")
			switch {
			case !row.asked && (answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Upload ")):
				t.Errorf("%s asked a question, or read %d answer bytes; want neither", row.name, answers.bytesRead())
			case row.asked && row.force && strings.Count(r.err.String(), question+m3b10cForceObject+" [y/N]: ") != 1:
				t.Errorf("%s: stderr %q; want the question once, ending with what --force replaces", row.name, printable(r.err.String()))
			case row.asked && !row.force && (strings.Count(r.err.String(), question+" [y/N]: ") != 1 || strings.Contains(r.err.String(), "With --force")):
				t.Errorf("%s: stderr %q; want the question once, and nothing of --force", row.name, printable(r.err.String()))
			}
			m3b10cOneWriter(t, row.name, r.tokens.Resolutions(), row.want, row.asked)
			if row.asked {
				m3b10cAfterTheAnswer(t, row.name, r.cloud.seen()[calls:])
			}
			if got := readStored(t, dataSession(t, r.env), "app/q3.csv"); got != "quarterly\n" {
				t.Errorf("%s stored %q; want the file's bytes", row.name, got)
			}
			if !row.force && !keyLossLine.MatchString(r.err.String()) {
				t.Errorf("%s minted the keyring without the key-loss warning:\n%s", row.name, printable(r.err.String()))
			}
		})
	}
}

// Test 20: an upload whose source is missing, or a directory without -r,
// is refused before it asks: the source's own error, nothing of the
// answers read, nothing resolved, the bucket never called.
func TestM3b10cStorageCpUploadRefusesAMissingSourceBeforeItAsks(t *testing.T) {
	for _, row := range []struct {
		name  string
		src   func(t *testing.T) string
		check func(err error) bool
	}{
		{"a missing source", func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") },
			func(err error) bool { return errors.Is(err, fs.ErrNotExist) }},
		{"a directory without -r", func(t *testing.T) string { return t.TempDir() },
			func(err error) bool {
				return exitCodeOf(err) == 2 && strings.Contains(err.Error(), "is a directory; pass --recursive")
			}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			answers := newM3b10cAnswers("y\n")
			r := newM3b10cRig(t, output.ModeHuman, answers)
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, []string{row.src(t), "prod:app/q3.csv"})
			if err == nil || !row.check(err) {
				t.Errorf("%s: %s; want the source refused", row.name, m3b9dSaid(err))
			}
			if answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Upload ") {
				t.Errorf("%s asked, or read %d answer bytes", row.name, answers.bytesRead())
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", row.name, got)
			}
			if got := r.cloud.seen(); len(got) != 0 {
				t.Errorf("%s called the bucket: %v", row.name, got)
			}
			sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
		})
	}
}

// Test 21: an upload over an object that exists, without --force or
// --skip-existing, is refused in the usage words it always had, after the
// answer and after the writer's resolution: whether the destination exists
// is read by the writer, after the yes. Nothing is written.
func TestM3b10cStorageCpUploadRefusesAnExistingObjectAfterTheYes(t *testing.T) {
	setInteractive(t, true)
	answers := newM3b10cAnswers("y\n")
	r := newM3b10cRig(t, output.ModeHuman, answers)
	seedData(t, dataSession(t, r.env), map[string][]byte{"app/q3.csv": []byte("first")})
	calls := len(r.cloud.seen())
	writes := r.cloud.putStreams + r.cloud.puts
	src := m3b10cLocal(t, "q3.csv", []byte("second"))

	err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, []string{src, "prod:app/q3.csv"})
	if exitCodeOf(err) != 2 || !strings.Contains(err.Error(), "prod:app/q3.csv already exists; pass --force to replace it or --skip-existing to leave it") {
		t.Fatalf("the upload over an object = %s; want its usage refusal", m3b9dSaid(err))
	}
	if answers.bytesRead() == 0 {
		t.Error("the existing object was refused before the question was answered")
	}
	m3b10cOneWriter(t, "the refused upload", r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
	m3b10cAfterTheAnswer(t, "the refused upload", r.cloud.seen()[calls:])
	if r.cloud.putStreams+r.cloud.puts != writes {
		t.Error("the refused upload wrote an object")
	}
	if got := readStored(t, dataSession(t, r.env), "app/q3.csv"); got != "first" {
		t.Errorf("the object changed under a refusal: %q", got)
	}
}

// Test 22 (departure 14): an upload with nothing to upload, -r over an empty
// directory, prints its result and asks nothing, resolves nothing and calls
// no bucket, with no --yes: in a terminal, with no terminal in human
// output, and under --output json alike. Its result names the record's
// bucket, or none when the record names no storage.
func TestM3b10cAnEmptyUploadOpensNothing(t *testing.T) {
	for _, row := range []struct {
		name        string
		interactive bool
	}{
		{"a terminal", true},
		{"no terminal", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			answers := newM3b10cAnswers("y\n")
			r := newM3b10cRig(t, output.ModeHuman, answers)
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{t.TempDir(), "prod:app/"})
			if err != nil || !strings.Contains(r.out.String(), "uploaded 0 object(s)") {
				t.Errorf("the empty upload = %s, %q; want it reported", m3b9dSaid(err), printable(r.out.String()))
			}
			if answers.bytesRead() != 0 || r.err.Len() != 0 {
				t.Errorf("the empty upload read %d answer bytes and printed %q on stderr; want neither", answers.bytesRead(), printable(r.err.String()))
			}
			if len(r.tokens.Resolutions()) != 0 || len(r.cloud.seen()) != 0 {
				t.Errorf("the empty upload resolved %v and called the bucket %v; want neither", r.tokens.Resolutions(), r.cloud.seen())
			}
			sameTree(t, "the empty upload", before, treeOf(t, r.dir.Path()))
		})
	}
	for _, row := range []struct {
		name    string
		storage bool
		bucket  string
	}{
		{"--output json; a bucket recorded", true, dataBucket},
		{"--output json; no storage recorded", false, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10cRig(t, output.ModeJSON, newM3b10cAnswers(""))
			if !row.storage {
				meta, err := r.dir.LoadInstanceMetadata("prod")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				meta.Storage = nil
				if err := r.dir.SaveInstanceMetadata("prod", meta); err != nil {
					stepFailed(t, "dir.SaveInstanceMetadata", err)
				}
				// A record with no storage resolves to the GCS adapter, which
				// no test may reach: a resolution here is refused.
				resolved := 0
				prev := storageTokensDefault
				storageTokensDefault = func(roleSource) (datasphere.TokenSource, error) {
					resolved++
					return nil, errRefusingDefault
				}
				t.Cleanup(func() {
					storageTokensDefault = prev
					if resolved != 0 {
						t.Errorf("the empty upload resolved %d token sources", resolved)
					}
				})
			}
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{t.TempDir(), "prod:app/"})
			if err != nil {
				t.Fatalf("the empty upload: %s", m3b9dSaid(err))
			}
			var got map[string]any
			if err := json.Unmarshal(r.out.Bytes(), &got); err != nil {
				t.Fatalf("the empty upload printed %q, which is not JSON", printable(r.out.String()))
			}
			want := map[string]any{"direction": "upload", "instance": "prod", "bucket": row.bucket, "objects": float64(0), "status": "copied"}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the empty upload printed %v; want %v", got, want)
			}
			if len(r.tokens.Resolutions()) != 0 || len(r.cloud.seen()) != 0 {
				t.Errorf("the empty upload resolved %v and called the bucket %v; want neither", r.tokens.Resolutions(), r.cloud.seen())
			}
			sameTree(t, "the empty upload", before, treeOf(t, r.dir.Path()))
		})
	}
}

// m3b10cCertificateRecord is "atlas" with its writer and its reader on the
// certificate route (googleRouteRecord's, the keyring minted), its storage a
// journaled cloud counting answered's answers, every storage open resolved
// for real (resolveStorageTokens) with the certificate route's seams logged
// over a federation fake. It returns the directory, the cloud, the
// identity log and the federation.
func m3b10cCertificateRecord(t *testing.T, answered func() int) (config.Dir, *m3b10cCloud, *identityLog, *kubetest.Federation) {
	t.Helper()
	dir, _ := m3b9aRecord(t, config.RouteCertificate)
	cloud := journalCloud(t, dir, "atlas", newDataCloud("atlas"), answered)
	prev := storageTokensDefault
	storageTokensDefault = resolveStorageTokens
	t.Cleanup(func() { storageTokensDefault = prev })
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	return dir, cloud, log, fake
}

// m3b10cFederatedWriter fails t unless the cloud's factory was handed, once,
// the federated writer's token source for Cloud Storage's scopes alone; the
// writer's keys were opened once, with consent k, and never before the
// answer (atAnswer, the writer's calls then); nothing was sent to the
// federation; and credentials.yaml was never read.
func m3b10cFederatedWriter(t *testing.T, what string, dir config.Dir, cloud *m3b10cCloud, log *identityLog, fake *kubetest.Federation,
	k devicekey.ConsentKind, atAnswer []identityCall, reads []string) {
	t.Helper()
	configs := cloud.opened()
	if len(configs) != 1 {
		t.Fatalf("%s opened the bucket %d times; want once", what, len(configs))
	}
	rt, ok := configs[0].Tokens.(*kube.RoleTokens)
	if !ok || rt == nil || !rt.Federated() || rt.Role() != kube.Writer || rt.Scopes() != kube.ScopesStorage ||
		len(configs[0].Credentials) != 0 || configs[0].Ambient {
		t.Errorf("%s opened the bucket with %T; want the federated writer's token source for Cloud Storage's scopes alone", what, configs[0].Tokens)
	}
	if len(atAnswer) != 0 {
		t.Errorf("%s opened the writer before the answer: %+v", what, atAnswer)
	}
	writerOpenedWith(t, what, log, k)
	if got := fake.Requests(); len(got) != 0 {
		t.Errorf("%s sent %d requests to the federation", what, len(got))
	}
	if slices.Contains(reads, installerKeyPath(dir, "atlas")) {
		t.Errorf("%s read credentials.yaml on the certificate route", what)
	}
}

// Test 23: on the certificate route an upload is the federated writer's,
// after its consent, under --yes (with --output json) and after a
// terminal's yes: the bucket is opened once, with the federated writer's
// token source for Cloud Storage's scopes, resolved for real; the writer's
// keys are opened with the consent given, never before the answer; every
// call of the bucket comes after the answer; nothing is sent to the
// federation (the fake cloud mints no token), credentials.yaml is never
// read, and the object is written.
func TestM3b10cStorageCpUploadOnTheCertificateRouteIsTheFederatedWriter(t *testing.T) {
	for _, row := range []struct {
		name  string
		mode  output.Mode
		flags []string
		asked bool
		want  devicekey.ConsentKind
	}{
		{"--yes", output.ModeJSON, []string{"--yes"}, false, devicekey.ConsentYes},
		{"a terminal's yes", output.ModeHuman, nil, true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.asked)
			answers := newM3b10cAnswers("y\n")
			dir, cloud, log, fake := m3b10cCertificateRecord(t, answers.bytesRead)
			var atAnswer []identityCall
			answers.at = func() { atAnswer = writerCalls(log) }
			reads := observeConfigReads(t)
			env, _, errb := testEnvBoth(dir, row.mode)
			env.In = answers
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))

			if err := withFlags(t, &storageCpCommand{}, row.flags...).Run(t.Context(), env, []string{src, "atlas:app/q3.csv"}); err != nil {
				t.Fatalf("%s: %s (kind %s)\n%s", row.name, m3b9dSaid(err), kindOf(classified(err)), printable(errb.String()))
			}
			if (answers.bytesRead() != 0) != row.asked {
				t.Errorf("%s read %d answer bytes", row.name, answers.bytesRead())
			}
			m3b10cFederatedWriter(t, row.name, dir, cloud, log, fake, row.want, atAnswer, reads())
			if row.asked {
				m3b10cAfterTheAnswer(t, row.name, cloud.seen())
			}
			if cloud.putStreams != 1 {
				t.Errorf("%s streamed %d objects; want one", row.name, cloud.putStreams)
			}
		})
	}
}

// m3b10cSecretRig is secretEnv's "prod" (a keyholder recorded, its keyring
// holding the scopes of apps/api and apps/web), its storage a journaled
// cloud and every resolution of the storage token seam journaled, both
// counting what has been read of tty, which is the controlling terminal
// (controllingTerminalFor); stdin is a reader holding stdin, which the rig
// returns too.
func m3b10cSecretRig(t *testing.T, mode output.Mode, stdin string, tty *m3b10cAnswers) (*m3b10cRig, *strings.Reader, *m3b10cTerminal) {
	t.Helper()
	env, out, errb, dir, f := newDataEnv(t, mode)
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	mintAppScopes(t, env, "apps", "api", "web")
	in := strings.NewReader(stdin)
	env.In = in
	count := func() int { return tty.bytesRead() }
	r := &m3b10cRig{env: env, out: out, err: errb, dir: dir, answers: tty}
	r.cloud = journalCloud(t, dir, "prod", f, count)
	r.tokens = recordStorageTokensCounting(t, count)
	return r, in, controllingTerminalFor(t, tty, nil)
}

// m3b10cStored is what the bucket holds under key, read through a session
// of the test's own, or "" with ok false when it holds nothing there.
func m3b10cStored(t *testing.T, env *Env, key string) (string, bool) {
	t.Helper()
	session := dataSession(t, env)
	exists, err := objectExists(context.Background(), session, key)
	if err != nil {
		stepFailed(t, "objectExists", err)
	}
	if !exists {
		return "", false
	}
	return readStored(t, session, key), true
}

// Test 24 (PLAN:680, D2): secret set's question is asked on the controlling
// terminal, never on stdin, and its outcome is told there, not on stderr.
// (a) With --from-file, a "y" waiting on stdin and the terminal answering
// no: "Aborted." on the terminal, nothing written, stdin unread. (b) The
// terminal closed: "input closed", nothing written, stdin unread. (c) The
// value read from stdin and the terminal answering yes: the question on the
// terminal, the secret written once, as the writer with ConsentAnswered,
// after the answer. (d) Under --force the question ends by saying what
// --force replaces, which it says only then. The terminal is closed after
// each run.
func TestM3b10cSecretSetsQuestionNeverReadsStdin(t *testing.T) {
	const key = "app/apps/api/secrets/TOKEN"
	question := m3b10cSecretQuestion("apps/api", "TOKEN", 6, "prod")

	t.Run("a; the terminal answers no", func(t *testing.T) {
		tty := newM3b10cAnswers("n\n")
		r, stdin, _ := m3b10cSecretRig(t, output.ModeHuman, "y\n", tty)
		value := m3b10cLocal(t, "value", []byte("s3cret"))
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &secretSetCommand{}, "--from-file", value).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
		if err != nil {
			t.Fatalf("answered no: %s", m3b9dSaid(err))
		}
		if tty.shown() != question+" [y/N]: Aborted.\n" || !tty.wasClosed() {
			t.Errorf("the terminal showed %q (closed %t); want the question, then Aborted., and closed", printable(tty.shown()), tty.wasClosed())
		}
		if strings.Contains(r.err.String(), "Aborted.") || strings.Contains(r.err.String(), "Store ") || r.out.Len() != 0 {
			t.Errorf("answered no, stderr %q and %d bytes on stdout; want the question and its outcome on the terminal alone", printable(r.err.String()), r.out.Len())
		}
		if stdin.Len() != 2 {
			t.Errorf("answered no on the terminal, %d bytes of stdin were read; want none", 2-stdin.Len())
		}
		if got := r.tokens.Resolutions(); len(got) != 0 || len(r.cloud.seen()) != 0 {
			t.Errorf("answered no, secret set resolved %v and called the bucket %v; want neither", got, r.cloud.seen())
		}
		sameTree(t, "secret set answered no", before, treeOf(t, r.dir.Path()))
	})

	t.Run("b; the terminal is closed", func(t *testing.T) {
		tty := newM3b10cAnswers("")
		r, stdin, _ := m3b10cSecretRig(t, output.ModeHuman, "y\n", tty)
		value := m3b10cLocal(t, "value", []byte("s3cret"))
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &secretSetCommand{}, "--from-file", value).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
		if err == nil || err.Error() != "input closed" {
			t.Errorf("a closed terminal = %s; want input closed", m3b9dSaid(err))
		}
		if stdin.Len() != 2 || !tty.wasClosed() {
			t.Errorf("a closed terminal: %d bytes of stdin read, the terminal closed %t; want none read, and closed", 2-stdin.Len(), tty.wasClosed())
		}
		if got := r.tokens.Resolutions(); len(got) != 0 || len(r.cloud.seen()) != 0 {
			t.Errorf("a closed terminal, secret set resolved %v and called the bucket %v; want neither", got, r.cloud.seen())
		}
		sameTree(t, "secret set with a closed terminal", before, treeOf(t, r.dir.Path()))
	})

	t.Run("c; the value on stdin; the terminal answers yes", func(t *testing.T) {
		tty := newM3b10cAnswers("y\n")
		r, stdin, _ := m3b10cSecretRig(t, output.ModeHuman, "s3cret\n", tty)
		if err := withFlags(t, &secretSetCommand{}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"}); err != nil {
			t.Fatalf("answered yes: %s", m3b9dSaid(err))
		}
		if stdin.Len() != 0 {
			t.Error("the value was not read from stdin")
		}
		if tty.shown() != question+" [y/N]: " || strings.Contains(r.err.String(), "Store ") || !tty.wasClosed() {
			t.Errorf("the terminal showed %q, stderr %q; want the question on the terminal alone, nothing of --force, and the terminal closed",
				printable(tty.shown()), printable(r.err.String()))
		}
		m3b10cOneWriter(t, "secret set answered yes", r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
		if got := r.cloud.seen(); len(got) == 0 || slices.ContainsFunc(got, func(c m3b10cCall) bool { return c.Answered == 0 }) ||
			len(slices.DeleteFunc(slices.Clone(got), func(c m3b10cCall) bool { return c.Op != "Put" })) != 1 {
			t.Errorf("secret set answered yes called the bucket %v; want every call after the answer, and one write", got)
		}
		if got, ok := m3b10cStored(t, r.env, key); !ok || got != "s3cret" {
			t.Errorf("secret set stored %q (%t); want the value read from stdin", got, ok)
		}
	})

	t.Run("d; --force", func(t *testing.T) {
		tty := newM3b10cAnswers("y\n")
		r, _, _ := m3b10cSecretRig(t, output.ModeHuman, "first\n", tty)
		if err := setSecret(t, r.env, []string{"prod", "apps/api", "TOKEN"}, &secretSetCommand{}); err != nil {
			t.Fatalf("the first secret set: %s", m3b9dSaid(err))
		}
		r.env.In = strings.NewReader("s3cret\n")
		if err := withFlags(t, &secretSetCommand{}, "--force").Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"}); err != nil {
			t.Fatalf("--force: %s", m3b9dSaid(err))
		}
		if tty.shown() != question+m3b10cForceSecret+" [y/N]: " {
			t.Errorf("under --force the terminal showed %q; want the question, ending with what --force replaces", printable(tty.shown()))
		}
		if got, ok := m3b10cStored(t, r.env, key); !ok || got != "s3cret" {
			t.Errorf("--force stored %q (%t); want the new value", got, ok)
		}
	})
}

// Test 25 (D2): with no controlling terminal, or under --output json,
// secret set needs --yes: a usage error, exit 2, in msgSecretSetYes's
// words, through the router as a script runs it. --from-file says only
// where the value comes from, and is not consent. Under --output json the
// terminal is never opened, and otherwise it is opened once; nothing is
// read from it. Nothing is resolved, the bucket is never called and
// nothing changes. The refusal comes before the writer's key is looked at
// (whole7 R7-2, fix round 7): with credentials.yaml removed, under
// --output json with a terminal that would answer yes and with no
// controlling terminal in human output, it is still msgSecretSetYes, exit
// 2, and stderr does not say msgInstallerKeyMissing.
func TestM3b10cSecretSetNeedsAControllingTerminalOrYes(t *testing.T) {
	keyMissing := fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod")
	for _, row := range []struct {
		name     string
		json     bool
		fromFile bool
		terminal bool
		deleted  bool
	}{
		{"no controlling terminal; the value on stdin", false, false, false, false},
		{"--output json; a terminal that would answer yes", true, false, true, false},
		{"no controlling terminal; --from-file", false, true, false, false},
		{"--output json; --from-file", true, true, true, false},
		{"--output json; a terminal that would answer yes; credentials.yaml removed", true, false, true, true},
		{"no controlling terminal; credentials.yaml removed", false, false, false, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			tty := newM3b10cAnswers("y\n")
			r, _, _ := m3b10cSecretRig(t, output.ModeHuman, "", tty)
			if row.deleted {
				if err := os.Remove(installerKeyPath(r.dir, "prod")); err != nil {
					t.Fatal("credentials.yaml could not be removed")
				}
			}
			term := controllingTerminalFor(t, tty, nil)
			if !row.terminal {
				term = controllingTerminalFor(t, nil, errNoControllingTerminal)
			}
			args := []string{"farcast", "--config", string(r.dir)}
			if row.json {
				args = append(args, "-o", "json")
			}
			args = append(args, "secret", "set", "prod", "apps/api", "TOKEN")
			if row.fromFile {
				args = append(args, "--from-file", m3b10cLocal(t, "value", []byte("s3cret")))
			}
			before := treeOf(t, r.dir.Path())
			var out, errb bytes.Buffer
			code := run(context.Background(), args, strings.NewReader("s3cret\n"), &out, &errb)
			if code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), m3b10cSecretSetYes) {
				t.Errorf("exit %d, stdout of %d bytes, stderr %q; want exit 2 and %q", code, out.Len(), printable(errb.String()), m3b10cSecretSetYes)
			}
			if strings.Contains(errb.String(), keyMissing) {
				t.Errorf("stderr %q says msgInstallerKeyMissing; want the consent's refusal before the writer's key", printable(errb.String()))
			}
			opened := term.opened.Load()
			switch {
			case row.json && opened != 0:
				t.Errorf("under --output json the terminal was opened %d times; want never", opened)
			case !row.json && opened != 1:
				t.Errorf("the terminal was asked for %d times; want once", opened)
			}
			if tty.bytesRead() != 0 {
				t.Error("the terminal was read")
			}
			if got := r.tokens.Resolutions(); len(got) != 0 || len(r.cloud.seen()) != 0 {
				t.Errorf("secret set with neither resolved %v and called the bucket %v; want neither", got, r.cloud.seen())
			}
			sameTree(t, "secret set with neither", before, treeOf(t, r.dir.Path()))
		})
	}
}

// Test 26 (D2): the value, the application's scope and the secret's name
// are checked before the terminal is opened, with nothing of Google: an
// empty value, a name that is not one, an application never deployed (a
// keyring without its scope, in appScope's words), and no keyring at all
// (in msgSecretSetNoKeyring's words, word for word, exit 1) are each
// refused with the terminal never opened, nothing resolved, the bucket
// never called, the record unchanged and keys.yaml still absent where it
// was.
func TestM3b10cSecretSetChecksTheValueScopeAndNameBeforeItAsks(t *testing.T) {
	const noKeyring = `this machine holds no storage keyring for instance "prod", so apps/api's scope cannot be checked and nothing was created; ` +
		`copy the keyring here with 'farcast storage key import', or, if the instance's storage was never deployed, run 'farcast storage deploy prod'`
	for _, row := range []struct {
		name    string
		keyring bool
		stdin   string
		app     string
		secret  string
		want    string
	}{
		{"an empty value", true, "", "apps/api", "TOKEN", `refusing to store an empty value for "TOKEN"`},
		{"a name that is not one", true, "v", "apps/api", "../TOKEN", "secret name"},
		{"an application never deployed", true, "v", "apps/never", "TOKEN", `instance "prod" has no storage scope for apps/never`},
		{"no keyring", false, "v", "apps/api", "TOKEN", noKeyring},
	} {
		t.Run(row.name, func(t *testing.T) {
			tty := newM3b10cAnswers("y\n")
			var r *m3b10cRig
			var term *m3b10cTerminal
			if row.keyring {
				r, _, term = m3b10cSecretRig(t, output.ModeHuman, row.stdin, tty)
			} else {
				r = newM3b10cRig(t, output.ModeHuman, tty)
				r.env.In = strings.NewReader(row.stdin)
				term = controllingTerminalFor(t, tty, nil)
			}
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &secretSetCommand{}).Run(t.Context(), r.env, []string{"prod", row.app, row.secret})
			switch {
			case err == nil || !strings.Contains(err.Error(), row.want):
				t.Errorf("%s = %s; want a refusal containing %q", row.name, m3b9dSaid(err), row.want)
			case !row.keyring && (err.Error() != row.want || exitCodeOf(err) != 1):
				t.Errorf("%s = %s (exit %d); want exactly %q, exit 1", row.name, m3b9dSaid(err), exitCodeOf(err), row.want)
			}
			if n := term.opened.Load(); n != 0 || tty.bytesRead() != 0 {
				t.Errorf("%s opened the terminal %d times; want never", row.name, n)
			}
			if got := r.tokens.Resolutions(); len(got) != 0 || len(r.cloud.seen()) != 0 {
				t.Errorf("%s resolved %v and called the bucket %v; want neither", row.name, got, r.cloud.seen())
			}
			if _, err := os.Stat(r.dir.InstanceKeyringPath("prod")); (err == nil) != row.keyring {
				t.Errorf("%s: keys.yaml exists %t; want %t", row.name, err == nil, row.keyring)
			}
			sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
		})
	}
}

// Test 27: a secret that exists, set again without --force, is refused in
// the usage words it always had, after the terminal's yes and after the
// writer's resolution: whether it exists is read by the writer, after the
// yes. Its value is unchanged.
func TestM3b10cSecretSetRefusesAnExistingSecretAfterTheYes(t *testing.T) {
	tty := newM3b10cAnswers("y\n")
	r, _, _ := m3b10cSecretRig(t, output.ModeHuman, "first\n", tty)
	if err := setSecret(t, r.env, []string{"prod", "apps/api", "TOKEN"}, &secretSetCommand{}); err != nil {
		t.Fatalf("the first secret set: %s", m3b9dSaid(err))
	}
	resolved, calls := len(r.tokens.Resolutions()), len(r.cloud.seen())
	r.env.In = strings.NewReader("second\n")
	err := withFlags(t, &secretSetCommand{}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
	if exitCodeOf(err) != 2 || err.Error() != `apps/api already has a secret named "TOKEN"; pass --force to replace it` {
		t.Fatalf("setting an existing secret = %s; want its usage refusal", m3b9dSaid(err))
	}
	if tty.bytesRead() == 0 {
		t.Error("the existing secret was refused before the question was answered")
	}
	m3b10cOneWriter(t, "the refused secret set", r.tokens.Resolutions()[resolved:], devicekey.ConsentAnswered, true)
	m3b10cAfterTheAnswer(t, "the refused secret set", r.cloud.seen()[calls:])
	if got, ok := m3b10cStored(t, r.env, "app/apps/api/secrets/TOKEN"); !ok || got != "first" {
		t.Errorf("the refused secret set left %q (%t); want the first value", got, ok)
	}
}

// Test 28: secret set with the controlling terminal left at the package's
// default in a test, which refuses, returns that refusal as it is, not as
// msgSecretSetYes's usage error: only errNoControllingTerminal is the
// absence of a terminal. Nothing is resolved or written.
func TestM3b10cSecretSetLeftAtTheTerminalDefaultRefuses(t *testing.T) {
	r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
	mintAppScopes(t, r.env, "apps", "api")
	calls := len(r.cloud.seen())
	r.env.In = strings.NewReader("s3cret\n")
	before := treeOf(t, r.dir.Path())
	err := withFlags(t, &secretSetCommand{}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
	if !errors.Is(err, errRefusingDefault) || exitCodeOf(err) == 2 {
		t.Errorf("secret set with the terminal at its default = %s (exit %d); want the refusing default, as it is", m3b9dSaid(err), exitCodeOf(err))
	}
	if got := r.tokens.Resolutions(); len(got) != 0 || len(r.cloud.seen()) != calls {
		t.Errorf("secret set with the terminal at its default resolved %v and called the bucket; want neither", got)
	}
	sameTree(t, "secret set with the terminal at its default", before, treeOf(t, r.dir.Path()))
}

// openDescriptors is how many file descriptors this process holds, as
// /dev/fd lists them; the test is skipped where it lists none.
func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skip("this system lists no /dev/fd")
	}
	return len(entries)
}

// Test 29: terminalAt refuses what is not a terminal with
// errNoControllingTerminal, whose words name no path: a path that does not
// exist, a directory, and a regular file, which it closes, so a run of
// many such opens holds no more descriptors after than before. The garbage
// collector is held off while they are counted: an *os.File left open is
// closed by its cleanup when collected, which would hide a leak. No test
// opens /dev/tty.
func TestM3b10cTerminalAtRefusesWhatIsNotATerminal(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "not-a-terminal")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal("the regular file could not be written")
	}
	for name, path := range map[string]string{
		"a path that does not exist": filepath.Join(root, "missing"),
		"a directory":                root,
		"a regular file":             file,
	} {
		tty, err := terminalAt(path)
		switch {
		case tty != nil:
			_ = tty.Close()
			t.Errorf("terminalAt opened %s", name)
		case !errors.Is(err, errNoControllingTerminal) || err.Error() != "cli: this process has no controlling terminal":
			t.Errorf("terminalAt of %s refused otherwise: %s", name, m3b9dSaid(err))
		case strings.Contains(err.Error(), root):
			t.Errorf("terminalAt's refusal of %s names its path", name)
		}
	}
	const opens = 256
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	held := openDescriptors(t)
	for range opens {
		if tty, err := terminalAt(file); tty != nil || err == nil {
			t.Fatal("terminalAt opened a regular file")
		}
	}
	if now := openDescriptors(t); now-held >= opens/2 {
		t.Errorf("after %d refused opens of a regular file this process holds %d more descriptors; want them closed", opens, now-held)
	}
}

// Test 30: on the certificate route secret set is the federated writer's,
// after its consent, under --yes (with --output json) and after the
// controlling terminal's yes, as test 23 shows of an upload: the bucket is
// opened once, with the federated writer's token source for Cloud
// Storage's scopes, resolved for real; the writer's keys are opened with
// the consent given, never before the answer; every call of the bucket
// comes after the answer; nothing is sent to the federation,
// credentials.yaml is never read, and the secret is written.
func TestM3b10cSecretSetOnTheCertificateRouteIsTheFederatedWriter(t *testing.T) {
	for _, row := range []struct {
		name  string
		mode  output.Mode
		flags []string
		asked bool
		want  devicekey.ConsentKind
	}{
		{"--yes", output.ModeJSON, []string{"--yes"}, false, devicekey.ConsentYes},
		{"a terminal's yes", output.ModeHuman, nil, true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			tty := newM3b10cAnswers("y\n")
			dir, cloud, log, fake := m3b10cCertificateRecord(t, tty.bytesRead)
			m3b10cAddScope(t, dir, "atlas", "apps", "api")
			var atAnswer []identityCall
			tty.at = func() { atAnswer = writerCalls(log) }
			controllingTerminalFor(t, tty, nil)
			reads := observeConfigReads(t)
			env, _, errb := testEnvBoth(dir, row.mode)
			env.In = strings.NewReader("s3cret\n")

			if err := withFlags(t, &secretSetCommand{}, row.flags...).Run(t.Context(), env, []string{"atlas", "apps/api", "TOKEN"}); err != nil {
				t.Fatalf("%s: %s (kind %s)\n%s", row.name, m3b9dSaid(err), kindOf(classified(err)), printable(errb.String()))
			}
			if (tty.bytesRead() != 0) != row.asked {
				t.Errorf("%s read %d bytes of the terminal", row.name, tty.bytesRead())
			}
			m3b10cFederatedWriter(t, row.name, dir, cloud, log, fake, row.want, atAnswer, reads())
			if row.asked {
				m3b10cAfterTheAnswer(t, row.name, cloud.seen())
			}
			if cloud.puts != 1 {
				t.Errorf("%s wrote %d objects; want one", row.name, cloud.puts)
			}
		})
	}
}

// m3b10cStreamed is what the bucket holds under key, streamed through a
// session of the test's own.
func m3b10cStreamed(t *testing.T, env *Env, key string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := spaceFor(t, dataSession(t, env), key).ReadStream(context.Background(), key, &buf); err != nil {
		stepFailed(t, "ReadStream", err)
	}
	return buf.Bytes()
}

// m3b10cUploadRefused fails t unless an upload in r, refused before its
// question, was refused as a usage error, exit 2, in want's words, word for
// word, and asked nothing, read no answer byte, resolved nothing, called no
// bucket and left the tree as before.
func m3b10cUploadRefused(t *testing.T, what string, r *m3b10cRig, err error, want string, before map[string]string) {
	t.Helper()
	if err == nil || err.Error() != want || exitCodeOf(err) != 2 {
		t.Errorf("%s = %s (exit %d); want exactly %q, exit 2", what, m3b9dSaid(err), exitCodeOf(err), printable(want))
	}
	if r.answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Upload ") {
		t.Errorf("%s asked, or read %d answer bytes; want neither: stderr %q", what, r.answers.bytesRead(), printable(r.err.String()))
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got := r.cloud.seen(); len(got) != 0 {
		t.Errorf("%s called the bucket: %v", what, got)
	}
	sameTree(t, what, before, treeOf(t, r.dir.Path()))
}

// m3b10cRemoveWriterKeys removes the writer role's keys from name's
// identity store in dir, as a machine that holds none would be.
func m3b10cRemoveWriterKeys(t *testing.T, dir config.Dir, name string) {
	t.Helper()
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
}

// m3b10cNoWriterKeys is the certificate route's refusal of a writer whose
// keys this machine does not hold, for name, in full.
func m3b10cNoWriterKeys(name string) string {
	return fmt.Sprintf(`instance %q's writer on the certificate route was not opened at the role's keys: this machine holds no keys for the role; `+deviceAddWriterAt,
		name, name)
}

// Test 19's rows (fix round 1, Q-1): an upload whose writer's key this
// machine does not hold is refused before its question (writerKeyHere), in
// a terminal and under --yes alike: on the Google-made-key route, with
// prod's keyring here (fixtureKeyringHere), a missing credentials.yaml, in
// msgInstallerKeyMissing's words; on the certificate
// route a store holding no writer's keys, in identityStoreRefused's, the
// writer's state alone asked of the store. Each is credential_missing,
// exit 1; no answer byte is read, nothing is asked, no storage token
// source is resolved, the bucket is never opened or called, and the tree
// is as it was.
func TestM3b10cStorageCpUploadRefusesAWriterKeyNotHereBeforeItAsks(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, asked := range []bool{true, false} {
			how := "--yes"
			if asked {
				how = "a terminal"
			}
			t.Run(string(route)+"; "+how, func(t *testing.T) {
				setInteractive(t, asked)
				answers := newM3b10cAnswers("y\n")
				var (
					dir      config.Dir
					env      *Env
					errb     *bytes.Buffer
					cloud    *m3b10cCloud
					name     string
					want     string
					resolved func() int
					log      *identityLog
				)
				if route == config.RouteGoogleMadeKey {
					r := newM3b10cRig(t, output.ModeHuman, answers)
					fixtureKeyringHere(t, r.dir, "prod")
					if err := os.Remove(installerKeyPath(r.dir, "prod")); err != nil {
						t.Fatal("credentials.yaml could not be removed")
					}
					dir, env, errb, cloud, name = r.dir, r.env, r.err, r.cloud, "prod"
					resolved = func() int { return len(r.tokens.Resolutions()) }
					want = fmt.Sprintf(msgInstallerKeyMissing, name, name)
				} else {
					dir, cloud, log, _ = m3b10cCertificateRecord(t, answers.bytesRead)
					var n atomic.Int64
					prev := storageTokensDefault
					storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
						n.Add(1)
						return prev(src)
					}
					t.Cleanup(func() { storageTokensDefault = prev })
					resolved = func() int { return int(n.Load()) }
					name = "atlas"
					m3b10cRemoveWriterKeys(t, dir, name)
					env, _, errb = testEnvBoth(dir, output.ModeHuman)
					env.In = answers
					want = m3b10cNoWriterKeys(name)
				}
				var flags []string
				if !asked {
					flags = []string{"--yes"}
				}
				src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
				before := treeOf(t, dir.Path())

				err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), env, []string{src, name + ":app/q3.csv"})
				m3b9aRefused(t, "an upload with no writer's key here", err, want)
				if exitCodeOf(err) != 1 {
					t.Errorf("an upload with no writer's key here exited %d; want 1", exitCodeOf(err))
				}
				if answers.bytesRead() != 0 || strings.Contains(errb.String(), "Upload ") {
					t.Errorf("an upload with no writer's key here asked, or read %d answer bytes: stderr %q", answers.bytesRead(), printable(errb.String()))
				}
				if n := resolved(); n != 0 {
					t.Errorf("an upload with no writer's key here resolved %d storage token sources; want none", n)
				}
				if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
					t.Errorf("an upload with no writer's key here opened the bucket %d times and called it %v", len(opened), got)
				}
				if log != nil {
					if got := log.Calls(); !slices.Equal(got, m3b9cWriterState) {
						t.Errorf("the identity store saw %+v; want the writer's state alone, %+v", got, m3b9cWriterState)
					}
				}
				sameTree(t, "an upload with no writer's key here", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// Test 19's rows (fix round 1, P-2): the question names a recursive
// upload's files and the sum of their bytes, and its destination in
// terminalText's form. Two files of 300 and 500 bytes are asked as
// "2 file(s), 800 B", and after the yes both are stored and reported as
// 800 B; a destination key holding an ESC and a CR is asked in its quoted
// form, with neither byte on stderr, and answered no, resolves nothing,
// calls no bucket and leaves the tree as it was. Each holds prod's keyring
// here (fixtureKeyringHere).
func TestM3b10cStorageCpUploadQuestionSumsAndQuotes(t *testing.T) {
	t.Run("two files of different sizes", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("y\n")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		tree := t.TempDir()
		a, b := bytes.Repeat([]byte("a"), 300), bytes.Repeat([]byte("b"), 500)
		for name, data := range map[string][]byte{"a.txt": a, "b.txt": b} {
			if err := os.WriteFile(filepath.Join(tree, name), data, 0o600); err != nil {
				t.Fatal("a local file could not be written")
			}
		}
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{tree, "prod:app/two/"})
		if err != nil {
			t.Fatalf("the two-file upload: %s\n%s", m3b9dSaid(err), printable(r.err.String()))
		}
		question := m3b10cCpQuestion("2 file(s), 800 B", "prod:app/two/", "prod") + " [y/N]: "
		if strings.Count(r.err.String(), question) != 1 {
			t.Errorf("the two-file upload asked %q; want the question once, naming 2 file(s), 800 B", printable(r.err.String()))
		}
		if !strings.Contains(r.out.String(), "uploaded 2 object(s) (800 B)") {
			t.Errorf("the two-file upload reported %q; want 2 object(s), 800 B", printable(r.out.String()))
		}
		session := dataSession(t, r.env)
		if readStored(t, session, "app/two/a.txt") != string(a) || readStored(t, session, "app/two/b.txt") != string(b) {
			t.Error("the two-file upload did not store each file's bytes")
		}
	})

	t.Run("a destination holding an ESC and a CR", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("n\n")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
		const dst = "prod:app/\x1b[2K\rdocs/q3.csv"
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, []string{src, dst})
		if err != nil {
			t.Fatalf("answered no: %s", m3b9dSaid(err))
		}
		quoted := `"prod:app/\x1b[2K\rdocs/q3.csv"`
		question := m3b10cCpQuestion("1 file(s), 10 B", quoted, "prod") + " [y/N]: "
		if got := r.err.String(); got != question+"Aborted.\n" || strings.ContainsAny(got, "\x1b\r") {
			t.Errorf("the question was %q; want the destination quoted and neither control byte", printable(got))
		}
		if len(r.tokens.Resolutions()) != 0 || len(r.cloud.seen()) != 0 {
			t.Errorf("answered no, the upload resolved %v and called the bucket %v", r.tokens.Resolutions(), r.cloud.seen())
		}
		sameTree(t, "an upload answered no", before, treeOf(t, r.dir.Path()))
	})
}

// Test 19's rows (fix round 1, P-1): a recursive upload follows a link to a
// file, and its question, its result and what is stored are all the
// target's size; it refuses a link to a directory inside the tree before
// its question, as a usage error, exit 2, naming the link; and a source
// that is itself a link to a directory is walked as that directory, its
// keys relative to it. The two that upload hold prod's keyring here
// (fixtureKeyringHere).
func TestM3b10cStorageCpUploadFollowsLinksToFilesOnly(t *testing.T) {
	t.Run("a link to a 5 MiB file outside the tree", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("y\n")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		data := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16)
		outside := m3b10cLocal(t, "db.dump", data)
		tree := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(tree, "db.dump")); err != nil {
			t.Fatal("the link could not be made")
		}
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{tree, "prod:app/exports/"})
		if err != nil {
			t.Fatalf("the upload through a link: %s\n%s", m3b9dSaid(err), printable(r.err.String()))
		}
		question := m3b10cCpQuestion("1 file(s), 5.0 MiB", "prod:app/exports/", "prod") + " [y/N]: "
		if strings.Count(r.err.String(), question) != 1 {
			t.Errorf("the upload through a link asked %q; want 1 file(s), 5.0 MiB", printable(r.err.String()))
		}
		if !strings.Contains(r.out.String(), "uploaded 1 object(s) (5.0 MiB)") {
			t.Errorf("the upload through a link reported %q; want 1 object(s), 5.0 MiB", printable(r.out.String()))
		}
		if got := m3b10cStreamed(t, r.env, "app/exports/db.dump"); !bytes.Equal(got, data) {
			t.Errorf("the upload through a link stored %d bytes; want the target's %d", len(got), len(data))
		}
	})

	t.Run("a link to a directory inside the tree", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		tree := t.TempDir()
		if err := os.WriteFile(filepath.Join(tree, "a.txt"), []byte("alpha"), 0o600); err != nil {
			t.Fatal("a local file could not be written")
		}
		link := filepath.Join(tree, "sub")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal("the link could not be made")
		}
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{tree, "prod:app/x/"})
		m3b10cUploadRefused(t, "a tree holding a link to a directory", r, err,
			link+" is a link to a directory; storage cp -r does not follow it", before)
	})

	t.Run("a source that is a link to a directory", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("y\n")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		target := t.TempDir()
		if err := os.MkdirAll(filepath.Join(target, "sub"), 0o700); err != nil {
			t.Fatal("a local directory could not be made")
		}
		for name, data := range map[string]string{"a.txt": "alpha", "sub/b.txt": "bravo!"} {
			if err := os.WriteFile(filepath.Join(target, filepath.FromSlash(name)), []byte(data), 0o600); err != nil {
				t.Fatal("a local file could not be written")
			}
		}
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal("the link could not be made")
		}
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{link, "prod:app/x/"})
		if err != nil {
			t.Fatalf("the upload of a linked directory: %s\n%s", m3b9dSaid(err), printable(r.err.String()))
		}
		question := m3b10cCpQuestion("2 file(s), 11 B", "prod:app/x/", "prod") + " [y/N]: "
		if strings.Count(r.err.String(), question) != 1 {
			t.Errorf("the upload of a linked directory asked %q; want 2 file(s), 11 B", printable(r.err.String()))
		}
		session := dataSession(t, r.env)
		if readStored(t, session, "app/x/a.txt") != "alpha" || readStored(t, session, "app/x/sub/b.txt") != "bravo!" {
			t.Error("the upload of a linked directory did not store its files under keys relative to it")
		}
	})
}

// Test 19's rows (fix round 1, P-4): an upload to a key datasphere would
// refuse, a single file to a key ending in "/", is refused before its
// question, in a terminal and under --yes alike, as a usage error, exit 2,
// naming the destination and the rule: nothing is asked or read, nothing
// resolved, the bucket never called, keys.yaml not created, and the tree is
// as it was.
func TestM3b10cStorageCpUploadRefusesAnInvalidKeyBeforeItAsks(t *testing.T) {
	for _, asked := range []bool{true, false} {
		how := "--yes"
		if asked {
			how = "a terminal"
		}
		t.Run(how, func(t *testing.T) {
			setInteractive(t, asked)
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("y\n"))
			var flags []string
			if !asked {
				flags = []string{"--yes"}
			}
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{src, "prod:app/reports/"})
			m3b10cUploadRefused(t, "an upload to a key ending in /", r, err,
				`refusing to upload to prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was opened`, before)
			if _, err := os.Stat(r.dir.InstanceKeyringPath("prod")); err == nil {
				t.Error("an upload to a key ending in / created keys.yaml")
			}
		})
	}
}

// m3b10cSecretCertificateRig is test 30's "atlas" on the certificate route,
// apps/api's scope in its keyring, its controlling terminal answering from
// tty, and stdin holding a value: the env, its stderr, the cloud and the
// identity log.
func m3b10cSecretCertificateRig(t *testing.T, tty *m3b10cAnswers) (config.Dir, *Env, *bytes.Buffer, *m3b10cCloud, *identityLog) {
	t.Helper()
	dir, cloud, log, _ := m3b10cCertificateRecord(t, tty.bytesRead)
	m3b10cAddScope(t, dir, "atlas", "apps", "api")
	controllingTerminalFor(t, tty, nil)
	env, _, errb := testEnvBoth(dir, output.ModeHuman)
	env.In = strings.NewReader("s3cret\n")
	return dir, env, errb, cloud, log
}

// Test 24's rows (fix round 1, Q-1): secret set whose writer's key this
// machine does not hold is refused before its question (writerKeyHere), on
// the controlling terminal and under --yes alike: on the Google-made-key
// route a missing credentials.yaml, in msgInstallerKeyMissing's words; on
// the certificate route a store holding no writer's keys, in
// identityStoreRefused's, the writer's state alone asked of the store.
// Each is credential_missing, exit 1; nothing is shown on or read from the
// terminal, no storage token source is resolved, the bucket is never opened
// or called, and the tree is as it was.
func TestM3b10cSecretSetRefusesAWriterKeyNotHereBeforeItAsks(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, asked := range []bool{true, false} {
			how := "--yes"
			if asked {
				how = "a terminal"
			}
			t.Run(string(route)+"; "+how, func(t *testing.T) {
				tty := newM3b10cAnswers("y\n")
				var (
					dir      config.Dir
					env      *Env
					cloud    *m3b10cCloud
					name     string
					want     string
					resolved func() int
					log      *identityLog
				)
				if route == config.RouteGoogleMadeKey {
					r, _, _ := m3b10cSecretRig(t, output.ModeHuman, "s3cret\n", tty)
					if err := os.Remove(installerKeyPath(r.dir, "prod")); err != nil {
						t.Fatal("credentials.yaml could not be removed")
					}
					dir, env, cloud, name = r.dir, r.env, r.cloud, "prod"
					resolved = func() int { return len(r.tokens.Resolutions()) }
					want = fmt.Sprintf(msgInstallerKeyMissing, name, name)
				} else {
					dir, env, _, cloud, log = m3b10cSecretCertificateRig(t, tty)
					var n atomic.Int64
					prev := storageTokensDefault
					storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
						n.Add(1)
						return prev(src)
					}
					t.Cleanup(func() { storageTokensDefault = prev })
					resolved = func() int { return int(n.Load()) }
					name = "atlas"
					m3b10cRemoveWriterKeys(t, dir, name)
					want = m3b10cNoWriterKeys(name)
				}
				var flags []string
				if !asked {
					flags = []string{"--yes"}
				}
				before := treeOf(t, dir.Path())

				err := withFlags(t, &secretSetCommand{}, flags...).Run(t.Context(), env, []string{name, "apps/api", "TOKEN"})
				m3b9aRefused(t, "secret set with no writer's key here", err, want)
				if exitCodeOf(err) != 1 {
					t.Errorf("secret set with no writer's key here exited %d; want 1", exitCodeOf(err))
				}
				if tty.bytesRead() != 0 || tty.shown() != "" {
					t.Errorf("secret set with no writer's key here read %d bytes of the terminal and showed %q; want neither", tty.bytesRead(), printable(tty.shown()))
				}
				if n := resolved(); n != 0 {
					t.Errorf("secret set with no writer's key here resolved %d storage token sources; want none", n)
				}
				if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
					t.Errorf("secret set with no writer's key here opened the bucket %d times and called it %v", len(opened), got)
				}
				if log != nil {
					if got := log.Calls(); !slices.Equal(got, m3b9cWriterState) {
						t.Errorf("the identity store saw %+v; want the writer's state alone, %+v", got, m3b9cWriterState)
					}
				}
				sameTree(t, "secret set with no writer's key here", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// Test 27's row (fix round 1, Q-4): a scope gone from this machine's
// keyring while the question is open is refused after the yes, against the
// keyring the writer read, in appScope's words: the terminal's answer
// rewrites keys.yaml without apps/api's scope, then answers yes. The writer
// is resolved exactly once, after the answer, and nothing is written.
func TestM3b10cSecretSetChecksTheScopeAgainAfterTheYes(t *testing.T) {
	env, out, errb, dir, f := newDataEnv(t, output.ModeHuman)
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	mintAppScopes(t, env, "apps", "web")
	without, err := dir.LoadInstanceKeyring("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceKeyring", err)
	}
	mintAppScopes(t, env, "apps", "api")
	tty := newM3b10cAnswers("y\n")
	tty.at = func() { replaceKeyring(t, dir, "prod", without) }
	r := &m3b10cRig{env: env, out: out, err: errb, dir: dir, answers: tty}
	r.cloud = journalCloud(t, dir, "prod", f, tty.bytesRead)
	r.tokens = recordStorageTokensCounting(t, tty.bytesRead)
	controllingTerminalFor(t, tty, nil)
	env.In = strings.NewReader("s3cret\n")

	err = withFlags(t, &secretSetCommand{}).Run(t.Context(), env, []string{"prod", "apps/api", "TOKEN"})
	const want = "instance \"prod\" has no storage scope for apps/api, so it has nowhere to keep a secret.\n" +
		"A scope is minted when the application is deployed: run 'farcast run prod <repository>' first."
	if err == nil || err.Error() != want {
		t.Fatalf("a scope gone since the question = %s; want appScope's refusal", m3b9dSaid(err))
	}
	if tty.bytesRead() == 0 {
		t.Error("the scope gone since the question was refused before the answer")
	}
	m3b10cOneWriter(t, "secret set over a scope gone since the question", r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
	if got := r.cloud.seen(); slices.ContainsFunc(got, func(c m3b10cCall) bool { return c.Op == "Put" || c.Op == "PutStream" }) {
		t.Errorf("secret set over a scope gone since the question wrote: %v", got)
	}
}

// m3b10cCountingReader is an empty stdin that counts each read of it.
type m3b10cCountingReader struct{ reads atomic.Int64 }

func (r *m3b10cCountingReader) Read([]byte) (int, error) {
	r.reads.Add(1)
	return 0, io.EOF
}

// Test 26's rows (fix round 1, S-2): secret set refuses its writer's route
// before it reads the value. On each writer's route but the Google-made-key
// route and the certificate route (otherWriterRoutes), with no --from-file
// and an empty stdin, with and without --yes, it is refused in that route's
// words, word for word, credential_missing, not as an empty value: stdin is
// never read, the terminal never opened, nothing printed, and the tree is
// as it was.
func TestM3b10cSecretSetRefusesTheRouteBeforeItReadsTheValue(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		for _, yes := range []bool{false, true} {
			name := w.String()
			var flags []string
			if yes {
				name += "; --yes"
				flags = []string{"--yes"}
			}
			t.Run(name, func(t *testing.T) {
				dir := googleRouteRecord(t, w.route)
				term := controllingTerminalFor(t, nil, errNoControllingTerminal)
				stdin := &m3b10cCountingReader{}
				env, out, errb := testEnvBoth(dir, output.ModeHuman)
				env.In = stdin
				before := treeOf(t, dir.Path())
				err := withFlags(t, &secretSetCommand{}, flags...).Run(t.Context(), env, []string{"atlas", "apps/api", "TOKEN"})
				m3b9aRefused(t, name, err, w.refusalOf("atlas"))
				if n := stdin.reads.Load(); n != 0 {
					t.Errorf("%s read stdin %d times; want never", name, n)
				}
				if n := term.opened.Load(); n != 0 {
					t.Errorf("%s opened the terminal %d times; want never", name, n)
				}
				if out.Len()+errb.Len() != 0 {
					t.Errorf("%s printed %d bytes and, on stderr, %q", name, out.Len(), printable(errb.String()))
				}
				sameTree(t, name, before, treeOf(t, dir.Path()))
			})
		}
	}
}

// Fix round 7, M3 (the order sweep): secret set checks its operands in
// their order: the operand count before the application, the application
// before the record, and the empty value before this machine's keyring.
// Through the router in JSON mode (m3b10aRefusedThroughTheRouter), from an
// empty working directory, on m3b10aMisnamed's records: secret set of prod
// and badref, and of prod, ns/app, NAME and extra, are refused in the
// count's words; of prod, badref and NAME under --yes, prod's record naming
// staging, in the malformed application's; each a usage error, exit 2; and
// an empty value for staging's ns/app NAME under --yes, staging's keys.yaml
// removed, in the empty value's words, internal, exit 1. Each prints
// exactly that, reads no credentials.yaml, resolves nothing, opens
// staging's bucket's provider 0 times and leaves the tree as it was.
func TestM3b10cSecretSetChecksItsOperandsInTheirOrder(t *testing.T) {
	const count = "secret set takes an instance, a <namespace>/<application> and a name"
	file := func(t *testing.T, bytes string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "value")
		if err := os.WriteFile(path, []byte(bytes), 0o600); err != nil {
			t.Fatal("the value file could not be written")
		}
		return path
	}
	malformed := m3b10aUsageRow("secret set of a malformed application; prod's record names staging", nil, "secret",
		`name the application as <namespace>/<application> (for example "my-platform/api"), not "badref"`)
	malformed.args = func(t *testing.T) []string {
		return []string{"secret", "set", "prod", "badref", "NAME", "--yes", "--from-file", file(t, "v")}
	}
	empty := m3b10aRow("secret set of an empty value; no keyring here", nil,
		m3b10aEnvelope(t, `refusing to store an empty value for "NAME"; to remove a secret use 'farcast secret rm'`, kindInternal), "", 1)
	empty.args = func(t *testing.T) []string {
		return []string{"secret", "set", "staging", "ns/app", "NAME", "--yes", "--from-file", file(t, "")}
	}
	empty.prepare = func(t *testing.T, dir config.Dir) {
		if err := os.Remove(dir.InstanceKeyringPath("staging")); err != nil {
			stepFailed(t, "os.Remove", err)
		}
	}
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		m3b10aUsageRow("secret set of two operands", []string{"secret", "set", "prod", "badref"}, "secret", count),
		m3b10aUsageRow("secret set of four operands", []string{"secret", "set", "prod", "ns/app", "NAME", "extra"}, "secret", count),
		malformed,
		empty,
	})
}

// m3b10cMode is one consent mode fix round 8's mode sweep (N4) runs a
// command's steps before its question in: a terminal (setInteractive) whose
// answer would consent or decline, --yes, or neither a terminal nor --yes,
// in human output or under -o json.
type m3b10cMode struct {
	name     string
	terminal bool
	consents bool
	yes      bool
	json     bool
}

// m3b10cModes are the five consent modes of a command that asks one
// question: a terminal that would consent, one that would decline, --yes,
// and neither a terminal nor --yes, in human output and under -o json.
func m3b10cModes() []m3b10cMode {
	return []m3b10cMode{
		{name: "a terminal that would consent", terminal: true, consents: true},
		{name: "a terminal that would decline", terminal: true},
		{name: "--yes", yes: true},
		{name: "neither a terminal nor --yes"},
		{name: "neither a terminal nor --yes; -o json", json: true},
	}
}

// output is the mode's output mode.
func (m m3b10cMode) output() output.Mode {
	if m.json {
		return output.ModeJSON
	}
	return output.ModeHuman
}

// answer is the terminal's line: yes when the mode's terminal would
// consent, no otherwise.
func (m m3b10cMode) answer(yes, no string) string {
	if m.consents {
		return yes
	}
	return no
}

// flags is flags, with --yes under --yes.
func (m m3b10cMode) flags(flags ...string) []string {
	if m.yes {
		return append([]string{"--yes"}, flags...)
	}
	return flags
}

// m3b10cOutcome is how a run ends: its error's words, "" for none, its
// kind (kindOf of classified) and exit code, and what it printed on stdout
// and on stderr.
type m3b10cOutcome struct {
	err            string
	kind           string
	code           int
	stdout, stderr string
}

// m3b10cRefusal is a refusal in words, of kind, exit code code, with
// nothing printed.
func m3b10cRefusal(words, kind string, code int) m3b10cOutcome {
	return m3b10cOutcome{err: words, kind: kind, code: code}
}

// m3b10cUsage is a usage refusal in words, exit 2, with nothing printed.
func m3b10cUsage(words string) m3b10cOutcome {
	return m3b10cOutcome{err: words, kind: kindInternal, code: 2}
}

// m3b10cEnded fails t unless the run ended as want: err's words, kind and
// exit code, and what it printed on stdout and on stderr.
func m3b10cEnded(t *testing.T, what string, err error, out, errb *bytes.Buffer, want m3b10cOutcome) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	switch {
	case (err == nil) != (want.err == ""):
		t.Errorf("%s = %s; want %q", what, m3b9dSaid(err), printable(want.err))
	case err != nil && (got != want.err || kindOf(classified(err)) != want.kind || exitCodeOf(err) != want.code):
		t.Errorf("%s refused (kind %s, exit %d)\n got %q\nwant %q (kind %s, exit %d)", what, kindOf(classified(err)), exitCodeOf(err),
			printable(got), printable(want.err), want.kind, want.code)
	}
	if out.String() != want.stdout || errb.String() != want.stderr {
		t.Errorf("%s printed %q on stdout and %q on stderr; want %q and %q", what, printable(out.String()), printable(errb.String()),
			printable(want.stdout), printable(want.stderr))
	}
}

// m3b10cRecordEdit edits name's record in dir with edit, saving it.
func m3b10cRecordEdit(t *testing.T, dir config.Dir, name string, edit func(m *config.InstanceMetadata)) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	edit(meta)
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
}

// m3b10cMisnamed makes name's record in dir name the instance "staging".
func m3b10cMisnamed(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	m3b10cRecordEdit(t, dir, name, func(m *config.InstanceMetadata) { m.Name = "staging" })
}

// m3b10cMisnamedNoIdentity makes name's record in dir name the instance
// "staging" and no identity route, so that the identity's check and the
// name's refuse it in different words, the identity's first.
func m3b10cMisnamedNoIdentity(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	m3b10cRecordEdit(t, dir, name, func(m *config.InstanceMetadata) {
		m.Name = "staging"
		m.Identity = nil
	})
}

// m3b10cWriterUploaded records name's writer in dir on the uploaded-key
// route, its reader on the fallback's.
func m3b10cWriterUploaded(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	m3b10cRecordEdit(t, dir, name, func(m *config.InstanceMetadata) {
		setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteUploadedKey})
	})
}

// m3b10cNoInstallerKey removes name's credentials.yaml from dir.
func m3b10cNoInstallerKey(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if err := os.Remove(installerKeyPath(dir, name)); err != nil {
		stepFailed(t, "os.Remove", err)
	}
}

// m3b10cSame is an outcome that is the same in every mode.
func m3b10cSame(o m3b10cOutcome) func(m3b10cMode) m3b10cOutcome {
	return func(m3b10cMode) m3b10cOutcome { return o }
}

// m3b10cAsked is an outcome that is ask's in a terminal and with --yes,
// and refused's with neither a terminal nor --yes, in human output and
// under -o json.
func m3b10cAsked(ask, refused m3b10cOutcome) func(m3b10cMode) m3b10cOutcome {
	return func(m m3b10cMode) m3b10cOutcome {
		if m.terminal || m.yes {
			return ask
		}
		return refused
	}
}

// Fix round 8, N4 (the mode sweep): secret set checks each of its steps
// before its question in every consent mode, each run's Run called directly
// on m3b10cSecretRig's "prod" (apps/api's and apps/web's scopes in its
// keyring): with a controlling terminal whose answer would consent and one
// whose answer would decline, under --yes, and with neither a controlling
// terminal nor --yes, in human output and under -o json. Two operands and
// four, a malformed application, a record naming another instance and no
// identity route, one naming another instance, a writer on the
// uploaded-key route, a value file that does not open, a value over the
// cap, an empty value, no keyring on this machine, a keyring that does not
// parse, an application with no scope and a name the store refuses are
// each refused in their words in every mode, with the controlling terminal
// opened 0 times. A value read from stdin that is a character device
// (devNullTerminal) is empty: in human output the stdin hint is said first,
// on stderr, and the empty value refused; under -o json the refusal alone.
// A missing credentials.yaml is refused in its words with a controlling
// terminal, opened once, and under --yes, and with neither in
// msgSecretSetYes's, the terminal opened once in human output and 0 times
// under -o json. In every row nothing else is printed, no byte of the
// answer is read and nothing is shown on the controlling terminal, nothing
// is resolved, the bucket is never called, and the configuration directory
// is as it was.
func TestM3b10cSecretSetChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	const count = "secret set takes an instance, a <namespace>/<application> and a name"
	const hint = "Reading the secret from stdin; end with Ctrl-D (or pass --from-file).\n"
	value := func(t *testing.T, bytes string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "value")
		if err := os.WriteFile(path, []byte(bytes), 0o600); err != nil {
			t.Fatal("the value file could not be written")
		}
		return path
	}
	same := func(o m3b10cOutcome) func(*testing.T, *m3b10cRig, m3b10cMode, []string) m3b10cOutcome {
		return func(*testing.T, *m3b10cRig, m3b10cMode, []string) m3b10cOutcome { return o }
	}
	fromFile := func(t *testing.T) []string { return []string{"--from-file", value(t, "s3cret")} }
	for _, row := range []struct {
		name    string
		flags   func(t *testing.T) []string
		args    []string
		prepare func(t *testing.T, r *m3b10cRig)
		want    func(t *testing.T, r *m3b10cRig, m m3b10cMode, flags []string) m3b10cOutcome
	}{
		{"two operands", fromFile, []string{"prod", "apps/api"}, nil, same(m3b10cUsage(count))},
		{"four operands", fromFile, []string{"prod", "apps/api", "TOKEN", "extra"}, nil, same(m3b10cUsage(count))},
		{"a malformed application", fromFile, []string{"prod", "badref", "TOKEN"}, nil,
			same(m3b10cUsage(`name the application as <namespace>/<application> (for example "my-platform/api"), not "badref"`))},
		{"a record naming staging and no identity route", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) { m3b10cMisnamedNoIdentity(t, r.dir, "prod") },
			same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1))},
		{"a record naming staging", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) { m3b10cMisnamed(t, r.dir, "prod") },
			same(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1))},
		{"a writer on the uploaded-key route", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) { m3b10cWriterUploaded(t, r.dir, "prod") },
			same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1))},
		{"a value file that does not open", func(t *testing.T) []string { return []string{"--from-file", filepath.Join(t.TempDir(), "missing")} },
			[]string{"prod", "apps/api", "TOKEN"}, nil,
			func(t *testing.T, _ *m3b10cRig, _ m3b10cMode, flags []string) m3b10cOutcome {
				_, err := os.Open(flags[1])
				if err == nil {
					t.Fatal("the missing value file opened")
				}
				return m3b10cRefusal(err.Error(), kindInternal, 1)
			}},
		{"a value over the cap", func(t *testing.T) []string {
			return []string{"--from-file", value(t, strings.Repeat("x", maxSecretBytes+1))}
		},
			[]string{"prod", "apps/api", "TOKEN"}, nil,
			same(m3b10cRefusal(fmt.Sprintf("a secret must be at most %d bytes; something this large is a file, and files belong in 'farcast storage cp'", maxSecretBytes), kindInternal, 1))},
		{"an empty value on stdin that is a character device", func(*testing.T) []string { return nil }, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) { r.env.In = devNullTerminal(t) },
			func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ []string) m3b10cOutcome {
				o := m3b10cRefusal(`refusing to store an empty value for "TOKEN"; to remove a secret use 'farcast secret rm'`, kindInternal, 1)
				if !m.json {
					o.stderr = hint
				}
				return o
			}},
		{"an empty value", func(t *testing.T) []string { return []string{"--from-file", value(t, "")} }, []string{"prod", "apps/api", "TOKEN"}, nil,
			same(m3b10cRefusal(`refusing to store an empty value for "TOKEN"; to remove a secret use 'farcast secret rm'`, kindInternal, 1))},
		{"no keyring here", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) {
				if err := os.Remove(r.dir.InstanceKeyringPath("prod")); err != nil {
					stepFailed(t, "os.Remove", err)
				}
			},
			same(m3b10cRefusal(fmt.Sprintf(msgSecretSetNoKeyring, "prod", "apps/api", "prod"), kindInternal, 1))},
		{"a keyring that does not parse", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) {
				if err := os.WriteFile(r.dir.InstanceKeyringPath("prod"), []byte("not: [a keyring\n"), 0o600); err != nil {
					stepFailed(t, "os.WriteFile", err)
				}
			},
			func(t *testing.T, r *m3b10cRig, _ m3b10cMode, _ []string) m3b10cOutcome {
				_, err := keyringOf(r.env, "prod")
				if err == nil {
					t.Fatal("the keyring that does not parse was read")
				}
				return m3b10cRefusal(err.Error(), kindOf(classified(err)), exitCodeOf(err))
			}},
		{"an application with no scope", fromFile, []string{"prod", "apps/nope", "TOKEN"}, nil,
			same(m3b10cRefusal("instance \"prod\" has no storage scope for apps/nope, so it has nowhere to keep a secret.\n"+
				"A scope is minted when the application is deployed: run 'farcast run prod <repository>' first.", kindInternal, 1))},
		{"a name the store refuses", fromFile, []string{"prod", "apps/api", "BAD/NAME"}, nil,
			func(t *testing.T, _ *m3b10cRig, _ m3b10cMode, _ []string) m3b10cOutcome {
				err := datasphere.ValidateSecretName("BAD/NAME")
				if err == nil {
					t.Fatal("datasphere took BAD/NAME for a secret's name")
				}
				return m3b10cRefusal(err.Error(), kindOf(classified(err)), exitCodeOf(err))
			}},
		{"no credentials.yaml", fromFile, []string{"prod", "apps/api", "TOKEN"},
			func(t *testing.T, r *m3b10cRig) { m3b10cNoInstallerKey(t, r.dir, "prod") },
			func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cSecretSetYes))(m)
			}},
	} {
		for _, mode := range m3b10cModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				tty := newM3b10cAnswers(mode.answer("y\n", "n\n"))
				r, _, _ := m3b10cSecretRig(t, mode.output(), "s3cret\n", tty)
				term := controllingTerminalFor(t, nil, errNoControllingTerminal)
				if mode.terminal {
					term = controllingTerminalFor(t, tty, nil)
				}
				if row.prepare != nil {
					row.prepare(t, r)
				}
				flags := row.flags(t)
				want := row.want(t, r, mode, flags)
				cmd := withFlags(t, &secretSetCommand{}, mode.flags(flags...)...)
				before := treeOf(t, r.dir.Path())
				err := cmd.Run(t.Context(), r.env, row.args)
				m3b10cEnded(t, row.name, err, r.out, r.err, want)
				opens := int64(0)
				if row.name == "no credentials.yaml" && !mode.yes && !mode.json {
					opens = 1
				}
				if n := term.opened.Load(); n != opens {
					t.Errorf("%s opened the controlling terminal %d times; want %d", row.name, n, opens)
				}
				if n := tty.bytesRead(); n != 0 || tty.shown() != "" {
					t.Errorf("%s read %d bytes of the answer and showed %q on the terminal", row.name, n, printable(tty.shown()))
				}
				if got := r.tokens.Resolutions(); len(got) != 0 {
					t.Errorf("%s resolved %v; want nothing", row.name, got)
				}
				if got := r.cloud.seen(); len(got) != 0 {
					t.Errorf("%s called the bucket: %v", row.name, got)
				}
				sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// m3b10cCell is one cell of fix round 9's dimension sweep (P4) a secret
// set row runs in: a flag added to the row's own, or an edit of prod's
// record made before the row's own preparation.
type m3b10cCell struct {
	name string
	flag string
	edit func(t *testing.T, dir config.Dir)
}

// Fix round 9, P4 (the dimension sweep): secret set checks each of its steps
// before its question under --raw, under --force, with the writer on the
// certificate route (setTestRoutes, its store opened through
// useCertificateSeams), and, for the rows whose refusal comes before the
// keyring's check, with no keyring here, in each mode of m3b10cModes, each
// run's Run called
// directly on m3b10cSecretRig's "prod", the value from a file (--from-file)
// unless the row says otherwise. Two operands and four, a malformed
// application, a record naming another instance with no identity route (not
// on the certificate route), one naming another instance, on the certificate
// route one naming another instance whose identity config refuses (in
// msgIdentityRefused's words), a writer on the
// uploaded-key route (not on the certificate route), a value file that does
// not open, a value over the cap, an empty value (from a file, and on stdin
// that is a character device, with the stdin hint in human output), no
// keyring here, a keyring that does not parse, an application with no scope
// and a name the store refuses are each refused in their words; a missing
// credentials.yaml (not on the certificate route) or, on the certificate
// route, no writer keys, is refused in its words in a terminal and under
// --yes, and with neither in msgSecretSetYes's. In each of those rows
// nothing else is printed, nothing is shown on or read from the terminal,
// which is opened only where the row's refusal comes after the mode,
// nothing is resolved, the bucket is never called, and the configuration
// directory is as it was. A valid secret, with neither a terminal nor
// --yes, is refused in msgSecretSetYes's words; on a terminal that would
// decline it shows the question word for word (--force's line too under
// --force, and with --raw and --force) and "Aborted.", the question being all it had shown at the first
// read of the answer, reading the answer "n" from it, with nothing resolved
// and nothing called.
func TestM3b10cSecretSetChecksItsStepsInEveryFlagAndRecord(t *testing.T) {
	const count = "secret set takes an instance, a <namespace>/<application> and a name"
	const hint = "Reading the secret from stdin; end with Ctrl-D (or pass --from-file).\n"
	value := func(t *testing.T, bytes string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "value")
		if err := os.WriteFile(path, []byte(bytes), 0o600); err != nil {
			t.Fatal("the value file could not be written")
		}
		return path
	}
	same := func(o m3b10cOutcome) func(*testing.T, *m3b10cRig, m3b10cMode, m3b10cCell, []string) m3b10cOutcome {
		return func(*testing.T, *m3b10cRig, m3b10cMode, m3b10cCell, []string) m3b10cOutcome { return o }
	}
	cert := "the certificate route"
	all := func(m3b10cCell) bool { return true }
	notCert := func(c m3b10cCell) bool { return c.name != cert }
	fromFile := func(t *testing.T) []string { return []string{"--from-file", value(t, "s3cret")} }
	args := []string{"prod", "apps/api", "TOKEN"}
	var refused error
	cells := []m3b10cCell{
		{name: "--raw", flag: "--raw"},
		{name: "--force", flag: "--force"},
		{name: cert, edit: func(t *testing.T, dir config.Dir) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
				setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate})
			})
		}},
		{name: "no keyring here", edit: func(t *testing.T, dir config.Dir) {
			if err := os.Remove(dir.InstanceKeyringPath("prod")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}},
	}
	// The rows whose refusal comes after the keyring's check, which a run
	// with no keyring here never reaches.
	afterKeyring := map[string]bool{"no keyring here": true, "a keyring that does not parse": true, "an application with no scope": true,
		"a name the store refuses": true, "no credentials.yaml": true, "no writer keys": true, "a valid secret": true}
	for _, row := range []struct {
		name    string
		flags   func(t *testing.T) []string
		args    []string
		prepare func(t *testing.T, r *m3b10cRig)
		asked   bool
		opens   func(m m3b10cMode) int64
		want    func(t *testing.T, r *m3b10cRig, m m3b10cMode, c m3b10cCell, flags []string) m3b10cOutcome
		in      func(c m3b10cCell) bool
	}{
		{name: "two operands", flags: fromFile, args: []string{"prod", "apps/api"}, want: same(m3b10cUsage(count)), in: all},
		{name: "four operands", flags: fromFile, args: []string{"prod", "apps/api", "TOKEN", "extra"}, want: same(m3b10cUsage(count)), in: all},
		{name: "a malformed application", flags: fromFile, args: []string{"prod", "badref", "TOKEN"},
			want: same(m3b10cUsage(`name the application as <namespace>/<application> (for example "my-platform/api"), not "badref"`)), in: all},
		{name: "a record naming staging and no identity route", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { m3b10cMisnamedNoIdentity(t, r.dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1)), in: notCert},
		{name: "a record naming staging", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { m3b10cMisnamed(t, r.dir, "prod") },
			want:    same(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)), in: all},
		{name: "a record naming staging whose identity config refuses", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) {
				m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) {
					m.Name = "staging"
					m.Identity.Pool = ""
					_, refused = config.CheckedIdentity(m)
				})
			},
			want: func(*testing.T, *m3b10cRig, m3b10cMode, m3b10cCell, []string) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgIdentityRefused, "prod", refused), kindCredentialMissing, 1)
			}, in: func(c m3b10cCell) bool { return c.name == cert }},
		{name: "a writer on the uploaded-key route", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { m3b10cWriterUploaded(t, r.dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)), in: notCert},
		{name: "a value file that does not open", flags: func(t *testing.T) []string { return []string{"--from-file", filepath.Join(t.TempDir(), "missing")} }, args: args,
			want: func(t *testing.T, _ *m3b10cRig, _ m3b10cMode, _ m3b10cCell, flags []string) m3b10cOutcome {
				_, err := os.Open(flags[1])
				if err == nil {
					t.Fatal("the missing value file opened")
				}
				return m3b10cRefusal(err.Error(), kindInternal, 1)
			}, in: all},
		{name: "a value over the cap", flags: func(t *testing.T) []string {
			return []string{"--from-file", value(t, strings.Repeat("x", maxSecretBytes+1))}
		}, args: args,
			want: same(m3b10cRefusal(fmt.Sprintf("a secret must be at most %d bytes; something this large is a file, and files belong in 'farcast storage cp'", maxSecretBytes), kindInternal, 1)),
			in:   all},
		{name: "an empty value on stdin that is a character device", flags: func(*testing.T) []string { return nil }, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { r.env.In = devNullTerminal(t) },
			want: func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				o := m3b10cRefusal(`refusing to store an empty value for "TOKEN"; to remove a secret use 'farcast secret rm'`, kindInternal, 1)
				if !m.json {
					o.stderr = hint
				}
				return o
			}, in: all},
		{name: "an empty value", flags: func(t *testing.T) []string { return []string{"--from-file", value(t, "")} }, args: args,
			want: same(m3b10cRefusal(`refusing to store an empty value for "TOKEN"; to remove a secret use 'farcast secret rm'`, kindInternal, 1)), in: all},
		{name: "no keyring here", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) {
				if err := os.Remove(r.dir.InstanceKeyringPath("prod")); err != nil {
					stepFailed(t, "os.Remove", err)
				}
			},
			want: same(m3b10cRefusal(fmt.Sprintf(msgSecretSetNoKeyring, "prod", "apps/api", "prod"), kindInternal, 1)), in: all},
		{name: "a keyring that does not parse", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) {
				if err := os.WriteFile(r.dir.InstanceKeyringPath("prod"), []byte("not: [a keyring\n"), 0o600); err != nil {
					stepFailed(t, "os.WriteFile", err)
				}
			},
			want: func(t *testing.T, r *m3b10cRig, _ m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				_, err := keyringOf(r.env, "prod")
				if err == nil {
					t.Fatal("the keyring that does not parse was read")
				}
				return m3b10cRefusal(err.Error(), kindOf(classified(err)), exitCodeOf(err))
			}, in: all},
		{name: "an application with no scope", flags: fromFile, args: []string{"prod", "apps/nope", "TOKEN"},
			want: same(m3b10cRefusal("instance \"prod\" has no storage scope for apps/nope, so it has nowhere to keep a secret.\n"+
				"A scope is minted when the application is deployed: run 'farcast run prod <repository>' first.", kindInternal, 1)), in: all},
		{name: "a name the store refuses", flags: fromFile, args: []string{"prod", "apps/api", "BAD/NAME"},
			want: func(t *testing.T, _ *m3b10cRig, _ m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				err := datasphere.ValidateSecretName("BAD/NAME")
				if err == nil {
					t.Fatal("datasphere took BAD/NAME for a secret's name")
				}
				return m3b10cRefusal(err.Error(), kindOf(classified(err)), exitCodeOf(err))
			}, in: all},
		{name: "no credentials.yaml", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { m3b10cNoInstallerKey(t, r.dir, "prod") },
			opens:   func(m m3b10cMode) int64 { return map[bool]int64{true: 1}[!m.yes && !m.json] },
			want: func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cSecretSetYes))(m)
			}, in: notCert},
		{name: "no writer keys", flags: fromFile, args: args,
			prepare: func(t *testing.T, r *m3b10cRig) { m3b10cRemoveWriterKeys(t, r.dir, "prod") },
			opens:   func(m m3b10cMode) int64 { return map[bool]int64{true: 1}[!m.yes && !m.json] },
			want: func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(m3b10cNoWriterKeys("prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cSecretSetYes))(m)
			}, in: func(c m3b10cCell) bool { return c.name == cert }},
		{name: "a valid secret; --force", flags: func(t *testing.T) []string { return append(fromFile(t), "--force") }, args: args, asked: true,
			opens: func(m m3b10cMode) int64 { return map[bool]int64{true: 1}[!m.json] },
			want: func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				if !m.terminal {
					return m3b10cUsage(m3b10cSecretSetYes)
				}
				return m3b10cOutcome{}
			}, in: func(c m3b10cCell) bool { return c.name == "--raw" }},
		{name: "a valid secret", flags: fromFile, args: args, asked: true,
			opens: func(m m3b10cMode) int64 { return map[bool]int64{true: 1}[!m.json] },
			want: func(_ *testing.T, _ *m3b10cRig, m m3b10cMode, _ m3b10cCell, _ []string) m3b10cOutcome {
				if !m.terminal {
					return m3b10cUsage(m3b10cSecretSetYes)
				}
				return m3b10cOutcome{}
			}, in: all},
	} {
		for _, c := range cells {
			if !row.in(c) || (c.name == "no keyring here" && afterKeyring[row.name]) {
				continue
			}
			for _, mode := range m3b10cModes() {
				if row.asked && (mode.yes || mode.consents) {
					continue
				}
				t.Run(row.name+"; "+c.name+"; "+mode.name, func(t *testing.T) {
					setInteractive(t, mode.terminal)
					tty := newM3b10cAnswers(mode.answer("y\n", "n\n"))
					r, _, _ := m3b10cSecretRig(t, mode.output(), "s3cret\n", tty)
					term := controllingTerminalFor(t, nil, errNoControllingTerminal)
					if mode.terminal {
						term = controllingTerminalFor(t, tty, nil)
					}
					if c.edit != nil {
						c.edit(t, r.dir)
					}
					if row.prepare != nil {
						row.prepare(t, r)
					}
					flags := row.flags(t)
					want := row.want(t, r, mode, c, flags)
					if c.flag != "" {
						flags = append(slices.Clone(flags), c.flag)
					}
					cmd := withFlags(t, &secretSetCommand{}, mode.flags(flags...)...)
					atRead := ""
					tty.at = func() { atRead = tty.shown() }
					before := treeOf(t, r.dir.Path())
					err := cmd.Run(t.Context(), r.env, row.args)
					m3b10cEnded(t, row.name, err, r.out, r.err, want)
					opens := int64(0)
					if row.opens != nil {
						opens = row.opens(mode)
					}
					if n := term.opened.Load(); n != opens {
						t.Errorf("%s opened the controlling terminal %d times; want %d", row.name, n, opens)
					}
					shown, read := "", 0
					if row.asked && mode.terminal {
						shown = m3b10cSecretQuestion("apps/api", "TOKEN", len("s3cret"), "prod")
						if c.flag == "--force" || row.name == "a valid secret; --force" {
							shown += m3b10cForceSecret
						}
						shown += " [y/N]: Aborted.\n"
						read = len("n\n")
					}
					if n := tty.bytesRead(); n != read || tty.shown() != shown {
						t.Errorf("%s read %d bytes of the answer and showed %q on the terminal; want %d and %q", row.name, n, printable(tty.shown()), read, printable(shown))
					}
					if read > 0 && atRead+"Aborted.\n" != shown {
						t.Errorf("%s had shown %q on the terminal at the first read of the answer; want all but Aborted.", row.name, printable(atRead))
					}
					if got := r.tokens.Resolutions(); len(got) != 0 {
						t.Errorf("%s resolved %v; want nothing", row.name, got)
					}
					if got := r.cloud.seen(); len(got) != 0 {
						t.Errorf("%s called the bucket: %v", row.name, got)
					}
					sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
				})
			}
		}
	}
}
