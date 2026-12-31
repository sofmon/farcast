package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// The tests of release --confirm, and of the two checks every release makes
// since the install wizard's W7: the status write, and the count just before
// the bucket's delete. Each says what was deleted, in order: a delete cannot
// be taken back.

// releaseRig is newM3b13bRig's atlas, both roles on the certificate route,
// with a bucket its reader may read. Every call to the bucket is journaled
// beside the cluster's and the registry's deletes, as "<identity> <call>".
type releaseRig struct {
	*m3b13bRig
	store  *releaseBucket
	tokens *m3b11TokenJournal
	// onWriter, when set, is called each time a storage session is opened as
	// the writer, before it is answered.
	onWriter func()
	// onQuestion, when set, is called as do's answer is first read, the
	// question shown.
	onQuestion func()
	// onPlanck, when set, is called as planck is opened: after the plan's
	// comparison and the writer's count, before the status write.
	onPlanck func()
}

// releaseBucket is the fake bucket, its reads journaled under who made them.
type releaseBucket struct {
	*fakeStorage
	rig *releaseRig
	// refuse is a call refused to one identity, as the journal words it.
	refuse map[string]error
	// atDelete, when set, is called as the bucket's delete comes in, and its
	// answer, if it is one, is the cloud's.
	atDelete func() error
}

func (b *releaseBucket) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	if b.atDelete != nil {
		if err := b.atDelete(); err != nil {
			return err
		}
	}
	return b.fakeStorage.DeleteBucket(ctx, ref)
}

func (b *releaseBucket) note(call string) error {
	who := "reader"
	if ids := b.rig.tokens.Identities(); len(ids) > 0 && ids[len(ids)-1] == kube.Writer {
		who = "writer"
	}
	b.rig.journal.record(who + " " + call)
	return b.refuse[who+" "+call]
}

func (b *releaseBucket) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	if err := b.note("opens"); err != nil {
		return err
	}
	return b.fakeStorage.Validate(ctx, ref)
}

func (b *releaseBucket) List(ctx context.Context, bucket, prefix string) ([]datasphere.ObjectInfo, error) {
	if err := b.note("counts"); err != nil {
		return nil, err
	}
	return b.fakeStorage.List(ctx, bucket, prefix)
}

// newReleaseRig is a releaseRig whose bucket holds objects of the sizes
// given.
func newReleaseRig(t *testing.T, sizes ...int) *releaseRig {
	t.Helper()
	r := &releaseRig{m3b13bRig: newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)}
	fs := giveStorage(t, r.dir, "atlas", sizes...)
	fs.journal = r.journal
	r.store = &releaseBucket{fakeStorage: fs, rig: r, refuse: map[string]error{}}
	provider := fmt.Sprintf("release-bucket-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(datasphere.Config) (datasphere.Provider, error) { return r.store, nil })
	r.edit(func(m *config.InstanceMetadata) {
		m.Storage.Provider = provider
		recordGrantedResources(m)
	})
	r.tokens = m3b11TokensFor(t, nil, func(res m3b11Resolution) {
		if res.Tokens.id == kube.Writer && r.onWriter != nil {
			r.onWriter()
		}
	})
	return r
}

// put stores one object of size bytes in the bucket, as another device would.
func (r *releaseRig) put(size int) {
	if err := r.store.Put(r.t.Context(), "", datasphere.Object{Name: "late", Data: make([]byte, size)}); err != nil {
		r.t.Error("the object could not be stored")
	}
}

// command is release with flags parsed, its provider the rig's.
func (r *releaseRig) command(flags ...string) *releaseCommand {
	r.t.Helper()
	open := r.opener()
	return withFlags(r.t, &releaseCommand{openProvider: func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		if r.onPlanck != nil {
			r.onPlanck()
		}
		return open(meta, src)
	}}, flags...)
}

// do runs release of atlas with flags, its question, if it asks one, answered
// with the name.
func (r *releaseRig) do(mode output.Mode, flags ...string) (*m3b13bRun, error) {
	r.t.Helper()
	run := r.run(mode, "atlas\n")
	if shown := run.answers.at; r.onQuestion != nil {
		run.answers.at = func() {
			shown()
			r.onQuestion()
		}
	}
	return run, r.command(flags...).Run(r.t.Context(), run.env, []string{"atlas"})
}

// plan is release --plan with flags: its document and its plan. It said
// nothing on stderr and shows nothing of the teardown but its SHA-256.
func (r *releaseRig) plan(flags ...string) (plan.Document, plan.Bound) {
	r.t.Helper()
	meta := r.record()
	run, err := r.do(output.ModeJSON, append(slices.Clone(flags), "--plan")...)
	if err != nil {
		r.t.Fatalf("release --plan: %s", printable(err.Error()))
	}
	if n := run.errb.Len(); n != 0 {
		r.t.Errorf("release --plan wrote %d bytes on stderr", n)
	}
	m3b13bNoBlock(r.t, "the plan", run.out.String(), meta, m3b13bWant(r.t, meta))
	doc := printedDocument(r.t, []byte(run.out.String()))
	return doc, decodedBound(r.t, doc)
}

// steps is what the journal holds since from.
func (r *releaseRig) steps(from int) []string { return m3b10bSteps(r.journal)[from:] }

// here is how far the journal is.
func (r *releaseRig) here() int { return len(m3b10bSteps(r.journal)) }

// releaseDeletes are the journal's words for what cannot be undone.
var releaseDeletes = []string{"cluster", "registry", "bucket", "erase"}

// deleted is every delete the journal holds since from, in order.
func (r *releaseRig) deleted(from int) []string {
	return slices.DeleteFunc(r.steps(from), func(s string) bool { return !slices.Contains(releaseDeletes, s) })
}

// refused fails the test unless err is the refusal with the kind and words
// given, nothing was deleted since from, the block is on no stream, and
// atlas's record is as before.
func (r *releaseRig) refused(run *m3b13bRun, err error, from int, before *config.InstanceMetadata, kind, words string) {
	r.t.Helper()
	switch {
	case err == nil:
		r.t.Fatal("release went through")
	case kindOf(classified(err)) != kind:
		r.t.Errorf("release refused with kind %s, %q; want %s", kindOf(classified(err)), printable(err.Error()), kind)
	case !strings.Contains(err.Error(), words):
		r.t.Errorf("release refused in other words:\n got %q\nwant %q in it", printable(err.Error()), words)
	}
	if got := r.deleted(from); len(got) != 0 {
		r.t.Errorf("a refused release deleted %q", got)
	}
	m3b13bNothingOut(r.t, "a refused release", run)
	m3b13bNoBlock(r.t, "stderr", run.errb.String(), before, m3b13bWant(r.t, before))
	if after := r.record(); after.Status != before.Status || after.CloudDeleted != before.CloudDeleted {
		r.t.Errorf("a refused release left the record at %s, cloud_deleted %t; it was at %s, %t", after.Status, after.CloudDeleted, before.Status, before.CloudDeleted)
	}
}

// TestReleaseConfirmDoesWhatItsPlanSays: --confirm of a plan's digest asks
// nothing, opens and counts the bucket as the writer before planck is opened,
// and then deletes in today's order: the cluster, the registry, the bucket
// (counted once more where --delete-data was not given), this machine's keys.
// The block is on no stream until every cloud delete has returned, and is
// then in the result.
func TestReleaseConfirmDoesWhatItsPlanSays(t *testing.T) {
	for _, m := range m3b13bModes {
		for _, tc := range []struct {
			name  string
			sizes []int
			flags []string
			steps []string
		}{
			{"an empty bucket", nil, nil, []string{"reader opens", "reader counts", "writer opens", "writer counts", "planck", "cluster", "registry", "writer counts", "bucket", "erase"}},
			{"data and --delete-data", []int{10, 20}, []string{"--delete-data"},
				[]string{"reader opens", "reader counts", "writer opens", "writer counts", "planck", "cluster", "registry", "bucket", "erase"}},
		} {
			t.Run(m.name+" "+tc.name, func(t *testing.T) {
				setInteractive(t, true) // a terminal that would answer is never asked
				r := newReleaseRig(t, tc.sizes...)
				meta := r.record()
				want := m3b13bWant(t, meta)
				doc, b := r.plan(tc.flags...)
				var run *m3b13bRun
				quiet := func(when string) {
					m3b13bNoBlock(t, "stdout "+when, run.out.String(), meta, want)
					m3b13bNoBlock(t, "stderr "+when, run.errb.String(), meta, want)
				}
				r.deleting = func() { quiet("at the cluster's delete") }
				from := r.here()
				run = r.run(m.mode, "atlas\n")
				if err := r.command(append(slices.Clone(tc.flags), "--confirm", doc.Digest)...).Run(t.Context(), run.env, []string{"atlas"}); err != nil {
					t.Fatalf("release --confirm: %s", printable(err.Error()))
				}
				if run.asked {
					t.Error("release --confirm asked a question")
				}
				if got := r.steps(from); !slices.Equal(got, tc.steps) {
					t.Errorf("release --confirm made\n %q\nwant\n %q", got, tc.steps)
				}
				m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
				m3b13bNoBlock(t, "stderr", run.errb.String(), meta, want)
				for _, n := range noticesOf(b) {
					if !strings.Contains(run.errb.String(), n) {
						t.Errorf("release --confirm did not say the plan's notice %q", n)
					}
				}
				if exists, _ := r.dir.InstanceExists("atlas"); exists {
					t.Error("the instance's directory is still there")
				}
			})
		}
	}
}

// TestReleaseConfirmRefusesAnotherPlan: whatever the plan bound changed since
// it was read, --confirm refuses with plan_changed and opens nothing as the
// writer: a registry, a bucket's first object, a keeper, a changed status, an
// earlier release's mark, and --delete-data given on one line alone.
func TestReleaseConfirmRefusesAnotherPlan(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plan    []string
		confirm []string
		change  func(r *releaseRig)
	}{
		{name: "another registry", change: func(r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) {
				m.Registry.Prefix, m.Registry.Repository = m.Registry.Prefix+"-2", m.Registry.Repository+"-2"
			})
		}},
		{name: "a first object", change: func(r *releaseRig) { r.put(5) }},
		{name: "a keeper on another device", change: func(r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "laptop"}} })
		}},
		{name: "a release begun since", change: func(r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}},
		{name: "a release that deleted the cloud's part since", change: func(r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true })
		}},
		{name: "--delete-data added", confirm: []string{"--delete-data"}, change: func(*releaseRig) {}},
		{name: "--delete-data dropped", plan: []string{"--delete-data"}, change: func(*releaseRig) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInteractive(t, true)
			r := newReleaseRig(t)
			doc, _ := r.plan(tc.plan...)
			tc.change(r)
			before, from := r.record(), r.here()
			run, err := r.do(output.ModeHuman, append(slices.Clone(tc.confirm), "--confirm", doc.Digest)...)
			r.refused(run, err, from, before, kindPlanChanged, "")
			if slices.Contains(r.tokens.Identities(), kube.Writer) || slices.Contains(r.steps(from), "planck") {
				t.Error("the writer was opened for a plan that was not the one confirmed")
			}
			if len(m3b13bLogOps(r.log, "OpenForWrite")) != 0 {
				t.Error("the writer's keys were opened for a plan that was not the one confirmed")
			}
		})
	}
}

// TestReleaseConfirmChecksItsRecordOnceMore: a record that changes after the
// comparison, while the writer counts the bucket and planck is opened, stops
// --confirm before the status write, though a save would have merged the
// change without a word. Nothing is deleted.
func TestReleaseConfirmChecksItsRecordOnceMore(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(m *config.InstanceMetadata)
		kind   string
	}{
		"a keeper":           {func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "laptop"}} }, kindPlanChanged},
		"another bucket":     {func(m *config.InstanceMetadata) { m.Storage.Bucket = "farcast-atlas-0badf00d" }, kindPlanChanged},
		"no bucket":          {func(m *config.InstanceMetadata) { m.Storage = nil }, kindPlanChanged},
		"the cloud's delete": {func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true }, kindPlanChanged},
	} {
		t.Run(name, func(t *testing.T) {
			setInteractive(t, false)
			r := newReleaseRig(t)
			doc, _ := r.plan()
			r.onPlanck = func() { r.edit(tc.change) }
			from := r.here()
			run, err := r.do(output.ModeHuman, "--confirm", doc.Digest)
			r.refused(run, err, from, r.record(), tc.kind, `release of "atlas" stopped before this run deleted anything: the instance's record, `+
				`or this machine's files for it, changed after the plan was compared`)
			if got := r.steps(from); got[len(got)-1] != "planck" {
				t.Errorf("release --confirm made %q; want it stopped after planck's open", got)
			}
		})
	}
	t.Run("the record gone", func(t *testing.T) {
		setInteractive(t, false)
		r := newReleaseRig(t)
		doc, _ := r.plan()
		r.onPlanck = func() {
			if err := os.Remove(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml")); err != nil {
				t.Error("the record could not be removed")
			}
		}
		from := r.here()
		run, err := r.do(output.ModeHuman, "--confirm", doc.Digest)
		if err == nil || kindOf(classified(err)) != kindNotFound {
			t.Errorf("release --confirm of a record gone = %v; want kind not_found", err)
		}
		if got := r.deleted(from); len(got) != 0 {
			t.Errorf("release --confirm of a record gone deleted %q", got)
		}
		m3b13bNothingOut(t, "release --confirm of a record gone", run)
	})
}

// TestReleaseAtATerminalChecksItsRecordOnceMore: the count of a large bucket
// takes time after the answer, and a registry, a bucket or a keeper recorded
// meanwhile is one the question did not name. Another limit stops nothing.
func TestReleaseAtATerminalChecksItsRecordOnceMore(t *testing.T) {
	for name, row := range map[string]struct {
		edit func(m *config.InstanceMetadata)
		goes bool
	}{
		"a registry": {func(m *config.InstanceMetadata) {
			m.Registry = &config.Registry{Prefix: "elsewhere.example/p/another", Repository: "another"}
		}, false},
		"a bucket":    {func(m *config.InstanceMetadata) { m.Storage.Bucket = "farcast-atlas-0ther0ne" }, false},
		"a keeper":    {func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "north-window"}} }, false},
		"other limit": {func(m *config.InstanceMetadata) { m.CostLimit.Amount = 75 }, true},
	} {
		t.Run(name, func(t *testing.T) {
			setInteractive(t, true)
			r := newReleaseRig(t)
			r.onPlanck = func() { r.edit(row.edit) }
			from := r.here()
			run, err := r.do(output.ModeHuman)
			if row.goes {
				if got := r.deleted(from); err != nil || !slices.Equal(got, releaseDeletes) {
					t.Errorf("release = %v, and deleted %q", err, got)
				}
				return
			}
			r.refused(run, err, from, r.record(), kindPlanChanged, fmt.Sprintf(msgReleaseMovedWhileAsked, "atlas"))
		})
	}
}

// TestReleaseDeletesNothingWhenItsRecordCannotBeMarked: the
// save of the record at deleting comes before the first delete, and a release
// that cannot make it deletes nothing, in every mode. A conflict is
// plan_changed under --confirm, whose plan it breaks, and an instance's
// changed record otherwise.
func TestReleaseDeletesNothingWhenItsRecordCannotBeMarked(t *testing.T) {
	const kept = `; cluster "farcast-atlas" was not deleted and may still be running and billing; the instance is kept`
	answers := func(r *releaseRig, how string) []string {
		switch how {
		case "--yes":
			return []string{"--yes"}
		case "--confirm":
			doc, _ := r.plan()
			return []string{"--confirm", doc.Digest}
		}
		return nil
	}
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		t.Run(how+", a directory that cannot be written", func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, how == "a terminal")
			r := newReleaseRig(t)
			flags := answers(r, how)
			r.onPlanck = func() { m3b13bChmod(t, r.dir.InstancePath("atlas"), 0o500) }
			before, from := r.record(), r.here()
			run, err := r.do(output.ModeHuman, flags...)
			r.refused(run, err, from, before, kindInternal, `release of "atlas" stopped before anything was deleted `+
				`(its record could not be marked as being released: permission denied)`+kept)
		})
	}
	for _, how := range []string{"a terminal", "--yes"} {
		t.Run(how+", a conflict", func(t *testing.T) {
			setInteractive(t, how == "a terminal")
			r := newReleaseRig(t)
			r.onPlanck = func() { r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceProvisioning }) }
			from := r.here()
			run, err := r.do(output.ModeHuman, answers(r, how)...)
			r.refused(run, err, from, r.record(), kindInternal, `release of "atlas" stopped before anything was deleted `+
				`(its record changed on this machine while release ran)`+kept)
		})
	}
	t.Run("--confirm, a conflict between the check and the save", func(t *testing.T) {
		r := newReleaseRig(t)
		meta := r.record()
		step := releaseStep{unchanged: func() error {
			r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceProvisioning })
			return nil
		}}
		run, from := r.run(output.ModeHuman, ""), r.here()
		err := r.command().destroy(t.Context(), run.env, consentConfirm, "atlas", meta, step)
		r.refused(run, err, from, r.record(), kindPlanChanged, "changed after the plan was compared")
	})
}

// TestReleaseConfirmCountsBeforeItDeletes: where the plan could not say what
// the bucket holds, and where it said nothing is there, the writer opens and
// counts it before anything is deleted: data without --delete-data stops the
// release with the plan's own block's kind, and so does a bucket the writer
// cannot open or count. An empty bucket, and one --delete-data covers, go on.
func TestReleaseConfirmCountsBeforeItDeletes(t *testing.T) {
	unread := func(r *releaseRig) { r.edit(func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }) }
	failing := func(r *releaseRig) { r.store.refuse["reader counts"] = errors.New("the reader's read failed") }
	none := func(*releaseRig) {}
	for _, tc := range []struct {
		name  string
		sizes []int
		flags []string
		set   func(r *releaseRig)
		// late, when set, is what happens as the writer opens the bucket.
		late  func(r *releaseRig)
		state plan.StoredDataFact
		kind  string // "" where the release goes through
		words string
	}{
		{name: "not granted, and data", sizes: []int{10, 20}, set: unread, state: plan.StoredDataFact{State: plan.StoredNotCounted, Reason: plan.UncountedNotGranted},
			kind: kindBucketHoldsData, words: `"atlas" still holds 2 object(s) (30 B) in storage bucket farcast-atlas-0badc0de.`},
		{name: "the reader failed, and data", sizes: []int{10}, set: failing, state: plan.StoredDataFact{State: plan.StoredNotCounted, Reason: plan.UncountedReaderFailed},
			kind: kindBucketHoldsData, words: `"atlas" still holds 1 object(s) (10 B)`},
		{name: "not granted, data and --delete-data", sizes: []int{10}, flags: []string{"--delete-data"}, set: unread,
			state: plan.StoredDataFact{State: plan.StoredNotCounted, Reason: plan.UncountedNotGranted}},
		{name: "not granted, and nothing there", set: unread, state: plan.StoredDataFact{State: plan.StoredNotCounted, Reason: plan.UncountedNotGranted}},
		{name: "counted empty, and an object before the writer counts", set: none, late: func(r *releaseRig) { r.put(7) },
			state: plan.StoredDataFact{State: plan.StoredEmpty}, kind: kindBucketHoldsData, words: `"atlas" still holds 1 object(s) (7 B)`},
		{name: "counted empty, an object before the writer counts, --delete-data", flags: []string{"--delete-data"}, set: none, late: func(r *releaseRig) { r.put(7) },
			state: plan.StoredDataFact{State: plan.StoredEmpty}, kind: kindPlanChanged, words: `farcast-atlas-0badc0de is no longer as the plan says, empty or gone`},
		{name: "the writer cannot open the bucket", set: func(r *releaseRig) { r.store.refuse["writer opens"] = errors.New("the bucket is refused") },
			state: plan.StoredDataFact{State: plan.StoredEmpty}, kind: kindInternal, words: `release of "atlas" stopped before anything was deleted (inspect the storage for "atlas": `},
		{name: "the writer cannot count the bucket, --delete-data", sizes: []int{10}, flags: []string{"--delete-data"},
			set:   func(r *releaseRig) { r.store.refuse["writer counts"] = errors.New("the count is refused") },
			state: plan.StoredDataFact{State: plan.StoredHoldsData}, kind: kindInternal, words: `release of "atlas" stopped before anything was deleted (count the stored objects for "atlas": `},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setInteractive(t, true)
			r := newReleaseRig(t, tc.sizes...)
			tc.set(r)
			doc, b := r.plan(tc.flags...)
			tc.state.Type, tc.state.Bucket = plan.TypeStoredData, "farcast-atlas-0badc0de"
			if len(b.Blocked) != 0 || !slices.Contains(b.Facts, plan.Fact(tc.state)) {
				t.Fatalf("the plan is blocked (%d) or does not say %+v", len(b.Blocked), tc.state)
			}
			if tc.late != nil {
				r.onWriter = func() { tc.late(r) }
			}
			before, from := r.record(), r.here()
			run, err := r.do(output.ModeHuman, append(slices.Clone(tc.flags), "--confirm", doc.Digest)...)
			if tc.kind == "" {
				if err != nil {
					t.Fatalf("release --confirm: %s", printable(err.Error()))
				}
				if got := r.deleted(from); !slices.Equal(got, releaseDeletes) {
					t.Errorf("release --confirm deleted %q; want %q", got, releaseDeletes)
				}
				return
			}
			r.refused(run, err, from, before, tc.kind, tc.words)
			if exitCodeOf(err) != 1 {
				t.Errorf("release --confirm exits %d; want 1, not a usage error", exitCodeOf(err))
			}
			if tc.kind != kindPlanChanged && slices.Contains(r.steps(from), "planck") {
				t.Error("planck was opened for a release that stopped at its bucket")
			}
		})
	}
}

// TestReleaseCountsOnceMoreBeforeTheBucketsDelete: the cluster's
// delete takes minutes, and another device can write meanwhile. In every mode
// a release without --delete-data counts the bucket as the writer just before
// its delete, and an object found there, or a count that failed, keeps the
// bucket, the record, unmarked, and this machine's keys. A rerun with
// --delete-data finishes it. One with --delete-data counts it again too where
// the question or the plan said that nothing is stored.
func TestReleaseCountsOnceMoreBeforeTheBucketsDelete(t *testing.T) {
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for name, tc := range map[string]struct {
			appear func(r *releaseRig)
			kind   string
			words  string
		}{
			"an object appeared": {func(r *releaseRig) { r.put(2048) }, kindBucketHoldsData,
				`release of "atlas" deleted its cluster and its image registry, and stopped before its storage bucket: farcast-atlas-0badc0de held nothing ` +
					`when release first looked, and now holds 1 object(s) (` + humanBytes(2048) + `). The bucket and the instance's record are kept.` + "\n" +
					`Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.` + "\n" +
					`Copy it out first with 'farcast storage cp -r atlas: <dir>', and then run 'farcast release atlas --delete-data' to destroy it with the instance.`},
			"the count failed": {func(r *releaseRig) { r.store.refuse["writer counts"] = errors.New("the count is refused") }, kindInternal,
				`release of "atlas" deleted its cluster and its image registry, and stopped before its storage bucket, which could not be counted once more ` +
					`before its delete (the count is refused). The bucket and the instance's record are kept: run 'farcast release atlas' again`},
		} {
			t.Run(how+", "+name, func(t *testing.T) {
				setInteractive(t, how == "a terminal")
				r := newReleaseRig(t)
				meta := r.record()
				want := m3b13bWant(t, meta)
				var flags []string
				switch how {
				case "--yes":
					flags = []string{"--yes"}
				case "--confirm":
					doc, _ := r.plan()
					flags = []string{"--confirm", doc.Digest}
				}
				r.deleting = func() { tc.appear(r) }
				from := r.here()
				run, err := r.do(output.ModeHuman, flags...)
				if err == nil {
					t.Fatal("release deleted a bucket that was not empty")
				}
				if err.Error() != tc.words || kindOf(classified(err)) != tc.kind || exitCodeOf(err) != 1 {
					t.Errorf("release stopped with kind %s, exit %d, in the words\n %q\nwant kind %s, exit 1,\n %q",
						kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), tc.kind, printable(tc.words))
				}
				if got := r.deleted(from); !slices.Equal(got, []string{"cluster", "registry"}) || r.store.deletes != 0 {
					t.Errorf("release deleted %q, the bucket %d times; want the cluster and the registry alone", got, r.store.deletes)
				}
				m3b13bNothingOut(t, "a release that kept its bucket", run)
				m3b13bNoBlock(t, "stderr", run.errb.String(), meta, want)
				if after := r.record(); after.Status != config.InstanceDeleting || after.CloudDeleted || after.Storage == nil {
					t.Errorf("the record is at %s, cloud_deleted %t; want it at deleting, unmarked, with its bucket", after.Status, after.CloudDeleted)
				}
				r.deleting = nil
				delete(r.store.refuse, "writer counts")
				again, err := r.do(output.ModeHuman, "--yes", "--delete-data")
				if err != nil {
					t.Fatalf("the rerun: %s", printable(err.Error()))
				}
				if r.store.deletes != 1 {
					t.Errorf("the rerun deleted the bucket %d times", r.store.deletes)
				}
				m3b13bPrinted(t, "the rerun's result", output.ModeHuman, again.out.String(), want)
			})
		}
	}
	for _, row := range []struct {
		how   string
		sizes []int
		kept  bool
	}{
		{"--yes", nil, false}, {"--yes", []int{10}, false}, {"a terminal", []int{10}, false}, {"--confirm", []int{10}, false},
		{"a terminal", nil, true}, {"--confirm", nil, true},
	} {
		t.Run(fmt.Sprintf("--delete-data, %s, %d objects told of", row.how, len(row.sizes)), func(t *testing.T) {
			setInteractive(t, row.how == "a terminal")
			r := newReleaseRig(t, row.sizes...)
			flags := r.answers(row.how, "--delete-data")
			r.deleting = func() { r.put(5) }
			from := r.here()
			_, err := r.do(output.ModeHuman, flags...)
			counts := len(slices.DeleteFunc(r.steps(from), func(s string) bool { return s != "writer counts" }))
			if !row.kept {
				if err != nil || counts != 1 || !slices.Equal(r.deleted(from), releaseDeletes) {
					t.Errorf("release = %v after %d of the writer's counts, and deleted %q; want one count and every delete", err, counts, r.deleted(from))
				}
				return
			}
			if err == nil || kindOf(classified(err)) != kindBucketHoldsData || !strings.Contains(err.Error(), "held nothing when release first looked, and now holds 1 object(s) (5 B)") {
				t.Errorf("release = %v; want it stopped before the bucket", err)
			}
			if got := r.deleted(from); counts != 2 || !slices.Equal(got, []string{"cluster", "registry"}) {
				t.Errorf("release deleted %q after %d of the writer's counts; want the bucket kept after the second", got, counts)
			}
		})
	}
}

// answers is flags with what answers a release in the way how names: nothing
// for a terminal, whose question do answers, "--yes", or "--confirm" with the
// digest of the plan made now.
func (r *releaseRig) answers(how string, flags ...string) []string {
	r.t.Helper()
	switch how {
	case "--yes":
		return append(flags, "--yes")
	case "--confirm":
		doc, _ := r.plan(flags...)
		return append(flags, "--confirm", doc.Digest)
	}
	return flags
}

// TestReleaseCountsAfterEveryAnswer: whichever way a release is answered, and
// whatever the human was told of the bucket, the writer looks into it after the
// answer and before anything is deleted. What it then finds stops the release
// with nothing deleted where it holds data and --delete-data was not given, and
// where the human was told of none of it, with --delete-data too. The result
// has the writer's count and not the reader's. Under --yes nobody is told
// anything.
func TestReleaseCountsAfterEveryAnswer(t *testing.T) {
	const (
		empty, data, gone, uncounted = "empty", "holds data", "gone", "not counted"
		goes, holds, moved           = "goes on", "holds data", "moved"
	)
	// be makes the bucket what the state says, for the reader and the writer.
	be := func(r *releaseRig, state string) {
		r.store.refuse = map[string]error{}
		clear(r.store.objects)
		switch state {
		case gone:
			r.store.refuse["reader opens"], r.store.refuse["writer opens"] = datasphere.ErrBucketNotFound, datasphere.ErrBucketNotFound
		case data:
			r.put(7)
		}
	}
	for _, row := range []struct{ told, found, plain, deleteData string }{
		{empty, empty, goes, goes},
		{empty, data, holds, moved},
		{empty, gone, goes, goes},
		{gone, empty, moved, moved},
		{gone, data, holds, moved},
		{gone, gone, goes, goes},
		{uncounted, empty, goes, goes},
		{uncounted, data, holds, goes},
		{uncounted, gone, goes, goes},
		{data, empty, "", goes}, // refused before the question, and blocked
		{data, data, "", goes},
		{data, gone, "", goes},
	} {
		for _, how := range []string{"a terminal", "--yes", "--confirm"} {
			for flag, want := range map[string]string{"": row.plain, "--delete-data": row.deleteData} {
				if want == "" || how == "--yes" && row.told != uncounted {
					continue
				}
				t.Run(fmt.Sprintf("%s %s, told %s, then %s", how, flag, row.told, row.found), func(t *testing.T) {
					setInteractive(t, how == "a terminal")
					r := newReleaseRig(t)
					if row.told == uncounted {
						r.edit(func(m *config.InstanceMetadata) { m.Reader.Bucket = "" })
					}
					be(r, row.told)
					if row.told == data {
						r.store.objects["another"] = datasphere.Object{Name: "another", Data: make([]byte, 9)}
					}
					var flags []string
					if flag != "" {
						flags = []string{flag}
					}
					flags = r.answers(how, flags...)
					later := func() { be(r, row.found) }
					switch how {
					case "a terminal":
						r.onQuestion = later
					case "--confirm": // after its plan is made again, and compared
						r.onWriter = sync.OnceFunc(later)
					default:
						later()
					}
					before, from := r.record(), r.here()
					run, err := r.do(output.ModeJSON, flags...)

					steps := r.steps(from)
					looked := slices.Index(steps, "writer opens")
					first := slices.IndexFunc(steps, func(s string) bool { return s == "planck" || slices.Contains(releaseDeletes, s) })
					if looked < 0 || first >= 0 && first < looked || row.found != gone && (looked+1 >= len(steps) || steps[looked+1] != "writer counts") {
						t.Errorf("release made %q; want the writer's look and count before planck and every delete", steps)
					}
					if n := strings.Count(run.errb.String(), "no longer exists; nothing to delete."); row.found == gone && n != 1 {
						t.Errorf("stderr says %d times that the bucket is gone; want it said once", n)
					}
					switch want {
					case holds:
						kind := kindInternal
						if how == "--confirm" {
							kind = kindBucketHoldsData
						}
						r.refused(run, err, from, before, kind, `"atlas" still holds 1 object(s) (7 B) in storage bucket farcast-atlas-0badc0de.`)
					case moved:
						words := fmt.Sprintf(msgReleaseMovedWhileAsked, "atlas")
						if how == "--confirm" {
							words = fmt.Sprintf(msgReleaseBucketChanged, "atlas", "farcast-atlas-0badc0de")
						}
						r.refused(run, err, from, before, kindPlanChanged, words)
					default:
						wantDeletes, wantBucket, wantObjects := releaseDeletes, "farcast-atlas-0badc0de", int64(0)
						if row.found == gone {
							wantDeletes, wantBucket = []string{"cluster", "registry", "erase"}, ""
						}
						if row.found == data {
							wantObjects = 1
						}
						if err != nil {
							t.Fatalf("release: %s", printable(err.Error()))
						}
						if got := r.deleted(from); !slices.Equal(got, wantDeletes) {
							t.Errorf("release deleted %q; want %q", got, wantDeletes)
						}
						var res releaseResult
						if err := json.Unmarshal([]byte(run.out.String()), &res); err != nil || res.Bucket != wantBucket || res.DeletedData != wantObjects {
							t.Errorf("the result names the bucket %q and %d objects, %v; want %q and the writer's %d", res.Bucket, res.DeletedData, err, wantBucket, wantObjects)
						}
					}
				})
			}
		}
	}
}

// TestReleaseLooksOnceMoreForABucketThatWasGone: a bucket that was not there
// before the cluster's delete, and is there after it, as a 'storage cp' under
// way makes it, is found, in every mode. One that holds an object is kept,
// with the record and this machine's keys, under --delete-data too, since
// what was asked or planned said that nothing was there; an empty one is
// deleted, and one still not there is no error.
func TestReleaseLooksOnceMoreForABucketThatWasGone(t *testing.T) {
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for _, deleteData := range []bool{false, true} {
			for _, then := range []string{"holds an object", "is empty", "is not there"} {
				t.Run(fmt.Sprintf("%s, --delete-data=%t, %s", how, deleteData, then), func(t *testing.T) {
					setInteractive(t, how == "a terminal")
					r := newReleaseRig(t)
					for _, who := range []string{"reader", "writer"} {
						r.store.refuse[who+" opens"] = datasphere.ErrBucketNotFound
					}
					var flags []string
					if deleteData {
						flags = []string{"--delete-data"}
					}
					switch how {
					case "--yes":
						flags = append(flags, "--yes")
					case "--confirm":
						doc, _ := r.plan(flags...)
						flags = append(flags, "--confirm", doc.Digest)
					}
					r.deleting = func() {
						if then != "is not there" {
							r.store.refuse = map[string]error{}
						}
						if then == "holds an object" {
							r.put(7)
						}
					}
					from := r.here()
					_, err := r.do(output.ModeHuman, flags...)
					want := map[string][]string{"holds an object": {"cluster", "registry"}, "is empty": releaseDeletes, "is not there": {"cluster", "registry", "erase"}}[then]
					if got := r.deleted(from); !slices.Equal(got, want) {
						t.Errorf("release deleted %q; want %q", got, want)
					}
					if then != "holds an object" {
						if err != nil {
							t.Errorf("release: %s", printable(err.Error()))
						}
						return
					}
					if err == nil || kindOf(classified(err)) != kindBucketHoldsData || !strings.Contains(err.Error(), "held nothing when release first looked, and now holds 1 object(s) (7 B)") {
						t.Errorf("release = %v; want it stopped before the bucket", err)
					}
					if after := r.record(); after.Status != config.InstanceDeleting || after.CloudDeleted || after.Storage == nil {
						t.Errorf("the record is at %s, cloud_deleted %t; want it at deleting, unmarked, with its bucket", after.Status, after.CloudDeleted)
					}
				})
			}
		}
	}
}

// TestReleaseSaysWhatIsKeptWhereTheWriterMayNotLook: where the writer cannot
// open the bucket, or cannot count it, no answer takes a release past it. Each
// refusal says that nothing was deleted and that the cluster may be running and
// bill, and on a record that an earlier release began, that the cluster may be
// gone already.
func TestReleaseSaysWhatIsKeptWhereTheWriterMayNotLook(t *testing.T) {
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for step, inner := range map[string]string{
			"writer opens":  `inspect the storage for "atlas": the recorded storage bucket for "atlas" did not validate: the bucket is refused; re-run once it can be reached, or the bucket may be left behind`,
			"writer counts": `count the stored objects for "atlas": the bucket is refused; re-run once it can be reached`,
		} {
			for _, began := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s, begun before %t", how, step, began), func(t *testing.T) {
					setInteractive(t, how == "a terminal")
					r := newReleaseRig(t)
					want := `release of "atlas" stopped before anything was deleted (` + inner + `); ` +
						`cluster "farcast-atlas" was not deleted and may still be running and billing; the instance is kept`
					if began {
						r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
						want = `release of "atlas" stopped before this run deleted anything (` + inner + `); ` +
							`an earlier release of it began, so cluster "farcast-atlas" may already be deleted or may still be running and billing; the instance is kept`
					}
					flags := r.answers(how, "--delete-data")
					r.store.refuse[step] = errors.New("the bucket is refused")
					before, from := r.record(), r.here()
					run, err := r.do(output.ModeHuman, flags...)
					r.refused(run, err, from, before, kindInternal, want)
				})
			}
		}
	}
}

// TestReleaseRefusedAtItsQuestionSpeaksOfThisRunAlone: an object that came
// while the question of a rerun waited stops that run. The run before it may
// have deleted the cluster, so the words do not say that nothing was deleted.
func TestReleaseRefusedAtItsQuestionSpeaksOfThisRunAlone(t *testing.T) {
	setInteractive(t, true)
	r := newReleaseRig(t)
	r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
	r.onQuestion = func() { r.put(7) }
	before, from := r.record(), r.here()
	run, err := r.do(output.ModeHuman, "--delete-data")
	r.refused(run, err, from, before, kindPlanChanged, `what a release of instance "atlas" deletes changed while the question waited, so this run deleted nothing`)
}

// TestReleaseConfirmRefusesABucketThePlanSaidWasGone: one there when the
// writer looks stops --confirm before anything is deleted, empty or not: the
// plan names no delete of it.
func TestReleaseConfirmRefusesABucketThePlanSaidWasGone(t *testing.T) {
	for _, deleteData := range []bool{false, true} {
		setInteractive(t, false)
		r := newReleaseRig(t)
		r.store.refuse["reader opens"] = datasphere.ErrBucketNotFound
		var flags []string
		if deleteData {
			flags = []string{"--delete-data"}
		}
		doc, _ := r.plan(flags...)
		before, from := r.record(), r.here()
		run, err := r.do(output.ModeHuman, append(flags, "--confirm", doc.Digest)...)
		r.refused(run, err, from, before, kindPlanChanged, "farcast-atlas-0badc0de is no longer as the plan says, empty or gone")
	}
}

// TestReleaseNamesNoDeleteDataItWasNotGiven: a bucket that could not be
// deleted once the cluster is gone is told of with the command as it was given:
// --delete-data would pass over the second count.
func TestReleaseNamesNoDeleteDataItWasNotGiven(t *testing.T) {
	for _, deleteData := range []bool{false, true} {
		setInteractive(t, true)
		r := newReleaseRig(t)
		flags, want := []string(nil), "re-run 'farcast release atlas'"
		if deleteData {
			flags, want = []string{"--delete-data"}, "re-run 'farcast release atlas --delete-data'"
		}
		r.deleting = func() { r.store.deleteErr = errors.New("the bucket is refused") }
		if _, err := r.do(output.ModeHuman, flags...); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("--delete-data=%t: %v; want it to end with %q", deleteData, err, want)
		}
	}
}

// TestReleaseConfirmsABlockedPlanWithItsKind: --plan prints a blocked plan
// and exits 0; --confirm of its digest refuses with its first block's kind
// and words, and opens nothing as the writer.
func TestReleaseConfirmsABlockedPlanWithItsKind(t *testing.T) {
	setInteractive(t, true)
	r := newReleaseRig(t, 10, 20)
	doc, b := r.plan()
	if len(b.Blocked) != 1 || b.Blocked[0].Kind != kindBucketHoldsData || len(b.Facts) != 0 {
		t.Fatalf("the plan has the blocks %+v and %d facts; want bucket_holds_data alone, and no fact", b.Blocked, len(b.Facts))
	}
	before, from := r.record(), r.here()
	run, err := r.do(output.ModeHuman, "--confirm", doc.Digest)
	r.refused(run, err, from, before, kindBucketHoldsData, b.Blocked[0].Message)
	if exitCodeOf(err) != 1 || slices.Contains(r.tokens.Identities(), kube.Writer) {
		t.Errorf("--confirm of a blocked plan exits %d and opened the writer: %t", exitCodeOf(err), slices.Contains(r.tokens.Identities(), kube.Writer))
	}
}

// TestReleaseFinishByPlan: a record an earlier release marked has a plan of
// its own, which reads nothing of the cloud, and its --confirm makes no cloud
// call and opens no writer, as the finish of a retyped name: it erases,
// prints the block and removes the record.
func TestReleaseFinishByPlan(t *testing.T) {
	for _, m := range m3b13bModes {
		t.Run(m.name, func(t *testing.T) {
			setInteractive(t, false)
			r := newReleaseRig(t, 10)
			r.edit(func(meta *config.InstanceMetadata) { meta.Status, meta.CloudDeleted = config.InstanceDeleting, true })
			meta := r.record()
			want := m3b13bWant(t, meta)
			doc, b := r.plan()
			facts := []plan.Fact{
				plan.EraseFact{Type: plan.TypeErase, Items: []string{plan.EraseReaderKeys, plan.EraseWriterKeys, plan.EraseInstanceRecord}},
				plan.TeardownFact{Type: plan.TypeTeardown, SHA256: want.SHA256, ProjectOrigin: projectGiven},
				noticeFact(msgReleasePlanGone),
			}
			if got, wanted := string(mustJSON(t, b.Facts)), string(mustJSON(t, facts)); got != wanted || len(b.Blocked) != 0 {
				t.Errorf("the finish's plan is\n %s\nwant\n %s", got, wanted)
			}
			run, err := r.do(m.mode, "--confirm", doc.Digest)
			if err != nil {
				t.Fatalf("release --confirm: %s", printable(err.Error()))
			}
			if got := r.steps(0); !slices.Equal(got, []string{"erase"}) {
				t.Errorf("a finish made %q over its plan and its confirm; want the erase alone", got)
			}
			if n := len(r.tokens.Resolutions()); n != 0 {
				t.Errorf("a finish resolved %d storage sources", n)
			}
			for _, c := range r.log.Calls() {
				if c.Op == "OpenForWrite" || c.Op == "OpenForRead" {
					t.Errorf("a finish opened a role's keys: %+v", c)
				}
			}
			m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})
	}
}

// TestReleaseTakesOneAnswer: --plan, --confirm and --yes are one answer each,
// refused before the record is read when two are given or the digest is
// malformed, through the router; and the usage line shows both flags.
func TestReleaseTakesOneAnswer(t *testing.T) {
	r := newReleaseRig(t)
	wc := writeCommand{name: "release", args: []string{"atlas"}}
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--plan", "--yes"}, msgConsentExclusive},
		{[]string{"-y", "--confirm", sampleDigest}, msgConsentExclusive},
		{[]string{"--plan", "--confirm", sampleDigest}, msgConsentExclusive},
		{[]string{"--confirm", "", "--yes"}, msgConsentExclusive},
		{[]string{"--confirm="}, msgConsentMalformed},
		{[]string{"--confirm", strings.ToUpper(sampleDigest)}, msgConsentMalformed},
	} {
		stdout, stderr, code := runLine(commandLine(r.dir, wc, tc.flags...))
		if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("release %q: exit %d, stdout %q, stderr %q; want exit 2 and %q", tc.flags, code, stdout, stderr, tc.want)
		}
		reads := observeConfigReads(t)
		if _, err := r.do(output.ModeHuman, tc.flags...); err == nil || err.Error() != tc.want {
			t.Errorf("release %q = %v; want %q", tc.flags, err, tc.want)
		}
		if got := reads(); len(got) != 0 {
			t.Errorf("release %q read %d files before it read its answers", tc.flags, len(got))
		}
	}
	if usage := (&releaseCommand{}).Usage(); !strings.Contains(strings.SplitN(usage, "\n\n", 2)[0], "[--plan | --confirm <digest>]") {
		t.Error("release's usage line does not show --plan and --confirm")
	}
}

// TestTheReleasePlansConfirmLine: the line a human plan ends with, run as a
// shell runs it, computes the same plan and does it.
func TestTheReleasePlansConfirmLine(t *testing.T) {
	setInteractive(t, false)
	r := newReleaseRig(t, 10)
	wc := writeCommand{name: "release", args: []string{"atlas"}, flags: []string{"--delete-data"}}
	stdout, stderr, code := runLine(commandLine(r.dir, wc, "--plan"))
	if code != 0 || stderr != "" {
		t.Fatalf("release --plan: exit %d, %q", code, printable(stderr))
	}
	words := shellWords(t, confirmLineOf(stdout))
	if !slices.Contains(words, "--delete-data") || words[len(words)-2] != "--confirm" || words[len(words)-1] != digestLine(t, stdout) {
		t.Fatalf("the confirm line is %q", words)
	}
	flags := slices.DeleteFunc(slices.Clone(words), func(w string) bool {
		return slices.Contains([]string{"farcast", "--config", string(r.dir), "release", "atlas"}, w)
	})
	if _, err := r.do(output.ModeHuman, flags...); err != nil {
		t.Fatalf("the confirm line: %s", printable(err.Error()))
	}
	if r.store.deletes != 1 {
		t.Error("the confirm line did not delete the bucket")
	}
}

// releaseRefusalNamesThePlan is TestNonInteractiveRefusalsNameThePlan's row
// for release: with no terminal and no answer it is refused, exit 2, in words
// that end with the plan's route, with nothing deleted.
func releaseRefusalNamesThePlan(t *testing.T) {
	setInteractive(t, false)
	r := newReleaseRig(t)
	before := r.record()
	run, err := r.do(output.ModeHuman)
	r.refused(run, err, 0, before, kindInternal, `refusing to destroy "atlas" without confirmation; pass --yes, or --plan and then --confirm <digest>`)
	if exitCodeOf(err) != 2 {
		t.Errorf("release without a terminal exits %d; want 2", exitCodeOf(err))
	}
}
