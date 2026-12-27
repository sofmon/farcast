package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A board with three conversations, as most tests begin.
func (w *world) fill() {
	w.store.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five, with photos on five phones.\n\nWhat does it cost when we all upload at once?")
	w.store.show("photos-for-five", "2027-01-13-farcast-1", "FarCast", "It is counted as it happens.")
	w.store.show("photos-for-five", "2027-01-14-p3w8xa", "Bo", "Same here, with four.")
	w.store.show("a-cheaper-night", "2027-01-20-k7f2m9", "Ana K.", "Could a FarCast sleep at night?")
	w.store.show("keys-on-a-second-mac", "2027-01-08-m4t7re", "Ilse", "Which Mac holds the keys?")
}

// ---- the table of the design's section 5, row by row ----

// All well: everything.
func TestAllWellShowsEverything(t *testing.T) {
	w := newWorld(t)
	w.fill()

	list := body(t, w.page("/board/", http.StatusOK))
	has(t, "the list", list, "A cheaper night", "Photos for five", "Keys on a second mac",
		`href="/board/photos-for-five/"`, "Last post on 20 January 2027")
	hasNot(t, "the list", list, empty...)
	// The liveliest conversation comes first: three people wrote in one of
	// them the week before, and one person each in the others.
	if a, b, c := strings.Index(list, "Photos for five"), strings.Index(list, "A cheaper night"), strings.Index(list, "Keys on a second mac"); a > b || b > c {
		t.Errorf("the liveliest conversation does not come first: %d %d %d", a, b, c)
	}

	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, "Photos for five", "Ana", "k7f2m9 · 12 January 2027",
		"<p>We are five, with photos on five phones.</p><p>What does it cost when we all upload at once?</p>",
		"FarCast", "13 January 2027", "Bo", "Same here, with four.")
	// The oldest post comes first.
	if a, b, c := strings.Index(talk, "We are five"), strings.Index(talk, "It is counted"), strings.Index(talk, "Same here"); a > b || b > c {
		t.Errorf("the posts are not in the order they were written: %d %d %d", a, b, c)
	}
	// A post stands in its own conversation only.
	hasNot(t, "the conversation", talk, "sleep at night", "Which Mac")
}

// Storage is locked, and the program kept running: everything it still has in
// memory, with "as of 14:05".
func TestLockedWhileRunningShowsWhatItHasAsOf(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.page("/board/", http.StatusOK)

	w.store.fail(farcast.ErrStorageSealed)
	w.clock.pass(lookEvery + time.Minute)
	for _, at := range []string{"/board/", "/board/photos-for-five/"} {
		page := body(t, w.page(at, http.StatusOK))
		has(t, at, page, staleLockedHeading, "as of 14:05 UTC", "Nothing is lost", "Photos for five")
		hasNot(t, at, page, empty...)
		hasNot(t, at, page, lockedSentence, awaySentence)
	}
	has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "We are five, with photos on five phones.")
	// A conversation the program does not have may have begun since. It
	// cannot know, so it does not say that there is none.
	unknown := body(t, w.page("/board/begun-since/", http.StatusServiceUnavailable))
	has(t, "a conversation it does not have", unknown, lockedSentence)
	hasNot(t, "a conversation it does not have", unknown, noConversationSentence, "Photos for five")
	hasNot(t, "a conversation it does not have", unknown, empty...)

	// On another day the time alone would mislead, so the day is named.
	w.clock.pass(24 * time.Hour)
	has(t, "the list a day later", w.page("/board/", http.StatusOK), "as of 14:05 UTC on 1 February 2027")

	// Unlocked again: the notice goes, at the next look.
	w.store.fail(nil)
	w.store.show("a-cheaper-night", "2027-02-02-m4t7re", "Ilse", "Ours does.")
	w.clock.pass(lookAfterFailure)
	page := w.page("/board/a-cheaper-night/", http.StatusOK)
	has(t, "the conversation after the unlock", page, "Ours does.")
	hasNot(t, "the conversation after the unlock", page, staleLockedHeading, "as of")
}

// Storage is locked, and the program was started again: the conversations are
// locked away, they are not lost, and they come back.
func TestLockedAfterARestartSaysLockedAway(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.store.fail(farcast.ErrStorageSealed)

	// The address of a conversation gets the same answer, and not "no such
	// conversation": the program cannot know that while it cannot read.
	for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/never-was/"} {
		a := w.get(at)
		if a.status != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503", at, a.status)
		}
		page := body(t, a.body)
		has(t, at, page, lockedHeading, "The conversations are locked away. They are not lost. They come back when the storage is unlocked.")
		hasNot(t, at, page, empty...)
		hasNot(t, at, page, noConversationSentence, "Photos for five", "We are five")
		if a.header.Get("Cache-Control") != "no-store" || a.header.Get("Retry-After") == "" {
			t.Errorf("%s: a browser may keep the page that says locked: %v", at, a.header)
		}
	}

	// And they do come back.
	w.store.fail(nil)
	w.clock.pass(lookAfterFailure)
	has(t, "the list after the unlock", w.page("/board/", http.StatusOK), "Photos for five")
}

// The 90-day certificate has ended, or storage cannot be reached: the same,
// without the promise that it is only locked.
func TestOutOfReachPromisesNothing(t *testing.T) {
	for name, failure := range map[string]error{
		"unavailable":     farcast.ErrStorageUnavailable,
		"wrapped":         fmt.Errorf("%w: the keyholder could not be reached", farcast.ErrStorageUnavailable),
		"not implemented": farcast.ErrNotImplemented,
		"not permitted":   farcast.ErrPermission,
		"unknown":         errors.New("something nobody foresaw"),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.fill()
			w.store.fail(failure)
			for _, at := range []string{"/board/", "/board/photos-for-five/"} {
				page := body(t, w.page(at, http.StatusServiceUnavailable))
				has(t, at, page, awayHeading, awaySentence)
				hasNot(t, at, page, empty...)
				hasNot(t, at, page, "not lost", "come back", "locked", "Photos for five")
			}
		})
	}

	// While running, it keeps what it has, and says since when.
	w := newWorld(t)
	w.fill()
	w.page("/board/", http.StatusOK)
	w.store.fail(farcast.ErrStorageUnavailable)
	w.clock.pass(lookEvery)
	page := body(t, w.page("/board/", http.StatusOK))
	has(t, "the list", page, staleAwayHeading, "as of 14:05 UTC", "Photos for five")
	hasNot(t, "the list", page, "Nothing is lost", "locked")
	hasNot(t, "the list", page, empty...)
}

// The rest of the site works in every row.
func TestThePagesWorkWhateverStorageDoes(t *testing.T) {
	for _, failure := range []error{nil, farcast.ErrStorageSealed, farcast.ErrStorageUnavailable} {
		w := newWorld(t)
		w.store.fail(failure)
		w.get("/board/")
		has(t, "the first page", w.page("/", http.StatusOK), "A small site")
		has(t, "another page", w.page("/ideas/", http.StatusOK), "Bring an idea")
	}
}

// ---- a locked storage never reads as an empty board ----

// "Nobody has written yet" is said when storage has answered and there is
// nothing in it, and only then.
func TestNobodyHasWrittenOnlyWhenStorageSaysSo(t *testing.T) {
	w := newWorld(t)
	page := body(t, w.page("/board/", http.StatusOK))
	has(t, "an empty board", page, "Nobody has written yet")
	hasNot(t, "an empty board", page, lockedSentence, awaySentence, loadingSentence)

	// Things that are not shown posts do not make it less empty.
	w.store.put("board/waiting/new/2027-01-12-k7f2m9", postText("x", "2027-01-12-k7f2m9", "Ana", "Waiting."))
	w.store.put("board/gone/2027-01-12-zz91qq", "day: 2027-01-13\nreason: refused\n")
	w.clock.pass(lookEvery)
	has(t, "a board with nothing shown", w.page("/board/", http.StatusOK), "Nobody has written yet")
}

func TestNoFailureReadsAsAnEmptyBoard(t *testing.T) {
	failures := map[string]error{
		"sealed":          farcast.ErrStorageSealed,
		"unavailable":     farcast.ErrStorageUnavailable,
		"not implemented": farcast.ErrNotImplemented,
		"not permitted":   farcast.ErrPermission,
		"integrity":       farcast.ErrIntegrity,
		"malformed key":   farcast.ErrInvalidKey,
		"cancelled":       context.Canceled,
		"too slow":        context.DeadlineExceeded,
		"unknown":         errors.New("something nobody foresaw"),
	}
	// Where storage can fail while the board is read: at the listing, or at
	// one of the objects.
	places := map[string]func(*pretended, error){
		"listing the board": func(p *pretended, err error) { p.failList(boardfile.BoardDir, err) },
		"reading a post": func(p *pretended, err error) {
			p.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
			p.failRead(boardfile.ShownDir+"photos-for-five/2027-01-12-k7f2m9", err)
		},
		"reading a note": func(p *pretended, err error) {
			p.put(boardfile.GoneDir+"2027-01-09-zz91qq", "day: 2027-01-10\nreason: taken-back\ntitle: photos-for-five\n")
			p.failRead(boardfile.GoneDir+"2027-01-09-zz91qq", err)
		},
		"everything": func(p *pretended, err error) { p.fail(err) },
	}
	for place, breakIt := range places {
		for name, failure := range failures {
			t.Run(place+"/"+name, func(t *testing.T) {
				// After a restart, with a board in storage and with next to
				// none: the program cannot tell these apart, and must not
				// guess.
				for _, filled := range []bool{true, false} {
					w := newWorld(t)
					if filled {
						w.fill()
					}
					breakIt(w.store, failure)
					for _, at := range []string{"/board/", "/board/photos-for-five/"} {
						hasNot(t, at, w.get(at).body, empty...)
					}
				}
				// While running, after a first reading that found the board
				// empty. That was true then, and nobody knows whether it is
				// now: "nobody had written at 14:05" would be read as
				// "nobody has written".
				w := newWorld(t)
				has(t, "the board before", w.page("/board/", http.StatusOK), nobodyHeading)
				w.fill()
				breakIt(w.store, failure)
				w.clock.pass(lookEvery)
				hasNot(t, "the board after", w.get("/board/").body, empty...)
			})
		}
	}
}

// A post that is there and cannot be read is not an absent post. The SDK says
// of ErrIntegrity: never treat it as absence.
func TestAPostThatCannotBeReadIsNotAnEmptyBoard(t *testing.T) {
	for name, failure := range map[string]error{"integrity": farcast.ErrIntegrity, "too large": farcast.ErrTooLarge} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.store.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
			w.store.failRead(boardfile.ShownDir+"photos-for-five/2027-01-12-k7f2m9", failure)
			page := body(t, w.page("/board/", http.StatusOK))
			has(t, "the list", page, unreadableSentence)
			hasNot(t, "the list", page, empty...)

			// Beside posts that can be read, the others are shown, and the
			// page says that something is missing.
			w.store.show("photos-for-five", "2027-01-14-p3w8xa", "Bo", "Same here.")
			w.clock.pass(lookEvery)
			talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
			has(t, "the conversation", talk, "Same here.", unreadableSentence)
			hasNot(t, "the conversation", talk, "We are five.")

			// It is tried again at every look, and shown once it can be read.
			w.store.failRead(boardfile.ShownDir+"photos-for-five/2027-01-12-k7f2m9", nil)
			w.clock.pass(lookEvery)
			talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
			has(t, "the conversation", talk, "We are five.")
			hasNot(t, "the conversation", talk, unreadableSentence)
		})
	}
}

// While the first reading is still under way the board says so, and not that
// it is empty.
func TestTheFirstReadingUnderWayIsNotAnEmptyBoard(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.site.board.wait = 20 * time.Millisecond
	hold := make(chan struct{})
	w.store.mu.Lock()
	w.store.hold = hold
	w.store.mu.Unlock()

	for _, at := range []string{"/board/", "/board/photos-for-five/"} {
		page := body(t, w.page(at, http.StatusServiceUnavailable))
		has(t, at, page, loadingSentence)
		hasNot(t, at, page, empty...)
		hasNot(t, at, page, noConversationSentence)
	}

	close(hold)
	w.site.board.wait = time.Minute
	has(t, "the list, once read", w.page("/board/", http.StatusOK), "Photos for five")
}

// ---- reading once, and looking at most every five minutes ----

func TestItLooksAtMostEveryFiveMinutesAndReadsAPostOnce(t *testing.T) {
	w := newWorld(t)
	w.fill()
	for range 20 {
		w.page("/board/", http.StatusOK)
		w.page("/board/photos-for-five/", http.StatusOK)
		w.clock.pass(10 * time.Second)
	}
	if n := w.store.timesListed(); n != 1 {
		t.Errorf("storage was listed %d times in under five minutes, want once", n)
	}

	// A new post is seen at the next look, and nothing is read twice.
	w.store.show("photos-for-five", "2027-01-15-m4t7re", "Ilse", "And with six?")
	hasNot(t, "the conversation before the next look", w.page("/board/photos-for-five/", http.StatusOK), "And with six?")
	w.clock.pass(lookEvery)
	has(t, "the conversation at the next look", w.page("/board/photos-for-five/", http.StatusOK), "And with six?")
	for range 3 {
		w.clock.pass(lookEvery)
		w.page("/board/", http.StatusOK)
	}
	for _, key := range []string{"photos-for-five/2027-01-12-k7f2m9", "photos-for-five/2027-01-15-m4t7re", "a-cheaper-night/2027-01-20-k7f2m9"} {
		if n := w.store.timesRead(boardfile.ShownDir + key); n != 1 {
			t.Errorf("%s was read %d times, want once: a post is written once and never changed", key, n)
		}
	}

	// No visit, no look: a board nobody reads costs nothing.
	before := w.store.timesListed()
	w.clock.pass(24 * time.Hour)
	if n := w.store.timesListed(); n != before {
		t.Errorf("storage was listed with nobody visiting")
	}
	// The pages beside the board never look at storage.
	w.page("/", http.StatusOK)
	w.page("/ideas/", http.StatusOK)
	if n := w.store.timesListed(); n != before {
		t.Errorf("a page that is not the board looked at storage")
	}
}

// What is not under shown or gone is none of this step's business, and is
// never fetched: what waits to be read, who wrote, who agreed.
func TestWhatWaitsIsNeverReadOrShown(t *testing.T) {
	w := newWorld(t)
	w.fill()
	others := []string{
		"board/waiting/known/2027-01-21-k7f2m9",
		"board/waiting/new/2027-01-21-q8n4tc",
		"board/writer/k7f2m9/2027-01-12T14:05:33Z",
		"board/quiet/p3w8xa/2027-03-01",
		"board/sorted/2027-01-21-k7f2m9",
		"board/closed-to-new",
		"agreed/2027-01-12-k7f2m9",
	}
	for _, key := range others {
		w.store.put(key, postText("photos-for-five", "2027-01-21-k7f2m9", "Ana", "NOT YET READ BY ANYBODY"))
	}
	// The owner stopped between the two writes that let a post through: it
	// lies under shown and still under waiting. It is shown once.
	w.store.put("board/waiting/known/2027-01-14-p3w8xa", postText("photos-for-five", "2027-01-14-p3w8xa", "Bo", "Same here, with four."))

	for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/a-cheaper-night/"} {
		hasNot(t, at, w.page(at, http.StatusOK), "NOT YET READ BY ANYBODY")
	}
	if n := strings.Count(w.page("/board/photos-for-five/", http.StatusOK), "Same here, with four."); n != 1 {
		t.Errorf("a post that lies under shown and under waiting is shown %d times", n)
	}
	for _, key := range append(others, "board/waiting/known/2027-01-14-p3w8xa") {
		if n := w.store.timesRead(key); n != 0 {
			t.Errorf("%s was read %d times, and is not the board's to read in this step", key, n)
		}
	}
}

// ---- gone beats shown ----

// A writer takes a post back while the owner lets it through: both objects
// exist, and the post stays hidden.
func TestGoneBeatsShown(t *testing.T) {
	w := newWorld(t)
	w.fill()
	// Others could read the post, and the note says where it stood: one
	// line stays in its place.
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-15\nreason: taken-back\ntitle: photos-for-five\n")

	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, "Taken back by the writer.", "14 January 2027", "We are five")
	hasNot(t, "the conversation", talk, "Same here, with four.", "Bo", "p3w8xa")
	if n := w.store.timesRead(boardfile.ShownDir + "photos-for-five/2027-01-14-p3w8xa"); n != 0 {
		t.Errorf("the text of a post that is gone was fetched %d times", n)
	}

	// A note that names no conversation hides its post and leaves no line:
	// that is the note of a post nobody was shown. Its writer took it back
	// while it waited, and the owner, who was still reading, put it on the
	// board after that. Nothing of it becomes public, also not the title it
	// was given, which may be made of its first words.
	w = newWorld(t)
	w.fill()
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-15\nreason: taken-back\n")
	w.store.show("my-secret-first-words", "2027-01-16-q8n4tc", "Quin", "My secret first words, and more.")
	w.store.put(boardfile.GoneDir+"2027-01-16-q8n4tc", "day: 2027-01-16\nreason: taken-back\n")
	talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
	hasNot(t, "the conversation", talk, "Same here, with four.", "Bo", "p3w8xa", takenBackSentence, removedSentence, "14 January 2027")
	list := w.page("/board/", http.StatusOK)
	hasNot(t, "the list", list, "My secret first words", "my-secret-first-words", "Quin")
	has(t, "the address of a conversation nobody was shown", w.page("/board/my-secret-first-words/", http.StatusNotFound), noConversationSentence)
	for _, key := range []string{"photos-for-five/2027-01-14-p3w8xa", "my-secret-first-words/2027-01-16-q8n4tc"} {
		if n := w.store.timesRead(boardfile.ShownDir + key); n != 0 {
			t.Errorf("the text of %s, which is gone, was fetched %d times", key, n)
		}
	}

	// A note that cannot be read hides its post all the same. Nobody knows
	// whether a line belongs there, and the page says that something may be
	// missing.
	w = newWorld(t)
	w.fill()
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-15\nreason: taken-back\ntitle: photos-for-five\n")
	w.store.failRead(boardfile.GoneDir+"2027-01-14-p3w8xa", farcast.ErrIntegrity)
	talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
	hasNot(t, "a note that cannot be read", talk, "Same here, with four.", "Bo", takenBackSentence)
	has(t, "a note that cannot be read", talk, unreadableSentence)
	// So does one that is listed and gone when it is fetched, and one that
	// says nothing at all, or nothing this program knows.
	for name, note := range map[string]string{"gone itself": "", "empty": "", "no text": "\x00\xff", "another reason": "reason: something-new\n", "too large": strings.Repeat("x", boardfile.MaxObject+1)} {
		w := newWorld(t)
		w.fill()
		w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", note)
		if name == "gone itself" {
			w.store.failRead(boardfile.GoneDir+"2027-01-14-p3w8xa", farcast.ErrObjectNotFound)
		}
		talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
		hasNot(t, name, talk, "Same here, with four.", "Bo")
	}
	// A note with a reason this program does not know, and a place, leaves
	// the line of a post that was removed.
	w = newWorld(t)
	w.fill()
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "reason: something-new\ntitle: photos-for-five\n")
	has(t, "a note with another reason", w.page("/board/photos-for-five/", http.StatusOK), removedSentence)
}

// Removing a post leaves none of its text: not on the page, and not in the
// program's memory.
func TestAPostThatGoesLeavesNoText(t *testing.T) {
	w := newWorld(t)
	w.fill()
	has(t, "the conversation before", w.page("/board/photos-for-five/", http.StatusOK), "Same here, with four.")
	inMemory := func() bool {
		w.site.board.mu.Lock()
		defer w.site.board.mu.Unlock()
		for _, c := range w.site.board.reading.conversations {
			for _, e := range c.entries {
				if e.post != nil && e.post.Name == "Bo" {
					return true
				}
			}
		}
		return w.site.board.posts[own+boardfile.ShownDir+"photos-for-five/2027-01-14-p3w8xa"] != nil
	}
	if !inMemory() {
		t.Fatal("the test does not find a post where the board keeps it")
	}

	// The writer takes it back: the note first, as the design orders it.
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-15\nreason: taken-back\ntitle: photos-for-five\n")
	w.clock.pass(lookEvery)
	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	hasNot(t, "the conversation after", talk, "Same here, with four.", "Bo", "p3w8xa")
	has(t, "the conversation after", talk, "Taken back by the writer.")
	if inMemory() {
		t.Error("the text of a post that was taken back is still in memory")
	}

	// Then the text is deleted. The line stays where the post stood, because
	// the note names the conversation.
	w.store.remove(boardfile.ShownDir + "photos-for-five/2027-01-14-p3w8xa")
	w.clock.pass(lookEvery)
	talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation at the end", talk, "Taken back by the writer.", "14 January 2027")
	if a, b := strings.Index(talk, "It is counted"), strings.Index(talk, "Taken back"); a > b {
		t.Error("the line does not stand where the post stood")
	}
	// The conversation is dated by the last post that is still shown.
	has(t, "the list", w.page("/board/", http.StatusOK), "Last post on 13 January 2027")

	// The owner removes one too, and says so in the note.
	w.store.put(boardfile.GoneDir+"2027-01-12-k7f2m9", "day: 2027-01-16\nreason: removed\ntitle: photos-for-five\n")
	w.store.remove(boardfile.ShownDir + "photos-for-five/2027-01-12-k7f2m9")
	w.clock.pass(lookEvery)
	talk = body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, removedSentence)
	hasNot(t, "the conversation", talk, "We are five")

	// A post that was refused, or ran out, was never shown: its note names no
	// conversation, and leaves no line anywhere.
	w.store.put(boardfile.GoneDir+"2027-01-17-q8n4tc", "day: 2027-01-18\nreason: refused\n")
	w.clock.pass(lookEvery)
	if n := strings.Count(w.page("/board/photos-for-five/", http.StatusOK), removedSentence); n != 1 {
		t.Errorf("a refused post left a line: %d lines", n)
	}

	// When the last text of a conversation is deleted with no line to stay,
	// the conversation is gone, and its address says so.
	w.store.remove(boardfile.ShownDir + "keys-on-a-second-mac/2027-01-08-m4t7re")
	w.clock.pass(lookEvery)
	hasNot(t, "the list", w.page("/board/", http.StatusOK), "Keys on a second mac")
	has(t, "the address of a conversation that is gone", w.page("/board/keys-on-a-second-mac/", http.StatusNotFound), noConversationSentence)
	hasNot(t, "the page that says so", w.page("/board/keys-on-a-second-mac/", http.StatusNotFound), "Which Mac")
	// Its text left the memory with it, and so did the texts deleted above.
	w.site.board.mu.Lock()
	defer w.site.board.mu.Unlock()
	for key, p := range w.site.board.posts {
		if p.Name == "Ilse" || p.Name == "Bo" || p.Name == "Ana" {
			t.Errorf("%s is deleted in storage, and its text is still in memory", key)
		}
	}
	if n := len(w.site.board.posts); n != 2 {
		t.Errorf("the memory holds %d posts, want the two that are left in storage", n)
	}
}

// A post removed between the listing and the fetch is simply not there. It is
// not a failure of storage, and not a post that cannot be read.
func TestAPostRemovedWhileTheBoardIsReadIsJustNotThere(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.store.failRead(boardfile.ShownDir+"photos-for-five/2027-01-14-p3w8xa", farcast.ErrObjectNotFound)
	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, "We are five")
	hasNot(t, "the conversation", talk, "Same here", unreadableSentence)
}

// ---- objects nobody should have written ----

func TestStrangeObjectsAreNotShown(t *testing.T) {
	good := postText("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	strange := map[string]string{
		// names that are no title and no post
		"board/shown/Photos-For-Five/2027-01-12-k7f2m9":                                   good,
		"board/shown/<script>alert(1)<%2Fscript>/2027-01-12-ab":                           good,
		"board/shown/photos-for-five/deeper/2027-01-12-k7f2m9":                            good,
		"board/shown/photos-for-five/2027-13-45-k7f2m9":                                   good,
		"board/shown/photos-for-five/2027-01-12":                                          good,
		"board/shown/photos-for-five/2027-01-12-K7F2M9":                                   good,
		"board/shown/photos-for-five/2027-01-12-k7f2m9-0":                                 good,
		"board/shown/2027-01-12-k7f2m9":                                                   good,
		"board/shown/" + strings.Repeat("a", boardfile.MaxTitle+1) + "/2027-01-12-k7f2m9": good,
		// posts that say something else about themselves than their place does
		"board/shown/photos-for-five/2027-01-12-zz91qq": good,
		"board/shown/another-title/2027-01-12-k7f2m9":   good,
		// posts that are not written as posts
		"board/shown/photos-for-five/2027-01-13-aaaa11": "",
		"board/shown/photos-for-five/2027-01-13-aaaa12": "no first lines, only words",
		"board/shown/photos-for-five/2027-01-13-aaaa13": "name: Ana\nmark: aaaa13\ntime: 2027-01-13T12:00:00Z\ntitle: photos-for-five\n\n \n\t\n",
		"board/shown/photos-for-five/2027-01-13-aaaa14": "name:\nmark: aaaa14\ntime: 2027-01-13T12:00:00Z\ntitle: photos-for-five\n\nNo name.",
		"board/shown/photos-for-five/2027-01-13-aaaa15": "name: Ana\nmark: aaaa15\ntime: yesterday\ntitle: photos-for-five\n\nNo time.",
		"board/shown/photos-for-five/2027-01-13-aaaa16": "name: Ana\nname: Bo\nmark: aaaa16\ntime: 2027-01-13T12:00:00Z\ntitle: photos-for-five\n\nTwo names.",
		"board/shown/photos-for-five/2027-01-13-aaaa17": "name: " + strings.Repeat("n", boardfile.MaxName+1) + "\nmark: aaaa17\ntime: 2027-01-13T12:00:00Z\ntitle: photos-for-five\n\nA long name.",
		"board/shown/photos-for-five/2027-01-13-aaaa18": postText("photos-for-five", "2027-01-13-aaaa18", "Ana", strings.Repeat("w", boardfile.MaxObject)),
	}
	w := newWorld(t)
	for key, text := range strange {
		w.store.put(key, text)
	}
	for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/another-title/"} {
		page := w.get(at).body
		hasNot(t, at, page, "We are five.", "Ana", "<script>alert", "only words", "No name.", "No time.", "Two names.", "A long name.", "wwww")
		hasNot(t, at, page, empty...)
	}
	has(t, "the list", w.page("/board/", http.StatusOK), unreadableSentence)

	// One good post among them is shown, and they still are not.
	w.store.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	w.clock.pass(lookEvery)
	talk := body(t, w.page("/board/photos-for-five/", http.StatusOK))
	has(t, "the conversation", talk, "We are five.", unreadableSentence)
	if n := strings.Count(talk, "<h3><bdi>"); n != 1 {
		t.Errorf("%d posts are shown, want the one good one", n)
	}

	// A post is read once. One that was written wrongly and then put right is
	// read again, because it was never kept.
	w.store.put("board/shown/photos-for-five/2027-01-13-aaaa12", postText("photos-for-five", "2027-01-13-aaaa12", "Cy", "Now with first lines."))
	w.clock.pass(lookEvery)
	has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "Now with first lines.")
}

// A line the program does not know is passed over, so a later program can add
// one without hiding every post from an earlier one.
func TestAPostMayCarryLinesThisProgramDoesNotKnow(t *testing.T) {
	w := newWorld(t)
	w.store.put(boardfile.ShownDir+"photos-for-five/2027-01-12-k7f2m9",
		"name: Ana\r\nmark: k7f2m9\r\ntime: 2027-01-12T15:05:33+01:00\r\ntitle: photos-for-five\r\nsentences: 3\r\n\r\nWe are five.\r\nAll of us.\r\n")
	has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "<p>We are five.<br>All of us.</p>")
}

// The posts of one day stand in the order they were written, and the owner's
// own, of which there may be several, among them.
func TestThePostsOfOneDayAreInOrder(t *testing.T) {
	w := newWorld(t)
	at := func(id, hour, name, words string) {
		n, _ := boardfile.ParsePostName(id)
		w.store.put(boardfile.ShownDir+"one-day/"+id, "name: "+name+"\nmark: "+n.Mark+"\ntime: 2027-01-12T"+hour+":00:00Z\ntitle: one-day\n\n"+words+"\n")
	}
	at("2027-01-12-zz91qq", "08", "Zed", "first")
	at("2027-01-12-farcast-2", "15", "FarCast", "fourth")
	at("2027-01-12-aaaa11", "11", "Abe", "third")
	at("2027-01-12-farcast-1", "09", "FarCast", "second")
	at("2027-01-11-m4t7re", "23", "Ilse", "the day before")
	talk := body(t, w.page("/board/one-day/", http.StatusOK))
	last := -1
	for _, words := range []string{"the day before", "first", "second", "third", "fourth"} {
		i := strings.Index(talk, "<p>"+words+"</p>")
		if i < last {
			t.Errorf("%q does not stand in its place", words)
		}
		last = i
	}
}

// ---- many visitors at once ----

func TestManyVisitorsAtOnce(t *testing.T) {
	w := newWorld(t)
	w.fill()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 40 {
				switch (i + j) % 5 {
				case 0:
					w.clock.pass(lookEvery)
				case 1:
					w.store.show("photos-for-five", fmt.Sprintf("2027-01-%02d-m4t7re", 15+j%10), "Ilse", "More.")
				case 2:
					w.store.fail(farcast.ErrStorageSealed)
				case 3:
					w.store.fail(nil)
				}
				for _, at := range []string{"/board/", "/board/photos-for-five/", "/"} {
					if page := w.get(at).body; strings.Contains(page, nobodyHeading) {
						t.Errorf("%s says that nobody has written", at)
					}
				}
			}
		}()
	}
	wg.Wait()
}
