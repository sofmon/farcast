package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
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
	"github.com/sofmon/farcast/fatline/tunnel"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// ADR 0024 M3b.8, builder D: the tests across the fourteen commands that
// write to a cluster, that the writer opens only after the command's
// consent (decision 11), through the real role opener, on the certificate
// route and on fallback 3.
//
// No failure message here quotes an email, a role ID, the project number, a
// token or a path: a command's error is quoted only through m3b8dSaid.

// m3b8dFederatedRoles fails t unless reqs, the federation's requests of one
// run, are one exchange and then one impersonation for each role of roles,
// in that order: each exchange presenting that role's leaf alone at that
// role's audience, each impersonation naming that role's account and
// carrying that role's federated token.
func m3b8dFederatedRoles(t *testing.T, what string, cert *certificateFixture, reqs []kubetest.FederationRequest, roles []kube.Identity) {
	t.Helper()
	if len(reqs) != 2*len(roles) {
		t.Errorf("%s: the federation saw %d requests; want an exchange and an impersonation for each of %v", what, len(reqs), roles)
		return
	}
	for i, role := range roles {
		leaf, audience, email, id := cert.Reader.LeafDER(), cert.ReaderAudience, cert.ReaderEmail, cert.Reader.ID().Hex()
		if role == kube.Writer {
			leaf, audience, email, id = cert.Writer.LeafDER(), cert.WriterAudience, cert.WriterEmail, cert.Writer.ID().Hex()
		}
		sts, iam := reqs[2*i], reqs[2*i+1]
		if sts.Server != "sts" || len(sts.PeerCertificates) != 1 || !bytes.Equal(sts.PeerCertificates[0], leaf) || sts.Form.Get("audience") != audience {
			t.Errorf("%s: the federation's request %d was not the %s's leaf exchanged at the %s's audience", what, 2*i, role, role)
		}
		path, err := url.PathUnescape(iam.Path)
		if iam.Server != "iam" || err != nil || !strings.Contains(path, "/serviceAccounts/"+email+":generateAccessToken") || iam.As != id {
			t.Errorf("%s: the federation's request %d was not an impersonation of the %s's account with the %s's federated token", what, 2*i+1, role, role)
		}
	}
}

// m3b8dWriterOnlyFederation fails t unless reqs, what the federation saw,
// are the writer's alone: at least one exchange, each of the writer's leaf
// at the writer's audience, and at least one impersonation, each of the
// writer's account with the writer's federated token.
func m3b8dWriterOnlyFederation(t *testing.T, what string, cert *certificateFixture, reqs []kubetest.FederationRequest) {
	t.Helper()
	sts, iam := 0, 0
	for i, r := range reqs {
		switch r.Server {
		case "sts":
			sts++
			if len(r.PeerCertificates) != 1 || !bytes.Equal(r.PeerCertificates[0], cert.Writer.LeafDER()) || r.Form.Get("audience") != cert.WriterAudience {
				t.Errorf("%s: the federation's request %d was not the writer's leaf exchanged at the writer's audience", what, i)
			}
		case "iam":
			iam++
			path, err := url.PathUnescape(r.Path)
			if err != nil || !strings.Contains(path, "/serviceAccounts/"+cert.WriterEmail+":generateAccessToken") || r.As != cert.Writer.ID().Hex() {
				t.Errorf("%s: the federation's request %d was not an impersonation of the writer's account with the writer's federated token", what, i)
			}
		default:
			t.Errorf("%s: the federation's request %d reached %s", what, i, r.Server)
		}
	}
	if sts == 0 || iam == 0 {
		t.Errorf("%s: the federation saw %d exchanges and %d impersonations; want the writer's", what, sts, iam)
	}
}

// m3b8dRow is one of the fourteen commands as these tests run it: its plan
// row (planCommands), and what it is.
type m3b8dRow struct {
	name, shape string
	// google: the command calls Google (its plan's reads and its writes),
	// so on a writer route whose Google calls farcast does not make it is
	// refused before its question (googleWriterRefused); since ADR 0024
	// M3b.11 the certificate route passes it.
	google bool
	// d5: on fallback 3, a read with the installer's key (the registry's)
	// precedes its question: credentials.yaml may be read before the answer.
	d5 bool
	// summary: its plan reads the cluster, so on a record with no reader
	// route an interactive run shows the record-only summary (N1).
	summary bool
	// yes: it takes --yes, the writer's consent.
	yes bool
}

// m3b8dRows are the fourteen, each with its first plan's shape.
func m3b8dRows() []m3b8dRow {
	return []m3b8dRow{
		{name: "kernel meter", shape: "add", yes: true},
		{name: "kernel confirm", shape: "a window", yes: true},
		{name: "reader grant", shape: "a recorded reader"},
		{name: "git-credential set", shape: "a new credential"},
		{name: "git-credential rm", shape: "a credential farcast wrote"},
		{name: "connect", shape: "first deploy", google: true, d5: true, yes: true},
		{name: "redeploy", shape: "the carried images", google: true, d5: true, yes: true},
		{name: "build", shape: "a named builder", google: true, d5: true, summary: true, yes: true},
		{name: "kernel deploy", shape: "the carried image", google: true, d5: true, summary: true, yes: true},
		{name: "storage deploy", shape: "the recorded bucket", google: true, d5: true, summary: true, yes: true},
		{name: "ai deploy", shape: "a first deploy", google: true, d5: true, summary: true, yes: true},
		{name: "run", shape: "the images named", google: true, d5: true, summary: true, yes: true},
		{name: "storage key pin", shape: "a pin to write", summary: true, yes: true},
		{name: "storage key rotate", shape: "with a keyholder", summary: true, yes: true},
	}
}

// m3b8dRowsWhere is m3b8dRows for which keep holds.
func m3b8dRowsWhere(keep func(m3b8dRow) bool) []m3b8dRow {
	var rows []m3b8dRow
	for _, r := range m3b8dRows() {
		if keep(r) {
			rows = append(rows, r)
		}
	}
	return rows
}

// m3b8dRoute is where a run's record puts the writer and the reader.
type m3b8dRoute string

const (
	// m3b8dCertificate: both roles on the certificate route, the reader
	// granted, this machine enrolled for both, the federation fake ready
	// to answer either.
	m3b8dCertificate m3b8dRoute = "the certificate route"
	// m3b8dFallback: fallback 3, the writer the installer's key and the
	// reader an uploaded key, granted.
	m3b8dFallback m3b8dRoute = "fallback 3"
	// m3b8dSummary: fallback 3 with no reader route, as install records
	// it.
	m3b8dSummary m3b8dRoute = "no reader route"
)

// m3b8dFixture is one run's instance: the cluster fake and the config
// directory, and on the certificate route the federation fake, what
// setTestRoutes enrolled and the identity seam's log.
type m3b8dFixture struct {
	s    *kubetest.Server
	dir  config.Dir
	fed  *kubetest.Federation
	cert *certificateFixture
	log  *identityLog
}

// m3b8dInstance is row's fixture on route.
func m3b8dInstance(t *testing.T, row planCommand, route m3b8dRoute) m3b8dFixture {
	t.Helper()
	if route == m3b8dCertificate {
		fx := r5PlanFixture(t, row)
		return m3b8dFixture{s: fx.s, dir: fx.dir, fed: fx.fed, cert: fx.cert, log: fx.log}
	}
	s, dir := planFixture(t, row)
	if route == m3b8dSummary {
		m3b8bNoReaderRoute(t, dir, writeName)
	}
	return m3b8dFixture{s: s, dir: dir}
}

// m3b8dCommand is row's command with flags, its writer the one farcast
// opens (realWriter; a pin store through openPinStore, beside a keyholder
// whose replicas serve), so the writer goes through openRole: the identity
// store on the certificate route, the installer's key on fallback 3.
func m3b8dCommand(t *testing.T, row planCommand, flags ...string) Command {
	t.Helper()
	cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), flags...)...)
	switch c := cmd.(type) {
	case *keyRotateCommand, *keyPinCommand:
		r5RealPinWriter(t, row.fakes)(c)
		return c
	case *storageDeployCommand:
		realWriter(t, c)
		c.newPinStore = openPinStore
		return c
	}
	return realWriter(t, cmd)
}

// m3b8dKeys is the installer's key's opens as the writer (installerKeyRead),
// each with the kind of the consent it was opened with.
type m3b8dKeys struct {
	mu     sync.Mutex
	kinds  []devicekey.ConsentKind
	onOpen func()
}

// m3b8dCountKeys sets installerKeyRead to count the writer's opens on
// fallback 3 for the rest of the test, and restores it at cleanup. Not for
// a parallel test: installerKeyRead is a package variable.
func m3b8dCountKeys(t *testing.T) *m3b8dKeys {
	t.Helper()
	k := &m3b8dKeys{}
	prev := installerKeyRead
	installerKeyRead = func(ref clusterRef) {
		k.mu.Lock()
		k.kinds = append(k.kinds, ref.Consent.Kind())
		at := k.onOpen
		k.mu.Unlock()
		if at != nil {
			at()
		}
	}
	t.Cleanup(func() { installerKeyRead = prev })
	return k
}

// Kinds is the consent of each open, in order.
func (k *m3b8dKeys) Kinds() []devicekey.ConsentKind {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.kinds)
}

// at makes f run at each open, before credentials.yaml is read.
func (k *m3b8dKeys) at(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.onOpen = f
}

// allOf reports whether kinds is at least one open, each of kind want.
func allOf(kinds []devicekey.ConsentKind, want devicekey.ConsentKind) bool {
	return len(kinds) > 0 && !slices.ContainsFunc(kinds, func(k devicekey.ConsentKind) bool { return k != want })
}

// m3b8dSeen is what of the writer, and of the reader, a run had reached at a
// moment.
type m3b8dSeen struct {
	// identity is the identity seam's calls for the writer (writerCalls).
	identity int
	// keys is the installer's key's opens as the writer (installerKeyRead).
	keys int
	// writes is the cluster's requests that were not the reader's reads:
	// any request as the writer, any write.
	writes int
	// fed is the federation's requests of the writer: an exchange at its
	// audience or of its leaf, an impersonation of its account.
	fed int
	// reads is the reader's GETs.
	reads int
	// asked: a question was printed.
	asked bool
}

// none reports whether nothing of the writer was reached.
func (s m3b8dSeen) none() bool { return s.identity+s.keys+s.writes+s.fed == 0 }

// m3b8dRun is one run: its error, what it printed, whether its stdin was
// read, and what it had reached when its answer was read and when it
// returned.
type m3b8dRun struct {
	err       error
	out, errb string
	read      bool
	atAnswer  m3b8dSeen
	end       m3b8dSeen
}

// m3b8dSee is what fx and keys had seen, and whether errb holds a question.
func m3b8dSee(fx m3b8dFixture, keys *m3b8dKeys, errb *bytes.Buffer) m3b8dSeen {
	seen := m3b8dSeen{keys: len(keys.Kinds()), asked: strings.Contains(errb.String(), "[y/N]")}
	if fx.log != nil {
		seen.identity = len(writerCalls(fx.log))
	}
	for _, r := range fx.s.Requests() {
		switch {
		case r.As == "reader" && r.Method == http.MethodGet:
			seen.reads++
		case r.As != "reader" || m3b8dWrites(r):
			seen.writes++
		}
	}
	if fx.fed != nil {
		for _, r := range fx.fed.Requests() {
			path, _ := url.PathUnescape(r.Path)
			writer := r.Form.Get("audience") == fx.cert.WriterAudience || strings.Contains(path, fx.cert.WriterEmail) || r.As == fx.cert.Writer.ID().Hex()
			for _, c := range r.PeerCertificates {
				writer = writer || bytes.Equal(c, fx.cert.Writer.LeafDER())
			}
			if writer {
				seen.fed++
			}
		}
	}
	return seen
}

// m3b8dAsk runs cmd on fx as an interactive session (setInteractive), human
// mode, answering lines one byte at a time, and notes what it had reached
// when its stdin was first read; at, when set, runs then too.
func m3b8dAsk(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, cmd Command, args []string, lines string, at func()) m3b8dRun {
	t.Helper()
	setInteractive(t, true)
	forgetRoleCredentials()
	env, out, errb := testEnvBoth(fx.dir, output.ModeHuman)
	var run m3b8dRun
	env.In = m3b8cAnswering(lines, func() {
		run.read = true
		run.atAnswer = m3b8dSee(fx, keys, errb)
		if at != nil {
			at()
		}
	})
	run.err = cmd.Run(t.Context(), env, args)
	run.out, run.errb, run.end = out.String(), errb.String(), m3b8dSee(fx, keys, errb)
	return run
}

// m3b8dScript runs cmd on fx with no terminal, in JSON mode, its stdin a
// "y" no question may take.
func m3b8dScript(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, cmd Command, args []string) m3b8dRun {
	t.Helper()
	setInteractive(t, false)
	forgetRoleCredentials()
	env, out, errb := testEnvBoth(fx.dir, output.ModeJSON)
	env.In = strings.NewReader("y\n")
	var run m3b8dRun
	run.err = cmd.Run(t.Context(), env, args)
	run.out, run.errb, run.end = out.String(), errb.String(), m3b8dSee(fx, keys, errb)
	return run
}

// m3b8dSaid is err as a failure message may quote it: printable, and not
// quoted at all where it names a path, an email, a number or an ID.
func m3b8dSaid(dir config.Dir, err error) string {
	if err == nil {
		return "no error"
	}
	if holdsSecretShape(err.Error(), dir.Path()) {
		return fmt.Sprintf("an error of kind %s, not quoted", kindOf(classified(err)))
	}
	return fmt.Sprintf("%q (kind %s)", printable(err.Error()), kindOf(classified(err)))
}

// m3b8dMeta is writeName's record in dir as it now stands.
func m3b8dMeta(t *testing.T, dir config.Dir) *config.InstanceMetadata {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(writeName)
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	return meta
}

// readsCredentials reports whether reads hold the credentials.yaml, the
// installer's key, of the instance name in dir: each caller names the
// instance its fixture runs on (writeName for the atlas fixtures, prodName
// for the connect and redeploy rigs), so a read of that instance's key is
// seen and not another's.
func readsCredentials(dir config.Dir, name string, reads []string) bool {
	return slices.Contains(reads, installerKeyPath(dir, name))
}

// m3b8dMovedUID is farcast-system's uid once m3b8dMoveSystem has replaced
// the namespace: another cluster than the one a plan read.
const m3b8dMovedUID = "00000000-0000-4000-8000-0000000000d8"

// m3b8dMoveSystem replaces farcast-system in s with a namespace of another
// uid, as a cluster recreated under the same endpoint would hold it.
func m3b8dMoveSystem(s *kubetest.Server) {
	s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{
		"name": tcdeploy.DefaultNamespace, "uid": m3b8dMovedUID}})
}

// m3b8dAtTheWritersKeys makes f run once, when the certificate route's
// writer's keys are first asked for (identityOpener, for the writer), for
// the rest of the test.
func m3b8dAtTheWritersKeys(t *testing.T, f func()) {
	t.Helper()
	prev := identityOpener
	var once sync.Once
	identityOpener = func(dir string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
		if role == kube.Writer {
			once.Do(f)
		}
		return prev(dir, role, purpose)
	}
	t.Cleanup(func() { identityOpener = prev })
}

// m3b8dOtherCluster reports whether err is the refusal of a writer that
// reached another cluster than the plan's (confirmedCluster), in the words
// of the answer m, kind plan_changed.
func m3b8dOtherCluster(err error, m consentMode) bool {
	tail := msgPlanAgain
	if m == consentAsk {
		tail = msgAskAgain
	}
	head := fmt.Sprintf(msgOtherClusterHead, writeName, m3b8dMovedUID, planSystemUID)
	return err != nil && strings.HasPrefix(err.Error(), head+"; "+tail) && kindOf(classified(err)) == kindPlanChanged
}

// m3b8dWrites reports whether r changes what the cluster stores: any
// request but a GET, a token's mint, and a SelfSubjectAccessReview, which
// asks the API server what its caller may do and stores nothing.
func m3b8dWrites(r kubetest.Request) bool {
	return r.Method != http.MethodGet && r.Path != "/token" && !strings.HasSuffix(r.Path, "/selfsubjectaccessreviews")
}

// m3b8dNothingWritten fails t unless fx's cluster saw no write
// (m3b8dWrites): the writer's requests, if any, are its reads alone.
func m3b8dNothingWritten(t *testing.T, what string, fx m3b8dFixture) {
	t.Helper()
	for _, r := range fx.s.Requests() {
		if m3b8dWrites(r) {
			t.Errorf("%s sent %s %s", what, r.Method, r.Path)
		}
	}
}

// m3b8t2fNothingOpened fails t unless fx's run, which was refused, had
// opened nothing (fix round 1, P1): no call through the identity seam, not
// even a stat of a role's keys; no request to the federation or the
// cluster; and, where row has fakes, no reader, writer, keyholder or
// provider asked for.
func m3b8t2fNothingOpened(t *testing.T, what string, fx m3b8dFixture, row planCommand) {
	t.Helper()
	calls, fed := 0, 0
	if fx.log != nil {
		calls = len(fx.log.Calls())
	}
	if fx.fed != nil {
		fed = len(fx.fed.Requests())
	}
	if n := len(fx.s.Requests()); calls+fed+n != 0 {
		t.Errorf("%s opened something before its refusal: %d identity-store calls, %d federation requests and %d cluster requests; want none",
			what, calls, fed, n)
	}
	if f := row.fakes; f != nil && len(f.readers)+f.writers+f.keyholders+f.opened != 0 {
		t.Errorf("%s asked for its reader %d times, its writer %d times, the keyholder %d times and the provider %d times before its refusal; want none",
			what, len(f.readers), f.writers, f.keyholders, f.opened)
	}
}

// m3b8t2fNoReaderRoute records writeName's reader in dir on no route, with
// no reader recorded, keeping the writer's route and the record's identity:
// a command whose plan reads the cluster then takes the summary path in a
// terminal (askSummary).
func m3b8t2fNoReaderRoute(t *testing.T, dir config.Dir) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
		for i := range m.Identity.Roles {
			if m.Identity.Roles[i].Role == config.RoleReader {
				m.Identity.Roles[i] = config.DeviceRole{Role: config.RoleReader, Route: config.RouteNone}
			}
		}
		m.Reader = nil
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// ADR 0024 M3b.8 (decision 11, S3c, R7): the writer opens only after the
// command's consent, at every one of the fourteen commands that write to a
// cluster, through the real role opener.
//
// In a terminal, each answered "no" at its first question: on the
// certificate route (both roles there, the reader granted), on fallback 3,
// and, for the six whose plans read the cluster, on a record with no reader
// route (N1's summary). When the answer is read, and when the command has
// returned, nothing of the writer has been reached: no identity-store call
// for the writer (no open for a write, no OpenForWrite), no exchange or
// impersonation of the writer at the federation, no open of the installer's
// key as the writer (installerKeyRead), and nothing sent to the cluster but
// the reader's reads; no file changed, and nothing was built, pushed or
// minted. Where no read with the installer's key (D5) precedes the
// question, credentials.yaml is never read at all: kernel meter, kernel
// confirm, reader grant, git-credential set and rm, storage key pin and
// rotate, and every summary path. On the certificate route the six that
// call Google with the installer's key are refused in googleAPIRefused's
// words before their question, credential_missing, with nothing opened at
// all: not the granted reader, nor anything of the writer. So are kernel
// deploy, storage deploy and build on a certificate-route writer with no
// reader route, answered yes, where the summary path would have asked. And
// the seven that call the cluster alone, on a writer route this machine
// does not open (none, uploaded_key), are refused in openRole's words for
// that route before their question, with nothing opened.
//
// With no terminal and no answer, each is refused before its writer, and
// before any reader, identity store or cluster is opened (the identity
// store's stat of the writer's state alone excepted, writerReadyHere's,
// which the cluster-only commands make first, fix round 2, Q5), and, but for
// redeploy, whose refusal names the image its plan decided, before the
// registry is read: a usage error naming --yes and the plan, or on the
// certificate route googleAPIRefused's refusal where the command calls
// Google, and, for kernel meter, kernel confirm, git-credential set and rm,
// storage key pin and storage key rotate on a writer route this machine
// does not open, openRole's. kernel meter's report and its no-op and kernel
// confirm's empty window, on a writer route this machine opens or not, and
// connect's reconnect and --status, which ask nothing, still answer,
// opening no writer.
func TestWriterNeverOpensBeforeConsent(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range m3b8dRows() {
		for _, route := range []m3b8dRoute{m3b8dCertificate, m3b8dFallback, m3b8dSummary} {
			if route == m3b8dSummary && !r.summary {
				continue
			}
			t.Run(r.name+", "+string(route)+", answered no", func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, route)
				keys := m3b8dCountKeys(t)
				reads := observeConfigReads(t)
				before := treeFiles(t, string(fx.dir))
				run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "n\n", nil)

				switch {
				case !run.read || !run.atAnswer.asked:
					t.Errorf("%s was never asked (its stdin read %t); it returned %s", r.name, run.read, m3b8dSaid(fx.dir, run.err))
				case !run.atAnswer.none():
					t.Errorf("%s had reached its writer when its answer was read: %+v", r.name, run.atAnswer)
				}
				if !run.end.none() {
					t.Errorf("%s, answered no, reached its writer: %+v", r.name, run.end)
				}
				if strings.Count(run.errb, "[y/N]") > 1 {
					t.Errorf("%s asked again after its no", r.name)
				}
				if (!r.d5 || route == m3b8dSummary) && readsCredentials(fx.dir, writeName, reads()) {
					t.Errorf("%s read credentials.yaml before its question, or after its no", r.name)
				}
				if f := row.fakes; f != nil && f.writers+f.storages+f.keyholders+len(f.builder.built)+len(f.builder.embedded) != 0 {
					t.Errorf("%s, answered no, opened a writer seam %d times, minted storage %d times, opened the keyholder %d times, or built or pushed",
						r.name, f.writers, f.storages, f.keyholders)
				}
				sameFiles(t, r.name+", answered no", before, treeFiles(t, string(fx.dir)))
			})
		}
	}

	for _, r := range m3b8dRows() {
		for _, route := range []m3b8dRoute{m3b8dCertificate, m3b8dFallback} {
			t.Run(r.name+", "+string(route)+", with no terminal", func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, route)
				keys := m3b8dCountKeys(t)
				before := treeFiles(t, string(fx.dir))
				run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row), row.args)
				var ue *usageError
				switch {
				case !errors.As(run.err, &ue) || exitCodeOf(run.err) != 2 || !strings.HasSuffix(run.err.Error(), consentSuffix):
					t.Errorf("%s with no terminal = %s; want a usage error naming --yes and the plan", r.name, m3b8dSaid(fx.dir, run.err))
				}
				// The writer's state, told by a stat (writerReadyHere), opens
				// nothing; any other call to the identity store does. But
				// redeploy's refusal names what its plan decided from the
				// registry, which since ADR 0024 M3b.11 it reads as the
				// reader: its reader is opened for a plan (and its state
				// stat'ed) before the refusal, and nothing of the writer.
				opened := fx.log != nil && slices.ContainsFunc(fx.log.Calls(), func(c identityCall) bool {
					if r.name == "redeploy" && c.Role == kube.Reader && (c.Purpose == purposeState || c.Purpose == purposePlan) {
						return false
					}
					return c.Purpose != purposeState || c.Role != kube.Writer || (c.Op != "Open" && c.Op != "RoleState")
				})
				if !run.end.none() || run.end.reads != 0 || len(fx.s.Requests()) != 0 || opened || (fx.fed != nil && len(fx.fed.Requests()) != 0) {
					t.Errorf("%s with no terminal opened something before its refusal: %+v, %d cluster requests", r.name, run.end, len(fx.s.Requests()))
				}
				if row.fakes != nil && len(row.fakes.readers) != 0 {
					t.Errorf("%s with no terminal opened its plan's reader", r.name)
				}
				// Only redeploy's refusal names what its plan decided from
				// the registry (msgRedeployYes, D5); every other one is told
				// from the record and this machine's files alone.
				if f := row.fakes; f != nil && r.name != "redeploy" && f.opened+len(f.builder.resolved)+len(f.provider.ensured) != 0 {
					t.Errorf("%s with no terminal opened the provider %d times, looked up %d images and ensured %d registries before its refusal",
						r.name, f.opened, len(f.builder.resolved), len(f.provider.ensured))
				}
				sameFiles(t, r.name+" with no terminal", before, treeFiles(t, string(fx.dir)))
			})
		}
	}

	// A certificate-route writer and no reader route (fix round 1, P1;
	// ADR 0024 M3b.11, E6): the three whose plans read the cluster and call
	// Google take the summary path, whose yes the writer now carries out,
	// its plan's Google reads the writer's after consent. Answered no, each
	// asks from the summary, and opens nothing of the writer, and no
	// identity store, federation or cluster, before or after the answer.
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.google && r.summary && r.name != "run" }) {
		t.Run(r.name+", a certificate writer and no reader route, answered no", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dCertificate)
			m3b8t2fNoReaderRoute(t, fx.dir)
			if meta := m3b8dMeta(t, fx.dir); !askSummary(meta) || googleWriterRefused(writeName, meta) != nil {
				t.Fatal("guard: the record does not take the summary path, or its writer may not make Google calls")
			}
			keys := m3b8dCountKeys(t)
			reads := observeConfigReads(t)
			before := treeFiles(t, string(fx.dir))
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "n\n", nil)
			if run.err != nil || !run.read || !run.atAnswer.asked {
				t.Errorf("%s = %s, its stdin read %t, asked %t; want it asked from the summary, and declined", r.name, m3b8dSaid(fx.dir, run.err), run.read, run.atAnswer.asked)
			}
			if !run.end.none() {
				t.Errorf("%s reached its writer: %+v", r.name, run.end)
			}
			if fx.log != nil && slices.ContainsFunc(fx.log.Calls(), func(c identityCall) bool { return c.Purpose != purposeState }) {
				t.Errorf("%s opened the identity store for more than a stat: %v", r.name, fx.log.Calls())
			}
			if len(fx.s.Requests())+len(fx.fed.Requests()) != 0 {
				t.Errorf("%s sent %d requests to the cluster and %d to the federation", r.name, len(fx.s.Requests()), len(fx.fed.Requests()))
			}
			if readsCredentials(fx.dir, writeName, reads()) {
				t.Errorf("%s read credentials.yaml", r.name)
			}
			sameFiles(t, r.name, before, treeFiles(t, string(fx.dir)))
		})
	}

	// The seven that call the cluster alone, on a writer route this machine
	// does not open (fix round 1, P1), the reader on the certificate route
	// and granted: in a terminal, answered yes, each is refused in openRole's
	// own words for that route, credential_missing, before its question and
	// before anything is opened: no identity store (not even a stat of a
	// role's keys), no reader, no federation, no cluster, no keyholder, and
	// credentials.yaml never read. With no terminal, kernel meter, kernel
	// confirm, storage key pin and storage key rotate are refused in the same
	// words, before their no-terminal text and anything opened, and so are
	// git-credential set and rm (fix round 2, Q6), whose usage error a
	// terminal's yes and --confirm would each have met at this refusal. So is
	// storage key rotate under --yes, with its keyholder deployed: A23-45's
	// rotation without the pin it could not reach ends here, and nothing is
	// rotated.
	type how struct {
		name     string
		terminal bool
		flags    []string
	}
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return !r.google }) {
		hows := []how{{"in a terminal, answered yes", true, nil}}
		if r.name != "reader grant" {
			hows = append(hows, how{"with no terminal", false, nil})
		}
		if r.name == "storage key rotate" {
			hows = append(hows, how{"--yes", false, []string{"--yes"}})
		}
		for _, route := range []config.Route{config.RouteNone, config.RouteUploadedKey} {
			for _, h := range hows {
				t.Run(fmt.Sprintf("%s, the writer on %s, %s", r.name, route, h.name), func(t *testing.T) {
					row := planCommandNamed(t, r.name, r.shape)
					r5 := r5PlanFixtureOn(t, row, route)
					fx := m3b8dFixture{s: r5.s, dir: r5.dir, log: r5.log}
					_, want := openRole(clusterRef{Dir: fx.dir, Meta: m3b8dMeta(t, fx.dir), Identity: kube.Writer, Consent: writerConsent(consentYes, true)}, purposeWrite)
					if want == nil || kindOf(classified(want)) != kindCredentialMissing || len(fx.log.Calls()) != 0 {
						t.Fatal("guard: openRole does not refuse this writer route, credential_missing, from the record alone")
					}
					keys := m3b8dCountKeys(t)
					reads := observeConfigReads(t)
					before := treeFiles(t, string(fx.dir))
					var run m3b8dRun
					if h.terminal {
						run = m3b8dAsk(t, fx, keys, m3b8dCommand(t, row, h.flags...), row.args, "y\ny\ny\n", nil)
					} else {
						run = m3b8dScript(t, fx, keys, m3b8dCommand(t, row, h.flags...), row.args)
					}
					if run.err == nil || run.err.Error() != want.Error() || kindOf(classified(run.err)) != kindCredentialMissing || run.read || run.end.asked {
						t.Errorf("%s = %s, its stdin read %t, asked %t; want openRole's refusal %s, unasked",
							r.name, m3b8dSaid(fx.dir, run.err), run.read, run.end.asked, m3b8dSaid(fx.dir, want))
					}
					m3b8t2fNothingOpened(t, r.name, fx, row)
					if n := len(r5.fed.Requests()); n != 0 {
						t.Errorf("%s sent the federation %d requests; want none", r.name, n)
					}
					if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, writeName, reads()) {
						t.Errorf("%s reached the installer's key %d times, or read credentials.yaml", r.name, len(keys.Kinds()))
					}
					sameFiles(t, r.name, before, treeFiles(t, string(fx.dir)))
				})
			}
		}
	}

	// What asks nothing is not refused, and opens no writer.
	quiet := []struct {
		name, shape string
		args        []string
	}{
		{"kernel meter", "already metered", nil},
		{"kernel meter", "add", []string{writeName}}, // its report
		{"kernel confirm", "an empty window", nil},
	}
	for _, tc := range quiet {
		t.Run(tc.name+", "+tc.shape+", with no terminal", func(t *testing.T) {
			row := planCommandNamed(t, tc.name, tc.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			keys := m3b8dCountKeys(t)
			args := row.args
			if tc.args != nil {
				args = tc.args
			}
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row), args)
			if run.err != nil || run.out == "" || !run.end.none() {
				t.Errorf("%s with no terminal = %s, printing %d bytes, the writer reached %+v; want it answered, opening no writer",
					tc.name, m3b8dSaid(fx.dir, run.err), len(run.out), run.end)
			}
		})
	}
	// Nor on a writer route this machine does not open (fix round 1, P1):
	// the route is refused before a question, and these ask none, so they
	// answer as they do anywhere, reaching nothing of the writer.
	for _, route := range []config.Route{config.RouteNone, config.RouteUploadedKey} {
		for _, tc := range quiet {
			t.Run(fmt.Sprintf("%s, %s, the writer on %s, with no terminal", tc.name, tc.shape, route), func(t *testing.T) {
				row := planCommandNamed(t, tc.name, tc.shape)
				r5 := r5PlanFixtureOn(t, row, route)
				fx := m3b8dFixture{s: r5.s, dir: r5.dir, log: r5.log}
				keys := m3b8dCountKeys(t)
				args := row.args
				if tc.args != nil {
					args = tc.args
				}
				run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row), args)
				if run.err != nil || run.out == "" || !run.end.none() || len(writerCalls(fx.log)) != 0 {
					t.Errorf("%s with no terminal, the writer on %s = %s, printing %d bytes, the writer reached %+v; want it answered, opening no writer",
						tc.name, route, m3b8dSaid(fx.dir, run.err), len(run.out), run.end)
				}
				if n := len(r5.fed.Requests()); n != 0 {
					t.Errorf("%s with no terminal, the writer on %s, sent the federation %d requests; want none", tc.name, route, n)
				}
			})
		}
	}
	for _, flags := range [][]string{nil, {"--status"}} {
		t.Run(fmt.Sprintf("connect %q, a connected instance, with no terminal", flags), func(t *testing.T) {
			setInteractive(t, false)
			r := newConnectRig(t, reconnected)
			if _, _, err := r.run(t, output.ModeJSON, flags...); err != nil || r.writers != 0 {
				t.Errorf("connect %q with no terminal = %s, asking for its writer %d times", flags, m3b8dSaid(r.dir, err), r.writers)
			}
		})
	}
}

// ADR 0024 M3b.8 (decision 11): --yes is the writer's consent. On fallback
// 3 every command that takes it opens the writer, the installer's key, each
// open with ConsentYes; on the certificate route kernel meter,
// kernel confirm, storage key pin and storage key rotate open the writer's
// keys once, with ConsentYes, and call the cluster as the federated writer
// alone, its leaf exchanged at the writer's audience, the reader never
// opened; and the six that call Google with the installer's key are refused
// in googleAPIRefused's words, credential_missing, with nothing of the
// writer, the reader or the cluster opened. reader grant, git-credential
// set and rm, and storage deploy --grant-bucket refuse --yes, which never
// covers them, on either route, with no identity-store call, no open of
// the installer's key, credentials.yaml never read, and nothing sent.
// Each run that reaches an apply has it refused (FailNextApply) and stops
// there.
func TestYesIsWriterConsent(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.yes }) {
		for _, route := range []m3b8dRoute{m3b8dFallback, m3b8dCertificate} {
			t.Run(r.name+", "+string(route), func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, route)
				keys := m3b8dCountKeys(t)
				fx.s.FailNextApply(http.StatusInternalServerError, kube.Status{})
				run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--yes"), row.args)
				if run.read || run.end.asked {
					t.Errorf("%s --yes asked", r.name)
				}
				switch route {
				case m3b8dFallback:
					if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentYes) {
						t.Errorf("%s --yes opened the installer's key with %v (it returned %s); want it opened, each with ConsentYes", r.name, kinds, m3b8dSaid(fx.dir, run.err))
					}
				default:
					writerOpenedWith(t, r.name+" --yes", fx.log, devicekey.ConsentYes)
					if slices.ContainsFunc(fx.log.Calls(), func(c identityCall) bool { return c.Role == kube.Reader }) {
						t.Errorf("%s --yes opened the reader", r.name)
					}
					if r.google {
						// Since ADR 0024 M3b.11 the plan's Google reads are
						// the writer's under --yes too: its exchange, then
						// an impersonation for each consumer's scopes.
						m3b8dWriterOnlyFederation(t, r.name+" --yes", fx.cert, fx.fed.Requests())
					} else {
						m3b8dFederatedRoles(t, r.name+" --yes", fx.cert, fx.fed.Requests(), []kube.Identity{kube.Writer})
					}
					reqs := fx.s.Requests()
					if len(reqs) == 0 || slices.ContainsFunc(reqs, func(q kubetest.Request) bool { return q.As != fedWriterLabel }) {
						t.Errorf("%s --yes sent the cluster %d requests, not all as the federated writer", r.name, len(reqs))
					}
				}
				if len(keys.Kinds()) != 0 && route == m3b8dCertificate {
					t.Errorf("%s --yes on the certificate route opened the installer's key", r.name)
				}
			})
		}
	}

	for _, tc := range []struct {
		name, shape string
		flags       []string
	}{
		{"reader grant", "a recorded reader", []string{"--yes"}},
		{"git-credential set", "a new credential", []string{"--yes"}},
		{"git-credential rm", "a credential farcast wrote", []string{"--yes"}},
		{"storage deploy", "the recorded bucket", []string{"--grant-bucket", "--yes"}},
	} {
		for _, route := range []m3b8dRoute{m3b8dFallback, m3b8dCertificate} {
			t.Run(tc.name+" "+strings.Join(tc.flags, " ")+", "+string(route), func(t *testing.T) {
				row := planCommandNamed(t, tc.name, tc.shape)
				fx := m3b8dInstance(t, row, route)
				keys := m3b8dCountKeys(t)
				reads := observeConfigReads(t)
				run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, tc.flags...), row.args)
				var ue *usageError
				if !errors.As(run.err, &ue) {
					t.Errorf("%s %v = %s; want --yes refused", tc.name, tc.flags, m3b8dSaid(fx.dir, run.err))
				}
				if len(keys.Kinds())+len(fx.s.Requests()) != 0 || (fx.log != nil && len(fx.log.Calls()) != 0) || readsCredentials(fx.dir, writeName, reads()) {
					t.Errorf("%s %v opened the installer's key %d times, sent %d requests, called the identity store, or read credentials.yaml",
						tc.name, tc.flags, len(keys.Kinds()), len(fx.s.Requests()))
				}
			})
		}
	}
}

// ADR 0024 M3b.8 (decision 11): under --confirm the writer opens after the
// comparison, with --confirm's consent, and before what it checks then.
//
// A stale digest (zeroDigest) is refused plan_changed with nothing of the
// writer opened, on both routes. A matching one opens it: on the
// certificate route, for the seven commands whose writer opens there
// (kernel meter, kernel confirm, reader grant, git-credential set and rm,
// storage key pin and rotate), the writer's keys once, with
// ConsentConfirmed, after any reader's, the cluster written as the
// federated writer; on fallback 3, for the six that call Google, the
// installer's key, with ConsentConfirmed. For the plans that read the
// cluster (storage key pin and rotate on the certificate route; build,
// kernel deploy and storage deploy on fallback 3), a farcast-system
// replaced as the writer opens is refused by the comparison the writer then
// makes (confirmedCluster), plan_changed in --confirm's words, with the
// writer opened once with ConsentConfirmed and nothing written.
func TestConfirmOpensTheWriterAfterTheComparison(t *testing.T) {
	fakeDeployDefaults(t)
	plan := func(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, row planCommand) string {
		t.Helper()
		run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--plan"), row.args)
		if run.err != nil {
			t.Fatalf("%s --plan = %s", row, m3b8dSaid(fx.dir, run.err))
		}
		return r5Digest(t, row.String()+" --plan", []byte(run.out))
	}
	stale := func(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, row planCommand) {
		t.Helper()
		run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--confirm", zeroDigest), row.args)
		if run.err == nil || kindOf(classified(run.err)) != kindPlanChanged || !run.end.none() {
			t.Errorf("%s --confirm of a stale digest = %s, the writer reached %+v; want plan_changed, no writer", row, m3b8dSaid(fx.dir, run.err), run.end)
		}
	}

	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return !r.google }) {
		t.Run(r.name+", "+string(m3b8dCertificate), func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dCertificate)
			if r.name == "reader grant" {
				// Its bucket's probe (ADR 0024 M3b.11, E9) on a fake
				// storage provider; the provider and the bucket's IAM are
				// fakeDeployDefaults'.
				m3b11cProbeStorage(t, fx.dir, writeName)
			}
			keys := m3b8dCountKeys(t)
			digest := plan(t, fx, keys, row)
			stale(t, fx, keys, row)
			calls, reqs := len(fx.log.Calls()), len(fx.s.Requests())
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--confirm", digest), row.args)
			if run.err != nil {
				t.Errorf("%s --confirm of its digest = %s", r.name, m3b8dSaid(fx.dir, run.err))
			}
			writerOpenedWith(t, r.name+" --confirm", fx.log, devicekey.ConsentConfirmed)
			got := fx.log.Calls()[calls:]
			if at := slices.IndexFunc(got, func(c identityCall) bool { return c.Role == kube.Writer }); at < 0 ||
				slices.ContainsFunc(got[at:], func(c identityCall) bool { return c.Role != kube.Writer }) {
				t.Errorf("%s --confirm: the identity store saw %+v; want the writer's calls after the reader's, if any", r.name, got)
			}
			var writes int
			for _, q := range fx.s.Requests()[reqs:] {
				if m3b8dWrites(q) {
					writes++
					if q.As != fedWriterLabel {
						t.Errorf("%s --confirm wrote %s %s as an account other than the federated writer's", r.name, q.Method, q.Path)
					}
				}
			}
			if writes == 0 || len(keys.Kinds()) != 0 {
				t.Errorf("%s --confirm wrote %d requests, and opened the installer's key %d times; want writes, as the federated writer alone", r.name, writes, len(keys.Kinds()))
			}
		})
	}

	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.google }) {
		t.Run(r.name+", "+string(m3b8dFallback), func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			keys := m3b8dCountKeys(t)
			digest := plan(t, fx, keys, row)
			stale(t, fx, keys, row)
			fx.s.FailNextApply(http.StatusInternalServerError, kube.Status{})
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--confirm", digest), row.args)
			if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentConfirmed) {
				t.Errorf("%s --confirm of its digest opened the installer's key with %v (it returned %s); want it opened, with ConsentConfirmed",
					r.name, kinds, m3b8dSaid(fx.dir, run.err))
			}
		})
	}

	for _, tc := range []struct {
		name, shape string
		route       m3b8dRoute
	}{
		{"storage key pin", "a pin to write", m3b8dCertificate},
		{"storage key rotate", "with a keyholder", m3b8dCertificate},
		{"build", "a named builder", m3b8dFallback},
		{"kernel deploy", "the carried image", m3b8dFallback},
		{"storage deploy", "the recorded bucket", m3b8dFallback},
		{"ai deploy", "a first deploy", m3b8dFallback},
	} {
		t.Run(tc.name+", "+string(tc.route)+", farcast-system replaced as the writer opens", func(t *testing.T) {
			row := planCommandNamed(t, tc.name, tc.shape)
			fx := m3b8dInstance(t, row, tc.route)
			keys := m3b8dCountKeys(t)
			digest := plan(t, fx, keys, row)
			reqs := len(fx.s.Requests())
			if tc.route == m3b8dCertificate {
				m3b8dAtTheWritersKeys(t, func() { m3b8dMoveSystem(fx.s) })
			} else {
				keys.at(func() { m3b8dMoveSystem(fx.s) })
			}
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--confirm", digest), row.args)
			if !m3b8dOtherCluster(run.err, consentConfirm) {
				t.Errorf("%s --confirm, farcast-system replaced as the writer opened = %s; want confirmedCluster's refusal in --confirm's words",
					tc.name, m3b8dSaid(fx.dir, run.err))
			}
			if tc.route == m3b8dCertificate {
				writerOpenedWith(t, tc.name+" --confirm", fx.log, devicekey.ConsentConfirmed)
			} else if kinds := keys.Kinds(); !slices.Equal(kinds, []devicekey.ConsentKind{devicekey.ConsentConfirmed}) {
				t.Errorf("%s --confirm opened the installer's key with %v; want once, ConsentConfirmed", tc.name, kinds)
			}
			for _, q := range fx.s.Requests()[reqs:] {
				if m3b8dWrites(q) {
					t.Errorf("%s --confirm sent %s %s past the comparison", tc.name, q.Method, q.Path)
				}
			}
		})
	}
}

// ADR 0024 M3b.8 (decision 11): an interactive yes opens the writer after
// its question, with a terminal's consent, ConsentAnswered: when the answer
// is read nothing of the writer has been reached, and once it is given the
// writer is opened. On the certificate route, for the seven commands whose
// writer opens there, the writer's keys once, ConsentAnswered, and the
// cluster written as the federated writer (the certificate writer end to
// end, after consent); on fallback 3, for all thirteen, the installer's key,
// each open ConsentAnswered (a run that reaches an apply has it refused,
// FailNextApply, and stops there).
//
// A farcast-system replaced between the plan, which the reader read, and
// the yes is refused by the comparison the writer then makes, plan_changed
// in an interactive run's words (msgAskAgain), nothing written: storage key
// pin and rotate on the certificate route, and build, kernel deploy and
// storage deploy on fallback 3.
func TestAnInteractiveYesOpensTheWriterAfterItsQuestion(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range m3b8dRows() {
		for _, route := range []m3b8dRoute{m3b8dCertificate, m3b8dFallback} {
			if route == m3b8dCertificate && r.google {
				continue // TestWriterNeverOpensBeforeConsent: refused before the question
			}
			t.Run(r.name+", "+string(route), func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, route)
				keys := m3b8dCountKeys(t)
				fx.s.FailNextApply(http.StatusInternalServerError, kube.Status{})
				run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\n", nil)
				if !run.read || !run.atAnswer.none() {
					t.Errorf("%s was asked %t, and had reached its writer when its answer was read: %+v", r.name, run.read, run.atAnswer)
				}
				if route == m3b8dCertificate {
					writerOpenedWith(t, r.name+" answered yes", fx.log, devicekey.ConsentAnswered)
					var writes int
					for _, q := range fx.s.Requests() {
						if q.As == fedWriterLabel {
							writes++
						}
					}
					if writes == 0 || len(keys.Kinds()) != 0 {
						t.Errorf("%s answered yes sent %d requests as the federated writer, and opened the installer's key %d times; want requests, and no key (it returned %s)",
							r.name, writes, len(keys.Kinds()), m3b8dSaid(fx.dir, run.err))
					}
					return
				}
				if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentAnswered) {
					t.Errorf("%s answered yes opened the installer's key with %v (it returned %s); want it opened, each with ConsentAnswered",
						r.name, kinds, m3b8dSaid(fx.dir, run.err))
				}
			})
		}
	}

	for _, tc := range []struct {
		name, shape string
		route       m3b8dRoute
	}{
		{"storage key pin", "a pin to write", m3b8dCertificate},
		{"storage key rotate", "with a keyholder", m3b8dCertificate},
		{"build", "a named builder", m3b8dFallback},
		{"kernel deploy", "the carried image", m3b8dFallback},
		{"storage deploy", "the recorded bucket", m3b8dFallback},
		{"ai deploy", "a first deploy", m3b8dFallback},
	} {
		t.Run(tc.name+", "+string(tc.route)+", farcast-system replaced before the yes", func(t *testing.T) {
			row := planCommandNamed(t, tc.name, tc.shape)
			fx := m3b8dInstance(t, row, tc.route)
			keys := m3b8dCountKeys(t)
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\n", func() { m3b8dMoveSystem(fx.s) })
			if !run.read || !m3b8dOtherCluster(run.err, consentAsk) {
				t.Errorf("%s, farcast-system replaced before the yes = %s; want confirmedCluster's refusal in an interactive run's words",
					tc.name, m3b8dSaid(fx.dir, run.err))
			}
			if tc.route == m3b8dCertificate {
				writerOpenedWith(t, tc.name+" answered yes", fx.log, devicekey.ConsentAnswered)
			} else if kinds := keys.Kinds(); !slices.Equal(kinds, []devicekey.ConsentKind{devicekey.ConsentAnswered}) {
				t.Errorf("%s answered yes opened the installer's key with %v; want once, ConsentAnswered", tc.name, kinds)
			}
			m3b8dNothingWritten(t, tc.name+", farcast-system replaced before the yes,", fx)
		})
	}
}

// ADR 0024 M3b.8 (N1, decision 5.1), for the six commands whose plans read
// the cluster, through the real openers on fallback 3:
//   - a granted reader reads the cluster before the question: when the
//     answer is read the reader has made its GETs, and nothing of the
//     writer has been reached;
//   - with no reader route the record-only summary is shown, ending with
//     msgNoReaderRoute, and asked, the cluster not read at all; after a yes
//     the writer reads it (the installer's key, ConsentAnswered), and no
//     reader is ever opened;
//   - a reader present and not granted is refused before anything is
//     opened, credential_missing, in an interactive run's words with the
//     --yes clause (msgAskNeedsReader, run's msgRunNeedsReaderAsk), unasked;
//     an interactive rotate instead says the key pin was not read, asks,
//     and rotates after the yes as the writer;
//   - a block the writer finds after the summary's yes writes nothing:
//     kernel deploy into a namespace the cluster lacks, a pin from a
//     keyring behind it;
//   - storage deploy --grant-bucket on the summary path, answered yes and
//     then no at the bucket grant's question, writes no bucket policy and
//     deploys nothing.
func TestN1ReadsBeforeTheQuestionOrSaysItDidNot(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.summary }) {
		t.Run(r.name+", a granted reader", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			keys := m3b8dCountKeys(t)
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "n\n", nil)
			if !run.read || run.atAnswer.reads == 0 || !run.atAnswer.none() {
				t.Errorf("%s with a granted reader: asked %t, %d reads as the reader and the writer reached %+v when its answer was read; want the reader's reads, no writer",
					r.name, run.read, run.atAnswer.reads, run.atAnswer)
			}
			if strings.Contains(run.errb, fmt.Sprintf(msgNoReaderRoute, writeName)) {
				t.Errorf("%s with a granted reader said the cluster was not read", r.name)
			}
		})

		t.Run(r.name+", no reader route, answered yes", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dSummary)
			keys := m3b8dCountKeys(t)
			fx.s.FailNextApply(http.StatusInternalServerError, kube.Status{})
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\n", nil)
			if !run.read || run.atAnswer.reads+run.atAnswer.writes != 0 || !run.atAnswer.none() {
				t.Errorf("%s with no reader route: asked %t, and reached the cluster or the writer before its answer: %+v", r.name, run.read, run.atAnswer)
			}
			if i := strings.Index(run.errb, fmt.Sprintf(msgNoReaderRoute, writeName)); i < 0 || i > strings.Index(run.errb, "[y/N]") {
				t.Errorf("%s with no reader route did not say, before its question, that the cluster was not read", r.name)
			}
			if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentAnswered) {
				t.Errorf("%s with no reader route opened the installer's key with %v after its yes (it returned %s); want it opened, ConsentAnswered",
					r.name, kinds, m3b8dSaid(fx.dir, run.err))
			}
			if run.end.reads != 0 || slices.ContainsFunc(fx.s.Requests(), func(q kubetest.Request) bool { return q.As == "reader" }) {
				t.Errorf("%s with no reader route opened a reader", r.name)
			}
		})

		t.Run(r.name+", a reader not granted", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			if _, err := fx.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				m.Reader.GrantedAt = time.Time{}
				return nil
			}); err != nil {
				t.Fatal("the record could not be saved")
			}
			keys := m3b8dCountKeys(t)
			before := treeFiles(t, string(fx.dir))
			if r.name == "storage key rotate" {
				run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\n", nil)
				if !run.read || !run.atAnswer.none() || run.atAnswer.reads != 0 || !strings.Contains(run.errb, "The key pin was not read before this question") {
					t.Errorf("rotate with a reader not granted: asked %t, reached %+v when answered; want the pin said unread, asked, nothing opened", run.read, run.atAnswer)
				}
				if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentAnswered) {
					t.Errorf("rotate with a reader not granted opened the installer's key with %v after its yes; want it opened, ConsentAnswered", kinds)
				}
				rotated := false
				for p, b := range treeFiles(t, string(fx.dir)) {
					rotated = rotated || filepath.Base(p) == "keys.yaml" && before[p] != b
				}
				if !rotated {
					t.Errorf("rotate with a reader not granted did not rotate after its yes; it returned %s", m3b8dSaid(fx.dir, run.err))
				}
				return
			}
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\n", nil)
			want := fmt.Sprintf(msgAskNeedsReader, r.name, writeName, "not granted", "run 'farcast reader grant atlas'", ", or run it with --yes")
			if r.name == "run" {
				want = fmt.Sprintf(msgRunNeedsReaderAsk, writeName, "not granted", "run 'farcast reader grant atlas'", ", or run it with --yes")
			}
			if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindCredentialMissing {
				t.Errorf("%s with a reader not granted = %s;\nwant %q", r.name, m3b8dSaid(fx.dir, run.err), want)
			}
			if run.read || !run.end.none() || len(fx.s.Requests()) != 0 {
				t.Errorf("%s with a reader not granted asked %t, reached %+v, sent %d requests; want none", r.name, run.read, run.end, len(fx.s.Requests()))
			}
			sameFiles(t, r.name+" with a reader not granted", before, treeFiles(t, string(fx.dir)))
		})
	}

	for _, tc := range []struct{ name, shape string }{
		{"kernel deploy", "a missing namespace"},
		{"storage key pin", "behind the pin"},
	} {
		t.Run(tc.name+", "+tc.shape+", no reader route, a block after the yes", func(t *testing.T) {
			row := planCommandNamed(t, tc.name, tc.shape)
			fx := m3b8dInstance(t, row, m3b8dSummary)
			keys := m3b8dCountKeys(t)
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\n", nil)
			if !run.read || run.err == nil || !slices.Equal(keys.Kinds(), []devicekey.ConsentKind{devicekey.ConsentAnswered}) {
				t.Errorf("%s: asked %t, refused %s, the installer's key opened %v; want a refusal from the writer's reads after the yes",
					tc.name, run.read, m3b8dSaid(fx.dir, run.err), keys.Kinds())
			}
			m3b8dNothingWritten(t, tc.name+" blocked after the yes", fx)
		})
	}

	t.Run("storage deploy --grant-bucket, no reader route, no at the grant", func(t *testing.T) {
		row := planCommandNamed(t, "storage deploy", "--grant-bucket")
		fx := m3b8dInstance(t, row, m3b8dSummary)
		keys := m3b8dCountKeys(t)
		run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\nn\n", nil)
		if !run.read || strings.Count(run.errb, "[y/N]") < 2 {
			t.Errorf("storage deploy --grant-bucket asked %d questions; want the cost and the grant (it returned %s)", strings.Count(run.errb, "[y/N]"), m3b8dSaid(fx.dir, run.err))
		}
		if g := row.fakes.grants; g.sets != 0 {
			t.Errorf("storage deploy --grant-bucket, no at the grant, wrote the bucket's policy %d times", g.sets)
		}
		m3b8dNothingWritten(t, "storage deploy --grant-bucket, no at the grant,", fx)
	})
}

// ADR 0024 M3b.8 (R6): a writer leaf due for renewal is renewed only after
// the command's consent, and the reader's renewal never opens the writer's
// keys. On a store enrolled sixty days ago, both leaves due: kernel meter
// answered no leaves identity/writer/ byte for byte as it was; answered yes,
// only the writer's leaf and its key change there. With identity/writer/
// at mode 000, ps, a read command, and storage key pin --plan, a plan,
// renew the reader's leaf and succeed: the writer's keys were never opened.
func TestAWritersDueLeafIsRenewedOnlyAfterConsent(t *testing.T) {
	enrolled := time.Now().Add(-60 * 24 * time.Hour)
	instance := func(t *testing.T, row planCommand) (m3b8dFixture, *certificateFixture) {
		t.Helper()
		probe := &config.InstanceMetadata{}
		r5WriteRecord(probe)
		if row.edit != nil {
			row.edit(probe)
		}
		s, fed, dir, meta, f, log := certInstanceAt(t, writeName, testRoutes{Writer: config.RouteCertificate, Now: enrolled, Granted: true},
			probe.Kernel.Namespaces, kubetest.WithSettledWorkloads())
		if row.seed != nil {
			row.seed(s)
		}
		r5WriteRecord(meta)
		if row.edit != nil {
			row.edit(meta)
		}
		if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
			t.Fatal("the record could not be saved")
		}
		saveKeyring(t, dir, writeName, appsKeyring(t, "web"))
		return m3b8dFixture{s: s, dir: dir, fed: fed, cert: f, log: log}, f
	}
	leaf := func(role string) map[string]bool {
		return map[string]bool{filepath.Join(role, "leaf.key"): true, filepath.Join(role, "leaf.crt"): true}
	}
	changedOnly := func(t *testing.T, what string, before, after map[string]string, may map[string]bool) {
		t.Helper()
		for p, b := range before {
			if changed := after[p] != b; changed != may[p] {
				t.Errorf("%s: %s changed %v; want only %v changed", what, p, changed, slices.Sorted(maps.Keys(may)))
			}
		}
		for p := range after {
			if _, ok := before[p]; !ok {
				t.Errorf("%s left %s in the store", what, p)
			}
		}
	}
	writerOf := func(tree map[string]string) map[string]string {
		out := map[string]string{}
		for p, b := range tree {
			if p == "writer" || strings.HasPrefix(p, "writer"+string(filepath.Separator)) {
				out[p] = b
			}
		}
		return out
	}

	for _, answer := range []string{"n", "y"} {
		t.Run("kernel meter answered "+answer, func(t *testing.T) {
			row := planCommandNamed(t, "kernel meter", "add")
			fx, f := instance(t, row)
			keys := m3b8dCountKeys(t)
			before := writerOf(treeOf(t, f.Dir))
			var atAnswer map[string]string
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, answer+"\n", func() { atAnswer = writerOf(treeOf(t, f.Dir)) })
			if !run.read {
				t.Fatalf("kernel meter was not asked; it returned %s", m3b8dSaid(fx.dir, run.err))
			}
			changedOnly(t, "before the answer", before, atAnswer, nil)
			may := map[string]bool(nil)
			if answer == "y" {
				may = leaf("writer")
				if run.err != nil {
					t.Errorf("kernel meter answered yes = %s", m3b8dSaid(fx.dir, run.err))
				}
				writerOpenedWith(t, "kernel meter answered yes", fx.log, devicekey.ConsentAnswered)
			}
			after := writerOf(treeOf(t, f.Dir))
			changedOnly(t, "kernel meter answered "+answer, before, after, may)
			if answer == "y" && after[filepath.Join("writer", "leaf.crt")] == before[filepath.Join("writer", "leaf.crt")] {
				t.Error("the writer's due leaf was not renewed after the yes")
			}
		})
	}

	for _, tc := range []struct {
		name string
		run  func(t *testing.T, fx m3b8dFixture) error
	}{
		{"ps", func(t *testing.T, fx m3b8dFixture) error {
			if _, _, code := farcastIn(t, fx.dir, "-o", "json", "ps", writeName); code != 0 {
				return fmt.Errorf("exit %d", code)
			}
			return nil
		}},
		{"storage key pin --plan", func(t *testing.T, fx m3b8dFixture) error {
			row := planCommandNamed(t, "storage key pin", "a pin to write")
			return m3b8dScript(t, fx, m3b8dCountKeys(t), m3b8dCommand(t, row, "--plan"), row.args).err
		}},
	} {
		t.Run(tc.name+", the writer's keys at mode 000", func(t *testing.T) {
			fx, f := instance(t, planCommandNamed(t, "storage key pin", "a pin to write"))
			seedReadCommands(t, fx.s, fx.dir, m3b8dMeta(t, fx.dir))
			forgetRoleCredentials()
			before := treeOf(t, f.Dir)
			r5LockWriterKeys(t, f)
			if err := tc.run(t, fx); err != nil {
				t.Errorf("%s with the writer's keys at mode 000 failed: %s", tc.name, m3b8dSaid(fx.dir, err))
			}
			if err := os.Chmod(filepath.Join(f.Dir, "writer"), 0o700); err != nil {
				t.Fatal("identity/writer/ could not be made readable again")
			}
			after := treeOf(t, f.Dir)
			changedOnly(t, tc.name, before, after, leaf("reader"))
			if after[filepath.Join("reader", "leaf.crt")] == before[filepath.Join("reader", "leaf.crt")] {
				t.Errorf("%s did not renew the reader's due leaf", tc.name)
			}
			noWriterOpened(t, tc.name, fx.log)
		})
	}
}

// m3b8t2gWriterState is what writerReadyHere asks of the identity seam on
// the certificate route (ADR 0024 M3b.8, fix round 2, Q5): the store opened
// for the writer's state and the writer role's RoleState, each a stat that
// opens no key.
var m3b8t2gWriterState = []identityCall{
	{Op: "Open", Role: kube.Writer, Purpose: purposeState},
	{Op: "RoleState", Role: kube.Writer, Purpose: purposeState},
}

// m3b8t2gHow is one way a cluster-only command is run: in a terminal,
// answered yes to every question, or with no terminal, with flags.
type m3b8t2gHow struct {
	name     string
	terminal bool
	flags    []string
}

// m3b8t2gHows are the ways r, a command that calls the cluster alone, is
// run where its writer cannot be opened on this machine: in a terminal; with
// no terminal and no answer, reader grant included since fix round 3 (U3),
// whose refusal with no terminal is now the writer's own where this machine
// opens the writer and does not hold its key, as git-credential's is; and,
// for storage key rotate with its keyholder deployed, --yes, which until fix
// round 2 rotated without the pin it could not reach.
func m3b8t2gHows(r m3b8dRow) []m3b8t2gHow {
	hows := []m3b8t2gHow{{"in a terminal, answered yes", true, nil}, {"with no terminal", false, nil}}
	if r.name == "storage key rotate" {
		hows = append(hows, m3b8t2gHow{"--yes", false, []string{"--yes"}})
	}
	return hows
}

// m3b8t2gRun runs row's command, with h's flags, on fx as h says.
func m3b8t2gRun(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, row planCommand, h m3b8t2gHow) m3b8dRun {
	t.Helper()
	cmd := m3b8dCommand(t, row, h.flags...)
	if h.terminal {
		return m3b8dAsk(t, fx, keys, cmd, row.args, "y\ny\ny\n", nil)
	}
	return m3b8dScript(t, fx, keys, cmd, row.args)
}

// m3b8t2gUntouched fails t unless fx's run reached nothing past this
// machine's own files: no request to the cluster or the federation, and,
// where row has fakes, no reader, writer, keyholder or provider asked for.
func m3b8t2gUntouched(t *testing.T, what string, fx m3b8dFixture, row planCommand) {
	t.Helper()
	fed := 0
	if fx.fed != nil {
		fed = len(fx.fed.Requests())
	}
	if n := len(fx.s.Requests()); n+fed != 0 {
		t.Errorf("%s sent %d requests to the cluster and %d to the federation; want none", what, n, fed)
	}
	if f := row.fakes; f != nil && len(f.readers)+f.writers+f.keyholders+f.opened != 0 {
		t.Errorf("%s asked for its reader %d times, its writer %d times, the keyholder %d times and the provider %d times; want none",
			what, len(f.readers), f.writers, f.keyholders, f.opened)
	}
}

// ADR 0024 M3b.8 (fix round 2, Q5): no question is asked whose yes this
// machine could not carry out for want of the writer's key, told by a stat
// alone (writerReadyHere), before the question and before anything is
// opened. The seven commands that call the cluster alone, kernel meter,
// kernel confirm, reader grant, git-credential set and rm, storage key pin
// and storage key rotate with its keyholder deployed, each run in a
// terminal answered yes, with no terminal (reader grant too since fix
// round 3, U3), and rotate under --yes:
//   - on fallback 3 with no credentials.yaml on this machine, each is
//     refused credential_missing, exit 1 and not a usage error, in
//     installerKeyCredential's own words for the missing file
//     (msgInstallerKeyMissing), with no "; nothing was sent"; nothing is
//     asked, no reader is opened, nothing is sent, the writer's key is
//     never reached and credentials.yaml is never read, and no file changes
//     (rotate --yes rotates nothing);
//   - on the certificate route, on a machine whose store holds the reader's
//     keys and no writer's, each is refused credential_missing in the words
//     the writer's open gives (ErrNoRole, with deviceAddWriter's remedy):
//     the identity seam saw the writer's state stat'ed and nothing more (no
//     OpenForWrite, not the reader), and nothing is asked, sent to the
//     federation or the cluster, or changed;
//   - on the certificate route with the writer's keys held, each, answered
//     no, is asked, the writer's state stat'ed before its question, and
//     nothing of the writer opened.
func TestAWritersKeyThisMachineLacksIsRefusedBeforeTheQuestion(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return !r.google }) {
		for _, h := range m3b8t2gHows(r) {
			t.Run(r.name+", fallback 3 with no credentials.yaml, "+h.name, func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, m3b8dFallback)
				if err := os.Remove(installerKeyPath(fx.dir, writeName)); err != nil {
					t.Fatal("credentials.yaml could not be removed")
				}
				want := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
				keys := m3b8dCountKeys(t)
				reads := observeConfigReads(t)
				before := treeFiles(t, string(fx.dir))
				run := m3b8t2gRun(t, fx, keys, row, h)
				if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindCredentialMissing || run.read || run.end.asked {
					t.Errorf("%s = %s, its stdin read %t, asked %t; want %q, credential_missing, unasked",
						r.name, m3b8dSaid(fx.dir, run.err), run.read, run.end.asked, want)
				}
				if _, usage := errors.AsType[*usageError](run.err); usage || exitCodeOf(run.err) != 1 {
					t.Errorf("%s = %s, exit %d, a usage error %t; want exit 1, not a usage error", r.name, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), usage)
				}
				m3b8t2fNothingOpened(t, r.name, fx, row)
				if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, writeName, reads()) {
					t.Errorf("%s reached the installer's key %d times, or read credentials.yaml", r.name, len(keys.Kinds()))
				}
				if slices.ContainsFunc(reads(), func(p string) bool { return filepath.Base(p) == "reader.key" }) {
					t.Errorf("%s opened its reader, reading reader.key", r.name)
				}
				sameFiles(t, r.name, before, treeFiles(t, string(fx.dir)))
			})

			t.Run(r.name+", a certificate writer this machine holds no keys for, "+h.name, func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, m3b8dCertificate)
				if err := fx.cert.Store.RemoveRole(devicekey.Writer); err != nil {
					t.Fatal("the writer's role could not be removed from the store")
				}
				want := fmt.Sprintf(`instance %q's writer on the certificate route was not opened at the role's keys: this machine holds no keys for the role; `+deviceAddWriterAt,
					writeName, writeName)
				keys := m3b8dCountKeys(t)
				before := treeFiles(t, string(fx.dir))
				run := m3b8t2gRun(t, fx, keys, row, h)
				if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindCredentialMissing || run.read || run.end.asked {
					t.Errorf("%s = %s, its stdin read %t, asked %t; want %q, credential_missing, unasked",
						r.name, m3b8dSaid(fx.dir, run.err), run.read, run.end.asked, want)
				}
				if got := fx.log.Calls(); !slices.Equal(got, m3b8t2gWriterState) {
					t.Errorf("%s: the identity store saw %+v; want the writer's state stat'ed and nothing more, %+v", r.name, got, m3b8t2gWriterState)
				}
				m3b8t2gUntouched(t, r.name, fx, row)
				if len(keys.Kinds()) != 0 {
					t.Errorf("%s reached the installer's key %d times", r.name, len(keys.Kinds()))
				}
				sameFiles(t, r.name, before, treeFiles(t, string(fx.dir)))
			})
		}

		t.Run(r.name+", a certificate writer this machine holds keys for, answered no", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dCertificate)
			keys := m3b8dCountKeys(t)
			var atAnswer []identityCall
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "n\n", func() { atAnswer = fx.log.Calls() })
			if !run.read || !run.atAnswer.asked {
				t.Fatalf("%s was not asked; it returned %s", r.name, m3b8dSaid(fx.dir, run.err))
			}
			stated := false
			for i := 0; i+len(m3b8t2gWriterState) <= len(atAnswer); i++ {
				stated = stated || slices.Equal(atAnswer[i:i+len(m3b8t2gWriterState)], m3b8t2gWriterState)
			}
			if !stated {
				t.Errorf("%s: before its question the identity store saw %+v; want the writer's state stat'ed among it, %+v", r.name, atAnswer, m3b8t2gWriterState)
			}
			noWriterOpened(t, r.name+", answered no", fx.log)
			if slices.ContainsFunc(fx.log.Calls(), func(c identityCall) bool { return c.Op == "OpenForWrite" }) {
				t.Errorf("%s, answered no, opened the writer's keys", r.name)
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 2, Q4; fix round 3, U1): the installer key's
// refusals say nothing of what was sent, the writer's as the certificate
// writer's say nothing, and the Google calls' of the same file in the same
// text: the writer opens after its question, which the reader's reads may
// precede, and a plan's reader may have read the cluster before the Google
// calls load the key (build's, kernel deploy's and storage deploy's).
//   - The seven commands that call the cluster alone, on fallback 3, in a
//     terminal: credentials.yaml is there when the writer's key is stat'ed
//     before the question (writerReadyHere), and gone when the answer, yes,
//     is read. The writer, opened once after the yes with a terminal's
//     consent, is refused in the missing file's words, without "; nothing
//     was sent", credential_missing, and nothing is written to the
//     cluster; storage key pin's granted reader read the cluster before the
//     question (review 2's R2-4).
//   - The commands whose plans read Google (connect, redeploy, build, kernel
//     deploy and storage deploy), under --plan with no credentials.yaml: since
//     ADR 0024 M3b.11 their plans read Google as the reader, and need no
//     installer's key: each prints its plan, opening no writer and writing
//     nothing.
func TestTheWritersKeyRefusalSaysNothingOfWhatWasSent(t *testing.T) {
	fakeDeployDefaults(t)
	missing := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return !r.google }) {
		t.Run(r.name+", credentials.yaml gone at the yes", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			keys := m3b8dCountKeys(t)
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\n", func() {
				if err := os.Remove(installerKeyPath(fx.dir, writeName)); err != nil {
					t.Error("credentials.yaml could not be removed")
				}
			})
			if !run.read || !run.atAnswer.none() {
				t.Fatalf("%s was asked %t, and had reached its writer when answered: %+v; it returned %s", r.name, run.read, run.atAnswer, m3b8dSaid(fx.dir, run.err))
			}
			if run.err == nil || !strings.Contains(run.err.Error(), missing) || strings.Contains(run.err.Error(), "nothing was sent") ||
				kindOf(classified(run.err)) != kindCredentialMissing {
				t.Errorf("%s, credentials.yaml gone at the yes = %s; want the missing file's words, %q, without \"nothing was sent\", credential_missing",
					r.name, m3b8dSaid(fx.dir, run.err), missing)
			}
			if kinds := keys.Kinds(); !allOf(kinds, devicekey.ConsentAnswered) {
				t.Errorf("%s opened the installer's key with %v; want it opened after the yes, each with ConsentAnswered", r.name, kinds)
			}
			if r.name == "storage key pin" && run.atAnswer.reads == 0 {
				t.Errorf("storage key pin's reader read nothing before the question; the row proves less than it says")
			}
			m3b8dNothingWritten(t, r.name+", credentials.yaml gone at the yes,", fx)
		})
	}
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.google && r.name != "run" }) {
		t.Run(r.name+" --plan with no credentials.yaml", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			if err := os.Remove(installerKeyPath(fx.dir, writeName)); err != nil {
				t.Fatal("credentials.yaml could not be removed")
			}
			keys := m3b8dCountKeys(t)
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--plan"), row.args)
			if run.err != nil {
				t.Errorf("%s --plan with no credentials.yaml = %s; want its plan, read as the reader", r.name, m3b8dSaid(fx.dir, run.err))
			}
			if len(keys.Kinds()) != 0 {
				t.Errorf("%s --plan opened the writer", r.name)
			}
			m3b8dNothingWritten(t, r.name+" --plan", fx)
		})
	}
}

// ADR 0024 M3b.8 (fix round 2, Q6): git-credential set and rm with no
// terminal and no answer read the record to refuse a writer this machine
// could not open (TestWriterNeverOpensBeforeConsent and
// TestAWritersKeyThisMachineLacksIsRefusedBeforeTheQuestion); a record that
// does not load leaves step 4's usage error (A33-30), naming the terminal
// and the plan, exit 2, with nothing sent.
func TestGitCredentialWithNoTerminalAndNoRecordIsAUsageError(t *testing.T) {
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return strings.HasPrefix(r.name, "git-credential") }) {
		t.Run(r.name, func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			run := m3b8dScript(t, fx, m3b8dCountKeys(t), m3b8dCommand(t, row), []string{"nosuch"})
			var ue *usageError
			if !errors.As(run.err, &ue) || run.err.Error() != msgGitCredentialTerminal || exitCodeOf(run.err) != 2 {
				t.Errorf("%s with no terminal, for an instance with no record = %s (exit %d); want the usage error %q, exit 2",
					r.name, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), msgGitCredentialTerminal)
			}
			if n := len(fx.s.Requests()); n != 0 || !run.end.none() {
				t.Errorf("%s with no terminal, for an instance with no record, sent %d requests and reached %+v", r.name, n, run.end)
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 3, U3): reader grant with no terminal, where
// this machine opens the writer and holds its key, is refused as before in
// msgReaderGrantTerminal's words, a usage error, exit 2, once the writer's
// key has been stat'ed: never read or opened (on fallback 3 credentials.yaml
// is not read; on the certificate route the identity store saw the writer's
// state stat'ed and nothing more), no reader is opened and nothing is sent.
// Where it does not hold the key, the refusal is the writer's own
// (TestAWritersKeyThisMachineLacksIsRefusedBeforeTheQuestion).
func TestReaderGrantWithNoTerminalAndTheWritersKeyIsAUsageError(t *testing.T) {
	for _, route := range []m3b8dRoute{m3b8dFallback, m3b8dCertificate} {
		t.Run(string(route), func(t *testing.T) {
			row := planCommandNamed(t, "reader grant", "a recorded reader")
			fx := m3b8dInstance(t, row, route)
			keys := m3b8dCountKeys(t)
			reads := observeConfigReads(t)
			before := treeFiles(t, string(fx.dir))
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row), row.args)
			var ue *usageError
			if !errors.As(run.err, &ue) || run.err.Error() != msgReaderGrantTerminal || exitCodeOf(run.err) != 2 ||
				!strings.HasPrefix(run.err.Error(), "reader grant needs a terminal to confirm") {
				t.Errorf("reader grant with no terminal, the writer's key held = %s (exit %d); want the usage error %q, exit 2",
					m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), msgReaderGrantTerminal)
			}
			if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, writeName, reads()) {
				t.Errorf("reader grant with no terminal reached the installer's key %d times, or read credentials.yaml", len(keys.Kinds()))
			}
			if slices.ContainsFunc(reads(), func(p string) bool { return filepath.Base(p) == "reader.key" }) {
				t.Error("reader grant with no terminal opened its reader, reading reader.key")
			}
			if route == m3b8dCertificate {
				if got := fx.log.Calls(); !slices.Equal(got, m3b8t2gWriterState) {
					t.Errorf("reader grant with no terminal: the identity store saw %+v; want the writer's state stat'ed and nothing more, %+v", got, m3b8t2gWriterState)
				}
			}
			m3b8t2gUntouched(t, "reader grant with no terminal", fx, row)
			sameFiles(t, "reader grant with no terminal", before, treeFiles(t, string(fx.dir)))
		})
	}
}

// m3b8t2hDialling makes cmd, a connect, dial a healthy carrier, and returns
// the count of its dials.
func m3b8t2hDialling(t *testing.T, cmd Command) *int {
	t.Helper()
	c, ok := cmd.(*connectCommand)
	if !ok {
		t.Fatalf("%T is not connect", cmd)
	}
	dials, dial := new(int), connectedDial()
	c.dial = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
		*dials++
		return dial(ctx, endpoint, id)
	}
	return dials
}

// m3b8t2hDeployRuns are the runs of connect and redeploy that open the
// writer after their questions, each with and without --fatline-image,
// whose break-glass path deploys FatLine alone where the registry cannot be
// read: connect's first deploy and resume, and redeploy.
func m3b8t2hDeployRuns() []struct {
	name, shape string
	flags       []string
} {
	var runs []struct {
		name, shape string
		flags       []string
	}
	for _, c := range [][2]string{{"connect", "first deploy"}, {"connect", "resume"}, {"redeploy", "the carried images"}} {
		for _, flags := range [][]string{nil, {"--fatline-image", testNamedImage}} {
			runs = append(runs, struct {
				name, shape string
				flags       []string
			}{c[0], c[1], flags})
		}
	}
	return runs
}

// ADR 0024 M3b.8 (fix round 3, U2): in a terminal, connect's first deploy
// and resume and redeploy, each of which opens the writer after its
// questions, refuse a writer whose key this machine does not hold, by a
// stat (writerReadyHere), before the registry is read or ensured. On
// fallback 3 with no credentials.yaml, each, with and without
// --fatline-image, is refused credential_missing in the missing file's
// words (msgInstallerKeyMissing), exit 1: nothing is asked and stdin is
// never read; no "Warning:" or "Continuing:" line, the break-glass path's,
// comes before the refusal; the provider is never opened, no registry is
// ensured and no image looked up, pushed or built; credentials.yaml is
// never read, for Google or for the writer, whose key is never reached;
// nothing is sent and no file changes. connect --status and a reconnect on
// the same machine open no writer and are not refused: each dials the
// bound carrier once and returns, asking nothing and reaching no writer.
func TestConnectAndRedeployRefuseAWritersMissingKeyBeforeTheRegistry(t *testing.T) {
	fakeDeployDefaults(t)
	want := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
	for _, r := range m3b8t2hDeployRuns() {
		what := fmt.Sprintf("%s (%s)", r.name, r.shape)
		if len(r.flags) != 0 {
			what += " --fatline-image"
		}
		t.Run(what, func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			if err := os.Remove(installerKeyPath(fx.dir, writeName)); err != nil {
				t.Fatal("credentials.yaml could not be removed")
			}
			keys := m3b8dCountKeys(t)
			reads := observeConfigReads(t)
			before := treeFiles(t, string(fx.dir))
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row, r.flags...), row.args, "y\ny\ny\n", nil)
			if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindCredentialMissing || exitCodeOf(run.err) != 1 {
				t.Errorf("%s in a terminal with no credentials.yaml = %s (exit %d); want %q, credential_missing, exit 1",
					what, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), want)
			}
			if run.read || run.end.asked {
				t.Errorf("%s read its stdin (%t) or asked (%t) before refusing a writer it could not open", what, run.read, run.end.asked)
			}
			if strings.Contains(run.errb, "Warning:") || strings.Contains(run.errb, "Continuing:") {
				t.Errorf("%s printed a \"Warning:\" or \"Continuing:\" line before refusing a writer it could not open", what)
			}
			if f := row.fakes; f.opened+len(f.provider.ensured)+len(f.builder.resolved)+len(f.builder.embedded)+len(f.builder.built) != 0 {
				t.Errorf("%s opened the provider %d times, ensured %d registries, looked up %d images, pushed %d and built %d; want none",
					what, f.opened, len(f.provider.ensured), len(f.builder.resolved), len(f.builder.embedded), len(f.builder.built))
			}
			if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, writeName, reads()) {
				t.Errorf("%s reached the writer's key %d times, or read credentials.yaml for Google", what, len(keys.Kinds()))
			}
			if n := len(fx.s.Requests()); n != 0 {
				t.Errorf("%s sent %d requests to the cluster", what, n)
			}
			sameFiles(t, what, before, treeFiles(t, string(fx.dir)))
		})
	}
	for _, flags := range [][]string{nil, {"--status"}} {
		what := fmt.Sprintf("connect %q, a connected instance", flags)
		t.Run(what, func(t *testing.T) {
			row := planCommandNamed(t, "connect", "reconnect")
			fx := m3b8dInstance(t, row, m3b8dFallback)
			if err := os.Remove(installerKeyPath(fx.dir, writeName)); err != nil {
				t.Fatal("credentials.yaml could not be removed")
			}
			keys := m3b8dCountKeys(t)
			cmd := m3b8dCommand(t, row, flags...)
			dials := m3b8t2hDialling(t, cmd)
			run := m3b8dAsk(t, fx, keys, cmd, row.args, "y\n", nil)
			if run.err != nil || *dials != 1 {
				t.Errorf("%s in a terminal with no credentials.yaml = %s, dialled %d times; want no error and one dial",
					what, m3b8dSaid(fx.dir, run.err), *dials)
			}
			if run.read || run.end.asked || len(keys.Kinds()) != 0 || !run.end.none() {
				t.Errorf("%s read its stdin (%t), asked (%t), reached the writer's key %d times, or reached %+v; want none",
					what, run.read, run.end.asked, len(keys.Kinds()), run.end)
			}
		})
	}
}
