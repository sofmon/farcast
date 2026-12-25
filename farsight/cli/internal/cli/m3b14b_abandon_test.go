//go:build unix

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// ADR 0024 M3b.14, builder B (T-B4 to T-B7): install --abandon, called as
// install's dispatch calls it (runAbandon; builder C wires the flag). It
// prints the exact teardown of what the pending install's setup made,
// before it erases this machine's keys and removes the entry (R18c), and
// none where the setup was never shown; it reads what the block needs
// whatever the mode (H7); it asks, and reads the entry again after the
// answer (H5); and its block, run under the fake gcloud, meets each of its
// four endings (R16). Failures name fields and counts, never a drawn value.

// m3b14bEntry is a pending install an abandon test made.
type m3b14bEntry struct {
	p   *config.Pending
	ids []devicekey.Identity // the certificate route's enrolled roles, the reader's first
}

// m3b14bMade makes atlas's pending install on route at state in dir: on
// the certificate route its keys enrolled in its pending store when store;
// on fallback 3 at verified its Google-made key staged, a key of the drawn
// writer's.
func m3b14bMade(t *testing.T, dir config.Dir, route config.Route, state config.PendingState, store bool) m3b14bEntry {
	t.Helper()
	p := m3b14bPending(t, "atlas", route, state)
	if err := dir.CreatePending("atlas", p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	e := m3b14bEntry{p: p}
	if route == config.RouteCertificate && store {
		idDir, err := dir.PendingIdentityDir("atlas")
		if err != nil {
			stepFailed(t, "dir.PendingIdentityDir", err)
		}
		if _, e.ids, err = devicekey.Enrol(rand.Reader, idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, time.Now()); err != nil {
			stepFailed(t, "devicekey.Enrol", err)
		}
	}
	if route == config.RouteGoogleMadeKey && state == config.PendingVerified {
		email, err := config.ServiceAccountEmail(p.Draw.WriterAccount, p.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		if err := dir.SavePendingCredentials("atlas", &config.InstanceCredentials{Provider: "gke",
			ServiceAccountKey: string(serviceAccountKeyJSON(t, email))}); err != nil {
			stepFailed(t, "dir.SavePendingCredentials", err)
		}
	}
	return e
}

// m3b14bDir is a config directory of the test's.
func m3b14bDir(t *testing.T) config.Dir {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.Ensure(); err != nil {
		stepFailed(t, "dir.Ensure", err)
	}
	return dir
}

// m3b14bWant is the generator's teardown of e's setup with roles: the
// pool and the roles' providers on the certificate route, none on
// fallback 3.
func m3b14bWant(t *testing.T, e m3b14bEntry, roles []devicekey.Identity) setupblock.Block {
	t.Helper()
	inst := setupblock.Instance{Project: e.p.Project, ReaderAccount: e.p.Draw.ReaderAccount,
		WriterAccount: e.p.Draw.WriterAccount, NodeAccount: e.p.Draw.NodeAccount}
	var dev setupblock.Device
	if e.p.Route == config.RouteCertificate {
		inst.Pool = e.p.Draw.Pool
		dev = m3b14bDevice(e.p, roles)
	}
	b, err := setupblock.Abandon(inst, dev)
	if err != nil {
		stepFailed(t, "setupblock.Abandon", err)
	}
	return b
}

// m3b14bRun is one abandon's streams and its error.
type m3b14bRun struct {
	out  *m3b13bOut
	errb *bytes.Buffer
	err  error
}

// m3b14bAbandon runs atlas's abandon against dir as install's dispatch
// does, in mode, -v, with --yes when yes, stdin in (empty when nil) and
// stdout out (a fresh one when nil).
func m3b14bAbandon(dir config.Dir, mode output.Mode, yes bool, in io.Reader, out *m3b13bOut) m3b14bRun {
	if out == nil {
		out = &m3b13bOut{}
	}
	if in == nil {
		in = strings.NewReader("")
	}
	errb := &bytes.Buffer{}
	env := &Env{Out: out, Err: errb, In: in, Printer: &output.Printer{Mode: mode, Out: out, Err: errb},
		ConfigDir: dir, Verbose: true, Log: slog.New(slog.NewTextHandler(errb, nil))}
	m := consentAsk
	if yes {
		m = consentYes
	}
	return m3b14bRun{out: out, errb: errb, err: runAbandon(context.Background(), env, "atlas", m, "")}
}

// m3b14bConsents are the ways a row consents: --yes in human and in JSON
// output, and a terminal's yes.
var m3b14bConsents = []struct {
	name     string
	mode     output.Mode
	terminal bool
}{
	{"human yes", output.ModeHuman, false},
	{"human terminal", output.ModeHuman, true},
	{"json yes", output.ModeJSON, false},
}

// m3b14bConsented runs atlas's abandon as c consents.
func m3b14bConsented(t *testing.T, dir config.Dir, c struct {
	name     string
	mode     output.Mode
	terminal bool
}) m3b14bRun {
	t.Helper()
	setInteractive(t, c.terminal)
	if c.terminal {
		return m3b14bAbandon(dir, c.mode, false, strings.NewReader("y\n"), nil)
	}
	return m3b14bAbandon(dir, c.mode, true, nil, nil)
}

// m3b14bResult is install --abandon's JSON result.
type m3b14bResult struct {
	Schema    int         `json:"schema"`
	Kind      string      `json:"kind"`
	FarCast   *buildStamp `json:"farcast"`
	Name      string      `json:"name"`
	Abandoned bool        `json:"abandoned"`
	Teardown  *struct {
		Block  string `json:"block"`
		SHA256 string `json:"sha256"`
	} `json:"teardown"`
	Partial       bool   `json:"partial"`
	NoTeardown    string `json:"no_teardown"`
	GoogleMadeKey bool   `json:"google_made_key"`
}

// m3b14bPrinted checks the result run printed in mode: the block want (nil
// for none), at the end of human output, its teardown line naming its
// digest, the partial and key-file lines where asked; none, the line
// that says why there is none; and in JSON the same fields and no other,
// none's reason as no_teardown (B103).
func m3b14bPrinted(t *testing.T, mode output.Mode, out string, want *setupblock.Block, partial, keyFile bool, none string) {
	t.Helper()
	if mode == output.ModeHuman {
		text := "✓ pending install \"atlas\" abandoned\n"
		switch {
		case want != nil:
			if partial {
				text += msgAbandonPartial + "\n"
			}
			if keyFile {
				text += msgAbandonKeyFile + "\n"
			}
			text += fmt.Sprintf(msgAbandonTeardown, want.SHA256) + "\n" + want.Text
		default:
			text += none + "\n"
		}
		if out != text {
			t.Errorf("the human result is not the abandon's lines with the generator's block last (%d bytes, want %d)", len(out), len(text))
		}
		return
	}
	var res m3b14bResult
	var keys map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &res) != nil || json.Unmarshal([]byte(out), &keys) != nil {
		t.Fatalf("the abandon printed no JSON result (%d bytes)", len(out))
	}
	fields := 5
	if res.Schema != 2 || res.Kind != "install_abandon" || res.FarCast == nil || *res.FarCast != currentStamp() {
		t.Error("the JSON result does not begin with schema 2, its kind and this farcast")
	}
	if res.Name != "atlas" || !res.Abandoned {
		t.Error("the JSON result does not name atlas abandoned")
	}
	switch {
	case want == nil && res.Teardown != nil:
		t.Error("the JSON result holds a block where none could have been shown")
	case want != nil && (res.Teardown == nil || res.Teardown.Block != want.Text || res.Teardown.SHA256 != want.SHA256):
		t.Error("the JSON result's block is not the generator's")
	case want != nil:
		fields++
	}
	if res.Partial != partial {
		t.Errorf("the JSON result's partial is %t; want %t", res.Partial, partial)
	}
	if partial {
		fields++
	}
	reason := ""
	if want == nil {
		reason = map[string]string{msgAbandonNoBlock: "never_shown", msgAbandonNoYamlKeys: "ids_gone", msgAbandonNoYaml: "ids_gone"}[none]
		fields++
	}
	if res.NoTeardown != reason {
		t.Errorf("the JSON result's no_teardown is %q; want %q", res.NoTeardown, reason)
	}
	if res.GoogleMadeKey != keyFile {
		t.Errorf("the JSON result's google_made_key is %t; want %t", res.GoogleMadeKey, keyFile)
	}
	if keyFile {
		fields++
	}
	if len(keys) != fields {
		t.Errorf("the JSON result has %d fields; want %d", len(keys), fields)
	}
}

// m3b14bGone fails t unless atlas has no pending entry left.
func m3b14bGone(t *testing.T, dir config.Dir) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir.PendingDir(), "atlas")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("something of the pending entry is left")
	}
}

// m3b14bSecrets is every value e's setup made or holds that only a block may
// name: the project, the drawn IDs, the three accounts' emails, and the
// enrolled roles' IDs.
func m3b14bSecrets(t *testing.T, e m3b14bEntry) map[string]string {
	t.Helper()
	out := map[string]string{"the project": e.p.Project, "the reader's account": e.p.Draw.ReaderAccount,
		"the writer's account": e.p.Draw.WriterAccount, "the nodes' account": e.p.Draw.NodeAccount}
	if e.p.Route == config.RouteCertificate {
		out["the pool"], out["the reader's provider"], out["the writer's provider"] = e.p.Draw.Pool, e.p.Draw.ReaderProvider, e.p.Draw.WriterProvider
	}
	for what, a := range map[string]string{"the reader's": e.p.Draw.ReaderAccount, "the writer's": e.p.Draw.WriterAccount, "the nodes'": e.p.Draw.NodeAccount} {
		email, err := config.ServiceAccountEmail(a, e.p.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		out[what+" email"] = email
	}
	for _, id := range e.ids {
		out["the "+id.Role().String()+" role's ID"] = id.ID().Hex()
	}
	return out
}

// m3b14bNever is every value no stream may name, the block included: the
// project's number, the condition's title and the config directory's path.
func m3b14bNever(t *testing.T, dir config.Dir, e m3b14bEntry) map[string]string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir.Path())
	if err != nil {
		stepFailed(t, "filepath.EvalSymlinks", err)
	}
	return map[string]string{"the project's number": testProjectNumber, "the condition's title": e.p.Draw.ConditionTitle,
		"the config directory's path": dir.Path(), "the config directory's real path": real}
}

// T-B4 (R18c): for each state and route, under --yes and a terminal's yes,
// in human and JSON output, the abandon prints the generator's teardown of
// what the setup made, from pending.yaml and the store, byte for byte with
// its digest, and leaves nothing of the entry; at keys_made with no store
// it prints none; fallback 3's block names no pool, its result says to
// delete a downloaded key, and its staged key is gone. A terminal's question
// is on stderr, names the instance alone, no ID and no digest, and holds
// nothing of the block.
func TestInstallAbandonPrintsTheSetupsTeardown(t *testing.T) {
	states := []config.PendingState{config.PendingKeysMade, config.PendingSetupShown, config.PendingCoordinatesReceived, config.PendingVerified}
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		for _, state := range states {
			for _, c := range m3b14bConsents {
				t.Run(string(route)+" "+string(state)+" "+c.name, func(t *testing.T) {
					dir := m3b14bDir(t)
					e := m3b14bMade(t, dir, route, state, true)
					want := m3b14bWant(t, e, e.ids)
					run := m3b14bConsented(t, dir, c)
					if run.err != nil {
						t.Fatalf("abandon: %s", printable(run.err.Error()))
					}
					m3b14bPrinted(t, c.mode, run.out.String(), &want, false, route == config.RouteGoogleMadeKey, "")
					m3b14bGone(t, dir)
					m3b14bQuestion(t, c.terminal, run.errb.String(), fmt.Sprintf(msgAbandonQuestion, "atlas"), e, want)
				})
			}
		}
	}
	for _, c := range m3b14bConsents {
		t.Run("keys_made with no store "+c.name, func(t *testing.T) {
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingKeysMade, false)
			run := m3b14bConsented(t, dir, c)
			if run.err != nil {
				t.Fatalf("abandon: %s", printable(run.err.Error()))
			}
			m3b14bPrinted(t, c.mode, run.out.String(), nil, false, false, msgAbandonNoBlock)
			m3b14bGone(t, dir)
			m3b14bQuestion(t, c.terminal, run.errb.String(), fmt.Sprintf(msgAbandonQuestionNoBlock, "atlas"), e, setupblock.Block{})
		})
	}
}

// m3b14bQuestion checks stderr: in a terminal, the question and the prompt
// alone, naming no ID and no digest; under --yes, nothing.
func m3b14bQuestion(t *testing.T, terminal bool, stderr, question string, e m3b14bEntry, block setupblock.Block) {
	t.Helper()
	if !terminal {
		if stderr != "" {
			t.Errorf("an abandon under --yes wrote %d bytes on stderr", len(stderr))
		}
		return
	}
	if stderr != question+"\n"+abandonPrompt+" [y/N]: " {
		t.Errorf("stderr is not the question and its prompt alone:\n%s", printable(stderr))
	}
	for what, v := range m3b14bSecrets(t, e) {
		if strings.Contains(stderr, v) {
			t.Errorf("the question names %s", what)
		}
	}
	if block.SHA256 != "" && strings.Contains(stderr, block.SHA256) {
		t.Error("the question names the block's digest")
	}
}

// T-B4 (H7): what an abandon reads whatever the mode. A widened entry, and
// a widened store and role directories, at 0755 and 0777, give the exact
// block and are removed; a store missing the writer's role, or the
// reader's, past keys_made gives the block of the roles that read (the
// pool and no device where the reader is gone, as a writer is held only
// beside a reader), says so, and marks it partial; an entry with no
// pending.yaml is removed with no block and says why, whether it holds keys
// or a staged key, which it erases, or nothing else (B87: an abandon that
// stopped after it printed its block leaves that, so it is never said to be
// a setup that was not shown).
func TestInstallAbandonReadsWhateverTheMode(t *testing.T) {
	for _, mode := range []fs.FileMode{0o755, 0o777} {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			t.Run("widened at "+mode.String()+" "+string(route), func(t *testing.T) {
				dir := m3b14bDir(t)
				e := m3b14bMade(t, dir, route, config.PendingVerified, true)
				entry := filepath.Join(dir.PendingDir(), "atlas")
				widen := []string{dir.PendingDir(), entry}
				if route == config.RouteCertificate {
					widen = append(widen, filepath.Join(entry, "identity"), filepath.Join(entry, "identity", "reader"), filepath.Join(entry, "identity", "writer"))
				}
				for _, p := range widen {
					m3b13bChmod(t, p, mode)
				}
				want := m3b14bWant(t, e, e.ids)
				run := m3b14bAbandon(dir, output.ModeJSON, true, nil, nil)
				if run.err != nil {
					t.Fatalf("abandon of a widened entry: %s", printable(run.err.Error()))
				}
				m3b14bPrinted(t, output.ModeJSON, run.out.String(), &want, false, route == config.RouteGoogleMadeKey, "")
				m3b14bGone(t, dir)
			})
		}
	}
	for _, gone := range []string{"writer", "reader"} {
		for _, c := range m3b14bConsents {
			t.Run("the "+gone+"'s role gone "+c.name, func(t *testing.T) {
				dir := m3b14bDir(t)
				e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
				if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas", "identity", gone)); err != nil {
					t.Fatal(err)
				}
				roles := e.ids[:1]
				if gone == "reader" {
					roles = nil
				}
				want := m3b14bWant(t, e, roles)
				run := m3b14bConsented(t, dir, c)
				if run.err != nil {
					t.Fatalf("abandon: %s", printable(run.err.Error()))
				}
				m3b14bPrinted(t, c.mode, run.out.String(), &want, true, false, "")
				m3b14bGone(t, dir)
			})
		}
	}
	for _, row := range []struct {
		name  string
		left  func(t *testing.T, dir config.Dir)
		route config.Route
		none  string
		q     string
	}{
		{"no pending.yaml and nothing else", func(*testing.T, config.Dir) {}, config.RouteCertificate, msgAbandonNoYaml, msgAbandonQuestionNoYaml},
		{"no pending.yaml beside keys", nil, config.RouteCertificate, msgAbandonNoYamlKeys, msgAbandonQuestionNoYaml},
		{"no pending.yaml beside a staged key", nil, config.RouteGoogleMadeKey, msgAbandonNoYamlKeys, msgAbandonQuestionNoYaml},
	} {
		for _, c := range m3b14bConsents {
			t.Run(row.name+" "+c.name, func(t *testing.T) {
				dir := m3b14bDir(t)
				e := m3b14bMade(t, dir, row.route, config.PendingVerified, row.left == nil)
				if err := os.Remove(filepath.Join(dir.PendingDir(), "atlas", "pending.yaml")); err != nil {
					t.Fatal(err)
				}
				run := m3b14bConsented(t, dir, c)
				if run.err != nil {
					t.Fatalf("abandon: %s", printable(run.err.Error()))
				}
				m3b14bPrinted(t, c.mode, run.out.String(), nil, false, false, row.none)
				m3b14bGone(t, dir)
				m3b14bQuestion(t, c.terminal, run.errb.String(), fmt.Sprintf(row.q, "atlas"), e, setupblock.Block{})
			})
		}
	}
}

// T-B4: an abandon refuses, with nothing printed and nothing removed: a
// name with no entry; a record (release's, or a hand-off's); a pending
// device add; a pending.yaml that does not parse, or a FIFO in its place,
// bounded; and a symbolic link in place of identity/. A "no" in a terminal
// is Aborted, and neither a terminal nor --yes, JSON output included, is
// usage. None of the refusals names an ID or a path.
func TestInstallAbandonRefusals(t *testing.T) {
	for _, row := range []struct {
		name     string
		setup    func(t *testing.T, dir config.Dir)
		words    string
		usage    bool
		terminal string // a terminal's answer, "" for --yes
		mode     output.Mode
		noYes    bool
		kind     string // "" for a usage error's, or a no's
	}{
		{"no entry", func(*testing.T, config.Dir) {}, fmt.Sprintf(msgAbandonNoPending, "atlas"), false, "", output.ModeHuman, false, kindNotFound},
		{"a record", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingVerified, true)
			m3b14bRecord(t, dir)
		}, fmt.Sprintf(msgAbandonRecorded, "atlas", "atlas", "atlas"), false, "", output.ModeHuman, false, kindInstallState},
		{"a device add", func(t *testing.T, dir config.Dir) {
			p := m3b14bPending(t, "atlas", config.RouteCertificate, config.PendingSetupShown)
			p.Kind = config.PendingDeviceAdd
			if err := dir.CreatePending("atlas", p); err != nil {
				stepFailed(t, "dir.CreatePending", err)
			}
		}, fmt.Sprintf(msgAbandonDeviceAdd, "atlas", "atlas"), false, "", output.ModeHuman, false, kindInstallState},
		{"a pending.yaml that does not parse", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			if err := os.WriteFile(filepath.Join(dir.PendingDir(), "atlas", "pending.yaml"), []byte("kind: [install\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "instance \"atlas\"'s pending install cannot be read (pending/atlas/pending.yaml could not be parsed", false, "", output.ModeHuman, false, kindRecordUnreadable},
		{"a FIFO in place of pending.yaml", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			p := filepath.Join(dir.PendingDir(), "atlas", "pending.yaml")
			if err := os.Remove(p); err != nil || syscall.Mkfifo(p, 0o600) != nil {
				t.Fatal("the FIFO could not be made")
			}
		}, "instance \"atlas\"'s pending install cannot be read (pending/atlas/pending.yaml is a symbolic link or not a file of its own", false, "", output.ModeHuman, false, kindRecordUnreadable},
		{"a link in place of identity", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			idDir := filepath.Join(dir.PendingDir(), "atlas", "identity")
			moved := filepath.Join(t.TempDir(), "identity")
			if err := os.Rename(idDir, moved); err != nil || os.Symlink(moved, idDir) != nil {
				t.Fatal("the link could not be made")
			}
		}, fmt.Sprintf(msgAbandonUnsafe, "atlas", "a directory on its path is a symbolic link or not a directory"), false, "", output.ModeHuman, false, kindRecordUnreadable},
		{"a no", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
		}, "", false, "n\n", output.ModeHuman, false, ""},
		{"no terminal and no yes", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
		}, msgAbandonNeedsYes, true, "", output.ModeHuman, true, ""},
		{"json and no yes", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteGoogleMadeKey, config.PendingVerified, true)
		}, msgAbandonNeedsYes, true, "", output.ModeJSON, true, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := m3b14bDir(t)
			row.setup(t, dir)
			before := treeOf(t, dir.Path())
			setInteractive(t, row.terminal != "")
			done := make(chan m3b14bRun, 1)
			go func() {
				var in io.Reader
				if row.terminal != "" {
					in = strings.NewReader(row.terminal)
				}
				done <- m3b14bAbandon(dir, row.mode, row.terminal == "" && !row.noYes, in, nil)
			}()
			var run m3b14bRun
			select {
			case run = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the abandon did not return in 10 s: it opened a FIFO")
			}
			switch {
			case row.terminal == "n\n":
				if run.err != nil || !strings.HasSuffix(run.errb.String(), "[y/N]: Aborted.\n") {
					t.Errorf("a no = %s; want Aborted. on stderr and no error", printable(errString(run.err)))
				}
			case run.err == nil:
				t.Fatal("the abandon went through")
			case !strings.HasPrefix(run.err.Error(), row.words):
				t.Errorf("refused in other words:\n got %q\nwant %q", printable(run.err.Error()), row.words)
			case (exitCodeOf(run.err) == 2) != row.usage:
				t.Errorf("refused with exit %d; want usage %t", exitCodeOf(run.err), row.usage)
			case !row.usage && kindOf(classified(run.err)) != row.kind:
				t.Errorf("refused with kind %s; want %s", kindOf(classified(run.err)), row.kind)
			}
			if run.out.String() != "" {
				t.Error("a refused abandon printed on stdout")
			}
			if run.err != nil && (strings.Contains(run.err.Error(), dir.Path()) || strings.Contains(run.err.Error(), "devicekey")) {
				t.Error("the refusal names a path, or quotes devicekey's words")
			}
			sameTree(t, "a refused abandon", before, treeOf(t, dir.Path()))
		})
	}
}

// m3b14bRecord saves a record of atlas beside its entry: what a hand-off,
// or another farcast's, leaves.
func m3b14bRecord(t *testing.T, dir config.Dir) {
	t.Helper()
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: m3b14bProject, Region: "us-central1",
		Cluster: "farcast-atlas", Status: config.InstanceProvisioning,
		Identity: &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteNone}}}}
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
}

// m3b14bAbandonIAMOff is setupblock's iamOff line, an abandon's stop where
// the project's IAM API is not enabled, written out.
const m3b14bAbandonIAMOff = m3b13cIAMOff

// T-B5 (R16): the block an abandon printed, of a certificate-route setup
// and of fallback 3's, run under sh against the fake gcloud and answered y,
// in a project its own setup block made as rendered: complete, the pool and
// both providers deleted (certificate route) and the three accounts and
// their grants gone, the project's Owner kept; not complete, a refusal its
// line last and exit 1, the three accounts kept; the number's stop and the
// IAM API's stop, each its line last, exit 1, the project unchanged. Each
// asks one question, names the project only in it, on stderr, and names no
// drawn ID, email or role ID in either stream. Two runs go to the end and
// two stop at once.
func TestInstallAbandonMeetsItsFourEndings(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route), func(t *testing.T) {
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, route, config.PendingSetupShown, true)
			setup, err := renderSetup(e.p, rolesOfIdentities(e.ids))
			if err != nil {
				stepFailed(t, "renderSetup", err)
			}
			made := gcloudtest.New(t, gcloudtest.State{World: gcloudtest.NewWorld(e.p.Project, testProjectNumber)})
			if res := made.Run(setup.Block, "y"); res.Code != 0 {
				t.Fatalf("the setup block exited %d", res.Code)
			}
			world := made.State().World
			run := m3b14bAbandon(dir, output.ModeJSON, true, nil, nil)
			if run.err != nil {
				t.Fatalf("abandon: %s", printable(run.err.Error()))
			}
			var res m3b14bResult
			if json.Unmarshal([]byte(run.out.String()), &res) != nil || res.Teardown == nil {
				t.Fatal("the abandon printed no block")
			}
			block := res.Teardown.Block
			if want := m3b14bWant(t, e, e.ids); block != want.Text {
				t.Fatal("the abandon's block is not the generator's")
			}
			secrets := m3b14bSecrets(t, e)
			delete(secrets, "the project")
			emails := []string{secrets["the reader's email"], secrets["the writer's email"], secrets["the nodes' email"]}
			for _, em := range emails {
				if _, ok := world.Accounts[em]; !ok {
					t.Fatal("the setup made no account the abandon deletes")
				}
			}
			const owner = "user:owner@example.com"
			iamOff := world.Clone()
			iamOff.APIs = nil
			refused := func(verb string) []gcloudtest.Refusal {
				return []gcloudtest.Refusal{{Verb: verb, Message: "PERMISSION_DENIED: the caller does not have permission"}}
			}
			incomplete := "iam workload-identity-pools providers delete"
			if route != config.RouteCertificate {
				incomplete = "projects remove-iam-policy-binding"
			}
			for _, end := range []struct {
				name  string
				state gcloudtest.State
				check func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World)
			}{
				{"complete", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true},
					func(t *testing.T, res gcloudtest.Result, _, after gcloudtest.World) {
						if last := m3b13cLastLine(res.Stdout); res.Code != 0 || last != "Teardown complete." {
							t.Fatalf("exit %d, Teardown complete. last %t; want it last and exit 0", res.Code, last == "Teardown complete.")
						}
						if route == config.RouteCertificate {
							if s := after.PoolState(e.p.Draw.Pool); s != gcloudtest.Deleted {
								t.Errorf("the pool is %s; want %s", s, gcloudtest.Deleted)
							}
							for what, p := range map[string]string{"the reader's": e.p.Draw.ReaderProvider, "the writer's": e.p.Draw.WriterProvider} {
								if s := after.ProviderState(e.p.Draw.Pool, p); s != gcloudtest.Deleted {
									t.Errorf("%s provider is %s; want %s", what, s, gcloudtest.Deleted)
								}
							}
						}
						for i, em := range emails {
							if _, ok := after.Accounts[em]; ok {
								t.Errorf("account %d of 3 is kept", i+1)
							}
							for _, b := range after.Policy {
								for _, m := range b.Members {
									if strings.Contains(m, em) {
										t.Errorf("the project's policy still names account %d of 3, in %s", i+1, b.Role)
									}
								}
							}
						}
						if !after.Holds("", "roles/owner", owner) {
							t.Error("the project's Owner was removed")
						}
					}},
				{"not complete", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true, Refusals: refused(incomplete)},
					func(t *testing.T, res gcloudtest.Result, _, after gcloudtest.World) {
						if last := m3b13cLastLine(res.Stdout); res.Code != 1 || !strings.HasPrefix(last, "Teardown not complete: ") {
							t.Fatalf("exit %d, Teardown not complete last %t; want it last and exit 1", res.Code, strings.HasPrefix(last, "Teardown not complete: "))
						}
						for i, em := range emails {
							if _, ok := after.Accounts[em]; !ok {
								t.Errorf("account %d of 3 was deleted by a teardown that did not complete", i+1)
							}
						}
					}},
				{"the number's stop", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true, Refusals: refused("projects describe")},
					func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World) {
						if last := m3b13cLastLine(res.Stdout); res.Code != 1 || last != m3b13cNumberStop {
							t.Fatalf("exit %d, the number's stop last %t; want it last and exit 1", res.Code, last == m3b13cNumberStop)
						}
						if after.Key() != before.Key() {
							t.Error("the number's stop changed the project")
						}
					}},
				{"the IAM API's stop", gcloudtest.State{World: iamOff.Clone(), IAMNeedsItsAPI: true},
					func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World) {
						if last := m3b13cLastLine(res.Stdout); res.Code != 1 || last != m3b14bAbandonIAMOff {
							t.Fatalf("exit %d, the IAM API's stop last %t; want it last and exit 1", res.Code, last == m3b14bAbandonIAMOff)
						}
						if after.Key() != before.Key() {
							t.Error("the IAM API's stop changed the project")
						}
					}},
			} {
				t.Run(end.name, func(t *testing.T) {
					t.Parallel()
					before := end.state.World.Clone()
					f := gcloudtest.New(t, end.state)
					res := f.Run(block, "y")
					if res.Prompts != 1 {
						t.Errorf("the block asked %d questions; want 1", res.Prompts)
					}
					end.check(t, res, before, f.State().World)
					question := "(project " + e.p.Project + ")"
					if strings.Contains(res.Stdout, e.p.Project) || strings.Count(res.Stderr, e.p.Project) != 1 || !strings.Contains(res.Stderr, question) {
						t.Errorf("the project is named %d times on stdout and %d on stderr; want once, in the question, on stderr",
							strings.Count(res.Stdout, e.p.Project), strings.Count(res.Stderr, e.p.Project))
					}
					for what, v := range secrets {
						if strings.Contains(res.Stdout, v) || strings.Contains(res.Stderr, v) {
							t.Errorf("the block's run printed %s", what)
						}
					}
				})
			}
		})
	}
}

// m3b14bOutside is every stream of runs with each printed block taken out
// of the stdout it was printed on: in human output its text, under -o json
// the result's teardown field; and how many blocks were printed, each one
// of blocks.
func m3b14bOutside(t *testing.T, mode output.Mode, outs, errs []string, blocks ...string) (outside string, printed int) {
	t.Helper()
	var b strings.Builder
	for _, out := range outs {
		if mode == output.ModeHuman {
			for _, blk := range blocks {
				if blk != "" && strings.Contains(out, blk) {
					printed++
					out = strings.Replace(out, blk, "", 1)
				}
			}
			b.WriteString(out)
			continue
		}
		if out == "" {
			continue
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal("stdout holds something other than one JSON document")
		}
		if raw, ok := doc["teardown"]; ok {
			var td struct {
				Block string `json:"block"`
			}
			if json.Unmarshal(raw, &td) == nil {
				for _, blk := range blocks {
					if td.Block == blk {
						printed++
					}
				}
			}
			delete(doc, "teardown")
		}
		rest, err := json.Marshal(doc)
		if err != nil {
			t.Fatal("a JSON document could not be encoded again")
		}
		b.Write(rest)
	}
	for _, e := range errs {
		b.WriteString(e)
	}
	return b.String(), printed
}

// T-B6: where the abandon's block goes. In human output under a terminal's
// yes and in JSON under --yes, on each route, as it runs whole and after
// each failure after its question and its rerun (the write of its result,
// the erase, the entry's removal): every block printed is the generator's,
// whole or of the roles left, on stdout alone; the project, the pool, the
// providers, the three accounts and their emails and the role IDs appear
// only inside a block; stderr holds no line of one; and nowhere, a block
// included, do the project's number, the condition's title or the config
// directory's path appear.
func TestInstallAbandonGoesToStdoutAlone(t *testing.T) {
	for _, c := range []struct {
		name     string
		mode     output.Mode
		terminal bool
	}{{"human terminal", output.ModeHuman, true}, {"json yes", output.ModeJSON, false}} {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			for _, fault := range []string{"none", "the write fails", "the erase fails", "the removal stops"} {
				if fault == "the erase fails" && route != config.RouteCertificate {
					continue
				}
				t.Run(c.name+" "+string(route)+" "+fault, func(t *testing.T) {
					if fault != "none" && fault != "the write fails" {
						m3b13bNotRoot(t)
					}
					dir := m3b14bDir(t)
					e := m3b14bMade(t, dir, route, config.PendingVerified, true)
					whole := m3b14bWant(t, e, e.ids)
					var outs, errs []string
					runOnce := func(out *m3b13bOut) m3b14bRun {
						setInteractive(t, c.terminal)
						var in io.Reader
						if c.terminal {
							in = strings.NewReader("y\n")
						}
						run := m3b14bAbandon(dir, c.mode, !c.terminal, in, out)
						outs, errs = append(outs, run.out.String()), append(errs, run.errb.String())
						return run
					}
					blocks := []string{whole.Text}
					entry := filepath.Join(dir.PendingDir(), "atlas")
					switch fault {
					case "none":
						if run := runOnce(nil); run.err != nil {
							t.Fatalf("abandon: %s", printable(run.err.Error()))
						}
					case "the write fails":
						if run := runOnce(&m3b13bOut{err: io.ErrClosedPipe}); run.err == nil {
							t.Fatal("an abandon whose result was not written went through")
						}
						if run := runOnce(nil); run.err != nil {
							t.Fatalf("the rerun: %s", printable(run.err.Error()))
						}
					case "the erase fails":
						idDir := filepath.Join(entry, "identity")
						m3b13bChmod(t, idDir, 0o500)
						if run := runOnce(nil); run.err != nil || !strings.Contains(run.errb.String(), "warning: pending install \"atlas\"'s teardown block was printed") {
							t.Fatalf("an abandon whose erase failed = %s; want a warning", printable(errString(run.err)))
						}
						m3b13bChmod(t, idDir, 0o700)
						var left []devicekey.Identity
						if _, err := os.Lstat(filepath.Join(idDir, "reader", "anchor.crt")); err == nil {
							left = e.ids[:1]
						}
						blocks = append(blocks, m3b14bWant(t, e, left).Text)
						if run := runOnce(nil); run.err != nil {
							t.Fatalf("the rerun: %s", printable(run.err.Error()))
						}
					case "the removal stops":
						if route == config.RouteCertificate {
							junk := filepath.Join(entry, "junk")
							if err := os.Mkdir(junk, 0o700); err != nil || os.WriteFile(filepath.Join(junk, "f"), []byte("x"), 0o600) != nil {
								t.Fatal("the junk could not be made")
							}
							m3b13bChmod(t, junk, 0o500)
							if run := runOnce(nil); run.err != nil || !strings.Contains(run.errb.String(), "warning: pending install") {
								t.Fatalf("an abandon whose removal stopped = %s; want a warning", printable(errString(run.err)))
							}
							m3b13bChmod(t, junk, 0o700)
						} else {
							m3b13bChmod(t, entry, 0o500)
							if run := runOnce(nil); run.err != nil || !strings.Contains(run.errb.String(), "warning: pending install") {
								t.Fatalf("an abandon whose removal stopped = %s; want a warning", printable(errString(run.err)))
							}
							m3b13bChmod(t, entry, 0o700)
						}
						if run := runOnce(nil); run.err != nil {
							t.Fatalf("the rerun: %s", printable(run.err.Error()))
						}
					}
					m3b14bGone(t, dir)
					outside, printed := m3b14bOutside(t, c.mode, outs, errs, blocks...)
					if printed < 1 {
						t.Error("no generator's block was printed")
					}
					allErrs := strings.Join(errs, "")
					if strings.Contains(allErrs, "<<'") || strings.Contains(allErrs, "PROJECT=") {
						t.Error("stderr holds a line of the block")
					}
					for what, v := range m3b14bSecrets(t, e) {
						if strings.Contains(outside, v) {
							t.Errorf("the abandon named %s outside the block", what)
						}
					}
					all := strings.Join(outs, "") + allErrs
					for what, v := range m3b14bNever(t, dir, e) {
						if strings.Contains(all, v) {
							t.Errorf("the abandon printed %s", what)
						}
					}
				})
			}
		}
	}
}

// T-B6: after its print. A result that is not written (a failing stdout)
// is msgAbandonNotPrinted, with the entry whole, keys and staged key
// included, and a rerun prints the same bytes; an erase that fails after
// the print is msgAbandonLeft on stderr, naming no path, exit 0, and its
// rerun prints the block of the roles left, partial, and removes
// everything; and a stop inside the entry's removal, on each route, is
// msgAbandonLeft too, whose rerun removes everything, the staged key
// included, leaving no file under pending/.
func TestInstallAbandonAfterItsPrint(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run("the write fails "+string(route), func(t *testing.T) {
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, route, config.PendingVerified, true)
			before := treeOf(t, dir.Path())
			run := m3b14bAbandon(dir, output.ModeHuman, true, nil, &m3b13bOut{err: io.ErrClosedPipe})
			if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonNotPrinted, "atlas", "atlas") {
				t.Fatalf("an unwritten result = %s; want msgAbandonNotPrinted", printable(errString(run.err)))
			}
			sameTree(t, "an abandon whose result was not written", before, treeOf(t, dir.Path()))
			want := m3b14bWant(t, e, e.ids)
			again := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
			if again.err != nil {
				t.Fatalf("the rerun: %s", printable(again.err.Error()))
			}
			m3b14bPrinted(t, output.ModeHuman, again.out.String(), &want, false, route == config.RouteGoogleMadeKey, "")
			m3b14bGone(t, dir)
		})
	}
	t.Run("the erase fails", func(t *testing.T) {
		m3b13bNotRoot(t)
		setInteractive(t, false)
		dir := m3b14bDir(t)
		e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingCoordinatesReceived, true)
		idDir := filepath.Join(dir.PendingDir(), "atlas", "identity")
		m3b13bChmod(t, idDir, 0o500)
		whole := m3b14bWant(t, e, e.ids)
		run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
		if run.err != nil {
			t.Fatalf("an abandon whose erase failed = %s; want a warning and no error", printable(run.err.Error()))
		}
		m3b14bPrinted(t, output.ModeHuman, run.out.String(), &whole, false, false, "")
		if want := fmt.Sprintf(msgAbandonLeft, "atlas", "permission denied", "atlas") + "\n"; run.errb.String() != want {
			t.Errorf("stderr is not msgAbandonLeft alone:\n%s", printable(run.errb.String()))
		}
		if _, err := os.Lstat(filepath.Join(dir.PendingDir(), "atlas", "pending.yaml")); err != nil {
			t.Fatal("pending.yaml went with a failed erase")
		}
		m3b13bChmod(t, idDir, 0o700)
		var left []devicekey.Identity
		if _, err := os.Lstat(filepath.Join(idDir, "reader", "anchor.crt")); err == nil {
			left = e.ids[:1]
		}
		if _, err := os.Lstat(filepath.Join(idDir, "writer", "anchor.crt")); err == nil && len(left) == 1 {
			t.Fatal("the failed erase left both roles' anchors: the row tests no partial store")
		}
		partial := m3b14bWant(t, e, left)
		again := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
		if again.err != nil {
			t.Fatalf("the rerun: %s", printable(again.err.Error()))
		}
		m3b14bPrinted(t, output.ModeHuman, again.out.String(), &partial, true, false, "")
		m3b14bGone(t, dir)
	})
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run("the removal stops "+string(route), func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, route, config.PendingVerified, true)
			entry := filepath.Join(dir.PendingDir(), "atlas")
			stuck := entry
			if route == config.RouteCertificate {
				stuck = filepath.Join(entry, "junk")
				if err := os.Mkdir(stuck, 0o700); err != nil || os.WriteFile(filepath.Join(stuck, "f"), []byte("x"), 0o600) != nil {
					t.Fatal("the junk could not be made")
				}
			}
			m3b13bChmod(t, stuck, 0o500)
			whole := m3b14bWant(t, e, e.ids)
			run := m3b14bAbandon(dir, output.ModeJSON, true, nil, nil)
			if run.err != nil {
				t.Fatalf("an abandon whose removal stopped = %s; want a warning and no error", printable(run.err.Error()))
			}
			m3b14bPrinted(t, output.ModeJSON, run.out.String(), &whole, false, route == config.RouteGoogleMadeKey, "")
			if want := fmt.Sprintf(msgAbandonLeft, "atlas", "permission denied", "atlas") + "\n"; run.errb.String() != want {
				t.Errorf("stderr is not msgAbandonLeft alone:\n%s", printable(run.errb.String()))
			}
			m3b13bChmod(t, stuck, 0o700)
			again := m3b14bAbandon(dir, output.ModeJSON, true, nil, nil)
			if again.err != nil {
				t.Fatalf("the rerun: %s", printable(again.err.Error()))
			}
			if route == config.RouteGoogleMadeKey {
				m3b14bPrinted(t, output.ModeJSON, again.out.String(), &whole, false, true, "")
			}
			m3b14bGone(t, dir)
			left, err := os.ReadDir(dir.PendingDir())
			if err != nil || len(left) != 0 {
				t.Errorf("pending/ holds %d entries after the rerun; want none", len(left))
			}
		})
	}
}

// m3b14bActing is a terminal's answer that acts first: on its first read
// it runs act, then answers.
type m3b14bActing struct {
	act    func()
	answer *strings.Reader
}

func (a *m3b14bActing) Read(p []byte) (int, error) {
	if a.act != nil {
		a.act()
		a.act = nil
	}
	return a.answer.Read(p)
}

// T-B7 (H5): the entry read again. While the question waits, a record saved
// beside the entry, the entry's state changed, and the entry removed, each
// by another farcast, are msgAbandonRaced, with nothing printed or removed.
// A record saved between the print and the erase, and an entry gone before
// its removal, are msgAbandonRacedAfter: an error, exit 1, install_state,
// after the block on stdout.
func TestInstallAbandonRechecksTheEntry(t *testing.T) {
	for _, row := range []struct {
		name string
		act  func(t *testing.T, dir config.Dir)
	}{
		{"a record saved", func(t *testing.T, dir config.Dir) { m3b14bRecord(t, dir) }},
		{"the state changed", func(t *testing.T, dir config.Dir) {
			p, err := dir.LoadPending("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadPending", err)
			}
			p.State, p.ProjectNumber = config.PendingCoordinatesReceived, testProjectNumber
			if err := dir.SavePending("atlas", p); err != nil {
				stepFailed(t, "dir.SavePending", err)
			}
		}},
		{"the entry removed", func(t *testing.T, dir config.Dir) {
			if err := dir.RemovePending("atlas"); err != nil {
				stepFailed(t, "dir.RemovePending", err)
			}
		}},
	} {
		t.Run("while the question waits "+row.name, func(t *testing.T) {
			setInteractive(t, true)
			dir := m3b14bDir(t)
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			var after map[string]string
			in := &m3b14bActing{answer: strings.NewReader("y\n"), act: func() {
				row.act(t, dir)
				after = treeOf(t, dir.Path())
			}}
			run := m3b14bAbandon(dir, output.ModeHuman, false, in, nil)
			if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonRaced, "atlas", "atlas") {
				t.Fatalf("an abandon raced at its question = %s; want msgAbandonRaced", printable(errString(run.err)))
			}
			if k := kindOf(classified(run.err)); k != kindInstallState {
				t.Errorf("the race at the question is kind %s; want %s", k, kindInstallState)
			}
			if run.out.String() != "" {
				t.Error("a raced abandon printed on stdout")
			}
			sameTree(t, "a raced abandon", after, treeOf(t, dir.Path()))
		})
	}
	for _, row := range []struct {
		name string
		act  func(t *testing.T, dir config.Dir)
	}{
		{"a record saved after the print", func(t *testing.T, dir config.Dir) { m3b14bRecord(t, dir) }},
		{"the entry gone before its removal", func(t *testing.T, dir config.Dir) {
			if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			abandonAfterPrint = func() { row.act(t, dir) }
			t.Cleanup(func() { abandonAfterPrint = nil })
			run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
			if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonRacedAfter, "atlas", "atlas") {
				t.Fatalf("an abandon raced after its print = %s; want msgAbandonRacedAfter", printable(errString(run.err)))
			}
			if exitCodeOf(run.err) != 1 || kindOf(classified(run.err)) != kindInstallState {
				t.Errorf("the race after the print exits %d, kind %s; want 1, %s", exitCodeOf(run.err), kindOf(classified(run.err)), kindInstallState)
			}
			want := m3b14bWant(t, e, e.ids)
			m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, false, "")
		})
	}
}
