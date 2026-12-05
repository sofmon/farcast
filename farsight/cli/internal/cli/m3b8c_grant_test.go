package cli

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// ADR 0024 M3b.8, builder C: reader grant and git-credential, whose plans
// read no cluster, ask in a terminal before their writer opens (decision
// 5.2); reader grant opens the reader it verifies as before its question.

// ADR 0024 M3b.8 (decision 5.2): reader grant in a terminal opens the reader
// it verifies as before its question, a read, and its writer only after the
// yes, with a terminal's consent: when the answer is read the writer's seam
// has not been called. A "no" calls it never, and applies and records
// nothing; a yes calls it once, ConsentAnswered, applies the RBAC and
// records the grant.
func TestM3b8cReaderGrantAsksBeforeTheWriter(t *testing.T) {
	for _, answer := range []string{"n", "y"} {
		t.Run(answer, func(t *testing.T) {
			f := newGrantFixture(t, false, grantRBAC(t))
			readers, refsAtAnswer := 0, -1
			f.cmd.newReader = func(r clusterRef) (readerVerifier, error) {
				readers++
				return openReaderVerifier(r)
			}
			f.env.In = m3b8cAnswering(answer+"\n", func() { refsAtAnswer = len(f.applierRefs) })
			if err := f.run(t); err != nil {
				t.Fatalf("reader grant answered %s: %v\n%s", answer, err, f.errb)
			}
			if refsAtAnswer != 0 || readers != 1 {
				t.Errorf("when the answer was read the writer's seam had been called %d times, and the reader opened %d; want none, and once", refsAtAnswer, readers)
			}
			if answer == "n" {
				if len(f.applierRefs) != 0 || len(f.applier.applied) != 0 || !f.reader(t).GrantedAt.IsZero() {
					t.Errorf("reader grant answered no: the writer's seam called %d times, %d applies, granted %v; want none",
						len(f.applierRefs), len(f.applier.applied), !f.reader(t).GrantedAt.IsZero())
				}
				return
			}
			if len(f.applierRefs) != 1 || f.applierRefs[0].Consent.Kind() != devicekey.ConsentAnswered || f.applierRefs[0].Identity != kube.Writer {
				t.Errorf("reader grant answered yes: the writer's seam was handed %+v; want the writer once, ConsentAnswered", f.applierRefs)
			}
			if len(f.applier.applied) != 1 || f.reader(t).GrantedAt.IsZero() {
				t.Errorf("reader grant answered yes: %d applies, granted %v; want one, and the grant recorded", len(f.applier.applied), !f.reader(t).GrantedAt.IsZero())
			}
		})
	}
}

// ADR 0024 M3b.8 (decision 5.2): git-credential set and rm in a terminal ask
// first, and open their writer only after the yes, with a terminal's
// consent: when the answer is read the writer's seam has not been called. A
// "no" calls it never, and sends nothing to the cluster; a yes calls it
// once, ConsentAnswered, and the command reads and writes as it.
func TestM3b8cGitCredentialAsksBeforeTheWriter(t *testing.T) {
	for _, base := range []gitCredentialRun{setRun(gitCredentialToken), rmRun()} {
		for _, answer := range []string{"n", "y"} {
			t.Run(base.action+", "+answer, func(t *testing.T) {
				s := kubetest.New(t)
				dir, _ := writeInstance(t, s, true)
				gitCredentialSeeded(s)
				var kinds []devicekey.ConsentKind
				atAnswer := -1
				g := base
				g.mode = output.ModeHuman
				g.in = m3b8cAnswering(answer+"\n", func() { atAnswer = len(kinds) })
				edit := g.edit
				g.edit = interactive(func(c *gitCredentialCommand) {
					if edit != nil {
						edit(c)
					}
					c.newCluster = func(r clusterRef) (gitCredentialCluster, error) {
						kinds = append(kinds, r.Consent.Kind())
						return gitCredentialWriterDefault(r)
					}
				})
				requests := len(s.Requests())
				_, errb, err := g.run(t, dir)
				if err != nil {
					t.Fatalf("git-credential %s answered %s: %v\n%s", g.action, answer, err, errb)
				}
				if atAnswer != 0 {
					t.Errorf("git-credential %s called its writer's seam %d times before the answer was read; want none", g.action, atAnswer)
				}
				if answer == "n" {
					if len(kinds) != 0 || len(s.Requests()) != requests {
						t.Errorf("git-credential %s answered no: the writer's seam called %d times, %d requests sent; want none",
							g.action, len(kinds), len(s.Requests())-requests)
					}
					return
				}
				if !slices.Equal(kinds, []devicekey.ConsentKind{devicekey.ConsentAnswered}) || len(s.Requests()) == requests {
					t.Errorf("git-credential %s answered yes: the writer's seam was asked with %v, %d requests sent; want once, ConsentAnswered, and its calls",
						g.action, kinds, len(s.Requests())-requests)
				}
			})
		}
	}
}

// ADR 0024 M3b.8 (decision 11's certificate writer, for these two): on the
// certificate route, reader grant and git-credential set run in a terminal,
// through the router, against the fakes. When the answer is read, the
// identity store has been opened for the writer's state alone, by a stat
// (writerReadyHere: the store's Open and the writer role's RoleState, fix
// round 2, Q5), then for the reader (reader grant's verification), and
// nothing of the writer is opened, exchanged or impersonated; a "no" leaves
// it so, sending nothing to the cluster; a yes opens the writer's keys
// once, with a terminal's consent, exchanges the writer's leaf once at its
// audience, and writes as the federated writer, never reaching the
// installer's key.
func TestM3b8cGrantAndGitCredentialOnTheCertificateRoute(t *testing.T) {
	writerState := []identityCall{{Op: "Open", Role: kube.Writer, Purpose: purposeState}, {Op: "RoleState", Role: kube.Writer, Purpose: purposeState}}
	for _, row := range []struct {
		name string
		args func(t *testing.T) []string
		// before is what the identity store saw by the answer.
		before []identityCall
	}{
		{"reader grant", func(*testing.T) []string { return []string{"reader", "grant", "atlas"} },
			append(slices.Clone(writerState), identityCall{Op: "Open", Role: kube.Reader, Purpose: purposeVerify}, identityCall{Op: "OpenForRead", Role: kube.Reader, Purpose: purposeVerify})},
		{"git-credential set", func(t *testing.T) []string {
			token := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(token, []byte(gitCredentialToken+"\n"), 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
			return []string{"git-credential", "set", "atlas", "--name", gitCredentialName, "--username", gitCredentialUsername, "--token-file", token}
		}, writerState},
	} {
		for _, answer := range []string{"n", "y"} {
			t.Run(row.name+", "+answer, func(t *testing.T) {
				setInteractive(t, true)
				s, fake, dir, _, f, log := certInstanceAt(t, "atlas", testRoutes{Writer: config.RouteCertificate}, nil)
				keys := countInstallerKeyReads(t)
				args := row.args(t)
				var atAnswer []identityCall
				exchangesAtAnswer := -1
				in := m3b8cAnswering(answer+"\n", func() { atAnswer, exchangesAtAnswer = log.Calls(), m3b8cWriterExchanges(fake, f) })
				var out, errb bytes.Buffer
				code := run(context.Background(), append([]string{"farcast", "--config", string(dir)}, args...), in, &out, &errb)
				if code != 0 {
					t.Fatalf("%s answered %s: exit %d: %s", row.name, answer, code, printable(errb.String()))
				}
				if !slices.Equal(atAnswer, row.before) || exchangesAtAnswer != 0 {
					t.Errorf("%s: when the answer was read the identity store had seen %+v and the writer's leaf was exchanged %d times; want %+v, and none",
						row.name, atAnswer, exchangesAtAnswer, row.before)
				}
				if n := keys.Count(); n != 0 {
					t.Errorf("%s reached the installer's key %d times on the certificate route", row.name, n)
				}
				if answer == "n" {
					noWriterOpened(t, row.name+" answered no", log)
					if n := len(s.Requests()); n != 0 || !strings.Contains(errb.String(), "Aborted.") {
						t.Errorf("%s answered no sent %d requests to the cluster; want none, and Aborted", row.name, n)
					}
					return
				}
				writerOpenedWith(t, row.name+" answered yes", log, devicekey.ConsentAnswered)
				writes := 0
				for _, r := range s.Requests() {
					switch r.As {
					case fedWriterLabel:
						if r.Method == http.MethodPatch {
							writes++
						}
					case "reader":
						if row.name != "reader grant" {
							t.Errorf("%s: the cluster saw the reader", row.name)
						}
					default:
						t.Errorf("%s: the cluster saw a request as %q; want the federated writer's and the reader's alone", row.name, r.As)
					}
				}
				if writes == 0 || m3b8cWriterExchanges(fake, f) != 1 {
					t.Errorf("%s answered yes: %d writes as the federated writer, %d exchanges of its leaf; want writes, and one exchange",
						row.name, writes, m3b8cWriterExchanges(fake, f))
				}
			})
		}
	}
}

// m3b8cWriterExchanges is how many exchanges of f's writer leaf, at the
// writer's audience, fake's STS saw.
func m3b8cWriterExchanges(fake *kubetest.Federation, f *certificateFixture) int {
	n := 0
	for _, r := range fake.Requests() {
		if r.Server == "sts" && r.Form.Get("audience") == f.WriterAudience {
			n++
		}
	}
	return n
}

// ADR 0024 M3b.8 (decision 9): the Usage of the commands whose interactive
// shape changed says so, and names the writer by its route, not as the
// installer service account alone: the writer opens only after the yes (or
// the question), --yes is the writer's consent where a command takes it,
// and on the certificate route the writer is this machine's writer
// certificate, which opening may renew. kernel meter and kernel confirm no
// longer call --yes unused, and kernel confirm tells a scheduled run to
// pass it.
func TestM3b8cUsageSaysWhenTheWriterOpens(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	route := "on fallback 3 the installer's key in credentials.yaml"
	cert := "on the certificate route this machine's writer certificate, an mTLS exchange at Google's STS and then generateAccessToken as the writer's account"
	for _, row := range []struct {
		name  string
		usage string
		says  []string
	}{
		{"connect", (&connectCommand{}).Usage(), []string{"the instance's writer opens only once the answer is yes", "--yes is the writer's consent", route, cert,
			"refused before the writer opens"}},
		{"redeploy", (&redeployCommand{}).Usage(), []string{"the instance's writer opens only once the change is confirmed", "--yes is the writer's consent", route, cert,
			"refused before the writer opens"}},
		{"reader grant", (&readerGrantCommand{}).Usage(), []string{"it opens the reader it verifies as before the question, and the instance's writer only after the yes",
			route, cert, "may renew its leaf on this machine"}},
		{"git-credential set", (&gitCredentialCommand{action: plan.GitCredentialSet}).Usage(), []string{"opens the instance's writer only after the yes", route, cert,
			"may renew its leaf on this machine"}},
		{"git-credential rm", (&gitCredentialCommand{action: plan.GitCredentialRm}).Usage(), []string{"opens the instance's writer only after the yes", route, cert,
			"may renew its leaf on this machine"}},
		{"kernel meter", (&kernelMeterCommand{}).Usage(), []string{"opens the instance's writer only after the yes", "--yes is the writer's consent", route, cert,
			"may renew its leaf on this machine", "A report, and a request to meter only namespaces already metered, ask nothing and need no answer",
			"--remove always writes the list and asks, even when it stops metering none of the namespaces it names"}},
		{"kernel confirm", (&kernelConfirmCommand{}).Usage(), []string{"opens the instance's writer only after the yes", "--yes is the writer's consent",
			"a scheduled run, such as a daily push from cron, passes --yes", route, cert, "may renew its leaf on this machine", "An empty window asks nothing"}},
	} {
		usage := flat(row.usage)
		for _, want := range row.says {
			if !strings.Contains(usage, want) {
				t.Errorf("%s's Usage does not say %q:\n%s", row.name, want, row.usage)
			}
		}
		for _, gone := range []string{"--yes is unused", "asks nothing, so", "as the installer service account (the key", "as the instance's installer service account"} {
			if strings.Contains(usage, gone) {
				t.Errorf("%s's Usage still says %q", row.name, gone)
			}
		}
	}
}
