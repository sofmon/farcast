package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.10, fix round 2, G1: storage cp's download reads every key
// space, as ls lists them and rm deletes them. A recursive download lists
// each object under its prefix in every key space that can hold it, the
// instance's own whatever the prefix, and reads each through the store of
// the key space that listed it; a download of one key looks the key up in
// each key space that can hold it exactly. A key two key spaces hold is
// refused before anything is written, and so is a listing that names less
// than the prefix holds; a key no store would take is refused before
// anything is read. Fix round 3, H1: a download writes one local file per
// object, whatever --force and --skip-existing say: two keys that clean to
// one local path are refused before anything is written, and a key whose
// local file this download already wrote or skipped stops it. The whole
// bucket is refused without -r before anything is read, and "already
// exists" names the local path as the terminal shows it. Fix round 4, J1:
// a key whose local path another key needs as a directory is refused
// before anything is written, and a key whose local path is a directory,
// or a link to one, stops the download whatever the flags; the
// destination is written as typed, never cleaned; and a link, a hard link
// or a linked directory in the destination that makes two paths one file
// stops the download. Fix round 5, K1: a destination is kept as typed only
// where cleaning it would drop a '..' the kernel follows, and under one a
// key whose path climbs is skipped with its own warning; a destination
// with a missing component before a '..', and a destination of one key
// ending in a separator that is no directory, are refused before anything
// is read; and a key whose local path lies under a file stops the
// download. Fix round 6, L1: whether a key maps inside the destination is
// decided without the working directory, entered through a link or not;
// an empty destination is refused before anything is read, and so is a
// destination of one key ending in a separator, alone or followed by '.',
// that is no directory; the checks before the record are pinned in their
// order; and a link to a directory on the way to a key's local path is
// followed. Fix round 7, M1: a key that climbs out of a relative
// destination and back in by the working directory's own name is skipped,
// and a destination of one key spelled as a directory through a link
// before a '..' must be a directory where the kernel resolves it. Fix round
// 8, N1: one key into a link to a directory, named with no separator, is
// written inside the directory; the directories a download makes are
// owner-only; a forced download whose object fails leaves its target as it
// was; and the docs of localTarget, joinTyped and cleanRel say what each is
// given. Fix round 9, P2: the refusals of a key held in two key spaces and
// of a listing that names less than its prefix holds come under every
// flag; a link that leads nowhere at a download's target is refused,
// skipped or replaced as the flags say; and cp -r of a prefix with no
// trailing '/' is pinned as it is. What a command wrote or printed is
// shown through printable, quoted. The rows' own keys and operands are the
// test's constants. No test here reaches the GCS adapter: every session
// opens a journaled fake registered for the test.

// m3b10fRecordCell, when set, edits the record of every rig newM3b10fRig
// makes, once it is made: fix round 9's dimension sweep (P4) runs the
// download's tests on another record with it.
var m3b10fRecordCell func(t *testing.T, dir config.Dir)

// newM3b10fRig is rekeyInstance's "prod", the scopes app-demo-alpha and
// app-demo-beta each holding the one object written through it, as
// m3b10d's rekey rig: its storage a journaled cloud over the bucket and
// every resolution of the storage token seam journaled, stdin an answer
// stream holding nothing; then m3b10fRecordCell, when set, edits its
// record.
func newM3b10fRig(t *testing.T) *m3b10dRekeyRig {
	t.Helper()
	env, out, dir, f, k := rekeyInstance(t)
	if m3b10fRecordCell != nil {
		m3b10fRecordCell(t, dir)
	}
	errb, ok := env.Err.(*bytes.Buffer)
	if !ok {
		t.Fatal("the env's stderr is not a buffer")
	}
	answers := newM3b10cAnswers("")
	env.In = answers
	return &m3b10dRekeyRig{
		m3b10dRig: &m3b10dRig{
			env: env, out: out, err: errb, dir: dir, answers: answers,
			cloud:  m3b10dCloudFor(t, dir, "prod", f, answers.bytesRead),
			tokens: m3b10dTokensFor(t, answers.bytesRead, nil),
		},
		f: f, master: k,
	}
}

// m3b10fOutside is the object the instance's own key space writes outside
// every scope.
const m3b10fOutside = "notes/readme"

// m3b10fWriteOutside writes "outside every scope" at m3b10fOutside through
// the instance's own key space.
func m3b10fWriteOutside(t *testing.T, r *m3b10dRekeyRig) {
	t.Helper()
	if err := m3b10dSpaceStore(t, r.dir, r.f, "").Write(t.Context(), m3b10fOutside, []byte("outside every scope")); err != nil {
		stepFailed(t, "master.Write", err)
	}
}

// m3b10fFiles is every entry under root but its directories: a regular
// file's path relative to root, slash-separated, and its bytes; anything
// else, a staging file left half-written among them, by its mode. A root
// that does not exist holds nothing.
func m3b10fFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == root {
			return filepath.SkipAll
		}
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			out[filepath.ToSlash(rel)] = info.Mode().String()
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatalf("walk the destination: %s", printable(err.Error()))
	}
	return out
}

// m3b10fListed is every key `storage ls` of operand prints in r, in its
// order; r's stdout is reset before and after.
func m3b10fListed(t *testing.T, r *m3b10dRekeyRig, operand string) []string {
	t.Helper()
	r.out.Reset()
	if err := (&storageLsCommand{}).Run(t.Context(), r.env, []string{operand}); err != nil {
		t.Fatalf("ls %s: %s", printable(operand), m3b9dSaid(err))
	}
	var keys []string
	for line := range strings.Lines(r.out.String()) {
		line = strings.TrimSuffix(line, "\n")
		if strings.Contains(line, " object(s), ") {
			continue
		}
		keys = append(keys, line)
	}
	r.out.Reset()
	return keys
}

// m3b10fKeys is want's keys, sorted, but those in but.
func m3b10fKeys(want map[string]string, but ...string) []string {
	var keys []string
	for k := range want {
		if !slices.Contains(but, k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// Test 19's download rows (fix round 2, G1): cp -r of the bucket, of app/,
// of app/demo/ and of alpha's prefix writes exactly one file per object
// under the prefix, each the object's bytes at its key less the prefix,
// and prints that count. With the scopes' objects alone, and with an object
// the instance's own key space wrote outside every scope, the keys written
// are exactly the keys ls lists for the same operand. With the instance's
// own copy under alpha's prefix it is written too, by cp -r of the bucket,
// of app/demo/ and of alpha's prefix; ls lists the same keys but under
// alpha's prefix, where it lists the scope's own alone. Each run resolved
// the storage read alone and made no call on the writer's session, no
// other file, a staging file among them, is left in the destination, and
// nothing but the destination beside it.
func TestM3b10fRecursiveDownloadReadsEveryKeySpace(t *testing.T) {
	const (
		alpha = "app/demo/alpha/data"
		beta  = "app/demo/beta/data"
	)
	scopes := map[string]string{alpha: "written by app-demo-alpha", beta: "written by app-demo-beta"}
	with := func(key, data string) map[string]string {
		out := map[string]string{key: data}
		for k, v := range scopes {
			out[k] = v
		}
		return out
	}
	for _, row := range []struct {
		name      string
		arrange   func(t *testing.T, r *m3b10dRekeyRig)
		operand   string
		want      map[string]string
		notListed []string
	}{
		{"scopes only; the bucket", nil, "prod:", scopes, nil},
		{"scopes only; app/", nil, "prod:app/", scopes, nil},
		{"scopes only; app/demo/", nil, "prod:app/demo/", scopes, nil},
		{"scopes only; alpha's prefix", nil, "prod:app/demo/alpha/", map[string]string{alpha: scopes[alpha]}, nil},
		{"an object outside every scope; the bucket", m3b10fWriteOutside, "prod:", with(m3b10fOutside, "outside every scope"), nil},
		{"an object outside every scope; app/", m3b10fWriteOutside, "prod:app/", scopes, nil},
		{"the instance's own copy under alpha's prefix; the bucket", m3b10fOwnCopy, "prod:", with(m3b10dLegacy, "master copy"), nil},
		{"the instance's own copy under alpha's prefix; app/demo/", m3b10fOwnCopy, "prod:app/demo/", with(m3b10dLegacy, "master copy"), nil},
		{"the instance's own copy under alpha's prefix; alpha's prefix", m3b10fOwnCopy, "prod:app/demo/alpha/",
			map[string]string{alpha: scopes[alpha], m3b10dLegacy: "master copy"}, []string{m3b10dLegacy}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			if row.arrange != nil {
				row.arrange(t, r)
			}
			prefix := strings.TrimPrefix(row.operand, "prod:")
			base := t.TempDir()
			dst := filepath.Join(base, "out")
			if err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{row.operand, dst}); err != nil {
				t.Fatalf("cp -r %s: %s", row.operand, m3b9dSaid(err))
			}
			if want := fmt.Sprintf("✓ downloaded %d object(s)\n", len(row.want)); r.out.String() != want {
				t.Errorf("cp -r %s printed %s; want %q", row.operand, printable(fmt.Sprintf("%q", r.out.String())), want)
			}
			wrote := m3b10fFiles(t, dst)
			got := map[string]string{}
			for rel, data := range wrote {
				got[prefix+rel] = data
			}
			for key, data := range row.want {
				if got[key] != data {
					t.Errorf("cp -r %s wrote %s at %s; want the object's bytes, %q", row.operand, printable(fmt.Sprintf("%q", got[key])), key, data)
				}
			}
			for key := range got {
				if _, ok := row.want[key]; !ok {
					t.Errorf("cp -r %s wrote %s, which is no object under the prefix", row.operand, printable(fmt.Sprintf("%q", key)))
				}
			}
			if entries, err := os.ReadDir(base); err != nil || len(entries) != 1 {
				t.Errorf("cp -r %s left %d entries beside the destination; want the destination alone", row.operand, len(entries))
			}
			m3b10dResolved(t, "cp -r "+row.operand, r.tokens.Resolutions(), 0, false)
			m3b10dNoWriter(t, "cp -r "+row.operand, r.cloud)
			listed := m3b10fListed(t, r, row.operand)
			if want := m3b10fKeys(row.want, row.notListed...); !slices.Equal(listed, want) {
				t.Errorf("ls %s listed %s; want %q", row.operand, printable(fmt.Sprintf("%q", listed)), want)
			}
		})
	}
}

// m3b10fOwnCopy writes "master copy" at m3b10dLegacy, under alpha's prefix,
// through the instance's own key space alone (m3b10dCopies).
func m3b10fOwnCopy(t *testing.T, r *m3b10dRekeyRig) { m3b10dCopies(t, r, false) }

// m3b10fHeldTwice is the refusal of a download of m3b10dLegacy when the
// instance's own key space and alpha's scope each hold it.
const m3b10fHeldTwice = "prod:app/demo/alpha/legacy is held in two key spaces, the instance's own key space and scope app-demo-alpha, " +
	"and a download writes one file per key; nothing was downloaded"

// m3b10fEscaped is a key under alpha's prefix holding an escape, and
// m3b10fEscapedHeldTwice the refusal of a download of it when the
// instance's own key space and alpha's scope each hold it: the key as the
// terminal shows it.
const (
	m3b10fEscaped          = "app/demo/alpha/\x1b[2Jx"
	m3b10fEscapedHeldTwice = `"prod:app/demo/alpha/\x1b[2Jx" is held in two key spaces, the instance's own key space and scope app-demo-alpha, ` +
		"and a download writes one file per key; nothing was downloaded"
)

// m3b10fBothCopies writes "master copy" at key through the instance's own
// key space and "scope copy" at key through alpha's scope.
func m3b10fBothCopies(t *testing.T, r *m3b10dRekeyRig, key string) {
	t.Helper()
	if err := m3b10dSpaceStore(t, r.dir, r.f, "").Write(t.Context(), key, []byte("master copy")); err != nil {
		stepFailed(t, "master.Write", err)
	}
	if err := m3b10dSpaceStore(t, r.dir, r.f, "app-demo-alpha").Write(t.Context(), key, []byte("scope copy")); err != nil {
		stepFailed(t, "scope.Write", err)
	}
}

// m3b10fUntouched fails t unless err is want, word for word, with exit
// code and, when kind is not "", that kind; stdout is empty; and base's
// tree is before.
func m3b10fUntouched(t *testing.T, what string, r *m3b10dRekeyRig, err error, want string, code int, kind string, base string, before map[string]string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s succeeded; want %q", what, printable(want))
	case err.Error() != want:
		t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), printable(want))
	case exitCodeOf(err) != code || (kind != "" && kindOf(classified(err)) != kind):
		t.Errorf("%s refused with exit %d and kind %s; want exit %d and kind %s", what, exitCodeOf(err), kindOf(classified(err)), code, kind)
	}
	if said := r.out.String(); said != "" {
		t.Errorf("%s printed %s; want nothing", what, printable(fmt.Sprintf("%q", said)))
	}
	m3b10fSameTree(t, what, before, treeOf(t, base))
}

// m3b10fStaged is a staging file's random part, which os.CreateTemp draws
// and printable takes only when it runs to nine digits or more.
var m3b10fStaged = regexp.MustCompile(`(\.farcast-download-)[0-9]+`)

// m3b10fSameTree fails t unless two treeOf results are the same, compared
// as sameTree compares them, naming each relative path that differs
// through printable, quoted, a staging file's random part as <digits>
// whatever its length.
func m3b10fSameTree(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	shown := func(p string) string {
		return printable(fmt.Sprintf("%q", m3b10fStaged.ReplaceAllString(p, "${1}<digits>")))
	}
	for p, b := range before {
		if a, ok := after[p]; !ok || a != b {
			t.Errorf("%s changed or removed %s", what, shown(p))
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s wrote %s", what, shown(p))
		}
	}
}

// A key held in two key spaces (fix round 2, G1): the instance's own copy
// and alpha's copy of m3b10dLegacy. cp -r of the bucket, of app/demo/ and
// of alpha's prefix, and cp of the key alone into a directory holding a
// file of the operator's, each plain, with --force and with
// --skip-existing (fix round 9, P2), refuse with msgDownloadHeldTwice's
// words, exit 1, internal, print nothing on stdout, and leave the
// destination's tree as it was: no file and no staging file, and the
// operator's file as it was. A key holding an escape is named as the
// terminal shows it, by cp -r of alpha's prefix and by cp of the key. Each
// resolved the storage read alone, and the writer's session made no call.
func TestM3b10fDownloadRefusesAKeyHeldInTwoKeySpaces(t *testing.T) {
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name      string
			recursive bool
			operand   string
			key       string
			want      string
		}{
			{"cp -r of the bucket", true, "prod:", m3b10dLegacy, m3b10fHeldTwice},
			{"cp -r of app/demo/", true, "prod:app/demo/", m3b10dLegacy, m3b10fHeldTwice},
			{"cp -r of alpha's prefix", true, "prod:app/demo/alpha/", m3b10dLegacy, m3b10fHeldTwice},
			{"cp of the key", false, "prod:" + m3b10dLegacy, m3b10dLegacy, m3b10fHeldTwice},
			{"a key holding an escape; cp -r of alpha's prefix", true, "prod:app/demo/alpha/", m3b10fEscaped, m3b10fEscapedHeldTwice},
			{"a key holding an escape; cp of the key", false, "prod:" + m3b10fEscaped, m3b10fEscaped, m3b10fEscapedHeldTwice},
		} {
			what := row.name + "; " + flags.name
			t.Run(what, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fBothCopies(t, r, row.key)
				base := t.TempDir()
				dst := filepath.Join(base, "out")
				if err := os.Mkdir(dst, 0o700); err != nil {
					stepFailed(t, "os.Mkdir", err)
				}
				writeLocalFile(t, filepath.Join(dst, "mine.txt"), []byte("the operator's"))
				before := treeOf(t, base)
				err := (&storageCpCommand{recursive: row.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{row.operand, dst})
				m3b10fUntouched(t, what, r, err, row.want, 1, kindInternal, base, before)
				m3b10dResolved(t, what, r.tokens.Resolutions(), 0, false)
				m3b10dNoWriter(t, what, r.cloud)
			})
		}
	}
}

// A download of one key (fix round 2, G1) reads it from the key space that
// holds it: the instance's own copy under alpha's prefix, held nowhere
// else; alpha's own object; and an object outside every scope, the
// instance's own. Each writes the object's bytes and prints "✓ downloaded
// 1 object(s)", having resolved the storage read alone. A key held in no
// key space is refused in the not-found words a download always gave, word
// for word, the read made through the store its key routes to, exit 1,
// and leaves the destination as it was.
func TestM3b10fDownloadOfOneKeyReadsTheKeySpaceThatHoldsIt(t *testing.T) {
	for _, row := range []struct {
		name string
		key  string
		want string
	}{
		{"the instance's own copy under alpha's prefix", m3b10dLegacy, "master copy"},
		{"alpha's own object", "app/demo/alpha/data", "written by app-demo-alpha"},
		{"the instance's own object outside every scope", m3b10fOutside, "outside every scope"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10dCopies(t, r, false)
			m3b10fWriteOutside(t, r)
			dst := filepath.Join(t.TempDir(), "got")
			if err := (&storageCpCommand{}).Run(t.Context(), r.env, []string{"prod:" + row.key, dst}); err != nil {
				t.Fatalf("cp of one key: %s", m3b9dSaid(err))
			}
			if got := readLocalFile(t, dst); got != row.want {
				t.Errorf("cp of one key wrote %s; want %q", printable(fmt.Sprintf("%q", got)), row.want)
			}
			if said := r.out.String(); said != "✓ downloaded 1 object(s)\n" {
				t.Errorf("cp of one key printed %s", printable(fmt.Sprintf("%q", said)))
			}
			m3b10dResolved(t, row.name, r.tokens.Resolutions(), 0, false)
			m3b10dNoWriter(t, row.name, r.cloud)
		})
	}

	t.Run("a key held in no key space", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10dCopies(t, r, false)
		const key = "app/demo/alpha/nothing"
		// The words a download always gave: the read through the store its
		// key routes to, alpha's, whose provider names the stored name it
		// did not find.
		stored, err := m3b10dSpaceStore(t, r.dir, r.f, "app-demo-alpha").StoredName(key)
		if err != nil {
			stepFailed(t, "store.StoredName", err)
		}
		base := t.TempDir()
		before := treeOf(t, base)
		err = (&storageCpCommand{}).Run(t.Context(), r.env, []string{"prod:" + key, filepath.Join(base, "got")})
		m3b10fUntouched(t, "cp of a key held nowhere", r, err,
			`download "app/demo/alpha/nothing": datasphere: object not found: `+stored, 1, kindInternal, base, before)
		if !errors.Is(err, datasphere.ErrObjectNotFound) {
			t.Errorf("cp of a key held nowhere = %s; want it to carry datasphere.ErrObjectNotFound", m3b9dSaid(err))
		}
	})
}

// m3b10fDamaged streams notes/big, larger than one frame, through the
// instance's own key space, and damages its stored blob's last byte, so
// that a read of it through the store writes bytes before it fails with
// datasphere.ErrIntegrity; it fails t unless it does.
func m3b10fDamaged(t *testing.T, r *m3b10dRekeyRig) {
	t.Helper()
	store := m3b10dSpaceStore(t, r.dir, r.f, "")
	if err := store.WriteStream(t.Context(), "notes/big", bytes.NewReader(framedPayload())); err != nil {
		stepFailed(t, "master.WriteStream", err)
	}
	stored, err := store.StoredName("notes/big")
	if err != nil {
		stepFailed(t, "store.StoredName", err)
	}
	r.f.mu.Lock()
	obj, ok := r.f.objects[stored]
	if ok {
		obj.Data[len(obj.Data)-1] ^= 0x01
	}
	r.f.mu.Unlock()
	if !ok {
		t.Fatal("the bucket holds no blob for notes/big")
	}
	var counted countingSink
	if err := store.ReadStream(t.Context(), "notes/big", &counted); !errors.Is(err, datasphere.ErrIntegrity) {
		t.Fatalf("a read of the damaged notes/big = %s; want it to carry datasphere.ErrIntegrity", m3b9dSaid(err))
	}
	if counted.n == 0 {
		t.Fatal("the read of the damaged notes/big failed before it wrote anything")
	}
}

// A forced download whose object fails (fix round 8, N1, t8-1) leaves its
// target as it was. notes/big is written through the instance's own key
// space, larger than one frame, with its stored blob's last byte damaged, so
// a read of it through the store writes bytes before it fails. cp --force of
// notes/big into base/big.bin and cp -r --force of notes/ into base/out,
// each over a file of the operator's at the target, big.bin and out/big,
// fail with the download's words, word for word, carrying
// datasphere.ErrIntegrity; cp --force of notes/nothing, which no key space
// holds, into base/out.txt, over a file of the operator's, fails with the
// not-found words a download always gave, word for word, carrying
// datasphere.ErrObjectNotFound. Each exits 1, internal, prints nothing on
// stdout and leaves base's tree as it was: the operator's file holds its
// bytes, and no staging file is left beside it. Each resolved the storage
// read alone, and the writer's session made no call.
func TestM3b10fForcedDownloadThatFailsLeavesItsTargetAsItWas(t *testing.T) {
	const integrity = `download "notes/big": datasphere: stored data failed integrity check`
	for _, row := range []struct {
		name      string
		recursive bool
		operand   string
		file      []string // under base, the operator's
		dst       []string // under base
	}{
		{"cp --force prod:notes/big big.bin; a damaged last frame", false, "prod:notes/big", []string{"big.bin"}, []string{"big.bin"}},
		{"cp -r --force prod:notes/ out; a damaged last frame", true, "prod:notes/", []string{"out", "big"}, []string{"out"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fDamaged(t, r)
			base := t.TempDir()
			writeLocalFile(t, filepath.Join(append([]string{base}, row.file...)...), []byte("the operator's"))
			before := treeOf(t, base)
			err := (&storageCpCommand{recursive: row.recursive, force: true}).Run(t.Context(), r.env,
				[]string{row.operand, filepath.Join(append([]string{base}, row.dst...)...)})
			m3b10fUntouched(t, row.name, r, err, integrity, 1, kindInternal, base, before)
			if !errors.Is(err, datasphere.ErrIntegrity) {
				t.Errorf("%s = %s; want it to carry datasphere.ErrIntegrity", row.name, m3b9dSaid(err))
			}
			m3b10dResolved(t, row.name, r.tokens.Resolutions(), 0, false)
			m3b10dNoWriter(t, row.name, r.cloud)
		})
	}

	t.Run("cp --force prod:notes/nothing out.txt; no key space holds it", func(t *testing.T) {
		const name = "cp --force of a key held nowhere"
		r := newM3b10fRig(t)
		stored, err := m3b10dSpaceStore(t, r.dir, r.f, "").StoredName("notes/nothing")
		if err != nil {
			stepFailed(t, "store.StoredName", err)
		}
		base := t.TempDir()
		writeLocalFile(t, filepath.Join(base, "out.txt"), []byte("the operator's"))
		before := treeOf(t, base)
		err = (&storageCpCommand{force: true}).Run(t.Context(), r.env, []string{"prod:notes/nothing", filepath.Join(base, "out.txt")})
		m3b10fUntouched(t, name, r, err, `download "notes/nothing": datasphere: object not found: `+stored, 1, kindInternal, base, before)
		if !errors.Is(err, datasphere.ErrObjectNotFound) {
			t.Errorf("%s = %s; want it to carry datasphere.ErrObjectNotFound", name, m3b9dSaid(err))
		}
		m3b10dResolved(t, name, r.tokens.Resolutions(), 0, false)
		m3b10dNoWriter(t, name, r.cloud)
	})
}

// A download of a key no store would take (fix round 2, G1) is refused
// before anything is read, as a usage error, exit 2, naming the operand as
// the terminal shows it and the rule: a key ending in "/" given without -r
// says to pass -r, and a key with an empty segment, plain or holding an
// escape, says only what was refused. No file of the configuration
// directory is read, nothing is resolved, the bucket is never called, and
// the destination is as it was.
func TestM3b10fDownloadRefusesAnInvalidKeyBeforeAnythingIsRead(t *testing.T) {
	for _, row := range []struct {
		name    string
		operand string
		want    string
	}{
		{"a prefix without -r", "prod:app/reports/",
			`refusing to download prod:app/reports/: datasphere: invalid object key: must not end in "/"; nothing was read; ` +
				`to download everything under a prefix, pass -r`},
		{"an empty segment", "prod:a//b",
			"refusing to download prod:a//b: datasphere: invalid object key: must not contain an empty segment; nothing was read"},
		{"an empty segment and an escape", "prod:a\x1b[2J//b",
			`refusing to download "prod:a\x1b[2J//b": datasphere: invalid object key: must not contain an empty segment; nothing was read`},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			reads := observeConfigReads(t)
			base := t.TempDir()
			before := treeOf(t, base)
			err := (&storageCpCommand{}).Run(t.Context(), r.env, []string{row.operand, filepath.Join(base, "got")})
			m3b10fUntouched(t, row.name, r, err, row.want, 2, "", base, before)
			if got := reads(); len(got) != 0 {
				t.Errorf("%s read %d files of the configuration directory; want none", row.name, len(got))
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", row.name, got)
			}
			if got := r.cloud.seen(); len(got) != 0 {
				t.Errorf("%s called the bucket: %v", row.name, got)
			}
		})
	}
}

// A recursive download over a prefix where the listing names less than
// the prefix holds (fix round 2, G1): an object with no header at the name
// the instance's own key space computes for a key under alpha's prefix,
// which no key space names. cp -r of alpha's prefix, and of a prefix under
// it holding an escape, named as the terminal shows it, each plain, with
// --force and with --skip-existing (fix round 9, P2), is refused with
// msgCpListingFailed's wrap of the listing's failure, word for word: the
// object's name could not be recovered, its stored data failing the
// integrity check. The refusal still carries the failure (errors.As finds
// its datasphere.NameError, at that object's name). Each exits 1,
// internal, prints nothing on stdout, and leaves the tree under the test's
// base as it was; each resolved the storage read alone, and the writer's
// session made no call.
func TestM3b10fRecursiveDownloadRefusesAListingThatNamesLessThanThePrefixHolds(t *testing.T) {
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name, prefix, wrap string
		}{
			{"alpha's prefix", "app/demo/alpha/",
				"cp -r of prod:app/demo/alpha/ could not list every object under it, so nothing was downloaded: "},
			{"a prefix holding an escape", "app/demo/alpha/\x1b[2J/",
				`cp -r of "prod:app/demo/alpha/\x1b[2J/" could not list every object under it, so nothing was downloaded: `},
		} {
			what := "cp -r of " + row.name + "; " + flags.name
			t.Run(row.name+"; "+flags.name, func(t *testing.T) {
				r := newM3b10fRig(t)
				stored, err := m3b10dSpaceStore(t, r.dir, r.f, "").StoredName(row.prefix + "broken")
				if err != nil {
					stepFailed(t, "store.StoredName", err)
				}
				if err := r.f.Put(t.Context(), testBucket, datasphere.Object{Name: stored, Data: []byte("no header")}); err != nil {
					stepFailed(t, "f.Put", err)
				}
				base := t.TempDir()
				before := treeOf(t, base)
				err = (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{"prod:" + row.prefix, filepath.Join(base, "out")})
				want := row.wrap + "datasphere: recover name of stored object " + stored + ": datasphere: stored data failed integrity check"
				m3b10fUntouched(t, what, r, err, want, 1, kindInternal, base, before)
				if ne, ok := errors.AsType[*datasphere.NameError](err); err != nil && (!ok || ne.Stored != stored) {
					t.Errorf("%s = %s; want it to carry the listing's datasphere.NameError at the object's name", what, m3b9dSaid(err))
				}
				m3b10dResolved(t, what, r.tokens.Resolutions(), 0, false)
				m3b10dNoWriter(t, what, r.cloud)
			})
		}
	}
}

// m3b10fNotes writes each of keys through the instance's own key space,
// each holding "bytes of " and its key.
func m3b10fNotes(t *testing.T, r *m3b10dRekeyRig, keys ...string) {
	t.Helper()
	store := m3b10dSpaceStore(t, r.dir, r.f, "")
	for _, key := range keys {
		if err := store.Write(t.Context(), key, []byte("bytes of "+key)); err != nil {
			stepFailed(t, "master.Write", err)
		}
	}
}

// m3b10fOneTarget is msgDownloadOneTarget's refusal of prod's keys first
// and second, in the listing's order, whose local path is target.
func m3b10fOneTarget(first, second, target string) string {
	return "prod:" + first + " and prod:" + second + " would both be written to " + target +
		", and a download writes one file per object; nothing was downloaded. Download one of the two on its own, to another path"
}

// Two keys that clean to one local path (fix round 3, H1): notes/a with
// notes/./a, and notes/a with notes/b/../a, each written through the
// instance's own key space. cp -r of the bucket and of notes/, plain, with
// --force and with --skip-existing, into a directory holding a file of the
// operator's, is refused with msgDownloadOneTarget's words, naming the two
// keys in the listing's order and the local path both clean to, exit 1,
// internal; it prints nothing on stdout and leaves the destination's tree
// as it was, no staging file among it. Each resolved the storage read
// alone, and the writer's session made no call. Through the router with
// -o json, cp -r of the bucket is the same refusal, the internal envelope
// alone on stdout, exit 1, with nothing on stderr, and the destination's
// tree as it was.
func TestM3b10fDownloadRefusesTwoKeysThatCleanToOneLocalPath(t *testing.T) {
	for _, pair := range []struct {
		name          string
		first, second string // in the listing's order
	}{
		{"notes/a and notes/./a", "notes/./a", "notes/a"},
		{"notes/a and notes/b/../a", "notes/a", "notes/b/../a"},
	} {
		for _, operand := range []struct {
			operand string
			target  []string // the local path both clean to, under the destination
		}{
			{"prod:", []string{"notes", "a"}},
			{"prod:notes/", []string{"a"}},
		} {
			for _, flags := range []struct {
				name        string
				force, skip bool
			}{
				{"plain", false, false},
				{"--force", true, false},
				{"--skip-existing", false, true},
			} {
				name := pair.name + "; cp -r " + operand.operand + "; " + flags.name
				t.Run(name, func(t *testing.T) {
					r := newM3b10fRig(t)
					m3b10fNotes(t, r, pair.first, pair.second)
					base := t.TempDir()
					dst := filepath.Join(base, "out")
					writeLocalFile(t, filepath.Join(dst, "mine.txt"), []byte("the operator's"))
					before := treeOf(t, base)
					err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
						[]string{operand.operand, dst})
					want := m3b10fOneTarget(pair.first, pair.second, filepath.Join(append([]string{dst}, operand.target...)...))
					m3b10fUntouched(t, name, r, err, want, 1, kindInternal, base, before)
					m3b10dResolved(t, name, r.tokens.Resolutions(), 0, false)
					m3b10dNoWriter(t, name, r.cloud)
				})
			}
		}
	}

	t.Run("through the router; -o json", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/./a", "notes/a")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		before := treeOf(t, base)
		out, errOut, code := farcastIn(t, r.dir, "-o", "json", "storage", "cp", "-r", "prod:", dst)
		msg, err := json.Marshal(m3b10fOneTarget("notes/./a", "notes/a", filepath.Join(dst, "notes", "a")))
		if err != nil {
			t.Fatal("the refusal's text did not encode")
		}
		envelope := `{"error":{"message":` + string(msg) + `,"code":1,"kind":"internal"}}`
		if code != 1 || strings.TrimSpace(out) != envelope || errOut != "" {
			t.Errorf("cp -r prod: -o json: exit %d, stdout %s, stderr %s; want exit 1, %s alone on stdout and nothing on stderr",
				code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), printable(envelope))
		}
		m3b10fSameTree(t, "cp -r prod: -o json", before, treeOf(t, base))
	})
}

// m3b10fFoldsCase skips t unless its temporary directory's file system
// takes a file's name with its case swapped for that file.
func m3b10fFoldsCase(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	writeLocalFile(t, filepath.Join(dir, "Probe.txt"), []byte("probe"))
	if _, err := os.Lstat(filepath.Join(dir, "pROBE.TXT")); err != nil {
		t.Skip("the temporary directory's file system tells names apart by case: a file's case-swapped name is not found")
	}
}

// Two keys whose local paths differ in case alone, on a file system that
// takes them for one file (fix round 3, H1): notes/Report.csv and
// notes/report.csv, each written through the instance's own key space, and
// cp -r of notes/. Into an empty destination, plain and with --force, it
// stops with msgDownloadSameFile's words, naming the listing's first key,
// then the second, and the second's local path, after 1 object, exit 1,
// internal, with nothing on stdout, and the destination holds one file,
// its bytes the first key's. Re-run over the plain run's output with
// --skip-existing, it stops in the same words after 0 objects, and the
// destination's tree is as it was; re-run with --force, it stops in the
// same words after 1 object, and the destination holds one file, its bytes
// the first key's. With notes/A.csv, notes/B.csv and notes/b.csv, and local
// files A.csv and B.csv of one size and one modification time, cp -r
// --skip-existing of notes/ stops in those words, naming notes/B.csv, then
// notes/b.csv, and b.csv's local path, after 0 objects, and the
// destination's tree is as it was. No run made a call on the writer's
// session.
func TestM3b10fDownloadStopsAtAKeyWhoseLocalFileItAlreadyWroteOrSkipped(t *testing.T) {
	m3b10fFoldsCase(t)
	const (
		first  = "notes/Report.csv"
		second = "notes/report.csv"
	)
	stopped := func(dst, n string) string {
		return "prod:notes/Report.csv and prod:notes/report.csv are one file on this machine, " + filepath.Join(dst, "report.csv") +
			", and a download writes one file per object; it stopped there, after " + n + " object(s) were downloaded. " +
			"Download one of the two on its own, to another path"
	}
	onlyFirst := map[string]string{"Report.csv": "bytes of " + first}
	run := func(t *testing.T, r *m3b10dRekeyRig, what, dst string, force, skip bool, want string) {
		t.Helper()
		r.out.Reset()
		err := (&storageCpCommand{recursive: true, force: force, skipExisting: skip}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		switch {
		case err == nil:
			t.Errorf("%s succeeded; want %q", what, printable(want))
		case err.Error() != want:
			t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), printable(want))
		case exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal:
			t.Errorf("%s refused with exit %d and kind %s; want exit 1 and internal", what, exitCodeOf(err), kindOf(classified(err)))
		}
		if said := r.out.String(); said != "" {
			t.Errorf("%s printed %s; want nothing", what, printable(fmt.Sprintf("%q", said)))
		}
	}
	holdsTheFirst := func(t *testing.T, what, dst string) {
		t.Helper()
		if got := m3b10fFiles(t, dst); !maps.Equal(got, onlyFirst) {
			t.Errorf("%s left %s; want %q", what, printable(fmt.Sprintf("%q", got)), onlyFirst)
		}
	}
	for _, row := range []struct {
		name  string
		force bool
	}{
		{"plain; into an empty destination", false},
		{"--force; into an empty destination", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, first, second)
			dst := filepath.Join(t.TempDir(), "out")
			run(t, r, row.name, dst, row.force, false, stopped(dst, "1"))
			holdsTheFirst(t, row.name, dst)
			m3b10dNoWriter(t, row.name, r.cloud)
		})
	}

	t.Run("--skip-existing; over the plain run's output", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, first, second)
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		run(t, r, "the plain run", dst, false, false, stopped(dst, "1"))
		before := treeOf(t, base)
		run(t, r, "the --skip-existing run", dst, false, true, stopped(dst, "0"))
		m3b10fSameTree(t, "the --skip-existing run", before, treeOf(t, base))
		holdsTheFirst(t, "the --skip-existing run", dst)
		m3b10dNoWriter(t, "the --skip-existing run", r.cloud)
	})

	t.Run("--force; over the plain run's output", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, first, second)
		dst := filepath.Join(t.TempDir(), "out")
		run(t, r, "the plain run", dst, false, false, stopped(dst, "1"))
		run(t, r, "the --force run", dst, true, false, stopped(dst, "1"))
		holdsTheFirst(t, "the --force run", dst)
		m3b10dNoWriter(t, "the --force run", r.cloud)
	})

	t.Run("--skip-existing; over two local files of one size and time", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/A.csv", "notes/B.csv", "notes/b.csv")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		at := time.Now().Add(-time.Hour).Truncate(time.Second)
		for _, name := range []string{"A.csv", "B.csv"} {
			local := filepath.Join(dst, name)
			writeLocalFile(t, local, []byte("stale"))
			if err := os.Chtimes(local, at, at); err != nil {
				stepFailed(t, "os.Chtimes", err)
			}
		}
		before := treeOf(t, base)
		r.out.Reset()
		err := (&storageCpCommand{recursive: true, skipExisting: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		m3b10fUntouched(t, "the --skip-existing run", r, err,
			"prod:notes/B.csv and prod:notes/b.csv are one file on this machine, "+filepath.Join(dst, "b.csv")+
				", and a download writes one file per object; it stopped there, after 0 object(s) were downloaded. "+
				"Download one of the two on its own, to another path",
			1, kindInternal, base, before)
		m3b10dNoWriter(t, "the --skip-existing run", r.cloud)
	})
}

// A re-run over a complete download of distinct keys (fix round 3, H1), on
// any file system: cp -r of the bucket, holding alpha's and beta's objects
// and one of the instance's own outside every scope, writes each; again
// with --skip-existing it prints "✓ downloaded 0 object(s), skipped 3" and
// leaves the destination's tree as it was, and so it does again once each
// local file holds the same bytes, "stale", with one modification time;
// and then again with --force it prints "✓ downloaded 3 object(s)" and
// leaves each file holding its object's bytes.
func TestM3b10fDownloadReRunsOverACompleteDownloadOfDistinctKeys(t *testing.T) {
	r := newM3b10fRig(t)
	m3b10fWriteOutside(t, r)
	want := map[string]string{
		"app/demo/alpha/data": "written by app-demo-alpha",
		"app/demo/beta/data":  "written by app-demo-beta",
		m3b10fOutside:         "outside every scope",
	}
	base := t.TempDir()
	dst := filepath.Join(base, "out")
	rerun := func(what string, cmd *storageCpCommand, printed string) {
		t.Helper()
		r.out.Reset()
		if err := cmd.Run(t.Context(), r.env, []string{"prod:", dst}); err != nil {
			t.Fatalf("%s: %s", what, m3b9dSaid(err))
		}
		if said := r.out.String(); said != printed {
			t.Errorf("%s printed %s; want %q", what, printable(fmt.Sprintf("%q", said)), printed)
		}
	}
	holds := func(what string) {
		t.Helper()
		if got := m3b10fFiles(t, dst); !maps.Equal(got, want) {
			t.Errorf("%s left %s; want %q", what, printable(fmt.Sprintf("%q", got)), want)
		}
	}

	rerun("cp -r prod:", &storageCpCommand{recursive: true}, "✓ downloaded 3 object(s)\n")
	holds("cp -r prod:")

	before := treeOf(t, base)
	rerun("cp -r --skip-existing prod:", &storageCpCommand{recursive: true, skipExisting: true}, "✓ downloaded 0 object(s), skipped 3\n")
	m3b10fSameTree(t, "cp -r --skip-existing prod:", before, treeOf(t, base))

	// Three files of one size and one modification time are three files.
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	for key := range want {
		local := filepath.Join(dst, filepath.FromSlash(key))
		writeLocalFile(t, local, []byte("stale"))
		if err := os.Chtimes(local, at, at); err != nil {
			stepFailed(t, "os.Chtimes", err)
		}
	}
	before = treeOf(t, base)
	rerun("cp -r --skip-existing prod: over files of one size and time", &storageCpCommand{recursive: true, skipExisting: true},
		"✓ downloaded 0 object(s), skipped 3\n")
	m3b10fSameTree(t, "cp -r --skip-existing prod: over files of one size and time", before, treeOf(t, base))

	rerun("cp -r --force prod:", &storageCpCommand{recursive: true, force: true}, "✓ downloaded 3 object(s)\n")
	holds("cp -r --force prod:")
}

// The download's "already exists" (fix round 3, H1) names the local path as
// the terminal shows it: alpha's scope holds a key holding an escape, a
// file of the operator's sits at its local path, and cp -r of alpha's
// prefix through the router, in human and in JSON output, exits 2 with
// nothing on stdout and, on stderr, the refusal naming the path quoted,
// its escape spelled out, then the usage hint, and no raw escape byte; the
// destination holds the operator's file alone, as it was.
func TestM3b10fAlreadyExistsNamesTheLocalPathAsTheTerminalShowsIt(t *testing.T) {
	for _, mode := range []struct {
		name string
		args []string
	}{
		{"human", nil},
		{"-o json", []string{"-o", "json"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			if err := m3b10dSpaceStore(t, r.dir, r.f, "app-demo-alpha").Write(t.Context(), m3b10fEscaped, []byte("written by app-demo-alpha")); err != nil {
				stepFailed(t, "scope.Write", err)
			}
			dst := filepath.Join(t.TempDir(), "out")
			mine := map[string]string{"\x1b[2Jx": "the operator's"}
			writeLocalFile(t, filepath.Join(dst, "\x1b[2Jx"), []byte("the operator's"))
			out, errOut, code := farcastIn(t, r.dir, append(slices.Clone(mode.args), "storage", "cp", "-r", "prod:app/demo/alpha/", dst)...)
			want := `farcast storage: "` + dst + `/\x1b[2Jx" already exists; pass --force to replace it or --skip-existing to leave it` +
				"\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != want {
				t.Errorf("cp -r of alpha's prefix: exit %d, stdout %s, stderr %s; want exit 2, nothing on stdout and %s",
					code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), printable(fmt.Sprintf("%q", want)))
			}
			if strings.Contains(out+errOut, "\x1b") {
				t.Errorf("cp -r of alpha's prefix printed a raw escape byte")
			}
			if got := m3b10fFiles(t, dst); !maps.Equal(got, mine) {
				t.Errorf("cp -r of alpha's prefix left %s; want the operator's file alone, as it was", printable(fmt.Sprintf("%q", got)))
			}
		})
	}
}

// The whole bucket without -r (fix round 3, H1): cp of prod:, the operand
// with no key, is refused with msgDownloadBucketWithoutR's words, as a
// usage error, exit 2. Called directly, it reads no file of the
// configuration directory and prints nothing. Through the router, in human
// and in JSON output, stdout is empty, stderr is the refusal and then the
// usage hint, and the one file of the configuration directory read is the
// router's own config.yaml. In each, nothing is resolved, the bucket is
// never called, and the destination's tree is as it was.
func TestM3b10fDownloadOfTheWholeBucketWithoutRIsRefused(t *testing.T) {
	const want = "refusing to download all of prod: without -r; nothing was read"
	untouched := func(t *testing.T, what string, r *m3b10dRekeyRig, base string, before map[string]string) {
		t.Helper()
		if got := r.tokens.Resolutions(); len(got) != 0 {
			t.Errorf("%s resolved %v; want nothing", what, got)
		}
		if got := r.cloud.seen(); len(got) != 0 {
			t.Errorf("%s called the bucket: %v", what, got)
		}
		m3b10fSameTree(t, what, before, treeOf(t, base))
	}
	setUp := func(t *testing.T) (*m3b10dRekeyRig, string, string, map[string]string) {
		t.Helper()
		r := newM3b10fRig(t)
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		writeLocalFile(t, filepath.Join(dst, "mine.txt"), []byte("the operator's"))
		return r, base, dst, treeOf(t, base)
	}

	t.Run("called directly", func(t *testing.T) {
		r, base, dst, before := setUp(t)
		reads := observeConfigReads(t)
		err := (&storageCpCommand{}).Run(t.Context(), r.env, []string{"prod:", dst})
		m3b10gRefusal(t, "cp prod:", err, want)
		if got := reads(); len(got) != 0 {
			t.Errorf("cp prod: read %d files of the configuration directory; want none", len(got))
		}
		if said := r.out.String() + r.err.String(); said != "" {
			t.Errorf("cp prod: printed %s; want nothing", printable(fmt.Sprintf("%q", said)))
		}
		untouched(t, "cp prod:", r, base, before)
	})

	for _, mode := range []struct {
		name string
		args []string
	}{
		{"human", nil},
		{"-o json", []string{"-o", "json"}},
	} {
		t.Run("through the router; "+mode.name, func(t *testing.T) {
			r, base, dst, before := setUp(t)
			reads := observeConfigReads(t)
			out, errOut, code := farcastIn(t, r.dir, append(slices.Clone(mode.args), "storage", "cp", "prod:", dst)...)
			hinted := "farcast storage: " + want + "\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != hinted {
				t.Errorf("cp prod: through the router: exit %d, stdout %s, stderr %s; want exit 2, nothing on stdout and %q",
					code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), hinted)
			}
			own := filepath.Join(string(r.dir), "config.yaml")
			for _, p := range reads() {
				if p != own {
					t.Errorf("cp prod: through the router read %s of the configuration directory; want its config.yaml alone",
						printable(fmt.Sprintf("%q", filepath.Base(p))))
				}
			}
			untouched(t, "cp prod: through the router", r, base, before)
		})
	}
}

// m3b10fFileAndDirectory is msgDownloadFileAndDirectory's refusal: prod's
// key file would be written to target, which prod's key dir needs as a
// directory.
func m3b10fFileAndDirectory(file, target, dir string) string {
	return "prod:" + file + " would be written to " + target + ", which prod:" + dir + " needs as a directory, " +
		"and a local path cannot be both; nothing was downloaded. Download one of the two on its own, to another path"
}

// A key whose local path lies under another key's (fix round 4, J1):
// notes/x with notes/x/y, notes/x/y with notes/z/../x, and notes/x with
// notes/x/y/z, each written through the instance's own key space. cp -r of
// the bucket and of notes/, plain, with --force and with --skip-existing,
// into a directory holding a file of the operator's, is refused with
// msgDownloadFileAndDirectory's words, naming the key whose file would be
// at the path, the path, and the key that needs it as a directory, exit 1,
// internal; it prints nothing on stdout and leaves the destination's tree
// as it was. Each resolved the storage read alone, and the writer's
// session made no call. cp -r of notes/, plain, run 20 times, each into a
// destination of its own, over notes/a, notes/a/b, notes/c and notes/c/d
// is each time the same refusal naming notes/a, its local path and
// notes/a/b, and over notes/a/../x/y/z, notes/x and notes/x/y naming
// notes/x/y, its local path and notes/a/../x/y/z, exit 1, internal, with
// nothing on stdout and the tree as it was. cp -r of notes/, plain, over
// notes/x and notes/../out/x/y into base/out, which the second key climbs out of and
// back into, and over notes/x and notes/x/y into base/lnk/../out, where
// lnk is a link to base/x/y, is each the same refusal, naming base/out/x,
// and base/lnk/../out/x as typed, exit 1, internal, with nothing on stdout
// and the tree as it was. Through the router with -o json, cp -r of the
// bucket over notes/x and notes/x/y is the same refusal, the internal
// envelope alone on stdout, exit 1, with nothing on stderr, and the
// destination's tree as it was.
func TestM3b10fDownloadRefusesAKeyWhoseLocalPathAnotherKeyNeedsAsADirectory(t *testing.T) {
	for _, pair := range []struct {
		name      string
		keys      []string
		file, dir string // the key whose file would be at the path, and the key that needs it as a directory
	}{
		{"notes/x with notes/x/y", []string{"notes/x", "notes/x/y"}, "notes/x", "notes/x/y"},
		{"notes/x/y with notes/z/../x", []string{"notes/x/y", "notes/z/../x"}, "notes/z/../x", "notes/x/y"},
		{"notes/x with notes/x/y/z", []string{"notes/x", "notes/x/y/z"}, "notes/x", "notes/x/y/z"},
	} {
		for _, operand := range []struct {
			operand string
			at      []string // the file's local path, under the destination
		}{
			{"prod:", []string{"notes", "x"}},
			{"prod:notes/", []string{"x"}},
		} {
			for _, flags := range []struct {
				name        string
				force, skip bool
			}{
				{"plain", false, false},
				{"--force", true, false},
				{"--skip-existing", false, true},
			} {
				name := pair.name + "; cp -r " + operand.operand + "; " + flags.name
				t.Run(name, func(t *testing.T) {
					r := newM3b10fRig(t)
					m3b10fNotes(t, r, pair.keys...)
					base := t.TempDir()
					dst := filepath.Join(base, "out")
					writeLocalFile(t, filepath.Join(dst, "mine.txt"), []byte("the operator's"))
					before := treeOf(t, base)
					err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
						[]string{operand.operand, dst})
					want := m3b10fFileAndDirectory(pair.file, filepath.Join(append([]string{dst}, operand.at...)...), pair.dir)
					m3b10fUntouched(t, name, r, err, want, 1, kindInternal, base, before)
					m3b10dResolved(t, name, r.tokens.Resolutions(), 0, false)
					m3b10dNoWriter(t, name, r.cloud)
				})
			}
		}
	}

	t.Run("a key that climbs out of the destination and back in", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/x", "notes/../out/x/y")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		writeLocalFile(t, filepath.Join(dst, "mine.txt"), []byte("the operator's"))
		before := treeOf(t, base)
		err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		m3b10fUntouched(t, "cp -r prod:notes/ out", r, err, m3b10fFileAndDirectory("notes/x", filepath.Join(dst, "x"), "notes/../out/x/y"),
			1, kindInternal, base, before)
	})

	t.Run("a destination kept as typed", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/x", "notes/x/y")
		base := t.TempDir()
		for _, d := range []string{filepath.Join(base, "x", "y"), filepath.Join(base, "x", "out")} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
		}
		if err := os.Symlink(filepath.Join(base, "x", "y"), filepath.Join(base, "lnk")); err != nil {
			stepFailed(t, "os.Symlink", err)
		}
		before := treeOf(t, base)
		dst := m3b10fSpelled(base, "lnk", "..", "out")
		err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		m3b10fUntouched(t, "cp -r prod:notes/ lnk/../out", r, err, m3b10fFileAndDirectory("notes/x", m3b10fSpelled(dst, "x"), "notes/x/y"),
			1, kindInternal, base, before)
	})

	for _, row := range []struct {
		name          string
		keys          []string
		file, at, dir string // the key whose file would be at the path, the path under the destination, and the key that needs it as a directory
	}{
		{"notes/a; notes/a/b; notes/c; notes/c/d; 20 runs", []string{"notes/a", "notes/a/b", "notes/c", "notes/c/d"}, "notes/a", "a", "notes/a/b"},
		{"notes/a/../x/y/z; notes/x; notes/x/y; 20 runs", []string{"notes/a/../x/y/z", "notes/x", "notes/x/y"}, "notes/x/y", "x/y", "notes/a/../x/y/z"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, row.keys...)
			for run := range 20 {
				what := fmt.Sprintf("cp -r prod:notes/; run %d", run+1)
				base := t.TempDir()
				dst := filepath.Join(base, "out")
				before := treeOf(t, base)
				err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
				m3b10fUntouched(t, what, r, err, m3b10fFileAndDirectory(row.file, filepath.Join(dst, filepath.FromSlash(row.at)), row.dir),
					1, kindInternal, base, before)
			}
		})
	}

	t.Run("through the router; -o json", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/x", "notes/x/y")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		before := treeOf(t, base)
		out, errOut, code := farcastIn(t, r.dir, "-o", "json", "storage", "cp", "-r", "prod:", dst)
		msg, err := json.Marshal(m3b10fFileAndDirectory("notes/x", filepath.Join(dst, "notes", "x"), "notes/x/y"))
		if err != nil {
			t.Fatal("the refusal's text did not encode")
		}
		envelope := `{"error":{"message":` + string(msg) + `,"code":1,"kind":"internal"}}`
		if code != 1 || strings.TrimSpace(out) != envelope || errOut != "" {
			t.Errorf("cp -r prod: -o json: exit %d, stdout %s, stderr %s; want exit 1, %s alone on stdout and nothing on stderr",
				code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), printable(envelope))
		}
		m3b10fSameTree(t, "cp -r prod: -o json", before, treeOf(t, base))
	})
}

// m3b10fOntoADirectory is msgDownloadOntoADirectory's stop of prod's key,
// whose local path is target, after n objects.
func m3b10fOntoADirectory(key, target, n string) string {
	return "prod:" + key + " would be written to " + target + ", which is a directory, and an object is downloaded to a file; " +
		"it stopped there, after " + n + " object(s) were downloaded. Download it on its own, to another path"
}

// A key whose local path is a directory (fix round 4, J1), whatever the
// flags. With a directory of the operator's, holding a file, at the local
// path of notes/a, and again with a link to a directory there, cp -r of
// notes/ and cp of notes/a into the destination, plain, with --force and
// with --skip-existing, each stop with msgDownloadOntoADirectory's words,
// naming notes/a and its local path, after 0 objects, exit 1, internal;
// each prints nothing on stdout and leaves the tree as it was, the
// directory, the link and what they hold among it, having resolved the
// storage read alone with no call on the writer's session. With the
// operator's file at the local path of notes/a and the operator's
// directory at that of notes/b, cp -r --skip-existing of notes/ stops in
// those words, naming notes/b and its local path, after 0 objects, exit 1,
// internal, with nothing on stdout, the tree as it was and no call on the
// writer's session. On a file
// system that takes a name with its case swapped for the same file,
// notes/X/a with notes/x, cp -r of notes/ into an empty destination,
// plain, with --force and with --skip-existing, stops in those words,
// naming notes/x and its local path, after 1 object, exit 1, internal,
// with nothing on stdout, and the destination holds X/a alone, its bytes
// notes/X/a's.
func TestM3b10fDownloadStopsAtAKeyWhoseLocalPathIsADirectory(t *testing.T) {
	for _, local := range []struct {
		name    string
		arrange func(t *testing.T, base, at string)
	}{
		{"a directory of the operator's", func(t *testing.T, _, at string) {
			writeLocalFile(t, filepath.Join(at, "mine.txt"), []byte("the operator's"))
		}},
		{"a link to a directory", func(t *testing.T, base, at string) {
			writeLocalFile(t, filepath.Join(base, "elsewhere", "theirs.txt"), []byte("not the download's"))
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			if err := os.Symlink(filepath.Join(base, "elsewhere"), at); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
		}},
	} {
		for _, cmd := range []struct {
			name      string
			recursive bool
			operand   string
		}{
			{"cp -r prod:notes/", true, "prod:notes/"},
			{"cp prod:notes/a", false, "prod:notes/a"},
		} {
			for _, flags := range []struct {
				name        string
				force, skip bool
			}{
				{"plain", false, false},
				{"--force", true, false},
				{"--skip-existing", false, true},
			} {
				name := local.name + "; " + cmd.name + "; " + flags.name
				t.Run(name, func(t *testing.T) {
					r := newM3b10fRig(t)
					m3b10fNotes(t, r, "notes/a")
					base := t.TempDir()
					dst := filepath.Join(base, "out")
					local.arrange(t, base, filepath.Join(dst, "a"))
					before := treeOf(t, base)
					err := (&storageCpCommand{recursive: cmd.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
						[]string{cmd.operand, dst})
					m3b10fUntouched(t, name, r, err, m3b10fOntoADirectory("notes/a", filepath.Join(dst, "a"), "0"), 1, kindInternal, base, before)
					m3b10dResolved(t, name, r.tokens.Resolutions(), 0, false)
					m3b10dNoWriter(t, name, r.cloud)
				})
			}
		}
	}

	t.Run("a skipped file then a directory of the operator's; cp -r --skip-existing prod:notes/", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a", "notes/b")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		writeLocalFile(t, filepath.Join(dst, "a"), []byte("the operator's"))
		writeLocalFile(t, filepath.Join(dst, "b", "mine.txt"), []byte("the operator's"))
		before := treeOf(t, base)
		err := (&storageCpCommand{recursive: true, skipExisting: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		m3b10fUntouched(t, "cp -r --skip-existing prod:notes/", r, err, m3b10fOntoADirectory("notes/b", filepath.Join(dst, "b"), "0"),
			1, kindInternal, base, before)
		m3b10dNoWriter(t, "cp -r --skip-existing prod:notes/", r.cloud)
	})

	t.Run("a directory this download made by case", func(t *testing.T) {
		m3b10fFoldsCase(t)
		for _, flags := range []struct {
			name        string
			force, skip bool
		}{
			{"plain", false, false},
			{"--force", true, false},
			{"--skip-existing", false, true},
		} {
			t.Run(flags.name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/X/a", "notes/x")
				dst := filepath.Join(t.TempDir(), "out")
				err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{"prod:notes/", dst})
				want := m3b10fOntoADirectory("notes/x", filepath.Join(dst, "x"), "1")
				switch {
				case err == nil:
					t.Errorf("%s succeeded; want %q", flags.name, printable(want))
				case err.Error() != want:
					t.Errorf("%s refused in other words\n got %q\nwant %q", flags.name, m3b9dSaid(err), printable(want))
				case exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal:
					t.Errorf("%s refused with exit %d and kind %s; want exit 1 and internal", flags.name, exitCodeOf(err), kindOf(classified(err)))
				}
				if said := r.out.String(); said != "" {
					t.Errorf("%s printed %s; want nothing", flags.name, printable(fmt.Sprintf("%q", said)))
				}
				if got, want := m3b10fFiles(t, dst), map[string]string{"X/a": "bytes of notes/X/a"}; !maps.Equal(got, want) {
					t.Errorf("%s left %s; want %q", flags.name, printable(fmt.Sprintf("%q", got)), want)
				}
				m3b10dNoWriter(t, flags.name, r.cloud)
			})
		}
	})
}

// m3b10fSpelled is elems joined by the separator and nothing cleaned: the
// path as an operator would type it.
func m3b10fSpelled(elems ...string) string { return strings.Join(elems, string(filepath.Separator)) }

// m3b10fTyped is the whole4-2 probe's tree under a new base: x/y a
// directory, lnk a link to it, x/out an empty directory and, when other,
// out/a holding "the operator's other file"; and a rig holding notes/a.
func m3b10fTyped(t *testing.T, other bool) (*m3b10dRekeyRig, string) {
	t.Helper()
	r := newM3b10fRig(t)
	m3b10fNotes(t, r, "notes/a")
	base := t.TempDir()
	for _, d := range []string{filepath.Join(base, "x", "y"), filepath.Join(base, "x", "out")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			stepFailed(t, "os.MkdirAll", err)
		}
	}
	if other {
		writeLocalFile(t, filepath.Join(base, "out", "a"), []byte("the operator's other file"))
	}
	if err := os.Symlink(filepath.Join(base, "x", "y"), filepath.Join(base, "lnk")); err != nil {
		stepFailed(t, "os.Symlink", err)
	}
	return r, base
}

// m3b10fHolds fails t unless the file at path holds want, or, with want
// "", unless nothing is at path.
func m3b10fHolds(t *testing.T, what, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	switch {
	case want == "" && !errors.Is(err, fs.ErrNotExist):
		t.Errorf("%s left something at %s; want nothing there", what, printable(fmt.Sprintf("%q", filepath.Base(path))))
	case want != "" && err != nil:
		t.Errorf("%s left nothing readable at %s: %s", what, printable(fmt.Sprintf("%q", filepath.Base(path))), printable(err.Error()))
	case want != "" && string(got) != want:
		t.Errorf("%s left %s at %s; want %q", what, printable(fmt.Sprintf("%q", got)), printable(fmt.Sprintf("%q", filepath.Base(path))), want)
	}
}

// The destination as typed (fix rounds 4 and 5, J1 and K1): base/lnk/../out,
// where lnk is a link to base/x/y, so the kernel resolves it to base/x/out,
// while base/out/a holds the operator's other file. cp of notes/a and cp -r
// of notes/ into it, with --force and plain, print "✓ downloaded 1
// object(s)", write the object's bytes at x/out/a and leave out/a as it
// was. With no base/out and an existing x/out/a, --skip-existing prints "✓
// downloaded 0 object(s), skipped 1", leaves x/out/a as it was, and
// base/out is still absent; plain over it, with out/a, they are refused,
// exit 2, naming base/lnk/../out/a as typed, and the tree is as it was.
// With no base/out, plain, they write x/out/a and base/out is still absent.
// From base as the working directory, cp -r of notes/ into lnk/../out,
// plain and with --force, prints and writes the same. From a directory of
// its own, with TMPDIR a missing directory, cp of notes/a into a.txt writes
// the object's bytes at ./a.txt and leaves nothing else there. With the
// destination typed base/x/../out, base/x a directory, and out holding sub,
// a link to far/in, cp -r of notes/ over notes/sub/../a prints "✓
// downloaded 1 object(s)", writes the bytes at out/a and nothing under
// far. With l a
// link to real/dir, cp -r of notes/ over notes/../l/x into l typed with a
// trailing separator, and into l, prints "✓ downloaded 1 object(s)" and
// warns of nothing, and real holds dir/x alone, with its bytes. From base
// as the working directory, cp -r of notes/ over notes/a and
// notes/../out/x into out/, ./out and out// prints "✓ downloaded 2
// object(s)" and warns of nothing, and base holds out/a and out/x alone,
// with their bytes; run again, plain, cp -r of notes/ is refused, a usage
// error, exit 2, naming out/x, and cp of notes/a naming out/a, each as
// cleaned. From base/work as the working directory, cp -r of notes/ over
// notes/../out/x into ../out, ../out/ and ./../out prints "✓ downloaded 1
// object(s)" and warns of nothing, and base holds out/x alone, with its
// bytes. With lnk a relative link to real/dir and real/l2 a link to
// base/far/deep, a directory, cp -r of notes/ over notes/../l2/x and
// notes/sub/../../l2/x, whose path climbs only once its inner '..' is
// cleaned (fix round 6, L1, R6-1), into base/lnk/../l2, plain, with --force
// and with --skip-existing, prints "✓ downloaded 0 object(s), skipped 2"
// and warns, in msgDownloadClimbsATypedRoot's words, that each key's path
// climbs out of base/lnk/../l2, in the listing's order, and the tree under
// far is as it was.
func TestM3b10fDownloadWritesTheDestinationAsTyped(t *testing.T) {
	type cmd struct {
		name      string
		recursive bool
		operand   string
	}
	cmds := []cmd{{"cp prod:notes/a", false, "prod:notes/a"}, {"cp -r prod:notes/", true, "prod:notes/"}}
	run := func(t *testing.T, r *m3b10dRekeyRig, c cmd, force, skip bool, dst string) error {
		t.Helper()
		r.out.Reset()
		return (&storageCpCommand{recursive: c.recursive, force: force, skipExisting: skip}).Run(t.Context(), r.env, []string{c.operand, dst})
	}
	printed := func(t *testing.T, what string, r *m3b10dRekeyRig, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %s", what, m3b9dSaid(err))
		}
		if said := r.out.String(); said != want {
			t.Errorf("%s printed %s; want %q", what, printable(fmt.Sprintf("%q", said)), want)
		}
	}
	for _, c := range cmds {
		for _, flags := range []struct {
			name  string
			force bool
		}{
			{"--force", true},
			{"plain", false},
		} {
			name := c.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r, base := m3b10fTyped(t, true)
				err := run(t, r, c, flags.force, false, m3b10fSpelled(base, "lnk", "..", "out"))
				printed(t, name, r, err, "✓ downloaded 1 object(s)\n")
				m3b10fHolds(t, name, filepath.Join(base, "x", "out", "a"), "bytes of notes/a")
				m3b10fHolds(t, name, filepath.Join(base, "out", "a"), "the operator's other file")
			})
		}

		t.Run(c.name+"; --skip-existing over an existing x/out/a", func(t *testing.T) {
			r, base := m3b10fTyped(t, false)
			writeLocalFile(t, filepath.Join(base, "x", "out", "a"), []byte("the operator's"))
			err := run(t, r, c, false, true, m3b10fSpelled(base, "lnk", "..", "out"))
			printed(t, c.name, r, err, "✓ downloaded 0 object(s), skipped 1\n")
			m3b10fHolds(t, c.name, filepath.Join(base, "x", "out", "a"), "the operator's")
			if _, err := os.Lstat(filepath.Join(base, "out")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s made base/out; want it still absent", c.name)
			}
		})

		t.Run(c.name+"; plain over an existing x/out/a", func(t *testing.T) {
			r, base := m3b10fTyped(t, true)
			writeLocalFile(t, filepath.Join(base, "x", "out", "a"), []byte("the operator's"))
			before := treeOf(t, base)
			dst := m3b10fSpelled(base, "lnk", "..", "out")
			err := run(t, r, c, false, false, dst)
			m3b10fUntouched(t, c.name, r, err,
				m3b10fSpelled(dst, "a")+" already exists; pass --force to replace it or --skip-existing to leave it", 2, "", base, before)
		})

		t.Run(c.name+"; with no base/out", func(t *testing.T) {
			r, base := m3b10fTyped(t, false)
			err := run(t, r, c, false, false, m3b10fSpelled(base, "lnk", "..", "out"))
			printed(t, c.name, r, err, "✓ downloaded 1 object(s)\n")
			m3b10fHolds(t, c.name, filepath.Join(base, "x", "out", "a"), "bytes of notes/a")
			if _, err := os.Lstat(filepath.Join(base, "out")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s made base/out; want it still absent", c.name)
			}
		})
	}

	for _, flags := range []struct {
		name  string
		force bool
	}{
		{"plain", false},
		{"--force", true},
	} {
		t.Run("a relative destination; "+flags.name, func(t *testing.T) {
			r, base := m3b10fTyped(t, true)
			t.Chdir(base)
			err := run(t, r, cmds[1], flags.force, false, m3b10fSpelled("lnk", "..", "out"))
			printed(t, "cp -r prod:notes/ lnk/../out", r, err, "✓ downloaded 1 object(s)\n")
			m3b10fHolds(t, "cp -r prod:notes/ lnk/../out", filepath.Join(base, "x", "out", "a"), "bytes of notes/a")
			m3b10fHolds(t, "cp -r prod:notes/ lnk/../out", filepath.Join(base, "out", "a"), "the operator's other file")
		})
	}

	t.Run("a bare destination name", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a")
		dir := t.TempDir()
		t.Chdir(dir)
		t.Setenv("TMPDIR", filepath.Join(dir, "missing"))
		err := run(t, r, cmds[0], false, false, "a.txt")
		printed(t, "cp prod:notes/a a.txt", r, err, "✓ downloaded 1 object(s)\n")
		if got, want := m3b10fFiles(t, dir), map[string]string{"a.txt": "bytes of notes/a"}; !maps.Equal(got, want) {
			t.Errorf("cp prod:notes/a a.txt left %s; want %q", printable(fmt.Sprintf("%q", got)), want)
		}
	})

	t.Run("a key cleaned under a link in a destination kept as typed", func(t *testing.T) {
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/sub/../a")
		base := t.TempDir()
		out := filepath.Join(base, "out")
		for _, d := range []string{filepath.Join(base, "far", "in"), filepath.Join(base, "x"), out} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
		}
		if err := os.Symlink(filepath.Join(base, "far", "in"), filepath.Join(out, "sub")); err != nil {
			stepFailed(t, "os.Symlink", err)
		}
		err := run(t, r, cmds[1], false, false, m3b10fSpelled(base, "x", "..", "out"))
		printed(t, "cp -r prod:notes/ x/../out", r, err, "✓ downloaded 1 object(s)\n")
		m3b10fHolds(t, "cp -r prod:notes/ x/../out", filepath.Join(out, "a"), "bytes of notes/sub/../a")
		if got := m3b10fFiles(t, filepath.Join(base, "far")); len(got) != 0 {
			t.Errorf("cp -r prod:notes/ x/../out wrote %s under far; want nothing there", printable(fmt.Sprintf("%q", got)))
		}
	})

	for _, typed := range []string{"l/", "l"} {
		name := "a key that climbs out of a destination typed " + typed + " and back in"
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/../l/x")
			base := t.TempDir()
			if err := os.MkdirAll(filepath.Join(base, "real", "dir"), 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			if err := os.Symlink(filepath.Join(base, "real", "dir"), filepath.Join(base, "l")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			dst := filepath.Join(base, "l")
			if typed == "l/" {
				dst += string(filepath.Separator)
			}
			err := run(t, r, cmds[1], false, false, dst)
			printed(t, name, r, err, "✓ downloaded 1 object(s)\n")
			if said := r.err.String(); said != "" {
				t.Errorf("%s warned %s; want nothing", name, printable(fmt.Sprintf("%q", said)))
			}
			if got, want := m3b10fFiles(t, filepath.Join(base, "real")), map[string]string{"dir/x": "bytes of notes/../l/x"}; !maps.Equal(got, want) {
				t.Errorf("%s left %s under real; want %q", name, printable(fmt.Sprintf("%q", got)), want)
			}
		})
	}

	for _, typed := range []string{"out/", "./out", "out//"} {
		name := "a destination typed " + typed
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/a", "notes/../out/x")
			base := t.TempDir()
			t.Chdir(base)
			dst := filepath.FromSlash(typed)
			err := run(t, r, cmds[1], false, false, dst)
			printed(t, name, r, err, "✓ downloaded 2 object(s)\n")
			if said := r.err.String(); said != "" {
				t.Errorf("%s warned %s; want nothing", name, printable(fmt.Sprintf("%q", said)))
			}
			want := map[string]string{"out/a": "bytes of notes/a", "out/x": "bytes of notes/../out/x"}
			if got := m3b10fFiles(t, base); !maps.Equal(got, want) {
				t.Errorf("%s left %s; want %q", name, printable(fmt.Sprintf("%q", got)), want)
			}
			const exists = " already exists; pass --force to replace it or --skip-existing to leave it"
			m3b10gRefusal(t, name+" again; -r", run(t, r, cmds[1], false, false, dst), m3b10fSpelled("out", "x")+exists)
			m3b10gRefusal(t, name+" again; one key", run(t, r, cmds[0], false, false, dst), m3b10fSpelled("out", "a")+exists)
		})
	}

	for _, typed := range []string{"../out", "../out/", "./../out"} {
		name := "a destination typed " + typed + " from base/work"
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/../out/x")
			base := t.TempDir()
			if err := os.MkdirAll(filepath.Join(base, "work"), 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			t.Chdir(filepath.Join(base, "work"))
			err := run(t, r, cmds[1], false, false, filepath.FromSlash(typed))
			printed(t, name, r, err, "✓ downloaded 1 object(s)\n")
			if said := r.err.String(); said != "" {
				t.Errorf("%s warned %s; want nothing", name, printable(fmt.Sprintf("%q", said)))
			}
			if got, want := m3b10fFiles(t, base), map[string]string{"out/x": "bytes of notes/../out/x"}; !maps.Equal(got, want) {
				t.Errorf("%s left %s; want %q", name, printable(fmt.Sprintf("%q", got)), want)
			}
		})
	}

	for _, flags := range []struct {
		name        string
		force, skip bool
	}{
		{"plain", false, false},
		{"--force", true, false},
		{"--skip-existing", false, true},
	} {
		name := "a key that climbs out of a destination kept as typed; " + flags.name
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/../l2/x", "notes/sub/../../l2/x")
			base := t.TempDir()
			for _, d := range []string{filepath.Join(base, "real", "dir"), filepath.Join(base, "far", "deep")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					stepFailed(t, "os.MkdirAll", err)
				}
			}
			if err := os.Symlink(m3b10fSpelled("real", "dir"), filepath.Join(base, "lnk")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			if err := os.Symlink(filepath.Join(base, "far", "deep"), filepath.Join(base, "real", "l2")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			far := treeOf(t, filepath.Join(base, "far"))
			dst := m3b10fSpelled(base, "lnk", "..", "l2")
			err := run(t, r, cmds[1], flags.force, flags.skip, dst)
			printed(t, name, r, err, "✓ downloaded 0 object(s), skipped 2\n")
			want := `Warning: skipping "notes/../l2/x": its path climbs out of ` + dst +
				", and from a destination named with '..' a climb is not followed\n" +
				`Warning: skipping "notes/sub/../../l2/x": its path climbs out of ` + dst +
				", and from a destination named with '..' a climb is not followed\n"
			if said := r.err.String(); said != want {
				t.Errorf("%s warned %s; want %s", name, printable(fmt.Sprintf("%q", said)), printable(fmt.Sprintf("%q", want)))
			}
			m3b10fSameTree(t, name+" under far", far, treeOf(t, filepath.Join(base, "far")))
		})
	}
}

// keptAsTyped, joinTyped, cleanRel's trim and localDir (fix rounds 4 and
// 5, J1 and K1): keptAsTyped holds for lnk/../out, a/../, out/missing/..
// and ../x/../y, and not for out/, ./out, out//, ../out, ../out/,
// ./../out, /../out or "". A root not kept as typed, or none, is joined as
// filepath.Join joins it; a root kept as typed keeps its spelling, its
// trailing separators trimmed, and the key's path follows it cleaned, its
// leading separators trimmed. localDir is the target up to its last
// separator, "." with none, and the root when that separator is the first
// character. localTarget's rows run with -r from w, a directory under
// t.TempDir(), which may itself lie under a link, as the working directory.
// A key whose path under the prefix starts with separators and climbs,
// notes///../a, is refused under out and under out/ in the lexical
// containment check's words; notes/../out/x maps to out/x under out, out/,
// ./out and out//, and to ../out/x under ../out, and is refused under
// lnk/../out in msgDownloadClimbsATypedRoot's words. Fix round 6, L1:
// notes/../x is refused under .., and notes/../../w/out/y under out, in the
// lexical check's words; notes/a maps to /a under /; and
// notes/sub/../../out/x, whose path climbs only once its inner '..' is
// cleaned, and notes/../x, whose path climbs out of the root and not back
// in, are each refused under lnk/../out in msgDownloadClimbsATypedRoot's
// words. Fix round 7, M1: the working directory is named w so that
// notes/../../w/out/y climbs out of out and comes back in by the working
// directory's own name, where the kernel would write it inside out, as
// round 5 did; it is refused, since containment is lexical. Under
// <cwd>/out, the working directory as os.Getwd reports it followed by out,
// the same key maps to <cwd>/out/y.
func TestM3b10fJoinTypedKeepsTheRootAsTyped(t *testing.T) {
	for _, row := range []struct {
		root string
		kept bool
	}{
		{"lnk/../out", true},
		{"a/../", true},
		{"out/missing/..", true},
		{"../x/../y", true},
		{"out/", false},
		{"./out", false},
		{"out//", false},
		{"../out", false},
		{"../out/", false},
		{"./../out", false},
		{"/../out", false},
		{"", false},
	} {
		if got := keptAsTyped(filepath.FromSlash(row.root)); got != row.kept {
			t.Errorf("keptAsTyped(%q) = %v; want %v", row.root, got, row.kept)
		}
	}
	for _, row := range []struct{ root, rel, want string }{
		{"out", "a", "out/a"},
		{"", "a", "a"},
		{"/", "a", "/a"},
		{"out", "x/./y/../z", "out/x/z"},
		{"lnk/../out", "a", "lnk/../out/a"},
		{"lnk/../out", "sub/../a", "lnk/../out/a"},
		{"lnk/../out", "/a", "lnk/../out/a"},
		{"lnk/../out//", "a", "lnk/../out/a"},
		{"out/missing/..", "a", "out/missing/../a"},
		{"out/", "a", "out/a"},
		{"out//", "x/./y/../z", "out/x/z"},
		{"./out", "a", "out/a"},
		{"../out", "../out/x", "../out/x"},
		{"//", "a", "/a"},
	} {
		if got := joinTyped(filepath.FromSlash(row.root), row.rel); got != filepath.FromSlash(row.want) {
			t.Errorf("joinTyped(%q, %q) = %s; want %q", row.root, row.rel, printable(fmt.Sprintf("%q", got)), row.want)
		}
	}
	for _, row := range []struct{ target, want string }{
		{"lnk/../out/a", "lnk/../out"},
		{"out/a", "out"},
		{"a.txt", "."},
		{"/a", "/"},
		{"x//y/a", "x//y"},
	} {
		if got := localDir(filepath.FromSlash(row.target)); got != filepath.FromSlash(row.want) {
			t.Errorf("localDir(%q) = %s; want %q", row.target, printable(fmt.Sprintf("%q", got)), row.want)
		}
	}

	w := filepath.Join(t.TempDir(), "w")
	if err := os.Mkdir(w, 0o700); err != nil {
		stepFailed(t, "os.Mkdir", err)
	}
	t.Chdir(w)
	for _, row := range []struct{ root, key, want, refusal string }{
		{"out", "notes///../a", "", `skipping "notes///../a": it does not map to a path inside out`},
		{"out/", "notes///../a", "", `skipping "notes///../a": it does not map to a path inside out/`},
		{"out", "notes/../out/x", "out/x", ""},
		{"out/", "notes/../out/x", "out/x", ""},
		{"./out", "notes/../out/x", "out/x", ""},
		{"out//", "notes/../out/x", "out/x", ""},
		{"../out", "notes/../out/x", "../out/x", ""},
		{"lnk/../out", "notes/../out/x", "",
			`skipping "notes/../out/x": its path climbs out of lnk/../out, and from a destination named with '..' a climb is not followed`},
		{"..", "notes/../x", "", `skipping "notes/../x": it does not map to a path inside ..`},
		{"out", "notes/../../w/out/y", "", `skipping "notes/../../w/out/y": it does not map to a path inside out`},
		{"/", "notes/a", "/a", ""},
		{"lnk/../out", "notes/sub/../../out/x", "",
			`skipping "notes/sub/../../out/x": its path climbs out of lnk/../out, and from a destination named with '..' a climb is not followed`},
		{"lnk/../out", "notes/../x", "",
			`skipping "notes/../x": its path climbs out of lnk/../out, and from a destination named with '..' a climb is not followed`},
	} {
		root := filepath.FromSlash(row.root)
		got, err := localTarget(root, "notes/", row.key, true)
		switch {
		case row.want == "" && err == nil:
			t.Errorf("localTarget(%q, %q) = %s; want a refusal", row.root, row.key, printable(fmt.Sprintf("%q", got)))
		case row.want == "" && err.Error() != strings.ReplaceAll(row.refusal, row.root, root):
			t.Errorf("localTarget(%q, %q) refused in other words: %s; want %q", row.root, row.key, printable(err.Error()), row.refusal)
		case row.want != "" && err != nil:
			t.Errorf("localTarget(%q, %q) refused: %s", row.root, row.key, printable(err.Error()))
		case row.want != "" && got != filepath.FromSlash(row.want):
			t.Errorf("localTarget(%q, %q) = %s; want %q", row.root, row.key, printable(fmt.Sprintf("%q", got)), row.want)
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		stepFailed(t, "os.Getwd", err)
	}
	const key = "notes/../../w/out/y"
	got, err := localTarget(filepath.Join(cwd, "out"), "notes/", key, true)
	switch want := filepath.Join(cwd, "out", "y"); {
	case err != nil:
		t.Errorf("localTarget(<cwd>/out, %q) refused: %s", key, printable(err.Error()))
	case got != want:
		t.Errorf("localTarget(<cwd>/out, %q) = %s; want %s", key, printable(fmt.Sprintf("%q", got)), printable(fmt.Sprintf("%q", want)))
	}
}

// m3b10fLinkedWorkingDirectory is r6dl-1's tree under a new base, returned:
// base/top/realproj a directory and base/top/home/proj a relative link to
// ../realproj, entered as the working directory by its link with t.Chdir,
// which sets PWD. The test is skipped, with its reason, unless os.Getwd then
// reports the path by the link, ending in home/proj.
func m3b10fLinkedWorkingDirectory(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, d := range []string{filepath.Join(base, "top", "realproj"), filepath.Join(base, "top", "home")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			stepFailed(t, "os.MkdirAll", err)
		}
	}
	if err := os.Symlink(m3b10fSpelled("..", "realproj"), filepath.Join(base, "top", "home", "proj")); err != nil {
		stepFailed(t, "os.Symlink", err)
	}
	t.Chdir(filepath.Join(base, "top", "home", "proj"))
	wd, err := os.Getwd()
	if err != nil {
		stepFailed(t, "os.Getwd", err)
	}
	if !strings.HasSuffix(wd, m3b10fSpelled("", "home", "proj")) {
		t.Skip("os.Getwd does not report the working directory by the link it was entered through, so no row here can tell")
	}
	return base
}

// m3b10fTreePaths is the set of treeOf(root)'s paths, slash-separated and
// sorted: root itself as ".", and every directory and file under it.
func m3b10fTreePaths(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	for p := range treeOf(t, root) {
		paths = append(paths, filepath.ToSlash(p))
	}
	sort.Strings(paths)
	return paths
}

// Containment without the working directory (fix round 6, L1, r6dl-1).
// From base/top/home/proj, a link to base/top/realproj, as the working
// directory, with os.Getwd reporting it by the link, plain, with --force
// and with --skip-existing: cp -r of notes/ over notes/a and
// notes/../../proj/out/x into out, and into ./out/, prints "✓ downloaded 1
// object(s), skipped 1", warns exactly that notes/../../proj/out/x does not
// map to a path inside the destination, named as typed, writes notes/a's
// bytes at base/top/realproj/out/a, which is all realproj holds, and makes
// no base/top/proj; cp -r of notes/ over notes/a and notes/../home/x into
// .. prints the same, warns exactly that notes/../home/x does not map to a
// path inside .., writes notes/a's bytes at base/top/a, leaves realproj
// empty and makes no base/home. With base/top/proj/out/x a sibling's file
// holding "a sibling's", cp -r --force of notes/ over notes/a and
// notes/../../proj/out/x into out prints the same and warns the same, and
// the file still holds "a sibling's", with base/top/proj's tree as it was.
// No run makes a call on the writer's session.
func TestM3b10fDownloadDecidesContainmentWithoutTheWorkingDirectory(t *testing.T) {
	warning := func(key, root string) string {
		return `Warning: skipping "` + key + `": it does not map to a path inside ` + root + "\n"
	}
	cp := func(t *testing.T, r *m3b10dRekeyRig, force, skip bool, root string) error {
		t.Helper()
		r.out.Reset()
		return (&storageCpCommand{recursive: true, force: force, skipExisting: skip}).Run(t.Context(), r.env, []string{"prod:notes/", root})
	}
	said := func(t *testing.T, what string, r *m3b10dRekeyRig, err error, warned string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %s", what, m3b9dSaid(err))
		}
		if got := r.out.String(); got != "✓ downloaded 1 object(s), skipped 1\n" {
			t.Errorf("%s printed %s; want %q", what, printable(fmt.Sprintf("%q", got)), "✓ downloaded 1 object(s), skipped 1\n")
		}
		if got := r.err.String(); got != warned {
			t.Errorf("%s warned %s; want %q", what, printable(fmt.Sprintf("%q", got)), warned)
		}
	}
	absent := func(t *testing.T, what, base string, elems ...string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(append([]string{base}, elems...)...)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s made %s under base; want it absent", what, strings.Join(elems, "/"))
		}
	}
	for _, flags := range m3b10fFlags {
		for _, typed := range []string{"out", "./out/"} {
			name := "cp -r prod:notes/ " + typed + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a", "notes/../../proj/out/x")
				base := m3b10fLinkedWorkingDirectory(t)
				root := filepath.FromSlash(typed)
				said(t, name, r, cp(t, r, flags.force, flags.skip, root), warning("notes/../../proj/out/x", root))
				realproj := filepath.Join(base, "top", "realproj")
				if got, want := m3b10fTreePaths(t, realproj), []string{".", "out", "out/a"}; !slices.Equal(got, want) {
					t.Errorf("%s left %s under realproj; want %q", name, printable(fmt.Sprintf("%q", got)), want)
				}
				if got, want := m3b10fFiles(t, realproj), map[string]string{"out/a": "bytes of notes/a"}; !maps.Equal(got, want) {
					t.Errorf("%s left the files %s under realproj; want %q", name, printable(fmt.Sprintf("%q", got)), want)
				}
				absent(t, name, base, "top", "proj")
				m3b10dNoWriter(t, name, r.cloud)
			})
		}

		name := "cp -r prod:notes/ ..; " + flags.name
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/a", "notes/../home/x")
			base := m3b10fLinkedWorkingDirectory(t)
			said(t, name, r, cp(t, r, flags.force, flags.skip, ".."), warning("notes/../home/x", ".."))
			m3b10fHolds(t, name, filepath.Join(base, "top", "a"), "bytes of notes/a")
			if got, want := m3b10fTreePaths(t, filepath.Join(base, "top", "realproj")), []string{"."}; !slices.Equal(got, want) {
				t.Errorf("%s left %s under realproj; want %q", name, printable(fmt.Sprintf("%q", got)), want)
			}
			absent(t, name, base, "home")
			m3b10dNoWriter(t, name, r.cloud)
		})
	}

	t.Run("cp -r --force prod:notes/ out over a file of a sibling's", func(t *testing.T) {
		const name = "cp -r --force prod:notes/ out"
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a", "notes/../../proj/out/x")
		base := m3b10fLinkedWorkingDirectory(t)
		sibling := filepath.Join(base, "top", "proj")
		writeLocalFile(t, filepath.Join(sibling, "out", "x"), []byte("a sibling's"))
		before := treeOf(t, sibling)
		said(t, name, r, cp(t, r, true, false, "out"), warning("notes/../../proj/out/x", "out"))
		m3b10fHolds(t, name, filepath.Join(sibling, "out", "x"), "a sibling's")
		m3b10fSameTree(t, name+" under proj", before, treeOf(t, sibling))
		m3b10dNoWriter(t, name, r.cloud)
	})
}

// A key that climbs out of a relative destination and comes back in by the
// working directory's own name (fix round 7, M1, r7dl-3). From
// base/top/proj, a directory entered by its own name with t.Chdir, with no
// link on the way from base, plain, with --force and with --skip-existing:
// cp -r of notes/ over notes/a and notes/../../proj/out/x into out prints
// "✓ downloaded 1 object(s), skipped 1", warns exactly that
// notes/../../proj/out/x does not map to a path inside out, and leaves out
// holding a alone, with notes/a's bytes; into <cwd>/out, the working
// directory as os.Getwd reports it followed by out, it prints "✓ downloaded
// 2 object(s)", warns of nothing, and leaves out holding a and x alone, each
// with its object's bytes. No run makes a call on the writer's session.
func TestM3b10fDownloadSkipsAKeyThatClimbsBackInByTheWorkingDirectorysName(t *testing.T) {
	const climbs = "notes/../../proj/out/x"
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name     string
			absolute bool
			printed  string
			warned   string
			holds    map[string]string // under out
		}{
			{"out", false, "✓ downloaded 1 object(s), skipped 1\n",
				`Warning: skipping "` + climbs + `": it does not map to a path inside out` + "\n",
				map[string]string{"a": "bytes of notes/a"}},
			{"<cwd>/out", true, "✓ downloaded 2 object(s)\n", "",
				map[string]string{"a": "bytes of notes/a", "x": "bytes of " + climbs}},
		} {
			name := "cp -r prod:notes/ " + row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a", climbs)
				proj := filepath.Join(t.TempDir(), "top", "proj")
				if err := os.MkdirAll(proj, 0o700); err != nil {
					stepFailed(t, "os.MkdirAll", err)
				}
				t.Chdir(proj)
				dst := "out"
				if row.absolute {
					cwd, err := os.Getwd()
					if err != nil {
						stepFailed(t, "os.Getwd", err)
					}
					dst = filepath.Join(cwd, "out")
				}
				err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{"prod:notes/", dst})
				if err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				if got := r.out.String(); got != row.printed {
					t.Errorf("%s printed %s; want %q", name, printable(fmt.Sprintf("%q", got)), row.printed)
				}
				if got := r.err.String(); got != row.warned {
					t.Errorf("%s warned %s; want %q", name, printable(fmt.Sprintf("%q", got)), row.warned)
				}
				out := filepath.Join(proj, "out")
				if got, want := m3b10fTreePaths(t, out), append([]string{"."}, m3b10fKeys(row.holds)...); !slices.Equal(got, want) {
					t.Errorf("%s left %s under out; want %q", name, printable(fmt.Sprintf("%q", got)), want)
				}
				if got := m3b10fFiles(t, out); !maps.Equal(got, row.holds) {
					t.Errorf("%s left the files %s under out; want %q", name, printable(fmt.Sprintf("%q", got)), row.holds)
				}
				m3b10dNoWriter(t, name, r.cloud)
			})
		}
	}
}

// m3b10fAlone deletes the object each scope of r holds, so the bucket
// holds only what the test writes after it.
func m3b10fAlone(t *testing.T, r *m3b10dRekeyRig) {
	t.Helper()
	for scope, key := range map[string]string{"app-demo-alpha": "app/demo/alpha/data", "app-demo-beta": "app/demo/beta/data"} {
		if err := m3b10dSpaceStore(t, r.dir, r.f, scope).Delete(t.Context(), key); err != nil {
			stepFailed(t, "scope.Delete", err)
		}
	}
}

// m3b10fSameFile is msgDownloadSameFile's stop of prod's keys earlier and
// later, one file at target, after n objects.
func m3b10fSameFile(earlier, later, target, n string) string {
	return "prod:" + earlier + " and prod:" + later + " are one file on this machine, " + target +
		", and a download writes one file per object; it stopped there, after " + n + " object(s) were downloaded. " +
		"Download one of the two on its own, to another path"
}

// Links in the destination (fix round 4, J1), on any file system. With
// the bucket holding notes/x and other/x alone, and the destination's
// notes a relative link to its directory other, cp -r of the bucket,
// plain, with --force and with --skip-existing, stops with
// msgDownloadSameFile's words, naming notes/x, then other/x, at the
// destination's other/x, after 1 object, exit 1, internal, with nothing
// on stdout, and other/x holds notes/x's bytes; with other/x already
// there, cp -r --skip-existing of the bucket stops in those words after
// 0 objects, and the destination's tree is as it was. With the
// destination's a and b hard links to one file, and the bucket holding
// notes/a, notes/b and notes/c, cp -r --skip-existing of notes/ stops in
// those words, naming notes/a, then notes/b, at b, after 0 objects, and
// the destination's tree is as it was, c not written among it; cp -r
// --force of notes/ prints "✓ downloaded 3 object(s)" and leaves a, b and
// c holding their objects' bytes. No run made a call on the writer's
// session.
func TestM3b10fDownloadStopsWhereALinkInTheDestinationMakesTwoPathsOneFile(t *testing.T) {
	linked := func(t *testing.T, present bool) (*m3b10dRekeyRig, string, string) {
		t.Helper()
		r := newM3b10fRig(t)
		m3b10fAlone(t, r)
		m3b10fNotes(t, r, "notes/x", "other/x")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		if err := os.MkdirAll(filepath.Join(dst, "other"), 0o700); err != nil {
			stepFailed(t, "os.MkdirAll", err)
		}
		if present {
			writeLocalFile(t, filepath.Join(dst, "other", "x"), []byte("the operator's"))
		}
		if err := os.Symlink("other", filepath.Join(dst, "notes")); err != nil {
			stepFailed(t, "os.Symlink", err)
		}
		return r, base, dst
	}
	stopped := func(t *testing.T, what string, r *m3b10dRekeyRig, err error, want string) {
		t.Helper()
		switch {
		case err == nil:
			t.Errorf("%s succeeded; want %q", what, printable(want))
		case err.Error() != want:
			t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), printable(want))
		case exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal:
			t.Errorf("%s refused with exit %d and kind %s; want exit 1 and internal", what, exitCodeOf(err), kindOf(classified(err)))
		}
		if said := r.out.String(); said != "" {
			t.Errorf("%s printed %s; want nothing", what, printable(fmt.Sprintf("%q", said)))
		}
	}
	for _, flags := range []struct {
		name        string
		force, skip bool
	}{
		{"plain", false, false},
		{"--force", true, false},
		{"--skip-existing", false, true},
	} {
		t.Run("a linked directory; "+flags.name, func(t *testing.T) {
			r, _, dst := linked(t, false)
			err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{"prod:", dst})
			stopped(t, flags.name, r, err, m3b10fSameFile("notes/x", "other/x", filepath.Join(dst, "other", "x"), "1"))
			if got, want := m3b10fFiles(t, filepath.Join(dst, "other")), map[string]string{"x": "bytes of notes/x"}; !maps.Equal(got, want) {
				t.Errorf("%s left %s; want %q", flags.name, printable(fmt.Sprintf("%q", got)), want)
			}
			m3b10dNoWriter(t, flags.name, r.cloud)
		})
	}

	t.Run("a linked directory with other/x already there; --skip-existing", func(t *testing.T) {
		r, base, dst := linked(t, true)
		before := treeOf(t, base)
		err := (&storageCpCommand{recursive: true, skipExisting: true}).Run(t.Context(), r.env, []string{"prod:", dst})
		m3b10fUntouched(t, "--skip-existing", r, err, m3b10fSameFile("notes/x", "other/x", filepath.Join(dst, "other", "x"), "0"),
			1, kindInternal, base, before)
		m3b10dNoWriter(t, "--skip-existing", r.cloud)
	})

	hardLinked := func(t *testing.T) (*m3b10dRekeyRig, string, string) {
		t.Helper()
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a", "notes/b", "notes/c")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		writeLocalFile(t, filepath.Join(dst, "a"), []byte("the operator's"))
		if err := os.Link(filepath.Join(dst, "a"), filepath.Join(dst, "b")); err != nil {
			stepFailed(t, "os.Link", err)
		}
		return r, base, dst
	}

	t.Run("hard links; --skip-existing", func(t *testing.T) {
		r, base, dst := hardLinked(t)
		before := treeOf(t, base)
		err := (&storageCpCommand{recursive: true, skipExisting: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		m3b10fUntouched(t, "--skip-existing", r, err, m3b10fSameFile("notes/a", "notes/b", filepath.Join(dst, "b"), "0"),
			1, kindInternal, base, before)
		m3b10dNoWriter(t, "--skip-existing", r.cloud)
	})

	t.Run("hard links; --force", func(t *testing.T) {
		r, _, dst := hardLinked(t)
		err := (&storageCpCommand{recursive: true, force: true}).Run(t.Context(), r.env, []string{"prod:notes/", dst})
		if err != nil {
			t.Fatalf("--force: %s", m3b9dSaid(err))
		}
		if said := r.out.String(); said != "✓ downloaded 3 object(s)\n" {
			t.Errorf("--force printed %s", printable(fmt.Sprintf("%q", said)))
		}
		want := map[string]string{"a": "bytes of notes/a", "b": "bytes of notes/b", "c": "bytes of notes/c"}
		if got := m3b10fFiles(t, dst); !maps.Equal(got, want) {
			t.Errorf("--force left %s; want %q", printable(fmt.Sprintf("%q", got)), want)
		}
		m3b10dNoWriter(t, "--force", r.cloud)
	})
}

// m3b10fFlags is plain, --force and --skip-existing.
var m3b10fFlags = []struct {
	name        string
	force, skip bool
}{
	{"plain", false, false},
	{"--force", true, false},
	{"--skip-existing", false, true},
}

// m3b10fNothingRead fails t unless err is a usage error, exit 2, that says
// want, word for word, stdout is empty and base's tree is before, and
// unless no file of the configuration directory was read (reads), no
// storage source was resolved and the bucket saw no call.
func m3b10fNothingRead(t *testing.T, what string, r *m3b10dRekeyRig, err error, want string, base string, before map[string]string, reads func() []string) {
	t.Helper()
	m3b10fUntouched(t, what, r, err, want, 2, "", base, before)
	if _, usage := errors.AsType[*usageError](err); err != nil && !usage {
		t.Errorf("%s refused with no usage error; want one", what)
	}
	if got := reads(); len(got) != 0 {
		t.Errorf("%s read %d files of the configuration directory; want none", what, len(got))
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got := r.cloud.seen(); len(got) != 0 {
		t.Errorf("%s called the bucket: %v", what, got)
	}
}

// m3b10fMissingBeforeDotDot is msgDownloadMissingBeforeDotDot's refusal of
// a download to dst, whose path through its last '..' is through.
func m3b10fMissingBeforeDotDot(dst, through string) string {
	return "refusing to download to " + dst + ": " + through +
		" does not exist, and a download makes no directory that a '..' after it climbs out of; nothing was read"
}

// A destination with a missing component before a '..' (fix round 5, K1).
// cp -r of notes/ into base/missing/../out, base/out/missing/..,
// base/m1/m2/../../out and base/x/../missing/../out, with base/x a
// directory, and cp of notes/a into base/missing/../a.txt, each over the
// operator's file at the path the kernel would resolve the target to and
// over nothing, and cp -r of notes/ and cp of notes/a into base/file/../out,
// with base/file a regular file, plain, with --force and with
// --skip-existing, are each refused with msgDownloadMissingBeforeDotDot's
// words, naming the destination and its path through its last '..', a
// usage error, exit 2, with nothing on stdout; base's tree is as it was,
// the operator's file among it and no missing, m1, out/missing or
// x/missing in it; no file of the configuration directory was read,
// nothing was resolved and the bucket saw no call. cp -r of notes/ into
// base/x/../out, with base/x a directory, plain, with --force and with
// --skip-existing, prints "✓ downloaded 1 object(s)" and writes the
// object's bytes at base/out/a. The places of the checks before the record
// (fix round 6, L1, R6-2), each plain, with --force and with
// --skip-existing, with nothing on stdout, base's tree as it was, no file of
// the configuration directory read, nothing resolved and no call on the
// bucket, each a usage error, exit 2: cp of prod: into base/missing/../out,
// and into "" from base as the working directory, is refused with
// msgDownloadBucketWithoutR's words; cp of prod:notes/ into
// base/missing/../out with msgDownloadPrefixWithoutR's, and of
// prod:notes//a into it with msgDownloadInvalidKey's; and cp of
// prod:notes/a into base/missing/../newdir/ and into base/missing/../newdir/.
// with msgDownloadMissingBeforeDotDot's, naming base/missing/.. as the path
// through the last '..'.
func TestM3b10fDownloadRefusesAMissingComponentBeforeADotDot(t *testing.T) {
	for _, row := range []struct {
		name      string
		recursive bool
		dst       []string // under base, as typed
		through   []string // under base, as typed
		x, file   bool     // base/x a directory, and base/file a regular file
		over      []string // the operator's file under base, or nil
	}{
		{"missing/../out; over nothing", true, []string{"missing", "..", "out"}, []string{"missing", ".."}, false, false, nil},
		{"missing/../out; over out/a", true, []string{"missing", "..", "out"}, []string{"missing", ".."}, false, false, []string{"out", "a"}},
		{"out/missing/..; over nothing", true, []string{"out", "missing", ".."}, []string{"out", "missing", ".."}, false, false, nil},
		{"out/missing/..; over out/a", true, []string{"out", "missing", ".."}, []string{"out", "missing", ".."}, false, false, []string{"out", "a"}},
		{"m1/m2/../../out; over nothing", true, []string{"m1", "m2", "..", "..", "out"}, []string{"m1", "m2", "..", ".."}, false, false, nil},
		{"m1/m2/../../out; over out/a", true, []string{"m1", "m2", "..", "..", "out"}, []string{"m1", "m2", "..", ".."}, false, false,
			[]string{"out", "a"}},
		{"x/../missing/../out; over nothing", true, []string{"x", "..", "missing", "..", "out"}, []string{"x", "..", "missing", ".."}, true, false, nil},
		{"x/../missing/../out; over out/a", true, []string{"x", "..", "missing", "..", "out"}, []string{"x", "..", "missing", ".."}, true, false,
			[]string{"out", "a"}},
		{"missing/../a.txt; over nothing", false, []string{"missing", "..", "a.txt"}, []string{"missing", ".."}, false, false, nil},
		{"missing/../a.txt; over a.txt", false, []string{"missing", "..", "a.txt"}, []string{"missing", ".."}, false, false, []string{"a.txt"}},
		{"file/../out", true, []string{"file", "..", "out"}, []string{"file", ".."}, false, true, nil},
		{"file/../out", false, []string{"file", "..", "out"}, []string{"file", ".."}, false, true, nil},
	} {
		c := struct{ name, operand string }{"cp prod:notes/a", "prod:notes/a"}
		if row.recursive {
			c.name, c.operand = "cp -r prod:notes/", "prod:notes/"
		}
		for _, flags := range m3b10fFlags {
			name := c.name + "; " + row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				if row.x {
					if err := os.Mkdir(filepath.Join(base, "x"), 0o700); err != nil {
						stepFailed(t, "os.Mkdir", err)
					}
				}
				if row.file {
					writeLocalFile(t, filepath.Join(base, "file"), []byte("the operator's file"))
				}
				if row.over != nil {
					writeLocalFile(t, filepath.Join(append([]string{base}, row.over...)...), []byte("the operator's"))
				}
				before := treeOf(t, base)
				reads := observeConfigReads(t)
				dst := m3b10fSpelled(append([]string{base}, row.dst...)...)
				err := (&storageCpCommand{recursive: row.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{c.operand, dst})
				m3b10fNothingRead(t, name, r, err, m3b10fMissingBeforeDotDot(dst, m3b10fSpelled(append([]string{base}, row.through...)...)),
					base, before, reads)
			})
		}
	}

	for _, flags := range m3b10fFlags {
		name := "cp -r prod:notes/; x/../out; " + flags.name
		t.Run(name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/a")
			base := t.TempDir()
			if err := os.Mkdir(filepath.Join(base, "x"), 0o700); err != nil {
				stepFailed(t, "os.Mkdir", err)
			}
			err := (&storageCpCommand{recursive: true, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
				[]string{"prod:notes/", m3b10fSpelled(base, "x", "..", "out")})
			if err != nil {
				t.Fatalf("%s: %s", name, m3b9dSaid(err))
			}
			if said := r.out.String(); said != "✓ downloaded 1 object(s)\n" {
				t.Errorf("%s printed %s", name, printable(fmt.Sprintf("%q", said)))
			}
			m3b10fHolds(t, name, filepath.Join(base, "out", "a"), "bytes of notes/a")
		})
	}

	for _, row := range []struct {
		name    string
		operand string
		dst     []string // under base, as typed; nil for "" from base as the working directory
		want    func(dst, base string) string
	}{
		{"cp prod: missing/../out", "prod:", []string{"missing", "..", "out"}, func(string, string) string {
			return "refusing to download all of prod: without -r; nothing was read"
		}},
		{"cp prod:notes/ missing/../out", "prod:notes/", []string{"missing", "..", "out"}, func(string, string) string {
			return `refusing to download prod:notes/: datasphere: invalid object key: must not end in "/"; nothing was read; ` +
				`to download everything under a prefix, pass -r`
		}},
		{"cp prod:notes//a missing/../out", "prod:notes//a", []string{"missing", "..", "out"}, func(string, string) string {
			return "refusing to download prod:notes//a: datasphere: invalid object key: must not contain an empty segment; nothing was read"
		}},
		{"cp prod: an empty destination", "prod:", nil, func(string, string) string {
			return "refusing to download all of prod: without -r; nothing was read"
		}},
		{"cp prod:notes/a missing/../newdir/", "prod:notes/a", []string{"missing", "..", "newdir", ""}, func(dst, base string) string {
			return m3b10fMissingBeforeDotDot(dst, m3b10fSpelled(base, "missing", ".."))
		}},
		{"cp prod:notes/a missing/../newdir/.", "prod:notes/a", []string{"missing", "..", "newdir", "."}, func(dst, base string) string {
			return m3b10fMissingBeforeDotDot(dst, m3b10fSpelled(base, "missing", ".."))
		}},
	} {
		for _, flags := range m3b10fFlags {
			name := row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				dst := ""
				if row.dst == nil {
					t.Chdir(base)
				} else {
					dst = m3b10fSpelled(append([]string{base}, row.dst...)...)
				}
				before := treeOf(t, base)
				reads := observeConfigReads(t)
				err := (&storageCpCommand{force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{row.operand, dst})
				m3b10fNothingRead(t, name, r, err, row.want(dst, base), base, before, reads)
			})
		}
	}
}

// m3b10fNoSuchDirectory is msgDownloadNoSuchDirectory's refusal of a
// download to dst.
func m3b10fNoSuchDirectory(dst string) string {
	return "refusing to download to " + dst +
		": a destination ending in a separator, alone or followed by '.', names a directory, and there is no directory there; nothing was read"
}

// A destination of one key spelled as a directory (fix rounds 5 and 6, K1
// and L1): ending in a separator, alone or followed by '.'. cp of notes/a
// into base/newdir/, base/newdir/., base/newdir/./. and base/newdir/sub/.,
// with no newdir, into base/x/../newdir/., with base/x a directory and no
// newdir, and into base/file.txt/ and base/file.txt/., with file.txt a
// regular file, plain, with --force and with --skip-existing, are each
// refused with msgDownloadNoSuchDirectory's words, a usage error, exit 2,
// with nothing on stdout; base's tree is as it was, newdir still absent and
// file.txt as it was; no file of the configuration directory was read,
// nothing was resolved and the bucket saw no call. cp of notes/a into
// base/dir/ and base/dir/., with dir an existing directory, into
// base/lnkdir/ and base/lnkdir/., with lnkdir a link to the directory
// base/elsewhere, and into . from base as the working directory, and cp -r
// of notes/ into base/newdir/ and base/newdir/., with no newdir, each
// plain, with --force and with --skip-existing, print "✓ downloaded 1
// object(s)" and write the object's bytes at dir/a, elsewhere/a, base/a and
// newdir/a. Fix round 7, M1, r7dl-1: from base as the working directory,
// with base/far/deep a directory and base/x a relative link to far/deep,
// plain, with --force and with --skip-existing, with base/newdir a
// directory and no base/far/newdir, cp of notes/a into x/../newdir/ and
// into x/../newdir/. are each refused with msgDownloadNoSuchDirectory's
// words, naming the destination as typed, a usage error, exit 2, with
// nothing on stdout; base's tree is as it was; no file of the configuration
// directory was read, nothing was resolved and the bucket saw no call. With
// base/far/newdir a directory and no base/newdir, the same two print "✓
// downloaded 1 object(s)", write the object's bytes at base/far/newdir/a,
// and make nothing at base/newdir. Fix round 8, N1, dl8-1: from base as the
// working directory, with lnkdir a relative link to the directory
// base/elsewhere, cp of notes/a into lnkdir and into its absolute spelling
// from os.Getwd, each with no separator, plain, with --force and with
// --skip-existing, print "✓ downloaded 1 object(s)", write the object's bytes
// at base/elsewhere/a, and leave lnkdir a link.
func TestM3b10fDownloadOfOneKeyToADirectorySpellingNeedsADirectory(t *testing.T) {
	mkdir := func(name string) func(t *testing.T, base string) {
		return func(t *testing.T, base string) {
			t.Helper()
			if err := os.Mkdir(filepath.Join(base, name), 0o700); err != nil {
				stepFailed(t, "os.Mkdir", err)
			}
		}
	}
	file := func(t *testing.T, base string) {
		t.Helper()
		writeLocalFile(t, filepath.Join(base, "file.txt"), []byte("the operator's"))
	}
	nothing := func(*testing.T, string) {}
	lnkdir := func(t *testing.T, base string) {
		t.Helper()
		mkdir("elsewhere")(t, base)
		if err := os.Symlink("elsewhere", filepath.Join(base, "lnkdir")); err != nil {
			stepFailed(t, "os.Symlink", err)
		}
	}
	farDeep := func(t *testing.T, base string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(base, "far", "deep"), 0o700); err != nil {
			stepFailed(t, "os.MkdirAll", err)
		}
		if err := os.Symlink(m3b10fSpelled("far", "deep"), filepath.Join(base, "x")); err != nil {
			stepFailed(t, "os.Symlink", err)
		}
	}
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name    string
			arrange func(t *testing.T, base string)
			typed   []string // under base, as typed
		}{
			{"newdir/ missing", nothing, []string{"newdir", ""}},
			{"file.txt/ a regular file", file, []string{"file.txt", ""}},
			{"newdir/. missing", nothing, []string{"newdir", "."}},
			{"newdir/./. missing", nothing, []string{"newdir", ".", "."}},
			{"newdir/sub/. missing", nothing, []string{"newdir", "sub", "."}},
			{"x/../newdir/. missing; x a directory", mkdir("x"), []string{"x", "..", "newdir", "."}},
			{"file.txt/. a regular file", file, []string{"file.txt", "."}},
		} {
			name := "cp prod:notes/a; " + row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				row.arrange(t, base)
				before := treeOf(t, base)
				reads := observeConfigReads(t)
				dst := m3b10fSpelled(append([]string{base}, row.typed...)...)
				err := (&storageCpCommand{force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{"prod:notes/a", dst})
				m3b10fNothingRead(t, name, r, err, m3b10fNoSuchDirectory(dst), base, before, reads)
			})
		}

		for _, row := range []struct {
			name      string
			recursive bool
			operand   string
			arrange   func(t *testing.T, base string)
			typed     []string // under base, as typed, or, with relative or absolute, from base as the working directory
			relative  bool
			at        string // where the bytes land, under base
			absolute  bool   // typed under the working directory as os.Getwd names it
			link      string // under base, a link the download must leave a link
		}{
			{"cp prod:notes/a; dir/ a directory", false, "prod:notes/a", mkdir("dir"), []string{"dir", ""}, false, "dir", false, ""},
			{"cp prod:notes/a; dir/. a directory", false, "prod:notes/a", mkdir("dir"), []string{"dir", "."}, false, "dir", false, ""},
			{"cp prod:notes/a; lnkdir/ a link to a directory", false, "prod:notes/a", lnkdir, []string{"lnkdir", ""}, false, "elsewhere", false, ""},
			{"cp prod:notes/a; lnkdir/. a link to a directory", false, "prod:notes/a", lnkdir, []string{"lnkdir", "."}, false, "elsewhere", false, ""},
			{"cp prod:notes/a; lnkdir with no separator a link to a directory", false, "prod:notes/a", lnkdir, []string{"lnkdir"}, true, "elsewhere", false, "lnkdir"},
			{"cp prod:notes/a; lnkdir absolute with no separator a link to a directory", false, "prod:notes/a", lnkdir, []string{"lnkdir"}, false, "elsewhere", true, "lnkdir"},
			{"cp prod:notes/a; . the working directory", false, "prod:notes/a", nothing, []string{"."}, true, "", false, ""},
			{"cp -r prod:notes/; newdir/ missing", true, "prod:notes/", nothing, []string{"newdir", ""}, false, "newdir", false, ""},
			{"cp -r prod:notes/; newdir/. missing", true, "prod:notes/", nothing, []string{"newdir", "."}, false, "newdir", false, ""},
		} {
			name := row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				row.arrange(t, base)
				dst := m3b10fSpelled(append([]string{base}, row.typed...)...)
				switch {
				case row.relative:
					t.Chdir(base)
					dst = m3b10fSpelled(row.typed...)
				case row.absolute:
					t.Chdir(base)
					cwd, err := os.Getwd()
					if err != nil {
						stepFailed(t, "os.Getwd", err)
					}
					dst = m3b10fSpelled(append([]string{cwd}, row.typed...)...)
				}
				err := (&storageCpCommand{recursive: row.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{row.operand, dst})
				if err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				if said := r.out.String(); said != "✓ downloaded 1 object(s)\n" {
					t.Errorf("%s printed %s", name, printable(fmt.Sprintf("%q", said)))
				}
				m3b10fHolds(t, name, filepath.Join(base, row.at, "a"), "bytes of notes/a")
				if row.link != "" {
					if info, err := os.Lstat(filepath.Join(base, row.link)); err != nil || info.Mode()&fs.ModeSymlink == 0 {
						t.Errorf("%s left %s no link; want it the link it was", name, printable(fmt.Sprintf("%q", row.link)))
					}
				}
			})
		}

		// x is a relative link to far/deep, so the kernel resolves x/.. to far,
		// while the destination cleaned, newdir, names base/newdir.
		for _, typed := range [][]string{{"x", "..", "newdir", ""}, {"x", "..", "newdir", "."}} {
			dst := m3b10fSpelled(typed...)
			name := "cp prod:notes/a " + filepath.ToSlash(dst) + "; x a link to far/deep; newdir beside x and none in far; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				farDeep(t, base)
				mkdir("newdir")(t, base)
				t.Chdir(base)
				before := treeOf(t, base)
				reads := observeConfigReads(t)
				err := (&storageCpCommand{force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{"prod:notes/a", dst})
				m3b10fNothingRead(t, name, r, err, m3b10fNoSuchDirectory(dst), base, before, reads)
			})

			name = "cp prod:notes/a " + filepath.ToSlash(dst) + "; x a link to far/deep; newdir in far and none beside x; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				farDeep(t, base)
				mkdir(filepath.Join("far", "newdir"))(t, base)
				t.Chdir(base)
				err := (&storageCpCommand{force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{"prod:notes/a", dst})
				if err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				if said := r.out.String(); said != "✓ downloaded 1 object(s)\n" {
					t.Errorf("%s printed %s", name, printable(fmt.Sprintf("%q", said)))
				}
				m3b10fHolds(t, name, filepath.Join(base, "far", "newdir", "a"), "bytes of notes/a")
				if _, err := os.Lstat(filepath.Join(base, "newdir")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s made newdir beside x; want nothing there", name)
				}
			})
		}
	}
}

// The directories a download makes are owner-only (fix round 8, N1,
// dl8-2). From base as the working directory, with notes/a and notes/sub/b
// written through the instance's own key space, plain, with --force and
// with --skip-existing: cp -r of notes/ into out/deep prints "✓ downloaded
// 2 object(s)" and makes out, out/deep and out/deep/sub, each a directory
// of mode 0700, and out/deep/a and out/deep/sub/b, each a regular file of
// mode 0600 holding its object's bytes; cp of notes/sub/b into out/deep/b
// prints "✓ downloaded 1 object(s)" and makes out and out/deep, each a
// directory of mode 0700, and out/deep/b, a regular file of mode 0600
// holding notes/sub/b's bytes. Nothing else is made under base.
func TestM3b10fDownloadMakesItsDirectoriesOwnerOnly(t *testing.T) {
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name      string
			recursive bool
			operand   string
			dst       []string          // from base as the working directory
			dirs      []string          // under base, slash-separated
			files     map[string]string // under base, slash-separated, and their bytes
			said      string
		}{
			{"cp -r prod:notes/ out/deep", true, "prod:notes/", []string{"out", "deep"}, []string{"out", "out/deep", "out/deep/sub"},
				map[string]string{"out/deep/a": "bytes of notes/a", "out/deep/sub/b": "bytes of notes/sub/b"}, "✓ downloaded 2 object(s)\n"},
			{"cp prod:notes/sub/b out/deep/b", false, "prod:notes/sub/b", []string{"out", "deep", "b"}, []string{"out", "out/deep"},
				map[string]string{"out/deep/b": "bytes of notes/sub/b"}, "✓ downloaded 1 object(s)\n"},
		} {
			name := row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a", "notes/sub/b")
				base := t.TempDir()
				t.Chdir(base)
				err := (&storageCpCommand{recursive: row.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{row.operand, m3b10fSpelled(row.dst...)})
				if err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				if said := r.out.String(); said != row.said {
					t.Errorf("%s printed %s; want %q", name, printable(fmt.Sprintf("%q", said)), row.said)
				}
				for _, dir := range row.dirs {
					info, err := os.Lstat(filepath.Join(base, filepath.FromSlash(dir)))
					switch {
					case err != nil:
						t.Errorf("%s made no %s: %s", name, dir, printable(err.Error()))
					case !info.IsDir():
						t.Errorf("%s made %s a %s; want a directory", name, dir, info.Mode().Type())
					case info.Mode().Perm() != 0o700:
						t.Errorf("%s made %s of mode %#o; want 0700", name, dir, info.Mode().Perm())
					}
				}
				want := []string{"."}
				want = append(want, row.dirs...)
				for file, held := range row.files {
					path := filepath.Join(base, filepath.FromSlash(file))
					m3b10fHolds(t, name, path, held)
					info, err := os.Lstat(path)
					switch {
					case err != nil:
						t.Errorf("%s made no %s: %s", name, file, printable(err.Error()))
					case !info.Mode().IsRegular():
						t.Errorf("%s made %s a %s; want a regular file", name, file, info.Mode().Type())
					case info.Mode().Perm() != 0o600:
						t.Errorf("%s made %s of mode %#o; want 0600", name, file, info.Mode().Perm())
					}
					want = append(want, file)
				}
				sort.Strings(want)
				if got := m3b10fTreePaths(t, base); !slices.Equal(got, want) {
					t.Errorf("%s left %s under base; want %q", name, printable(fmt.Sprintf("%q", got)), want)
				}
			})
		}
	}
}

// An empty destination (fix round 6, L1, whole6 F1), from base as the
// working directory, base holding the operator's a. cp -r of notes/ and cp
// of notes/a into "", plain, with --force and with --skip-existing, are
// each refused with msgDownloadEmptyDestination's words, a usage error,
// exit 2, with nothing on stdout; base's tree is as it was, a still holding
// "the operator's a"; no file of the configuration directory was read,
// nothing was resolved and the bucket saw no call. Through the router, in
// human and in JSON output, cp -r --force of notes/ into "" exits 2, with
// nothing on stdout and, on stderr, the refusal and then the usage hint;
// nothing was resolved, the bucket saw no call, and base's tree is as it
// was.
func TestM3b10fDownloadRefusesAnEmptyDestination(t *testing.T) {
	const want = "refusing to download to an empty path; name the file or directory to download to, or . for the working directory; nothing was read"
	setUp := func(t *testing.T) (*m3b10dRekeyRig, string, map[string]string) {
		t.Helper()
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a", "notes/b")
		base := t.TempDir()
		writeLocalFile(t, filepath.Join(base, "a"), []byte("the operator's a"))
		t.Chdir(base)
		return r, base, treeOf(t, base)
	}
	for _, c := range []struct {
		name      string
		recursive bool
		operand   string
	}{
		{"cp -r prod:notes/", true, "prod:notes/"},
		{"cp prod:notes/a", false, "prod:notes/a"},
	} {
		for _, flags := range m3b10fFlags {
			name := c.name + "; an empty destination; " + flags.name
			t.Run(name, func(t *testing.T) {
				r, base, before := setUp(t)
				reads := observeConfigReads(t)
				err := (&storageCpCommand{recursive: c.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env,
					[]string{c.operand, ""})
				m3b10fNothingRead(t, name, r, err, want, base, before, reads)
				m3b10fHolds(t, name, filepath.Join(base, "a"), "the operator's a")
			})
		}
	}

	for _, mode := range []struct {
		name string
		args []string
	}{
		{"human", nil},
		{"-o json", []string{"-o", "json"}},
	} {
		t.Run("through the router; cp -r --force prod:notes/ to an empty destination; "+mode.name, func(t *testing.T) {
			r, base, before := setUp(t)
			out, errOut, code := farcastIn(t, r.dir, append(slices.Clone(mode.args), "storage", "cp", "-r", "--force", "prod:notes/", "")...)
			hinted := "farcast storage: " + want + "\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != hinted {
				t.Errorf("cp -r --force prod:notes/ through the router: exit %d, stdout %s, stderr %s; want exit 2, nothing on stdout and %q",
					code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), hinted)
			}
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("cp -r --force prod:notes/ through the router resolved %v; want nothing", got)
			}
			if got := r.cloud.seen(); len(got) != 0 {
				t.Errorf("cp -r --force prod:notes/ through the router called the bucket: %v", got)
			}
			m3b10fSameTree(t, "cp -r --force prod:notes/ through the router", before, treeOf(t, base))
		})
	}
}

// m3b10fUnderAFile is msgDownloadUnderAFile's stop of prod's key, whose
// local path lies under file, after n objects.
func m3b10fUnderAFile(key, file, n string) string {
	return "prod:" + key + " would be written under " + file + ", which is a file, and a local path cannot be both; " +
		"it stopped there, after " + n + " object(s) were downloaded. Download it on its own, to another path"
}

// m3b10fStopped fails t unless err is want, word for word, exit 1,
// internal, and stdout is empty.
func m3b10fStopped(t *testing.T, what string, r *m3b10dRekeyRig, err error, want string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s succeeded; want %q", what, printable(want))
	case err.Error() != want:
		t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), printable(want))
	case exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal:
		t.Errorf("%s refused with exit %d and kind %s; want exit 1 and internal", what, exitCodeOf(err), kindOf(classified(err)))
	}
	if said := r.out.String(); said != "" {
		t.Errorf("%s printed %s; want nothing", what, printable(fmt.Sprintf("%q", said)))
	}
}

// A key whose local path lies under a file (fix round 5, K1), whatever the
// flags: each run below but two, named so, is plain, with --force and with
// --skip-existing, and each but the router's makes no call on the writer's
// session. With the operator's file at
// the destination's x, cp -r of notes/ over notes/a and notes/x/y stops in
// msgDownloadUnderAFile's words, naming notes/x/y and the destination's x,
// after 1 object, exit 1, internal, with nothing on stdout, and the
// destination holds a, with notes/a's bytes, and x as it was; with the
// operator's file at a too, cp -r --skip-existing of notes/ alone stops in
// those words after 0 objects, and the tree is as it was. Over notes/x/y/z
// alone, with the operator's file at the destination's x, cp -r of notes/
// stops in those words, naming notes/x/y/z and the destination's x, after
// 0 objects, and the tree is as it was. With the bucket holding
// a/x and z/x/y alone, and the destination's z a relative link to its
// directory a, cp -r of the bucket stops in those words, naming z/x/y and
// the destination's z/x, after 1 object, and a holds x alone, with a/x's
// bytes. With the bucket holding notes/x/y and other/x alone, and the
// destination's notes a relative link to its directory other, cp -r of the
// bucket stops in msgDownloadOntoADirectory's words, naming other/x and its
// local path, after 1 object, and other holds x/y alone, with notes/x/y's
// bytes. On a file system that takes a name with its case swapped for the
// same file, cp -r of notes/ over notes/B and notes/b/c stops in
// msgDownloadUnderAFile's words, naming notes/b/c and the destination's b,
// after 1 object, and the destination holds B alone, with notes/B's bytes.
// cp of notes/a into base/file.txt/out.txt, with file.txt the operator's
// file, stops in those words, naming notes/a and base/file.txt, after 0
// objects, and base's tree is as it was. With the destination's ro a
// directory of mode 0o500, cp -r of notes/ over notes/ro/sub/x fails with
// an error that carries fs.ErrPermission and is not msgDownloadUnderAFile's,
// and the destination holds no file. So do, exit 1, with base's tree as it
// was, cp -r of notes/ over notes/lnk/sub/x into the destination, whose lnk
// is a relative link to its directory ro, of mode 0o500, and cp -r of
// notes/ over notes/sub/x into base/outlnk, a relative link to base/ro, of
// mode 0o500 (fix round 6, L1, texts6 F1). Through the router with -o json alone,
// the first run, plain, is the same stop, the internal envelope alone on
// stdout, exit 1, with nothing on stderr.
func TestM3b10fDownloadStopsAtAKeyWhoseLocalPathLiesUnderAFile(t *testing.T) {
	operatorsFile := func(t *testing.T, present bool) (*m3b10dRekeyRig, string, string) {
		t.Helper()
		r := newM3b10fRig(t)
		m3b10fNotes(t, r, "notes/a", "notes/x/y")
		base := t.TempDir()
		dst := filepath.Join(base, "out")
		writeLocalFile(t, filepath.Join(dst, "x"), []byte("the operator's x"))
		if present {
			writeLocalFile(t, filepath.Join(dst, "a"), []byte("the operator's a"))
		}
		return r, base, dst
	}
	cp := func(t *testing.T, r *m3b10dRekeyRig, recursive bool, force, skip bool, operand, dst string) error {
		t.Helper()
		r.out.Reset()
		return (&storageCpCommand{recursive: recursive, force: force, skipExisting: skip}).Run(t.Context(), r.env, []string{operand, dst})
	}
	holds := func(t *testing.T, what, root string, want map[string]string) {
		t.Helper()
		if got := m3b10fFiles(t, root); !maps.Equal(got, want) {
			t.Errorf("%s left %s; want %q", what, printable(fmt.Sprintf("%q", got)), want)
		}
	}
	for _, flags := range m3b10fFlags {
		t.Run("the operator's file; "+flags.name, func(t *testing.T) {
			r, _, dst := operatorsFile(t, false)
			err := cp(t, r, true, flags.force, flags.skip, "prod:notes/", dst)
			m3b10fStopped(t, flags.name, r, err, m3b10fUnderAFile("notes/x/y", filepath.Join(dst, "x"), "1"))
			holds(t, flags.name, dst, map[string]string{"a": "bytes of notes/a", "x": "the operator's x"})
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		t.Run("the operator's file two levels up; "+flags.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/x/y/z")
			base := t.TempDir()
			dst := filepath.Join(base, "out")
			writeLocalFile(t, filepath.Join(dst, "x"), []byte("the operator's x"))
			before := treeOf(t, base)
			err := cp(t, r, true, flags.force, flags.skip, "prod:notes/", dst)
			m3b10fUntouched(t, flags.name, r, err, m3b10fUnderAFile("notes/x/y/z", filepath.Join(dst, "x"), "0"), 1, kindInternal, base, before)
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		t.Run("a linked directory; "+flags.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fAlone(t, r)
			m3b10fNotes(t, r, "a/x", "z/x/y")
			dst := filepath.Join(t.TempDir(), "out")
			if err := os.MkdirAll(filepath.Join(dst, "a"), 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			if err := os.Symlink("a", filepath.Join(dst, "z")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			err := cp(t, r, true, flags.force, flags.skip, "prod:", dst)
			m3b10fStopped(t, flags.name, r, err, m3b10fUnderAFile("z/x/y", filepath.Join(dst, "z", "x"), "1"))
			holds(t, flags.name, filepath.Join(dst, "a"), map[string]string{"x": "bytes of a/x"})
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		t.Run("the forward order through a link; "+flags.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fAlone(t, r)
			m3b10fNotes(t, r, "notes/x/y", "other/x")
			dst := filepath.Join(t.TempDir(), "out")
			if err := os.MkdirAll(filepath.Join(dst, "other"), 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			if err := os.Symlink("other", filepath.Join(dst, "notes")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
			err := cp(t, r, true, flags.force, flags.skip, "prod:", dst)
			m3b10fStopped(t, flags.name, r, err, m3b10fOntoADirectory("other/x", filepath.Join(dst, "other", "x"), "1"))
			holds(t, flags.name, filepath.Join(dst, "other"), map[string]string{"x/y": "bytes of notes/x/y"})
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		t.Run("a single key under a file; "+flags.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/a")
			base := t.TempDir()
			writeLocalFile(t, filepath.Join(base, "file.txt"), []byte("the operator's"))
			before := treeOf(t, base)
			err := cp(t, r, false, flags.force, flags.skip, "prod:notes/a", filepath.Join(base, "file.txt", "out.txt"))
			m3b10fUntouched(t, flags.name, r, err, m3b10fUnderAFile("notes/a", filepath.Join(base, "file.txt"), "0"), 1, kindInternal, base, before)
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		t.Run("another failure; "+flags.name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root makes a directory under one of mode 0o500")
			}
			r := newM3b10fRig(t)
			m3b10fNotes(t, r, "notes/ro/sub/x")
			dst := filepath.Join(t.TempDir(), "out")
			ro := filepath.Join(dst, "ro")
			if err := os.MkdirAll(ro, 0o700); err != nil {
				stepFailed(t, "os.MkdirAll", err)
			}
			if err := os.Chmod(ro, 0o500); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(ro, 0o700); err != nil {
					t.Errorf("restore the mode of ro: %s", printable(err.Error()))
				}
			})
			err := cp(t, r, true, flags.force, flags.skip, "prod:notes/", dst)
			switch {
			case err == nil:
				t.Errorf("%s succeeded; want the failure to make ro/sub", flags.name)
			case !errors.Is(err, fs.ErrPermission):
				t.Errorf("%s = %s; want it to carry fs.ErrPermission", flags.name, m3b9dSaid(err))
			case strings.Contains(err.Error(), "which is a file"):
				t.Errorf("%s = %s; want the failure to make ro/sub, not msgDownloadUnderAFile", flags.name, m3b9dSaid(err))
			}
			holds(t, flags.name, dst, map[string]string{})
			m3b10dNoWriter(t, flags.name, r.cloud)
		})

		for _, row := range []struct {
			name string
			key  string
			link []string // under base, a relative link to ro beside it
			dst  []string // under base
		}{
			{"a link on the way to a directory of mode 0o500", "notes/lnk/sub/x", []string{"out", "lnk"}, []string{"out"}},
			{"a destination that is a link to a directory of mode 0o500", "notes/sub/x", []string{"outlnk"}, []string{"outlnk"}},
		} {
			name := row.name + "; " + flags.name
			t.Run(name, func(t *testing.T) {
				if os.Geteuid() == 0 {
					t.Skip("root makes a directory under one of mode 0o500")
				}
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, row.key)
				base := t.TempDir()
				link := filepath.Join(append([]string{base}, row.link...)...)
				ro := filepath.Join(filepath.Dir(link), "ro")
				if err := os.MkdirAll(ro, 0o700); err != nil {
					stepFailed(t, "os.MkdirAll", err)
				}
				if err := os.Symlink("ro", link); err != nil {
					stepFailed(t, "os.Symlink", err)
				}
				if err := os.Chmod(ro, 0o500); err != nil {
					stepFailed(t, "os.Chmod", err)
				}
				t.Cleanup(func() {
					if err := os.Chmod(ro, 0o700); err != nil {
						t.Errorf("restore the mode of ro: %s", printable(err.Error()))
					}
				})
				before := treeOf(t, base)
				err := cp(t, r, true, flags.force, flags.skip, "prod:notes/", filepath.Join(append([]string{base}, row.dst...)...))
				switch {
				case err == nil:
					t.Errorf("%s succeeded; want the failure to make the directory under ro", name)
				case !errors.Is(err, fs.ErrPermission):
					t.Errorf("%s = %s; want it to carry fs.ErrPermission", name, m3b9dSaid(err))
				case strings.Contains(err.Error(), "which is a file"):
					t.Errorf("%s = %s; want the failure to make the directory under ro, not msgDownloadUnderAFile", name, m3b9dSaid(err))
				case exitCodeOf(err) != 1:
					t.Errorf("%s exits %d; want 1", name, exitCodeOf(err))
				}
				m3b10fSameTree(t, name, before, treeOf(t, base))
				m3b10dNoWriter(t, name, r.cloud)
			})
		}
	}

	t.Run("the operator's file with a present too; --skip-existing", func(t *testing.T) {
		r, base, dst := operatorsFile(t, true)
		before := treeOf(t, base)
		err := cp(t, r, true, false, true, "prod:notes/", dst)
		m3b10fUntouched(t, "--skip-existing", r, err, m3b10fUnderAFile("notes/x/y", filepath.Join(dst, "x"), "0"), 1, kindInternal, base, before)
		m3b10dNoWriter(t, "--skip-existing", r.cloud)
	})

	t.Run("case folding", func(t *testing.T) {
		m3b10fFoldsCase(t)
		for _, flags := range m3b10fFlags {
			t.Run(flags.name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/B", "notes/b/c")
				dst := filepath.Join(t.TempDir(), "out")
				err := cp(t, r, true, flags.force, flags.skip, "prod:notes/", dst)
				m3b10fStopped(t, flags.name, r, err, m3b10fUnderAFile("notes/b/c", filepath.Join(dst, "b"), "1"))
				holds(t, flags.name, dst, map[string]string{"B": "bytes of notes/B"})
				m3b10dNoWriter(t, flags.name, r.cloud)
			})
		}
	})

	t.Run("through the router; -o json", func(t *testing.T) {
		r, _, dst := operatorsFile(t, false)
		out, errOut, code := farcastIn(t, r.dir, "-o", "json", "storage", "cp", "-r", "prod:notes/", dst)
		msg, err := json.Marshal(m3b10fUnderAFile("notes/x/y", filepath.Join(dst, "x"), "1"))
		if err != nil {
			t.Fatal("the stop's text did not encode")
		}
		envelope := `{"error":{"message":` + string(msg) + `,"code":1,"kind":"internal"}}`
		if code != 1 || strings.TrimSpace(out) != envelope || errOut != "" {
			t.Errorf("cp -r prod:notes/ -o json: exit %d, stdout %s, stderr %s; want exit 1, %s alone on stdout and nothing on stderr",
				code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), printable(envelope))
		}
	})
}

// m3b10fLinkKept fails t unless path is a link to the name "nowhere", as
// the test made it.
func m3b10fLinkKept(t *testing.T, what, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		t.Errorf("%s left no link at its target: %s", what, printable(err.Error()))
	case info.Mode()&os.ModeSymlink == 0:
		t.Errorf("%s replaced the link at its target with %s", what, info.Mode())
	default:
		if to, err := os.Readlink(path); err != nil || to != "nowhere" {
			t.Errorf("%s changed where the link at its target leads", what)
		}
	}
}

// A link that leads nowhere at a download's target (fix round 9, P2,
// dl9-2): cp of notes/a to base/dangling, and cp -r of notes/ to base/out
// with out/a, each a link to the missing name "nowhere". Plain, each is
// refused as a usage error, exit 2, in the words "<target> already exists;
// pass --force to replace it or --skip-existing to leave it" exactly,
// naming the link; it prints nothing on stdout and leaves the tree under
// the test's base as it was, the link still a link to "nowhere". With
// --skip-existing each prints "✓ downloaded 0 object(s), skipped 1" and
// leaves the tree and the link as they were. With --force each prints "✓
// downloaded 1 object(s)", and the target is a regular file, mode 0600,
// holding notes/a's bytes. Each resolved the storage read alone, and the
// writer's session made no call.
func TestM3b10fDownloadOfALinkThatLeadsNowhereAtTheTarget(t *testing.T) {
	for _, flags := range m3b10fFlags {
		for _, row := range []struct {
			name      string
			recursive bool
		}{
			{"cp of notes/a to a link", false},
			{"cp -r of notes/ over a link at out/a", true},
		} {
			what := row.name + "; " + flags.name
			t.Run(what, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a")
				base := t.TempDir()
				link := filepath.Join(base, "dangling")
				operand, dst := "prod:notes/a", link
				if row.recursive {
					dst = filepath.Join(base, "out")
					if err := os.Mkdir(dst, 0o700); err != nil {
						stepFailed(t, "os.Mkdir", err)
					}
					link, operand = filepath.Join(dst, "a"), "prod:notes/"
				}
				if err := os.Symlink("nowhere", link); err != nil {
					stepFailed(t, "os.Symlink", err)
				}
				before := treeOf(t, base)
				err := (&storageCpCommand{recursive: row.recursive, force: flags.force, skipExisting: flags.skip}).Run(t.Context(), r.env, []string{operand, dst})
				switch {
				case flags.force:
					if err != nil {
						t.Fatalf("%s: %s", what, m3b9dSaid(err))
					}
					if said := r.out.String(); said != "✓ downloaded 1 object(s)\n" {
						t.Errorf("%s printed %s", what, printable(fmt.Sprintf("%q", said)))
					}
					info, err := os.Lstat(link)
					switch {
					case err != nil:
						t.Fatalf("%s left nothing at its target: %s", what, printable(err.Error()))
					case !info.Mode().IsRegular() || info.Mode().Perm() != 0o600:
						t.Errorf("%s left %s at its target; want a regular file, mode 0600", what, info.Mode())
					}
					if got := readLocalFile(t, link); got != "bytes of notes/a" {
						t.Errorf("%s wrote %s; want notes/a's bytes", what, printable(fmt.Sprintf("%q", got)))
					}
				case flags.skip:
					if err != nil {
						t.Fatalf("%s: %s", what, m3b9dSaid(err))
					}
					if said := r.out.String(); said != "✓ downloaded 0 object(s), skipped 1\n" {
						t.Errorf("%s printed %s", what, printable(fmt.Sprintf("%q", said)))
					}
					m3b10fSameTree(t, what, before, treeOf(t, base))
					m3b10fLinkKept(t, what, link)
				default:
					m3b10fUntouched(t, what, r, err, link+" already exists; pass --force to replace it or --skip-existing to leave it",
						2, "", base, before)
					if _, usage := errors.AsType[*usageError](err); err != nil && !usage {
						t.Errorf("%s refused with no usage error; want one", what)
					}
					m3b10fLinkKept(t, what, link)
				}
				m3b10dResolved(t, what, r.tokens.Resolutions(), 0, false)
				m3b10dNoWriter(t, what, r.cloud)
			})
		}
	}
}

// cp -r of a prefix with no trailing '/' (fix round 9, P2, dl9-3), pinned
// as it is: the known gap of the unaligned prefix. Over notes/a, notes.txt
// and notes-old/b, written through the instance's own key space, with the
// rig's scoped objects deleted (m3b10fAlone), `cp -r prod:notes out`, from
// t.Chdir(base), takes every key that starts with notes and maps each to
// its remainder, cut mid-name. With --force it prints "✓ downloaded 3
// object(s)", and out holds exactly a, .txt and -old/b, each its object's
// bytes; an operator's file at out/.txt is replaced. Plain, over an
// operator's file at out/.txt, it stops as a usage error, exit 2, in the
// words "out/.txt already exists; pass --force to replace it or
// --skip-existing to leave it" exactly, with nothing on stdout; out/-old/b
// is already written, and out/.txt is as it was. None prints anything on
// stderr; each resolved the storage read alone, and the writer's session
// made no call.
func TestM3b10fRecursiveDownloadOfAPrefixWithNoTrailingSeparator(t *testing.T) {
	all := map[string]string{"a": "bytes of notes/a", ".txt": "bytes of notes.txt", "-old/b": "bytes of notes-old/b"}
	for _, row := range []struct {
		name     string
		force    bool
		existing bool
		want     string // the refusal; "" when the run goes through
		files    map[string]string
	}{
		{"--force", true, false, "", all},
		{"--force over an operator's out/.txt", true, true, "", all},
		{"plain over an operator's out/.txt", false, true,
			"out/.txt already exists; pass --force to replace it or --skip-existing to leave it",
			map[string]string{"-old/b": "bytes of notes-old/b", ".txt": "the operator's hidden file"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10fRig(t)
			m3b10fAlone(t, r)
			m3b10fNotes(t, r, "notes/a", "notes.txt", "notes-old/b")
			base := t.TempDir()
			t.Chdir(base)
			if err := os.Mkdir("out", 0o700); err != nil {
				stepFailed(t, "os.Mkdir", err)
			}
			if row.existing {
				writeLocalFile(t, filepath.Join("out", ".txt"), []byte("the operator's hidden file"))
			}
			what := "cp -r prod:notes out; " + row.name
			err := (&storageCpCommand{recursive: true, force: row.force}).Run(t.Context(), r.env, []string{"prod:notes", "out"})
			if row.want == "" {
				if err != nil {
					t.Fatalf("%s: %s", what, m3b9dSaid(err))
				}
				if said := r.out.String(); said != "✓ downloaded 3 object(s)\n" {
					t.Errorf("%s printed %s", what, printable(fmt.Sprintf("%q", said)))
				}
			} else {
				_, usage := errors.AsType[*usageError](err)
				switch {
				case err == nil:
					t.Errorf("%s succeeded; want %q", what, row.want)
				case err.Error() != row.want || exitCodeOf(err) != 2 || !usage:
					t.Errorf("%s = %s, exit %d; want the usage error %q, exit 2", what, m3b9dSaid(err), exitCodeOf(err), row.want)
				}
				if said := r.out.String(); said != "" {
					t.Errorf("%s printed %s; want nothing", what, printable(fmt.Sprintf("%q", said)))
				}
			}
			if said := r.err.String(); said != "" {
				t.Errorf("%s said %s on stderr; want nothing", what, printable(fmt.Sprintf("%q", said)))
			}
			if got := m3b10fFiles(t, filepath.Join(base, "out")); !maps.Equal(got, row.files) {
				t.Errorf("%s left %s; want %q", what, printable(fmt.Sprintf("%q", got)), row.files)
			}
			m3b10dResolved(t, what, r.tokens.Resolutions(), 0, false)
			m3b10dNoWriter(t, what, r.cloud)
		})
	}
}

// m3b10fStorageSource is storage.go as the test binary was built from it, an
// overlay's included.
//
//go:embed storage.go
var m3b10fStorageSource string

// The docs of localTarget, joinTyped and cleanRel (fix round 8, N1, t8-5,
// r8rc-1 and t8-4), their wrapping collapsed, are each word for word the
// test's text, read from storage.go as the test binary was built from it,
// an overlay's included. localTarget's begins "localTarget maps a logical
// key to its local target for the destination root.", keeps its refusals in
// the sentence that begins "With recursive it refuses (localTargetUnder)",
// and ends "Without recursive it refuses nothing: a last element of '.' or
// '..' names a directory, where the download stops
// (msgDownloadOntoADirectory)."; joinTyped's begins "joinTyped is rel under
// root: with -r, the key's path under the prefix; for a single key into an
// existing directory, the key's last element (localTarget)."; cleanRel's
// begins "cleanRel is joinTyped's rel,".
func TestM3b10fTheTargetHelpersDocsSayWhatTheyAreGiven(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "storage.go", m3b10fStorageSource, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		stepFailed(t, "parser.ParseFile", err)
	}
	docs := map[string]string{}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Doc != nil {
			docs[fn.Name.Name] = m3b10eFlat(fn.Doc.Text())
		}
	}
	for _, row := range []struct{ name, doc string }{
		{"localTarget", "localTarget maps a logical key to its local target for the destination root. Which rule makes the " +
			"target depends on the mode. With recursive, the target is the destination joined with the key's path under the " +
			"prefix. For a single key into an existing directory, the target is the destination joined with the key's last " +
			"element (filepath.Base). Both are joinTyped's: filepath.Join's join, or the destination as typed where cleaning it " +
			"would drop a '..' the kernel follows, so a destination spelled through a link and `..` names what the kernel " +
			"resolves it to, and every text that names the target names it so. A single key to any other destination is " +
			"written at, and named as, the destination exactly as typed. With recursive it refuses (localTargetUnder) a key " +
			"whose path does not lie strictly inside root, decided lexically and never against the working directory, and, " +
			"under a root kept as typed (keptAsTyped), a key whose path climbs (msgDownloadClimbsATypedRoot), which the kernel " +
			"would follow from what root resolves to. Without recursive it refuses nothing: a last element of '.' or '..' " +
			"names a directory, where the download stops (msgDownloadOntoADirectory)."},
		{"joinTyped", "joinTyped is rel under root: with -r, the key's path under the prefix; for a single key into an " +
			"existing directory, the key's last element (localTarget). rel is cleaned (cleanRel). A root not kept as typed " +
			"(keptAsTyped), \"\" among them, is joined as filepath.Join joins it, so out/, ./out and out// name out/rel, and " +
			"../out names ../out/rel. A root kept as typed keeps the operator's spelling, its trailing separators trimmed, and " +
			"rel follows it after one separator, so `lnk/../out` stays `lnk/../out` and names what the kernel resolves it to, " +
			"where filepath.Join would clean it to `out`."},
		{"cleanRel", "cleanRel is joinTyped's rel, its `.` and `..` cleaned away and its leading separators trimmed, which " +
			"filepath.Join would have absorbed: a key never names the file system's root, and a leading `..` it keeps."},
	} {
		doc, ok := docs[row.name]
		switch {
		case !ok:
			t.Errorf("storage.go has no documented func %s", row.name)
		case doc != row.doc:
			t.Errorf("%s's doc, its wrapping collapsed, says\n%s\nwant\n%s", row.name, doc, row.doc)
		}
	}
}

// Fix round 9, P4 (the dimension sweep): storage cp's download checks its
// record and its read's source under -r, --force and --skip-existing, each
// alone, and on each record of storageReadRecordCells
// (runStorageReadCells): the rows of storageReadRows, for prod:notes/a to
// out; and with prod's keyring here, under -r and with a bucket recorded
// without CreatedAt (with -r), the download of a prefix that holds nothing
// reads it once and downloads nothing; and with a bucket recorded without
// CreatedAt, cp -r of alpha's prefix, where an object with no header names
// less than the prefix holds, is refused in msgCpListingFailed's wrap
// after the storage read alone, with nothing written (m3b10fUntouched).
// And the download's tests of what it reads, refuses and writes after the
// read, each on its own rigs, pass with each rig's bucket recorded without
// CreatedAt (m3b10fRecordCell): a key held in two key spaces, two keys to
// one path, a key another key needs as a directory, a key that climbs, a
// file this download wrote or skipped, a local path that is a directory or
// lies under a file, an existing target, a link that leads nowhere, and
// the reads of every key space.
func TestM3b10fDownloadChecksItsRecordInEveryFlagAndRecord(t *testing.T) {
	cells := append([]storageReadCell{{name: "-r", flags: []string{"-r"}}, {name: "--force", flags: []string{"--force"}},
		{name: "--skip-existing", flags: []string{"--skip-existing"}}}, storageReadRecordCells()...)
	rows := append(storageReadRows([]string{"prod:notes/a", "out"}), storageReadRow{name: "a prefix that holds nothing", flags: []string{"-r"}, args: []string{"prod:notes/", "out"},
		prepare: func(t *testing.T, dir config.Dir) { fixtureKeyringHere(t, dir, "prod") }, reads: 1,
		want: func(_ *testing.T, _ config.Dir, _ storageReadCell, json bool) m3b10cOutcome {
			if json {
				return m3b10cOutcome{stdout: `{"direction":"download","instance":"prod","bucket":"` + dataBucket + `","objects":0,"status":"copied"}` + "\n"}
			}
			return m3b10cOutcome{stdout: "✓ downloaded 0 object(s)\n"}
		},
		in: func(c storageReadCell) bool { return c.name == "-r" || c.name == "a bucket recorded without CreatedAt" }})
	runStorageReadCells(t, rows, cells, func(t *testing.T, flags []string) Command { return withFlags(t, &storageCpCommand{}, flags...) })
	// Every download test on newM3b10fRig's rigs, with each rig's bucket
	// recorded without CreatedAt (m3b10fRecordCell).
	t.Run("the download's tests; a bucket recorded without CreatedAt", func(t *testing.T) {
		m3b10fRecordCell = func(t *testing.T, dir config.Dir) {
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
		}
		t.Cleanup(func() { m3b10fRecordCell = nil })
		for _, test := range []struct {
			name string
			run  func(*testing.T)
		}{
			{"AlreadyExistsNamesTheLocalPathAsTheTerminalShowsIt", TestM3b10fAlreadyExistsNamesTheLocalPathAsTheTerminalShowsIt},
			{"DownloadDecidesContainmentWithoutTheWorkingDirectory", TestM3b10fDownloadDecidesContainmentWithoutTheWorkingDirectory},
			{"DownloadOfALinkThatLeadsNowhereAtTheTarget", TestM3b10fDownloadOfALinkThatLeadsNowhereAtTheTarget},
			{"DownloadOfOneKeyReadsTheKeySpaceThatHoldsIt", TestM3b10fDownloadOfOneKeyReadsTheKeySpaceThatHoldsIt},
			{"DownloadRefusesAKeyHeldInTwoKeySpaces", TestM3b10fDownloadRefusesAKeyHeldInTwoKeySpaces},
			{"DownloadRefusesAKeyWhoseLocalPathAnotherKeyNeedsAsADirectory", TestM3b10fDownloadRefusesAKeyWhoseLocalPathAnotherKeyNeedsAsADirectory},
			{"DownloadRefusesTwoKeysThatCleanToOneLocalPath", TestM3b10fDownloadRefusesTwoKeysThatCleanToOneLocalPath},
			{"DownloadSkipsAKeyThatClimbsBackInByTheWorkingDirectorysName", TestM3b10fDownloadSkipsAKeyThatClimbsBackInByTheWorkingDirectorysName},
			{"DownloadStopsAtAKeyWhoseLocalFileItAlreadyWroteOrSkipped", TestM3b10fDownloadStopsAtAKeyWhoseLocalFileItAlreadyWroteOrSkipped},
			{"DownloadStopsAtAKeyWhoseLocalPathIsADirectory", TestM3b10fDownloadStopsAtAKeyWhoseLocalPathIsADirectory},
			{"DownloadStopsAtAKeyWhoseLocalPathLiesUnderAFile", TestM3b10fDownloadStopsAtAKeyWhoseLocalPathLiesUnderAFile},
			{"DownloadStopsWhereALinkInTheDestinationMakesTwoPathsOneFile", TestM3b10fDownloadStopsWhereALinkInTheDestinationMakesTwoPathsOneFile},
			{"RecursiveDownloadReadsEveryKeySpace", TestM3b10fRecursiveDownloadReadsEveryKeySpace},
		} {
			t.Run(test.name, test.run)
		}
	})
	// The listing's refusal, with a bucket recorded without CreatedAt.
	t.Run("a listing that names less than the prefix holds; a bucket recorded without CreatedAt", func(t *testing.T) {
		const what = "cp -r of alpha's prefix"
		r := newM3b10fRig(t)
		m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
		stored, err := m3b10dSpaceStore(t, r.dir, r.f, "").StoredName("app/demo/alpha/broken")
		if err != nil {
			stepFailed(t, "store.StoredName", err)
		}
		if err := r.f.Put(t.Context(), testBucket, datasphere.Object{Name: stored, Data: []byte("no header")}); err != nil {
			stepFailed(t, "f.Put", err)
		}
		base := t.TempDir()
		before := treeOf(t, base)
		err = withFlags(t, &storageCpCommand{}, "-r").Run(t.Context(), r.env, []string{"prod:app/demo/alpha/", filepath.Join(base, "out")})
		want := "cp -r of prod:app/demo/alpha/ could not list every object under it, so nothing was downloaded: " +
			"datasphere: recover name of stored object " + stored + ": datasphere: stored data failed integrity check"
		m3b10fUntouched(t, what, r, err, want, 1, kindInternal, base, before)
		m3b10dResolved(t, what, r.tokens.Resolutions(), 0, false)
		m3b10dNoWriter(t, what, r.cloud)
	})
}
