package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// testRedeploy wires every cloud-touching seam to a fake, so no redeploy test
// can open a cloud provider, reach a registry, or build an image by accident —
// the same containment testConnect gives the command it shares that machinery
// with.
func testRedeploy(p planck.Provider, b imageBuilder) *redeployCommand {
	c := newRedeployCommand()
	c.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		return p, nil
	}
	c.newBuilder = func(func(string)) imageBuilder { return b }
	c.findSource = func(string) (string, error) {
		return "", errors.New("no farcast checkout at or above the working directory")
	}
	c.findToolchain = fakeToolchain
	asRelease(&c.fatlineDeployer, nil)
	c.newReader = neverPublished
	return c
}

// neverPublished is the reader of an instance on which nothing was ever public.
func neverPublished(clusterRef) (publicReader, error) { return &fakeCluster{}, nil }

// recordRunningImage puts a digest into local state as the one the cluster was
// last told to run, so a redeploy has a "previous" to report against.
func recordRunningImage(t *testing.T, dir config.Dir, name, ref string) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal(err)
	}
	recordDeployedImage(meta, ref)
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
}

// TestRedeployRefusesAnInstanceThatWasNeverConnected: redeploy replaces a
// workload, it does not create one. An instance with no carrier and no trust
// root needs connect's bootstrap — including the cost gate that guards it — so
// the refusal has to name that command rather than quietly doing its job.
func TestRedeployRefusesAnInstanceThatWasNeverConnected(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	installedInstance(t, dir, name)

	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{name})
	if err == nil {
		t.Fatal("redeployed an instance that was never connected")
	}
	if !strings.Contains(err.Error(), "farcast connect prod") {
		t.Errorf("err = %v, want it to direct the operator to connect", err)
	}
	if len(fc.applied) != 0 {
		t.Fatal("nothing may be applied to an instance with no deployment")
	}
	if exists, _ := dir.InstanceMTLSExists(name); exists {
		t.Error("redeploy minted an identity; only connect may create a trust root")
	}
}

// TestRedeployRefusesADeletingInstance mirrors connect: an instance on its way
// out is not a thing to push new code into.
func TestRedeployRefusesADeletingInstance(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	meta := connectedInstance(t, dir, name)
	meta.Status = config.InstanceDeleting
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}

	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{name})
	if err == nil || !strings.Contains(err.Error(), "being released") {
		t.Fatalf("err = %v, want the being-released refusal", err)
	}
	if len(fc.applied) != 0 {
		t.Fatal("must not apply to an instance being released")
	}
}

// TestRedeployDeploysAnExplicitImageAsGiven: an operator-named reference is what
// the cluster is told to run, with no preflight and no registry lookup — the
// same contract connect gives --fatline-image.
func TestRedeployDeploysAnExplicitImageAsGiven(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	meta := connectedInstance(t, dir, name)
	// Its registry recorded, as a connect records it: Shrike's image is
	// looked up there (ADR 0024 M3b.9: a record that names none has no
	// lookups to make).
	recordRegistry(meta, derivedRegistry(registrySpec(meta)))
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}

	const explicit = "registry.example/fatline@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	fc := &fakeCluster{}
	fb := &fakeBuilder{}
	c := testRedeploy(&fakeProvider{}, fb)
	c.assumeYes = true
	c.fatlineImage = explicit
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if len(fc.applied) != 1 || !bytes.Contains(fc.applied[0], []byte(explicit)) {
		t.Fatalf("the supplied image was not deployed:\n%s", fc.applied)
	}
	if got := onlyFatline(fb.resolved); len(got) != 0 || len(onlyFatline(refsOf(fb.built))) != 0 {
		t.Fatalf("an explicit --fatline-image must not preflight or build it: resolved=%v built=%v", got, fb.built)
	}
	// The sidecar is a separate image that --fatline-image does not name.
	if len(shrikeRefs(fb.resolved)) == 0 {
		t.Errorf("the Shrike sidecar's image was never resolved: %v", fb.resolved)
	}
	meta, _ = dir.LoadInstanceMetadata(name)
	if deployedImage(meta) != explicit {
		t.Fatalf("recorded image = %q, want the deployed reference", deployedImage(meta))
	}
}

// TestRedeployDeploysThePreflightedDigest: the default reference is the
// instance's own registry, deployed pinned by digest, and the carrier is left
// exactly as it was — no external IP is waited for, so no load balancer is
// re-provisioned and nothing new becomes billable.
func TestRedeployDeploysThePreflightedDigest(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	// Its registry recorded, as connect records it: the one ensure is the
	// plan's own, after consent (ADR 0023 M2.6, A23-24).
	meta := connectedInstance(t, dir, name)
	recordRegistry(meta, derivedRegistry(registrySpec(meta)))
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	const previous = "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline@sha256:" +
		"0000000000000000000000000000000000000000000000000000000000000000"
	recordRunningImage(t, dir, name, previous)

	fc := &fakeCluster{}
	fp := &fakeProvider{}
	fb := &fakeBuilder{}
	c := testRedeploy(fp, fb)
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, out := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatalf("redeploy: %v", err)
	}

	want := instanceImageRef(name)
	if got := onlyFatline(fb.resolved); len(got) != 1 || got[0] != want {
		t.Fatalf("preflighted %v, want [%s] derived from the instance registry", got, want)
	}
	if len(fb.built) != 0 || len(fb.embedded) != 0 {
		t.Fatal("a tag that already holds the carried image must not be built or pushed")
	}
	if fb.user != "oauth2accesstoken" || fb.pass != "tok" {
		t.Errorf("preflight used %q/%q, want the minted registry token", fb.user, fb.pass)
	}
	if len(fp.ensured) != 1 {
		t.Fatalf("EnsureRegistry called %d times, want 1 (the idempotent ensure, after consent)", len(fp.ensured))
	}
	pinned := pinnedRef(want, tagDigest)
	if len(fc.applied) != 1 || !bytes.Contains(fc.applied[0], []byte(pinned)) {
		t.Fatalf("deploy did not carry the digest-pinned image %s:\n%s", pinned, fc.applied)
	}
	if fc.rollouts != 1 {
		t.Errorf("RolloutStatus called %d times, want 1", fc.rollouts)
	}
	if fc.ipCalls != 0 {
		t.Error("redeploy waited for an external IP; the carrier is connect's and must not be re-provisioned")
	}

	meta, _ = dir.LoadInstanceMetadata(name)
	if deployedImage(meta) != pinned {
		t.Fatalf("recorded image = %q, want the newly deployed digest", deployedImage(meta))
	}
	if meta.Carrier == nil || meta.Carrier.Endpoint != "192.0.2.10:8443" {
		t.Fatalf("the carrier was disturbed: %+v", meta.Carrier)
	}
	for _, want := range []string{"redeployed FatLine to \"prod\"", previous, pinned, "(unchanged)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output does not report %q:\n%s", want, out.String())
		}
	}
}

// TestRedeployBuildsTheImageWhenTheRegistryHasNone: the redeploy path is the
// build path too, so a fix that only exists in the local checkout can be rolled
// out without a separate push step.
func TestRedeployBuildsTheImageWhenTheRegistryHasNone(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)

	fc := &fakeCluster{}
	fb := &fakeBuilder{resolveErr: image.ErrNotFound}
	var askedFor string
	c := testRedeploy(&fakeProvider{}, fb)
	c.assumeYes = true
	c.sourceDir = "/checkouts/farcast"
	c.findSource = func(dir string) (string, error) { askedFor = dir; return "/checkouts/farcast", nil }
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatalf("redeploy: %v", err)
	}

	if askedFor != "/checkouts/farcast" {
		t.Errorf("--source was not passed to the checkout lookup: %q", askedFor)
	}
	// Two images: the boundary and its co-scheduled monitor.
	if len(fb.built) != 2 {
		t.Fatalf("BuildAndPush called %d times, want fatline + shrike", len(fb.built))
	}
	opts := fb.built[0]
	if opts.SourceDir != "/checkouts/farcast" || opts.Package != "./fatline/cmd/fatline" ||
		opts.Repository != pinnedRepository(instanceImageRef(name)) || opts.BinaryPath != "/fatline" {
		t.Fatalf("build options = %+v", opts)
	}
	pushed := pinnedRef(opts.Repository, "b")
	if len(fc.applied) != 1 || !bytes.Contains(fc.applied[0], []byte(pushed)) {
		t.Fatalf("deploy did not carry the pushed digest %s:\n%s", pushed, fc.applied)
	}
	meta, _ := dir.LoadInstanceMetadata(name)
	if deployedImage(meta) != pushed {
		t.Fatalf("pushed digest not recorded: %q", deployedImage(meta))
	}
}

// TestRedeployReappliesAnUnchangedImage is the case the command exists for: the
// live Phase 2 Part B failure was a workload-*template* defect (an mTLS Secret
// the container could not read) with the image byte-identical. A redeploy that
// no-opped on a matching digest would be useless for exactly that, so the apply
// must still happen — and the report must say plainly that the image did not
// change.
func TestRedeployReappliesAnUnchangedImage(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)
	pinned := pinnedRef(instanceImageRef(name), tagDigest) // what the version tag holds: the carried image
	recordRunningImage(t, dir, name, pinned)

	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, out := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if len(fc.applied) != 1 || !bytes.Contains(fc.applied[0], []byte(pinned)) {
		t.Fatalf("an unchanged digest must still be re-rendered and re-applied; applies=%d", len(fc.applied))
	}
	if fc.rollouts != 1 {
		t.Errorf("RolloutStatus called %d times, want 1 — the re-applied workload must be waited for", fc.rollouts)
	}
	if !strings.Contains(out.String(), "unchanged; the workload template was re-applied") {
		t.Errorf("output does not say the image was unchanged:\n%s", out.String())
	}
	meta, _ := dir.LoadInstanceMetadata(name)
	if deployedImage(meta) != pinned {
		t.Fatalf("recorded image = %q, want it to stay the deployed digest", deployedImage(meta))
	}
}

// TestRedeployNonInteractiveRequiresYes: the consent gate is not about cost, but
// it is still consent — an unattended session that never asked for the change
// must not get it, and the refusal has to name what it would have changed and
// both routes that need no terminal: --yes, and --plan then --confirm (ADR
// 0023 M2.6, A23-16). The images were decided, and nothing was pushed. The
// record names its registry: a run with no terminal and no --yes ensures
// none (ADR 0024 M3b.8), and decides its images from the one recorded.
func TestRedeployNonInteractiveRequiresYes(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	meta := connectedInstance(t, dir, name)
	recordRegistry(meta, derivedRegistry(registrySpec(meta)))
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	const previous = "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline@sha256:" +
		"0000000000000000000000000000000000000000000000000000000000000000"
	recordRunningImage(t, dir, name, previous)

	fc := &fakeCluster{}
	fb := &fakeBuilder{resolveFn: notFoundForTags} // the plan pushes both images
	c := testRedeploy(&fakeProvider{}, fb)         // assumeYes stays false; env is non-interactive
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{name})
	var ue *usageError
	if !errors.As(err, &ue) {
		t.Fatalf("err=%v, want a usageError (change not confirmed, non-interactive)", err)
	}
	want := "this replaces the image \"prod\" runs: " + previous + " → " + pinnedRef(instanceImageRef(name), tagDigest) +
		"; pass --yes to confirm, or --plan and then --confirm <digest>"
	if err.Error() != want || exitCodeOf(err) != 2 {
		t.Errorf("usage error %q (exit %d); want %q, naming the change and both routes", err, exitCodeOf(err), want)
	}
	if len(fc.applied) != 0 || len(fb.embedded)+len(fb.built) != 0 {
		t.Fatalf("applied %d, pushed %d and built %d without confirmation", len(fc.applied), len(fb.embedded), len(fb.built))
	}
	meta, _ = dir.LoadInstanceMetadata(name)
	if deployedImage(meta) != previous {
		t.Fatalf("recorded image = %q, want it untouched by a refused redeploy", deployedImage(meta))
	}
}

// A redeploy with no terminal and no --yes, on a record that names no
// registry, is refused as one on a record that names a registry is (ADR
// 0024 M3b.9; M3b.8's fix round 2, Q7, refused it from the record alone, and
// fix round 3, U4, named --yes alone): since M3b.9 its plan is made, with a
// registry to be created, so the refusal is msgRedeployYes, naming the
// change and the plan's route, exit 2. The change names the image this
// farcast carries by its path and digest, in the registry created after the
// yes, or with --fatline-image that image. The plan read the record and the
// installer's key, as the plan's source (sourcePlan), and opened its
// provider once, but looked nothing up: nothing is in a registry not yet
// created. It says nothing of a registry it lacks but the plan's notice (no
// "Warning:" and no "Continuing:" line), and neither ensures the registry,
// records one, opens the writer, pushes, builds nor applies.
func TestRedeployWithNoTerminalAndNoRegistryNamesThePlan(t *testing.T) {
	const name = "prod"
	for _, explicit := range []string{"", testNamedImage} {
		t.Run(fmt.Sprintf("--fatline-image %q", explicit), func(t *testing.T) {
			setInteractive(t, false)
			dir := config.Dir(t.TempDir())
			connectedInstance(t, dir, name)
			before := treeFiles(t, string(dir))
			p := &fakeProvider{}
			fb := &fakeBuilder{resolveFn: notFoundForTags}
			c := testRedeploy(p, fb)
			c.fatlineImage = explicit
			writers := 0
			c.newCluster = func(clusterRef) (clusterApplier, error) { writers++; return &fakeCluster{}, nil }
			var opened []roleSourceKind
			open := c.openProvider
			c.openProvider = func(m *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
				opened = append(opened, src.Kind())
				return open(m, src)
			}
			env, _, errb := testEnvBoth(dir, output.ModeHuman)
			err := c.Run(context.Background(), env, []string{name})
			change := fmt.Sprintf("this redeploys %q with system/fatline@%s in %s; local state does not record what it runs today", name, sha(tagDigest), msgBuildToCreate)
			if explicit != "" {
				meta, lerr := dir.LoadInstanceMetadata(name)
				if lerr != nil {
					t.Fatal(lerr)
				}
				change = describeRedeploy(name, deployedImage(meta), imageDecision{action: plan.ImageNamed, target: explicit})
				if !strings.Contains(change, explicit) {
					t.Fatalf("the change %q does not name --fatline-image's image", change)
				}
			}
			want := fmt.Sprintf(msgRedeployYes, change)
			var ue *usageError
			if err == nil || err.Error() != want || !errors.As(err, &ue) || exitCodeOf(err) != 2 || !strings.HasSuffix(err.Error(), consentSuffix) {
				t.Errorf("redeploy with no terminal and no registry = %s (exit %d); want the usage error %q, exit 2", m3b8dSaid(dir, err), exitCodeOf(err), want)
			}
			if strings.Contains(errb.String(), "Continuing:") || strings.Contains(errb.String(), "Warning:") {
				t.Errorf("redeploy with no terminal and no registry said:\n%s\nwant no warning and no \"Continuing:\" line", errb)
			}
			if notice := fmt.Sprintf(msgRegistryToCreate, name, "us-central1/"+name); !strings.Contains(errb.String(), notice) {
				t.Errorf("redeploy with no terminal and no registry did not say %q:\n%s", notice, errb)
			}
			if len(p.ensured) != 0 || writers != 0 || len(fb.embedded)+len(fb.built) != 0 {
				t.Errorf("with no terminal: %d registries ensured, the writer asked for %d times, %d pushed and %d built; want none",
					len(p.ensured), writers, len(fb.embedded), len(fb.built))
			}
			// Since ADR 0024 M3b.11 a plan opens no provider for a registry
			// to be created (departure 8).
			if len(opened) != 0 || len(fb.resolved) != 0 {
				t.Errorf("with no terminal: the provider opened as %v and %d images looked up; want nothing opened or looked up",
					opened, len(fb.resolved))
			}
			sameFiles(t, "redeploy with no terminal", before, treeFiles(t, string(dir)))
		})
	}
}

// redeployRefusalsNameThePlan is TestNonInteractiveRefusalsNameThePlan's
// rows for redeploy: its change question and its build question, met with
// no terminal and no --yes, refuse, exit 2, ending with the route that needs
// neither.
func redeployRefusalsNameThePlan(t *testing.T) {
	t.Run("the change", func(t *testing.T) {
		r := newRedeployRig(t)
		_, _, err := r.run(t, output.ModeHuman)
		want := fmt.Sprintf(msgRedeployYes, "this redeploys \"prod\" with "+carriedRef("fatline")+"; local state does not record what it runs today")
		if err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("redeploy with no terminal = %v (exit %d); want %q", err, exitCodeOf(err), want)
		}
	})
	t.Run("a source build", func(t *testing.T) {
		r := newRedeployRig(t)
		r.configure = func(d *fatlineDeployer) { d.findSource = func(dir string) (string, error) { return dir, nil } }
		_, _, err := r.run(t, output.ModeHuman, "--source", "/work/farcast")
		want := fmt.Sprintf(msgBuildYes, "fatline", "/work/farcast", repoOf("fatline")+":source-…") + consentSuffix
		if err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("a source build with no terminal = %v (exit %d); want %q", err, exitCodeOf(err), want)
		}
	})
}

// ADR 0023 M2.6 (A23-36): redeploy decides both images before it asks, and
// ensures the registry, pushes and builds only after the answer. Asked
// interactively (stdin a character device that answers nothing), it states
// the change, with the pushed image's digest, the carried manifest's, in
// hand; the answer never comes; and the registry was never ensured, nothing
// was pushed or built, and nothing was applied or recorded. The same plan's
// source build is asked about by its checkout, whose digest is not known
// before it is built.
func TestRedeployAsksBeforeItPushes(t *testing.T) {
	const previous = "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline@sha256:" +
		"0000000000000000000000000000000000000000000000000000000000000000"
	for _, tc := range []struct {
		name   string
		flags  []string
		asked  string
		pushes func(r *deployRig) int
	}{
		{"the carried images, pushed", nil,
			"this replaces the image \"prod\" runs: " + previous + " → " + carriedRef("fatline") + ".\n" + msgRenewal + "\nRe-apply FatLine's workload now? [y/N]: ",
			func(r *deployRig) int { return len(r.fb.embedded) }},
		{"a source build", []string{"--source", "/work/farcast"},
			"fatline's image would be compiled from /work/farcast by /usr/local/go/bin/go (go1.27.5), with no container engine,\n",
			func(r *deployRig) int { return len(r.fb.built) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRedeployRig(t, recorded(func(m *config.InstanceMetadata) { recordDeployedImage(m, previous) }))
			r.fb.resolveFn = notFoundForTags
			r.in = devNullTerminal
			r.configure = func(d *fatlineDeployer) { d.findSource = func(dir string) (string, error) { return dir, nil } }
			before := r.files(t)
			_, errb, err := r.run(t, output.ModeHuman, tc.flags...)
			if err == nil || err.Error() != "input closed" {
				t.Fatalf("redeploy asked nothing, or went on: %v\n%s", err, errb)
			}
			if !strings.Contains(errb, tc.asked) {
				t.Errorf("redeploy did not ask %q:\n%s", tc.asked, errb)
			}
			if got := tc.pushes(r); got != 0 || len(r.fb.embedded)+len(r.fb.built)+len(r.fp.ensured)+len(r.fc.applied) != 0 {
				t.Errorf("before the answer: pushed %d, built %d, ensured %d, applied %d",
					len(r.fb.embedded), len(r.fb.built), len(r.fp.ensured), len(r.fc.applied))
			}
			sameFiles(t, "a redeploy that was not answered", before, r.files(t))
		})
	}
	t.Run("a source build, the change", func(t *testing.T) {
		dec := imageDecision{action: plan.ImageBuildSource, source: imageSource{dir: "/work/farcast"}}
		for _, tc := range []struct{ previous, want string }{
			{previous, "this replaces the image \"prod\" runs: " + previous + " → a source build of /work/farcast, pushed once it is built"},
			{"", "this redeploys \"prod\" with a source build of /work/farcast; local state does not record what it runs today"},
		} {
			if got := describeRedeploy(prodName, tc.previous, dec); got != tc.want {
				t.Errorf("describeRedeploy = %q, want %q", got, tc.want)
			}
		}
	})
}

// TestRedeployJSONOutput: automation gets exactly one JSON value on stdout and
// is never prompted.
func TestRedeployJSONOutput(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)
	const previous = "us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline@sha256:" +
		"0000000000000000000000000000000000000000000000000000000000000000"
	recordRunningImage(t, dir, name, previous)

	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, out := testEnv(dir, output.ModeJSON)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
	var res struct {
		Name          string `json:"name"`
		Carrier       string `json:"carrier"`
		Endpoint      string `json:"endpoint"`
		Registry      string `json:"registry"`
		PreviousImage string `json:"previous_image"`
		Image         string `json:"image"`
		ImageChanged  bool   `json:"image_changed"`
		Until         string `json:"certificates_until"`
		Status        string `json:"status"`
	}
	if err := dec.Decode(&res); err != nil {
		t.Fatalf("decode JSON result: %v\n%s", err, out.String())
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected exactly one JSON value on stdout, got more: %s", out.String())
	}
	if res.Name != name || res.Carrier != "nlb" || res.Endpoint != "192.0.2.10:8443" || res.Status != "redeployed" {
		t.Fatalf("result=%+v", res)
	}
	if res.Registry != "us-central1-docker.pkg.dev/proj-1/farcast-prod" ||
		res.PreviousImage != previous || res.Image != pinnedRef(instanceImageRef(name), tagDigest) || !res.ImageChanged {
		t.Fatalf("images not reported: %+v", res)
	}
	if want := time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly); res.Until != want {
		t.Errorf("certificates_until is %q, not %q", res.Until, want)
	}
	if errb := env.Err.(*bytes.Buffer).String(); strings.Contains(errb, "[y/N]") {
		t.Errorf("JSON mode prompted:\n%s", errb)
	}
}

// TestRedeployNeverMintsIdentity guards approved decision 4: FatLine already
// trusts a CA, so a redeploy that minted a replacement would hand the operator a
// certificate the running instance can only reject — and overwrite the record of
// what it actually trusts. Minting stays connect's. The lost trust root is
// said before the registry is read or ensured (ADR 0023 M2.6): the instance
// records none, so a --yes run would otherwise ensure one first.
func TestRedeployNeverMintsIdentity(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	meta := installedInstance(t, dir, name)
	meta.FatLineDeployed = true
	meta.Carrier = &config.Carrier{Type: "nlb", Endpoint: "192.0.2.10:8443", ServerName: "prod.fatline.farcast"}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	} // note: no mTLS material saved

	fc, fp := &fakeCluster{}, &fakeProvider{}
	c := testRedeploy(fp, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }

	env, _ := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{name})
	if err == nil {
		t.Fatal("redeploy minted a fresh CA for an instance already running FatLine")
	}
	if len(fp.ensured) != 0 {
		t.Errorf("redeploy ensured the registry %d times before it said the trust root is lost", len(fp.ensured))
	}
	if !strings.Contains(err.Error(), "cannot be recovered") {
		t.Errorf("err = %v, want it to explain the trust root is unrecoverable", err)
	}
	if exists, _ := dir.InstanceMTLSExists(name); exists {
		t.Error("a replacement CA was written for a deployed instance")
	}
	if len(fc.applied) != 0 {
		t.Fatal("must not apply without the instance's mTLS material")
	}
}

// ADR 0023 M2.6c (A26-2), mutation A26-2m: redeploy only loads the
// instance's mTLS material, and material missing one of its six files,
// ca.key or server.key here, is refused when the identity is decided,
// before the registry is taken: under --yes before a record that names no
// registry is given one, and under --plan before that record is refused for
// it. The provider is never opened, nothing is ensured, pushed, built or
// applied, nothing is printed but the error, and no file changes.
// (TestConnectRefusesItsTrustRootBeforeTheRegistry holds connect to the same.)
func TestRedeployRefusesMaterialMissingAFileBeforeTheRegistry(t *testing.T) {
	refusesItsTrustRootBeforeTheRegistry(t, newRedeployRig, []trustRootRefusal{
		withoutMaterialFile("ca.key"),
		withoutMaterialFile("server.key"),
	})
}

// TestRedeploySourceForcesARebuild is the operator's own patch path (ADR 0023
// decision 6). An operator build is its own image, under its own source- tag
// and its own record, so --source always builds and nothing is looked up
// first: the version tag holds only the image this farcast carries, and
// redeploying that would ship none of the operator's fix.
func TestRedeploySourceForcesARebuild(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)

	fc := &fakeCluster{}
	fb := &fakeBuilder{} // Resolve would succeed — the stale image is present
	c := testRedeploy(&fakeProvider{}, fb)
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }
	c.sourceDir = t.TempDir()
	c.findSource = func(d string) (string, error) { return d, nil }
	c.assumeYes = true

	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatalf("redeploy --source: %v", err)
	}
	// Both images rebuild: --source is a request to build this checkout, and
	// the sidecar is compiled from it too.
	if len(fb.built) != 2 {
		t.Fatalf("--source did not rebuild both: BuildAndPush calls = %d, resolves = %v", len(fb.built), fb.resolved)
	}
	if len(fb.resolved) != 0 {
		t.Errorf("preflighted anyway (%v); a forced rebuild has nothing to look up", fb.resolved)
	}
	if fc.applied == nil {
		t.Error("rebuilt but never applied the workload")
	}
	if len(fb.embedded) != 0 {
		t.Errorf("--source pushed the carried image too: %v", fb.embedded)
	}
	meta, _ := dir.LoadInstanceMetadata(name)
	for _, c := range []string{"fatline", "shrike"} {
		if rec := meta.SystemImages[c]; rec.Origin != config.OriginOperator || rec.Source != builtFrom(c, fb) {
			t.Errorf("%s recorded as %+v, want operator-built from the --source checkout", c, rec)
		}
	}
}

// builtFrom is the checkout the fake build of component c was given.
func builtFrom(c string, fb *fakeBuilder) string {
	for _, o := range fb.built {
		if strings.HasSuffix(o.Repository, "/system/"+c) {
			return o.SourceDir
		}
	}
	return ""
}

// TestRedeployRejectsBothImageFlags: "deploy exactly this" and "build from here"
// are opposed intents, so accepting both would mean silently honouring one.
func TestRedeployRejectsBothImageFlags(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)

	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }
	c.fatlineImage = "example.test/repo/fatline:2"
	c.sourceDir = t.TempDir()
	c.assumeYes = true

	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err == nil {
		t.Fatal("accepted --fatline-image together with --source")
	} else if !strings.Contains(err.Error(), "one or the other") {
		t.Errorf("err = %v, want it to name the conflict", err)
	}
	if fc.applied != nil {
		t.Error("applied a workload despite the usage error")
	}
}

// TestRedeployKeepsTheRecordWhenTheRolloutFails: on two replicas the default
// rolling strategy adds a new pod before it removes an old one, so a failed
// rollout leaves the previous image serving, and local state must keep
// naming it — recording the new digest would name an image that never
// served a byte.
func TestRedeployKeepsTheRecordWhenTheRolloutFails(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	meta := connectedInstance(t, dir, name)
	before := deployedImage(meta)

	fc := &fakeCluster{rolloutErr: errors.New("timed out waiting for the rollout")}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }
	c.fatlineImage = "example.test/repo/fatline@sha256:" + strings.Repeat("b", 64)
	c.assumeYes = true

	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err == nil {
		t.Fatal("a failed rollout reported success")
	}
	after, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal(err)
	}
	if got := deployedImage(after); got != before {
		t.Errorf("recorded %q after a failed rollout; the previous image %q is what is still serving", got, before)
	}
}
