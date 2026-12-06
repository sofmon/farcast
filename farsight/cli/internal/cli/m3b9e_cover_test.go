package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, fix round 1 (F2): coverage review round 1 found missing
// (Q-4). Every other deploy test hands the deployer a fake opener, which
// records a role source's kind and consent and never resolves it, so the
// directory and the record a deploy's call site gives the writer's source
// were never checked: writerSource's eager gate is the route alone. Here
// each deploy runs through the real opener (defaultProviderOpener), which
// resolves both of its sources as production does.
//
// No failure message here quotes a path, an email, a key or a token: what
// a command said is shown through printable.

// m3b9eCoverStep is one step a deploy took of its Google identity, in the
// order it took them.
type m3b9eCoverStep struct {
	// what is "open" (the provider seam, with its role source), "key" (the
	// writer's key read on the Google-made-key route, installerKeyRead),
	// "planck" (planck's factory) or "ensure" (the registry's ensure).
	what string
	// source is the role source of an "open", and the identity and
	// consent of a "key".
	source m3b9aOpen
	// at is planck's open an "ensure" was made on, and a "planck" step's
	// own, counted from 0.
	at int
	// ok, for a "key", is that the key read is the instance's own (the
	// command's config directory and the instance's name); for a "planck",
	// that planck was handed a token source and nothing else.
	ok bool
}

// m3b9eCoverJournal is every step of one run.
type m3b9eCoverJournal struct {
	mu    sync.Mutex
	steps []m3b9eCoverStep
}

func (j *m3b9eCoverJournal) add(s m3b9eCoverStep) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.steps = append(j.steps, s)
}

func (j *m3b9eCoverJournal) got() []m3b9eCoverStep {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.steps)
}

// m3b9eCoverProvider is one of planck's opens: the rig's fakeProvider, its
// registry ensures journalled as made on this open.
type m3b9eCoverProvider struct {
	*fakeProvider
	j  *m3b9eCoverJournal
	at int
}

func (p *m3b9eCoverProvider) EnsureRegistry(ctx context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	p.j.add(m3b9eCoverStep{what: "ensure", at: p.at})
	return p.fakeProvider.EnsureRegistry(ctx, spec)
}

// m3b9eCoverOpener registers a planck provider for this test, whose factory
// journals each open and refuses a config that carries a key, no token
// source, or ambient credentials (S8d), as m3b9cPlanck's does, and answers
// fp; and returns the provider seam a deploy is given: the real opener,
// defaultProviderOpener, with the record's provider read as the one
// registered, each open journalled with its role source first.
func m3b9eCoverOpener(t *testing.T, j *m3b9eCoverJournal, fp *fakeProvider) providerOpener {
	t.Helper()
	name := fmt.Sprintf("m3b9e-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	var mu sync.Mutex
	made := 0
	planck.Register(name, func(cfg planck.Config) (planck.Provider, error) {
		mu.Lock()
		at := made
		made++
		mu.Unlock()
		ok := len(cfg.Credentials) == 0 && cfg.Tokens != nil && !cfg.Ambient
		j.add(m3b9eCoverStep{what: "planck", at: at, ok: ok})
		if !ok {
			return nil, errors.New("test: planck was opened with something other than a role's token source")
		}
		return &m3b9eCoverProvider{fakeProvider: fp, j: j, at: at}, nil
	})
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		j.add(m3b9eCoverStep{what: "open", source: m3b9aOpen{src.Kind(), src.Consent().Kind()}})
		m := *meta
		m.Provider = name
		return defaultProviderOpener(&m, src)
	}
}

// m3b9eCoverKeyReads journals, for the rest of the test, each read of the
// installer's key as the writer on the Google-made-key route
// (installerKeyRead, told before the file is read): its identity, its
// consent's kind, and whether it is name's key in dir.
func m3b9eCoverKeyReads(t *testing.T, j *m3b9eCoverJournal, dir config.Dir, name string) {
	t.Helper()
	prev := installerKeyRead
	installerKeyRead = func(r clusterRef) {
		var kind roleSourceKind
		if r.Identity == kube.Writer {
			kind = sourceWriter
		}
		j.add(m3b9eCoverStep{what: "key", source: m3b9aOpen{kind, r.Consent.Kind()}, ok: r.Dir == dir && r.Meta != nil && r.Meta.Name == name})
	}
	t.Cleanup(func() { installerKeyRead = prev })
}

// m3b9eCoverGoogleKey writes a key of Google's shape (installKeyJSON) into
// name's credentials.yaml in dir, in place of the rig's stand-in, which
// kube.TokenSourceFor would refuse when the real opener resolves a source.
func m3b9eCoverGoogleKey(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	b, err := installKeyJSON()
	if err != nil {
		t.Fatal("the test key could not be made")
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(b)}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
}

// m3b9eCoverDeploy is one deploy's fixture on the Google-made-key route, its
// registry recorded: the config directory, the instance, the fake provider
// planck's opens answer (the rig's own, whose ensure answers the recorded
// registry), and its run under --yes with the provider seam given.
type m3b9eCoverDeploy struct {
	dir  config.Dir
	name string
	fp   *fakeProvider
	run  func(t *testing.T, open providerOpener) error
}

// m3b9eCoverDeploys are the four commands that deploy one of FarCast's own
// components, each on its rig's fixture.
func m3b9eCoverDeploys() []struct {
	name  string
	setup func(t *testing.T) m3b9eCoverDeploy
} {
	deploy := func(rig func(t *testing.T, edits ...rigEdit) *deployRig) func(t *testing.T) m3b9eCoverDeploy {
		return func(t *testing.T) m3b9eCoverDeploy {
			r := rig(t)
			return m3b9eCoverDeploy{dir: r.dir, name: prodName, fp: r.fp, run: func(t *testing.T, open providerOpener) error {
				r.configure = func(d *fatlineDeployer) { d.openProvider = open }
				_, _, err := r.run(t, output.ModeJSON, "--yes")
				return err
			}}
		}
	}
	return []struct {
		name  string
		setup func(t *testing.T) m3b9eCoverDeploy
	}{
		{"connect, a first deploy", deploy(newConnectRig)},
		{"redeploy", deploy(newRedeployRig)},
		{"kernel deploy", func(t *testing.T) m3b9eCoverDeploy {
			r := newKernelRig(t, nil)
			return m3b9eCoverDeploy{dir: r.dir, name: writeName, fp: r.fp, run: func(t *testing.T, open providerOpener) error {
				c := r.cmd(t, "--yes")
				c.deployer.openProvider = open
				env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
				return c.Run(t.Context(), env, []string{writeName})
			}}
		}},
		{"storage deploy", func(t *testing.T) m3b9eCoverDeploy {
			r := newStorageRig(t, nil)
			return m3b9eCoverDeploy{dir: r.dir, name: writeName, fp: r.fp, run: func(t *testing.T, open providerOpener) error {
				c := r.cmd(t, "--yes")
				c.deployer.openProvider = open
				env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
				return c.Run(t.Context(), env, []string{writeName})
			}}
		}},
	}
}

// ADR 0024 M3b.9, decisions 1 and 2, through the real opener (fix round 1,
// Q-4): each command that deploys one of FarCast's own components (connect's
// first deploy, redeploy, kernel deploy, storage deploy), under --yes, on
// the Google-made-key route, on a record that names its registry, opens two
// providers, each through defaultProviderOpener, which resolves its role
// source: the plan's (sourcePlan) for its reads, then the writer's
// (sourceWriter, ConsentYes). planck is handed a token source and no key for
// both. The writer's source resolves once, by reading the installer's key as
// the writer, with ConsentYes, the instance's own key (the command's config
// directory and the record's name), after the plan's provider opened; and
// the registry's ensure is made on the writer's provider alone. So a deploy
// call site that built the writer's source from another directory or record
// is seen: its key read is another's, and the ensure fails after the yes.
func TestM3b9eEveryDeploysWriterSourceIsResolvedAfterThePlans(t *testing.T) {
	for _, row := range m3b9eCoverDeploys() {
		t.Run(row.name, func(t *testing.T) {
			d := row.setup(t)
			m3b9eCoverGoogleKey(t, d.dir, d.name)
			j := &m3b9eCoverJournal{}
			m3b9eCoverKeyReads(t, j, d.dir, d.name)
			if err := d.run(t, m3b9eCoverOpener(t, j, d.fp)); err != nil {
				t.Errorf("%s --yes through the real opener = %s; want it done", row.name, printable(err.Error()))
			}
			steps := j.got()
			var opens []m3b9aOpen
			var keys []m3b9eCoverStep
			var ensures []int
			plancks, planAt, writerAt, planStep, keyStep := 0, -1, -1, -1, -1
			last := m3b9aOpen{}
			for i, s := range steps {
				switch s.what {
				case "open":
					opens = append(opens, s.source)
					last = s.source
				case "planck":
					plancks++
					if !s.ok {
						t.Errorf("%s handed planck's open %d something other than a token source alone", row.name, s.at)
					}
					switch last.kind {
					case sourcePlan:
						planAt, planStep = s.at, i
					case sourceWriter:
						writerAt = s.at
					}
				case "key":
					keys = append(keys, s)
					keyStep = i
				case "ensure":
					ensures = append(ensures, s.at)
				}
			}
			plan, writer := m3b9aOpen{sourcePlan, 0}, m3b9aOpen{sourceWriter, devicekey.ConsentYes}
			if !slices.Equal(opens, []m3b9aOpen{plan, writer}) {
				t.Errorf("%s opened the provider as %v; want %v", row.name, opens, []m3b9aOpen{plan, writer})
			}
			if plancks != 2 {
				t.Errorf("%s opened planck %d times; want twice, the plan's provider and the writer's", row.name, plancks)
			}
			switch {
			case len(keys) != 1 || keys[0].source != writer:
				t.Errorf("%s read the installer's key as %v; want once, as the writer with --yes's consent (%v)", row.name, keys, writer)
			case !keys[0].ok:
				t.Errorf("%s resolved the writer's source from another instance's key than its own", row.name)
			case planStep < 0 || keyStep < planStep:
				t.Errorf("%s resolved the writer's source (step %d) before the plan's provider opened (step %d)", row.name, keyStep, planStep)
			}
			if writerAt < 0 || !slices.Equal(ensures, []int{writerAt}) {
				t.Errorf("%s ensured the registry on planck's opens %v; want once, on the writer's (%d), not the plan's (%d)", row.name, ensures, writerAt, planAt)
			}
		})
	}
}
