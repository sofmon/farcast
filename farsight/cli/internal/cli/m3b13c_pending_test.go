//go:build unix

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.13, builder C: release beside a pending entry. T8 (C9):
// "no such instance" names a pending entry of the name by its kind, in the
// router's words, and quotes nothing it holds. T9 (G4): a record whose
// install's hand-off did not finish is refused before anything is opened,
// read or sent; a device add's record, and any state that is not an
// install's hand-off, is not. Every pending entry here is a fixture's,
// written as M3b.13 wrote them, before M3b.14's install wrote any. Failures
// name counts and fields, never a planted value.

// m3b13cPlanted are a pending entry's values no output may name: its
// project and two of its drawn IDs.
type m3b13cPlanted struct{ project, pool, account string }

// values is p's values, for a check that names none of them.
func (p m3b13cPlanted) values() []string { return []string{p.project, p.pool, p.account} }

// m3b13cPending writes name's pending entry of kind into dir, as
// config.CreatePending writes it, at keys_made on the certificate route,
// holding planted values. config makes no entry beside a recorded name (a
// hand-off that stopped is the only thing that leaves one), so a recorded
// name's instance directory is moved aside while the entry is written, and
// back.
func m3b13cPending(t *testing.T, dir config.Dir, name string, kind config.PendingKind) m3b13cPlanted {
	t.Helper()
	draw := func(k devicekey.ObjectKind) string {
		t.Helper()
		id, err := devicekey.NewObjectID(k, rand.Reader)
		if err != nil {
			stepFailed(t, "devicekey.NewObjectID", err)
		}
		return id
	}
	pl := m3b13cPlanted{project: "proj-planted9", pool: draw(devicekey.PoolID), account: draw(devicekey.ServiceAccountID)}
	p := &config.Pending{Kind: kind, Name: name, Provider: "gke", Project: pl.project, Region: "europe-west4",
		CostLimit: config.CostLimit{Amount: 30, Currency: "USD", Period: "monthly"}, CreatedAt: time.Now().UTC().Truncate(time.Second),
		State: config.PendingKeysMade, Draw: config.PendingDraw{Pool: pl.pool, ReaderAccount: pl.account}, Route: config.RouteCertificate}
	inst := dir.InstancePath(name)
	aside := filepath.Join(t.TempDir(), "aside")
	_, err := os.Lstat(inst)
	recorded := err == nil
	if recorded {
		if err := os.Rename(inst, aside); err != nil {
			stepFailed(t, "os.Rename", err)
		}
	}
	if err := dir.CreatePending(name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	if recorded {
		if err := os.Rename(aside, inst); err != nil {
			stepFailed(t, "os.Rename", err)
		}
	}
	return pl
}

// m3b13cPendingYAML is name's pending.yaml in dir.
func m3b13cPendingYAML(dir config.Dir, name string) string {
	return filepath.Join(dir.PendingDir(), name, "pending.yaml")
}

// m3b13cUnparsable writes over name's pending.yaml a document that does not
// parse, holding pl's project.
func m3b13cUnparsable(t *testing.T, dir config.Dir, name string, pl m3b13cPlanted) {
	t.Helper()
	if err := os.WriteFile(m3b13cPendingYAML(dir, name), []byte("kind: [broken\nproject: "+pl.project+"\n"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
}

// m3b13cRouter runs one farcast command line through the router against
// dir, and fails t unless it answers within 10 seconds: a FIFO among fifos
// would hold an open, and each is released so the test can end.
func m3b13cRouter(t *testing.T, dir config.Dir, fifos []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	type answer struct {
		out, err string
		code     int
	}
	done := make(chan answer, 1)
	go func() {
		var out, errb bytes.Buffer
		c := run(context.Background(), append([]string{"farcast", "--config", dir.Path()}, args...), strings.NewReader(""), &out, &errb)
		done <- answer{out.String(), errb.String(), c}
	}()
	select {
	case a := <-done:
		return a.out, a.err, a.code
	case <-time.After(10 * time.Second):
		for _, p := range fifos {
			if w, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = w.Close()
			}
		}
		select {
		case <-done:
			t.Fatal("release opened a FIFO: it did not answer within 10 seconds")
		case <-time.After(5 * time.Second):
			t.Fatal("release is still blocked once the FIFOs were released")
		}
	}
	return "", "", 0
}

// m3b13cEnvelope is the router's JSON error envelope.
type m3b13cEnvelope struct {
	Error *struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
		Kind    string `json:"kind"`
	} `json:"error"`
}

// m3b13cRefused fails t unless a run through the router in mode exited 1
// with want, of kind, as that mode says it: the envelope on stdout under
// -o json, "farcast: " and want on stderr in human output, and nothing
// else in either stream.
func m3b13cRefused(t *testing.T, mode output.Mode, stdout, stderr string, code int, want, kind string) {
	t.Helper()
	if code != 1 {
		t.Errorf("exit %d; want 1", code)
	}
	if mode == output.ModeJSON {
		var env m3b13cEnvelope
		switch {
		case json.Unmarshal([]byte(stdout), &env) != nil || env.Error == nil:
			t.Fatalf("stdout holds no error envelope (%d bytes)", len(stdout))
		case env.Error.Message != want:
			t.Errorf("refused in other words:\n got %q\nwant %q", printable(env.Error.Message), printable(want))
		case env.Error.Kind != kind || env.Error.Code != 1:
			t.Errorf("refused with kind %s, code %d; want %s, 1", env.Error.Kind, env.Error.Code, kind)
		}
		if stderr != "" {
			t.Errorf("stderr holds %d bytes; want none", len(stderr))
		}
		return
	}
	if stdout != "" || stderr != "farcast: "+want+"\n" {
		t.Errorf("human output: stdout %d bytes, stderr\n got %q\nwant %q", len(stdout), printable(stderr), printable("farcast: "+want+"\n"))
	}
}

// T8 (C9; PLAN:799): release of a name with no instance directory says
// "no such instance" alone, kind not_found, when this machine holds no
// pending entry of the name, a name 'farcast install' would refuse, or a
// pending/ that is a symbolic link; and with one, the clause its kind gives
// in the router's words, resume and abandon by the command that owns them,
// install's as built and device add's "from M3b.16": a pending install, a
// pending device add, and, for an entry that cannot be read (a pending.yaml
// that does not parse, or a FIFO, answered within 10 seconds), that
// 'farcast instances' lists it. An instance directory with no record beside
// a pending install is refused in the load's words with the clause,
// not_found; a record that does not parse beside one gets no clause, and is
// record_unreadable.
// Through the router, in human and JSON output; the entry's planted project
// and drawn IDs, and the configuration directory's path, appear nowhere,
// and nothing is changed.
func TestReleaseNamesAPendingEntry(t *testing.T) {
	install := func(name string) string {
		return fmt.Sprintf("a pending install of it is on this machine: 'farcast install --name %s --coordinates <line>' resumes it "+
			"and 'farcast install --name %s --abandon' removes it", name, name)
	}
	deviceAdd := func(name string) string {
		return fmt.Sprintf("a pending device add of it is on this machine: 'farcast device add %s' resumes it "+
			"and 'farcast device add %s --abandon' removes it, from M3b.16", name, name)
	}
	const entry = "a pending entry of it is on this machine, which 'farcast instances' lists"
	// loadSaid is the load's own refusal of nope's record, as config words
	// it.
	loadSaid := func(t *testing.T, dir config.Dir) string {
		t.Helper()
		_, err := dir.LoadInstanceMetadata("nope")
		if err == nil {
			t.Fatal("nope's record loads")
		}
		return err.Error()
	}
	type setup func(t *testing.T, dir config.Dir) (planted []string, fifos []string)
	pending := func(kind config.PendingKind) setup {
		return func(t *testing.T, dir config.Dir) ([]string, []string) {
			return m3b13cPending(t, dir, "nope", kind).values(), nil
		}
	}
	for _, row := range []struct {
		name  string
		arg   string
		setup setup
		want  func(t *testing.T, dir config.Dir) string
		kind  string
	}{
		{"no entry", "nope", nil,
			func(*testing.T, config.Dir) string { return `no such instance "nope"` }, kindNotFound},
		{"a pending install", "nope", pending(config.PendingInstall),
			func(*testing.T, config.Dir) string { return `no such instance "nope"; ` + install("nope") }, kindNotFound},
		{"a pending device add", "nope", pending(config.PendingDeviceAdd),
			func(*testing.T, config.Dir) string { return `no such instance "nope"; ` + deviceAdd("nope") }, kindNotFound},
		{"a pending entry that does not parse", "nope", func(t *testing.T, dir config.Dir) ([]string, []string) {
			pl := m3b13cPending(t, dir, "nope", config.PendingInstall)
			m3b13cUnparsable(t, dir, "nope", pl)
			return pl.values(), nil
		}, func(*testing.T, config.Dir) string { return `no such instance "nope"; ` + entry }, kindNotFound},
		{"a FIFO in place of pending.yaml", "nope", func(t *testing.T, dir config.Dir) ([]string, []string) {
			pl := m3b13cPending(t, dir, "nope", config.PendingInstall)
			return pl.values(), fifoInPlaceOf(t, m3b13cPendingYAML(dir, "nope"))
		}, func(*testing.T, config.Dir) string { return `no such instance "nope"; ` + entry }, kindNotFound},
		// A directory in pending/ by the refused name, holding an install's
		// pending.yaml: config never looks at it.
		{"a name install would refuse", "nope-", func(t *testing.T, dir config.Dir) ([]string, []string) {
			pl := m3b13cPending(t, dir, "nope", config.PendingInstall)
			b, err := os.ReadFile(m3b13cPendingYAML(dir, "nope"))
			if err != nil {
				stepFailed(t, "os.ReadFile", err)
			}
			if err := os.Mkdir(filepath.Join(dir.PendingDir(), "nope-"), 0o700); err != nil {
				stepFailed(t, "os.Mkdir", err)
			}
			if err := os.WriteFile(m3b13cPendingYAML(dir, "nope-"), b, 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
			return pl.values(), nil
		}, func(*testing.T, config.Dir) string { return `no such instance "nope-"` }, kindNotFound},
		// pending/ a symbolic link to another directory's, which holds a
		// pending install of the name: config refuses the link, and release
		// says no more than with no entry.
		{"a pending directory that is a symbolic link", "nope", func(t *testing.T, dir config.Dir) ([]string, []string) {
			other := config.Dir(filepath.Join(t.TempDir(), "other"))
			pl := m3b13cPending(t, other, "nope", config.PendingInstall)
			if err := os.Symlink(other.PendingDir(), dir.PendingDir()); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			return pl.values(), nil
		}, func(*testing.T, config.Dir) string { return `no such instance "nope"` }, kindNotFound},
		{"an instance directory with no record beside a pending install", "nope", func(t *testing.T, dir config.Dir) ([]string, []string) {
			pl := m3b13cPending(t, dir, "nope", config.PendingInstall)
			if err := dir.CreateInstance("nope"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			return pl.values(), nil
		}, func(t *testing.T, dir config.Dir) string {
			return `load instance "nope": ` + loadSaid(t, dir) + `; ` + install("nope")
		}, kindNotFound},
		{"a record that does not parse beside a pending install", "nope", func(t *testing.T, dir config.Dir) ([]string, []string) {
			pl := m3b13cPending(t, dir, "nope", config.PendingInstall)
			if err := dir.CreateInstance("nope"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			if err := os.WriteFile(filepath.Join(dir.InstancePath("nope"), "metadata.yaml"), []byte("name: [broken\n"), 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
			return pl.values(), nil
		}, func(t *testing.T, dir config.Dir) string { return `load instance "nope": ` + loadSaid(t, dir) }, kindRecordUnreadable},
	} {
		for _, m := range m3b13bModes {
			t.Run(row.name+" "+m.name, func(t *testing.T) {
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.Ensure(); err != nil {
					stepFailed(t, "dir.Ensure", err)
				}
				var planted, fifos []string
				if row.setup != nil {
					planted, fifos = row.setup(t, dir)
				}
				want := row.want(t, dir)
				before := treeOf(t, dir.Path())
				args := []string{"release", row.arg}
				if m.mode == output.ModeJSON {
					args = append([]string{"-o", "json"}, args...)
				}
				stdout, stderr, code := m3b13cRouter(t, dir, fifos, args...)
				m3b13cRefused(t, m.mode, stdout, stderr, code, want, row.kind)
				for i, v := range append(planted, dir.Path()) {
					if strings.Contains(stdout+stderr, v) {
						t.Errorf("the output names planted value %d of %d", i, len(planted)+1)
					}
				}
				sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b13cTree is treeOf root, or nothing where root is not there.
func m3b13cTree(t *testing.T, root string) map[string]string {
	t.Helper()
	if _, err := os.Lstat(root); err != nil {
		return map[string]string{}
	}
	return treeOf(t, root)
}

// m3b13cKeysPending moves atlas's identity directory into its pending
// entry, where a hand-off that stopped before its keys moved leaves them.
func m3b13cKeysPending(t *testing.T, dir config.Dir) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir.InstancePath("atlas"), "identity"), filepath.Join(dir.PendingDir(), "atlas", "identity")); err != nil {
		stepFailed(t, "os.Rename", err)
	}
}

// m3b13cMovesTheEntry does what release said of a pending install that did not
// hand off to the record, and the instance is released: the entry moved away,
// and the keys, where release misses them, taken from it.
func m3b13cMovesTheEntry(t *testing.T, r *m3b13bRig, s *fakeStorage, yes bool) {
	t.Helper()
	away := filepath.Join(t.TempDir(), "kept")
	if err := os.Rename(filepath.Join(r.dir.PendingDir(), "atlas"), away); err != nil {
		stepFailed(t, "os.Rename", err)
	}
	release := func() error { return r.release(r.run(output.ModeHuman, "atlas\n"), yes, true) }
	err := release()
	if _, statErr := os.Lstat(filepath.Join(away, "identity")); statErr == nil {
		if kindOf(classified(err)) != kindCredentialMissing {
			t.Fatalf("release without the instance's keys said %s", m3b9dSaid(err))
		}
		if err := os.Rename(filepath.Join(away, "identity"), filepath.Join(r.dir.InstancePath("atlas"), "identity")); err != nil {
			stepFailed(t, "os.Rename", err)
		}
		err = release()
	}
	if err != nil || r.fp.deleteCalls != 1 || s.deletes != 1 {
		t.Errorf("release then said %s, and deleted the cluster %d times and the bucket %d times", m3b9dSaid(err), r.fp.deleteCalls, s.deletes)
	}
}

// T9 (G4): on a record whose writer and reader are on the certificate
// route, with a bucket, three records beside an install's unfinished
// hand-off are refused in their own words, the cluster's clause included,
// kind install_state, before the identity seam, planck or a storage source is
// called, under --yes and in a terminal that would consent, never asked,
// with nothing printed and the tree as it was: a pending install whose keys
// are still in its entry, one whose keys moved, and an entry that cannot be
// read beside a record at provisioning. Five are not refused by G4: a
// pending device add beside a record at running, whose keys did not move,
// meets the writer's stat (step 7) and its refusal; an entry that cannot be
// read, or that holds no pending.yaml, beside a record at running, which is no
// hand-off's and is not finished, a pending/ that is a symbolic link (to a
// pending install's) beside a record at provisioning, and no entry, each
// release under --yes, printing the block, and leave the pending state as
// it was.
func TestReleaseRefusesAnInstallsUnfinishedHandOff(t *testing.T) {
	const handOffInstall = `instance "atlas"'s record has a pending install beside it that did not hand off to it, which no run of farcast leaves; ` +
		`release deleted nothing, and cluster "farcast-atlas", if an install created it, was not deleted and may be running and billing: ` +
		`move pending/atlas/ out of farcast's configuration directory and keep it, and 'farcast release atlas' then releases the instance; ` +
		`if release then misses the instance's keys, they are that entry's identity/ or credentials.yaml, which belong in instances/atlas/`
	const handOffUnreadable = `instance "atlas"'s record has a pending entry beside it, which 'farcast instances' lists, so its install's hand-off ` +
		`did not finish; release deleted nothing, and cluster "farcast-atlas", if an install created it, was not deleted: ` +
		`restore the entry's pending.yaml, and 'farcast release atlas' then releases it`
	const writerStat = `instance "atlas"'s writer on the certificate route was not opened at `
	provisioning := func(r *m3b13bRig) {
		r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceProvisioning })
	}
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, r *m3b13bRig)
		// refusal is G4's words; "" where G4 refuses nothing.
		refusal string
		// step7 is a refusal at the writer's stat, after G4.
		step7 bool
	}{
		{"a pending install whose keys are still pending", func(t *testing.T, r *m3b13bRig) {
			m3b13cPending(t, r.dir, "atlas", config.PendingInstall)
			m3b13cKeysPending(t, r.dir)
		}, handOffInstall, false},
		{"a pending install whose keys moved", func(t *testing.T, r *m3b13bRig) {
			m3b13cPending(t, r.dir, "atlas", config.PendingInstall)
		}, handOffInstall, false},
		{"an unreadable entry beside a record at provisioning", func(t *testing.T, r *m3b13bRig) {
			provisioning(r)
			m3b13cUnparsable(t, r.dir, "atlas", m3b13cPending(t, r.dir, "atlas", config.PendingInstall))
		}, handOffUnreadable, false},
		{"a pending device add whose keys did not move", func(t *testing.T, r *m3b13bRig) {
			m3b13cPending(t, r.dir, "atlas", config.PendingDeviceAdd)
			m3b13cKeysPending(t, r.dir)
		}, "", true},
		{"an unreadable entry beside a record at running", func(t *testing.T, r *m3b13bRig) {
			m3b13cUnparsable(t, r.dir, "atlas", m3b13cPending(t, r.dir, "atlas", config.PendingInstall))
		}, "", false},
		{"an entry with no pending.yaml beside a record at running", func(t *testing.T, r *m3b13bRig) {
			emptyPendingEntry(t, r.dir, "atlas")
		}, "", false},
		{"a pending directory that is a symbolic link beside a record at provisioning", func(t *testing.T, r *m3b13bRig) {
			provisioning(r)
			other := config.Dir(filepath.Join(t.TempDir(), "other"))
			m3b13cPending(t, other, "atlas", config.PendingInstall)
			if err := os.Symlink(other.PendingDir(), r.dir.PendingDir()); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
		}, "", false},
		{"no entry", func(*testing.T, *m3b13bRig) {}, "", false},
	} {
		consents := []string{"--yes"}
		if row.refusal != "" {
			consents = append(consents, "a terminal that would consent")
		}
		for _, consent := range consents {
			t.Run(row.name+" "+consent, func(t *testing.T) {
				yes := consent == "--yes"
				setInteractive(t, !yes)
				r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
				s := giveStorage(t, r.dir, "atlas", 10)
				s.journal = r.journal
				tokens := recordStorageTokens(t)
				row.setup(t, r)
				meta := r.record()
				want := m3b13bWant(t, meta)
				pendingBefore := m3b13cTree(t, r.dir.PendingDir())
				before := treeOf(t, r.dir.Path())
				run := r.run(output.ModeHuman, "atlas\n")
				err := r.release(run, yes, true)
				switch {
				case row.refusal != "":
					if err == nil || err.Error() != row.refusal {
						t.Fatalf("release said %s\nwant %q", m3b9dSaid(err), row.refusal)
					}
					if k := kindOf(classified(err)); k != kindInstallState {
						t.Errorf("kind %s; want %s", k, kindInstallState)
					}
					if n := len(r.log.Calls()); n != 0 {
						t.Errorf("the identity seam was called %d times", n)
					}
					if steps := m3b10bSteps(r.journal); len(steps) != 0 {
						t.Errorf("release made %q; want nothing", steps)
					}
					if n := len(tokens.Resolutions()); n != 0 {
						t.Errorf("release resolved %d storage sources", n)
					}
					if run.asked || run.out.String() != "" || run.errb.String() != "" {
						t.Errorf("release asked %t, and printed %d bytes on stdout and %d on stderr", run.asked, len(run.out.String()), run.errb.Len())
					}
					sameTree(t, "a refused release", before, treeOf(t, r.dir.Path()))
					if row.refusal == handOffInstall {
						m3b13cMovesTheEntry(t, r, s, yes)
					}
				case row.step7:
					if err == nil || !strings.HasPrefix(err.Error(), writerStat) || kindOf(classified(err)) != kindCredentialMissing {
						t.Fatalf("release said %s; want the writer's stat's refusal, credential_missing", m3b9dSaid(err))
					}
					if slices.IndexFunc(r.log.Calls(), func(c identityCall) bool { return c.Purpose == purposeState }) < 0 {
						t.Error("the writer's stat was not made")
					}
					if steps := m3b10bSteps(r.journal); len(steps) != 0 {
						t.Errorf("release made %q; want nothing", steps)
					}
					sameTree(t, "a release refused at the writer's stat", before, treeOf(t, r.dir.Path()))
				default:
					if err != nil {
						t.Fatalf("release: %s", m3b9dSaid(err))
					}
					if r.fp.deleteCalls != 1 || s.deletes != 1 {
						t.Errorf("release deleted the cluster %d times and the bucket %d times; want once each", r.fp.deleteCalls, s.deletes)
					}
					m3b13bPrinted(t, "the result", output.ModeHuman, run.out.String(), want)
					if exists, _ := r.dir.InstanceExists("atlas"); exists {
						t.Error("the instance's directory is still there")
					}
					sameTree(t, "release's pending state", pendingBefore, m3b13cTree(t, r.dir.PendingDir()))
				}
			})
		}
	}
}
