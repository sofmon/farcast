//go:build unix

package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.14, fix round 1. D-1: an abandon on a pending/ other accounts
// can write (H7) erases through the root on the entry it opened at its
// checks, so a symbolic link to another instance put at pending/atlas after
// its print redirects nothing: the other instance's keys and Google-made key
// stay whole, the real entry's keys are erased through the handle, and
// RemovePending refuses the link, a warning naming the entry left. D-2: an
// erase that failed meets step 8's look first: a record on disk, or the
// entry gone, is msgAbandonRacedAfter, exit 1, install_state, with nothing
// more removed; otherwise msgAbandonLeft, exit 0, pending.yaml kept.
// Failures name paths and counts, never a key or a drawn ID.

// m3b14fix1Victim makes instances/prod as another instance's directory, its
// device key and its Google-made key, and gives its path.
func m3b14fix1Victim(t *testing.T, dir config.Dir) string {
	t.Helper()
	victim := filepath.Join(dir.Path(), "instances", "prod")
	if err := os.MkdirAll(filepath.Join(victim, "identity", "writer"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{filepath.Join("identity", "writer", "leaf.key"): "prod's leaf key", "credentials.yaml": "prod's Google-made key"} {
		if err := os.WriteFile(filepath.Join(victim, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return victim
}

// m3b14fix1Here reports whether path is there, by Lstat.
func m3b14fix1Here(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// D-1: on a pending/ at 0777, pending/atlas swapped for a link to
// instances/prod between the print and the erase, on the certificate route
// with keys and on fallback 3 with a staged key: exit 0 with msgAbandonLeft
// naming the link, the whole block printed, prod untouched, the real
// entry's keys erased through the handle and its pending.yaml (and staged
// key) kept, and the link left where it was.
func TestInstallAbandonFollowsNoSwappedEntry(t *testing.T) {
	for _, row := range []struct {
		name  string
		route config.Route
		state config.PendingState
	}{
		{"certificate route at setup_shown with keys", config.RouteCertificate, config.PendingSetupShown},
		{"fallback 3 with a staged key", config.RouteGoogleMadeKey, config.PendingVerified},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, row.route, row.state, true)
			victim := m3b14fix1Victim(t, dir)
			m3b13bChmod(t, dir.PendingDir(), 0o777)
			before := treeOf(t, victim)
			entry := filepath.Join(dir.PendingDir(), "atlas")
			moved := entry + ".away"
			abandonAfterPrint = func() {
				if err := os.Rename(entry, moved); err != nil || os.Symlink(victim, entry) != nil {
					t.Fatal("the swap could not be made")
				}
			}
			t.Cleanup(func() { abandonAfterPrint = nil })
			run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
			if run.err != nil {
				t.Fatalf("the abandon = %s; want a warning and no error", printable(run.err.Error()))
			}
			want := m3b14bWant(t, e, e.ids)
			m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, row.route == config.RouteGoogleMadeKey, "")
			if left := fmt.Sprintf(msgAbandonLeft, "atlas", "a directory on its path is a symbolic link or not a directory", "atlas") + "\n"; run.errb.String() != left {
				t.Errorf("stderr is not msgAbandonLeft for the link alone:\n%s", printable(run.errb.String()))
			}
			sameTree(t, "an abandon with a link swapped in", before, treeOf(t, victim))
			// The real entry, moved aside: its keys erased through the
			// handle, the rest kept, as RemovePending refused the link.
			if m3b14fix1Here(filepath.Join(moved, "identity")) {
				t.Error("the real entry's identity/ is there: its keys were not erased through the handle")
			}
			if !m3b14fix1Here(filepath.Join(moved, "pending.yaml")) {
				t.Error("the real entry's pending.yaml went, though RemovePending refused the link")
			}
			if keyFile := m3b14fix1Here(filepath.Join(moved, "credentials.yaml")); keyFile != (row.route == config.RouteGoogleMadeKey) {
				t.Errorf("the real entry holds credentials.yaml %t; want %t", keyFile, row.route == config.RouteGoogleMadeKey)
			}
			if fi, err := os.Lstat(entry); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("pending/atlas is not the link left as it was: %v", err)
			}
		})
	}
}

// D-2: the erase made to fail after the print (identity/ at 0000). With a
// record saved, or with the entry moved out of pending/, it is
// msgAbandonRacedAfter, exit 1, kind install_state, stderr empty, pending.yaml
// and every key kept; with neither, msgAbandonLeft, exit 0, the same kept.
func TestInstallAbandonEraseFailureMeetsTheRecordCheck(t *testing.T) {
	for _, row := range []struct {
		name string
		// act makes the erase fail, after the print, and does what another
		// farcast would; it returns where the entry's identity/ is now.
		act    func(t *testing.T, dir config.Dir) string
		raced  bool
		yamlAt string // where pending.yaml must still be, relative to the config directory
	}{
		{"a record saved", func(t *testing.T, dir config.Dir) string {
			m3b14bRecord(t, dir)
			idDir := filepath.Join(dir.PendingDir(), "atlas", "identity")
			m3b13bChmod(t, idDir, 0)
			return idDir
		}, true, "pending/atlas/pending.yaml"},
		{"the entry gone", func(t *testing.T, dir config.Dir) string {
			moved := filepath.Join(dir.Path(), "moved")
			if err := os.Rename(filepath.Join(dir.PendingDir(), "atlas"), moved); err != nil {
				t.Fatal(err)
			}
			idDir := filepath.Join(moved, "identity")
			m3b13bChmod(t, idDir, 0)
			return idDir
		}, true, "moved/pending.yaml"},
		{"no record and the entry there", func(t *testing.T, dir config.Dir) string {
			idDir := filepath.Join(dir.PendingDir(), "atlas", "identity")
			m3b13bChmod(t, idDir, 0)
			return idDir
		}, false, "pending/atlas/pending.yaml"},
	} {
		t.Run(row.name, func(t *testing.T) {
			m3b13bNotRoot(t)
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, config.RouteCertificate, config.PendingSetupShown, true)
			var idDir string
			abandonAfterPrint = func() { idDir = row.act(t, dir) }
			t.Cleanup(func() { abandonAfterPrint = nil })
			run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
			want := m3b14bWant(t, e, e.ids)
			m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, false, "")
			if row.raced {
				if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonRacedAfter, "atlas", "atlas") {
					t.Fatalf("a failed erase after another farcast's work = %s; want msgAbandonRacedAfter", printable(errString(run.err)))
				}
				if exitCodeOf(run.err) != 1 || kindOf(classified(run.err)) != kindInstallState {
					t.Errorf("it exits %d, kind %s; want 1, %s", exitCodeOf(run.err), kindOf(classified(run.err)), kindInstallState)
				}
				if run.errb.String() != "" {
					t.Errorf("stderr holds more than the error:\n%s", printable(run.errb.String()))
				}
			} else {
				if run.err != nil {
					t.Fatalf("a failed erase with no record = %s; want a warning and no error", printable(run.err.Error()))
				}
				if left := fmt.Sprintf(msgAbandonLeft, "atlas", "permission denied", "atlas") + "\n"; run.errb.String() != left {
					t.Errorf("stderr is not msgAbandonLeft alone:\n%s", printable(run.errb.String()))
				}
			}
			if !m3b14fix1Here(filepath.Join(dir.Path(), filepath.FromSlash(row.yamlAt))) {
				t.Errorf("%s went", row.yamlAt)
			}
			if err := os.Chmod(idDir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"reader/anchor.key", "reader/leaf.key", "writer/anchor.key", "writer/leaf.key"} {
				if !m3b14fix1Here(filepath.Join(idDir, filepath.FromSlash(f))) {
					t.Errorf("identity/%s went with an erase that failed", f)
				}
			}
		})
	}
}
