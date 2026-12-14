package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.10, fix round 10, Q2 (R10-DL-1, r10-2): a warning line that
// puts text from the bucket, a stored name or an error carrying either on
// the terminal prints it as output.ErrorText shows it, as storage key
// rekey's listing warning does: storage ls's listing warning, a recursive
// download's skip warning and release's forced-retention warning. What a
// command printed is shown through printable, quoted.

// m3b10kHostile holds ESC, CSI (as ESC [ and as the C1 control U+009B), CR
// and U+202E; m3b10kEscaped is it as output.ErrorText shows it, written out
// rather than taken from it.
const (
	m3b10kHostile = "\x1b[2J\x1b[31mHOSTILE\x1b[0m\u009b2K\r\u202eevil"
	m3b10kEscaped = `\x1b[2J\x1b[31mHOSTILE\x1b[0m\u009b2K\r\u202eevil`
)

// m3b10kModes are the router's two output modes: each one's name and the
// flags that select it.
var m3b10kModes = []struct {
	name  string
	flags []string
}{{"human", nil}, {"-o json", []string{"-o", "json"}}}

// m3b10kArgs is flags followed by args, in a slice of its own.
func m3b10kArgs(flags []string, args ...string) []string {
	return append(append([]string(nil), flags...), args...)
}

// m3b10kTerminalSafe fails t if text holds a byte below 0x20 but '\n' and
// '\t', or any of U+202A to U+202E or U+2066 to U+2069.
func m3b10kTerminalSafe(t *testing.T, what, text string) {
	t.Helper()
	for i := 0; i < len(text); i++ {
		if c := text[i]; c < 0x20 && c != '\n' && c != '\t' {
			t.Errorf("%s holds the byte %#x: %s", what, c, printable(fmt.Sprintf("%q", text)))
			return
		}
	}
	for _, r := range text {
		if (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			t.Errorf("%s holds %U: %s", what, r, printable(fmt.Sprintf("%q", text)))
			return
		}
	}
}

// m3b10kSaid fails t unless a run exited 0 having printed exactly wantErr
// on stderr, and stderr is terminal-safe (m3b10kTerminalSafe).
func m3b10kSaid(t *testing.T, what string, code int, errOut, wantErr string) {
	t.Helper()
	if code != 0 || errOut != wantErr {
		t.Errorf("%s: exit %d, stderr %s\nwant exit 0, stderr %s", what, code,
			printable(fmt.Sprintf("%q", errOut)), printable(fmt.Sprintf("%q", wantErr)))
	}
	m3b10kTerminalSafe(t, what+"'s stderr", errOut)
}

// Through the router, in human output and under -o json, 'storage ls
// prod:' on newDataEnv's prod, with a keyring here, over one stored object
// named m3b10kHostile that no key space names (it holds no blob), exits 0
// having printed on stderr exactly the listing's warning, the stored name
// escaped as output.ErrorText escapes it: no byte below 0x20 but '\n' and
// '\t', and none of U+202A to U+202E or U+2066 to U+2069.
func TestM3b10kLsWarningEscapesAStoredName(t *testing.T) {
	const want = "Warning: datasphere: recover name of stored object " + m3b10kEscaped +
		": datasphere: stored data failed integrity check\n"
	for _, mode := range m3b10kModes {
		t.Run(mode.name, func(t *testing.T) {
			_, _, _, dir, f := newDataEnv(t, output.ModeHuman)
			fixtureKeyringHere(t, dir, "prod")
			f.mu.Lock()
			f.keep(m3b10kHostile, []byte("not a blob"), nil)
			f.mu.Unlock()
			_, errOut, code := m3b10iRun(dir, strings.NewReader(""), m3b10kArgs(mode.flags, "storage", "ls", "prod:")...)
			m3b10kSaid(t, "storage ls prod: in "+mode.name, code, errOut, want)
		})
	}
}

// Through the router, in human output and under -o json, from an empty
// working directory, 'storage cp -r prod:notes/ <dst>' on newM3b10fRig's
// prod over notes/a and a key that climbs out of the destination exits 0
// having printed on stderr exactly its skip warning, with no byte below
// 0x20 but '\n' and '\t' and none of U+202A to U+202E or U+2066 to U+2069:
// for notes/../../ followed by m3b10kHostile into out, the key quoted as %q
// quotes it; for notes/../../x into a destination named o followed by
// m3b10kHostile, the destination escaped as output.ErrorText escapes it.
func TestM3b10kDownloadSkipWarningEscapesItsText(t *testing.T) {
	for _, row := range []struct {
		name, key, dst, want string
	}{
		{"a hostile key", "notes/../../" + m3b10kHostile, "out",
			`Warning: skipping "notes/../../` + m3b10kEscaped + `": it does not map to a path inside out` + "\n"},
		{"a hostile destination", "notes/../../x", "o" + m3b10kHostile,
			`Warning: skipping "notes/../../x": it does not map to a path inside o` + m3b10kEscaped + "\n"},
	} {
		for _, mode := range m3b10kModes {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				r := newM3b10fRig(t)
				m3b10fNotes(t, r, "notes/a", row.key)
				t.Chdir(t.TempDir())
				_, errOut, code := m3b10iRun(r.dir, strings.NewReader(""), m3b10kArgs(mode.flags, "storage", "cp", "-r", "prod:notes/", row.dst)...)
				m3b10kSaid(t, "storage cp -r of "+row.name+" in "+mode.name, code, errOut, row.want)
			})
		}
	}
}

// Through the router, in human output and under -o json, 'release --yes
// --delete-data prod' on a recorded instance whose bucket holds one object,
// and whose DeleteBucket answers the GCS adapter's forced-retention notice
// with the cloud's refusal holding m3b10kHostile, exits 0 having printed on
// stderr exactly, in human output, the "Destroying" line and then the
// notice as a warning, the cloud's words escaped as output.ErrorText
// escapes them, and under -o json that warning alone: no byte below 0x20
// but '\n' and '\t', and none of U+202A to U+202E or U+2066 to U+2069.
func TestM3b10kReleaseRetentionWarningEscapesTheCloudsWords(t *testing.T) {
	const notice = `: bucket "farcast-prod-0badc0de" retains deleted objects for 168h0m0s and the reset was refused (cloud API error 403 Forbidden: %s); ` +
		"the ciphertext deleted here remains held and billed until that window lapses"
	want := "Warning: " + datasphere.ErrRetentionForced.Error() + fmt.Sprintf(notice, m3b10kEscaped) + "\n"
	for _, mode := range m3b10kModes {
		t.Run(mode.name, func(t *testing.T) {
			prov := registerFake(t, &fakeProvider{})
			_, _, _, dir := newInstallEnv(t, output.ModeHuman)
			recordInstance(t, dir, "prod", prov)
			ds := giveStorage(t, dir, "prod", 1024)
			ds.deleteErr = fmt.Errorf("%w"+notice, datasphere.ErrRetentionForced, m3b10kHostile)
			_, errOut, code := m3b10iRun(dir, strings.NewReader(""), m3b10kArgs(mode.flags, "release", "--yes", "--delete-data", "prod")...)
			wantErr := want
			if mode.flags == nil {
				wantErr = "Destroying farcast-prod — this can take several minutes…\n" + want
			}
			m3b10kSaid(t, "release --yes --delete-data prod in "+mode.name, code, errOut, wantErr)
		})
	}
}
