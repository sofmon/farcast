//go:build unix

package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/planck"
)

// One farcast at a time works on one instance (runlock.go): which runs hold
// its lock, from when to when, what a second one is told, and what the
// listing says meanwhile. config's runlock_test.go is of the lock itself.

// atWork is one way of a run that writes to Google for atlas, or erases this
// machine's keys for it.
type atWork struct {
	name  string
	ready func(t *testing.T, r *planRig)
	// args are the command's own, made after any plan.
	args func(t *testing.T, r *planRig) []string
	// answers is what a person at a terminal types, "" for a run with no
	// terminal.
	answers string
	// begins is a run that begins an install, whose answer is the setup's line.
	begins bool
	// piped is a run with no terminal whose answer is the line on stdin.
	piped bool
}

// waits reports whether the run waits for a human's answer.
func (w atWork) waits() bool { return w.answers != "" || w.begins }

func words(args ...string) func(*testing.T, *planRig) []string {
	return func(*testing.T, *planRig) []string { return args }
}

// planned is args with --confirm and the digest that they have with --plan.
func planned(args ...string) func(*testing.T, *planRig) []string {
	return func(t *testing.T, r *planRig) []string {
		t.Helper()
		stdout, stderr, code := routerInstall(t, r.dir, nil, append(append([]string{"-o", "json"}, args...), "--plan")...)
		if code != 0 {
			t.Fatalf("%q --plan exited %d:\n%s", args, code, printable(stdout+stderr))
		}
		return append(slices.Clone(args), "--confirm", printedDocument(t, []byte(stdout)).Digest)
	}
}

var runsAtWork = func() []atWork {
	install, line := []string{"install", "--name", "atlas"}, []string{"--coordinates", testProjectNumber}
	with := func(more ...string) []string { return append(slices.Clone(install), more...) }
	verified, verifiedKey := verifiedAtlas(config.RouteCertificate), verifiedAtlas(config.RouteGoogleMadeKey)
	stoppedKey := func(t *testing.T, r *planRig) {
		t.Helper()
		verifiedKey(t, r)
		r.stopKey(t)
	}
	unfinishedKey := func(t *testing.T, r *planRig) { t.Helper(); r.unfinishedKey(t, config.InstanceError) }
	runs := []atWork{
		{name: "a new install, --yes", ready: func(*testing.T, *planRig) {}, args: func(_ *testing.T, r *planRig) []string {
			return with("--provider", r.prov, "--project", m3b14cProject, "--region", "us-central1", "--cost-limit", "500", "--yes")
		}, begins: true},
		{name: "a verified setup, --confirm", ready: verified, args: planned(install...)},
		{name: "a verified setup, --yes", ready: verified, args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a verified setup, a terminal's yes", ready: verified, args: words(install...), answers: "y\n"},
		{name: "a verified setup with a Google-made key, --yes", ready: verifiedKey, args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a verified setup with a Google-made key, a terminal's yes", ready: verifiedKey, args: words(with(line...)...), answers: "y\n"},
		{name: "a stopped hand-off, --confirm", ready: handOffAtlas("recorded"), args: planned(install...)},
		{name: "a stopped hand-off, --yes", ready: handOffAtlas("recorded"), args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a stopped hand-off, a terminal's yes", ready: handOffAtlas("moved"), args: words(install...), answers: "y\n"},
		{name: "a stopped hand-off with a Google-made key, --yes", ready: stoppedKey, args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a stopped hand-off with a Google-made key, a terminal's yes", ready: stoppedKey, args: words(with(line...)...), answers: "y\n"},
		{name: "a create that failed, --confirm", ready: unfinishedAtlas(config.InstanceError), args: planned(install...)},
		{name: "a create that failed, --yes", ready: unfinishedAtlas(config.InstanceError), args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a create that failed, a terminal's yes", ready: unfinishedAtlas(config.InstanceError), args: words(install...), answers: "y\n"},
		{name: "a create that failed with a Google-made key, --yes", ready: unfinishedKey, args: words(with(append(slices.Clone(line), "--yes")...)...)},
		{name: "a create that failed with a Google-made key, a terminal's yes", ready: unfinishedKey, args: words(with(line...)...), answers: "y\n"},
		{name: "a verified setup, --yes and its line on stdin", ready: verified, args: words(with("--coordinates", "-", "--yes")...), answers: testProjectNumber + "\n", piped: true},
		{name: "a verified setup with a Google-made key, --yes and its line on stdin", ready: verifiedKey, args: words(with("--coordinates", "-", "--yes")...), answers: testProjectNumber + "\n", piped: true},
		{name: "a stopped hand-off, --yes and its line on stdin", ready: handOffAtlas("recorded"), args: words(with("--coordinates", "-", "--yes")...), answers: testProjectNumber + "\n", piped: true},
		{name: "a create that failed, --yes and its line on stdin", ready: unfinishedAtlas(config.InstanceError), args: words(with("--coordinates", "-", "--yes")...), answers: testProjectNumber + "\n", piped: true},
		{name: "an abandon, --confirm", ready: verified, args: planned(with("--abandon")...)},
		{name: "an abandon, --yes", ready: verified, args: words(with("--abandon", "--yes")...)},
		{name: "an abandon, a terminal's yes", ready: verified, args: words(with("--abandon")...), answers: "y\n"},
	}
	for name, ready := range map[string]func(t *testing.T, r *planRig){
		"an instance": unfinishedAtlas(config.InstanceError), "a stopped hand-off": handOffAtlas("recorded"),
		"a release that is half done": func(t *testing.T, r *planRig) {
			t.Helper()
			unfinishedAtlas(config.InstanceDeleting)(t, r)
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.ClusterAsked, m.CloudDeleted = true, true })
		},
	} {
		runs = append(runs,
			atWork{name: "a release of " + name + ", --confirm", ready: ready, args: planned("release", "atlas")},
			atWork{name: "a release of " + name + ", --yes", ready: ready, args: words("release", "atlas", "--yes")},
			atWork{name: "a release of " + name + ", a retyped name", ready: ready, args: words("release", "atlas"), answers: "atlas\n"})
	}
	slices.SortFunc(runs, func(a, b atWork) int { return strings.Compare(a.name, b.name) })
	return runs
}()

// stopKey leaves a verified install with a Google-made key as a hand-off that
// stopped once its record was written.
func (r *planRig) stopKey(t *testing.T) {
	t.Helper()
	meta, err := handOffMeta(r.e.p, nil, r.e.p.CreatedAt)
	if err != nil {
		stepFailed(t, "handOffMeta", err)
	}
	if err := errors.Join(r.dir.CreateInstance("atlas"), r.dir.SaveInstanceMetadata("atlas", meta)); err != nil {
		stepFailed(t, "the record of the hand-off", err)
	}
}

// do runs w with args. atAnswer runs as the person's answer is first read.
func (w atWork) do(t *testing.T, r *planRig, args []string, atAnswer func()) (stdout, stderr string, code int) {
	t.Helper()
	forgetRoleCredentials()
	in := io.Reader(noRead{t})
	if w.waits() {
		setInteractive(t, !w.piped)
		defer setInteractive(t, false)
		var typed io.Reader
		in = readFunc(func(p []byte) (int, error) {
			if typed == nil {
				answers := w.answers
				if w.begins {
					answers = m3b14cLine(t, m3b14cPasteFromStore(t, r.fed, r.dir, "atlas"), testProjectNumber) + "\n"
				}
				typed = strings.NewReader(answers)
				hook(atAnswer)
			}
			return typed.Read(p)
		})
	}
	var out, errb bytes.Buffer
	code = run(context.Background(), append([]string{"farcast", "--config", r.dir.Path()}, args...), in, &out, &errb)
	return out.String(), errb.String(), code
}

// noLockLeft fails t if a run's lock is held or its file is there.
func noLockLeft(t *testing.T, dir config.Dir, what string) {
	t.Helper()
	if left, err := filepath.Glob(filepath.Join(dir.Path(), "*.lock")); err != nil || len(left) != 0 || dir.RunInProgress("atlas") {
		t.Errorf("%s left %d locks on the disk, %v, and is seen at work: %t", what, len(left), err, dir.RunInProgress("atlas"))
	}
}

// Every run that writes to Google or erases keys holds the instance's lock as
// it does, though it goes on in the code of other commands, and holds nothing
// while its question or its line is waited for. When it has ended nothing of
// the lock is on the disk.
func TestARunHoldsItsInstance(t *testing.T) {
	for _, w := range runsAtWork {
		t.Run(w.name, func(t *testing.T) {
			r, h := hooked(t)
			w.ready(t, r)
			args := w.args(t, r)
			asked, worked := false, 0
			at := func() {
				worked++
				if !r.dir.RunInProgress("atlas") {
					t.Error("the run works on the instance and does not hold it")
				}
			}
			h.atCreate, h.atEnsure, h.atDelete = at, at, at
			setFor(t, &abandonAfterPrint, at)
			setFor(t, &handOffMarked, at)
			open := identityOpener
			setFor(t, &identityOpener, func(dir string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
				if purpose == purposeErase {
					at()
				}
				return open(dir, role, purpose)
			})
			stdout, stderr, code := w.do(t, r, args, func() {
				asked = true
				if r.dir.RunInProgress("atlas") {
					t.Error("a question that waits holds the instance")
				}
			})
			if code != 0 || worked == 0 || asked != w.waits() {
				t.Errorf("it exited %d, was seen at work %d times, and asked: %t\n%s", code, worked, asked, printable(stdout+stderr))
			}
			noLockLeft(t, r.dir, "the run")
		})
	}
}

// Beside a farcast that is at work on the instance each of those runs is
// refused, run_in_progress, once it has its answer. It changes nothing on this
// machine and asks the cloud for nothing, and it goes on as soon as the other
// one has ended.
func TestASecondRunIsRefused(t *testing.T) {
	for _, w := range runsAtWork {
		t.Run(w.name, func(t *testing.T) {
			r, _ := hooked(t)
			w.ready(t, r)
			args := w.args(t, r)
			r.lookAway()
			calls := len(r.calls())
			var before map[string]string
			letGo := func() {}
			other := func() { // in the goroutine that reads the answer, where nothing may be fatal
				if f, err := r.dir.LockRun("atlas"); err != nil {
					t.Errorf("another farcast cannot begin: %v", err)
				} else {
					letGo = f
				}
				before = treeOf(t, r.dir.Path())
			}
			if !w.waits() {
				other()
			}
			stdout, stderr, code := w.do(t, r, args, other)
			if says := fmt.Sprintf(msgRunInProgress, "atlas"); code != 1 || (stdout != "") != w.begins || !strings.Contains(stderr, says) {
				t.Errorf("it exited %d, with %d bytes on stdout:\n%s\nwant %s", code, len(stdout), printable(stderr), says)
			}
			if before == nil {
				t.Fatal("no other farcast was at work")
			}
			sameTree(t, "the refused run", before, treeOf(t, r.dir.Path()))
			if r.fp.created != nil || len(r.fp.ensured) != 0 || r.fp.deleteCalls != 0 || len(r.fp.regDeleted) != 0 || r.writerTokens() != r.before.tokens {
				t.Error("the refused run asked something of the cloud as the writer")
			}
			if n := len(r.calls()) - calls; !w.waits() && n != 0 {
				t.Errorf("the refused run asked the provider %d things", n)
			}
			letGo()
			if w.begins {
				return // its install is begun, and is gone on with by another line
			}
			if stdout, stderr, code := w.do(t, r, args, nil); code != 0 {
				t.Errorf("once the other has ended it exited %d:\n%s", code, printable(stdout+stderr))
			}
			noLockLeft(t, r.dir, "the run after it")
		})
	}
}

// A stopped hand-off with a Google-made key is finished before its question,
// since that is work on this machine alone. It moves keys, so beside another
// farcast it is refused with nothing moved and nothing asked.
func TestAStoppedHandOffIsNotMovedBesideARun(t *testing.T) {
	r := emptyPlanRig(t)
	verifiedAtlas(config.RouteGoogleMadeKey)(t, r)
	r.stopKey(t)
	letGo, err := r.dir.LockRun("atlas")
	if err != nil {
		t.Fatal(err)
	}
	before := treeOf(t, r.dir.Path())
	setInteractive(t, true)
	stdout, stderr, code := routerInstall(t, r.dir, strings.NewReader("y\n"), "install", "--name", "atlas", "--coordinates", testProjectNumber)
	if code != 1 || !strings.Contains(stderr, fmt.Sprintf(msgRunInProgress, "atlas")) || strings.Contains(stderr, "Proceed") {
		t.Errorf("it exited %d:\n%s", code, printable(stdout+stderr))
	}
	sameTree(t, "the refused run", before, treeOf(t, r.dir.Path()))
	letGo()
}

// A run that has its answer reads the record only once it holds the instance:
// what another farcast did until then is what it goes by. Here a release went
// through its deletes just before, so this one has none to make.
func TestARunReadsTheRecordOnceItHolds(t *testing.T) {
	r := emptyPlanRig(t)
	unfinishedAtlas(config.InstanceRunning)(t, r)
	held := 0
	setFor(t, &lockRun, func(d config.Dir, name string) (func(), error) {
		if held++; held == 1 {
			r.saveRecord(t, func(m *config.InstanceMetadata) {
				m.Status, m.ClusterAsked, m.CloudDeleted = config.InstanceDeleting, true, true
			})
		}
		return d.LockRun(name)
	})
	stdout, stderr, code := r.release(t, "--yes")
	if exists, _ := r.dir.InstanceExists("atlas"); code != 0 || exists || held != 1 || r.fp.deleteCalls != 0 {
		t.Errorf("it exited %d, held %d times, after %d deletes, the record there: %t\n%s", code, held, r.fp.deleteCalls, exists, printable(stdout+stderr))
	}
}

// The entry of a Google-made key is looked at once more after the cost
// question, and one that another farcast changed meanwhile is not handed off.
func TestAnEntryIsLookedAtAfterItsQuestion(t *testing.T) {
	r := emptyPlanRig(t)
	verifiedAtlas(config.RouteGoogleMadeKey)(t, r)
	setInteractive(t, true)
	var left map[string]string
	yes := strings.NewReader("y\n")
	in := readFunc(func(b []byte) (int, error) {
		if left == nil {
			r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 60 })
			left = treeOf(t, r.dir.Path())
		}
		return yes.Read(b)
	})
	var out, errb bytes.Buffer
	code := run(t.Context(), []string{"farcast", "--config", r.dir.Path(), "install", "--name", "atlas", "--coordinates", testProjectNumber}, in, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), fmt.Sprintf(msgPendingChanged, "atlas")) || r.fp.created != nil {
		t.Errorf("it exited %d:\n%s", code, printable(out.String()+errb.String()))
	}
	sameTree(t, "the refused run", left, treeOf(t, r.dir.Path()))
}

// The refusal's kind, in the envelope that the app reads.
func TestRunInProgressIsAKind(t *testing.T) {
	r := newPlanRig(t)
	letGo, err := r.dir.LockRun("atlas")
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
	if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindRunInProgress || message != fmt.Sprintf(msgRunInProgress, "atlas") || stderr != "" {
		t.Errorf("it exited %d, %s: %s", code, kind, printable(message))
	}
	letGo()
	// A lock that cannot be made is another failure, and stops the run too.
	setFor(t, &lockRun, func(d config.Dir, name string) (func(), error) {
		return nil, &os.PathError{Op: "open", Path: d.Path(), Err: os.ErrPermission}
	})
	stdout, _, code = r.run(t, "--coordinates", testProjectNumber, "--yes")
	if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindInternal || strings.Contains(message, r.dir.Path()) || !strings.Contains(message, "did nothing for it") {
		t.Errorf("with no lock to be had it exited %d, %s: %s", code, kind, printable(message))
	}
	r.writerIdle(t, "a run with no lock to be had")
}

// A lock's file that this user may not open, which a run under sudo leaves when
// it is killed, stops a release: the refusal names it and says what can be done
// with it, and once that is done the release goes through.
func TestALockThatCannotBeTakenIsNamed(t *testing.T) {
	r := emptyPlanRig(t)
	unfinishedAtlas(config.InstanceRunning)(t, r)
	path := filepath.Join(r.dir.Path(), "run-atlas.lock")
	if err := os.WriteFile(path, nil, 0); err != nil {
		t.Fatal("the lock's file could not be made")
	}
	stdout, stderr, code := r.release(t, "--yes")
	for _, want := range []string{"run-atlas.lock", "permission denied", "remove it", "did nothing for it"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal does not say %q", want)
		}
	}
	if code != 1 || stdout != "" || strings.Contains(stderr, r.dir.Path()) || r.fp.deleteCalls != 0 {
		t.Errorf("it exited %d after %d deletes:\n%s", code, r.fp.deleteCalls, printable(stdout+stderr))
	}
	if err := os.Remove(path); err != nil {
		t.Fatal("the lock's file could not be removed")
	}
	if stdout, stderr, code := r.release(t, "--yes"); code != 0 || r.fp.deleteCalls != 1 {
		t.Errorf("without it, it exited %d after %d deletes:\n%s", code, r.fp.deleteCalls, printable(stdout+stderr))
	}
}

// What only reads goes on beside a run, and is no run at work itself: a plan,
// a check, the setup shown again, the verification and the listing.
func TestAReadHoldsNothing(t *testing.T) {
	for _, row := range []struct {
		name  string
		ready func(t *testing.T, r *planRig)
		args  []string
	}{
		{"a plan", verifiedAtlas(config.RouteCertificate), []string{"install", "--name", "atlas", "--plan"}},
		{"a check", verifiedAtlas(config.RouteCertificate), []string{"install", "--check", "--name", "atlas"}},
		{"the setup shown again", verifiedAtlas(config.RouteCertificate), []string{"install", "--name", "atlas", "--setup-only"}},
		{"the verification", verifiedAtlas(config.RouteCertificate), []string{"install", "--name", "atlas", "--verify-only", "--coordinates", "<line>"}},
		{"an abandon's plan", verifiedAtlas(config.RouteCertificate), []string{"install", "--name", "atlas", "--abandon", "--plan"}},
		{"a release's plan", unfinishedAtlas(config.InstanceError), []string{"release", "atlas", "--plan"}},
		{"the listing", unfinishedAtlas(config.InstanceError), []string{"instances"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := emptyPlanRig(t)
			row.ready(t, r)
			letGo, err := r.dir.LockRun("atlas")
			if err != nil {
				t.Fatal(err)
			}
			setFor(t, &lockRun, func(config.Dir, string) (func(), error) {
				t.Error("it takes the lock")
				return func() {}, nil
			})
			if at := slices.Index(row.args, "<line>"); at >= 0 {
				row.args[at] = m3b14cLine(t, r.e.p, testProjectNumber)
			}
			if stdout, stderr, code := routerInstall(t, r.dir, nil, append([]string{"-o", "json"}, row.args...)...); code != 0 {
				t.Errorf("beside a run it exited %d:\n%s", code, printable(stdout+stderr))
			}
			letGo()
			noLockLeft(t, r.dir, row.name)
		})
	}
}

// A release answers for what its question said: where that changed while it
// waited, by a command that takes no lock, nothing is deleted. A bucket that
// was made meanwhile would otherwise go on billing with no record of it. What
// the question did not name keeps nobody from it.
func TestReleaseLooksAgainAfterItsQuestion(t *testing.T) {
	record := func(edit func(m *config.InstanceMetadata)) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) { r.saveRecord(t, edit) }
	}
	for _, row := range []struct {
		name  string
		moved func(t *testing.T, r *planRig)
		goes  bool
	}{
		{"a bucket", record(func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Bucket: "farcast-atlas-0badc0de"} }), false},
		{"a registry", record(func(m *config.InstanceMetadata) {
			m.Registry = &config.Registry{Prefix: "elsewhere.example/p/another", Repository: "another"}
		}), false},
		{"a keeper on another device", record(func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "north-window"}} }), false},
		{"another project", record(func(m *config.InstanceMetadata) { m.Project = "proj-another" }), false},
		{"another setup's accounts", record(func(m *config.InstanceMetadata) { m.Identity.NodeAccount = vecCertNodeAcc }), false},
		{"another instance of its name", record(func(m *config.InstanceMetadata) { m.CreatedAt = m.CreatedAt.Add(time.Hour) }), false},
		{"a release that did the cloud's part", record(func(m *config.InstanceMetadata) {
			m.Status, m.ClusterAsked, m.CloudDeleted = config.InstanceDeleting, true, true
		}), false},
		{"storage keys with no bucket", func(t *testing.T, r *planRig) {
			keys := r.dir.InstanceKeyringPath("atlas")
			if err := errors.Join(os.MkdirAll(filepath.Dir(keys), 0o700), os.WriteFile(keys, []byte("keys"), 0o600)); err != nil {
				t.Fatal("the storage keys could not be written")
			}
		}, false},
		{"another limit", record(func(m *config.InstanceMetadata) { m.CostLimit.Amount = 75 }), true},
		{"an endpoint", record(func(m *config.InstanceMetadata) { m.Endpoint = "uid.us-central1.gke.goog" }), true},
		{"a release that deleted nothing yet", record(func(m *config.InstanceMetadata) {
			m.Status, m.ClusterAsked = config.InstanceDeleting, true
		}), true},
		{"a folder nobody can read", func(t *testing.T, r *planRig) { unreadableFolder(t, r.dir, "datasphere") }, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := emptyPlanRig(t)
			unfinishedAtlas(config.InstanceRunning)(t, r)
			setInteractive(t, true)
			r.lookAway()
			var left map[string]string
			in := atRead(func() {
				row.moved(t, r)
				if !row.goes {
					left = treeOf(t, r.dir.Path())
				}
			})
			var out, errb bytes.Buffer
			code := run(t.Context(), []string{"farcast", "--config", r.dir.Path(), "release", "atlas"}, in, &out, &errb)
			exists, err := r.dir.InstanceExists("atlas")
			if err != nil {
				stepFailed(t, "dir.InstanceExists", err)
			}
			if row.goes {
				if code != 0 || exists || r.fp.deleteCalls != 1 {
					t.Errorf("it exited %d after %d deletes, the record there: %t\n%s", code, r.fp.deleteCalls, exists, printable(out.String()+errb.String()))
				}
				return
			}
			if code != 1 || !strings.Contains(errb.String(), fmt.Sprintf(msgReleaseMovedWhileAsked, "atlas")) || out.Len() != 0 || r.fp.deleteCalls != 0 {
				t.Errorf("it exited %d after %d deletes:\n%s", code, r.fp.deleteCalls, printable(out.String()+errb.String()))
			}
			r.writerIdle(t, "a release of a record that moved")
			sameTree(t, "the refused release", left, treeOf(t, r.dir.Path()))
		})
	}
}

// unreadableFolder leaves folder in instance atlas's directory as one that this
// user may not look into, as a run under sudo can.
func unreadableFolder(t *testing.T, dir config.Dir, folder string) {
	t.Helper()
	path := filepath.Join(dir.InstancePath("atlas"), folder)
	if err := errors.Join(os.MkdirAll(path, 0o700), os.Chmod(path, 0)); err != nil {
		t.Fatal("the folder could not be closed")
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) }) // gone, where the release went through
}

// A folder of the instance's on this machine that cannot be looked into keeps
// no cluster that bills: a release at a terminal goes on as one with --yes does,
// since its question says nothing of it.
func TestReleaseGoesOnPastAFolderItCannotRead(t *testing.T) {
	for _, folder := range []string{"concourse", "fatline", "datasphere"} {
		for _, consent := range []string{"a retyped name", "--yes"} {
			t.Run(folder+", "+consent, func(t *testing.T) {
				r := emptyPlanRig(t)
				unfinishedAtlas(config.InstanceRunning)(t, r)
				unreadableFolder(t, r.dir, folder)
				stdout, stderr, code := r.release(t, consent)
				if exists, _ := r.dir.InstanceExists("atlas"); code != 0 || exists || r.fp.deleteCalls != 1 {
					t.Errorf("it exited %d after %d deletes, the record there: %t\n%s", code, r.fp.deleteCalls, exists, printable(stdout+stderr))
				}
			})
		}
	}
}

// The listing says of each instance and each pending entry whether a farcast is
// at work on it, in the document and in the text, of one it cannot read too.
func TestInstancesSaysWhatIsAtWork(t *testing.T) {
	dir := instancesPendingVectorDir(t)
	const says = " · a farcast is at work on it now"
	for _, busy := range [][]string{nil, {"atlas"}, {"comet"}, {"finch"}, {"atlas", "ember"}} {
		var letGo []func()
		for _, name := range busy {
			f, err := dir.LockRun(name)
			if err != nil {
				t.Fatal(err)
			}
			letGo = append(letGo, f)
		}
		text, _, code := routerInstall(t, dir, nil, "instances")
		var listed []string
		for line := range strings.Lines(text) {
			if strings.HasSuffix(line, says+"\n") {
				listed = append(listed, strings.Fields(line)[0])
			}
		}
		if code != 0 || !slices.Equal(listed, busy) {
			t.Errorf("exit %d, the text says that %q are at work; want %q\n%s", code, listed, busy, printable(text))
		}
		doc := runInstancesJSON(t, dir)
		for _, name := range []string{"atlas", "beacon", "comet", "delta", "ember", "finch"} {
			_, entry, _ := bytes.Cut(doc, []byte(`{"name":"`+name+`"`))
			entry, _, _ = bytes.Cut(entry, []byte(`{"name":"`))
			if want := fmt.Sprintf(`"busy":%t`, slices.Contains(busy, name)); !bytes.Contains(entry, []byte(want)) {
				t.Errorf("the document of %q does not say %s of %s:\n%s", busy, want, name, entry)
			}
		}
		for _, f := range letGo {
			f()
		}
	}
	noLockLeft(t, dir, "the listing")
}

// A run that ends as its record is read is listed as at work, and not as one
// that died with its record half way; so is one that begins there.
func TestInstancesLooksTwice(t *testing.T) {
	dir := vectorConfigDir(t)
	lock := func() (letGo func()) {
		t.Helper()
		letGo, err := dir.LockRun("atlas")
		if err != nil {
			t.Fatal(err)
		}
		return letGo
	}
	if !busyDuring(dir, "atlas", lock()) {
		t.Error("a run that ends as its record is read is not seen")
	}
	if busyDuring(dir, "atlas", func() {}) {
		t.Error("a run is seen where there is none")
	}
	var letGo func()
	if !busyDuring(dir, "atlas", func() { letGo = lock() }) {
		t.Error("a run that begins as its record is read is not seen")
	}
	letGo()
}

// The whole of it between processes. An install in another process waits for
// its cluster: here the listing says that it is at work, and a release, an
// abandon and a second install are refused and change nothing. That process is
// killed, as with its power: the instance is free, and its release deletes the
// cluster that the install asked for.
func TestRunsInTwoProcesses(t *testing.T) {
	const child = "FARCAST_TEST_RUN_CHILD"
	if os.Getenv(child) != "" {
		r, h := hooked(t)
		verifiedAtlas(config.RouteCertificate)(t, r)
		h.atCreate = func() {
			fmt.Println("creates " + r.dir.Path())
			time.Sleep(time.Minute)
		}
		_, _, _ = r.run(t, "--coordinates", testProjectNumber, "--yes")
		return
	}
	c := exec.Command(os.Args[0], "-test.run=^TestRunsInTwoProcesses$")
	// What it leaves behind goes with this test.
	c.Env = append(os.Environ(), child+"=1", "TMPDIR="+t.TempDir())
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	kill := sync.OnceFunc(func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	})
	t.Cleanup(kill)
	path := ""
	for lines := bufio.NewScanner(out); path == "" && lines.Scan(); {
		path, _ = strings.CutPrefix(lines.Text(), "creates ")
		if path == lines.Text() {
			path = ""
		}
	}
	if path == "" {
		t.Fatal("the other process asked for no cluster")
	}
	r, h := hooked(t)
	r.dir = config.Dir(path)
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Provider != r.prov { // the other process made its name
		planck.Register(meta.Provider, func(planck.Config) (planck.Provider, error) { return h, nil })
	}
	busy := func(want bool) {
		t.Helper()
		if doc := runInstancesJSON(t, r.dir); !bytes.Contains(doc, fmt.Appendf(nil, `"busy":%t`, want)) || bytes.Contains(doc, fmt.Appendf(nil, `"busy":%t`, !want)) {
			t.Errorf("the listing says\n%s\nwant busy %t", doc, want)
		}
	}
	busy(true)
	before := treeOf(t, path)
	for _, args := range [][]string{{"release", "atlas", "--yes"}, {"install", "--name", "atlas", "--abandon", "--yes"},
		{"install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes"}, {"install", "--name", "atlas", "--confirm", sampleDigest}} {
		stdout, stderr, code := routerInstall(t, r.dir, nil, append([]string{"-o", "json"}, args...)...)
		if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindRunInProgress || stderr != "" {
			t.Errorf("%q exited %d, %s: %s", args, code, kind, printable(message))
		}
	}
	sameTree(t, "the refused runs", before, treeOf(t, path))
	if r.fp.deleteCalls != 0 || r.fp.created != nil {
		t.Error("a refused run asked for something at Google")
	}

	kill()
	busy(false)
	stdout, stderr, code := r.release(t, "--yes", "-o", "json")
	if exists, _ := r.dir.InstanceExists("atlas"); code != 0 || exists || r.fp.deleteCalls != 1 {
		t.Errorf("after the kill release exited %d, after %d deletes, the record there: %t\n%s", code, r.fp.deleteCalls, exists, printable(stdout+stderr))
	}
	noLockLeft(t, r.dir, "the release")
}
