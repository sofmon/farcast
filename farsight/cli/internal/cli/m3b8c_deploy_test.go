package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// ADR 0024 M3b.8, builder C: connect and redeploy, whose plans read no
// cluster, ask first and open the writer after; --yes opens it at the start,
// once Google's refusal of the record has had its say; and toolchain, which
// opens no writer, refuses before it sends anything.

// m3b8cAnswer is a terminal's lines that run at, once, when the command
// first reads them: what at notes is what the command had done before its
// first question was answered. It hands the lines over one byte at a time,
// so each question's prompter takes its own line and no more.
type m3b8cAnswer struct {
	r    io.Reader
	at   func()
	once sync.Once
}

// m3b8cAnswering is lines, answered after at.
func m3b8cAnswering(lines string, at func()) *m3b8cAnswer {
	return &m3b8cAnswer{r: iotest.OneByteReader(strings.NewReader(lines)), at: at}
}

func (a *m3b8cAnswer) Read(p []byte) (int, error) {
	a.once.Do(func() {
		if a.at != nil {
			a.at()
		}
	})
	return a.r.Read(p)
}

// m3b8cModeName names an output mode in a subtest's name.
func m3b8cModeName(m output.Mode) string {
	if m == output.ModeJSON {
		return "json"
	}
	return "human"
}

// m3b8cConsents wraps the rig's writing seam so it records the kind of the
// consent each writer was asked for with.
func m3b8cConsents(t *testing.T, r *deployRig) *[]devicekey.ConsentKind {
	t.Helper()
	kinds := &[]devicekey.ConsentKind{}
	inner := r.cmd
	r.cmd = func() Command {
		c := inner()
		d := deployerOf(t, c)
		open := d.newCluster
		d.newCluster = func(ref clusterRef) (clusterApplier, error) {
			*kinds = append(*kinds, ref.Consent.Kind())
			return open(ref)
		}
		return c
	}
	return kinds
}

// m3b8cDeployRow is a command that deploys FatLine and asks before it
// writes: its rig, the question it asks, and the line before the question,
// if any.
type m3b8cDeployRow struct {
	name     string
	rig      func(t *testing.T) *deployRig
	question string
	before   string
	declined string // the error a "no" returns
}

func m3b8cDeployRows() []m3b8cDeployRow {
	return []m3b8cDeployRow{
		{"connect, a first deploy", func(t *testing.T) *deployRig { return newConnectRig(t) },
			"Provision it and connect? [y/N]: ", "", "load-balancer cost not confirmed"},
		{"connect, a resume", func(t *testing.T) *deployRig { return newConnectRig(t, resumed, withMaterial) },
			`Resume connecting instance "prod"? [y/N]: `, "", "resuming the connect was not confirmed"},
		{"connect, a resume that mints", func(t *testing.T) *deployRig { return newConnectRig(t, resumed) },
			`Resume connecting instance "prod"? [y/N]: `, fmt.Sprintf(msgConnectResumeMints, prodName) + "\n", "resuming the connect was not confirmed"},
		{"redeploy", func(t *testing.T) *deployRig { return newRedeployRig(t) },
			"Re-apply FatLine's workload now? [y/N]: ", "", "redeploy not confirmed"},
	}
}

// ADR 0024 M3b.8 (decision 5.2): in a terminal, connect (a first deploy, and
// a resume, which asks a question of its own now) and redeploy print their
// plan's lines and ask, and their writer opens only after the yes, with a
// terminal's consent, ConsentAnswered: when the answer is read, no writer
// has been asked for. A "no" opens no writer, applies, pushes and builds
// nothing, and leaves the rig's configuration directory as it was, file
// for file (ADR 0024 M3b.9 fix round 5: so a resume that mints leaves no
// material behind its no); a yes opens it once and deploys. A resume
// that mints the instance's material again says FatLine restarts before it
// asks.
func TestM3b8cConnectAndRedeployAskBeforeTheWriter(t *testing.T) {
	setInteractive(t, true)
	for _, row := range m3b8cDeployRows() {
		for _, answer := range []string{"n", "y"} {
			t.Run(row.name+", "+answer, func(t *testing.T) {
				r := row.rig(t)
				kinds := m3b8cConsents(t, r)
				atAnswer := -1
				r.in = func(*testing.T) io.Reader {
					return m3b8cAnswering(answer+"\n", func() { atAnswer = r.writers })
				}
				before := r.files(t)
				_, errb, err := r.run(t, output.ModeHuman)
				if atAnswer != 0 {
					t.Errorf("%s asked for its writer %d times before its question was answered; want none", row.name, atAnswer)
				}
				if !strings.Contains(errb, row.before+row.question) {
					t.Errorf("%s did not ask %q after %q:\n%s", row.name, row.question, row.before, errb)
				}
				if row.before == "" && strings.Contains(errb, "mints it again") {
					t.Errorf("%s said it mints when its plan mints nothing:\n%s", row.name, errb)
				}
				if answer == "n" {
					if err == nil || err.Error() != row.declined {
						t.Errorf("%s answered no = %v; want %q", row.name, err, row.declined)
					}
					if r.writers != 0 || len(r.fc.applied)+len(r.fb.embedded)+len(r.fb.built) != 0 {
						t.Errorf("%s answered no: %d writers, %d applies, %d pushes, %d builds; want none",
							row.name, r.writers, len(r.fc.applied), len(r.fb.embedded), len(r.fb.built))
					}
					sameFiles(t, row.name+" answered no", before, r.files(t))
					return
				}
				if err != nil {
					t.Fatalf("%s answered yes: %v\n%s", row.name, err, errb)
				}
				if !slices.Equal(*kinds, []devicekey.ConsentKind{devicekey.ConsentAnswered}) || len(r.fc.applied) != 1 {
					t.Errorf("%s answered yes: the writer was asked for with %v and applied %d streams; want once, ConsentAnswered, and one apply",
						row.name, *kinds, len(r.fc.applied))
				}
			})
		}
	}
}

// ADR 0024 M3b.8 (decision 5): with no terminal and no answer, connect's
// first deploy and resume are refused from the record and this machine's
// files alone, in their question's words (msgConnectCostYes, and the
// resume's new msgConnectResumeYes), before the registry is read and before
// the writer is asked for; redeploy is refused in msgRedeployYes, which
// names the image its plan decided, having read the registry for it and
// asked for no writer. Each is a usage error, exit 2, and writes nothing.
func TestM3b8cConnectAndRedeployRefuseWithNoTerminalBeforeTheWriter(t *testing.T) {
	costRefusal := func(r *deployRig) string {
		cost := connectCost(r.meta(t))
		return fmt.Sprintf(msgConnectCostYes, amount(cost.Standing[0].MonthCents), amount(cost.Standing[1].MonthCents))
	}
	for _, row := range []struct {
		name     string
		rig      func(t *testing.T) *deployRig
		want     func(r *deployRig) string
		registry bool // whether the refusal needs the registry read
	}{
		{"connect, a first deploy", func(t *testing.T) *deployRig { return newConnectRig(t) }, costRefusal, false},
		{"connect, a resume", func(t *testing.T) *deployRig { return newConnectRig(t, resumed, withMaterial) },
			func(*deployRig) string { return msgConnectResumeYes }, false},
		{"redeploy", func(t *testing.T) *deployRig { return newRedeployRig(t) }, func(*deployRig) string {
			return fmt.Sprintf(msgRedeployYes, "this redeploys \"prod\" with "+carriedRef("fatline")+"; local state does not record what it runs today")
		}, true},
	} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(row.name+", "+m3b8cModeName(mode), func(t *testing.T) {
				r := row.rig(t)
				want := row.want(r)
				opened := countProviderOpens(r)
				before := r.files(t)
				_, _, err := r.run(t, mode)
				var ue *usageError
				if !errors.As(err, &ue) || err.Error() != want || exitCodeOf(err) != 2 {
					t.Errorf("%s with no terminal = %v (exit %d); want the usage error %q", row.name, err, exitCodeOf(err), want)
				}
				if r.writers != 0 {
					t.Errorf("%s with no terminal asked for its writer %d times; want none", row.name, r.writers)
				}
				if read := *opened > 0; read != row.registry {
					t.Errorf("%s with no terminal opened the provider %d times; want it opened %v", row.name, *opened, row.registry)
				}
				if len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
					t.Errorf("%s with no terminal ensured %d registries, pushed %d, built %d and applied %d",
						row.name, len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied))
				}
				sameFiles(t, row.name+" with no terminal", before, r.files(t))
			})
		}
	}
}

// m3b8t2hUnregistered is a record that names no image registry.
var m3b8t2hUnregistered = recorded(func(m *config.InstanceMetadata) { m.Registry = nil })

// ADR 0024 M3b.9 (M3b.8's fix round 3, U4, inverted): with no terminal and
// no answer, on a record that names no image registry, connect's first
// deploy and resume and redeploy, each with and without --fatline-image,
// are refused in the words they use on a record that names one, ending with
// consentSuffix's route, a usage error, exit 2: a plan of that record is
// made, with a registry to be created. Neither asks for its writer, ensures
// a registry, pushes, builds, applies or changes a file.
func TestM3b8cWithNoRegistryTheRefusalNamesThePlan(t *testing.T) {
	setInteractive(t, false)
	costs := func(t *testing.T, r *deployRig) (string, string) {
		cost := connectCost(r.meta(t))
		return amount(cost.Standing[0].MonthCents), amount(cost.Standing[1].MonthCents)
	}
	for _, row := range []struct {
		name  string
		rig   func(t *testing.T, edits ...rigEdit) *deployRig
		edits []rigEdit
		// unregistered is the refusal on a record that names no registry,
		// with --fatline-image named, if any; registered, when set, the one
		// on a record that names it.
		unregistered func(t *testing.T, r *deployRig, named string) string
		registered   func(t *testing.T, r *deployRig) string
	}{
		{"connect, a first deploy", newConnectRig, nil,
			func(t *testing.T, r *deployRig, _ string) string {
				lb, fl := costs(t, r)
				return fmt.Sprintf(msgConnectCostYes, lb, fl)
			},
			func(t *testing.T, r *deployRig) string {
				lb, fl := costs(t, r)
				return fmt.Sprintf(msgConnectCostYes, lb, fl)
			}},
		{"connect, a resume", newConnectRig, []rigEdit{resumed, withMaterial},
			func(*testing.T, *deployRig, string) string { return msgConnectResumeYes },
			func(*testing.T, *deployRig) string { return msgConnectResumeYes }},
		{"redeploy", newRedeployRig, nil,
			func(t *testing.T, r *deployRig, named string) string {
				if named == "" {
					return fmt.Sprintf(msgRedeployYes, describeRedeploy(prodName, deployedImage(r.meta(t)), imageDecision{
						component: components.FatLine, action: plan.ImagePush, unregistered: true, art: components.Artifact{Manifest: sha(tagDigest)},
					}))
				}
				change := describeRedeploy(prodName, deployedImage(r.meta(t)), imageDecision{action: plan.ImageNamed, target: named})
				return fmt.Sprintf(msgRedeployYes, change)
			}, nil},
	} {
		for _, named := range []string{"", testNamedImage} {
			for _, registry := range []bool{false, true} {
				for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
					what := fmt.Sprintf("%s, --fatline-image given %t, a registry named %t, %s", row.name, named != "", registry, m3b8cModeName(mode))
					t.Run(what, func(t *testing.T) {
						edits := slices.Clone(row.edits)
						if !registry {
							edits = append(edits, m3b8t2hUnregistered)
						}
						r := row.rig(t, edits...)
						var flags []string
						if named != "" {
							flags = []string{"--fatline-image", named}
						}
						before := r.files(t)
						_, _, err := r.run(t, mode, flags...)
						var ue *usageError
						if !errors.As(err, &ue) || exitCodeOf(err) != 2 {
							t.Fatalf("%s with no terminal = %s (exit %d); want a usage error, exit 2", what, m3b8dSaid(r.dir, err), exitCodeOf(err))
						}
						switch {
						case !registry:
							if want := row.unregistered(t, r, named); err.Error() != want || !strings.HasSuffix(err.Error(), consentSuffix) {
								t.Errorf("%s with no terminal = %s; want %q, ending with the plan's route", what, m3b8dSaid(r.dir, err), want)
							}
						default:
							if !strings.HasSuffix(err.Error(), ", or --plan and then --confirm <digest>") {
								t.Errorf("%s with no terminal = %s; want it to end with the plan's route, %q", what, m3b8dSaid(r.dir, err), consentSuffix)
							}
							if row.registered != nil && err.Error() != row.registered(t, r) {
								t.Errorf("%s with no terminal = %s; want %q", what, m3b8dSaid(r.dir, err), row.registered(t, r))
							}
						}
						if r.writers+len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
							t.Errorf("%s with no terminal asked for its writer %d times, ensured %d registries, pushed %d, built %d and applied %d",
								what, r.writers, len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied))
						}
						sameFiles(t, what, before, r.files(t))
					})
				}
			}
		}
	}
}

// ADR 0024 M3b.8 (decision 5): --yes is the writer's consent, given on the
// command line, and opens the writer at the start, ConsentYes, before the
// plan reads the registry, as it always did; and a reconnect and --status,
// which ask nothing, still open no writer and need no answer, with no
// terminal in either mode. --status beside --yes (or -y) is accepted as
// --status alone (fix round 2, TS-3): --yes answers a question --status
// never asks, and only --plan and --confirm, which it has no plan for, are
// refused beside it.
func TestM3b8cYesOpensTheWriterAtTheStart(t *testing.T) {
	for _, dr := range deployRigs() {
		t.Run(dr.name, func(t *testing.T) {
			r := dr.rig(t)
			kinds := m3b8cConsents(t, r)
			opened := countProviderOpens(r)
			openedAtWriter := -1
			r.onWriter = func() { openedAtWriter = *opened }
			if _, errb, err := r.run(t, output.ModeJSON, "--yes"); err != nil {
				t.Fatalf("%s --yes: %v\n%s", dr.name, err, errb)
			}
			if !slices.Equal(*kinds, []devicekey.ConsentKind{devicekey.ConsentYes}) || openedAtWriter != 0 || *opened == 0 {
				t.Errorf("%s --yes asked for its writer with %v, after %d provider opens; want once, ConsentYes, before the registry",
					dr.name, *kinds, openedAtWriter)
			}
		})
	}
	for _, flags := range [][]string{nil, {"--status"}, {"--status", "--yes"}, {"--status", "-y"}} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(fmt.Sprintf("connect %q, a connected instance, ", flags)+m3b8cModeName(mode), func(t *testing.T) {
				r := newConnectRig(t, reconnected)
				if _, errb, err := r.run(t, mode, flags...); err != nil {
					t.Fatalf("connect %q with no terminal and no answer: %v\n%s", flags, err, errb)
				}
				if r.writers != 0 || r.dials != 1 {
					t.Errorf("connect %q asked for its writer %d times and dialled %d; want none, and one dial", flags, r.writers, r.dials)
				}
			})
		}
	}
}

// ADR 0024 M3b.8 (decision 5, departure 3): connect's first deploy and
// resume and redeploy call Google with the installer's key, so on a record
// whose writer is on the certificate route they are refused in
// googleAPIRefused's words before anything of the writer is asked for
// (since ADR 0024 M3b.9 googlePlanRefused's, the M3b.11 words of a plan's
// Google reads):
// under --yes, which would open the writer at the start, and in a terminal,
// where a break-glass --fatline-image would otherwise deploy FatLine alone
// as the federated writer after its question. Nothing is asked, read with
// the installer's key, ensured, pushed or applied.
func TestM3b8cGoogleIsRefusedBeforeTheWriter(t *testing.T) {
	for _, row := range []struct {
		name  string
		rig   func(t *testing.T) *deployRig
		flags []string
	}{
		{"connect --yes", func(t *testing.T) *deployRig { return newConnectRig(t, onTheCertificateRoute) }, []string{"--yes"}},
		{"connect --yes, a resume", func(t *testing.T) *deployRig { return newConnectRig(t, onTheCertificateRoute, resumed) }, []string{"--yes"}},
		{"connect --fatline-image in a terminal", func(t *testing.T) *deployRig { return newConnectRig(t, onTheCertificateRoute) },
			[]string{"--fatline-image", testNamedImage}},
		{"redeploy --yes", func(t *testing.T) *deployRig { return newRedeployRig(t, onTheCertificateRoute) }, []string{"--yes"}},
		{"redeploy --fatline-image in a terminal", func(t *testing.T) *deployRig { return newRedeployRig(t, onTheCertificateRoute) },
			[]string{"--fatline-image", testNamedImage}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			r := row.rig(t)
			r.in = func(*testing.T) io.Reader { return strings.NewReader("y\ny\n") }
			opened := countProviderOpens(r)
			reads := observeConfigReads(t)
			_, errb, err := r.run(t, output.ModeHuman, row.flags...)
			if err == nil || err.Error() != googlePlanFromM3b11Prod || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("%s on the certificate route = %v (kind %s); want %q, credential_missing", row.name, err, kindOf(classified(err)), googlePlanFromM3b11Prod)
			}
			if r.writers != 0 || *opened != 0 || strings.Contains(errb, "[y/N]") {
				t.Errorf("%s asked for its writer %d times, opened the provider %d times, and asked: %q", row.name, r.writers, *opened, printable(errb))
			}
			if len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
				t.Errorf("%s ensured, pushed, built or applied", row.name)
			}
			if slices.Contains(reads(), installerKeyPath(r.dir, prodName)) {
				t.Errorf("%s read credentials.yaml", row.name)
			}
		})
	}
}

// m3b8cResolveCounter is a mirroring builder that counts the tags it is
// asked to resolve.
type m3b8cResolveCounter struct {
	*fakeMirror
	resolved int
}

func (m *m3b8cResolveCounter) Resolve(ctx context.Context, ref, user, pass string) (string, error) {
	m.resolved++
	return m.fakeMirror.Resolve(ctx, ref, user, pass)
}

// ADR 0024 M3b.8 (decision 5), and since M3b.9 (N2): toolchain is no longer
// refused on the certificate route before it resolves a tag: its ensure and
// pushes are the federated writer's, after the writer's consent. Settling
// comes first, and writes nothing: a tag it was given is resolved against the
// source registry, anonymously, once, and refused with the digest it resolves
// to, a usage error, exit 2, with no terminal and no --yes, mirroring nothing
// and opening no provider; its report, which reads the record alone, still
// answers.
func TestM3b8cToolchainSettlesATagBeforeItAsks(t *testing.T) {
	dir := googleRouteRecord(t, config.RouteCertificate)
	m := &m3b8cResolveCounter{fakeMirror: &fakeMirror{}}
	c := withFlags(t, &toolchainCommand{}, "--builder", "cgr.dev/chainguard/kaniko:latest")
	c.newBuilder = func(func(string)) mirroringBuilder { return m }
	env, _ := testEnv(dir, output.ModeJSON)
	err := c.Run(t.Context(), env, []string{"atlas"})
	if err == nil || !strings.Contains(err.Error(), "is a tag, not a digest") || exitCodeOf(err) != 2 {
		t.Errorf("toolchain --builder <tag> on the certificate route = %v (exit %d); want the tag refused, exit 2", err, exitCodeOf(err))
	}
	if m.resolved != 1 || len(m.mirrored) != 0 {
		t.Errorf("toolchain resolved %d tags and mirrored %d images; want the one tag resolved, nothing mirrored", m.resolved, len(m.mirrored))
	}
	env, out := testEnv(dir, output.ModeJSON)
	if err := withFlags(t, &toolchainCommand{}, []string{}...).Run(t.Context(), env, []string{"atlas"}); err != nil || !strings.Contains(out.String(), `"instance":"atlas"`) {
		t.Errorf("toolchain's report on the certificate route = %v, %q; want it printed", err, out)
	}
}
