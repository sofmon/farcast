package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, builder B: a record that names no image registry has a
// plan, with a registry to be created (decision 3); no plan ensures a
// registry, in any mode (decision 4); the ensure after consent creates it,
// and every image the plan decided is pushed and deployed under the prefix
// it answers.

// m3b9bMade is the registry the fake ensure answers in these tests: a
// prefix no record or fixture names, so an image under it was rebased onto
// the ensure's answer, and under no other. An ensure's answer is checked
// against what it asked for before it is recorded (ensureRegistryAs,
// answeredAsAsked), so a fake ensure answers it as m3b9bMadeAs names it.
var m3b9bMade = &planck.Registry{
	Ref:    planck.RegistryRef{Name: "farcast-made", Location: "us-central1"},
	Prefix: "us-central1-docker.pkg.dev/proj-made/farcast-made",
	Puller: "serviceAccount:1234-compute@developer.gserviceaccount.com",
}

// m3b9bMadeAs is m3b9bMade as an ensure of name's registry answers it: the
// repository named for the instance, as planck's Google adapter names it
// (farcast-<name>), in the instance's location, under m3b9bMade's prefix,
// which no record or fixture names.
func m3b9bMadeAs(name string) *planck.Registry {
	r := *m3b9bMade
	r.Ref.Name = registryNamePrefix + name
	return &r
}

// m3b9bUnregistered clears a deploy rig's recorded registry.
var m3b9bUnregistered = recorded(func(m *config.InstanceMetadata) { m.Registry = nil })

// m3b9bRun is one run of a command that deploys one of FarCast's own
// components on a record that names no registry, against fakes: the
// provider (its ensure answering m3b9bMade), the builder and the cluster.
type m3b9bRun struct {
	stdout, stderr string
	err            error
	fp             *fakeProvider
	fb             *fakeBuilder
	fc             *fakeCluster
	writers        int
	meta           *config.InstanceMetadata
	// opens is each provider open of the run, by its role source's kind
	// and consent.
	opens []m3b9aOpen
}

// m3b9bDeployer is one of the five commands that deploy one of FarCast's
// own components, on a record that names no registry: rig builds its
// fixture, and the run it returns runs it on that fixture as often as a
// test asks, with the flags given and stdin in (no terminal when nil), its
// deployer changed by configure (nothing when nil) on every run before its
// provider opens are logged. components are the components it deploys,
// whose deploy records a run writes.
type m3b9bDeployer struct {
	name       string
	components []components.Component
	rig        func(t *testing.T, configure func(*fatlineDeployer)) func(t *testing.T, in io.Reader, mode output.Mode, flags ...string) m3b9bRun
}

func m3b9bDeployers(t *testing.T) []m3b9bDeployer {
	t.Helper()
	fatline := []components.Component{components.FatLine, components.Shrike}
	deploy := func(name string, rig func(t *testing.T, edits ...rigEdit) *deployRig, edits ...rigEdit) m3b9bDeployer {
		return m3b9bDeployer{name: name, components: fatline, rig: func(t *testing.T, configure func(*fatlineDeployer)) func(*testing.T, io.Reader, output.Mode, ...string) m3b9bRun {
			r := rig(t, append(slices.Clone(edits), m3b9bUnregistered)...)
			r.fp.registry = m3b9bMadeAs(prodName)
			return func(t *testing.T, in io.Reader, mode output.Mode, flags ...string) m3b9bRun {
				t.Helper()
				r.in = nil
				if in != nil {
					r.in = func(*testing.T) io.Reader { return in }
				}
				log := &m3b9aOpens{}
				r.configure = func(d *fatlineDeployer) {
					if configure != nil {
						configure(d)
					}
					d.openProvider = log.wrap(d.openProvider)
				}
				stdout, stderr, err := r.run(t, mode, flags...)
				return m3b9bRun{stdout: stdout, stderr: stderr, err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: r.writers, meta: r.meta(t), opens: log.got()}
			}
		}}
	}
	kernel := m3b9bDeployer{name: "kernel deploy", components: []components.Component{components.TechnoCore},
		rig: func(t *testing.T, configure func(*fatlineDeployer)) func(*testing.T, io.Reader, output.Mode, ...string) m3b9bRun {
			r := newKernelRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			r.fp.registry = m3b9bMadeAs(writeName)
			writers := 0
			r.onWriter = func() { writers++ }
			return func(t *testing.T, in io.Reader, mode output.Mode, flags ...string) m3b9bRun {
				t.Helper()
				env, out, errb := testEnvBoth(r.dir, mode)
				if in != nil {
					env.In = in
				}
				log := &m3b9aOpens{}
				c := r.cmd(t, flags...)
				if configure != nil {
					configure(&c.deployer)
				}
				c.deployer.openProvider = log.wrap(c.deployer.openProvider)
				err := c.Run(t.Context(), env, []string{writeName})
				meta, _ := r.dir.LoadInstanceMetadata(writeName)
				return m3b9bRun{stdout: out.String(), stderr: errb.String(), err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: writers, meta: meta, opens: log.got()}
			}
		}}
	storage := m3b9bDeployer{name: "storage deploy", components: []components.Component{components.Datasphered},
		rig: func(t *testing.T, configure func(*fatlineDeployer)) func(*testing.T, io.Reader, output.Mode, ...string) m3b9bRun {
			r := newStorageRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			r.fp.registry = m3b9bMadeAs(writeName)
			return func(t *testing.T, in io.Reader, mode output.Mode, flags ...string) m3b9bRun {
				t.Helper()
				env, out, errb := testEnvBoth(r.dir, mode)
				if in != nil {
					env.In = in
				}
				log := &m3b9aOpens{}
				c := r.cmd(t, flags...)
				if configure != nil {
					configure(&c.deployer)
				}
				c.deployer.openProvider = log.wrap(c.deployer.openProvider)
				err := c.Run(t.Context(), env, []string{writeName})
				meta, _ := r.dir.LoadInstanceMetadata(writeName)
				return m3b9bRun{stdout: out.String(), stderr: errb.String(), err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: r.writers, meta: meta, opens: log.got()}
			}
		}}
	ai := m3b9bDeployer{name: "ai deploy", components: []components.Component{components.AllThing},
		rig: func(t *testing.T, configure func(*fatlineDeployer)) func(*testing.T, io.Reader, output.Mode, ...string) m3b9bRun {
			r := newAIRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			r.fp.registry = m3b9bMadeAs(writeName)
			return func(t *testing.T, in io.Reader, mode output.Mode, flags ...string) m3b9bRun {
				t.Helper()
				env, out, errb := testEnvBoth(r.dir, mode)
				if in != nil {
					env.In = in
				}
				log := &m3b9aOpens{}
				c := r.cmd(t, flags...)
				if configure != nil {
					configure(&c.deployer)
				}
				c.deployer.openProvider = log.wrap(c.deployer.openProvider)
				err := c.Run(t.Context(), env, []string{writeName})
				meta, _ := r.dir.LoadInstanceMetadata(writeName)
				return m3b9bRun{stdout: out.String(), stderr: errb.String(), err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: r.writers, meta: meta, opens: log.got()}
			}
		}}
	return []m3b9bDeployer{
		deploy("connect, a first deploy", newConnectRig),
		deploy("connect, a resume", newConnectRig, resumed, withMaterial),
		deploy("redeploy", newRedeployRig),
		kernel,
		storage,
		ai,
	}
}

// m3b9bSourceBuild makes a deployer a farcast built from source, run in a
// farcast checkout with a Go found: every component it deploys is built
// from the checkout and pushed (rules 3 and 6), nothing carried.
func m3b9bSourceBuild(d *fatlineDeployer) {
	asSourceBuild(d, "dev")
	d.findSource = func(string) (string, error) { return "/checkouts/farcast", nil }
	d.findToolchain = fakeToolchain
}

// m3b9bPlan is the plan run printed under --plan, decoded.
func m3b9bPlan(t *testing.T, name string, run func(*testing.T, io.Reader, output.Mode, ...string) m3b9bRun, flags ...string) (plan.Document, plan.Bound, m3b9bRun) {
	t.Helper()
	got := run(t, nil, output.ModeJSON, append([]string{"--plan"}, flags...)...)
	if got.err != nil {
		t.Fatalf("%s --plan with no registry recorded: %s\n%s", name, printable(got.err.Error()), printable(got.stderr))
	}
	doc := printedDocument(t, []byte(got.stdout))
	return doc, decodedBound(t, doc), got
}

// Decision 3: on a record that names no image registry, every command that
// deploys one of FarCast's own components plans it (M3b.8 refused the plan,
// msgNoRegistryRecorded): its registry facts state the ensure of the
// registry to be created, by location and name, and the push of each image
// it decides, named under that location and name, each digest-shaped and
// bound into the digest; the plan's notice says the registry is created,
// and the images pushed to it, after the yes; and nothing is looked up,
// ensured or written, the writer never opened. Kernel deploy's, storage
// deploy's and ai deploy's plans render their workloads over the planned image.
func TestM3b9bAPlanOfARecordWithNoRegistryCreatesIt(t *testing.T) {
	for _, d := range m3b9bDeployers(t) {
		t.Run(d.name, func(t *testing.T) {
			_, b, run := m3b9bPlan(t, d.name, d.rig(t, nil))
			if registryPrefix(run.meta) != "" {
				t.Fatalf("%s --plan recorded the registry %q", d.name, registryPrefix(run.meta))
			}
			base := registryTarget(run.meta)
			var actions []string
			pushed := 0
			for _, f := range b.Facts {
				switch f := f.(type) {
				case plan.CloudFact:
					if f.Service != plan.CloudArtifactRegistry {
						continue
					}
					actions = append(actions, f.Action)
					switch f.Action {
					case plan.CloudCreateRepository, plan.CloudSetPullGrant:
						if f.Target != base {
							t.Errorf("%s's %s names %q; want the registry to be created, %q", d.name, f.Action, f.Target, base)
						}
					case plan.CloudPushImage:
						pushed++
						if !strings.HasPrefix(f.Target, base+"/system/") || !strings.Contains(f.Target, "@sha256:") {
							t.Errorf("%s pushes %q; want an image under %s/system/, by digest", d.name, f.Target, base)
						}
					}
				case plan.ImageFact:
					if f.Action != plan.ImagePush || !strings.HasPrefix(f.Target, base+"/system/") {
						t.Errorf("%s decided %s's image %s %q; want push, under %s", d.name, f.Component, f.Action, f.Target, base)
					}
				}
			}
			if len(actions) < 3 || actions[0] != plan.CloudCreateRepository || actions[1] != plan.CloudSetPullGrant || pushed == 0 {
				t.Errorf("%s's registry facts are %v; want the ensure, then the pushes", d.name, actions)
			}
			notice := fmt.Sprintf(msgRegistryToCreate, run.meta.Name, base)
			if !slices.ContainsFunc(b.Facts, func(f plan.Fact) bool { n, ok := f.(plan.NoticeFact); return ok && n.Text == notice }) {
				t.Errorf("%s's plan carries no notice %q", d.name, notice)
			}
			if len(run.fp.ensured)+len(run.fb.resolved)+len(run.fb.embedded)+len(run.fb.built)+len(run.fc.applied)+run.writers != 0 {
				t.Errorf("%s --plan ensured %d, looked up %v, pushed %d, built %d, applied %d and opened the writer %d times; want none of it",
					d.name, len(run.fp.ensured), run.fb.resolved, len(run.fb.embedded), len(run.fb.built), len(run.fc.applied), run.writers)
			}
		})
	}
}

// m3b9bApplied is every image run told the cluster to run: each "image: "
// line of the streams it applied, unquoted.
func m3b9bApplied(run m3b9bRun) []string {
	var images []string
	for _, stream := range run.fc.applied {
		for line := range strings.Lines(string(stream)) {
			if ref, ok := strings.CutPrefix(strings.TrimSpace(line), "image: "); ok {
				images = append(images, strings.Trim(ref, `"'`))
			}
		}
	}
	return images
}

// m3b9bImagesUnder fails t unless every image run pushed or built went to a
// repository under prefix, and every image the cluster was told to run is
// under it (decision 3, departure 12): a decision the ensure did not rebase
// names the planned location and name, which is no reference.
func m3b9bImagesUnder(t *testing.T, what string, run m3b9bRun, prefix string) {
	t.Helper()
	under := func(ref string) bool { return strings.HasPrefix(ref, prefix+"/system/") }
	for _, o := range run.fb.embedded {
		if !under(o.Ref) {
			t.Errorf("%s pushed %q; want it under the ensured registry %s", what, o.Ref, prefix)
		}
	}
	for _, o := range run.fb.built {
		if !under(o.Repository) {
			t.Errorf("%s built into %q; want it under the ensured registry %s", what, o.Repository, prefix)
		}
	}
	images := m3b9bApplied(run)
	for _, ref := range images {
		if !under(ref) {
			t.Errorf("%s applied the image %q; want it under the ensured registry %s", what, ref, prefix)
		}
	}
	if len(images) == 0 || len(run.fb.embedded)+len(run.fb.built) == 0 {
		t.Errorf("%s applied %d images and pushed or built %d; want the planned images pushed and deployed", what, len(images), len(run.fb.embedded)+len(run.fb.built))
	}
}

// Decision 3 (and the review's N1): the plan made with a registry to be
// created is carried out under the registry the ensure answers. Each of
// the six deployers (connect's first deploy and resume, redeploy, kernel
// deploy, storage deploy, ai deploy) is run as a release farcast, pushing the images
// it carries, under --confirm of its digest and under --yes; and as a
// farcast built from source, building every image it deploys, under
// --confirm of its digest. Each run ensures the registry once, after
// consent, as the writer, records the prefix the ensure answered, and every
// image it pushes (PushEmbedded's reference) or builds (BuildAndPush's
// repository; a source build's run builds at least one, and pushes no
// carried image), every image it tells the cluster to run, and the deploy
// record and provenance it writes for each component it deploys
// (deployRecordOf: FatLine's recorded digest, Shrike's, the kernel's,
// the keyholder's and AllThing's image, and SystemImages' entry where there is one) are
// under that prefix: never the planned location and name, which is no
// image reference. --confirm's recomputed plan has the digest --plan
// printed. Since ADR 0024 M3b.11 the plan opens no provider for a registry
// to be created (departure 8), and the ensure and the pushes open one, the
// writer's, with the consent the command's writer opened with (decision 2).
func TestM3b9bTheUnregisteredPlanIsCarriedOutUnderTheEnsuredRegistry(t *testing.T) {
	for _, d := range m3b9bDeployers(t) {
		for _, row := range []struct {
			answer string
			source bool
		}{{"--confirm", false}, {"--yes", false}, {"--confirm", true}} {
			what := d.name + " " + row.answer
			var configure func(*fatlineDeployer)
			if row.source {
				what, configure = d.name+", a source build, "+row.answer, m3b9bSourceBuild
			}
			t.Run(what, func(t *testing.T) {
				rig := d.rig(t, configure)
				flags := []string{"--yes"}
				if row.answer == "--confirm" {
					doc, _, _ := m3b9bPlan(t, d.name, rig)
					flags = []string{"--confirm", doc.Digest}
				}
				run := rig(t, nil, output.ModeJSON, flags...)
				if run.err != nil {
					t.Fatalf("%s with no registry recorded: %s\n%s", what, printable(run.err.Error()), printable(run.stderr))
				}
				consent := devicekey.ConsentYes
				if row.answer == "--confirm" {
					consent = devicekey.ConsentConfirmed
				}
				if want := []m3b9aOpen{{sourceWriter, consent}}; !slices.Equal(run.opens, want) {
					t.Errorf("%s opened the provider as %v; want %v", what, run.opens, want)
				}
				if len(run.fp.ensured) != 1 || registryPrefix(run.meta) != m3b9bMade.Prefix {
					t.Errorf("%s ensured %d times and recorded %q; want one ensure, %q recorded", what, len(run.fp.ensured), registryPrefix(run.meta), m3b9bMade.Prefix)
				}
				if len(run.fb.resolved) != 0 {
					t.Errorf("%s looked up %v; want nothing looked up in a registry the plan created", what, run.fb.resolved)
				}
				if row.source && (len(run.fb.built) == 0 || len(run.fb.embedded) != 0) {
					t.Errorf("%s built %d images and pushed %d carried ones; want its images built, none carried", what, len(run.fb.built), len(run.fb.embedded))
				}
				m3b9bImagesUnder(t, what, run, m3b9bMade.Prefix)
				for _, c := range d.components {
					if got := deployRecordOf(run.meta, c.Name); !strings.HasPrefix(got, m3b9bMade.Prefix+"/") {
						t.Errorf("%s recorded %s's deployed image as %q; want it under the ensured registry %s", what, c.Name, got, m3b9bMade.Prefix)
					}
					if rec, ok := run.meta.SystemImages[c.Name]; ok && !strings.HasPrefix(rec.Image, m3b9bMade.Prefix+"/") {
						t.Errorf("%s recorded %s's provenance as %q; want it under the ensured registry %s", what, c.Name, rec.Image, m3b9bMade.Prefix)
					}
				}
			})
		}
	}
}

// Decision 3 with a named image (rule 1), which no run pushes: kernel
// deploy --technocore-image, storage deploy --datasphered-image and ai
// deploy --allthing-image, on a record that names no registry, under --confirm of the digest their
// --plan printed with the same image and under --yes, each succeed, open
// the plan's role source and then the writer's, with the consent the
// command's writer opened with, ensure the registry once and record the
// prefix the ensure answered (m3b9bMade's), push and build nothing, and
// tell the cluster to run the named image as given, at least once and no
// other image; the component's deploy record (deployRecordOf) and its
// SystemImages entry name that image as given, not rebased onto the
// ensured registry, the entry's origin named.
func TestM3b9bANamedImageOnAnUnregisteredRecordIsDeployedAsGivenAndTheRegistryEnsured(t *testing.T) {
	named := map[string]struct{ flag, image string }{
		"kernel deploy":  {"--technocore-image", namedKernelImage},
		"storage deploy": {"--datasphered-image", namedKeyholderImage},
		"ai deploy":      {"--allthing-image", namedAllThingImage},
	}
	rows := 0
	for _, d := range m3b9bDeployers(t) {
		n, ok := named[d.name]
		if !ok {
			continue
		}
		for _, answer := range []string{"--confirm", "--yes"} {
			rows++
			what := d.name + " " + n.flag + ", " + answer
			t.Run(what, func(t *testing.T) {
				rig := d.rig(t, nil)
				flags, consent := []string{"--yes", n.flag, n.image}, devicekey.ConsentYes
				if answer == "--confirm" {
					doc, _, _ := m3b9bPlan(t, d.name, rig, n.flag, n.image)
					flags, consent = []string{"--confirm", doc.Digest, n.flag, n.image}, devicekey.ConsentConfirmed
				}
				run := rig(t, nil, output.ModeJSON, flags...)
				if run.err != nil {
					t.Fatalf("%s with no registry recorded = %s\n%s", what, m3b9dSaid(run.err), printable(run.stderr))
				}
				if want := []m3b9aOpen{{sourceWriter, consent}}; !slices.Equal(run.opens, want) {
					t.Errorf("%s opened the provider as %v; want %v", what, run.opens, want)
				}
				if len(run.fp.ensured) != 1 || registryPrefix(run.meta) != m3b9bMade.Prefix {
					t.Errorf("%s ensured %d times and recorded %q; want one ensure, %q recorded",
						what, len(run.fp.ensured), printable(registryPrefix(run.meta)), m3b9bMade.Prefix)
				}
				if len(run.fb.embedded)+len(run.fb.built) != 0 {
					t.Errorf("%s pushed %d images and built %d; want none, its image named", what, len(run.fb.embedded), len(run.fb.built))
				}
				images := m3b9bApplied(run)
				if len(images) == 0 {
					t.Errorf("%s told the cluster to run no image; want %q", what, n.image)
				}
				for _, ref := range images {
					if ref != n.image {
						t.Errorf("%s told the cluster to run %q; want the named image as given, %q", what, printable(ref), n.image)
					}
				}
				for _, c := range d.components {
					if got := deployRecordOf(run.meta, c.Name); got != n.image {
						t.Errorf("%s recorded %s's deployed image as %q; want the named image as given, %q", what, c.Name, printable(got), n.image)
					}
					if rec := run.meta.SystemImages[c.Name]; rec.Image != n.image || rec.Origin != config.OriginNamed {
						t.Errorf("%s recorded %s's provenance as %q, origin %q; want the named image as given, %q, origin %q",
							what, c.Name, printable(rec.Image), printable(rec.Origin), n.image, config.OriginNamed)
					}
				}
			})
		}
	}
	if rows != 6 {
		t.Errorf("ran %d rows; want 6, kernel deploy's, storage deploy's and ai deploy's, each under --confirm and --yes", rows)
	}
}

// Decision 3: a source build planned under a registry to be created is
// built into the registry the ensure answered, and deployed from it.
func TestM3b9bAnUnregisteredSourceBuildIsPushedToTheEnsuredRegistry(t *testing.T) {
	r := newRedeployRig(t, m3b9bUnregistered)
	r.fp.registry = m3b9bMadeAs(prodName)
	r.configure = func(d *fatlineDeployer) {
		asSourceBuild(d, "dev")
		d.findSource = func(string) (string, error) { return "/checkouts/farcast", nil }
	}
	stdout, stderr, err := r.run(t, output.ModeJSON, "--yes")
	if err != nil {
		t.Fatalf("redeploy --yes, a source build, with no registry recorded: %s\n%s", printable(err.Error()), printable(stderr))
	}
	run := m3b9bRun{stdout: stdout, stderr: stderr, fp: r.fp, fb: r.fb, fc: r.fc, meta: r.meta(t)}
	if len(r.fb.built) != 2 || len(r.fb.embedded) != 0 {
		t.Fatalf("built %d and pushed %d; want both images built", len(r.fb.built), len(r.fb.embedded))
	}
	m3b9bImagesUnder(t, "redeploy --yes, a source build", run, m3b9bMade.Prefix)
	if got := r.meta(t).SystemImages[components.FatLine.Name]; !strings.HasPrefix(got.Image, m3b9bMade.Prefix+"/") || got.Origin != config.OriginDevelopment {
		t.Errorf("FatLine's provenance is %q, origin %q; want a development build under %s", got.Image, got.Origin, m3b9bMade.Prefix)
	}
}

// Decision 3: --confirm recomputes the plan on the record it finds. A
// registry recorded after the plan was made changes its facts: the
// comparison refuses it plan_changed, before the writer opens, with nothing
// ensured, pushed or applied.
func TestM3b9bARegistryRecordedAfterThePlanChangesIt(t *testing.T) {
	for _, d := range []struct {
		name string
		rig  func(t *testing.T, edits ...rigEdit) *deployRig
	}{{"connect", newConnectRig}, {"redeploy", newRedeployRig}} {
		t.Run(d.name, func(t *testing.T) {
			r := d.rig(t, m3b9bUnregistered)
			digest := r.plan(t).Digest
			if _, err := r.dir.UpdateInstanceMetadata(prodName, func(m *config.InstanceMetadata) error {
				recordRegistry(m, m3b9bMade)
				return nil
			}); err != nil {
				t.Fatal(m3b9dSaid(err))
			}
			_, _, err := r.run(t, output.ModeJSON, "--confirm", digest)
			if kindOf(classified(err)) != kindPlanChanged {
				t.Errorf("%s --confirm after a registry was recorded = %v; want plan_changed", d.name, m3b9dSaid(err))
			}
			if len(r.fp.ensured)+len(r.fb.embedded)+len(r.fc.applied)+r.writers != 0 {
				t.Errorf("%s ensured %d, pushed %d, applied %d and opened the writer %d times", d.name, len(r.fp.ensured), len(r.fb.embedded), len(r.fc.applied), r.writers)
			}
		})
	}
}

// Decisions 3 and 4: on every interactive path the plan's notice is said
// before the question, and no registry is ensured before it: connect's
// first deploy and redeploy in a terminal, kernel deploy and storage deploy
// on the granted path (the plan read as the reader) and on the summary path
// (no reader route: the notice is in the record-only summary). Answered no,
// nothing is ensured, pushed or applied, and the writer never opens.
func TestM3b9bTheRegistryToCreateIsSaidBeforeTheQuestionAndNothingIsEnsured(t *testing.T) {
	// Each row's run answers no to its first question, atQ set to the
	// ensures made when it is read.
	deploy := func(rig func(t *testing.T, edits ...rigEdit) *deployRig) func(t *testing.T, atQ *int) m3b9bRun {
		return func(t *testing.T, atQ *int) m3b9bRun {
			setInteractive(t, true)
			r := rig(t, m3b9bUnregistered)
			r.in = func(*testing.T) io.Reader { return m3b8cAnswering("n\n", func() { *atQ = len(r.fp.ensured) }) }
			stdout, stderr, err := r.run(t, output.ModeHuman)
			return m3b9bRun{stdout: stdout, stderr: stderr, err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: r.writers, meta: r.meta(t)}
		}
	}
	kernel := func(summary bool) func(t *testing.T, atQ *int) m3b9bRun {
		return func(t *testing.T, atQ *int) m3b9bRun {
			r := newKernelRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			writers := 0
			r.onWriter = func() { writers++ }
			setInteractive(t, true)
			env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = m3b8cAnswering("n\n", func() { *atQ = len(r.fp.ensured) })
			err := r.cmd(t).Run(t.Context(), env, []string{writeName})
			after, _ := r.dir.LoadInstanceMetadata(writeName)
			return m3b9bRun{stdout: out.String(), stderr: errb.String(), err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: writers, meta: after}
		}
	}
	storage := func(summary bool) func(t *testing.T, atQ *int) m3b9bRun {
		return func(t *testing.T, atQ *int) m3b9bRun {
			r := newStorageRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			setInteractive(t, true)
			env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = m3b8cAnswering("n\n", func() { *atQ = len(r.fp.ensured) })
			err := r.cmd(t).Run(t.Context(), env, []string{writeName})
			after, _ := r.dir.LoadInstanceMetadata(writeName)
			return m3b9bRun{stdout: out.String(), stderr: errb.String(), err: err, fp: r.fp, fb: r.fb, fc: r.fc, writers: r.writers, meta: after}
		}
	}
	for _, row := range []struct {
		name     string
		question string
		run      func(t *testing.T, atQ *int) m3b9bRun
	}{
		{"connect, a first deploy", "Provision it and connect?", deploy(newConnectRig)},
		{"redeploy", "Re-apply FatLine's workload now?", deploy(newRedeployRig)},
		{"kernel deploy, the granted path", "Deploy it?", kernel(false)},
		{"kernel deploy, the summary path", "Deploy it?", kernel(true)},
		{"storage deploy, the granted path", "Deploy it?", storage(false)},
		{"storage deploy, the summary path", "Deploy it?", storage(true)},
	} {
		t.Run(row.name, func(t *testing.T) {
			atQ := -1
			run := row.run(t, &atQ)
			if run.err == nil && !strings.Contains(run.stderr, "Aborted.") {
				t.Fatalf("%s answered no: no error and no \"Aborted.\"\n%s", row.name, printable(run.stderr))
			}
			if registryPrefix(run.meta) != "" {
				t.Fatalf("%s answered no recorded the registry %q", row.name, registryPrefix(run.meta))
			}
			notice := terminalText(fmt.Sprintf(msgRegistryToCreate, run.meta.Name, registryTarget(run.meta)))
			at, question := strings.Index(run.stderr, notice), strings.Index(run.stderr, row.question)
			if at < 0 || question < 0 || at > question {
				t.Errorf("%s said the notice at %d and the question at %d; want the notice before the question:\n%s", row.name, at, question, printable(run.stderr))
			}
			if atQ != 0 || len(run.fp.ensured)+len(run.fb.embedded)+len(run.fb.built)+len(run.fc.applied)+run.writers != 0 {
				t.Errorf("%s ensured %d registries by its question and %d in all, pushed %d, built %d, applied %d and opened the writer %d times; want none of it",
					row.name, atQ, len(run.fp.ensured), len(run.fb.embedded), len(run.fb.built), len(run.fc.applied), run.writers)
			}
		})
	}
}

// Decision 3, departure 5: the break-glass narrows. On a record that names
// no registry, --fatline-image (without --embedded) no longer deploys
// FatLine alone when the registry cannot be had: the plan still decides
// Shrike's image, pushed to the registry to be created, and an ensure that
// fails after consent stops the command before anything is pushed or
// applied, with no "Continuing:" line and nothing recorded; and the plan's
// own refusal (here a missing installer's key, read as the plan's source)
// refuses the command, in its own words, with no break-glass either.
func TestM3b9bTheBreakGlassNeedsARecordedRegistry(t *testing.T) {
	for _, d := range []struct {
		name string
		rig  func(t *testing.T, edits ...rigEdit) *deployRig
	}{{"connect", newConnectRig}, {"redeploy", newRedeployRig}} {
		t.Run(d.name+", the ensure fails after consent", func(t *testing.T) {
			r := d.rig(t, m3b9bUnregistered)
			r.fp.ensureErr = errors.New("permission denied")
			before := r.meta(t)
			_, stderr, err := r.run(t, output.ModeHuman, "--yes", "--fatline-image", testNamedImage)
			if err == nil || !strings.Contains(err.Error(), "permission denied") || !strings.HasSuffix(err.Error(), "; nothing was pushed or deployed") {
				t.Fatalf("%s --fatline-image --yes with the ensure failing = %v; want the ensure's refusal, nothing pushed or deployed", d.name, m3b9dSaid(err))
			}
			if len(r.fp.ensured) != 1 || len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
				t.Errorf("%s ensured %d, pushed %d, built %d and applied %d; want the one ensure and nothing else", d.name,
					len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied))
			}
			for _, line := range []string{"Continuing:", "deploying FatLine alone"} {
				if strings.Contains(stderr, line) {
					t.Errorf("%s said %q:\n%s", d.name, line, printable(stderr))
				}
			}
			after := r.meta(t)
			if after.FatLineDeployed != before.FatLineDeployed || deployedImage(after) != deployedImage(before) || registryPrefix(after) != "" {
				t.Errorf("%s recorded deployed=%t, image %q and registry %q", d.name, after.FatLineDeployed, deployedImage(after), registryPrefix(after))
			}
		})
		// Since ADR 0024 M3b.11 a plan reads nothing for a registry to be
		// created (departure 8), so no read of it can fail into the
		// break-glass path: with no installer's key here, the plan is made,
		// and the registry is ensured after consent, as the writer.
		t.Run(d.name+", no installer's key here", func(t *testing.T) {
			r := d.rig(t, m3b9bUnregistered)
			m3b8t1gNoInstallerKey(t, r.dir, prodName)
			_, stderr, err := r.run(t, output.ModeHuman, "--yes", "--fatline-image", testNamedImage)
			if err != nil {
				t.Fatalf("%s --fatline-image --yes with no installer's key = %s", d.name, m3b9dSaid(err))
			}
			if strings.Contains(stderr, "Continuing:") || len(r.fp.ensured) != 1 {
				t.Errorf("%s took the break-glass path, or ensured %d registries\n%s", d.name, len(r.fp.ensured), printable(stderr))
			}
		})
	}
}

// Decision 3, since ADR 0024 M3b.11 (E6): on the certificate route a plan
// whose registry is recorded or to be created is computed, its Google reads
// the reader's: --plan of connect's first deploy, of connect's resume (a
// bootstrap that deployed FatLine and stopped before its carrier, its mTLS
// material saved) and of redeploy prints a plan, opening the provider as
// the plan's source alone where the record names a registry the reader was
// granted, and nothing where it names none; nothing is ensured, the writer
// never opens, and prod's credentials.yaml is never read. --confirm of
// another plan's digest is refused at the comparison, plan_changed, with
// the same reads and nothing more.
func TestM3b9bTheCertificateRoutePlansAsTheReader(t *testing.T) {
	for _, d := range []struct {
		name  string
		rig   func(t *testing.T, edits ...rigEdit) *deployRig
		edits []rigEdit
	}{
		{"connect", newConnectRig, nil},
		{"connect, a resume", newConnectRig, []rigEdit{resumed, withMaterial}},
		{"redeploy", newRedeployRig, nil},
	} {
		for _, registry := range []bool{false, true} {
			for _, answer := range [][]string{{"--plan"}, {"--confirm", sampleDigest}} {
				t.Run(fmt.Sprintf("%s %s, a registry recorded %t", d.name, answer[0], registry), func(t *testing.T) {
					edits := append(slices.Clone(d.edits), onTheCertificateRoute)
					if !registry {
						edits = append(edits, m3b9bUnregistered)
					}
					r := d.rig(t, edits...)
					useCertificateSeams(t, kubetest.NewFederation(t))
					var opened []roleSourceKind
					r.configure = func(dep *fatlineDeployer) {
						open := dep.openProvider
						dep.openProvider = func(m *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
							opened = append(opened, src.Kind())
							return open(m, src)
						}
					}
					reads := observeConfigReads(t)
					_, _, err := r.run(t, output.ModeJSON, answer...)
					switch {
					case answer[0] == "--plan" && err != nil:
						t.Fatalf("%s --plan on the certificate route = %s; want a plan", d.name, m3b9dSaid(err))
					case answer[0] == "--confirm" && (err == nil || kindOf(classified(err)) != kindPlanChanged):
						t.Fatalf("%s --confirm of another digest on the certificate route = %s; want plan_changed", d.name, m3b9dSaid(err))
					}
					want := []roleSourceKind{sourcePlan}
					if !registry {
						want = nil
					}
					if !slices.Equal(opened, want) {
						t.Errorf("%s opened the provider as %v; want %v", d.name, opened, want)
					}
					if len(r.fp.ensured)+r.writers != 0 || readsCredentials(r.dir, prodName, reads()) {
						t.Errorf("%s ensured %d, opened the writer %d times, or read credentials.yaml", d.name, len(r.fp.ensured), r.writers)
					}
				})
			}
		}
	}
}

// Decision 3, the unit, since ADR 0024 M3b.11: planRegistry on a record
// that names no registry is a registry to be created with no provider
// opened, its base registryTarget's, on either writer route; one that
// names a registry the reader was granted opens the provider as the plan's
// source; one whose reader may not read it is unread, opening nothing.
func TestM3b9bPlanRegistryOfARecordWithNoRegistry(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		for _, registry := range []bool{false, true} {
			dir, meta := m3b9aRecord(t, route)
			useCertificateSeams(t, kubetest.NewFederation(t))
			if !registry {
				meta.Registry = nil
			}
			env, _ := testEnv(dir, output.ModeJSON)
			var opened []roleSourceKind
			d := &fatlineDeployer{openProvider: func(_ *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
				opened = append(opened, src.Kind())
				return &fakeProvider{}, nil
			}}
			g, err := planGoogleFor(dir, meta, kube.Reader, roleConsent{}, resourceRepository)
			if err != nil {
				t.Fatalf("planGoogleFor: %s", m3b9dSaid(err))
			}
			reg, err := d.planRegistry(context.Background(), env, meta.Name, meta, g)
			what := fmt.Sprintf("planRegistry with the writer on %s, a registry recorded %t", route, registry)
			switch {
			case err != nil:
				t.Fatalf("%s = %s", what, m3b9dSaid(err))
			case !registry && (!reg.create || reg.registry != nil || reg.base != registryTarget(meta) || reg.provider != nil || len(opened) != 0):
				t.Errorf("%s is %+v, opening %v; want a registry to be created under %q, nothing opened", what, reg, opened, registryTarget(meta))
			case !registry && reg.toCreateNotice(meta) != fmt.Sprintf(msgRegistryToCreate, meta.Name, registryTarget(meta)):
				t.Errorf("%s's notice is %q", what, reg.toCreateNotice(meta))
			case registry && (reg.create || reg.unread || reg.provider == nil || !slices.Equal(opened, []roleSourceKind{sourcePlan})):
				t.Errorf("%s is %+v, opening %v; want the recorded registry, the provider opened as the plan's source", what, reg, opened)
			}
		}
	}
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	meta.Reader.Repository = ""
	env, _ := testEnv(dir, output.ModeJSON)
	d := &fatlineDeployer{openProvider: func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		t.Error("an unread registry opened the provider")
		return &fakeProvider{}, nil
	}}
	g, err := planGoogleFor(dir, meta, kube.Reader, roleConsent{}, resourceRepository)
	if err != nil || !g.unread() {
		t.Fatalf("guard: a reader not granted the registry does not leave it unread (%v)", err)
	}
	reg, err := d.planRegistry(context.Background(), env, meta.Name, meta, g)
	if err != nil || !reg.unread || reg.provider != nil || reg.registry == nil || reg.registry.Prefix != registryPrefix(meta) {
		t.Errorf("planRegistry of an unread registry = %+v, %s; want it unread, the recorded registry, no provider", reg, m3b9dSaid(err))
	}
}

// m3b9bFailingRegistry is a registry provider whose token mint fails: a
// plan that minted one, or looked anything up, would fail with it.
type m3b9bFailingRegistry struct{ fakeProvider }

func (*m3b9bFailingRegistry) RegistryToken(context.Context) (planck.RegistryToken, error) {
	return planck.RegistryToken{}, errors.New("test: a plan of a registry to be created minted a token")
}

// Decision 3, the unit: under a registry to be created an image is decided
// with nothing minted or looked up. The image this farcast carries is
// pushed, by its carried digest, under the planned location and name, with
// its version tag there; a recorded origin of an image FarCast pushed or
// built is ignored, and said to be, since the record names no registry;
// a named image's record still holds the version-skew guard.
func TestM3b9bDecidingUnderARegistryToBeCreatedLooksNothingUp(t *testing.T) {
	reg := &registryAccess{provider: &m3b9bFailingRegistry{}, create: true, base: "us-central1/" + prodName}
	fb := &fakeBuilder{resolveFn: func(ref string) (string, error) { return "", fmt.Errorf("test: looked up %s", ref) }}
	c := testRedeploy(&fakeProvider{}, fb)
	env, _ := testEnv(config.Dir(t.TempDir()), output.ModeJSON)

	meta := &config.InstanceMetadata{Name: prodName, Region: "us-central1"}
	dec, err := c.decideImage(context.Background(), env, reg, meta)
	repo := reg.base + "/" + components.FatLine.ImagePath
	if err != nil || dec.action != plan.ImagePush || !dec.unregistered || dec.repo != repo ||
		dec.target != repo+"@"+sha(tagDigest) || dec.tagRef != repo+":"+imageTag(testVersion) {
		t.Fatalf("decided %s of %q (target %q, tag %q, unregistered %t), %v; want the carried image pushed under %s", dec.action, dec.repo, dec.target, dec.tagRef, dec.unregistered, m3b9dSaid(err), repo)
	}
	if len(fb.resolved) != 0 {
		t.Errorf("looked up %v", fb.resolved)
	}

	// A recorded origin in a registry: ignored, and said.
	recordFatLine(meta, imageIn("fatline", "1"), config.SystemImage{Origin: config.OriginEmbedded, Go: "go1.27.3", Farcast: "v0.8.0"})
	dec, err = c.decideImage(context.Background(), env, reg, meta)
	ignored := fmt.Sprintf("fatline: ignoring the recorded origin of %s: this instance's record names no image registry", imageIn("fatline", "1"))
	if err != nil || dec.replacesOther || dec.hasProv || !slices.Contains(dec.notices, ignored) {
		t.Errorf("with an embedded origin recorded, decided replacesOther=%t hasProv=%t notices %q, %v; want it ignored, said", dec.replacesOther, dec.hasProv, dec.notices, m3b9dSaid(err))
	}

	// A named image another farcast version deployed: the guard holds.
	named := "registry.example/fatline@" + sha("9")
	recordFatLine(meta, named, config.SystemImage{Origin: config.OriginNamed, Farcast: "v0.8.0"})
	dec, err = c.decideImage(context.Background(), env, reg, meta)
	if err != nil || !dec.replacesOther || dec.skewRefusal(false) == nil {
		t.Errorf("with a named image from another version, decided replacesOther=%t, %v; want the version-skew guard", dec.replacesOther, m3b9dSaid(err))
	}
	if len(fb.resolved) != 0 {
		t.Errorf("looked up %v", fb.resolved)
	}
}

// Decision 3, the unit: a decision planned under a registry to be created
// is rebased onto the prefix the ensure answered, its registry part alone;
// one not under the registry the plan said it would create is refused,
// kind internal, naming no more than the component and the image. A named
// image's decision is returned as it is.
func TestM3b9bRebasingChangesTheRegistryPartAlone(t *testing.T) {
	const base = "us-central1/prod"
	repo := base + "/" + components.FatLine.ImagePath
	dec := imageDecision{component: components.FatLine, action: plan.ImagePush, unregistered: true, repo: repo,
		target: repo + "@" + sha("e"), tagRef: repo + ":v0.9.0", record: config.SystemImage{Image: repo + "@" + sha("e"), Origin: config.OriginEmbedded}}
	got, err := dec.rebased(base, m3b9bMade.Prefix)
	want := m3b9bMade.Prefix + "/" + components.FatLine.ImagePath
	if err != nil || got.repo != want || got.target != want+"@"+sha("e") || got.tagRef != want+":v0.9.0" || got.record.Image != want+"@"+sha("e") || got.unregistered {
		t.Errorf("rebased to %q, %q, %q, %q (unregistered %t), %v; want everything under %s", got.repo, got.target, got.tagRef, got.record.Image, got.unregistered, m3b9dSaid(err), want)
	}
	if got.action != dec.action || got.record.Origin != dec.record.Origin {
		t.Errorf("rebasing changed more than the registry part: %s, origin %q", got.action, got.record.Origin)
	}

	build := imageDecision{component: components.Shrike, action: plan.ImageBuildDevelopment, unregistered: true, repo: base + "/" + components.Shrike.ImagePath}
	if got, err := build.rebased(base, m3b9bMade.Prefix); err != nil || got.repo != m3b9bMade.Prefix+"/"+components.Shrike.ImagePath || got.target != "" {
		t.Errorf("a build rebased to %q, %q, %v", got.repo, got.target, m3b9dSaid(err))
	}
	named := imageDecision{component: components.FatLine, action: plan.ImageNamed, target: testNamedImage}
	if got, err := named.rebased(base, m3b9bMade.Prefix); err != nil || got.target != testNamedImage {
		t.Errorf("a named image rebased to %q, %v; want it as it is", got.target, m3b9dSaid(err))
	}

	for _, bad := range []struct {
		what string
		edit func(d *imageDecision)
	}{
		{"another repository", func(d *imageDecision) { d.repo = "elsewhere/x/" + components.FatLine.ImagePath }},
		{"another component's path", func(d *imageDecision) { d.repo = base + "/" + components.Shrike.ImagePath }},
		{"a target elsewhere", func(d *imageDecision) { d.target = "registry.example/fatline@" + sha("e") }},
		{"a tag past the repository", func(d *imageDecision) { d.tagRef = repo + "x:v0.9.0" }},
		{"a recorded image elsewhere", func(d *imageDecision) { d.record.Image = "registry.example/fatline@" + sha("e") }},
	} {
		d := dec
		bad.edit(&d)
		_, err := d.rebased(base, m3b9bMade.Prefix)
		if err == nil || kindOf(classified(err)) != kindInternal || !strings.HasSuffix(err.Error(), "the registry was ensured, and nothing was pushed or deployed") {
			t.Errorf("a decision with %s rebased: %v; want refused, internal", bad.what, m3b9dSaid(err))
		}
	}
}

// Decision 3: on a record that names no registry the build question, and
// its refusal with no terminal, name where the build goes as the registry
// created after the yes (msgBuildToCreate, pinned word for word, T-10),
// never the planned location and name, which is no repository.
func TestM3b9bTheBuildQuestionNamesTheRegistryCreatedAfterTheYes(t *testing.T) {
	configure := func(d *fatlineDeployer) { d.findSource = func(dir string) (string, error) { return dir, nil } }
	t.Run("no terminal", func(t *testing.T) {
		r := newRedeployRig(t, m3b9bUnregistered)
		r.configure = configure
		_, _, err := r.run(t, output.ModeHuman, "--source", "/work/farcast")
		want := "fatline's image would be compiled from /work/farcast with this machine's Go and pushed to " +
			"the instance's registry, created after the yes; pass --yes to build it, or --plan and then --confirm <digest>"
		if err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("a source build with no terminal and no registry recorded = %q; want %q", m3b9dSaid(err), printable(want))
		}
	})
	t.Run("in a terminal", func(t *testing.T) {
		setInteractive(t, true)
		r := newRedeployRig(t, m3b9bUnregistered)
		r.configure = configure
		r.in = func(*testing.T) io.Reader { return strings.NewReader("n\n") }
		_, stderr, _ := r.run(t, output.ModeHuman, "--source", "/work/farcast")
		if !strings.Contains(stderr, "pushed to the instance's registry, created after the yes, and recorded as operator-built") ||
			strings.Contains(stderr, "us-central1/"+prodName+"/system") {
			t.Errorf("the build question with no registry recorded said:\n%s", printable(stderr))
		}
		if len(r.fp.ensured)+len(r.fb.built) != 0 {
			t.Errorf("a declined build ensured %d and built %d", len(r.fp.ensured), len(r.fb.built))
		}
	})
}

// Decision 5: a command that needs the instance's registry, refused on a
// record that names none, names what creates it: 'farcast connect' on an
// instance not yet connected, and on a connected one, whose reconnect
// creates none since M3b.9, the deploys that do.
func TestM3b9bANeedForTheRegistryNamesWhatCreatesIt(t *testing.T) {
	connected := fmt.Sprintf("run 'farcast redeploy %s', 'farcast kernel deploy %s' or 'farcast storage deploy %s', which creates it after its consent", prodName, prodName, prodName)
	for _, row := range []struct {
		name   string
		setup  func(t *testing.T, dir config.Dir, name string) *config.InstanceMetadata
		remedy string
	}{
		{"not connected", installedInstance, fmt.Sprintf("run 'farcast connect %s' first", prodName)},
		{"a first connect stopped before its carrier", func(t *testing.T, dir config.Dir, name string) *config.InstanceMetadata {
			meta := installedInstance(t, dir, name)
			meta.FatLineDeployed = true
			if err := dir.SaveInstanceMetadata(name, meta); err != nil {
				t.Fatal(m3b9dSaid(err))
			}
			return meta
		}, fmt.Sprintf("run 'farcast connect %s' first", prodName)},
		{"connected", connectedInstance, connected},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			meta := row.setup(t, dir, prodName)
			if got := registryRemedy(prodName, meta); got != row.remedy {
				t.Errorf("registryRemedy = %q; want %q", got, row.remedy)
			}
			want := fmt.Sprintf("instance %q has no image registry recorded; %s", prodName, row.remedy)
			env, _ := testEnv(dir, output.ModeJSON)
			build := withFlags(t, &buildCommand{}, "--repo", "https://github.com/example/repo.git", "--app", "api")
			if err := build.Run(t.Context(), env, []string{prodName}); err == nil || err.Error() != want {
				t.Errorf("build = %v; want %q", m3b9dSaid(err), want)
			}
			run := withFlags(t, &runCommand{})
			if err := run.Run(t.Context(), env, []string{prodName, "https://github.com/example/repo.git"}); err == nil || err.Error() != want {
				t.Errorf("run = %v; want %q", m3b9dSaid(err), want)
			}
		})
	}
}

// Decision 8: yesGetsPast, which names --yes beside a reader gate's
// remedy, follows the writer's Google gate (googleWriterRefused): kernel
// deploy's, storage deploy's, ai deploy's, build's and run's runs as the
// writer get past on the Google-made-key route and, since ADR 0024 M3b.11, the certificate
// route, and on no other.
func TestM3b9bYesGetsPastOnThePlansRoutesAlone(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate, config.RouteUploadedKey, config.RouteNone} {
		_, meta := m3b9aRecord(t, route)
		for _, command := range []string{"kernel deploy", "storage deploy", "ai deploy", "build", "run"} {
			if got, want := yesGetsPast(command, meta), route == config.RouteGoogleMadeKey || route == config.RouteCertificate; got != want {
				t.Errorf("yesGetsPast(%q) with the writer on %s = %t; want %t", command, route, got, want)
			}
		}
	}
}

// Decision 8: the Usage of the commands B changed says what M3b.9 made
// true. No plan ensures a registry before consent, and on a record that
// names none the registry is created after it; a reconnect makes no Google
// call; a plan's Google reads are the reader's since M3b.11, and the
// certificate route passes the writer's gate; and no text still says a run
// ensures the registry first, that a plan
// needs the registry recorded, that a failing ensure is a break-glass, or
// names M3b.9 as a step to come.
func TestM3b9bTheUsageSaysTheRegistryIsCreatedAfterConsent(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, row := range []struct {
		name string
		cmd  Command
		says []string
	}{
		{"connect", &connectCommand{}, []string{
			"The registry's ensure and the pushes are the writer's, made only after the yes",
			"So on a record whose writer is on neither of those two routes they are refused before the writer opens",
			"A record that names no registry is planned with one to be created",
			"A reconnect makes no Google call: on a record that names no registry it says so",
			"on a record that names no registry it plans the registry's creation and reads none",
		}},
		{"redeploy", &redeployCommand{}, []string{
			"On an instance that records no registry it plans one to be created",
			"so on a record whose writer is on neither of those two routes a redeploy is refused before the writer opens",
			"on an instance that records no registry it is no step at all",
			"on a record that names no registry it plans the registry's creation and reads none",
		}},
		{"kernel deploy", &kernelDeployCommand{}, []string{
			"the registry is created only once the deploy is confirmed, in every run, before anything is pushed",
			"Unless the writer is on the Google-made-key or the certificate route, every run but --plan and --confirm is refused before anything is opened",
		}},
		{"storage deploy", &storageDeployCommand{}, []string{
			"after the bucket, the keyring, the keyholder's ServiceAccount and any bucket grant, before anything is pushed",
			"Unless the writer is on the Google-made-key or the certificate route, every run but --plan and --confirm is refused before anything is opened",
		}},
		{"ai deploy", &aiDeployCommand{}, []string{
			"the registry is created only once the deploy is confirmed, in every run, before anything is pushed",
			"Unless the writer is on the Google-made-key or the certificate route, every run but --plan and --confirm is refused before anything is opened",
		}},
		{"build", &buildCommand{}, []string{"Unless the writer is on the Google-made-key or the certificate route, every run but --plan and --confirm is refused before anything is opened"}},
		{"run", &runCommand{}, []string{"Unless the writer is on the Google-made-key or the certificate route, every run but --plan is refused before anything is opened or fetched"}},
	} {
		usage := flat(row.cmd.Usage())
		for _, want := range row.says {
			if !strings.Contains(usage, want) {
				t.Errorf("%s's Usage does not say %q:\n%s", row.name, want, usage)
			}
		}
		for _, gone := range []string{"M3b.9", "M3b.11", "with the installer's key", "ensures it first", "It needs the registry recorded",
			"none recorded and its ensure failing", "the registry ensure alone", "an interactive one before it asks"} {
			if strings.Contains(usage, gone) {
				t.Errorf("%s's Usage still says %q", row.name, gone)
			}
		}
	}
}

// Decision 3, since ADR 0024 M3b.11 (E6): kernel deploy's, storage
// deploy's and ai deploy's plans on the certificate route, on a record that names no
// registry, plan the registry's creation, as on the Google-made-key route:
// --plan prints the plan, and --confirm of another digest is refused at the
// comparison, plan_changed, each having read the cluster as the reader,
// with the provider never opened, nothing ensured or looked up and
// credentials.yaml never read.
func TestM3b9bTheCertificateRoutePlansKernelAndStorageDeploysUnregistered(t *testing.T) {
	for _, tc := range []struct{ name, shape string }{
		{"kernel deploy", "the carried image"},
		{"storage deploy", "the recorded bucket"},
		{"ai deploy", "a first deploy"},
	} {
		row := planCommandNamed(t, tc.name, tc.shape)
		t.Run(row.String(), func(t *testing.T) {
			fx := r5PlanFixture(t, row)
			m3b8t1gNoRegistry(t, fx.dir, writeName)
			reads := observeConfigReads(t)
			for _, answer := range [][]string{{"--plan"}, {"--confirm", zeroDigest}} {
				run := r5RunPlan(t, fx, row, nil, answer...)
				r5ReadAsTheReader(t, row.String()+" "+answer[0], fx, run)
				switch {
				case answer[0] == "--plan" && run.err != nil:
					t.Errorf("%s --plan refused (kind %s)", row, kindOf(classified(run.err)))
				case answer[0] == "--confirm" && kindOf(classified(run.err)) != kindPlanChanged:
					t.Errorf("%s --confirm of another digest refused with kind %s; want plan_changed", row, kindOf(classified(run.err)))
				}
			}
			if row.fakes.opened+len(row.fakes.provider.ensured)+len(row.fakes.builder.resolved) != 0 || readsCredentials(fx.dir, writeName, reads()) {
				t.Errorf("%s opened the provider %d times, ensured %d, looked up %v, or read credentials.yaml",
					row, row.fakes.opened, len(row.fakes.provider.ensured), row.fakes.builder.resolved)
			}
		})
	}
}

// Decision 3 (recorded): on a record that names no registry, storage
// deploy's ensure runs after the bucket and keyring mint and the keyholder's
// ServiceAccount, so an ensure that fails after consent leaves those in
// place and its refusal names them; nothing is pushed, and no keyholder is
// deployed or recorded.
func TestM3b9bStorageDeploysEnsureFailingNamesWhatWasWritten(t *testing.T) {
	r := newStorageRig(t, nil)
	m3b8t1gNoRegistry(t, r.dir, writeName)
	r.fp.ensureErr = errors.New("permission denied")
	_, _, err := r.run(t, "--yes")
	if err == nil || !strings.Contains(err.Error(), "permission denied; nothing was pushed or deployed") ||
		!strings.Contains(err.Error(), "the keyholder's ServiceAccount "+keyholderAccount+" was applied") {
		t.Fatalf("storage deploy --yes with the ensure failing = %v; want the ensure's refusal, naming what was written", m3b9dSaid(err))
	}
	if len(r.fp.ensured) != 1 || len(r.fb.embedded)+len(r.fb.built) != 0 {
		t.Errorf("ensured %d, pushed %d and built %d; want the one ensure and nothing pushed", len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built))
	}
	r.accountOnly(t)
}
