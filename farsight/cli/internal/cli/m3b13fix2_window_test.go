package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.13, fix round 2 (K-1, the operator's decision of
// 2026-12-18, "Re-check on disk"): a command that loaded the instance's
// record before a release began, and waited at its question while that
// release deleted the cloud resources, saved the cloud_deleted mark and
// stopped on this machine, is refused once it is answered, because the
// bucket's and the registry's creation re-load the record from disk:
// openStorageWriter's mint before the writer's source is built,
// storage.Open's mint (storage.ErrReleasing, told in releasingRefused's
// words), and ensureRegistryAs before the provider, and with it the
// writer, is opened. A record a release removed meanwhile is refused as
// loadRecord refuses a missing one. So nothing is created again, and the
// finish afterwards leaves no bucket and no registry. No failure message
// here quotes a path, an email, a key or a drawn ID.

// fix2Missing is loadRecord's refusal of atlas once its record is gone.
const fix2Missing = `no instance named "atlas" on this machine; 'farcast instances' lists them`

// fix2Bucket is the rig's bucket.
const fix2Bucket = "farcast-atlas-0d47ab1e"

// fix2Registry is the rig's registry, as the record names it and its
// ensure answers it; the rig's answer grants the pull to the node account
// its record names (grantsPullOf, ADR 0024 M3b.14).
var fix2Registry = planck.Registry{Ref: planck.RegistryRef{Name: "farcast-atlas", Location: "us-central1"},
	Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-atlas", Puller: "serviceAccount:1234-compute@developer.gserviceaccount.com"}

// fix2Rig is m3b13bRig's atlas, its writer on the test's route and its
// reader on the certificate route, granted, with release's seams; its
// bucket created in a fix1Cloud holding fix1Object, its keyring here with
// apps/api's scope, and its registry recorded, whose ensure answers
// fix2Registry. The storage token seam journals each resolution, and
// toolchain's provider seam counts its opens. A hook made by at notes,
// when the release it stands for has stopped, how many resolutions, calls
// through the identity seam and toolchain opens there were then.
type fix2Rig struct {
	*m3b13bRig
	cloud  *fix1Cloud
	tokens *storageTokenJournal

	fmu      sync.Mutex
	opens    int
	ran      bool
	resolved int
	called   int
	opened   int
}

// newFix2Rig records atlas with its writer on writer's route, at running.
func newFix2Rig(t *testing.T, writer config.Route) *fix2Rig {
	t.Helper()
	r := &fix2Rig{m3b13bRig: newM3b13bRig(t, writer, config.RouteCertificate)}
	var provider string
	r.cloud, provider = newFix1Cloud("atlas")
	stamp := time.Now().UTC().Truncate(time.Second)
	r.edit(func(m *config.InstanceMetadata) {
		m.Storage = &config.Storage{Bucket: fix2Bucket, Location: "us-central1", Provider: provider, RecordedAt: stamp, CreatedAt: stamp}
	})
	mintKeyring(t, r.dir, "atlas")
	m3b10cAddScope(t, r.dir, "atlas", "apps", "api")
	fix1Seed(t, r.dir, "atlas")
	r.cloud.reset()
	reg := fix2Registry
	r.fp.registry = &reg
	grantsPullOf(t, r.fp, r.dir, "atlas")
	r.tokens = recordStorageTokens(t)
	return r
}

// fix2RouteName names a writer route in a subtest's name.
func fix2RouteName(route config.Route) string {
	if route == config.RouteCertificate {
		return "the certificate route"
	}
	return "the Google-made-key route"
}

// deleteInTheCloud deletes atlas's cluster, registry and bucket in the
// fakes, as a release's cloud deletes do.
func (r *fix2Rig) deleteInTheCloud() {
	r.t.Helper()
	ctx := context.Background()
	if err := r.fp.DeleteCluster(ctx, planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}); err != nil {
		stepFailed(r.t, "DeleteCluster", err)
	}
	if err := r.fp.DeleteRegistry(ctx, fix2Registry.Ref); err != nil {
		stepFailed(r.t, "DeleteRegistry", err)
	}
	if err := r.cloud.DeleteBucket(ctx, datasphere.BucketRef{Name: fix2Bucket, Location: "us-central1", Instance: "atlas"}); err != nil {
		stepFailed(r.t, "DeleteBucket", err)
	}
}

// markedAndStopped is a release in another process that deleted the cloud
// resources, saved the cloud_deleted mark and stopped: the fakes' cluster,
// registry and bucket deleted, the record on disk at deleting with
// cloud_deleted, and nothing on this machine erased.
func (r *fix2Rig) markedAndStopped() {
	r.deleteInTheCloud()
	r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true })
}

// releasedAndStopped is the same, run for real: release --yes
// --delete-data of atlas, stopping at the erase after the mark; then the
// role credentials it cached are forgotten, as they would be in another
// process.
func (r *fix2Rig) releasedAndStopped() {
	r.t.Helper()
	r.mu.Lock()
	r.eraseErr = &fs.PathError{Op: "unlinkat", Path: filepath.Join(r.dir.InstancePath("atlas"), "identity", "reader"), Err: fs.ErrPermission}
	r.mu.Unlock()
	if err := r.release(r.run(output.ModeHuman, ""), true, true); err == nil {
		r.t.Fatal("the concurrent release finished; want it stopped at the erase")
	}
	if !r.marked() {
		r.t.Fatal("the concurrent release did not leave the record marked")
	}
	r.mu.Lock()
	r.eraseErr = nil
	r.mu.Unlock()
	forgetRoleCredentials()
}

// releasedAndRemoved is a release in another process that finished: the
// fakes' cluster, registry and bucket deleted, and the instance's
// directory, its record among it, removed.
func (r *fix2Rig) releasedAndRemoved() {
	r.t.Helper()
	r.deleteInTheCloud()
	if err := r.dir.RemoveInstance("atlas"); err != nil {
		stepFailed(r.t, "dir.RemoveInstance", err)
	}
}

// at is stop as the hook a question's answer runs, noting afterwards what
// had been resolved, called and opened by then.
func (r *fix2Rig) at(stop func()) func() {
	return func() {
		stop()
		resolved, called := len(r.tokens.Resolutions()), len(r.log.Calls())
		r.fmu.Lock()
		defer r.fmu.Unlock()
		r.ran, r.resolved, r.called, r.opened = true, resolved, called, r.opens
	}
}

// sinceTheHook is whether the hook ran, and the resolutions, the calls
// through the identity seam and toolchain's provider opens since it did.
func (r *fix2Rig) sinceTheHook() (ran bool, resolutions []storageResolution, calls []identityCall, opens int) {
	resolutions, calls = r.tokens.Resolutions(), r.log.Calls()
	r.fmu.Lock()
	defer r.fmu.Unlock()
	if !r.ran {
		return false, resolutions, calls, r.opens
	}
	return true, resolutions[r.resolved:], calls[r.called:], r.opens - r.opened
}

// toolchainOpener is m3b13bRig's opener, each open counted.
func (r *fix2Rig) toolchainOpener() providerOpener {
	open := r.opener()
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		r.fmu.Lock()
		r.opens++
		r.fmu.Unlock()
		return open(meta, src)
	}
}

// fix2Subject is one command that loads the record, asks in a terminal,
// and creates the bucket (bucket) or the registry after the yes; run runs
// it on the rig, its answer "y" read after hook.
type fix2Subject struct {
	name   string
	bucket bool
	run    func(t *testing.T, r *fix2Rig, hook func()) error
}

// fix2Upload is storage cp's upload of a new object to app/.
var fix2Upload = fix2Subject{name: "storage cp's upload", bucket: true, run: func(t *testing.T, r *fix2Rig, hook func()) error {
	run := r.run(output.ModeHuman, "y\n")
	run.answers.at = hook
	src := m3b10cLocal(t, "late.csv", []byte("late\n"))
	return withFlags(t, &storageCpCommand{}).Run(t.Context(), run.env, []string{src, "atlas:app/late.csv"})
}}

// fix2SecretSet is secret set of apps/api's TOKEN, asked on the
// controlling terminal.
var fix2SecretSet = fix2Subject{name: "secret set", bucket: true, run: func(t *testing.T, r *fix2Rig, hook func()) error {
	tty := newM3b10cAnswers("y\n")
	tty.at = hook
	value := m3b10cLocal(t, "value", []byte("s3cret"))
	c := withFlags(t, &secretSetCommand{}, "--from-file", value)
	c.openTerminal = func() (io.ReadWriteCloser, error) { return tty, nil }
	return c.Run(t.Context(), r.run(output.ModeHuman, "").env, []string{"atlas", "apps/api", "TOKEN"})
}}

// fix2Toolchain is toolchain's mirror of the builder and the fetcher.
var fix2Toolchain = fix2Subject{name: "toolchain", run: func(t *testing.T, r *fix2Rig, hook func()) error {
	run := r.run(output.ModeHuman, "y\n")
	run.answers.at = hook
	c := withFlags(t, &toolchainCommand{}, slices.Clone(m3b9cImages)...)
	c.newBuilder = func(func(string)) mirroringBuilder { return &fakeMirror{} }
	c.openProvider = r.toolchainOpener()
	return c.Run(t.Context(), run.env, []string{"atlas"})
}}

// fix2Refused fails t unless err is want, of kind, exit 1.
func fix2Refused(t *testing.T, what string, err error, want, kind string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s was not refused", what)
	case err.Error() != want:
		t.Errorf("%s was refused in other words\n got %q\nwant %q", what, printable(err.Error()), want)
	case kindOf(classified(err)) != kind || exitCodeOf(err) != 1:
		t.Errorf("%s's refusal is kind %s, exit %d; want %s, exit 1", what, kindOf(classified(err)), exitCodeOf(err), kind)
	}
}

// createdNothing fails t unless, since the hook, nothing of the writer was
// resolved or opened and toolchain's provider was not opened, and nothing
// was ever ensured: the bucket is gone and empty, ensured never, and the
// registry ensured never.
func (r *fix2Rig) createdNothing(t *testing.T, what string) {
	t.Helper()
	ran, resolutions, calls, opens := r.sinceTheHook()
	if !ran {
		t.Fatalf("%s asked nothing; want its question answered after the release", what)
	}
	if len(resolutions) != 0 {
		t.Errorf("%s resolved %v after the release; want nothing, not the writer's source", what, resolutions)
	}
	for _, c := range calls {
		if c.Op == "OpenForWrite" {
			t.Errorf("%s opened the writer's keys after the release: %+v", what, c)
		}
	}
	if opens != 0 {
		t.Errorf("%s opened the registry's provider %d times after the release", what, opens)
	}
	if _, ensures, gone, objects := r.cloud.state(); ensures != 0 || !gone || objects != 0 {
		t.Errorf("%s left the bucket ensured %d times, gone %t, holding %d objects; want never, gone, none", what, ensures, gone, objects)
	}
	if len(r.fp.ensured) != 0 {
		t.Errorf("%s ensured the registry %d times", what, len(r.fp.ensured))
	}
}

// finishes runs the release again, which finishes with no cloud call, and
// fails t unless it removed the instance and left no bucket and no
// registry in the fakes: the bucket gone, empty and never ensured, the
// registry deleted once and never ensured.
func (r *fix2Rig) finishes(t *testing.T) {
	t.Helper()
	if err := r.release(r.run(output.ModeHuman, ""), true, false); err != nil {
		t.Fatalf("the finish: %s", printable(err.Error()))
	}
	if exists, _ := r.dir.InstanceExists("atlas"); exists {
		t.Error("the instance's directory is still there after the finish")
	}
	if _, ensures, gone, objects := r.cloud.state(); ensures != 0 || !gone || objects != 0 {
		t.Errorf("after the finish the bucket was ensured %d times, gone %t, holding %d objects; want never, gone, none: "+
			"a bucket created again after the mark is left billing with no record", ensures, gone, objects)
	}
	if len(r.fp.ensured) != 0 || len(r.fp.regDeleted) != 1 {
		t.Errorf("after the finish the registry was ensured %d times and deleted %d; want never, once: "+
			"a registry created again after the mark is left billing with no record", len(r.fp.ensured), len(r.fp.regDeleted))
	}
}

// K-1: storage cp's upload, secret set and toolchain load atlas at
// running and ask in a terminal; while each waits, a release in another
// process deletes the cluster, the registry and the bucket, saves the
// cloud_deleted mark and stops, simulated (the fakes and the record
// changed, nothing erased) and run for real (release --yes --delete-data,
// its erase refused), on both writer routes. Answered yes, each is refused
// in releasingRefused's words, kind internal, exit 1, with nothing of the
// writer resolved or opened after the release, the registry's provider
// not opened, and neither the bucket nor the registry ensured; the record
// stays at deleting, marked; and the finish removes the instance, leaving
// no bucket and no registry.
func TestM3b13Fix2AnsweredAfterAStoppedReleaseCreatesNothing(t *testing.T) {
	for _, s := range []fix2Subject{fix2Upload, fix2SecretSet, fix2Toolchain} {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			for _, stop := range []struct {
				name string
				run  func(*fix2Rig) func()
			}{
				{"simulated", func(r *fix2Rig) func() { return r.markedAndStopped }},
				{"run for real", func(r *fix2Rig) func() { return r.releasedAndStopped }},
			} {
				t.Run(fmt.Sprintf("%s on %s, the release %s", s.name, fix2RouteName(route), stop.name), func(t *testing.T) {
					setInteractive(t, true)
					r := newFix2Rig(t, route)
					err := s.run(t, r, r.at(stop.run(r)))
					fix2Refused(t, s.name, err, fix1Refusal, kindInternal)
					r.createdNothing(t, s.name)
					if !r.marked() {
						t.Error("the record is not at deleting, marked cloud_deleted, after the refusal")
					}
					r.finishes(t)
				})
			}
		}
	}
}

// K-1, also found: a release that FINISHED while the question waited, its
// record removed with the instance's directory. toolchain and storage cp's
// upload, answered yes, are refused as loadRecord refuses a missing record,
// not_found, exit 1, on both writer routes, with nothing of the writer
// resolved or opened after it, nothing ensured, and no directory made
// again.
func TestM3b13Fix2AnsweredAfterAFinishedReleaseCreatesNothing(t *testing.T) {
	for _, s := range []fix2Subject{fix2Upload, fix2Toolchain} {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			t.Run(s.name+" on "+fix2RouteName(route), func(t *testing.T) {
				setInteractive(t, true)
				r := newFix2Rig(t, route)
				err := s.run(t, r, r.at(r.releasedAndRemoved))
				fix2Refused(t, s.name, err, fix2Missing, kindNotFound)
				r.createdNothing(t, s.name)
				if exists, _ := r.dir.InstanceExists("atlas"); exists {
					t.Error("the instance's directory was made again")
				}
			})
		}
	}
}

// storage.Open's own check, at the point of creation: a release that
// marks the record between openStorageWriter's re-read and storage.Open's
// load, here as the writer's token source is resolved, under --yes. The
// upload and secret set are refused in releasingRefused's words (storage.
// ErrReleasing, told by openStorageWriter), kind internal, exit 1, with the
// provider never opened and nothing ensured; and the finish leaves no
// bucket and no registry.
func TestM3b13Fix2StorageOpenRefusesAMintAtDeleting(t *testing.T) {
	for _, s := range []struct {
		name string
		run  func(t *testing.T, r *fix2Rig) error
	}{
		{"storage cp's upload", func(t *testing.T, r *fix2Rig) error {
			src := m3b10cLocal(t, "late.csv", []byte("late\n"))
			return withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.run(output.ModeHuman, "").env, []string{src, "atlas:app/late.csv"})
		}},
		{"secret set", func(t *testing.T, r *fix2Rig) error {
			value := m3b10cLocal(t, "value", []byte("s3cret"))
			return withFlags(t, &secretSetCommand{}, "--from-file", value, "--yes").Run(t.Context(), r.run(output.ModeHuman, "").env, []string{"atlas", "apps/api", "TOKEN"})
		}},
	} {
		t.Run(s.name, func(t *testing.T) {
			setInteractive(t, false)
			r := newFix2Rig(t, config.RouteCertificate)
			prev := storageTokensDefault
			marked := 0
			storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
				if src.Kind() == sourceWriter {
					marked++
					r.markedAndStopped()
				}
				return prev(src)
			}
			t.Cleanup(func() { storageTokensDefault = prev })
			err := s.run(t, r)
			if marked != 1 {
				t.Fatalf("the writer's source was resolved %d times; want once, the release marking the record then", marked)
			}
			fix2Refused(t, s.name, err, fix1Refusal, kindInternal)
			if opens, ensures, gone, objects := r.cloud.state(); opens != 0 || ensures != 0 || !gone || objects != 0 {
				t.Errorf("the storage provider was opened %d times and ensured %d, gone %t, holding %d objects; want none, none, gone, none",
					opens, ensures, gone, objects)
			}
			if !r.marked() {
				t.Error("the record is not at deleting, marked cloud_deleted, after the refusal")
			}
			r.finishes(t)
		})
	}
}

// fix2Running is a copy of meta at running, not marked, as a command that
// loaded it before a release would hold it.
func fix2Running(meta *config.InstanceMetadata) *config.InstanceMetadata {
	running := *meta
	running.Status, running.CloudDeleted = config.InstanceRunning, false
	return &running
}

// The re-reads, alone: openStorageWriter's mint and ensureRegistryAs are
// each handed atlas at running while the record on disk is at deleting,
// marked and not, and refused in releasingRefused's words, kind internal,
// with no storage source resolved, nothing opened of the identity store,
// the storage provider and the registry's provider never opened, and the
// configuration directory as it was; with the record gone they are refused
// as loadRecord refuses it, not_found, with the same nothing done. With the
// record on disk at running too, the mint opens the bucket as the writer
// and ensures it, and ensureRegistryAs opens the registry's provider.
func TestM3b13Fix2BackstopsReadTheRecordOnDisk(t *testing.T) {
	nothingDone := func(t *testing.T, r *fix1Rig, before map[string]string) {
		t.Helper()
		if seen, got, calls := r.reached(), r.tokens.Resolutions(), r.log.Calls(); len(seen)+len(got)+len(calls) != 0 {
			t.Errorf("it reached %q, resolved %d storage sources and called the identity store %d times; want nothing",
				seen, len(got), len(calls))
		}
		if opens, ensures, _, _ := r.cloud.state(); opens+ensures != 0 {
			t.Errorf("the storage provider was opened %d times and ensured %d", opens, ensures)
		}
		if before != nil {
			sameTree(t, "the refused backstop", before, treeOf(t, r.dir.Path()))
		}
	}
	for _, marked := range []bool{true, false} {
		t.Run("openStorageWriter's mint, the record on disk at deleting, "+fix1MarkName(marked), func(t *testing.T) {
			r := newFix1Rig(t, config.RouteCertificate, marked)
			env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
			before := treeOf(t, r.dir.Path())
			_, err := openStorageWriter(t.Context(), env, fix2Running(r.record()), writerConsent(consentYes, true), storage.Options{Mint: true})
			fix2Refused(t, "openStorageWriter's mint", err, fix1Refusal, kindInternal)
			nothingDone(t, r, before)
		})
		t.Run("ensureRegistryAs, the record on disk at deleting, "+fix1MarkName(marked), func(t *testing.T) {
			r := newFix1Rig(t, config.RouteCertificate, marked)
			env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
			running := fix2Running(r.record())
			src, err := writerSource(r.dir, running, writerConsent(consentYes, true))
			if err != nil {
				stepFailed(t, "writerSource", err)
			}
			before := treeOf(t, r.dir.Path())
			_, err = ensureRegistryAs(t.Context(), env, "atlas", running, src, r.opener())
			fix2Refused(t, "ensureRegistryAs", err, fix1Refusal, kindInternal)
			nothingDone(t, r, before)
		})
	}
	t.Run("openStorageWriter's mint, the record gone", func(t *testing.T) {
		r := newFix1Rig(t, config.RouteCertificate, false)
		running := fix2Running(r.record())
		if err := r.dir.RemoveInstance("atlas"); err != nil {
			stepFailed(t, "dir.RemoveInstance", err)
		}
		env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
		_, err := openStorageWriter(t.Context(), env, running, writerConsent(consentYes, true), storage.Options{Mint: true})
		fix2Refused(t, "openStorageWriter's mint", err, fix2Missing, kindNotFound)
		nothingDone(t, r, nil)
	})
	t.Run("ensureRegistryAs, the record gone", func(t *testing.T) {
		r := newFix1Rig(t, config.RouteCertificate, false)
		running := fix2Running(r.record())
		src, err := writerSource(r.dir, running, writerConsent(consentYes, true))
		if err != nil {
			stepFailed(t, "writerSource", err)
		}
		if err := r.dir.RemoveInstance("atlas"); err != nil {
			stepFailed(t, "dir.RemoveInstance", err)
		}
		env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
		_, err = ensureRegistryAs(t.Context(), env, "atlas", running, src, r.opener())
		fix2Refused(t, "ensureRegistryAs", err, fix2Missing, kindNotFound)
		nothingDone(t, r, nil)
	})
	t.Run("the record on disk at running", func(t *testing.T) {
		r := newFix1Rig(t, config.RouteCertificate, false)
		r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceRunning })
		env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
		meta := r.record()
		session, err := openStorageWriter(t.Context(), env, meta, writerConsent(consentYes, true), storage.Options{Mint: true})
		if err != nil {
			t.Fatalf("openStorageWriter's mint at running was refused: %s", printable(err.Error()))
		}
		if session.Store == nil || session.Bucket != meta.Storage.Bucket {
			t.Error("openStorageWriter's mint at running opened no Store, or another bucket")
		}
		if got := r.tokens.Resolutions(); len(got) != 1 || got[0].Kind != sourceWriter {
			t.Errorf("openStorageWriter's mint at running resolved %v; want the writer's alone", got)
		}
		if opens, ensures, _, _ := r.cloud.state(); opens != 1 || ensures != 1 {
			t.Errorf("openStorageWriter's mint at running opened the provider %d times and ensured %d; want once and once", opens, ensures)
		}
		src, err := writerSource(r.dir, meta, writerConsent(consentYes, true))
		if err != nil {
			stepFailed(t, "writerSource", err)
		}
		if _, err := ensureRegistryAs(t.Context(), env, "atlas", meta, src, r.opener()); !errors.Is(err, errFix1Reached) {
			t.Errorf("ensureRegistryAs at running did not open its provider (refused %t)", err != nil)
		}
		if seen := r.reached(); !slices.Equal(seen, []string{"planck"}) {
			t.Errorf("ensureRegistryAs at running reached %q; want the provider once", seen)
		}
	})
}

// K-1 for kernel deploy, storage deploy and ai deploy, whose question comes before the
// registry's ensure: each, in a terminal, reads its plan as the reader,
// prints it and asks; while it waits, a release in another process deletes
// the registry, saves the cloud_deleted mark and stops (simulated: the
// fake's registry deleted, the record on disk at deleting, marked).
// Answered yes, each opens its writer and is then refused at the ensure,
// its error starting with releasingRefused's words, kind internal, exit 1,
// with the registry never ensured and no image pushed or built; kernel
// deploy and ai deploy applied nothing; storage deploy's refusal goes on to name what it
// applied before (the keyholder's ServiceAccount). The record stays at
// deleting, marked, and the finish, which opens no provider, removes the
// instance with the registry deleted once and never ensured.
func TestM3b13Fix2DeploysAnsweredAfterAStoppedReleaseEnsureNothing(t *testing.T) {
	type deployRun struct {
		dir     config.Dir
		fp      *fakeProvider
		fb      *fakeBuilder
		err     error
		stderr  string
		applied int
	}
	for _, row := range []struct {
		name string
		run  func(t *testing.T, hook func(dir config.Dir, fp *fakeProvider)) deployRun
	}{
		{"kernel deploy", func(t *testing.T, hook func(config.Dir, *fakeProvider)) deployRun {
			r := newKernelRig(t, nil)
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = m3b8cAnswering("y\ny\ny\n", func() { hook(r.dir, r.fp) })
			err := r.cmd(t).Run(t.Context(), env, []string{writeName})
			return deployRun{dir: r.dir, fp: r.fp, fb: r.fb, err: err, stderr: errb.String(), applied: len(r.fc.applied)}
		}},
		{"storage deploy", func(t *testing.T, hook func(config.Dir, *fakeProvider)) deployRun {
			r := newStorageRig(t, nil)
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = m3b8cAnswering("y\ny\ny\n", func() { hook(r.dir, r.fp) })
			err := r.cmd(t).Run(t.Context(), env, []string{writeName})
			return deployRun{dir: r.dir, fp: r.fp, fb: r.fb, err: err, stderr: errb.String(), applied: len(r.fc.applied)}
		}},
		{"ai deploy", func(t *testing.T, hook func(config.Dir, *fakeProvider)) deployRun {
			r := newAIRig(t, nil)
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = m3b8cAnswering("y\ny\ny\n", func() { hook(r.dir, r.fp) })
			err := r.cmd(t).Run(t.Context(), env, []string{writeName})
			return deployRun{dir: r.dir, fp: r.fp, fb: r.fb, err: err, stderr: errb.String(), applied: len(r.fc.applied)}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			asked := false
			run := row.run(t, func(dir config.Dir, fp *fakeProvider) {
				asked = true
				meta, err := dir.LoadInstanceMetadata(writeName)
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				if err := fp.DeleteRegistry(context.Background(), registryRefFor(meta)); err != nil {
					stepFailed(t, "DeleteRegistry", err)
				}
				if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
					m.Status, m.CloudDeleted = config.InstanceDeleting, true
					return nil
				}); err != nil {
					stepFailed(t, "dir.UpdateInstanceMetadata", err)
				}
			})
			if !asked {
				t.Fatalf("%s asked nothing; want its question answered after the release:\n%s", row.name, printable(run.stderr))
			}
			switch {
			case run.err == nil:
				t.Fatalf("%s was not refused", row.name)
			case !strings.HasPrefix(run.err.Error(), fix1Refusal+"; "):
				t.Errorf("%s was refused in other words\n got %q\nwant it to start %q", row.name, printable(run.err.Error()), fix1Refusal)
			case kindOf(classified(run.err)) != kindInternal || exitCodeOf(run.err) != 1:
				t.Errorf("%s's refusal is kind %s, exit %d; want %s, exit 1", row.name, kindOf(classified(run.err)), exitCodeOf(run.err), kindInternal)
			}
			if len(run.fp.ensured)+len(run.fb.embedded)+len(run.fb.built) != 0 {
				t.Errorf("%s ensured the registry %d times, pushed %d images and built %d; want none",
					row.name, len(run.fp.ensured), len(run.fb.embedded), len(run.fb.built))
			}
			if row.name != "storage deploy" && run.applied != 0 {
				t.Errorf("%s applied %d streams; want none", row.name, run.applied)
			}
			if meta, err := run.dir.LoadInstanceMetadata(writeName); err != nil || meta.Status != config.InstanceDeleting || !meta.CloudDeleted {
				t.Error("the record is not at deleting, marked cloud_deleted, after the refusal")
			}
			opened := 0
			finish := &releaseCommand{assumeYes: true, openProvider: func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
				opened++
				return nil, errFix1Reached
			}}
			env, _, _ := testEnvBoth(run.dir, output.ModeHuman)
			if err := finish.Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("the finish: %s", printable(err.Error()))
			}
			if exists, _ := run.dir.InstanceExists(writeName); exists || opened != 0 {
				t.Errorf("after the finish the instance's directory is there %t, and the provider was opened %d times; want gone, never", exists, opened)
			}
			if len(run.fp.ensured) != 0 || len(run.fp.regDeleted) != 1 {
				t.Errorf("after the finish the registry was ensured %d times and deleted %d; want never, once", len(run.fp.ensured), len(run.fp.regDeleted))
			}
		})
	}
}
