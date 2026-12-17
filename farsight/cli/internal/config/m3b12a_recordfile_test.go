//go:build unix

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// ADR 0024 M3b.12: CheckInstanceRecordFile refuses anything at an
// instance's metadata.yaml but a regular file, by Lstat, before anything
// opens it: a FIFO, which an open would block on, a symbolic link and a
// directory are ErrUnsafePath, named relative to the config directory; a
// plain file and nothing there pass; and a name that is not one directory
// under instances/ is refused before any path is built from it. Any other
// name ListInstances lists passes, a control character in it included.
func TestCheckInstanceRecordFile(t *testing.T) {
	d := Dir(t.TempDir())
	record := func(name string) string { return filepath.Join(d.instanceDir(name), metadataFile) }
	for _, name := range []string{"plain", "fifo", "link", "dir", "absent", "evil\x1b[2J"} {
		if err := os.MkdirAll(d.instanceDir(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"plain", "evil\x1b[2J"} {
		if err := os.WriteFile(record(name), []byte("name: x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(record("fifo"), 0o600); err != nil {
		t.Skipf("no FIFO on this system: %v", err)
	}
	if err := os.Symlink(record("plain"), record("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(record("dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plain", "absent", "evil\x1b[2J"} {
		if err := d.CheckInstanceRecordFile(name); err != nil {
			t.Errorf("%q: %v; want no refusal", name, err)
		}
	}
	for _, name := range []string{"fifo", "link", "dir"} {
		err := d.CheckInstanceRecordFile(name)
		if !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%s: %v; want ErrUnsafePath", name, err)
			continue
		}
		if want := "instances/" + name + "/metadata.yaml is a symbolic link or not a file of its own"; !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %q; want it to begin %q", name, err, want)
		}
		if strings.Contains(err.Error(), string(d)) {
			t.Errorf("%s: the refusal names the config directory's path", name)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "../plain"} {
		if err := d.CheckInstanceRecordFile(name); err == nil || errors.Is(err, ErrUnsafePath) {
			t.Errorf("%q: %v; want the name refused", name, err)
		}
	}
}
