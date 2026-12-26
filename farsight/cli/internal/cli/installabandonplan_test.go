//go:build unix

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// install --abandon --plan and --confirm (the install wizard's W4,
// docs/design/install-wizard-design.md §5.7). The plan says whole what
// --confirm then prints and what it erases from this machine; --confirm
// compares before it prints or removes anything; and what another farcast
// changes after that is refused in words that speak of no question. The
// --yes and the terminal's abandon are m3b14b_abandon_test.go's. Failures
// name fields and counts, never a drawn value.

// answeredAbandon runs atlas's abandon against dir in mode, answered m, with
// digest under --confirm, on a machine with no terminal.
func answeredAbandon(t *testing.T, dir config.Dir, mode output.Mode, m consentMode, digest string) m3b14bRun {
	t.Helper()
	setInteractive(t, false)
	out, errb := &m3b13bOut{}, &bytes.Buffer{}
	env := &Env{Out: out, Err: errb, In: strings.NewReader(""), Printer: &output.Printer{Mode: mode, Out: out, Err: errb},
		ConfigDir: dir, Verbose: true, Log: slog.New(slog.NewTextHandler(errb, nil))}
	return m3b14bRun{out: out, errb: errb, err: runAbandon(context.Background(), env, "atlas", m, digest)}
}

// plannedAbandon is atlas's --plan against dir: its bound and its digest. It
// fails t unless the plan went to stdout alone and changed nothing.
func plannedAbandon(t *testing.T, dir config.Dir) (plan.Bound, string) {
	t.Helper()
	before := treeOfNames(t, dir)
	run := answeredAbandon(t, dir, output.ModeJSON, consentPlan, "")
	if run.err != nil {
		t.Fatalf("--abandon --plan: %s", printable(run.err.Error()))
	}
	if run.errb.Len() != 0 {
		t.Errorf("--plan wrote %d bytes on stderr", run.errb.Len())
	}
	if !slices.Equal(before, treeOfNames(t, dir)) {
		t.Error("--plan wrote or removed something")
	}
	doc := printedDocument(t, []byte(run.out.String()))
	return decodedBound(t, doc), doc.Digest
}

// treeOfNames is every path under dir with its mode, size and time of
// change: treeOf without its reads, for a tree with files no one can read.
func treeOfNames(t *testing.T, dir config.Dir) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir.Path(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, fmt.Sprintf("%s %s %d %d", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		stepFailed(t, "filepath.WalkDir", err)
	}
	return out
}

// pendingFile is a path in atlas's pending entry.
func pendingFile(dir config.Dir, rel ...string) string {
	return filepath.Join(append([]string{dir.PendingDir(), "atlas"}, rel...)...)
}

// testPlanKey is a plan key in the shape config draws, for the entries whose
// plans must not name it.
func testPlanKey(t *testing.T) config.PlanKey {
	t.Helper()
	k, err := config.NewPlanKey(vectorDraws(11))
	if err != nil {
		stepFailed(t, "config.NewPlanKey", err)
	}
	return k
}

// abandonShape is one pending install an abandon can meet.
type abandonShape struct {
	name   string
	route  config.Route
	state  config.PendingState
	origin config.ProjectOrigin
	store  bool // its keys enrolled
	// left changes the entry once it is made.
	left func(t *testing.T, dir config.Dir)
	// roles is how many of the enrolled roles, the reader's first, the block
	// names; none is why there is no block.
	roles         int
	none          string
	partial       bool
	noYaml        bool
	googleMadeKey bool
	items         []string
}

func removed(rel ...string) func(t *testing.T, dir config.Dir) {
	return func(t *testing.T, dir config.Dir) {
		t.Helper()
		if err := os.RemoveAll(pendingFile(dir, rel...)); err != nil {
			t.Fatal("a file of the entry could not be removed")
		}
	}
}

func abandonShapes() []abandonShape {
	const (
		reader = plan.EraseReaderKeys
		writer = plan.EraseWriterKeys
		google = plan.EraseGoogleMadeKey
		entry  = plan.ErasePendingInstall
	)
	cert, made := config.RouteCertificate, config.RouteGoogleMadeKey
	return []abandonShape{
		{name: "whole at setup_shown", route: cert, state: config.PendingSetupShown, store: true, roles: 2, items: []string{reader, writer, entry}},
		{name: "whole at verified", route: cert, state: config.PendingVerified, store: true, roles: 2, items: []string{reader, writer, entry}},
		{name: "keys_made with its keys", route: cert, state: config.PendingKeysMade, store: true, roles: 2, items: []string{reader, writer, entry}},
		{name: "a project the setup makes", route: cert, state: config.PendingSetupShown, origin: config.ProjectFromSetup, store: true, roles: 2,
			items: []string{reader, writer, entry}},
		{name: "keys no account can read", route: cert, state: config.PendingSetupShown, store: true, roles: 2, left: func(t *testing.T, dir config.Dir) {
			for _, role := range []string{"reader", "writer"} {
				for _, key := range []string{"anchor.key", "leaf.key"} {
					m3b13bChmod(t, pendingFile(dir, "identity", role, key), 0)
				}
			}
		}, items: []string{reader, writer, entry}},
		{name: "widened to other accounts", route: cert, state: config.PendingVerified, store: true, roles: 2, left: func(t *testing.T, dir config.Dir) {
			for _, p := range []string{dir.PendingDir(), pendingFile(dir), pendingFile(dir, "identity"), pendingFile(dir, "identity", "reader")} {
				m3b13bChmod(t, p, 0o777)
			}
		}, items: []string{reader, writer, entry}},
		{name: "the writer's role gone", route: cert, state: config.PendingSetupShown, store: true, roles: 1, partial: true,
			left: removed("identity", "writer"), items: []string{reader, entry}},
		{name: "the reader's role gone", route: cert, state: config.PendingSetupShown, store: true, partial: true,
			left: removed("identity", "reader"), items: []string{writer, entry}},
		{name: "the writer's anchor gone", route: cert, state: config.PendingSetupShown, store: true, roles: 1, partial: true,
			left: removed("identity", "writer", "anchor.crt"), items: []string{reader, writer, entry}},
		{name: "every key gone once shown", route: cert, state: config.PendingSetupShown, partial: true, items: []string{entry}},
		{name: "never shown", route: cert, state: config.PendingKeysMade, none: plan.TeardownNeverShown, items: []string{entry}},
		{name: "fallback 3 before its key", route: made, state: config.PendingSetupShown, googleMadeKey: true, items: []string{entry}},
		{name: "fallback 3 with its key staged", route: made, state: config.PendingVerified, googleMadeKey: true, items: []string{google, entry}},
		{name: "its pending.yaml gone, its keys there", route: cert, state: config.PendingSetupShown, store: true, none: plan.TeardownIDsGone, noYaml: true,
			left: removed("pending.yaml"), items: []string{reader, writer, entry}},
		{name: "its pending.yaml gone, a key staged", route: made, state: config.PendingVerified, none: plan.TeardownIDsGone, noYaml: true,
			left: removed("pending.yaml"), items: []string{google, entry}},
		{name: "its pending.yaml gone and nothing left", route: cert, state: config.PendingSetupShown, none: plan.TeardownIDsGone, noYaml: true,
			left: removed("pending.yaml"), items: []string{entry}},
	}
}

// made makes s in n config directories, the same entry in each, holding a
// plan key.
func (s abandonShape) made(t *testing.T, n int) (m3b14bEntry, []config.Dir) {
	t.Helper()
	dir := m3b14bDir(t)
	e := m3b14bMade(t, dir, s.route, s.state, s.store)
	e.p.PlanKey, e.p.ProjectOrigin = testPlanKey(t), s.origin
	if err := dir.SavePending("atlas", e.p); err != nil {
		stepFailed(t, "dir.SavePending", err)
	}
	dirs := []config.Dir{dir}
	for len(dirs) < n {
		to := config.Dir(filepath.Join(t.TempDir(), "copy"))
		m3b14fix2CopyTree(t, dir.Path(), to.Path())
		dirs = append(dirs, to)
	}
	if s.left != nil {
		for _, d := range dirs {
			s.left(t, d)
		}
	}
	return e, dirs
}

// Each shape's plan is its bound and no more: the entry's target, or none
// where its pending.yaml is gone and never a zero time; the generator's
// block, or why there is none; what is erased; the notice where the setup
// makes the project; and no identity route, since no writer opens. --confirm
// with its digest then prints, with no terminal, byte for byte what --yes
// prints of the same entry, the plan's block and its words for none
// included, says nothing on stderr, and leaves nothing of the entry. The
// human plan holds the block's lines and digest and never the block. None
// of it names the project's number, the plan key, the condition's title or
// the config directory.
func TestAbandonPlanIsWhatConfirmDoes(t *testing.T) {
	for _, s := range abandonShapes() {
		t.Run(s.name, func(t *testing.T) {
			usePlanVectorStamp(t)
			e, dirs := s.made(t, 5)
			dir := dirs[0]
			b, digest := plannedAbandon(t, dir)

			want := plan.Bound{Protocol: plan.Protocol, FarCast: plan.Stamp(vectorStamp), Command: "install", Instance: "atlas",
				Options: []plan.Option{{Flag: "abandon", Value: "true"}}, ClusterIdentity: "none"}
			teardown := plan.TeardownFact{Type: "teardown", None: s.none, Partial: s.partial}
			erase := plan.EraseFact{Type: "erase", Items: s.items}
			var block *setupblock.Block
			if s.none == "" {
				g := m3b14bWant(t, e, e.ids[:s.roles])
				block = &g
				teardown.Block, teardown.SHA256 = g.Text, g.SHA256
			}
			if !s.noYaml {
				want.Target = plan.Target{Provider: "gke", Project: m3b14bProject, Region: "us-central1", Cluster: "farcast-atlas", CreatedAt: "2026-12-18T09:00:00Z"}
				teardown.ProjectOrigin, erase.State = "given", string(s.state)
			}
			facts := []plan.Fact{teardown, erase}
			if s.origin == config.ProjectFromSetup {
				facts[0] = func() plan.Fact { teardown.ProjectOrigin = "setup"; return teardown }()
				facts = append(facts, plan.NoticeFact{Type: "notice", Text: msgAbandonPlanProject})
			}
			want.Facts = facts
			sameBound(t, b, want)

			before := treeOfNames(t, dir)
			human := answeredAbandon(t, dir, output.ModeHuman, consentPlan, "")
			if human.err != nil || human.errb.Len() != 0 {
				t.Fatalf("the human plan = %s, %d bytes on stderr", printable(errString(human.err)), human.errb.Len())
			}
			if !slices.Equal(before, treeOfNames(t, dir)) {
				t.Error("the human plan wrote or removed something")
			}
			text := human.out.String()
			if !strings.Contains(text, "\ndigest: "+digest+"\n") {
				t.Error("the human plan has another digest than the JSON's")
			}
			if block != nil {
				if !strings.Contains(text, fmt.Sprintf("a block of %d line(s), sha256 %s", strings.Count(block.Text, "\n"), block.SHA256)) {
					t.Error("the human plan does not give the block's lines and digest")
				}
				for line := range strings.Lines(block.Text) {
					if len(line) > 20 && strings.Contains(text, strings.TrimSpace(line)) {
						t.Fatal("the human plan prints a line of the block")
					}
				}
			}

			never := m3b14bNever(t, dir, e)
			never["the plan key"] = string(e.p.PlanKey)
			var said []string
			for i, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
				yesDir, confirmDir := dirs[1+2*i], dirs[2+2*i]
				yes := answeredAbandon(t, yesDir, mode, consentYes, "")
				run := answeredAbandon(t, confirmDir, mode, consentConfirm, digest)
				if yes.err != nil || run.err != nil {
					t.Fatalf("--yes = %s, --confirm = %s", printable(errString(yes.err)), printable(errString(run.err)))
				}
				if run.out.String() != yes.out.String() {
					t.Error("--confirm does not print what --yes prints")
				}
				if run.errb.Len() != 0 {
					t.Errorf("--confirm wrote %d bytes on stderr", run.errb.Len())
				}
				none := map[string]string{plan.TeardownNeverShown: msgAbandonNoBlock, plan.TeardownIDsGone: msgAbandonNoYaml}[s.none]
				if s.noYaml && len(s.items) > 1 {
					none = msgAbandonNoYamlKeys
				}
				if s.origin != config.ProjectFromSetup || mode == output.ModeJSON {
					m3b14bPrinted(t, mode, run.out.String(), block, s.partial, s.googleMadeKey, none)
				} else if !strings.HasSuffix(run.out.String(), "\n"+teardown.Block) {
					t.Error("--confirm does not end with the plan's block")
				}
				m3b14bGone(t, confirmDir)
				said = append(said, run.out.String())
			}
			all := text + strings.Join(said, "")
			for what, v := range never {
				if strings.Contains(all, v) {
					t.Errorf("a plan or its result names %s", what)
				}
			}
		})
	}
}

// sameBound fails t unless got is want, naming the parts that differ and
// none of their values.
func sameBound(t *testing.T, got, want plan.Bound) {
	t.Helper()
	if got.Protocol != want.Protocol || got.FarCast != want.FarCast || got.Command != want.Command || got.Instance != want.Instance ||
		got.ClusterIdentity != want.ClusterIdentity || !slices.Equal(got.Options, want.Options) || len(got.Blocked) != 0 {
		t.Errorf("the plan is of %q on %q, cluster identity %q, %d options, %d blocks; want install --abandon alone, blocked by nothing",
			got.Command, got.Instance, got.ClusterIdentity, len(got.Options), len(got.Blocked))
	}
	if got.Target != want.Target {
		t.Error("the plan's target is not the entry's")
	}
	if len(got.Facts) != len(want.Facts) {
		t.Fatalf("the plan has %d facts; want %d", len(got.Facts), len(want.Facts))
	}
	for i := range want.Facts {
		if g, w := fmt.Sprintf("%+v", factValue(got.Facts[i])), fmt.Sprintf("%+v", factValue(want.Facts[i])); g != w {
			t.Errorf("fact %d is not the %T wanted", i, factValue(want.Facts[i]))
		}
	}
}

// The plan's last line, run as it is printed, does what the plan says.
func TestAbandonPlansOwnLineConfirmsIt(t *testing.T) {
	dir := m3b14bDir(t)
	e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
	// Begun now: the router warns on stderr of an entry a week old.
	savedAs(func(p *config.Pending) { p.CreatedAt = time.Now().UTC() })(t, dir)
	text, stderr, code := farcastIn(t, dir, "install", "--name", "atlas", "--abandon", "--plan")
	if code != 0 || stderr != "" {
		t.Fatalf("--abandon --plan: exit %d, %q", code, printable(stderr))
	}
	_, line, found := strings.Cut(text, "To do exactly this: ")
	if !found || !strings.Contains(line, " install --name atlas --abandon --confirm sha256:") {
		t.Fatal("the plan does not end with the line that confirms it")
	}
	stdout, stderr, code := runLine(strings.Fields(line))
	if code != 0 || stderr != "" {
		t.Fatalf("the plan's line: exit %d, %q", code, printable(stderr))
	}
	want := m3b14bWant(t, e, e.ids)
	m3b14bPrinted(t, output.ModeHuman, stdout, &want, false, false, "")
	m3b14bGone(t, dir)
}

// changedEntry is one change of a pending install after its plan.
type changedEntry struct {
	name  string
	route config.Route
	act   func(t *testing.T, dir config.Dir)
}

// savedAs is a change of the entry's pending.yaml.
func savedAs(edit func(p *config.Pending)) func(t *testing.T, dir config.Dir) {
	return func(t *testing.T, dir config.Dir) {
		t.Helper()
		p, err := dir.LoadPending("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadPending", err)
		}
		edit(p)
		if err := dir.SavePending("atlas", p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
	}
}

// renamedIn puts what make gives at pending/atlas, the entry moved aside.
func renamedIn(make func(t *testing.T, dir config.Dir) string) func(t *testing.T, dir config.Dir) {
	return func(t *testing.T, dir config.Dir) {
		t.Helper()
		in, entry := make(t, dir), pendingFile(dir)
		if os.Rename(entry, entry+".away") != nil || os.Rename(in, entry) != nil {
			t.Fatal("the renames could not be made")
		}
	}
}

// anotherAtlas is a pending install of the same name with IDs and keys of
// its own, beside the first.
func anotherAtlas(t *testing.T, dir config.Dir) string {
	t.Helper()
	other := m3b14bDir(t)
	m3b14bMade(t, other, config.RouteCertificate, config.PendingSetupShown, true)
	to := pendingFile(dir) + ".other"
	m3b14fix2CopyTree(t, pendingFile(other), to)
	return to
}

// Whatever changed of the entry since its plan is plan_changed in
// confirmPlan's own words, exit 1, before anything is printed: nothing is on
// stdout, nothing is removed, and the refusal names the two digests and
// nothing of the entry. So is a digest that was never this plan's.
func TestAbandonConfirmComparesBeforeItPrints(t *testing.T) {
	cert, made := config.RouteCertificate, config.RouteGoogleMadeKey
	rows := []changedEntry{
		{"another digest", cert, nil},
		{"the state", cert, savedAs(func(p *config.Pending) { p.State, p.ProjectNumber = config.PendingVerified, testProjectNumber })},
		{"the region", cert, savedAs(func(p *config.Pending) { p.Region = "europe-west4" })},
		{"the project", cert, savedAs(func(p *config.Pending) { p.Project = "proj-other1" })},
		{"whose the project is", cert, savedAs(func(p *config.Pending) { p.ProjectOrigin = config.ProjectFromSetup })},
		{"when it began", cert, savedAs(func(p *config.Pending) { p.CreatedAt = p.CreatedAt.Add(time.Second) })},
		{"a drawn account", cert, savedAs(func(p *config.Pending) {
			p.Draw.NodeAccount = m3b14bPending(t, "atlas", cert, config.PendingSetupShown).Draw.NodeAccount
		})},
		{"the writer's role lost", cert, removed("identity", "writer")},
		{"the keys made again", cert, func(t *testing.T, dir config.Dir) {
			other := anotherAtlas(t, dir)
			removed("identity")(t, dir)
			if err := os.Rename(filepath.Join(other, "identity"), pendingFile(dir, "identity")); err != nil {
				t.Fatal("the keys could not be put in place")
			}
		}},
		{"its pending.yaml gone", cert, removed("pending.yaml")},
		{"another install's entry in its place", cert, renamedIn(anotherAtlas)},
		{"the staged key gone", made, removed("credentials.yaml")},
	}
	for _, row := range rows {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(row.name+" "+map[output.Mode]string{output.ModeHuman: "human", output.ModeJSON: "json"}[mode], func(t *testing.T) {
				dir := m3b14bDir(t)
				state := config.PendingSetupShown
				if row.route == made {
					state = config.PendingVerified
				}
				e := m3b14bMade(t, dir, row.route, state, true)
				_, given := plannedAbandon(t, dir)
				now := given
				if row.act == nil {
					given = sampleDigest
				} else {
					row.act(t, dir)
					_, now = plannedAbandon(t, dir)
				}
				if now == given {
					t.Fatal("the plan binds nothing of the change")
				}
				abandonAfterCompare = func() { t.Error("the abandon went on past a digest that is not its plan's") }
				t.Cleanup(func() { abandonAfterCompare = nil })
				before := treeOf(t, dir.Path())
				run := answeredAbandon(t, dir, mode, consentConfirm, given)
				if run.err == nil || run.err.Error() != planChanged(now, given).Error() {
					t.Fatalf("--confirm = %s; want confirmPlan's refusal", printable(errString(run.err)))
				}
				if k := kindOf(classified(run.err)); k != kindPlanChanged || exitCodeOf(run.err) != 1 {
					t.Errorf("it is kind %s, exit %d; want %s, 1", k, exitCodeOf(run.err), kindPlanChanged)
				}
				if run.out.String() != "" || run.errb.Len() != 0 {
					t.Errorf("it printed %d bytes on stdout and %d on stderr", len(run.out.String()), run.errb.Len())
				}
				for what, v := range m3b14bSecrets(t, e) {
					if strings.Contains(run.err.Error(), v) {
						t.Errorf("the refusal names %s", what)
					}
				}
				sameTree(t, "a refused --confirm", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// What changes between the comparison and the print is what the re-read
// finds: a record saved, the entry changed or gone, its pending.yaml gone,
// or another directory in its place, a copy of it included. It is
// install_state, in words that speak of no question, with nothing printed
// or removed.
func TestAbandonMovedAfterItsPlanWasCompared(t *testing.T) {
	for _, row := range []changedEntry{
		{"a record saved", config.RouteCertificate, m3b14bRecord},
		{"the state", config.RouteCertificate, savedAs(func(p *config.Pending) { p.State, p.ProjectNumber = config.PendingVerified, testProjectNumber })},
		{"its pending.yaml gone", config.RouteCertificate, removed("pending.yaml")},
		{"the entry gone", config.RouteCertificate, removed()},
		{"another install's entry in its place", config.RouteCertificate, renamedIn(anotherAtlas)},
		{"a copy of it in its place", config.RouteGoogleMadeKey, renamedIn(func(t *testing.T, dir config.Dir) string {
			m3b14fix2CopyTree(t, pendingFile(dir), pendingFile(dir)+".copy")
			return pendingFile(dir) + ".copy"
		})},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, row.route, config.PendingSetupShown, true)
			_, digest := plannedAbandon(t, dir)
			var after map[string]string
			abandonAfterCompare = func() {
				row.act(t, dir)
				after = treeOf(t, dir.Path())
			}
			t.Cleanup(func() { abandonAfterCompare = nil })
			run := answeredAbandon(t, dir, output.ModeHuman, consentConfirm, digest)
			if after == nil {
				t.Fatal("the plan was not compared")
			}
			if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonMoved, "atlas", "atlas") {
				t.Fatalf("--confirm = %s; want msgAbandonMoved", printable(errString(run.err)))
			}
			if strings.Contains(run.err.Error(), "question") || strings.Contains(run.err.Error(), "asks") {
				t.Error("the refusal speaks of a question --confirm never asked")
			}
			if k := kindOf(classified(run.err)); k != kindInstallState || exitCodeOf(run.err) != 1 {
				t.Errorf("it is kind %s, exit %d; want %s, 1", k, exitCodeOf(run.err), kindInstallState)
			}
			if run.out.String() != "" || run.errb.Len() != 0 {
				t.Errorf("it printed %d bytes on stdout and %d on stderr", len(run.out.String()), run.errb.Len())
			}
			for what, v := range m3b14bSecrets(t, e) {
				if strings.Contains(run.err.Error(), v) {
					t.Errorf("the refusal names %s", what)
				}
			}
			sameTree(t, "a moved abandon", after, treeOf(t, dir.Path()))
		})
	}
}

// After the print --confirm is every other abandon: another farcast's
// hand-off is msgAbandonRacedAfter with the block already on stdout, and an
// erase that fails is a warning, exit 0.
func TestConfirmedAbandonAfterItsPrint(t *testing.T) {
	t.Run("a record saved", func(t *testing.T) {
		dir := m3b14bDir(t)
		e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
		_, digest := plannedAbandon(t, dir)
		abandonAfterPrint = func() { m3b14bRecord(t, dir) }
		t.Cleanup(func() { abandonAfterPrint = nil })
		run := answeredAbandon(t, dir, output.ModeHuman, consentConfirm, digest)
		if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonRacedAfter, "atlas", "atlas") {
			t.Fatalf("--confirm = %s; want msgAbandonRacedAfter", printable(errString(run.err)))
		}
		want := m3b14bWant(t, e, e.ids)
		m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, false, "")
	})
	t.Run("the erase fails", func(t *testing.T) {
		m3b13bNotRoot(t)
		dir := m3b14bDir(t)
		e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
		m3b13bChmod(t, pendingFile(dir, "identity"), 0o500)
		_, digest := plannedAbandon(t, dir)
		run := answeredAbandon(t, dir, output.ModeHuman, consentConfirm, digest)
		if run.err != nil || run.errb.String() != fmt.Sprintf(msgAbandonLeft, "atlas", "permission denied", "atlas")+"\n" {
			t.Fatalf("--confirm = %s; want msgAbandonLeft and no error", printable(errString(run.err)))
		}
		want := m3b14bWant(t, e, e.ids)
		m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, false, "")
	})
}

// What an abandon refuses today it refuses under --plan and under --confirm,
// of its own kind and in its own words, before any plan is made: no digest
// is printed, none is compared, and nothing changes.
func TestAbandonRefusesBeforeItPlans(t *testing.T) {
	for _, row := range []struct {
		name  string
		setup func(t *testing.T, dir config.Dir)
		words string
		kind  string
	}{
		{"no entry", func(*testing.T, config.Dir) {}, fmt.Sprintf(msgAbandonNoPending, "atlas"), kindNotFound},
		{"a record", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingVerified, true)
			m3b14bRecord(t, dir)
		}, "instance \"atlas\" is recorded on this machine, and --abandon acts on a pending install alone; nothing was removed: " +
			"'farcast release atlas' at a terminal, or with --yes, releases it and deletes the cluster of its name if one is there, " +
			"and first finishes the install's hand-off where that did not finish", kindInstallState},
		{"a device add", func(t *testing.T, dir config.Dir) {
			p := m3b14bPending(t, "atlas", config.RouteCertificate, config.PendingSetupShown)
			p.Kind = config.PendingDeviceAdd
			if err := dir.CreatePending("atlas", p); err != nil {
				stepFailed(t, "dir.CreatePending", err)
			}
		}, fmt.Sprintf(msgAbandonDeviceAdd, "atlas", "atlas"), kindInstallState},
		{"a pending.yaml that does not parse", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			if err := os.WriteFile(pendingFile(dir, "pending.yaml"), []byte("kind: [install\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "instance \"atlas\"'s pending install cannot be read (", kindRecordUnreadable},
		{"a link in place of identity", func(t *testing.T, dir config.Dir) {
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			moved := filepath.Join(t.TempDir(), "identity")
			if os.Rename(pendingFile(dir, "identity"), moved) != nil || os.Symlink(moved, pendingFile(dir, "identity")) != nil {
				t.Fatal("the link could not be made")
			}
		}, fmt.Sprintf(msgAbandonUnsafe, "atlas", m3b14fix2Unsafe), kindRecordUnreadable},
	} {
		for _, m := range []consentMode{consentPlan, consentConfirm} {
			t.Run(row.name+map[consentMode]string{consentPlan: " --plan", consentConfirm: " --confirm"}[m], func(t *testing.T) {
				dir := m3b14bDir(t)
				row.setup(t, dir)
				before := treeOf(t, dir.Path())
				run := answeredAbandon(t, dir, output.ModeHuman, m, sampleDigest)
				if run.err == nil || !strings.HasPrefix(run.err.Error(), row.words) {
					t.Fatalf("it is refused with %s; want %s", printable(errString(run.err)), printable(row.words))
				}
				if k := kindOf(classified(run.err)); k != row.kind || exitCodeOf(run.err) != 1 {
					t.Errorf("it is kind %s, exit %d; want %s, 1", k, exitCodeOf(run.err), row.kind)
				}
				if run.out.String() != "" || run.errb.Len() != 0 || strings.Contains(run.err.Error(), "sha256:") {
					t.Error("a refusal printed, or names a digest")
				}
				sameTree(t, "a refused abandon", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// What the erase takes, by the names in the store: a role's directory whole
// or not, one staged or set aside by a renewal, and one still being written
// when its command stopped each count as that role's keys, and nothing else
// does. A store that cannot be listed counts as both, as the erase tries it
// all; no store holds none.
func TestAbandonErasesByName(t *testing.T) {
	const reader, writer, google, entry = "reader_keys", "writer_keys", "google_made_key", "pending_install"
	for _, row := range []struct {
		name    string
		holds   []string
		mode    fs.FileMode
		keyFile bool
		items   []string
	}{
		{"nothing", nil, 0o700, false, []string{entry}},
		{"both", []string{"reader", "writer"}, 0o700, false, []string{reader, writer, entry}},
		{"the writer's staged", []string{"writer.next"}, 0o700, false, []string{writer, entry}},
		{"the reader's set aside", []string{"reader.old"}, 0o700, true, []string{reader, google, entry}},
		{"the reader's half made", []string{".tmp-reader-0011aabb"}, 0o700, false, []string{reader, entry}},
		{"another name", []string{"readers", "notes"}, 0o700, false, []string{entry}},
		{"widened", []string{"reader", "writer"}, 0o777, false, []string{reader, writer, entry}},
		{"not to be listed", []string{"notes"}, 0, false, []string{reader, writer, entry}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if row.mode == 0 {
				m3b13bNotRoot(t)
			}
			dir := m3b14bDir(t)
			m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, false)
			idDir := pendingFile(dir, "identity")
			if err := os.Mkdir(idDir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range row.holds {
				if err := os.Mkdir(filepath.Join(idDir, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			m3b13bChmod(t, idDir, row.mode)
			root, err := dir.OpenPendingEntryToRemove("atlas")
			if err != nil {
				stepFailed(t, "dir.OpenPendingEntryToRemove", err)
			}
			t.Cleanup(func() { _ = root.Close() })
			store, present, err := openPendingStoreToRemove(dir, "atlas", root)
			if err != nil || !present {
				t.Fatalf("the store did not open (%t): %s", present, printable(errString(err)))
			}
			if got := abandonErases(store, row.keyFile); !slices.Equal(got, row.items) {
				t.Errorf("it erases %q; want %q", got, row.items)
			}
		})
	}
	if got := abandonErases(nil, false); !slices.Equal(got, []string{entry}) {
		t.Errorf("with no store it erases %q", got)
	}
}
