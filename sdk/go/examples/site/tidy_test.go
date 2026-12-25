package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// tidyNow reads the board and tidies it once, as the program does by itself
// after a look.
func (w *world) tidyNow() int {
	w.t.Helper()
	v := w.site.board.lookNow(w.t.Context())
	if v.now != open {
		w.t.Fatalf("the board cannot be read: %v", v.now)
	}
	return w.site.board.tidy(v.reading)
}

func (w *world) there(what, key string, want bool) {
	w.t.Helper()
	if _, ok := w.store.get(key); ok != want {
		w.t.Errorf("%s: %s is there: %v, want %v", what, key, ok, want)
	}
}

const aNote = "password: sha256:0000000000000000000000000000000000000000000000000000000000000000\n"

// The text of a post that is gone leaves storage, and so does what waited
// and is shown. A line that stays where a post stood is never lost by it.
func TestTidyingRemovesTextThatNobodyIsShown(t *testing.T) {
	w := newWorld(t)
	w.fill()
	post := func(title, id string) string { return postText(title, id, "Ana", "Words that must go.") }
	// Taken back while it waited, and the text could not be deleted then.
	w.store.put(boardfile.WaitingDir+"new/2027-01-30-aaaaaa", post("", "2027-01-30-aaaaaa"))
	w.store.put(boardfile.GoneDir+"2027-01-30-aaaaaa", "day: 2027-01-30\nreason: taken-back\n")
	// Let through, and the helper stopped before it deleted what waited.
	w.store.put(boardfile.WaitingDir+"known/2027-01-30-bbbbbb", post("", "2027-01-30-bbbbbb"))
	w.store.show("photos-for-five", "2027-01-30-bbbbbb", "Bea", "Shown, and it waited too.")
	// Taken back after it was shown, by a note that says where it stood.
	w.store.show("photos-for-five", "2027-01-30-cccccc", "Cy", "Words that must go.")
	w.store.put(boardfile.GoneDir+"2027-01-30-cccccc", "day: 2027-01-31\nreason: taken-back\ntitle: photos-for-five\n")
	// Taken back while it waited, and put on the board after that by an
	// owner who was still reading it: its note names no conversation.
	w.store.show("photos-for-five", "2027-01-30-dddddd", "Dee", "Words that must go.")
	w.store.put(boardfile.GoneDir+"2027-01-30-dddddd", "day: 2027-01-31\nreason: taken-back\n")
	// Gone by a note that cannot be read right now: nothing of it is touched.
	w.store.show("photos-for-five", "2027-01-30-eeeeee", "Eve", "Hidden, and it stays.")
	w.store.put(boardfile.GoneDir+"2027-01-30-eeeeee", "day: 2027-01-31\nreason: taken-back\ntitle: photos-for-five\n")
	w.store.failRead(boardfile.GoneDir+"2027-01-30-eeeeee", farcast.ErrIntegrity)

	before := w.page("/board/photos-for-five/", http.StatusOK)
	if n := strings.Count(before, takenBackSentence) + strings.Count(before, removedSentence); n != 1 {
		t.Fatalf("%d lines stand where a post stood, want the one whose note says where", n)
	}
	hasNot(t, "the conversation", before, "Words that must go.", "Hidden, and it stays.")
	reads := w.store.timesRead(boardfile.WaitingDir+"new/2027-01-30-aaaaaa") + w.store.timesRead(boardfile.WaitingDir+"known/2027-01-30-bbbbbb")

	if n := w.tidyNow(); n != 4 {
		t.Errorf("tidying touched %d objects, want 4", n)
	}
	w.there("taken back while it waited", boardfile.WaitingDir+"new/2027-01-30-aaaaaa", false)
	w.there("its note", boardfile.GoneDir+"2027-01-30-aaaaaa", true)
	w.there("shown and still waiting", boardfile.WaitingDir+"known/2027-01-30-bbbbbb", false)
	w.there("the same, shown", boardfile.ShownDir+"photos-for-five/2027-01-30-bbbbbb", true)
	w.there("taken back after it was shown", boardfile.ShownDir+"photos-for-five/2027-01-30-cccccc", false)
	w.there("its note", boardfile.GoneDir+"2027-01-30-cccccc", true)
	w.there("put on the board after it was taken back", boardfile.ShownDir+"photos-for-five/2027-01-30-dddddd", false)
	w.there("its note", boardfile.GoneDir+"2027-01-30-dddddd", true)
	w.there("hidden by a note nobody can read", boardfile.ShownDir+"photos-for-five/2027-01-30-eeeeee", true)
	for _, key := range w.store.under("") {
		if text, _ := w.store.get(key); strings.Contains(text, "Words that must go.") {
			t.Errorf("%s still holds a text that must go", key)
		}
	}

	// The page reads as before: every line still stands.
	w.clock.pass(lookEvery)
	if after := w.page("/board/photos-for-five/", http.StatusOK); readPart(body(t, after)) != readPart(body(t, before)) {
		t.Error("tidying changed what the conversation shows")
	}
	// It goes by the names. No text of a post that waits was read for it.
	if n := w.store.timesRead(boardfile.WaitingDir+"new/2027-01-30-aaaaaa") + w.store.timesRead(boardfile.WaitingDir+"known/2027-01-30-bbbbbb"); n != reads {
		t.Error("tidying read the text of a post that waited")
	}
	// A second time finds nothing to do.
	if n := w.tidyNow(); n != 0 {
		t.Errorf("tidying a second time touched %d objects", n)
	}
}

// A post that waits for 30 days unread goes, and its agreement with it:
// nobody read what was agreed to. The notes of posts that were never shown
// go 30 days after that.
func TestTidyingAfterThirtyDays(t *testing.T) {
	w := newWorld(t) // the first of February
	wait := func(pile, id string) {
		w.store.put(boardfile.WaitingDir+pile+"/"+id, postText("", id, "Ana", "Unread."))
		w.store.put(boardfile.AgreedDir+id, "day: "+id[:10]+"\nmark: "+id[11:]+"\nsentences: 1\ntext: sha256:00\n")
	}
	wait("new", "2027-01-01-aaaaaa")   // 31 days
	wait("known", "2026-12-25-bbbbbb") // longer
	wait("new", "2027-01-02-cccccc")   // 30 days: not yet
	wait("new", "2027-01-31-dddddd")   // yesterday
	// Refused two months ago: the note goes, the agreement stays, because
	// the owner read the post.
	w.store.put(boardfile.GoneDir+"2026-11-20-eeeeee", "day: 2026-11-21\nreason: refused\n")
	w.store.put(boardfile.AgreedDir+"2026-11-20-eeeeee", "day: 2026-11-20\nmark: eeeeee\nsentences: 1\ntext: sha256:00\n")
	// Refused last week: the note is still needed, it holds the writer to
	// one try.
	w.store.put(boardfile.GoneDir+"2027-01-25-ffffff", "day: 2027-01-26\nreason: refused\n")
	// Taken back long ago after it was shown: the line stays for good.
	w.store.put(boardfile.GoneDir+"2026-06-01-gggggg", "day: 2026-06-02\nreason: taken-back\ntitle: an-old-one\n")
	// A note that says no day counts from its post's.
	w.store.put(boardfile.GoneDir+"2026-10-01-hhhhhh", "reason: taken-back\n")
	w.store.put(boardfile.GoneDir+"2027-01-20-jjjjjj", "reason: taken-back\n")

	w.tidyNow()
	for _, id := range []string{"2027-01-01-aaaaaa", "2026-12-25-bbbbbb"} {
		pile := map[string]string{"2027-01-01-aaaaaa": "new", "2026-12-25-bbbbbb": "known"}[id]
		w.there("run out", boardfile.WaitingDir+pile+"/"+id, false)
		w.there("the agreement of a post that ran out", boardfile.AgreedDir+id, false)
		if note, _ := w.store.get(boardfile.GoneDir + id); note != "day: 2027-02-01\nreason: run-out\n" {
			t.Errorf("the note of %s is %q", id, note)
		}
	}
	w.there("30 days old", boardfile.WaitingDir+"new/2027-01-02-cccccc", true)
	w.there("its agreement", boardfile.AgreedDir+"2027-01-02-cccccc", true)
	w.there("from yesterday", boardfile.WaitingDir+"new/2027-01-31-dddddd", true)
	w.there("the note of a post refused long ago", boardfile.GoneDir+"2026-11-20-eeeeee", false)
	w.there("the agreement of a post that was refused", boardfile.AgreedDir+"2026-11-20-eeeeee", true)
	w.there("the note of a post refused last week", boardfile.GoneDir+"2027-01-25-ffffff", true)
	w.there("the note of a post that was shown", boardfile.GoneDir+"2026-06-01-gggggg", true)
	w.there("an old note without a day", boardfile.GoneDir+"2026-10-01-hhhhhh", false)
	w.there("a young note without a day", boardfile.GoneDir+"2027-01-20-jjjjjj", true)

	// The note of what ran out goes 30 days later. The agreement went
	// before, and if it could not be deleted then, it goes now.
	w.store.put(boardfile.AgreedDir+"2027-01-01-aaaaaa", "day: 2027-01-01\nmark: aaaaaa\nsentences: 1\ntext: sha256:00\n")
	w.clock.pass(31 * 24 * time.Hour)
	w.tidyNow()
	w.there("the note of a post that ran out, a month on", boardfile.GoneDir+"2027-01-01-aaaaaa", false)
	w.there("its agreement", boardfile.AgreedDir+"2027-01-01-aaaaaa", false)

	// If storage fails on the way, nothing is left in a state the rules do
	// not hold in: the note is written first, and the next tidying goes on.
	w = newWorld(t)
	wait("new", "2027-01-01-aaaaaa")
	w.store.failDelete(boardfile.WaitingDir+"new/2027-01-01-aaaaaa", farcast.ErrStorageUnavailable)
	w.tidyNow()
	w.there("the note", boardfile.GoneDir+"2027-01-01-aaaaaa", true)
	w.there("the text that could not be deleted", boardfile.WaitingDir+"new/2027-01-01-aaaaaa", true)
	w.there("its agreement", boardfile.AgreedDir+"2027-01-01-aaaaaa", true)
	if v := w.site.board.lookNow(t.Context()); len(v.reading.index.waiting) != 0 {
		t.Error("a post that ran out still counts as waiting")
	}
	w.store.failDelete(boardfile.WaitingDir+"new/2027-01-01-aaaaaa", nil)
	w.tidyNow()
	w.there("the text, at the next tidying", boardfile.WaitingDir+"new/2027-01-01-aaaaaa", false)
}

// The fingerprint of a password is forgotten once neither a post nor an
// agreement names its mark, and a wait once it has ended.
func TestTidyingForgetsFingerprintsAndEndedWaits(t *testing.T) {
	w := newWorld(t)
	note := func(mark, made string) string {
		w.store.put(boardfile.WriterDir+mark+"/"+made, aNote)
		return boardfile.WriterDir + mark + "/" + made
	}
	// Nothing names it: the pile it waited in was thrown away, long ago.
	lone := note("aaaaaa", "20270110T120000Z")
	loneBlock := note("aaaaaa", "20270111T120000Z")
	// The same, since yesterday: the board still counts by it who began today.
	young := note("bbbbbb", "20270131T120000Z")
	// Named by a post that waits, by one that is shown, by a note, by an agreement.
	waits := note("cccccc", "20270110T120000Z")
	w.store.put(boardfile.WaitingDir+"new/2027-01-20-cccccc", postText("", "2027-01-20-cccccc", "Cy", "Waits."))
	shown := note("dddddd", "20270110T120000Z")
	w.store.show("a-title", "2027-01-11-dddddd", "Dee", "Shown.")
	gone := note("eeeeee", "20270110T120000Z")
	w.store.put(boardfile.GoneDir+"2027-01-11-eeeeee", "day: 2027-01-12\nreason: refused\n")
	agreed := note("ffffff", "20270110T120000Z")
	w.store.put(boardfile.AgreedDir+"2026-01-11-ffffff", "day: 2026-01-11\nmark: ffffff\nsentences: 1\ntext: sha256:00\n")

	// Waits: one that ended yesterday, one that ends today, one to come.
	w.store.put(boardfile.QuietDir+"dddddd/2027-01-31", "")
	w.store.put(boardfile.QuietDir+"dddddd/2027-02-01", "")
	w.store.put(boardfile.QuietDir+"dddddd/2027-03-01", "")

	// Without the list of agreements, nothing is forgotten.
	w.store.failList(boardfile.AgreedDir, farcast.ErrStorageUnavailable)
	w.tidyNow()
	w.there("a fingerprint while the agreements cannot be listed", lone, true)
	w.store.failList(boardfile.AgreedDir, nil)

	w.tidyNow()
	w.there("a fingerprint that nothing names", lone, false)
	w.there("its block", loneBlock, false)
	w.there("one from yesterday", young, true)
	w.there("one whose mark has a post waiting", waits, true)
	w.there("one whose mark has a post shown", shown, true)
	w.there("one whose mark has a note", gone, true)
	w.there("one whose mark has an agreement", agreed, true)
	w.there("a wait that ended yesterday", boardfile.QuietDir+"dddddd/2027-01-31", false)
	w.there("a wait that ends today", boardfile.QuietDir+"dddddd/2027-02-01", true)
	w.there("a wait to come", boardfile.QuietDir+"dddddd/2027-03-01", true)

	w.clock.pass(boardfile.KeepUnnamed)
	w.tidyNow()
	w.there("the one from yesterday, two days on", young, false)

	// A block is the latest note of its mark. If the fingerprint before it
	// cannot be deleted, the block stays: or the password would open again.
	fingerprint := note("gggggg", "20270110T120000Z")
	w.store.put(boardfile.WriterDir+"gggggg/20270111T120000Z", "blocked: yes\n")
	w.store.failDelete(fingerprint, farcast.ErrStorageUnavailable)
	w.tidyNow()
	w.there("a fingerprint that could not be deleted", fingerprint, true)
	w.there("the block after it", boardfile.WriterDir+"gggggg/20270111T120000Z", true)
	w.store.failDelete(fingerprint, nil)
	w.tidyNow()
	w.there("the fingerprint, at the next tidying", fingerprint, false)
	w.there("its block", boardfile.WriterDir+"gggggg/20270111T120000Z", false)
}

// The program tidies by itself after it looked, and at most every six hours.
func TestItTidiesByItselfNowAndThen(t *testing.T) {
	w := newWorld(t)
	w.site.board.tidies = true
	left := func(id string) string {
		w.store.put(boardfile.WaitingDir+"new/"+id, postText("", id, "Ana", "Left over."))
		w.store.put(boardfile.GoneDir+id, "day: 2027-01-30\nreason: taken-back\n")
		return boardfile.WaitingDir + "new/" + id
	}
	// The program tidies beside the visit that began it. On a machine that is
	// busy with something else that can take a while, so the test is patient.
	goes := func(key string) bool {
		for range 4000 {
			if _, ok := w.store.get(key); !ok {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	first := left("2027-01-30-aaaaaa")
	w.page("/board/", http.StatusOK)
	if !goes(first) {
		t.Fatal("the program did not tidy after its first look")
	}
	second := left("2027-01-30-bbbbbb")
	for range 5 {
		w.clock.pass(lookEvery)
		w.page("/board/", http.StatusOK)
	}
	time.Sleep(50 * time.Millisecond)
	w.there("left over, half an hour after it tidied", second, true)
	w.clock.pass(tidyEvery)
	w.page("/board/", http.StatusOK)
	if !goes(second) {
		t.Error("the program did not tidy again after six hours")
	}
	// While storage does not answer it leaves everything alone.
	third := left("2027-01-30-cccccc")
	w.store.fail(farcast.ErrStorageSealed)
	w.clock.pass(tidyEvery)
	w.get("/board/")
	time.Sleep(50 * time.Millisecond)
	w.store.fail(nil)
	w.there("left over while storage is locked", third, true)
}
