package cli

import (
	"bytes"
	crand "crypto/rand"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// The install walk of 2026-12-21 (J3): Cloud Shell's copy of the setup line
// broke it across two lines at the window's edge, its first piece 182
// characters long and cut inside the writer's account, and a second copy
// broke it elsewhere. At install's prompt the first piece was refused, and
// the rest read as the next answer and refused too. askLine now joins a
// setup line a terminal broke: these tests hold it to the rule it keeps,
// calling it as install's F10 does, on a pending install at setup_shown.

// walkLinePending is a pending install of route at setup_shown, its IDs
// drawn as install draws them.
func walkLinePending(t *testing.T, route config.Route) *config.Pending {
	t.Helper()
	draw, err := drawInstall(crand.Reader, route)
	if err != nil {
		stepFailed(t, "drawInstall", err)
	}
	return &config.Pending{Kind: config.PendingInstall, Name: "atlas", Provider: "gke", Project: m3b14cProject, Region: "us-central1",
		CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"}, State: config.PendingSetupShown, Draw: draw, Route: route}
}

// walkLineValues is every value of p a refusal must not name: its drawn IDs
// and the line's number, and each line given that is long enough not to
// occur in fixed words by chance.
func walkLineValues(p *config.Pending, given ...string) []string {
	out := []string{testProjectNumber}
	for _, v := range []string{p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider, p.Draw.ReaderAccount, p.Draw.WriterAccount, p.Draw.NodeAccount} {
		if v != "" {
			out = append(out, v)
		}
	}
	for _, g := range given {
		if g = strings.TrimSpace(g); len(g) >= 12 {
			out = append(out, g)
		}
	}
	return out
}

// asked is one askLine run: what it returned, what it said on stderr, and
// what of its input it left unread.
type asked struct {
	number string
	err    error
	said   string
	left   string
}

// askOn runs askLine for p, its input input.
func askOn(p *config.Pending, input string) asked {
	var errb bytes.Buffer
	prompt := newPrompter(strings.NewReader(input), &errb)
	number, err := askLine(&Env{Err: &errb}, prompt, p)
	left, _ := io.ReadAll(prompt.r)
	return asked{number: number, err: err, said: errb.String(), left: string(left)}
}

// labelOf is askLine's prompt for p, as it is written.
func labelOf(p *config.Pending) string {
	if p.Route == config.RouteCertificate {
		return msgLinePrompt + ": "
	}
	return msgLinePromptKey + ": "
}

// refusedOf is askLine's refusal of err for p, as it is written.
func refusedOf(p *config.Pending, err error) string {
	if p.Route == config.RouteCertificate {
		return fmt.Sprintf(msgLineRefused, err) + "\n"
	}
	return fmt.Sprintf(msgLineRefusedKey, err) + "\n"
}

// takenAtOnce fails t unless a took the line's number at the first prompt:
// nothing refused, the prompt asked once, and after holding exactly what
// the input held after the pieces.
func takenAtOnce(t *testing.T, what string, p *config.Pending, a asked, after string) {
	t.Helper()
	if a.err != nil || a.number != testProjectNumber {
		t.Fatalf("%s: %s; want the line's number", what, m3b9dSaid(a.err))
	}
	if a.said != labelOf(p) {
		t.Fatalf("%s: stderr is not the prompt alone, once (%d bytes, %d refusals)", what, len(a.said), strings.Count(a.said, "Refused: "))
	}
	if a.left != after {
		t.Fatalf("%s: askLine read %d bytes too many or too few of the input after the line", what, len(after)-len(a.left))
	}
}

// pieces is lines, each ended by end, then after.
func pieces(end, after string, lines ...string) string {
	return strings.Join(lines, end) + end + after
}

// A real-shaped setup line, broken in two at every byte position after its
// tag, is taken at the first prompt with nothing refused and nothing read
// after it: as broken, with a space added at the break on either side, with
// the space the break fell on dropped, with trailing spaces and a CR on
// each line, and with CRLF endings. On the certificate route and on
// fallback 3, whose line names no pool and gives - for it and for both
// providers.
func TestAskLineJoinsALineBrokenInTwo(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route), func(t *testing.T) {
			p := walkLinePending(t, route)
			line := m3b14cLine(t, p, testProjectNumber)
			if route == config.RouteGoogleMadeKey && !strings.Contains(line, " "+testProjectNumber+" - - - ") {
				t.Fatal("fallback 3's line does not give - for its pool and providers; the test shows nothing")
			}
			if len(line) < 120 {
				t.Fatalf("the line is %d bytes; a real one is longer", len(line))
			}
			const after = "the next line\n"
			for i := len(setupblock.SetupLineTag); i < len(line); i++ {
				a, b := line[:i], line[i:]
				variants := map[string]string{
					"as broken":                  pieces("\n", after, a, b),
					"a space ending the first":   pieces("\n", after, a+" ", b),
					"a space opening the second": pieces("\n", after, a, " "+b),
					"trailing spaces and a CR":   pieces("\n", after, a+"   \r", b+"  \r"),
					"CRLF":                       pieces("\r\n", after, a, b),
				}
				if b[0] == ' ' {
					variants["the space the break fell on dropped"] = pieces("\n", after, a, b[1:])
				}
				for name, input := range variants {
					takenAtOnce(t, fmt.Sprintf("broken at %d, %s", i, name), p, askOn(p, input), after)
				}
			}
		})
	}
}

// The line broken in three at every pair of positions after its tag is
// taken at the first prompt; with CRLF endings and trailing spaces too, at
// every pair a stride apart. Broken in four it is taken; broken in five it
// is refused at the bound, in checkAnswer's words for the four pieces read,
// the fifth is read as the next answer and refused, and the whole line after
// them is taken.
func TestAskLineJoinsALineBrokenInThreeOrFour(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	const after = "after\n"
	start := len(setupblock.SetupLineTag)
	for i := start; i < len(line)-1; i++ {
		for j := i + 1; j < len(line); j++ {
			takenAtOnce(t, fmt.Sprintf("broken at %d and %d", i, j), p, askOn(p, pieces("\n", after, line[:i], line[i:j], line[j:])), after)
			if (i+j)%7 == 0 {
				takenAtOnce(t, fmt.Sprintf("broken at %d and %d, CRLF and trailing spaces", i, j), p,
					askOn(p, pieces("\r\n", after, line[:i]+"  ", " "+line[i:j]+"\t", line[j:]+" ")), after)
			}
		}
	}
	for _, cut := range [][3]int{{start, start + 1, start + 2}, {40, 90, 182}, {100, 101, len(line) - 1}, {3, 120, 121}} {
		takenAtOnce(t, fmt.Sprintf("broken at %v", cut), p,
			askOn(p, pieces("\n", after, line[:cut[0]], line[cut[0]:cut[1]], line[cut[1]:cut[2]], line[cut[2]:])), after)
	}

	four := []string{line[:40], line[40:90], line[90:140], line[140:182]}
	fifth := line[182:]
	want := func() error {
		var trimmed []string
		for _, s := range four {
			trimmed = append(trimmed, strings.TrimSpace(s))
		}
		_, err := checkAnswer(strings.Join(trimmed, " "), wantOfPending(p))
		return err
	}()
	_, fifthErr := checkAnswer(fifth, wantOfPending(p))
	if want == nil || fifthErr == nil {
		t.Fatal("checkAnswer takes the four pieces or the fifth; the test shows nothing")
	}
	a := askOn(p, pieces("\n", "", append(append(four, fifth), line)...))
	if a.err != nil || a.number != testProjectNumber {
		t.Fatalf("after five pieces: %s; want the whole line's number", m3b9dSaid(a.err))
	}
	if exp := labelOf(p) + refusedOf(p, want) + labelOf(p) + refusedOf(p, fifthErr) + labelOf(p); a.said != exp {
		t.Errorf("five pieces: stderr\n got %q\nwant %q", printable(a.said), printable(exp))
	}
	quotesNoneOf(t, "stderr", a.said, walkLineValues(p, append(four, fifth)...))
}

// A broken line's first piece followed by a line that is not its rest is
// refused once, in checkAnswer's words for the two lines read, which quote
// nothing; nothing after them is read, and the prompt asks again, taking the
// whole line given next. The wrong line is another install's rest of the
// line, words, the whole line pasted again after half of it, or a line that
// leaves the text a prefix but runs past the number's twenty digits.
func TestAskLineRefusesABrokenLineFollowedByAWrongOne(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	other := walkLinePending(t, config.RouteCertificate)
	other.Draw.Pool = p.Draw.Pool
	otherLine := m3b14cLine(t, other, testProjectNumber)
	head := line[:182]
	for name, wrong := range map[string]string{
		"another install's rest":     otherLine[182:],
		"words":                      "this is not the rest of the line",
		"the whole line again":       line,
		"twenty-one digits":          strings.Repeat("9", 21),
		"the device coordinates tag": setupblock.DeviceCoordinatesTag + " " + line[3:],
	} {
		t.Run(name, func(t *testing.T) {
			first := head
			if name == "twenty-one digits" {
				first = "s1 " + m3b14cProject
			}
			_, want := checkAnswer(first+" "+wrong, wantOfPending(p))
			if want == nil {
				t.Fatal("checkAnswer takes the two lines; the test shows nothing")
			}
			a := askOn(p, pieces("\n", "", first, wrong, line))
			if a.err != nil || a.number != testProjectNumber {
				t.Fatalf("%s; want the whole line's number at the second prompt", m3b9dSaid(a.err))
			}
			if exp := labelOf(p) + refusedOf(p, want) + labelOf(p); a.said != exp {
				t.Errorf("stderr\n got %q\nwant %q", printable(a.said), printable(exp))
			}
			quotesNoneOf(t, "stderr", a.said, walkLineValues(p, first, wrong))
		})
	}
}

// The input closing mid-join is msgLineNotGiven, as it is at the prompt:
// after a first piece, with and without its newline, and after a second
// that leaves the text a prefix still. Nothing is refused.
func TestAskLineSaysNoLineWhenTheInputClosesMidJoin(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	want := fmt.Sprintf(msgLineNotGiven, "atlas", "atlas", "atlas")
	for name, input := range map[string]string{
		"after a first piece":            line[:182] + "\n",
		"after a first piece, unended":   line[:182],
		"after a second piece":           line[:90] + "\n" + line[90:182] + "\n",
		"after the tag alone":            "s1\n",
		"after a second piece, unended":  line[:90] + "\n" + line[90:182],
		"after three pieces and a blank": line[:50] + "\n" + line[50:100] + "\n\n",
	} {
		a := askOn(p, input)
		if a.err == nil || a.err.Error() != want {
			t.Errorf("%s: %s; want %q", name, m3b9dSaid(a.err), want)
		}
		if a.said != labelOf(p) {
			t.Errorf("%s: stderr is not the prompt alone, once (%d refusals)", name, strings.Count(a.said, "Refused: "))
		}
	}
}

// A line whose IDs are not the pending entry's is never joined past the
// line that shows it. Broken at the space before its pool, its first piece
// is a prefix of this install's line (the project's and the number), so the
// second is read, and the two are refused by checkAnswer, the pool not
// this setup's; the next line is not read into it, and is taken. Broken
// inside its reader's account, its first piece already is no prefix: it is
// refused alone, as at the prompt before, and the second is read as an
// answer of its own and refused too. Given whole, it is refused alone.
func TestAskLineNeverJoinsPastAnotherSetupsLine(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	other := walkLinePending(t, config.RouteCertificate)
	otherLine := m3b14cLine(t, other, testProjectNumber)
	w := wantOfPending(p)
	pool := strings.Index(otherLine, other.Draw.Pool)
	reader := strings.Index(otherLine, other.Draw.ReaderAccount) + 10
	values := walkLineValues(p, otherLine[:pool], otherLine[pool:], otherLine[:reader], otherLine[reader:])
	values = append(values, other.Draw.Pool, other.Draw.ReaderAccount)

	poolRefused := &setupblock.LineError{Line: setupblock.LineSetup, Field: setupblock.FieldPool, Reason: setupblock.ReasonMismatch}
	a := askOn(p, pieces("\n", "", otherLine[:pool], otherLine[pool:], line))
	if a.err != nil || a.number != testProjectNumber {
		t.Fatalf("broken before its pool: %s; want this line's number at the second prompt", m3b9dSaid(a.err))
	}
	if exp := labelOf(p) + refusedOf(p, poolRefused) + labelOf(p); a.said != exp {
		t.Errorf("broken before its pool: stderr\n got %q\nwant %q", printable(a.said), printable(exp))
	}
	quotesNoneOf(t, "stderr", a.said, values)

	_, firstErr := checkAnswer(otherLine[:reader], w)
	_, secondErr := checkAnswer(otherLine[reader:], w)
	a = askOn(p, pieces("\n", "", otherLine[:reader], otherLine[reader:], line))
	if a.err != nil || a.number != testProjectNumber {
		t.Fatalf("broken in its reader's account: %s; want this line's number at the third prompt", m3b9dSaid(a.err))
	}
	if exp := labelOf(p) + refusedOf(p, firstErr) + labelOf(p) + refusedOf(p, secondErr) + labelOf(p); a.said != exp {
		t.Errorf("broken in its reader's account: stderr\n got %q\nwant %q", printable(a.said), printable(exp))
	}
	quotesNoneOf(t, "stderr", a.said, values)

	a = askOn(p, pieces("\n", "", otherLine, line))
	if exp := labelOf(p) + refusedOf(p, poolRefused) + labelOf(p); a.err != nil || a.number != testProjectNumber || a.said != exp {
		t.Errorf("whole: %s, stderr %q; want the pool refused, then this line taken", m3b9dSaid(a.err), printable(a.said))
	}
}

// An answer that does not begin with the setup line's tag as a word is
// checked alone, as before, and nothing after it is read into it: the
// console route's bare number is taken, leaving the next line unread; on
// fallback 3, where a bare number is not taken before verification, it is
// refused and the line after it taken; a break inside the tag leaves two
// answers, each refused; and a line run on from the tag with no space is
// refused alone. A tag alone with blank lines after it reaches the bound,
// four lines, and is refused; the line after it is taken.
func TestAskLineJoinsOnlyALineThatBeginsWithTheTag(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	w := wantOfPending(p)
	takenAtOnce(t, "the console route's bare number", p, askOn(p, pieces("\n", line+"\n", testProjectNumber)), line+"\n")
	takenAtOnce(t, "the console route's bare number, spaced", p, askOn(p, pieces("\n", line[:100]+"\n", "  "+testProjectNumber+" \r")), line[:100]+"\n")

	key := walkLinePending(t, config.RouteGoogleMadeKey)
	keyLine := m3b14cLine(t, key, testProjectNumber)
	a := askOn(key, pieces("\n", "", testProjectNumber, keyLine))
	if exp := labelOf(key) + refusedOf(key, errBareNumberNeedsLine) + labelOf(key); a.err != nil || a.number != testProjectNumber || a.said != exp {
		t.Errorf("fallback 3's bare number: %s, stderr %q; want it refused, then the line taken", m3b9dSaid(a.err), printable(a.said))
	}

	for name, first := range map[string]string{
		"a break inside the tag":  line[:1],
		"the tag run on":          "s1" + line[3:60],
		"a tag of its own":        "s12 " + line[3:60],
		"another line's tag":      setupblock.DeviceLineTag + " " + line[3:60],
		"the tag after something": "x " + line[:60],
	} {
		second := line[len(first):]
		if name != "a break inside the tag" {
			second = line[60:]
		}
		_, firstErr := checkAnswer(first, w)
		_, secondErr := checkAnswer(second, w)
		if firstErr == nil || secondErr == nil {
			t.Fatalf("%s: checkAnswer takes a piece; the test shows nothing", name)
		}
		a := askOn(p, pieces("\n", "", first, second, line))
		exp := labelOf(p) + refusedOf(p, firstErr) + labelOf(p) + refusedOf(p, secondErr) + labelOf(p)
		if a.err != nil || a.number != testProjectNumber || a.said != exp {
			t.Errorf("%s: %s, stderr\n got %q\nwant %q", name, m3b9dSaid(a.err), printable(a.said), printable(exp))
		}
	}

	_, tagErr := checkAnswer(setupblock.SetupLineTag, w)
	a = askOn(p, pieces("\n", "", setupblock.SetupLineTag, "", " ", "\t", line))
	if exp := labelOf(p) + refusedOf(p, tagErr) + labelOf(p); a.err != nil || a.number != testProjectNumber || a.said != exp {
		t.Errorf("the tag and three blank lines: %s, stderr\n got %q\nwant %q", m3b9dSaid(a.err), printable(a.said), printable(exp))
	}
}

// A joined line is checked as an answer is, so a pending entry that holds
// a verified number takes a broken line that gives that number and refuses
// one that gives another, as it would the same line whole
// (errNumberNotVerified), and asks again. A single line with white space
// inside it, a run of spaces where a terminal padded a row or a tab, is a
// whole line once its white space is gone, and is taken too.
func TestAskLineChecksAJoinedLineAsAnAnswer(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	p.State, p.ProjectNumber = config.PendingVerified, testProjectNumber
	line := m3b14cLine(t, p, testProjectNumber)
	takenAtOnce(t, "the verified number, broken", p, askOn(p, pieces("\n", "", line[:182], line[182:])), "")
	otherNumber := m3b14cLine(t, p, "1"+testProjectNumber)
	a := askOn(p, pieces("\n", "", otherNumber[:182], otherNumber[182:], line))
	if exp := labelOf(p) + refusedOf(p, errNumberNotVerified) + labelOf(p); a.err != nil || a.number != testProjectNumber || a.said != exp {
		t.Errorf("another number, broken: %s, stderr\n got %q\nwant %q", m3b9dSaid(a.err), printable(a.said), printable(exp))
	}

	q := walkLinePending(t, config.RouteCertificate)
	qLine := m3b14cLine(t, q, testProjectNumber)
	padded := qLine[:182] + strings.Repeat(" ", 18) + qLine[182:]
	tabbed := strings.Replace(qLine, " ", "\t", 3)
	for name, input := range map[string]string{"a padded row": padded, "tabs": tabbed} {
		if _, err := checkAnswer(input, wantOfPending(q)); err == nil {
			t.Fatalf("%s: checkAnswer takes it alone; the test shows nothing", name)
		}
		takenAtOnce(t, name, q, askOn(q, input+"\n"), "")
	}
}

// End to end: install at a terminal, given at its prompt the line its
// setup's paste printed broken across two lines, as Cloud Shell's copy
// broke it in the walk, verifies the setup and asks its cost question,
// having refused nothing; answered no, the entry is at verified.
func TestInstallTakesALineTheTerminalBroke(t *testing.T) {
	setInteractive(t, true)
	endSettle(t)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	fp := &fakeProvider{}
	prov := registerProvider(t, fp)
	run := m3b14cAtTerminal(t, dir, &installCommand{name: "atlas", provider: prov, project: m3b14cProject, region: "us-central1", costLimit: 50})
	run.waitStderr(t, msgLinePrompt+": ")
	p := m3b14cPasteFromStore(t, fed, dir, "atlas")
	line := m3b14cLine(t, p, testProjectNumber)
	run.answer(t, line[:182]+"  ")
	run.answer(t, line[182:])
	run.waitStderr(t, "Proceed with installation? [y/N]: ")
	run.answer(t, "n")
	if err := run.end(t); err != nil {
		t.Fatalf("install: %s", m3b9dSaid(err))
	}
	said := run.err.String()
	if strings.Contains(said, "Refused: ") || strings.Count(said, msgLinePrompt+": ") != 1 {
		t.Errorf("stderr holds %d refusals and %d prompts; want none and one", strings.Count(said, "Refused: "), strings.Count(said, msgLinePrompt+": "))
	}
	quotesNoneOf(t, "stderr", said, []string{line[:182], line[182:]})
	if got, err := dir.LoadPending("atlas"); err != nil || got.State != config.PendingVerified || got.ProjectNumber != testProjectNumber {
		t.Error("the entry is not at verified with the line's number")
	}
	if fp.created != nil {
		t.Error("a cluster was created after a no")
	}
}
