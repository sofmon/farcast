package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// ADR 0024 M3b.10, fix round 10, Q1 (the operator's decision D9, "Keyring
// before bucket"): a first write that fails after storage.Open created this
// machine's keyring, the bucket or both says what it created, on stderr in
// every output mode, exactly as a successful one does, and then fails in
// the failure's own words, kind and exit code; the retry uses what it
// created. No failure message here quotes a path: what a command said is
// shown through printable.

// m3b10jValidate is today's words of a first write whose Validate answered
// a 503.
const m3b10jValidate = `the recorded storage bucket for "prod" did not validate: gcs: inspect bucket: 503 Service Unavailable`

// m3b10jCloud is dataCloud whose Validate answers a 503 while fail is set,
// counting each EnsureBucket and each Config its factory is handed.
type m3b10jCloud struct {
	*dataCloud
	fail    atomic.Bool
	ensured atomic.Int64
	opened  atomic.Int64
}

func (c *m3b10jCloud) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	c.ensured.Add(1)
	return c.dataCloud.EnsureBucket(ctx, spec)
}

func (c *m3b10jCloud) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	if c.fail.Load() {
		return errors.New("gcs: inspect bucket: 503 Service Unavailable")
	}
	return c.dataCloud.Validate(ctx, ref)
}

// newM3b10jRig is newDataEnv's prod, with no keyring here, its storage an
// m3b10jCloud whose Validate fails, and its record naming that provider and
// its location and no bucket: so a first write mints the keyring and the
// bucket.
func newM3b10jRig(t *testing.T, mode output.Mode) (*Env, *bytes.Buffer, *bytes.Buffer, config.Dir, *m3b10jCloud) {
	t.Helper()
	env, out, errb, dir, f := newDataEnv(t, mode)
	c := &m3b10jCloud{dataCloud: f}
	c.fail.Store(true)
	name := fmt.Sprintf("m3b10j-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(name, func(datasphere.Config) (datasphere.Provider, error) {
		c.opened.Add(1)
		return c, nil
	})
	m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
		m.Storage = &config.Storage{Provider: name, Location: m.Storage.Location}
	})
	return env, out, errb, dir, c
}

// m3b10jReport is what reportSession prints for prod in dir when the
// keyring was minted and bucket created in us-central1, written out rather
// than taken from it, so a change of its words fails.
func m3b10jReport(dir config.Dir, bucket string) string {
	return fmt.Sprintf("Created the storage keyring for %q at %s (mode 0600).\n", "prod", dir.InstanceKeyringPath("prod")) +
		"WARNING: " + datasphere.KeyLossWarning + "\n" +
		fmt.Sprintf("Back it up the way you back up the instance's CA key: copy %s offline.\n", dir.InstancePath("prod")) +
		fmt.Sprintf("Created storage bucket %s in us-central1.\n", bucket) +
		"  $0.00 until data is written, then Standard single-region storage per GiB-month plus operations.\n" +
		"  Soft delete is disabled by design: deletes are immediate and final.\n"
}

// m3b10jRecorded is the bucket prod's record names, and its keys.yaml; it
// fails t unless the record names a bucket with its CreatedAt and keys.yaml
// is here.
func m3b10jRecorded(t *testing.T, what string, dir config.Dir) (bucket string, keys []byte) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Storage == nil || meta.Storage.Bucket == "" || meta.Storage.CreatedAt.IsZero() {
		t.Fatalf("%s left the record naming no created bucket", what)
	}
	keys, err = dir.LoadInstanceKeyring("prod")
	if err != nil {
		t.Fatalf("%s left no keys.yaml: %s", what, printable(err.Error()))
	}
	return meta.Storage.Bucket, keys
}

// m3b10jSaid fails t unless a run printed exactly wantOut and wantErr.
func m3b10jSaid(t *testing.T, what, out, errOut, wantOut, wantErr string) {
	t.Helper()
	if out != wantOut || errOut != wantErr {
		t.Errorf("%s printed\nstdout %s\nstderr %s\nwant\nstdout %s\nstderr %s", what,
			printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)),
			printable(fmt.Sprintf("%q", wantOut)), printable(fmt.Sprintf("%q", wantErr)))
	}
}

// Through the router, in human output and under -o json, prod's first
// 'storage cp --yes' of one file, on a record that names no bucket and
// with no keyring here, whose Validate answers a 503, exits 1 having
// printed on stderr reportSession's keyring lines (the created line, the
// key-loss warning, the back-up line) and its bucket lines, word for word,
// for the bucket the record now names with its CreatedAt, and then, in
// human output, the error in today's words, with nothing on stdout; under
// -o json the error's envelope alone on stdout, kind internal, code 1.
// keys.yaml is here. With Validate healthy, the second 'storage cp --yes'
// exits 0 with nothing on stderr, so no keyring is created, keys.yaml's
// bytes are as the first left them, and the object holds the file's bytes;
// and then, with apps/api's scope in that keyring, 'secret set --yes' exits
// 0 with nothing on stderr.
func TestM3b10jFirstUploadThatFailsSaysWhatItCreated(t *testing.T) {
	for _, json := range []bool{false, true} {
		how := "human"
		var flags []string
		if json {
			how, flags = "-o json", []string{"-o", "json"}
		}
		t.Run(how, func(t *testing.T) {
			env, _, _, dir, c := newM3b10jRig(t, output.ModeHuman)
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			cp := append(append([]string(nil), flags...), "storage", "cp", "--yes", src, "prod:app/q3.csv")
			out, errOut, code := m3b10iRun(dir, strings.NewReader(""), cp...)
			what := "the first cp --yes in " + how
			bucket, keys := m3b10jRecorded(t, what, dir)
			wantOut, wantErr := m3b10iRefusal(t, json, m3b10jValidate)
			if code != 1 {
				t.Errorf("%s exited %d; want 1", what, code)
			}
			m3b10jSaid(t, what, out, errOut, wantOut, m3b10jReport(dir, bucket)+wantErr)

			c.fail.Store(false)
			_, errOut, code = m3b10iRun(dir, strings.NewReader(""), cp...)
			what = "the second cp --yes in " + how
			if code != 0 || errOut != "" {
				t.Errorf("%s: exit %d, stderr %s; want exit 0 and nothing on stderr", what, code, printable(fmt.Sprintf("%q", errOut)))
			}
			if got, err := dir.LoadInstanceKeyring("prod"); err != nil || !bytes.Equal(got, keys) {
				t.Errorf("%s changed keys.yaml", what)
			}
			if got := string(m3b10cStreamed(t, env, "app/q3.csv")); got != "quarterly\n" {
				t.Errorf("%s stored %s; want the file's bytes", what, printable(fmt.Sprintf("%q", got)))
			}

			m3b10cAddScope(t, dir, "prod", "apps", "api")
			set := append(append([]string(nil), flags...), "secret", "set", "--yes", "prod", "apps/api", "TOKEN")
			out, errOut, code = m3b10iRun(dir, strings.NewReader("value"), set...)
			if code != 0 || errOut != "" {
				t.Errorf("secret set --yes in %s: exit %d, stdout %s, stderr %s; want exit 0 and nothing on stderr", how, code,
					printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)))
			}
		})
	}
}

// Run called directly, prod's first 'storage cp --yes' that fails at
// Validate, in human output and under -o json, returns an error that is
// not a *storage.CreatedThenFailedError, in today's words, kind internal,
// exit 1, having printed nothing on stdout and the report alone on stderr.
func TestM3b10jFirstUploadThatFailsReturnsTheFailureItself(t *testing.T) {
	for _, mode := range []struct {
		name string
		mode output.Mode
	}{{"human", output.ModeHuman}, {"-o json", output.ModeJSON}} {
		t.Run(mode.name, func(t *testing.T) {
			env, out, errb, dir, _ := newM3b10jRig(t, mode.mode)
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{src, "prod:app/q3.csv"})
			what := "the first cp --yes in " + mode.name
			if _, wrapped := errors.AsType[*storage.CreatedThenFailedError](err); wrapped {
				t.Errorf("%s returned the wrapper", what)
			}
			bucket, _ := m3b10jRecorded(t, what, dir)
			m3b10cEnded(t, what, err, out, errb, m3b10cOutcome{err: m3b10jValidate, kind: kindInternal, code: 1, stderr: m3b10jReport(dir, bucket)})
		})
	}
}

// prod's first 'storage deploy --yes', Run called directly with the mint
// itself, on a record that names no bucket and with no keyring here, whose
// Validate answers a 503, fails in today's words ("create storage for
// "prod": " and the validation's), kind internal, exit 1, having printed on
// stderr, last, reportSession's keyring and bucket lines word for word for
// the bucket the record now names with its CreatedAt; keys.yaml is here.
// With Validate healthy, a second 'storage deploy --yes' deploys without
// ensuring any bucket, prints neither a keyring nor a bucket created, and
// leaves keys.yaml's bytes as the first left them.
func TestM3b10jFirstDeployThatFailsSaysWhatItCreated(t *testing.T) {
	env, _, errb, dir, c := newM3b10jRig(t, output.ModeHuman)
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.FatLineDeployed = true
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	withMaterial(t, dir, meta)
	deploy := func() error {
		d := testStorageDeploy(&fakeProvider{}, &fakeBuilder{})
		d.deployer.assumeYes = true
		d.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return &fakeCluster{}, nil }
		d.ensureStorage = mintStorage
		return d.Run(t.Context(), env, []string{"prod"})
	}

	err = deploy()
	const what = "the first storage deploy --yes"
	bucket, keys := m3b10jRecorded(t, what, dir)
	want := `create storage for "prod": ` + m3b10jValidate
	if err == nil || err.Error() != want || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
		t.Errorf("%s = %s (kind %s, exit %d); want\n %q (kind internal, exit 1)", what, m3b9dSaid(err), kindOf(classified(err)), exitCodeOf(err), want)
	}
	if !strings.HasSuffix(errb.String(), m3b10jReport(dir, bucket)) {
		t.Errorf("%s printed on stderr\n%s\nwant it to end with the report\n%s", what, printable(errb.String()), printable(m3b10jReport(dir, bucket)))
	}

	c.fail.Store(false)
	errb.Reset()
	ensured := c.ensured.Load()
	if err := deploy(); err != nil {
		t.Fatalf("the second storage deploy --yes = %s", m3b9dSaid(err))
	}
	if n := c.ensured.Load() - ensured; n != 0 {
		t.Errorf("the second storage deploy --yes ensured %d buckets; want none", n)
	}
	if s := errb.String(); strings.Contains(s, "Created the storage keyring") || strings.Contains(s, "Created storage bucket") {
		t.Errorf("the second storage deploy --yes said it created something:\n%s", printable(s))
	}
	if got, err := dir.LoadInstanceKeyring("prod"); err != nil || !bytes.Equal(got, keys) {
		t.Error("the second storage deploy --yes changed keys.yaml")
	}
}

// With prod's datasphere directory unsearchable (m3b8t1hUnsearchable), on
// newM3b10cRig's prod, whose bucket was created, an upload of one file is
// refused in msgKeyringUnchecked's words for prod, naming
// datasphere/keys.yaml relative to the instance and permission denied, kind
// internal, exit 1: Run called directly in a terminal that would consent
// and under --yes, with nothing on stdout or stderr; and through the router
// under -o json --yes, the envelope alone. No byte of the answer is read,
// nothing is resolved, and the bucket is never opened or called. The tree,
// taken before the directory was made unsearchable, is as it was once its
// mode is restored.
func TestM3b10jUploadWhoseKeyringStatFailsIsRefused(t *testing.T) {
	const words = `instance "prod"'s datasphere/keys.yaml cannot be checked (permission denied)`
	for _, way := range []struct {
		name     string
		terminal bool
		flags    []string
		router   bool
	}{
		{"a terminal that would consent", true, nil, false},
		{"--yes", false, []string{"--yes"}, false},
		{"-o json --yes", false, []string{"-o", "json", "storage", "cp", "--yes"}, true},
	} {
		t.Run(way.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			setInteractive(t, way.terminal)
			answers := newM3b10cAnswers("y\n")
			r := newM3b10cRig(t, output.ModeHuman, answers)
			ds := filepath.Dir(r.dir.InstanceKeyringPath("prod"))
			if err := os.MkdirAll(ds, 0o700); err != nil {
				t.Fatal("the datasphere directory could not be made")
			}
			before := treeOf(t, r.dir.Path())
			m3b8t1hUnsearchable(t, r.dir, "prod")
			what := "an upload with keys.yaml unchecked in " + way.name
			if way.router {
				out, errOut, code := m3b10iRun(r.dir, answers, append(way.flags, m3b10iOneFile(t)...)...)
				if code != 1 {
					t.Errorf("%s exited %d; want 1", what, code)
				}
				m3b10jSaid(t, what, out, errOut, m3b10aEnvelope(t, words, kindInternal), "")
			} else {
				err := withFlags(t, &storageCpCommand{}, way.flags...).Run(t.Context(), r.env, m3b10iOneFile(t))
				m3b8t1hKeyringUnchecked(t, what, r.dir, err, "prod")
				m3b10cEnded(t, what, err, r.out, r.err, m3b10cRefusal(words, kindInternal, 1))
			}
			if n := answers.bytesRead(); n != 0 {
				t.Errorf("%s read %d bytes of the answer", what, n)
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", what, got)
			}
			if got, opened := r.cloud.seen(), r.cloud.opened(); len(got) != 0 || len(opened) != 0 {
				t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
			}
			if err := os.Chmod(ds, 0o700); err != nil {
				t.Fatal("the datasphere directory's mode could not be restored")
			}
			sameTree(t, what, before, treeOf(t, r.dir.Path()))
		})
	}
}
