package cli

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
	"github.com/sofmon/farcast/planck"
)

// install from the paste, end to end (ADR 0024 M3b.14, builder C: T-C1 and
// T-C3): the setup install prints is setupblock's own, run under the fake
// gcloud as an Owner's paste would run; the line it prints, given back at
// install's prompt, verifies against what the paste made, and the install
// goes on to its cluster. And a setup shown with --setup-only is shown
// again, byte for byte, with no new key or draw (H4).

// m3b14cLine is the setup line p's block prints with number: on the
// certificate route its pool and both providers, on fallback 3 neither.
func m3b14cLine(t *testing.T, p *config.Pending, number string) string {
	t.Helper()
	l := setupblock.SetupLine{Project: p.Project, Number: number, ReaderAccount: p.Draw.ReaderAccount,
		WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}
	if p.Route == config.RouteCertificate {
		l.Pool, l.ReaderProvider, l.WriterProvider = p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider
	}
	line, err := l.Line()
	if err != nil {
		stepFailed(t, "SetupLine.Line", err)
	}
	return line
}

// m3b14cInstance is p's coordinates as setupblock renders them.
func m3b14cInstance(p *config.Pending) setupblock.Instance {
	inst := setupblock.Instance{Project: p.Project, ReaderAccount: p.Draw.ReaderAccount, WriterAccount: p.Draw.WriterAccount,
		NodeAccount: p.Draw.NodeAccount, ConditionTitle: p.Draw.ConditionTitle, BucketPrefix: datasphere.BucketNamePrefix}
	if p.Route == config.RouteCertificate {
		inst.Pool = p.Draw.Pool
	}
	return inst
}

// m3b14cWantSetup is the generator's setup block for name's pending install
// in dir, as install renders it: on the certificate route Setup, from the
// pending store's certificates, each role with the provider drawn for it;
// on fallback 3 GoogleMadeKey.
func m3b14cWantSetup(t *testing.T, dir config.Dir, name string) (*config.Pending, setupblock.Block) {
	t.Helper()
	p, err := dir.LoadPending(name)
	if err != nil {
		stepFailed(t, "dir.LoadPending", err)
	}
	if p.Route != config.RouteCertificate {
		b, err := setupblock.GoogleMadeKey(m3b14cInstance(p))
		if err != nil {
			stepFailed(t, "setupblock.GoogleMadeKey", err)
		}
		return p, b
	}
	idDir, err := dir.PendingIdentityDir(name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, err := devicekey.Open(idDir)
	if err != nil {
		stepFailed(t, "devicekey.Open", err)
	}
	var dev setupblock.Device
	for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
		c, err := store.CurrentCertificates(r)
		if err != nil {
			stepFailed(t, "store.CurrentCertificates", err)
		}
		provider := p.Draw.ReaderProvider
		if r == devicekey.Writer {
			provider = p.Draw.WriterProvider
		}
		dev.Roles = append(dev.Roles, setupblock.Anchor{Role: r, Provider: provider, RoleID: c.ID(), AnchorDER: c.AnchorDER()})
	}
	b, err := setupblock.Setup(m3b14cInstance(p), dev)
	if err != nil {
		stepFailed(t, "setupblock.Setup", err)
	}
	return p, b
}

// m3b14cPastedLine runs block as an Owner's paste would, against a fake
// gcloud holding a world of m3b14cProject and testProjectNumber, its one
// question answered yes; and returns the fake and the setup line it
// printed, checked against p.
func m3b14cPastedLine(t *testing.T, block string, p *config.Pending) (*gcloudtest.Fake, string) {
	t.Helper()
	f := gcloudtest.New(t, gcloudtest.State{World: gcloudtest.NewWorld(m3b14cProject, testProjectNumber)})
	res := f.Run(block, "y")
	if res.Code != 0 {
		t.Fatalf("the block exited %d after %d questions, printing %d lines and %d on stderr",
			res.Code, res.Prompts, pasteLineCount(res.Stdout), pasteLineCount(res.Stderr))
	}
	want := wantOfPending(p).line
	for _, l := range strings.Split(res.Stdout, "\n") {
		if line, err := setupblock.CheckSetupLine(l, want); err == nil && line.Number == testProjectNumber {
			return f, l
		}
	}
	t.Fatalf("the block printed no setup line that checks, in %d lines", pasteLineCount(res.Stdout))
	return nil, ""
}

// m3b14cTerminal is one interactive install run against dir: its stdin a
// pipe the test answers on, its stdout and stderr synchronized buffers the
// test polls, and its end.
type m3b14cTerminal struct {
	in       *io.PipeWriter
	out, err *m3b13bOut
	done     chan error
}

// m3b14cAtTerminal starts cmd in a terminal (setInteractive, which the
// caller sets) against dir, in human output.
func m3b14cAtTerminal(t *testing.T, dir config.Dir, cmd *installCommand) *m3b14cTerminal {
	t.Helper()
	pr, pw := io.Pipe()
	r := &m3b14cTerminal{in: pw, out: &m3b13bOut{}, err: &m3b13bOut{}, done: make(chan error, 1)}
	env := &Env{Out: r.out, Err: r.err, In: pr, Printer: &output.Printer{Mode: output.ModeHuman, Out: r.out, Err: r.err},
		Config: &config.Config{}, ConfigDir: dir}
	go func() {
		err := cmd.Run(context.Background(), env, nil)
		_ = pr.Close()
		r.done <- err
	}()
	t.Cleanup(func() { _ = pw.Close() })
	return r
}

// waitStderr waits up to a minute for the run's stderr to hold s, failing
// t if the run ends or the minute passes first.
func (r *m3b14cTerminal) waitStderr(t *testing.T, s string) {
	t.Helper()
	r.waitCount(t, s, 1)
}

// waitCount waits up to a minute for the run's stderr to hold s n times,
// failing t if the run ends or the minute passes first.
func (r *m3b14cTerminal) waitCount(t *testing.T, s string, n int) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for strings.Count(r.err.String(), s) < n {
		select {
		case err := <-r.done:
			r.done <- err
			t.Fatalf("install ended (%s) before it asked %q", m3b9dSaid(err), s)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("install did not ask %q within a minute", s)
		}
	}
}

// answer writes s and a newline to the run's stdin.
func (r *m3b14cTerminal) answer(t *testing.T, s string) {
	t.Helper()
	if _, err := io.WriteString(r.in, s+"\n"); err != nil {
		t.Fatal("the answer could not be written to install's stdin")
	}
}

// end waits up to a minute for the run's end.
func (r *m3b14cTerminal) end(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(time.Minute):
		t.Fatal("install did not end within a minute")
	}
	return nil
}

// mintingProvider is a fakeProvider opened with cfg, whose Validate,
// ReadCluster and CreateCluster each mint a token from cfg's source and note,
// by the federation fake's count of the registry-scoped tokens it issued,
// whose account it was minted for. With since, which the providers of one
// test share, that is the account a token was minted for since the call
// before it, so a caller that asks its source for the token first is seen
// too. A stored key's source is never asked, for it would ask Google.
type mintingProvider struct {
	*fakeProvider
	cfg   planck.Config
	fed   *kubetest.Federation
	mu    *sync.Mutex
	seen  *[]string
	since *map[string]int
}

// registryTokens is how many registry-scoped tokens fed issued, per email.
func registryTokens(fed *kubetest.Federation) map[string]int {
	out := map[string]int{}
	scopes := strings.Join(kube.ScopesRegistry.List(), " ")
	for _, sa := range fed.ServiceAccountTokens() {
		if strings.Join(sa.Scopes, " ") == scopes {
			out[sa.Email]++
		}
	}
	return out
}

func (p *mintingProvider) mint(ctx context.Context, call string) {
	before := registryTokens(p.fed)
	if p.since != nil {
		before = *p.since
	}
	who := "no token"
	if role, ok := p.cfg.Tokens.(*kube.RoleTokens); ok && !role.Federated() {
		// A stored key's source mints at Google and nowhere else, so it is
		// noted and not asked: no test sends a request there.
		who = "a stored key"
	} else if p.cfg.Tokens != nil {
		if _, _, err := p.cfg.Tokens.Token(ctx); err != nil {
			who = "a refused mint"
		}
	}
	for email, n := range registryTokens(p.fed) {
		if n > before[email] {
			who = email
		}
	}
	p.mu.Lock()
	if p.since != nil {
		*p.since = registryTokens(p.fed)
	}
	*p.seen = append(*p.seen, call+" "+who)
	p.mu.Unlock()
}

func (p *mintingProvider) Validate(ctx context.Context) error {
	p.mint(ctx, "Validate")
	return p.fakeProvider.Validate(ctx)
}

func (p *mintingProvider) ReadCluster(ctx context.Context, spec planck.ClusterSpec) (planck.ClusterFinding, error) {
	p.mint(ctx, "ReadCluster")
	return p.fakeProvider.ReadCluster(ctx, spec)
}

func (p *mintingProvider) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	p.mint(ctx, "CreateCluster")
	return p.answering(p.fakeProvider.CreateCluster(ctx, spec))
}

// T-C1, TestInstallFromThePaste (PLAN:862-866; S1, S4c, R19): a fresh
// install at a terminal prints its setup, whose block is setupblock's own
// at column 0; that block, run under the fake gcloud, prints the line; the
// line at install's prompt, then a yes at the question, verify the
// enrolment against what the paste made and make the whole FarCast. Every
// open of planck's hands it a token source and no key; its calls up to
// CreateCluster are the reader account's and that is the writer account's;
// the cluster is made with the node account. The record holds §3.6's identity
// and the reader under its email, granted; identity/ is 0700 in the instance,
// with no credentials.yaml and no pending entry left; one Enrol made the
// keys, and msgVerified is said.
func TestInstallFromThePaste(t *testing.T) {
	made := countEnrols(t)
	var configs []planck.Config
	rig := terminalRig(t, func(r *planRig) string {
		prov := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
		since := map[string]int{}
		planck.Register(prov, func(c planck.Config) (planck.Provider, error) {
			r.mu.Lock()
			configs = append(configs, c)
			r.mu.Unlock()
			return &mintingProvider{fakeProvider: r.fp, cfg: c, fed: r.fed, mu: r.mu, seen: r.seen, since: &since}, nil
		})
		return prov
	})
	dir, fed, fp := rig.dir, rig.fed, rig.fp

	run := m3b14cAtTerminal(t, dir, withParts(t, &installCommand{name: "atlas", provider: rig.prov, project: m3b14cProject, region: "us-central1", costLimit: 50}))
	run.waitStderr(t, msgLinePrompt+": ")
	p, block := m3b14cWantSetup(t, dir, "atlas")
	out := run.out.String()
	if !strings.Contains(out, "\n\n"+block.Text) || !strings.Contains(out, "(sha256 "+block.SHA256+")") {
		t.Fatal("stdout does not hold setupblock's own block at column 0, with its digest")
	}
	f, line := m3b14cPastedLine(t, block.Text, p)
	loadPaste(t, fed, f.State().World, p.Draw.Pool, pasteLoad{})
	run.answer(t, line)
	run.waitStderr(t, msgAskPrompt+": ")
	run.answer(t, "y")
	if err := run.end(t); err != nil {
		t.Fatalf("install: %s", m3b9dSaid(err))
	}

	readerEmail, _ := config.ServiceAccountEmail(p.Draw.ReaderAccount, p.Project)
	writerEmail, _ := config.ServiceAccountEmail(p.Draw.WriterAccount, p.Project)
	nodeEmail, _ := config.ServiceAccountEmail(p.Draw.NodeAccount, p.Project)
	for _, c := range configs {
		if c.Tokens == nil || len(c.Credentials) != 0 || c.Ambient {
			t.Error("planck was opened with something other than a token source alone")
		}
	}
	calls := rig.calls()
	create := slices.Index(calls, "CreateCluster "+writerEmail)
	if create < 1 || slices.ContainsFunc(calls[:create], func(c string) bool { return !strings.HasSuffix(c, " "+readerEmail) }) {
		t.Errorf("planck was not asked as the reader up to the cluster's create, and for that as the writer (%d calls)", len(calls))
	}
	if fp.created == nil || fp.created.NodeServiceAccount != nodeEmail {
		t.Error("the cluster was not created with the instance's node account")
	}
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	id := meta.Identity
	if id == nil || id.ProjectNumber != testProjectNumber || id.Pool != p.Draw.Pool || id.WriterAccount != p.Draw.WriterAccount ||
		rolesOf(id)[0] != "reader=certificate" || rolesOf(id)[1] != "writer=certificate" {
		t.Error("the record does not hold the pending install's identity on the certificate route")
	}
	if meta.Reader == nil || meta.Reader.Email != readerEmail || meta.Reader.GrantedAt.IsZero() || len(missingParts(meta)) != 0 {
		t.Error("the reader is not recorded under its email and granted, or a part of the FarCast is missing")
	}
	assertPerm(t, filepath.Join(dir.InstancePath("atlas"), "identity"), 0o700)
	if _, err := os.Lstat(filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a credentials.yaml is in the instance")
	}
	pendingGone(t, dir, "atlas")
	if made() != 1 {
		t.Errorf("%d Enrols; want one", made())
	}
	if !strings.Contains(run.err.String(), "Verified: both roles' tokens after 0s, both providers read back after 0s.\n") {
		t.Errorf("stderr does not say the setup verified:\n%s", printable(run.err.String()))
	}
	// Both enrolment windows were closed once verified was recorded, so no
	// marker moved into the instance with the keys.
	for _, role := range []string{"reader", "writer"} {
		if _, err := os.Lstat(filepath.Join(dir.InstancePath("atlas"), "identity", role, "enrolling")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the %s's enrolment window is still open in the instance", role)
		}
	}
	// The entry's plan key went with it (the wizard's W4): neither stream
	// printed it, and no file under the config directory holds it.
	if key := string(p.PlanKey); key == "" {
		t.Error("the pending install had no plan key")
	} else {
		if strings.Contains(run.out.String(), key) || strings.Contains(run.err.String(), key) {
			t.Error("the install printed its plan key")
		}
		for path, content := range treeOf(t, dir.Path()) {
			if strings.Contains(content, key) {
				t.Errorf("%s holds the plan key after the hand-off", path)
			}
		}
	}
}

// T-C3, TestInstallSetupOnlyIsReproducible (PLAN:868, H4): a fresh
// --setup-only, then --setup-only again in a new run, print the same bytes
// and digest, in human output and in JSON; pending.yaml and every file
// under identity/ are as the first left them; and one Enrol made the keys.
// A fallback-3 entry at keys_made is shown again from pending.yaml, with no
// store (C9): its block is GoogleMadeKey's, the entry moves to setup_shown,
// and a second show prints the same bytes and writes nothing.
func TestInstallSetupOnlyIsReproducible(t *testing.T) {
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		t.Run("the certificate route "+modeName(mode), func(t *testing.T) {
			made := countEnrols(t)
			prov := registerFake(t, &fakeProvider{})
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			env, out, _ := installEnvAt(dir, mode, nil)
			cmd := &installCommand{name: "atlas", setupOnly: true, provider: prov, project: m3b14cProject, costLimit: 50}
			if err := cmd.Run(t.Context(), env, nil); err != nil {
				t.Fatalf("the first show: %s", m3b9dSaid(err))
			}
			first := out.String()
			tree := treeOf(t, filepath.Join(dir.PendingDir(), "atlas"))
			env, out, _ = installEnvAt(dir, mode, nil)
			cmd = &installCommand{name: "atlas", setupOnly: true}
			if err := cmd.Run(t.Context(), env, nil); err != nil {
				t.Fatalf("the second show: %s", m3b9dSaid(err))
			}
			if out.String() != first {
				t.Errorf("the second show printed %d bytes that differ from the first's %d", out.Len(), len(first))
			}
			sameTree(t, "a second show", tree, treeOf(t, filepath.Join(dir.PendingDir(), "atlas")))
			if made() != 1 {
				t.Errorf("%d Enrols; want one in all", made())
			}
			_, block := m3b14cWantSetup(t, dir, "atlas")
			if mode == output.ModeJSON {
				var doc struct {
					Block  string `json:"block"`
					SHA256 string `json:"sha256"`
				}
				if err := json.Unmarshal([]byte(first), &doc); err != nil || doc.Block != block.Text || doc.SHA256 != block.SHA256 {
					t.Error("the JSON setup is not setupblock's block and digest")
				}
			} else if !strings.Contains(first, "\n\n"+block.Text) || !strings.HasSuffix(first, fmt.Sprintf(msgSetupThen+"\n", "atlas")) {
				t.Error("the human setup is not setupblock's block, ending with what to run next")
			}
			if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingSetupShown {
				t.Error("the pending install is not at setup_shown")
			}
		})
	}
	t.Run("a setup that could not be printed", func(t *testing.T) {
		made := countEnrols(t)
		prov := registerFake(t, &fakeProvider{})
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		out := &m3b13bOut{err: errors.New("test: stdout refused the write")}
		var errb strings.Builder
		env := &Env{Out: out, Err: &errb, In: strings.NewReader(""), Printer: &output.Printer{Mode: output.ModeHuman, Out: out, Err: &errb},
			Config: &config.Config{}, ConfigDir: dir}
		err := (&installCommand{name: "atlas", setupOnly: true, provider: prov, project: m3b14cProject, costLimit: 50}).Run(t.Context(), env, nil)
		if want := fmt.Sprintf(msgSetupNotPrinted, "atlas", "atlas"); err == nil || err.Error() != want {
			t.Fatalf("%s; want %q", m3b9dSaid(err), want)
		}
		if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingKeysMade {
			t.Fatal("a setup that was not printed was recorded as shown")
		}
		env, shown, _ := installEnvAt(dir, output.ModeHuman, nil)
		if err := (&installCommand{name: "atlas", setupOnly: true}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("the show again: %s", m3b9dSaid(err))
		}
		_, block := m3b14cWantSetup(t, dir, "atlas")
		if !strings.Contains(shown.String(), "\n\n"+block.Text) || made() != 1 {
			t.Errorf("the show again printed another block, or %d Enrols were made; want the setup's, and one", made())
		}
		if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingSetupShown {
			t.Error("the show again did not record that the setup was shown")
		}
	})
	t.Run("a re-show at verified writes nothing", func(t *testing.T) {
		made := countEnrols(t)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		m3b14cPending(t, dir, "atlas", "gke", config.RouteCertificate, config.PendingVerified, nil)
		before := treeOf(t, dir.Path())
		env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
		if err := (&installCommand{name: "atlas", setupOnly: true}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("the show: %s", m3b9dSaid(err))
		}
		_, block := m3b14cWantSetup(t, dir, "atlas")
		if !strings.Contains(out.String(), block.SHA256) || made() != 0 {
			t.Errorf("the show is not the setup's, or %d keys were made", made())
		}
		sameTree(t, "a re-show at verified", before, treeOf(t, dir.Path()))
	})
	t.Run("fallback 3 at keys_made", func(t *testing.T) {
		made := countEnrols(t)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		m3b14cPending(t, dir, "atlas", "gke", config.RouteGoogleMadeKey, config.PendingKeysMade, nil)
		_, block := m3b14cWantSetup(t, dir, "atlas")
		var shown []string
		for i := range 2 {
			env, out, _ := installEnvAt(dir, output.ModeHuman, nil)
			if err := (&installCommand{name: "atlas", setupOnly: true}).Run(t.Context(), env, nil); err != nil {
				t.Fatalf("show %d: %s", i+1, m3b9dSaid(err))
			}
			shown = append(shown, out.String())
			if i == 0 {
				p, err := dir.LoadPending("atlas")
				if err != nil || p.State != config.PendingSetupShown {
					t.Fatal("the first show did not move the entry to setup_shown")
				}
			}
		}
		if shown[0] != shown[1] || !strings.Contains(shown[0], "\n\n"+block.Text) ||
			!strings.HasSuffix(shown[0], fmt.Sprintf(msgSetupThenKey+"\n", "atlas")) {
			t.Error("the two shows differ, or are not GoogleMadeKey's block ending with what to run next")
		}
		if _, err := os.Lstat(filepath.Join(dir.PendingDir(), "atlas", "identity")); !errors.Is(err, os.ErrNotExist) || made() != 0 {
			t.Error("a store was made for fallback 3")
		}
	})
}

// T-C4, TestInstallRefusesAForeignLine (PLAN:869; R19): another install's
// line, and this setup's line with each field changed in turn, are refused
// as --coordinates with msgAnswerRefused, naming the first field that is
// not this setup's and quoting nothing of the line: nothing is sent and the
// entry is as it was. At the prompt each such line is refused, naming its
// field, and the prompt asks again, until the input closes
// (msgLineNotGiven); stderr never holds a line, and the entry stays at
// setup_shown.
func TestInstallRefusesAForeignLine(t *testing.T) {
	draw := func(kind devicekey.ObjectKind) string {
		t.Helper()
		id, err := devicekey.NewObjectID(kind, crand.Reader)
		if err != nil {
			stepFailed(t, "devicekey.NewObjectID", err)
		}
		return id
	}
	other, err := drawInstall(crand.Reader, config.RouteCertificate)
	if err != nil {
		stepFailed(t, "drawInstall", err)
	}
	type edit struct {
		name  string
		edit  func(l *setupblock.SetupLine)
		field string
	}
	edits := []edit{
		{"another install's line", func(l *setupblock.SetupLine) {
			l.Pool, l.ReaderProvider, l.WriterProvider = other.Pool, other.ReaderProvider, other.WriterProvider
			l.ReaderAccount, l.WriterAccount, l.NodeAccount = other.ReaderAccount, other.WriterAccount, other.NodeAccount
		}, setupblock.FieldPool},
		{"the project", func(l *setupblock.SetupLine) { l.Project = "proj-test2" }, setupblock.FieldProject},
		{"the pool", func(l *setupblock.SetupLine) { l.Pool = draw(devicekey.PoolID) }, setupblock.FieldPool},
		{"the reader's provider", func(l *setupblock.SetupLine) { l.ReaderProvider = draw(devicekey.ProviderID) }, setupblock.FieldReaderProvider},
		{"the writer's provider", func(l *setupblock.SetupLine) { l.WriterProvider = draw(devicekey.ProviderID) }, setupblock.FieldWriterProvider},
		{"the reader's account", func(l *setupblock.SetupLine) { l.ReaderAccount = draw(devicekey.ServiceAccountID) }, setupblock.FieldReaderAccount},
		{"the writer's account", func(l *setupblock.SetupLine) { l.WriterAccount = draw(devicekey.ServiceAccountID) }, setupblock.FieldWriterAccount},
		{"the node account", func(l *setupblock.SetupLine) { l.NodeAccount = draw(devicekey.ServiceAccountID) }, setupblock.FieldNodeAccount},
	}
	lineOf := func(t *testing.T, p *config.Pending, e edit) string {
		t.Helper()
		l := setupblock.SetupLine{Project: p.Project, Number: testProjectNumber, Pool: p.Draw.Pool, ReaderProvider: p.Draw.ReaderProvider,
			WriterProvider: p.Draw.WriterProvider, ReaderAccount: p.Draw.ReaderAccount, WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}
		e.edit(&l)
		line, err := l.Line()
		if err != nil {
			stepFailed(t, "SetupLine.Line", err)
		}
		return line
	}
	refusal := func(field string) error {
		return &setupblock.LineError{Line: setupblock.LineSetup, Field: field, Reason: setupblock.ReasonMismatch}
	}
	t.Run("as --coordinates", func(t *testing.T) {
		setInteractive(t, false)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		prov := registerFake(t, &fakeProvider{})
		e := m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, fed)
		for _, ed := range edits {
			t.Run(ed.name, func(t *testing.T) {
				line := lineOf(t, e.p, ed)
				before := treeOf(t, dir.Path())
				env, out, errb := installEnvAt(dir, output.ModeHuman, nil)
				err := (&installCommand{name: "atlas", coordinates: line, assumeYes: true}).Run(t.Context(), env, nil)
				want := fmt.Sprintf(msgAnswerRefused, "atlas", refusal(ed.field))
				if err == nil || err.Error() != want || exitCodeOf(err) != 1 {
					t.Errorf("%s (exit %d); want %q", m3b9dSaid(err), exitCodeOf(err), want)
				}
				if r, ok := errors.AsType[output.LineRefused](err); !ok || kindOf(classified(err)) != kindLineRefused ||
					r.LineRefusal() != (output.LineRefusal{Line: setupblock.LineSetup, Field: ed.field, Reason: setupblock.ReasonMismatch}) {
					t.Errorf("its kind is %s, or it does not say which field was refused; want %s, %s", kindOf(classified(err)), kindLineRefused, ed.field)
				}
				if err != nil {
					quotesNoneOf(t, "the refusal", err.Error()+out.String()+errb.String(), append(m3b14cValues(e), line))
				}
				if n := len(fed.Requests()); n != 0 {
					t.Errorf("%d requests were sent; want none", n)
				}
				sameTree(t, "a refused line", before, treeOf(t, dir.Path()))
			})
		}
	})
	t.Run("at the prompt", func(t *testing.T) {
		rig := terminalRig(t, nil)
		dir, fed := rig.dir, rig.fed
		run := m3b14cAtTerminal(t, dir, withParts(t, &installCommand{name: "atlas", provider: rig.prov, project: m3b14cProject, region: "us-central1", costLimit: 50}))
		run.waitStderr(t, msgLinePrompt+": ")
		p, err := dir.LoadPending("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadPending", err)
		}
		var lines []string
		for i, ed := range edits {
			line := lineOf(t, p, ed)
			lines = append(lines, line)
			run.answer(t, line)
			// Each refusal is followed by the prompt again.
			run.waitCount(t, msgLinePrompt+": ", i+2)
		}
		_ = run.in.Close()
		err = run.end(t)
		if want := fmt.Sprintf(msgLineNotGiven, "atlas", "atlas", "atlas"); err == nil || err.Error() != want {
			t.Errorf("%s; want %q", m3b9dSaid(err), want)
		}
		said := run.err.String()
		if n := strings.Count(said, "Refused: "); n != len(edits) {
			t.Errorf("%d refusals at the prompt; want %d", n, len(edits))
		}
		if n := strings.Count(said, msgLinePrompt+": "); n != len(edits)+1 {
			t.Errorf("the prompt was asked %d times; want %d", n, len(edits)+1)
		}
		quotesNoneOf(t, "stderr", said, lines)
		if n := len(fed.Requests()); n != 0 {
			t.Errorf("%d requests were sent; want none", n)
		}
		if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingSetupShown {
			t.Error("the entry is not at setup_shown")
		}
	})
}
