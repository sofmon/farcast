//go:build unix

package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.14, fix round 2 (K-1 and its read window): on a pending/ at
// 0777 with no sticky bit (H7), another account renames atlas's real entry
// aside and another real directory to pending/atlas. After the print, the
// operator's other pending install, bravo, renamed there is untouched byte
// for byte: atlas's keys are erased through the abandon's handle, its
// pending.yaml (and staged key) kept, and the warning, exit 0, says its
// files were not all removed. Before the entry is read again, any other
// directory there, a byte-for-byte copy of atlas's entry included, is
// msgAbandonRaced, with nothing printed and nothing removed anywhere.
// Failures name paths and counts, never a key or a drawn ID.

// m3b14fix2Unsafe is localWords' text of an ErrUnsafePath, which
// RemovePendingIn's refusal of another directory is.
const m3b14fix2Unsafe = "a directory on its path is a symbolic link or not a directory"

// m3b14fix2CopyTree copies src to dst, each directory and file with its
// mode, as another account that can read a widened entry copies it.
func m3b14fix2CopyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if err := os.Mkdir(to, 0o700); err != nil {
				return err
			}
			return os.Chmod(to, info.Mode().Perm())
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal("the entry could not be copied")
	}
}

// After the print, bravo renamed to pending/atlas, atlas moved aside: on
// the certificate route at setup_shown and at verified, and on fallback 3
// with a staged key. The block printed whole; stderr exactly
// msgAbandonLeft with the unsafe-path words; exit 0; bravo untouched byte
// for byte; atlas's identity/ gone, erased through the handle, and its
// pending.yaml and any staged key kept.
func TestInstallAbandonRemovesNoOtherEntryRenamedIn(t *testing.T) {
	for _, row := range []struct {
		name  string
		route config.Route
		state config.PendingState
	}{
		{"certificate route at setup_shown with keys", config.RouteCertificate, config.PendingSetupShown},
		{"certificate route at verified with keys", config.RouteCertificate, config.PendingVerified},
		{"fallback 3 with a staged key", config.RouteGoogleMadeKey, config.PendingVerified},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			dir := m3b14bDir(t)
			e := m3b14bMade(t, dir, row.route, row.state, true)
			m3b14bEnrolled(t, dir, "bravo", config.PendingVerified)
			m3b13bChmod(t, dir.PendingDir(), 0o777)
			entry := filepath.Join(dir.PendingDir(), "atlas")
			other := filepath.Join(dir.PendingDir(), "bravo")
			away := entry + ".away"
			bravo := treeOf(t, other)
			abandonAfterPrint = func() {
				if os.Rename(entry, away) != nil || os.Rename(other, entry) != nil {
					t.Fatal("the renames could not be made")
				}
			}
			t.Cleanup(func() { abandonAfterPrint = nil })
			run := m3b14bAbandon(dir, output.ModeHuman, true, nil, nil)
			if run.err != nil {
				t.Fatalf("the abandon = %s; want a warning and no error", printable(run.err.Error()))
			}
			want := m3b14bWant(t, e, e.ids)
			m3b14bPrinted(t, output.ModeHuman, run.out.String(), &want, false, row.route == config.RouteGoogleMadeKey, "")
			if left := fmt.Sprintf(msgAbandonLeft, "atlas", m3b14fix2Unsafe, "atlas") + "\n"; run.errb.String() != left {
				t.Errorf("stderr is not msgAbandonLeft alone:\n%s", printable(run.errb.String()))
			}
			if !m3b14fix1Here(entry) {
				t.Fatal("bravo, renamed to pending/atlas, is gone")
			}
			sameTree(t, "atlas's abandon, bravo renamed in", bravo, treeOf(t, entry))
			if m3b14fix1Here(filepath.Join(away, "identity")) {
				t.Error("atlas's identity/ is there: its keys were not erased through the handle")
			}
			if !m3b14fix1Here(filepath.Join(away, "pending.yaml")) {
				t.Error("atlas's pending.yaml went, though its removal was refused")
			}
			if keyFile := m3b14fix1Here(filepath.Join(away, "credentials.yaml")); keyFile != (row.route == config.RouteGoogleMadeKey) {
				t.Errorf("atlas holds credentials.yaml %t; want %t", keyFile, row.route == config.RouteGoogleMadeKey)
			}
		})
	}
}

// While the question waits, atlas moved aside and another directory renamed
// to pending/atlas: bravo, a pending install of its own; a byte-for-byte
// copy of atlas's entry, keys and pending.yaml included, on the certificate
// route and on fallback 3; and a copy of an entry whose pending.yaml is
// gone. Each is msgAbandonRaced, exit 1, with nothing on stdout and nothing
// under the config directory changed from the moment of the swap.
func TestInstallAbandonRechecksTheEntryItHolds(t *testing.T) {
	copyIn := func(t *testing.T, _ config.Dir, entry string) string {
		m3b14fix2CopyTree(t, entry, entry+".copy")
		return entry + ".copy"
	}
	for _, row := range []struct {
		name  string
		route config.Route
		state config.PendingState
		// make returns the directory to rename to pending/atlas.
		make func(t *testing.T, dir config.Dir, entry string) string
		// noYaml removes atlas's pending.yaml before the run.
		noYaml bool
	}{
		{"bravo renamed in", config.RouteCertificate, config.PendingSetupShown, func(t *testing.T, dir config.Dir, _ string) string {
			m3b14bEnrolled(t, dir, "bravo", config.PendingVerified)
			return filepath.Join(dir.PendingDir(), "bravo")
		}, false},
		{"a copy of the entry renamed in", config.RouteCertificate, config.PendingSetupShown, copyIn, false},
		{"a copy of a fallback-3 entry renamed in", config.RouteGoogleMadeKey, config.PendingVerified, copyIn, false},
		{"a copy of an entry with no pending.yaml renamed in", config.RouteCertificate, config.PendingSetupShown, copyIn, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			dir := m3b14bDir(t)
			m3b14bMade(t, dir, row.route, row.state, true)
			entry := filepath.Join(dir.PendingDir(), "atlas")
			if row.noYaml {
				if err := os.Remove(filepath.Join(entry, "pending.yaml")); err != nil {
					t.Fatal(err)
				}
			}
			in := row.make(t, dir, entry)
			m3b13bChmod(t, dir.PendingDir(), 0o777)
			var after map[string]string
			answer := &m3b14bActing{answer: strings.NewReader("y\n"), act: func() {
				if os.Rename(entry, entry+".away") != nil || os.Rename(in, entry) != nil {
					t.Fatal("the renames could not be made")
				}
				after = treeOf(t, dir.Path())
			}}
			run := m3b14bAbandon(dir, output.ModeHuman, false, answer, nil)
			if after == nil {
				t.Fatal("the question was not asked")
			}
			if run.err == nil || run.err.Error() != fmt.Sprintf(msgAbandonRaced, "atlas", "atlas") {
				t.Fatalf("an abandon whose entry was replaced at its question = %s; want msgAbandonRaced", printable(errString(run.err)))
			}
			if exitCodeOf(run.err) != 1 {
				t.Errorf("it exits %d; want 1", exitCodeOf(run.err))
			}
			if run.out.String() != "" {
				t.Errorf("a raced abandon printed %d bytes on stdout", len(run.out.String()))
			}
			sameTree(t, "a raced abandon", after, treeOf(t, dir.Path()))
		})
	}
}
