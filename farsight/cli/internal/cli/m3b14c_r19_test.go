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

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// R19 (ADR 0024 M3b.14, builder C: T-C8, T-C9, T-C13, T-C15): no key is
// made, and no setup shown, for a recorded or pending name; nothing
// billable is made before the record holds the identity, the number and
// the keys; no ID is said outside the setup; and the writer's keys open
// only after the cost question's consent.

// T-C8, TestInstallMakesNoKeyForARecordedOrPendingName (R19): on a
// recorded name, a record beside a pending entry and beside an entry with
// no pending.yaml, a pending install, a pending device add, an entry whose
// pending.yaml does not parse, an entry with nothing in it, and an instance
// directory with no record, install with no mode flag (at a terminal in
// human output, and in JSON) and with --setup-only (but on a pending
// install, which --setup-only shows again, H4) makes no key, prints
// nothing on stdout, and leaves pending/ and instances/ as they were. Each
// refusal has its kind, and --check, which decides the name's state by the
// same function, gives it as an answer, naming no other value of the entry.
func TestInstallMakesNoKeyForARecordedOrPendingName(t *testing.T) {
	type name struct {
		name string
		make func(t *testing.T, dir config.Dir, prov string)
		// want is the refusal of a run past step 0d: its whole text, or
		// with a trailing "…" its beginning; kind is that refusal's, and
		// state what --check says of the name.
		want  string
		kind  string
		state installState
	}
	record := func(t *testing.T, dir config.Dir) {
		t.Helper()
		if err := dir.CreateInstance("atlas"); err != nil {
			stepFailed(t, "dir.CreateInstance", err)
		}
		if err := dir.SaveInstanceMetadata("atlas", withFallbackRoutes(&config.InstanceMetadata{Name: "atlas", Provider: "gke",
			Project: m3b14cProject, Region: "us-central1", Cluster: "farcast-atlas", Status: config.InstanceRunning})); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
	}
	entry := func(t *testing.T, dir config.Dir, yaml string) {
		t.Helper()
		e := filepath.Join(dir.PendingDir(), "atlas")
		if err := os.MkdirAll(e, 0o700); err != nil {
			stepFailed(t, "os.MkdirAll", err)
		}
		if err := os.Chmod(dir.PendingDir(), 0o700); err != nil {
			stepFailed(t, "os.Chmod", err)
		}
		if yaml != "" {
			if err := os.WriteFile(filepath.Join(e, "pending.yaml"), []byte(yaml), 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
		}
	}
	names := []name{
		{"a recorded name", func(t *testing.T, dir config.Dir, _ string) { record(t, dir) },
			fmt.Sprintf(msgInstallRecorded, "atlas", "atlas"), kindNameTaken, stateRecorded},
		{"a record and an entry", func(t *testing.T, dir config.Dir, prov string) {
			m3b14cStoppedHandOff(t, dir, prov, nil)
		}, fmt.Sprintf(msgInstallHandOffUnfinished, "atlas", "atlas"), kindInstallState, stateHandOffUnfinished},
		{"a record and an entry with no pending.yaml", func(t *testing.T, dir config.Dir, _ string) {
			record(t, dir)
			entry(t, dir, "")
		}, fmt.Sprintf(msgInstallHandOffUnfinished, "atlas", "atlas"), kindInstallState, stateHandOffUnfinished},
		{"a pending install", func(t *testing.T, dir config.Dir, prov string) {
			m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, nil)
		}, fmt.Sprintf(msgInstallPending, "atlas", "atlas", "atlas", "atlas"), kindInstallPending, statePending},
		{"a pending device add", func(t *testing.T, dir config.Dir, prov string) {
			e := m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, nil)
			e.p.Kind = config.PendingDeviceAdd
			if err := dir.SavePending("atlas", e.p); err != nil {
				stepFailed(t, "dir.SavePending", err)
			}
		}, fmt.Sprintf(msgInstallPendingDeviceAdd, "atlas", "atlas"), kindNameTaken, stateDeviceAdd},
		{"an unreadable entry", func(t *testing.T, dir config.Dir, _ string) { entry(t, dir, "kind: [not yaml\n") },
			`instance "atlas" has a pending entry on this machine whose pending.yaml cannot be read (pending/atlas/pending.yaml could not be parsed…`,
			kindRecordUnreadable, statePendingUnreadable},
		{"a record and an unreadable entry", func(t *testing.T, dir config.Dir, _ string) {
			record(t, dir)
			entry(t, dir, "kind: [not yaml\n")
		}, `instance "atlas" has a pending entry on this machine whose pending.yaml cannot be read (pending/atlas/pending.yaml could not be parsed…`,
			kindRecordUnreadable, statePendingUnreadable},
		{"an empty entry", func(t *testing.T, dir config.Dir, _ string) { entry(t, dir, "") },
			fmt.Sprintf(msgInstallPendingEmpty, "atlas", "atlas"), kindPendingUnrecorded, stateNoPendingYaml},
		{"a directory with no record", func(t *testing.T, dir config.Dir, _ string) {
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
		}, fmt.Sprintf(msgInstallRecorded, "atlas", "atlas"), kindNameTaken, stateRecorded},
	}
	for _, n := range names {
		for _, run := range []struct {
			name        string
			mode        output.Mode
			interactive bool
			setupOnly   bool
		}{
			{"no flag at a terminal", output.ModeHuman, true, false},
			{"no flag in json", output.ModeJSON, false, false},
			{"setup-only", output.ModeHuman, false, true},
			{"setup-only in json", output.ModeJSON, false, true},
		} {
			if n.name == "a pending install" && run.setupOnly {
				continue
			}
			t.Run(n.name+" "+run.name, func(t *testing.T) {
				setInteractive(t, run.interactive)
				made := countEnrols(t)
				fp := &fakeProvider{}
				prov := registerFake(t, fp)
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.Ensure(); err != nil {
					stepFailed(t, "dir.Ensure", err)
				}
				n.make(t, dir, prov)
				before := treeOf(t, dir.Path())
				env, out, _ := installEnvAt(dir, run.mode, nil)
				cmd := &installCommand{name: "atlas", setupOnly: run.setupOnly}
				err := cmd.Run(t.Context(), env, nil)
				want := n.want
				if run.mode == output.ModeJSON && !run.setupOnly {
					want = msgInstallNeedsTerminal
				}
				said := m3b9dSaid(err)
				if prefix, ok := strings.CutSuffix(want, "…"); ok && (err == nil || !strings.HasPrefix(err.Error(), prefix)) ||
					!ok && (err == nil || err.Error() != want) {
					t.Errorf("install: %s; want %q", said, want)
				}
				if want != msgInstallNeedsTerminal && kindOf(classified(err)) != n.kind {
					t.Errorf("refused with kind %s; want %s", kindOf(classified(err)), n.kind)
				}
				if made() != 0 || out.Len() != 0 || fp.created != nil {
					t.Errorf("made %d keys, printed %d bytes on stdout, created %t; want nothing", made(), out.Len(), fp.created != nil)
				}
				sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
			})
		}
		t.Run(n.name+" check", func(t *testing.T) {
			made := countEnrols(t)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			if err := dir.Ensure(); err != nil {
				stepFailed(t, "dir.Ensure", err)
			}
			n.make(t, dir, registerFake(t, &fakeProvider{}))
			before := treeOf(t, dir.Path())
			v := checkOf(t, dir, installCommand{name: "atlas"}).Check.Name
			if v == nil || v.Verdict != verdictOK || v.State != n.state {
				t.Fatalf("the check says %+v; want ok, %s", v, n.state)
			}
			if pending := v.Pending != nil; pending != (n.state == statePending) ||
				pending && *v.Pending != (namePending{State: config.PendingSetupShown, Route: config.RouteCertificate}) {
				t.Errorf("the check says of its pending install %+v", v.Pending)
			}
			if made() != 0 {
				t.Errorf("made %d keys; want none", made())
			}
			sameTree(t, "a check", before, treeOf(t, dir.Path()))
		})
	}
}

// T-C9, TestInstallRecordsBeforeItCreates (R19): when the provider is asked
// for the cluster, the record on disk holds the pending install's identity
// (its IDs, the number, the node account and the routes), the keys are in
// the instance, and no pending entry is left: on a fresh install; on a
// stopped hand-off (a record and its entry, identity/ still in the entry)
// resumed with --coordinates, whose entry is gone, ResumeAdoption having
// run, by the time the cost question is read; on a record beside an entry
// with no pending.yaml (the hand-off's last step stopped), finished the
// same way; and on an empty instance directory beside a verified entry
// (the hand-off stopped after its first step). A stopped hand-off whose
// answer is refused is refused before ResumeAdoption, the keys still in the
// entry. And H5's two interleavings: an abandon that finished while the
// cost question waited makes the hand-off refuse, the entry gone; one that
// stopped after its erase makes it refuse at the certificate role with no
// keys. In both, no cluster is made.
func TestInstallRecordsBeforeItCreates(t *testing.T) {
	type window struct {
		name string
		// make makes the window, and returns the command and its stdin.
		make func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers)
		// atQuestion runs when the cost question's answer is first read.
		atQuestion func(t *testing.T, dir config.Dir)
		refused    string // the refusal, "" for an install
	}
	stopped := func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) m3b14cEntry {
		t.Helper()
		e, _ := m3b14cStoppedHandOff(t, dir, prov, fed)
		return e
	}
	yes := func() *m3b10cAnswers { return newM3b10cAnswers("y\n") }
	windows := []window{
		{name: "a stopped hand-off", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			stopped(t, dir, prov, fed)
			return &installCommand{name: "atlas", coordinates: testProjectNumber}, yes()
		}, atQuestion: func(t *testing.T, dir config.Dir) { pendingGone(t, dir, "atlas") }},
		{name: "a record beside an entry with no pending.yaml", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			stopped(t, dir, prov, fed)
			entry := filepath.Join(dir.PendingDir(), "atlas")
			if err := os.Rename(filepath.Join(entry, "identity"), filepath.Join(dir.InstancePath("atlas"), "identity")); err != nil {
				stepFailed(t, "os.Rename", err)
			}
			if err := os.Remove(filepath.Join(entry, "pending.yaml")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
			return &installCommand{name: "atlas", coordinates: testProjectNumber}, yes()
		}, atQuestion: func(t *testing.T, dir config.Dir) { pendingGone(t, dir, "atlas") }},
		{name: "an empty instance directory beside a verified entry", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			return &installCommand{name: "atlas", coordinates: testProjectNumber}, yes()
		}},
		{name: "a stopped hand-off with a refused answer", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			stopped(t, dir, prov, fed)
			return &installCommand{name: "atlas", coordinates: "111111111111"}, yes()
		}, refused: fmt.Sprintf(msgAnswerRefused, "atlas", errNumberNotVerified)},
		{name: "an abandon that finished at the question", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
			return &installCommand{name: "atlas", coordinates: testProjectNumber}, yes()
		}, atQuestion: func(t *testing.T, dir config.Dir) {
			env, _, _ := installEnvAt(dir, output.ModeJSON, nil)
			if err := runAbandon(context.Background(), env, "atlas", consentYes, ""); err != nil {
				t.Errorf("the abandon: %s", m3b9dSaid(err))
			}
		}, refused: `instance "atlas"'s hand-off to its record stopped (instance "atlas": no pending install or device add by that name on this machine); ` +
			"nothing was created: 'farcast install --name atlas --plan' says what is left to do and how to finish it"},
		{name: "an abandon that stopped after its erase", make: func(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (*installCommand, *m3b10cAnswers) {
			pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
			return &installCommand{name: "atlas", coordinates: testProjectNumber}, yes()
		}, atQuestion: func(t *testing.T, dir config.Dir) {
			if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas", "identity")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, refused: `instance "atlas"'s hand-off to its record stopped (adopt instance "atlas"'s pending entry: its writer role is on the certificate route, ` +
			"and the entry holds no identity/ with its keys); nothing was created: 'farcast install --name atlas --plan' says what is left to do and how to finish it"},
	}
	check := func(t *testing.T, f *verifyAtCreate, e func() m3b14cEntry) {
		t.Helper()
		if f.err != nil || f.atCreate == nil {
			t.Fatalf("no record as the cluster was created: %s", m3b9dSaid(f.err))
		}
		id := f.atCreate.Identity
		want := e()
		if id == nil || id.ProjectNumber != testProjectNumber || id.Pool != want.p.Draw.Pool || id.NodeAccount != want.p.Draw.NodeAccount ||
			id.ReaderAccount != want.p.Draw.ReaderAccount || id.WriterAccount != want.p.Draw.WriterAccount ||
			!slices.Equal(rolesOf(id), []string{"reader=certificate", "writer=certificate"}) {
			t.Error("the record as the cluster was created does not hold the pending install's identity")
		}
		if !f.identityHere || f.pendingHere {
			t.Errorf("as the cluster was created the keys were in the instance %t and a pending entry left %t", f.identityHere, f.pendingHere)
		}
	}
	t.Run("a fresh install", func(t *testing.T) {
		setInteractive(t, true)
		endSettle(t)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		f := &verifyAtCreate{fakeProvider: &fakeProvider{}, dir: dir, name: "atlas"}
		prov := registerProvider(t, f)
		run := m3b14cAtTerminal(t, dir, &installCommand{name: "atlas", provider: prov, project: m3b14cProject, region: "us-central1", costLimit: 50})
		run.waitStderr(t, msgLinePrompt+": ")
		p := m3b14cPasteFromStore(t, fed, dir, "atlas")
		run.answer(t, m3b14cLine(t, p, testProjectNumber))
		run.waitStderr(t, "Proceed with installation? [y/N]: ")
		run.answer(t, "y")
		if err := run.end(t); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		check(t, f, func() m3b14cEntry { return m3b14cEntry{p: p} })
	})
	for _, w := range windows {
		t.Run(w.name, func(t *testing.T) {
			setInteractive(t, true)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			f := &verifyAtCreate{fakeProvider: &fakeProvider{}, dir: dir, name: "atlas"}
			prov := registerProvider(t, f)
			cmd, answers := w.make(t, dir, prov, fed)
			p, _ := dir.LoadPending("atlas")
			env, _, errb := installEnvAt(dir, output.ModeHuman, nil)
			env.In = answers
			answers.at = func() {
				if w.atQuestion != nil {
					w.atQuestion(t, dir)
				}
			}
			err := cmd.Run(t.Context(), env, nil)
			if w.refused != "" {
				if err == nil || err.Error() != w.refused {
					t.Errorf("%s; want %q", m3b9dSaid(err), w.refused)
				}
				if f.created != nil {
					t.Error("a cluster was created")
				}
				return
			}
			if err != nil {
				t.Fatalf("install: %s\n%s", m3b9dSaid(err), printable(errb.String()))
			}
			check(t, f, func() m3b14cEntry {
				if p == nil {
					meta, _ := dir.LoadInstanceMetadata("atlas")
					return m3b14cEntry{p: &config.Pending{ProjectNumber: meta.Identity.ProjectNumber, Draw: config.PendingDraw{
						Pool: meta.Identity.Pool, ReaderAccount: meta.Identity.ReaderAccount, WriterAccount: meta.Identity.WriterAccount,
						NodeAccount: meta.Identity.NodeAccount}}}
				}
				return m3b14cEntry{p: p}
			})
		})
	}
	t.Run("a refused answer leaves the keys in the entry", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		useCertificateSeams(t, kubetest.NewFederation(t))
		m3b14cStoppedHandOff(t, dir, "gke", nil)
		before := treeOf(t, dir.Path())
		env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
		_ = (&installCommand{name: "atlas", coordinates: "111111111111", assumeYes: true}).Run(t.Context(), env, nil)
		sameTree(t, "a refused hand-off resume", before, treeOf(t, dir.Path()))
	})
}

// T-C15, TestInstallWriterOpensOnlyAfterConsent, read from the logged
// identity opener: on a resume at verified, nothing of the instance's store
// is opened before the cost question's answer, the hand-off included; a yes
// opens the writer for a write with the answer's consent, after it, and a
// "no" opens nothing; --yes opens it with --yes's. On a stopped hand-off's
// resume, ResumeAdoption opens nothing before the question either.
func TestInstallWriterOpensOnlyAfterConsent(t *testing.T) {
	for _, row := range []struct {
		name     string
		answer   string
		yes      bool
		handOff  bool
		finish   bool // a create that did not finish
		consent  devicekey.ConsentKind
		opensAny bool
	}{
		{name: "a yes", answer: "y\n", consent: devicekey.ConsentAnswered, opensAny: true},
		{name: "a no", answer: "n\n"},
		{name: "under yes", yes: true, consent: devicekey.ConsentYes, opensAny: true},
		{name: "a stopped hand-off's yes", answer: "y\n", handOff: true, consent: devicekey.ConsentAnswered, opensAny: true},
		{name: "an unfinished create's yes", answer: "y\n", handOff: true, finish: true, consent: devicekey.ConsentAnswered, opensAny: true},
		{name: "an unfinished create's no", answer: "n\n", handOff: true, finish: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, !row.yes)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			fed := kubetest.NewFederation(t)
			log := useCertificateSeams(t, fed)
			fp := &fakeProvider{}
			prov := registerProvider(t, fp)
			if row.handOff {
				m3b14cStoppedHandOff(t, dir, prov, fed)
			} else {
				pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
			}
			if row.finish {
				if err := dir.ResumeAdoption("atlas"); err != nil {
					stepFailed(t, "dir.ResumeAdoption", err)
				}
			}
			answers := newM3b10cAnswers(row.answer)
			var atAnswer []identityCall
			// opened leaves out the look a create gone on with takes at the
			// writer's keys before its question, which opens none.
			opened := func() []identityCall {
				return slices.DeleteFunc(log.Calls(), func(c identityCall) bool { return row.finish && c.Purpose == purposeState })
			}
			answers.at = func() { atAnswer = opened() }
			env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
			env.In = answers
			if err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: row.yes}).Run(t.Context(), env, nil); err != nil {
				t.Fatalf("install: %s", m3b9dSaid(err))
			}
			if len(atAnswer) != 0 {
				t.Errorf("%d calls opened the instance's store before the answer: %+v", len(atAnswer), atAnswer)
			}
			calls := opened()
			if !row.opensAny {
				if len(calls) != 0 || fp.created != nil {
					t.Errorf("a no opened the store %d times and created %t", len(calls), fp.created != nil)
				}
				return
			}
			writes := m3b13bLogOps(log, "OpenForWrite")
			if len(writes) != 1 || writes[0].Consent != row.consent || writes[0].Purpose != purposeWrite {
				t.Errorf("the writer was opened %d times, with %+v; want once, for a write, with consent %v", len(writes), writes, row.consent)
			}
			for _, c := range calls {
				if c.Role != kube.Writer || c.Purpose != purposeWrite {
					t.Errorf("the store was opened for %s and %s; want the writer's write alone", c.Role, c.Purpose)
				}
			}
		})
	}
}

// T-C13, TestInstallNamesNoIDOutsideTheSetup: through the router with -v,
// on a fresh install, a resume, a verification that fails, a Validate that
// fails and a create that fails, stderr and every error name none of the
// project's number, the pool, the providers, the account IDs and emails,
// the role IDs, the absolute config directory and the federation fake's
// tokens; and stdout names them only inside the setup document.
func TestInstallNamesNoIDOutsideTheSetup(t *testing.T) {
	type outcome struct {
		stdout, stderr string
		code           int
	}
	routerAt := func(t *testing.T, dir config.Dir, in io.Reader, args ...string) outcome {
		t.Helper()
		var out, errb m3b13bOut
		code := run(context.Background(), append([]string{"farcast", "--config", string(dir), "-v"}, args...), in, &out, &errb)
		return outcome{out.String(), errb.String(), code}
	}
	secrets := func(dir config.Dir, e m3b14cEntry) []string {
		return append(m3b14cValues(e), dir.Path(), "kubetest-")
	}
	t.Run("a fresh install", func(t *testing.T) {
		setInteractive(t, true)
		endSettle(t)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		prov := registerFake(t, &fakeProvider{})
		pr, pw := io.Pipe()
		done := make(chan outcome, 1)
		var out, errb m3b13bOut
		go func() {
			code := run(context.Background(), []string{"farcast", "--config", string(dir), "-v", "install", "--name", "atlas",
				"--provider", prov, "--project", m3b14cProject, "--region", "us-central1", "--cost-limit", "50"}, pr, &out, &errb)
			_ = pr.Close()
			done <- outcome{out.String(), errb.String(), code}
		}()
		term := &m3b14cTerminal{in: pw, out: &out, err: &errb, done: make(chan error, 1)}
		term.waitStderr(t, msgLinePrompt+": ")
		p := m3b14cPasteFromStore(t, fed, dir, "atlas")
		e := entryOf(t, p)
		doc := out.String()
		term.answer(t, m3b14cLine(t, p, testProjectNumber))
		term.waitStderr(t, "Proceed with installation? [y/N]: ")
		term.answer(t, "y")
		res := <-done
		if res.code != 0 {
			t.Fatalf("install exited %d", res.code)
		}
		quotesNoneOf(t, "stderr", res.stderr, secrets(dir, e))
		rest := strings.Replace(res.stdout, doc, "", 1)
		quotesNoneOf(t, "stdout beside the setup", strings.ReplaceAll(rest, dir.Path(), ""), m3b14cValues(e))
		if !strings.HasPrefix(res.stdout, doc) {
			t.Error("stdout does not begin with the setup document")
		}
	})
	for _, row := range []struct {
		name  string
		fp    *fakeProvider
		paste bool
		code  int
	}{
		{"a resume", &fakeProvider{}, true, 0},
		{"a verification that fails", &fakeProvider{}, false, 1},
		{"a Validate that fails", &fakeProvider{validateErr: fmt.Errorf("permission denied")}, true, 1},
		{"a create that fails", &fakeProvider{createErr: fmt.Errorf("quota exceeded")}, true, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			endSettle(t)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			prov := registerFake(t, row.fp)
			var f *kubetest.Federation
			if row.paste {
				f = fed
			}
			e := m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, f)
			res := routerAt(t, dir, bytes.NewReader(nil), "install", "--name", "atlas", "--coordinates", m3b14cLine(t, e.p, testProjectNumber), "--yes")
			if res.code != row.code {
				t.Errorf("install exited %d; want %d:\n%s", res.code, row.code, printable(res.stderr))
			}
			quotesNoneOf(t, "stderr", res.stderr, secrets(dir, e))
			quotesNoneOf(t, "stdout", strings.ReplaceAll(res.stdout, dir.Path(), ""), m3b14cValues(e))
		})
	}
}
