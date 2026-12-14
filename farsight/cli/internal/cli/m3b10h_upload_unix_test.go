//go:build unix

package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// Test 19's rows (fix round 2, N2; fix round 3, H2): a recursive upload
// names what it refuses by the source as typed followed by the entry's
// path under it, never cleaned, before the question, in a terminal: a
// named pipe under exports, ./exports, exports/ or an absolute path to it,
// a link to a directory elsewhere, as exports/pipe, ./exports/pipe,
// exports/pipe or that path's pipe, and nothing printed holds where the
// link leads; a named pipe under
// lnk, a relative link to real, as lnk/pipe; a named pipe under lnk/../dd,
// dd a real directory last, as lnk/../dd/pipe; a directory under lnk this
// process may not read as the walk's open of lnk/locked; and the directory
// lnk leads to, when this process may not read it, as the walk's open of
// lnk. Each is refused as m3b10cUploadRefused, or m3b10hRefusedAtThePath,
// has it.
func TestM3b10hUploadNamesTheSourceAsTypedNotWhereItsLinkLeads(t *testing.T) {
	for _, row := range []struct {
		name string
		// typed is the source as the operator types it, with base the
		// working directory.
		typed func(base string) string
		// named is the path the refusal names.
		named func(base string) string
	}{
		{"exports", func(string) string { return "exports" }, func(string) string { return filepath.Join("exports", "pipe") }},
		{"./exports", func(string) string { return "./exports" }, func(string) string { return "./exports" + string(filepath.Separator) + "pipe" }},
		{"exports/", func(string) string { return "exports" + string(filepath.Separator) }, func(string) string { return filepath.Join("exports", "pipe") }},
		{"exports; typed whole", func(base string) string { return filepath.Join(base, "exports") },
			func(base string) string { return filepath.Join(base, "exports", "pipe") }},
	} {
		t.Run("a named pipe under "+row.name+"; a link to a directory elsewhere", func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
			target := filepath.Join(t.TempDir(), "volumes", "data", "exports")
			m3b10hWrite(t, filepath.Join(target, "a.txt"), "alpha")
			m3b10cFIFO(t, filepath.Join(target, "pipe"))
			resolved, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal("the link's target could not be resolved")
			}
			base := t.TempDir()
			t.Chdir(base)
			m3b10hLink(t, target, "exports")
			before := treeOf(t, r.dir.Path())
			err = withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{row.typed(base), "prod:app/x/"})
			m3b10cUploadRefused(t, "a named pipe under "+row.name, r, err,
				row.named(base)+" is not a regular file; storage cp uploads regular files only", before)
			refused := ""
			if err != nil {
				refused = err.Error()
			}
			for _, said := range []string{refused, r.err.String(), r.out.String()} {
				if strings.Contains(said, target) || strings.Contains(said, resolved) || strings.Contains(said, "volumes") {
					t.Errorf("a named pipe under %s said where the link leads: %s", row.name, printable(said))
				}
			}
		})
	}

	t.Run("a named pipe under a relative link", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		t.Chdir(t.TempDir())
		m3b10hWrite(t, filepath.Join("real", "a.txt"), "alpha")
		m3b10cFIFO(t, filepath.Join("real", "pipe"))
		m3b10hLink(t, "real", "lnk")
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"lnk", "prod:app/x/"})
		m3b10cUploadRefused(t, "a named pipe under lnk", r, err,
			filepath.Join("lnk", "pipe")+" is not a regular file; storage cp uploads regular files only", before)
	})

	t.Run("a named pipe under lnk/../dd; dd a real directory last", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		t.Chdir(t.TempDir())
		src := m3b10hRealLast(t)
		m3b10cFIFO(t, filepath.Join("x", "dd", "pipe"))
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{src, "prod:app/x/"})
		m3b10cUploadRefused(t, "a named pipe under lnk/../dd", r, err,
			src+string(filepath.Separator)+"pipe is not a regular file; storage cp uploads regular files only", before)
	})

	t.Run("the directory a relative link leads to; which it may not read", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("a process run as root reads a directory whatever its mode")
		}
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		t.Chdir(t.TempDir())
		m3b10hWrite(t, filepath.Join("real", "a.txt"), "alpha")
		m3b10hLink(t, "real", "lnk")
		abs, err := filepath.Abs("real")
		if err != nil {
			t.Fatal("the directory's absolute path could not be made")
		}
		if err := os.Chmod(abs, 0); err != nil {
			t.Fatal("the directory's mode could not be set")
		}
		t.Cleanup(func() { _ = os.Chmod(abs, 0o700) })
		before := treeOf(t, r.dir.Path())
		err = withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"lnk", "prod:app/x/"})
		m3b10hRefusedAtThePath(t, "the directory lnk leads to, which it may not read", r, err, "open", "lnk", fs.ErrPermission, before)
	})

	t.Run("a directory it may not read; under a relative link", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("a process run as root reads a directory whatever its mode")
		}
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		t.Chdir(t.TempDir())
		m3b10hWrite(t, filepath.Join("real", "a.txt"), "alpha")
		locked := filepath.Join("real", "locked")
		m3b10hWrite(t, filepath.Join(locked, "z.txt"), "zulu")
		m3b10hLink(t, "real", "lnk")
		abs, err := filepath.Abs(locked)
		if err != nil {
			t.Fatal("the directory's absolute path could not be made")
		}
		if err := os.Chmod(abs, 0); err != nil {
			t.Fatal("the directory's mode could not be set")
		}
		t.Cleanup(func() { _ = os.Chmod(abs, 0o700) })
		before := treeOf(t, r.dir.Path())
		err = withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"lnk", "prod:app/x/"})
		m3b10hRefusedAtThePath(t, "a directory it may not read under lnk", r, err, "open", filepath.Join("lnk", "locked"), fs.ErrPermission, before)
	})
}

// Test 19's row (fix round 3, H2, R3-1): through lnk/../d, d a link last,
// whose lexically cleaned spelling d leads to a directory holding a named
// pipe at a.txt, an upload under --yes, in JSON output, uploads the
// system's x/D1/a.txt, its ten bytes counted, and never opens the pipe: a
// writer waits on it, and is let go only when the test ends.
func TestM3b10hUploadNeverOpensANamedPipeTheWalkDidNotMeet(t *testing.T) {
	t.Chdir(t.TempDir())
	src := m3b10hLinkLast(t, m3b10cFIFO)
	fifo, err := filepath.Abs(filepath.Join("D2", "a.txt"))
	if err != nil {
		t.Fatal("the named pipe's absolute path could not be made")
	}
	opened := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		close(opened)
		_, _ = f.Write([]byte("PIPE"))
		_ = f.Close()
	}()
	t.Cleanup(func() {
		// Let the writer go if nothing opened the pipe to read it.
		if f, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			<-done
			_ = f.Close()
		}
	})
	way := m3b10hWay{"--yes; -o json", false}
	r, err := m3b10hUpload(t, way, src, "prod:app/x/", true, nil)
	m3b10hUploaded(t, "an upload through lnk/../d", way, r, err, "prod:app/x/", "1 file(s), 10 B", 10, "app/x/a.txt", m3b10hPlanned)
	select {
	case <-opened:
		t.Error("the upload opened a named pipe the walk did not meet")
	default:
	}
}

// Test 19's row (fix round 3, H2): a recursive upload over an object that
// exists, of a local file whose name holds an escape, without --force or
// --skip-existing, under --yes, is refused as a usage error, exit 2, with
// the writer resolved once, naming the key as the terminal shows it, its
// escape spelled out, and nothing printed holds a raw escape byte. The
// object is as it was.
func TestM3b10hUploadAlreadyExistsNamesTheKeyAsTheTerminalShowsIt(t *testing.T) {
	setInteractive(t, false)
	r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
	seedData(t, dataSession(t, r.env), map[string][]byte{"app/x/\x1b[2Jx": []byte("first")})
	dir := t.TempDir()
	m3b10hWrite(t, filepath.Join(dir, "\x1b[2Jx"), "second")
	err := withFlags(t, &storageCpCommand{}, "-r", "--yes").Run(t.Context(), r.env, []string{dir, "prod:app/x/"})
	m3b10gRefusal(t, "an upload over an object whose key holds an escape", err,
		`"prod:app/x/\x1b[2Jx" already exists; pass --force to replace it or --skip-existing to leave it`)
	m3b10cOneWriter(t, "an upload over an object whose key holds an escape", r.tokens.Resolutions(), devicekey.ConsentYes, false)
	said := r.out.String() + r.err.String()
	if err != nil {
		said += err.Error()
	}
	if strings.Contains(said, "\x1b") {
		t.Error("an upload over an object whose key holds an escape printed a raw escape byte")
	}
	if got := readStored(t, dataSession(t, r.env), "app/x/\x1b[2Jx"); got != "first" {
		t.Errorf("the object changed under a refusal: %s", printable(fmt.Sprintf("%q", got)))
	}
}
