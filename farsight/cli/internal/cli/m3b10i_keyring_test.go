package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.10, fix round 9, P1 (W1, W3; the operator's decision D8): on
// a machine that holds no storage keyring for an instance whose recorded
// bucket was created (its CreatedAt is set), nothing makes a fresh keyring.
// storage cp's upload refuses before its question, in msgUploadNoKeyring's
// words, in every consent mode; the reads are refused by storage.Open in
// KeyringNotHereError's words; secret set keeps its own refusal. A bucket
// recorded without CreatedAt, and a record that names no bucket, still mint
// both on an upload. No failure message here quotes a path: what a command
// said is shown through printable.

// The new texts, word for word, written out rather than taken from the
// constants, so a change of their words fails.
const (
	m3b10iUploadNoKeyring = `this machine holds no storage keyring for instance "prod", whose storage bucket was created, so nothing was uploaded; ` +
		`copy the instance's keyring here with 'farcast storage key import': a keyring made here would hide every object the bucket already holds`
	m3b10iNotHere = `this machine holds no storage keyring for instance "prod", whose storage bucket was created; ` +
		`copy the instance's keyring here with 'farcast storage key import'`
)

// m3b10iRun runs args through the router against dir, as farcastIn does,
// with stdin in place of farcastIn's empty reader.
func m3b10iRun(dir config.Dir, stdin io.Reader, args ...string) (stdout, stderr string, code int) {
	var out, errb bytes.Buffer
	code = run(context.Background(), append([]string{"farcast", "--config", string(dir)}, args...), stdin, &out, &errb)
	return out.String(), errb.String(), code
}

// m3b10iRefusal is what the router prints for a refusal in words, kind
// internal, exit 1: under -o json the envelope alone on stdout and nothing
// on stderr; in human output nothing on stdout and the error alone on
// stderr.
func m3b10iRefusal(t *testing.T, json bool, words string) (stdout, stderr string) {
	t.Helper()
	if json {
		return m3b10aEnvelope(t, words, kindInternal), ""
	}
	return "", "farcast: " + words + "\n"
}

// m3b10iEnded fails t unless the router exited 1 and printed exactly
// wantOut and wantErr.
func m3b10iEnded(t *testing.T, what string, code int, out, errOut, wantOut, wantErr string) {
	t.Helper()
	if code != 1 || out != wantOut || errOut != wantErr {
		t.Errorf("%s: exit %d, stdout %s, stderr %s\nwant exit 1, stdout %s, stderr %s", what, code,
			printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)),
			printable(fmt.Sprintf("%q", wantOut)), printable(fmt.Sprintf("%q", wantErr)))
	}
}

// m3b10iNothingDone fails t unless a run in r read no answer byte, resolved
// no storage token source, never opened or called the bucket, read neither
// credentials.yaml nor keys.yaml, left no keys.yaml, and left the tree as
// before.
func m3b10iNothingDone(t *testing.T, what string, r *m3b10cRig, reads []string, before map[string]string) {
	t.Helper()
	if n := r.answers.bytesRead(); n != 0 {
		t.Errorf("%s read %d bytes of the answer", what, n)
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got, opened := r.cloud.seen(), r.cloud.opened(); len(got) != 0 || len(opened) != 0 {
		t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
	}
	m3b10cKeyFilesRead(t, what, r.dir, "prod", reads)
	if held, err := r.dir.InstanceKeyringExists("prod"); err != nil || held {
		t.Errorf("%s left a keys.yaml here (%t)", what, err != nil)
	}
	sameTree(t, what, before, treeOf(t, r.dir.Path()))
}

// m3b10iMode is one consent mode of an upload run through the router: a
// terminal (setInteractive) whose answer would consent, --yes, -y, neither
// a terminal nor --yes, and -o json without and with --yes.
type m3b10iMode struct {
	name     string
	terminal bool
	flags    []string
	json     bool
}

func m3b10iModes() []m3b10iMode {
	return []m3b10iMode{
		{name: "a terminal that would consent", terminal: true},
		{name: "--yes", flags: []string{"--yes"}},
		{name: "-y", flags: []string{"-y"}},
		{name: "neither a terminal nor --yes"},
		{name: "-o json without --yes", json: true},
		{name: "-o json with --yes", flags: []string{"--yes"}, json: true},
	}
}

// args is the router's command line of storage cp in the mode, with flags
// and the operands.
func (m m3b10iMode) args(flags []string, operands ...string) []string {
	var args []string
	if m.json {
		args = append(args, "-o", "json")
	}
	args = append(args, "storage", "cp")
	args = append(args, m.flags...)
	args = append(args, flags...)
	return append(args, operands...)
}

// m3b10iShape is one upload: its flags and its operands.
type m3b10iShape struct {
	name     string
	flags    []string
	operands func(t *testing.T) []string
}

// m3b10iOneFile is one file of 10 bytes to prod:app/q3.csv.
func m3b10iOneFile(t *testing.T) []string {
	return []string{m3b10cLocal(t, "q3.csv", []byte("quarterly\n")), "prod:app/q3.csv"}
}

func m3b10iShapes() []m3b10iShape {
	return []m3b10iShape{
		{"plain", nil, m3b10iOneFile},
		{"-r over a directory of two files", []string{"-r"}, func(t *testing.T) []string {
			src := t.TempDir()
			m3b10hWrite(t, filepath.Join(src, "a.csv"), "a")
			m3b10hWrite(t, filepath.Join(src, "b.csv"), "b")
			return []string{src, "prod:app/reports/"}
		}},
		{"--force", []string{"--force"}, m3b10iOneFile},
		{"--skip-existing", []string{"--skip-existing"}, m3b10iOneFile},
	}
}

// Through the router, on newM3b10cRig's prod, whose recorded bucket was
// created, with no keyring here: an upload in every consent mode (a
// terminal whose answer would consent, --yes, -y, neither, and -o json
// without and with --yes), each of one file, of a directory of two files
// with -r, with --force and with --skip-existing, is refused in
// msgUploadNoKeyring's words, exit 1: in human output nothing on stdout and
// the error alone on stderr, with no question and no usage hint; under -o
// json the envelope alone, kind internal. No byte of the answer is read,
// nothing is resolved, the bucket is never opened or called, neither
// credentials.yaml nor keys.yaml is read, no keys.yaml is made, and the
// tree is as it was.
func TestM3b10iUploadRefusesWithNoKeyringForACreatedBucket(t *testing.T) {
	for _, mode := range m3b10iModes() {
		for _, shape := range m3b10iShapes() {
			t.Run(mode.name+"; "+shape.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				setInteractive(t, mode.terminal)
				answers := newM3b10cAnswers("y\n")
				r := newM3b10cRig(t, output.ModeHuman, answers)
				args := mode.args(shape.flags, shape.operands(t)...)
				before := treeOf(t, r.dir.Path())
				reads := observeConfigReads(t)
				out, errOut, code := m3b10iRun(r.dir, answers, args...)
				what := "cp in " + mode.name + "; " + shape.name
				wantOut, wantErr := m3b10iRefusal(t, mode.json, m3b10iUploadNoKeyring)
				m3b10iEnded(t, what, code, out, errOut, wantOut, wantErr)
				m3b10iNothingDone(t, what, r, reads(), before)
			})
		}
	}
}

// The upload's steps before its keyring check, each on prod with its
// bucket created and no keyring here, Run called directly: a record naming
// another instance is refused in recordNamed's words, credential_missing,
// exit 1; a writer on the uploaded-key route in googleWriterRefused's
// (Google's) words, credential_missing, exit 1; a key ending in / as a
// usage error in msgUploadInvalidKey's words, exit 2; each in a terminal
// that would consent and under --yes. The -r upload of an empty directory
// reports nothing uploaded, as "copied" in JSON with the recorded bucket.
// With credentials.yaml removed, a terminal and --yes are each refused in
// msgUploadNoKeyring's words, internal, exit 1, not in the writer key's. On
// the certificate route, atlas with its bucket created and its keyring
// removed, --yes is refused in msgUploadNoKeyring's words for atlas, and
// the identity store is never opened. In every row nothing else is
// printed, no byte of the answer is read, nothing is resolved, the bucket
// is never opened or called, no keys.yaml is made, and the tree is as it
// was.
func TestM3b10iUploadChecksItsEarlierStepsFirst(t *testing.T) {
	file := func(t *testing.T) []string { return m3b10iOneFile(t) }
	for _, row := range []struct {
		name    string
		json    bool
		flags   []string
		args    func(t *testing.T) []string
		prepare func(t *testing.T, dir config.Dir)
		want    m3b10cOutcome
	}{
		{"a record naming staging", false, nil, file,
			func(t *testing.T, dir config.Dir) { m3b10cMisnamed(t, dir, "prod") },
			m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)},
		{"a writer on the uploaded-key route", false, nil, file,
			func(t *testing.T, dir config.Dir) { m3b10cWriterUploaded(t, dir, "prod") },
			m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)},
		{"a key ending in /", false, nil, func(t *testing.T) []string {
			return []string{m3b10cLocal(t, "q3.csv", []byte("quarterly\n")), "prod:app/reports/"}
		}, nil,
			m3b10cUsage(`refusing to upload to prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was opened`)},
		{"-r of an empty directory", true, []string{"-r"}, func(t *testing.T) []string { return []string{t.TempDir(), "prod:app/"} }, nil,
			m3b10cOutcome{stdout: `{"direction":"upload","instance":"prod","bucket":"` + dataBucket + `","objects":0,"status":"copied"}` + "\n"}},
		{"no credentials.yaml", false, nil, file,
			func(t *testing.T, dir config.Dir) { m3b10cNoInstallerKey(t, dir, "prod") },
			m3b10cRefusal(m3b10iUploadNoKeyring, kindInternal, 1)},
	} {
		for _, way := range []struct {
			name     string
			terminal bool
			flags    []string
		}{{"a terminal that would consent", true, nil}, {"--yes", false, []string{"--yes"}}} {
			t.Run(row.name+"; "+way.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				setInteractive(t, way.terminal)
				answers := newM3b10cAnswers("y\n")
				mode := output.ModeHuman
				if row.json {
					mode = output.ModeJSON
				}
				r := newM3b10cRig(t, mode, answers)
				if row.prepare != nil {
					row.prepare(t, r.dir)
				}
				args := row.args(t)
				before := treeOf(t, r.dir.Path())
				reads := observeConfigReads(t)
				err := withFlags(t, &storageCpCommand{}, append(slices.Clone(way.flags), row.flags...)...).Run(t.Context(), r.env, args)
				what := "cp of " + row.name + " in " + way.name
				m3b10cEnded(t, what, err, r.out, r.err, row.want)
				m3b10iNothingDone(t, what, r, reads(), before)
			})
		}
	}

	t.Run("the certificate route; --yes", func(t *testing.T) {
		dir, cloud, log, _ := m3b10cCertificateRecord(t, nil)
		m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) {
			m.Storage.CreatedAt = time.Date(2026, 8, 1, 0, 0, 1, 0, time.UTC)
		})
		if err := os.Remove(dir.InstanceKeyringPath("atlas")); err != nil {
			stepFailed(t, "os.Remove", err)
		}
		journal := recordStorageTokens(t)
		env, out, errb := testEnvBoth(dir, output.ModeHuman)
		src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
		before := treeOf(t, dir.Path())
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{src, "atlas:app/q3.csv"})
		const what = "cp --yes to atlas on the certificate route"
		want := strings.ReplaceAll(m3b10iUploadNoKeyring, `"prod"`, `"atlas"`)
		m3b10cEnded(t, what, err, out, errb, m3b10cRefusal(want, kindInternal, 1))
		if got := log.Calls(); len(got) != 0 {
			t.Errorf("%s opened the identity store: %+v", what, got)
		}
		if got := journal.Resolutions(); len(got) != 0 {
			t.Errorf("%s resolved %v; want nothing", what, got)
		}
		if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
			t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
		}
		sameTree(t, what, before, treeOf(t, dir.Path()))
	})
}

// The uploads that go on, each under --yes on newM3b10cRig's prod with no
// keyring here, Run called directly: on a bucket recorded without
// CreatedAt, on a storage block that names no bucket and none, and on one
// that names no bucket with a CreatedAt, the upload reports "✓ uploaded 1
// object(s) (10 B)", says on stderr that it created the keyring and the
// bucket, with the key-loss warning, leaves keys.yaml here, and the record
// names a bucket with its CreatedAt, which holds the file's bytes. With a
// keyring here and the bucket created it uploads, and says nothing of a
// keyring or a bucket created. With no storage recorded, neither a terminal
// nor --yes is refused in msgStorageCpYes's words, a usage error, exit 2,
// with nothing resolved.
func TestM3b10iUploadGoesOnWhereNoBucketWasCreatedOrAKeyringIsHere(t *testing.T) {
	stamp := time.Date(2026, 8, 1, 0, 0, 1, 0, time.UTC)
	for _, row := range []struct {
		name    string
		edit    func(m *config.InstanceMetadata)
		keyring bool
	}{
		{"a bucket recorded without CreatedAt", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} }, false},
		{"no bucket recorded", func(m *config.InstanceMetadata) {
			m.Storage = &config.Storage{Provider: m.Storage.Provider, Location: m.Storage.Location}
		}, false},
		{"a storage block that names no bucket and a CreatedAt", func(m *config.InstanceMetadata) {
			m.Storage = &config.Storage{Provider: m.Storage.Provider, Location: m.Storage.Location, CreatedAt: stamp}
		}, false},
		{"a created bucket and a keyring here", nil, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
			if row.edit != nil {
				m3b10cRecordEdit(t, r.dir, "prod", row.edit)
			}
			if row.keyring {
				mintKeyring(t, r.dir, "prod")
			}
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:app/q3.csv"})
			what := "cp --yes on " + row.name
			if err != nil {
				t.Fatalf("%s = %s\n%s", what, m3b9dSaid(err), printable(r.err.String()))
			}
			if want := "✓ uploaded 1 object(s) (10 B)\n"; r.out.String() != want {
				t.Errorf("%s reported %s; want %q", what, printable(fmt.Sprintf("%q", r.out.String())), want)
			}
			minted := strings.Contains(r.err.String(), `Created the storage keyring for "prod"`) && keyLossLine.MatchString(r.err.String())
			created := strings.Contains(r.err.String(), "Created storage bucket ")
			if minted == row.keyring || created == row.keyring {
				t.Errorf("%s said keyring created %t and bucket created %t; want %t and %t:\n%s", what, minted, created,
					!row.keyring, !row.keyring, printable(r.err.String()))
			}
			if held, err := r.dir.InstanceKeyringExists("prod"); err != nil || !held {
				t.Errorf("%s left no keys.yaml here", what)
			}
			meta, err := r.dir.LoadInstanceMetadata("prod")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if meta.Storage == nil || meta.Storage.Bucket == "" || meta.Storage.CreatedAt.IsZero() {
				t.Errorf("%s left the record naming %+v; want a bucket with its CreatedAt", what, meta.Storage)
			}
			if got := string(m3b10cStreamed(t, r.env, "app/q3.csv")); got != "quarterly\n" {
				t.Errorf("%s stored %s; want the file's bytes", what, printable(fmt.Sprintf("%q", got)))
			}
		})
	}

	t.Run("no storage recorded; neither a terminal nor --yes", func(t *testing.T) {
		setInteractive(t, false)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
		m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage = nil })
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, m3b10iOneFile(t))
		const what = "cp with no storage recorded in neither a terminal nor --yes"
		m3b10cEnded(t, what, err, r.out, r.err, m3b10cUsage(m3b10cCpYes))
		if got := r.tokens.Resolutions(); len(got) != 0 {
			t.Errorf("%s resolved %v; want nothing", what, got)
		}
		sameTree(t, what, before, treeOf(t, r.dir.Path()))
	})
}

// The reads, through the router on newM3b10cRig's prod, whose bucket was
// created, with no keyring here, in human output and under -o json:
// storage ls, a download of one key and secret ls are each refused in
// KeyringNotHereError's words, exit 1, kind internal (in human output the
// error alone on stderr, under -o json the envelope alone on stdout). The
// cli resolves the reads' source before storage.Open's check, so each
// resolves it once, and nothing else; the bucket is never opened or
// called, no keys.yaml is made, nothing is written at the download's
// target, and the tree is as it was. storage usage, which opens with no
// keyring, reports and makes none.
func TestM3b10iReadsRefuseWithNoKeyringForACreatedBucket(t *testing.T) {
	for _, json := range []bool{false, true} {
		how := "human"
		if json {
			how = "-o json"
		}
		for _, row := range []struct {
			name string
			args func(target string) []string
		}{
			{"storage ls", func(string) []string { return []string{"storage", "ls", "prod:"} }},
			{"a download", func(target string) []string { return []string{"storage", "cp", "prod:app/q3.csv", target} }},
			{"secret ls", func(string) []string { return []string{"secret", "ls", "prod"} }},
		} {
			t.Run(row.name+"; "+how, func(t *testing.T) {
				r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
				base := t.TempDir()
				args := row.args(filepath.Join(base, "q3.csv"))
				if json {
					args = append([]string{"-o", "json"}, args...)
				}
				before, local := treeOf(t, r.dir.Path()), treeOf(t, base)
				out, errOut, code := m3b10iRun(r.dir, strings.NewReader(""), args...)
				what := row.name + " in " + how
				wantOut, wantErr := m3b10iRefusal(t, json, m3b10iNotHere)
				m3b10iEnded(t, what, code, out, errOut, wantOut, wantErr)
				if got := r.tokens.Resolutions(); len(got) != 1 || got[0].Kind != sourceStorageRead {
					t.Errorf("%s resolved %v; want the reads' source once", what, got)
				}
				if got, opened := r.cloud.seen(), r.cloud.opened(); len(got) != 0 || len(opened) != 0 {
					t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
				}
				if held, err := r.dir.InstanceKeyringExists("prod"); err != nil || held {
					t.Errorf("%s left a keys.yaml here (%t)", what, err != nil)
				}
				sameTree(t, what, before, treeOf(t, r.dir.Path()))
				sameTree(t, what+" at the target", local, treeOf(t, base))
			})
		}
	}

	t.Run("storage usage", func(t *testing.T) {
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
		out, errOut, code := m3b10iRun(r.dir, strings.NewReader(""), "storage", "usage", "prod")
		if code != 0 || out == "" {
			t.Errorf("storage usage: exit %d, stdout %s, stderr %s; want a report, exit 0", code,
				printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)))
		}
		if len(r.cloud.opened()) != 1 {
			t.Errorf("storage usage opened the bucket %d times; want once", len(r.cloud.opened()))
		}
		if held, err := r.dir.InstanceKeyringExists("prod"); err != nil || held {
			t.Errorf("storage usage left a keys.yaml here (%t)", err != nil)
		}
	})
}

// secret set, on newM3b10cRig's prod, whose bucket was created, with no
// keyring here, in a terminal that would consent and under --yes, is
// refused in msgSecretSetNoKeyring's words, internal, exit 1, before
// anything else: the controlling terminal is never opened, nothing is
// resolved, the bucket is never opened or called, no keys.yaml is made,
// and the tree is as it was.
func TestM3b10iSecretSetKeepsItsOwnRefusal(t *testing.T) {
	const want = `this machine holds no storage keyring for instance "prod", so apps/api's scope cannot be checked and nothing was created; ` +
		`copy the keyring here with 'farcast storage key import', or, if the instance's storage was never deployed, run 'farcast storage deploy prod'`
	for _, way := range []struct {
		name  string
		flags []string
	}{{"a terminal that would consent", nil}, {"--yes", []string{"--yes"}}} {
		t.Run(way.name, func(t *testing.T) {
			tty := newM3b10cAnswers("y\n")
			r := newM3b10cRig(t, output.ModeHuman, tty)
			r.env.In = strings.NewReader("value")
			term := controllingTerminalFor(t, tty, nil)
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &secretSetCommand{}, way.flags...).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
			what := "secret set in " + way.name
			m3b10cEnded(t, what, err, r.out, r.err, m3b10cRefusal(want, kindInternal, 1))
			if n := term.opened.Load(); n != 0 || tty.bytesRead() != 0 {
				t.Errorf("%s opened the terminal %d times", what, n)
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", what, got)
			}
			if got, opened := r.cloud.seen(), r.cloud.opened(); len(got) != 0 || len(opened) != 0 {
				t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
			}
			if held, err := r.dir.InstanceKeyringExists("prod"); err != nil || held {
				t.Errorf("%s left a keys.yaml here (%t)", what, err != nil)
			}
			sameTree(t, what, before, treeOf(t, r.dir.Path()))
		})
	}
}
