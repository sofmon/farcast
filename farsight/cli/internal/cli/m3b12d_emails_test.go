package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// ADR 0024 M3b.12, F8: on the certificate route, the cluster's real RBAC
// refusal names the account a call ran as, the instance's reader or writer,
// by its email; kube withholds every account from the API server's words,
// so no command prints either email, in human or JSON output, on stdout or
// stderr. The refusals are kubetest's own RBAC words (forbiddenMessage):
// the reader's RBAC refusing a namespace it is not bound in, and an injected
// 403 with no message of its own, which kubetest words as the API server
// does for the caller it authenticated.

// m3b12dModes are the two output modes, each with the flags the router
// takes for it.
var m3b12dModes = []struct {
	name string
	mode output.Mode
	args []string
}{
	{"human", output.ModeHuman, nil},
	{"json", output.ModeJSON, []string{"-o", "json"}},
}

// m3b12dNoEmail fails t unless said, all a run printed and returned, holds
// neither of f's two emails, in any case, nor an @, and holds the RBAC
// refusal's words with the account withheld.
func m3b12dNoEmail(t *testing.T, what string, f *certificateFixture, said string) {
	t.Helper()
	if f.ReaderEmail == "" || f.WriterEmail == "" {
		t.Fatal("the fixture names no reader or no writer email; the row tests nothing")
	}
	low := strings.ToLower(said)
	for whose, email := range map[string]string{"the reader's": f.ReaderEmail, "the writer's": f.WriterEmail} {
		if strings.Contains(low, strings.ToLower(email)) {
			t.Errorf("%s names %s email", what, whose)
		}
	}
	if strings.Contains(said, "@") {
		t.Errorf("%s prints an @", what)
	}
	if !strings.Contains(said, `User \"(account withheld)\" cannot `) && !strings.Contains(said, `User "(account withheld)" cannot `) {
		t.Errorf("%s does not carry the RBAC refusal with its account withheld: %q", what, printable(said))
	}
}

// m3b12dRun runs cmd on dir in mode with no terminal, and returns all it
// said: stdout, stderr, and its error as the router prints it.
func m3b12dRun(t *testing.T, dir config.Dir, mode output.Mode, cmd Command, args []string) (string, error) {
	t.Helper()
	setInteractive(t, false)
	forgetRoleCredentials()
	env, out, errb := testEnvBoth(dir, mode)
	err := cmd.Run(t.Context(), env, args)
	if err != nil {
		env.Printer.PrintError(classified(err), exitCodeOf(err))
	}
	return out.String() + errb.String(), err
}

// TestTheReadersRefusalsNameNoCertificateRouteEmail: ps, a partial read and
// a total one, logs, costs and usage, through the router, as the federated
// reader, each refused by the cluster's RBAC words naming the reader's
// account: nothing they print names it, in either mode.
func TestTheReadersRefusalsNameNoCertificateRouteEmail(t *testing.T) {
	for _, row := range []struct {
		name string
		args []string
		// fail queues the refusal before each run; nil leaves it to the
		// reader's RBAC, bound in farcast-system alone.
		fail    func(t *testing.T, fx r5Fixture)
		partial bool
	}{
		{name: "ps of every namespace with one refused", args: []string{"ps", readName}, partial: true},
		{name: "ps of a namespace refused", args: []string{"ps", readName, "--namespace", readNamespace}},
		{name: "logs", args: []string{"logs", readName, readApp}},
		{name: "costs", args: []string{"costs", readName}, fail: func(t *testing.T, fx r5Fixture) {
			fx.s.Fail(http.MethodGet, "/api/v1/namespaces/"+tcdeploy.DefaultNamespace+"/configmaps/"+kernel.DefaultCheckpointName, http.StatusForbidden, kube.Status{})
		}},
		{name: "usage", args: []string{"usage", readName}, fail: func(t *testing.T, fx r5Fixture) {
			fx.s.Fail(http.MethodGet, "/api/v1/namespaces/"+tcdeploy.DefaultNamespace+"/configmaps/"+kernel.DefaultProfilesName, http.StatusForbidden, kube.Status{})
		}},
	} {
		for _, m := range m3b12dModes {
			t.Run(row.name+" "+m.name, func(t *testing.T) {
				fx := r5CertificateInstance(t, readName, nil)
				seedReadCommands(t, fx.s, fx.dir, fx.meta)
				if row.fail != nil {
					row.fail(t, fx)
				}
				out, errOut, code := farcastIn(t, fx.dir, append(slices0(m.args), row.args...)...)
				switch {
				case row.partial && code != 0:
					t.Errorf("%s: exit %d; want a partial listing", row.name, code)
				case !row.partial && code != 1:
					t.Errorf("%s: exit %d; want the refusal", row.name, code)
				}
				if !row.partial && m.mode == output.ModeJSON {
					_, _, kind, ok := errorEnvelopeOf(t, []byte(out))
					if !ok || kind != kindForbidden {
						t.Errorf("%s: kind %q; want %s", row.name, kind, kindForbidden)
					}
				}
				if row.partial && m.mode == output.ModeJSON {
					var res psResult
					if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Unreadable) != 1 {
						t.Errorf("%s: unreadable %q; want the refused namespace", row.name, res.Unreadable)
					}
				}
				m3b12dNoEmail(t, row.name+" in "+m.name, fx.cert, out+errOut)
				r5OnlyTheReader(t, row.name, fx.s.Requests())
			})
		}
	}
}

// TestTheWritersAndThePlansRefusalsNameNoCertificateRouteEmail: storage key
// rotate's plan, its pin read refused as the reader; reader grant's apply,
// as the writer; and kernel deploy, connect and git-credential set, each
// with its first apply refused as the writer: each refusal is the
// cluster's RBAC words naming the account it refused, and nothing they
// print names the reader's or the writer's email, in either mode.
func TestTheWritersAndThePlansRefusalsNameNoCertificateRouteEmail(t *testing.T) {
	fakeDeployDefaults(t)
	pinPath := "/api/v1/namespaces/" + dsdeploy.DefaultNamespace + "/configmaps/" + dsdeploy.PinConfigMapName("")
	for _, row := range []struct {
		name, command, shape string
		// confirm runs the plan first and then --confirm of its digest;
		// otherwise flags are the run's.
		confirm bool
		flags   []string
		fail    func(fx m3b8dFixture)
		writer  bool
	}{
		{name: "storage key rotate --plan", command: "storage key rotate", shape: "with a keyholder", flags: []string{"--plan"},
			fail: func(fx m3b8dFixture) { fx.s.Fail(http.MethodGet, pinPath, http.StatusForbidden, kube.Status{}) }},
		{name: "reader grant's apply", command: "reader grant", shape: "a recorded reader", confirm: true, writer: true,
			fail: func(fx m3b8dFixture) { fx.s.FailNextApply(http.StatusForbidden, kube.Status{}) }},
		{name: "kernel deploy", command: "kernel deploy", shape: "the carried image", flags: []string{"--yes"}, writer: true,
			fail: func(fx m3b8dFixture) { fx.s.FailNextApply(http.StatusForbidden, kube.Status{}) }},
		{name: "ai deploy", command: "ai deploy", shape: "a first deploy", flags: []string{"--yes"}, writer: true,
			fail: func(fx m3b8dFixture) { fx.s.FailNextApply(http.StatusForbidden, kube.Status{}) }},
		{name: "connect", command: "connect", shape: "first deploy", flags: []string{"--yes"}, writer: true,
			fail: func(fx m3b8dFixture) { fx.s.FailNextApply(http.StatusForbidden, kube.Status{}) }},
		{name: "git-credential set", command: "git-credential set", shape: "a new credential", confirm: true, writer: true,
			fail: func(fx m3b8dFixture) { fx.s.FailNextApply(http.StatusForbidden, kube.Status{}) }},
	} {
		for _, m := range m3b12dModes {
			t.Run(row.name+" "+m.name, func(t *testing.T) {
				p := planCommandNamed(t, row.command, row.shape)
				if p.fakes != nil && p.fakes.provider != nil {
					// The registry the writer ensures is the one the
					// record names, so connect and kernel deploy go on to
					// their applies.
					p.fakes.provider.registry = &planck.Registry{Ref: planck.RegistryRef{Name: "farcast-" + writeName, Location: "us-central1"},
						Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-" + writeName}
				}
				fx := m3b8dInstance(t, p, m3b8dCertificate)
				if p.fakes != nil && p.fakes.provider != nil {
					// Its pull granted to the node account the record names
					// (ADR 0024 M3b.14).
					grantsPullOf(t, p.fakes.provider, fx.dir, writeName)
				}
				if row.command == "reader grant" {
					m3b11cProbeStorage(t, fx.dir, writeName)
				}
				flags := row.flags
				if row.confirm {
					said, err := m3b12dRun(t, fx.dir, output.ModeJSON, m3b8dCommand(t, p, "--plan"), p.args)
					if err != nil {
						t.Fatalf("%s --plan = %s", row.command, m3b8dSaid(fx.dir, err))
					}
					flags = []string{"--confirm", r5Digest(t, row.command+" --plan", []byte(said))}
				}
				row.fail(fx)
				said, err := m3b12dRun(t, fx.dir, m.mode, m3b8dCommand(t, p, flags...), p.args)
				if err == nil || kindOf(classified(err)) != kindForbidden {
					t.Fatalf("%s = %s; want the cluster's 403, kind forbidden", row.name, m3b8dSaid(fx.dir, err))
				}
				if row.writer && !strings.Contains(err.Error(), "the cluster refused instance \""+writeName+"\"'s writer service account (RBAC)") {
					t.Errorf("%s: the refusal does not say it was the writer's: %s", row.name, m3b8dSaid(fx.dir, err))
				}
				m3b12dNoEmail(t, row.name+" in "+m.name, fx.cert, said)
			})
		}
	}
}

// slices0 is a copy of s, so an append to it never writes into s.
func slices0(s []string) []string { return append([]string(nil), s...) }
