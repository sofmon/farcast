package main

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

const (
	sumOfAll    = boardfile.SummaryDir + "20270121T060000Z"
	sumOfPhotos = boardfile.SummaryDir + "photos-for-five/20270121T060000Z"
)

// sums puts a summary of the board and one of a conversation into storage.
func (w *world) sums() {
	w.store.put(sumOfAll, "posts: 2027-01-12-k7f2m9 2027-01-14-p3w8xa 2027-01-20-k7f2m9\n\nOne home for photos: People want [one place <i>for</i> five phones](photos-for-five).\nA cloud that rests: Could it sleep at <b>night</b>? [Nobody](never-was) knows, and [this](https://example.com) helps nobody.\n")
	w.store.put(sumOfPhotos, "posts: 2027-01-12-k7f2m9 2027-01-14-p3w8xa\n\nThe wish: One place for the photos.\nThe <i>cost</i>: Nobody knows yet.\n")
}

// ---- summaries ----

func TestASummaryStandsAtTheTop(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.sums()

	list := body(t, w.page("/board/", http.StatusOK))
	has(t, "the list", list, "An AI wrote this on 21 January 2027", "It can be wrong", goalsHeading, goalsLead,
		`<article class="pane"><h3>One home for photos</h3><p>People want <a href="/board/photos-for-five/">one place &lt;i&gt;for&lt;/i&gt; five phones</a>.</p></article>`,
		`<h3>A cloud that rests</h3><p>Could it sleep at &lt;b&gt;night&lt;/b&gt;? Nobody knows, and [this](https://example.com) helps nobody.</p>`,
		`<a class="button" data-kind="quiet" href="#write">`)
	hasNot(t, "the list", list, noSummary, "board-summary", "never-was", `href="https`)
	if a, b := strings.Index(list, `id="summary"`), strings.Index(list, `id="conversations"`); a < 0 || a > b {
		t.Error("the summary does not stand above the conversations")
	}

	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, "<h3>The wish</h3><p>One place for the photos.</p>", "<h3>The &lt;i&gt;cost&lt;/i&gt;</h3>")
	if a, b := strings.Index(talk, `id="summary"`), strings.Index(talk, `id="posts"`); a < 0 || a > b {
		t.Error("the summary does not stand above the posts")
	}
	// One that nobody summed up says so in one sentence.
	other := body(t, w.page("/board/a-cheaper-night/", http.StatusOK))
	has(t, "a conversation without a summary", other, noSummary)
	hasNot(t, "a conversation without a summary", other, "An AI wrote", "One place", "Could it sleep at &lt;")

	// The latest counts. It is read once, and an earlier one is not read.
	w.store.put(boardfile.SummaryDir+"photos-for-five/20270122T060000Z", "posts: 2027-01-12-k7f2m9\n\nNewer: This one counts.\n")
	w.store.put(boardfile.SummaryDir+"photos-for-five/20270101T060000Z", "posts: 2027-01-12-k7f2m9\n\nOlder: This one never did.\n")
	for range 3 {
		w.clock.pass(lookEvery)
		talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
		has(t, "the conversation", talk, "This one counts.", "An AI wrote this on 22 January 2027")
		hasNot(t, "the conversation", talk, "The wish", "This one never did")
	}
	for key, want := range map[string]int{"photos-for-five/20270122T060000Z": 1, "photos-for-five/20270101T060000Z": 0} {
		if n := w.store.timesRead(boardfile.SummaryDir + key); n != want {
			t.Errorf("%s was read %d times, want %d", key, n, want)
		}
	}
}

// Whatever their number, the goals leave no hole at the end of a row, and the
// closing stands under them.
func TestTheRowsOfTheGoals(t *testing.T) {
	for n, want := range map[int]struct{ across, wide int }{1: {1, 0}, 2: {2, 0}, 3: {3, 0}, 4: {2, 0}, 5: {3, 1}, 6: {3, 0}} {
		w := newWorld(t)
		w.fill()
		text := "posts: 2027-01-12-k7f2m9\n\n"
		for i := range n {
			text += fmt.Sprintf("Goal %c: Something.\n", 'A'+i)
		}
		w.store.put(sumOfAll, text)
		_, part, _ := strings.Cut(body(t, w.page("/board/", http.StatusOK)), `id="summary"`)
		part, _, _ = strings.Cut(part, "</section>")
		has(t, "the goals", part, fmt.Sprintf(`<div class="cards" data-across="%d" data-parts="2">`, want.across))
		if got, wide := strings.Count(part, "<article"), strings.Count(part, "data-wide"); got != n || wide != want.wide || (n+wide)%want.across != 0 {
			t.Errorf("%d goals: %d panes, %d of them wide, %d in a row", n, got, wide, want.across)
		}
		if i := strings.Index(part, `<div class="pane closing">`); i < strings.LastIndex(part, "</article>") {
			t.Errorf("%d goals: no closing under them", n)
		}
	}
}

// Nothing of a post that is gone lives on in a summary: it is shown only
// while every post it was written from stands on the board.
func TestASummaryGoesWithAPostItWasWrittenFrom(t *testing.T) {
	for name, change := range map[string]func(w *world){
		"taken back, with its line": func(w *world) {
			w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-22\nreason: taken-back\ntitle: photos-for-five\n")
		},
		"removed, by a note that says no place": func(w *world) {
			w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-22\nreason: removed\n")
		},
		"a note that cannot be read": func(w *world) {
			w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-22\nreason: taken-back\n")
			w.store.failRead(boardfile.GoneDir+"2027-01-14-p3w8xa", farcast.ErrIntegrity)
		},
		"a post that cannot be read right now": func(w *world) {
			// The program keeps a text it has read, so it starts anew here.
			w.store.failRead(boardfile.ShownDir+"photos-for-five/2027-01-14-p3w8xa", farcast.ErrIntegrity)
			w.site.board.posts = map[string]*boardfile.Post{}
		},
		"not there at all": func(w *world) { w.store.remove(boardfile.ShownDir + "photos-for-five/2027-01-14-p3w8xa") },
	} {
		w := newWorld(t)
		w.fill()
		w.sums()
		has(t, name+", before", w.page("/board/", http.StatusOK), "One home for photos")
		change(w)
		w.clock.pass(lookEvery)
		for _, at := range []string{"/board/", "/board/photos-for-five/"} {
			page := body(t, w.page(at, http.StatusOK))
			has(t, name+", "+at, page, noSummary)
			hasNot(t, name+", "+at, page, "An AI wrote", "One home for", "The wish", "Could it sleep at &lt;")
		}
	}

	// A post of another conversation takes the one of the whole board along,
	// and not the one of a conversation it is not in.
	w := newWorld(t)
	w.fill()
	w.sums()
	w.store.put(boardfile.GoneDir+"2027-01-20-k7f2m9", "day: 2027-01-22\nreason: taken-back\ntitle: a-cheaper-night\n")
	has(t, "the list", w.page("/board/", http.StatusOK), noSummary)
	has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "The wish")

	// In memory it goes at once, also while storage does not answer.
	w = newWorld(t)
	w.fill()
	w.sums()
	has(t, "before", w.page("/board/photos-for-five/", http.StatusOK), "The wish")
	w.site.board.hide("2027-01-14-p3w8xa", boardfile.GoneTakenBack)
	has(t, "the list, at once", w.page("/board/", http.StatusOK), noSummary)
	talk := w.page("/board/photos-for-five/", http.StatusOK)
	has(t, "the conversation, at once", talk, noSummary, takenBackSentence)
	hasNot(t, "the conversation, at once", talk, "The wish")
}

// What cannot be read as a summary is none, and hides nothing else.
func TestAStrangeSummaryIsNotShown(t *testing.T) {
	for name, text := range map[string]string{
		"empty": "", "no posts": "Wish: One place.\n", "a post of another conversation": "posts: 2027-01-20-k7f2m9\n\nWish: One place.\n",
		"a post nobody knows": "posts: 2027-01-19-zzzzzz\n\nWish: One place.\n", "too long": "posts: 2027-01-12-k7f2m9\n\nWish: " + strings.Repeat("One place ", 40) + "\n",
	} {
		w := newWorld(t)
		w.fill()
		w.store.put(sumOfPhotos, text)
		w.store.put(boardfile.SummaryDir+"never-was/20270121T060000Z", "posts: 2027-01-12-k7f2m9\n\nWish: One place.\n")
		talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
		has(t, name, talk, noSummary, "We are five")
		hasNot(t, name, talk, "One place", unreadableSentence)
		w.page("/board/never-was/", http.StatusNotFound)
	}
	// One that cannot be read right now is asked for again at the next look.
	w := newWorld(t)
	w.fill()
	w.sums()
	w.store.failRead(sumOfPhotos, farcast.ErrIntegrity)
	has(t, "not readable", w.page("/board/photos-for-five/", http.StatusOK), noSummary)
	w.store.failRead(sumOfPhotos, nil)
	w.clock.pass(lookEvery)
	has(t, "readable again", w.page("/board/photos-for-five/", http.StatusOK), "The wish")
}

// A summary that is there and cannot be read is said to be that in the log,
// and is no strange name. The page says of it only that there is none.
func TestTheLogNamesASummaryItCannotRead(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.sums()
	w.store.failRead(sumOfPhotos, farcast.ErrIntegrity)
	v := w.site.board.lookNow(t.Context())
	if v.now != open || v.reading.badSums != 1 || v.reading.unreadable != 0 {
		t.Errorf("%d summaries and %d posts cannot be read, want 1 and none", v.reading.badSums, v.reading.unreadable)
	}
}

// A post taken back while storage does not answer leaves the list as the
// next reading will have it: its day, and with it the order.
func TestHidingAPostMovesItsConversation(t *testing.T) {
	w := newWorld(t)
	w.store.show("xx", "2027-01-13-k7f2m9", "Ana", "One.")
	w.store.show("xx", "2027-01-20-p3w8xa", "Bo", "Two.")
	w.store.show("aa", "2027-01-13-k7f2m9", "Ana", "Three.")
	first := func() string {
		page := body(t, w.page("/board/", http.StatusOK))
		if a, x := strings.Index(page, "/board/aa/"), strings.Index(page, "/board/xx/"); a < x {
			return "aa"
		}
		return "xx"
	}
	if first() != "xx" {
		t.Fatal("the livelier conversation does not come first")
	}
	w.site.board.hide("2027-01-20-p3w8xa", boardfile.GoneTakenBack)
	if first() != "aa" {
		t.Error("a conversation keeps the place that a hidden post gave it")
	}
	hasNot(t, "the list", w.page("/board/", http.StatusOK), "20 January 2027")

	// One whose last post is hidden has the day of its first line, as in a
	// reading that finds the note.
	w = newWorld(t)
	w.store.put(boardfile.GoneDir+"2027-01-10-k7f2m9", "day: 2027-01-22\nreason: taken-back\ntitle: zz\n")
	w.store.show("zz", "2027-01-20-p3w8xa", "Bo", "Two.")
	w.page("/board/", http.StatusOK)
	w.site.board.hide("2027-01-20-p3w8xa", boardfile.GoneTakenBack)
	has(t, "the list", w.page("/board/", http.StatusOK), "Last post on 10 January 2027")
}

// If the replaced one cannot be deleted, the one that replaced it stays too,
// or the older would count again. And the note that hides both stays.
func TestTidyingBringsNoOlderSummaryBack(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.sums()
	const older, note = boardfile.SummaryDir + "20270120T060000Z", boardfile.GoneDir + "2027-01-14-p3w8xa"
	w.store.put(older, "posts: 2027-01-12-k7f2m9\n\nOlder: Older and wrong.\n")
	w.store.put(note, "day: 2026-11-01\nreason: removed\n")
	w.store.failDelete(older, farcast.ErrStorageUnavailable)
	w.tidyNow()
	w.there("the later one", sumOfAll, true)
	w.there("the note", note, true)
	hasNot(t, "the list", w.page("/board/", http.StatusOK), "Older and wrong", "One home for")
	w.store.failDelete(older, nil)
	w.tidyNow()
	for _, key := range []string{older, sumOfAll, sumOfPhotos} {
		w.there("tidied", key, false)
	}

	// A post that somebody deleted by hand, with no note, takes them along.
	w = newWorld(t)
	w.fill()
	w.sums()
	w.store.remove(boardfile.ShownDir + "photos-for-five/2027-01-14-p3w8xa")
	w.tidyNow()
	w.there("from a post that is nowhere", sumOfAll, false)
}

func TestTidyingRemovesSummariesNobodyIsShown(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.sums()
	const older = boardfile.SummaryDir + "photos-for-five/20270120T060000Z"
	w.store.put(older, "posts: 2027-01-12-k7f2m9\n\nOlder: A later one took its place.\n")
	if n := w.tidyNow(); n != 1 {
		t.Errorf("tidying touched %d objects, want the one that was replaced", n)
	}
	w.there("replaced", older, false)
	w.there("the latest", sumOfPhotos, true)
	w.there("the one of the board", sumOfAll, true)

	// A note that cannot be read right now hides a summary and deletes none.
	const note = boardfile.GoneDir + "2027-01-14-p3w8xa"
	w.store.put(note, "day: 2027-01-22\nreason: taken-back\ntitle: photos-for-five\n")
	w.store.failRead(note, farcast.ErrIntegrity)
	w.tidyNow()
	w.there("hidden by a note nobody can read", sumOfPhotos, true)
	w.store.failRead(note, nil)
	w.tidyNow()
	w.there("written from a post that is gone", sumOfPhotos, false)
	w.there("written from a post that is gone", sumOfAll, false)
}

// A writer who takes a post back takes the summaries written from it along,
// out of storage too and at once.
func TestTakingAPostBackDeletesTheSummariesFromIt(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.known("Ana")
	id := ""
	for _, key := range w.store.under(boardfile.ShownDir) {
		if strings.HasSuffix(key, "-"+who.mark) {
			id = key[strings.LastIndex(key, "/")+1:]
		}
	}
	if id == "" {
		t.Fatalf("no post of %s stands on the board", who.mark)
	}
	w.store.put(sumOfAll, "posts: "+id+"\n\nOne home: One place.\n")
	w.store.put(sumOfPhotos, "posts: 2027-01-12-k7f2m9\n\nThe wish: One place.\n")
	w.takeBackOf(who, id[:len(boardfile.DayLayout)])
	w.there("written from it", sumOfAll, false)
	w.there("written from others", sumOfPhotos, true)
}

// ---- pages ----

// many fills the board with so many conversations, one post each, the
// liveliest with the highest number.
func (w *world) many(n int) {
	for i := range n {
		id := fmt.Sprintf("2027-01-%02d-mark%02d", 1+i/3, i)
		w.store.show(fmt.Sprintf("topic-%02d", i), id, "Ana", "Words.")
	}
}

func TestTheListHasPages(t *testing.T) {
	w := newWorld(t)
	w.many(2*conversationsOnPage + 1)
	card := regexp.MustCompile(`<article class="pane door"><h3><a href="/board/([a-z0-9-]+)/">`)

	var all []string
	for n := 1; n <= 3; n++ {
		at := listAt(n)
		page := w.page(at, http.StatusOK)
		inner := body(t, page)
		for _, m := range card.FindAllStringSubmatch(inner, -1) {
			all = append(all, m[1])
		}
		has(t, at, inner, fmt.Sprintf("Page %d of 3", n), fmt.Sprintf(`<span aria-current="page">%d</span>`, n), `id="summary"`, `id="write"`)
		title := "<title>Conversations · FarCast</title>"
		if n > 1 {
			title = fmt.Sprintf("<title>Conversations, page %d · FarCast</title>", n)
		}
		has(t, at, page, title, `<link rel="canonical" href="https://farcast.one`+at+`">`)
	}
	if len(all) != 2*conversationsOnPage+1 {
		t.Errorf("the three pages show %d conversations", len(all))
	}
	if sorted := slices.Clone(all); len(slices.Compact(sorted)) != len(all) || all[len(all)-1] > "topic-02" {
		t.Errorf("the pages do not follow each other: %v", all)
	}
	has(t, "the first page", w.page("/board/", http.StatusOK), `<span aria-hidden="true">Previous</span>`, `<a href="/board/?page=2#conversations">Next</a>`)
	has(t, "the second", w.page("/board/?page=2", http.StatusOK), `<a href="/board/#conversations">Previous</a>`, `<a href="/board/?page=3#conversations">Next</a>`)
	has(t, "the last", w.page("/board/?page=3", http.StatusOK), `<a href="/board/?page=2#conversations">Previous</a>`, `<span aria-hidden="true">Next</span>`)

	// The first page by its number is the first page.
	if w.page("/board/?page=1", http.StatusOK) != w.page("/board/", http.StatusOK) {
		t.Error("?page=1 is not the first page")
	}
	for _, asked := range []string{"0", "4", "-1", "01", "+1", "x", "", "1&page=2", "99999999999999999999", "%3Cscript%3E"} {
		a := w.get("/board/?page=" + asked)
		if a.status != http.StatusNotFound || !strings.Contains(a.body, noNumberSentence) || strings.Contains(a.body, "canonical") {
			t.Errorf("?page=%s: status %d", asked, a.status)
		}
	}
	// While storage does not answer, a page that may have come since is not
	// said to be none.
	w.store.fail(farcast.ErrStorageUnavailable)
	w.clock.pass(lookEvery)
	has(t, "the second, out of reach", w.page("/board/?page=2", http.StatusOK), "Page 2 of 3", staleAwayHeading)
	hasNot(t, "a page after the last, out of reach", w.page("/board/?page=4", http.StatusServiceUnavailable), noNumberSentence)
	w.page("/board/?page=x", http.StatusNotFound)
}

// Every link of the pager leads to the list or the posts. So there it is said
// that they are old, and which page they are.
func TestAReaderLandsWhereItIsSaid(t *testing.T) {
	w := newWorld(t)
	w.many(conversationsOnPage + 1)
	for i := range postsOnPage + 1 {
		w.store.show("a-long-one", fmt.Sprintf("2027-01-%02d-k7f2m9", i+1), "Ana", "Words.")
	}
	w.page("/board/", http.StatusOK)
	w.store.fail(farcast.ErrStorageSealed)
	w.clock.pass(lookEvery)
	for at, want := range map[string][2]string{"/board/?page=2": {"conversations", "Conversations, page 2"}, "/board/a-long-one/?page=2": {"posts", "Posts, page 2"}} {
		above, section, _ := strings.Cut(body(t, w.page(at, http.StatusOK)), `id="`+want[0]+`">`)
		has(t, at, section, want[1], staleLockedHeading)
		hasNot(t, at+", above", above, staleLockedHeading)
	}
}

func TestAConversationHasPages(t *testing.T) {
	w := newWorld(t)
	for i := range postsOnPage + 1 {
		w.store.show("a-long-one", fmt.Sprintf("2027-01-%02d-k7f2m9", i+1), "Ana", fmt.Sprintf("Post number %02d.", i+1))
	}
	first, second := w.page("/board/a-long-one/", http.StatusOK), w.page("/board/a-long-one/?page=2", http.StatusOK)
	last := fmt.Sprintf("Post number %02d.", postsOnPage+1)
	has(t, "the first page", first, "Post number 01.", "Page 1 of 2", `<a href="/board/a-long-one/?page=2#posts">Next</a>`)
	hasNot(t, "the first page", first, last)
	has(t, "the second page", second, last, "Page 2 of 2", `<a href="/board/a-long-one/#posts">Previous</a>`, "<title>A long one, page 2 · FarCast</title>")
	hasNot(t, "the second page", second, "Post number 01.")
	// A form on every page adds to the conversation, and not to its page.
	has(t, "the second page", second, `<input type="hidden" name="to" value="a-long-one">`)
	w.page("/board/a-long-one/?page=3", http.StatusNotFound)
	w.page("/board/never-was/?page=2", http.StatusNotFound)
}

// The pager is the last pane under a list and under a conversation, with one
// page too. So a post never ends the section. A board with nothing to show
// has none.
func TestThePagerEndsTheSection(t *testing.T) {
	w := newWorld(t)
	w.fill()
	for at, id := range map[string]string{"/board/": "conversations", "/board/photos-for-five/": "posts"} {
		_, section, _ := strings.Cut(body(t, w.page(at, http.StatusOK)), `<section class="section" id="`+id+`">`)
		section, _, _ = strings.Cut(section, "</section>")
		at2 := ownPager.FindStringIndex(section)
		if at2 == nil || strings.TrimSpace(section[at2[1]:]) != "" {
			t.Errorf("%s: the section of %s does not end with the pager", at, id)
		}
		has(t, at, section, "Page 1 of 1", `<span aria-hidden="true">Previous</span>`, `<span aria-current="page">1</span>`, `<span aria-hidden="true">Next</span>`)
	}
	empty := newWorld(t)
	list := body(t, empty.page("/board/", http.StatusOK))
	has(t, "an empty board", list, nobodyHeading, noSummary)
	hasNot(t, "an empty board", list, "board-pager")
	empty = newWorld(t)
	empty.store.fail(farcast.ErrStorageSealed)
	list = body(t, empty.page("/board/", http.StatusServiceUnavailable))
	hasNot(t, "a locked board", list, "board-pager", noSummary, `id="summary"`)
}

func TestTheNumbersOfAPager(t *testing.T) {
	at := func(n int) string { return fmt.Sprintf("/%d", n) }
	for _, c := range []struct {
		n, of int
		want  string
	}{
		{1, 1, "[1]"}, {1, 2, "[1] 2"}, {2, 3, "1 [2] 3"}, {1, 4, "[1] 2 3 4"}, {1, 5, "[1] 2 … 5"}, {3, 5, "1 2 [3] 4 5"},
		{4, 7, "1 2 3 [4] 5 6 7"}, {5, 9, "1 … 4 [5] 6 … 9"}, {30, 30, "1 … 29 [30]"}, {2, 30, "1 [2] 3 … 30"},
	} {
		var got []string
		for _, x := range pagerOf(c.n, c.of, at, "posts").Numbers {
			switch {
			case x.Here:
				got = append(got, fmt.Sprintf("[%d]", x.N))
			case x.To == "":
				got = append(got, "…")
			default:
				if x.To != at(x.N)+"#posts" {
					t.Errorf("page %d leads to %s", x.N, x.To)
				}
				got = append(got, fmt.Sprint(x.N))
			}
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("page %d of %d: %s, want %s", c.n, c.of, s, c.want)
		}
	}
}

// One whose text cannot be shown has what it says of a post too, so it goes
// with that post like any other.
func TestTidyingRemovesASummaryItCannotRead(t *testing.T) {
	for name, text := range map[string]string{
		"a paragraph": "Two want the same.\n",
		"seven goals": strings.Repeat("One: Two.\n", boardfile.MaxGoals+1),
		"a long goal": "One: " + strings.Repeat("a", boardfile.MaxGoal+1) + "\n",
	} {
		w := newWorld(t)
		w.fill()
		w.store.put(sumOfAll, "posts: 2027-01-12-k7f2m9 2027-01-14-p3w8xa\n\n"+text)
		has(t, name, w.page("/board/", http.StatusOK), noSummary)
		w.tidyNow()
		w.there(name+", while its posts stand", sumOfAll, true)
		w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-22\nreason: taken-back\ntitle: photos-for-five\n")
		w.clock.pass(lookEvery)
		w.tidyNow()
		w.there(name+", after a post in it went", sumOfAll, false)
	}
}
