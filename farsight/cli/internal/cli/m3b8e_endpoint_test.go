package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// ADR 0024 M3b.8, fix round 4, fixer T2 (V3, V4): before a command's
// question, writerReadyHere checks what the writer's open checks on this
// machine (openCluster's steps 1 to 3, clusterEndpoint: the recorded
// endpoint, the record, cluster-ca.crt and the endpoint's shape), in the
// writer's own words and kind; and the writer's refusals at those steps say
// nothing of what was sent, since the registry's ensure, a Google write, may
// precede them. Fix round 5, fixer T2 (K-R5-1, W4): writerReadyHere's order
// against two faults at once, and reader grant's with no terminal, which
// refuses clusterEndpoint's faults before a writer this machine does not
// open, as it does in a terminal.
//
// No failure message here quotes an error that may name a path: a command's
// error is quoted only through m3b8dSaid.

// m3b8t2hCA is writeName's cluster-ca.crt in dir, made unreadable (mode 000)
// by unread until the test ends, when its mode is put back; unread returns
// the system's error a read of it then gives (the *fs.PathError's Err, which
// names no path). A test run as root, whom no mode refuses, is skipped.
// unread may run in a command's question (m3b8dAsk's at), on the test's
// goroutine.
func m3b8t2hCA(t *testing.T, dir config.Dir) (unread func() error) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of any mode")
	}
	ca := filepath.Join(dir.InstancePath(writeName), "cluster-ca.crt")
	info, err := os.Stat(ca)
	if err != nil {
		t.Fatal("the fixture holds no cluster-ca.crt")
	}
	t.Cleanup(func() { _ = os.Chmod(ca, info.Mode().Perm()) })
	return func() error {
		if err := os.Chmod(ca, 0); err != nil {
			t.Error("cluster-ca.crt's mode could not be changed")
			return nil
		}
		_, err := os.ReadFile(ca)
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			t.Error("cluster-ca.crt at mode 000 was read, or failed without a path error")
			return nil
		}
		return pe.Err
	}
}

// m3b8t2hCAUnreadable is m3b8t2hCA's cluster-ca.crt made unreadable now:
// the system's error a read of it gives.
func m3b8t2hCAUnreadable(t *testing.T, dir config.Dir) (sysErr error) {
	t.Helper()
	return m3b8t2hCA(t, dir)()
}

// m3b8t2hCARefused is the writer's refusal of writeName's cluster-ca.crt
// that exists and cannot be read, with the system's error sysErr: named
// relative to the instance, with no path and nothing of what was sent.
func m3b8t2hCARefused(sysErr error) string {
	return fmt.Sprintf(`instance %q's cluster-ca.crt exists and cannot be read (%v)`, writeName, sysErr)
}

// m3b8t2hOffRange is an endpoint kube.ParseEndpoint refuses, an IP literal
// outside the loopback ranges, and m3b8t2hOffRangeRefused the writer's
// refusal of it: kube's text with its "; nothing was sent" trimmed.
const (
	m3b8t2hOffRange        = "10.0.0.5:443"
	m3b8t2hOffRangeRefused = `the instance records the endpoint "10.0.0.5:443", an IP literal outside 127.0.0.0/8 and ::1`
)

// m3b8t2hEndpointRefusedBefore fails t unless run was refused with want,
// whole, kind endpoint_refused, exit 1 and not a usage error, saying
// nothing of what was sent; reached none of the writer's key (the
// installer's key never opened as the writer, credentials.yaml never read,
// for the writer or for Google); and, where row has fakes, asked for no
// reader, writer, keyholder or provider, so nothing was sent to Google. No
// cluster client can be built in these runs (the endpoint or cluster-ca.crt
// is what is refused), so the cluster's requests are not counted: none
// could be sent.
func m3b8t2hEndpointRefusedBefore(t *testing.T, what string, fx m3b8dFixture, row planCommand, keys *m3b8dKeys, reads []string, run m3b8dRun, want string) {
	t.Helper()
	if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindEndpointRefused || !errors.Is(run.err, kube.ErrEndpointRefused) {
		t.Errorf("%s = %s; want %q, endpoint_refused", what, m3b8dSaid(fx.dir, run.err), want)
	}
	if _, usage := errors.AsType[*usageError](run.err); usage || exitCodeOf(run.err) != 1 {
		t.Errorf("%s: exit %d, a usage error %t; want exit 1, not a usage error", what, exitCodeOf(run.err), usage)
	}
	if run.err != nil && strings.Contains(run.err.Error(), "nothing was sent") {
		t.Errorf("%s: the writer's refusal says nothing was sent", what)
	}
	if n := len(keys.Kinds()); n != 0 || readsCredentials(fx.dir, writeName, reads) {
		t.Errorf("%s reached the installer's key %d times, or read credentials.yaml", what, n)
	}
	if f := row.fakes; f != nil && len(f.readers)+f.writers+f.keyholders+f.opened != 0 {
		t.Errorf("%s asked for its reader %d times, its writer %d times, the keyholder %d times and the provider %d times; want none",
			what, len(f.readers), f.writers, f.keyholders, f.opened)
	}
}

// m3b8t2hBefore is one command's run in a terminal that fix round 4 (V3)
// refuses before its question, on route, with cluster-ca.crt unreadable or,
// where endpoint is set, with that endpoint recorded; and, where also is
// set, a second fault, one writerReadyHere's later steps refuse (fix round
// 5, K-R5-1), named by fault.
type m3b8t2hBefore struct {
	name, shape string
	route       m3b8dRoute
	endpoint    string
	fault       string
	also        func(t *testing.T, dir config.Dir)
}

// m3b8t2iNoKey removes writeName's credentials.yaml, the installer's key:
// with the writer on the Google-made-key route, a fault writerReadyHere's
// last step, the key's stat, refuses (msgInstallerKeyMissing).
func m3b8t2iNoKey(t *testing.T, dir config.Dir) {
	t.Helper()
	m3b8t1gNoInstallerKey(t, dir, writeName)
}

// m3b8t2iWriterNone puts writeName's writer on the route none, keeping its
// reader: a fault writerReadyHere's second step, the writer's route,
// refuses (msgNoWriterRecorded).
func m3b8t2iWriterNone(t *testing.T, dir config.Dir) {
	t.Helper()
	m3b8bWriterOn(t, dir, writeName, config.RouteNone)
}

// ADR 0024 M3b.8 (fix round 4, V3): in a terminal answered yes, a writer
// whose endpoint the writer's open would refuse on this machine is refused
// before the question, by writerReadyHere, in the writer's own words: on
// every interactive path that opens no cluster client before its question,
// where until fix round 4 the refusal came only after the yes. Each of
// kernel meter, kernel confirm and git-credential set, connect's first
// deploy and redeploy on fallback 3, kernel deploy on the summary path
// (reader route none) and storage key pin on the summary path, with
// cluster-ca.crt at mode 000, and kernel meter with an endpoint
// kube.ParseEndpoint refuses, is refused endpoint_refused, exit 1, in the
// writer's text (no "; nothing was sent", and, for cluster-ca.crt, no path:
// V4, V6). No question is printed and stdin is never read; the installer's
// key is never opened and credentials.yaml never read; no reader, writer or
// keyholder is asked for, where the command has those seams; and the
// provider is never opened, so nothing is sent to Google: no registry is
// ensured or read before connect's and redeploy's refusal, and no image
// looked up, pushed or built.
//
// Since fix round 5 (K-R5-1) two rows pin writerReadyHere's order, the
// writer's open's own (the endpoint, the record and cluster-ca.crt, then the
// writer's route, then its key), with two faults at once on kernel meter:
// cluster-ca.crt unreadable with credentials.yaml removed is the CA's
// refusal, not the missing key's; and an endpoint the rule refuses with the
// writer's route at none is the endpoint's refusal, not the route's.
func TestAWritersEndpointIsRefusedBeforeTheQuestion(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range []m3b8t2hBefore{
		{"kernel meter", "add", m3b8dFallback, "", "", nil},
		{"kernel confirm", "a window", m3b8dFallback, "", "", nil},
		{"git-credential set", "a new credential", m3b8dFallback, "", "", nil},
		{"connect", "first deploy", m3b8dFallback, "", "", nil},
		{"redeploy", "the carried images", m3b8dFallback, "", "", nil},
		{"kernel deploy", "the carried image", m3b8dSummary, "", "", nil},
		{"storage key pin", "a pin to write", m3b8dSummary, "", "", nil},
		{"kernel meter", "add", m3b8dFallback, m3b8t2hOffRange, "", nil},
		{"kernel meter", "add", m3b8dFallback, "", "credentials.yaml removed", m3b8t2iNoKey},
		{"kernel meter", "add", m3b8dFallback, m3b8t2hOffRange, "the writer's route none", m3b8t2iWriterNone},
	} {
		what := fmt.Sprintf("%s on %s, cluster-ca.crt unreadable, in a terminal", r.name, r.route)
		if r.endpoint != "" {
			what = fmt.Sprintf("%s on %s, an endpoint the rule refuses, in a terminal", r.name, r.route)
		}
		if r.fault != "" {
			what = strings.TrimSuffix(what, ", in a terminal") + ", " + r.fault + ", in a terminal"
		}
		t.Run(what, func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, r.route)
			if r.endpoint != "" {
				if _, err := fx.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
					m.Endpoint = r.endpoint
					return nil
				}); err != nil {
					stepFailed(t, "dir.UpdateInstanceMetadata", err)
				}
			}
			if r.also != nil {
				r.also(t, fx.dir)
			}
			want := m3b8t2hOffRangeRefused
			if r.endpoint == "" {
				sysErr := m3b8t2hCAUnreadable(t, fx.dir)
				want = m3b8t2hCARefused(sysErr)
			}
			keys := m3b8dCountKeys(t)
			reads := observeConfigReads(t)
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\ny\n", nil)
			if run.read || run.end.asked {
				t.Errorf("%s read its stdin (%t) or printed a question (%t) before refusing a writer it could not open", what, run.read, run.end.asked)
			}
			m3b8t2hEndpointRefusedBefore(t, what, fx, row, keys, reads(), run, want)
			if f := row.fakes; f != nil && len(f.provider.ensured)+len(f.builder.resolved)+len(f.builder.embedded)+len(f.builder.built) != 0 {
				t.Errorf("%s ensured %d registries, looked up %d images, pushed %d and built %d; want none",
					what, len(f.provider.ensured), len(f.builder.resolved), len(f.builder.embedded), len(f.builder.built))
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 4, V3): with no terminal and no answer, a
// writer whose cluster-ca.crt this machine cannot read is refused by
// writerReadyHere before the no-terminal usage refusals that follow it,
// endpoint_refused, exit 1, never a usage error, in the writer's text (no
// "; nothing was sent", no path): git-credential set's and rm's, redeploy's
// (since V2) and reader grant's. reader grant's runs on a record of a Google
// endpoint and the reader Google derives for it: with cluster-ca.crt
// unreadable its plan holds the recorded reader to Google's rule
// (recordedMode), and the loopback fixture's reader would be its plan's
// block, before step 4. Nothing of the writer's key is read and nothing is
// asked of the provider, so nothing is sent to Google.
func TestWithNoTerminalAnUnreadableClusterCAIsTheWritersRefusal(t *testing.T) {
	fakeDeployDefaults(t)
	google := func(m *config.InstanceMetadata) {
		m.Endpoint = "uid.us-central1.gke.goog"
		m.Reader.Email = readerEmail(writeName, m.Project)
	}
	for _, r := range []struct {
		name, shape string
		edit        func(m *config.InstanceMetadata)
	}{
		{"git-credential set", "a new credential", nil},
		{"git-credential rm", "a credential farcast wrote", nil},
		{"redeploy", "the carried images", nil},
		{"reader grant", "a recorded reader", google},
	} {
		what := r.name + " on fallback 3 with no terminal, cluster-ca.crt unreadable"
		t.Run(what, func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			if r.edit != nil {
				if _, err := fx.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
					r.edit(m)
					return nil
				}); err != nil {
					stepFailed(t, "dir.UpdateInstanceMetadata", err)
				}
			}
			sysErr := m3b8t2hCAUnreadable(t, fx.dir)
			keys := m3b8dCountKeys(t)
			reads := observeConfigReads(t)
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row), row.args)
			m3b8t2hEndpointRefusedBefore(t, what, fx, row, keys, reads(), run, m3b8t2hCARefused(sysErr))
		})
	}
}

// m3b8t2iGoogleReader records, for writeName in dir, a Google endpoint and
// the reader Google derives for it, as install records them: with
// cluster-ca.crt unreadable, reader grant's plan then holds the recorded
// reader to Google's rule and passes, as the reader grant row of the test
// of an unreadable cluster-ca.crt with no terminal says, so the run reaches
// its consent.
func m3b8t2iGoogleReader(t *testing.T, dir config.Dir) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
		m.Endpoint = "uid.us-central1.gke.goog"
		m.Reader.Email = readerEmail(writeName, m.Project)
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// ADR 0024 M3b.8 (fix round 5, W4): reader grant refuses, with no terminal,
// what writerReadyHere's first step refuses (clusterEndpoint: the recorded
// endpoint, the record and cluster-ca.crt as the writer's open checks them)
// before it refuses a writer this machine does not open
// (msgReaderGrantNoWriter), in the order a terminal's run refuses them; so
// one state gives one kind with a terminal and without, as kernel meter
// and git-credential give it. On fallback 3, with the writer's route at
// none and at uploaded_key:
//   - cluster-ca.crt at mode 000: reader grant with no terminal and in a
//     terminal is each refused endpoint_refused, exit 1, never a usage
//     error, in the writer's text for cluster-ca.crt (no "; nothing was
//     sent", no path), the same text in both;
//   - cluster-ca.crt readable (the fixture's loopback endpoint): with no
//     terminal it keeps msgReaderGrantNoWriter, word for word, and in a
//     terminal it is the writer's route's refusal; each credential_missing,
//     exit 1, never a usage error.
//
// In each, nothing is asked and stdin is never read; the installer's key is
// never reached and credentials.yaml never read; and the cluster sees no
// request, so the verifying reader read nothing.
func TestReaderGrantRefusesTheWritersClusterCAFirstWithATerminalAndWithout(t *testing.T) {
	fakeDeployDefaults(t)
	row := planCommandNamed(t, "reader grant", "a recorded reader")
	// run is reader grant on fallback 3 with the writer on route, in a
	// terminal answered yes or with none; ca, when set, prepares
	// cluster-ca.crt and the record and returns the refusal it expects.
	run := func(t *testing.T, what string, route config.Route, term bool, ca func(fx m3b8dFixture) string) (m3b8dFixture, *m3b8dKeys, []string, m3b8dRun, string) {
		t.Helper()
		fx := m3b8dInstance(t, row, m3b8dFallback)
		m3b8bWriterOn(t, fx.dir, writeName, route)
		want := ""
		if ca != nil {
			want = ca(fx)
		}
		keys := m3b8dCountKeys(t)
		reads := observeConfigReads(t)
		var r m3b8dRun
		if term {
			r = m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\n", nil)
		} else {
			r = m3b8dScript(t, fx, keys, m3b8dCommand(t, row), row.args)
		}
		if r.read || r.end.asked {
			t.Errorf("%s read its stdin (%t) or printed a question (%t)", what, r.read, r.end.asked)
		}
		if n := len(fx.s.Requests()); n != 0 {
			t.Errorf("%s sent the cluster %d requests; want none", what, n)
		}
		return fx, keys, reads(), r, want
	}
	mode := func(term bool) string {
		if term {
			return "in a terminal"
		}
		return "with no terminal"
	}
	for _, route := range []config.Route{config.RouteNone, config.RouteUploadedKey} {
		t.Run("the writer on "+string(route)+", cluster-ca.crt unreadable", func(t *testing.T) {
			said := map[bool]string{}
			for _, term := range []bool{true, false} {
				what := fmt.Sprintf("reader grant on fallback 3, the writer on %s, cluster-ca.crt unreadable, %s", route, mode(term))
				t.Run(what, func(t *testing.T) {
					fx, keys, reads, r, want := run(t, what, route, term, func(fx m3b8dFixture) string {
						m3b8t2iGoogleReader(t, fx.dir)
						return m3b8t2hCARefused(m3b8t2hCAUnreadable(t, fx.dir))
					})
					m3b8t2hEndpointRefusedBefore(t, what, fx, row, keys, reads, r, want)
					if r.err != nil {
						said[term] = r.err.Error()
					}
				})
			}
			if said[true] != said[false] {
				t.Errorf("reader grant with the writer on %s and cluster-ca.crt unreadable is refused in one text in a terminal and another with none", route)
			}
		})

		for _, term := range []bool{false, true} {
			what := fmt.Sprintf("reader grant on fallback 3, the writer on %s, cluster-ca.crt readable, %s", route, mode(term))
			t.Run(what, func(t *testing.T) {
				fx, keys, reads, r, _ := run(t, what, route, term, nil)
				want := fmt.Sprintf("'farcast reader grant %s' verifies the reader", writeName) + writerStep(m3b8dMeta(t, fx.dir))
				if term {
					refused := writerRouteRefused(m3b8dMeta(t, fx.dir))
					if refused == nil {
						t.Fatalf("this machine opens the writer on %s; the row tests nothing", route)
					}
					want = refused.Error()
				}
				_, usage := errors.AsType[*usageError](r.err)
				if r.err == nil || r.err.Error() != want || !errors.Is(r.err, errCredentialMissing) || errors.Is(r.err, kube.ErrEndpointRefused) ||
					kindOf(classified(r.err)) != kindCredentialMissing || usage || exitCodeOf(r.err) != 1 {
					t.Errorf("%s = %s (exit %d, a usage error %t); want %q, credential_missing, exit 1", what, m3b8dSaid(fx.dir, r.err), exitCodeOf(r.err), usage, want)
				}
				if n := len(keys.Kinds()); n != 0 || readsCredentials(fx.dir, writeName, reads) {
					t.Errorf("%s reached the installer's key %d times, or read credentials.yaml", what, n)
				}
			})
		}
	}
}

// m3b8t2hNoRegistry records no registry for writeName in dir.
func m3b8t2hNoRegistry(t *testing.T, dir config.Dir) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
		m.Registry = nil
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// m3b8t2hWritersCARefusal fails t unless run was refused by the writer's
// open at cluster-ca.crt, after the writer's consent, in the writer's text:
// want, whole, so no "; nothing was sent" and no path; endpoint_refused,
// exit 1; and the writer's key never opened, its open refused before it
// (step 2 comes before step 4).
func m3b8t2hWritersCARefusal(t *testing.T, what string, fx m3b8dFixture, keys *m3b8dKeys, run m3b8dRun, want string) {
	t.Helper()
	if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindEndpointRefused || !errors.Is(run.err, kube.ErrEndpointRefused) || exitCodeOf(run.err) != 1 {
		t.Errorf("%s = %s (exit %d); want the writer's %q, endpoint_refused, exit 1", what, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), want)
	}
	if run.err != nil && strings.Contains(run.err.Error(), "nothing was sent") {
		t.Errorf("%s: the writer's refusal, after what the run sent, says nothing was sent", what)
	}
	if n := len(keys.Kinds()); n != 0 {
		t.Errorf("%s opened the installer's key as the writer %d times; want its open refused before the key", what, n)
	}
}

// ADR 0024 M3b.8 (fix round 4, V4): the writer's refusal of cluster-ca.crt,
// at its open's step 2, says nothing of what was sent, since Google requests
// made with the installer's key may precede it; on fallback 3:
//   - connect's first deploy and redeploy in a terminal, on a record that
//     names no registry: until ADR 0024 M3b.9 the registry was ensured
//     before the question (a Google write, recorded in the instance's
//     record); since then nothing is ensured or recorded before the answer,
//     the plan read with the installer's key alone (a registry to be
//     created), with cluster-ca.crt still readable, so writerReadyHere
//     passes; cluster-ca.crt is made unreadable when the question is
//     answered, yes; the writer, opened after the yes, refuses it in the
//     writer's text, with no "; nothing was sent" (R4-2's case), and the
//     registry is not ensured;
//   - connect --confirm of its plan's digest, on a record that names a
//     registry, cluster-ca.crt unreadable throughout: the provider is opened
//     and the registry read again (its lookups) before the comparison, and
//     the writer, opened after it, refuses in the same text;
//   - connect --yes on a record that names no registry, cluster-ca.crt
//     unreadable: --yes opens the writer at the start, before its plan (ADR
//     0023 M2.5), so the writer refuses in the same text before the
//     registry is ensured, and nothing is ensured.
//
// In each the installer's key is never opened as the writer.
func TestTheWritersEndpointRefusalAfterGoogleSaysNothingOfWhatWasSent(t *testing.T) {
	fakeDeployDefaults(t)
	for _, r := range []struct{ name, shape string }{{"connect", "first deploy"}, {"redeploy", "the carried images"}} {
		what := r.name + " in a terminal, no registry recorded, cluster-ca.crt unreadable at the yes"
		t.Run(what, func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fp := row.fakes.provider
			fx := m3b8dInstance(t, row, m3b8dFallback)
			m3b8t2hNoRegistry(t, fx.dir)
			unread := m3b8t2hCA(t, fx.dir)
			keys := m3b8dCountKeys(t)
			ensuredAtAnswer := -1
			var sysErr error
			run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\ny\n", func() {
				ensuredAtAnswer = len(fp.ensured)
				sysErr = unread()
			})
			if !run.read || !run.atAnswer.asked || ensuredAtAnswer != 0 || len(fp.ensured) != 0 || registryPrefix(m3b8dMeta(t, fx.dir)) != "" {
				t.Fatalf("%s: asked %t, with %d registries ensured before the answer, recorded %t; want asked, nothing ensured or recorded; it returned %s",
					what, run.read && run.atAnswer.asked, ensuredAtAnswer, m3b8dMeta(t, fx.dir).Registry != nil, m3b8dSaid(fx.dir, run.err))
			}
			m3b8t2hWritersCARefusal(t, what, fx, keys, run, m3b8t2hCARefused(sysErr))
		})
	}

	t.Run("connect --confirm, the registry read, cluster-ca.crt unreadable", func(t *testing.T) {
		const what = "connect --confirm of its digest, cluster-ca.crt unreadable"
		row := planCommandNamed(t, "connect", "first deploy")
		f := row.fakes
		fx := m3b8dInstance(t, row, m3b8dFallback)
		sysErr := m3b8t2hCAUnreadable(t, fx.dir)
		keys := m3b8dCountKeys(t)
		planned := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--plan"), row.args)
		if planned.err != nil {
			t.Fatalf("connect --plan with cluster-ca.crt unreadable = %s", m3b8dSaid(fx.dir, planned.err))
		}
		digest := r5Digest(t, "connect --plan", []byte(planned.out))
		opened, resolved := f.opened, len(f.builder.resolved)
		run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--confirm", digest), row.args)
		if f.opened == opened || len(f.builder.resolved) == resolved {
			t.Errorf("%s opened the provider %d times and looked up %d images before its writer's refusal; want the registry read first",
				what, f.opened-opened, len(f.builder.resolved)-resolved)
		}
		m3b8t2hWritersCARefusal(t, what, fx, keys, run, m3b8t2hCARefused(sysErr))
	})

	t.Run("connect --yes, no registry, cluster-ca.crt unreadable", func(t *testing.T) {
		const what = "connect --yes on a record that names no registry, cluster-ca.crt unreadable"
		row := planCommandNamed(t, "connect", "first deploy")
		f := row.fakes
		fx := m3b8dInstance(t, row, m3b8dFallback)
		m3b8t2hNoRegistry(t, fx.dir)
		sysErr := m3b8t2hCAUnreadable(t, fx.dir)
		keys := m3b8dCountKeys(t)
		run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--yes"), row.args)
		m3b8t2hWritersCARefusal(t, what, fx, keys, run, m3b8t2hCARefused(sysErr))
		if n := len(f.provider.ensured); n != 0 || m3b8dMeta(t, fx.dir).Registry != nil {
			t.Errorf("%s ensured %d registries, or recorded one, before its writer, which --yes opens first", what, n)
		}
	})
}
