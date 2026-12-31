package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// The bucket of a first upload that is under way while its instance is
// released. The two hold no common lock, and a save of the record is merged
// onto what the other wrote, so a bucket can come into the record at any
// moment. None may go uncounted: release erases the only keys to what it
// holds.

// noBucketYet takes the bucket out of atlas's record, as before a first
// upload, and gives what puts it there again: as made, or as only a name.
func (r *releaseRig) noBucketYet() (record func(made bool)) {
	r.t.Helper()
	st := *r.record().Storage
	r.edit(func(m *config.InstanceMetadata) { m.Storage, m.Reader.Bucket = nil, "" })
	return func(made bool) {
		now := st
		if !made {
			now.CreatedAt = time.Time{}
		}
		r.edit(func(m *config.InstanceMetadata) { m.Storage = &now })
	}
}

// unmarked fails the test unless atlas's record names a bucket that was made,
// and has nothing left of a release's mark that before did not have.
func (r *releaseRig) unmarked(before *config.InstanceMetadata) {
	r.t.Helper()
	after := r.record()
	if !storage.BucketCreated(after) || after.Status != before.Status || after.CloudDeleted != before.CloudDeleted ||
		after.ClusterAsked != before.ClusterAsked || after.ClusterNeverAsked != before.ClusterNeverAsked {
		r.t.Errorf("the record is at %s, cloud_deleted %t, cluster_asked %t, cluster_never_asked %t, a made bucket %t; want it as it was, with the bucket",
			after.Status, after.CloudDeleted, after.ClusterAsked, after.ClusterNeverAsked, storage.BucketCreated(after))
	}
}

// TestReleaseCountsABucketRecordedBeforeItsMark: a bucket that came into the
// record after the release read it, or that was made since the writer looked
// for it, and before the record was marked, is counted before anything is
// deleted. --yes then goes by what it holds, as of any other. A refusal leaves
// the record at the status it had, so that the upload goes on.
func TestReleaseCountsABucketRecordedBeforeItsMark(t *testing.T) {
	for _, named := range []bool{false, true} { // by its name alone, before the release
		for _, row := range []struct {
			name  string
			flags []string
			holds int
			words string
		}{
			{"holds data", nil, 3, `"atlas" still holds 3 object(s) (12.0 KiB) in storage bucket farcast-atlas-0badc0de.`},
			{"holds data, --delete-data", []string{"--delete-data"}, 3, ""},
			{"holds nothing", nil, 0, ""},
		} {
			t.Run(fmt.Sprintf("--yes, %s, its name recorded before %t", row.name, named), func(t *testing.T) {
				setInteractive(t, false)
				r := newReleaseRig(t)
				record := r.noBucketYet()
				if named {
					record(false)
					r.store.refuse["writer opens"] = datasphere.ErrBucketNotFound
				}
				r.onPlanck = func() {
					record(true)
					delete(r.store.refuse, "writer opens")
					for i := range row.holds {
						key := fmt.Sprint(i)
						r.store.objects[key] = datasphere.Object{Name: key, Data: make([]byte, 4096)}
					}
				}
				before, from := r.record(), r.here()
				run, err := r.do(output.ModeJSON, append(row.flags, "--yes")...)
				if row.words != "" {
					r.refused(run, err, from, before, kindInternal, row.words)
					if r.unmarked(before); exitCodeOf(err) != 2 {
						t.Errorf("release exits %d; want 2, a flag that is missing", exitCodeOf(err))
					}
					return
				}
				if err != nil {
					t.Fatalf("release: %s", printable(err.Error()))
				}
				steps := r.steps(from)
				if counted := slices.Index(steps, "writer counts"); counted < 0 || counted > slices.Index(steps, "cluster") || !slices.Equal(r.deleted(from), releaseDeletes) {
					t.Errorf("release made %q; want the writer's count before the first delete, and every delete", steps)
				}
				var res releaseResult
				if err := json.Unmarshal([]byte(run.out.String()), &res); err != nil || res.Bucket != "farcast-atlas-0badc0de" || res.DeletedData != int64(row.holds) {
					t.Errorf("the result names the bucket %q and %d objects, %v; want %d", res.Bucket, res.DeletedData, err, row.holds)
				}
			})
		}
	}
	// A question and a plan named no bucket, so any that is there now stops the
	// release, one that holds nothing among them. The look at the record just
	// before the mark refuses the same; this is what comes between the two.
	for _, row := range []struct {
		mode  consentMode
		words string
	}{{consentAsk, msgReleaseMovedWhileAsked}, {consentConfirm, msgReleaseRecordChanged}} {
		t.Run(fmt.Sprintf("told of none, mode %d", row.mode), func(t *testing.T) {
			r := newReleaseRig(t)
			record := r.noBucketYet()
			before, from := r.record(), r.here()
			run := r.run(output.ModeHuman, "")
			err := r.command("--delete-data").destroy(t.Context(), run.env, row.mode, "atlas", r.record(),
				releaseStep{unchanged: func() error { record(true); return nil }})
			r.refused(run, err, from, before, kindPlanChanged, fmt.Sprintf(row.words, "atlas"))
			r.unmarked(before)
		})
	}
}

// TestReleaseErasesNoKeysToABucketItDoesNotKnow: a bucket that came into the
// record once it was marked, as the cluster was deleted, stops the release
// before it erases anything here, however it was answered and with
// --delete-data too. The record stays unmarked, so that the next release
// counts the bucket before anything else.
func TestReleaseErasesNoKeysToABucketItDoesNotKnow(t *testing.T) {
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for _, flags := range [][]string{nil, {"--delete-data"}} {
			t.Run(fmt.Sprintf("%s %q", how, flags), func(t *testing.T) {
				setInteractive(t, how == "a terminal")
				r := newReleaseRig(t)
				record := r.noBucketYet()
				giveKeyring(t, r.dir, "atlas")
				flags := r.answers(how, slices.Clone(flags)...)
				r.deleting = func() {
					record(true)
					r.put(4096)
				}
				from := r.here()
				run, err := r.do(output.ModeHuman, flags...)
				if err == nil || err.Error() != fmt.Sprintf(msgReleaseBucketAppeared, "atlas", "farcast-atlas-0badc0de", "atlas") {
					t.Fatalf("release = %v; want it stopped before it erases anything", err)
				}
				if got := r.deleted(from); !slices.Equal(got, []string{"cluster", "registry"}) || len(r.store.objects) != 1 {
					t.Errorf("release deleted %q and left %d objects; want the cluster and the registry gone, and the object there", got, len(r.store.objects))
				}
				m3b13bNothingOut(t, "a release that stopped", run)
				held, _ := r.dir.InstanceKeyringExists("atlas")
				if after := r.record(); !held || after.Status != config.InstanceDeleting || after.CloudDeleted {
					t.Errorf("the keyring is there %t, the record is at %s, cloud_deleted %t; want the keyring, and the record at deleting, unmarked", held, after.Status, after.CloudDeleted)
				}

				r.deleting = nil
				before, from := r.record(), r.here()
				run, err = r.do(output.ModeHuman, "--yes")
				r.refused(run, err, from, before, kindInternal, `"atlas" still holds 1 object(s) (4.0 KiB)`)
				if _, err := r.do(output.ModeHuman, "--yes", "--delete-data"); err != nil || r.store.deletes != 1 {
					t.Errorf("the rerun with --delete-data = %v, and deleted the bucket %d times", err, r.store.deletes)
				}
			})
		}
	}
}

// TestReleaseGoesOnPastABucketItDeleted: an upload that made the bucket, which
// had only a name before, says so in the record once the release has found it
// empty and deleted it. That is no bucket the release does not know of.
func TestReleaseGoesOnPastABucketItDeleted(t *testing.T) {
	setInteractive(t, false)
	r := newReleaseRig(t)
	record := r.noBucketYet()
	record(false)
	r.store.refuse["writer opens"] = datasphere.ErrBucketNotFound
	r.deleting = func() {
		delete(r.store.refuse, "writer opens")
		record(true)
	}
	from := r.here()
	if _, err := r.do(output.ModeHuman, "--yes"); err != nil || !slices.Equal(r.deleted(from), releaseDeletes) {
		t.Errorf("release = %v, and deleted %q; want every delete", err, r.deleted(from))
	}
}

// TestReleaseBesideAFirstUpload is the two at once, the upload with the real
// storage.Open and its write, held after it read the record and before it made
// a bucket. One that goes on before the release marks the record is counted,
// and stops it. One that goes on after that makes no bucket and says that the
// instance is being released, and the release finishes. Never is there an
// object with no key.
func TestReleaseBesideAFirstUpload(t *testing.T) {
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for _, marked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the record marked by then %t", how, marked), func(t *testing.T) {
				setInteractive(t, how == "a terminal")
				r := newReleaseRig(t)
				r.noBucketYet()
				opened, goOn, uploaded := make(chan struct{}), make(chan struct{}), make(chan error, 1)
				opens := 0
				provider := fmt.Sprintf("release-upload-%d", dataCloudSeq.Add(1))
				datasphere.Register(provider, func(datasphere.Config) (datasphere.Provider, error) {
					if opens++; opens == 1 { // the upload's own; every later one is the release's
						close(opened)
						<-goOn
					}
					return r.store, nil
				})
				r.edit(func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Provider: provider} })
				go func() {
					s, err := storage.Open(context.Background(), storage.Options{Dir: r.dir, Instance: "atlas", Mint: true, Role: storage.RoleWriter, Tokens: standInTokens{}})
					if err == nil {
						err = s.Store.Write(context.Background(), "letters/first", []byte("dear"))
					}
					uploaded <- err
				}()
				<-opened
				flags := r.answers(how) // a plan names the keyring, which the upload has made by now
				var upload error
				letGo := func() { close(goOn); upload = <-uploaded }
				if marked {
					r.deleting = letGo
				} else {
					r.onPlanck = letGo
				}
				from := r.here()
				_, err := r.do(output.ModeHuman, flags...)
				if !marked {
					if upload != nil || len(r.store.objects) != 1 {
						t.Fatalf("the upload = %v, and left %d objects; want its one", upload, len(r.store.objects))
					}
					held, _ := r.dir.InstanceKeyringExists("atlas")
					if after := r.record(); err == nil || len(r.deleted(from)) != 0 || !held || after.Status != config.InstanceRunning || !storage.BucketCreated(after) {
						t.Errorf("release = %v, deleted %q, and left the keyring %t and the record at %s; want nothing deleted, and the record running", err, r.deleted(from), held, after.Status)
					}
					return
				}
				if !errors.Is(upload, storage.ErrReleasing) || r.store.ensures != 0 || len(r.store.objects) != 0 {
					t.Errorf("the upload = %v after %d ensures, and left %d objects; want it refused before a bucket", upload, r.store.ensures, len(r.store.objects))
				}
				if exists, _ := r.dir.InstanceExists("atlas"); err != nil || exists || !slices.Equal(r.deleted(from), []string{"cluster", "registry", "erase"}) {
					t.Errorf("release = %v, deleted %q, and the instance is there %t; want it done", err, r.deleted(from), exists)
				}
			})
		}
	}
}

// TestAFirstUploadBesideAReleaseSaysSo: the command's own words where the
// record was marked after it read it: that the instance is being released, and
// how to finish that, and not that it made a bucket.
func TestAFirstUploadBesideAReleaseSaysSo(t *testing.T) {
	setInteractive(t, false)
	r := newReleaseRig(t)
	r.noBucketYet()
	provider := fmt.Sprintf("release-upload-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(datasphere.Config) (datasphere.Provider, error) {
		r.edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		return r.store, nil
	})
	r.edit(func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Provider: provider} })
	run := r.run(output.ModeHuman, "")
	err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), run.env, []string{m3b10cLocal(t, "late.csv", []byte("late\n")), "atlas:late.csv"})
	if err == nil || err.Error() != fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas") || r.store.ensures != 0 || len(r.store.objects) != 0 {
		t.Errorf("the upload = %v after %d ensures, and left %d objects; want it refused before a bucket", err, r.store.ensures, len(r.store.objects))
	}
	if strings.Contains(run.errb.String(), "Created storage bucket") {
		t.Error("the upload says that it created a bucket")
	}
}

// TestReleaseKeepsWhatComesInAfterItsLastCount: an object written after the
// bucket was counted once more, and before its delete, is kept wherever nobody
// was told that data is destroyed: the cloud itself refuses to delete a bucket
// that is not empty. A human who was told so, or --yes with --delete-data, gets
// the whole bucket deleted as before. Where the object is gone again by the
// time release looks, the bucket is kept all the same, with the cloud's words.
func TestReleaseKeepsWhatComesInAfterItsLastCount(t *testing.T) {
	filled := fmt.Sprintf(msgReleaseBucketFilled, "atlas", "farcast-atlas-0badc0de", 1, "4.0 KiB", "atlas", "atlas")
	for _, how := range []string{"a terminal", "--yes", "--confirm"} {
		for _, row := range []struct {
			name  string
			sizes []int // what the bucket held at the question or the plan
			flags []string
			brief bool // the object is gone again after the refusal
			words string
		}{
			{"nothing was there", nil, nil, false, filled},
			{"nothing was there, and the object goes again", nil, nil, true, "cluster and registry destroyed but destroying the storage bucket failed"},
			{"data was there, --delete-data", []int{10}, []string{"--delete-data"}, false, ""},
		} {
			t.Run(how+", "+row.name, func(t *testing.T) {
				setInteractive(t, how == "a terminal")
				r := newReleaseRig(t, row.sizes...)
				giveKeyring(t, r.dir, "atlas")
				flags := r.answers(how, slices.Clone(row.flags)...)
				r.store.atDelete = func() error {
					r.put(4096)
					if row.brief {
						delete(r.store.objects, "late")
						return fmt.Errorf("%w: refused", datasphere.ErrBucketNotEmpty)
					}
					return nil
				}
				from := r.here()
				run, err := r.do(output.ModeHuman, flags...)
				if row.words == "" {
					if err != nil || !slices.Equal(r.deleted(from), releaseDeletes) {
						t.Errorf("release = %v, and deleted %q; want every delete", err, r.deleted(from))
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), row.words) {
					t.Fatalf("release = %v; want %q in it", err, row.words)
				}
				if got, want := kindOf(classified(err)), map[bool]string{false: kindBucketHoldsData, true: kindInternal}[row.brief]; got != want {
					t.Errorf("the kind is %s; want %s", got, want)
				}
				if got := r.deleted(from); !slices.Equal(got, []string{"cluster", "registry"}) || (len(r.store.objects) == 1) == row.brief {
					t.Errorf("release deleted %q and left %d objects; want the bucket kept, and what is in it", got, len(r.store.objects))
				}
				m3b13bNothingOut(t, "a release that stopped", run)
				held, _ := r.dir.InstanceKeyringExists("atlas")
				if after := r.record(); !held || after.Status != config.InstanceDeleting || after.CloudDeleted {
					t.Errorf("the keyring is there %t, the record is at %s, cloud_deleted %t; want both kept", held, after.Status, after.CloudDeleted)
				}
			})
		}
	}
}
