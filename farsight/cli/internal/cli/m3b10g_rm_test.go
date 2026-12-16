package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// ADR 0024 M3b.10, fix round 2, G2: storage rm without -r refuses an operand
// that is not a whole key before anything is read, naming it; a keyed rm of
// a key held in one of the two key spaces that can hold it names nothing as
// skipped; and rm -r refuses a listing that names less than its prefix holds
// before it asks, naming the prefix. Fix round 3, H3: of two invalid
// operands the first is named, in either order, and so is the first prefix
// whose listing failed; rm of the whole bucket without -r is refused before
// anything is read; and under an application's prefix ls lists that
// application's key space alone, while rm -r and cp -r of the prefix take
// the instance's own copy there too. What a command said is shown through
// printable. No test here reaches the GCS adapter: every session opens a
// journaled fake registered for the test.

// m3b10gSeeded is what newM3b10dRig seeds for the invalid operand rows: an
// object a valid operand names, and one under the prefix an operand names
// without -r.
var m3b10gSeeded = map[string][]byte{"a/1": []byte("1"), "app/reports/q3.csv": []byte("q3")}

// m3b10gRefusal fails t unless err is want, word for word, and a usage
// error, exit 2.
func m3b10gRefusal(t *testing.T, what string, err error, want string) {
	t.Helper()
	_, usage := errors.AsType[*usageError](err)
	switch {
	case err == nil:
		t.Errorf("%s succeeded; want %q", what, printable(want))
	case err.Error() != want:
		t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), printable(want))
	case !usage || exitCodeOf(err) != 2:
		t.Errorf("%s refused with exit %d; want a usage error, exit 2", what, exitCodeOf(err))
	}
}

// m3b10gNothingRead fails t unless r resolved nothing, its bucket saw no
// call, and both of m3b10gSeeded's objects remain.
func m3b10gNothingRead(t *testing.T, what string, r *m3b10dRig) {
	t.Helper()
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got := r.cloud.seen(); len(got) != 0 {
		t.Errorf("%s called the bucket: %v", what, got)
	}
	if got := r.remaining(t); !slices.Equal(got, []string{"a/1", "app/reports/q3.csv"}) {
		t.Errorf("%s left %v; want both objects", what, got)
	}
}

// A keyed rm whose operand is not a whole key (fix round 2, G2) is refused
// before anything is read, as a usage error, exit 2, naming the first such
// operand, with its instance, as the terminal shows it, and the rule: a key
// ending in "/" says to pass -r; a key with an empty segment, plain or
// holding an escape and after a valid operand, says only what was refused.
// Of two such operands, a key with an empty segment and a prefix, the first
// given is named, in either order (fix round 3, H3).
// In a terminal no answer is read and nothing is asked; under --yes and
// through the router, in JSON and in human output, the same words, with
// nothing on stdout. No file of the configuration directory is read by the
// direct runs; in every row nothing is resolved, the bucket is never called,
// and both objects remain.
func TestM3b10gKeyedRmRefusesAnInvalidOperandBeforeAnythingIsRead(t *testing.T) {
	const (
		prefix = `refusing to delete prod:app/reports/: datasphere: invalid object key: must not end in "/"; ` +
			`nothing was read or deleted; to delete everything under a prefix, pass -r`
		segment = "refusing to delete prod:a//b: datasphere: invalid object key: must not contain an empty segment; " +
			"nothing was read or deleted"
		escaped = `refusing to delete "prod:a\x1b[2J//b": datasphere: invalid object key: must not contain an empty segment; ` +
			"nothing was read or deleted"
	)
	for _, row := range []struct {
		name        string
		interactive bool
		yes         bool
		operands    []string
		want        string
	}{
		{"a prefix; in a terminal", true, false, []string{"prod:app/reports/"}, prefix},
		{"a prefix; --yes", false, true, []string{"prod:app/reports/"}, prefix},
		{"an empty segment after a valid key; --yes", false, true, []string{"prod:a/1", "prod:a//b"}, segment},
		{"an empty segment and an escape; in a terminal", true, false, []string{"prod:a/1", "prod:a\x1b[2J//b"}, escaped},
		{"an empty segment; then a prefix; --yes", false, true, []string{"prod:a//b", "prod:app/reports/"}, segment},
		{"a prefix; then an empty segment; --yes", false, true, []string{"prod:app/reports/", "prod:a//b"}, prefix},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRig(t, m3b10gSeeded, newM3b10cAnswers("1\n"))
			reads := observeConfigReads(t)
			err := (&storageRmCommand{assumeYes: row.yes}).Run(t.Context(), r.env, row.operands)
			m3b10gRefusal(t, row.name, err, row.want)
			if got := reads(); len(got) != 0 {
				t.Errorf("%s read %d files of the configuration directory; want none", row.name, len(got))
			}
			if n := r.answers.bytesRead(); n != 0 {
				t.Errorf("%s read %d answer bytes; want none", row.name, n)
			}
			if said := r.err.String() + r.out.String(); said != "" {
				t.Errorf("%s printed %q; want nothing", row.name, printable(said))
			}
			m3b10gNothingRead(t, row.name, r)
		})
	}

	for _, row := range []struct {
		name string
		args []string
		want string
	}{
		{"-o json; a prefix before a valid key", []string{"-o", "json", "storage", "rm", "prod:app/reports/", "prod:a/1", "--yes"}, prefix},
		{"an empty segment after a valid key", []string{"storage", "rm", "prod:a/1", "prod:a//b", "--yes"}, segment},
	} {
		t.Run("through the router; "+row.name, func(t *testing.T) {
			r := newM3b10dRig(t, m3b10gSeeded, newM3b10cAnswers(""))
			out, errOut, code := farcastIn(t, r.dir, row.args...)
			want := "farcast storage: " + row.want + "\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != want {
				t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2, nothing on stdout and %q",
					row.name, code, printable(out), printable(errOut), printable(want))
			}
			m3b10gNothingRead(t, row.name, r)
		})
	}
}

// A keyed rm of m3b10dLegacy when the instance's own key space holds it and
// alpha's scope, which can hold it too, does not (fix round 2, G2): under
// --yes stdout is exactly the deleted line; through the router with -o json
// it exits 0 and its document holds deleted 1, status "deleted", and no
// "missing"; in a terminal stderr starts with the one listed key, names no
// key as skipped, and asks for 1. In each the copy reads not-found
// afterwards.
func TestM3b10gKeyedRmOfAKeyHeldInOneOfItsTwoKeySpaces(t *testing.T) {
	const deleted = "✓ deleted 1 object(s) — immediate and final\n"
	gone := func(t *testing.T, what string, r *m3b10dRekeyRig) {
		t.Helper()
		if _, held := m3b10dHeld(t, r, "", m3b10dLegacy); held {
			t.Errorf("%s left the instance's own copy", what)
		}
	}

	t.Run("--yes", func(t *testing.T) {
		setInteractive(t, false)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
		m3b10dCopies(t, r, false)
		if err := (&storageRmCommand{assumeYes: true}).Run(t.Context(), r.env, []string{"prod:" + m3b10dLegacy}); err != nil {
			t.Fatalf("rm --yes of the key: %s", m3b9dSaid(err))
		}
		if got := r.out.String(); got != deleted {
			t.Errorf("rm --yes of the key printed %q; want %q", printable(got), deleted)
		}
		gone(t, "rm --yes of the key", r)
	})

	t.Run("-o json", func(t *testing.T) {
		r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
		m3b10dCopies(t, r, false)
		out, errOut, code := farcastIn(t, r.dir, "-o", "json", "storage", "rm", "--yes", "prod:"+m3b10dLegacy)
		var doc map[string]json.RawMessage
		if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &doc) != nil {
			t.Fatalf("rm --yes -o json of the key: exit %d, stdout %s, stderr %s", code, printable(out), printable(errOut))
		}
		if _, ok := doc["missing"]; ok || string(doc["deleted"]) != "1" || string(doc["status"]) != `"deleted"` {
			t.Errorf("rm --yes -o json of the key gave %s; want deleted 1, status deleted and no missing", printable(out))
		}
		gone(t, "rm --yes -o json of the key", r)
	})

	t.Run("in a terminal", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers("1\n"), nil)
		m3b10dCopies(t, r, false)
		if err := (&storageRmCommand{}).Run(t.Context(), r.env, []string{"prod:" + m3b10dLegacy}); err != nil {
			t.Fatalf("rm of the key, answered 1: %s", m3b9dSaid(err))
		}
		shown := r.err.String()
		if !strings.HasPrefix(shown, "  "+m3b10dLegacy+"\nDeletes are immediate and final") ||
			strings.Contains(shown, "skipped") || !strings.Contains(shown, "Type the number of objects to delete (1): ") {
			t.Errorf("rm of the key did not list it alone, naming nothing as skipped, and ask for 1:\n%s", printable(shown))
		}
		if got := r.out.String(); got != deleted {
			t.Errorf("rm of the key printed %q; want %q", printable(got), deleted)
		}
		gone(t, "rm of the key", r)
	})
}

// m3b10gBroken puts an object with no header at the name the instance's
// own key space computes for key, which no key space names, and returns
// that name.
func m3b10gBroken(t *testing.T, r *m3b10dRekeyRig, key string) string {
	t.Helper()
	stored, err := m3b10dSpaceStore(t, r.dir, r.f, "").StoredName(key)
	if err != nil {
		stepFailed(t, "store.StoredName", err)
	}
	if err := r.f.Put(t.Context(), testBucket, datasphere.Object{Name: stored, Data: []byte("no header")}); err != nil {
		stepFailed(t, "f.Put", err)
	}
	return stored
}

// rm -r over a prefix where the listing names less than the prefix holds
// (fix round 2, G2): an object with no header at the name the instance's
// own key space computes for a key under alpha's prefix. rm -r of alpha's
// prefix, under --yes and in a terminal; of beta's prefix then alpha's, and
// of alpha's then beta's (fix round 3, H3); and of a prefix under alpha's
// holding an escape, named as the terminal shows it, is refused with
// msgRmListingFailed's wrap, naming the prefix whose listing failed, alpha's
// in either order, of exactly the failure the instance's own key
// space's listing of that prefix gives, which it still carries (errors.As
// finds its datasphere.NameError at that object's name), exit 1, internal.
// With such an object under alpha's prefix and another under beta's, rm -r
// --yes of alpha's prefix then beta's, and of beta's then alpha's (fix
// round 4, J3), is refused in that wrap naming the first operand's prefix,
// of exactly the failure that prefix's listing gives, carrying the
// NameError at that prefix's object.
// Each printed nothing on stdout, read no answer and asked nothing,
// resolved the storage read alone, made no call on the writer's session
// and no Delete, and left every object as it was. cp -r of alpha's prefix
// is refused in exactly msgCpListingFailed's wrap of that same failure. A
// keyed rm --yes of the object deletes it, printing the deleted line for
// 1, and rm -r --yes of alpha's prefix then deletes its 2 objects, alpha's
// own and the instance's own copy, which read not-found afterwards.
func TestM3b10gRecursiveRmRefusesAListingThatNamesLessThanThePrefixHolds(t *testing.T) {
	for _, row := range []struct {
		name        string
		interactive bool
		broken      string
		alsoBroken  string
		operands    []string
		wrap        string
	}{
		{"alpha's prefix; --yes", false, "app/demo/alpha/", "", []string{"prod:app/demo/alpha/"},
			"rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "},
		{"alpha's prefix; in a terminal", true, "app/demo/alpha/", "", []string{"prod:app/demo/alpha/"},
			"rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "},
		{"beta's prefix; then alpha's; --yes", false, "app/demo/alpha/", "", []string{"prod:app/demo/beta/", "prod:app/demo/alpha/"},
			"rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "},
		{"alpha's prefix; then beta's; --yes", false, "app/demo/alpha/", "", []string{"prod:app/demo/alpha/", "prod:app/demo/beta/"},
			"rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "},
		{"both failing; alpha's prefix; then beta's; --yes", false, "app/demo/alpha/", "app/demo/beta/",
			[]string{"prod:app/demo/alpha/", "prod:app/demo/beta/"},
			"rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "},
		{"both failing; beta's prefix; then alpha's; --yes", false, "app/demo/beta/", "app/demo/alpha/",
			[]string{"prod:app/demo/beta/", "prod:app/demo/alpha/"},
			"rm -r of prod:app/demo/beta/ could not list every object under it, so nothing was asked or deleted: "},
		{"a prefix holding an escape; --yes", false, "app/demo/alpha/\x1b[2J/", "", []string{"prod:app/demo/alpha/\x1b[2J/"},
			`rm -r of "prod:app/demo/alpha/\x1b[2J/" could not list every object under it, so nothing was asked or deleted: `},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRekeyRig(t, newM3b10cAnswers("2\n"), nil)
			stored := m3b10gBroken(t, r, row.broken+"broken")
			if row.alsoBroken != "" {
				m3b10gBroken(t, r, row.alsoBroken+"broken")
				if _, also := m3b10dSpaceStore(t, r.dir, r.f, "").ListEntries(t.Context(), row.alsoBroken); also == nil {
					t.Fatal("the instance's own key space lists the second prefix with no failure; the row shows nothing")
				}
			}
			_, failure := m3b10dSpaceStore(t, r.dir, r.f, "").ListEntries(t.Context(), row.broken)
			if failure == nil {
				t.Fatal("the instance's own key space lists the prefix with no failure; the test shows nothing")
			}
			before := r.f.snapshot()
			err := (&storageRmCommand{recursive: true, assumeYes: !row.interactive}).Run(t.Context(), r.env, row.operands)
			var ne *datasphere.NameError
			switch want := row.wrap + failure.Error(); {
			case err == nil:
				t.Fatalf("rm -r of %s, whose listing names less than it holds, succeeded", row.name)
			case err.Error() != want:
				t.Errorf("rm -r of %s refused in other words\n got %q\nwant %q", row.name, m3b9dSaid(err), printable(want))
			case !errors.As(err, &ne) || ne.Stored != stored:
				t.Errorf("rm -r of %s = %s; want it to carry the listing's datasphere.NameError at the object's name", row.name, m3b9dSaid(err))
			case exitCodeOf(err) != 1 || kindOf(classified(err)) != kindInternal:
				t.Errorf("rm -r of %s refused with exit %d and kind %s; want exit 1 and internal", row.name, exitCodeOf(err), kindOf(classified(err)))
			}
			if said := r.out.String(); said != "" {
				t.Errorf("rm -r of %s printed %q; want nothing", row.name, printable(said))
			}
			if n := r.answers.bytesRead(); n != 0 || strings.Contains(r.err.String(), "Type the number") {
				t.Errorf("rm -r of %s asked, or read %d answer bytes:\n%s", row.name, n, printable(r.err.String()))
			}
			if row.interactive {
				m3b10dResolved(t, "rm -r of "+row.name, r.tokens.Resolutions(), 0, false)
				m3b10dNoWriter(t, "rm -r of "+row.name, r.cloud, "Delete")
			} else {
				// Under --yes the writer lists, in its one session (ADR 0024
				// M3b.11, E2), and deletes nothing.
				m3b10dWriterAlone(t, "rm -r of "+row.name, r.tokens.Resolutions(), devicekey.ConsentYes)
				if got := r.cloud.ops("Delete"); len(got) != 0 {
					t.Errorf("rm -r of %s made %v", row.name, got)
				}
			}
			if diff := changedBlobs(before, r.f.snapshot()); len(diff) != 0 {
				t.Errorf("rm -r of %s changed %d objects", row.name, len(diff))
			}
		})
	}

	t.Run("cp -r of alpha's prefix", func(t *testing.T) {
		r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
		m3b10gBroken(t, r, "app/demo/alpha/broken")
		_, failure := m3b10dSpaceStore(t, r.dir, r.f, "").ListEntries(t.Context(), "app/demo/alpha/")
		if failure == nil {
			t.Fatal("the instance's own key space lists the prefix with no failure; the test shows nothing")
		}
		err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:app/demo/alpha/", filepath.Join(t.TempDir(), "out")})
		want := "cp -r of prod:app/demo/alpha/ could not list every object under it, so nothing was downloaded: " + failure.Error()
		if err == nil || err.Error() != want {
			t.Errorf("cp -r of alpha's prefix = %s\nwant %q", m3b9dSaid(err), printable(want))
		}
	})

	t.Run("a keyed rm deletes the object; and rm -r then proceeds", func(t *testing.T) {
		setInteractive(t, false)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
		stored := m3b10gBroken(t, r, "app/demo/alpha/broken")
		if err := (&storageRmCommand{assumeYes: true}).Run(t.Context(), r.env, []string{"prod:app/demo/alpha/broken"}); err != nil {
			t.Fatalf("rm --yes of the object no key space names: %s", m3b9dSaid(err))
		}
		if got, want := r.out.String(), "✓ deleted 1 object(s) — immediate and final\n"; got != want {
			t.Errorf("rm --yes of the object no key space names printed %q; want %q", printable(got), want)
		}
		if _, ok := r.f.snapshot()[stored]; ok {
			t.Error("rm --yes of the object no key space names left it")
		}
		r.out.Reset()
		if err := (&storageRmCommand{recursive: true, assumeYes: true}).Run(t.Context(), r.env, []string{"prod:app/demo/alpha/"}); err != nil {
			t.Fatalf("rm -r --yes of alpha's prefix after it: %s", m3b9dSaid(err))
		}
		if got, want := r.out.String(), "✓ deleted 2 object(s) — immediate and final\n"; got != want {
			t.Errorf("rm -r --yes of alpha's prefix after it printed %q; want %q", printable(got), want)
		}
		for _, o := range []m3b10dSpaced{{"app-demo-alpha", "app/demo/alpha/data"}, {"", m3b10dLegacy}} {
			if _, held := m3b10dHeld(t, r, o.scope, o.key); held {
				t.Errorf("rm -r --yes of alpha's prefix after it left %s %s", o.key, keySpaceLabel(o.scope))
			}
		}
	})
}

// A keyed rm of the whole bucket, the operand prod: with no key, given
// without -r (fix round 3, H3), is refused before anything is read, as a
// usage error, exit 2, in msgRmBucketWithoutR's words naming prod:: in a
// terminal, under --yes, and after a valid operand under --yes. Called
// directly, none reads an answer byte or any file of the configuration
// directory, and none prints anything. Through the router, in human output
// with a terminal and with -o json under --yes, it exits 2 with nothing on
// stdout and the words followed by the usage hint on stderr, reading no
// file of the configuration directory but its config.yaml. In every row
// nothing is resolved, the bucket is never called, and both objects remain.
func TestM3b10gKeyedRmOfTheWholeBucketWithoutRIsRefused(t *testing.T) {
	const want = "refusing to delete all of prod: without -r; nothing was read or deleted"
	for _, row := range []struct {
		name        string
		interactive bool
		yes         bool
		operands    []string
	}{
		{"in a terminal", true, false, []string{"prod:"}},
		{"--yes", false, true, []string{"prod:"}},
		{"after a valid key; --yes", false, true, []string{"prod:a/1", "prod:"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRig(t, m3b10gSeeded, newM3b10cAnswers("2\n"))
			reads := observeConfigReads(t)
			err := (&storageRmCommand{assumeYes: row.yes}).Run(t.Context(), r.env, row.operands)
			m3b10gRefusal(t, "rm of the whole bucket, "+row.name, err, want)
			if got := reads(); len(got) != 0 {
				t.Errorf("rm of the whole bucket, %s, read %d files of the configuration directory; want none", row.name, len(got))
			}
			if n := r.answers.bytesRead(); n != 0 {
				t.Errorf("rm of the whole bucket, %s, read %d answer bytes; want none", row.name, n)
			}
			if said := r.err.String() + r.out.String(); said != "" {
				t.Errorf("rm of the whole bucket, %s, printed %s; want nothing", row.name, printable(fmt.Sprintf("%q", said)))
			}
			m3b10gNothingRead(t, "rm of the whole bucket, "+row.name, r)
		})
	}

	for _, row := range []struct {
		name        string
		interactive bool
		args        []string
	}{
		{"human; in a terminal", true, []string{"storage", "rm", "prod:"}},
		{"-o json; --yes", false, []string{"-o", "json", "storage", "rm", "prod:", "--yes"}},
	} {
		t.Run("through the router; "+row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRig(t, m3b10gSeeded, newM3b10cAnswers(""))
			reads := observeConfigReads(t)
			out, errOut, code := farcastIn(t, r.dir, row.args...)
			hinted := "farcast storage: " + want + "\nRun 'farcast help storage' for usage.\n"
			if code != 2 || out != "" || errOut != hinted {
				t.Errorf("rm of the whole bucket through the router, %s: exit %d, stdout %s, stderr %s; want exit 2, nothing on stdout and %q",
					row.name, code, printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)), hinted)
			}
			own := filepath.Join(string(r.dir), "config.yaml")
			for _, p := range reads() {
				if p != own {
					t.Errorf("rm of the whole bucket through the router, %s, read %s of the configuration directory; want its config.yaml alone",
						row.name, printable(fmt.Sprintf("%q", filepath.Base(p))))
				}
			}
			m3b10gNothingRead(t, "rm of the whole bucket through the router, "+row.name, r)
		})
	}
}

// Under an application's prefix ls lists that application's key space
// alone (fix round 3, H3), with the instance's own copy at m3b10dLegacy,
// which newM3b10dRekeyRig writes through the instance's own key space: ls
// of alpha's prefix prints alpha's object alone, and ls of
// app/demo/, a prefix above alpha's, prints the own copy too, between
// alpha's object and beta's. cp -r of alpha's prefix writes the own copy
// beside alpha's object, each with its bytes, and prints the count of 2.
// rm -r of alpha's prefix, in a terminal answered n, lists the two objects,
// each with its key space, asks for 2, prints "Aborted." and leaves both.
func TestM3b10gLsUnderAnApplicationsPrefixListsItsKeySpaceAlone(t *testing.T) {
	const (
		alpha = "app/demo/alpha/data"
		beta  = "app/demo/beta/data"
	)
	r := newM3b10dRekeyRig(t, newM3b10cAnswers("n\n"), nil)

	if got, want := m3b10fListed(t, r, "prod:app/demo/alpha/"), []string{alpha}; !slices.Equal(got, want) {
		t.Errorf("ls of alpha's prefix listed %s; want %q", printable(fmt.Sprintf("%q", got)), want)
	}
	if got, want := m3b10fListed(t, r, "prod:app/demo/"), []string{alpha, m3b10dLegacy, beta}; !slices.Equal(got, want) {
		t.Errorf("ls of app/demo/ listed %s; want %q", printable(fmt.Sprintf("%q", got)), want)
	}

	dst := filepath.Join(t.TempDir(), "out")
	if err := (&storageCpCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:app/demo/alpha/", dst}); err != nil {
		t.Fatalf("cp -r of alpha's prefix: %s", m3b9dSaid(err))
	}
	if got, want := r.out.String(), "✓ downloaded 2 object(s)\n"; got != want {
		t.Errorf("cp -r of alpha's prefix printed %s; want %q", printable(fmt.Sprintf("%q", got)), want)
	}
	want := map[string]string{"data": "written by app-demo-alpha", "legacy": "written by the operator before alpha existed"}
	if got := m3b10fFiles(t, dst); !maps.Equal(got, want) {
		t.Errorf("cp -r of alpha's prefix wrote %s; want %q", printable(fmt.Sprintf("%q", got)), want)
	}

	setInteractive(t, true)
	r.out.Reset()
	r.err.Reset()
	if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:app/demo/alpha/"}); err != nil {
		t.Fatalf("rm -r of alpha's prefix, answered n: %s", m3b9dSaid(err))
	}
	const listed = "  app/demo/alpha/data  (scope app-demo-alpha)\n" +
		"  app/demo/alpha/legacy  (the instance's own key space)\n" +
		"Deletes are immediate and final — soft delete is disabled on this bucket by design,\n" +
		"and stored data derives from nothing.\n" +
		"Type the number of objects to delete (2): Aborted.\n"
	if got := r.err.String(); got != listed {
		t.Errorf("rm -r of alpha's prefix, answered n, said %s; want %q", printable(fmt.Sprintf("%q", got)), listed)
	}
	for _, o := range []m3b10dSpaced{{"app-demo-alpha", alpha}, {"", m3b10dLegacy}} {
		if _, held := m3b10dHeld(t, r, o.scope, o.key); !held {
			t.Errorf("rm -r of alpha's prefix, answered n, left no %s %s", o.key, keySpaceLabel(o.scope))
		}
	}
}
