package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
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
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.13, builder B: release's teardown block, wired (T1-T4, T6;
// T7 is in m3b13b_finish_test.go). Every record here is a fixture's: no
// FarCast instance runs anywhere, and no product code wrote a
// certificate-route record before M3b.14's install. No assertion quotes an
// ID, an email, the project's number or a path: a failure names counts and
// fields.

// m3b13bPrompt is release's question for atlas, as the terminal shows it.
const m3b13bPrompt = `Retype the instance name "atlas" to confirm destruction: `

// m3b13bRig is one instance, "atlas", recorded on routes of the test's
// choosing (setTestRoutes, the reader granted), with a registry, no bucket
// and no keyring, and, with the writer on google_made_key, a
// credentials.yaml holding a stand-in key nothing parses. The certificate
// route's seams are set (useCertificateSeams) over a federation fake told of
// each certificate-route role's provider and account, and every release it
// runs opens planck through its opener, which journals the open and every
// delete in order, and records each erase of the identity store with
// whether the record was then marked cloud_deleted.
type m3b13bRig struct {
	t       *testing.T
	dir     config.Dir
	fp      *fakeProvider
	journal *teardownJournal
	log     *identityLog
	fake    *kubetest.Federation
	cf      *certificateFixture

	mu sync.Mutex
	// hang makes DeleteCluster wait for its context, as a delete the
	// cloud never confirms.
	hang bool
	// deleting, when set, is called as the cluster's delete begins: after
	// the status write, before the cloud_deleted mark.
	deleting func()
	// eraseMarked is, for each Erase, whether the record then loaded at
	// deleting with cloud_deleted.
	eraseMarked []bool
	// eraseErr, when set, is what every Erase returns, the store left
	// whole.
	eraseErr error
}

// newM3b13bRig records atlas with its writer and its reader on the routes
// given.
func newM3b13bRig(t *testing.T, writer, reader config.Route) *m3b13bRig {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	r := &m3b13bRig{t: t, dir: dir, fp: &fakeProvider{}, journal: &teardownJournal{}, fake: kubetest.NewFederation(t)}
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
		Registry: &config.Registry{Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-atlas", Repository: "farcast-atlas", Location: "us-central1"}}
	r.cf = setTestRoutes(t, dir, meta, testRoutes{Writer: writer, Reader: reader, Granted: true, Fed: r.fake})
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if writer == config.RouteGoogleMadeKey {
		if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
			stepFailed(t, "dir.SaveInstanceCredentials", err)
		}
	}
	r.log = useCertificateSeams(t, r.fake)
	r.watchErase()
	return r
}

// edit changes atlas's record on disk.
func (r *m3b13bRig) edit(f func(m *config.InstanceMetadata)) {
	r.t.Helper()
	if _, err := r.dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		f(m)
		return nil
	}); err != nil {
		stepFailed(r.t, "dir.UpdateInstanceMetadata", err)
	}
}

// record is atlas's record as it loads now.
func (r *m3b13bRig) record() *config.InstanceMetadata {
	r.t.Helper()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(r.t, "dir.LoadInstanceMetadata", err)
	}
	return meta
}

// marked is whether atlas's record loads at deleting with cloud_deleted.
func (r *m3b13bRig) marked() bool {
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	return err == nil && meta.Status == config.InstanceDeleting && meta.CloudDeleted
}

// watchErase wraps the logging identity seam so that a store opened for
// the erase records, in the journal, each Erase and whether the record was
// then marked, and answers eraseErr when it is set.
func (r *m3b13bRig) watchErase() {
	prev := identityOpener
	identityOpener = func(dir string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
		s, err := prev(dir, role, purpose)
		if err != nil || purpose != purposeErase {
			return s, err
		}
		return m3b13bErasing{identityStore: s, rig: r}, nil
	}
	r.t.Cleanup(func() { identityOpener = prev })
}

// m3b13bErasing is a store opened for the erase, watched.
type m3b13bErasing struct {
	identityStore
	rig *m3b13bRig
}

func (s m3b13bErasing) Erase() error {
	s.rig.journal.record("erase")
	marked := s.rig.marked()
	s.rig.mu.Lock()
	s.rig.eraseMarked = append(s.rig.eraseMarked, marked)
	fail := s.rig.eraseErr
	s.rig.mu.Unlock()
	if fail != nil {
		return fail
	}
	return s.identityStore.Erase()
}

// erasesSeen is eraseMarked.
func (r *m3b13bRig) erasesSeen() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.eraseMarked)
}

// opener is release's provider seam: on the certificate route it resolves
// the writer's token source, which opens the writer's keys (OpenForWrite)
// and sends nothing; on the Google-made-key route it resolves nothing, so
// no stand-in key is parsed. It journals "planck" and gives the fake.
func (r *m3b13bRig) opener() providerOpener {
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		if src.Kind() != sourceWriter || !src.Consent().Given() {
			return nil, fmt.Errorf("test: planck was opened as %s; want the writer's, after consent", m3b10bSource(src))
		}
		if routeOf(meta, config.RoleWriter) == config.RouteCertificate {
			if _, err := src.tokens(); err != nil {
				return nil, err
			}
		}
		r.journal.record("planck")
		r.mu.Lock()
		hang, deleting := r.hang, r.deleting
		r.mu.Unlock()
		return m3b13bProvider{journalingProvider{r.fp, r.journal}, hang, deleting}, nil
	}
}

// m3b13bProvider is the journaled fake, whose DeleteCluster, with hang,
// waits for its context, and which calls deleting, when set, first.
type m3b13bProvider struct {
	journalingProvider
	hang     bool
	deleting func()
}

func (p m3b13bProvider) DeleteCluster(ctx context.Context, ref planck.ClusterRef) error {
	if p.deleting != nil {
		p.deleting()
	}
	if p.hang {
		p.journal.record("cluster")
		<-ctx.Done()
		return ctx.Err()
	}
	return p.journalingProvider.DeleteCluster(ctx, ref)
}

// m3b13bOut is a release's stdout: it calls at before its first write,
// answers err to every write when set, and keeps what it was given.
type m3b13bOut struct {
	mu  sync.Mutex
	buf bytes.Buffer
	at  func()
	err error
}

func (o *m3b13bOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	at := o.at
	o.at = nil
	o.mu.Unlock()
	if at != nil {
		at()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return 0, o.err
	}
	return o.buf.Write(p)
}

func (o *m3b13bOut) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// m3b13bRun is one release's streams.
type m3b13bRun struct {
	env     *Env
	out     *m3b13bOut
	errb    *bytes.Buffer
	answers *m3b10cAnswers
	// atQuestion is stderr when the answer was first read, and asked
	// whether it was.
	atQuestion string
	asked      bool
}

// run makes a release of atlas's streams in mode, its answer, if asked,
// being answer; setInteractive is the caller's.
func (r *m3b13bRig) run(mode output.Mode, answer string) *m3b13bRun {
	out, errb := &m3b13bOut{}, &bytes.Buffer{}
	run := &m3b13bRun{out: out, errb: errb, answers: newM3b10cAnswers(answer)}
	run.answers.at = func() { run.atQuestion, run.asked = errb.String(), true }
	run.env = &Env{Out: out, Err: errb, In: run.answers, Printer: &output.Printer{Mode: mode, Out: out, Err: errb},
		ConfigDir: r.dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return run
}

// release runs release of atlas in run's streams.
func (r *m3b13bRig) release(run *m3b13bRun, yes, deleteData bool) error {
	c := &releaseCommand{assumeYes: yes, deleteData: deleteData, openProvider: r.opener()}
	return c.Run(r.t.Context(), run.env, []string{"atlas"})
}

// m3b13bProviders is every provider meta's identity names, sorted.
func m3b13bProviders(meta *config.InstanceMetadata) []string {
	var out []string
	for _, ro := range meta.Identity.Roles {
		if ro.Provider != "" {
			out = append(out, ro.Provider)
		}
	}
	for _, k := range meta.Identity.Known {
		out = append(out, k.Provider)
	}
	slices.Sort(out)
	return out
}

// m3b13bWant is the generator's teardown of meta, as loaded before a run:
// setupblock.Release of its project, pool and three accounts, and every
// provider it names, sorted.
func m3b13bWant(t *testing.T, meta *config.InstanceMetadata) setupblock.Block {
	t.Helper()
	id := meta.Identity
	b, err := setupblock.Release(setupblock.Instance{Project: meta.Project, Pool: id.Pool,
		ReaderAccount: id.ReaderAccount, WriterAccount: id.WriterAccount, NodeAccount: id.NodeAccount}, m3b13bProviders(meta))
	if err != nil {
		stepFailed(t, "setupblock.Release", err)
	}
	return b
}

// m3b13bSum is the full lowercase hex of s's SHA-256.
func m3b13bSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// m3b13bHumanTeardown is the teardown a human result ends with: the sha256
// its line names, and every byte after that line.
func m3b13bHumanTeardown(out string) (sum, block string, ok bool) {
	lead, _, _ := strings.Cut(msgTeardownResult, "%s")
	i := strings.Index(out, lead)
	if i < 0 {
		return "", "", false
	}
	rest := out[i+len(lead):]
	sum, _, found := strings.Cut(rest, ")")
	_, block, nl := strings.Cut(rest, "\n")
	return sum, block, found && nl
}

// m3b13bResult is release's JSON result, as far as these tests read it.
type m3b13bResult struct {
	Reader   json.RawMessage `json:"reader"`
	Teardown map[string]any  `json:"teardown"`
	Status   string          `json:"status"`
}

// m3b13bDecode is out's one JSON document.
func m3b13bDecode(t *testing.T, out string) (m3b13bResult, map[string]json.RawMessage) {
	t.Helper()
	var res m3b13bResult
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("release printed no JSON result: %s", printable(err.Error()))
	}
	if err := json.Unmarshal([]byte(out), &keys); err != nil {
		t.Fatal("release's JSON result is not an object")
	}
	return res, keys
}

// m3b13bPrinted checks that run's stdout holds want, the generator's block,
// as release prints it in mode: in human mode, after "  state:
// removed", its teardown line naming its SHA-256 and the block at column 0,
// the last bytes of stdout; in JSON, teardown's block and sha256, and no
// other key in it. Neither form names a reader.
func m3b13bPrinted(t *testing.T, what string, mode output.Mode, out string, want setupblock.Block) {
	t.Helper()
	if mode == output.ModeJSON {
		res, keys := m3b13bDecode(t, out)
		block, _ := res.Teardown["block"].(string)
		sum, _ := res.Teardown["sha256"].(string)
		switch {
		case len(res.Teardown) != 2:
			t.Errorf("%s: the result's teardown holds %d fields; want block and sha256", what, len(res.Teardown))
		case block != want.Text:
			t.Errorf("%s: the result's teardown.block is not the generator's block (%d bytes; want %d)", what, len(block), len(want.Text))
		case sum != want.SHA256 || sum != m3b13bSum(block):
			t.Errorf("%s: the result's teardown.sha256 is not the generator's, or not its block's", what)
		}
		if _, ok := keys["reader"]; ok {
			t.Errorf("%s: the result has a reader field", what)
		}
		return
	}
	tail := "  state:       removed\n" + fmt.Sprintf(msgTeardownResult, want.SHA256) + "\n" + want.Text
	if !strings.HasSuffix(out, tail) {
		sum, block, ok := m3b13bHumanTeardown(out)
		t.Errorf("%s: stdout does not end with the state line, the teardown line and the generator's block "+
			"(teardown found %t, its sha256 the generator's %t, its block the generator's %t)",
			what, ok, sum == want.SHA256, block == want.Text)
	}
	if strings.Contains(out, "  reader:") {
		t.Errorf("%s: the result has a reader's line", what)
	}
}

// m3b13bNoBlock fails t if s holds want's text, or any line of it a
// result's own lines could not hold, or any ID meta's identity names.
func m3b13bNoBlock(t *testing.T, what, s string, meta *config.InstanceMetadata, want setupblock.Block) {
	t.Helper()
	if want.Text != "" && strings.Contains(s, want.Text) {
		t.Errorf("%s holds the teardown block", what)
	}
	if strings.Contains(s, "PROJECT=") {
		t.Errorf("%s holds the block's PROJECT= line", what)
	}
	id := meta.Identity
	ids := map[string]string{"the pool": id.Pool, "the reader's account": id.ReaderAccount,
		"the writer's account": id.WriterAccount, "the nodes' account": id.NodeAccount}
	for i, p := range m3b13bProviders(meta) {
		ids[fmt.Sprintf("provider %d", i)] = p
	}
	for name, v := range ids {
		if v != "" && strings.Contains(s, v) {
			t.Errorf("%s names %s", what, name)
		}
	}
}

// m3b13bLogOps is the identity log's calls with op, in order.
func m3b13bLogOps(log *identityLog, op string) []identityCall {
	var out []identityCall
	for _, c := range log.Calls() {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

// m3b13bModes are the two output modes a row runs in.
var m3b13bModes = []struct {
	name string
	mode output.Mode
}{{"human", output.ModeHuman}, {"json", output.ModeJSON}}

// T1 (PLAN:804, S5b, G3): on a record whose writer and reader are on the
// certificate route, in human and JSON, under the retyped name and --yes,
// the block is rendered before the question and shown only in the result.
// In a terminal, stderr when the answer is first read ends with the
// teardown's gate line and the question, and holds nothing of the block; a
// row with no reader block recorded asks the same (B5). The result's block
// is the generator's of the record as it loaded before the run, its
// sha256 the generator's, the human block at column 0 and the end of
// stdout. When the result is written, the record still loads, marked
// cloud_deleted, and nothing else of the instance is left; after the run
// the instance's directory is gone. Three records the block cannot be
// rendered from are refused before the question, credential_missing, in
// msgTeardownRefused's words naming the record's field and no value, with
// no seam call beyond the writer's stat, nothing opened and the tree as it
// was.
func TestReleaseRendersBeforeRemove(t *testing.T) {
	for _, row := range []struct {
		name     string
		mode     output.Mode
		terminal bool
		noReader bool
	}{
		{"human retyped", output.ModeHuman, true, false},
		{"human retyped no reader block", output.ModeHuman, true, true},
		{"human yes", output.ModeHuman, false, false},
		{"json retyped", output.ModeJSON, true, false},
		{"json yes", output.ModeJSON, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.terminal)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			if row.noReader {
				r.edit(func(m *config.InstanceMetadata) { m.Reader = nil })
			}
			before := r.record()
			want := m3b13bWant(t, before)
			run := r.run(row.mode, "atlas\n")
			idDir := filepath.Join(r.dir.InstancePath("atlas"), "identity")
			var atWrite struct {
				marked bool
				left   []string
			}
			run.out.at = func() {
				atWrite.marked = r.marked()
				entries, _ := os.ReadDir(r.dir.InstancePath("atlas"))
				for _, e := range entries {
					atWrite.left = append(atWrite.left, e.Name())
				}
			}
			if err := r.release(run, !row.terminal, false); err != nil {
				t.Fatalf("release: %s (kind %s)", printable(err.Error()), kindOf(classified(err)))
			}
			if row.terminal {
				gate := "  teardown:    " + fmt.Sprintf(msgTeardownGatePool, "atlas") + "\n"
				if !run.asked || !strings.HasSuffix(run.atQuestion, gate+m3b13bPrompt) {
					t.Errorf("stderr when the answer was first read (%t) does not end with the teardown's gate line and the question:\n%s",
						run.asked, printable(run.atQuestion))
				}
				m3b13bNoBlock(t, "stderr at the question", run.atQuestion, before, want)
			}
			m3b13bPrinted(t, "the result", row.mode, run.out.String(), want)
			m3b13bNoBlock(t, "stderr", run.errb.String(), before, want)
			if !atWrite.marked || !slices.Equal(atWrite.left, []string{"metadata.yaml"}) {
				t.Errorf("when the result was written the record was marked %t and the instance held %d entries; want marked, the record alone",
					atWrite.marked, len(atWrite.left))
			}
			if _, err := os.Lstat(idDir); !errors.Is(err, fs.ErrNotExist) {
				t.Error("the instance's identity directory is still there")
			}
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
			if r.fp.deleteCalls != 1 || len(r.fp.regDeleted) != 1 {
				t.Errorf("release deleted the cluster %d times and the registry %d times; want once each", r.fp.deleteCalls, len(r.fp.regDeleted))
			}
		})
	}

	// The refusals (G3): each record is refused before the question, in a
	// terminal that would retype the name.
	for _, row := range []struct {
		name           string
		writer, reader config.Route
		edit           func(m *config.InstanceMetadata)
		words          string
		stat           bool // the writer's stat, on the certificate route, goes through the seam
	}{
		{"a project out of shape", config.RouteCertificate, config.RouteCertificate,
			func(m *config.InstanceMetadata) { m.Project = "Bad_Project_ID" },
			"project is not 6 to 30 of a-z, 0-9 and -, starting with a letter and not ending with -", true},
		// Since ADR 0024 M3b.14 (H8) config refuses a writer on
		// google_made_key that names some but not all of the three
		// accounts and the title, before release reads it, so this row's
		// writer is on the certificate route, and the account emptied is
		// the reader's, on none.
		{"a pool and two accounts", config.RouteCertificate, config.RouteNone,
			func(m *config.InstanceMetadata) { m.Identity.ReaderAccount = "" },
			"identity.reader_account, identity.writer_account or identity.node_account is empty while another of them or identity.pool is named", true},
		{"a known provider and no pool", config.RouteGoogleMadeKey, config.RouteUploadedKey,
			func(m *config.InstanceMetadata) {
				m.Identity.Known = []config.KnownProvider{{Provider: m3b13bID("q", 32), Role: config.RoleWriter}}
			},
			"identity.pool is empty while identity.roles[].provider or identity.known[].provider is named", false},
	} {
		t.Run("refused "+row.name, func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b13bRig(t, row.writer, row.reader)
			r.edit(row.edit)
			meta := r.record()
			if _, err := config.CheckedIdentity(meta); err != nil {
				stepFailed(t, "config refuses the edited record", err)
			}
			before := treeOf(t, r.dir.Path())
			run := r.run(output.ModeHuman, "atlas\n")
			err := r.release(run, false, false)
			want := `instance "atlas"'s record does not hold its teardown in a shape release can print (` + row.words + `); ` +
				`release deleted nothing, and cluster "farcast-atlas" was not deleted and may still be running and billing: ` +
				`restore that field as farcast wrote it, then re-run 'farcast release atlas'`
			switch {
			case err == nil:
				t.Fatal("release went through")
			case err.Error() != want:
				t.Errorf("refused in other words:\n got %q\nwant %q", printable(err.Error()), want)
			case kindOf(classified(err)) != kindCredentialMissing:
				t.Errorf("refused with kind %s; want %s", kindOf(classified(err)), kindCredentialMissing)
			}
			if err != nil {
				m3b13bNoBlock(t, "the refusal", err.Error(), meta, setupblock.Block{})
				if strings.Contains(err.Error(), "Bad_Project_ID") || strings.Contains(err.Error(), "Instance.") {
					t.Error("the refusal quotes the project or setupblock's field")
				}
			}
			if run.asked || strings.Contains(run.errb.String(), "Retype") {
				t.Error("release asked its question")
			}
			wantCalls := 0
			if row.stat {
				wantCalls = 2
			}
			if got := r.log.Calls(); len(got) != wantCalls || len(writerCalls(r.log)) != 0 {
				t.Errorf("release made %d calls through the identity seam, %d of them the writer's; want the writer's stat alone (%d)",
					len(got), len(writerCalls(r.log)), wantCalls)
			}
			if got := m3b10bSteps(r.journal); len(got) != 0 {
				t.Errorf("release made %q", got)
			}
			sameTree(t, "a refused release", before, treeOf(t, r.dir.Path()))
		})
	}
}

// m3b13bID is an ID of n characters of a-z and 0-9 starting with lead,
// the rest "a", in the shape config and setupblock take: 32 for a pool or
// a provider, 30 for an account.
func m3b13bID(lead string, n int) string {
	return lead + strings.Repeat("a", n-len(lead))
}

// T2 (PLAN:805-806, C11): the teardown's half of the writer after the
// retype. On a certificate record, a wrong name, and neither a terminal
// nor --yes, each print no block, erase nothing and leave the tree as it
// was; the retyped name, and --yes, open the store for the erase once and
// erase it once, after the writer's keys were opened and after the record
// was marked cloud_deleted, and leave neither the identity directory nor
// the record. On a record an earlier release marked (branch F), a wrong
// name aborts with nothing erased, and the retyped name is asked after the
// finish's summary and the gate line, and then finishes with no writer, no
// provider and no cloud call.
func TestReleaseWriterAfterRetype(t *testing.T) {
	for _, row := range []struct {
		name            string
		terminal, yes   bool
		answer          string
		released, usage bool
	}{
		{"a wrong name", true, false, "wrong\n", false, false},
		{"neither a terminal nor yes", false, false, "", false, true},
		{"the retyped name", true, false, "atlas\n", true, false},
		{"yes", false, true, "", true, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.terminal)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			meta := r.record()
			want := m3b13bWant(t, meta)
			before := treeOf(t, r.dir.Path())
			run := r.run(output.ModeHuman, row.answer)
			err := r.release(run, row.yes, false)
			switch {
			case row.usage:
				if err == nil || !strings.Contains(err.Error(), "refusing to destroy") {
					t.Fatalf("release with neither a terminal nor --yes was not refused for want of either")
				}
			case err != nil:
				t.Fatalf("release: %s", printable(err.Error()))
			}
			if !row.released {
				if !row.usage && !strings.Contains(run.errb.String(), "Aborted.") {
					t.Error("a wrong name did not say Aborted.")
				}
				if run.out.String() != "" || len(m3b13bLogOps(r.log, "Erase")) != 0 {
					t.Errorf("release printed %d bytes and erased the store %d times; want neither", len(run.out.String()), len(m3b13bLogOps(r.log, "Erase")))
				}
				sameTree(t, "an unconsented release", before, treeOf(t, r.dir.Path()))
				return
			}
			calls := r.log.Calls()
			wantErase := []identityCall{{Op: "Open", Role: kube.Writer, Purpose: purposeErase}, {Op: "Erase", Role: kube.Writer, Purpose: purposeErase}}
			var erase []identityCall
			firstErase, lastWrite := -1, -1
			for i, c := range calls {
				if c.Purpose == purposeErase {
					erase = append(erase, c)
					if firstErase < 0 {
						firstErase = i
					}
				}
				if c.Op == "OpenForWrite" {
					lastWrite = i
				}
			}
			if !slices.Equal(erase, wantErase) {
				t.Errorf("the erase went through the seam as %+v; want %+v", erase, wantErase)
			}
			if lastWrite < 0 || firstErase < lastWrite {
				t.Errorf("the store was opened for the erase at call %d, the writer's keys at %d; want the erase after", firstErase, lastWrite)
			}
			if got := r.erasesSeen(); !slices.Equal(got, []bool{true}) {
				t.Errorf("the store was erased %d times, the record marked each time: %v; want once, marked", len(got), got)
			}
			if steps := m3b10bSteps(r.journal); !slices.Equal(steps, []string{"planck", "cluster", "registry", "erase"}) {
				t.Errorf("release made %q; want planck, the cluster's and the registry's deletes, then the erase", steps)
			}
			m3b13bPrinted(t, "the result", output.ModeHuman, run.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})
	}

	for _, answer := range []string{"wrong\n", "atlas\n"} {
		name := "a marked record answered a wrong name"
		if answer == "atlas\n" {
			name = "a marked record answered its name"
		}
		t.Run(name, func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true })
			meta := r.record()
			want := m3b13bWant(t, meta)
			before := treeOf(t, r.dir.Path())
			run := r.run(output.ModeHuman, answer)
			if err := r.release(run, false, false); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			summary := "An earlier release of \"atlas\" deleted its cloud resources and stopped before it finished on this machine. " +
				"This erases this machine's keys for it, removes its record and prints its teardown block; it calls no cloud API.\n"
			gate := "  teardown:    " + fmt.Sprintf(msgTeardownGatePool, "atlas") + "\n"
			if !run.asked || run.atQuestion != summary+gate+m3b13bPrompt {
				t.Errorf("stderr when the answer was first read (%t) was\n%s\nwant the finish's summary, the gate line and the question alone",
					run.asked, printable(run.atQuestion))
			}
			if steps := m3b10bSteps(r.journal); answer == "wrong\n" && len(steps) != 0 || answer == "atlas\n" && !slices.Equal(steps, []string{"erase"}) {
				t.Errorf("release made %q", steps)
			}
			if n := len(m3b13bLogOps(r.log, "OpenForWrite")); n != 0 {
				t.Errorf("a finish opened the writer's keys %d times", n)
			}
			if answer == "wrong\n" {
				if !strings.Contains(run.errb.String(), "Aborted.") || run.out.String() != "" {
					t.Error("a wrong name did not abort with nothing printed")
				}
				sameTree(t, "an aborted finish", before, treeOf(t, r.dir.Path()))
				return
			}
			m3b13bPrinted(t, "the finish's result", output.ModeHuman, run.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})
	}
}

// T3 (PLAN:807, gap 9): a record config's AdoptPending made from a
// verified pending install, at provisioning, both roles on the certificate
// route, no registry and no bucket, whose cluster the provider finds
// nothing of, is released: one cluster delete, one registry delete on
// registryRefFor's fallback, no registry or storage line, the generator's
// block, the identity directory erased, the record removed and no pending
// entry left.
func TestReleaseProvisioningWithoutCluster(t *testing.T) {
	for _, m := range m3b13bModes {
		t.Run(m.name, func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			draw := func(kind devicekey.ObjectKind) string {
				t.Helper()
				id, err := devicekey.NewObjectID(kind, rand.Reader)
				if err != nil {
					stepFailed(t, "devicekey.NewObjectID", err)
				}
				return id
			}
			d := config.PendingDraw{Pool: draw(devicekey.PoolID), ReaderProvider: draw(devicekey.ProviderID), WriterProvider: draw(devicekey.ProviderID),
				ReaderAccount: draw(devicekey.ServiceAccountID), WriterAccount: draw(devicekey.ServiceAccountID),
				NodeAccount: draw(devicekey.ServiceAccountID), ConditionTitle: draw(devicekey.ConditionTitle)}
			p := &config.Pending{Kind: config.PendingInstall, Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
				CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"}, CreatedAt: time.Now().UTC().Truncate(time.Second),
				State: config.PendingKeysMade, Draw: d, Route: config.RouteCertificate}
			if err := dir.CreatePending("atlas", p); err != nil {
				stepFailed(t, "dir.CreatePending", err)
			}
			pdir, err := dir.PendingIdentityDir("atlas")
			if err != nil {
				stepFailed(t, "dir.PendingIdentityDir", err)
			}
			store, ids, err := devicekey.Enrol(rand.Reader, pdir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, time.Now())
			if err != nil {
				stepFailed(t, "devicekey.Enrol", err)
			}
			p.State, p.ProjectNumber = config.PendingVerified, testProjectNumber
			if err := dir.SavePending("atlas", p); err != nil {
				stepFailed(t, "dir.SavePending", err)
			}
			for _, role := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
				if err := store.EnrolmentVerified(role); err != nil {
					stepFailed(t, "store.EnrolmentVerified", err)
				}
			}
			notAfter := func(i devicekey.Identity) time.Time {
				t.Helper()
				c, err := x509.ParseCertificate(i.AnchorDER())
				if err != nil {
					stepFailed(t, "x509.ParseCertificate", err)
				}
				return c.NotAfter.UTC()
			}
			meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
				Cluster: "farcast-atlas", Status: config.InstanceProvisioning, CostLimit: p.CostLimit,
				Identity: &config.Identity{ProjectNumber: testProjectNumber, Pool: d.Pool, ReaderAccount: d.ReaderAccount,
					WriterAccount: d.WriterAccount, NodeAccount: d.NodeAccount, ConditionTitle: d.ConditionTitle,
					Roles: []config.DeviceRole{
						{Role: config.RoleReader, Route: config.RouteCertificate, Provider: d.ReaderProvider, AnchorNotAfter: notAfter(ids[0])},
						{Role: config.RoleWriter, Route: config.RouteCertificate, Provider: d.WriterProvider, AnchorNotAfter: notAfter(ids[1])},
					}}}
			if err := dir.AdoptPending("atlas", meta); err != nil {
				stepFailed(t, "dir.AdoptPending", err)
			}
			fake := kubetest.NewFederation(t)
			for i, ro := range []struct{ provider, account string }{{d.ReaderProvider, d.ReaderAccount}, {d.WriterProvider, d.WriterAccount}} {
				email, err := config.ServiceAccountEmail(ro.account, "proj-test1")
				if err != nil {
					stepFailed(t, "config.ServiceAccountEmail", err)
				}
				fake.AddProvider(testProjectNumber, d.Pool, ro.provider, ids[i].AnchorDER(), ids[i].ID().Hex())
				fake.Bind(ids[i].ID().Hex(), email)
			}
			r := &m3b13bRig{t: t, dir: dir, fp: &fakeProvider{}, journal: &teardownJournal{}, fake: fake}
			r.log = useCertificateSeams(t, fake)
			r.watchErase()
			recorded := r.record()
			if recorded.Status != config.InstanceProvisioning || recorded.Registry != nil || recorded.Storage != nil {
				t.Fatal("the adopted record is not at provisioning with no registry and no bucket")
			}
			want := m3b13bWant(t, recorded)
			setInteractive(t, false)
			run := r.run(m.mode, "")
			if err := r.release(run, true, false); err != nil {
				t.Fatalf("release: %s (kind %s)", printable(err.Error()), kindOf(classified(err)))
			}
			if r.fp.deleteCalls != 1 || len(r.fp.regDeleted) != 1 || r.fp.regDeleted[0].Name != registryRefFor(recorded).Name {
				t.Errorf("release deleted the cluster %d times and %d registries; want once each, the registry on the record's fallback",
					r.fp.deleteCalls, len(r.fp.regDeleted))
			}
			out := run.out.String()
			if strings.Contains(out, "  registry:") || strings.Contains(out, "  storage:") || strings.Contains(out, `"registry"`) || strings.Contains(out, `"bucket"`) {
				t.Error("the result names a registry or a bucket the record did not")
			}
			m3b13bPrinted(t, "the result", m.mode, out, want)
			if got := r.erasesSeen(); !slices.Equal(got, []bool{true}) {
				t.Errorf("the store was erased %d times; want once, after the mark", len(got))
			}
			if exists, _ := dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
			if names, err := dir.ListPending(); err != nil || len(names) != 0 {
				t.Errorf("ListPending gives %d entries (%v); want none", len(names), err != nil)
			}
		})
	}
}

// T4 (C1, C2, C5): which records print a block, under --yes, in human and
// JSON. install's record (the writer on google_made_key, no reader) and
// reader init's (a reader on uploaded_key) print none: no teardown field,
// no teardown line, stdout ends with the state line, and reader init's
// keeps M2's reader lines; an identity directory a record with no
// certificate role holds is removed with the rest, through no seam. The
// certificate route's records, both roles there or the reader alone, print
// the pool's block and no reader's line. A record with three accounts and
// no pool prints the no-pool block, and in a terminal asks with the
// no-pool gate line. Every provider the record names, its roles' and the
// known ones, is in the block, sorted: the same identity with its roles
// and its known providers reordered renders the same bytes.
func TestReleaseTeardownByRoute(t *testing.T) {
	for _, m := range m3b13bModes {
		for _, row := range []struct {
			name           string
			writer, reader config.Route
			m2Reader       bool
		}{
			{"install's record", config.RouteGoogleMadeKey, config.RouteNone, false},
			{"reader init's record", config.RouteGoogleMadeKey, config.RouteUploadedKey, true},
		} {
			t.Run(m.name+" "+row.name, func(t *testing.T) {
				setInteractive(t, false)
				r := newM3b13bRig(t, row.writer, row.reader)
				email := readerEmail("atlas", "proj-test1")
				if row.m2Reader {
					r.edit(func(meta *config.InstanceMetadata) {
						meta.Reader = &config.Reader{Email: email, KeyID: readerTestKeyID, GrantedAt: readerGrantedAt, Scope: "metered"}
					})
				}
				stray := filepath.Join(r.dir.InstancePath("atlas"), "identity")
				if err := os.MkdirAll(stray, 0o700); err != nil {
					t.Fatal("the stray identity directory could not be made")
				}
				if err := os.WriteFile(filepath.Join(stray, "stray"), []byte("x"), 0o600); err != nil {
					t.Fatal("the stray file could not be written")
				}
				run := r.run(m.mode, "")
				if err := r.release(run, true, false); err != nil {
					t.Fatalf("release: %s", printable(err.Error()))
				}
				out := run.out.String()
				if m.mode == output.ModeJSON {
					res, keys := m3b13bDecode(t, out)
					if _, ok := keys["teardown"]; ok {
						t.Error("the result has a teardown field")
					}
					if row.m2Reader != (len(res.Reader) > 0) {
						t.Errorf("the result's reader field is there %t; want %t", len(res.Reader) > 0, row.m2Reader)
					}
					if row.m2Reader && !strings.Contains(string(res.Reader), email) {
						t.Error("the result's reader field does not name M2's reader")
					}
				} else {
					if !strings.HasSuffix(out, "  state:       removed\n") {
						t.Errorf("stdout does not end with the state line:\n%s", printable(out))
					}
					if row.m2Reader && !strings.Contains(out, "  reader:      "+email+" stays in Google; delete it from Cloud Shell, the binding first:\n") {
						t.Errorf("stdout does not keep M2's reader lines:\n%s", printable(out))
					}
				}
				if strings.Contains(out+run.errb.String(), "teardown") {
					t.Error("release names a teardown")
				}
				if n := len(r.log.Calls()); n != 0 {
					t.Errorf("release made %d calls through the identity seam on a record with no certificate role", n)
				}
				if exists, _ := r.dir.InstanceExists("atlas"); exists {
					t.Error("the instance's directory is still there")
				}
			})
		}
		for _, row := range []struct {
			name           string
			writer, reader config.Route
		}{
			{"both roles on the certificate route", config.RouteCertificate, config.RouteCertificate},
			{"the reader alone on the certificate route", config.RouteGoogleMadeKey, config.RouteCertificate},
		} {
			t.Run(m.name+" "+row.name, func(t *testing.T) {
				setInteractive(t, false)
				r := newM3b13bRig(t, row.writer, row.reader)
				want := m3b13bWant(t, r.record())
				run := r.run(m.mode, "")
				if err := r.release(run, true, false); err != nil {
					t.Fatalf("release: %s", printable(err.Error()))
				}
				m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
				if !strings.Contains(want.Text, "POOL=") {
					t.Error("the generator's block of a record with a pool names no pool")
				}
				if got := r.erasesSeen(); !slices.Equal(got, []bool{true}) {
					t.Errorf("the store was erased %d times; want once", len(got))
				}
				if exists, _ := r.dir.InstanceExists("atlas"); exists {
					t.Error("the instance's directory is still there")
				}
			})
		}
		t.Run(m.name+" three accounts and no pool", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteGoogleMadeKey, config.RouteNone)
			r.edit(func(meta *config.InstanceMetadata) {
				meta.Identity.ReaderAccount, meta.Identity.WriterAccount, meta.Identity.NodeAccount =
					m3b13bID("r", 30), m3b13bID("w", 30), m3b13bID("n", 30)
				// A writer on google_made_key that names its accounts names
				// the title and the number too (ADR 0024 M3b.14, H8), as
				// install's fallback-3 record does.
				meta.Identity.ConditionTitle, meta.Identity.ProjectNumber = m3b13bID("c", 30), testProjectNumber
			})
			want := m3b13bWant(t, r.record())
			if strings.Contains(want.Text, "POOL=") {
				t.Fatal("the generator's no-pool block names a pool")
			}
			run := r.run(m.mode, "")
			if err := r.release(run, true, false); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
		})
		t.Run(m.name+" known providers", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			// The record's order, its roles' providers then the known ones,
			// is not sorted: the writer's p3, the reader's p1, then p4, p2.
			r.edit(func(meta *config.InstanceMetadata) {
				for i := range meta.Identity.Roles {
					if meta.Identity.Roles[i].Role == config.RoleWriter {
						meta.Identity.Roles[i].Provider = m3b13bID("p3", 32)
					} else {
						meta.Identity.Roles[i].Provider = m3b13bID("p1", 32)
					}
				}
				if meta.Identity.Roles[0].Role != config.RoleWriter {
					slices.Reverse(meta.Identity.Roles)
				}
				meta.Identity.Known = []config.KnownProvider{{Provider: m3b13bID("p4", 32), Role: config.RoleReader}, {Provider: m3b13bID("p2", 32), Role: config.RoleWriter}}
			})
			meta := r.record()
			want := m3b13bWant(t, meta)
			at := -1
			for _, p := range []string{"p1", "p2", "p3", "p4"} {
				i := strings.Index(want.Text, m3b13bID(p, 32))
				if i <= at {
					t.Fatalf("the generator's block does not name the four providers in order")
				}
				at = i
			}
			reordered := *meta
			id := *meta.Identity
			id.Roles, id.Known = slices.Clone(id.Roles), slices.Clone(id.Known)
			slices.Reverse(id.Roles)
			slices.Reverse(id.Known)
			reordered.Identity = &id
			a, errA := releaseTeardownOf("atlas", meta)
			b, errB := releaseTeardownOf("atlas", &reordered)
			if errA != nil || errB != nil || a == nil || b == nil || a.Block != b.Block || a.SHA256 != b.SHA256 {
				t.Error("the same identity with its roles and known providers reordered renders other bytes")
			}
			run := r.run(m.mode, "")
			if err := r.release(run, true, false); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
		})
	}
	t.Run("a terminal three accounts and no pool", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b13bRig(t, config.RouteGoogleMadeKey, config.RouteNone)
		r.edit(func(meta *config.InstanceMetadata) {
			meta.Identity.ReaderAccount, meta.Identity.WriterAccount, meta.Identity.NodeAccount =
				m3b13bID("r", 30), m3b13bID("w", 30), m3b13bID("n", 30)
			meta.Identity.ConditionTitle, meta.Identity.ProjectNumber = m3b13bID("c", 30), testProjectNumber
		})
		want := m3b13bWant(t, r.record())
		run := r.run(output.ModeHuman, "atlas\n")
		if err := r.release(run, false, false); err != nil {
			t.Fatalf("release: %s", printable(err.Error()))
		}
		gate := "  teardown:    " + fmt.Sprintf(msgTeardownGateNoPool, "atlas") + "\n"
		if !run.asked || !strings.HasSuffix(run.atQuestion, gate+m3b13bPrompt) {
			t.Errorf("stderr at the question does not end with the no-pool gate line and the question:\n%s", printable(run.atQuestion))
		}
		m3b13bPrinted(t, "the result", output.ModeHuman, run.out.String(), want)
	})
}

// T6 (C7, PLAN:798): on a certificate record, in human and JSON, each cloud
// delete failing in turn (the cluster's, the cluster's never confirmed,
// the registry's, and with a bucket and --delete-data the bucket's) errors
// as before M3b.13: the record at deleting and not cloud_deleted, the
// identity directory whole, nothing erased and nothing on stdout. A rerun
// with no fault takes the full path, deleting again, and prints the block
// the generator renders of the record as it was before the first run.
func TestReleaseRerunPrintsTheSameTeardown(t *testing.T) {
	for _, m := range m3b13bModes {
		for _, row := range []struct {
			name   string
			bucket bool
			fault  func(r *m3b13bRig, s *fakeStorage) func()
			lead   string
		}{
			{"the cluster's delete fails", false, func(r *m3b13bRig, _ *fakeStorage) func() {
				r.fp.deleteErr = errors.New("test: the cluster's delete failed")
				return func() { r.fp.deleteErr = nil }
			}, `destroying cluster "farcast-atlas" failed`},
			{"the cluster's delete is not confirmed", false, func(r *m3b13bRig, _ *fakeStorage) func() {
				saved := clusterDeleteTimeout
				clusterDeleteTimeout = 20 * time.Millisecond
				r.mu.Lock()
				r.hang = true
				r.mu.Unlock()
				return func() {
					clusterDeleteTimeout = saved
					r.mu.Lock()
					r.hang = false
					r.mu.Unlock()
				}
			}, "release stopped before the cloud confirmed deleting cluster"},
			{"the registry's delete fails", false, func(r *m3b13bRig, _ *fakeStorage) func() {
				r.fp.regDeleteErr = errors.New("test: the registry's delete failed")
				return func() { r.fp.regDeleteErr = nil }
			}, "cluster destroyed but destroying the image registry"},
			{"the bucket's delete fails", true, func(_ *m3b13bRig, s *fakeStorage) func() {
				s.deleteErr = errors.New("test: the bucket's delete failed")
				return func() { s.deleteErr = nil }
			}, "cluster and registry destroyed but destroying the storage bucket failed"},
		} {
			t.Run(m.name+" "+row.name, func(t *testing.T) {
				setInteractive(t, false)
				r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
				var s *fakeStorage
				if row.bucket {
					s = giveStorage(t, r.dir, "atlas")
					s.journal = r.journal
				}
				meta := r.record()
				want := m3b13bWant(t, meta)
				idDir := filepath.Join(r.dir.InstancePath("atlas"), "identity")
				keys := treeOf(t, idDir)
				clear := row.fault(r, s)
				run := r.run(m.mode, "")
				err := r.release(run, true, row.bucket)
				clear()
				if err == nil || !strings.Contains(err.Error(), row.lead) {
					t.Fatalf("release did not fail at the delete")
				}
				after := r.record()
				if after.Status != config.InstanceDeleting || after.CloudDeleted {
					t.Errorf("the record is at %s, cloud_deleted %t; want deleting, not marked", after.Status, after.CloudDeleted)
				}
				sameTree(t, "a failed delete", keys, treeOf(t, idDir))
				if run.out.String() != "" || len(r.erasesSeen()) != 0 {
					t.Errorf("a failed delete printed %d bytes and erased the store %d times", len(run.out.String()), len(r.erasesSeen()))
				}
				rerun := r.run(m.mode, "")
				if err := r.release(rerun, true, row.bucket); err != nil {
					t.Fatalf("the rerun: %s", printable(err.Error()))
				}
				m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
				if r.fp.deleteCalls < 1 || len(r.fp.regDeleted) < 1 {
					t.Error("the rerun did not delete again")
				}
			})
		}
	}
}
