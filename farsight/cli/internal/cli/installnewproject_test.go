package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// install --new-project (2026-12-24): the project is one of the drawn IDs,
// its setup makes it, and the entry and then the record say so, so that the
// setup shown again, the resume, the abandon and the release need no flag.
// The flag's refusals are rows of TestInstallFlagRules, and the documents
// are vectors. Failures never quote a drawn project's ID.

// drawnProject is the shape of a project ID farcast draws: the length is no
// other drawn ID's.
var drawnProject = regexp.MustCompile(`^[a-z][a-z0-9]{15}$`)

// newProjectPending is atlas's pending install for provider at state, whose
// setup makes its project, its paste told to fed (m3b14cPending).
func newProjectPending(t *testing.T, dir config.Dir, provider string, state config.PendingState, fed *kubetest.Federation) m3b14cEntry {
	t.Helper()
	e := m3b14cPending(t, dir, "atlas", provider, config.RouteCertificate, state, nil)
	project, err := drawProject(rand.Reader)
	if err != nil {
		stepFailed(t, "drawProject", err)
	}
	e.p.Project, e.p.ProjectOrigin = project, config.ProjectFromSetup
	if err := dir.SavePending("atlas", e.p); err != nil {
		stepFailed(t, "dir.SavePending", err)
	}
	marked := entryOf(t, e.p)
	marked.ids = e.ids
	if fed != nil {
		m3b14cPaste(fed, marked)
	}
	return marked
}

// wantNewSetup is setupblock's block and guide for p's setup, which makes
// its project, from dir's pending store.
func wantNewSetup(t *testing.T, dir config.Dir, p *config.Pending) (setupblock.Block, setupblock.Guide) {
	t.Helper()
	idDir, err := dir.PendingIdentityDir(p.Name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, err := devicekey.Open(idDir)
	if err != nil {
		stepFailed(t, "devicekey.Open", err)
	}
	var dev setupblock.Device
	for _, r := range []struct {
		role     devicekey.Role
		provider string
	}{{devicekey.Reader, p.Draw.ReaderProvider}, {devicekey.Writer, p.Draw.WriterProvider}} {
		c, err := store.CurrentCertificates(r.role)
		if err != nil {
			stepFailed(t, "store.CurrentCertificates", err)
		}
		dev.Roles = append(dev.Roles, setupblock.Anchor{Role: r.role, Provider: r.provider, RoleID: c.ID(), AnchorDER: c.AnchorDER()})
	}
	block, err := setupblock.SetupNewProject(m3b14cInstance(p), dev)
	if err != nil {
		stepFailed(t, "setupblock.SetupNewProject", err)
	}
	guide, err := setupblock.ConsoleGuideNewProject(m3b14cInstance(p), dev)
	if err != nil {
		stepFailed(t, "setupblock.ConsoleGuideNewProject", err)
	}
	return block, guide
}

// Both texts of the flag, and each paragraph of the Usage that names
// --project for what holds of --new-project too.
func TestNewProjectUsage(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	usage := flat((&installCommand{}).Usage())
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	(&installCommand{}).SetFlags(fs)
	f := fs.Lookup("new-project")
	if f == nil {
		t.Fatal("install has no --new-project")
	}
	if !strings.Contains(strings.ToLower(usage), "--new-project "+strings.ToLower(f.Usage)) {
		t.Errorf("the Usage does not say --new-project as the flag does: %q", f.Usage)
	}
	// What it goes with: a fresh --setup-only, a fresh install under --yes,
	// and --check.
	for _, c := range []*installCommand{{newProject: true, setupOnly: true}, {newProject: true, assumeYes: true}, {newProject: true, check: true}} {
		if err := c.flagConflicts(consentAsk); err != nil {
			t.Errorf("setup-only %t, yes %t, check %t: %s", c.setupOnly, c.assumeYes, c.check, printable(err.Error()))
		}
	}
	for _, want := range []string{
		"this or --new-project is required without a terminal",
		"or with --new-project as an account that may make projects and use a billing account",
		"the --name, --project or --new-project, --region or --cost-limit beside it",
		"--new-project, and --project, --region, --provider and --cost-limit whatever their value, are refused with --coordinates, --verify-only, --plan, --confirm, --abandon and a second --setup-only",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("the Usage lacks %q", want)
		}
	}
}

// With neither flag there is no project: a usage error with no terminal,
// which names both, and at a terminal the question for one's ID, as before.
func TestInstallNeedsAProjectOrTheFlag(t *testing.T) {
	made := countEnrols(t)
	prov := registerFake(t, &fakeProvider{})
	t.Run("with no terminal", func(t *testing.T) {
		setInteractive(t, false)
		dir := m3b14bDir(t)
		env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
		err := (&installCommand{name: "atlas", setupOnly: true, provider: prov, costLimit: 50}).Run(t.Context(), env, nil)
		if want := fmt.Sprintf("--project or --new-project is required for the %q provider", prov); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("%s (exit %d); want %q", m3b9dSaid(err), exitCodeOf(err), want)
		}
		if exists, _ := dir.PendingExists("atlas"); exists || out.Len() != 0 || made() != 0 {
			t.Error("a refused install began")
		}
	})
	t.Run("at a terminal", func(t *testing.T) {
		setInteractive(t, true)
		dir := m3b14bDir(t)
		env, _, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader(m3b14cProject+"\n"))
		if err := (&installCommand{name: "atlas", setupOnly: true, provider: prov, region: "us-central1", costLimit: 50}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		p, err := dir.LoadPending("atlas")
		if err != nil || p.Project != m3b14cProject || p.ProjectOrigin != "" {
			t.Error("the entry does not hold the project that was typed, as one the operator named")
		}
		if strings.Count(errb.String(), "GCP project ID: ") != 1 {
			t.Errorf("the project was not asked for once:\n%s", printable(errb.String()))
		}
	})
}

// The draw: a project's ID in its own shape, one of its own for each
// install, and an error where the random source fails.
func TestDrawProject(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		id, err := drawProject(rand.Reader)
		if err != nil {
			stepFailed(t, "drawProject", err)
		}
		if !drawnProject.MatchString(id) || config.CheckProjectID(id) != nil || seen[id] {
			t.Error("a drawn project's ID is out of its shape, or was drawn before")
		}
		seen[id] = true
	}
	if id, err := drawProject(io.LimitReader(rand.Reader, 3)); err == nil || id != "" {
		t.Error("a draw from a source that ran dry went through")
	}
}

// --setup-only --new-project, in both outputs: pending.yaml holds a drawn
// project and its mark, beside the other draws; the setup is setupblock's
// for a project it makes, block and console steps; its document says so;
// and a second --setup-only, with no flag, prints the same bytes, writes
// nothing and makes no key. Only the setup names the project.
func TestInstallNewProjectShowsItsSetup(t *testing.T) {
	setInteractive(t, false)
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		t.Run(modeName(mode), func(t *testing.T) {
			made := countEnrols(t)
			prov := registerFake(t, &fakeProvider{})
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			show := func(args ...string) (string, string) {
				t.Helper()
				out, errOut, code := farcastIn(t, dir, append([]string{"-o", modeName(mode), "-v", "install", "--name", "atlas", "--setup-only"}, args...)...)
				if code != 0 {
					t.Fatalf("install --setup-only: exit %d:\n%s", code, printable(errOut))
				}
				return out, errOut
			}
			first, errOut := show("--new-project", "--provider", prov, "--cost-limit", "50")
			p, err := dir.LoadPending("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadPending", err)
			}
			if p.ProjectOrigin != config.ProjectFromSetup || !drawnProject.MatchString(p.Project) || p.Route != config.RouteCertificate {
				t.Error("the entry does not hold a drawn project, marked as its setup's, on the certificate route")
			}
			raw, err := os.ReadFile(filepath.Join(dir.PendingDir(), "atlas", "pending.yaml"))
			if err != nil || !bytes.Contains(raw, []byte("\nproject_origin: setup\n")) {
				t.Error("pending.yaml does not say project_origin: setup")
			}
			if p.Draw.Pool == "" || p.Draw.ReaderAccount == "" || p.Draw.ConditionTitle == "" {
				t.Error("the entry lacks its other draws")
			}
			quotesNoneOf(t, "stderr", errOut, append(m3b14cValues(entryOf(t, p)), p.Project))

			block, guide := wantNewSetup(t, dir, p)
			if mode == output.ModeJSON {
				var doc installSetup
				if err := json.Unmarshal([]byte(first), &doc); err != nil {
					stepFailed(t, "json.Unmarshal", err)
				}
				if doc.Project != p.Project || doc.ProjectOrigin != "setup" || doc.Expect.Line.Project != p.Project || !doc.Expect.BareNumber {
					t.Error("the document does not say its project, that the setup makes it, or what the line is held to")
				}
				if doc.Block != block.Text || doc.SHA256 != block.SHA256 || doc.Guide == nil || doc.Guide.Text != guide.Block.Text ||
					doc.Guide.SHA256 != guide.Block.SHA256 || len(doc.Guide.Steps) != len(guide.Steps) {
					t.Error("the document's block or console steps are not setupblock's for a project the setup makes")
				}
			} else {
				header := fmt.Sprintf(msgSetupHeaderNew, "atlas", p.Project, block.SHA256)
				if !strings.HasPrefix(first, header+"\n\n"+block.Text) || !strings.Contains(first, guide.Block.Text) ||
					!strings.HasSuffix(first, fmt.Sprintf(msgSetupThen+"\n", "atlas")) {
					t.Error("the human setup is not its header, setupblock's block and console steps, and what to run next")
				}
			}

			tree := treeOf(t, dir.PendingDir())
			if again, _ := show(); again != first {
				t.Errorf("the second show printed %d bytes that differ from the first's %d", len(again), len(first))
			}
			sameTree(t, "a second show", tree, treeOf(t, dir.PendingDir()))
			if made() != 1 {
				t.Errorf("%d Enrols; want one in all", made())
			}
		})
	}
}

// newProjectBilling are the billing accounts the setup's block shows its
// human in these tests.
var newProjectBilling = []gcloudtest.BillingAccount{{ID: "0A1B2C-3D4E5F-6A7B8C", Name: "Home", Open: true}, {ID: "1A1B2C-3D4E5F-6A7B8C", Name: "Work", Open: true}}

// At a terminal, whole: no project is asked for; the block shown, run under
// the fake gcloud where the project is not made yet, makes it, links it to
// the billing account picked there and prints the line; a line that names
// another project is refused at the prompt, naming the field alone; the
// setup's own is taken, and the summary before the cost question says that
// the setup made the project; and the record holds the project with its
// mark, and nothing of the billing account.
func TestInstallNewProjectAtATerminal(t *testing.T) {
	setInteractive(t, true)
	endSettle(t)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	fp := &fakeProvider{}
	run := m3b14cAtTerminal(t, dir, &installCommand{name: "atlas", provider: registerFake(t, fp), newProject: true, region: "us-central1", costLimit: 50})
	run.waitStderr(t, msgLinePrompt+": ")
	p, err := dir.LoadPending("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadPending", err)
	}
	block, _ := wantNewSetup(t, dir, p)
	if !strings.Contains(run.out.String(), "\n\n"+block.Text) {
		t.Fatal("stdout does not hold setupblock's own block at column 0")
	}
	gcloud := gcloudtest.New(t, gcloudtest.State{World: gcloudtest.NewUnmadeWorld(p.Project, testProjectNumber, newProjectBilling...)})
	pasted := gcloud.Run(block.Text, "2")
	world := gcloud.State().World
	if pasted.Code != 0 || world.Unmade || world.Billing != newProjectBilling[1].ID {
		t.Fatalf("the block exited %d after %d questions; its project made %t, linked to the account picked %t",
			pasted.Code, pasted.Prompts, !world.Unmade, world.Billing == newProjectBilling[1].ID)
	}
	line := ""
	for _, l := range strings.Split(pasted.Stdout, "\n") {
		if strings.HasPrefix(l, setupblock.SetupLineTag+" ") {
			line = l
		}
	}
	loadPaste(t, fed, world, p.Draw.Pool, pasteLoad{})
	other := *p
	other.Project = m3b14cProject
	run.answer(t, m3b14cLine(t, &other, testProjectNumber))
	run.waitCount(t, msgLinePrompt+": ", 2)
	refused := &setupblock.LineError{Line: setupblock.LineSetup, Field: setupblock.FieldProject, Reason: setupblock.ReasonMismatch}
	if said := run.err.String(); !strings.Contains(said, fmt.Sprintf(msgLineRefused, refused)) || strings.Contains(said, "GCP project ID") {
		t.Errorf("another project's line was not refused by its field, or a project was asked for:\n%s", printable(said))
	}
	if n := len(fed.Requests()); n != 0 {
		t.Errorf("%d requests were sent for a refused line", n)
	}
	quotesNoneOf(t, "stderr before the cost question", run.err.String(), []string{p.Project, m3b14cProject})
	run.answer(t, line)
	run.waitStderr(t, "Proceed with installation? [y/N]: ")
	if !strings.Contains(run.err.String(), "\n  project:     "+p.Project+" (made by its setup)\n") {
		t.Error("the summary does not say that the setup made the project")
	}
	run.answer(t, "y")
	if err := run.end(t); err != nil {
		t.Fatalf("install: %s", m3b9dSaid(err))
	}
	recordedFromSetup(t, dir, p.Project)
	if fp.created == nil {
		t.Error("no cluster was created")
	}
	for path, held := range treeOf(t, dir.Path()) {
		if strings.Contains(held, newProjectBilling[1].ID) {
			t.Errorf("%s names the billing account", path)
		}
	}
	quotesNoneOf(t, "install", run.out.String()+run.err.String(), []string{newProjectBilling[1].ID})
}

// recordedFromSetup fails t unless atlas's record is in project, marked as
// its setup's, and its pending entry is gone.
func recordedFromSetup(t *testing.T, dir config.Dir, project string) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Project != project || meta.ProjectOrigin != config.ProjectFromSetup {
		t.Error("the record is not in the setup's own project, or does not say that the setup made it")
	}
	pendingGone(t, dir, "atlas")
}

// A later run needs no flag. As --coordinates, a line that names another
// project is refused before anything is sent or saved; and the setup's own
// line installs, from an entry shown and from a hand-off that stopped with
// its record written, whose summary is the record's.
func TestInstallNewProjectResumes(t *testing.T) {
	type rig struct {
		dir  config.Dir
		fed  *kubetest.Federation
		prov string
	}
	newRig := func(t *testing.T, interactive bool) rig {
		t.Helper()
		setInteractive(t, interactive)
		endSettle(t)
		r := rig{config.Dir(filepath.Join(t.TempDir(), "cfg")), kubetest.NewFederation(t), registerFake(t, &fakeProvider{})}
		useCertificateSeams(t, r.fed)
		return r
	}
	t.Run("another project's line", func(t *testing.T) {
		r := newRig(t, false)
		e := newProjectPending(t, r.dir, r.prov, config.PendingSetupShown, r.fed)
		other := *e.p
		other.Project = m3b14cProject
		before := treeOf(t, r.dir.Path())
		_, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", m3b14cLine(t, &other, testProjectNumber), "--yes")
		want := fmt.Sprintf(msgAnswerRefused, "atlas", &setupblock.LineError{Line: setupblock.LineSetup, Field: setupblock.FieldProject, Reason: setupblock.ReasonMismatch})
		if code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("exit %d, stderr %q; want %q", code, printable(stderr), want)
		}
		quotesNoneOf(t, "the refusal", stderr, append(m3b14cValues(e), e.p.Project, m3b14cProject))
		if n := len(r.fed.Requests()); n != 0 {
			t.Errorf("%d requests were sent; want none", n)
		}
		sameTree(t, "a refused line", before, treeOf(t, r.dir.Path()))
	})
	for _, number := range []bool{false, true} {
		t.Run(fmt.Sprintf("an entry shown, by its number alone %t", number), func(t *testing.T) {
			r := newRig(t, false)
			e := newProjectPending(t, r.dir, r.prov, config.PendingSetupShown, r.fed)
			answer := m3b14cLine(t, e.p, testProjectNumber)
			if number {
				answer = testProjectNumber
			}
			_, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", answer, "--yes")
			if code != 0 {
				t.Fatalf("the resume exited %d:\n%s", code, printable(stderr))
			}
			recordedFromSetup(t, r.dir, e.p.Project)
		})
	}
	t.Run("a hand-off that stopped", func(t *testing.T) {
		r := newRig(t, true)
		e := newProjectPending(t, r.dir, r.prov, config.PendingVerified, r.fed)
		m3b14cStopHandOff(t, r.dir, e)
		run := m3b14cAtTerminal(t, r.dir, &installCommand{name: "atlas", coordinates: m3b14cLine(t, e.p, testProjectNumber)})
		run.waitStderr(t, "Proceed with installation? [y/N]: ")
		if !strings.Contains(run.err.String(), "\n  project:     "+e.p.Project+" (made by its setup)\n") {
			t.Error("the record's summary does not say that the setup made the project")
		}
		run.answer(t, "y")
		if err := run.end(t); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		recordedFromSetup(t, r.dir, e.p.Project)
	})
}

// An entry that says its setup makes the project, where no setup does: a
// device add's and a Google-made key's, which only an edit makes. Each run
// refuses it as an entry it cannot read, with nothing printed on stdout,
// made or changed; and the check calls it that.
func TestInstallRefusesAMarkOutOfPlace(t *testing.T) {
	setInteractive(t, false)
	for _, row := range []struct {
		name  string
		route config.Route
		kind  config.PendingKind
	}{
		{"a Google-made key's", config.RouteGoogleMadeKey, config.PendingInstall},
		{"a device add's", config.RouteCertificate, config.PendingDeviceAdd},
	} {
		dir := m3b14bDir(t)
		e := m3b14cPending(t, dir, "atlas", "gke", row.route, config.PendingSetupShown, nil)
		e.p.Kind = row.kind
		if err := dir.SavePending("atlas", e.p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
		path := filepath.Join(dir.PendingDir(), "atlas", "pending.yaml")
		raw, err := os.ReadFile(path)
		if err != nil {
			stepFailed(t, "os.ReadFile", err)
		}
		if err := os.WriteFile(path, append(raw, "project_origin: setup\n"...), 0o600); err != nil {
			stepFailed(t, "os.WriteFile", err)
		}
		made := countEnrols(t)
		before := treeOf(t, dir.Path())
		for _, args := range [][]string{{"--setup-only"}, {"--coordinates", testProjectNumber, "--yes"}, {"--abandon", "--yes"}} {
			t.Run(row.name+" "+args[0], func(t *testing.T) {
				out, stderr, code := farcastIn(t, dir, append([]string{"install", "--name", "atlas"}, args...)...)
				if code != 1 || out != "" || !strings.Contains(stderr, "cannot be read (") || made() != 0 {
					t.Errorf("exit %d, %d bytes on stdout, %d keys made, stderr %q; want the entry refused as one that cannot be read",
						code, len(out), made(), printable(stderr))
				}
				quotesNoneOf(t, "the refusal", stderr, append(m3b14cValues(e), e.p.Project))
				sameTree(t, "a refused run", before, treeOf(t, dir.Path()))
			})
		}
		if v := checkOf(t, dir, installCommand{name: "atlas"}).Check.Name; v == nil || v.State != statePendingUnreadable {
			t.Errorf("%s mark: the check says %+v; want %s", row.name, v, statePendingUnreadable)
		}
	}
}

// The abandon of a project the setup makes, beside the abandon of the same
// setup in one the operator named. In JSON the two are the same bytes. In
// human output the first has one line more, right above the teardown's, which
// names no ID; its question says that the project stays; and the blocks are
// the same. An abandon that prints no block says nothing of a project.
func TestAbandonSaysThatTheProjectStays(t *testing.T) {
	abandoned := func(t *testing.T, origin config.ProjectOrigin, state config.PendingState, mode output.Mode, terminal bool) (string, string) {
		t.Helper()
		dir := vectorConfigDir(t)
		p := vectorPending(state)
		p.Project, p.ProjectOrigin = vectorNewProject, origin
		makeVectorPending(t, dir, p, state != config.PendingKeysMade)
		setInteractive(t, terminal)
		var in io.Reader
		if terminal {
			in = strings.NewReader("y\n")
		}
		run := m3b14bAbandon(dir, mode, !terminal, in, nil)
		if run.err != nil {
			t.Fatalf("abandon: %s", printable(run.err.Error()))
		}
		return run.out.String(), run.errb.String()
	}
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprintf("human, asked %t", terminal), func(t *testing.T) {
			named, namedErr := abandoned(t, "", config.PendingSetupShown, output.ModeHuman, terminal)
			made, madeErr := abandoned(t, config.ProjectFromSetup, config.PendingSetupShown, output.ModeHuman, terminal)
			lead, _, _ := strings.Cut(msgAbandonTeardown, "%s")
			if n := strings.Count(named, lead); n != 1 {
				t.Fatalf("the result has %d teardown lines", n)
			}
			if made != strings.Replace(named, lead, msgAbandonProject+"\n"+lead, 1) {
				t.Error("the result is not the named project's with one line more, right above its teardown's")
			}
			if terminal && madeErr != strings.Replace(namedErr, "\n", msgAbandonQuestionProject+"\n", 1) {
				t.Errorf("the question does not add that the project stays:\n%s", printable(madeErr))
			}
			quotesNoneOf(t, "stderr", madeErr, []string{vectorNewProject})
		})
	}
	t.Run("json", func(t *testing.T) {
		named, _ := abandoned(t, "", config.PendingSetupShown, output.ModeJSON, false)
		made, _ := abandoned(t, config.ProjectFromSetup, config.PendingSetupShown, output.ModeJSON, false)
		if made != named || !strings.Contains(made, vectorNewProject) {
			t.Error("the JSON result is not the named project's, byte for byte")
		}
	})
	t.Run("a setup never shown", func(t *testing.T) {
		made, madeErr := abandoned(t, config.ProjectFromSetup, config.PendingKeysMade, output.ModeHuman, true)
		if want := "✓ pending install \"atlas\" abandoned\n" + msgAbandonNoBlock + "\n"; made != want ||
			madeErr != fmt.Sprintf(msgAbandonQuestionNoBlock, "atlas")+"\n"+abandonPrompt+" [y/N]: " {
			t.Error("an abandon with no block says more than that there is none")
		}
	})
}

// What the abandon says of the project is what its block does, under the
// fake gcloud: after a whole setup it ends complete, with the project there
// and linked to billing; after one whose billing link was refused, and after
// none, it stops and changes nothing, the project there without billing in
// the first.
func TestAbandonsBlockLeavesTheProject(t *testing.T) {
	setInteractive(t, false)
	dir := m3b14bDir(t)
	e := newProjectPending(t, dir, "gke", config.PendingSetupShown, nil)
	setup, _ := wantNewSetup(t, dir, e.p)
	run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
	if run.err != nil {
		t.Fatalf("abandon: %s", printable(run.err.Error()))
	}
	_, teardown, found := strings.Cut(run.out.String(), "so farcast cannot print it again\n")
	if !found || !strings.Contains(run.out.String(), "\n"+msgAbandonProject+"\n") {
		t.Fatal("the abandon does not print its project's line and its block")
	}
	for _, row := range []struct {
		name           string
		pasted         bool
		refused        []gcloudtest.Refusal
		complete, made bool
	}{
		{name: "a whole setup", pasted: true, complete: true, made: true},
		{name: "a refused billing link", pasted: true, made: true,
			refused: []gcloudtest.Refusal{{Verb: "billing projects link", Message: "PERMISSION_DENIED: the caller does not have permission"}}},
		{name: "a setup never pasted"},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := gcloudtest.New(t, gcloudtest.State{World: gcloudtest.NewUnmadeWorld(e.p.Project, testProjectNumber, newProjectBilling[0]),
				IAMNeedsItsAPI: true, Refusals: row.refused})
			if row.pasted {
				if res := f.Run(setup.Text, "y"); (res.Code == 0) != row.complete {
					t.Fatalf("the setup exited %d", res.Code)
				}
			}
			before := f.State().World
			res := f.Run(teardown, "y")
			after := f.State().World
			if (res.Code == 0) != row.complete || strings.Contains(res.Stdout, "\nTeardown complete.") != row.complete {
				t.Errorf("the teardown exited %d; want it complete: %t\n%s", res.Code, row.complete, printable(res.Stdout))
			}
			if after.Unmade == row.made || (after.Billing != "") != row.complete {
				t.Errorf("the project is there %t, linked to billing %t; want %t, %t", !after.Unmade, after.Billing != "", row.made, row.complete)
			}
			if !row.complete && before.Key() != after.Key() {
				t.Error("a teardown that stopped changed something")
			}
		})
	}
}

// The release of an instance whose setup made its project, by a whole run
// and by one that finishes an earlier one's: the generator's block, the same
// as for a project the operator named, the line about the project right
// above the teardown's, and in JSON the project and that the setup
// made it, as values.
func TestReleaseSaysThatTheProjectStays(t *testing.T) {
	setInteractive(t, false)
	for _, m := range m3b13bModes {
		for _, finishing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, finishing %t", m.name, finishing), func(t *testing.T) {
				r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
				named, err := releaseTeardownOf("atlas", r.record())
				if err != nil {
					stepFailed(t, "releaseTeardownOf", err)
				}
				r.edit(func(meta *config.InstanceMetadata) {
					meta.ProjectOrigin = config.ProjectFromSetup
					if finishing {
						meta.Status, meta.CloudDeleted = config.InstanceDeleting, true
					}
				})
				want := m3b13bWant(t, r.record())
				if named.Block != want.Text || named.SHA256 != want.SHA256 {
					t.Error("the block is another than for a project the operator named")
				}
				run := r.run(m.mode, "")
				if err := r.release(run, true, false); err != nil {
					t.Fatalf("release: %s", printable(err.Error()))
				}
				out := run.out.String()
				if m.mode == output.ModeJSON {
					m3b13bPrinted(t, "the result", m.mode, out, want)
					_, keys := m3b13bDecode(t, out)
					if string(keys["project"]) != `"proj-test1"` || string(keys["project_origin"]) != `"setup"` {
						t.Error("the JSON result does not name the project and that the setup made it")
					}
					return
				}
				tail := "  state:       removed\n" + msgTeardownProjectKept + "\n" + fmt.Sprintf(msgTeardownResult, want.SHA256) + "\n" + want.Text
				if !strings.HasSuffix(out, tail) {
					t.Error("the result does not end with the state, the project's line, the teardown's and the generator's block")
				}
			})
		}
	}
}

// The release's question says too that a project its setup made stays, beside
// what stays until the block's paste, with a pool and without one; a project
// the operator named has no such sentence.
func TestReleaseQuestionSaysThatTheProjectStays(t *testing.T) {
	for _, pool := range []bool{false, true} {
		named := (&releaseTeardown{pool: pool}).gateLine("atlas")
		made := (&releaseTeardown{pool: pool, ownProject: true}).gateLine("atlas")
		if made != named+msgTeardownGateProject || strings.Contains(named, "project its setup made") || !strings.HasPrefix(named, `instance "atlas"'s `) {
			t.Errorf("pool %t: the question says\n%s\nand of a project the operator named\n%s", pool, made, named)
		}
	}
}

// The check's answer to --new-project, in both outputs. It asks nothing of
// this machine's other records, so directories that cannot be listed, which
// refuse a check of --project, do not refuse it.
func TestInstallCheckOfANewProject(t *testing.T) {
	dir := vectorConfigDir(t)
	if err := os.Mkdir(dir.PendingDir(), 0o700); err != nil {
		stepFailed(t, "os.Mkdir", err)
	}
	if err := os.Chmod(dir.PendingDir(), 0o777); err != nil {
		stepFailed(t, "os.Chmod", err)
	}
	if _, code := runRouter(t, "--config", dir.Path(), "install", "--check", "--project", "proj-atlas"); code != 1 {
		t.Fatalf("a check of --project beside a pending/ anyone can write: exit %d; want 1", code)
	}
	got, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--check", "--new-project")
	if code != 0 || !bytes.Contains(got, []byte(`"check":{"project":{"verdict":"new","in_use":false}}`)) {
		t.Errorf("install --check --new-project: exit %d, or its verdict is not new alone", code)
	}
	human, code := runRouter(t, "--config", dir.Path(), "install", "--check", "--new-project")
	if want := "\nWhat you gave:\n  project:     a new project, which the setup makes in Google with an ID farcast draws\n"; code != 0 || !strings.Contains(string(human), want) {
		t.Errorf("install --check --new-project: exit %d, or it lacks %q", code, want)
	}
}
