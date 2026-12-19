package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, decision 6 (N2, the operator's decision of 2026-12-05):
// toolchain asks a terminal question, or takes --yes, the writer's consent,
// before its registry ensure and its pushes, and with neither is refused;
// its report and its refusal of a tag need neither. After the yes it opens
// the writer's role source (sourceWriter) with the consent given: the
// installer's key on the Google-made-key route, the federated writer on the
// certificate route. And decision 11's toolchain rows, among them the blank
// and unparsable credentials.yaml refused after consent, which replace
// m3b2config_test.go's two tests of the package-level ensureRegistry.
//
// No failure message here quotes a path, an email, a key, a token or a
// drawn ID: what a command said is shown through printable.

// m3b9cImages are the two images a run mirrors: --builder kanikoRef and
// --fetcher gitRef, each digest-pinned, so settling resolves nothing.
var m3b9cImages = []string{"--builder", kanikoRef, "--fetcher", gitRef}

// m3b9cPushes is the question's naming of m3b9cImages' pushes into the
// registry whose prefix is prefix: each under system/, tagged with the
// start of its digest.
func m3b9cPushes(prefix string) string {
	return "the builder " + kanikoRef + " to " + prefix + "/system/kaniko:" + strings.Repeat("a", 12) +
		" and the fetcher " + gitRef + " to " + prefix + "/system/git:" + strings.Repeat("b", 12)
}

// m3b9cToolchainYes is msgToolchainYes, toolchain's refusal with no
// terminal and no --yes, word for word, written out here rather than taken
// from the constant, so a change of its words fails (ADR 0024 M3b.9 fix
// round 1, T-10).
const m3b9cToolchainYes = "'farcast toolchain' needs a terminal to confirm, or --yes"

// m3b9cRecord records "atlas" as googleRouteRecord does (its reader on the
// certificate route, granted, this machine's store enrolled), with its writer
// on writer's route and its registry recorded as fakeProvider's ensure
// answers it (derivedRegistry), so a converged registry is the recorded one;
// on the Google-made-key route its credentials.yaml holds a key of Google's
// shape (m3b9aInstallerKey), which the writer's role source resolves. It
// returns the directory and the record as loaded.
func m3b9cRecord(t *testing.T, writer config.Route) (config.Dir, *config.InstanceMetadata) {
	t.Helper()
	dir := googleRouteRecord(t, writer)
	return dir, m3b9cRegistered(t, dir, "atlas", writer == config.RouteGoogleMadeKey)
}

// m3b9cRegistered records name's registry in dir as fakeProvider's ensure
// answers it and, with key, writes a key of Google's shape into its
// credentials.yaml; it returns the record as loaded.
func m3b9cRegistered(t *testing.T, dir config.Dir, name string, key bool) *config.InstanceMetadata {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	recordRegistry(meta, derivedRegistry(registrySpec(meta)))
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	if key {
		m3b9aInstallerKey(t, dir)
	}
	return meta
}

// m3b9cPlanck is a planck provider registered for one test, reached through
// the real opener (defaultProviderOpener), so a role source is resolved as
// it is in production: its factory refuses a config that carries a key, no
// token source, or ambient credentials (S8d), and otherwise opens fp, or,
// with mint, fp behind m3b9cMinting.
type m3b9cPlanck struct {
	name string
	mu   sync.Mutex
	made int
}

func newM3b9cPlanck(t *testing.T, fp *fakeProvider, mint bool) *m3b9cPlanck {
	t.Helper()
	p := &m3b9cPlanck{name: fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))}
	planck.Register(p.name, func(cfg planck.Config) (planck.Provider, error) {
		p.mu.Lock()
		p.made++
		p.mu.Unlock()
		if len(cfg.Credentials) != 0 || cfg.Tokens == nil || cfg.Ambient {
			return nil, errors.New("test: planck was opened with something other than a role's token source")
		}
		if !mint {
			return fp, nil
		}
		return &m3b9cMinting{fakeProvider: fp, tokens: cfg.Tokens}, nil
	})
	return p
}

// opened is how many providers planck opened.
func (p *m3b9cPlanck) opened() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.made
}

// open is defaultProviderOpener with the record's provider read as p's, each
// open's role source logged in log.
func (p *m3b9cPlanck) open(log *m3b9aOpens) providerOpener {
	return log.wrap(func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		m := *meta
		m.Provider = p.name
		return defaultProviderOpener(&m, src)
	})
}

// m3b9cMinting is fakeProvider whose ensure and registry token each take a
// token from the source planck was opened with first, as the adapter's
// calls do, and whose registry token's password is that token.
type m3b9cMinting struct {
	*fakeProvider
	tokens planck.TokenSource
}

func (p *m3b9cMinting) EnsureRegistry(ctx context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	if _, _, err := p.tokens.Token(ctx); err != nil {
		return nil, err
	}
	return p.fakeProvider.EnsureRegistry(ctx, spec)
}

func (p *m3b9cMinting) RegistryToken(ctx context.Context) (planck.RegistryToken, error) {
	tok, exp, err := p.tokens.Token(ctx)
	if err != nil {
		return planck.RegistryToken{}, err
	}
	return planck.RegistryToken{Username: "oauth2accesstoken", Password: tok, Expiry: exp}, nil
}

// m3b9cMirror is fakeMirror recording, for each push, whether its password
// is a token the federation fake issued; the value is never kept.
type m3b9cMirror struct {
	*fakeMirror
	resolved int
	issued   []bool
}

func (m *m3b9cMirror) Resolve(ctx context.Context, ref, user, pass string) (string, error) {
	m.resolved++
	return m.fakeMirror.Resolve(ctx, ref, user, pass)
}

func (m *m3b9cMirror) Mirror(ctx context.Context, src, dst, user, pass string) (string, error) {
	m.issued = append(m.issued, strings.HasPrefix(pass, "kubetest-sa-"))
	return m.fakeMirror.Mirror(ctx, src, dst, user, pass)
}

// m3b9cKeyReads records each open of the writer on the Google-made-key route
// (installerKeyRead) for the rest of the test: the identity and the consent's
// kind it was opened with.
type m3b9cKeyReads struct {
	mu   sync.Mutex
	seen []m3b9aOpen
}

func countM3b9cKeyReads(t *testing.T) *m3b9cKeyReads {
	t.Helper()
	k := &m3b9cKeyReads{}
	prev := installerKeyRead
	installerKeyRead = func(r clusterRef) {
		k.mu.Lock()
		defer k.mu.Unlock()
		kind := sourceWriter
		if r.Identity != kube.Writer {
			kind = 0
		}
		k.seen = append(k.seen, m3b9aOpen{kind, r.Consent.Kind()})
	}
	t.Cleanup(func() { installerKeyRead = prev })
	return k
}

func (k *m3b9cKeyReads) got() []m3b9aOpen {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.seen)
}

// m3b9cToolchain is toolchain with flags, its builder m and its opener open.
func m3b9cToolchain(t *testing.T, m mirroringBuilder, open providerOpener, flags ...string) *toolchainCommand {
	t.Helper()
	c := withFlags(t, &toolchainCommand{}, flags...)
	c.newBuilder = func(func(string)) mirroringBuilder { return m }
	c.openProvider = open
	return c
}

// m3b9cWriterState is what the identity seam sees of writerKeyHere on the
// certificate route: the store opened for the state and the writer role's
// state asked, nothing opened for a write.
var m3b9cWriterState = []identityCall{
	{Op: "Open", Role: kube.Writer, Purpose: purposeState},
	{Op: "RoleState", Role: kube.Writer, Purpose: purposeState},
}

// With no terminal and no --yes, toolchain --builder --fetcher is refused,
// a usage error, exit 2, in msgToolchainYes's words, word for word
// (m3b9cToolchainYes), which name no plan,
// through the router as a script runs it, in either output mode and on
// either writer route that mirrors: after settling (which resolves nothing
// for a digest) and before the writer's key is looked at, so nothing is
// opened, the identity store not even for the writer's state,
// credentials.yaml is never read, nothing is printed on stdout and nothing
// changes.
func TestM3b9cToolchainNeedsATerminalOrYes(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(string(route)+" "+m3b8cModeName(mode), func(t *testing.T) {
				dir, _ := m3b9cRecord(t, route)
				log := useCertificateSeams(t, kubetest.NewFederation(t))
				keys := countM3b9cKeyReads(t)
				reads := observeConfigReads(t)
				before := treeOf(t, dir.Path())
				args := append([]string{"toolchain", "atlas"}, m3b9cImages...)
				if mode == output.ModeJSON {
					args = append([]string{"-o", "json"}, args...)
				}
				out, errOut, code := farcastIn(t, dir, args...)
				if code != 2 || out != "" || !strings.Contains(errOut, m3b9cToolchainYes) {
					t.Errorf("exit %d, stdout of %d bytes, stderr %q; want exit 2 and %q", code, len(out), printable(errOut), m3b9cToolchainYes)
				}
				if strings.Contains(errOut, consentSuffix) {
					t.Error("the refusal names a plan, which toolchain does not have")
				}
				if calls := log.Calls(); len(calls) != 0 {
					t.Errorf("the identity store saw %+v; want nothing, not even the writer's state", calls)
				}
				if got := keys.got(); len(got) != 0 || slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
					t.Errorf("the writer's key was opened %d times, or credentials.yaml read", len(got))
				}
				sameTree(t, "toolchain with neither", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// The report and the refusal of a tag need neither a terminal nor --yes
// (ADR 0024 M3b.9, N2): with no flags toolchain prints what is recorded, and
// with a tag it resolves the tag anonymously, once, and refuses it with the
// digest it resolves to, a usage error, exit 2, so a script's two steps,
// tag to digest and then the mirror under --yes, keep working. Neither
// opens a provider, the identity store or the writer's key, mirrors
// anything or changes anything.
func TestM3b9cToolchainReportsAndRefusesATagWithNeither(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		t.Run(string(route), func(t *testing.T) {
			dir, _ := m3b9cRecord(t, route)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			keys := countM3b9cKeyReads(t)
			opens := &m3b9aOpens{}
			open := opens.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil })
			before := treeOf(t, dir.Path())

			env, out := testEnv(dir, output.ModeJSON)
			if err := m3b9cToolchain(t, &m3b9cMirror{fakeMirror: &fakeMirror{}}, open).Run(t.Context(), env, []string{"atlas"}); err != nil ||
				!strings.Contains(out.String(), `"instance":"atlas"`) {
				t.Errorf("the report with neither = %v, %q; want it printed", m3b9dSaid(err), printable(out.String()))
			}

			m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := m3b9cToolchain(t, m, open, "--builder", "cgr.dev/chainguard/kaniko:latest").Run(t.Context(), env, []string{"atlas"})
			switch {
			case err == nil:
				t.Fatal("a tag was mirrored")
			case !strings.Contains(err.Error(), "is a tag, not a digest") || !strings.Contains(err.Error(), "It resolves today to:") || exitCodeOf(err) != 2:
				t.Errorf("the tag with neither = %q (exit %d); want its digest named, exit 2", printable(err.Error()), exitCodeOf(err))
			}
			if m.resolved != 1 || len(m.mirrored) != 0 || out.Len()+errb.Len() != 0 {
				t.Errorf("the tag was resolved %d times, %d images mirrored, %d bytes printed; want once, none, none", m.resolved, len(m.mirrored), out.Len()+errb.Len())
			}
			if len(opens.got()) != 0 || len(log.Calls()) != 0 || len(keys.got()) != 0 {
				t.Errorf("the report or the tag opened %d providers, saw %d identity calls and %d opens of the writer's key; want none",
					len(opens.got()), len(log.Calls()), len(keys.got()))
			}
			sameTree(t, "the report and the tag", before, treeOf(t, dir.Path()))
		})
	}
}

// ADR 0024 M3b.9, decision 6, step 2: toolchain's report, with no
// --builder and no --fetcher, comes before steps 3 and 4, which refuse a
// record that names no registry and a writer on another route. On a record
// that names no registry, its writer on the Google-made-key route, on the
// certificate route, on none, its writer's entry left out, or its writer
// on the public-key or the uploaded-key route (otherWriterRoutes), and on
// one that names a registry, its writer on each of otherWriterRoutes, it
// returns no error and prints the report, which names the instance, having
// opened no provider, made no identity-store call, opened no writer's key,
// read no credentials.yaml, resolved and mirrored nothing, and changed
// nothing.
func TestM3b9cToolchainReportsOnEveryRecord(t *testing.T) {
	report := func(t *testing.T, dir config.Dir, what string) {
		t.Helper()
		log := useCertificateSeams(t, kubetest.NewFederation(t))
		keys := countM3b9cKeyReads(t)
		reads := observeConfigReads(t)
		opens := &m3b9aOpens{}
		open := opens.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil })
		m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
		before := treeOf(t, dir.Path())
		env, out := testEnv(dir, output.ModeJSON)
		err := m3b9cToolchain(t, m, open).Run(t.Context(), env, []string{"atlas"})
		if err != nil || !strings.Contains(out.String(), `"instance":"atlas"`) {
			t.Errorf("the report %s = %s, %q; want it printed, naming the instance", what, m3b9dSaid(err), printable(out.String()))
		}
		if len(opens.got()) != 0 || len(log.Calls()) != 0 || len(keys.got()) != 0 {
			t.Errorf("the report %s opened %d providers, saw %d identity calls and %d opens of the writer's key; want none",
				what, len(opens.got()), len(log.Calls()), len(keys.got()))
		}
		if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
			t.Errorf("the report %s read credentials.yaml", what)
		}
		if m.resolved+len(m.mirrored) != 0 {
			t.Errorf("the report %s resolved %d images and mirrored %d; want none", what, m.resolved, len(m.mirrored))
		}
		sameTree(t, "the report "+what, before, treeOf(t, dir.Path()))
	}
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		t.Run("no registry, the writer on "+string(route), func(t *testing.T) {
			dir, meta := m3b9cRecord(t, route)
			meta.Registry = nil
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				t.Fatal("the record could not be saved")
			}
			report(t, dir, "with no registry recorded, the writer on "+string(route))
		})
	}
	for _, w := range otherWriterRoutes() {
		t.Run("no registry, "+w.String(), func(t *testing.T) {
			dir := googleRouteRecord(t, w.route)
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal("the record could not be loaded")
			}
			meta.Registry = nil
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				t.Fatal("the record could not be saved")
			}
			report(t, dir, "with no registry recorded, "+w.String())
		})
		t.Run("a registry, "+w.String(), func(t *testing.T) {
			report(t, googleRouteRecord(t, w.route), "with a registry recorded, "+w.String())
		})
	}
}

// Answered no in a terminal, toolchain asks its question, which names each
// push and the ensure before them, word for word, prints "Aborted." and
// returns no error,
// having written nothing: before the question the writer's key is only
// stat'ed (on the certificate route the store opened for the writer's state
// and nothing more), and after the no nothing of the writer is opened, no
// provider, no federation request, no credentials.yaml read, nothing
// mirrored or recorded.
func TestM3b9cToolchainAnsweredNoWritesNothing(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		t.Run(string(route), func(t *testing.T) {
			dir, meta := m3b9cRecord(t, route)
			fake := kubetest.NewFederation(t)
			log := useCertificateSeams(t, fake)
			keys := countM3b9cKeyReads(t)
			reads := observeConfigReads(t)
			opens := &m3b9aOpens{}
			fp := &fakeProvider{}
			pk := newM3b9cPlanck(t, fp, false)
			m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
			before := treeOf(t, dir.Path())

			setInteractive(t, true)
			env, out, errb := testEnvBoth(dir, output.ModeHuman)
			asked := false
			env.In = m3b8cAnswering("n\n", func() { asked = true })
			err := m3b9cToolchain(t, m, pk.open(opens), m3b9cImages...).Run(t.Context(), env, []string{"atlas"})
			if err != nil {
				t.Fatalf("answered no: %s", printable(err.Error()))
			}
			// msgToolchainQuestion's words, written out (T-10).
			question := `Mirror into instance "atlas"'s image registry, as the instance's writer: ` + m3b9cPushes(meta.Registry.Prefix) +
				"? Before the first push its image repository and the pull grant on it are converged, each recreated if missing. [y/N]: "
			if !asked || !strings.Contains(errb.String(), question) || !strings.HasSuffix(errb.String(), "Aborted.\n") || out.Len() != 0 {
				t.Errorf("answered no, asked %t, stderr %q, %d bytes on stdout; want the question, then Aborted.", asked, printable(errb.String()), out.Len())
			}
			if len(opens.got()) != 0 || pk.opened() != 0 || len(fp.ensured) != 0 || len(m.mirrored) != 0 {
				t.Errorf("answered no, %d providers were opened, %d ensures made and %d images mirrored", len(opens.got()), len(fp.ensured), len(m.mirrored))
			}
			if len(keys.got()) != 0 || slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Error("answered no, the writer's key was opened or credentials.yaml read")
			}
			if route == config.RouteCertificate {
				if got := log.Calls(); !slices.Equal(got, m3b9cWriterState) {
					t.Errorf("answered no, the identity store saw %+v; want the writer's state alone, %+v", got, m3b9cWriterState)
				}
			} else if got := log.Calls(); len(got) != 0 {
				t.Errorf("answered no on the Google-made-key route, the identity store saw %+v", got)
			}
			if got := fake.Requests(); len(got) != 0 {
				t.Errorf("answered no, the federation saw %d requests", len(got))
			}
			sameTree(t, "toolchain answered no", before, treeOf(t, dir.Path()))
		})
	}
}

// On the Google-made-key route, under --yes and after a terminal's yes,
// toolchain opens one provider, through the real opener, as the writer's
// role source with the consent given (ConsentYes, ConsentAnswered), whose
// resolution opens the writer, the installer's key, once, with that
// consent, only after the question was answered; planck is handed a token
// source, never the key; the registry is ensured once, as the writer, and
// both images are pushed with the writer's registry credential and
// recorded under the recorded registry.
func TestM3b9cToolchainWritesAsTheWriterAfterConsent(t *testing.T) {
	for _, row := range []struct {
		name  string
		flags []string
		asked bool
		want  devicekey.ConsentKind
	}{
		{"--yes", []string{"--yes"}, false, devicekey.ConsentYes},
		{"a terminal's yes", nil, true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, meta := m3b9cRecord(t, config.RouteGoogleMadeKey)
			keys := countM3b9cKeyReads(t)
			opens := &m3b9aOpens{}
			fp := &fakeProvider{}
			pk := newM3b9cPlanck(t, fp, false)
			m := &m3b9cMirror{fakeMirror: &fakeMirror{}}

			mode := output.ModeJSON
			var atQuestion []m3b9aOpen
			asked := false
			if row.asked {
				setInteractive(t, true)
				mode = output.ModeHuman
			}
			env, _, errb := testEnvBoth(dir, mode)
			if row.asked {
				env.In = m3b8cAnswering("y\n", func() {
					asked = true
					atQuestion = append(opens.got(), keys.got()...)
				})
			}
			c := m3b9cToolchain(t, m, pk.open(opens), append(slices.Clone(m3b9cImages), row.flags...)...)
			if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
				t.Fatalf("%s: %s\n%s", row.name, printable(err.Error()), printable(errb.String()))
			}
			if asked != row.asked || len(atQuestion) != 0 {
				t.Errorf("%s: asked %t; before the answer %d providers or writers were opened", row.name, asked, len(atQuestion))
			}
			writer := m3b9aOpen{sourceWriter, row.want}
			if got := opens.got(); !slices.Equal(got, []m3b9aOpen{writer}) {
				t.Errorf("%s opened %v; want %v", row.name, got, []m3b9aOpen{writer})
			}
			if got := keys.got(); !slices.Equal(got, []m3b9aOpen{writer}) {
				t.Errorf("%s opened the writer's key as %v; want once, %v", row.name, got, writer)
			}
			if pk.opened() != 1 || len(fp.ensured) != 1 || !reflect.DeepEqual(fp.ensured[0], registrySpec(meta)) {
				t.Errorf("%s: planck opened %d providers and %d ensures were made; want one of each, of the instance's registry", row.name, pk.opened(), len(fp.ensured))
			}
			if len(m.mirrored) != 2 || m.user != "oauth2accesstoken" {
				t.Errorf("%s mirrored %d images, with the registry's user %v; want both, with the registry credential", row.name, len(m.mirrored), m.user == "oauth2accesstoken")
			}
			after, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal("the record could not be loaded")
			}
			prefix := meta.Registry.Prefix
			if after.Toolchain == nil || after.Toolchain.Builder != prefix+"/system/kaniko@sha256:"+strings.Repeat("a", 64) ||
				after.Toolchain.Fetcher != prefix+"/system/git@sha256:"+strings.Repeat("b", 64) || after.Registry.Prefix != prefix {
				t.Errorf("%s recorded %+v; want both images under the recorded registry", row.name, after.Toolchain)
			}
		})
	}
}

// On the certificate route toolchain runs as the federated writer after its
// consent (ADR 0024 M3b.9; shown here on a fixture's record, as it was
// before M3b.14's install wrote certificate-route records): until the
// question is answered nothing of the writer is opened and nothing is sent
// to the federation; after a terminal's yes, or under --yes, its keys are
// opened once, with that consent, its leaf exchanged once at the writer's
// audience, and the writer's account impersonated once, for Artifact
// Registry's scope alone (cloud-platform, N9); the registry is ensured
// once, and each push carries a token that impersonation issued. The reader
// is never exchanged, credentials.yaml never read and the installer's key
// never opened.
func TestM3b9cToolchainOnTheCertificateRouteIsTheFederatedWriter(t *testing.T) {
	for _, row := range []struct {
		name  string
		flags []string
		asked bool
		want  devicekey.ConsentKind
	}{
		{"--yes", []string{"--yes"}, false, devicekey.ConsentYes},
		{"a terminal's yes", nil, true, devicekey.ConsentAnswered},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, fake, dir, _, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
			meta := m3b9cRegistered(t, dir, "atlas", false)
			forgetRoleCredentials()
			keys := countM3b9cKeyReads(t)
			reads := observeConfigReads(t)
			opens := &m3b9aOpens{}
			fp := &fakeProvider{}
			pk := newM3b9cPlanck(t, fp, true)
			m := &m3b9cMirror{fakeMirror: &fakeMirror{}}

			mode := output.ModeJSON
			if row.asked {
				setInteractive(t, true)
				mode = output.ModeHuman
			}
			env, _, errb := testEnvBoth(dir, mode)
			var atQuestion struct {
				asked          bool
				writer         []identityCall
				sent, provider int
			}
			if row.asked {
				env.In = m3b8cAnswering("y\n", func() {
					atQuestion.asked = true
					atQuestion.writer = writerCalls(log)
					atQuestion.sent = len(fake.Requests())
					atQuestion.provider = len(opens.got())
				})
			}
			c := m3b9cToolchain(t, m, pk.open(opens), append(slices.Clone(m3b9cImages), row.flags...)...)
			if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
				t.Fatalf("%s: %s (kind %s)\n%s", row.name, printable(err.Error()), kindOf(classified(err)), printable(errb.String()))
			}
			if atQuestion.asked != row.asked || len(atQuestion.writer) != 0 || atQuestion.sent != 0 || atQuestion.provider != 0 {
				t.Errorf("%s: asked %t; before the answer the writer was opened %+v, %d federation requests sent and %d providers opened; want none",
					row.name, atQuestion.asked, atQuestion.writer, atQuestion.sent, atQuestion.provider)
			}
			if got, want := opens.got(), []m3b9aOpen{{sourceWriter, row.want}}; !slices.Equal(got, want) {
				t.Errorf("%s opened %v; want %v", row.name, got, want)
			}
			writerOpenedWith(t, row.name, log, row.want)
			var sts, iam int
			for _, r := range fake.Requests() {
				switch r.Server {
				case "sts":
					sts++
					if r.Form.Get("audience") != f.WriterAudience || len(r.PeerCertificates) != 1 || !slices.Equal(r.PeerCertificates[0], f.Writer.LeafDER()) {
						t.Errorf("%s: an exchange at STS was not the writer's leaf at the writer's audience", row.name)
					}
				case "iam":
					iam++
					path, err := url.PathUnescape(r.Path)
					if err != nil || !strings.Contains(path, "/serviceAccounts/"+f.WriterEmail+":generateAccessToken") || r.As != f.Writer.ID().Hex() {
						t.Errorf("%s: an impersonation was not of the writer's account with the writer's federated token", row.name)
					}
				default:
					t.Errorf("%s: a request reached the federation's %s server", row.name, r.Server)
				}
			}
			if sts != 1 || iam != 1 {
				t.Errorf("%s: %d exchanges and %d impersonations; want one of each", row.name, sts, iam)
			}
			tokens := fake.ServiceAccountTokens()
			if len(tokens) != 1 || tokens[0].Email != f.WriterEmail || !slices.Equal(tokens[0].Scopes, []string{kube.ScopeCloudPlatform}) {
				t.Errorf("%s: the federation issued %d service-account tokens; want one, the writer's, for cloud-platform alone", row.name, len(tokens))
			}
			if pk.opened() != 1 || len(fp.ensured) != 1 || !reflect.DeepEqual(fp.ensured[0], registrySpec(meta)) {
				t.Errorf("%s: planck opened %d providers and %d ensures were made; want one of each", row.name, pk.opened(), len(fp.ensured))
			}
			if len(m.mirrored) != 2 || !slices.Equal(m.issued, []bool{true, true}) || m.user != "oauth2accesstoken" {
				t.Errorf("%s mirrored %d images, their credentials issued by the writer's impersonation %v; want both, each so", row.name, len(m.mirrored), m.issued)
			}
			if len(keys.got()) != 0 || slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("%s reached the installer's key, or read credentials.yaml, on the certificate route", row.name)
			}
			after, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal("the record could not be loaded")
			}
			if after.Toolchain == nil || !strings.HasPrefix(after.Toolchain.Builder, meta.Registry.Prefix+"/system/kaniko@") ||
				!strings.HasPrefix(after.Toolchain.Fetcher, meta.Registry.Prefix+"/system/git@") {
				t.Errorf("%s recorded %+v; want both images under the recorded registry", row.name, after.Toolchain)
			}
		})
	}
}

// ADR 0024 M3b.9, decision 6, step 7: toolchain stats the writer's key
// alone (writerKeyHere), never writerReadyHere's cluster steps, which it
// never uses. On a record with no cluster endpoint, one whose endpoint does
// not parse, or one whose cluster-ca.crt exists and cannot be read, its
// writer on the Google-made-key route or on the certificate route, under
// --yes and after a terminal's yes, toolchain returns no error, ensures the
// registry once and mirrors both images.
func TestM3b9cToolchainNeedsNoClusterEndpointOrCA(t *testing.T) {
	breaks := []struct {
		name  string
		apply func(t *testing.T, dir config.Dir)
	}{
		{"no cluster endpoint", func(t *testing.T, dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error { m.Endpoint = ""; return nil }); err != nil {
				t.Fatal("the record could not be updated")
			}
		}},
		{"an endpoint that does not parse", func(t *testing.T, dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error { m.Endpoint = "not an endpoint/"; return nil }); err != nil {
				t.Fatal("the record could not be updated")
			}
		}},
		{"an unreadable cluster-ca.crt", func(t *testing.T, dir config.Dir) {
			if err := dir.SaveClusterCA("atlas", []byte("not a certificate")); err != nil {
				t.Fatal("cluster-ca.crt could not be written")
			}
			p := filepath.Join(dir.InstancePath("atlas"), "cluster-ca.crt")
			if err := os.Chmod(p, 0o000); err != nil {
				t.Fatal("cluster-ca.crt could not be made unreadable")
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
		}},
	}
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, br := range breaks {
			for _, how := range []struct {
				name  string
				asked bool
			}{{"--yes", false}, {"a terminal's yes", true}} {
				t.Run(string(route)+", "+br.name+", "+how.name, func(t *testing.T) {
					var dir config.Dir
					if route == config.RouteGoogleMadeKey {
						dir, _ = m3b9cRecord(t, route)
					} else {
						_, _, dir, _, _, _ = certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
						m3b9cRegistered(t, dir, "atlas", false)
						forgetRoleCredentials()
					}
					br.apply(t, dir)
					opens := &m3b9aOpens{}
					fp := &fakeProvider{}
					pk := newM3b9cPlanck(t, fp, route == config.RouteCertificate)
					m := &m3b9cMirror{fakeMirror: &fakeMirror{}}

					mode := output.ModeJSON
					flags := slices.Clone(m3b9cImages)
					if how.asked {
						setInteractive(t, true)
						mode = output.ModeHuman
					} else {
						flags = append(flags, "--yes")
					}
					env, _, _ := testEnvBoth(dir, mode)
					if how.asked {
						env.In = m3b8cAnswering("y\n", func() {})
					}
					c := m3b9cToolchain(t, m, pk.open(opens), flags...)
					if err := c.Run(t.Context(), env, []string{"atlas"}); err != nil {
						t.Fatalf("refused, kind %s, exit %d; want no error", kindOf(classified(err)), exitCodeOf(err))
					}
					if len(fp.ensured) != 1 || len(m.mirrored) != 2 {
						t.Errorf("%d ensures were made and %d images mirrored; want one, and both", len(fp.ensured), len(m.mirrored))
					}
				})
			}
		}
	}
}

// A writer whose key this machine does not hold is refused after the
// consent's mode is known and before the question, in the words its open
// would give (writerKeyHere, writerReadyHere's key step), credential_missing,
// exit 1, in a terminal and under --yes alike: on the Google-made-key route a
// missing credentials.yaml, told by a stat (msgInstallerKeyMissing); on the
// certificate route a store that holds no writer's keys, the writer's state
// alone asked. Nothing is asked, opened, sent or changed.
func TestM3b9cToolchainRefusesAMissingWriterKeyBeforeItAsks(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, asked := range []bool{true, false} {
			how := "--yes"
			if asked {
				how = "in a terminal"
			}
			t.Run(string(route)+", "+how, func(t *testing.T) {
				var dir config.Dir
				var fake *kubetest.Federation
				var log *identityLog
				want := fmt.Sprintf(msgInstallerKeyMissing, "atlas", "atlas")
				if route == config.RouteGoogleMadeKey {
					dir, _ = m3b9cRecord(t, route)
					fake = kubetest.NewFederation(t)
					log = useCertificateSeams(t, fake)
					if err := os.Remove(installerKeyPath(dir, "atlas")); err != nil {
						t.Fatal("credentials.yaml could not be removed")
					}
				} else {
					var f *certificateFixture
					_, fake, dir, _, f, log = certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
					m3b9cRegistered(t, dir, "atlas", false)
					if err := f.Store.RemoveRole(devicekey.Writer); err != nil {
						t.Fatal("the writer's role could not be removed from the store")
					}
					want = fmt.Sprintf(`instance %q's writer on the certificate route was not opened at the role's keys: this machine holds no keys for the role; `+deviceAddWriterAt,
						"atlas", "atlas")
				}
				keys := countM3b9cKeyReads(t)
				opens := &m3b9aOpens{}
				pk := newM3b9cPlanck(t, &fakeProvider{}, false)
				m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
				before := treeOf(t, dir.Path())

				flags := slices.Clone(m3b9cImages)
				mode := output.ModeJSON
				read := false
				if asked {
					setInteractive(t, true)
					mode = output.ModeHuman
				} else {
					flags = append(flags, "--yes")
				}
				env, out, errb := testEnvBoth(dir, mode)
				env.In = m3b8cAnswering("y\n", func() { read = true })
				err := m3b9cToolchain(t, m, pk.open(opens), flags...).Run(t.Context(), env, []string{"atlas"})
				switch {
				case err == nil:
					t.Fatal("a writer this machine holds no key for was not refused")
				case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
					t.Errorf("refused (kind %s, exit %d)\n got %q\nwant %q", kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), printable(want))
				}
				if read || out.Len()+errb.Len() != 0 {
					t.Errorf("the question was read %t; %d bytes were printed", read, out.Len()+errb.Len())
				}
				wantCalls := []identityCall(nil)
				if route == config.RouteCertificate {
					wantCalls = m3b9cWriterState
				}
				if got := log.Calls(); !slices.Equal(got, wantCalls) {
					t.Errorf("the identity store saw %+v; want %+v", got, wantCalls)
				}
				if len(opens.got()) != 0 || pk.opened() != 0 || len(keys.got()) != 0 || len(m.mirrored) != 0 || len(fake.Requests()) != 0 {
					t.Errorf("a refused toolchain opened %d providers and the writer's key %d times, mirrored %d images and sent %d federation requests",
						len(opens.got()), len(keys.got()), len(m.mirrored), len(fake.Requests()))
				}
				sameTree(t, "a refused toolchain", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// A credentials.yaml that holds a blank key, one of white space, or one
// that does not parse is present, so the stat before the question passes
// it, and the writer's open after the consent refuses it (ADR 0024 M3b.9,
// replacing M3b.2's tests of the package-level ensureRegistry): through the
// real opener, under --yes and after a terminal's yes, credential_missing,
// in loadInstallerKey's words, which quote nothing of the file; planck is
// never opened, nothing is ensured or mirrored, nothing of the file is
// printed, and the instance's directory is as it was. The writer's key was
// reached once, with the consent given, so the refusal came after it.
func TestM3b9cToolchainRefusesAnUnusableInstallerKeyAfterConsent(t *testing.T) {
	const secret = "MIIEvSECRETSECRET"
	unparsable := "provider: gke\nservice_account_key: |\n  {\"private_key\": \"-----BEGIN PRIVATE KEY-----\\n" + secret + "\"}\n bad: [\n"
	for _, key := range []struct {
		name, body string
		want       func(err error) bool
	}{
		{"a blank key", "", nil},
		{"a key of white space", " \n\t", nil},
		{"a credentials.yaml that does not parse", unparsable, func(err error) bool {
			return strings.HasPrefix(err.Error(), `instance "atlas"'s credentials.yaml does not parse (a YAML syntax error at line 4`)
		}},
	} {
		for _, how := range []struct {
			name  string
			asked bool
			mode  output.Mode
			want  devicekey.ConsentKind
		}{
			{"--yes, human", false, output.ModeHuman, devicekey.ConsentYes},
			{"--yes, json", false, output.ModeJSON, devicekey.ConsentYes},
			{"a terminal's yes", true, output.ModeHuman, devicekey.ConsentAnswered},
		} {
			t.Run(key.name+", "+how.name, func(t *testing.T) {
				dir, _ := m3b9cRecord(t, config.RouteGoogleMadeKey)
				if key.body == unparsable {
					if err := os.WriteFile(installerKeyPath(dir, "atlas"), []byte(key.body), 0o600); err != nil {
						t.Fatal("credentials.yaml could not be written")
					}
				} else {
					installedBlank(t, dir, "atlas", key.body)
				}
				keys := countM3b9cKeyReads(t)
				opens := &m3b9aOpens{}
				fp := &fakeProvider{}
				pk := newM3b9cPlanck(t, fp, false)
				m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
				before := treeOf(t, dir.Path())

				flags := slices.Clone(m3b9cImages)
				if how.asked {
					setInteractive(t, true)
				} else {
					flags = append(flags, "--yes")
				}
				env, out, errb := testEnvBoth(dir, how.mode)
				asked := false
				env.In = m3b8cAnswering("y\n", func() { asked = true })
				err := m3b9cToolchain(t, m, pk.open(opens), flags...).Run(t.Context(), env, []string{"atlas"})
				ok := err != nil && err.Error() == fmt.Sprintf(msgInstallerKeyNone, "atlas")
				if key.want != nil {
					ok = err != nil && key.want(err)
				}
				switch {
				case err == nil:
					t.Fatal("an unusable installer key was not refused")
				case !ok || kindOf(classified(err)) != kindCredentialMissing:
					t.Errorf("refused (kind %s): %q; want loadInstallerKey's words, credential_missing", kindOf(classified(err)), printable(err.Error()))
				case strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "PRIVATE"):
					t.Error("the refusal quotes the installer's key")
				}
				if said := out.String() + errb.String(); strings.Contains(said, secret) || strings.Contains(said, "PRIVATE") {
					t.Error("toolchain printed the installer's key")
				}
				if asked != how.asked {
					t.Errorf("asked %t; want %t", asked, how.asked)
				}
				if got, want := keys.got(), []m3b9aOpen{{sourceWriter, how.want}}; !slices.Equal(got, want) {
					t.Errorf("the writer's key was reached as %v; want once, after the consent, %v", got, want)
				}
				if pk.opened() != 0 || len(fp.ensured) != 0 || len(m.mirrored) != 0 {
					t.Errorf("planck opened %d providers, %d ensures were made and %d images mirrored; want none", pk.opened(), len(fp.ensured), len(m.mirrored))
				}
				sameTree(t, "toolchain over an unusable key", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// An ensure that answers with another registry than the recorded one, which
// the question named, is refused before the first push (ADR 0024 M3b.9, in
// msgRegistryMoved's terms): the registry was ensured and recorded, nothing
// was mirrored and no toolchain recorded; after a terminal's yes,
// plan_changed, asking for the command again; under --yes, the message
// alone, as a deploy's changedAfterPlan refuses it. Both texts,
// msgToolchainRegistryMoved and msgToolchainAskAgain, are pinned word for
// word (T-10). The registry that moved is the one the ensure asked for, in
// the instance's location and under its name, under another project's
// prefix: one that is not (another name or location) is refused before it
// is recorded (ensureRegistryAs's check, m3b9e_texts_test.go).
func TestM3b9cToolchainRefusesAMovedRegistryBeforeTheFirstPush(t *testing.T) {
	for _, row := range []struct {
		name  string
		asked bool
		kind  string
		tail  string
	}{
		{"--yes", false, kindInternal, ""},
		{"a terminal's yes", true, kindPlanChanged, "; run the command again to be asked with the registry recorded now"},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, meta := m3b9cRecord(t, config.RouteGoogleMadeKey)
			moved := &planck.Registry{Ref: planck.RegistryRef{Name: "farcast-atlas", Location: "us-central1"}, Prefix: "us-central1-docker.pkg.dev/proj-moved/farcast-atlas"}
			fp := &fakeProvider{registry: moved}
			answersPullFor(fp, meta) // the record's node account's, so what moved is the prefix alone (ADR 0024 M3b.14)
			pk := newM3b9cPlanck(t, fp, false)
			m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
			flags := slices.Clone(m3b9cImages)
			mode := output.ModeJSON
			if row.asked {
				setInteractive(t, true)
				mode = output.ModeHuman
			} else {
				flags = append(flags, "--yes")
			}
			env, _, _ := testEnvBoth(dir, mode)
			env.In = strings.NewReader("y\n")
			err := m3b9cToolchain(t, m, pk.open(&m3b9aOpens{}), flags...).Run(t.Context(), env, []string{"atlas"})
			want := `instance "atlas"'s image registry is now ` + moved.Prefix + ", not the " + meta.Registry.Prefix +
				" its record named; the registry was ensured and recorded, and nothing was mirrored" + row.tail
			switch {
			case err == nil:
				t.Fatal("a moved registry was mirrored into")
			case err.Error() != want || kindOf(classified(err)) != row.kind:
				t.Errorf("refused (kind %s)\n got %q\nwant %q, %s", kindOf(classified(err)), printable(err.Error()), want, row.kind)
			}
			if len(fp.ensured) != 1 || len(m.mirrored) != 0 {
				t.Errorf("%d ensures were made and %d images mirrored; want one, and none", len(fp.ensured), len(m.mirrored))
			}
			after, lerr := dir.LoadInstanceMetadata("atlas")
			if lerr != nil {
				t.Fatal("the record could not be loaded")
			}
			if after.Registry.Prefix != moved.Prefix || (after.Toolchain != nil && (after.Toolchain.Builder != "" || after.Toolchain.Fetcher != "")) {
				t.Errorf("the record names the registry %q and the toolchain %+v; want the ensured one, and none", after.Registry.Prefix, after.Toolchain)
			}
		})
	}
}

// toolchain mirrors only into the registry the record names, and creates
// none (ADR 0024 M3b.9): a record that names no registry is refused, from
// the record alone (step 3), naming what creates it (registryRemedy):
// 'farcast connect' on an instance not yet connected; on a connected one,
// whose reconnect creates none, the deploys that do. A tag under --yes is
// refused so before it is settled: nothing is resolved. A digest-pinned
// image in a terminal with no --yes, which settles with nothing resolved and
// would be asked about, is refused so before the question: nothing is read
// from the terminal. In both, nothing is printed, no provider is opened,
// nothing is mirrored and nothing changes.
func TestM3b9cToolchainNamesWhatCreatesAMissingRegistry(t *testing.T) {
	for _, row := range []struct {
		name      string
		connected bool
		remedy    string
	}{
		{"not connected", false, "run 'farcast connect atlas' first"},
		{"connected", true, "run 'farcast redeploy atlas', 'farcast kernel deploy atlas' or 'farcast storage deploy atlas', which creates it after its consent"},
	} {
		for _, how := range []struct {
			name  string
			flags []string
		}{
			{"a tag under --yes", []string{"--builder", "cgr.dev/chainguard/kaniko:latest", "--yes"}},
			{"a digest in a terminal, no --yes", []string{"--builder", kanikoRef}},
		} {
			t.Run(row.name+", "+how.name, func(t *testing.T) {
				dir, meta := m3b9cRecord(t, config.RouteGoogleMadeKey)
				meta.Registry = nil
				if row.connected {
					meta.FatLineDeployed = true
					meta.Carrier = &config.Carrier{Type: "nlb", Endpoint: "192.0.2.10:8443", ServerName: "atlas"}
				}
				if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
					t.Fatal("the record could not be saved")
				}
				setInteractive(t, true)
				opens := &m3b9aOpens{}
				m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
				before := treeOf(t, dir.Path())
				env, out, errb := testEnvBoth(dir, output.ModeHuman)
				read := false
				env.In = m3b8cAnswering("y\n", func() { read = true })
				err := m3b9cToolchain(t, m, opens.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil }),
					how.flags...).Run(t.Context(), env, []string{"atlas"})
				want := `instance "atlas" has no image registry recorded; ` + row.remedy
				if err == nil || err.Error() != want {
					t.Errorf("refused\n got %v\nwant %q", m3b9dSaid(err), want)
				}
				if read || out.Len()+errb.Len() != 0 || m.resolved != 0 || len(opens.got()) != 0 || len(m.mirrored) != 0 {
					t.Errorf("before the refusal the question was read %t, %d bytes printed, %d tags resolved, %d providers opened and %d images mirrored",
						read, out.Len()+errb.Len(), m.resolved, len(opens.got()), len(m.mirrored))
				}
				sameTree(t, "toolchain with no registry", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// The writer's role source opens the files of the instance its record
// names, so toolchain refuses, before it settles anything, a record saved
// under the name given that names another instance (recordNamed), as a
// deploy does; its report, which reads the record alone, still answers.
func TestM3b9cToolchainRefusesARecordNamingAnotherInstance(t *testing.T) {
	dir, meta := m3b9cRecord(t, config.RouteGoogleMadeKey)
	meta.Name = "elsewhere"
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	opens := &m3b9aOpens{}
	keys := countM3b9cKeyReads(t)
	m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
	open := opens.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil })
	env, _ := testEnv(dir, output.ModeJSON)
	err := m3b9cToolchain(t, m, open, append(slices.Clone(m3b9cImages), "--yes")...).Run(t.Context(), env, []string{"atlas"})
	want := `instance "atlas"'s record names the instance "elsewhere"; farcast renders nothing from it`
	if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
		t.Errorf("a misnamed record = %v; want %q, credential_missing", m3b9dSaid(err), want)
	}
	if len(opens.got()) != 0 || len(keys.got()) != 0 || len(m.mirrored) != 0 {
		t.Errorf("a misnamed record opened %d providers and the writer's key %d times, and mirrored %d images", len(opens.got()), len(keys.got()), len(m.mirrored))
	}
	env, out := testEnv(dir, output.ModeJSON)
	if err := m3b9cToolchain(t, m, open).Run(t.Context(), env, []string{"atlas"}); err != nil || !strings.Contains(out.String(), `"instance":"atlas"`) {
		t.Errorf("the report of a misnamed record = %v; want it printed", m3b9dSaid(err))
	}
}

// ADR 0024 M3b.9, decision 6: where step 3 (the record naming the
// instance given, and naming a registry) and step 4 (the writer's route)
// would both refuse, toolchain refuses in step 3's words. On a record whose
// writer is on none, whose writer's entry is left out, or whose writer is
// on the public-key or the uploaded-key route (otherWriterRoutes), which
// step 4 refuses, toolchain --builder, with a tag under --yes and with a
// digest in a terminal with no --yes, is refused, the record not connected
// and naming no registry, in the words
// TestM3b9cToolchainNamesWhatCreatesAMissingRegistry pins for an instance
// not connected, word for word; and, the record naming a registry and
// saved under "atlas" naming the instance "elsewhere", in recordNamed's
// words, word for word, credential_missing. In both, nothing is read from
// the terminal, printed, resolved or mirrored, no provider is opened, the
// identity store sees nothing, the writer's key is not opened,
// credentials.yaml is not read and nothing changes.
func TestM3b9cToolchainRefusesTheRecordBeforeTheWritersRoute(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		for _, record := range []struct {
			name, want string
			kind       string
			edit       func(*config.InstanceMetadata)
		}{
			{"no registry recorded", `instance "atlas" has no image registry recorded; run 'farcast connect atlas' first`, "",
				func(m *config.InstanceMetadata) { m.Registry = nil }},
			{"a record naming another instance", `instance "atlas"'s record names the instance "elsewhere"; farcast renders nothing from it`, kindCredentialMissing,
				func(m *config.InstanceMetadata) { m.Name = "elsewhere" }},
		} {
			for _, how := range []struct {
				name  string
				flags []string
			}{
				{"a tag under --yes", []string{"--builder", "cgr.dev/chainguard/kaniko:latest", "--yes"}},
				{"a digest in a terminal, no --yes", []string{"--builder", kanikoRef}},
			} {
				what := w.String() + ", " + record.name + ", " + how.name
				t.Run(what, func(t *testing.T) {
					dir := googleRouteRecord(t, w.route)
					meta, err := dir.LoadInstanceMetadata("atlas")
					if err != nil {
						t.Fatal("the record could not be loaded")
					}
					record.edit(meta)
					if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
						t.Fatal("the record could not be saved")
					}
					log := useCertificateSeams(t, kubetest.NewFederation(t))
					keys := countM3b9cKeyReads(t)
					reads := observeConfigReads(t)
					setInteractive(t, true)
					opens := &m3b9aOpens{}
					m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
					before := treeOf(t, dir.Path())
					env, out, errb := testEnvBoth(dir, output.ModeHuman)
					read := false
					env.In = m3b8cAnswering("y\n", func() { read = true })
					err = m3b9cToolchain(t, m, opens.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil }),
						how.flags...).Run(t.Context(), env, []string{"atlas"})
					if err == nil || err.Error() != record.want {
						t.Errorf("%s = %s; want %q", what, m3b9dSaid(err), record.want)
					}
					if record.kind != "" && kindOf(classified(err)) != record.kind {
						t.Errorf("%s was refused with kind %s; want %s", what, kindOf(classified(err)), record.kind)
					}
					if read || out.Len()+errb.Len() != 0 || m.resolved != 0 || len(m.mirrored) != 0 {
						t.Errorf("%s: the question was read %t, %d bytes printed, %d images resolved and %d mirrored; want none of it",
							what, read, out.Len()+errb.Len(), m.resolved, len(m.mirrored))
					}
					if len(opens.got()) != 0 || len(log.Calls()) != 0 || len(keys.got()) != 0 {
						t.Errorf("%s opened %d providers, saw %d identity calls and %d opens of the writer's key; want none",
							what, len(opens.got()), len(log.Calls()), len(keys.got()))
					}
					if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
						t.Errorf("%s read credentials.yaml", what)
					}
					sameTree(t, what, before, treeOf(t, dir.Path()))
				})
			}
		}
	}
}

// toolchain's Usage says when it writes and as whom (ADR 0024 M3b.9, N2), and
// its --yes and -y are the writer's consent; its seams, left unset, are the
// package's defaults, the provider opener the refusing one in tests.
func TestM3b9cToolchainUsageSaysItAsksFirst(t *testing.T) {
	usage := strings.Join(strings.Fields((&toolchainCommand{}).Usage()), " ")
	for _, want := range []string{
		"[--yes]",
		"With no --builder or --fetcher, report what is recorded: it reads this machine's record alone, writes nothing and asks nothing.",
		"Neither the report nor that refusal needs a terminal or --yes.",
		"Mirroring writes to Google as the instance's writer, and only after its consent: the question in a terminal, which names each push, or --yes.",
		"--yes is the writer's consent",
		"With neither it is refused, before any key is looked at.",
		"converges the instance's image repository and the pull grant on it, recreating either if missing",
		"the installer's key in credentials.yaml",
		"on the certificate route, this machine's writer certificate, exchanged only after the yes",
		"for a record that names none it creates none, and is refused.",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("toolchain's Usage does not say %q", want)
		}
	}
	fs := commandFlags(&toolchainCommand{})
	for _, name := range []string{"yes", "y"} {
		if f := fs.Lookup(name); f == nil || !strings.HasPrefix(f.Usage, "the writer's consent") {
			t.Errorf("toolchain's -%s is not the writer's consent", name)
		}
	}
	c := &toolchainCommand{}
	c.ensureDefaults()
	if _, err := c.openProvider(&config.InstanceMetadata{Name: "atlas", Provider: "unregistered-test-provider"}, roleSource{}); !errors.Is(err, errRefusingDefault) {
		t.Errorf("toolchain's default provider opener = %v; want the package's, which refuses in tests", m3b9dSaid(err))
	}
}

// Fix round 8, N4 (the mode sweep): toolchain checks each of its steps
// before its question in every consent mode, each run's Run called directly
// on m3b9cRecord's "atlas" (its writer on the Google-made-key route, its
// registry recorded): in a terminal (setInteractive) whose answer, on
// stdin, would consent and one whose answer would decline, under --yes, and
// with neither a terminal nor --yes, in human output and under -o json. No
// operand and two, a record naming another instance and no identity route,
// one naming another instance, one naming no registry, a writer on the
// uploaded-key route, with digests and with a builder given by a tag, and a
// builder given by a tag are each refused in their words in every mode; the
// report, with no --builder and no --fetcher, is printed in every mode. A
// missing credentials.yaml is refused in its words in a terminal and under
// --yes, and with neither in msgToolchainYes's. In every row nothing else
// is printed, no byte of the answer is read, no provider is opened, the
// writer's key is never opened, nothing is mirrored, a tag is resolved once
// on the row whose builder is given by a tag and on no other, and the
// configuration directory is as it was.
func TestM3b9cToolchainChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	const count = "toolchain takes one instance argument"
	const tag = "cgr.dev/chainguard/kaniko:latest"
	same := func(o m3b10cOutcome) func(*testing.T, config.Dir, m3b10cMode) m3b10cOutcome {
		return func(*testing.T, config.Dir, m3b10cMode) m3b10cOutcome { return o }
	}
	edit := func(e func(t *testing.T, dir config.Dir, name string)) func(t *testing.T, dir config.Dir) {
		return func(t *testing.T, dir config.Dir) {
			t.Helper()
			e(t, dir, "atlas")
		}
	}
	for _, row := range []struct {
		name    string
		flags   []string
		args    []string
		prepare func(t *testing.T, dir config.Dir)
		want    func(t *testing.T, dir config.Dir, m m3b10cMode) m3b10cOutcome
	}{
		{"no operand", m3b9cImages, nil, nil, same(m3b10cUsage(count))},
		{"two operands", m3b9cImages, []string{"atlas", "atlas"}, nil, same(m3b10cUsage(count))},
		{"a record naming staging and no identity route", m3b9cImages, []string{"atlas"}, edit(m3b10cMisnamedNoIdentity),
			same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "atlas"), kindCredentialMissing, 1))},
		{"the report", nil, []string{"atlas"}, nil, func(t *testing.T, dir config.Dir, m m3b10cMode) m3b10cOutcome {
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			var report bytes.Buffer
			p := &output.Printer{Mode: m.output(), Out: &report}
			if err := p.Print(toolchainResult{Instance: "atlas", Toolchain: meta.Toolchain}); err != nil {
				stepFailed(t, "Printer.Print", err)
			}
			return m3b10cOutcome{stdout: report.String()}
		}},
		{"a record naming staging", m3b9cImages, []string{"atlas"}, edit(m3b10cMisnamed),
			same(m3b10cRefusal(`instance "atlas"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1))},
		{"a record naming no registry", m3b9cImages, []string{"atlas"},
			func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) { m.Registry = nil })
			},
			func(t *testing.T, dir config.Dir, _ m3b10cMode) m3b10cOutcome {
				meta, err := dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				return m3b10cRefusal(fmt.Sprintf("instance %q has no image registry recorded; %s", "atlas", registryRemedy("atlas", meta)), kindInternal, 1)
			}},
		{"a writer on the uploaded-key route", m3b9cImages, []string{"atlas"}, edit(m3b10cWriterUploaded),
			same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "atlas"), kindCredentialMissing, 1))},
		{"a writer on the uploaded-key route and a builder given by a tag", []string{"--builder", tag}, []string{"atlas"}, edit(m3b10cWriterUploaded),
			same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "atlas"), kindCredentialMissing, 1))},
		{"a builder given by a tag", []string{"--builder", tag}, []string{"atlas"}, nil,
			same(m3b10cUsage("--builder \"" + tag + "\" is a tag, not a digest.\nIt resolves today to:\n\n  " + tag + "@sha256:" + strings.Repeat("f", 64) + "\n" +
				"\nPass that. Mirroring an unreviewed tag would copy whatever it points at today into the one registry your instance runs code from."))},
		{"no credentials.yaml", m3b9cImages, []string{"atlas"}, edit(m3b10cNoInstallerKey),
			func(_ *testing.T, _ config.Dir, m m3b10cMode) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "atlas", "atlas"), kindCredentialMissing, 1), m3b10cUsage(m3b9cToolchainYes))(m)
			}},
	} {
		for _, mode := range m3b10cModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				dir, _ := m3b9cRecord(t, config.RouteGoogleMadeKey)
				if row.prepare != nil {
					row.prepare(t, dir)
				}
				want := row.want(t, dir, mode)
				keys := countM3b9cKeyReads(t)
				opens := &m3b9aOpens{}
				pk := newM3b9cPlanck(t, &fakeProvider{}, false)
				m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
				answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
				env, out, errb := testEnvBoth(dir, mode.output())
				env.In = answers
				before := treeOf(t, dir.Path())
				err := m3b9cToolchain(t, m, pk.open(opens), mode.flags(row.flags...)...).Run(t.Context(), env, row.args)
				m3b10cEnded(t, row.name, err, out, errb, want)
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				if len(opens.got()) != 0 || pk.opened() != 0 || len(keys.got()) != 0 || len(m.mirrored) != 0 {
					t.Errorf("%s opened %d providers, planck %d times and the writer's key %d times, and mirrored %d images",
						row.name, len(opens.got()), pk.opened(), len(keys.got()), len(m.mirrored))
				}
				if resolved := m.resolved; resolved != map[bool]int{true: 1, false: 0}[row.name == "a builder given by a tag"] {
					t.Errorf("%s resolved %d tags", row.name, resolved)
				}
				sameTree(t, row.name, before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b9cCell is one cell of fix round 9's dimension sweep (P4) a toolchain
// row runs in: the image flags it mirrors, and the record it runs on.
type m3b9cCell struct {
	name   string
	images []string
	writer config.Route
	edit   func(t *testing.T, dir config.Dir)
}

// Fix round 9, P4 (the dimension sweep): toolchain checks each of its steps
// before its question under --builder alone and --fetcher alone, on the
// certificate route (m3b9cRecord's, its store opened through
// useCertificateSeams), and on a record naming no registry, in each mode of
// m3b10cModes, on m3b9cRecord's "atlas". No operand and two are refused in
// the count's words under each flag; a record naming another instance with
// no identity route, one naming another instance, and the report, in each
// cell their order reaches them in; a record naming no registry, a writer
// on the uploaded-key route and a builder given by a tag in theirs; on the
// certificate route a record naming another instance whose identity
// config refuses, in msgIdentityRefused's words. A missing
// credentials.yaml, or on the certificate route no writer keys, is refused
// in its words in a terminal and under --yes, and with neither in
// msgToolchainYes's. In each of those rows nothing else is printed, no byte
// of the answer is read, no provider and no planck is opened, the writer's
// key is not opened and nothing is mirrored, and the configuration
// directory is as it was. A mirror with a writer this machine holds, in a
// terminal that answers no, shows the question word for word with the
// pushes of the cell's images, all of it at the first read of the answer,
// then "Aborted.", reading the answer; with
// neither a terminal nor --yes it is refused in msgToolchainYes's words.
func TestM3b9cToolchainChecksItsStepsInEveryFlagAndRecord(t *testing.T) {
	const count = "toolchain takes one instance argument"
	const tag = "cgr.dev/chainguard/kaniko:latest"
	cert := "the certificate route"
	cells := []m3b9cCell{
		{name: "--builder", images: []string{"--builder", kanikoRef}, writer: config.RouteGoogleMadeKey},
		{name: "--fetcher", images: []string{"--fetcher", gitRef}, writer: config.RouteGoogleMadeKey},
		{name: cert, images: m3b9cImages, writer: config.RouteCertificate},
		{name: "no registry recorded", images: m3b9cImages, writer: config.RouteGoogleMadeKey, edit: func(t *testing.T, dir config.Dir) {
			m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) { m.Registry = nil })
		}},
	}
	pushes := func(c m3b9cCell, prefix string) string {
		switch c.name {
		case "--builder":
			return "the builder " + kanikoRef + " to " + prefix + "/system/kaniko:" + strings.Repeat("a", 12)
		case "--fetcher":
			return "the fetcher " + gitRef + " to " + prefix + "/system/git:" + strings.Repeat("b", 12)
		}
		return m3b9cPushes(prefix)
	}
	edit := func(e func(t *testing.T, dir config.Dir, name string)) func(t *testing.T, dir config.Dir) {
		return func(t *testing.T, dir config.Dir) {
			t.Helper()
			e(t, dir, "atlas")
		}
	}
	is := func(names ...string) func(m3b9cCell) bool {
		return func(c m3b9cCell) bool { return slices.Contains(names, c.name) }
	}
	not := func(names ...string) func(m3b9cCell) bool {
		return func(c m3b9cCell) bool { return !slices.Contains(names, c.name) }
	}
	same := func(o m3b10cOutcome) func(*testing.T, config.Dir, m3b10cMode, m3b9cCell) m3b10cOutcome {
		return func(*testing.T, config.Dir, m3b10cMode, m3b9cCell) m3b10cOutcome { return o }
	}
	var refused error
	for _, row := range []struct {
		name    string
		flags   []string
		images  bool
		args    []string
		prepare func(t *testing.T, dir config.Dir)
		asked   bool
		want    func(t *testing.T, dir config.Dir, m m3b10cMode, c m3b9cCell) m3b10cOutcome
		in      func(c m3b9cCell) bool
	}{
		{name: "no operand", images: true, want: same(m3b10cUsage(count)), in: is("--builder", "--fetcher")},
		{name: "two operands", images: true, args: []string{"atlas", "atlas"}, want: same(m3b10cUsage(count)), in: is("--builder", "--fetcher")},
		{name: "a record naming staging and no identity route", images: true, args: []string{"atlas"}, prepare: edit(m3b10cMisnamedNoIdentity),
			want: same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "atlas"), kindCredentialMissing, 1)), in: not(cert)},
		{name: "a record naming staging", images: true, args: []string{"atlas"}, prepare: edit(m3b10cMisnamed),
			want: same(m3b10cRefusal(`instance "atlas"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)),
			in:   not()},
		{name: "a record naming staging whose identity config refuses", images: true, args: []string{"atlas"},
			prepare: func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) {
					m.Name = "staging"
					m.Identity.Pool = ""
					_, refused = config.CheckedIdentity(m)
				})
			},
			want: func(*testing.T, config.Dir, m3b10cMode, m3b9cCell) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgIdentityRefused, "atlas", refused), kindCredentialMissing, 1)
			}, in: is(cert)},
		{name: "the report", args: []string{"atlas"}, in: is(cert, "no registry recorded"),
			want: func(t *testing.T, dir config.Dir, m m3b10cMode, _ m3b9cCell) m3b10cOutcome {
				meta, err := dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				var report bytes.Buffer
				p := &output.Printer{Mode: m.output(), Out: &report}
				if err := p.Print(toolchainResult{Instance: "atlas", Toolchain: meta.Toolchain}); err != nil {
					stepFailed(t, "Printer.Print", err)
				}
				return m3b10cOutcome{stdout: report.String()}
			}},
		{name: "a record naming no registry", images: true, args: []string{"atlas"},
			prepare: func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) { m.Registry = nil })
			},
			want: func(t *testing.T, dir config.Dir, _ m3b10cMode, _ m3b9cCell) m3b10cOutcome {
				meta, err := dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				return m3b10cRefusal(fmt.Sprintf("instance %q has no image registry recorded; %s", "atlas", registryRemedy("atlas", meta)), kindInternal, 1)
			}, in: is("--builder", "--fetcher", cert)},
		{name: "a writer on the uploaded-key route", images: true, args: []string{"atlas"}, prepare: edit(m3b10cWriterUploaded),
			want: same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "atlas"), kindCredentialMissing, 1)), in: is("--builder", "--fetcher")},
		{name: "a builder given by a tag", flags: []string{"--builder", tag}, args: []string{"atlas"},
			want: same(m3b10cUsage("--builder \"" + tag + "\" is a tag, not a digest.\nIt resolves today to:\n\n  " + tag + "@sha256:" + strings.Repeat("f", 64) + "\n" +
				"\nPass that. Mirroring an unreviewed tag would copy whatever it points at today into the one registry your instance runs code from.")),
			in: is(cert)},
		{name: "no credentials.yaml", images: true, args: []string{"atlas"}, prepare: edit(m3b10cNoInstallerKey),
			want: func(_ *testing.T, _ config.Dir, m m3b10cMode, _ m3b9cCell) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "atlas", "atlas"), kindCredentialMissing, 1), m3b10cUsage(m3b9cToolchainYes))(m)
			}, in: is("--builder", "--fetcher")},
		{name: "no writer keys", images: true, args: []string{"atlas"}, prepare: func(t *testing.T, dir config.Dir) { m3b10cRemoveWriterKeys(t, dir, "atlas") },
			want: func(_ *testing.T, _ config.Dir, m m3b10cMode, _ m3b9cCell) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(m3b10cNoWriterKeys("atlas"), kindCredentialMissing, 1), m3b10cUsage(m3b9cToolchainYes))(m)
			}, in: is(cert)},
		{name: "a mirror", images: true, args: []string{"atlas"}, asked: true, in: is("--builder", "--fetcher", cert),
			want: func(t *testing.T, dir config.Dir, m m3b10cMode, c m3b9cCell) m3b10cOutcome {
				if !m.terminal {
					return m3b10cUsage(m3b9cToolchainYes)
				}
				meta, err := dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				return m3b10cOutcome{stderr: `Mirror into instance "atlas"'s image registry, as the instance's writer: ` + pushes(c, meta.Registry.Prefix) +
					"? Before the first push its image repository and the pull grant on it are converged, each recreated if missing. [y/N]: Aborted.\n"}
			}},
	} {
		for _, c := range cells {
			if !row.in(c) {
				continue
			}
			for _, mode := range m3b10cModes() {
				if row.asked && (mode.yes || mode.consents) {
					continue
				}
				t.Run(row.name+"; "+c.name+"; "+mode.name, func(t *testing.T) {
					setInteractive(t, mode.terminal)
					dir, _ := m3b9cRecord(t, c.writer)
					if c.writer == config.RouteCertificate {
						useCertificateSeams(t, kubetest.NewFederation(t))
					}
					if c.edit != nil {
						c.edit(t, dir)
					}
					if row.prepare != nil {
						row.prepare(t, dir)
					}
					want := row.want(t, dir, mode, c)
					keys := countM3b9cKeyReads(t)
					opens := &m3b9aOpens{}
					pk := newM3b9cPlanck(t, &fakeProvider{}, false)
					m := &m3b9cMirror{fakeMirror: &fakeMirror{}}
					answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
					env, out, errb := testEnvBoth(dir, mode.output())
					env.In = answers
					flags := row.flags
					if row.images {
						flags = append(slices.Clone(flags), c.images...)
					}
					atRead := ""
					answers.at = func() { atRead = errb.String() }
					before := treeOf(t, dir.Path())
					err := m3b9cToolchain(t, m, pk.open(opens), mode.flags(flags...)...).Run(t.Context(), env, row.args)
					m3b10cEnded(t, row.name, err, out, errb, want)
					if row.asked && mode.terminal && atRead+"Aborted.\n" != want.stderr {
						t.Errorf("%s had said %q at the first read of the answer; want all but Aborted.", row.name, printable(atRead))
					}
					read := 0
					if row.asked && mode.terminal {
						read = len("n\n")
					}
					if n := answers.bytesRead(); n != read {
						t.Errorf("%s read %d bytes of the answer; want %d", row.name, n, read)
					}
					if len(opens.got()) != 0 || pk.opened() != 0 || len(keys.got()) != 0 || len(m.mirrored) != 0 {
						t.Errorf("%s opened %d providers, planck %d times and the writer's key %d times, and mirrored %d images",
							row.name, len(opens.got()), pk.opened(), len(keys.got()), len(m.mirrored))
					}
					if resolved := m.resolved; resolved != map[bool]int{true: 1, false: 0}[row.name == "a builder given by a tag"] {
						t.Errorf("%s resolved %d tags", row.name, resolved)
					}
					sameTree(t, row.name, before, treeOf(t, dir.Path()))
				})
			}
		}
	}
}
