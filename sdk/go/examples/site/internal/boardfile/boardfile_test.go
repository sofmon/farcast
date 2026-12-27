package boardfile

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(DayLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestPostNames(t *testing.T) {
	for name, want := range map[string]PostName{
		"2027-01-12-k7f2m9":    {Day: day("2027-01-12"), Mark: "k7f2m9"},
		"2027-01-13-farcast-2": {Day: day("2027-01-13"), Mark: "farcast", N: 2},
	} {
		got, ok := ParsePostName(name)
		if !ok || got != want || got.String() != name {
			t.Errorf("ParsePostName(%q) = %+v, %v, written back as %q", name, got, ok, got.String())
		}
	}
	for _, name := range []string{"", "k7f2m9", "2027-01-12", "2027-13-01-k7f2m9", "2027-02-30-k7f2m9", "2027-01-12-K7F2M9", "2027-01-12-abc",
		"2027-01-12-k7f2m9-0", "2027-01-12-k7f2m9-", "2027-01-12-k7f2m9/x", "../2027-01-12-k7f2m9", "2027-01-12-k7f2m9\n"} {
		if got, ok := ParsePostName(name); ok {
			t.Errorf("ParsePostName(%q) = %+v, want none", name, got)
		}
	}
	for title, want := range map[string]bool{
		"photos-for-five": true, "a": true, "x2": true, strings.Repeat("a", MaxTitle): true,
		"": false, "write": false, "Photos": false, "a--b": false, "-a": false, "a-": false, "a/b": false, "a b": false, "..": false, strings.Repeat("a", MaxTitle+1): false,
	} {
		if ValidTitle(title) != want {
			t.Errorf("ValidTitle(%q) = %v", title, !want)
		}
	}
	if Heading("photos-for-five") != "Photos for five" || Heading("") != "" {
		t.Error("a title is not read as words")
	}
	// A day is the calendar's, in UTC.
	late := time.Date(2027, 1, 12, 23, 59, 59, 0, time.FixedZone("west", -5*3600))
	if Day(late) != "2027-01-13" {
		t.Errorf("Day(%v) = %s", late, Day(late))
	}
}

func TestPlaces(t *testing.T) {
	for key, want := range map[string]Place{
		"board/shown/photos-for-five/2027-01-12-k7f2m9":  {Kind: "shown", Post: "2027-01-12-k7f2m9", Title: "photos-for-five"},
		"board/gone/2027-01-12-k7f2m9":                   {Kind: "gone", Post: "2027-01-12-k7f2m9"},
		"board/waiting/known/2027-01-12-k7f2m9":          {Kind: "waiting", Post: "2027-01-12-k7f2m9", Pile: Known},
		"board/waiting/new/2027-01-12-k7f2m9":            {Kind: "waiting", Post: "2027-01-12-k7f2m9", Pile: New},
		"board/quiet/k7f2m9/2027-02-01":                  {Kind: "quiet", Mark: "k7f2m9", Day: "2027-02-01"},
		"board/writer/k7f2m9/20270112T140533Z":           {Kind: "writer", Mark: "k7f2m9", Made: "20270112T140533Z"},
		"board/closed-to-new":                            {Kind: "closed-to-new"},
		"board/summary/20270121T060000Z":                 {Kind: "summary", Made: "20270121T060000Z"},
		"board/summary/photos-for-five/20270121T060000Z": {Kind: "summary", Title: "photos-for-five", Made: "20270121T060000Z"},
	} {
		got := ParsePlace(key)
		if got.Post != "" {
			want.Name, _ = ParsePostName(want.Post)
		}
		if got != want {
			t.Errorf("ParsePlace(%q) = %+v, want %+v", key, got, want)
		}
	}
	for _, key := range []string{
		"", "board/", "board/shown/2027-01-12-k7f2m9", "board/shown/Photos/2027-01-12-k7f2m9", "board/shown/write/2027-01-12-k7f2m9",
		"board/shown/a/b/2027-01-12-k7f2m9", "board/shown/a/not-a-post", "board/gone/a/2027-01-12-k7f2m9", "board/waiting/2027-01-12-k7f2m9",
		"board/waiting/other/2027-01-12-k7f2m9", "board/quiet/k7f2m9/soon", "board/quiet/k7f2m9", "board/quiet/K7/2027-02-01",
		"board/writer/k7f2m9/now", "board/writer/k7f2m9/20271340T140533Z", "board/writer/k7f2m9/20270112T140533Z/x",
		"board/summary/", "board/summary/photos-for-five", "board/summary/Photos/20270121T060000Z", "board/summary//20270121T060000Z",
		"board/summary/20270121", "board/summary/a/b/20270121T060000Z", "board/summary/write/20270121T060000Z",
		"board/closed-to-new/x", "board/closed-to-newer", "board/sorted/2027-01-12-k7f2m9", "agreed/2027-01-12-k7f2m9",
	} {
		if got := ParsePlace(key); got.Kind != "" {
			t.Errorf("ParsePlace(%q) = %+v, want a name nobody knows", key, got)
		}
	}
	// The names of a mark's notes sort as the moments they were made at.
	a, b := time.Date(2027, 1, 12, 9, 59, 59, 0, time.UTC), time.Date(2027, 1, 12, 10, 0, 0, 0, time.UTC)
	if WriterName(a) >= WriterName(b) {
		t.Error("the names of two notes are not in the order of their moments")
	}
	if got, ok := ParseWriterName(WriterName(b)); !ok || !got.Equal(b) {
		t.Errorf("a note's name reads back as %v, %v", got, ok)
	}
}

func TestAPostIsWrittenAndReadBack(t *testing.T) {
	id, _ := ParsePostName("2027-01-12-k7f2m9")
	p := Post{Name: "Ana K.", Mark: "k7f2m9", Day: id.Day, At: time.Date(2027, 1, 12, 14, 5, 33, 0, time.UTC), Title: "photos-for-five", Words: "We are five.\n\nWhat does it cost?"}
	want := "name: Ana K.\nmark: k7f2m9\ntime: 2027-01-12T14:05:33Z\ntitle: photos-for-five\n\nWe are five.\n\nWhat does it cost?\n"
	if got := string(p.Format()); got != want {
		t.Fatalf("the post is written as\n%q, want\n%q", got, want)
	}
	back, err := ParsePost("photos-for-five", id, p.Format())
	if err != nil || *back != p {
		t.Errorf("it reads back as %+v, %v", back, err)
	}
	if got := back.Paragraphs(); len(got) != 2 || got[1][0] != "What does it cost?" {
		t.Errorf("its paragraphs are %q", got)
	}
	// A post that waits may begin a conversation, and then has no title yet.
	p.Title = ""
	waiting, err := ParseWaiting(id, p.Format())
	if err != nil || waiting.Title != "" {
		t.Errorf("a post that begins a conversation reads as %+v, %v", waiting, err)
	}
	if _, err := ParsePost("", id, p.Format()); !errors.Is(err, ErrPost) {
		t.Error("a post without a title can be shown")
	}
	// A post that says something else about itself than its place does is
	// not one, and neither is anything else that is not written as one.
	other, _ := ParsePostName("2027-01-12-p3w8xa")
	for name, data := range map[string]string{
		"another title":      strings.Replace(want, "photos-for-five", "something-else", 1),
		"no name":            strings.Replace(want, "name: Ana K.", "name: ", 1),
		"no time":            strings.Replace(want, "time: 2027-01-12T14:05:33Z", "time: noon", 1),
		"no words":           "name: Ana\nmark: k7f2m9\ntime: 2027-01-12T14:05:33Z\ntitle: photos-for-five\n\n \n",
		"no empty line":      "name: Ana\nmark: k7f2m9\ntime: 2027-01-12T14:05:33Z\ntitle: photos-for-five\nWords.",
		"a line twice":       "name: Ana\nname: Bo\nmark: k7f2m9\ntime: 2027-01-12T14:05:33Z\ntitle: photos-for-five\n\nWords.\n",
		"a line with no key": "Ana\nmark: k7f2m9\ntime: 2027-01-12T14:05:33Z\ntitle: photos-for-five\n\nWords.\n",
		"too large":          want + strings.Repeat("w", MaxObject),
		"nothing":            "",
	} {
		if _, err := ParsePost("photos-for-five", id, []byte(data)); !errors.Is(err, ErrPost) {
			t.Errorf("a post with %s was read: %v", name, err)
		}
	}
	if _, err := ParsePost("photos-for-five", other, []byte(want)); !errors.Is(err, ErrPost) {
		t.Error("a post under another mark's name was read")
	}
	if _, err := ParseWaiting(id, []byte(strings.Replace(want, "photos-for-five", "Not A Title", 1))); !errors.Is(err, ErrPost) {
		t.Error("a waiting post for a conversation that cannot be one was read")
	}
	// A line this program does not know is passed over.
	if _, err := ParsePost("photos-for-five", id, []byte(strings.Replace(want, "\n\n", "\nsorted: idea\n\n", 1))); err != nil {
		t.Errorf("a post with one more line: %v", err)
	}
}

func TestWordsHaveOneShape(t *testing.T) {
	for in, want := range map[string]string{
		"One.":                              "One.",
		"  One. \t\r\n\r\n\r\n\r\nTwo.  \n": "  One.\n\nTwo.",
		"\n\n\nOne.\nTwo.\n\n":              "One.\nTwo.",
		"One.\rTwo.":                        "One.\nTwo.",
		"a\x00b\x1b[31mc\u202ed\u2066e":     "ab[31mcde",
		"\xff\xfe":                          "\uFFFD",
		" \t\n ":                            "",
		"tab\tstays":                        "tab\tstays",
	} {
		got := Words(in)
		if got != want {
			t.Errorf("Words(%q) = %q, want %q", in, got, want)
		}
		if again := Words(got); again != got {
			t.Errorf("Words is not settled: %q becomes %q", got, again)
		}
		// The same words have the same fingerprint, however they were sent.
		if Fingerprint(in) != Fingerprint(want) {
			t.Errorf("%q and %q have two fingerprints", in, want)
		}
	}
	if Fingerprint("One.") == Fingerprint("One!") || !strings.HasPrefix(Fingerprint("One."), "sha256:") || len(Fingerprint("")) != 7+64 {
		t.Error("a fingerprint is not one")
	}
	if OneLine("  Ana \r\n\t K.\x00 ") != "Ana K." {
		t.Errorf("OneLine = %q", OneLine("  Ana \r\n\t K.\x00 "))
	}
}

func TestNotesAreWrittenAndReadBack(t *testing.T) {
	// Gone.
	for _, n := range []GoneNote{
		{Day: day("2027-01-14"), Reason: GoneTakenBack, Title: "photos-for-five"},
		{Day: day("2027-01-14"), Reason: GoneRefused},
		{Day: day("2027-01-14"), Reason: GoneRunOut},
		{Day: day("2027-01-14"), Reason: GoneRemoved, Title: "a"},
	} {
		if got := ParseGone(n.Format()); got != n {
			t.Errorf("a note %+v reads back as %+v", n, got)
		}
	}
	if got := string(GoneNote{Day: day("2027-01-14"), Reason: GoneTakenBack, Title: "photos-for-five"}.Format()); got != "day: 2027-01-14\nreason: taken-back\ntitle: photos-for-five\n" {
		t.Errorf("a note is written as %q", got)
	}
	// Whatever a note says, it means gone: it never fails to read.
	for _, data := range []string{"", "\x00\xff", "reason: something-new\n", "reason\n", strings.Repeat("x", MaxObject+1), "title: Not A Title\nday: soon\n"} {
		if got := ParseGone([]byte(data)); got != (GoneNote{Reason: GoneRemoved}) {
			t.Errorf("ParseGone(%.20q) = %+v", data, got)
		}
	}

	// Agreed.
	id, _ := ParsePostName("2027-01-12-k7f2m9")
	a := Agreement{Day: id.Day, Mark: "k7f2m9", Sentences: SentencesNow, Text: Fingerprint("We are five.")}
	if got := string(a.Format()); got != "day: 2027-01-12\nmark: k7f2m9\nsentences: 1\ntext: "+Fingerprint("We are five.")+"\n" {
		t.Errorf("an agreement is written as %q", got)
	}
	back, ok := ParseAgreed(a.Format())
	if !ok || back != a {
		t.Errorf("an agreement reads back as %+v, %v", back, ok)
	}
	// It holds for its post and those words, in whatever shape they come.
	other, _ := ParsePostName("2027-01-13-k7f2m9")
	stranger, _ := ParsePostName("2027-01-12-p3w8xa")
	if !a.Holds(id, "We are five.\r\n") || a.Holds(id, "We are six.") || a.Holds(other, "We are five.") || a.Holds(stranger, "We are five.") {
		t.Error("an agreement holds for what it should not, or not for what it should")
	}
	unknown := a
	unknown.Sentences = "99"
	if unknown.Holds(id, "We are five.") {
		t.Error("an agreement to sentences nobody wrote holds")
	}
	for _, data := range []string{"", "day: 2027-01-12\nmark: k7f2m9\nsentences: 1\n", "day: soon\nmark: k7f2m9\nsentences: 1\ntext: sha256:00\n",
		"day: 2027-01-12\nmark: K7\nsentences: 1\ntext: sha256:00\n", "day: 2027-01-12\nmark: k7f2m9\nsentences: 1\ntext: the words themselves\n"} {
		if got, ok := ParseAgreed([]byte(data)); ok {
			t.Errorf("ParseAgreed(%q) = %+v", data, got)
		}
	}
	// The sentences of every version that was ever shown are in the code.
	if len(Sentences[SentencesNow]) != 3 {
		t.Error("the form's sentences are not three")
	}
	for _, s := range Sentences[SentencesNow] {
		if strings.Contains(string(a.Format()), s) {
			t.Error("an agreement holds the sentences themselves")
		}
	}
}

func TestPasswords(t *testing.T) {
	// A password is drawn from what it is given, 15 bytes of it, and
	// nothing else decides it.
	source := bytes.NewReader(bytes.Repeat([]byte{0xff}, 15))
	p, err := NewPassword(source)
	if err != nil || p != "999999-999999-999999-999999" || source.Len() != 0 {
		t.Errorf("NewPassword of all ones = %q, %v, with %d bytes left", p, err, source.Len())
	}
	if p, _ := NewPassword(bytes.NewReader(make([]byte, 15))); p != "AAAAAA-AAAAAA-AAAAAA-AAAAAA" {
		t.Errorf("NewPassword of all zeros = %q", p)
	}
	// Five bits a character, in order: 00000 00001 00010 … is A B C …
	bits := []byte{0b00000000, 0b01000100, 0b00110010, 0b00010100, 0b11000111, 0b01000010, 0b01010100, 0b10110110, 0b00110101, 0b11001111, 0b10000100, 0b01100101, 0b00111010, 0b01010110, 0b11010111}
	if p, _ := NewPassword(bytes.NewReader(bits)); p != "ABCDEF-GHJKLM-NPQRST-UVWXYZ" {
		t.Errorf("NewPassword counts its characters as %q", p)
	}
	if _, err := NewPassword(bytes.NewReader(make([]byte, 14))); err == nil {
		t.Error("a password was made from too little")
	}
	if _, err := NewPassword(failing{}); err == nil {
		t.Error("a password was made from a source that fails")
	}
	// From the system's source, every character of the alphabet comes up,
	// and no other.
	seen := map[rune]int{}
	for range 400 {
		p, err := NewPassword(rand.Reader)
		if err != nil || len(p) != 27 || strings.Count(p, "-") != 3 {
			t.Fatalf("NewPassword = %q, %v", p, err)
		}
		for _, r := range strings.ReplaceAll(p, "-", "") {
			seen[r]++
		}
	}
	if len(seen) != 32 || len(PasswordAlphabet) != 32 {
		t.Errorf("%d different characters came up, want 32", len(seen))
	}
	for r := range seen {
		if !strings.ContainsRune(PasswordAlphabet, r) || strings.ContainsRune("IO01", r) {
			t.Errorf("a password holds %q", r)
		}
	}

	// It is compared in one shape, however somebody wrote it.
	canon, ok := CanonPassword(" abcdef-ghjklm npqrst\tuvwxyz\n")
	if !ok || canon != "ABCDEFGHJKLMNPQRSTUVWXYZ" {
		t.Errorf("CanonPassword = %q, %v", canon, ok)
	}
	for _, s := range []string{"", "hunter2", "ABCDEF-GHJKLM-NPQRST-UVWXY", "ABCDEF-GHJKLM-NPQRST-UVWXYZ2", "ABCDEF-GHJKLM-NPQRST-UVWXY0", "ABCDEF-GHJKLM-NPQRST-UVWXYI", "ÄBCDEF-GHJKLM-NPQRST-UVWXY"} {
		if _, ok := CanonPassword(s); ok {
			t.Errorf("CanonPassword(%q) is one", s)
		}
	}

	// Storage keeps a fingerprint, bound to the mark.
	fp := PasswordFingerprint("k7f2m9", canon)
	if !strings.HasPrefix(fp, "sha256:") || len(fp) != 7+64 || strings.Contains(fp, canon) || fp == PasswordFingerprint("p3w8xa", canon) {
		t.Errorf("the fingerprint is %q", fp)
	}
	note := WriterNote{Password: fp}
	if got := string(note.Format()); got != "password: "+fp+"\n" {
		t.Errorf("a note is written as %q", got)
	}
	back, ok := ParseWriter(note.Format())
	other, _ := CanonPassword("ABCDEF-GHJKLM-NPQRST-UVWXY2")
	if !ok || back != note || !back.Opens("k7f2m9", canon) || back.Opens("p3w8xa", canon) || back.Opens("k7f2m9", other) || back.Opens("k7f2m9", "") {
		t.Errorf("the note reads back as %+v, %v, or opens for the wrong one", back, ok)
	}
	blocked, ok := ParseWriter(WriterNote{Blocked: true}.Format())
	if !ok || !blocked.Blocked || blocked.Opens("k7f2m9", canon) || string(WriterNote{Blocked: true}.Format()) != "blocked: yes\n" {
		t.Errorf("a block reads back as %+v, %v", blocked, ok)
	}
	// A note that is neither opens nothing.
	for _, data := range []string{"", "password: " + canon + "\n", "password: sha256:00\n", "blocked: no\n", "password\n", strings.Repeat("x", MaxObject+1)} {
		if got, ok := ParseWriter([]byte(data)); ok || got.Opens("k7f2m9", canon) {
			t.Errorf("ParseWriter(%.30q) = %+v, %v", data, got, ok)
		}
	}
	if (WriterNote{}).Opens("k7f2m9", canon) {
		t.Error("an empty note opens")
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestMarksAndUsernames(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		m, err := NewMark(rand.Reader)
		if err != nil || !ValidMark(m) {
			t.Fatalf("NewMark = %q, %v", m, err)
		}
		seen[m] = true
	}
	if len(seen) < 199 {
		t.Errorf("200 marks were %d different ones", len(seen))
	}
	if m, _ := NewMark(bytes.NewReader([]byte{0, 0, 0, 0})); m != "aaaaaa" {
		t.Errorf("NewMark of all zeros = %q", m)
	}
	// A mark is 4 to 16 small letters and digits. The ones the site makes
	// are six, of 32 characters that do not look alike.
	for mark, want := range map[string]bool{
		"k7f2m9": true, "aaaaaa": true, "farcast": true, "ana1": true, "zz91qq": true, strings.Repeat("a", 16): true,
		"abc": false, strings.Repeat("a", 17): false, "K7F2M9": false, "k7f2-9": false, "k7f2 m9": false, "k7f2m9\n": false, "": false,
	} {
		if ValidMark(mark) != want {
			t.Errorf("ValidMark(%q) = %v", mark, !want)
		}
	}
	for m := range seen {
		if len(m) != MarkLength || strings.Trim(m, MarkAlphabet) != "" || strings.ContainsAny(m, "io01") {
			t.Errorf("the site made the mark %q", m)
		}
	}
	if len(MarkAlphabet) != 32 {
		t.Errorf("the marks are drawn from %d characters", len(MarkAlphabet))
	}
	for name, want := range map[string]string{
		"Ana":                    "ana-k7f2m9",
		"  Ana  K. ":             "ana-k-k7f2m9",
		"Åsa Öberg":              "åsa-öberg-k7f2m9",
		"!!!":                    "writer-k7f2m9",
		"":                       "writer-k7f2m9",
		"x\ny":                   "x-y-k7f2m9",
		strings.Repeat("n", 100): strings.Repeat("n", 24) + "-k7f2m9",
		"<script>":               "script-k7f2m9",
	} {
		got := Username(name, "k7f2m9")
		if got != want {
			t.Errorf("Username(%q) = %q, want %q", name, got, want)
		}
		if mark, ok := MarkOfUsername(got); !ok || mark != "k7f2m9" {
			t.Errorf("MarkOfUsername(%q) = %q, %v", got, mark, ok)
		}
	}
	for in, want := range map[string]string{" ANA-K7F2M9 ": "k7f2m9", "k7f2m9": "k7f2m9", "a-b-c-k7f2m9": "k7f2m9", "ana-ana1": "ana1"} {
		if mark, ok := MarkOfUsername(in); !ok || mark != want {
			t.Errorf("MarkOfUsername(%q) = %q, %v", in, mark, ok)
		}
	}
	for _, in := range []string{"", "ana", "ana-", "k7f2m9-ana", "ana-k7f2m9-1", "ana-" + strings.Repeat("a", 17)} {
		if mark, ok := MarkOfUsername(in); ok {
			t.Errorf("MarkOfUsername(%q) = %q", in, mark)
		}
	}
}

// What nobody read is kept for 30 days, counted from the end of its day, and
// the fingerprint of a password nothing names for 48 hours. The numbers are
// the design's; the site's program and the owner's helper both go by them.
func TestHowLongTheBoardKeeps(t *testing.T) {
	if KeepUnread != 30*24*time.Hour || KeepUnnamed != 48*time.Hour {
		t.Errorf("the board keeps what nobody read for %v, and a fingerprint nothing names for %v", KeepUnread, KeepUnnamed)
	}
	since := time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC)
	if RanOut(since, since.Add(31*24*time.Hour-time.Second)) {
		t.Error("it ran out a second before 30 days were over, counted from the end of its day")
	}
	if !RanOut(since, since.Add(31*24*time.Hour)) {
		t.Error("it did not run out when 30 days were over, counted from the end of its day")
	}
}
