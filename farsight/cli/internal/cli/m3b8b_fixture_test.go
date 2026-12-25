package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
	pbuild "github.com/sofmon/farcast/planck/build"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The fixture of builder B's tests of ADR 0024 M3b.8 (the commands whose
// plans read the cluster: kernel deploy, storage deploy, build, run, storage
// key pin and storage key rotate): the order a run reached its seams and its
// questions in, a terminal that logs each question it answers, and a record
// with no reader route (N1's summary path).

// m3b8bLog is the order a run reached its seams and its questions in, as
// "reader", "writer:<consent kind>" and "asked".
type m3b8bLog struct {
	mu     sync.Mutex
	events []string
}

func (l *m3b8bLog) add(e string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

// Events is what the log saw, in order.
func (l *m3b8bLog) Events() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

// opened logs a seam's open of ref: "writer:<kind>" for the writer, with
// the kind of the consent it was opened with (0 is none), and "reader"
// otherwise.
func (l *m3b8bLog) opened(ref clusterRef) {
	if ref.Identity == kube.Writer {
		l.add(fmt.Sprintf("writer:%d", ref.Consent.Kind()))
		return
	}
	l.add("reader")
}

// m3b8bWriter is the log's line of a writer opened with an answer in a
// terminal (devicekey.ConsentAnswered).
const m3b8bWriter = "writer:2"

// m3b8bAnswers is a terminal's answers, one line a read, as a terminal in
// canonical mode delivers them: each question reads its own line, and is
// logged as "asked" when it starts to. onAnswer, when set, runs as the n-th
// answer (from 1) is read.
type m3b8bAnswers struct {
	lines    []string
	log      *m3b8bLog
	onAnswer func(n int)
	n        int
	inLine   bool
}

// m3b8bTerminal is answers, each a line, logged on log.
func m3b8bTerminal(log *m3b8bLog, answers ...string) *m3b8bAnswers {
	lines := make([]string, len(answers))
	for i, a := range answers {
		lines[i] = a + "\n"
	}
	return &m3b8bAnswers{lines: lines, log: log}
}

func (a *m3b8bAnswers) Read(p []byte) (int, error) {
	if len(a.lines) == 0 {
		return 0, io.EOF
	}
	if !a.inLine {
		a.inLine = true
		a.n++
		a.log.add("asked")
		if a.onAnswer != nil {
			a.onAnswer(a.n)
		}
	}
	n := copy(p, a.lines[0])
	if a.lines[0] = a.lines[0][n:]; a.lines[0] == "" {
		a.lines, a.inLine = a.lines[1:], false
	}
	return n, nil
}

// m3b8bAsk is a human-mode session in a terminal (setInteractive), whose
// answers are given, each logged on log: the env, its stdout and stderr.
func m3b8bAsk(t *testing.T, dir config.Dir, log *m3b8bLog, answers ...string) (*Env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	setInteractive(t, true)
	env, out, errb := testEnvBoth(dir, output.ModeHuman)
	env.In = m3b8bTerminal(log, answers...)
	return env, out, errb
}

// m3b8bNoReaderRoute gives instance name's record no reader route, as
// install records it (fallback 3 alone): the writer on the Google-made-key
// route and the reader on none, with no reader recorded. An interactive run
// of a command whose plan reads the cluster then takes the record-only
// summary (askSummary).
func m3b8bNoReaderRoute(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		number := ""
		if m.Identity != nil {
			number = m.Identity.ProjectNumber
		}
		m.Identity = &config.Identity{ProjectNumber: number, Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
			{Role: config.RoleReader, Route: config.RouteNone},
		}}
		m.Reader = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// m3b8bWriterOn puts instance name's writer on route, keeping its reader.
func m3b8bWriterOn(t *testing.T, dir config.Dir, name string, route config.Route) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		roles := []config.DeviceRole{{Role: config.RoleWriter, Route: route}}
		for _, r := range m.Identity.Roles {
			if r.Role != config.RoleWriter {
				roles = append(roles, r)
			}
		}
		m.Identity = &config.Identity{Roles: roles}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// p1Ask is p1Run on the summary path (ADR 0024 M3b.8, N1): run's fixture
// with no reader route, its fetch question answered yes before in, which
// answers the questions after the fetch as p1Run's in did. Run's
// interactive flow after the fetch is the one an interactive run always
// had: the writer reads the deploy plan, asks, and deploys.
func p1Ask(t *testing.T, c *runCommand, in string) (string, error) {
	t.Helper()
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	m3b8bNoReaderRoute(t, dir, "p43")
	env, _, errb := testEnvBoth(dir, output.ModeHuman)
	env.In = &typed{lines: strings.SplitAfter("y\n"+in, "\n")}
	err := c.Run(context.Background(), env, runArgs)
	return errb.String(), err
}

// The fixture of fix round 1 of ADR 0024 M3b.8, fixer T1: the granted path
// of an interactive run, a component recorded from another farcast version,
// a source build, a registry the ensure answers elsewhere, a reader that
// opens and cannot read, and a writer's pin store that counts what it does.

// m3b8t1fGrantedAsk is p1Ask on the granted path (ADR 0024 M3b.8, N1):
// run's fixture with its reader granted and the target namespace metered, as
// a reader's deploy plan requires (msgUnmeteredNamespace), the plan's reader
// the command's own cluster; its fetch question answered yes before in. It
// fails t unless the reader was opened, so a run that took the summary path
// is never taken for this one.
func m3b8t1fGrantedAsk(t *testing.T, c *runCommand, in string) (string, error) {
	t.Helper()
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	grantedReader(t, dir, "p43")
	if _, err := dir.UpdateInstanceMetadata("p43", func(m *config.InstanceMetadata) error {
		m.Kernel.Namespaces = append(m.Kernel.Namespaces, "my-platform")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	newCluster, read := c.newCluster, false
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
	env, _, errb := testEnvBoth(dir, output.ModeHuman)
	env.In = &typed{lines: strings.SplitAfter("y\n"+in, "\n")}
	err := c.Run(context.Background(), env, runArgs)
	if !read {
		t.Fatalf("guard: the granted path's reader was never opened (%v)\n%s", err, errb)
	}
	return errb.String(), err
}

// m3b8t1fRunPaths are the two paths an interactive run takes after its
// fetch question (ADR 0024 M3b.8, N1): with no reader route the writer makes
// the deploy plan after the first yes (p1Ask), and with a granted reader the
// reader makes it (m3b8t1fGrantedAsk).
var m3b8t1fRunPaths = []struct {
	name string
	ask  func(*testing.T, *runCommand, string) (string, error)
}{{"the summary path", p1Ask}, {"a granted reader", m3b8t1fGrantedAsk}}

// m3b8t1fOtherVersion records component's image, the kernel's (technocore)
// or the keyholder's (datasphered), as one another farcast version (v0.8.0,
// built with go1.27.3) deployed from what it carried.
func m3b8t1fOtherVersion(component string) func(m *config.InstanceMetadata) {
	return func(m *config.InstanceMetadata) {
		old := m.Registry.Prefix + "/system/" + component + "@" + sha("1")
		switch component {
		case "technocore":
			m.Kernel.Image = old
		case "datasphered":
			m.Keyholder.Image = old
		}
		recordSystemImage(m, component, config.SystemImage{Image: old, Origin: config.OriginEmbedded, Go: "go1.27.3", Farcast: "v0.8.0"})
	}
}

// m3b8t1fFromSource makes d compile its component's image from a checkout,
// as --source does: /work/farcast, with the fake Go.
func m3b8t1fFromSource(d *fatlineDeployer) {
	d.sourceDir = "/work/farcast"
	d.findSource = func(string) (string, error) { return "/work/farcast", nil }
	d.findToolchain = fakeToolchain
}

// m3b8t1fSourceDeclined is the refusal of a source build of component
// declined at its own question.
func m3b8t1fSourceDeclined(component string) string {
	return "building " + component + "'s image from /work/farcast was declined"
}

// m3b8t1fMoved is a registry other than the one the kernel and storage rigs
// record: what an ensure that moved it answers. It is the registry asked
// for, the instance's, in its location (ADR 0024 M3b.9 fix round 1: an
// answer that is not is refused before it is recorded, ensureRegistryAs),
// under another project's prefix.
var m3b8t1fMoved = &planck.Registry{
	Ref:    planck.RegistryRef{Name: "farcast-" + writeName, Location: "us-central1"},
	Prefix: "us-central1-docker.pkg.dev/proj-moved/farcast-" + writeName,
	Puller: "serviceAccount:1234-compute@developer.gserviceaccount.com",
}

// m3b8t1fPaths names an interactive run's two paths for a command whose plan
// reads the cluster: with no reader route (summary, askSummary) and with a
// granted reader.
func m3b8t1fPaths(summary bool) string {
	if summary {
		return "no reader route"
	}
	return "granted"
}

// m3b8t1fFailingReader is a plan's pin reader that opens and then cannot
// read: the pin (readErr) or farcast-system's uid (uidErr), when set.
type m3b8t1fFailingReader struct {
	pinPlanReader
	readErr, uidErr error
}

func (r m3b8t1fFailingReader) ConfigMapData(ctx context.Context, namespace, name string) (map[string]string, string, bool, error) {
	if r.readErr != nil {
		return nil, "", false, r.readErr
	}
	return r.pinPlanReader.ConfigMapData(ctx, namespace, name)
}

func (r m3b8t1fFailingReader) NamespaceUID(ctx context.Context, name string) (string, error) {
	if r.uidErr != nil {
		return "", r.uidErr
	}
	return r.pinPlanReader.NamespaceUID(ctx, name)
}

// m3b8t1fCountedPins is a writer's pin store that counts its reads of the
// pin and records the resourceVersion each write was made at ("" for a
// create).
type m3b8t1fCountedPins struct {
	pinStore
	reads  *int
	writes *[]string
}

func (p m3b8t1fCountedPins) ConfigMapData(ctx context.Context, namespace, name string) (map[string]string, string, bool, error) {
	if name == dsdeploy.PinConfigMapName("") {
		*p.reads++
	}
	return p.pinStore.ConfigMapData(ctx, namespace, name)
}

func (p m3b8t1fCountedPins) CreateConfigMap(ctx context.Context, manifest []byte) error {
	p.seen(manifest)
	return p.pinStore.CreateConfigMap(ctx, manifest)
}

func (p m3b8t1fCountedPins) ReplaceConfigMap(ctx context.Context, manifest []byte) error {
	p.seen(manifest)
	return p.pinStore.ReplaceConfigMap(ctx, manifest)
}

func (p m3b8t1fCountedPins) seen(manifest []byte) {
	var doc struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	_ = json.Unmarshal(manifest, &doc)
	*p.writes = append(*p.writes, doc.Metadata.ResourceVersion)
}

// The fixture of fix round 2 of ADR 0024 M3b.8, fixer T1: a record that
// lost its registry or its installer key once its rig was built, the
// refusal of a writer whose key this machine does not hold, run's plan
// reader refused the builder's ServiceAccount or counting the fetch Job it
// reads, the certificate route's two seams refusing and counting each call,
// and a keyring's key-encryption keys counted.

// m3b8t1gNoRegistry clears instance name's recorded registry once its rig
// is built: the kernel and storage rigs read meta.Registry when they build
// their provider, so only the record loses it, and the provider's ensure
// still answers the registry the rig was built with.
func m3b8t1gNoRegistry(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		m.Registry = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// m3b8t1gNoInstallerKey removes instance name's credentials.yaml, the
// installer's key: this machine then holds no key for a writer on the
// Google-made-key route. Its failure names no path.
func m3b8t1gNoInstallerKey(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if err := os.Remove(installerKeyPath(dir, name)); err != nil {
		t.Fatal("the fixture's credentials.yaml could not be removed")
	}
}

// m3b8t1gKeyMissing is how err differs from writerReadyHere's refusal of a
// writer on the Google-made-key route whose credentials.yaml is missing
// (ADR 0024 M3b.8, fix round 2, Q4 and Q5): msgInstallerKeyMissing with no
// "; nothing was sent", which since fix round 3 (U1) none of the installer
// key's refusals carries, kind credential_missing. It is "" for that
// refusal, and quotes err through printable otherwise.
func m3b8t1gKeyMissing(err error, name string) string {
	want := fmt.Sprintf(msgInstallerKeyMissing, name, name)
	switch {
	case err == nil:
		return fmt.Sprintf("no error; want %q, credential_missing", want)
	case err.Error() != want || !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing:
		return fmt.Sprintf("%q (kind %s); want %q, credential_missing", printable(err.Error()), kindOf(classified(err)), want)
	}
	return ""
}

// m3b8t1gRefusedFirst fails t unless a run with no reader route was refused
// before its summary: it reached no seam and no question (log), said
// nothing of the summary, of the writer's route or of a question (said),
// and never read instance name's credentials.yaml (reads, the config
// package's reads).
func m3b8t1gRefusedFirst(t *testing.T, what string, dir config.Dir, name string, log *m3b8bLog, said string, reads []string) {
	t.Helper()
	if got := log.Events(); len(got) != 0 {
		t.Errorf("%s reached %q before refusing; want nothing", what, got)
	}
	if strings.Contains(said, fmt.Sprintf(msgNoReaderRoute, name)) || strings.Contains(said, "the writer: ") || strings.Contains(said, "[y/N]") {
		t.Errorf("%s said its summary or asked before refusing:\n%s", what, printable(said))
	}
	if slices.Contains(reads, installerKeyPath(dir, name)) {
		t.Errorf("%s read credentials.yaml", what)
	}
}

// m3b8t1gRunReader is run's plan reader over the fake: a reader granted
// before ADR 0023 M2.8, which the cluster's RBAC refuses the builder's
// ServiceAccount (an RBAC 403), when refuseBuilder is set; and one that
// counts the fetch Jobs it waits on and reads the logs of (readFetch), where
// the counts are given.
type m3b8t1gRunReader struct {
	*fakeRunCluster
	refuseBuilder         bool
	fetchWaits, fetchLogs *int
}

func (r m3b8t1gRunReader) GetMeta(ctx context.Context, k kube.Kind, namespace, name string) (kube.Object, error) {
	if r.refuseBuilder && namespace == tcdeploy.DefaultNamespace && name == pbuild.ServiceAccount {
		return kube.Object{}, &kube.APIError{Method: "GET", Path: "/api/v1/namespaces/" + namespace + "/serviceaccounts/" + name, KubernetesStatus: true,
			Status: kube.Status{Status: tkube.Status{Code: 403, Reason: "Forbidden", Message: `serviceaccounts "` + name + `" is forbidden`}}}
	}
	return r.fakeRunCluster.GetMeta(ctx, k, namespace, name)
}

func (r m3b8t1gRunReader) WaitJob(ctx context.Context, ns, name string, d time.Duration) (cluster.JobResult, error) {
	if r.fetchWaits != nil && strings.HasPrefix(name, "fetch-") {
		*r.fetchWaits++
	}
	return r.fakeRunCluster.WaitJob(ctx, ns, name, d)
}

func (r m3b8t1gRunReader) JobLogs(ctx context.Context, ns, job string, lines int) (string, error) {
	if r.fetchLogs != nil && strings.HasPrefix(job, "fetch-") {
		*r.fetchLogs++
	}
	return r.fakeRunCluster.JobLogs(ctx, ns, job, lines)
}

// m3b8t1gFetchWaits is how many times anyone waited on a fetch Job of f,
// through whichever seam reached it.
func m3b8t1gFetchWaits(f *fakeRunCluster) int {
	n := 0
	for _, job := range f.waited {
		if strings.HasPrefix(job, "fetch-") {
			n++
		}
	}
	return n
}

// m3b8t1gSeams counts the calls made through the certificate route's two
// seams, the identity store's opener and the federation, each refused: a
// run that made none opened nothing of a certificate-route role and sent no
// federation request.
type m3b8t1gSeams struct {
	mu          sync.Mutex
	opens, feds int
}

// m3b8t1gCountSeams sets both seams to refuse and count for the rest of the
// test, and restores them at cleanup. Not for a parallel test: both are
// package variables.
func m3b8t1gCountSeams(t *testing.T) *m3b8t1gSeams {
	t.Helper()
	s := &m3b8t1gSeams{}
	prevOpener, prevFed := identityOpener, newFederation
	identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.opens++
		return nil, errRefusingDefault
	}
	newFederation = func() (*kube.Federation, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.feds++
		return nil, errRefusingDefault
	}
	t.Cleanup(func() { identityOpener, newFederation = prevOpener, prevFed })
	return s
}

// calls is how many times each seam was called.
func (s *m3b8t1gSeams) calls() (opens, feds int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opens, s.feds
}

// m3b8t1gKEKs is how many key-encryption keys k holds: the instance key
// space's and every scope's.
func m3b8t1gKEKs(k datasphere.Keyring) int {
	n := len(k.KEKs())
	for _, s := range k.Scopes() {
		n += len(s.Keyring().KEKs())
	}
	return n
}

// m3b8t1gSaid is err as a failure quotes it, through printable, with its
// kind; "no error" for none.
func m3b8t1gSaid(err error) string {
	if err == nil {
		return "no error"
	}
	return fmt.Sprintf("%q (kind %s)", printable(err.Error()), kindOf(classified(err)))
}

// The fixture of fix round 3 of ADR 0024 M3b.8, fixer T1: an instance whose
// keys.yaml cannot be stat'ed for another reason than its absence, and the
// refusal that must then quote no absolute path (U5).

// m3b8t1hUnsearchable makes instance name's datasphere directory, which
// holds its keys.yaml, unsearchable (mode 000) for the rest of the test, and
// restores its mode at cleanup: a stat of keys.yaml then fails with
// permission denied, not as absent. It skips t when run as root, whom no
// mode stops.
func m3b8t1hUnsearchable(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root searches a directory of mode 000, so the stat would not fail")
	}
	ds := filepath.Dir(dir.InstanceKeyringPath(name))
	fi, err := os.Stat(ds)
	if err != nil {
		t.Fatal("the fixture's datasphere directory is not there")
	}
	if err := os.Chmod(ds, 0); err != nil {
		t.Fatal("the fixture's datasphere directory could not be made unsearchable")
	}
	t.Cleanup(func() { _ = os.Chmod(ds, fi.Mode().Perm()) })
}

// m3b8t1hKeyringUnchecked fails t unless err is the refusal of a stat of
// instance name's keys.yaml that failed with permission denied (U5): fixed
// words naming the instance, quoted, and datasphere/keys.yaml, relative to
// it, with the system's error, kind internal; and no absolute path, neither
// the config directory nor any word that starts with "/", as os.Stat's own
// text, "stat <absolute path>: permission denied", would quote. A failure
// never quotes an error that holds an absolute path.
func m3b8t1hKeyringUnchecked(t *testing.T, what string, dir config.Dir, err error, name string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s with its datasphere directory unsearchable = no error; want the keys.yaml stat's refusal", what)
	}
	msg := err.Error()
	rooted := slices.ContainsFunc(strings.Fields(msg), func(w string) bool { return strings.HasPrefix(strings.TrimLeft(w, `"'(`), "/") })
	if strings.Contains(msg, dir.Path()) || rooted {
		t.Errorf("%s's refusal of the keys.yaml stat quotes an absolute path (kind %s); want the instance and datasphere/keys.yaml alone",
			what, kindOf(classified(err)))
		return
	}
	if !strings.Contains(msg, strconv.Quote(name)) || !strings.Contains(msg, "datasphere/keys.yaml") || !strings.Contains(msg, "permission denied") ||
		kindOf(classified(err)) != kindInternal {
		t.Errorf("%s = %s; want a refusal naming instance %q and datasphere/keys.yaml, with the system's error (permission denied), kind internal",
			what, m3b8dSaid(dir, err), name)
	}
}
