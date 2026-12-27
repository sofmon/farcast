package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// The tests of release's plan (the install wizard's design, §5.11, its step
// W7). Its confirm's are releaseconfirm_test.go's.

// releaseHolding is a planCommand's prepare: a fake bucket of the instance's
// holding objects of the sizes given, which its reader may read, or, with
// listErr, may read and cannot.
func releaseHolding(listErr error, sizes ...int) func(t *testing.T, dir config.Dir) {
	return func(t *testing.T, dir config.Dir) {
		t.Helper()
		f := giveStorage(t, dir, writeName, sizes...)
		f.listErr = listErr
		if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
			recordGrantedResources(m)
			return nil
		}); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
	}
}

// releasePlanRows is release's planCommands rows: a plan reads no cluster,
// and opens no provider and no writer.
func releasePlanRows() []planCommand {
	row := func(shape string, prepare func(t *testing.T, dir config.Dir), edit func(*config.InstanceMetadata), flags ...string) planCommand {
		f := &planFakes{provider: &fakeProvider{}, builder: &fakeBuilder{}}
		return planCommand{name: "release", shape: shape, identity: "none", args: []string{writeName}, flags: flags, fakes: f,
			prepare: prepare, edit: edit,
			cmd: func() Command {
				return &releaseCommand{now: planClock, openProvider: func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
					f.opened++
					f.writers++
					return f.provider, nil
				}}
			}}
	}
	return []planCommand{
		row("an empty bucket", releaseHolding(nil), nil),
		row("a bucket that holds data, blocked", releaseHolding(nil, 10, 20), nil),
		row("a bucket that holds data, --delete-data", releaseHolding(nil, 10, 20), nil, "--delete-data"),
		row("a bucket not counted", releaseHolding(errors.New("the reader's read failed")), nil),
		row("no bucket, a keeper elsewhere", nil, func(m *config.InstanceMetadata) {
			m.Storage = nil
			m.Keepers = []config.Keeper{{Device: "laptop"}, {Device: "old-phone", Revoked: true}}
		}),
		row("an earlier release's finish", nil, func(m *config.InstanceMetadata) {
			m.Status, m.CloudDeleted = config.InstanceDeleting, true
		}),
	}
}

// releaseBoundOf is sampleBound as release's plan, whose facts it words its
// own way (planFactLines), with --delete-data as given.
func releaseBoundOf(deleteData string, facts ...plan.Fact) plan.Bound {
	b := sampleBound(facts...)
	b.Command = "release"
	b.Options = []plan.Option{{Flag: "delete-data", Value: deleteData}}
	return b
}

// releaseRenderRows is TestEveryBoundFactIsRendered's rows of the facts
// release alone binds, in its plan.
func releaseRenderRows() []renderRow {
	row := func(name string, f plan.Fact, deleteData string, want map[string][]string) renderRow {
		r := factRow(name, f, want)
		r.bound = releaseBoundOf(deleteData, f)
		return r
	}
	stored := func(state, reason string) plan.StoredDataFact {
		return plan.StoredDataFact{Type: plan.TypeStoredData, Bucket: "f-sbucket", State: state, Reason: reason}
	}
	return []renderRow{
		row("stored data, another state", stored("f-sstate", "f-sreason"), "false", map[string][]string{
			"type": {"\nstored data: "}, "bucket": {"f-sbucket"}, "state": {"(f-sstate"}, "reason": {", f-sreason)"},
		}),
		row("stored data, empty", stored(plan.StoredEmpty, ""), "false", map[string][]string{
			"state": {"\nstored data: f-sbucket holds nothing (empty)\n"},
		}),
		row("stored data, held", stored(plan.StoredHoldsData, ""), "true", map[string][]string{
			"state": {"\nstored data: f-sbucket holds data (holds_data), which is destroyed with the instance and permanently unreadable after that\n"},
		}),
		row("stored data, gone", stored(plan.StoredGone, ""), "false", map[string][]string{
			"state": {"\nstored data: f-sbucket is no longer there (gone), so there is nothing to delete\n"},
		}),
		row("stored data, not counted", stored(plan.StoredNotCounted, plan.UncountedNotGranted), "false", map[string][]string{
			"reason": {"\nstored data: f-sbucket was not counted (not_counted, reader_not_granted): " +
				"the writer counts it before anything is deleted, and release stops, deleting nothing, if it holds objects\n"},
		}),
		row("stored data, not counted, --delete-data", stored(plan.StoredNotCounted, plan.UncountedReaderFailed), "true", map[string][]string{
			"reason": {"\nstored data: f-sbucket was not counted (not_counted, reader_failed): " +
				"it is destroyed whatever it holds, and what it held is permanently unreadable\n"},
		}),
		row("stored data, none", plan.StoredDataFact{Type: plan.TypeStoredData, State: plan.StoredNone}, "false", map[string][]string{
			"state": {"\nstored data: none, the record names no storage bucket\n"},
		}),
		row("keepers", plan.KeepersFact{Type: plan.TypeKeepers, Here: "f-khere", Elsewhere: []plan.KeeperDevice{{Device: "f-kdev1"}, {Device: "f-kdev2", Revoked: true}}},
			"false", map[string][]string{
				"type":               {"\nkeeper on this machine: "},
				"here":               {"\nkeeper on this machine: f-khere\n"},
				"elsewhere[].device": {"\nkeepers on other devices: f-kdev1, f-kdev2 (revoked); release cannot reach them, "},
				"elsewhere[].revoked": {"f-kdev1, f-kdev2 (revoked); ",
					"each holds this instance's bundle until 'farcast keeper uninstall h-instance' is run on it\n"},
			}),
		row("keepers, this machine's wiped", plan.KeepersFact{Type: plan.TypeKeepers, Here: plan.KeeperWipe}, "false", map[string][]string{
			"here": {"\nkeeper on this machine: wipe, its bundle and leaf key are wiped and its ledger is kept\nkeepers on other devices: none\n"},
		}),
		row("keepers, this machine's kept", plan.KeepersFact{Type: plan.TypeKeepers, Here: plan.KeeperKeep}, "false", map[string][]string{
			"here": {"\nkeeper on this machine: keep, a bucket release could not find may hold data only its bundle opens\n"},
		}),
		row("keepers, this machine's untouched", plan.KeepersFact{Type: plan.TypeKeepers, Here: plan.KeeperUntouched}, "false", map[string][]string{
			"here": {"\nkeeper on this machine: untouched, nothing proves that it is this instance's\n"},
		}),
		row("release's teardown", plan.TeardownFact{Type: plan.TypeTeardown, SHA256: "f-rsha", ProjectOrigin: projectFromSetup}, "false", map[string][]string{
			"sha256": {"\nteardown: a block, sha256 f-rsha, which release prints once everything in the cloud is gone\n" +
				"  it is not shown before that: pasted first, it would remove the account that deletes the cluster\n"},
			"project_origin": {"\n  project: setup (its setup made it, and no block removes it)\n"},
		}),
		row("release's teardown, not recorded", plan.TeardownFact{Type: plan.TypeTeardown, None: plan.TeardownNotRecorded, ProjectOrigin: projectGiven}, "false",
			map[string][]string{
				"none":           {"\nteardown: none (not_recorded): the record names nothing a setup made in Google\n"},
				"project_origin": {"\n  project: given (its setup did not make it)\n"},
			}),
		row("release's erase", plan.EraseFact{Type: plan.TypeErase, Items: []string{plan.EraseReaderKeys, plan.EraseWriterKeys, plan.EraseGoogleMadeKey,
			plan.EraseUploadedReaderKey, plan.EraseStorageKeys, plan.EraseTunnelKeys, plan.EraseAccountKeys, plan.EraseKeeperBundle, plan.EraseInstanceRecord, "f-reitem"}}, "false",
			map[string][]string{
				"items[]": {"\nerase, on this machine, once everything in the cloud is gone: the reader's keys and certificates (reader_keys); " +
					"the writer's keys and certificates (writer_keys); farcast's copy of the key Google made (google_made_key); " +
					"the reader's uploaded key (uploaded_reader_key); the storage keys, which alone open its stored data (storage_keys); " +
					"its certificate authority and the tunnel's keys (tunnel_keys); " +
					"the keys of its account at the certificate authority, in concourse/ (account_keys); this machine's keeper's bundle and leaf key (keeper_bundle); " +
					"the instance's record (instance_record); f-reitem\n"},
			}),
	}
}

// TestReleasePlansReadAsTheReaderAlone: a plan reads the bucket as the
// instance's reader, or not at all; it opens no writer and no provider,
// changes nothing on this machine, and says nothing on stderr (releaseRig's
// plan). Whatever the reader's state, it never blocks: the plan says that the
// bucket was not counted, and why.
func TestReleasePlansReadAsTheReaderAlone(t *testing.T) {
	const bucket = "farcast-atlas-0badc0de"
	for name, tc := range map[string]struct {
		set     func(r *releaseRig)
		state   plan.StoredDataFact
		reads   []string
		deletes bool // the plan names the bucket's delete
	}{
		"an empty bucket": {func(*releaseRig) {}, plan.StoredDataFact{Bucket: bucket, State: plan.StoredEmpty}, []string{"reader opens", "reader counts"}, true},
		"a bucket gone": {func(r *releaseRig) { r.store.absent = true }, plan.StoredDataFact{Bucket: bucket, State: plan.StoredGone},
			[]string{"reader opens"}, false},
		"a reader that may not read it": {func(r *releaseRig) { r.edit(func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }) },
			plan.StoredDataFact{Bucket: bucket, State: plan.StoredNotCounted, Reason: plan.UncountedNotGranted}, nil, true},
		"no reader": {func(r *releaseRig) { r.edit(func(m *config.InstanceMetadata) { m.Reader = nil }) },
			plan.StoredDataFact{Bucket: bucket, State: plan.StoredNotCounted, Reason: plan.UncountedNotGranted}, nil, true},
		"a reader refused": {func(r *releaseRig) { r.store.refuse["reader opens"] = errM3b11Denied },
			plan.StoredDataFact{Bucket: bucket, State: plan.StoredNotCounted, Reason: plan.UncountedReaderFailed}, []string{"reader opens"}, true},
		"no bucket": {func(r *releaseRig) { r.edit(func(m *config.InstanceMetadata) { m.Storage = nil }) },
			plan.StoredDataFact{State: plan.StoredNone}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			setInteractive(t, true)
			r := newReleaseRig(t)
			tc.set(r)
			before := treeOf(t, r.dir.Path())
			_, b := r.plan()
			sameTree(t, "a plan", before, treeOf(t, r.dir.Path()))
			tc.state.Type = plan.TypeStoredData
			if len(b.Blocked) != 0 || !slices.Contains(comparableFacts(b), plan.Fact(tc.state)) {
				t.Errorf("the plan has %d blocks, or does not say %+v", len(b.Blocked), tc.state)
			}
			if got := r.steps(0); !slices.Equal(got, tc.reads) {
				t.Errorf("the plan made %q; want %q", got, tc.reads)
			}
			names := slices.Contains(comparableFacts(b), plan.Fact(plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudStorage, Action: plan.CloudDeleteBucket, Target: "gs://" + bucket}))
			if names != tc.deletes {
				t.Errorf("the plan names the bucket's delete: %t; want %t", names, tc.deletes)
			}
			if slices.Contains(r.tokens.Identities(), kube.Writer) || len(m3b13bLogOps(r.log, "OpenForWrite")) != 0 {
				t.Error("the plan opened the writer")
			}
		})
	}
}

// comparableFacts is b's facts that == can compare: those with no list.
func comparableFacts(b plan.Bound) []plan.Fact {
	return slices.DeleteFunc(slices.Clone(b.Facts), func(f plan.Fact) bool {
		switch f.(type) {
		case plan.KeepersFact, plan.EraseFact:
			return true
		}
		return false
	})
}

// TestReleasePlanBlocks: a writer whose keys this machine does not hold, or
// whose anchor has ended, blocks a plan under the kind its open would give,
// and so does data without --delete-data, beside it; a plan that is blocked
// names no fact. None of them blocks a finish, which opens no writer and has
// no bucket left.
func TestReleasePlanBlocks(t *testing.T) {
	noKeys := func(r *releaseRig) {
		if err := os.RemoveAll(filepath.Join(r.dir.InstancePath("atlas"), "identity", "writer")); err != nil {
			t.Fatal("the writer's keys could not be removed")
		}
	}
	ended := func(r *releaseRig) {
		r.edit(func(m *config.InstanceMetadata) {
			for i := range m.Identity.Roles {
				if m.Identity.Roles[i].Role == config.RoleWriter {
					m.Identity.Roles[i].AnchorNotAfter = time.Now().Add(-time.Hour).UTC()
				}
			}
		})
	}
	for name, tc := range map[string]struct {
		sizes []int
		flags []string
		set   func(r *releaseRig)
		kinds []string
	}{
		"no writer's keys":                    {nil, nil, noKeys, []string{kindCredentialMissing}},
		"a writer's anchor ended":             {nil, nil, ended, []string{kindCredentialExpired}},
		"data":                                {[]int{10}, nil, func(*releaseRig) {}, []string{kindBucketHoldsData}},
		"data and no writer's keys":           {[]int{10}, nil, noKeys, []string{kindCredentialMissing, kindBucketHoldsData}},
		"--delete-data and an anchor ended":   {[]int{10}, []string{"--delete-data"}, ended, []string{kindCredentialExpired}},
		"--delete-data, and nothing in a way": {[]int{10}, []string{"--delete-data"}, func(*releaseRig) {}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseRig(t, tc.sizes...)
			tc.set(r)
			doc, b := r.plan(tc.flags...)
			var kinds []string
			for _, bl := range b.Blocked {
				kinds = append(kinds, bl.Kind)
			}
			if !slices.Equal(kinds, tc.kinds) || (len(b.Blocked) != 0) != (len(b.Facts) == 0) {
				t.Fatalf("the plan is blocked by %q with %d facts; want %q", kinds, len(b.Facts), tc.kinds)
			}
			if len(b.Options) != 1 || b.Options[0].Flag != "delete-data" {
				t.Errorf("the plan binds the options %+v", b.Options)
			}
			if tc.kinds == nil {
				return
			}
			before, from := r.record(), r.here()
			run, err := r.do(output.ModeHuman, append(slices.Clone(tc.flags), "--confirm", doc.Digest)...)
			r.refused(run, err, from, before, tc.kinds[0], b.Blocked[0].Message)

			r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true })
			if _, b := r.plan(tc.flags...); len(b.Blocked) != 0 || len(b.Facts) != 3 {
				t.Errorf("a finish's plan has the blocks %+v and %d facts", b.Blocked, len(b.Facts))
			}
		})
	}
}

// TestReleasePlanNamesNoCount: how much the bucket holds changes with every
// write of a live instance, so no plan says it, and the same plan holds at
// another count.
func TestReleasePlanNamesNoCount(t *testing.T) {
	setInteractive(t, false)
	r := newReleaseRig(t, 10, 20)
	first, _ := r.plan("--delete-data")
	r.put(3000)
	second, _ := r.plan("--delete-data")
	if first.Digest != second.Digest {
		t.Error("another object changed the plan of a bucket that already held data")
	}
	run, err := r.do(output.ModeJSON, "--delete-data", "--confirm", first.Digest)
	if err != nil {
		t.Fatalf("release --confirm: %s", printable(err.Error()))
	}
	if !strings.Contains(run.out.String(), `"deleted_objects":3,`) {
		t.Error("the result does not say how many objects went")
	}
}

// TestReleasePlanOfABegunRelease: a record an earlier release left at
// deleting, unmarked, has the full plan, which says so first of its notices.
func TestReleasePlanOfABegunRelease(t *testing.T) {
	r := newReleaseRig(t)
	r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
	_, b := r.plan()
	if n := noticesOf(b); len(n) == 0 || n[0] != msgReleasePlanBegun {
		t.Errorf("the plan's notices begin %q; want %q", n[:min(1, len(n))], msgReleasePlanBegun)
	}
}

// TestReleasePlanRefusals (backlog B50): what release refuses before it has a
// plan, --plan refuses too, with the same kind in every answer.
func TestReleasePlanRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(t *testing.T, r *releaseRig)
		kind string
	}{
		"no such instance": {func(t *testing.T, r *releaseRig) {
			if err := os.RemoveAll(r.dir.InstancePath("atlas")); err != nil {
				t.Fatal("the instance could not be removed")
			}
		}, kindNotFound},
		"no record": {func(t *testing.T, r *releaseRig) {
			if err := os.Remove(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml")); err != nil {
				t.Fatal("the record could not be removed")
			}
		}, kindNotFound},
		"a record that does not parse": {func(t *testing.T, r *releaseRig) {
			if err := os.WriteFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"), []byte("name: [planted-value\n"), 0o600); err != nil {
				t.Fatal("the record could not be written")
			}
		}, kindRecordUnreadable},
		"an install's hand-off that did not finish": {func(t *testing.T, r *releaseRig) {
			m3b13cPending(t, r.dir, "atlas", config.PendingInstall)
			m3b13cKeysPending(t, r.dir)
		}, kindInstallState},
		"a record the block cannot be rendered from": {func(t *testing.T, r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) { m.Project = "Proj_Atlas" })
		}, kindCredentialMissing},
	} {
		for _, answer := range [][]string{{"--plan"}, {"--confirm", sampleDigest}, {"--yes"}} {
			t.Run(name+" "+answer[0], func(t *testing.T) {
				setInteractive(t, false)
				r := newReleaseRig(t)
				tc.set(t, r)
				run, err := r.do(output.ModeJSON, answer...)
				if err == nil || kindOf(classified(err)) != tc.kind || exitCodeOf(err) != 1 {
					t.Fatalf("release %q = %v; want kind %s, exit 1", answer, err, tc.kind)
				}
				if answer[0] != "--yes" && strings.Contains(err.Error(), "planted-value") {
					t.Error("the refusal quotes the record")
				}
				if got := r.steps(0); len(got) != 0 {
					t.Errorf("release refused after %q", got)
				}
				m3b13bNothingOut(t, "a refused release", run)
			})
		}
	}
}

// TestReleasePlanSaysThisMachinesKeeper: the keeper on this machine is in the
// plan as what release does with it, and left out of the other devices only
// where it is wiped.
func TestReleasePlanSaysThisMachinesKeeper(t *testing.T) {
	for name, tc := range map[string]struct {
		set       func(m *config.InstanceMetadata)
		here      string
		elsewhere []plan.KeeperDevice
	}{
		"wiped": {func(*config.InstanceMetadata) {}, plan.KeeperWipe, []plan.KeeperDevice{{Device: "phone", Revoked: true}}},
		"kept, with a keyring and no bucket": {func(m *config.InstanceMetadata) { m.Storage = nil }, plan.KeeperKeep,
			[]plan.KeeperDevice{{Device: "study-desktop"}, {Device: "phone", Revoked: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			env, out, dir, _ := keeperRelease(t)
			env.Printer.Mode = output.ModeJSON
			if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
				m.Keepers = append(m.Keepers, config.Keeper{Device: "phone", Revoked: true})
				tc.set(m)
				return nil
			}); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
			grantReaderOn(t, dir, "prod", resourceBucket)
			out.Reset()
			if err := withFlags(t, &releaseCommand{}, "--plan").Run(t.Context(), env, []string{"prod"}); err != nil {
				t.Fatalf("release --plan: %s", printable(err.Error()))
			}
			b := decodedBound(t, printedDocument(t, out.Bytes()))
			wipes := false
			for _, f := range b.Facts {
				switch f := f.(type) {
				case plan.KeepersFact:
					if f.Here != tc.here || !slices.Equal(f.Elsewhere, tc.elsewhere) {
						t.Errorf("the plan's keepers are %+v; want %s here and %+v elsewhere", f, tc.here, tc.elsewhere)
					}
				case plan.EraseFact:
					wipes = slices.Contains(f.Items, plan.EraseKeeperBundle)
				}
			}
			if wipes != (tc.here == plan.KeeperWipe) {
				t.Errorf("the plan erases the keeper's bundle: %t, and its keeper is %s", wipes, tc.here)
			}
		})
	}
}
