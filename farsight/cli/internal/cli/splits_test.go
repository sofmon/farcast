//go:build unix

package cli

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// The steps of connect, kernel deploy, storage deploy and reader grant that
// more than the command itself may run (connect's bootstrap and status,
// kernel's apply, storage's deploy, reader grant's grant): called here as
// that caller will, beside the command itself. What the commands say and do
// is held by their own tests.

// namesACommand is what a cause must not hold: a command to run, or a way to
// run this one again.
var namesACommand = regexp.MustCompile(`'farcast [a-z]|--(plan|confirm|yes)\b|[Rr]un the |printed commands`)

// asConfirmed is what a step is called with once its plan was made and
// consented to: --confirm's words, and the writer's consent.
const asConfirmed = consentConfirm

// connectPlanned is a first connect's plan as the instance's reader makes it,
// for a caller of bootstrap.
func connectPlanned(t *testing.T, r *deployRig, env *Env) (*connectCommand, *config.InstanceMetadata, preparedConnect) {
	t.Helper()
	c := r.cmd().(*connectCommand)
	c.prepare(env)
	meta := r.meta(t)
	id, err := decideIdentity(env, prodName, false)
	if err != nil {
		t.Fatal(err)
	}
	g, err := planGoogleFor(r.dir, meta, kube.Reader, roleConsent{}, resourceRepository)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := c.registryForPlan(t.Context(), env, prodName, meta, asConfirmed, "connect", g)
	if err != nil {
		t.Fatal(err)
	}
	p, b, err := c.plan(t.Context(), env, meta, id, reg)
	if err != nil || len(b.Blocked) != 0 {
		t.Fatalf("connect's plan: %v, blocked %v", err, b.Blocked)
	}
	return c, meta, p
}

// kernelApply plans a kernel deploy as the instance's reader and applies it.
func kernelApply(t *testing.T, r *kernelRig, env *Env) (kernelDeployResult, bool, error) {
	t.Helper()
	c := r.cmd(t)
	c.prepare(env)
	meta := loadedRecord(t, r.dir, writeName)
	g, err := planGoogleFor(r.dir, meta, kube.Reader, roleConsent{}, resourceRepository)
	if err != nil {
		t.Fatal(err)
	}
	p, b, err := c.plan(t.Context(), env, meta, r.fc, kernelKnobs{}, kube.Reader, g)
	if err != nil || len(b.Blocked) != 0 {
		t.Fatalf("the kernel's plan: %v, blocked %v", err, b.Blocked)
	}
	return c.apply(t.Context(), env, r.fc, writeName, meta, p, asConfirmed, writerConsent(asConfirmed, true))
}

// storagePlanned is storage deploy's plan as the instance's reader makes it,
// for a caller of deploy.
func storagePlanned(t *testing.T, r *storageRig, env *Env, flags ...string) (*storageDeployCommand, *config.InstanceMetadata, preparedStorageDeploy) {
	t.Helper()
	c := r.cmd(t, flags...)
	c.prepare(env)
	meta := loadedRecord(t, r.dir, writeName)
	google := func(res readerResource) planGoogle {
		g, err := planGoogleFor(r.dir, meta, kube.Reader, roleConsent{}, res)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	p, b, err := c.plan(t.Context(), env, meta, r.ps, kube.Reader, google(resourceRepository), google(resourceBucket),
		func() (identityDecision, error) { return decideIdentity(env, writeName, true) })
	if err != nil || len(b.Blocked) != 0 {
		t.Fatalf("the keyholder's plan: %v, blocked %v", err, b.Blocked)
	}
	return c, meta, p
}

// loadedRecord is name's record as the disk has it.
func loadedRecord(t *testing.T, dir config.Dir, name string) *config.InstanceMetadata {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal(err)
	}
	return meta
}

// Each step's failure names nothing to run, and the same failure of the
// command itself is the step's whole text: what it said before, with what to
// run next, of the same kind and with the same causes behind it.
func TestAStepsFailureNamesNothingToRun(t *testing.T) {
	broken := errors.New("the API server went away")
	quiet := func(t *testing.T, dir config.Dir) *Env {
		env, _, _ := testEnvBoth(dir, output.ModeJSON)
		return env
	}
	elsewhere := func(t *testing.T, r *deployRig) {
		r.fp.registry = &planck.Registry{Ref: registryRefFor(r.meta(t)), Prefix: "us-central1-docker.pkg.dev/another/registry"}
	}
	// keptAndGone is a resume that keeps a build of FatLine it may not look
	// up yet, and that the registry no longer has.
	keptAndGone := func(t *testing.T) *deployRig {
		gone := imageIn(components.FatLine.Name, "1")
		r := newConnectRig(t, m3b11bReaderNotVerified, resumed, recorded(func(m *config.InstanceMetadata) {
			recordFatLine(m, gone, config.SystemImage{Origin: config.OriginOperator, Go: "go1.27.5", Farcast: testVersion, BuiltAt: testBuiltAt, Source: "/src/farcast"})
		}))
		r.fb.resolveFn = func(ref string) (string, error) {
			if ref == gone {
				return "", image.ErrNotFound
			}
			return notFoundForTags(ref)
		}
		return r
	}
	for _, row := range []struct {
		name string
		// command is the command's own failure, under --confirm of its plan,
		// and step the step's.
		command, step func(t *testing.T) error
		// says is what the command adds, and is what the cause is behind.
		says  string
		cause error
	}{
		{
			name: "connect, its registry moved since the plan",
			command: func(t *testing.T) error {
				r := newConnectRig(t)
				digest := r.plan(t).Digest
				elsewhere(t, r)
				_, _, err := r.run(t, output.ModeJSON, "--confirm", digest)
				return err
			},
			step: func(t *testing.T) error {
				r := newConnectRig(t)
				c, meta, p := connectPlanned(t, r, quiet(t, r.dir))
				elsewhere(t, r)
				_, err := c.bootstrap(t.Context(), quiet(t, r.dir), r.fc, prodName, meta, p, asConfirmed)
				return err
			},
			says: "; " + msgPlanAgain,
		},
		{
			name: "connect, a build it kept is gone",
			command: func(t *testing.T) error {
				r := keptAndGone(t)
				_, _, err := r.run(t, output.ModeJSON, "--confirm", r.plan(t).Digest)
				return err
			},
			step: func(t *testing.T) error {
				r := keptAndGone(t)
				c, meta, p := connectPlanned(t, r, quiet(t, r.dir))
				_, err := c.bootstrap(t.Context(), quiet(t, r.dir), r.fc, prodName, meta, p, asConfirmed)
				return err
			},
			says: "; pass --source <dir> to rebuild it, or --embedded to deploy the image this farcast carries",
		},
		{
			name: "kernel deploy, refused by the cluster",
			command: func(t *testing.T) error {
				r := newKernelRig(t, nil)
				digest := r.plan(t).Digest
				r.fc.applyErr = broken
				_, _, err := r.run(t, "--confirm", digest)
				return err
			},
			step: func(t *testing.T) error {
				r := newKernelRig(t, nil)
				r.fc.applyErr = broken
				_, _, err := kernelApply(t, r, quiet(t, r.dir))
				return err
			},
			says:  " — 'farcast run' and 'farcast build' stay refused until a kernel deploy applies",
			cause: broken,
		},
		{
			name: "storage deploy, its pin refused",
			command: func(t *testing.T) error {
				r := newStorageRig(t, nil)
				digest := r.plan(t).Digest
				r.ps.failWrite = broken
				_, _, err := r.run(t, "--confirm", digest)
				return err
			},
			step: func(t *testing.T) error {
				r := newStorageRig(t, nil)
				c, meta, p := storagePlanned(t, r, quiet(t, r.dir))
				r.ps.failWrite = broken
				_, err := c.deploy(t.Context(), quiet(t, r.dir), meta, r.fc, r.ps, p, asConfirmed, true)
				return err
			},
			says:  "farcast storage key pin",
			cause: broken,
		},
		{
			name: "storage deploy, the bucket's policy refused",
			command: func(t *testing.T) error {
				r := newStorageRig(t, nil)
				digest := r.plan(t, "--grant-bucket").Digest
				r.bg.ensureErr = datasphere.ErrPermissionDenied
				_, _, err := r.run(t, "--grant-bucket", "--confirm", digest)
				return err
			},
			step: func(t *testing.T) error {
				r := newStorageRig(t, nil)
				c, meta, p := storagePlanned(t, r, quiet(t, r.dir), "--grant-bucket")
				r.bg.ensureErr = datasphere.ErrPermissionDenied
				_, err := c.deploy(t.Context(), quiet(t, r.dir), meta, r.fc, r.ps, p, asConfirmed, true)
				return err
			},
			says:  "; run the printed commands instead",
			cause: datasphere.ErrPermissionDenied,
		},
		{
			name: "reader grant, the reader changed on the way",
			command: func(t *testing.T) error {
				f := newGrantFixture(t, false, grantRBAC(t))
				f.applier.onApply = func() { otherReader(t, f) }
				return f.run(t)
			},
			step: func(t *testing.T) error {
				f := newGrantFixture(t, false, grantRBAC(t))
				f.applier.onApply = func() { otherReader(t, f) }
				_, err := readerGrant(t, f)
				return err
			},
			says: "; run 'farcast reader grant " + grantName + "' again",
		},
		{
			name: "reader grant, never allowed",
			command: func(t *testing.T) error {
				return newGrantFixture(t, false, grantNothing(t)).run(t)
			},
			step: func(t *testing.T) error {
				_, err := readerGrant(t, newGrantFixture(t, false, grantNothing(t)))
				return err
			},
			says: "farcast reader grant " + grantName + "' again",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			whole, part := row.command(t), row.step(t)
			if whole == nil || part == nil {
				t.Fatalf("the command = %v, the step = %v; want both refused", whole, part)
			}
			if said := namesACommand.FindString(part.Error()); said != "" {
				t.Errorf("the step says %q in %q", said, part)
			}
			if got := inOwnWords(part).Error(); got != whole.Error() {
				t.Errorf("the step's whole text\n%s\nwant the command's\n%s", got, whole)
			}
			if !strings.Contains(whole.Error(), row.says) || strings.Contains(part.Error(), row.says) {
				t.Errorf("the command says %q and the step %q; want %q in the first alone", whole, part, row.says)
			}
			if kindOf(classified(part)) != kindOf(classified(whole)) || exitCodeOf(part) != exitCodeOf(whole) {
				t.Errorf("the step is %s, the command %s", kindOf(classified(part)), kindOf(classified(whole)))
			}
			if row.cause != nil && (!errors.Is(part, row.cause) || !errors.Is(whole, row.cause)) {
				t.Errorf("%v is no longer behind both", row.cause)
			}
		})
	}
}

// readerGrant plans and runs reader grant's steps of the cluster on f.
func readerGrant(t *testing.T, f *grantFixture) (*config.InstanceMetadata, error) {
	t.Helper()
	f.cmd.prepare(f.env)
	meta := loadedRecord(t, f.dir, grantName)
	p, b, err := f.cmd.plan(t.Context(), f.env, meta)
	if err != nil || len(b.Blocked) != 0 {
		t.Fatalf("the grant's plan: %v, blocked %v", err, b.Blocked)
	}
	v, err := f.cmd.newReader(clusterRef{Dir: f.dir, Meta: meta, Identity: kube.Reader, Warn: f.errb})
	if err != nil {
		t.Fatal(err)
	}
	return f.cmd.grant(t.Context(), f.env, grantName, meta, p, v, f.applier, writerConsent(consentConfirm, true))
}

// otherReader is another command's 'reader init' while f's runs.
func otherReader(t *testing.T, f *grantFixture) {
	t.Helper()
	if _, err := f.dir.UpdateInstanceMetadata(grantName, func(m *config.InstanceMetadata) error {
		m.Reader.Email = readerName("another") + "@kubetest.invalid"
		return nil
	}); err != nil {
		t.Error(err)
	}
}

// The step returns what the command prints, and says on stderr nothing of
// what to run next, which the command does say.
func TestAStepPrintsNothingToRun(t *testing.T) {
	r := newStorageRig(t, nil)
	env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
	c, meta, p := storagePlanned(t, r, env)
	res, err := c.deploy(t.Context(), env, meta, r.fc, r.ps, p, asConfirmed, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || namesACommand.MatchString(errb.String()) || strings.Contains(errb.String(), "gcloud") {
		t.Errorf("deploy printed %q and said\n%s", out, errb)
	}
	if res.Instance != writeName || res.BucketGrant != bucketGrantPrinted || !loadedRecord(t, r.dir, writeName).Keyholder.Deployed {
		t.Errorf("deploy returned %+v", res)
	}
	own := newStorageRig(t, nil)
	if _, said, err := own.run(t, "--confirm", own.plan(t).Digest); err != nil || !strings.Contains(said, "gcloud storage buckets") {
		t.Errorf("guard: storage deploy itself = %v and prints no grant:\n%s", err, said)
	}

	// Connect's warning of a record that was not saved: connect alone names
	// the way on.
	const warned, wayOn = "but recording that locally failed", "Re-run 'farcast connect " + prodName + "' to record it"
	for _, itself := range []bool{false, true} {
		r := newConnectRig(t)
		r.fc.onApply = func() { breakRecord(t, r.dir, prodName) }
		env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
		said := ""
		if itself {
			_, said, _ = r.run(t, output.ModeHuman, "--confirm", r.plan(t).Digest)
		} else {
			c, meta, p := connectPlanned(t, r, env)
			_, _ = c.bootstrap(t.Context(), env, r.fc, prodName, meta, p, asConfirmed)
			said = errb.String()
		}
		if !strings.Contains(said, warned) || strings.Contains(said, wayOn) != itself {
			t.Errorf("connect itself: %t, and it said\n%s\nwant the warning, and the way on: %t", itself, said, itself)
		}
	}
}

// Connect's status returns what connect prints, and connect prints it.
func TestConnectsStatusReturnsWhatConnectPrints(t *testing.T) {
	r := newConnectRig(t)
	env, out, _ := testEnvBoth(r.dir, output.ModeJSON)
	c, meta, p := connectPlanned(t, r, env)
	mtls, err := c.bootstrap(t.Context(), env, r.fc, prodName, meta, p, asConfirmed)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.status(t.Context(), env, prodName, meta, mtls, true)
	if err != nil || out.Len() != 0 || r.dials != 1 {
		t.Fatalf("status = %v, having printed %q and dialed %d times", err, out, r.dials)
	}
	if err := env.Printer.Print(res); err != nil {
		t.Fatal(err)
	}
	own := newConnectRig(t)
	printed, _, err := own.run(t, output.ModeJSON, "--confirm", own.plan(t).Digest)
	if err != nil || printed != out.String() || printed == "" {
		t.Errorf("connect itself = %v and prints\n%s\nwhere status returns\n%s", err, printed, out)
	}
}

// Storage's deploy looks at the pin and at the route record again before it
// touches anything, whoever calls it: a pin another machine raised and a
// form published since the plan each refuse the keyholder (contract L17). On
// a first deploy that is before the mint: no bucket and no keyring is left
// behind by a run that was refused.
func TestStorageDeploysStepLooksAgainItself(t *testing.T) {
	for name, row := range map[string]struct {
		since func(r *storageRig)
		kind  string
	}{
		"the pin is there now":   {func(r *storageRig) { r.ps.exists, r.ps.value, r.ps.version = true, `{"schema":1,"require":{}}`, 7 }, kindPlanChanged},
		"the pin is not read":    {func(r *storageRig) { r.ps.failRead = errors.New("the API server is unavailable") }, ""},
		"a form is published":    {func(r *storageRig) { r.ps.routes = map[string]string{"routes.json": "{"} }, kindDocumentUnreadable},
		"the record is not read": {func(r *storageRig) { r.ps.failRoutes = errors.New("the API server is unavailable") }, ""},
	} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, first deploy %t", name, first), func(t *testing.T) {
				r := newStorageRig(t, func(m *config.InstanceMetadata) {
					if first {
						m.Storage, m.Keyholder = nil, nil
					}
				})
				if first {
					if err := os.Remove(r.dir.InstanceKeyringPath(writeName)); err != nil {
						t.Fatal("the keyring could not be removed")
					}
				}
				r.mintsBucket(nil)
				env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
				c, meta, p := storagePlanned(t, r, env)
				row.since(r)
				pin, files := r.ps.value, treeOf(t, r.dir.Path())
				_, err := c.deploy(t.Context(), env, meta, r.fc, r.ps, p, asConfirmed, true)
				if err == nil || (row.kind != "" && kindOf(classified(err)) != row.kind) || namesACommand.MatchString(err.Error()) {
					t.Errorf("deploy = %v (kind %s); want it refused, %s, naming nothing to run", err, kindOf(classified(err)), row.kind)
				}
				r.wroteNothing(t)
				sameTree(t, "the refused deploy", files, treeOf(t, r.dir.Path()))
				if r.ps.value != pin {
					t.Error("the refused deploy wrote the pin")
				}
			})
		}
	}
}

// Kernel's apply tells whether the Pod was seen ready: one that was not is
// no failure, as kernel deploy says it, and more than kernel deploy may ask.
func TestKernelsStepTellsWhetherThePodIsReady(t *testing.T) {
	for _, late := range []error{nil, errors.New("timed out waiting for the condition")} {
		r := newKernelRig(t, nil)
		r.fc.rolloutErr = late
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		res, ready, err := kernelApply(t, r, env)
		if err != nil || ready != (late == nil) || res.Instance != writeName || r.fc.rollouts != 1 {
			t.Errorf("with the rollout answering %v: %+v, ready %t, %v", late, res, ready, err)
		}
		if k := loadedRecord(t, r.dir, writeName).Kernel; k == nil || !k.Applied {
			t.Error("the kernel is not recorded as applied")
		}
	}
}

// prepare is all Run sets before it decides anything, so a command made and
// prepared by another runs as its own Run would: its component, its image
// flag, its seams and, where the command says any, its event log.
func TestPreparedCommandsAreReady(t *testing.T) {
	env, _, _ := testEnvBoth(config.Dir(t.TempDir()), output.ModeJSON)
	env.Events = &eventLog{}

	connect := &connectCommand{}
	connect.fatlineImage = testNamedImage
	connect.prepare(env)
	kernel := &kernelDeployCommand{image: testNamedImage}
	kernel.prepare(env)
	storage := &storageDeployCommand{image: testNamedImage}
	storage.prepare(env)
	for _, d := range []struct {
		name      string
		got       *fatlineDeployer
		component components.Component
		log       *eventLog
	}{
		{"connect", &connect.fatlineDeployer, components.FatLine, env.Events},
		{"kernel deploy", &kernel.deployer, components.TechnoCore, env.Events},
		{"storage deploy", &storage.deployer, components.Datasphered, nil}, // it says no event lines (contract L5)
	} {
		if d.got.component.Name != d.component.Name || d.got.fatlineImage != testNamedImage || d.got.events != d.log {
			t.Errorf("%s is prepared for %q with the image %q; want %q with the one named, and its event log set: %t",
				d.name, d.got.component.Name, d.got.fatlineImage, d.component.Name, d.log != nil)
		}
		if d.got.openProvider == nil || d.got.newBuilder == nil || d.got.newCluster == nil || d.got.now == nil {
			t.Errorf("%s is prepared with a seam unset", d.name)
		}
	}
	grant := &readerGrantCommand{}
	grant.prepare(env)
	if connect.dial == nil || kernel.newPlanReader == nil || storage.newPlanReader == nil ||
		storage.openBucketGrants == nil || storage.ensureStorage == nil || grant.newReader == nil || grant.newApplier == nil ||
		grant.openProvider == nil || grant.openBucketGrants == nil || grant.now == nil || grant.sleep == nil {
		t.Error("a command is prepared with a seam unset")
	}
	// A seam set before is kept.
	kept := &connectCommand{}
	opened := errors.New("the test's own")
	kept.newCluster = func(clusterRef) (clusterApplier, error) { return nil, opened }
	kept.prepare(env)
	if _, err := kept.newCluster(clusterRef{}); !errors.Is(err, opened) {
		t.Errorf("prepare replaced a seam: %v", err)
	}
}

// The remedies' small helpers, alone.
func TestARemedyIsTheCommandsOwn(t *testing.T) {
	base := withKind(kindForbidden, errors.New("no"))
	err := withRemedy(base, "; run 'farcast x'")
	wrapped := inBothWords(err, func(err error) error { return withWritten(err, "nothing was written") })
	for _, row := range []struct{ got, want string }{
		{err.Error(), "no"},
		{inOwnWords(err).Error(), "no; run 'farcast x'"},
		{wrapped.Error(), "no; nothing was written"},
		{inOwnWords(wrapped).Error(), "no; run 'farcast x'; nothing was written"},
		{withoutPlanAgain(errors.New("gone; " + msgAskAgain)).Error(), "gone"},
		{inOwnWords(withoutPlanAgain(errors.New("gone; " + msgAskAgain))).Error(), "gone; " + msgAskAgain},
		{inOwnWords(base).Error(), "no"},
	} {
		if row.got != row.want {
			t.Errorf("%q; want %q", row.got, row.want)
		}
	}
	if !errors.Is(wrapped, base) || kindOf(wrapped) != kindForbidden || inOwnWords(nil) != nil || withoutPlanAgain(nil) != nil {
		t.Error("a remedied failure lost its cause or its kind")
	}
}
