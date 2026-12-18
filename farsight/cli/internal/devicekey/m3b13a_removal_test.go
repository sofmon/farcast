//go:build unix

package devicekey

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// ADR 0024 M3b.13's groundwork in devicekey (the build spec's §2.6, T0):
// release erases an instance's keys after every cloud delete, through
// OpenForRemoval, which checks only that the store's directory is a real
// one, whatever its mode, and reads no file.

// m3b13aOpenForRemoval is OpenForRemoval(dir), failing the test if it does
// not return within 10 s: an open of a FIFO in the store blocks until a
// writer opens it, so a call that opened one would not return.
func m3b13aOpenForRemoval(t *testing.T, dir string) (*Store, error) {
	t.Helper()
	type result struct {
		s   *Store
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := OpenForRemoval(dir)
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		return r.s, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("OpenForRemoval did not return in 10 s: it opened a file")
		return nil, nil
	}
}

// Over a store holding both roles, at 0700 or at a mode other accounts can
// reach, the store's directory alone or its roles' too, OpenForRemoval gives
// a Store whose RemoveRole and Erase remove the keys, and whose every other
// method still refuses the widened mode before it reads anything.
func TestOpenForRemovalErasesAWidenedStore(t *testing.T) {
	for _, roles := range []bool{false, true} {
		for _, mode := range []fs.FileMode{0o700, 0o755, 0o750, 0o705, 0o777} {
			at := "the store's directory at " + mode.String()
			if roles {
				at = "every directory at " + mode.String()
			}
			_, dir, _ := enrolBoth(t)
			widened := []string{dir}
			if roles {
				widened = append(widened, filepath.Join(dir, "reader"), filepath.Join(dir, "writer"))
			}
			for _, p := range widened {
				if err := os.Chmod(p, mode); err != nil {
					t.Fatal(err)
				}
			}
			s, err := m3b13aOpenForRemoval(t, dir)
			if err != nil {
				t.Fatalf("%s: OpenForRemoval: %v", at, err)
			}
			if mode != 0o700 {
				reads := recordReads(s)
				if _, err := s.OpenForRead(rand.Reader, fresh); !errors.Is(err, ErrUnsafeMode) {
					t.Errorf("%s: its store's OpenForRead = %v; want ErrUnsafeMode", at, err)
				}
				if _, err := s.Roles(); !errors.Is(err, ErrUnsafeMode) {
					t.Errorf("%s: its store's Roles = %v; want ErrUnsafeMode", at, err)
				}
				if _, _, _, err := s.Certificates(Reader); !errors.Is(err, ErrUnsafeMode) {
					t.Errorf("%s: its store's Certificates = %v; want ErrUnsafeMode", at, err)
				}
				if len(*reads) != 0 {
					t.Errorf("%s: the widened store's refused methods read %v", at, *reads)
				}
				s.hooks.readFile = nil
			}
			if err := s.RemoveRole(Writer); err != nil {
				t.Errorf("%s: RemoveRole(Writer): %v", at, err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "writer")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: writer/ is there after RemoveRole(Writer)", at)
			}
			if err := s.Erase(); err != nil {
				t.Errorf("%s: Erase: %v", at, err)
			}
			if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: the store's directory is there after Erase", at)
			}
		}
	}
}

// OpenForRemoval refuses a symbolic link in place of the store's directory,
// to a store or to anything, and a non-directory, as ErrUnsafeMode, and
// touches nothing there or where the link points; a directory that is not
// there is fs.ErrNotExist, wrapped, not ErrUnsafeMode; and no directory
// named is refused, and not as fs.ErrNotExist, which a caller takes as a
// store already erased.
func TestOpenForRemovalRefusesALinkOrANonDirectory(t *testing.T) {
	refused := func(t *testing.T, what, dir string) {
		t.Helper()
		s, err := m3b13aOpenForRemoval(t, dir)
		if !errors.Is(err, ErrUnsafeMode) {
			t.Errorf("%s: OpenForRemoval = %v; want ErrUnsafeMode", what, err)
		}
		if s != nil {
			t.Errorf("%s: a refusal gave a Store", what)
		}
	}
	t.Run("a link to a store", func(t *testing.T) {
		_, dir, _ := enrolBoth(t)
		moved := dir + ".real"
		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, dir); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, moved)
		refused(t, "a link to a store", dir)
		if after := snapshot(t, moved); !sameFiles(before, after) || len(after) == 0 {
			t.Errorf("the link's target changed: %d files before, %d after", len(before), len(after))
		}
		if fi, err := os.Lstat(dir); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("the link is not there as it was: %v", err)
		}
	})
	t.Run("a link to nothing", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "identity")
		if err := os.Symlink(filepath.Join(t.TempDir(), "absent"), dir); err != nil {
			t.Fatal(err)
		}
		refused(t, "a dangling link", dir)
	})
	t.Run("a file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "identity")
		if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		refused(t, "a file", dir)
		if b, err := os.ReadFile(dir); err != nil || string(b) != "x" {
			t.Errorf("the file in the store's place changed: %q, %v", b, err)
		}
	})
	t.Run("a FIFO", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "identity")
		if err := syscall.Mkfifo(dir, 0o600); err != nil {
			t.Fatal(err)
		}
		refused(t, "a FIFO", dir)
	})
	t.Run("nothing there", func(t *testing.T) {
		s, err := m3b13aOpenForRemoval(t, filepath.Join(t.TempDir(), "identity"))
		if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsafeMode) || s != nil {
			t.Errorf("OpenForRemoval of a missing directory = %v, %v; want fs.ErrNotExist alone", s, err)
		}
	})
	t.Run("no directory named", func(t *testing.T) {
		if s, err := m3b13aOpenForRemoval(t, ""); err == nil || errors.Is(err, fs.ErrNotExist) || s != nil {
			t.Errorf("OpenForRemoval of no directory = %v, %v; want a refusal that is not fs.ErrNotExist", s, err)
		}
	})
}

// OpenForRemoval reads no file: over a store in whose every key,
// certificate and enrolment marker a FIFO stands, which an open blocks on,
// it returns, and Erase then removes the store without opening them either.
func TestOpenForRemovalReadsNoFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "identity")
	for _, role := range []string{"reader", "writer", "writer.next"} {
		if err := os.MkdirAll(filepath.Join(dir, role), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{anchorKeyName, anchorCertName, leafKeyName, leafCertName, enrollingName} {
			if err := syscall.Mkfifo(filepath.Join(dir, role, f), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	s, err := m3b13aOpenForRemoval(t, dir)
	if err != nil {
		t.Fatalf("OpenForRemoval: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Erase() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Erase: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Erase did not return in 10 s: it opened a file")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the store's directory is there after Erase: %v", err)
	}
}
