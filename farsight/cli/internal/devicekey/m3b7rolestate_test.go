package devicekey

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 0024 M3b.7, round 4's S-a: RoleState is the per-role stat that cli's
// certificate reader gate makes in place of Roles. For each role it is the
// check that role's opener makes before it reads anything (requireRole),
// for that role alone:
//   - nil while the role's directory is there, with a staged renewal or a
//     commit's <role>.old beside it;
//   - ErrNoRole when it is not;
//   - ErrRenewalInterrupted for the role's own interrupted commit only,
//     never the other role's, and never for the other role's staged
//     directory when the role itself is absent;
//   - ErrUnsafeMode when the store's directory, or one of the role's own
//     three directories, is not a real 0700 directory, never for the other
//     role's.
//
// It reads no file: the store's readFile, which every read it makes goes
// through, is never asked (recordReads). It changes nothing on disk, and in
// every state its answer is the opener's own (OpenForRead, OpenForWrite). A
// Role that is neither Reader nor Writer is refused, reading nothing. An
// error's text may name the store's path, so no failure message quotes one:
// each says which sentinels the error matched (rsSentinels).
func TestRoleStateJudgesItsRoleAlone(t *testing.T) {
	rows := []struct {
		name string
		edit func(t *testing.T, s *Store, dir string, r Role)
		want error // nil: RoleState(r) is nil
	}{
		{"present", nil, nil},
		{"present, its renewal staged", func(t *testing.T, s *Store, _ string, r Role) { rsStage(t, s, r) }, nil},
		{"present, a commit's <role>.old not yet removed", func(t *testing.T, s *Store, dir string, r Role) {
			rsStage(t, s, r)
			rsRename(t, rsDir(dir, r, ""), rsDir(dir, r, oldSuffix))
			rsRename(t, rsDir(dir, r, stagedSuffix), rsDir(dir, r, ""))
		}, nil},
		{"absent", func(t *testing.T, _ *Store, dir string, r Role) { rsRemove(t, rsDir(dir, r, "")) }, ErrNoRole},
		{"its own renewal interrupted", func(t *testing.T, s *Store, dir string, r Role) { rsInterrupt(t, s, dir, r) }, ErrRenewalInterrupted},
		{"the other role's renewal interrupted", func(t *testing.T, s *Store, dir string, r Role) { rsInterrupt(t, s, dir, rsOther(r)) }, nil},
		{"the other role's renewal staged", func(t *testing.T, s *Store, _ string, r Role) { rsStage(t, s, rsOther(r)) }, nil},
		{"the other role absent", func(t *testing.T, _ *Store, dir string, r Role) { rsRemove(t, rsDir(dir, rsOther(r), "")) }, nil},
		{"absent, the other role's renewal staged", func(t *testing.T, s *Store, dir string, r Role) {
			rsStage(t, s, rsOther(r))
			rsRemove(t, rsDir(dir, r, ""))
		}, ErrNoRole},
		{"absent, the other role's renewal interrupted", func(t *testing.T, s *Store, dir string, r Role) {
			rsInterrupt(t, s, dir, rsOther(r))
			rsRemove(t, rsDir(dir, r, ""))
		}, ErrNoRole},
		{"the other role's directory readable by other accounts", func(t *testing.T, _ *Store, dir string, r Role) {
			rsChmod(t, rsDir(dir, rsOther(r), ""), 0o755)
		}, nil},
		{"the other role's staged directory a symlink", func(t *testing.T, _ *Store, dir string, r Role) {
			rsSymlink(t, rsDir(dir, rsOther(r), stagedSuffix))
		}, nil},
		{"the store's directory readable by other accounts", func(t *testing.T, _ *Store, dir string, _ Role) { rsChmod(t, dir, 0o755) }, ErrUnsafeMode},
		{"its directory readable by other accounts", func(t *testing.T, _ *Store, dir string, r Role) { rsChmod(t, rsDir(dir, r, ""), 0o755) }, ErrUnsafeMode},
		{"its directory a symlink", func(t *testing.T, _ *Store, dir string, r Role) {
			rsRemove(t, rsDir(dir, r, ""))
			rsSymlink(t, rsDir(dir, r, ""))
		}, ErrUnsafeMode},
		{"its staged directory readable by other accounts", func(t *testing.T, s *Store, dir string, r Role) {
			rsStage(t, s, r)
			rsChmod(t, rsDir(dir, r, stagedSuffix), 0o755)
		}, ErrUnsafeMode},
		{"its old directory readable by other accounts", func(t *testing.T, _ *Store, dir string, r Role) {
			if err := os.Mkdir(rsDir(dir, r, oldSuffix), 0o755); err != nil {
				t.Fatalf("make the role's old directory: %s", rsSentinels(err))
			}
			rsChmod(t, rsDir(dir, r, oldSuffix), 0o755)
		}, ErrUnsafeMode},
	}
	consent := GiveConsent(ConsentConfirmed)
	for _, r := range []Role{Reader, Writer} {
		for _, row := range rows {
			t.Run(r.String()+"/"+row.name, func(t *testing.T) {
				s, dir, ids := enrolBoth(t)
				if row.edit != nil {
					row.edit(t, s, dir, r)
				}
				before := snapshot(t, dir)
				reads := recordReads(s)

				err := s.RoleState(r)

				if got, want := rsSentinels(err), rsSentinels(row.want); got != want {
					t.Errorf("RoleState(%s) is %s; want %s", r, got, want)
				}
				if len(*reads) != 0 {
					t.Errorf("RoleState(%s) read %d files of the store; it stats only", r, len(*reads))
				}
				if !sameFiles(before, snapshot(t, dir)) {
					t.Errorf("RoleState(%s) changed the store", r)
				}
				if err != nil {
					for _, id := range ids {
						if strings.Contains(err.Error(), id.ID().Hex()) {
							t.Errorf("RoleState(%s)'s error names a role ID", r)
						}
					}
				}

				// The opener's own answer, in the same state.
				var openErr error
				if r == Reader {
					_, openErr = s.OpenForRead(rand.Reader, fresh)
				} else {
					_, openErr = s.OpenForWrite(consent, rand.Reader, fresh)
				}
				if got, opener := rsSentinels(err), rsSentinels(openErr); got != opener {
					t.Errorf("RoleState(%s) is %s, and the %s's opener %s; want the opener's answer", r, got, r, opener)
				}
			})
		}
	}

	for _, r := range []Role{0, 3} {
		t.Run(r.String(), func(t *testing.T) {
			s, _, _ := enrolBoth(t)
			reads := recordReads(s)
			err := s.RoleState(r)
			if err == nil || rsSentinels(err) != "another error" {
				t.Errorf("RoleState(%s) is %s; want a refusal of the role, matching no sentinel", r, rsSentinels(err))
			}
			if len(*reads) != 0 {
				t.Errorf("RoleState(%s) read %d files of the store", r, len(*reads))
			}
		})
	}
}

// rsOther is the role r is not.
func rsOther(r Role) Role {
	if r == Reader {
		return Writer
	}
	return Reader
}

// rsDir is r's directory with suffix ("", stagedSuffix or oldSuffix) in the
// store at dir.
func rsDir(dir string, r Role, suffix string) string {
	return filepath.Join(dir, roleDirName(r)+suffix)
}

// rsStage stages an anchor renewal for r, as `device renew` does.
func rsStage(t *testing.T, s *Store, r Role) {
	t.Helper()
	if _, err := s.RenewAnchor(r, rand.Reader, fresh); err != nil {
		t.Fatalf("RenewAnchor(%s): %s", r, rsSentinels(err))
	}
}

// rsInterrupt leaves r's commit interrupted after its first rename: r's
// directory renamed to <role>.old and the staged one not yet in its place.
func rsInterrupt(t *testing.T, s *Store, dir string, r Role) {
	t.Helper()
	rsStage(t, s, r)
	rsRename(t, rsDir(dir, r, ""), rsDir(dir, r, oldSuffix))
}

// rsRename renames from to to.
func rsRename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatalf("rename a directory of the store: %s", rsSentinels(err))
	}
}

// rsRemove removes path and everything under it.
func rsRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("remove a directory of the store: %s", rsSentinels(err))
	}
}

// rsChmod sets path's mode.
func rsChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod a directory of the store: %s", rsSentinels(err))
	}
}

// rsSymlink puts at path a symlink to a real 0700 directory outside the
// store.
func rsSymlink(t *testing.T, path string) {
	t.Helper()
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("make the symlink's target: %s", rsSentinels(err))
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("no symlink on this system: %s", rsSentinels(err))
	}
}

// rsSentinels names what err is, by the sentinels it matches, never by its
// text: "nil", the matching sentinels' names joined by '+', or "another
// error".
func rsSentinels(err error) string {
	if err == nil {
		return "nil"
	}
	var names []string
	for _, s := range []struct {
		name string
		err  error
	}{
		{"ErrNoRole", ErrNoRole},
		{"ErrRenewalInterrupted", ErrRenewalInterrupted},
		{"ErrUnsafeMode", ErrUnsafeMode},
		{"ErrInconsistent", ErrInconsistent},
		{"ErrRenewalStaged", ErrRenewalStaged},
		{"ErrNoConsent", ErrNoConsent},
		{"ErrAnchorExpired", ErrAnchorExpired},
		{"fs.ErrNotExist", fs.ErrNotExist},
		{"fs.ErrPermission", fs.ErrPermission},
	} {
		if errors.Is(err, s.err) {
			names = append(names, s.name)
		}
	}
	if len(names) == 0 {
		return "another error"
	}
	return strings.Join(names, "+")
}
