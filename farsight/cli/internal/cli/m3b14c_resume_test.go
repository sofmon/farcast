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
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// A pending install resumed (ADR 0024 M3b.14, builder C: T-C2, T-C10,
// T-C11): with --coordinates in a later run, at every state; answered "no"
// at each question, and finished by a rerun; and warned of the cost floor
// once on every path.

// routerInstall runs one farcast command line through the router against
// dir, as a new process would, with stdin in (empty when nil).
func routerInstall(t *testing.T, dir config.Dir, in *strings.Reader, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	if in == nil {
		in = strings.NewReader("")
	}
	var out, errb bytes.Buffer
	code = run(context.Background(), append([]string{"farcast", "--config", string(dir)}, args...), in, &out, &errb)
	return out.String(), errb.String(), code
}

// m3b14cPasteFromStore tells fed what a paste of name's setup makes, from
// its pending.yaml and its pending store's certificates.
func m3b14cPasteFromStore(t *testing.T, fed *kubetest.Federation, dir config.Dir, name string) *config.Pending {
	t.Helper()
	p, err := dir.LoadPending(name)
	if err != nil {
		stepFailed(t, "dir.LoadPending", err)
	}
	idDir, err := dir.PendingIdentityDir(name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, err := devicekey.Open(idDir)
	if err != nil {
		stepFailed(t, "devicekey.Open", err)
	}
	for _, ro := range []struct {
		role              devicekey.Role
		provider, account string
	}{{devicekey.Reader, p.Draw.ReaderProvider, p.Draw.ReaderAccount}, {devicekey.Writer, p.Draw.WriterProvider, p.Draw.WriterAccount}} {
		c, err := store.CurrentCertificates(ro.role)
		if err != nil {
			stepFailed(t, "store.CurrentCertificates", err)
		}
		email, err := config.ServiceAccountEmail(ro.account, p.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		fed.AddProvider(testProjectNumber, p.Draw.Pool, ro.provider, c.AnchorDER(), c.ID().Hex())
		fed.Bind(c.ID().Hex(), email)
		if ro.role == devicekey.Reader {
			fed.GrantPoolViewer(email)
		}
	}
	return p
}

// clusterScoped is how many cluster-scoped tokens fed issued: a
// verification's, one per role.
func clusterScoped(fed *kubetest.Federation) int {
	n := 0
	scopes := strings.Join(kube.ScopesCluster.List(), " ")
	for _, sa := range fed.ServiceAccountTokens() {
		if strings.Join(sa.Scopes, " ") == scopes {
			n++
		}
	}
	return n
}

// T-C2, TestInstallResumesInANewProcess (PLAN:867; S1): a setup shown with
// --setup-only in JSON is resumed by --coordinates <line> --yes in a
// second run through the router, and installs; and so is an entry at
// coordinates_received, whose new number replaces the old; one at
// verified, with no verification (no cluster-scoped token is minted, and
// the reader is exchanged once, for Validate); and one at keys_made whose
// store is whole, given the bare number. An entry at keys_made whose store
// is partial is msgNeverShown, one whose enrolment window closed before
// verified msgEnrolmentClosed, and a resume with neither a terminal nor
// --yes R2's refusal, each with nothing sent and the entry as it was, but
// the closed window's, which R5 moved to coordinates_received with the
// line's number before it opened the keys.
func TestInstallResumesInANewProcess(t *testing.T) {
	type rig struct {
		dir  config.Dir
		fed  *kubetest.Federation
		prov string
		fp   *fakeProvider
		seen *[]string
	}
	newRig := func(t *testing.T) rig {
		t.Helper()
		setInteractive(t, false)
		endSettle(t)
		r := rig{dir: config.Dir(filepath.Join(t.TempDir(), "cfg")), fed: kubetest.NewFederation(t), fp: &fakeProvider{}, seen: &[]string{}}
		useCertificateSeams(t, r.fed)
		var mu sync.Mutex
		r.prov = fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
		planck.Register(r.prov, func(c planck.Config) (planck.Provider, error) {
			return &mintingProvider{fakeProvider: r.fp, cfg: c, fed: r.fed, mu: &mu, seen: r.seen}, nil
		})
		return r
	}
	installed := func(t *testing.T, r rig, code int, stderr string) {
		t.Helper()
		if code != 0 {
			t.Fatalf("the resume exited %d:\n%s", code, printable(stderr))
		}
		if r.fp.created == nil {
			t.Error("no cluster was created")
		}
		pendingGone(t, r.dir, "atlas")
		meta, err := r.dir.LoadInstanceMetadata("atlas")
		if err != nil || meta.Identity == nil || meta.Identity.ProjectNumber != testProjectNumber {
			t.Error("the record does not hold the line's number")
		}
	}
	t.Run("setup_shown from a setup-only run", func(t *testing.T) {
		r := newRig(t)
		_, stderr, code := routerInstall(t, r.dir, nil, "-o", "json", "install", "--name", "atlas", "--setup-only",
			"--provider", r.prov, "--project", m3b14cProject, "--cost-limit", "50")
		if code != 0 {
			t.Fatalf("--setup-only exited %d:\n%s", code, printable(stderr))
		}
		p := m3b14cPasteFromStore(t, r.fed, r.dir, "atlas")
		_, stderr, code = routerInstall(t, r.dir, nil, "-o", "json", "install", "--name", "atlas",
			"--coordinates", m3b14cLine(t, p, testProjectNumber), "--yes")
		installed(t, r, code, stderr)
		if clusterScoped(r.fed) != 3 {
			t.Errorf("%d cluster-scoped tokens; want the verification's three, one per role and the reader's read-back", clusterScoped(r.fed))
		}
	})
	t.Run("coordinates_received with a new number", func(t *testing.T) {
		r := newRig(t)
		e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingCoordinatesReceived, r.fed)
		e.p.ProjectNumber = "111111111111"
		if err := r.dir.SavePending("atlas", e.p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
		_, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", m3b14cLine(t, e.p, testProjectNumber), "--yes")
		installed(t, r, code, stderr)
	})
	t.Run("verified with no verification", func(t *testing.T) {
		r := newRig(t)
		e := pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
		_, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes")
		installed(t, r, code, stderr)
		if n := clusterScoped(r.fed); n != 0 {
			t.Errorf("%d cluster-scoped tokens were minted; want none, no verification", n)
		}
		readerExchanges := 0
		for _, q := range r.fed.Requests() {
			if q.Server == "sts" && len(q.PeerCertificates) == 1 && strings.Contains(q.Form.Get("audience"), e.p.Draw.ReaderProvider) {
				readerExchanges++
			}
		}
		if readerExchanges != 1 || !slices.Contains(*r.seen, "Validate "+e.readerEmail) {
			t.Errorf("the reader was exchanged %d times; want once, for Validate", readerExchanges)
		}
	})
	t.Run("keys_made with a whole store and the bare number", func(t *testing.T) {
		r := newRig(t)
		m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingKeysMade, r.fed)
		_, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes")
		installed(t, r, code, stderr)
	})
	for _, row := range []struct {
		name  string
		state config.PendingState
		edit  func(t *testing.T, dir config.Dir)
		args  []string
		want  string
		code  int
		saved bool // R5 saved the number before the refusal
	}{
		{"keys_made with a partial store", config.PendingKeysMade, func(t *testing.T, dir config.Dir) {
			if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas", "identity", "writer")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, []string{"--yes"}, fmt.Sprintf(msgNeverShown, "atlas", "atlas"), 1, false},
		{"a window closed before verified", config.PendingSetupShown, func(t *testing.T, dir config.Dir) {
			idDir, _ := dir.PendingIdentityDir("atlas")
			store, err := devicekey.Open(idDir)
			if err != nil {
				stepFailed(t, "devicekey.Open", err)
			}
			for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
				if err := store.EnrolmentVerified(r); err != nil {
					stepFailed(t, "store.EnrolmentVerified", err)
				}
			}
		}, []string{"--yes"}, fmt.Sprintf(msgEnrolmentClosed, "atlas", "atlas"), 1, true},
		{"neither a terminal nor yes", config.PendingSetupShown, nil, nil, msgProvisionNeedsYes, 2, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRig(t)
			m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, row.state, r.fed)
			if row.edit != nil {
				row.edit(t, r.dir)
			}
			before := treeOf(t, r.dir.Path())
			args := append([]string{"install", "--name", "atlas", "--coordinates", testProjectNumber}, row.args...)
			_, stderr, code := routerInstall(t, r.dir, nil, args...)
			if code != row.code || !strings.Contains(stderr, row.want) {
				t.Errorf("exit %d, stderr %q; want %q, exit %d", code, printable(stderr), printable(row.want), row.code)
			}
			if n := len(r.fed.Requests()); n != 0 || r.fp.created != nil {
				t.Errorf("%d requests sent, a cluster created %t; want nothing", n, r.fp.created != nil)
			}
			after := treeOf(t, r.dir.Path())
			if row.saved {
				p, err := r.dir.LoadPending("atlas")
				if err != nil || p.State != config.PendingCoordinatesReceived || p.ProjectNumber != testProjectNumber {
					t.Error("the entry is not at coordinates_received with the line's number")
				}
				yaml := filepath.Join("pending", "atlas", "pending.yaml")
				delete(before, yaml)
				delete(after, yaml)
			}
			sameTree(t, "a refused resume", before, after)
		})
	}
}

// m3b14cStoppedHandOff is a hand-off that stopped with a record and its
// pending entry (§3.4), built with config's API: a verified certificate
// entry, its paste told to fed, and the record its hand-off writes
// (m3b14cStopHandOff).
func m3b14cStoppedHandOff(t *testing.T, dir config.Dir, prov string, fed *kubetest.Federation) (m3b14cEntry, *config.InstanceMetadata) {
	t.Helper()
	e := pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
	return e, m3b14cStopHandOff(t, dir, e)
}

// m3b14cStopHandOff saves the record e's hand-off writes in a new instance
// directory, identity/ left in the entry, and returns it.
func m3b14cStopHandOff(t *testing.T, dir config.Dir, e m3b14cEntry) *config.InstanceMetadata {
	t.Helper()
	idDir, err := dir.PendingIdentityDir("atlas")
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, err := devicekey.Open(idDir)
	if err != nil {
		stepFailed(t, "devicekey.Open", err)
	}
	ends, err := pendingAnchorEnds("atlas", store)
	if err != nil {
		stepFailed(t, "pendingAnchorEnds", err)
	}
	meta, err := handOffMeta(e.p, ends, e.p.CreatedAt)
	if err != nil {
		stepFailed(t, "handOffMeta", err)
	}
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return meta
}

// m3b14cBareEntry is the last step of atlas's stopped hand-off not done: the
// keys moved into the instance, and an entry left with no pending.yaml.
func m3b14cBareEntry(t *testing.T, dir config.Dir) {
	t.Helper()
	entry := filepath.Join(dir.PendingDir(), "atlas")
	if err := os.Rename(filepath.Join(entry, "identity"), filepath.Join(dir.InstancePath("atlas"), "identity")); err != nil {
		stepFailed(t, "os.Rename", err)
	}
	if err := os.Remove(filepath.Join(entry, "pending.yaml")); err != nil {
		stepFailed(t, "os.Remove", err)
	}
}

// T-C10, TestInstallAnsweredNo: "no" at the question of a fresh install and
// of a resume says what waits and the ways on from there, exit 0, with
// nothing made after Validate and the entry at verified, which a rerun
// finishes; so it is, as "Aborted." and msgStillPending, at a fallback-3
// resume's cost question; "no" at fallback 3's own question is "Aborted." and
// its resume clause, with nothing read or staged, which a rerun answering yes
// finishes; and "no" at a stopped hand-off's question writes nothing, and
// release then releases it, printing the generator's block and leaving no
// instances/atlas/ and no pending/atlas/.
func TestInstallAnsweredNo(t *testing.T) {
	setup := func(t *testing.T) (config.Dir, *kubetest.Federation, *identityLog, *fakeProvider, string) {
		t.Helper()
		r := terminalRig(t, nil)
		return r.dir, r.fed, r.log, r.fp, r.prov
	}
	// stillPending fails t unless stderr ends with said and the entry is at
	// verified, with nothing made.
	stillPending := func(t *testing.T, dir config.Dir, fp *fakeProvider, stderr, said string) {
		t.Helper()
		if !strings.HasSuffix(stderr, said) {
			t.Errorf("stderr does not end with what is pending:\n%s", printable(stderr))
		}
		if fp.created != nil || len(fp.ensured) != 0 {
			t.Error("something was made after Validate")
		}
		if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingVerified {
			t.Error("the entry is not at verified")
		}
		if exists, _ := dir.InstanceExists("atlas"); exists {
			t.Error("an instance directory was made")
		}
	}
	finishes := func(t *testing.T, dir config.Dir, fp *fakeProvider, in string, args ...string) {
		t.Helper()
		setInteractive(t, in != "")
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader(in))
		cmd := &installCommand{name: "atlas", coordinates: testProjectNumber}
		for _, a := range args {
			switch {
			case a == "--yes":
				cmd.assumeYes = true
			case strings.HasPrefix(a, "--google-made-key="):
				cmd.googleMadeKey = strings.TrimPrefix(a, "--google-made-key=")
			case strings.HasPrefix(a, "--coordinates="):
				cmd.coordinates = strings.TrimPrefix(a, "--coordinates=")
			}
		}
		if err := withParts(t, cmd).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("the rerun: %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		if fp.created == nil {
			t.Error("the rerun created no cluster")
		}
		pendingGone(t, dir, "atlas")
	}

	aborted := "Aborted.\n" + fmt.Sprintf(msgStillPending, "atlas", "atlas", "atlas") + "\n"
	noSetup := fmt.Sprintf(msgAskNoSetup+"\n"+msgAskAgainLine+"\n"+msgAskAloneLine+"\n"+msgAskAbandon+"\n", "atlas", "atlas", "atlas", "atlas")
	t.Run("the question of a fresh install", func(t *testing.T) {
		dir, fed, _, fp, prov := setup(t)
		run := m3b14cAtTerminal(t, dir, withParts(t, &installCommand{name: "atlas", provider: prov, project: m3b14cProject, region: "us-central1", costLimit: 50}))
		run.waitStderr(t, msgLinePrompt+": ")
		p := m3b14cPasteFromStore(t, fed, dir, "atlas")
		run.answer(t, m3b14cLine(t, p, testProjectNumber))
		run.waitStderr(t, msgAskPrompt+": ")
		run.answer(t, "n")
		if err := run.end(t); err != nil || exitCodeOf(err) != 0 {
			t.Fatalf("a no: %s; want no error, exit 0", m3b9dSaid(err))
		}
		stillPending(t, dir, fp, run.err.String(), noSetup)
		finishes(t, dir, fp, "", "--yes")
	})
	t.Run("the question of a resume", func(t *testing.T) {
		dir, fed, _, fp, prov := setup(t)
		pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("n\n"))
		if err := withParts(t, &installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("a no: %s", m3b9dSaid(err))
		}
		stillPending(t, dir, fp, errb.String(), noSetup)
		finishes(t, dir, fp, "y\n")
	})
	t.Run("fallback 3's question", func(t *testing.T) {
		dir, _, _, fp, prov := setup(t)
		fp.projectNumber = testProjectNumberInt(t)
		e := m3b14cPending(t, dir, "atlas", prov, config.RouteGoogleMadeKey, config.PendingSetupShown, nil)
		keyFile := m3b14cKeyFile(t, serviceAccountKeyJSON(t, e.writerEmail))
		line := m3b14cLine(t, e.p, testProjectNumber)
		// The key file a "no" names is a FIFO, which an open would block on:
		// the question comes before the file is read.
		fifo := filepath.Join(t.TempDir(), "key.json")
		if err := os.WriteFile(fifo, nil, 0o600); err != nil {
			t.Fatal("the key file could not be written")
		}
		fifoInPlaceOf(t, fifo)
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("n\n"))
		done := make(chan error, 1)
		go func() {
			done <- (&installCommand{name: "atlas", coordinates: line, googleMadeKey: fifo}).Run(t.Context(), env, nil)
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("a no: %s", m3b9dSaid(err))
			}
		case <-time.After(10 * time.Second):
			releaseFIFO(fifo)
			t.Fatal("install opened the key file before its question: it blocked on a FIFO")
		}
		if !strings.HasSuffix(errb.String(), "Aborted.\n"+fmt.Sprintf(msgGoogleMadeKeyDeclined, "atlas", "atlas", "atlas")+"\n") {
			t.Errorf("stderr does not end with Aborted. and the resume with the key:\n%s", printable(errb.String()))
		}
		if staged, _ := dir.PendingCredentialsExist("atlas"); staged || slices.Contains(fp.grantCalls, "ProjectNumber") {
			t.Error("a key was staged, or the writer read the number, after a no")
		}
		if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingCoordinatesReceived {
			t.Error("the entry is not at coordinates_received")
		}
		finishes(t, dir, fp, "y\ny\n", "--google-made-key="+keyFile, "--coordinates="+line)
	})
	t.Run("the cost question of a fallback-3 resume at verified", func(t *testing.T) {
		dir, _, _, fp, prov := setup(t)
		pendingAtVerified(t, dir, "atlas", prov, config.RouteGoogleMadeKey, nil)
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("n\n"))
		if err := (&installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("a no: %s", m3b9dSaid(err))
		}
		stillPending(t, dir, fp, errb.String(), aborted)
		if !strings.Contains(errb.String(), "  writer:      a key Google made (fallback 3)\n") {
			t.Errorf("the summary does not name fallback 3's writer:\n%s", printable(errb.String()))
		}
		finishes(t, dir, fp, "y\n")
	})
	t.Run("a stopped hand-off's question", func(t *testing.T) {
		dir, fed, log, fp, prov := setup(t)
		_, meta := m3b14cStoppedHandOff(t, dir, prov, fed)
		before := treeOf(t, dir.Path())
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("n\n"))
		if err := withParts(t, &installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("a no: %s", m3b9dSaid(err))
		}
		if !strings.HasSuffix(errb.String(), fmt.Sprintf(msgAskNoHandOff+"\n"+msgAskAgainLine+"\n"+msgAskAloneLine+"\n"+msgAskRelease+"\n", "atlas", "atlas", "atlas", "atlas")) {
			t.Errorf("stderr does not end with the ways on and release's remedy:\n%s", printable(errb.String()))
		}
		sameTree(t, "a no at a stopped hand-off", before, treeOf(t, dir.Path()))
		if fp.created != nil {
			t.Fatal("a cluster was created after a no")
		}
		rig := &m3b13bRig{t: t, dir: dir, fp: &fakeProvider{}, journal: &teardownJournal{}, fake: fed, log: log}
		want := m3b13bWant(t, meta)
		setInteractive(t, false)
		rel := rig.run(output.ModeHuman, "")
		if err := rig.release(rel, true, false); err != nil {
			t.Fatalf("release: %s", m3b9dSaid(err))
		}
		m3b13bPrinted(t, "release's result", output.ModeHuman, rel.out.String(), want)
		if exists, _ := dir.InstanceExists("atlas"); exists {
			t.Error("instances/atlas/ is still there")
		}
		pendingGone(t, dir, "atlas")
	})
}

// floorWarning begins the floor warning (warnIfBelowFloor) for a fresh
// install's figures.
const floorWarning = "The cost limit is below what a fully provisioned instance costs standing still."

// T-C11, TestInstallWarnsOfTheFloorOnEveryPath (C4): a limit below the
// floor is warned of on stderr once on each path, before any key is made
// and before any question: a fresh install at a terminal, --setup-only in
// human output and in JSON, a resume under --yes, and a fallback-3 resume at
// a terminal before verified. At a terminal a stopped hand-off's resume, and
// one of a create that did not finish, say it in their question instead,
// beside the limit.
func TestInstallWarnsOfTheFloorOnEveryPath(t *testing.T) {
	low := func(t *testing.T, dir config.Dir, p *config.Pending) {
		t.Helper()
		p.CostLimit.Amount = 1
		if err := dir.SavePending(p.Name, p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
	}
	// once fails t unless said holds the warning once, and before holds it
	// too: what stderr held when the key was made or the question read.
	once := func(t *testing.T, said, before, when string) {
		t.Helper()
		if n := strings.Count(said, floorWarning); n != 1 {
			t.Errorf("the floor warning is on stderr %d times; want once", n)
		}
		if !strings.Contains(before, floorWarning) {
			t.Errorf("the floor warning came after %s", when)
		}
	}
	atEnrol := func(t *testing.T, errb interface{ String() string }) *string {
		t.Helper()
		var seen string
		prev := enrolDevice
		enrolDevice = func(rnd io.Reader, dir string, roles []devicekey.Role, now time.Time) (*devicekey.Store, []devicekey.Identity, error) {
			seen = errb.String()
			return prev(rnd, dir, roles, now)
		}
		t.Cleanup(func() { enrolDevice = prev })
		return &seen
	}
	t.Run("a fresh install at a terminal", func(t *testing.T) {
		rig := terminalRig(t, nil)
		dir, fed := rig.dir, rig.fed
		run := m3b14cAtTerminal(t, dir, withParts(t, &installCommand{name: "atlas", provider: rig.prov, project: m3b14cProject, region: "us-central1", costLimit: 1}))
		seen := atEnrol(t, run.err)
		run.waitStderr(t, msgLinePrompt+": ")
		p := m3b14cPasteFromStore(t, fed, dir, "atlas")
		run.answer(t, m3b14cLine(t, p, testProjectNumber))
		run.waitStderr(t, msgAskPrompt+": ")
		run.answer(t, "y")
		if err := run.end(t); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		once(t, run.err.String(), *seen, "the keys were made")
	})
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		t.Run(fmt.Sprintf("setup-only %s", modeName(mode)), func(t *testing.T) {
			setInteractive(t, false)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			prov := registerFake(t, &fakeProvider{})
			env, _, errb := installEnvAt(dir, mode, nil)
			seen := atEnrol(t, errb)
			cmd := &installCommand{name: "atlas", setupOnly: true, provider: prov, project: m3b14cProject, costLimit: 1}
			if err := cmd.Run(t.Context(), env, nil); err != nil {
				t.Fatalf("install: %s", m3b9dSaid(err))
			}
			once(t, errb.String(), *seen, "the keys were made")
		})
	}
	t.Run("a resume under yes", func(t *testing.T) {
		setInteractive(t, false)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		prov := registerFake(t, &fakeProvider{})
		e := pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
		low(t, dir, e.p)
		env, _, errb := installEnvAt(dir, output.ModeJSON, nil)
		if err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		once(t, errb.String(), errb.String(), "the hand-off")
	})
	for _, unfinished := range []bool{false, true} {
		name := "a stopped hand-off"
		if unfinished {
			name = "a create that did not finish"
		}
		t.Run(name, func(t *testing.T) {
			rig := terminalRig(t, nil)
			dir := rig.dir
			_, meta := m3b14cStoppedHandOff(t, dir, rig.prov, rig.fed)
			meta.CostLimit.Amount = 1
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			if unfinished {
				if err := dir.ResumeAdoption("atlas"); err != nil {
					stepFailed(t, "dir.ResumeAdoption", err)
				}
			}
			answers := newM3b10cAnswers("y\n")
			env, _, errb := installEnvAt(dir, output.ModeHuman, nil)
			env.In = answers
			var atQuestion string
			answers.at = func() { atQuestion = errb.String() }
			if err := withParts(t, &installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil); err != nil {
				t.Fatalf("install: %s", m3b9dSaid(err))
			}
			const low = "Your cost limit: USD 1.00/monthly, which is less than the whole costs, and so low that it can be reached before the month ends with no application running."
			if strings.Count(atQuestion, low) != 1 || strings.Contains(errb.String(), floorWarning) {
				t.Errorf("the question does not say once, with the limit, that the whole costs more:\n%s", printable(atQuestion))
			}
		})
	}
	t.Run("a fallback-3 resume before verified", func(t *testing.T) {
		setInteractive(t, true)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fp := &fakeProvider{projectNumber: testProjectNumberInt(t)}
		prov := registerFake(t, fp)
		e := m3b14cPending(t, dir, "atlas", prov, config.RouteGoogleMadeKey, config.PendingSetupShown, nil)
		low(t, dir, e.p)
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("y\ny\n"))
		cmd := &installCommand{name: "atlas", coordinates: m3b14cLine(t, e.p, testProjectNumber),
			googleMadeKey: m3b14cKeyFile(t, serviceAccountKeyJSON(t, e.writerEmail))}
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		said := errb.String()
		cost := strings.Index(said, "Proceed with installation?")
		if cost < 0 {
			t.Fatal("the cost question was not asked")
		}
		once(t, said, said[:cost], "the cost question")
		if strings.Index(said, floorWarning) < strings.Index(said, msgGoogleMadeKeyQuestion) {
			t.Error("the floor warning came before fallback 3's own question and its reads")
		}
	})
}

// modeName is mode as a subtest's name says it.
func modeName(m output.Mode) string {
	if m == output.ModeJSON {
		return "json"
	}
	return "human"
}

// F13's order (ADR 0024 M3b.14): verified is recorded before either
// enrolment window closes. A resume whose record of verified fails, its
// entry made read-only once the line's number was saved (at the
// verification's mark), is msgPendingNotSaved with both windows still
// open; once the entry is writable again, the same resume verifies again
// and installs.
func TestInstallRecordsVerifiedBeforeItClosesTheWindows(t *testing.T) {
	setInteractive(t, false)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	fp := &fakeProvider{}
	prov := registerProvider(t, fp)
	m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, fed)
	entry := filepath.Join(dir.PendingDir(), "atlas")
	prev := installSettleClock
	var once sync.Once
	installSettleClock = func() settleClock {
		return settleClock{now: func() time.Time {
			once.Do(func() {
				if err := os.Chmod(entry, 0o500); err != nil {
					t.Error("the entry could not be made read-only")
				}
			})
			return time.Now()
		}, sleep: func(context.Context, time.Duration) error { return errSettleEnded }}
	}
	t.Cleanup(func() {
		installSettleClock = prev
		_ = os.Chmod(entry, 0o700)
	})
	env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
	err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}).Run(t.Context(), env, nil)
	if err == nil || !strings.HasPrefix(err.Error(), `instance "atlas"'s pending install could not record that it was verified (`) {
		t.Fatalf("%s; want msgPendingNotSaved for verified", m3b9dSaid(err))
	}
	for _, role := range []string{"reader", "writer"} {
		if _, err := os.Lstat(filepath.Join(entry, "identity", role, "enrolling")); err != nil {
			t.Errorf("the %s's enrolment window closed before verified was recorded", role)
		}
	}
	if err := os.Chmod(entry, 0o700); err != nil {
		t.Fatal("the entry could not be made writable again")
	}
	env, _, _ = installEnvAt(dir, output.ModeHuman, nil)
	if err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}).Run(t.Context(), env, nil); err != nil {
		t.Fatalf("the resume again: %s", m3b9dSaid(err))
	}
	if fp.created == nil {
		t.Error("the resume again created no cluster")
	}
}
