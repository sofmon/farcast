package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.10, fix round 2, G3: storage cp's upload checks every key it
// plans before it asks (upload2 N1), and names what it refuses, and what
// fails after the yes, by the source as the operator typed it followed by
// the entry's path under it, never by where a link the source is resolves
// to (upload2 N2). Fix round 3, H2: after the yes it opens the file the
// walk met and sized, whatever a ".." spelled through a link cleans to and
// whatever a link the source is points at by then, and its result counts
// the bytes it streamed (R3-1, R3-2); and a key the instance's own key
// space holds under an application's prefix is refused before anything is
// written, or skipped under --skip-existing (DL-2). Fix round 4, J2: a key
// both key spaces hold is refused in its own words, or skipped (U4-1); the
// refusal of a key the instance's own key space holds names, as its
// remedy, a shell line that removes it, or says the key cannot be typed
// (U4-2); one file to the whole bucket is refused in its own words (T4-3);
// and the held pre-pass's Lists are counted (F4). Fix round 5, K2: that
// refusal's words name the operand without a key (R5-6), and its place
// after the record, its route and the plan is pinned (upload5-3). Fix
// round 6, L2: upload's order, the record, its route and then the plan,
// is pinned by sources the plan refuses (U6-1). No failure message here
// quotes a path: what a command said is shown through printable, and no
// subtest's name holds ',', '(' or ')', which would cut printable's
// redaction of a temporary directory named after it (R5-7).

// m3b10hWrite writes data at path, making the directories it needs.
func m3b10hWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal("a local directory could not be made")
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal("a local file could not be written")
	}
}

// m3b10hLink makes a link at name to target.
func m3b10hLink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal("the link could not be made")
	}
}

// m3b10hRefusedAtThePath fails t unless an upload in r was refused before
// its question by the walk's own error on op, err's *fs.PathError naming
// path, and is: the error's text is op, path and the system's error, and
// nothing was asked or read, nothing resolved, the bucket never called,
// and the tree is as it was.
func m3b10hRefusedAtThePath(t *testing.T, what string, r *m3b10cRig, err error, op, path string, is error, before map[string]string) {
	t.Helper()
	pe, ok := errors.AsType[*fs.PathError](err)
	switch {
	case !ok:
		t.Errorf("%s = %s; want the walk's %s error", what, m3b9dSaid(err), op)
	case pe.Op != op || pe.Path != path || !errors.Is(err, is) || err.Error() != op+" "+path+": "+pe.Err.Error():
		t.Errorf("%s = %s; want %s of %s, %v", what, m3b9dSaid(err), op, printable(path), is)
	}
	if r.answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Upload ") {
		t.Errorf("%s asked, or read %d answer bytes; want neither: stderr %q", what, r.answers.bytesRead(), printable(r.err.String()))
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got := r.cloud.seen(); len(got) != 0 {
		t.Errorf("%s called the bucket: %v", what, got)
	}
	sameTree(t, what, before, treeOf(t, r.dir.Path()))
}

// Test 19's rows (fix round 2, N1): a recursive upload whose first and last
// keys, as the walk orders them, are valid and whose key between them is
// not, one 32 segments deep under 29 nested directories and one 1029 bytes
// long, is refused before its question, in a terminal and under --yes
// alike, in msgUploadInvalidKey's words naming that key, as a usage error,
// exit 2: no answer byte is read, nothing resolved, the bucket never
// called, keys.yaml not created, and the tree is as it was.
func TestM3b10hUploadChecksEveryPlannedKeyBeforeItAsks(t *testing.T) {
	long := "app/" + strings.Repeat("p", 1010)
	for _, row := range []struct {
		name string
		// tree lays the source out under root.
		tree func(t *testing.T, root string)
		dst  string
		want string
	}{
		{
			name: "a key 32 segments deep",
			tree: func(t *testing.T, root string) {
				m3b10hWrite(t, filepath.Join(root, "a.txt"), "alpha")
				m3b10hWrite(t, filepath.Join(root, strings.Repeat("d"+string(filepath.Separator), 29)+"f.txt"), "deep")
				m3b10hWrite(t, filepath.Join(root, "z.txt"), "zulu")
			},
			dst: "prod:app/x/",
			want: "refusing to upload to prod:app/x/" + strings.Repeat("d/", 29) + "f.txt" +
				`: datasphere: invalid object key: must have at most 30 "/"-separated segments, got 32; nothing was opened`,
		},
		{
			name: "a key of 1029 bytes",
			tree: func(t *testing.T, root string) {
				m3b10hWrite(t, filepath.Join(root, "a.txt"), "alpha")
				m3b10hWrite(t, filepath.Join(root, "bbbbbbbbbb.txt"), "bravo")
				m3b10hWrite(t, filepath.Join(root, "c.txt"), "charlie")
			},
			dst: "prod:" + long + "/",
			want: "refusing to upload to prod:" + long + "/bbbbbbbbbb.txt" +
				": datasphere: invalid object key: must be at most 1024 bytes, got 1029; nothing was opened",
		},
	} {
		for _, asked := range []bool{true, false} {
			how := "--yes"
			if asked {
				how = "a terminal"
			}
			t.Run(row.name+"; "+how, func(t *testing.T) {
				setInteractive(t, asked)
				r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("y\n"))
				flags := []string{"-r"}
				if !asked {
					flags = append(flags, "--yes")
				}
				src := t.TempDir()
				row.tree(t, src)
				before := treeOf(t, r.dir.Path())
				err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{src, row.dst})
				m3b10cUploadRefused(t, "an upload whose middle key is invalid, "+how, r, err, row.want, before)
				if _, err := os.Stat(r.dir.InstanceKeyringPath("prod")); err == nil {
					t.Error("an upload whose middle key is invalid created keys.yaml")
				}
			})
		}
	}
}

// Test 19's rows (fix round 2, N2): through a source typed as a relative
// link, lnk to real, a link to a directory inside the tree is refused as
// lnk/self in msgLinkToADirectory's words, and a link that leads nowhere as
// the walk's stat of lnk/dangling, before the question, in a terminal; and
// after a terminal's yes, with prod's keyring here (fixtureKeyringHere), a
// planned file a directory by the time it is read, under a source typed as
// a relative link, exports, to a directory elsewhere, fails as "upload
// exports/a.txt: …", read at exports/a.txt, naming nothing of where the
// link leads, with the writer resolved once, after the answer.
func TestM3b10hUploadNamesTheSourceAsTyped(t *testing.T) {
	t.Run("a link to a directory inside the tree; under a relative link", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		base := t.TempDir()
		t.Chdir(base)
		m3b10hWrite(t, filepath.Join("real", "a.txt"), "alpha")
		m3b10hLink(t, ".", filepath.Join("real", "self"))
		m3b10hLink(t, "real", "lnk")
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"lnk", "prod:app/x/"})
		m3b10cUploadRefused(t, "a link to a directory under lnk", r, err,
			filepath.Join("lnk", "self")+" is a link to a directory; storage cp -r does not follow it", before)
	})

	t.Run("a link that leads nowhere; under a relative link", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("n\n"))
		base := t.TempDir()
		t.Chdir(base)
		m3b10hWrite(t, filepath.Join("real", "a.txt"), "alpha")
		m3b10hLink(t, "nowhere", filepath.Join("real", "dangling"))
		m3b10hLink(t, "real", "lnk")
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"lnk", "prod:app/x/"})
		m3b10hRefusedAtThePath(t, "a link that leads nowhere under lnk", r, err, "stat", filepath.Join("lnk", "dangling"), fs.ErrNotExist, before)
	})

	t.Run("a planned file a directory by the time it is read", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("y\n")
		r := newM3b10cRig(t, output.ModeHuman, answers)
		fixtureKeyringHere(t, r.dir, "prod")
		target := filepath.Join(t.TempDir(), "volumes", "data", "exports")
		m3b10hWrite(t, filepath.Join(target, "a.txt"), "alpha")
		work := t.TempDir()
		t.Chdir(work)
		m3b10hLink(t, target, "exports")
		answers.at = func() {
			if err := os.Remove(filepath.Join(target, "a.txt")); err != nil {
				t.Error("the planned file could not be removed")
			}
			if err := os.Mkdir(filepath.Join(target, "a.txt"), 0o700); err != nil {
				t.Error("a directory could not be made in its place")
			}
		}
		err := withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"exports", "prod:app/x/"})
		said := ""
		if err != nil {
			said = err.Error()
		}
		typed := filepath.Join("exports", "a.txt")
		if err == nil || exitCodeOf(err) != 1 || !strings.HasPrefix(said, "upload "+typed+": ") ||
			!strings.Contains(said, "read "+typed+": ") || strings.Contains(said, "volumes") {
			t.Errorf("an upload whose file became a directory = %s (exit %d); want exit 1, \"upload %s: …\" read at %s, "+
				"naming nothing of where the link leads", m3b9dSaid(err), exitCodeOf(err), typed, typed)
		}
		if answers.bytesRead() == 0 {
			t.Error("the upload read no answer")
		}
		m3b10cOneWriter(t, "an upload whose file became a directory", r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
	})
}

// m3b10hPlanned is a.txt's ten bytes where the walk meets it, and
// m3b10hElsewhere the three bytes of the file a lexically cleaned or
// repointed spelling would open instead.
const (
	m3b10hPlanned   = "AAAAAAAAAA"
	m3b10hElsewhere = "BBB"
)

// m3b10hLinkLast lays out, in the working directory, lnk a link to x/y,
// x/D1/a.txt holding m3b10hPlanned, x/d a link to D1, and d a link to D2,
// with d2 laying D2/a.txt out at the path it is given, or nothing there
// when d2 is nil. It returns the source lnk/../d, which the system
// resolves to x/D1 and which, cleaned lexically, is d, so D2.
func m3b10hLinkLast(t *testing.T, d2 func(t *testing.T, path string)) string {
	t.Helper()
	m3b10hWrite(t, filepath.Join("x", "y", "keep"), "")
	m3b10hLink(t, filepath.Join("x", "y"), "lnk")
	m3b10hWrite(t, filepath.Join("x", "D1", "a.txt"), m3b10hPlanned)
	m3b10hLink(t, "D1", filepath.Join("x", "d"))
	if err := os.Mkdir("D2", 0o700); err != nil {
		t.Fatal("a local directory could not be made")
	}
	if d2 != nil {
		d2(t, filepath.Join("D2", "a.txt"))
	}
	m3b10hLink(t, "D2", "d")
	return "lnk" + string(filepath.Separator) + ".." + string(filepath.Separator) + "d"
}

// m3b10hRealLast lays out, in the working directory, lnk a link to x/y,
// x/dd/a.txt holding m3b10hPlanned, and dd/a.txt holding m3b10hElsewhere.
// It returns the source lnk/../dd, which the system resolves to x/dd and
// which, cleaned lexically, is dd.
func m3b10hRealLast(t *testing.T) string {
	t.Helper()
	m3b10hWrite(t, filepath.Join("x", "y", "keep"), "")
	m3b10hLink(t, filepath.Join("x", "y"), "lnk")
	m3b10hWrite(t, filepath.Join("x", "dd", "a.txt"), m3b10hPlanned)
	m3b10hWrite(t, filepath.Join("dd", "a.txt"), m3b10hElsewhere)
	return "lnk" + string(filepath.Separator) + ".." + string(filepath.Separator) + "dd"
}

// m3b10hRepoint makes the link at name lead to target instead.
func m3b10hRepoint(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Remove(name); err != nil {
		t.Error("the link could not be removed")
		return
	}
	if err := os.Symlink(target, name); err != nil {
		t.Error("the link could not be made again")
	}
}

// m3b10hWay is one way an upload is consented to: in a terminal answered
// y, in human output, or under --yes, in JSON output.
type m3b10hWay struct {
	name  string
	asked bool
}

var m3b10hWays = []m3b10hWay{{"a terminal answered y", true}, {"--yes; -o json", false}}

// m3b10hUpload runs storage cp src dst, -r when recursive, in a fresh
// m3b10c rig with prod's keyring here (fixtureKeyringHere), in way. at,
// when not nil, is called once after the plan and before any file is
// opened: in a terminal before the answer is read, and under --yes as the
// writer's token source is resolved.
func m3b10hUpload(t *testing.T, way m3b10hWay, src, dst string, recursive bool, at func()) (*m3b10cRig, error) {
	t.Helper()
	setInteractive(t, way.asked)
	mode, answers := output.ModeJSON, newM3b10cAnswers("")
	if way.asked {
		mode, answers = output.ModeHuman, newM3b10cAnswers("y\n")
		answers.at = at
	}
	r := newM3b10cRig(t, mode, answers)
	fixtureKeyringHere(t, r.dir, "prod")
	if !way.asked && at != nil {
		prev := storageTokensDefault
		storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
			if src.Kind() == sourceWriter && at != nil {
				hook := at
				at = nil
				hook()
			}
			return prev(src)
		}
		t.Cleanup(func() { storageTokensDefault = prev })
	}
	var flags []string
	if recursive {
		flags = append(flags, "-r")
	}
	if !way.asked {
		flags = append(flags, "--yes")
	}
	return r, withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{src, dst})
}

// m3b10hUploaded fails t unless the upload in r, run in way to dst,
// succeeded with one object and size bytes counted, and the bucket holds
// want at key, exactly. In a terminal the question names summary, once,
// and stdout is the result's line, naming size; under --yes nothing is
// asked and the JSON result's bytes are size, exactly.
func m3b10hUploaded(t *testing.T, what string, way m3b10hWay, r *m3b10cRig, err error, dst, summary string, size int64, key, want string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %s\n%s", what, m3b9dSaid(err), printable(r.err.String()))
	}
	if way.asked {
		question := m3b10cCpQuestion(summary, dst, "prod") + " [y/N]: "
		if strings.Count(r.err.String(), question) != 1 {
			t.Errorf("%s asked %s; want the question once, naming %s", what, printable(fmt.Sprintf("%q", r.err.String())), summary)
		}
		if line := fmt.Sprintf("✓ uploaded 1 object(s) (%d B)\n", size); r.out.String() != line {
			t.Errorf("%s reported %s; want %q", what, printable(fmt.Sprintf("%q", r.out.String())), line)
		}
	} else {
		if r.answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Upload ") {
			t.Errorf("%s asked, or read %d answer bytes; want neither", what, r.answers.bytesRead())
		}
		var got storageCpResult
		if err := json.Unmarshal(r.out.Bytes(), &got); err != nil {
			t.Fatalf("%s printed %s, which is not JSON", what, printable(fmt.Sprintf("%q", r.out.String())))
		}
		if got.Objects != 1 || got.Bytes != size {
			t.Errorf("%s reported %d object(s) and %d bytes; want 1 and %d", what, got.Objects, got.Bytes, size)
		}
	}
	if got := string(m3b10cStreamed(t, r.env, key)); got != want {
		t.Errorf("%s stored %s at %s; want %s", what, printable(fmt.Sprintf("%q", got)), key, printable(fmt.Sprintf("%q", want)))
	}
}

// Test 19's rows (fix round 3, H2, R3-1 and R3-2): an upload streams the
// file the walk met and sized, in a terminal answered y and under --yes
// alike. Through lnk/../d, d a link last, the system's x/D1 is uploaded,
// whether d, the lexically cleaned spelling, leads to a directory holding
// another a.txt or to one holding none; through lnk/../dd, dd a real
// directory last, x/dd is. A link the source is, a directory's with -r
// and a file's without, repointed after the plan and before any file is
// opened, uploads what it led to when the plan was made. A planned file
// grown in that window is uploaded as it then is, and the result counts
// its new size. In a terminal, in human output, each row checks that the
// question names the plan's summary once and that stdout is the result's
// line; under --yes, in JSON output, that nothing is asked and the result's
// bytes; and in both, what the bucket holds, exactly.
func TestM3b10hUploadOpensWhatTheWalkMet(t *testing.T) {
	grown := m3b10hPlanned + strings.Repeat("G", 15)
	for _, row := range []struct {
		name string
		// lay lays the source out in the working directory and returns
		// it, the destination, whether the upload is recursive, and what
		// is done after the plan and before any file is opened.
		lay       func(t *testing.T) (src, dst string, recursive bool, at func())
		summary   string
		size      int64
		key, want string
	}{
		{
			name: "lnk/../d; d a link last; the cleaned d holding another a.txt",
			lay: func(t *testing.T) (string, string, bool, func()) {
				return m3b10hLinkLast(t, func(t *testing.T, path string) { m3b10hWrite(t, path, m3b10hElsewhere) }), "prod:app/x/", true, nil
			},
			summary: "1 file(s), 10 B", size: 10, key: "app/x/a.txt", want: m3b10hPlanned,
		},
		{
			name: "lnk/../d; d a link last; the cleaned d holding no a.txt",
			lay: func(t *testing.T) (string, string, bool, func()) {
				return m3b10hLinkLast(t, nil), "prod:app/x/", true, nil
			},
			summary: "1 file(s), 10 B", size: 10, key: "app/x/a.txt", want: m3b10hPlanned,
		},
		{
			name: "lnk/../dd; dd a real directory last",
			lay: func(t *testing.T) (string, string, bool, func()) {
				return m3b10hRealLast(t), "prod:app/x/", true, nil
			},
			summary: "1 file(s), 10 B", size: 10, key: "app/x/a.txt", want: m3b10hPlanned,
		},
		{
			name: "a link to a directory; repointed after the plan",
			lay: func(t *testing.T) (string, string, bool, func()) {
				m3b10hWrite(t, filepath.Join("v1", "a.txt"), m3b10hPlanned)
				m3b10hWrite(t, filepath.Join("v2", "a.txt"), m3b10hElsewhere)
				m3b10hLink(t, "v1", "current")
				return "current", "prod:app/x/", true, func() { m3b10hRepoint(t, "v2", "current") }
			},
			summary: "1 file(s), 10 B", size: 10, key: "app/x/a.txt", want: m3b10hPlanned,
		},
		{
			name: "a link to a file; repointed after the plan",
			lay: func(t *testing.T) (string, string, bool, func()) {
				m3b10hWrite(t, "v1.txt", m3b10hPlanned)
				m3b10hWrite(t, "v2.txt", m3b10hElsewhere)
				m3b10hLink(t, "v1.txt", "current.txt")
				return "current.txt", "prod:app/x/a.txt", false, func() { m3b10hRepoint(t, "v2.txt", "current.txt") }
			},
			summary: "1 file(s), 10 B", size: 10, key: "app/x/a.txt", want: m3b10hPlanned,
		},
		{
			name: "a planned file grown after the plan; -r",
			lay: func(t *testing.T) (string, string, bool, func()) {
				m3b10hWrite(t, filepath.Join("v1", "a.txt"), m3b10hPlanned)
				return "v1", "prod:app/x/", true, func() { m3b10hWrite(t, filepath.Join("v1", "a.txt"), grown) }
			},
			summary: "1 file(s), 10 B", size: int64(len(grown)), key: "app/x/a.txt", want: grown,
		},
		{
			name: "a planned file grown after the plan; one file",
			lay: func(t *testing.T) (string, string, bool, func()) {
				m3b10hWrite(t, "a.txt", m3b10hPlanned)
				return "a.txt", "prod:app/x/a.txt", false, func() { m3b10hWrite(t, "a.txt", grown) }
			},
			summary: "1 file(s), 10 B", size: int64(len(grown)), key: "app/x/a.txt", want: grown,
		},
	} {
		for _, way := range m3b10hWays {
			t.Run(row.name+"; "+way.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				src, dst, recursive, at := row.lay(t)
				r, err := m3b10hUpload(t, way, src, dst, recursive, at)
				m3b10hUploaded(t, row.name, way, r, err, dst, row.summary, row.size, row.key, row.want)
			})
		}
	}
}

// Test 19's rows (fix round 3, H2): a planned file removed after the plan,
// in a terminal before the answer is read and under --yes as the writer's
// token source is resolved, fails its open, exit 1, as the open's own
// error naming the file as typed: exports/a.txt under -r of exports, a relative link to a directory
// elsewhere, and exports.txt, a relative link to a file elsewhere, given
// alone. Nothing printed holds where the link leads: not the directory,
// not its resolved form, not "volumes", not "/private". Nothing is
// written.
func TestM3b10hUploadOpenThatFailsAfterTheYesNamesTheSourceAsTyped(t *testing.T) {
	for _, row := range []struct {
		name string
		// link is the link's name, and file the planned file's under the
		// link's target directory, which is the link's target when
		// recursive is false.
		link, file string
		recursive  bool
		dst, typed string
	}{
		{"-r of a link to a directory", "exports", "a.txt", true, "prod:app/x/", filepath.Join("exports", "a.txt")},
		{"a link to a file", "exports.txt", "a.txt", false, "prod:app/x/a.txt", "exports.txt"},
	} {
		for _, way := range m3b10hWays {
			t.Run(row.name+"; "+way.name, func(t *testing.T) {
				target := filepath.Join(t.TempDir(), "volumes", "data", "exports")
				m3b10hWrite(t, filepath.Join(target, row.file), "alpha")
				resolved, err := filepath.EvalSymlinks(target)
				if err != nil {
					t.Fatal("the link's target could not be resolved")
				}
				t.Chdir(t.TempDir())
				linked := target
				if !row.recursive {
					linked = filepath.Join(target, row.file)
				}
				m3b10hLink(t, linked, row.link)
				r, err := m3b10hUpload(t, way, row.link, row.dst, row.recursive, func() {
					if err := os.Remove(filepath.Join(target, row.file)); err != nil {
						t.Error("the planned file could not be removed")
					}
				})
				m3b10hOpenFailed(t, row.name, r, err, row.typed, target, resolved)
			})
		}
	}
}

// m3b10hOpenFailed fails t unless err, of an upload in r, is the open's
// own error, exit 1, naming typed, not found; nothing printed holds
// target, resolved, "volumes" or "/private"; and nothing was written.
func m3b10hOpenFailed(t *testing.T, what string, r *m3b10cRig, err error, typed, target, resolved string) {
	t.Helper()
	pe, ok := errors.AsType[*fs.PathError](err)
	switch {
	case !ok:
		t.Errorf("%s = %s; want the open's own error", what, m3b9dSaid(err))
	case pe.Op != "open" || pe.Path != typed || !errors.Is(err, fs.ErrNotExist) || err.Error() != "open "+typed+": "+pe.Err.Error() ||
		exitCodeOf(err) != 1:
		t.Errorf("%s = %s (exit %d); want exit 1, the open of %s, not found", what, m3b9dSaid(err), exitCodeOf(err), typed)
	}
	said := r.out.String() + r.err.String()
	if err != nil {
		said += err.Error()
	}
	for _, part := range []string{target, resolved, "volumes", "/private"} {
		if strings.Contains(said, part) {
			t.Errorf("%s said where the link leads: %s", what, printable(fmt.Sprintf("%q", said)))
			break
		}
	}
	if n := r.cloud.putStreams + r.cloud.puts; n != 0 {
		t.Errorf("%s wrote %d object(s); want none", what, n)
	}
}

// m3b10hHeldElsewhere is the refusal of an upload to m3b10dLegacy that the
// instance's own key space holds under alpha's prefix, word for word.
const m3b10hHeldElsewhere = "refusing to upload to prod:app/demo/alpha/legacy: the instance's own key space holds it already, " +
	"and this upload would write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. " +
	"Download it if it is wanted, then remove it with farcast storage rm prod:app/demo/alpha/legacy"

// m3b10hHeldTwice is the refusal of an upload to m3b10dLegacy that both the
// instance's own key space and alpha's scope hold, word for word.
const m3b10hHeldTwice = "refusing to upload to prod:app/demo/alpha/legacy: the instance's own key space and scope app-demo-alpha " +
	"both hold it already, and an upload writes only scope app-demo-alpha's copy; nothing was uploaded. " +
	"Neither copy can be downloaded or removed apart: storage rm of the key deletes both"

// m3b10hHeldRig is rekeyInstance's "prod" as newM3b10fRig builds it, its
// stdin answers, with "master copy" at m3b10dLegacy through the instance's
// own key space when own, and "scope copy" there through alpha's scope
// when scoped.
func m3b10hHeldRig(t *testing.T, answers *m3b10cAnswers, own, scoped bool) *m3b10dRekeyRig {
	t.Helper()
	env, out, dir, f, k := rekeyInstance(t)
	errb, ok := env.Err.(*bytes.Buffer)
	if !ok {
		t.Fatal("the env's stderr is not a buffer")
	}
	env.In = answers
	r := &m3b10dRekeyRig{
		m3b10dRig: &m3b10dRig{
			env: env, out: out, err: errb, dir: dir, answers: answers,
			cloud:  m3b10dCloudFor(t, dir, "prod", f, answers.bytesRead),
			tokens: m3b10dTokensFor(t, answers.bytesRead, nil),
		},
		f: f, master: k,
	}
	if own {
		m3b10dCopies(t, r, false)
	}
	if scoped {
		if err := m3b10dSpaceStore(t, r.dir, r.f, "app-demo-alpha").Write(t.Context(), m3b10dLegacy, []byte("scope copy")); err != nil {
			stepFailed(t, "scope.Write", err)
		}
	}
	return r
}

// m3b10hNoSecondCopy fails t unless, in r, nothing was written, the
// instance's own key space still holds "master copy" at m3b10dLegacy, alpha's
// scope holds nothing there and nothing at app/demo/alpha/a.txt, and a
// recursive download of the bucket then succeeds, writing the own copy.
func m3b10hNoSecondCopy(t *testing.T, what string, r *m3b10dRekeyRig) {
	t.Helper()
	if got := r.cloud.ops("PutStream"); len(got) != 0 || len(r.cloud.ops("Put")) != 0 {
		t.Errorf("%s wrote: %v", what, r.cloud.seen())
	}
	if got, ok := m3b10dHeld(t, r, "", m3b10dLegacy); !ok || got != "master copy" {
		t.Errorf("%s left the instance's own copy as %s (held %v); want \"master copy\"", what, printable(fmt.Sprintf("%q", got)), ok)
	}
	for _, key := range []string{m3b10dLegacy, "app/demo/alpha/a.txt"} {
		if _, ok := m3b10dHeld(t, r, "app-demo-alpha", key); ok {
			t.Errorf("%s left alpha's scope holding %s", what, key)
		}
	}
	m3b10hDownloadsTheBucket(t, what, r, map[string]string{m3b10dLegacy: "master copy"})
}

// m3b10hDownloadsTheBucket fails t unless cp -r of the bucket into a fresh
// directory, after what, succeeds and writes, among its files, each of want
// at its key with its bytes.
func m3b10hDownloadsTheBucket(t *testing.T, what string, r *m3b10dRekeyRig, want map[string]string) {
	t.Helper()
	r.out.Reset()
	dst := filepath.Join(t.TempDir(), "backup")
	if err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:", dst}); err != nil {
		t.Errorf("cp -r of the bucket after %s: %s", what, m3b9dSaid(err))
		return
	}
	got := m3b10fFiles(t, dst)
	for key, data := range want {
		if got[key] != data {
			t.Errorf("cp -r of the bucket after %s wrote %s at %s; want %s", what, printable(fmt.Sprintf("%q", got[key])), key,
				printable(fmt.Sprintf("%q", data)))
		}
	}
}

// Test 19's rows (fix round 3, H2, DL-2): an upload never leaves a second
// copy of a key. With the instance's own copy alone at m3b10dLegacy, under
// alpha's prefix, an upload of one file to that key, under --yes and with
// --force too, and in a terminal answered y, is refused in
// msgUploadHeldElsewhere's words as a usage error, exit 2, after the
// writer's open, which in a terminal comes after the answer; and so is -r
// of a directory whose second file maps to the key, before its first file
// is written. In each nothing is written, the own copy is as it was,
// alpha's scope holds nothing there, and cp -r of the bucket then
// downloads the own copy. A key holding an escape is named as the terminal
// shows it, the remedy is msgRmRemedyUntypable's words, and nothing printed
// holds a raw escape byte.
// Under --skip-existing the key is skipped and counted, the other file is
// written, and cp -r of the bucket then downloads both. The controls:
// alpha's scope holding the key alone gives "already exists" as before,
// its copy as it was; and neither key space holding it uploads through
// alpha's scope, after which cp -r of the bucket downloads it.
func TestM3b10hUploadRefusesASecondCopyOfAKey(t *testing.T) {
	for _, row := range []struct {
		name  string
		flags []string
	}{
		{"--yes", []string{"--yes"}},
		{"--yes --force", []string{"--yes", "--force"}},
	} {
		t.Run("one file; "+row.name, func(t *testing.T) {
			r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, false)
			src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
			err := withFlags(t, &storageCpCommand{}, row.flags...).Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
			m3b10gRefusal(t, "an upload over the instance's own copy, "+row.name, err, m3b10hHeldElsewhere)
			m3b10cOneWriter(t, "an upload over the instance's own copy, "+row.name, r.tokens.Resolutions(), devicekey.ConsentYes, false)
			if got := r.cloud.ops("List"); len(got) == 0 {
				t.Errorf("an upload over the instance's own copy, %s, asked nothing of the bucket", row.name)
			}
			m3b10hNoSecondCopy(t, "an upload over the instance's own copy, "+row.name, r)
		})
	}

	t.Run("one file; a terminal answered y", func(t *testing.T) {
		setInteractive(t, true)
		answers := newM3b10cAnswers("y\n")
		r := m3b10hHeldRig(t, answers, true, false)
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}).Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
		m3b10gRefusal(t, "an upload over the instance's own copy, asked", err, m3b10hHeldElsewhere)
		question := m3b10cCpQuestion("1 file(s), 8 B", "prod:"+m3b10dLegacy, "prod") + " [y/N]: "
		if strings.Count(r.err.String(), question) != 1 || answers.bytesRead() == 0 {
			t.Errorf("an upload over the instance's own copy asked %s and read %d answer bytes; want the question once, answered",
				printable(fmt.Sprintf("%q", r.err.String())), answers.bytesRead())
		}
		m3b10cOneWriter(t, "an upload over the instance's own copy, asked", r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
		m3b10dOnTheWriter(t, "an upload over the instance's own copy, asked", r.cloud, "List", len(r.cloud.ops("List")), true)
		if len(r.cloud.ops("List")) == 0 {
			t.Error("an upload over the instance's own copy, asked, asked nothing of the bucket after the answer")
		}
		m3b10hNoSecondCopy(t, "an upload over the instance's own copy, asked", r)
	})

	t.Run("one file; a key holding an escape", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), false, false)
		const key = "app/demo/alpha/\x1b[2Jx"
		if err := m3b10dSpaceStore(t, r.dir, r.f, "").Write(t.Context(), key, []byte("master copy")); err != nil {
			stepFailed(t, "master.Write", err)
		}
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:" + key})
		m3b10gRefusal(t, "an upload over the instance's own copy of a key holding an escape", err,
			`refusing to upload to "prod:app/demo/alpha/\x1b[2Jx": the instance's own key space holds it already, `+
				"and this upload would write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. "+
				"Download it if it is wanted, then remove it with farcast storage rm; its key holds a character a shell line cannot show as it is")
		said := r.out.String() + r.err.String()
		if err != nil {
			said += err.Error()
		}
		if strings.Contains(said, "\x1b") {
			t.Error("an upload over the instance's own copy of a key holding an escape printed a raw escape byte")
		}
		if _, ok := m3b10dHeld(t, r, "app-demo-alpha", key); ok {
			t.Error("an upload over the instance's own copy of a key holding an escape wrote a second copy in alpha's scope")
		}
	})

	t.Run("-r; the key the second file", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, false)
		dir := t.TempDir()
		m3b10hWrite(t, filepath.Join(dir, "a.txt"), "alpha!")
		m3b10hWrite(t, filepath.Join(dir, "legacy"), "uploaded")
		err := withFlags(t, &storageCpCommand{}, "-r", "--yes").Run(t.Context(), r.env, []string{dir, "prod:app/demo/alpha/"})
		m3b10gRefusal(t, "-r over the instance's own copy", err, m3b10hHeldElsewhere)
		m3b10hNoSecondCopy(t, "-r over the instance's own copy", r)
	})

	t.Run("-r --skip-existing", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, false)
		dir := t.TempDir()
		m3b10hWrite(t, filepath.Join(dir, "a.txt"), "alpha!")
		m3b10hWrite(t, filepath.Join(dir, "legacy"), "uploaded")
		err := withFlags(t, &storageCpCommand{}, "-r", "--yes", "--skip-existing").Run(t.Context(), r.env, []string{dir, "prod:app/demo/alpha/"})
		if err != nil {
			t.Fatalf("-r --skip-existing over the instance's own copy: %s", m3b9dSaid(err))
		}
		if want := "✓ uploaded 1 object(s) (6 B), skipped 1\n"; r.out.String() != want {
			t.Errorf("-r --skip-existing reported %s; want %q", printable(fmt.Sprintf("%q", r.out.String())), want)
		}
		if got := r.cloud.ops("PutStream"); len(got) != 1 {
			t.Errorf("-r --skip-existing made %d streamed writes; want 1", len(got))
		}
		if got, ok := m3b10dHeld(t, r, "app-demo-alpha", "app/demo/alpha/a.txt"); !ok || got != "alpha!" {
			t.Errorf("-r --skip-existing stored %s at a.txt (held %v); want \"alpha!\"", printable(fmt.Sprintf("%q", got)), ok)
		}
		if _, ok := m3b10dHeld(t, r, "app-demo-alpha", m3b10dLegacy); ok {
			t.Error("-r --skip-existing wrote a second copy of the key in alpha's scope")
		}
		if got, ok := m3b10dHeld(t, r, "", m3b10dLegacy); !ok || got != "master copy" {
			t.Errorf("-r --skip-existing left the instance's own copy as %s (held %v)", printable(fmt.Sprintf("%q", got)), ok)
		}
		m3b10hDownloadsTheBucket(t, "-r --skip-existing", r, map[string]string{m3b10dLegacy: "master copy", "app/demo/alpha/a.txt": "alpha!"})
	})

	t.Run("alpha's scope holding the key alone", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), false, true)
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
		m3b10gRefusal(t, "an upload over alpha's copy", err,
			"prod:app/demo/alpha/legacy already exists; pass --force to replace it or --skip-existing to leave it")
		if got, ok := m3b10dHeld(t, r, "app-demo-alpha", m3b10dLegacy); !ok || got != "scope copy" {
			t.Errorf("an upload over alpha's copy left it as %s (held %v)", printable(fmt.Sprintf("%q", got)), ok)
		}
	})

	t.Run("neither key space holding the key", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), false, false)
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
		if err != nil {
			t.Fatalf("an upload of a key no key space holds: %s", m3b9dSaid(err))
		}
		if got, ok := m3b10dHeld(t, r, "app-demo-alpha", m3b10dLegacy); !ok || got != "uploaded" {
			t.Errorf("an upload of a key no key space holds stored %s in alpha's scope (held %v)", printable(fmt.Sprintf("%q", got)), ok)
		}
		if _, ok := m3b10dHeld(t, r, "", m3b10dLegacy); ok {
			t.Error("an upload of a key no key space holds wrote it in the instance's own key space")
		}
		m3b10hDownloadsTheBucket(t, "an upload of a key no key space holds", r, map[string]string{m3b10dLegacy: "uploaded"})
	})
}

// m3b10hBothCopies fails t unless, in r, the instance's own key space still
// holds "master copy" at key and alpha's scope "scope copy".
func m3b10hBothCopies(t *testing.T, what string, r *m3b10dRekeyRig, key string) {
	t.Helper()
	for _, c := range []struct{ scope, want string }{{"", "master copy"}, {"app-demo-alpha", "scope copy"}} {
		if got, ok := m3b10dHeld(t, r, c.scope, key); !ok || got != c.want {
			t.Errorf("%s left %s's copy as %s (held %v); want %q", what, keySpaceName(c.scope), printable(fmt.Sprintf("%q", got)), ok, c.want)
		}
	}
}

// m3b10hNoWrite fails t unless r's bucket saw no Put and no PutStream.
func m3b10hNoWrite(t *testing.T, what string, r *m3b10dRekeyRig) {
	t.Helper()
	if len(r.cloud.ops("PutStream")) != 0 || len(r.cloud.ops("Put")) != 0 {
		t.Errorf("%s wrote: %v", what, r.cloud.seen())
	}
}

// Test 19's rows (fix round 4, J2, U4-1): an upload of a key both the
// instance's own key space and alpha's scope hold. Under --yes, and with
// --force too, one file to m3b10dLegacy is refused in msgUploadHeldTwice's
// words as a usage error, exit 2, after one resolution, the writer's, with
// --yes's consent, and exactly 1 + 1 Lists, each on the writer's session,
// with nothing written and both copies as they were. In a terminal
// answered y, without and with --force, stderr is the question, once, and
// nothing else, and then comes the same refusal, the writer resolved after
// the answer with the answer's consent and the same 1 + 1 Lists each made
// on its session after the answer, with nothing written and both copies as
// they were. Under --yes --skip-existing the key is skipped and counted,
// "✓ uploaded 0 object(s), skipped 1", after exactly 1 + 1 + 0 Lists on the
// writer's session, with nothing written and both copies as they were. -r
// of a directory whose other file, a.txt, maps under alpha's prefix is,
// without --skip-existing, the same refusal after exactly 2 + 1 Lists on
// the writer's session, with nothing written and a.txt not in alpha's
// scope; under it, a.txt is uploaded, "alpha!" in alpha's scope, and the
// key skipped, "✓ uploaded 1 object(s) (6 B), skipped 1", after exactly
// 2 + 1 + 1 Lists on the writer's session, with one streamed write and no
// other write; and in both, both copies are as they were. The terms of
// each count are named in the test. A key holding an escape, both copies
// of it held, is refused in the same words naming it as the terminal shows
// it, nothing printed holds a raw escape byte, nothing is written, and both
// copies are as they were.
func TestM3b10hUploadRefusesAKeyBothKeySpacesHold(t *testing.T) {
	for _, row := range []struct {
		name  string
		flags []string
	}{
		{"--yes", []string{"--yes"}},
		{"--yes --force", []string{"--yes", "--force"}},
	} {
		t.Run("one file; "+row.name, func(t *testing.T) {
			r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, true)
			src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
			err := withFlags(t, &storageCpCommand{}, row.flags...).Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
			what := "an upload over both copies, " + row.name
			m3b10gRefusal(t, what, err, m3b10hHeldTwice)
			m3b10cOneWriter(t, what, r.tokens.Resolutions(), devicekey.ConsentYes, false)
			const ownLists, scopeLists = 1, 1
			m3b10dOnTheWriter(t, what, r.cloud, "List", ownLists+scopeLists, false)
			m3b10hNoWrite(t, what, r)
			m3b10hBothCopies(t, what, r, m3b10dLegacy)
		})
	}

	for _, force := range []bool{false, true} {
		name := "a terminal answered y"
		if force {
			name += "; --force"
		}
		t.Run("one file; "+name, func(t *testing.T) {
			setInteractive(t, true)
			answers := newM3b10cAnswers("y\n")
			r := m3b10hHeldRig(t, answers, true, true)
			src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
			question := m3b10cCpQuestion("1 file(s), 8 B", "prod:"+m3b10dLegacy, "prod")
			var flags []string
			if force {
				flags = []string{"--force"}
				question += m3b10cForceObject
			}
			err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
			what := "an upload over both copies, " + name
			if r.err.String() != question+" [y/N]: " || answers.bytesRead() == 0 {
				t.Errorf("%s said %s on stderr and read %d answer bytes; want the question once, answered, and nothing else",
					what, printable(fmt.Sprintf("%q", r.err.String())), answers.bytesRead())
			}
			m3b10gRefusal(t, what, err, m3b10hHeldTwice)
			m3b10cOneWriter(t, what, r.tokens.Resolutions(), devicekey.ConsentAnswered, true)
			const ownLists, scopeLists = 1, 1
			m3b10dOnTheWriter(t, what, r.cloud, "List", ownLists+scopeLists, true)
			m3b10hNoWrite(t, what, r)
			m3b10hBothCopies(t, what, r, m3b10dLegacy)
		})
	}

	t.Run("one file; --yes --skip-existing", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, true)
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}, "--yes", "--skip-existing").Run(t.Context(), r.env, []string{src, "prod:" + m3b10dLegacy})
		const what = "an upload over both copies, --yes --skip-existing"
		if err != nil {
			t.Fatalf("%s: %s", what, m3b9dSaid(err))
		}
		if want := "✓ uploaded 0 object(s), skipped 1\n"; r.out.String() != want {
			t.Errorf("%s reported %s; want %q", what, printable(fmt.Sprintf("%q", r.out.String())), want)
		}
		const ownLists, scopeLists, existenceLists = 1, 1, 0
		m3b10dOnTheWriter(t, what, r.cloud, "List", ownLists+scopeLists+existenceLists, false)
		m3b10hNoWrite(t, what, r)
		m3b10hBothCopies(t, what, r, m3b10dLegacy)
	})

	for _, skip := range []bool{false, true} {
		name := "-r --yes; a.txt beside the key"
		if skip {
			name += "; --skip-existing"
		}
		t.Run(name, func(t *testing.T) {
			r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, true)
			dir := t.TempDir()
			m3b10hWrite(t, filepath.Join(dir, "a.txt"), "alpha!")
			m3b10hWrite(t, filepath.Join(dir, "legacy"), "uploaded")
			flags := []string{"-r", "--yes"}
			if skip {
				flags = append(flags, "--skip-existing")
			}
			err := withFlags(t, &storageCpCommand{}, flags...).Run(t.Context(), r.env, []string{dir, "prod:app/demo/alpha/"})
			what := name
			// Both planned keys lie under alpha's prefix: each is asked of
			// the instance's own key space, and the one it holds of alpha's.
			const ownLists, scopeLists = 2, 1
			if !skip {
				m3b10gRefusal(t, what, err, m3b10hHeldTwice)
				m3b10dOnTheWriter(t, what, r.cloud, "List", ownLists+scopeLists, false)
				m3b10hNoWrite(t, what, r)
				if _, ok := m3b10dHeld(t, r, "app-demo-alpha", "app/demo/alpha/a.txt"); ok {
					t.Errorf("%s wrote a.txt in alpha's scope before the refusal", what)
				}
			} else {
				if err != nil {
					t.Fatalf("%s: %s", what, m3b9dSaid(err))
				}
				if want := "✓ uploaded 1 object(s) (6 B), skipped 1\n"; r.out.String() != want {
					t.Errorf("%s reported %s; want %q", what, printable(fmt.Sprintf("%q", r.out.String())), want)
				}
				const existenceLists = 1 // a.txt's; the held key is skipped before the write loop
				m3b10dOnTheWriter(t, what, r.cloud, "List", ownLists+scopeLists+existenceLists, false)
				if got := r.cloud.ops("PutStream"); len(got) != 1 || len(r.cloud.ops("Put")) != 0 {
					t.Errorf("%s made %d streamed writes and %d writes; want 1 and 0", what, len(got), len(r.cloud.ops("Put")))
				}
				if got, ok := m3b10dHeld(t, r, "app-demo-alpha", "app/demo/alpha/a.txt"); !ok || got != "alpha!" {
					t.Errorf("%s stored %s at a.txt (held %v); want \"alpha!\"", what, printable(fmt.Sprintf("%q", got)), ok)
				}
			}
			m3b10hBothCopies(t, what, r, m3b10dLegacy)
		})
	}

	t.Run("one file; a key holding an escape", func(t *testing.T) {
		r := m3b10hHeldRig(t, newM3b10cAnswers(""), false, false)
		const key = "app/demo/alpha/\x1b[2Jx"
		for _, c := range []struct{ scope, data string }{{"", "master copy"}, {"app-demo-alpha", "scope copy"}} {
			if err := m3b10dSpaceStore(t, r.dir, r.f, c.scope).Write(t.Context(), key, []byte(c.data)); err != nil {
				stepFailed(t, "store.Write", err)
			}
		}
		src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:" + key})
		const what = "an upload over both copies of a key holding an escape"
		m3b10gRefusal(t, what, err,
			`refusing to upload to "prod:app/demo/alpha/\x1b[2Jx": the instance's own key space and scope app-demo-alpha `+
				"both hold it already, and an upload writes only scope app-demo-alpha's copy; nothing was uploaded. "+
				"Neither copy can be downloaded or removed apart: storage rm of the key deletes both")
		said := r.out.String() + r.err.String()
		if err != nil {
			said += err.Error()
		}
		if strings.Contains(said, "\x1b") {
			t.Errorf("%s printed a raw escape byte", what)
		}
		m3b10hNoWrite(t, what, r)
		m3b10hBothCopies(t, what, r, key)
	})
}

// Test 19's rows (fix round 4, J2, U4-2): msgUploadHeldElsewhere's remedy
// is a shell line. For a key under alpha's prefix holding a space, ";",
// "$(...)", ">" or "'", and for a plain one, each held by the instance's
// own key space alone, an upload of one file to it under --yes is refused
// in msgUploadHeldElsewhere's words, the remedy quoted as a shell word, as
// a usage error, exit 2; the text after "then remove it with ", split as a
// shell splits it, is farcast, storage, rm and the key with its instance,
// as one word. Nothing is written, the own copy is as it was, and alpha's
// scope holds nothing at the key. (A key holding an escape, which gets
// msgRmRemedyUntypable's words, is TestM3b10hUploadRefusesASecondCopyOfAKey's
// row.)
func TestM3b10hUploadHeldElsewhereRemedyIsAShellLine(t *testing.T) {
	for _, row := range []struct{ name, key, remedy string }{
		{"a space", "q3 report.csv", `farcast storage rm 'prod:app/demo/alpha/q3 report.csv'`},
		{"a semicolon", "a;b", `farcast storage rm 'prod:app/demo/alpha/a;b'`},
		{"a substitution", "$(id).csv", `farcast storage rm 'prod:app/demo/alpha/$(id).csv'`},
		{"a redirect", "out>notes.txt", `farcast storage rm 'prod:app/demo/alpha/out>notes.txt'`},
		{"a single quote", "it's.csv", `farcast storage rm 'prod:app/demo/alpha/it'\''s.csv'`},
		{"a plain key", "report.csv", `farcast storage rm prod:app/demo/alpha/report.csv`},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := m3b10hHeldRig(t, newM3b10cAnswers(""), false, false)
			key := "app/demo/alpha/" + row.key
			if err := m3b10dSpaceStore(t, r.dir, r.f, "").Write(t.Context(), key, []byte("master copy")); err != nil {
				stepFailed(t, "master.Write", err)
			}
			src := m3b10cLocal(t, "new.txt", []byte("uploaded"))
			err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{src, "prod:" + key})
			what := "an upload over the instance's own copy of a key holding " + row.name
			m3b10gRefusal(t, what, err, "refusing to upload to prod:"+key+": the instance's own key space holds it already, "+
				"and this upload would write a second copy in scope app-demo-alpha, which --force would not replace; nothing was uploaded. "+
				"Download it if it is wanted, then remove it with "+row.remedy)
			if err != nil {
				const lead = ", then remove it with "
				if i := strings.LastIndex(err.Error(), lead); i < 0 {
					t.Errorf("%s named no remedy: %s", what, m3b9dSaid(err))
				} else if got, want := shellWords(t, err.Error()[i+len(lead):]), []string{"farcast", "storage", "rm", "prod:" + key}; !slices.Equal(got, want) {
					t.Errorf("%s named a remedy a shell splits as %s; want %s", what, printable(fmt.Sprintf("%q", got)), printable(fmt.Sprintf("%q", want)))
				}
			}
			m3b10hNoWrite(t, what, r)
			if got, ok := m3b10dHeld(t, r, "", key); !ok || got != "master copy" {
				t.Errorf("%s left the instance's own copy as %s (held %v)", what, printable(fmt.Sprintf("%q", got)), ok)
			}
			if _, ok := m3b10dHeld(t, r, "app-demo-alpha", key); ok {
				t.Errorf("%s wrote a second copy in alpha's scope", what)
			}
		})
	}
}

// Test 19's rows (fix round 4, J2, T4-3): one file to the whole bucket,
// the operand prod: with no key, is refused in msgUploadToTheBucket's
// words, exit 2. Called directly, under --yes, in a terminal, and with
// neither, which the key's check comes before, nothing is asked, no answer
// byte is read, nothing is resolved, the bucket is never called and the
// configuration directory's tree is as it was. Through the router under
// --yes, in human and in JSON output, stdout is empty and stderr is the
// refusal and then the usage hint, exit 2, with nothing resolved, the
// bucket never called and the tree as it was. The control, with prod's
// keyring here (fixtureKeyringHere): cp -r --yes of a directory to prod:
// reports one object of 10 B and stores its one file at its name.
//
// Fix round 5, K2: the words name the operand, then "without a key"
// (R5-6). The refusal's place, after the record, its route and the plan
// (upload5-3), each under --yes: a directory without -r, typed as
// exports, is refused in uploadPlan's "exports is a directory; pass
// --recursive", word for word, a usage error, exit 2, and a missing
// source, missing.csv, with the walk's stat of it, not found, each with
// nothing asked, no answer byte read, nothing resolved, the bucket never
// called and the tree as it was. Through the router in JSON output, on a
// record that names another instance, stdout is the credential_missing
// envelope alone, exit 1, stderr is empty, nothing is resolved, staging's
// storage is never opened and the tree is as it was. On each writer route
// googleWriterRefused refuses, one file to atlas: is refused in
// googleAPIRefused's words, credential_missing, exit 1, printing nothing,
// with nothing resolved, the bucket never opened or called,
// credentials.yaml not read and the tree as it was. On the certificate
// route, which googleWriterRefused passes, it is refused in the bucket's
// words for atlas:, a usage error, exit 2, printing nothing, with nothing
// resolved, the bucket never opened or called, the identity store never
// opened and the tree as it was.
func TestM3b10hUploadOfOneFileToTheWholeBucketIsRefused(t *testing.T) {
	const want = "refusing to upload a file to prod: without a key; a file is one object, so name its key after the colon; nothing was opened"
	for _, way := range []struct {
		how         string
		interactive bool
		flags       []string
	}{
		{"--yes", false, []string{"--yes"}},
		{"a terminal", true, nil},
		{"neither a terminal nor --yes", false, nil},
	} {
		t.Run("called directly; "+way.how, func(t *testing.T) {
			setInteractive(t, way.interactive)
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers("y\n"))
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			before := treeOf(t, r.dir.Path())
			err := withFlags(t, &storageCpCommand{}, way.flags...).Run(t.Context(), r.env, []string{src, "prod:"})
			m3b10cUploadRefused(t, "cp of one file to prod:, "+way.how, r, err, want, before)
		})
	}

	for _, mode := range []struct {
		name string
		args []string
	}{
		{"human", nil},
		{"-o json", []string{"-o", "json"}},
	} {
		t.Run("through the router; "+mode.name, func(t *testing.T) {
			r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			before := treeOf(t, r.dir.Path())
			out, errOut, code := farcastIn(t, r.dir, append(slices.Clone(mode.args), "storage", "cp", "--yes", src, "prod:")...)
			hinted := "farcast storage: " + want + "\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != hinted {
				t.Errorf("cp of one file to prod: through the router: exit %d, stdout %s, stderr %s; want exit 2, nothing on stdout and %q",
					code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), hinted)
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("cp of one file to prod: through the router resolved %v; want nothing", got)
			}
			if got := r.cloud.seen(); len(got) != 0 {
				t.Errorf("cp of one file to prod: through the router called the bucket: %v", got)
			}
			sameTree(t, "cp of one file to prod: through the router", before, treeOf(t, r.dir.Path()))
		})
	}

	t.Run("--yes of a directory without -r", func(t *testing.T) {
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
		t.Chdir(t.TempDir())
		m3b10hWrite(t, filepath.Join("exports", "q3.csv"), "quarterly\n")
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{"exports", "prod:"})
		const what = "cp --yes of a directory to prod: without -r"
		m3b10cUploadRefused(t, what, r, err, "exports is a directory; pass --recursive", before)
		if _, ok := errors.AsType[*usageError](err); !ok {
			t.Errorf("%s = %s; want a usage error", what, m3b9dSaid(err))
		}
	})

	t.Run("--yes of a missing source", func(t *testing.T) {
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
		t.Chdir(t.TempDir())
		before := treeOf(t, r.dir.Path())
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), r.env, []string{"missing.csv", "prod:"})
		m3b10hRefusedAtThePath(t, "cp --yes of a missing source to prod:", r, err, "stat", "missing.csv", fs.ErrNotExist, before)
	})

	t.Run("through the router; -o json; a record that names another instance", func(t *testing.T) {
		const refusal = `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`
		const what = "cp --yes of one file to prod: on a record that names another instance"
		dir, opened := m3b10aMisnamed(t)
		journal := recordStorageTokens(t)
		src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
		before := treeOf(t, dir.Path())
		out, errOut, code := farcastIn(t, dir, "-o", "json", "storage", "cp", "--yes", src, "prod:")
		if envelope := credentialMissingEnvelope(t, refusal); code != 1 || strings.TrimSpace(out) != envelope {
			t.Errorf("%s: exit %d, stdout %s; want exit 1 and %s", what, code, printable(fmt.Sprintf("%q", out)), envelope)
		}
		if errOut != "" {
			t.Errorf("%s printed on stderr: %s", what, printable(fmt.Sprintf("%q", errOut)))
		}
		if got := journal.Resolutions(); len(got) != 0 {
			t.Errorf("%s resolved %v; want nothing", what, got)
		}
		if n := opened.Load(); n != 0 {
			t.Errorf("%s opened staging's storage %d times", what, n)
		}
		sameTree(t, what, before, treeOf(t, dir.Path()))
	})

	for _, w := range otherWriterRoutes() {
		t.Run("--yes; "+w.String(), func(t *testing.T) {
			dir, _ := m3b9aRecord(t, w.route)
			cloud := journalCloud(t, dir, "atlas", newDataCloud("atlas"), nil)
			journal := recordStorageTokens(t)
			env, out, errb := testEnvBoth(dir, output.ModeHuman)
			src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
			before := treeOf(t, dir.Path())
			reads := observeConfigReads(t)
			err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{src, "atlas:"})
			what := "cp --yes of one file to atlas: with " + w.String()
			m3b9aRefused(t, what, err, w.refusalOf("atlas"))
			if exitCodeOf(err) != 1 {
				t.Errorf("%s exited %d; want 1", what, exitCodeOf(err))
			}
			if out.Len() != 0 || errb.Len() != 0 {
				t.Errorf("%s printed %s and %s; want nothing", what, printable(fmt.Sprintf("%q", out.String())), printable(fmt.Sprintf("%q", errb.String())))
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", what, got)
			}
			if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
				t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("%s read credentials.yaml", what)
			}
			sameTree(t, what, before, treeOf(t, dir.Path()))
		})
	}

	t.Run("--yes; the writer on the certificate route", func(t *testing.T) {
		dir, cloud, log, _ := m3b10cCertificateRecord(t, nil)
		var resolved atomic.Int64
		prev := storageTokensDefault
		storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
			resolved.Add(1)
			return prev(src)
		}
		t.Cleanup(func() { storageTokensDefault = prev })
		env, out, errb := testEnvBoth(dir, output.ModeHuman)
		src := m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
		before := treeOf(t, dir.Path())
		err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{src, "atlas:"})
		const what = "cp --yes of one file to atlas: with the writer on the certificate route"
		m3b10gRefusal(t, what, err,
			"refusing to upload a file to atlas: without a key; a file is one object, so name its key after the colon; nothing was opened")
		if out.Len() != 0 || errb.Len() != 0 {
			t.Errorf("%s printed %s and %s; want nothing", what, printable(fmt.Sprintf("%q", out.String())), printable(fmt.Sprintf("%q", errb.String())))
		}
		if n := resolved.Load(); n != 0 {
			t.Errorf("%s resolved %d storage token sources; want none", what, n)
		}
		if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
			t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
		}
		if got := log.Calls(); len(got) != 0 {
			t.Errorf("%s opened the identity store: %+v", what, got)
		}
		sameTree(t, what, before, treeOf(t, dir.Path()))
	})

	t.Run("the control; cp -r --yes of a directory to prod:", func(t *testing.T) {
		r := newM3b10cRig(t, output.ModeHuman, newM3b10cAnswers(""))
		fixtureKeyringHere(t, r.dir, "prod")
		dir := t.TempDir()
		m3b10hWrite(t, filepath.Join(dir, "q3.csv"), "quarterly\n")
		err := withFlags(t, &storageCpCommand{}, "-r", "--yes").Run(t.Context(), r.env, []string{dir, "prod:"})
		if err != nil {
			t.Fatalf("cp -r --yes of a directory to prod:: %s", m3b9dSaid(err))
		}
		if want := "✓ uploaded 1 object(s) (10 B)\n"; r.out.String() != want {
			t.Errorf("cp -r --yes of a directory to prod: reported %s; want %q", printable(fmt.Sprintf("%q", r.out.String())), want)
		}
		if got := string(m3b10cStreamed(t, r.env, "q3.csv")); got != "quarterly\n" {
			t.Errorf("cp -r --yes of a directory to prod: stored %s at q3.csv; want \"quarterly\\n\"", printable(fmt.Sprintf("%q", got)))
		}
	})
}

// Fix round 6, L2 (U6-1): upload's order, the record, then its route, then
// the plan, held by two sources the plan refuses, each typed relative to
// the working directory, under --yes and without -r: missing.csv, which
// does not exist, and exports, a directory holding one file. On each
// writer route googleWriterRefused refuses, cp of either to atlas:key is
// refused in googleAPIRefused's words for atlas, word for word, kind
// credential_missing, exit 1, and the error is not the walk's not-found
// one; it prints nothing, resolves nothing, never opens or calls the
// bucket, does not read credentials.yaml, and leaves the configuration
// directory's tree and the working directory's as they were. Through the
// router in JSON output, on a record kept under prod that names another
// instance, cp of either to prod:key prints the credential_missing
// envelope alone on stdout, exit 1, and nothing on stderr; nothing is
// resolved, staging's storage is never opened, and both trees are as they
// were.
func TestM3b10hUploadChecksTheRecordAndItsRouteBeforeThePlan(t *testing.T) {
	sources := []struct {
		name, typed string
		place       func(t *testing.T)
	}{
		{"a missing source", "missing.csv", func(*testing.T) {}},
		{"a directory without -r", "exports", func(t *testing.T) {
			m3b10hWrite(t, filepath.Join("exports", "q3.csv"), "quarterly\n")
		}},
	}

	for _, w := range otherWriterRoutes() {
		for _, src := range sources {
			t.Run(w.String()+"; "+src.name, func(t *testing.T) {
				dir, _ := m3b9aRecord(t, w.route)
				cloud := journalCloud(t, dir, "atlas", newDataCloud("atlas"), nil)
				journal := recordStorageTokens(t)
				env, out, errb := testEnvBoth(dir, output.ModeHuman)
				base := t.TempDir()
				t.Chdir(base)
				src.place(t)
				before, local := treeOf(t, dir.Path()), treeOf(t, base)
				reads := observeConfigReads(t)
				err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{src.typed, "atlas:key"})
				what := "cp --yes of " + src.name + " to atlas:key with " + w.String()
				m3b9aRefused(t, what, err, w.refusalOf("atlas"))
				if code := exitCodeOf(err); code != 1 {
					t.Errorf("%s exited %d; want 1", what, code)
				}
				if errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s was refused with the walk's not-found error: %s", what, m3b9dSaid(err))
				}
				if out.Len() != 0 || errb.Len() != 0 {
					t.Errorf("%s printed %s and %s; want nothing", what, printable(fmt.Sprintf("%q", out.String())), printable(fmt.Sprintf("%q", errb.String())))
				}
				if got := journal.Resolutions(); len(got) != 0 {
					t.Errorf("%s resolved %v; want nothing", what, got)
				}
				if got, opened := cloud.seen(), cloud.opened(); len(got) != 0 || len(opened) != 0 {
					t.Errorf("%s opened the bucket %d times and called it %v", what, len(opened), got)
				}
				if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
					t.Errorf("%s read credentials.yaml", what)
				}
				sameTree(t, what, before, treeOf(t, dir.Path()))
				sameTree(t, what+" in the working directory", local, treeOf(t, base))
			})
		}
	}

	for _, src := range sources {
		t.Run("through the router; -o json; a record that names another instance; "+src.name, func(t *testing.T) {
			const refusal = `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`
			dir, opened := m3b10aMisnamed(t)
			journal := recordStorageTokens(t)
			base := t.TempDir()
			t.Chdir(base)
			src.place(t)
			before, local := treeOf(t, dir.Path()), treeOf(t, base)
			out, errOut, code := farcastIn(t, dir, "-o", "json", "storage", "cp", "--yes", src.typed, "prod:key")
			what := "cp --yes of " + src.name + " to prod:key on a record that names another instance"
			if envelope := credentialMissingEnvelope(t, refusal); code != 1 || out != envelope+"\n" {
				t.Errorf("%s: exit %d, stdout %s; want exit 1 and %s alone", what, code, printable(fmt.Sprintf("%q", out)), envelope)
			}
			if errOut != "" {
				t.Errorf("%s printed on stderr: %s", what, printable(fmt.Sprintf("%q", errOut)))
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", what, got)
			}
			if n := opened.Load(); n != 0 {
				t.Errorf("%s opened staging's storage %d times", what, n)
			}
			sameTree(t, what, before, treeOf(t, dir.Path()))
			sameTree(t, what+" in the working directory", local, treeOf(t, base))
		})
	}
}

// Test 19's row (fix round 4, J2, F4): the held pre-pass's calls. -r --yes
// --skip-existing of a directory to prod:app/demo/, two of whose files map
// under alpha's prefix, alpha/a.txt and alpha/legacy, the instance's own
// key space holding the second, and two outside every scope, c.txt and
// d/e.txt, reports "✓ uploaded 3 object(s) (17 B), skipped 1" with three
// streamed writes, and makes exactly 2 + 1 + 3 Lists, each on the writer's
// session: the sum the test names, one per key a scope routes, one per
// such key the own space holds, and one per key the write loop reaches.
// The own copy is as it was, and alpha's scope holds nothing at the key.
func TestM3b10hUploadHeldPrePassListsOncePerRoutedKey(t *testing.T) {
	r := m3b10hHeldRig(t, newM3b10cAnswers(""), true, false)
	dir := t.TempDir()
	m3b10hWrite(t, filepath.Join(dir, "alpha", "a.txt"), "alpha!")
	m3b10hWrite(t, filepath.Join(dir, "alpha", "legacy"), "uploaded")
	m3b10hWrite(t, filepath.Join(dir, "c.txt"), "charlie")
	m3b10hWrite(t, filepath.Join(dir, "d", "e.txt"), "echo")
	err := withFlags(t, &storageCpCommand{}, "-r", "--yes", "--skip-existing").Run(t.Context(), r.env, []string{dir, "prod:app/demo/"})
	const what = "-r --skip-existing across alpha's prefix"
	if err != nil {
		t.Fatalf("%s: %s", what, m3b9dSaid(err))
	}
	if want := "✓ uploaded 3 object(s) (17 B), skipped 1\n"; r.out.String() != want {
		t.Errorf("%s reported %s; want %q", what, printable(fmt.Sprintf("%q", r.out.String())), want)
	}
	const (
		// app/demo/alpha/a.txt and app/demo/alpha/legacy: alpha's scope
		// routes each, so each is asked of the instance's own key space.
		ownListsPerRoutedKey = 2
		// app/demo/alpha/legacy: the own space holds it, so it is asked
		// once more, of alpha's scope.
		scopeListsPerOwnHeldKey = 1
		// app/demo/alpha/a.txt, app/demo/c.txt and app/demo/d/e.txt: the
		// held key is skipped before the write loop, and the two keys
		// outside every scope are asked nothing before it.
		existenceListsPerLoopKey = 3
	)
	m3b10dOnTheWriter(t, what, r.cloud, "List", ownListsPerRoutedKey+scopeListsPerOwnHeldKey+existenceListsPerLoopKey, false)
	if got := r.cloud.ops("PutStream"); len(got) != 3 {
		t.Errorf("%s made %d streamed writes; want 3", what, len(got))
	}
	if got, ok := m3b10dHeld(t, r, "", m3b10dLegacy); !ok || got != "master copy" {
		t.Errorf("%s left the instance's own copy as %s (held %v)", what, printable(fmt.Sprintf("%q", got)), ok)
	}
	if _, ok := m3b10dHeld(t, r, "app-demo-alpha", m3b10dLegacy); ok {
		t.Errorf("%s wrote a second copy of the key in alpha's scope", what)
	}
}

// Fix round 7, M3 (the order sweep): storage cp checks its operands in
// their order before anything of an instance is read: the operand count
// before --force and --skip-existing's conflict, the conflict before the
// source operand, and the source operand before the destination's. Through
// the router in JSON mode (m3b10aRefusedThroughTheRouter), from an empty
// working directory: cp of one operand with both flags is refused in the
// count's words, and of nope:x to a local path with both flags in the
// conflict's, each a usage error, exit 2; cp of nope:x to nada:y as no such
// instance nope, internal, exit 1. Each prints exactly that, reads no
// credentials.yaml, resolves nothing, opens staging's bucket's provider 0
// times and leaves the tree as it was.
func TestM3b10hCpChecksItsOperandsInTheirOrder(t *testing.T) {
	both := m3b10aUsageRow("storage cp of nope:x to a local path with both flags", nil, "storage",
		"--force and --skip-existing ask for opposite things")
	both.args = func(t *testing.T) []string {
		return []string{"storage", "cp", "--force", "--skip-existing", "nope:x", filepath.Join(t.TempDir(), "out")}
	}
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		m3b10aUsageRow("storage cp of one operand with both flags", []string{"storage", "cp", "--force", "--skip-existing", "prod:x"}, "storage",
			"storage cp takes a source and a destination"),
		both,
		m3b10aRow("storage cp of nope:x to nada:y", []string{"storage", "cp", "nope:x", "nada:y"},
			m3b10aEnvelope(t, `no such instance "nope" (and no local file "nope:x")`, kindInternal), "", 1),
	})
}

// Fix round 8, N4 (the mode sweep): storage cp's upload checks each of its
// steps before its question in every consent mode, each run's Run called
// directly on newM3b10cRig's "prod", from an empty working directory: in a
// terminal (setInteractive) whose answer, on stdin, would consent and one
// whose answer would decline, under --yes, and with neither a terminal nor
// --yes, in human output and under -o json. One operand, three, both
// --force and --skip-existing, a source or a destination naming no
// instance, two instances, and none are refused in their words before the
// record is read; a record naming another instance and no identity route
// in the identity's words, and one naming another instance in the name's;
// a writer on the uploaded-key route in Google's words; a directory without
// -r, one file to the whole bucket and a key ending in / in their words.
// The -r upload of an empty directory reports nothing uploaded, in every
// mode. A missing credentials.yaml, with prod's keyring here
// (fixtureKeyringHere), is refused in its words in a terminal and under
// --yes, and with neither in msgStorageCpYes's, the mode's refusal coming
// first. In every row nothing else is printed, no byte of
// the answer is read, nothing is resolved, the bucket is never called, and
// the configuration directory is as it was.
func TestM3b10hUploadChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	file := func(t *testing.T) string { return m3b10cLocal(t, "q3.csv", []byte("quarterly\n")) }
	route := func(_ m3b10cMode, _ []string) m3b10cOutcome {
		return m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)
	}
	same := func(o m3b10cOutcome) func(m3b10cMode, []string) m3b10cOutcome {
		return func(m3b10cMode, []string) m3b10cOutcome { return o }
	}
	// The rows Run refuses, each before prod's record is read: its
	// metadata.yaml is not read (fix round 9, P3; T9-1).
	inRun := map[string]bool{"one operand": true, "three operands": true, "--force and --skip-existing": true,
		"a source naming no instance": true, "a destination naming no instance": true, "two instances": true, "no instance": true}
	for _, row := range []struct {
		name    string
		flags   []string
		args    func(t *testing.T) []string
		prepare func(t *testing.T, dir config.Dir)
		want    func(m m3b10cMode, args []string) m3b10cOutcome
	}{
		{"one operand", nil, func(t *testing.T) []string { return []string{file(t)} }, nil,
			same(m3b10cUsage("storage cp takes a source and a destination"))},
		{"three operands", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv", "extra"} }, nil,
			same(m3b10cUsage("storage cp takes a source and a destination"))},
		{"--force and --skip-existing", []string{"--force", "--skip-existing"}, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv"} }, nil,
			same(m3b10cUsage("--force and --skip-existing ask for opposite things"))},
		{"a source naming no instance", nil, func(*testing.T) []string { return []string{"nope:x", "prod:app/q3.csv"} }, nil,
			same(m3b10cRefusal(`no such instance "nope" (and no local file "nope:x")`, kindInternal, 1))},
		{"a destination naming no instance", nil, func(t *testing.T) []string { return []string{file(t), "nope:x"} }, nil,
			same(m3b10cRefusal(`no such instance "nope" (and no local file "nope:x")`, kindInternal, 1))},
		{"two instances", nil, func(*testing.T) []string { return []string{"prod:a", "prod:b"} }, nil,
			same(m3b10cUsage("copying between two instances is not supported; copy out and back in"))},
		{"no instance", nil, func(t *testing.T) []string { return []string{file(t), "out"} }, nil,
			func(_ m3b10cMode, args []string) m3b10cOutcome {
				return m3b10cUsage(fmt.Sprintf("neither %q nor %q names an instance; use <instance>:<key> for the remote side", args[0], args[1]))
			}},
		{"a record naming staging and no identity route", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv"} },
			func(t *testing.T, dir config.Dir) { m3b10cMisnamedNoIdentity(t, dir, "prod") },
			same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1))},
		{"a record naming staging", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv"} },
			func(t *testing.T, dir config.Dir) { m3b10cMisnamed(t, dir, "prod") },
			same(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1))},
		{"a writer on the uploaded-key route", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv"} },
			func(t *testing.T, dir config.Dir) { m3b10cWriterUploaded(t, dir, "prod") }, route},
		{"a directory without -r", nil, func(t *testing.T) []string { return []string{t.TempDir(), "prod:app/q3.csv"} }, nil,
			func(_ m3b10cMode, args []string) m3b10cOutcome {
				return m3b10cUsage(args[0] + " is a directory; pass --recursive")
			}},
		{"one file to the whole bucket", nil, func(t *testing.T) []string { return []string{file(t), "prod:"} }, nil,
			same(m3b10cUsage(fmt.Sprintf(msgUploadToTheBucket, "prod:")))},
		{"a key ending in /", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/reports/"} }, nil,
			same(m3b10cUsage(`refusing to upload to prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was opened`))},
		{"-r of an empty directory", []string{"-r"}, func(t *testing.T) []string { return []string{t.TempDir(), "prod:app/"} }, nil,
			func(m m3b10cMode, _ []string) m3b10cOutcome {
				if m.json {
					return m3b10cOutcome{stdout: `{"direction":"upload","instance":"prod","bucket":"` + dataBucket + `","objects":0,"status":"copied"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "✓ uploaded 0 object(s)\n"}
			}},
		{"no credentials.yaml", nil, func(t *testing.T) []string { return []string{file(t), "prod:app/q3.csv"} },
			func(t *testing.T, dir config.Dir) {
				fixtureKeyringHere(t, dir, "prod")
				m3b10cNoInstallerKey(t, dir, "prod")
			},
			func(m m3b10cMode, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cCpYes))(m)
			}},
	} {
		for _, mode := range m3b10cModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				setInteractive(t, mode.terminal)
				answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
				r := newM3b10cRig(t, mode.output(), answers)
				if row.prepare != nil {
					row.prepare(t, r.dir)
				}
				args := row.args(t)
				cmd := withFlags(t, &storageCpCommand{}, mode.flags(row.flags...)...)
				before := treeOf(t, r.dir.Path())
				reads := observeConfigReads(t)
				err := cmd.Run(t.Context(), r.env, args)
				m3b10cEnded(t, row.name, err, r.out, r.err, row.want(mode, args))
				if inRun[row.name] && slices.Contains(reads(), filepath.Join(r.dir.InstancePath("prod"), "metadata.yaml")) {
					t.Errorf("%s read prod's metadata.yaml before its refusal", row.name)
				}
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				if got := r.tokens.Resolutions(); len(got) != 0 {
					t.Errorf("%s resolved %v; want nothing", row.name, got)
				}
				if got := r.cloud.seen(); len(got) != 0 {
					t.Errorf("%s called the bucket: %v", row.name, got)
				}
				sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// m3b10hCell is one cell of fix round 9's dimension sweep (P4) an upload's
// row runs in: a flag added to the row's own, or an edit of prod's record
// made before the row's own preparation.
type m3b10hCell struct {
	name string
	flag string
	edit func(t *testing.T, dir config.Dir)
}

// m3b10hCells are the upload's cells: each flag it takes, alone (-r,
// --force, --skip-existing), and each record its order depends on: no
// bucket recorded (its storage naming its provider and no bucket), a
// bucket recorded without CreatedAt, the writer on the certificate route
// (setTestRoutes, its store opened through useCertificateSeams), and a
// keyring here for the created bucket (fixtureKeyringHere).
func m3b10hCells() []m3b10hCell {
	return []m3b10hCell{
		{name: "-r", flag: "-r"},
		{name: "--force", flag: "--force"},
		{name: "--skip-existing", flag: "--skip-existing"},
		{name: "no bucket recorded", edit: func(t *testing.T, dir config.Dir) {
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.Bucket, m.Storage.CreatedAt = "", time.Time{} })
		}},
		{name: "a bucket recorded without CreatedAt", edit: func(t *testing.T, dir config.Dir) {
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
		}},
		{name: "the certificate route", edit: func(t *testing.T, dir config.Dir) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
				setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate})
			})
		}},
		{name: "a keyring here", edit: func(t *testing.T, dir config.Dir) { fixtureKeyringHere(t, dir, "prod") }},
	}
}

// m3b10hCellRow is one row of the upload's dimension sweep: its flags, its
// operands (recursive says the row runs with -r, so a directory is
// uploaded where the row uploads a file), what prepares prod, how many
// bytes of the terminal's answer it reads, how it ends in each mode, and
// the cells it runs in.
type m3b10hCellRow struct {
	name    string
	flags   []string
	args    func(t *testing.T, recursive bool) []string
	prepare func(t *testing.T, dir config.Dir)
	asked   bool
	want    func(m m3b10cMode, c m3b10hCell, args []string) m3b10cOutcome
	in      func(c m3b10hCell) bool
}

// Fix round 9, P4 (the dimension sweep): storage cp's upload checks each of
// its steps before its question in each cell of m3b10hCells, in each mode of
// m3b10cModes, each run's Run called directly on newM3b10cRig's "prod" from
// an empty working directory. Under -r a row uploads a directory holding
// q3.csv where it uploads q3.csv. One operand, three, both --force and
// --skip-existing (with -r too), a source or a destination naming no
// instance, two instances and none are refused in their words under each
// flag; a record naming another instance with no identity route, one
// naming another instance, a writer on the uploaded-key route, a source
// that is not there, a directory without -r, one file to the whole bucket,
// a key ending in /, and with -r a key with an empty segment, in their
// words under each flag and on each record they can be made on; on the
// certificate route a record naming another instance whose identity
// config refuses, in msgIdentityRefused's words. The -r upload of an empty directory reports
// nothing uploaded. A missing credentials.yaml, or on the certificate
// route no writer keys, is refused in its words in a terminal and under
// --yes, and with neither in msgStorageCpYes's. In each of those rows
// nothing else is printed, no byte of the answer is read, nothing is
// resolved, the bucket is never called and the configuration directory is
// as it was. An upload that has a file to send, with prod's keyring here
// for a created bucket, is asked in a terminal, which reads the answer
// "n", prints the question word for word (--force's line too under
// --force, and with -r and --force) and "Aborted.", the question being all
// it had said at the first read of the answer, and with neither a terminal
// nor --yes is refused in msgStorageCpYes's words, with nothing resolved
// and nothing called.
func TestM3b10hUploadChecksItsStepsInEveryFlagAndRecord(t *testing.T) {
	src := func(t *testing.T, recursive bool) string {
		if recursive {
			dir := t.TempDir()
			m3b10hWrite(t, filepath.Join(dir, "q3.csv"), "quarterly\n")
			return dir
		}
		return m3b10cLocal(t, "q3.csv", []byte("quarterly\n"))
	}
	dst := func(recursive bool) string {
		if recursive {
			return "prod:app/"
		}
		return "prod:app/q3.csv"
	}
	same := func(o m3b10cOutcome) func(m3b10cMode, m3b10hCell, []string) m3b10cOutcome {
		return func(m3b10cMode, m3b10hCell, []string) m3b10cOutcome { return o }
	}
	flags := func(c m3b10hCell) bool { return c.flag != "" }
	noFlag := func(skip ...string) func(c m3b10hCell) bool {
		return func(c m3b10hCell) bool { return !slices.Contains(skip, c.name) }
	}
	isRec := func(c m3b10hCell) bool { return c.flag == "-r" }
	var refused error
	rows := []m3b10hCellRow{
		{name: "one operand", args: func(t *testing.T, r bool) []string { return []string{src(t, r)} },
			want: same(m3b10cUsage("storage cp takes a source and a destination")), in: flags},
		{name: "three operands", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r), "extra"} },
			want: same(m3b10cUsage("storage cp takes a source and a destination")), in: flags},
		{name: "--force and --skip-existing", flags: []string{"--force", "--skip-existing"},
			args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			want: same(m3b10cUsage("--force and --skip-existing ask for opposite things")), in: isRec},
		{name: "a source naming no instance", args: func(t *testing.T, r bool) []string { return []string{"nope:x", dst(r)} },
			want: same(m3b10cRefusal(`no such instance "nope" (and no local file "nope:x")`, kindInternal, 1)), in: flags},
		{name: "a destination naming no instance", args: func(t *testing.T, r bool) []string { return []string{src(t, r), "nope:x"} },
			want: same(m3b10cRefusal(`no such instance "nope" (and no local file "nope:x")`, kindInternal, 1)), in: flags},
		{name: "two instances", args: func(*testing.T, bool) []string { return []string{"prod:a", "prod:b"} },
			want: same(m3b10cUsage("copying between two instances is not supported; copy out and back in")), in: flags},
		{name: "no instance", args: func(t *testing.T, r bool) []string { return []string{src(t, r), "out"} },
			want: func(_ m3b10cMode, _ m3b10hCell, args []string) m3b10cOutcome {
				return m3b10cUsage(fmt.Sprintf("neither %q nor %q names an instance; use <instance>:<key> for the remote side", args[0], args[1]))
			}, in: flags},
		{name: "a record naming staging and no identity route", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) { m3b10cMisnamedNoIdentity(t, dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1)), in: noFlag("the certificate route")},
		{name: "a record naming staging", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) { m3b10cMisnamed(t, dir, "prod") },
			want:    same(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1)),
			in:      noFlag()},
		{name: "a record naming staging whose identity config refuses", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
					m.Name = "staging"
					m.Identity.Pool = ""
					_, refused = config.CheckedIdentity(m)
				})
			},
			want: func(m3b10cMode, m3b10hCell, []string) m3b10cOutcome {
				return m3b10cRefusal(fmt.Sprintf(msgIdentityRefused, "prod", refused), kindCredentialMissing, 1)
			},
			in: func(c m3b10hCell) bool { return c.name == "the certificate route" }},
		{name: "a writer on the uploaded-key route", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) { m3b10cWriterUploaded(t, dir, "prod") },
			want:    same(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1)), in: noFlag("the certificate route")},
		{name: "a source that is not there", args: func(_ *testing.T, r bool) []string { return []string{"gone", dst(r)} },
			want: same(m3b10cRefusal("stat gone: no such file or directory", kindInternal, 1)), in: noFlag()},
		{name: "a directory without -r", args: func(t *testing.T, _ bool) []string { return []string{t.TempDir(), "prod:app/q3.csv"} },
			want: func(_ m3b10cMode, _ m3b10hCell, args []string) m3b10cOutcome {
				return m3b10cUsage(args[0] + " is a directory; pass --recursive")
			}, in: noFlag("-r")},
		{name: "one file to the whole bucket", args: func(t *testing.T, _ bool) []string { return []string{src(t, false), "prod:"} },
			want: same(m3b10cUsage(fmt.Sprintf(msgUploadToTheBucket, "prod:"))), in: noFlag("-r")},
		{name: "a key ending in /", args: func(t *testing.T, _ bool) []string { return []string{src(t, false), "prod:app/reports/"} },
			want: same(m3b10cUsage(`refusing to upload to prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was opened`)),
			in:   noFlag("-r")},
		{name: "-r to a key with an empty segment", flags: []string{"-r"}, args: func(t *testing.T, _ bool) []string { return []string{src(t, true), "prod:app//x/"} },
			want: same(m3b10cUsage(`refusing to upload to prod:app//x/q3.csv: datasphere: invalid object key: must not contain an empty segment; nothing was opened`)),
			in:   noFlag("-r")},
		{name: "-r of an empty directory", flags: []string{"-r"}, args: func(t *testing.T, _ bool) []string { return []string{t.TempDir(), "prod:app/"} },
			want: func(m m3b10cMode, c m3b10hCell, _ []string) m3b10cOutcome {
				bucket := dataBucket
				if c.name == "no bucket recorded" {
					bucket = ""
				}
				if m.json {
					return m3b10cOutcome{stdout: `{"direction":"upload","instance":"prod","bucket":"` + bucket + `","objects":0,"status":"copied"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "✓ uploaded 0 object(s)\n"}
			}, in: noFlag("-r")},
		{name: "no credentials.yaml", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) {
				fixtureKeyringHere(t, dir, "prod")
				m3b10cNoInstallerKey(t, dir, "prod")
			},
			want: func(m m3b10cMode, _ m3b10hCell, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cCpYes))(m)
			}, in: noFlag("the certificate route")},
		{name: "no writer keys", args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) {
				fixtureKeyringHere(t, dir, "prod")
				m3b10cRemoveWriterKeys(t, dir, "prod")
			},
			want: func(m m3b10cMode, _ m3b10hCell, _ []string) m3b10cOutcome {
				return m3b10cAsked(m3b10cRefusal(m3b10cNoWriterKeys("prod"), kindCredentialMissing, 1), m3b10cUsage(m3b10cCpYes))(m)
			}, in: func(c m3b10hCell) bool { return c.name == "the certificate route" }},
		{name: "an upload with --force", flags: []string{"--force"}, asked: true, args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) { fixtureKeyringHere(t, dir, "prod") },
			want: func(m m3b10cMode, c m3b10hCell, _ []string) m3b10cOutcome {
				if !m.terminal {
					return m3b10cUsage(m3b10cCpYes)
				}
				return m3b10cOutcome{stderr: m3b10cCpQuestion("1 file(s), 10 B", dst(c.flag == "-r"), "prod") + m3b10cForceObject + " [y/N]: Aborted.\n"}
			}, in: isRec},
		{name: "an upload with a file to send", asked: true, args: func(t *testing.T, r bool) []string { return []string{src(t, r), dst(r)} },
			prepare: func(t *testing.T, dir config.Dir) { fixtureKeyringHere(t, dir, "prod") },
			want: func(m m3b10cMode, c m3b10hCell, _ []string) m3b10cOutcome {
				if !m.terminal {
					return m3b10cUsage(m3b10cCpYes)
				}
				question := m3b10cCpQuestion("1 file(s), 10 B", dst(c.flag == "-r"), "prod")
				if c.flag == "--force" {
					question += m3b10cForceObject
				}
				return m3b10cOutcome{stderr: question + " [y/N]: Aborted.\n"}
			}, in: noFlag()},
	}
	for _, row := range rows {
		for _, c := range m3b10hCells() {
			if !row.in(c) {
				continue
			}
			for _, mode := range m3b10cModes() {
				if row.asked && (mode.yes || mode.consents) {
					continue
				}
				t.Run(row.name+"; "+c.name+"; "+mode.name, func(t *testing.T) {
					t.Chdir(t.TempDir())
					setInteractive(t, mode.terminal)
					answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
					r := newM3b10cRig(t, mode.output(), answers)
					if c.edit != nil {
						c.edit(t, r.dir)
					}
					if row.prepare != nil {
						row.prepare(t, r.dir)
					}
					args := row.args(t, c.flag == "-r")
					flags := row.flags
					if c.flag != "" {
						flags = append(slices.Clone(flags), c.flag)
					}
					cmd := withFlags(t, &storageCpCommand{}, mode.flags(flags...)...)
					atRead := ""
					answers.at = func() { atRead = r.err.String() }
					before := treeOf(t, r.dir.Path())
					err := cmd.Run(t.Context(), r.env, args)
					want := row.want(mode, c, args)
					m3b10cEnded(t, row.name, err, r.out, r.err, want)
					if row.asked && mode.terminal && atRead+"Aborted.\n" != want.stderr {
						t.Errorf("%s had said %q at the first read of the answer; want all but Aborted.", row.name, printable(atRead))
					}
					read := 0
					if row.asked && mode.terminal {
						read = len("n\n")
					}
					if n := answers.bytesRead(); n != read {
						t.Errorf("%s read %d bytes of the answer; want %d", row.name, n, read)
					}
					if got := r.tokens.Resolutions(); len(got) != 0 {
						t.Errorf("%s resolved %v; want nothing", row.name, got)
					}
					if got := r.cloud.seen(); len(got) != 0 {
						t.Errorf("%s called the bucket: %v", row.name, got)
					}
					sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
				})
			}
		}
	}
}
