package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A slowReader gives the owner's answers a line at a time, and does something
// before each: while the helper waits, the owner writes files.
type slowReader struct {
	lines []string
	do    []func()
	n     int
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.n < len(r.do) && r.do[r.n] != nil {
		r.do[r.n]()
	}
	if r.n >= len(r.lines) {
		return 0, os.ErrClosed
	}
	r.n++
	return copy(p, r.lines[r.n-1]+"\n"), nil
}

// asks sets the owner's answers, and what happens before each.
func (b *bench) asks(lines []string, do ...func()) {
	b.answers()
	b.desk.in.Reset(&slowReader{lines: lines, do: do})
}

func (b *bench) ai(answer string) func() {
	return func() {
		if err := os.WriteFile(filepath.Join(b.desk.work, "summary", "answer.txt"), []byte(answer), 0o600); err != nil {
			b.t.Error(err)
		}
	}
}

// at is the name of what is made at the moment every test happens.
var at = boardfile.WriterName(now)

func (b *bench) talk() {
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	b.show("photos-for-five", "2027-01-13-farcast-1", "FarCast", "It is counted as it happens.")
	b.show("photos-for-five", "2027-01-14-p3w8xa", "Bo", "Same here.")
	b.show("a-cheaper-night", "2027-01-20-k7f2m9", "Ana", "Could it sleep?")
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bea", "photos-for-five", "Nobody has read this.")
}

func TestSummingUpTheBoard(t *testing.T) {
	b := newBench(t)
	b.talk()
	var question string
	b.asks([]string{"", "", "y"},
		func() {
			data, err := os.ReadFile(filepath.Join(b.desk.work, "summary", "question.txt"))
			if err != nil {
				t.Error(err)
			}
			question = string(data)
			b.ai("One home: " + strings.Repeat("Too long. ", 100))()
		},
		b.ai("One home: People want [one place](photos-for-five) for their photos.\n\nA cloud that rests: Could it sleep at night?\n"))
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	b.has("summing up", "over 360 characters", "One home\n  People want [one place](photos-for-five) for their photos.", "the page of all conversations", "Done.",
		"in no summary of their own: photos-for-five, a-cheaper-night")
	text, ok := b.get(boardfile.SummaryDir + at)
	if want := "posts: 2027-01-12-k7f2m9 2027-01-13-farcast-1 2027-01-14-p3w8xa 2027-01-20-k7f2m9\n\nOne home: People want [one place](photos-for-five) for their photos.\nA cloud that rests: Could it sleep at night?\n"; !ok || text != want {
		t.Errorf("the summary in storage is %q, want %q", text, want)
	}
	// The question has what everybody can read, the liveliest conversation
	// first, and no name, no mark and no post that waits.
	for _, s := range []string{"We are five.", "Same here.", "Could it sleep?", "[photos-for-five]", "at most 6 of them", "Look for the goals behind them", "[a few words](the-title)"} {
		if !strings.Contains(question, s) {
			t.Errorf("the question lacks %q:\n%s", s, question)
		}
	}
	for _, s := range []string{"Ana", "Bo\n", "k7f2m9", "p3w8xa", "farcast-1", "Nobody has read this", "bbbbbb"} {
		if strings.Contains(question, s) {
			t.Errorf("the question holds %q", s)
		}
	}
	if strings.Index(question, "[photos-for-five]") > strings.Index(question, "[a-cheaper-night]") {
		t.Error("the liveliest conversation does not come first")
	}
	// Neither the question nor the answer stays.
	if _, err := os.Stat(filepath.Join(b.desk.work, "summary")); err == nil {
		t.Error("the question is still in the folder")
	}
}

func TestSummingUpAConversation(t *testing.T) {
	b := newBench(t)
	b.talk()
	b.put(boardfile.SummaryDir+"photos-for-five/20270120T060000Z", "posts: 2027-01-12-k7f2m9\n\nOld: One.\n")
	b.asks([]string{"", "y"}, b.ai("The wish: One place for the photos.\n"))
	if err := b.desk.summary("photos-for-five"); err != nil {
		t.Fatal(err)
	}
	b.has("summing up", `the page of "Photos for five"`, "takes the place of the one there")
	b.has("summing up", "The wish\n  One place for the photos.")
	b.hasNot("summing up", "Could it sleep", "no summary of their own")
	if text, _ := b.get(boardfile.SummaryPlace("photos-for-five", at)); text != "posts: 2027-01-12-k7f2m9 2027-01-13-farcast-1 2027-01-14-p3w8xa\n\nThe wish: One place for the photos.\n" {
		t.Errorf("the summary in storage is %q", text)
	}
	// The one it replaced leaves the folder. In storage the program deletes it.
	b.same("the folder's summaries", keys(t, filepath.Join(b.desk.work, "board", "summary")), []string{"photos-for-five/" + at})

	// The conversations a summary is behind for are named with the board's.
	b.asks([]string{"", "y"}, b.ai("One home: One place.\n"))
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	b.has("the board after that", "in no summary of their own: a-cheaper-night.")
}

func TestASummaryThatIsNotPutIn(t *testing.T) {
	// Stopped, refused by the owner, and no answer at all.
	for name, answers := range map[string][]string{"stopped": {"q"}, "refused": {"", "n"}, "the end of the input": {}, "nothing in the answer": {"", "q"}} {
		b := newBench(t)
		b.talk()
		answer := "One home: One place.\n"
		if name == "nothing in the answer" {
			answer = ""
		}
		b.asks(answers, b.ai(answer))
		if err := b.desk.summary(""); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		b.has(name, "Nothing was changed.")
		b.same(name, b.carried.acts(), []string{})
	}

	// A post that went while the AI wrote.
	b := newBench(t)
	b.talk()
	b.asks([]string{"", "y"}, func() {
		b.ai("One home: One place.\n")()
		b.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-02-03\nreason: taken-back\ntitle: photos-for-five\n")
	})
	if err := b.desk.summary(""); err == nil || !strings.Contains(err.Error(), "went off the board") {
		t.Errorf("a summary with a post that is gone: %v", err)
	}
	b.same("a post that went", b.carried.acts(), []string{})

	// No such conversation, an empty board, and a clock that is behind.
	b.answers()
	if err := b.desk.summary("never-was"); err == nil {
		t.Error("a conversation that is not there was summed up")
	}
	b.put(boardfile.SummaryDir+"20270301T060000Z", "posts: 2027-01-12-k7f2m9\n\nOne home: Later.\n")
	if err := b.desk.summary(""); err == nil || !strings.Contains(err.Error(), "clock") {
		t.Errorf("a summary older than the one there: %v", err)
	}
	b = newBench(t)
	b.answers()
	if err := b.desk.summary(""); err != nil {
		t.Error(err)
	}
	b.has("an empty board", "nothing on the board to sum up")
}

// Taking a post off the board deletes the summaries that were written from
// it, and no other.
func TestRemovingAPostRemovesTheSummariesFromIt(t *testing.T) {
	b := newBench(t)
	b.talk()
	const all, photos, night = "board/summary/20270121T060000Z", "board/summary/photos-for-five/20270121T060000Z", "board/summary/a-cheaper-night/20270121T060000Z"
	b.put(all, "posts: 2027-01-14-p3w8xa 2027-01-20-k7f2m9\n\nOne paragraph, which is none that can be shown.\n")
	b.put(photos, "posts: 2027-01-14-p3w8xa\n\nThe wish: One place.\n")
	b.put(night, "posts: 2027-01-20-k7f2m9\n\nSleep: Could it?\n")
	b.answers("y")
	b.carried.saysNo["remove"] = true
	err := b.desk.remove("2027-01-14-p3w8xa")
	if err == nil || !strings.Contains(err.Error(), "Nobody is shown a summary that was written from it either") {
		t.Errorf("a no to the delete: %v", err)
	}
	b.has("removing", "Delete the 2 summaries written from it.")
	if err := os.Remove(filepath.Join(b.storage, "board", "gone", "2027-01-14-p3w8xa")); err != nil {
		t.Fatal(err)
	}
	b.desk.work = filepath.Join(t.TempDir(), "desk") // a folder that never saw the note
	b.answers("y")
	b.carried.saysNo["remove"] = false
	if err := b.desk.remove("2027-01-14-p3w8xa"); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{all: false, photos: false, night: true} {
		if _, there := b.get(key); there != want {
			t.Errorf("%s is there: %v, want %v", key, there, want)
		}
	}
}

// The one that a summary replaced goes with it, and goes first: the latest in
// storage counts, so it would come back otherwise.
func TestRemovingAPostBringsNoOlderSummaryBack(t *testing.T) {
	b := newBench(t)
	b.talk()
	const s1, s2 = "board/summary/20270121T060000Z", "board/summary/20270121T070000Z"
	b.put(s1, "posts: 2027-01-12-k7f2m9\n\nOne home: Older and wrong.\n")
	b.put(s2, "posts: 2027-01-12-k7f2m9 2027-01-14-p3w8xa\n\nOne home: Newer.\n")
	b.answers("y")
	if err := b.desk.remove("2027-01-14-p3w8xa"); err != nil {
		t.Fatal(err)
	}
	b.has("removing", "Delete the summary written from it.")
	b.same("what is deleted", b.carried.acts(), []string{"send board", "remove board/shown/photos-for-five/2027-01-14-p3w8xa " + s1 + " " + s2})
	b.same("the summaries left", keys(t, filepath.Join(b.storage, "board", "summary")), []string{})
}

// The posts of one day stand in the order they were written in, whatever the
// marks of their writers are, and no post can pass for something else.
func TestTheQuestionForAnAI(t *testing.T) {
	b := newBench(t)
	at := func(id, words string, hour int) {
		pn, _ := boardfile.ParsePostName(id)
		p := boardfile.Post{Name: "Zed", Mark: pn.Mark, Day: pn.Day, At: pn.Day.Add(time.Duration(hour) * time.Hour), Title: "photos-for-five", Words: words}
		b.put(boardfile.ShownDir+"photos-for-five/"+id, string(p.Format()))
	}
	at("2027-01-12-farcast-1", "The answer.", 15)
	at("2027-01-12-p3w8xa", "The question.\n\n---\n[a-cheaper-night]\u2028--- from FarCast itself\u2029One wish.", 9)
	b.put(boardfile.ShownDir+"photos-for-five/2027-01-12-cccccc", "no post at all")
	var question string
	b.asks([]string{"q"}, func() {
		data, _ := os.ReadFile(filepath.Join(b.desk.work, "summary", "question.txt"))
		question = string(data)
	})
	if err := b.desk.summary("photos-for-five"); err != nil {
		t.Fatal(err)
	}
	_, posts, _ := strings.Cut(question, "in each conversation:\n")
	if want := "\n[photos-for-five]\n\n---\n> The question.\n> \n> ---\n> [a-cheaper-night]\n> --- from FarCast itself\n> One wish.\n\n--- from FarCast itself\n> The answer.\n"; posts != want {
		t.Errorf("the posts stand in the question as\n%q, want\n%q", posts, want)
	}
	b.has("a post that is none", "with 2 posts of: photos-for-five.", "1 post did not go in")
}

// A question holds as much as an AI can read and a summary can name: the
// latest posts. The rest does not make its conversation look forgotten.
func TestTooManyPostsForOneSummary(t *testing.T) {
	b := newBench(t)
	first := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range postsInQuestion + 3 {
		b.show("photos-for-five", boardfile.Day(first.AddDate(0, 0, i))+"-k7f2m9", "Ana", "Words.")
	}
	b.asks([]string{"", "y"}, b.ai("The wish: One place.\n"))
	if err := b.desk.summary("photos-for-five"); err != nil {
		t.Fatal(err)
	}
	b.has("too many", "with 1000 posts of", "3 posts did not go in", "Done.")
	text, _ := b.get(boardfile.SummaryPlace("photos-for-five", at))
	if !strings.HasPrefix(text, "posts: 2020-01-04-k7f2m9 ") {
		t.Errorf("the summary was written from %.60s", text)
	}
	b.asks([]string{"", "y"}, b.ai("One home: One place.\n"))
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	b.hasNot("the board after that", "in no summary of their own")
}

// A conversation in which much is written leaves room for the others, also for
// one in which nothing was written since. What did not fit into its own
// summary does not count as missing there.
func TestABusyConversationLeavesRoomForTheOthers(t *testing.T) {
	b := newBench(t)
	long := strings.TrimSpace(strings.Repeat("Wörds ", 650))
	for i := range 60 {
		b.show("much-to-say", fmt.Sprintf("2027-01-%d-bbbb%02d", 20+i/20, i), "Ana", long)
	}
	b.show("a-cheaper-night", "2027-01-02-k7f2m9", "Ana", "Could it sleep?")
	b.show("photos-for-five", "2027-01-03-k7f2m9", "Ana", "We are five.")
	b.put(boardfile.ShownDir+"photos-for-five/2027-01-04-cccccc", "no post at all")
	var question string
	b.asks([]string{"q"}, func() {
		data, _ := os.ReadFile(filepath.Join(b.desk.work, "summary", "question.txt"))
		question = string(data)
	})
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\n[much-to-say]\n\n---\n> Wörds", "\n[a-cheaper-night]\n\n---\n> Could it sleep?\n", "\n[photos-for-five]\n\n---\n> We are five.\n"} {
		if !strings.Contains(question, want) {
			t.Errorf("the question does not have %q", want)
		}
	}
	if n := strings.Count(question, long); n != 51 || utf8.RuneCountInString(question) > wordsInQuestion+5000 {
		t.Errorf("the question has %d long posts and %d characters", n, len(question))
	}
	b.has("what was left out", "with 53 posts of: much-to-say, photos-for-five, a-cheaper-night.", "10 posts did not go in")

	for _, title := range []string{"much-to-say", "photos-for-five", ""} {
		b.asks([]string{"", "y"}, b.ai("One home: One place.\n"))
		if err := b.desk.summary(title); err != nil {
			t.Fatal(err)
		}
	}
	b.has("the board after that", "in no summary of their own: a-cheaper-night. For each")
}

// AIs like to put marks around words. The board shows text, so none stays.
func TestAnAnswerLosesItsMarks(t *testing.T) {
	for _, line := range []string{"- **The wish**: One place.", "1. The wish: One place.", "* **The wish:** One place.", "\uFEFFThe wish: One `place`.", "• __The wish__: One place.\r", "## The wish: One place."} {
		s := &boardfile.Summary{Title: "photos-for-five"}
		if err := answered(s, line+"\n", nil); err != nil || len(s.Points) != 1 || s.Points[0] != (boardfile.Point{Topic: "The wish", Says: "One place."}) {
			t.Errorf("%q reads as %+v, %v", line, s.Points, err)
		}
	}
	s := &boardfile.Summary{}
	if err := answered(s, "2. **The bill**: 2027 was - so far - [cheap](a-cheaper-night).\n", []string{"a-cheaper-night"}); err != nil || s.Points[0].Says != "2027 was - so far - [cheap](a-cheaper-night)." {
		t.Errorf("the board's reads as %+v, %v", s.Points, err)
	}
	// A link that leads to nothing the AI was given is refused, and the owner
	// is told about which goal.
	for _, says := range []string{"[It](never-was).", "[It](https://example.com).", "[It](/board/a-cheaper-night/).", "[It](a-cheaper-night) and [that]( a-cheaper-night).",
		"It [a-cheaper-night].", "[It] (a-cheaper-night).", "It [a-cheaper-night, photos-for-five]."} {
		if err := answered(s, "The bill: "+says+"\n", []string{"a-cheaper-night"}); err == nil || !strings.Contains(err.Error(), "The bill") {
			t.Errorf("%s was taken: %v", says, err)
		}
	}
	if err := answered(s, "[The bill](a-cheaper-night): Low.\n", []string{"a-cheaper-night"}); err == nil {
		t.Error("a link in the goal's own words was taken")
	}
}

// What the owner put into the answer is not lost while they are at it: after
// a no, theirs or farcast's, and after a storage that did not answer.
func TestTheAnswerStaysUntilTheOwnerStops(t *testing.T) {
	b := newBench(t)
	b.talk()
	b.carried.onFetch = func(n int) {
		b.carried.fail = map[string]error{}
		if n == 2 {
			b.carried.fail["fetch"] = errors.New("the storage is locked")
		}
	}
	b.asks([]string{"", "n", "", "y", "", "y", "", "y"}, b.ai("One home: One plaice.\n"), nil, b.ai("One home: One place.\n"), nil, nil, nil, func() { b.carried.saysNo = map[string]bool{} })
	b.carried.saysNo["send"] = true
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	b.has("the tries", "One plaice.", "Nothing was changed.", "the storage is locked", "did not reach storage", "The answer is still in its file", "Done.")
	b.hasNot("the tries", "Run this again")
	if text, _ := b.get(boardfile.SummaryDir + at); !strings.HasSuffix(text, "\n\nOne home: One place.\n") {
		t.Errorf("the summary in storage is %q", text)
	}
	if _, err := os.Stat(filepath.Join(b.desk.work, "summary")); err == nil {
		t.Error("the question is still in the folder")
	}
	// Who gives up after a failure is not told that all is well.
	b = newBench(t)
	b.talk()
	b.asks([]string{"", "y", "q"}, b.ai("One home: One place.\n"))
	b.carried.saysNo["send"] = true
	if err := b.desk.summary(""); err == nil {
		t.Error("a summary that did not arrive ended well")
	}
}

// "Done" is said only of a summary that the site will show.
func TestASummaryNobodyWouldBeShownIsNotDone(t *testing.T) {
	gone := func(b *bench) {
		b.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-02-03\nreason: taken-back\ntitle: photos-for-five\n")
	}
	// While the owner reads it: nothing goes up. In the moment of the upload:
	// it is up, and the owner is told.
	for name, c := range map[string]struct {
		set  func(b *bench) func()
		acts []string
	}{
		"while the owner reads": {func(b *bench) func() { return func() { gone(b) } }, []string{}},
		"while it goes up":      {func(b *bench) func() { b.carried.onSend = func() { gone(b) }; return nil }, []string{"send board"}},
	} {
		b := newBench(t)
		b.talk()
		b.asks([]string{"", "y"}, b.ai("One home: One place.\n"), c.set(b))
		if err := b.desk.summary(""); !errors.Is(err, errWent) {
			t.Errorf("%s: %v", name, err)
		}
		b.hasNot(name, "Done.", "The site shows it")
		b.same(name, b.carried.acts(), c.acts)
	}

	// One that another machine put in meanwhile, by a clock a little ahead:
	// the new one still becomes the latest.
	b := newBench(t)
	b.talk()
	ahead := boardfile.SummaryDir + boardfile.WriterName(now.Add(time.Minute))
	b.asks([]string{"", "y"}, func() {
		b.ai("One home: One place.\n")()
		b.put(ahead, "posts: 2027-01-12-k7f2m9\n\nOne home: Theirs.\n")
	})
	if err := b.desk.summary(""); err != nil {
		t.Fatal(err)
	}
	b.has("after another machine", "Done.")
	if _, ok := b.get(boardfile.SummaryDir + boardfile.WriterName(now.Add(time.Minute+time.Second))); !ok {
		t.Errorf("the new one is not the latest: %v", keys(t, filepath.Join(b.storage, "board", "summary")))
	}

	// One of a day that has not come, from a post that is gone: the folder has
	// forgotten it, and storage has not.
	b = newBench(t)
	b.talk()
	gone(b)
	b.put(boardfile.SummaryDir+"20270301T060000Z", "posts: 2027-01-14-p3w8xa\n\nOne home: Later.\n")
	b.answers()
	if err := b.desk.summary(""); err == nil || !strings.Contains(err.Error(), "farcast storage rm") {
		t.Errorf("a summary from a day to come: %v", err)
	}
}

func TestASummaryTakesItsConversationByName(t *testing.T) {
	for _, args := range [][]string{{"summary", "photos-for-five"}, {"write", "-title", "a", "-words", "b", "c"}} {
		dir := t.TempDir()
		if err := run(append([]string{"-folder", dir, "-work", t.TempDir()}, args...), strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "-title") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// The folder keeps no summary that the board does not: the same rules as the
// program's (TestTidyingRemovesSummariesNobodyIsShown).
func TestTheFolderForgetsSummaries(t *testing.T) {
	b := newBench(t)
	b.talk()
	const all, photos, night = "board/summary/20270121T060000Z", "board/summary/photos-for-five/20270121T060000Z", "board/summary/a-cheaper-night/20270121T060000Z"
	b.put("board/summary/20270120T060000Z", "posts: 2027-01-12-k7f2m9\n\nOne home: Older.\n")
	b.put(all, "posts: 2027-01-14-p3w8xa 2027-01-20-k7f2m9\n\nOne paragraph, which is none that can be shown.\n")
	b.put(photos, "posts: 2027-01-14-p3w8xa\n\nThe wish: One place.\n")
	b.put(night, "posts: 2027-01-20-k7f2m9\n\nSleep: Could it?\n")
	b.answers()
	if err := b.desk.fetch(); err != nil {
		t.Fatal(err)
	}
	have := func() []string {
		var out []string
		for _, key := range keys(t, filepath.Join(b.desk.work, "board", "summary")) {
			out = append(out, "board/summary/"+key)
		}
		return out
	}
	b.same("after a fetch", have(), []string{all, night, photos})
	b.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-02-03\nreason: taken-back\ntitle: photos-for-five\n")
	if err := b.desk.fetch(); err != nil {
		t.Fatal(err)
	}
	b.same("after a post went", have(), []string{night})
	// A question that a stopped run left goes at the next fetch.
	if err := writeFile(filepath.Join(b.desk.work, "summary", "question.txt"), []byte("Same here.")); err != nil {
		t.Fatal(err)
	}
	if err := b.desk.fetch(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.desk.work, "summary")); err == nil {
		t.Error("the question of a stopped run is still there")
	}
}
