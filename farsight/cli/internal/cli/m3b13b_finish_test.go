//go:build unix

package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.13, builder B, T7 (G2): release finishes on this machine
// after its cloud deletes, the record last. Each row runs in human and
// JSON, under --yes but where a terminal is named, and says where the
// block went (nowhere, or stdout once), whether the record loads, and its
// marks. The rows that take a directory's write bit away need an account
// the mode binds: they are skipped as root.

// m3b13bFinishTexts are the failures' words, written out, for atlas and
// "permission denied".
const (
	m3b13bNotRecorded = `release of "atlas" deleted its cloud resources and could not record that on this machine (permission denied); ` +
		`the instance is kept, its record holds the only copy of its teardown block, and this machine's keys for it are whole: ` +
		`re-run 'farcast release atlas', whose deletes find nothing, and it prints the block`
	m3b13bKeysNotErased = `release of "atlas" deleted its cloud resources, and this machine's keys for it were not erased (permission denied); ` +
		`the instance is kept, and its record holds the only copy of its teardown block, so do not remove its directory by hand: ` +
		`correct that and re-run 'farcast release atlas', which calls no cloud API, erases the keys and prints the block`
	m3b13bStateNotRemoved = `release of "atlas" deleted its cloud resources, and its local files were not all removed (permission denied); ` +
		`the instance is kept, and its record holds the only copy of its teardown block, so do not remove its directory by hand: ` +
		`correct that and re-run 'farcast release atlas', which calls no cloud API, removes them and prints the block`
	m3b13bStateNotRemovedNoBlock = `release of "atlas" deleted its cloud resources, and its local files were not all removed (permission denied); ` +
		`the instance is kept: correct that and re-run 'farcast release atlas', which calls no cloud API and removes them`
	m3b13bNotPrinted = `release of "atlas" deleted its cloud resources and could not write its result (the write to standard output failed); ` +
		`the instance is kept, and its record holds the only copy of its teardown block, so do not remove its directory by hand: ` +
		`re-run 'farcast release atlas', which calls no cloud API and prints it`
	m3b13bRecordLeft = `warning: release of "atlas" wrote its result, teardown included, and then could not remove instances/atlas/ (permission denied); ` +
		`its cloud resources and this machine's keys for it are gone, so that directory may be removed by hand` + "\n"
)

// m3b13bNotRoot skips t as root, whom a directory's mode does not bind.
func m3b13bNotRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root is not bound by a directory's mode")
	}
}

// m3b13bChmod sets path's mode, and gives it 0700 back when the test ends.
func m3b13bChmod(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal("a mode could not be set")
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// m3b13bEntries is the names in atlas's directory, sorted.
func m3b13bEntries(t *testing.T, dir config.Dir) []string {
	t.Helper()
	entries, err := os.ReadDir(dir.InstancePath("atlas"))
	if err != nil {
		t.Fatal("atlas's directory could not be read")
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// m3b13bLocalFailure fails t unless err is want, kind internal, naming no
// path of dir.
func m3b13bLocalFailure(t *testing.T, err error, want string, dir config.Dir) {
	t.Helper()
	switch {
	case err == nil:
		t.Fatal("release went through")
	case err.Error() != want:
		t.Errorf("release failed in other words:\n got %q\nwant %q", printable(err.Error()), want)
	case kindOf(classified(err)) != kindInternal:
		t.Errorf("release failed with kind %s; want %s", kindOf(classified(err)), kindInternal)
	}
	if err != nil && strings.Contains(err.Error(), dir.Path()) {
		t.Error("the failure names the configuration directory's path")
	}
}

// m3b13bNothingOut fails t if run printed anything on stdout.
func m3b13bNothingOut(t *testing.T, what string, run *m3b13bRun) {
	t.Helper()
	if n := len(run.out.String()); n != 0 {
		t.Errorf("%s printed %d bytes on stdout", what, n)
	}
}

// TestReleaseFinishesAfterALocalFailure is T7: a. the mark's save fails,
// after the status write (the status write's own failure is TestReleaseDeletesNothingWhenItsRecordCannotBeMarked's);
// b. the erase is refused; c. the instance's other files are not all
// removed; d. the result's write fails; e. the record's removal fails after
// the write; f. install's record, with c's fault; g. a record marked
// cloud_deleted at running takes the full path, and the mark goes with the
// status write, so a delete that then fails leaves no mark.
func TestReleaseFinishesAfterALocalFailure(t *testing.T) {
	for _, m := range m3b13bModes {
		t.Run(m.name+" a the mark is not saved", func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			meta := r.record()
			want := m3b13bWant(t, meta)
			idDir := filepath.Join(r.dir.InstancePath("atlas"), "identity")
			keys := treeOf(t, idDir)
			r.deleting = func() { m3b13bChmod(t, r.dir.InstancePath("atlas"), 0o500) }
			run := r.run(m.mode, "")
			m3b13bLocalFailure(t, r.release(run, true, false), m3b13bNotRecorded, r.dir)
			r.deleting = nil
			m3b13bNothingOut(t, "a mark not saved", run)
			if after := r.record(); after.Status != config.InstanceDeleting || after.CloudDeleted {
				t.Error("the record is not at deleting, unmarked")
			}
			sameTree(t, "a mark not saved", keys, treeOf(t, idDir))
			if len(r.erasesSeen()) != 0 {
				t.Error("the store was erased")
			}
			if err := os.Chmod(r.dir.InstancePath("atlas"), 0o700); err != nil {
				t.Fatal("the mode could not be given back")
			}
			rerun := r.run(m.mode, "")
			if err := r.release(rerun, true, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			if r.fp.deleteCalls != 2 {
				t.Errorf("the cluster was deleted %d times over both runs; want twice, the rerun's full path", r.fp.deleteCalls)
			}
			m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
		})

		t.Run(m.name+" b the erase is refused", func(t *testing.T) {
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			setInteractive(t, false)
			meta := r.record()
			want := m3b13bWant(t, meta)
			r.eraseErr = &fs.PathError{Op: "unlinkat", Path: filepath.Join(r.dir.InstancePath("atlas"), "identity", "writer"), Err: fs.ErrPermission}
			run := r.run(m.mode, "")
			m3b13bLocalFailure(t, r.release(run, true, false), m3b13bKeysNotErased, r.dir)
			m3b13bNothingOut(t, "a refused erase", run)
			if !r.marked() {
				t.Error("the record does not load at deleting, marked cloud_deleted")
			}
			r.mu.Lock()
			r.eraseErr = nil
			r.mu.Unlock()
			journal, calls := len(m3b10bSteps(r.journal)), len(r.log.Calls())
			tokens := recordStorageTokens(t)
			setInteractive(t, m.mode == output.ModeHuman)
			rerun := r.run(m.mode, "atlas\n")
			if err := r.release(rerun, m.mode == output.ModeJSON, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			if m.mode == output.ModeHuman && !strings.HasPrefix(rerun.atQuestion, `An earlier release of "atlas" deleted its cloud resources`) {
				t.Errorf("the rerun's question did not begin with the finish's summary:\n%s", printable(rerun.atQuestion))
			}
			if steps := m3b10bSteps(r.journal)[journal:]; !slices.Equal(steps, []string{"erase"}) {
				t.Errorf("the rerun made %q; want the erase alone", steps)
			}
			for _, c := range r.log.Calls()[calls:] {
				if c.Op == "OpenForWrite" || c.Op == "OpenForRead" {
					t.Errorf("the rerun opened a role's keys: %+v", c)
				}
			}
			if got := tokens.Resolutions(); len(got) != 0 {
				t.Errorf("the rerun resolved %d storage sources", len(got))
			}
			m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})

		t.Run(m.name+" c the other files are not all removed", func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			want := m3b13bWant(t, r.record())
			sub := filepath.Join(r.dir.InstancePath("atlas"), "sub")
			if err := os.Mkdir(sub, 0o700); err != nil || os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600) != nil {
				t.Fatal("the subdirectory could not be made")
			}
			m3b13bChmod(t, sub, 0o500)
			run := r.run(m.mode, "")
			m3b13bLocalFailure(t, r.release(run, true, false), m3b13bStateNotRemoved, r.dir)
			m3b13bNothingOut(t, "a removal that failed", run)
			if got := m3b13bEntries(t, r.dir); !slices.Equal(got, []string{"metadata.yaml", "sub"}) {
				t.Errorf("atlas's directory holds %d entries; want the record and the subdirectory alone", len(got))
			}
			if !r.marked() {
				t.Error("the record does not load at deleting, marked cloud_deleted")
			}
			if err := os.Chmod(sub, 0o700); err != nil {
				t.Fatal("the mode could not be given back")
			}
			calls := len(r.log.Calls())
			rerun := r.run(m.mode, "")
			if err := r.release(rerun, true, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			if r.fp.deleteCalls != 1 {
				t.Errorf("the cluster was deleted %d times; want once, by the first run", r.fp.deleteCalls)
			}
			if n := len(r.log.Calls()) - calls; n != 0 {
				t.Errorf("the rerun made %d calls through the identity seam; want none, the store being erased already", n)
			}
			m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})

		t.Run(m.name+" d the write fails", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			want := m3b13bWant(t, r.record())
			run := r.run(m.mode, "")
			run.out.err = errors.New("write /dev/stdout: broken pipe")
			m3b13bLocalFailure(t, r.release(run, true, false), m3b13bNotPrinted, r.dir)
			if got := m3b13bEntries(t, r.dir); !slices.Equal(got, []string{"metadata.yaml"}) {
				t.Errorf("atlas's directory holds %d entries; want the record alone", len(got))
			}
			if !r.marked() {
				t.Error("the record does not load at deleting, marked cloud_deleted")
			}
			rerun := r.run(m.mode, "")
			if err := r.release(rerun, true, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})

		t.Run(m.name+" e the record is left after the write", func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			meta := r.record()
			want := m3b13bWant(t, meta)
			instances := filepath.Dir(r.dir.InstancePath("atlas"))
			run := r.run(m.mode, "")
			run.out.at = func() { m3b13bChmod(t, instances, 0o500) }
			if err := r.release(run, true, false); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
			if !strings.Contains(run.errb.String(), m3b13bRecordLeft) {
				t.Errorf("stderr does not warn that the record's directory was left:\n%s", printable(run.errb.String()))
			}
			m3b13bNoBlock(t, "stderr", run.errb.String(), meta, want)
		})

		t.Run(m.name+" f install's record", func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteGoogleMadeKey, config.RouteNone)
			sub := filepath.Join(r.dir.InstancePath("atlas"), "sub")
			if err := os.Mkdir(sub, 0o700); err != nil || os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600) != nil {
				t.Fatal("the subdirectory could not be made")
			}
			m3b13bChmod(t, sub, 0o500)
			run := r.run(m.mode, "")
			m3b13bLocalFailure(t, r.release(run, true, false), m3b13bStateNotRemovedNoBlock, r.dir)
			m3b13bNothingOut(t, "a removal that failed", run)
			if err := os.Chmod(sub, 0o700); err != nil {
				t.Fatal("the mode could not be given back")
			}
			// The human rerun asks in a terminal: a finish of a record with
			// no block says nothing of one.
			human := m.mode == output.ModeHuman
			setInteractive(t, human)
			rerun := r.run(m.mode, "atlas\n")
			if err := r.release(rerun, !human, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			summary := "An earlier release of \"atlas\" deleted its cloud resources and stopped before it finished on this machine. " +
				"This erases this machine's keys for it, removes its record; it calls no cloud API.\n"
			if human && rerun.atQuestion != summary+m3b13bPrompt {
				t.Errorf("the finish asked after\n%s\nwant the finish's summary with no block, then the question", printable(rerun.atQuestion))
			}
			out := rerun.out.String()
			if strings.Contains(out, "teardown") || m.mode == output.ModeHuman && !strings.HasSuffix(out, "  state:       removed\n") {
				t.Errorf("the rerun's result names a teardown, or does not end with the state line:\n%s", printable(out))
			}
			if r.fp.deleteCalls != 1 {
				t.Errorf("the cluster was deleted %d times; want once, by the first run", r.fp.deleteCalls)
			}
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})

		t.Run(m.name+" g a mark at running", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			r.edit(func(meta *config.InstanceMetadata) { meta.CloudDeleted = true })
			want := m3b13bWant(t, r.record())
			r.fp.deleteErr = errors.New("test: the cluster's delete failed")
			run := r.run(m.mode, "")
			if err := r.release(run, true, false); err == nil {
				t.Fatal("release did not fail at the cluster's delete")
			}
			if after := r.record(); after.Status != config.InstanceDeleting || after.CloudDeleted {
				t.Errorf("after a failed delete the record is at %s, cloud_deleted %t; want deleting, not marked", after.Status, after.CloudDeleted)
			}
			r.fp.deleteErr = nil
			rerun := r.run(m.mode, "")
			if err := r.release(rerun, true, false); err != nil {
				t.Fatalf("the rerun: %s", printable(err.Error()))
			}
			if r.fp.deleteCalls != 2 {
				t.Errorf("the cluster was deleted %d times; want twice, each run's full path", r.fp.deleteCalls)
			}
			m3b13bPrinted(t, "the rerun's result", m.mode, rerun.out.String(), want)
		})
	}
}

// G5, C8, G2: on a record an earlier release marked (branch F), whose
// identity store other accounts can reach, the erase opens it for removal
// whatever its mode, and erases it, where devicekey.Open would refuse it;
// a symbolic link in place of the identity directory is refused in fixed
// words naming no path, its target untouched and the record kept, marked.
// The finish opens no writer either way.
func TestReleaseErasesAWidenedStoreAndRefusesALink(t *testing.T) {
	for _, m := range m3b13bModes {
		t.Run(m.name+" widened", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			r.edit(func(meta *config.InstanceMetadata) { meta.Status, meta.CloudDeleted = config.InstanceDeleting, true })
			want := m3b13bWant(t, r.record())
			idDir := filepath.Join(r.dir.InstancePath("atlas"), "identity")
			for _, d := range []string{idDir, filepath.Join(idDir, "reader"), filepath.Join(idDir, "writer")} {
				if err := os.Chmod(d, 0o755); err != nil {
					t.Fatal("a mode could not be set")
				}
			}
			run := r.run(m.mode, "")
			if err := r.release(run, true, false); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			if got := r.erasesSeen(); !slices.Equal(got, []bool{true}) {
				t.Errorf("the widened store was erased %d times; want once", len(got))
			}
			if n := len(m3b13bLogOps(r.log, "OpenForWrite")); n != 0 {
				t.Errorf("the finish opened the writer's keys %d times", n)
			}
			m3b13bPrinted(t, "the result", m.mode, run.out.String(), want)
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance's directory is still there")
			}
		})
		t.Run(m.name+" a link", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
			r.edit(func(meta *config.InstanceMetadata) { meta.Status, meta.CloudDeleted = config.InstanceDeleting, true })
			idDir := filepath.Join(r.dir.InstancePath("atlas"), "identity")
			moved := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.Rename(idDir, moved); err != nil || os.Symlink(moved, idDir) != nil {
				t.Fatal("the link could not be made")
			}
			target := treeOf(t, moved)
			run := r.run(m.mode, "")
			want := `release of "atlas" deleted its cloud resources, and this machine's keys for it were not erased ` +
				`(a directory on its path is a symbolic link or not a directory); the instance is kept, and its record holds ` +
				`the only copy of its teardown block, so do not remove its directory by hand: correct that and re-run ` +
				`'farcast release atlas', which calls no cloud API, erases the keys and prints the block`
			m3b13bLocalFailure(t, r.release(run, true, false), want, r.dir)
			m3b13bNothingOut(t, "a refused erase", run)
			sameTree(t, "a refused erase", target, treeOf(t, moved))
			if !r.marked() {
				t.Error("the record does not load at deleting, marked cloud_deleted")
			}
			if n := len(r.log.Calls()); n != 0 {
				t.Errorf("the refused erase made %d calls through the identity seam", n)
			}
		})
	}
}

// eraseInstanceKeys (C8, G5): a record with no role on the certificate
// route is not looked at, its identity directory left to the removal of
// the rest; with one, an identity directory that is not there is erased
// already, through no seam; a store the seam finds gone is erased too; any
// other refusal of the seam's is returned; and the store is opened for the
// writer and the erase, and erased.
func TestEraseInstanceKeys(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	idDir := filepath.Join(dir.InstancePath("atlas"), "identity")
	certificate := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteCertificate}}}}
	fallback := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteUploadedKey}}}}
	var opened []rolePurpose
	refusal := errors.New("test: the store was refused")
	var answer error
	erased := 0
	prev := identityOpener
	identityOpener = func(_ string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
		opened = append(opened, purpose)
		if role != kube.Writer {
			return nil, errors.New("test: the store was opened for the reader")
		}
		if answer != nil {
			return nil, answer
		}
		return m3b13bCountingStore{n: &erased}, nil
	}
	t.Cleanup(func() { identityOpener = prev })

	if err := os.MkdirAll(idDir, 0o700); err != nil {
		t.Fatal("the identity directory could not be made")
	}
	for _, row := range []struct {
		name    string
		meta    *config.InstanceMetadata
		present bool
		answer  error
		want    error
		opens   int
		erases  int
	}{
		{"no certificate role", fallback, true, nil, nil, 0, 0},
		{"no identity directory", certificate, false, nil, nil, 0, 0},
		{"a store found gone", certificate, true, &fs.PathError{Op: "lstat", Path: idDir, Err: fs.ErrNotExist}, nil, 1, 0},
		{"a store refused", certificate, true, refusal, refusal, 1, 0},
		{"a store erased", certificate, true, nil, nil, 1, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			if !row.present {
				_ = os.Remove(idDir)
			} else if err := os.MkdirAll(idDir, 0o700); err != nil {
				t.Fatal("the identity directory could not be made")
			}
			opened, answer, erased = nil, row.answer, 0
			err := eraseInstanceKeys(dir, "atlas", row.meta)
			if !errors.Is(err, row.want) || (row.want == nil && err != nil) {
				t.Errorf("eraseInstanceKeys = %v; want %v", err != nil, row.want != nil)
			}
			if len(opened) != row.opens || erased != row.erases {
				t.Errorf("the seam was called %d times and the store erased %d times; want %d and %d", len(opened), erased, row.opens, row.erases)
			}
			for _, p := range opened {
				if p != purposeErase {
					t.Errorf("the store was opened for %s; want %s", p, purposeErase)
				}
			}
		})
	}
}

// m3b13bCountingStore is a store whose Erase counts.
type m3b13bCountingStore struct {
	m7 m3b7Store
	n  *int
}

func (s m3b13bCountingStore) RoleState(r devicekey.Role) error { return s.m7.RoleState(r) }

func (s m3b13bCountingStore) OpenForRead(rnd io.Reader, now time.Time) (devicekey.Identity, error) {
	return s.m7.OpenForRead(rnd, now)
}

func (s m3b13bCountingStore) OpenForWrite(c devicekey.Consent, rnd io.Reader, now time.Time) (devicekey.Identity, error) {
	return s.m7.OpenForWrite(c, rnd, now)
}

func (s m3b13bCountingStore) Erase() error {
	*s.n++
	return nil
}
