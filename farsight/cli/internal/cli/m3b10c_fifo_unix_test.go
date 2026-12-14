//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// m3b10cFIFO makes a named pipe at path.
func m3b10cFIFO(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal("a named pipe could not be made")
	}
}

// Test 19's rows (fix round 1, P-1): an upload of what is not a regular
// file is refused before its question, as a usage error, exit 2, naming
// it: a named pipe given as the source, a named pipe in a recursive
// upload's tree, and a link in the tree to a named pipe outside it.
// Nothing is asked or read, nothing resolved, the bucket never called, and
// the tree is as it was. The terminal's answer, were it read, is no.
func TestM3b10cStorageCpUploadRefusesWhatIsNotARegularFile(t *testing.T) {
	for _, row := range []struct {
		name string
		// make lays the source out under root and returns it, whether
		// the upload is recursive, and the path the refusal names.
		make func(t *testing.T, root string) (src string, recursive bool, named string)
	}{
		{"a named pipe as the source", func(t *testing.T, root string) (string, bool, string) {
			pipe := filepath.Join(root, "pipe")
			m3b10cFIFO(t, pipe)
			return pipe, false, pipe
		}},
		{"a named pipe in the tree", func(t *testing.T, root string) (string, bool, string) {
			if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha"), 0o600); err != nil {
				t.Fatal("a local file could not be written")
			}
			pipe := filepath.Join(root, "pipe")
			m3b10cFIFO(t, pipe)
			return root, true, pipe
		}},
		{"a link in the tree to a named pipe outside it", func(t *testing.T, root string) (string, bool, string) {
			pipe := filepath.Join(t.TempDir(), "pipe")
			m3b10cFIFO(t, pipe)
			link := filepath.Join(root, "link")
			if err := os.Symlink(pipe, link); err != nil {
				t.Fatal("the link could not be made")
			}
			return root, true, link
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
			src, recursive, named := row.make(t, t.TempDir())
			var flags []string
			if recursive {
				flags = []string{"-r"}
			}
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{src, "prod:app/x/y"})
			m3b10cUploadRefused(t, row.name, r, err, named+" is not a regular file; storage cp uploads regular files only", before)
		})
	}
}
