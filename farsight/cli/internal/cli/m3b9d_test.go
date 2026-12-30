package cli

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/planck"
	"github.com/sofmon/farcast/technocore/cost"
)

// ADR 0024 M3b.9, builder D: no Google write before consent, attributed to
// the provider each call was made on (decision 11); the go/ast scan of every
// planck.Open farcast makes (decision 9); the realized plan of a record
// that names no registry against its documents (A23-31's seventh
// difference, departure 12); and the vector of a first connect's plan on
// such a record (decision 7).
//
// No failure message here quotes a path, an email, a key, a token or a
// drawn ID: what a command said is shown through printable.

// m3b9dCall is one call a run made of a planck provider, or of its image
// builder with a registry credential, or one write of a bucket's policy or
// of the instance's storage, or one call of its command's writing seam, in
// the order the run made it, or the moment one of its questions was
// answered.
type m3b9dCall struct {
	// what is "open", "EnsureRegistry", "RegistryToken", "ProjectNumber",
	// "RegistryGrant", "resolve", "push", "build", "mirror", "grants" (an
	// open of the bucket's IAM, as the role source it was handed: the
	// plan's for its reads, the writer's for its write), "grant" (a
	// bucket's policy written), "mint" (the instance's storage minted, with
	// the consent the mint seam was handed), "writer" (a call of the
	// command's writing seam, which opens the cluster as the writer,
	// m3b9dClusterWriter) or "answer".
	what string
	// provider is the index, among the run's opens, of the provider the
	// call was made on, or whose token a builder's call carried; -1 for
	// none (an anonymous resolve, a grant, a mint, a writer, an answer).
	provider int
	// source is how that provider was opened: its role source's kind and
	// the writer's consent's kind; for "grants", the bucket IAM's role
	// source; for "mint", the consent's kind alone.
	source m3b9aOpen
	// scopes, for "grants", are its role source's scopes (ADR 0024 M3b.10).
	scopes kube.Scopes
	// answered: the run's first question had been answered when the call
	// was made.
	answered bool
	// at is how many of the run's answers had started to be read when the
	// call was made: 0 before the first, n once the n-th had.
	at int
	// material, for a writer: the instance's mTLS material was in the
	// fixture's configuration directory when the seam was called.
	material bool
}

func (c m3b9dCall) String() string {
	switch {
	case c.what == "grants":
		return fmt.Sprintf("grants(%s/%d)", c.source, c.scopes)
	case c.what == "mint":
		return fmt.Sprintf("mint(consent %d)", c.source.consent)
	case c.provider < 0:
		return c.what
	}
	return fmt.Sprintf("%s@%d(%s)", c.what, c.provider, c.source)
}

// m3b9dJournal records every planck call of one run, each attributed to
// the provider it was made on: each open of the provider seam is its own
// provider (m3b9dProvider), which records its kind and consent, and whose
// registry token's password names it, so an image builder's call is
// attributed to the provider whose token it carries. storage deploy's
// fixture (m3b9dStorageWith) adds its bucket policy writes and storage
// mints; the deploy, kernel, storage and run fixtures add every call of
// their command's writing seam, each an open of the cluster as the writer
// (m3b9dClusterWriter); the terminal marks the first answer
// (m3b9dAnswering) or each answer (m3b9dLines) as it starts to be read.
type m3b9dJournal struct {
	mu       sync.Mutex
	calls    []m3b9dCall
	sources  []m3b9aOpen
	answered bool
	answers  int
}

func (j *m3b9dJournal) add(what string, provider int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	c := m3b9dCall{what: what, provider: provider, answered: j.answered, at: j.answers}
	if provider >= 0 && provider < len(j.sources) {
		c.source = j.sources[provider]
	}
	j.calls = append(j.calls, c)
}

// grants records an open of the bucket's IAM as src (ADR 0024 M3b.10).
func (j *m3b9dJournal) grants(src roleSource) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.calls = append(j.calls, m3b9dCall{what: "grants", provider: -1, answered: j.answered, at: j.answers,
		source: m3b9aOpen{src.Kind(), src.Consent().Kind()}, scopes: src.scopes()})
}

// mint records a mint of the instance's storage with consent c, the
// consent its seam was handed (ADR 0024 M3b.10).
func (j *m3b9dJournal) mint(c roleConsent) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.calls = append(j.calls, m3b9dCall{what: "mint", provider: -1, answered: j.answered, at: j.answers,
		source: m3b9aOpen{consent: c.Kind()}})
}

// writer records a call of the command's writing seam, material saying
// whether the instance's mTLS material was there when it was made.
func (j *m3b9dJournal) writer(material bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.calls = append(j.calls, m3b9dCall{what: "writer", provider: -1, answered: j.answered, at: j.answers, material: material})
}

// answer marks one more of the run's questions answered: the first by
// m3b8cAnswering's at (m3b9dAnswering), or each in turn by m3b9dLines.
func (j *m3b9dJournal) answer() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.answered = true
	j.answers++
	j.calls = append(j.calls, m3b9dCall{what: "answer", provider: -1, answered: true, at: j.answers})
}

// read is how many answers the run started to read.
func (j *m3b9dJournal) read() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.answers
}

func (j *m3b9dJournal) got() []m3b9dCall {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.calls)
}

// opener wraps inner, the provider seam, so each open is a provider of its
// own, recorded with its role source, over the fakeProvider inner answers.
func (j *m3b9dJournal) opener(inner providerOpener) providerOpener {
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		j.mu.Lock()
		at := len(j.sources)
		j.sources = append(j.sources, m3b9aOpen{src.Kind(), src.Consent().Kind()})
		j.mu.Unlock()
		j.add("open", at)
		p, err := inner(meta, src)
		if err != nil {
			return nil, err
		}
		fp, ok := p.(*fakeProvider)
		if !ok {
			return nil, fmt.Errorf("test: the provider seam answered a %T, not a *fakeProvider", p)
		}
		return &m3b9dProvider{fakeProvider: fp, j: j, at: at}, nil
	}
}

// m3b9dClusterWriter wraps open, a command's writing seam (connect's,
// redeploy's, kernel deploy's and storage deploy's deployer's newCluster,
// through which readyWriter, openConfirmed and openReadyAt open, and run's
// newCluster), so every call of it is journalled as "writer", at the
// answer the run had reached, with whether instance name's mTLS material
// was in dir then (m3b9dMTLS). In the product that seam opens the cluster
// as the writer whatever the ref names (openWriter sets the identity
// itself), so no call is left out; and a call whose ref names any identity
// but kube.Writer fails t, its call site leaning on that override.
func m3b9dClusterWriter[C any](t *testing.T, j *m3b9dJournal, dir config.Dir, name string, open func(clusterRef) (C, error)) func(clusterRef) (C, error) {
	return func(ref clusterRef) (C, error) {
		if ref.Identity != kube.Writer {
			t.Errorf("a call of the writing seam named the identity %q; want %q, the seam opening the writer whatever its ref names", ref.Identity, kube.Writer)
		}
		j.writer(m3b9dMTLS(t, dir, name))
		return open(ref)
	}
}

// m3b9dMTLS is whether instance name's mTLS material is in dir; t fails,
// naming no path, when that cannot be told.
func m3b9dMTLS(t *testing.T, dir config.Dir, name string) bool {
	t.Helper()
	ok, err := dir.InstanceMTLSExists(name)
	if err != nil {
		t.Error("whether the instance's mTLS material is on this machine could not be told")
	}
	return ok
}

// m3b9dTokenPrefix starts the password of a registry token an
// m3b9dProvider mints, which ends in its index.
const m3b9dTokenPrefix = "m3b9d-token-"

// m3b9dTokenOf is the index of the provider whose token pass is, or -1.
func m3b9dTokenOf(pass string) int {
	rest, ok := strings.CutPrefix(pass, m3b9dTokenPrefix)
	if !ok {
		return -1
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return -1
	}
	return n
}

// m3b9dProvider is one open of the provider seam: the shared fakeProvider,
// its every registry and grant call recorded as made on this open, and its
// registry token's password naming it.
type m3b9dProvider struct {
	*fakeProvider
	j  *m3b9dJournal
	at int
}

func (p *m3b9dProvider) EnsureRegistry(ctx context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	p.j.add("EnsureRegistry", p.at)
	return p.fakeProvider.EnsureRegistry(ctx, spec)
}

func (p *m3b9dProvider) RegistryToken(ctx context.Context) (planck.RegistryToken, error) {
	p.j.add("RegistryToken", p.at)
	tok, err := p.fakeProvider.RegistryToken(ctx)
	if err != nil {
		return tok, err
	}
	tok.Password = m3b9dTokenPrefix + strconv.Itoa(p.at)
	return tok, nil
}

func (p *m3b9dProvider) ProjectNumber(ctx context.Context) (int64, error) {
	p.j.add("ProjectNumber", p.at)
	return p.fakeProvider.ProjectNumber(ctx)
}

func (p *m3b9dProvider) RegistryGrant(ctx context.Context, ref planck.RegistryRef, role, member, shared string) (planck.GrantState, planck.GrantState, error) {
	p.j.add("RegistryGrant", p.at)
	return p.fakeProvider.RegistryGrant(ctx, ref, role, member, shared)
}

// m3b9dBuilder is an image builder whose every registry call is recorded
// against the provider whose token it carries.
type m3b9dBuilder struct {
	imageBuilder
	j *m3b9dJournal
}

func (b m3b9dBuilder) Resolve(ctx context.Context, ref, user, pass string) (string, error) {
	b.j.add("resolve", m3b9dTokenOf(pass))
	return b.imageBuilder.Resolve(ctx, ref, user, pass)
}

func (b m3b9dBuilder) BuildAndPush(ctx context.Context, opts image.Options, user, pass string) (image.Pushed, error) {
	b.j.add("build", m3b9dTokenOf(pass))
	return b.imageBuilder.BuildAndPush(ctx, opts, user, pass)
}

func (b m3b9dBuilder) PushEmbedded(ctx context.Context, opts image.EmbeddedOptions, user, pass string) (image.Pushed, error) {
	b.j.add("push", m3b9dTokenOf(pass))
	return b.imageBuilder.PushEmbedded(ctx, opts, user, pass)
}

// m3b9dMirror is toolchain's builder, its mirrors recorded as m3b9dBuilder
// records a push.
type m3b9dMirror struct {
	mirroringBuilder
	j *m3b9dJournal
}

func (m m3b9dMirror) Resolve(ctx context.Context, ref, user, pass string) (string, error) {
	m.j.add("resolve", m3b9dTokenOf(pass))
	return m.mirroringBuilder.Resolve(ctx, ref, user, pass)
}

func (m m3b9dMirror) Mirror(ctx context.Context, src, dst, user, pass string) (string, error) {
	m.j.add("mirror", m3b9dTokenOf(pass))
	return m.mirroringBuilder.Mirror(ctx, src, dst, user, pass)
}

// m3b9dWant is what a run of TestNoGoogleWriteBeforeConsent gives.
type m3b9dWant struct {
	// consent is the writer's consent the run gives (a terminal's yes,
	// --confirm after its comparison, --yes), or 0 when it gives none.
	consent devicekey.ConsentKind
	// asks: the run answers a question in a terminal.
	asks bool
	// none: the run opens no provider at all.
	none bool
	// pushes: the run pushes or builds an image after its consent.
	pushes bool
}

// m3b9dHolds fails t unless the run's calls, calls, keep decision 11's
// rules: every EnsureRegistry is made on a provider opened as the writer's
// role source, and so is every push, build and mirror's token minted, each
// after the ensure; every
// project-number and grant read is made on the plan's; a writer is opened
// only with the run's consent, after its answer when it asks, and never in a
// run that gives none, which ensures, pushes, builds and mirrors nothing; a
// run that gives it opens one writer and ensures once, on it; and a run that
// opens no provider opens none. And, since ADR 0024 M3b.10 (test 38): the
// bucket's IAM is opened as the plan's, with no consent, or as the
// writer's, with the run's consent and after its answer when it asks, each
// for Cloud Storage's scopes, the writer's never in a run that gives none;
// and the instance's storage is minted only with the run's consent.
func m3b9dHolds(t *testing.T, what string, calls []m3b9dCall, want m3b9dWant) {
	t.Helper()
	writers, ensures, pushes, answered := 0, 0, 0, false
	writerAt := -1
	reads, readProviders := m3b9dReadsAsWriter(calls), m3b9dReadProviders(calls)
	for i, c := range calls {
		switch c.what {
		case "answer":
			answered = true
		case "open":
			if want.none {
				t.Errorf("%s opened a provider as %s; want none opened", what, c.source)
			}
			if c.source.kind != sourceWriter {
				continue
			}
			if !reads[i] {
				writers++
				writerAt = c.provider
			} else if want.asks && c.answered && c.source.consent == devicekey.ConsentAnswered {
				// A plan's reads as the writer after a terminal's yes, on
				// the summary path (ADR 0024 M3b.11, E5), in a run whose
				// later question may still be declined.
				continue
			}
			switch {
			case want.consent == 0:
				t.Errorf("%s opened the writer's provider (%s), giving no consent", what, c.source)
			case c.source.consent != want.consent:
				t.Errorf("%s opened the writer's provider with consent %d; want %d", what, c.source.consent, want.consent)
			case want.asks && !c.answered:
				t.Errorf("%s opened the writer's provider before its question was answered", what)
			}
		case "EnsureRegistry":
			ensures++
			if c.source.kind != sourceWriter {
				t.Errorf("%s ensured the registry on a provider opened as %s; want the writer's", what, c.source)
			} else if c.provider != writerAt {
				t.Errorf("%s ensured the registry on provider %d, not the writer's last open (%d)", what, c.provider, writerAt)
			}
		case "push", "build", "mirror":
			pushes++
			if c.provider < 0 || c.source.kind != sourceWriter {
				t.Errorf("%s %s with a token minted on %s; want the writer's provider's", what, c.what, c)
			}
			if ensures == 0 {
				t.Errorf("%s %s before the registry was ensured", what, c.what)
			}
		case "ProjectNumber":
			// ADR 0024 M3b.11 (E8): the number is the record's.
			t.Errorf("%s read the project's number of the provider (%s); want the record's", what, c.source)
		case "RegistryGrant":
			if c.source.kind != sourcePlan && !readProviders[c.provider] {
				t.Errorf("%s read %s on a provider opened as %s; want the plan's, or the writer's for a plan's reads", what, c.what, c.source)
			}
		case "grants":
			if reads[i] && want.asks && c.answered && c.source.consent == devicekey.ConsentAnswered && c.scopes == kube.ScopesStorage {
				continue
			}
			switch {
			case c.scopes != kube.ScopesStorage:
				t.Errorf("%s opened the bucket's IAM as %s; want Cloud Storage's scopes", what, c)
			case c.source.kind == sourcePlan && c.source.consent != 0:
				t.Errorf("%s opened the bucket's IAM as %s; want the plan's with no consent", what, c)
			case c.source.kind == sourcePlan:
			case c.source.kind != sourceWriter:
				t.Errorf("%s opened the bucket's IAM as %s; want the plan's or the writer's", what, c)
			case want.consent == 0:
				t.Errorf("%s opened the bucket's IAM as the writer (%s), giving no consent", what, c)
			case c.source.consent != want.consent:
				t.Errorf("%s opened the bucket's IAM as %s; want the writer with consent %d", what, c, want.consent)
			case want.asks && !c.answered:
				t.Errorf("%s opened the bucket's IAM as the writer (%s) before its question was answered", what, c)
			}
		case "mint":
			if want.consent == 0 || c.source.consent != want.consent {
				t.Errorf("%s minted the instance's storage with consent %d; want the run's, %d", what, c.source.consent, want.consent)
			}
		}
	}
	if want.asks && !answered {
		t.Errorf("%s asked no question; want one asked and answered", what)
	}
	switch {
	case want.consent == 0 && ensures+pushes != 0:
		t.Errorf("%s ensured the registry %d times and pushed, built or mirrored %d images, giving no consent", what, ensures, pushes)
	case want.consent != 0 && (writers != 1 || ensures != 1):
		t.Errorf("%s opened the writer's provider %d times and ensured %d times; want one of each, after its consent", what, writers, ensures)
	case want.pushes && pushes == 0:
		t.Errorf("%s pushed, built and mirrored nothing; want its images pushed after its consent", what)
	}
}

// m3b9dSaid is what err says, through printable, or "no error".
func m3b9dSaid(err error) string {
	if err == nil {
		return "no error"
	}
	return printable(err.Error())
}

// m3b9dRun is one run of a command against its fixture: what it printed,
// its error, its calls, how many answers it started to read, and what the
// fixture's configuration directory held before the run and after it.
type m3b9dRun struct {
	stdout, stderr string
	err            error
	calls          []m3b9dCall
	answers        int
	before, after  m3b9dLocal
}

// m3b9dLocal is what a fixture's configuration directory holds: the
// registry its instance's record names ("" for none), every file by its
// path below the directory, with its bytes (m3b9dFiles), the instance's
// fatline directory, where its mTLS material is kept, by its path below
// the directory, and whether the instance's mTLS material is there
// (m3b9dMTLS).
type m3b9dLocal struct {
	registry string
	files    map[string]string
	fatline  string
	mtls     bool
}

// m3b9dLocalOf is what dir holds of instance name now.
func m3b9dLocalOf(t *testing.T, dir config.Dir, name string) m3b9dLocal {
	t.Helper()
	fatline, err := filepath.Rel(string(dir), filepath.Join(dir.InstancePath(name), "fatline"))
	if err != nil {
		t.Fatal("the instance's fatline directory is not below the fixture's configuration directory")
	}
	return m3b9dLocal{registry: m3b9dRegistryOf(t, dir, name), files: m3b9dFiles(t, dir), fatline: fatline, mtls: m3b9dMTLS(t, dir, name)}
}

// material is the files of l under its instance's fatline directory, the
// instance's mTLS material, by their path below the configuration
// directory, with their bytes.
func (l m3b9dLocal) material() map[string]string {
	material := map[string]string{}
	for f, b := range l.files {
		if strings.HasPrefix(f, l.fatline+string(filepath.Separator)) {
			material[f] = b
		}
	}
	return material
}

// m3b9dRegistryOf is the registry prefix instance name's record names in
// dir, "" for none; t fails, naming no path, when it does not load.
func m3b9dRegistryOf(t *testing.T, dir config.Dir, name string) string {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal("the instance's record did not load")
	}
	return registryPrefix(meta)
}

// m3b9dFiles is every file under dir, by its path below dir, with its
// bytes, as treeFiles has them; t fails, naming no path, when dir cannot
// be read.
func m3b9dFiles(t *testing.T, dir config.Dir) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := string(dir)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal("the fixture's configuration directory could not be read")
	}
	return files
}

// m3b9dFilesMoved counts the files after holds that before did not, those
// both hold with other bytes, and those before held that after does not.
func m3b9dFilesMoved(before, after map[string]string) (wrote, changed, removed int) {
	for f, a := range after {
		b, ok := before[f]
		switch {
		case !ok:
			wrote++
		case a != b:
			changed++
		}
	}
	for f := range before {
		if _, ok := after[f]; !ok {
			removed++
		}
	}
	return wrote, changed, removed
}

// m3b9dFixture runs one command against one fixture, as often as a test
// asks: interactive or not, its stdin in (the empty input when nil), in
// mode, with flags, its every provider open and registry call journalled.
type m3b9dFixture func(t *testing.T, interactive bool, in func(j *m3b9dJournal) io.Reader, mode output.Mode, flags ...string) m3b9dRun

// m3b9dSubject is one command TestNoGoogleWriteBeforeConsent holds: its
// fixture, on a record that names a registry or none, and whether it runs
// on the summary path, a record with no reader route, where --plan and
// --confirm, which read the cluster as the reader, are not run; and the
// flags every run of it adds, with whether --yes is refused for one of
// them (storage deploy's --grant-bucket, which --yes never covers, A33-2),
// so its --yes row is not run.
type m3b9dSubject struct {
	name    string
	fixture func(t *testing.T, registry bool) m3b9dFixture
	summary bool
	flags   []string
	noYes   bool
}

// m3b9dDeploy is connect's or redeploy's deployRig, changed by edits, as an
// m3b9dSubject's fixture. Its builder finds no version tag in a recorded
// registry (notFoundForTags), as the kernel's and storage's rigs' do, so a
// run that deploys pushes FatLine's and Shrike's carried images on a record
// that names a registry too, and each push's token is attributed (ADR 0024
// M3b.9 fix round 1, Q-3).
func m3b9dDeploy(rig func(t *testing.T, edits ...rigEdit) *deployRig, edits ...rigEdit) func(t *testing.T, registry bool) m3b9dFixture {
	return m3b9dDeployWith(nil, rig, edits...)
}

// m3b9dDeployWith is m3b9dDeploy with also, when set, changing the
// command's deployer once its flags are parsed (m3b9dFromSource). Every
// call of its writing seam is journalled (m3b9dClusterWriter).
func m3b9dDeployWith(also func(d *fatlineDeployer), rig func(t *testing.T, edits ...rigEdit) *deployRig, edits ...rigEdit) func(t *testing.T, registry bool) m3b9dFixture {
	return func(t *testing.T, registry bool) m3b9dFixture {
		t.Helper()
		all := slices.Clone(edits)
		if !registry {
			all = append(all, m3b9bUnregistered)
		}
		r := rig(t, all...)
		r.fb.resolveFn = notFoundForTags
		return func(t *testing.T, interactive bool, in func(*m3b9dJournal) io.Reader, mode output.Mode, flags ...string) m3b9dRun {
			t.Helper()
			setInteractive(t, interactive)
			j := &m3b9dJournal{}
			r.in = nil
			if in != nil {
				r.in = func(*testing.T) io.Reader { return in(j) }
			}
			r.configure = func(d *fatlineDeployer) {
				if also != nil {
					also(d)
				}
				d.newCluster = m3b9dClusterWriter(t, j, r.dir, prodName, d.newCluster)
				d.openProvider = j.opener(d.openProvider)
				builder := d.newBuilder
				d.newBuilder = func(progress func(string)) imageBuilder { return m3b9dBuilder{imageBuilder: builder(progress), j: j} }
			}
			before := m3b9dLocalOf(t, r.dir, prodName)
			stdout, stderr, err := r.run(t, mode, flags...)
			return m3b9dRun{stdout: stdout, stderr: stderr, err: err, calls: j.got(), answers: j.read(),
				before: before, after: m3b9dLocalOf(t, r.dir, prodName)}
		}
	}
}

// m3b9dKernel is kernel deploy's rig (its reader granted), on the summary
// path when summary (no reader route), as an m3b9dSubject's fixture.
func m3b9dKernel(summary bool) func(t *testing.T, registry bool) m3b9dFixture {
	return m3b9dKernelWith(summary, nil)
}

// m3b9dKernelWith is m3b9dKernel with also, when set, changing the
// command's deployer (m3b9dFromSource). Every call of its writing seam is
// journalled (m3b9dClusterWriter).
func m3b9dKernelWith(summary bool, also func(d *fatlineDeployer)) func(t *testing.T, registry bool) m3b9dFixture {
	return func(t *testing.T, registry bool) m3b9dFixture {
		t.Helper()
		r := newKernelRig(t, nil)
		if !registry {
			m3b8t1gNoRegistry(t, r.dir, writeName)
		}
		if summary {
			m3b8bNoReaderRoute(t, r.dir, writeName)
		}
		return func(t *testing.T, interactive bool, in func(*m3b9dJournal) io.Reader, mode output.Mode, flags ...string) m3b9dRun {
			t.Helper()
			setInteractive(t, interactive)
			j := &m3b9dJournal{}
			env, out, errb := testEnvBoth(r.dir, mode)
			if in != nil {
				env.In = in(j)
			}
			c := r.cmd(t, flags...)
			if also != nil {
				also(&c.deployer)
			}
			c.deployer.newCluster = m3b9dClusterWriter(t, j, r.dir, writeName, c.deployer.newCluster)
			c.deployer.openProvider = j.opener(c.deployer.openProvider)
			builder := c.deployer.newBuilder
			c.deployer.newBuilder = func(progress func(string)) imageBuilder { return m3b9dBuilder{imageBuilder: builder(progress), j: j} }
			before := m3b9dLocalOf(t, r.dir, writeName)
			err := c.Run(t.Context(), env, []string{writeName})
			return m3b9dRun{stdout: out.String(), stderr: errb.String(), err: err, calls: j.got(), answers: j.read(),
				before: before, after: m3b9dLocalOf(t, r.dir, writeName)}
		}
	}
}

// m3b9dStorage is storage deploy's rig (its reader granted), on the summary
// path when summary, as an m3b9dSubject's fixture: a record that names a
// bucket.
func m3b9dStorage(summary bool) func(t *testing.T, registry bool) m3b9dFixture {
	return m3b9dStorageWith(summary, false, nil)
}

// m3b9dStorageWith is m3b9dStorage with also, when set, changing the
// command's deployer (m3b9dFromSource), on a first deploy when first: a
// record that names no bucket and a cluster that holds no keyholder's
// ServiceAccount, whose storage mint records the bucket (mintsBucket), as
// TestInteractiveGrantBucketAsksNamingEverything's "a first deploy". Each
// write of the bucket's policy is journalled as "grant", each open of the
// bucket's IAM as "grants" with its role source, each mint of the
// instance's storage as "mint" with the consent its seam was handed (ADR
// 0024 M3b.10), and every call of its writing seam as "writer"
// (m3b9dClusterWriter).
func m3b9dStorageWith(summary, first bool, also func(d *fatlineDeployer)) func(t *testing.T, registry bool) m3b9dFixture {
	return func(t *testing.T, registry bool) m3b9dFixture {
		t.Helper()
		var edit func(m *config.InstanceMetadata)
		if first {
			edit = func(m *config.InstanceMetadata) { m.Storage = nil }
		}
		r := newStorageRig(t, edit)
		if first {
			delete(r.accounts, dsdeploy.DefaultName)
			r.mintsBucket(nil)
		}
		if !registry {
			m3b8t1gNoRegistry(t, r.dir, writeName)
		}
		if summary {
			m3b8bNoReaderRoute(t, r.dir, writeName)
		}
		return func(t *testing.T, interactive bool, in func(*m3b9dJournal) io.Reader, mode output.Mode, flags ...string) m3b9dRun {
			t.Helper()
			setInteractive(t, interactive)
			j := &m3b9dJournal{}
			env, out, errb := testEnvBoth(r.dir, mode)
			if in != nil {
				env.In = in(j)
			}
			r.bg.onEnsure = func() { j.add("grant", -1) }
			c := r.cmd(t, flags...)
			if also != nil {
				also(&c.deployer)
			}
			grants, mint := c.openBucketGrants, c.ensureStorage
			c.openBucketGrants = func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
				j.grants(src)
				return grants(ctx, env, meta, src)
			}
			c.ensureStorage = func(ctx context.Context, env *Env, instance string, consent roleConsent) error {
				j.mint(consent)
				return mint(ctx, env, instance, consent)
			}
			c.deployer.newCluster = m3b9dClusterWriter(t, j, r.dir, writeName, c.deployer.newCluster)
			c.deployer.openProvider = j.opener(c.deployer.openProvider)
			builder := c.deployer.newBuilder
			c.deployer.newBuilder = func(progress func(string)) imageBuilder { return m3b9dBuilder{imageBuilder: builder(progress), j: j} }
			before := m3b9dLocalOf(t, r.dir, writeName)
			err := c.Run(t.Context(), env, []string{writeName})
			return m3b9dRun{stdout: out.String(), stderr: errb.String(), err: err, calls: j.got(), answers: j.read(),
				before: before, after: m3b9dLocalOf(t, r.dir, writeName)}
		}
	}
}

// m3b9dAnswering is a terminal's lines, the journal told when the first is
// read.
func m3b9dAnswering(lines string) func(j *m3b9dJournal) io.Reader {
	return func(j *m3b9dJournal) io.Reader { return m3b8cAnswering(lines, j.answer) }
}

// m3b9dSubjects are the commands that deploy one of FarCast's own
// components, each on the paths it asks on.
func m3b9dSubjects() []m3b9dSubject {
	return []m3b9dSubject{
		{"connect, a first deploy", m3b9dDeploy(newConnectRig), false, nil, false},
		{"connect, a resume", m3b9dDeploy(newConnectRig, resumed, withMaterial), false, nil, false},
		{"redeploy", m3b9dDeploy(newRedeployRig), false, nil, false},
		{"kernel deploy, the granted path", m3b9dKernel(false), false, nil, false},
		{"kernel deploy, the summary path", m3b9dKernel(true), true, nil, false},
		{"storage deploy, the granted path", m3b9dStorage(false), false, nil, false},
		{"storage deploy, the summary path", m3b9dStorage(true), true, nil, false},
		// ADR 0024 M3b.10 (test 38): a first deploy, whose storage is minted
		// with the run's consent, and --grant-bucket, whose bucket IAM is
		// read as the plan's and written as the writer's.
		{"storage deploy, a first deploy, the granted path", m3b9dStorageWith(false, true, nil), false, nil, false},
		{"storage deploy, a first deploy, the summary path", m3b9dStorageWith(true, true, nil), true, nil, false},
		{"storage deploy --grant-bucket, the granted path", m3b9dStorage(false), false, []string{"--grant-bucket"}, true},
		{"storage deploy --grant-bucket, the summary path", m3b9dStorage(true), true, []string{"--grant-bucket"}, true},
		{"storage deploy --grant-bucket, a first deploy, the granted path", m3b9dStorageWith(false, true, nil), false, []string{"--grant-bucket"}, true},
	}
}

// m3b9dEachAnswer is a terminal's lines, handed over one byte a read, so
// each question's prompter takes its own line and no more, the journal told
// as each line starts to be read. A read past the last line is told too, so
// a run that asks one more question than it has answers for counts it.
type m3b9dEachAnswer struct {
	r     io.Reader
	j     *m3b9dJournal
	start bool
}

func (a *m3b9dEachAnswer) Read(p []byte) (int, error) {
	if a.start {
		a.start = false
		a.j.answer()
	}
	n, err := a.r.Read(p)
	if n > 0 && p[n-1] == '\n' {
		a.start = true
	}
	return n, err
}

// m3b9dLines is a terminal's lines, the journal told as each answer starts
// to be read (m3b9dEachAnswer).
func m3b9dLines(lines string) func(j *m3b9dJournal) io.Reader {
	return func(j *m3b9dJournal) io.Reader {
		return &m3b9dEachAnswer{r: iotest.OneByteReader(strings.NewReader(lines)), j: j, start: true}
	}
}

// m3b9dRunApp is run's fixture as an m3b9dSubject's, interactive, on one
// of m3b8t1fRunPaths's two paths: instance p43, runnable, on the summary
// path when summary (no reader route, as p1Ask's), and otherwise with its
// reader granted and the target namespace metered (as m3b8t1fGrantedAsk's,
// failing t unless the reader was opened). It deploys a two-application
// manifest below the cost limit, which the kernel reaches while the builds
// run, stopping web, so a run that approves its deploy is asked again after
// the builds (m3b8t1fAskedAgainAfterTheBuilds's "the limit reached during
// the build"). Its provider seam, which the deploy plan's push grant reads,
// is journalled, and so is every call of its writing seam, its newCluster
// (m3b9dClusterWriter); the granted path's deploy plan reader opens the
// cluster through the newCluster the fixture had before that wrap, so its
// opens are not journalled. It is a record that names a registry: on one
// that names none run is refused before its first question
// (TestM3b9bANeedForTheRegistryNamesWhatCreatesIt).
func m3b9dRunApp(summary bool) func(t *testing.T, registry bool) m3b9dFixture {
	return func(t *testing.T, registry bool) m3b9dFixture {
		t.Helper()
		if !registry {
			t.Fatal("test: run's fixture is a record that names a registry")
		}
		dir := config.Dir(t.TempDir())
		runnableInstance(t, dir, "p43")
		if summary {
			m3b8bNoReaderRoute(t, dir, "p43")
		} else {
			grantedReader(t, dir, "p43")
			if _, err := dir.UpdateInstanceMetadata("p43", func(m *config.InstanceMetadata) error {
				m.Kernel.Namespaces = append(m.Kernel.Namespaces, "my-platform")
				return nil
			}); err != nil {
				t.Fatal("the record could not be saved")
			}
		}
		return func(t *testing.T, interactive bool, in func(*m3b9dJournal) io.Reader, mode output.Mode, flags ...string) m3b9dRun {
			t.Helper()
			if !interactive || len(flags) != 0 {
				t.Fatal("test: run's fixture runs in a terminal, with no flags")
			}
			setInteractive(t, interactive)
			f := newFakeRun(twoAppManifest)
			withLedger(f, savedCheckpoint(t, cost.LevelWarn90.String(), freshAt, guardStop("my-platform", "web")))
			deployed(f, map[string]cluster.DeploymentState{"api": liveApp("api", 1, 100, 128), "web": liveApp("web", 1, 100, 128)})
			f.onBuild = func(string) {
				f.deployments["my-platform/web"] = liveApp("web", 0, 100, 128)
				withLedger(f, savedCheckpoint(t, cost.LevelReached.String(), freshAt, guardStop("my-platform", "web")))
			}
			c := interactively(p1Cmd(f))
			j := &m3b9dJournal{}
			c.openProvider = j.opener(c.openProvider)
			read := false
			if !summary {
				newCluster := c.newCluster
				c.newPlanReader = func(ref clusterRef) (runPlanReader, error) {
					if ref.Identity != kube.Reader {
						return nil, fmt.Errorf("test: the deploy plan's reader opened as %q", ref.Identity)
					}
					read = true
					cl, err := newCluster(ref)
					if err != nil {
						return nil, err
					}
					return cl, nil
				}
			}
			c.newCluster = m3b9dClusterWriter(t, j, dir, "p43", c.newCluster)
			env, out, errb := testEnvBoth(dir, mode)
			if in != nil {
				env.In = in(j)
			}
			before := m3b9dLocalOf(t, dir, "p43")
			err := c.Run(t.Context(), env, runArgs)
			if !summary && !read {
				t.Fatalf("guard: the granted path's reader was never opened: %s", m3b9dSaid(err))
			}
			return m3b9dRun{stdout: out.String(), stderr: errb.String(), err: err, calls: j.got(), answers: j.read(),
				before: before, after: m3b9dLocalOf(t, dir, "p43")}
		}
	}
}

// m3b9dQuestion is one question a run asks: the start of its prompt's line,
// what a no to it returns ("" for no error), and, when set, the whole line
// said just before its prompt's line.
type m3b9dQuestion struct {
	label, refusal, notice string
}

// m3b9dSeries is a command whose consent comes in one or more questions, on
// one path and with one configuration: its fixture and flags, the record
// shapes it runs on (a registry recorded, or none), and its questions in
// the order a run that answers each yes asks them. writes: a run that
// answers every one yes opens the writer's provider, ensures the registry
// on it and pushes or builds an image; grants: it writes the bucket's
// policy; mints: it mints the instance's storage, the record naming no
// bucket; material: it mints the instance's mTLS material, which was not
// on this machine, and calls its writing seam before it does; leaves: it
// makes the two certificates that are here, and their keys, new. writerAfter
// is how many of its questions a run answers yes before it may call its
// writing seam, the cluster's writer (m3b9dWriterAllowed), at least 1;
// run's is 1, its writer opening after the fetch's yes (ADR 0024 M3b.8),
// which the sweep checks as it checks every series'. A run that answers
// every one yes calls the seam once, and one that declines any calls it at
// most once and leaves its fixture's configuration directory as it was: no
// series writes there by design before its last question (m3b9dDeclined).
type m3b9dSeries struct {
	name        string
	fixture     func(t *testing.T, registry bool) m3b9dFixture
	flags       []string
	records     []bool
	questions   []m3b9dQuestion
	writes      bool
	grants      bool
	mints       bool
	material    bool
	leaves      bool
	writerAfter int
}

// m3b9dLaterQuestions are the commands whose consent comes in more than
// one question (ADR 0024 M3b.9 fix rounds 3 to 5), and storage deploy's
// release first deploy, which asks one, on the Google-made-key route:
//
//   - connect's first deploy, its resume and its resume that mints the
//     instance's mTLS material again, built from source: the cost, or the
//     resume's own question (after the line that says it mints, for the
//     last), then FatLine's build, then Shrike's;
//   - redeploy, built from source: FatLine's build, Shrike's, then the
//     change;
//   - kernel deploy, built from source, on the granted path and on the
//     summary path: the cost, then the build;
//   - storage deploy on both paths, built from source: the cost, then the
//     build; with --grant-bucket: the cost, then the grant; and both: the
//     cost, the build, then the grant; each on a record that names a bucket
//     and on a first deploy (m3b9dStorageWith), whose grant question names
//     the bucket this deploy creates; and its release first deploy: the
//     cost alone;
//   - run on both paths: the fetch, the deploy, then the deploy asked again
//     after the builds.
//
// Each runs on a record that names a registry and on one that names none,
// but run, which is refused before its first question on a record that
// names none. The writing seam, the cluster's writer, may be called once
// every question is answered yes, but on kernel deploy's and storage
// deploy's summary path, where it is called once the cost is, and on run,
// where it is called once the fetch is (ADR 0024 M3b.8); the sweep checks
// each (m3b9dDeclined, m3b9dAnsweredEvery).
func m3b9dLaterQuestions() []m3b9dSeries {
	both := []bool{true, false}
	build := func(component string) m3b9dQuestion {
		return m3b9dQuestion{label: "Build and push it now?", refusal: m3b8t1fSourceDeclined(component)}
	}
	cost := m3b9dQuestion{label: "Provision it and connect?", refusal: "load-balancer cost not confirmed"}
	resume := m3b9dQuestion{label: fmt.Sprintf(msgConnectResumeQuestion, prodName), refusal: "resuming the connect was not confirmed"}
	resumeMints := resume
	resumeMints.notice = fmt.Sprintf(msgConnectResumeMints, prodName)
	change := m3b9dQuestion{label: "Re-apply FatLine's workload now?", refusal: "redeploy not confirmed"}
	deployIt := m3b9dQuestion{label: "Deploy it?"}
	grant := m3b9dQuestion{label: "Grant roles/storage.objectAdmin and roles/storage.legacyBucketReader on gs://"}
	grantFirst := m3b9dQuestion{label: "Grant roles/storage.objectAdmin and roles/storage.legacyBucketReader on the bucket this deploy creates"}
	fetch := m3b9dQuestion{label: "Start the fetch Job for "}
	app := m3b9dQuestion{label: `Deploy "my-platform"?`}
	series := []m3b9dSeries{
		{name: "connect, a first deploy, built from source", fixture: m3b9dDeployWith(m3b8t1fFromSource, newConnectRig), records: both,
			questions: []m3b9dQuestion{cost, build("fatline"), build("shrike")}, writes: true, material: true, writerAfter: 3},
		{name: "connect, a resume, built from source", fixture: m3b9dDeployWith(m3b8t1fFromSource, newConnectRig, resumed, withMaterial), records: both,
			questions: []m3b9dQuestion{resume, build("fatline"), build("shrike")}, writes: true, writerAfter: 3},
		{name: "connect, a resume that mints, built from source", fixture: m3b9dDeployWith(m3b8t1fFromSource, newConnectRig, resumed), records: both,
			questions: []m3b9dQuestion{resumeMints, build("fatline"), build("shrike")}, writes: true, material: true, writerAfter: 3},
		{name: "redeploy, built from source", fixture: m3b9dDeployWith(m3b8t1fFromSource, newRedeployRig), records: both,
			questions: []m3b9dQuestion{build("fatline"), build("shrike"), change}, writes: true, leaves: true, writerAfter: 3},
	}
	for _, summary := range []bool{false, true} {
		path := "the granted path"
		// writer is where a series of n questions on this path may call its
		// writing seam: after the last answer, or on the summary path after
		// the cost's.
		writer := func(n int) int { return n }
		if summary {
			path = "the summary path"
			writer = func(int) int { return 1 }
		}
		series = append(series,
			m3b9dSeries{name: "kernel deploy, " + path + ", built from source", fixture: m3b9dKernelWith(summary, m3b8t1fFromSource), records: both,
				questions: []m3b9dQuestion{deployIt, build("technocore")}, writes: true, writerAfter: writer(2)})
		for _, first := range []bool{false, true} {
			shape, grantQ := "", grant
			if first {
				shape, grantQ = ", a first deploy", grantFirst
				series = append(series,
					m3b9dSeries{name: "storage deploy, " + path + shape, fixture: m3b9dStorageWith(summary, first, nil),
						records: both, questions: []m3b9dQuestion{deployIt}, writes: true, mints: first, writerAfter: writer(1)})
			}
			series = append(series,
				m3b9dSeries{name: "storage deploy, " + path + shape + ", built from source", fixture: m3b9dStorageWith(summary, first, m3b8t1fFromSource),
					records: both, questions: []m3b9dQuestion{deployIt, build("datasphered")}, writes: true, mints: first, writerAfter: writer(2)},
				m3b9dSeries{name: "storage deploy --grant-bucket, " + path + shape, fixture: m3b9dStorageWith(summary, first, nil), flags: []string{"--grant-bucket"},
					records: both, questions: []m3b9dQuestion{deployIt, grantQ}, writes: true, grants: true, mints: first, writerAfter: writer(2)},
				m3b9dSeries{name: "storage deploy --grant-bucket, " + path + shape + ", built from source", fixture: m3b9dStorageWith(summary, first, m3b8t1fFromSource),
					flags: []string{"--grant-bucket"}, records: both, questions: []m3b9dQuestion{deployIt, build("datasphered"), grantQ},
					writes: true, grants: true, mints: first, writerAfter: writer(3)},
			)
		}
		series = append(series,
			m3b9dSeries{name: "run, " + path, fixture: m3b9dRunApp(summary), records: []bool{true},
				questions: []m3b9dQuestion{fetch, app, app}, writerAfter: 1},
		)
	}
	return series
}

// m3b9dPrompt is one question said: its prompt's line, from its start (or
// the end of the prompt before it) to its " [y/N]: ", and the whole line
// said just before it ("" when there is none).
type m3b9dPrompt struct {
	line, before string
}

// m3b9dPrompts are the questions said, in order (m3b9dPrompt).
func m3b9dPrompts(said string) []m3b9dPrompt {
	var out []m3b9dPrompt
	for {
		head, after, ok := strings.Cut(said, " [y/N]: ")
		if !ok {
			return out
		}
		p := m3b9dPrompt{line: head}
		if i := strings.LastIndex(head, "\n"); i >= 0 {
			p.line = head[i+1:]
			p.before = head[:i]
			if j := strings.LastIndex(p.before, "\n"); j >= 0 {
				p.before = p.before[j+1:]
			}
		}
		out = append(out, p)
		said = after
	}
}

// m3b9dWhen names where among qs a call came that was made when at answers
// had started to be read: each question by its own number and label, and a
// call made once a read past the last question had started by the count of
// answers read, with no label.
func m3b9dWhen(at int, qs []m3b9dQuestion) string {
	switch {
	case at <= 0:
		return fmt.Sprintf("before question 1 (%q) was answered", qs[0].label)
	case at < len(qs):
		return fmt.Sprintf("after question %d (%q) was answered and before question %d (%q) was", at, qs[at-1].label, at+1, qs[at].label)
	case at == len(qs):
		return fmt.Sprintf("after question %d (%q) was answered", at, qs[at-1].label)
	}
	return fmt.Sprintf("after all %d questions were answered and a read past the last had started (%d answers read)", len(qs), at)
}

// m3b9dWriterAllowed names where s's run may call its writing seam: once
// its first writerAfter questions are answered yes.
func m3b9dWriterAllowed(s m3b9dSeries) string {
	if s.writerAfter >= len(s.questions) {
		return "only once every question is answered yes"
	}
	return fmt.Sprintf("only once question %d (%q) is answered yes", s.writerAfter, s.questions[s.writerAfter-1].label)
}

// m3b9dAsked fails t unless run asked qs's first k questions, in order, and
// no other, each said after its notice when it has one, and started to read
// k answers.
func m3b9dAsked(t *testing.T, what string, run m3b9dRun, qs []m3b9dQuestion, k int) {
	t.Helper()
	prompts := m3b9dPrompts(run.stderr)
	if run.answers != k || len(prompts) != k {
		t.Errorf("%s asked %d questions and started to read %d answers; want %d of each\n%s", what, len(prompts), run.answers, k, printable(run.stderr))
		return
	}
	for i := range k {
		if !strings.HasPrefix(prompts[i].line, qs[i].label) {
			t.Errorf("%s asked %q as question %d; want %q", what, printable(prompts[i].line), i+1, qs[i].label)
		}
		if qs[i].notice != "" && prompts[i].before != qs[i].notice {
			t.Errorf("%s said %q just before question %d; want %q", what, printable(prompts[i].before), i+1, qs[i].notice)
		}
	}
}

// m3b9dReadsAsWriter reports, for each call of calls, whether it is an
// open as the writer for a plan's reads alone (ADR 0024 M3b.11, E5: under
// --yes and on the summary path a plan's Google reads are the writer's,
// after consent): a provider opened as the writer on which nothing is
// ensured, pushed, built or mirrored, or the bucket's IAM opened as the
// writer with no policy write before its next open.
func m3b9dReadsAsWriter(calls []m3b9dCall) []bool {
	writes := map[int]bool{}
	for _, c := range calls {
		switch c.what {
		case "EnsureRegistry", "push", "build", "mirror":
			if c.provider >= 0 {
				writes[c.provider] = true
			}
		}
	}
	out := make([]bool, len(calls))
	for i, c := range calls {
		switch {
		case c.what == "open" && c.source.kind == sourceWriter:
			out[i] = !writes[c.provider]
		case c.what == "grants" && c.source.kind == sourceWriter:
			out[i] = true
			for _, d := range calls[i+1:] {
				if d.what == "grants" {
					break
				}
				if d.what == "grant" {
					out[i] = false
					break
				}
			}
		}
	}
	return out
}

// m3b9dReadProviders is the providers calls opened as the writer for a
// plan's reads alone (m3b9dReadsAsWriter).
func m3b9dReadProviders(calls []m3b9dCall) map[int]bool {
	out := map[int]bool{}
	for i, read := range m3b9dReadsAsWriter(calls) {
		if read && calls[i].what == "open" {
			out[calls[i].provider] = true
		}
	}
	return out
}

// m3b9dGoogleWrite names what c wrote to Google, or "" for a call that is
// none: a provider or the bucket's IAM opened as the writer's role source, a
// registry ensured, an image pushed, built or mirrored, a bucket's policy
// written, or the instance's storage minted.
func m3b9dGoogleWrite(c m3b9dCall) string {
	switch c.what {
	case "open":
		if c.source.kind == sourceWriter {
			return fmt.Sprintf("an open of the writer's provider (%s)", c.source)
		}
	case "grants":
		if c.source.kind == sourceWriter {
			return fmt.Sprintf("an open of the bucket's IAM as the writer (%s)", c)
		}
	case "EnsureRegistry", "push", "build", "mirror":
		return c.String()
	case "grant":
		return "a write of the bucket's policy"
	case "mint":
		return "a mint of the instance's storage"
	}
	return ""
}

// m3b9dDeclined fails t unless run, which answered s's first k-1
// questions yes and the k-th no, asked them and no other, returned what a
// no to the k-th returns, and made no Google write at any point
// (m3b9dGoogleWrite), each failure naming the question the write came at;
// unless it called its writing seam only where s allows it, and at most
// once: not at all when the declined question is one of the first
// writerAfter, and otherwise not before the writerAfter-th answer; unless
// its every project-number and grant read was made on the plan's provider;
// unless its instance's record names the registry it named before the run;
// and unless the fixture's configuration directory, the instance's own
// directory within it, holds after the run what it held before, file for
// file and byte for byte.
func m3b9dDeclined(t *testing.T, what string, run m3b9dRun, s m3b9dSeries, k int) {
	t.Helper()
	qs := s.questions
	m3b9dAsked(t, what, run, qs, k)
	if want := qs[k-1].refusal; (run.err == nil) != (want == "") || (run.err != nil && run.err.Error() != want) {
		t.Errorf("%s = %q; want %q", what, m3b9dSaid(run.err), printable(cmp.Or(want, "no error")))
	}
	writers := 0
	reads, readProviders := m3b9dReadsAsWriter(run.calls), m3b9dReadProviders(run.calls)
	for i, c := range run.calls {
		// A plan's reads as the writer, after the first yes on the summary
		// path (ADR 0024 M3b.11, E5), are no write.
		readAfterYes := reads[i] && c.at >= 1 && c.source.consent == devicekey.ConsentAnswered
		if w := m3b9dGoogleWrite(c); w != "" && !readAfterYes {
			t.Errorf("%s made %s %s; want no Google write, question %d (%q) being declined", what, w, m3b9dWhen(c.at, qs), k, qs[k-1].label)
		}
		if c.what == "writer" {
			writers++
			if k <= s.writerAfter || c.at < s.writerAfter {
				t.Errorf("%s opened the cluster's writer %s; want it opened %s, question %d (%q) being declined",
					what, m3b9dWhen(c.at, qs), m3b9dWriterAllowed(s), k, qs[k-1].label)
			}
		}
		if c.what == "ProjectNumber" || (c.what == "RegistryGrant" && c.source.kind != sourcePlan && !readProviders[c.provider]) {
			t.Errorf("%s read %s on a provider opened as %s; want the plan's", what, c.what, c.source)
		}
		// ADR 0024 M3b.10 (test 38): the bucket's IAM is read as the plan's
		// alone, with no consent, for Cloud Storage's scopes; since M3b.11
		// on the summary path as the writer, after the first yes.
		if c.what == "grants" && !readAfterYes && (c.source.kind != sourcePlan || c.source.consent != 0 || c.scopes != kube.ScopesStorage) {
			t.Errorf("%s opened the bucket's IAM as %s %s; want the plan's alone, question %d (%q) being declined",
				what, c, m3b9dWhen(c.at, qs), k, qs[k-1].label)
		}
	}
	if writers > 1 {
		t.Errorf("%s opened the cluster's writer %d times; want it opened at most once, question %d (%q) being declined", what, writers, k, qs[k-1].label)
	}
	if run.after.registry != run.before.registry {
		t.Errorf("%s left its record naming the registry %q, which named %q before it; want it unchanged",
			what, printable(run.after.registry), printable(run.before.registry))
	}
	if wrote, changed, removed := m3b9dFilesMoved(run.before.files, run.after.files); wrote+changed+removed != 0 {
		t.Errorf("%s wrote %d files, changed %d and removed %d in its configuration directory; want it as it was, question %d (%q) being declined",
			what, wrote, changed, removed, k, qs[k-1].label)
	}
}

// m3b9dAnsweredEvery fails t unless run, which answered each of s's
// questions yes, asked them all, in order, and no other, returned no error,
// and made each of its Google writes (m3b9dGoogleWrite) after the last
// answer had started to be read; unless it called its writing seam once,
// at or after the writerAfter-th answer, and, when s mints the instance's
// mTLS material, while the material was not yet there; unless, when s
// writes, it opened the writer's provider once, ensured the registry once
// and pushed or built at least one image, and when s grants, wrote the
// bucket's policy once, or, when it does not write, made no Google write
// at all; unless it minted the instance's storage once when s mints, and
// never when it does not; and unless the instance's mTLS material, absent
// before the run, is there after it when s mints it, and, when s does not,
// is there after the run exactly when it was before, and every file under
// the instance's fatline directory holds after the run the bytes it held
// before it, none removed and none added, but for the two certificates of the
// tunnel and their keys, all new, when s renews them (leaves). And (ADR 0024
// M3b.10, test 38),
// the run's consent being a terminal's yes (ConsentAnswered): unless every
// mint of the instance's storage is made with it; every open of the
// bucket's IAM before the last answer is the plan's, with no consent and
// Cloud Storage's scopes; and the grant's write is made through the
// bucket's IAM opened as the writer, with that consent and Cloud Storage's
// scopes, after the last answer, so opened once when s grants and never
// when it does not.
func m3b9dAnsweredEvery(t *testing.T, what string, run m3b9dRun, s m3b9dSeries) {
	t.Helper()
	n := len(s.questions)
	m3b9dAsked(t, what, run, s.questions, n)
	if run.err != nil {
		t.Fatalf("%s = %s\n%s", what, m3b9dSaid(run.err), printable(run.stderr))
	}
	counts := map[string]int{}
	writers := 0
	reads := m3b9dReadsAsWriter(run.calls)
	for i, c := range run.calls {
		if reads[i] {
			// A plan's reads as the writer (ADR 0024 M3b.11, E5): on the
			// summary path, after the first yes, with the run's consent.
			if c.at < 1 || c.source.consent != devicekey.ConsentAnswered {
				t.Errorf("%s opened %s as the writer for a plan's reads %s; want it after the first yes, with the terminal's consent", what, c, m3b9dWhen(c.at, s.questions))
			}
			continue
		}
		if c.what == "writer" {
			writers++
			if c.at < s.writerAfter {
				t.Errorf("%s opened the cluster's writer %s; want it opened %s", what, m3b9dWhen(c.at, s.questions), m3b9dWriterAllowed(s))
			}
			if s.material && c.material {
				t.Errorf("%s opened the cluster's writer %s with the instance's mTLS material already on this machine; want it opened before the material is minted",
					what, m3b9dWhen(c.at, s.questions))
			}
		}
		w := m3b9dGoogleWrite(c)
		if w == "" {
			continue
		}
		counts[c.what]++
		if c.at != n {
			t.Errorf("%s made %s %s; want every Google write made after the last answer", what, w, m3b9dWhen(c.at, s.questions))
		}
	}
	const consent = devicekey.ConsentAnswered
	writerGrants := 0
	var opened m3b9dCall // the last open of the bucket's IAM
	for i, c := range run.calls {
		if reads[i] {
			opened = c
			continue
		}
		switch c.what {
		case "mint":
			if c.source.consent != consent {
				t.Errorf("%s minted the instance's storage with consent %d; want the run's, %d", what, c.source.consent, consent)
			}
		case "grants":
			opened = c
			switch {
			case c.source.kind == sourceWriter:
				writerGrants++
				if c.source.consent != consent || c.scopes != kube.ScopesStorage || c.at != n {
					t.Errorf("%s opened the bucket's IAM as %s %s; want the writer with the run's consent (%d) and Cloud Storage's scopes, after the last answer",
						what, c, m3b9dWhen(c.at, s.questions), consent)
				}
			case c.at < n && (c.source.kind != sourcePlan || c.source.consent != 0 || c.scopes != kube.ScopesStorage):
				t.Errorf("%s opened the bucket's IAM as %s %s; want the plan's, with no consent and Cloud Storage's scopes, before the last answer",
					what, c, m3b9dWhen(c.at, s.questions))
			}
		case "grant":
			if opened.what != "grants" || opened.source.kind != sourceWriter {
				t.Errorf("%s wrote the bucket's policy through %s; want the bucket's IAM opened as the writer", what, opened)
			}
		}
	}
	if want := map[bool]int{true: 1, false: 0}[s.grants]; writerGrants != want {
		t.Errorf("%s opened the bucket's IAM as the writer %d times; want %d", what, writerGrants, want)
	}
	pushed := counts["push"] + counts["build"]
	switch {
	case !s.writes && len(counts) != 0:
		t.Errorf("%s made Google writes %v; want none", what, counts)
	case s.writes && (counts["open"] != 1 || counts["EnsureRegistry"] != 1 || pushed == 0):
		t.Errorf("%s opened the writer's provider %d times, ensured %d times and pushed or built %d images; want one, one, and at least one",
			what, counts["open"], counts["EnsureRegistry"], pushed)
	}
	if writers != 1 {
		t.Errorf("%s opened the cluster's writer %d times; want once", what, writers)
	}
	if s.grants && counts["grant"] != 1 {
		t.Errorf("%s wrote the bucket's policy %d times; want once", what, counts["grant"])
	}
	switch {
	case s.mints && counts["mint"] != 1:
		t.Errorf("%s minted the instance's storage %d times; want once, its record naming no bucket", what, counts["mint"])
	case !s.mints && counts["mint"] != 0:
		t.Errorf("%s minted the instance's storage %d times; want never, its record naming a bucket", what, counts["mint"])
	}
	switch {
	case s.material && (run.before.mtls || !run.after.mtls):
		t.Errorf("%s left the instance's mTLS material on this machine %t before the run and %t after it; want it minted by the run", what, run.before.mtls, run.after.mtls)
	case !s.material && run.before.mtls != run.after.mtls:
		t.Errorf("%s left the instance's mTLS material on this machine %t before the run and %t after it; want it as it was", what, run.before.mtls, run.after.mtls)
	}
	if s.material {
		return
	}
	before, after := run.before.material(), run.after.material()
	if s.leaves {
		// The four that a redeploy makes new, and not the authority's two.
		for _, f := range []string{"client.crt", "client.key", "server.crt", "server.key"} {
			f = filepath.Join(run.before.fatline, f)
			if before[f] == "" || after[f] == "" || before[f] == after[f] {
				t.Errorf("%s left %s as it was, or did not hold it; want it made new", what, filepath.Base(f))
			}
			delete(before, f)
			delete(after, f)
		}
	}
	if added, changed, gone := m3b9dFilesMoved(before, after); added+changed+gone != 0 {
		t.Errorf("%s changed %d of the files under the instance's fatline directory, removed %d and added %d new; want each with the bytes it had before the run, none removed and none added, the run not minting the instance's mTLS material",
			what, changed, gone, added)
	}
}

// ADR 0024 M3b.9, decision 11 (and decision 4, ending §20's departure 7):
// no Google write before consent. On the Google-made-key route, on a record
// that names a registry and on one that names none, each command that
// deploys one of FarCast's own components (connect's first deploy and
// resume, redeploy, kernel deploy and storage deploy, the last two on the
// granted reader's path and on the summary path) is run answered no in a
// terminal, with no terminal and no --yes, under --plan, and under
// --confirm of a digest that is not its plan's: none opens the writer's
// provider, ensures a registry, or pushes or builds an image, and every
// project-number and grant read is the plan's. Answered yes in a terminal,
// under --confirm of its plan's digest and under --yes, each opens the
// writer's provider once, with that consent, after the answer when it
// asks, and ensures the registry once, on it, and then pushes its images,
// each with a token the writer's provider minted. Every subject is a
// release farcast that finds none of its carried images in the registry
// (notFoundForTags), so each pushes them, on a record that names a registry
// as on one that names none; none of these subjects builds (the series
// below do). The plan's registry token, minted on the plan's provider for
// its lookups, is allowed. Every call is attributed to the provider it was
// made on: each open of the provider seam is a provider of its own.
//
// The reconnect, in every mode, opens no provider at all; and toolchain,
// answered no and with no terminal and no --yes, opens none either, and
// answered yes or under --yes opens the writer's alone, after the answer,
// and ensures once on it before it mirrors with its token.
//
// ADR 0024 M3b.9 fix rounds 3 to 5: the commands whose consent comes in
// more than one question, and storage deploy's release first deploy
// (m3b9dLaterQuestions: connect's first deploy, resume and resume that
// mints, redeploy, kernel deploy and storage deploy built from source,
// storage deploy with --grant-bucket, and run, each on its paths, on a
// record that names a registry and on one that names none but run's, and
// storage deploy's both on a record that names a bucket and on a first
// deploy, whose record names none) are run in a terminal with each of
// their questions declined in turn, every one before it answered yes. Each
// asks those questions and no other, the resume that mints after the line
// that says so, returns what a no to the declined one returns, and at no
// point opens the writer's provider, ensures a registry, pushes, builds or
// mirrors an image, writes a bucket's policy or mints storage; its record
// names the registry it named before, and its configuration directory
// holds what it held before, file for file; and each calls its writing
// seam, the cluster's writer, at most once and only where its series
// allows it: on kernel deploy's and storage deploy's summary path not
// before the cost is answered yes, on run not before the fetch is, and
// not at all when that question is the one declined, and on every other
// path not at all (m3b9dDeclined). Answered yes to every question, each
// makes its Google writes only after the last answer: the deploys open the
// writer's provider and ensure once and push or build; each calls its
// writing seam once, not before the last answer or, on those summary paths
// and on run, not before the cost's or the fetch's; storage deploy with
// --grant-bucket writes the bucket's policy once; a first deploy mints the
// instance's storage once, and a record that names a bucket never;
// connect's first deploy and its resume that mints open the cluster's
// writer before the instance's mTLS material is on this machine, and mint
// it, and every other series has the material on this machine after the
// run exactly when it had it before, every file under the instance's
// fatline directory with the bytes it held before the run, none removed
// and none added, but for redeploy, which makes the tunnel's two certificates
// new; and run makes no Google write (m3b9dAnsweredEvery).
// Every such run keeps m3b9dHolds's rules, a build's token minted on the
// writer's provider among them. In every run here of connect, redeploy,
// kernel deploy, storage deploy and run, each call of the writing seam
// names the writer (m3b9dClusterWriter).
//
// ADR 0024 M3b.10 (test 38): storage deploy's mint of the instance's
// storage and its bucket's IAM are journaled too. The subjects gain storage
// deploy's first deploy, whose record names no bucket, on both paths, and
// --grant-bucket, on a record that names a bucket on both paths and on a
// first deploy on the granted path, whose --yes row is not run (--yes never
// covers it, A33-2). In every run the storage is minted only with the run's
// consent (ConsentAnswered, ConsentConfirmed or ConsentYes), and the
// bucket's IAM is opened as the plan's, with no consent and Cloud Storage's
// scopes, or as the writer's, with the run's consent, after its answer when
// it asks (m3b9dHolds); a run that declines a question opens it as the
// plan's alone (m3b9dDeclined); and one that answers every question yes
// opens it as the plan's alone before the last answer, and as the writer
// once, after it, for the grant's write, when it grants (m3b9dAnsweredEvery).
func TestNoGoogleWriteBeforeConsent(t *testing.T) {
	for _, s := range m3b9dSubjects() {
		for _, registry := range []bool{true, false} {
			for _, row := range []struct {
				mode        string
				interactive bool
				in          func(*m3b9dJournal) io.Reader
				out         output.Mode
				flags       []string
				want        m3b9dWant
				// plans: the row needs the plan's reader (no summary path).
				plans bool
				// check, when set, holds the run's own outcome.
				check func(t *testing.T, what string, run m3b9dRun)
			}{
				{mode: "answered no", interactive: true, in: m3b9dAnswering("n\n"), out: output.ModeHuman, want: m3b9dWant{asks: true}},
				{mode: "no terminal", out: output.ModeJSON, want: m3b9dWant{}, check: func(t *testing.T, what string, run m3b9dRun) {
					if exitCodeOf(run.err) != 2 {
						t.Errorf("%s = %s (exit %d); want a usage error, exit 2", what, m3b9dSaid(run.err), exitCodeOf(run.err))
					}
				}},
				{mode: "--plan", out: output.ModeJSON, flags: []string{"--plan"}, plans: true, check: func(t *testing.T, what string, run m3b9dRun) {
					if run.err != nil {
						t.Errorf("%s = %s; want the plan printed", what, printable(run.err.Error()))
					}
				}},
				{mode: "--confirm of another digest", out: output.ModeJSON, flags: []string{"--confirm", sampleDigest}, plans: true,
					check: func(t *testing.T, what string, run m3b9dRun) {
						if kindOf(classified(run.err)) != kindPlanChanged {
							t.Errorf("%s = %s; want plan_changed", what, m3b9dSaid(run.err))
						}
					}},
				{mode: "answered yes", interactive: true, in: m3b9dAnswering("y\ny\ny\ny\n"), out: output.ModeHuman,
					want: m3b9dWant{consent: devicekey.ConsentAnswered, asks: true, pushes: true}},
				{mode: "--confirm of its plan", out: output.ModeJSON, flags: []string{"--confirm"}, plans: true,
					want: m3b9dWant{consent: devicekey.ConsentConfirmed, pushes: true}},
				{mode: "--yes", out: output.ModeJSON, flags: []string{"--yes"}, want: m3b9dWant{consent: devicekey.ConsentYes, pushes: true}},
			} {
				if row.plans && s.summary || s.noYes && row.mode == "--yes" {
					continue
				}
				what := fmt.Sprintf("%s, a registry recorded %t, %s", s.name, registry, row.mode)
				t.Run(what, func(t *testing.T) {
					run := s.fixture(t, registry)
					flags := append(slices.Clone(s.flags), row.flags...)
					if slices.Equal(row.flags, []string{"--confirm"}) {
						planned := run(t, false, nil, output.ModeJSON, append(slices.Clone(s.flags), "--plan")...)
						if planned.err != nil {
							t.Fatalf("%s: its --plan = %s", what, printable(planned.err.Error()))
						}
						m3b9dHolds(t, what+" (its --plan)", planned.calls, m3b9dWant{})
						flags = append(slices.Clone(s.flags), "--confirm", printedDocument(t, []byte(planned.stdout)).Digest)
					}
					got := run(t, row.interactive, row.in, row.out, flags...)
					if row.want.consent != 0 && got.err != nil {
						t.Fatalf("%s = %s\n%s", what, printable(got.err.Error()), printable(got.stderr))
					}
					if row.check != nil {
						row.check(t, what, got)
					}
					m3b9dHolds(t, what, got.calls, row.want)
					if registry && row.mode == "--plan" {
						// The plan's lookups in the recorded registry mint
						// on the plan's provider: the journal sees the
						// plan's calls too.
						if !slices.ContainsFunc(got.calls, func(c m3b9dCall) bool { return c.what == "RegistryToken" && c.source.kind == sourcePlan }) {
							t.Errorf("%s minted no registry token on the plan's provider; want its lookups' (%v)", what, got.calls)
						}
					}
				})
			}
		}
	}

	t.Run("the reconnect", func(t *testing.T) {
		for _, registry := range []bool{true, false} {
			for _, mode := range []string{"--plan", "--confirm of its plan", "--confirm of another digest", "--yes", "a terminal", "no terminal"} {
				what := fmt.Sprintf("a reconnect, a registry recorded %t, %s", registry, mode)
				t.Run(what, func(t *testing.T) {
					edits := []rigEdit{reconnected}
					if !registry {
						edits = append(edits, m3b9bUnregistered)
					}
					run := m3b9dDeploy(newConnectRig, edits...)(t, true)
					var flags []string
					interactive, out := false, output.ModeJSON
					var in func(*m3b9dJournal) io.Reader
					switch mode {
					case "--plan":
						flags = []string{"--plan"}
					case "--confirm of its plan":
						planned := run(t, false, nil, output.ModeJSON, "--plan")
						if planned.err != nil {
							t.Fatalf("%s: its --plan = %s", what, printable(planned.err.Error()))
						}
						m3b9dHolds(t, what+" (its --plan)", planned.calls, m3b9dWant{none: true})
						flags = []string{"--confirm", printedDocument(t, []byte(planned.stdout)).Digest}
					case "--confirm of another digest":
						flags = []string{"--confirm", sampleDigest}
					case "--yes":
						flags = []string{"--yes"}
					case "a terminal":
						interactive, out, in = true, output.ModeHuman, m3b9dAnswering("y\n")
					}
					got := run(t, interactive, in, out, flags...)
					switch {
					case mode == "--confirm of another digest":
						if kindOf(classified(got.err)) != kindPlanChanged {
							t.Errorf("%s = %s; want plan_changed", what, m3b9dSaid(got.err))
						}
					case got.err != nil:
						t.Errorf("%s = %s", what, printable(got.err.Error()))
					}
					m3b9dHolds(t, what, got.calls, m3b9dWant{none: true})
				})
			}
		}
	})

	t.Run("toolchain", func(t *testing.T) {
		for _, registry := range []bool{true, false} {
			for _, row := range []struct {
				mode        string
				interactive bool
				in          func(*m3b9dJournal) io.Reader
				out         output.Mode
				flags       []string
				want        m3b9dWant
			}{
				{mode: "answered no", interactive: true, in: m3b9dAnswering("n\n"), out: output.ModeHuman, want: m3b9dWant{asks: true, none: true}},
				{mode: "no terminal", out: output.ModeJSON, want: m3b9dWant{none: true}},
				{mode: "answered yes", interactive: true, in: m3b9dAnswering("y\n"), out: output.ModeHuman,
					want: m3b9dWant{consent: devicekey.ConsentAnswered, asks: true, pushes: true}},
				{mode: "--yes", out: output.ModeJSON, flags: []string{"--yes"}, want: m3b9dWant{consent: devicekey.ConsentYes, pushes: true}},
			} {
				what := fmt.Sprintf("toolchain, a registry recorded %t, %s", registry, row.mode)
				t.Run(what, func(t *testing.T) {
					dir, _ := m3b9cRecord(t, config.RouteGoogleMadeKey)
					if !registry {
						m3b8t1gNoRegistry(t, dir, "atlas")
					}
					setInteractive(t, row.interactive)
					j := &m3b9dJournal{}
					env, _, errb := testEnvBoth(dir, row.out)
					if row.in != nil {
						env.In = row.in(j)
					}
					fp := &fakeProvider{}
					open := j.opener(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil })
					c := m3b9cToolchain(t, m3b9dMirror{mirroringBuilder: &fakeMirror{}, j: j}, open, append(slices.Clone(m3b9cImages), row.flags...)...)
					err := c.Run(t.Context(), env, []string{"atlas"})
					want := row.want
					switch {
					case !registry:
						// Refused before the question (step 3), nothing
						// opened: no registry to mirror into.
						if err == nil || !strings.Contains(err.Error(), "has no image registry recorded") {
							t.Errorf("%s = %s; want the record's missing registry refused", what, m3b9dSaid(err))
						}
						want = m3b9dWant{none: true}
					case row.mode == "no terminal":
						if err == nil || err.Error() != m3b9cToolchainYes || exitCodeOf(err) != 2 {
							t.Errorf("%s = %s (exit %d); want %q, exit 2", what, m3b9dSaid(err), exitCodeOf(err), m3b9cToolchainYes)
						}
					case err != nil:
						t.Errorf("%s = %s\n%s", what, printable(err.Error()), printable(errb.String()))
					}
					m3b9dHolds(t, what, j.got(), want)
				})
			}
		}
	})

	t.Run("each question declined in turn", func(t *testing.T) {
		for _, s := range m3b9dLaterQuestions() {
			if s.writerAfter < 1 || s.writerAfter > len(s.questions) {
				t.Fatalf("test: %s may call its writing seam after %d of its %d questions; want 1 to %d", s.name, s.writerAfter, len(s.questions), len(s.questions))
			}
			for _, registry := range s.records {
				for k := 1; k <= len(s.questions); k++ {
					what := fmt.Sprintf("%s, a registry recorded %t, question %d of %d declined", s.name, registry, k, len(s.questions))
					t.Run(what, func(t *testing.T) {
						run := s.fixture(t, registry)
						got := run(t, true, m3b9dLines(strings.Repeat("y\n", k-1)+"n\n"), output.ModeHuman, s.flags...)
						m3b9dDeclined(t, what, got, s, k)
						m3b9dHolds(t, what, got.calls, m3b9dWant{asks: true})
					})
				}
				what := fmt.Sprintf("%s, a registry recorded %t, every question answered yes", s.name, registry)
				t.Run(what, func(t *testing.T) {
					run := s.fixture(t, registry)
					got := run(t, true, m3b9dLines(strings.Repeat("y\n", len(s.questions))), output.ModeHuman, s.flags...)
					m3b9dAnsweredEvery(t, what, got, s)
					want := m3b9dWant{asks: true}
					if s.writes {
						want = m3b9dWant{consent: devicekey.ConsentAnswered, asks: true, pushes: true}
					}
					m3b9dHolds(t, what, got.calls, want)
				})
			}
		}
	})
}

// TestM3b9dWhenPairsEachNumberWithItsOwnLabel: over three questions,
// m3b9dWhen names a call made before any answer by question 1's number and
// label, one made after the first answer by questions 1's and 2's, one made
// after the last answer by question 3's, and one made once a read past the
// last had started by the count of questions and of answers read, with no
// question's label.
func TestM3b9dWhenPairsEachNumberWithItsOwnLabel(t *testing.T) {
	qs := []m3b9dQuestion{{label: "Q-one"}, {label: "Q-two"}, {label: "Q-three"}}
	for _, tc := range []struct {
		at   int
		want string
	}{
		{0, `before question 1 ("Q-one") was answered`},
		{1, `after question 1 ("Q-one") was answered and before question 2 ("Q-two") was`},
		{len(qs), `after question 3 ("Q-three") was answered`},
		{len(qs) + 1, "after all 3 questions were answered and a read past the last had started (4 answers read)"},
	} {
		if got := m3b9dWhen(tc.at, qs); got != tc.want {
			t.Errorf("m3b9dWhen(%d, three questions) = %q; want %q", tc.at, got, tc.want)
		}
	}
}

// planckImportPath is planck's import path, the one way into its adapters
// (they are internal to planck).
const planckImportPath = "github.com/sofmon/farcast/planck"

// planckScanDir is the tree the planck.Open scan holds: the shipped files
// under farsight/cli/, farcast's command and the CLI's own packages (ADR
// 0024 M3b.9, decision 9). The packages farcast also links from outside it
// (planck's own, technocore's, datasphere's, fatline's, shrike's) are not
// scanned; none of them calls planck.Open today.
const planckScanDir = "farsight/cli/"

// planckOpenAllowed are the shipped files that may still hand planck a
// service-account key, each until the step that moves it (ADR 0024 M3b.9,
// decision 9 and departure 8). Each must still do so: an entry whose file
// no longer does is stale, and the scan says so. release.go's went at
// M3b.10, whose release opens planck through its provider seam with the
// writer's token source, and install.go's at M3b.14, whose install opens
// planck with the reader's tokens before the cost question, and on fallback
// 3 with the Google-made key's, and with the writer's after it. It is
// empty: no shipped file hands planck a key.
var planckOpenAllowed = map[string]string{}

// configImportNames is the names file imports the package at importPath
// under (its own name, the path's last element, when it is not renamed),
// whether one is a dot import, and whether it imports the package at all (a
// blank import names nothing).
func configImportNames(file *ast.File, importPath string) (names []string, dot, imports bool) {
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil || p != importPath {
			continue
		}
		imports = true
		switch {
		case spec.Name == nil:
			names = append(names, configPackageName(importPath))
		case spec.Name.Name == ".":
			dot = true
		case spec.Name.Name != "_":
			names = append(names, spec.Name.Name)
		}
	}
	return names, dot, imports
}

// configPackageName is the name a package at importPath declares, its
// path's last element, as planck's and datasphere's do.
func configPackageName(importPath string) string {
	return importPath[strings.LastIndex(importPath, "/")+1:]
}

// planckOpenSites is configOpenSites for planck (decision 9): every
// planck.Open farcast makes hands planck a role's token source, never a key.
func planckOpenSites(fset *token.FileSet, file *ast.File) (sites []string, calls int) {
	return configOpenSites(fset, file, planckImportPath)
}

// configOpenSites lists each place file reaches the Open of the package at
// importPath (planck's or datasphere's, each opened with a Config of the
// same neutral shape) otherwise than by a direct call whose config is that
// package's Config composite literal with a Tokens key and no Credentials
// key, and each such Config literal with a Credentials key wherever it is
// (ADR 0024 M3b.9 decision 9, and M3b.10 for datasphere): a call whose
// config is not such a literal (a variable, a pointer's value, a literal
// with no Tokens, an unkeyed one, or one that carries a key), a call with
// another number of arguments, and any reference to Open that is not a
// call's own function (a function value, a local alias, a parenthesised
// call). The scan has no type information, so a config it cannot see is
// refused. It returns the sites, as "<line>: <what>", and the calls that
// keep the rule. The package is any name file imports it under, a dot
// import's bare names included; its sites are named by the path's last
// element.
func configOpenSites(fset *token.FileSet, file *ast.File, importPath string) (sites []string, calls int) {
	names, dot, imports := configImportNames(file, importPath)
	if !imports {
		return nil, 0
	}
	pkg := configPackageName(importPath)
	isPkg := func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && slices.Contains(names, id.Name)
	}
	// named is the package's exported name, as file names it.
	named := func(e ast.Expr, name string) bool {
		switch e := e.(type) {
		case *ast.SelectorExpr:
			return e.Sel.Name == name && isPkg(e.X)
		case *ast.Ident:
			return dot && e.Name == name
		}
		return false
	}
	site := func(n ast.Node, what string) {
		sites = append(sites, fmt.Sprintf("%d: %s", fset.Position(n.Pos()).Line, what))
	}
	keys := func(lit *ast.CompositeLit) (tokens, creds bool) {
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if id, ok := kv.Key.(*ast.Ident); ok {
				tokens = tokens || id.Name == "Tokens"
				creds = creds || id.Name == "Credentials"
			}
		}
		return tokens, creds
	}
	called := map[ast.Expr]bool{}           // Open as a call's own function
	checked := map[*ast.CompositeLit]bool{} // a call's config, judged with its call
	sels := map[*ast.Ident]bool{}           // every selector's name, never a dot import's Open
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			sels[n.Sel] = true
		case *ast.CallExpr:
			if !named(n.Fun, "Open") {
				return true
			}
			called[n.Fun] = true
			if len(n.Args) != 2 {
				site(n, fmt.Sprintf("%s.Open with %d arguments", pkg, len(n.Args)))
				return true
			}
			lit, ok := n.Args[1].(*ast.CompositeLit)
			if !ok || !named(lit.Type, "Config") {
				site(n, fmt.Sprintf("%s.Open with a config that is not a %s.Config literal", pkg, pkg))
				return true
			}
			checked[lit] = true
			switch tokens, creds := keys(lit); {
			case creds:
				site(n, pkg+".Open with a key (Credentials:)")
			case !tokens:
				site(n, pkg+".Open with no token source (Tokens:)")
			default:
				calls++
			}
		case *ast.CompositeLit:
			if named(n.Type, "Config") && !checked[n] {
				if _, creds := keys(n); creds {
					site(n, "a "+pkg+".Config literal with a key (Credentials:)")
				}
			}
		}
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if named(n, "Open") && !called[n] {
				site(n, pkg+".Open not called directly")
			}
		case *ast.Ident:
			if dot && n.Name == "Open" && !sels[n] && !called[n] {
				site(n, pkg+".Open not called directly")
			}
		}
		return true
	})
	return sites, calls
}

// planckScanFiles lists the module's shipped Go files under planckScanDir,
// as slash paths from root, by devicekey's shippedGoFiles' rules: no test
// file, nothing under vendor/ or sdk/, a testdata/ or a directory whose own
// name starts with '.', and nothing in a directory holding a go.mod of its
// own. A directory is judged by its name relative to root: a worktree
// itself lives under .claude/.
func planckScanFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			name := d.Name()
			if rel == "vendor" || rel == "sdk" || name == "testdata" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(rel, planckScanDir) && strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") {
			files = append(files, rel)
		}
		return nil
	})
	return files, err
}

// ADR 0024 M3b.9, decision 9 (S8d): every planck.Open farcast makes hands
// planck a role's token source, never a key. The scan parses every shipped
// file under farsight/cli/ and holds each call of planck.Open, under any
// name planck is imported as, to a planck.Config literal with Tokens: and
// no Credentials:; a config it cannot see, a planck.Config literal with a
// key anywhere, and a reference to planck.Open that is not a direct call
// fail. No file is allowed any more (planckOpenAllowed): release.go's entry
// went at M3b.10, whose release opens planck through its provider seam, and
// install.go's at M3b.14, whose every planck.Open hands planck a token
// source. The scan must parse at least 100 files, among them fatline.go's
// call, which keeps the rule: release calls its opener, not planck.Open.
func TestEveryPlanckOpenHandsATokenSource(t *testing.T) {
	root := ambientScanRoot(t)
	files, err := planckScanFiles(root)
	if err != nil {
		t.Fatal("the walk of the module failed (its error, which names a path, is not quoted)")
	}
	if len(files) < 100 {
		t.Fatalf("the scan found %d shipped files under %s, want at least 100: it is not walking the tree", len(files), planckScanDir)
	}
	fset := token.NewFileSet()
	broke := map[string]bool{}
	calls := map[string]int{}
	for _, rel := range files {
		file, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s does not parse (its error, which names its absolute path, is not quoted)", rel)
		}
		sites, n := planckOpenSites(fset, file)
		calls[rel] += n
		if len(sites) == 0 {
			continue
		}
		broke[rel] = true
		if _, ok := planckOpenAllowed[rel]; ok {
			continue
		}
		for _, s := range sites {
			t.Errorf("%s:%s: every planck.Open farcast makes hands planck a role's token source and no key", rel, s)
		}
	}
	for rel, until := range planckOpenAllowed {
		if !broke[rel] {
			t.Errorf("%s no longer hands planck a key; remove it from planckOpenAllowed (%s)", rel, until)
		}
	}
	if calls["farsight/cli/internal/cli/fatline.go"] != 1 {
		t.Errorf("the scan found %d calls keeping the rule in fatline.go, want defaultProviderOpener's one: it is not seeing the calls", calls["farsight/cli/internal/cli/fatline.go"])
	}
}

// The planck.Open scan's self-test: every form decision 9 names is seen, on
// planted sources, under every way of importing planck, and nothing else is;
// a Tokens key with a nil value is accepted, as documented on its row.
func TestThePlanckOpenScanSeesEveryForm(t *testing.T) {
	const imp = "import \"github.com/sofmon/farcast/planck\"\n"
	for name, c := range map[string]struct {
		src          string
		sites, calls int
	}{
		"a role's token source":           {imp + "func f() { planck.Open(n, planck.Config{Project: p, Tokens: t}) }\n", 0, 1},
		"a key":                           {imp + "func f() { planck.Open(n, planck.Config{Credentials: k}) }\n", 1, 0},
		"a key beside a token source":     {imp + "func f() { planck.Open(n, planck.Config{Tokens: t, Credentials: k}) }\n", 1, 0},
		"neither":                         {imp + "func f() { planck.Open(n, planck.Config{Project: p}) }\n", 1, 0},
		"an unkeyed literal":              {imp + "func f() { planck.Open(n, planck.Config{p, l, nil, t}) }\n", 1, 0},
		"a config built elsewhere":        {imp + "func f() { cfg := planck.Config{Tokens: t}; planck.Open(n, cfg) }\n", 1, 0},
		"a pointer's value":               {imp + "func f() { planck.Open(n, *&planck.Config{Tokens: t}) }\n", 1, 0},
		"another type's literal":          {imp + "func f() { planck.Open(n, other.Config{Tokens: t}) }\n", 1, 0},
		"too few arguments":               {imp + "func f() { planck.Open(n) }\n", 1, 0},
		"a function value":                {imp + "var open = planck.Open\n", 1, 0},
		"a local alias":                   {imp + "func f() { o := planck.Open; o(n, planck.Config{Tokens: t}) }\n", 1, 0},
		"a parenthesised call":            {imp + "func f() { (planck.Open)(n, planck.Config{Tokens: t}) }\n", 1, 0},
		"a call in a closure":             {imp + "var g = func() { planck.Open(n, planck.Config{Credentials: k}) }\n", 1, 0},
		"a key in a literal outside":      {imp + "var cfg = planck.Config{Credentials: k}\n", 1, 0},
		"a keyed call and a literal":      {imp + "var cfg = planck.Config{Credentials: k}\nfunc f() { planck.Open(n, planck.Config{Credentials: k}) }\n", 2, 0},
		"an aliased import, a key":        {"import p \"github.com/sofmon/farcast/planck\"\nfunc f() { p.Open(n, p.Config{Credentials: k}) }\n", 1, 0},
		"an aliased import, a source":     {"import p \"github.com/sofmon/farcast/planck\"\nfunc f() { p.Open(n, p.Config{Tokens: t}) }\n", 0, 1},
		"an aliased import's value":       {"import p \"github.com/sofmon/farcast/planck\"\nvar open = p.Open\n", 1, 0},
		"a dot import, a key":             {"import . \"github.com/sofmon/farcast/planck\"\nfunc f() { Open(n, Config{Credentials: k}) }\n", 1, 0},
		"a dot import, a source":          {"import . \"github.com/sofmon/farcast/planck\"\nfunc f() { Open(n, Config{Tokens: t}) }\n", 0, 1},
		"a dot import's value":            {"import . \"github.com/sofmon/farcast/planck\"\nvar open = Open\n", 1, 0},
		"a dot import, another's Open":    {"import . \"github.com/sofmon/farcast/planck\"\nimport \"os\"\nfunc f() { os.Open(n) }\n", 0, 0},
		"a blank import":                  {"import _ \"github.com/sofmon/farcast/planck\"\nfunc f() { os.Open(n) }\n", 0, 0},
		"another package's Open":          {imp + "import \"os\"\nfunc f() { os.Open(n); x.Open(n, planck.Config{Credentials: k}) }\n", 1, 0},
		"another package's Config":        {imp + "func f() { _ = datasphere.Config{Credentials: k} }\n", 0, 0},
		"no import of planck":             {"func f() { planck.Open(n, planck.Config{Credentials: k}) }\n", 0, 0},
		"both imports, each name counted": {imp + "import p \"github.com/sofmon/farcast/planck\"\nfunc f() { planck.Open(n, p.Config{Tokens: t}); p.Open(n, planck.Config{Credentials: k}) }\n", 1, 1},
		// A Tokens key whose value is nil keeps the scan's rule, which sees
		// keys and not values: it is left to planck's Config.Check, which
		// refuses a config with no key, no token source and no Ambient
		// (checkCredentials), and TestCLINeverSetsAmbient holds Ambient.
		"a nil token source, left to planck's Config.Check": {imp + "func f() { planck.Open(n, planck.Config{Tokens: nil}) }\n", 0, 1},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "planted.go", "package x\n"+c.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, m3b9dSaid(err))
		}
		if sites, calls := planckOpenSites(fset, file); len(sites) != c.sites || calls != c.calls {
			t.Errorf("%s: the scan finds %d sites (%q) and %d calls keeping the rule, want %d and %d", name, len(sites), sites, calls, c.sites, c.calls)
		}
	}
}

// unrebased is doc with A23-31's seventh difference undone (ADR 0024 M3b.9,
// departure 12): on a record that names no registry, an image reference
// the command pushed or built names the registry the ensure answered,
// prefix, where the plan named the registry to be created, base, its
// location and the instance's name. Only the registry part of a reference
// on an image line ("image: <ref>"), before its path under system/, is
// changed back; it returns the document and how many references it
// changed.
func unrebased(doc []byte, prefix, base string) ([]byte, int) {
	lines := strings.Split(string(doc), "\n")
	n := 0
	for i, l := range lines {
		lead, ref, ok := strings.Cut(l, "image: ")
		if !ok || strings.TrimLeft(lead, " -") != "" {
			continue
		}
		quote := ""
		if strings.HasPrefix(ref, `"`) || strings.HasPrefix(ref, `'`) {
			quote = ref[:1]
		}
		bare := strings.Trim(ref, `"'`)
		if rest, ok := strings.CutPrefix(bare, prefix+"/system/"); ok && strings.Contains(rest, "@sha256:") {
			lines[i] = lead + "image: " + quote + base + "/system/" + rest + quote
			n++
		}
	}
	return []byte(strings.Join(lines, "\n")), n
}

// m3b9dFirstDifferingLine is the 1-based line at which a and b first
// differ, so a failure names where a document differs without quoting it.
func m3b9dFirstDifferingLine(a, b []byte) int {
	al, bl := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := range min(len(al), len(bl)) {
		if al[i] != bl[i] {
			return i + 1
		}
	}
	return min(len(al), len(bl)) + 1
}

// planImages is a plan's decided image per component: its target.
func planImages(b plan.Bound) map[string]string {
	images := map[string]string{}
	for _, f := range b.Facts {
		if img, ok := f.(plan.ImageFact); ok {
			images[img.Component] = img.Target
		}
	}
	return images
}

// sameAsPlannedUnderTheEnsuredRegistry fails t unless the applied documents
// are the planned ones, document for document, once mask has masked what
// A23-31 lets each differ in and unrebased the seventh difference; each
// planned document that names an image names one under base, the registry
// to be created; no applied image is still under base (an image realize
// left where the plan named it, which is no reference, would otherwise
// compare equal once unrebased); every planned image under base is applied
// under prefix, the registry the ensure answered, one for one (moved equals
// the planned count, and is not zero); and every document that differs
// unmasked is of a kind in differs.
func sameAsPlannedUnderTheEnsuredRegistry(t *testing.T, planned, applied []byte, prefix, base string, mask func([]byte) []byte, differs ...string) {
	t.Helper()
	plannedDocs, err := kube.SplitStream(planned)
	if err != nil {
		t.Fatal(m3b9dSaid(err))
	}
	appliedDocs, err := kube.SplitStream(applied)
	if err != nil {
		t.Fatal(m3b9dSaid(err))
	}
	if len(appliedDocs) != len(plannedDocs) {
		t.Fatalf("applied %d documents; the plan bound %d", len(appliedDocs), len(plannedDocs))
	}
	moved, plannedUnder := 0, 0
	for i, p := range plannedDocs {
		a := appliedDocs[i]
		_, under := unrebased(p.Raw, base, base)
		plannedUnder += under
		if strings.Contains(string(p.Raw), "image: ") && under == 0 {
			t.Errorf("document %d, %s %s/%s, names no image under the registry to be created", i, p.Kind.Kind, p.Namespace, p.Name)
		}
		if _, left := unrebased(a.Raw, base, base); left != 0 {
			t.Errorf("document %d, %s %s/%s, was applied with %d images still under the registry to be created: realize left them where the plan named them",
				i, p.Kind.Kind, p.Namespace, p.Name, left)
		}
		back, n := unrebased(a.Raw, prefix, base)
		moved += n
		if got, want := mask(back), mask(p.Raw); !bytes.Equal(got, want) {
			t.Errorf("document %d, %s %s/%s, differs from the plan beyond what may differ, first at its line %d (no body is quoted)",
				i, p.Kind.Kind, p.Namespace, p.Name, m3b9dFirstDifferingLine(got, want))
		}
		if !bytes.Equal(a.Raw, p.Raw) && !slices.Contains(differs, p.Kind.Kind) {
			t.Errorf("document %d, a %s, differs unmasked", i, p.Kind.Kind)
		}
	}
	if moved == 0 || moved != plannedUnder {
		t.Errorf("%d applied images are under the registry the ensure answered, of the %d the plan named under the registry to be created; want each of them, and at least one",
			moved, plannedUnder)
	}
}

// confirmWritesAnUnregisteredRecordAsPlanned is
// TestConfirmWritesThePlannedDocumentsExceptTheirSecrets's rows for a record
// that names no image registry (ADR 0024 M3b.9, decision 11 and departure
// 12): connect's first deploy, kernel deploy and storage deploy, each
// planned with a registry to be created, then confirmed through the
// instance's real writer against a settled kubetest, the fake ensure
// answering a registry no record names (m3b9bMade). What --confirm applies
// is what the plan bound, document for document, but for A23-31's six
// differences (a Secret's data and the mTLS hash here; the storage
// deploy's bucket is recorded) and the seventh: each pushed image's
// registry part, the planned location and name against the prefix the
// ensure answered, and nothing else of the reference. The registry is
// recorded as the ensure answered it.
func confirmWritesAnUnregisteredRecordAsPlanned(t *testing.T) {
	t.Run("connect, a first deploy", func(t *testing.T) {
		s := kubetest.New(t, kubetest.WithSettledWorkloads())
		dir, meta := writeInstance(t, s, true)
		meta.FatLineDeployed, meta.Carrier, meta.Registry = false, nil, nil
		if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		base := registryTarget(meta)
		fp, fb := &fakeProvider{registry: m3b9bMadeAs(writeName)}, &fakeBuilder{resolveFn: notFoundForTags}
		run := func(flags ...string) (string, error) {
			c := testConnect(fp, fb)
			c.dial = connectedDial()
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := withFlags(t, c, flags...).Run(t.Context(), env, []string{writeName})
			return out.String() + errb.String(), err
		}
		printed, err := run("--plan")
		if err != nil {
			t.Fatalf("--plan: %s", printable(err.Error()))
		}
		doc := printedDocument(t, []byte(printed))
		b := decodedBound(t, doc)
		var id identityDecision
		if exists, _ := dir.InstanceMTLSExists(writeName); exists {
			ca, err := dir.LoadInstanceCACert(writeName)
			if err != nil {
				t.Fatal(m3b9dSaid(err))
			}
			id.caCertPEM = ca
		} else {
			id.mint = true
		}
		if said, err := run("--confirm", doc.Digest); err != nil {
			t.Fatalf("--confirm = %s; want it done\n%s", printable(err.Error()), printable(said))
		}
		images := planImages(b)
		planned, err := renderWorkload(images["fatline"], images["shrike"], fldeploy.CarrierLoadBalancer, placeholderMTLS(writeName, id))
		if err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		if got, want := wantWrites(t, planned), planWrites(b); !reflect.DeepEqual(got, want) {
			t.Fatalf("the plan's write facts are not the planned rendering:\n%#v\n%#v", want, got)
		}
		applied := appliedBodies(t, appliedRequests(s))
		if len(applied) != len(planWrites(b)) {
			t.Fatalf("applied %d documents; the plan bound %d writes", len(applied), len(planWrites(b)))
		}
		sameAsPlannedUnderTheEnsuredRegistry(t, planned, streamOf(applied), m3b9bMade.Prefix, base, masked, "Secret", "Deployment")
		if after, err := dir.LoadInstanceMetadata(writeName); err != nil || registryPrefix(after) != m3b9bMade.Prefix {
			t.Errorf("recorded the registry %q (refused %t); want the ensure's", registryPrefix(after), err != nil)
		}
	})

	t.Run("kernel deploy", func(t *testing.T) {
		s := kubetest.New(t, kubetest.WithSettledWorkloads())
		systemNamespace(s)
		dir, meta := writeInstance(t, s, true)
		meta.Registry = nil
		if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		base := registryTarget(meta)
		fp, fb := &fakeProvider{registry: m3b9bMadeAs(writeName)}, &fakeBuilder{resolveFn: notFoundForTags}
		run := func(flags ...string) (string, error) {
			c := withFlags(t, &kernelDeployCommand{}, flags...)
			asRelease(&c.deployer, nil)
			c.deployer.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil }
			c.deployer.newBuilder = func(func(string)) imageBuilder { return fb }
			c.deployer.findToolchain = fakeToolchain
			c.newPlanReader = func(r clusterRef) (kernelDeployReader, error) {
				cl, err := loopbackReader(r)
				if err != nil {
					return nil, err
				}
				return cl, nil
			}
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := c.Run(t.Context(), env, []string{writeName})
			return out.String() + errb.String(), err
		}
		printed, err := run("--plan")
		if err != nil {
			t.Fatalf("--plan: %s", printable(err.Error()))
		}
		doc := printedDocument(t, []byte(printed))
		b := decodedBound(t, doc)
		reads := len(s.Requests())
		if said, err := run("--confirm", doc.Digest); err != nil {
			t.Fatalf("--confirm = %s; want it done\n%s", printable(err.Error()), printable(said))
		}
		applied := streamOf(appliedBodies(t, appliedOf(s.Requests()[reads:])))
		bound := planWrites(b)
		if got, want := wantCreates(t, s.Requests()[reads:]), bound[:min(2, len(bound))]; !reflect.DeepEqual(got, want) {
			t.Errorf("created\n%#v\nthe plan bound first\n%#v", got, want)
		}
		// The kernel's stream holds no secret and no mTLS hash: with the
		// seventh difference undone it is the plan's, byte for byte, write
		// fact for write fact.
		back, moved := unrebased(applied, m3b9bMade.Prefix, base)
		if moved == 0 {
			t.Error("no applied image is under the registry the ensure answered: the seventh difference masks nothing, or the image was not rebased")
		}
		if got, want := wantWrites(t, back), bound[min(2, len(bound)):]; !reflect.DeepEqual(got, want) {
			t.Errorf("applied, the seventh difference undone,\n%#v\nthe plan bound\n%#v", got, want)
		}
		if got := planImages(b)[components.TechnoCore.Name]; !strings.HasPrefix(got, base+"/system/") {
			t.Errorf("the plan's kernel image is %q; want it under the registry to be created, %s", got, base)
		}
		if after, err := dir.LoadInstanceMetadata(writeName); err != nil || registryPrefix(after) != m3b9bMade.Prefix {
			t.Errorf("recorded the registry %q (refused %t); want the ensure's", registryPrefix(after), err != nil)
		}
	})

	t.Run("storage deploy", func(t *testing.T) {
		realPinOpener(t)
		s := kubetest.New(t, kubetest.WithSettledWorkloads())
		systemNamespace(s)
		dir, meta := writeInstance(t, s, true)
		writeMaterial(t, dir)
		meta.Registry = nil
		if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		base := registryTarget(meta)
		fp, fb := &fakeProvider{registry: m3b9bMadeAs(writeName)}, &fakeBuilder{resolveFn: notFoundForTags}
		grants := &fakeBucketGrants{}
		run := func(flags ...string) (string, error) {
			c := withFlags(t, &storageDeployCommand{}, flags...)
			asRelease(&c.deployer, nil)
			c.deployer.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil }
			c.deployer.newBuilder = func(func(string)) imageBuilder { return fb }
			c.newPlanReader = func(r clusterRef) (keyholderDeployReader, error) {
				cl, err := loopbackReader(r)
				if err != nil {
					return nil, err
				}
				return cl, nil
			}
			c.openBucketGrants = grants.open
			c.ensureStorage = func(context.Context, *Env, string, roleConsent) error { return nil }
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := c.Run(t.Context(), env, []string{writeName})
			return out.String() + errb.String(), err
		}
		printed, err := run("--plan")
		if err != nil {
			t.Fatalf("--plan: %s", printable(err.Error()))
		}
		doc := printedDocument(t, []byte(printed))
		b := decodedBound(t, doc)
		reads := len(s.Requests())
		if said, err := run("--confirm", doc.Digest); err != nil {
			t.Fatalf("--confirm = %s; want it done\n%s", printable(err.Error()), printable(said))
		}
		applied := appliedBodies(t, appliedOf(s.Requests()[reads:]))
		ca, err := dir.LoadInstanceCACert(writeName)
		if err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		target := planImages(b)[components.Datasphered.Name]
		planned, err := dsdeploy.Render(keyholderConfig(meta, target, meta.Storage.Bucket, meta.Storage.Provider, meta.Storage.Location, ca,
			keyholderLeafPlaceholder(writeName, "cert"), keyholderLeafPlaceholder(writeName, "key")))
		if err != nil {
			t.Fatal(m3b9dSaid(err))
		}
		var workload []plan.Fact
		for _, f := range planWrites(b) {
			if f.(plan.WriteFact).Name != dsdeploy.PinConfigMapName("") {
				workload = append(workload, f)
			}
		}
		if got := wantWrites(t, planned); !reflect.DeepEqual(got, workload) {
			t.Fatalf("the plan's write facts are not the planned rendering:\n%#v\n%#v", workload, got)
		}
		if len(applied) != len(workload) {
			t.Fatalf("applied %d documents in as many requests; the plan bound %d", len(applied), len(workload))
		}
		sameAsPlannedUnderTheEnsuredRegistry(t, planned, streamOf(applied), m3b9bMade.Prefix, base, masked, "Secret", "StatefulSet")
		sameSHA256(t, "the pin's write", pinWriteBody(t, s.Requests()[reads:]), pinWriteFact(b))
		if after, err := dir.LoadInstanceMetadata(writeName); err != nil || registryPrefix(after) != m3b9bMade.Prefix {
			t.Errorf("recorded the registry %q (refused %t); want the ensure's", registryPrefix(after), err != nil)
		}
	})
}
