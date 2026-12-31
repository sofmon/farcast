package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/planck"
)

// The wizard's step W3 (docs/design/install-wizard-design.md §5.4, §5.5):
// the setup's line on stdin, and install --verify-only.

// verifyRig is a machine with a federation, and a provider registered whose
// every opening is counted: --verify-only opens none.
type verifyRig struct {
	dir    config.Dir
	fed    *kubetest.Federation
	prov   string
	opened *int
	fp     *fakeProvider
}

func newVerifyRig(t *testing.T) verifyRig {
	t.Helper()
	endSettle(t)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := os.Mkdir(dir.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	r := verifyRig{dir: dir, fed: kubetest.NewFederation(t), opened: new(int), fp: &fakeProvider{}}
	useCertificateSeams(t, r.fed)
	r.prov = fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(r.prov, func(planck.Config) (planck.Provider, error) {
		*r.opened++
		return r.fp, nil
	})
	return r
}

// runOn is one farcast command line through the router against r's
// directory, with stdin in.
func (r verifyRig) runOn(in io.Reader, args ...string) (stdout, stderr string, code int) {
	var out, errb bytes.Buffer
	code = run(context.Background(), append([]string{"farcast", "--config", string(r.dir)}, args...), in, &out, &errb)
	return out.String(), errb.String(), code
}

// enrolling reports whether each role's enrolment window is open, by
// opening its key for an enrolment.
func enrolling(t *testing.T, dir config.Dir, name string) (reader, writer bool) {
	t.Helper()
	idDir, err := dir.PendingIdentityDir(name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, err := devicekey.Open(idDir)
	if err != nil {
		stepFailed(t, "devicekey.Open", err)
	}
	open := func(r devicekey.Role) bool {
		_, err := store.OpenForEnrolment(r, vectorDraws(9), time.Now())
		if err != nil && !errors.Is(err, devicekey.ErrNotEnrolling) {
			stepFailed(t, "store.OpenForEnrolment", err)
		}
		return err == nil
	}
	return open(devicekey.Reader), open(devicekey.Writer)
}

// broken is line cut into pieces of width characters, each on a line of its
// own ended by end.
func broken(line string, width int, end string) string {
	var sb strings.Builder
	for len(line) > width {
		sb.WriteString(line[:width] + end)
		line = line[width:]
	}
	return sb.String() + line + end
}

// noRead is a stdin nothing may be read from.
type noRead struct{ t *testing.T }

func (r noRead) Read([]byte) (int, error) {
	r.t.Error("stdin was read")
	return 0, io.EOF
}

// joinedVector is one answer as it may arrive on stdin, what it is held to,
// and what it comes to: the number it gives, or the refusal's codes.
type joinedVector struct {
	Name       string            `json:"name"`
	Text       string            `json:"text"`
	Want       map[string]string `json:"want"`
	BareNumber bool              `json:"bare_number"`
	// Verified is the number the entry was verified with, which the answer
	// must give; "" for one not verified yet.
	Verified string       `json:"verified_number,omitempty"`
	Number   string       `json:"number,omitempty"`
	Refused  *m3b6Refusal `json:"refused,omitempty"`
}

// TestStdinAnswerVectors writes testdata/coordinates/joined.json: an answer
// that arrives whole, all of stdin, taken and refused. The FarSight app reads
// a paste by the same rules, and its tests hold it to this file
// (SetupAnswerTests.swift). Each is run through checkCoordinates.
func TestStdinAnswerVectors(t *testing.T) {
	s := m3b6Setup
	drawn := s
	drawn.Number = ""
	noPool := drawn
	noPool.Pool, noPool.ReaderProvider, noPool.WriterProvider = "", "", ""
	line := m3b6Line(setupblock.SetupLineTag, s.Project, s.Number, s.Pool, s.ReaderProvider, s.WriterProvider, s.ReaderAccount, s.WriterAccount, s.NodeAccount)
	noPoolLine := m3b6Line(setupblock.SetupLineTag, s.Project, s.Number, "-", "-", "-", s.ReaderAccount, s.WriterAccount, s.NodeAccount)
	other := m3b6With(line, 3, m3b6Fixed("otherpool", 32))
	inNumber := strings.Index(line, s.Number) + 4
	refused := func(field, reason string) *m3b6Refusal {
		return &m3b6Refusal{Line: setupblock.LineSetup, Field: field, Reason: reason}
	}
	count, notOne := refused(setupblock.FieldFields, setupblock.ReasonCount), refused(setupblock.FieldLine, setupblock.ReasonShape)

	var out struct {
		Joined []joinedVector `json:"joined"`
	}
	for _, v := range []struct {
		name, text string
		want       setupblock.SetupLine
		bare       bool
		verified   string
		number     string
		refused    *m3b6Refusal
	}{
		{name: "whole", text: line, want: drawn, number: s.Number},
		{name: "whole_newline", text: line + "\n", want: drawn, number: s.Number},
		{name: "whole_blank_lines_around", text: "\n  \n" + line + "\n\n", want: drawn, number: s.Number},
		{name: "whole_doubled_spaces", text: strings.ReplaceAll(line, " ", "  "), want: drawn, number: s.Number},
		{name: "broken_in_two_in_a_field", text: line[:182] + "\n" + line[182:] + "\n", want: drawn, number: s.Number},
		{name: "broken_in_two_at_a_space", text: strings.Replace(line, " readeraccount", "\nreaderaccount", 1), want: drawn, number: s.Number},
		{name: "broken_in_the_number", text: line[:inNumber] + "\n" + line[inNumber:] + "\n", want: drawn, number: s.Number},
		{name: "broken_after_the_tag", text: "s1\n" + line[3:], want: drawn, number: s.Number},
		{name: "broken_in_five", text: broken(line, 48, "\n"), want: drawn, number: s.Number},
		{name: "broken_in_twelve", text: broken(line, 20, "\n"), want: drawn, number: s.Number},
		{name: "broken_cr_lf", text: broken(line, 57, "\r\n"), want: drawn, number: s.Number},
		{name: "broken_indented", text: "  " + broken(line, 57, "\n  "), want: drawn, number: s.Number},
		{name: "broken_with_blank_lines", text: broken(line, 57, "\n\n"), want: drawn, number: s.Number},
		{name: "broken_no_pool", text: broken(noPoolLine, 40, "\n"), want: noPool, number: s.Number},
		{name: "broken_as_verified", text: broken(line, 57, "\n"), want: drawn, verified: s.Number, number: s.Number},
		{name: "wide_space_in_a_field", text: strings.Replace(line, "pool", "po\u3000ol", 1), want: drawn, number: s.Number},
		{name: "line_separator_in_a_field", text: strings.Replace(line, "pool", "po\u2028ol", 1), want: drawn, number: s.Number},
		{name: "exactly_the_most_bytes", text: line + strings.Repeat("\u3000", (maxStdinAnswer-len(line))/3) + strings.Repeat(" ", (maxStdinAnswer-len(line))%3),
			want: drawn, number: s.Number},

		{name: "empty", text: "", want: drawn, refused: refused(setupblock.FieldLine, setupblock.ReasonAbsent)},
		{name: "white_space_alone", text: " \n\t\r\n", want: drawn, refused: refused(setupblock.FieldLine, setupblock.ReasonAbsent)},
		{name: "cut_short", text: line[:182], want: drawn, refused: count},
		{name: "broken_and_cut_short", text: broken(line[:182], 57, "\n"), want: drawn, refused: count},
		{name: "broken_and_a_piece_missing", text: line[:57] + "\n" + line[114:], want: drawn, refused: count},
		{name: "broken_and_a_piece_twice", text: line[:90] + "\n" + line[50:], want: drawn, refused: count},
		{name: "the_line_twice", text: line + "\n" + line + "\n", want: drawn, refused: count},
		{name: "text_after", text: line + "\nSetup complete.\n", want: drawn, refused: count},
		{name: "text_before", text: "Setup complete.\n" + line + "\n", want: drawn, refused: notOne},
		{name: "another_setups", text: other, want: drawn, refused: refused(setupblock.FieldPool, setupblock.ReasonMismatch)},
		{name: "another_setups_broken_at_a_space", text: strings.Replace(other, " readeraccount", "\nreaderaccount", 1), want: drawn,
			refused: refused(setupblock.FieldPool, setupblock.ReasonMismatch)},
		{name: "no_break_space_in_a_field", text: strings.Replace(line, "pool", "po\u00a0ol", 1), want: drawn, number: s.Number},
		{name: "zero_width_space_in_a_field", text: strings.Replace(line, "pool", "po\u200bol", 1), want: drawn, refused: notOne},
		{name: "one_byte_too_many", text: line + strings.Repeat(" ", maxStdinAnswer-len(line)+1), want: drawn, refused: notOne},
		{name: "another_number_than_verified", text: broken(m3b6With(line, 2, "210987654321"), 57, "\n"), want: drawn, verified: s.Number,
			refused: refused(setupblock.FieldNumber, setupblock.ReasonMismatch)},
		{name: "a_number_too_long", text: m3b6With(line, 2, strings.Repeat("1", 21)), want: drawn, refused: refused(setupblock.FieldNumber, setupblock.ReasonShape)},
		{name: "another_project_that_ends_in_the_number", text: strings.Replace(line, " "+s.Number, s.Number[:2]+" "+s.Number[2:], 1), want: drawn,
			refused: refused(setupblock.FieldProject, setupblock.ReasonMismatch)},
		{name: "a_line_of_the_other_route", text: noPoolLine, want: drawn, refused: refused(setupblock.FieldPool, setupblock.ReasonMismatch)},
		{name: "a_nul", text: line[:90] + "\x00" + line[90:], want: drawn, refused: notOne},
		{name: "too_long", text: line + strings.Repeat(" ", maxStdinAnswer), want: drawn, refused: notOne},
		{name: "bare_number_taken", text: s.Number + "\n", want: drawn, bare: true, number: s.Number},
		{name: "bare_number_refused", text: s.Number + "\n", want: drawn, refused: count},
	} {
		c := &installCommand{name: "atlas", coordinates: stdinAnswer}
		env, _, errb := installEnvAt(config.Dir(t.TempDir()), output.ModeJSON, strings.NewReader(v.text))
		number, err := c.checkCoordinates(t.Context(), env, setupWant{line: v.want, bareNumber: v.bare, number: v.verified})
		got := joinedVector{Name: v.name, Text: v.text, Want: m3b6SetupValues(v.want), BareNumber: v.bare, Verified: v.verified, Number: number}
		var lr *lineRefusedError
		switch {
		case errors.As(err, &lr):
			r := m3b6Refusal(lr.LineRefusal())
			got.Refused = &r
			quotesNoneOf(t, v.name+"'s refusal", err.Error(), []string{s.Number, s.Pool, s.ReaderAccount, s.Project})
		case err != nil:
			t.Errorf("%s: %s; want a refusal of the line", v.name, m3b9dSaid(err))
		}
		if number != v.number || (got.Refused == nil) != (v.refused == nil) || (v.refused != nil && *got.Refused != *v.refused) {
			t.Errorf("%s: number %q, refused %+v; want %q, %+v", v.name, number, got.Refused, v.number, v.refused)
		}
		if errb.Len() != 0 {
			t.Errorf("%s: said on stderr %q", v.name, printable(errb.String()))
		}
		out.Joined = append(out.Joined, got)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		t.Fatal(err)
	}
	checkVector(t, "coordinates", "joined", buf.Bytes())
}

// A setup line broken at every width its tag fits in is taken whole, on both
// routes; and every such copy with one of its pieces left out, or its last
// character, is refused, but where digits alone are left, which are the bare
// number the certificate route takes too. The flag's own value is joined as stdin's is. Exactly
// 4 KiB of stdin is read, and one byte more refused.
func TestCoordinatesTakesALineBrokenAtAnyWidth(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		p := walkLinePending(t, route)
		line, want := m3b14cLine(t, p, testProjectNumber), wantOfPending(p)
		for width := len(setupblock.SetupLineTag); width <= len(line); width++ {
			for _, end := range []string{"\n", "\r\n", "  \n  "} {
				if n, err := checkWholeAnswer(broken(line, width, end), want); err != nil || n != testProjectNumber {
					t.Fatalf("%s, broken at %d with %q: %s", route, width, end, m3b9dSaid(err))
				}
			}
			if width < len(line) {
				at := len(line) / width / 2 * width
				left := line[:at] + line[min(at+width, len(line)):]
				if _, err := checkWholeAnswer(broken(left, width, "\n"), want); err == nil && config.CheckProjectNumber(left) != nil {
					t.Fatalf("%s, broken at %d with a piece left out, is taken", route, width)
				}
			}
			if _, err := checkWholeAnswer(broken(line[:len(line)-1], width, "\n"), want); err == nil {
				t.Fatalf("%s, broken at %d with its last character left out, is taken", route, width)
			}
		}
	}
	p := walkLinePending(t, config.RouteCertificate)
	line := m3b14cLine(t, p, testProjectNumber)
	if n, err := (&installCommand{name: "atlas", coordinates: broken(line, 40, "\n")}).checkCoordinates(t.Context(), nil, wantOfPending(p)); err != nil || n != testProjectNumber {
		t.Errorf("the flag's broken line: %s; want its number", m3b9dSaid(err))
	}
	for _, over := range []int{0, 1} {
		env, _, _ := installEnvAt("", output.ModeHuman, strings.NewReader(line+strings.Repeat("\n", maxStdinAnswer-len(line)+over)))
		_, err := (&installCommand{name: "atlas", coordinates: "-"}).checkCoordinates(t.Context(), env, wantOfPending(p))
		if over == 0 && err != nil {
			t.Errorf("%d bytes are refused: %s", maxStdinAnswer, m3b9dSaid(err))
		}
		if over == 1 && !errors.Is(err, errAnswerTooLong) && (err == nil || !strings.Contains(err.Error(), errAnswerTooLong.Error())) {
			t.Errorf("%d bytes: %s; want them refused as too long", maxStdinAnswer+1, m3b9dSaid(err))
		}
	}
}

// --coordinates - goes wherever --coordinates goes: an install resumed from
// setup_shown, from a line a narrow window broke into many pieces; a stopped
// hand-off; and a verified fallback-3 entry. A bare number is taken from it
// as the flag takes one.
func TestInstallTakesItsAnswerFromStdin(t *testing.T) {
	for _, row := range []struct {
		name   string
		make   func(t *testing.T, r verifyRig) m3b14cEntry
		answer func(t *testing.T, e m3b14cEntry) string
	}{
		{"setup_shown, broken in twelve", func(t *testing.T, r verifyRig) m3b14cEntry {
			return m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
		}, func(t *testing.T, e m3b14cEntry) string {
			return broken(m3b14cLine(t, e.p, testProjectNumber), 20, "\n")
		}},
		{"setup_shown, the bare number", func(t *testing.T, r verifyRig) m3b14cEntry {
			return m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
		}, func(*testing.T, m3b14cEntry) string { return testProjectNumber + "\n" }},
		{"a stopped hand-off", func(t *testing.T, r verifyRig) m3b14cEntry {
			e, _ := m3b14cStoppedHandOff(t, r.dir, r.prov, r.fed)
			return e
		}, func(t *testing.T, e m3b14cEntry) string { return m3b14cLine(t, e.p, testProjectNumber) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newVerifyRig(t)
			e := row.make(t, r)
			stdout, stderr, code := r.runOn(strings.NewReader(row.answer(t, e)), "-o", "json", "install", "--name", "atlas", "--coordinates", "-", "--yes")
			if code != 0 || r.fp.created == nil {
				t.Fatalf("exit %d, a cluster created %t:\n%s%s", code, r.fp.created != nil, printable(stdout), printable(stderr))
			}
			pendingGone(t, r.dir, "atlas")
			quotesNoneOf(t, "its output", stdout+stderr, []string{e.p.Draw.Pool, e.p.Draw.ReaderAccount, e.p.Draw.WriterAccount})
		})
	}
	t.Run("fallback 3 at verified", func(t *testing.T) {
		r := newVerifyRig(t)
		e := pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteGoogleMadeKey, r.fed)
		_, stderr, code := r.runOn(strings.NewReader(broken(m3b14cLine(t, e.p, testProjectNumber), 30, "\r\n")),
			"install", "--name", "atlas", "--coordinates", "-", "--yes")
		if code != 0 || r.fp.created == nil {
			t.Fatalf("exit %d, a cluster created %t:\n%s", code, r.fp.created != nil, printable(stderr))
		}
	})
}

// Stdin is read only once the answer is needed: a run refused for its name,
// its flags or its want of a consent reads nothing. A terminal is refused
// unread; so is any other character device. A read that fails says so in
// fixed words, and a refused answer changes nothing.
func TestInstallReadsStdinOnlyForItsAnswer(t *testing.T) {
	refusedUnread := func(t *testing.T, r verifyRig, in io.Reader, wantCode int, want string, args ...string) {
		t.Helper()
		before := treeOf(t, r.dir.Path())
		_, stderr, code := r.runOn(in, append([]string{"install"}, args...)...)
		if code != wantCode || !strings.Contains(stderr, want) {
			t.Errorf("%q: exit %d, stderr %q; want exit %d, %q", args, code, printable(stderr), wantCode, printable(want))
		}
		if n := len(r.fed.Requests()); n != 0 || *r.opened != 0 {
			t.Errorf("%q: %d requests sent, %d providers opened; want none", args, n, *r.opened)
		}
		sameTree(t, "a refused run", before, treeOf(t, r.dir.Path()))
	}
	r := newVerifyRig(t)
	m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
	m3b14cPending(t, r.dir, "key", r.prov, config.RouteGoogleMadeKey, config.PendingSetupShown, r.fed)
	refusedUnread(t, r, noRead{t}, 1, fmt.Sprintf(msgNoPendingInstall, "none", "none"), "--name", "none", "--coordinates", "-", "--yes")
	refusedUnread(t, r, noRead{t}, 1, fmt.Sprintf(msgNoPendingInstall, "none", "none"), "--name", "none", "--coordinates", "-", "--verify-only")
	refusedUnread(t, r, noRead{t}, 2, "--name is required", "--coordinates", "-", "--verify-only")
	refusedUnread(t, r, noRead{t}, 2, msgProvisionNeedsYes, "--name", "atlas", "--coordinates", "-")
	refusedUnread(t, r, noRead{t}, 2, fmt.Sprintf(msgFlagsConflict, "coordinates", "setup-only"), "--name", "atlas", "--coordinates", "-", "--setup-only")
	refusedUnread(t, r, noRead{t}, 2, fmt.Sprintf(msgResumeKeepsValues, "region", "coordinates"), "--name", "atlas", "--coordinates", "-", "--yes", "--region", "")
	refusedUnread(t, r, noRead{t}, 1, fmt.Sprintf(msgVerifyKeyRoute, "key", "key"), "--name", "key", "--coordinates", "-", "--verify-only")
	refusedUnread(t, r, noRead{t}, 2, msgGoogleMadeKeyNeedsTerminal, "--name", "key", "--coordinates", "-", "--google-made-key", "x")

	device, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device.Close() }()
	if !isTerminal(device) {
		t.Fatal("the test's device does not read as a terminal; the test shows nothing")
	}
	for _, args := range [][]string{{"--yes"}, {"--verify-only"}, nil} {
		refusedUnread(t, r, device, 2, msgStdinTerminal, append([]string{"--name", "atlas", "--coordinates", "-"}, args...)...)
	}
	refusedUnread(t, r, iotest.ErrReader(errors.New("a cause no message names")), 1, fmt.Sprintf(msgStdinUnread, "atlas"),
		"--name", "atlas", "--coordinates", "-", "--verify-only")
	for _, args := range [][]string{{"--yes"}, {"--verify-only"}} {
		refusedUnread(t, r, strings.NewReader("s1 not this line\n"), 1, "--coordinates is refused: ", append([]string{"--name", "atlas", "--coordinates", "-"}, args...)...)
	}
}

// verifiedDocument is install --verify-only's JSON, strictly.
func verifiedDocument(t *testing.T, stdout string) (doc struct {
	Schema  int    `json:"schema"`
	Kind    string `json:"kind"`
	FarCast struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	} `json:"farcast"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Settled *struct {
		Tokens   *int `json:"tokens_seconds"`
		ReadBack *int `json:"read_back_seconds"`
	} `json:"settled"`
}) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil || dec.More() {
		t.Fatalf("not one verification document (%v):\n%s", err, printable(stdout))
	}
	if doc.Schema != installSchema || doc.Kind != installVerifiedKind || doc.Name != "atlas" || doc.State != "verified" {
		t.Errorf("the document is %+v", doc)
	}
	return doc
}

// --verify-only takes an entry from each state before verified to verified,
// with a line, on stdin or in the flag, or from the number an earlier line
// gave, and stops there: the number kept, the enrolment windows closed, no
// provider opened, nothing recorded and nothing created. At verified it
// sends nothing.
func TestInstallVerifyOnly(t *testing.T) {
	line := func(t *testing.T, e m3b14cEntry) string { return m3b14cLine(t, e.p, testProjectNumber) }
	for _, row := range []struct {
		name   string
		state  config.PendingState
		edit   func(t *testing.T, r verifyRig, e m3b14cEntry)
		stdin  func(t *testing.T, e m3b14cEntry) string
		flag   func(t *testing.T, e m3b14cEntry) string
		before bool // verified by an earlier run: nothing is sent
	}{
		{name: "keys_made with a line", state: config.PendingKeysMade, stdin: line},
		{name: "setup_shown with a line", state: config.PendingSetupShown, stdin: line},
		{name: "setup_shown with a broken line", state: config.PendingSetupShown,
			stdin: func(t *testing.T, e m3b14cEntry) string { return broken(line(t, e), 48, "\n") }},
		{name: "setup_shown with the line in the flag", state: config.PendingSetupShown, flag: line},
		{name: "coordinates_received with no line", state: config.PendingCoordinatesReceived},
		{name: "coordinates_received with a new number", state: config.PendingCoordinatesReceived,
			edit: func(t *testing.T, r verifyRig, e m3b14cEntry) {
				e.p.ProjectNumber = "111111111111"
				if err := r.dir.SavePending("atlas", e.p); err != nil {
					stepFailed(t, "dir.SavePending", err)
				}
			}, stdin: line},
		{name: "verified with no line", state: config.PendingVerified, before: true},
		{name: "verified with its line", state: config.PendingVerified, stdin: line, before: true},
		{name: "verified by a run that ended before its windows closed", state: config.PendingSetupShown,
			edit: func(t *testing.T, r verifyRig, e m3b14cEntry) {
				e.p.State, e.p.ProjectNumber = config.PendingVerified, testProjectNumber
				if err := r.dir.SavePending("atlas", e.p); err != nil {
					stepFailed(t, "dir.SavePending", err)
				}
			}, before: true},
	} {
		for _, mode := range []string{"json", "human"} {
			t.Run(row.name+"/"+mode, func(t *testing.T) {
				r := newVerifyRig(t)
				e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, row.state, r.fed)
				if row.edit != nil {
					row.edit(t, r, e)
				}
				args := []string{"-o", mode, "install", "--name", "atlas", "--verify-only"}
				var in io.Reader = noRead{t}
				switch {
				case row.stdin != nil:
					in = strings.NewReader(row.stdin(t, e))
					args = append(args, "--coordinates", "-")
				case row.flag != nil:
					args = append(args, "--coordinates", row.flag(t, e))
				}
				made := countEnrols(t)
				stdout, stderr, code := r.runOn(in, args...)
				if code != 0 {
					t.Fatalf("exit %d:\n%s%s", code, printable(stdout), printable(stderr))
				}
				p, err := r.dir.LoadPending("atlas")
				if err != nil || p.State != config.PendingVerified || p.ProjectNumber != testProjectNumber {
					t.Error("the entry is not at verified with the line's number")
				}
				if rd, wr := enrolling(t, r.dir, "atlas"); rd || wr {
					t.Errorf("enrolment windows open: reader %t, writer %t; want both closed", rd, wr)
				}
				if exists, _ := r.dir.InstanceExists("atlas"); exists || *r.opened != 0 || made() != 0 {
					t.Errorf("an instance made %t, %d providers opened, %d keys made; want none", exists, *r.opened, made())
				}
				if want := map[bool]int{false: 3, true: 0}[row.before]; clusterScoped(r.fed) != want {
					t.Errorf("%d cluster-scoped tokens; want %d", clusterScoped(r.fed), want)
				}
				if row.before && len(r.fed.Requests()) != 0 {
					t.Errorf("%d requests sent for a setup verified before; want none", len(r.fed.Requests()))
				}
				quotesNoneOf(t, "its output", stdout+stderr, m3b14cValues(e))
				if mode == "json" {
					doc := verifiedDocument(t, stdout)
					if (doc.Settled == nil) != row.before {
						t.Errorf("settled %+v; want none only where an earlier run verified it", doc.Settled)
					}
					if stderr != "" {
						t.Errorf("stderr %q; want nothing", printable(stderr))
					}
					return
				}
				first, said := fmt.Sprintf(msgVerifiedNow, "atlas"), msgVerifying+"\n"
				if row.before {
					first, said = fmt.Sprintf(msgVerifiedBefore, "atlas"), ""
				}
				if !strings.HasPrefix(stdout, first+"\n") || !strings.HasSuffix(stdout, fmt.Sprintf(msgVerifiedNext, "atlas")+"\n") {
					t.Errorf("stdout:\n%s", printable(stdout))
				}
				if stderr != said {
					t.Errorf("stderr %q; want %q", printable(stderr), printable(said))
				}
			})
		}
	}
}

// What --verify-only refuses, with nothing sent and nothing changed: the
// flags it does not go with; the values an install keeps; a name with no
// pending install, or one past its verification; an entry with no line yet,
// or never shown; a bare project number at every state; and at verified a
// line with another number.
func TestInstallVerifyOnlyRefusals(t *testing.T) {
	const number = "987654321098"
	bare := errBareNumberVerifyOnly.Error()
	for _, row := range []struct {
		name  string
		state config.PendingState // "" makes no entry
		route config.Route
		edit  func(t *testing.T, r verifyRig, e m3b14cEntry)
		args  []string
		stdin func(t *testing.T, e m3b14cEntry) string
		code  int
		kind  string // "" for a usage error, which has no envelope
		want  string
	}{
		{name: "with --check", args: []string{"--check"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "check")},
		{name: "with --setup-only", args: []string{"--setup-only"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "setup-only")},
		{name: "with --abandon", args: []string{"--abandon"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "abandon")},
		{name: "with --google-made-key", args: []string{"--google-made-key", "x"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "google-made-key")},
		{name: "with --yes", args: []string{"--yes"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "yes")},
		{name: "with --new-project", args: []string{"--new-project"}, code: 2, want: fmt.Sprintf(msgFlagsConflict, "verify-only", "new-project")},
		{name: "with --project", args: []string{"--project", ""}, code: 2, want: fmt.Sprintf(msgResumeKeepsValues, "project", "verify-only")},
		{name: "with --region", args: []string{"--region", "x"}, code: 2, want: fmt.Sprintf(msgResumeKeepsValues, "region", "verify-only")},
		{name: "with --provider", args: []string{"--provider", "gke"}, code: 2, want: fmt.Sprintf(msgResumeKeepsValues, "provider", "verify-only")},
		{name: "with --cost-limit", args: []string{"--cost-limit", "0"}, code: 2, want: fmt.Sprintf(msgResumeKeepsValues, "cost-limit", "verify-only")},
		{name: "no pending install", code: 1, kind: kindNotFound, want: fmt.Sprintf(msgNoPendingInstall, "atlas", "atlas")},
		{name: "an instance", edit: func(t *testing.T, r verifyRig, _ m3b14cEntry) {
			meta := vectorMeta()
			meta.Name = "atlas"
			writeRecord(t, r.dir, meta)
		}, code: 1, kind: kindNameTaken, want: fmt.Sprintf(msgInstallWhole, "atlas", "atlas", "atlas")},
		{name: "an entry with no pending.yaml", edit: func(t *testing.T, r verifyRig, _ m3b14cEntry) {
			emptyPendingEntry(t, r.dir, "atlas")
		}, code: 1, kind: kindPendingUnrecorded, want: fmt.Sprintf(msgInstallPendingEmpty, "atlas", "atlas")},
		{name: "a stopped hand-off", state: config.PendingVerified, edit: func(t *testing.T, r verifyRig, e m3b14cEntry) {
			m3b14cStopHandOff(t, r.dir, e)
		}, args: []string{"--coordinates", "-"}, code: 1, kind: kindInstallState, want: fmt.Sprintf(msgInstallHandOffUnfinished, "atlas", fmt.Sprintf(createWayOnPlan, "atlas"))},
		{name: "fallback 3", state: config.PendingSetupShown, route: config.RouteGoogleMadeKey, code: 1, kind: kindInstallState,
			want: fmt.Sprintf(msgVerifyKeyRoute, "atlas", "atlas")},
		{name: "fallback 3 at verified", state: config.PendingVerified, route: config.RouteGoogleMadeKey, code: 1, kind: kindInstallState,
			want: fmt.Sprintf(msgVerifyKeyRoute, "atlas", "atlas")},
		{name: "setup_shown with no line", state: config.PendingSetupShown, code: 1, kind: kindInstallState, want: fmt.Sprintf(msgVerifyNeedsLine, "atlas")},
		{name: "keys_made with no line", state: config.PendingKeysMade, code: 1, kind: kindInstallState, want: fmt.Sprintf(msgVerifyNeedsLine, "atlas")},
		{name: "a setup never shown", state: config.PendingKeysMade, edit: func(t *testing.T, r verifyRig, _ m3b14cEntry) {
			if err := os.RemoveAll(filepath.Join(r.dir.PendingDir(), "atlas", "identity", "writer")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, code: 1, kind: kindInstallState, want: fmt.Sprintf(msgNeverShown, "atlas", "atlas")},
		{name: "a bare number at setup_shown", state: config.PendingSetupShown, args: []string{"--coordinates", testProjectNumber}, code: 1, kind: kindLineRefused, want: bare},
		{name: "a bare number at coordinates_received", state: config.PendingCoordinatesReceived, args: []string{"--coordinates", testProjectNumber}, code: 1, kind: kindLineRefused, want: bare},
		{name: "a bare number at verified", state: config.PendingVerified, args: []string{"--coordinates", testProjectNumber}, code: 1, kind: kindLineRefused, want: bare},
		{name: "a bare number on stdin", state: config.PendingSetupShown, args: []string{"--coordinates", "-"},
			stdin: func(*testing.T, m3b14cEntry) string { return testProjectNumber + "\n" }, code: 1, kind: kindLineRefused, want: bare},
		{name: "an empty answer", state: config.PendingCoordinatesReceived, args: []string{"--coordinates", ""}, code: 1, kind: kindLineRefused, want: "--coordinates is refused"},
		{name: "nothing on stdin", state: config.PendingCoordinatesReceived, args: []string{"--coordinates", "-"}, code: 1, kind: kindLineRefused, want: "--coordinates is refused"},
		{name: "another number at verified", state: config.PendingVerified, args: []string{"--coordinates", "-"},
			stdin: func(t *testing.T, e m3b14cEntry) string { return m3b14cLine(t, e.p, number) }, code: 1, kind: kindLineRefused, want: errNumberNotVerified.Error()},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newVerifyRig(t)
			var e m3b14cEntry
			values := []string{testProjectNumber, number}
			if row.state != "" {
				route := row.route
				if route == "" {
					route = config.RouteCertificate
				}
				e = m3b14cPending(t, r.dir, "atlas", r.prov, route, row.state, r.fed)
				values = append(values, m3b14cValues(e)...)
			}
			if row.edit != nil {
				row.edit(t, r, e)
			}
			before := treeOf(t, r.dir.Path())
			var in io.Reader = strings.NewReader("")
			if row.stdin != nil {
				in = strings.NewReader(row.stdin(t, e))
			}
			stdout, stderr, code := r.runOn(in, append([]string{"-o", "json", "install", "--name", "atlas", "--verify-only"}, row.args...)...)
			var envelope struct {
				Error struct{ Kind, Message string }
			}
			said := stderr
			if stdout != "" {
				if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
					t.Fatalf("stdout is no envelope (%v):\n%s", err, printable(stdout))
				}
				said += envelope.Error.Message
			}
			if code != row.code || !strings.Contains(said, row.want) || (row.kind != "" && envelope.Error.Kind != row.kind) {
				t.Errorf("exit %d, kind %q, %q; want exit %d, kind %q, %q", code, envelope.Error.Kind, printable(said), row.code, row.kind, printable(row.want))
			}
			if n := len(r.fed.Requests()); n != 0 || *r.opened != 0 {
				t.Errorf("%d requests sent, %d providers opened; want none", n, *r.opened)
			}
			sameTree(t, "a refused verification", before, treeOf(t, r.dir.Path()))
			quotesNoneOf(t, "its refusal", stdout+stderr, values)
		})
	}
}

// A setup Google has not taken by the settle bound leaves the entry at
// coordinates_received with the line's number and the windows open, so that
// --verify-only alone verifies it again once it has; a run ended while it
// waits leaves the same.
func TestInstallVerifyOnlyAgain(t *testing.T) {
	for _, row := range []struct {
		name string
		ctx  func(t *testing.T) context.Context
	}{
		{"at the bound", func(t *testing.T) context.Context { return t.Context() }},
		{"interrupted", func(t *testing.T) context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			installSettleClock = func() settleClock {
				return settleClock{now: time.Now, sleep: func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }}
			}
			return ctx
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newVerifyRig(t)
			e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, nil)
			env, out, _ := installEnvAt(r.dir, output.ModeJSON, strings.NewReader(m3b14cLine(t, e.p, testProjectNumber)))
			err := (&installCommand{name: "atlas", coordinates: "-", verifyOnly: true}).Run(row.ctx(t), env, nil)
			if err == nil || !strings.Contains(err.Error(), "nothing was created: correct the setup") || out.Len() != 0 {
				t.Fatalf("a setup nobody made verifies as %s, stdout %q", m3b9dSaid(err), printable(out.String()))
			}
			p, lerr := r.dir.LoadPending("atlas")
			if lerr != nil || p.State != config.PendingCoordinatesReceived || p.ProjectNumber != testProjectNumber {
				t.Error("the entry does not keep the line's number at coordinates_received")
			}
			if rd, wr := enrolling(t, r.dir, "atlas"); !rd || !wr {
				t.Errorf("enrolment windows open: reader %t, writer %t; want both", rd, wr)
			}
			m3b14cPaste(r.fed, e)
			stdout, stderr, code := r.runOn(noRead{t}, "-o", "json", "install", "--name", "atlas", "--verify-only")
			if code != 0 {
				t.Fatalf("again: exit %d:\n%s%s", code, printable(stdout), printable(stderr))
			}
			verifiedDocument(t, stdout)
			// And the install goes on from there, as from any verified entry.
			_, stderr, code = r.runOn(strings.NewReader(m3b14cLine(t, e.p, testProjectNumber)), "install", "--name", "atlas", "--coordinates", "-", "--yes")
			if code != 0 || r.fp.created == nil {
				t.Fatalf("the install after it: exit %d:\n%s", code, printable(stderr))
			}
		})
	}
}

// stoppedLate is a context whose cancellation comes just after the read it
// bounds has ended.
type stoppedLate struct{ context.Context }

func (stoppedLate) Err() error { return context.Canceled }

// asItIsRead is a stdin that does something the first time it is read, as
// another farcast would while this one waits for its line, and then holds
// text.
type asItIsRead struct {
	do   func()
	text io.Reader
}

func (r *asItIsRead) Read(p []byte) (int, error) {
	if r.do != nil {
		r.do()
		r.do = nil
	}
	return r.text.Read(p)
}

// A run that waited, for its line or for Google, saves nothing over an entry
// that changed meanwhile: one another run verified, whose enrolment is
// closed, stays verified and goes on; and a new install begun under the same
// name keeps its own IDs, which this machine alone holds.
func TestInstallKeepsAnEntryAnotherRunChanged(t *testing.T) {
	verified := func(t *testing.T, r verifyRig, e m3b14cEntry) {
		stdout, stderr, code := r.runOn(noRead{t}, "-o", "json", "install", "--name", "atlas", "--verify-only")
		if code != 0 || stderr != "" {
			t.Fatalf("afterwards: exit %d:\n%s%s", code, printable(stdout), printable(stderr))
		}
		if doc := verifiedDocument(t, stdout); doc.Settled != nil {
			t.Error("afterwards the setup was verified again")
		}
	}
	otherVerifies := func(t *testing.T, r verifyRig, e m3b14cEntry) {
		stdout, stderr, code := r.runOn(noRead{t}, "install", "--name", "atlas", "--coordinates", m3b14cLine(t, e.p, testProjectNumber), "--verify-only")
		if code != 0 {
			t.Fatalf("the other run: exit %d:\n%s%s", code, printable(stdout), printable(stderr))
		}
	}
	otherBeginsAgain := func(t *testing.T, r verifyRig, _ m3b14cEntry) {
		if _, stderr, code := r.runOn(noRead{t}, "install", "--name", "atlas", "--abandon", "--yes"); code != 0 {
			t.Fatalf("the abandon: exit %d:\n%s", code, printable(stderr))
		}
		m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, nil)
	}
	// The new install's keys can still be enrolled: the run that read its line
	// for the old one closed nothing of it.
	stillEnrolling := func(t *testing.T, r verifyRig, _ m3b14cEntry) {
		p, err := r.dir.LoadPending("atlas")
		if err != nil {
			t.Fatal(err)
		}
		store, err := openStoreOf(r.dir, "atlas")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := openPendingEnrolment(store, p, time.Now()); err != nil {
			t.Errorf("the new install's keys: %s", printable(err.Error()))
		}
	}
	shown, back := config.PendingSetupShown, config.PendingCoordinatesReceived
	for _, row := range []struct {
		name  string
		state config.PendingState
		args  []string
		// at is when the other run comes: at the read of the line, or at the
		// first wait for Google.
		at    string
		other func(*testing.T, verifyRig, m3b14cEntry)
		after func(*testing.T, verifyRig, m3b14cEntry)
	}{
		{"verified while it read its line", shown, []string{"--verify-only"}, "read", otherVerifies, verified},
		{"verified, its number known, while it read its line", back, []string{"--verify-only"}, "read", otherVerifies, verified},
		{"verified while a resume read its line", shown, []string{"--yes"}, "read", otherVerifies, verified},
		{"begun again while it read its line", shown, []string{"--verify-only"}, "read", otherBeginsAgain, nil},
		{"begun again while a resume read its line", shown, []string{"--yes"}, "read", otherBeginsAgain, nil},
		{"begun again while a resume of a verified install read its line", config.PendingVerified, []string{"--yes"}, "read", otherBeginsAgain, stillEnrolling},
		{"begun again while it waited for Google", shown, []string{"--verify-only"}, "settle", otherBeginsAgain, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newVerifyRig(t)
			fed := r.fed
			if row.at == "settle" {
				fed = nil
			}
			e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, row.state, fed)
			var file []byte
			other := func() {
				row.other(t, r, e)
				var err error
				if file, err = os.ReadFile(filepath.Join(r.dir.PendingDir(), "atlas", "pending.yaml")); err != nil {
					t.Fatal(err)
				}
			}
			in := &asItIsRead{text: strings.NewReader(m3b14cLine(t, e.p, testProjectNumber))}
			if row.at == "read" {
				in.do = other
			} else {
				installSettleClock = func() settleClock {
					return settleClock{now: time.Now, sleep: func(context.Context, time.Duration) error {
						other()
						m3b14cPaste(r.fed, e)
						return nil
					}}
				}
			}
			stdout, stderr, code := r.runOn(in, append([]string{"-o", "json", "install", "--name", "atlas", "--coordinates", "-"}, row.args...)...)
			var envelope struct {
				Error struct{ Kind, Message string }
			}
			if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
				t.Fatalf("stdout is no envelope (%v):\n%s", err, printable(stdout))
			}
			kind, message := envelope.Error.Kind, envelope.Error.Message
			if code != 1 || stderr != "" || kind != kindInstallState || message != fmt.Sprintf(msgPendingChanged, "atlas") {
				t.Errorf("exit %d, %s %q, stderr %q; want install_state, %q", code, kind, message, printable(stderr), fmt.Sprintf(msgPendingChanged, "atlas"))
			}
			now, err := os.ReadFile(filepath.Join(r.dir.PendingDir(), "atlas", "pending.yaml"))
			if err != nil || !bytes.Equal(now, file) {
				t.Error("the entry is not the other run's any more")
			}
			if r.fp.created != nil {
				t.Error("a cluster was asked for")
			}
			if row.after != nil {
				row.after(t, r, e)
			}
		})
	}
}

// A run stopped while it reads its line from a pipe ends at once, sends
// nothing and saves nothing, whether the pipe stays open or the line had come
// by then. An interrupt cancels the run's context (Main).
func TestInstallStoppedWhileItReadsItsLine(t *testing.T) {
	for _, came := range []bool{false, true} {
		t.Run(fmt.Sprintf("the line came %t", came), func(t *testing.T) {
			r := newVerifyRig(t)
			e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var in io.Reader
			if came {
				in = &asItIsRead{do: cancel, text: strings.NewReader(m3b14cLine(t, e.p, testProjectNumber))}
			} else {
				open, w := io.Pipe()
				defer func() { _ = w.Close() }()
				in = &asItIsRead{do: cancel, text: open}
			}
			env, out, errb := installEnvAt(r.dir, output.ModeJSON, in)
			before := treeOf(t, r.dir.Path())
			ended := make(chan error, 1)
			go func() {
				ended <- (&installCommand{name: "atlas", coordinates: "-", verifyOnly: true}).Run(ctx, env, nil)
			}()
			select {
			case err := <-ended:
				if !errors.Is(err, context.Canceled) || err.Error() != fmt.Sprintf("instance %q's --coordinates was not taken: "+
					"the run was stopped while it read stdin; nothing was sent: context canceled", "atlas") {
					t.Errorf("%s; want msgStdinStopped", m3b9dSaid(err))
				}
			case <-time.After(time.Minute):
				t.Fatal("the run still waits for its line a minute after it was stopped")
			}
			if n := len(r.fed.Requests()); out.Len() != 0 || errb.Len() != 0 || n != 0 {
				t.Errorf("stdout %q, stderr %q, %d requests; want none", printable(out.String()), printable(errb.String()), n)
			}
			sameTree(t, "a stopped run", before, treeOf(t, r.dir.Path()))
		})
	}
}

// A run stopped just as its line has been read takes no answer either.
func TestCoordinatesStoppedAsTheLineEnds(t *testing.T) {
	p := walkLinePending(t, config.RouteCertificate)
	env, _, _ := installEnvAt("", output.ModeHuman, strings.NewReader(m3b14cLine(t, p, testProjectNumber)))
	n, err := (&installCommand{name: "atlas", coordinates: "-"}).checkCoordinates(stoppedLate{t.Context()}, env, wantOfPending(p))
	if n != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped run took the line: %s", m3b9dSaid(err))
	}
}

// A verification whose document does not reach stdout is still recorded, and
// the refusal says how to read it again.
func TestInstallVerifyOnlyNotPrinted(t *testing.T) {
	r := newVerifyRig(t)
	e := m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
	env, _, _ := installEnvAt(r.dir, output.ModeJSON, nil)
	env.Printer.Out = errWriter{}
	err := (&installCommand{name: "atlas", coordinates: m3b14cLine(t, e.p, testProjectNumber), verifyOnly: true}).Run(t.Context(), env, nil)
	if err == nil || err.Error() != fmt.Sprintf(msgVerifiedNotPrinted, "atlas", "atlas") {
		t.Errorf("%s; want msgVerifiedNotPrinted", m3b9dSaid(err))
	}
	if p, err := r.dir.LoadPending("atlas"); err != nil || p.State != config.PendingVerified {
		t.Error("the entry is not at verified")
	}
}

// errWriter is a stdout nothing reaches.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("test: stdout is closed") }

// The verification's vectors: one that waited on Google for the tokens and
// again for the read-back, and one that found the setup verified before.
func TestInstallVerifiedVectors(t *testing.T) {
	useVectorInstallStamp(t)
	verify := func(t *testing.T, p *config.Pending, prepare func(ids []devicekey.Identity)) []byte {
		t.Helper()
		dir := vectorConfigDir(t)
		ids := makeVectorPending(t, dir, p, true)
		if prepare != nil {
			prepare(ids)
		}
		got, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--name", "atlas", "--verify-only")
		if code != 0 {
			t.Fatalf("install --verify-only: exit %d:\n%s", code, printable(string(got)))
		}
		quotesNoneOf(t, "the document", string(got), append(vecCertSecrets(t), dir.Path()))
		return got
	}
	t.Run("verified", func(t *testing.T) {
		p := vectorPending(config.PendingCoordinatesReceived)
		got := verify(t, p, func(ids []devicekey.Identity) {
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			e := entryOf(t, p)
			e.ids = ids
			// Google takes the providers and the bindings 15 seconds in, and
			// the reader's own grant on the pool 15 after that.
			clock := &fakeSettleClock{t: settleT0, fail: func(n int) error {
				switch n {
				case 2:
					fed.AddProvider(vecCertNumber, p.Draw.Pool, p.Draw.ReaderProvider, ids[0].AnchorDER(), ids[0].ID().Hex())
					fed.AddProvider(vecCertNumber, p.Draw.Pool, p.Draw.WriterProvider, ids[1].AnchorDER(), ids[1].ID().Hex())
					fed.Bind(ids[0].ID().Hex(), e.readerEmail)
					fed.Bind(ids[1].ID().Hex(), e.writerEmail)
				case 4:
					fed.GrantPoolViewer(e.readerEmail)
				}
				return nil
			}}
			prev := installSettleClock
			installSettleClock = clock.clock
			t.Cleanup(func() { installSettleClock = prev })
		})
		if !bytes.Contains(got, []byte(`"settled":{"tokens_seconds":15,"read_back_seconds":30}`)) {
			t.Errorf("the times are not the clock's:\n%s", printable(string(got)))
		}
		checkVector(t, "install", "verified", got)
	})
	t.Run("verified_before", func(t *testing.T) {
		checkVector(t, "install", "verified_before", verify(t, vectorPending(config.PendingVerified), nil))
	})
}
