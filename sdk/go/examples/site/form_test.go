package main

import (
	"bytes"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// The tests of the form, as the design's section 7 lists them for writing,
// with what ADR 0026's decision 15 adds. They run against the same pretended
// storage as the tests of reading.

// today is the day every test begins on, and tomorrow the one after.
const (
	today    = "2027-02-01"
	tomorrow = "2027-02-02"
)

// A sending is one form, as a test sends it.
type sending struct {
	do                 string // "" writes
	name, words, to    string
	username, password string
	day                string
	untick             bool
	stamp              string   // "" takes a fresh one from the form's page
	atOnce             bool     // send it without the seconds a person takes
	fields             []string // more fields, in pairs
	header             []string // headers, in pairs
}

var stampField = regexp.MustCompile(`name="form" value="([^"]*)"`)

// stamp opens the form and returns the number in it.
func (w *world) stamp() string {
	w.t.Helper()
	m := stampField.FindStringSubmatch(w.get(writeAt).body)
	if m == nil {
		w.t.Fatal("the page at the form's address shows no form")
	}
	return m[1]
}

// post sends a body to the form's address as a browser does from one of the
// site's own pages.
func (w *world) post(at, body string, header ...string) answer {
	w.t.Helper()
	req := httptest.NewRequest(http.MethodPost, at, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+req.Host)
	for i := 0; i+1 < len(header); i += 2 {
		if header[i+1] == "" {
			req.Header.Del(header[i])
			continue
		}
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	w.site.ServeHTTP(rec, req)
	res := rec.Result()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return answer{status: res.StatusCode, header: res.Header, body: string(text)}
}

// send sends a form. A form that writes carries a number made now, as the
// page would have put it there, and is sent ten seconds later, as a person
// would. The tests that are about the number take it from the page.
func (w *world) send(s sending) answer {
	w.t.Helper()
	v := url.Values{}
	set := func(key, value string) {
		if value != "" {
			v.Set(key, value)
		}
	}
	if s.do == "" || s.do == doWrite {
		if s.stamp == "" {
			s.stamp = w.site.stamps.make(w.clock.now(), false)
		}
		if !s.atOnce {
			w.clock.pass(10 * time.Second)
		}
		v.Set("do", doWrite)
		v.Set("form", s.stamp)
		if !s.untick {
			v.Set("agree", "yes")
		}
	} else {
		v.Set("do", s.do)
	}
	set("name", s.name)
	set("words", s.words)
	set("to", s.to)
	set("username", s.username)
	set("password", s.password)
	set("day", s.day)
	for i := 0; i+1 < len(s.fields); i += 2 {
		v.Set(s.fields[i], s.fields[i+1])
	}
	return w.post(writeAt, v.Encode(), s.header...)
}

var (
	usernameField = regexp.MustCompile(`name="username"[^>]* value="([^"]*)"`)
	passwordField = regexp.MustCompile(`name="password"[^>]* value="([^"]*)"`)
	passwordShape = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{6}(-[A-HJ-NP-Z2-9]{6}){3}$`)
)

// A way is what somebody new was given to come back by.
type way struct{ username, password, mark string }

// begin writes as somebody new and returns their way back.
func (w *world) begin(name, words, to string) way {
	w.t.Helper()
	a := w.send(sending{name: name, words: words, to: to})
	return w.wayIn(a)
}

// wayIn reads the username and the password off the page that shows them.
func (w *world) wayIn(a answer) way {
	w.t.Helper()
	u, p := usernameField.FindStringSubmatch(a.body), passwordField.FindStringSubmatch(a.body)
	if a.status != http.StatusOK || u == nil || p == nil || !strings.Contains(a.body, sentTitle) {
		w.t.Fatalf("a post of somebody new was not taken: status %d\n%s", a.status, between(a.body))
	}
	mark, ok := boardfile.MarkOfUsername(u[1])
	if !ok {
		w.t.Fatalf("the username %q ends in no mark", u[1])
	}
	return way{username: u[1], password: p[1], mark: mark}
}

// between is the page without its frame, for a failure's message.
func between(page string) string {
	_, rest, _ := strings.Cut(page, bodyOpen)
	inner, _, _ := strings.Cut(rest, bodyClose)
	return inner
}

// letThrough does what the owner's helper does for a post that waits: it
// writes the post under shown, with a title, and then deletes the one that
// waits.
func (w *world) letThrough(id, title string) {
	w.t.Helper()
	for _, pile := range []string{boardfile.Known, boardfile.New} {
		text, ok := w.store.get(boardfile.WaitingDir + pile + "/" + id)
		if !ok {
			continue
		}
		name, _ := boardfile.ParsePostName(id)
		p, err := boardfile.ParseWaiting(name, []byte(text))
		if err != nil {
			w.t.Fatal(err)
		}
		p.Title = title
		w.store.put(boardfile.ShownDir+title+"/"+id, string(p.Format()))
		w.store.remove(boardfile.WaitingDir + pile + "/" + id)
		return
	}
	w.t.Fatalf("no post %s waits", id)
}

// refuse does what the helper does for a post its owner does not let through.
func (w *world) refuse(id string) {
	w.t.Helper()
	w.store.put(boardfile.GoneDir+id, string(boardfile.GoneNote{Day: w.clock.now(), Reason: boardfile.GoneRefused}.Format()))
	w.store.remove(boardfile.WaitingDir + boardfile.New + "/" + id)
	w.store.remove(boardfile.WaitingDir + boardfile.Known + "/" + id)
}

// known makes a writer with a post on the board: they begin, and the owner
// lets their post through. It is the next day when this returns.
func (w *world) known(name string) way {
	w.t.Helper()
	who := w.begin(name, "A first post by "+name+".", "")
	w.letThrough(boardfile.Day(w.clock.now())+"-"+who.mark, "first-posts")
	w.nextDay()
	return who
}

// nextDay moves the clock to five past two on the next day.
func (w *world) nextDay() {
	now := w.clock.now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 14, 5, 0, 0, time.UTC)
	w.clock.pass(next.Sub(now))
}

func (w *world) todayIs() string { return boardfile.Day(w.clock.now()) }

// says fails the test unless the answer is a page with the status that says
// every sentence.
func (w *world) says(what string, a answer, status int, want ...string) {
	w.t.Helper()
	if a.status != status {
		w.t.Errorf("%s: status %d, want %d\n%s", what, a.status, status, between(a.body))
	}
	for _, s := range want {
		if !strings.Contains(a.body, htmlText(s)) {
			w.t.Errorf("%s does not say %q\n%s", what, s, between(a.body))
		}
	}
}

// htmlText writes a sentence as a page holds it.
func htmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "'", "&#39;", `"`, "&#34;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// ---- writing ----

func TestSomebodyNewWritesAndGetsAWayBack(t *testing.T) {
	w := newWorld(t)
	w.fill()
	a := w.send(sending{name: " Ana \t K. ", words: "We are five.  \r\n\r\n\r\nAnd we share photos.\r\n", to: "photos-for-five"})
	who := w.wayIn(a)
	id := today + "-" + who.mark

	if !boardfile.ValidMark(who.mark) || who.username != "ana-k-"+who.mark {
		t.Errorf("the username is %q", who.username)
	}
	// The post waits, among those of new people, as a small text file.
	text, _ := w.store.get(boardfile.WaitingDir + "new/" + id)
	if want := "name: Ana K.\nmark: " + who.mark + "\ntime: 2027-02-01T14:05:10Z\ntitle: photos-for-five\n\nWe are five.\n\nAnd we share photos.\n"; text != want {
		t.Errorf("the post that waits is\n%q, want\n%q", text, want)
	}
	// What was agreed to is kept apart, with no name and no text.
	agreed, _ := w.store.get(boardfile.AgreedDir + id)
	if want := "day: 2027-02-01\nmark: " + who.mark + "\nsentences: 1\ntext: " + boardfile.Fingerprint("We are five.\n\nAnd we share photos.") + "\n"; agreed != want {
		t.Errorf("the agreement is\n%q, want\n%q", agreed, want)
	}
	hasNot(t, "the agreement", agreed, "Ana", "five", "photos")
	// The agreement first, then the way back, then the post.
	notes := w.store.under(boardfile.WriterDir + who.mark + "/")
	if len(notes) != 1 {
		t.Fatalf("the mark has %d notes of a password", len(notes))
	}
	want := []string{boardfile.AgreedDir + id, boardfile.WriterDir + who.mark + "/" + notes[0], boardfile.WaitingDir + "new/" + id}
	if got := w.store.written(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("storage was written in the order %v, want %v", got, want)
	}
	if notes[0] != "20270201T140510Z" {
		t.Errorf("the note of the password is named %q", notes[0])
	}

	// The answer shows the way back, and is never kept.
	w.says("the answer", a, http.StatusOK, sentTitle, "Do you want to write again as Ana K., or take this post back later?", formWords.Save, formWords.AsText)
	if a.header.Get("Cache-Control") != "no-store" {
		t.Errorf("the page that shows a password may be kept: Cache-Control %q", a.header.Get("Cache-Control"))
	}
	has(t, "the answer", a.body, `<input type="hidden" name="do" value="keep">`, `autocomplete="username"`, `autocomplete="new-password"`,
		"<code>"+who.username+"</code>", "<code>"+who.password+"</code>")

	// Nobody but the owner has read it, so nobody else sees it.
	w.clock.pass(lookEvery)
	hasNot(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "share photos", "Ana K.")
	hasNot(t, "the list", w.page("/board/", http.StatusOK), "share photos")
}

func TestAPasswordIsMadeByTheSite(t *testing.T) {
	w := newWorld(t)
	// It comes from the system's random source, and so does the mark.
	if w.site.random != rand.Reader || w.site.stamps.random != rand.Reader {
		t.Fatal("the site does not draw from the system's random source")
	}
	seen := map[string]bool{}
	for i := range 20 {
		who := w.begin("Ana", "Post "+twoDigits(i), "")
		// Its full length: 24 characters in four groups, of 32 that do not
		// look alike.
		if !passwordShape.MatchString(who.password) {
			t.Errorf("the password %q has not the shape of one", who.password)
		}
		if seen[who.password] || seen[who.mark] {
			t.Error("a password or a mark came twice")
		}
		seen[who.password], seen[who.mark] = true, true
		// The mark says nothing about the password.
		if strings.Contains(strings.ToLower(who.password), who.mark) {
			t.Errorf("the mark %q stands in the password", who.mark)
		}
	}

	// Storage holds a fingerprint, and the password nowhere.
	who := w.begin("Bo", "One more.", "")
	note, _ := w.store.get(boardfile.WriterDir + who.mark + "/" + w.store.under(boardfile.WriterDir + who.mark + "/")[0])
	canon, _ := boardfile.CanonPassword(who.password)
	if note != "password: "+boardfile.PasswordFingerprint(who.mark, canon)+"\n" {
		t.Errorf("the note of the password is %q", note)
	}
	for _, key := range w.store.under("") {
		text, _ := w.store.get(key)
		if strings.Contains(text, who.password) || strings.Contains(text, canon) {
			t.Errorf("%s holds the password", key)
		}
	}

	// It is shown once: no page shows it again, whatever is asked.
	for _, at := range []string{"/board/", writeAt, writeAt + "?do=back", writeAt + "?do=block", writeAt + "?username=" + who.username} {
		hasNot(t, at, w.get(at).body, who.password, canon)
	}
	for _, s := range []sending{
		{do: doKeep, username: who.username, password: who.password},
		{do: doKeep, username: who.username, password: "WRONG"},
		{do: doBack, username: who.username, password: who.password, day: "2020-01-01"},
		{name: "Bo", words: "Again today.", username: who.username, password: who.password},
		{name: "Bo", words: "Again today.", username: who.username, password: "wrong"},
	} {
		a := w.send(s)
		hasNot(t, "an answer to a form", a.body, who.password, canon)
		if a.header.Get("Cache-Control") != "no-store" {
			t.Errorf("an answer to a form may be kept: %q", a.header.Get("Cache-Control"))
		}
	}

	// Nobody chooses one. A password that somebody new sends is never
	// theirs: with no username it opens nothing, and nothing is stored.
	before := len(w.store.under(""))
	for _, chosen := range []string{"hunter2", "AAAAAA-AAAAAA-AAAAAA-AAAAAA"} {
		a := w.send(sending{name: "Cy", words: "With a password of my own.", password: chosen})
		w.says("a chosen password", a, http.StatusOK, unknownSentence)
		a = w.send(sending{name: "Cy", words: "With a password of my own.", username: "cy-abcdef", password: chosen})
		w.says("a chosen username and password", a, http.StatusOK, unknownSentence)
	}
	if after := len(w.store.under("")); after != before {
		t.Errorf("a chosen password stored %d objects", after-before)
	}
}

func TestComingBack(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.begin("Ana", "My first post.", "")
	first := today + "-" + who.mark

	// The browser saves what the answer showed: that form changes nothing.
	wrote := len(w.store.written())
	w.says("saving", w.send(sending{do: doKeep, username: who.username, password: who.password}), http.StatusOK, keptTitle, keptLead)
	w.says("saving something else", w.send(sending{do: doKeep, username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"}), http.StatusOK, notOursSentence)
	if len(w.store.written()) != wrote {
		t.Error("the form that saves a password wrote to storage")
	}

	// Somebody new has one try: the next post only when the first was let
	// through.
	w.nextDay()
	a := w.send(sending{name: "Ana", words: "My second post.", username: who.username, password: who.password})
	w.says("a second post while the first waits", a, http.StatusOK, oneTrySentence, "My second post.")
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 {
		t.Errorf("%d posts wait, want the first alone", len(got))
	}

	// The owner lets it through. Now they have a post on the board, and the
	// next one waits among those of people who have. The name may change;
	// the mark does not. The password is written as people write it.
	w.letThrough(first, "a-first-conversation")
	a = w.send(sending{name: "Ana K.", words: "My second post.", to: "a-first-conversation",
		username: "  " + strings.ToUpper(who.username) + " ", password: strings.ToLower(strings.ReplaceAll(who.password, "-", " "))})
	w.says("the second post", a, http.StatusOK, sentTitle, sentLead)
	hasNot(t, "the answer to somebody who came back", a.body, `type="password"`, "<code>")
	second := tomorrow + "-" + who.mark
	text, _ := w.store.get(boardfile.WaitingDir + "known/" + second)
	if want := "name: Ana K.\nmark: " + who.mark + "\ntime: 2027-02-02T14:05:20Z\ntitle: a-first-conversation\n\nMy second post.\n"; text != want {
		t.Errorf("the second post is\n%q, want\n%q", text, want)
	}
	if _, ok := w.store.get(boardfile.AgreedDir + second); !ok {
		t.Error("the second post has no agreement")
	}
	// No second password: the mark keeps the one it has.
	if n := len(w.store.under(boardfile.WriterDir + who.mark + "/")); n != 1 {
		t.Errorf("the mark has %d notes of a password", n)
	}
}

// A mark is 4 to 16 small letters and digits. The site makes six-character
// ones for the people who begin through the form. A writer whose mark the
// owner made by hand comes back through the form like anybody else.
func TestAMarkMadeByHandComesBack(t *testing.T) {
	w := newWorld(t)
	const password = "ABCDEF-GHJKLM-NPQRST-UVWXYZ"
	canon, _ := boardfile.CanonPassword(password)
	w.store.put(boardfile.WriterDir+"ana1/20270101T120000Z", string(boardfile.WriterNote{Password: boardfile.PasswordFingerprint("ana1", canon)}.Format()))
	w.store.show("by-hand", "2027-01-05-ana1", "Ana", "Put in by hand.")

	w.says("a writer with a mark made by hand", w.send(sending{name: "Ana", words: "Through the form.", username: "ana-ana1", password: password}), http.StatusOK, sentTitle)
	if _, ok := w.store.get(boardfile.WaitingDir + "known/" + today + "-ana1"); !ok {
		t.Errorf("what waits is %v", w.store.under(boardfile.WaitingDir))
	}
	// The owner's own mark has the shape of one, and no password was ever
	// kept for it. So nobody comes back under it.
	w.store.show("by-hand", "2027-01-06-farcast-1", "FarCast", "The owner's own.")
	for _, username := range []string{"farcast-farcast", "farcast", "ana-abc", "ana-" + strings.Repeat("a", 17), "ana-ANA 1", "ana-ana1/../x"} {
		a := w.send(sending{name: "Somebody", words: "Under a mark that is not mine.", username: username, password: password})
		w.says("the username "+username, a, http.StatusOK, unknownSentence)
	}
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 {
		t.Errorf("%v waits, want the one post", got)
	}
}

func TestOnePostADay(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	send := func(words string) answer {
		return w.send(sending{name: "Ana", words: words, username: who.username, password: who.password})
	}
	w.says("the day's post", send("Today's post."), http.StatusOK, sentTitle)
	id := w.todayIs() + "-" + who.mark

	// A second one comes back with its text, and nothing is stored.
	w.says("a second post", send("Another one today."), http.StatusOK, todaySentence, "Another one today.")
	// Also after the first was let through, taken back or refused: it
	// used up the day wherever it lies now.
	w.letThrough(id, "first-posts")
	w.says("a second post after the first was let through", send("Another one today."), http.StatusOK, todaySentence)
	w.says("taking it back", w.send(sending{do: doBack, username: who.username, password: who.password, day: w.todayIs()}), http.StatusOK, goneTitle)
	w.says("a second post after the first was taken back", send("Another one today."), http.StatusOK, todaySentence)
	if got := w.store.under(boardfile.WaitingDir); len(got) != 0 {
		t.Errorf("%v waits", got)
	}

	// The day is the calendar's, in UTC: a minute before midnight it is
	// still today, and a minute after it is not.
	now := w.clock.now()
	w.clock.pass(time.Date(now.Year(), now.Month(), now.Day(), 23, 58, 40, 0, time.UTC).Sub(now))
	w.says("a minute before midnight", send("Late."), http.StatusOK, todaySentence)
	w.clock.pass(2 * time.Minute)
	w.says("a minute after midnight", send("Early."), http.StatusOK, sentTitle)

	// A refused post uses up its day too.
	other := w.begin("Bo", "Something the owner will refuse.", "")
	w.refuse(w.todayIs() + "-" + other.mark)
	a := w.send(sending{name: "Bo", words: "Again.", username: other.username, password: other.password})
	w.says("a post on the day of one that was refused", a, http.StatusOK, todaySentence)
	// And whoever was refused at their first post begins as somebody new.
	w.nextDay()
	a = w.send(sending{name: "Bo", words: "Again.", username: other.username, password: other.password})
	w.says("a post after the first was refused", a, http.StatusOK, beginAnewSentence, "Again.")
}

func TestAFormThatComesTwice(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")

	// Somebody who has a mark: the day's place is theirs once.
	s := sending{name: "Ana", words: "The same post.", username: who.username, password: who.password}
	w.says("the first time", w.send(s), http.StatusOK, sentTitle)
	w.says("the second time", w.send(s), http.StatusOK, againTitle, againLead)
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 {
		t.Errorf("%v waits, want one post", got)
	}
	// Other words on the same day are another post, and that one is refused.
	s.words = "Not the same post."
	w.says("other words", w.send(s), http.StatusOK, todaySentence)

	// Somebody new has no mark yet. The number in the form tells.
	stamp := w.stamp()
	n := sending{name: "Bo", words: "A first post.", stamp: stamp}
	first := w.wayIn(w.send(n))
	again := w.send(n)
	w.says("the form of somebody new, a second time", again, http.StatusOK, againTitle, againLead)
	hasNot(t, "that answer", again.body, first.password, `type="password"`)
	if got := w.store.under(boardfile.WaitingDir + "new/"); len(got) != 1 {
		t.Errorf("%v waits from new people, want one post", got)
	}
	if got := w.store.under(boardfile.WriterDir); len(got) != 2 {
		t.Errorf("there are notes of a password for %v, want Ana's and Bo's", got)
	}
	// The same words in another form are somebody else, as far as the board
	// can know.
	n.stamp = ""
	if second := w.wayIn(w.send(n)); second.mark == first.mark {
		t.Error("two forms of new people got one mark")
	}

	// A form that storage did not take is not remembered as taken.
	stamp = w.stamp()
	w.store.fail(farcast.ErrStorageSealed)
	w.says("while storage is locked", w.send(sending{name: "Cy", words: "Kept?", stamp: stamp}), http.StatusServiceUnavailable, notStoredSentence)
	w.store.fail(nil)
	w.wayIn(w.send(sending{name: "Cy", words: "Kept?", stamp: stamp}))
}

// A form is decided by what storage says now. If storage cannot say, the form
// is not decided by what it said before, also where a write would still go
// through: the board would take a second post on a day, or one too many.
func TestAFormIsNotDecidedByWhatStorageSaidBefore(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	w.says("the day's post", w.send(sending{name: "Ana", words: "Today's.", username: who.username, password: who.password}), http.StatusOK, sentTitle)
	wrote := len(w.store.written())

	w.store.failList(boardfile.BoardDir, farcast.ErrStorageUnavailable)
	for _, s := range []sending{
		{name: "Ana", words: "A second one today.", username: who.username, password: who.password},
		{name: "Bo", words: "From somebody new."},
		{do: doBack, username: who.username, password: who.password, day: w.todayIs()},
	} {
		w.says("a form while the board cannot be listed", w.send(s), http.StatusServiceUnavailable, notStoredSentence)
	}
	if n := len(w.store.written()); n != wrote {
		t.Errorf("%d objects were written while the board could not be listed", n-wrote)
	}
	w.store.failList(boardfile.BoardDir, nil)
	w.says("when it can be listed again", w.send(sending{name: "Ana", words: "A second one today.", username: who.username, password: who.password}), http.StatusOK, todaySentence)
}

// Forms are decided one at a time. One that comes while storage is slow
// waits for its turn, but not without end: forms that come faster than
// storage answers must not pile up. The one that gives up has changed
// nothing, and its writer gets their text back.
func TestAFormWaitsForItsTurnButNotForEver(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	w.site.queue = 30 * time.Millisecond
	stamp := w.site.stamps.make(w.clock.now(), false)
	w.clock.pass(10 * time.Second)

	// Storage hangs, and the first form with it.
	hold := make(chan struct{})
	w.store.mu.Lock()
	w.store.hold = hold
	w.store.mu.Unlock()
	first := make(chan answer, 1)
	go func() {
		first <- w.send(sending{name: "Ana", words: "The one that is being decided.", username: who.username, password: who.password, stamp: stamp, atOnce: true})
	}()
	for len(w.site.turn) == 0 {
		time.Sleep(time.Millisecond)
	}

	// Whatever comes now waits a moment and is then turned away, with what
	// its writer sent. Saving a password changes nothing and waits for no turn,
	// but storage hangs for it as well, so it is not tried here.
	wrote := len(w.store.written())
	for name, s := range map[string]sending{
		"a post":      {name: "Bo", words: "The one that came too soon.", stamp: stamp, atOnce: true},
		"taking back": {do: doBack, username: who.username, password: who.password, day: today},
		"blocking":    {do: doBlock, username: who.username, password: who.password},
	} {
		a := w.send(s)
		w.says(name+" while another form is decided", a, http.StatusServiceUnavailable, busySentence)
		if a.header.Get("Retry-After") == "" {
			t.Errorf("%s: the answer does not say when to try again", name)
		}
		if name == "a post" && !strings.Contains(a.body, "The one that came too soon.") {
			t.Error("the text did not come back")
		}
	}
	if n := len(w.store.written()); n != wrote {
		t.Errorf("%d objects were written by forms that were turned away", n-wrote)
	}

	// Storage answers again. The first form is taken, and the next has its turn.
	w.store.mu.Lock()
	w.store.hold = nil
	w.store.mu.Unlock()
	close(hold)
	w.says("the first form", <-first, http.StatusOK, sentTitle)
	if len(w.site.turn) != 0 {
		t.Fatal("the turn was not given back")
	}
	w.wayIn(w.send(sending{name: "Bo", words: "The one that came too soon.", stamp: stamp, atOnce: true}))
	// A form that was turned away is not remembered as taken, and a turn is
	// given back whatever became of the form.
	for _, s := range []sending{
		{name: "", words: ""},
		{name: "Cy", words: "Refused: no such writer.", username: "cy-zzzzzz", password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
		{do: doBack, username: who.username, password: who.password, day: "2020-01-01"},
		{do: doBlock, username: "cy-zzzzzz", password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
	} {
		w.send(s)
		if len(w.site.turn) != 0 {
			t.Fatalf("the turn was not given back after %+v", s)
		}
	}
}

// One writer, twice on one day, through two copies of the program: at every
// update two run for a moment. Whichever copy takes which form, the writer
// has one place a day.
func TestOneWriterTwiceThroughTwoCopies(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	other := newWorld(t)
	other.store, other.site.board.store = w.store, w.store
	other.clock.pass(w.clock.now().Sub(other.clock.now()))

	var wg sync.WaitGroup
	answers := make([]answer, 8)
	stamps := []string{w.stamp(), other.stamp()}
	w.clock.pass(10 * time.Second)
	other.clock.pass(10 * time.Second)
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			copyOf := []*world{w, other}[i%2]
			answers[i] = copyOf.send(sending{name: "Ana", words: "The same post, through both.", username: who.username, password: who.password,
				stamp: stamps[i%2], atOnce: true})
		}()
	}
	wg.Wait()
	id := w.todayIs() + "-" + who.mark
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 || got[0] != "known/"+id {
		t.Errorf("%v waits, want the one post", got)
	}
	if got := w.store.under(boardfile.AgreedDir); len(got) != 2 {
		t.Errorf("the agreements are %v, want the first post's and this one's", got)
	}
	for i, a := range answers {
		tookIt := strings.Contains(a.body, sentTitle) || strings.Contains(a.body, againTitle)
		if a.status != http.StatusOK || !tookIt {
			t.Errorf("answer %d: status %d\n%s", i, a.status, between(a.body))
		}
	}
}

func TestWithoutTheTickNothingIsStored(t *testing.T) {
	w := newWorld(t)
	a := w.send(sending{name: "Ana", words: "Not agreed to.", untick: true})
	w.says("a form without the tick", a, http.StatusOK, noTickSentence, "Not agreed to.")
	has(t, "the form that comes back", a.body, `name="name" type="text" maxlength="40" required autocomplete="nickname" value="Ana"`)
	hasNot(t, "the form that comes back", a.body, " checked")
	if got := w.store.under(""); len(got) != 0 {
		t.Errorf("without the tick, %v was stored", got)
	}
	// The sentences stand above the button every time, and the tick is
	// never set for anybody.
	form := w.page(writeAt, http.StatusOK)
	for _, s := range boardfile.Sentences[boardfile.SentencesNow] {
		has(t, "the form", form, "<li>"+htmlText(s)+"</li>")
	}
	has(t, "the form", form, `<input type="checkbox" name="agree" value="yes" required>`)
	// With the tick it comes back ticked when something else is wrong.
	a = w.send(sending{name: "", words: "Agreed to."})
	w.says("a form without a name", a, http.StatusOK, noNameSentence)
	has(t, "the form that comes back", a.body, `name="agree" value="yes" required checked>`)
}

// No post is stored without its agreement: the agreement is written first,
// and if storage fails at any step, what was written before is taken back.
func TestNoPostWithoutItsAgreement(t *testing.T) {
	failure := farcast.ErrStorageUnavailable
	for name, breakIt := range map[string]func(w *world, id string){
		"the agreement": func(w *world, id string) { w.store.failAnyWrite(boardfile.AgreedDir, failure) },
		"the password":  func(w *world, id string) { w.store.failAnyWrite(boardfile.WriterDir, failure) },
		"the post":      func(w *world, id string) { w.store.failAnyWrite(boardfile.WaitingDir, failure) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.t = t
			stamp := w.stamp()
			breakIt(w, "")
			a := w.send(sending{name: "Ana", words: "Half a post?", stamp: stamp})
			w.says("the answer", a, http.StatusServiceUnavailable, notStoredSentence, "Half a post?")
			hasNot(t, "the answer", a.body, sentTitle, `type="password" autocomplete="new-password"`)
			if got := w.store.under(""); len(got) != 0 {
				t.Errorf("after storage failed at %s, %v is left", name, got)
			}
			// Nothing waits without an agreement at any moment: whatever was
			// written, the agreement came first.
			if wrote := w.store.written(); len(wrote) > 0 && !strings.HasPrefix(wrote[0], boardfile.AgreedDir) {
				t.Errorf("storage was written in the order %v", wrote)
			}
			// When storage answers again, the same form is taken.
			w.store.failAnyWrite("", nil)
			w.wayIn(w.send(sending{name: "Ana", words: "Half a post?", stamp: stamp}))
		})
	}
}

// ---- the table of the design's section 5, for writing ----

func TestTheFormWhenStorageDoesNotAnswer(t *testing.T) {
	for state, failure := range map[string]error{"locked": farcast.ErrStorageSealed, "out of reach": farcast.ErrStorageUnavailable} {
		t.Run(state, func(t *testing.T) {
			w := newWorld(t)
			w.t = t
			w.fill()
			who := w.known("Ana")
			stamp := w.stamp()
			w.page("/board/photos-for-five/", http.StatusOK)

			// Storage stops answering while somebody is writing. Their text
			// comes back in the page.
			w.store.fail(failure)
			for _, s := range []sending{
				{name: "Bo", words: "Written while it locked.", stamp: stamp},
				{name: "Ana", words: "Written while it locked.", username: who.username, password: who.password, stamp: stamp},
			} {
				a := w.send(s)
				w.says("a form", a, http.StatusServiceUnavailable, notStoredSentence, "Written while it locked.")
				if a.header.Get("Retry-After") == "" {
					t.Error("the answer does not say when to try again")
				}
			}
			w.says("taking back", w.send(sending{do: doBack, username: who.username, password: who.password, day: today}), http.StatusServiceUnavailable, notStoredSentence)
			w.says("blocking", w.send(sending{do: doBlock, username: who.username, password: who.password}), http.StatusServiceUnavailable, notStoredSentence)

			// From the next look on the form is closed, and says why. What
			// the program read before is still shown.
			w.clock.pass(lookEvery)
			sentence := closedLockedSentence
			if state != "locked" {
				sentence = closedAwaySentence
			}
			talk := w.page("/board/photos-for-five/", http.StatusOK)
			has(t, "the conversation", talk, "We are five", closedHeading, sentence)
			hasNot(t, "the conversation", talk, "<form", "<textarea")
			form := w.get(writeAt)
			w.says("the form's page", form, http.StatusServiceUnavailable, closedHeading, sentence)
			hasNot(t, "the form's page", form.body, "<form", nobodyHeading)

			// And after a restart too.
			fresh := newWorld(t)
			fresh.store.fail(failure)
			form = fresh.get(writeAt)
			fresh.says("the form's page after a restart", form, http.StatusServiceUnavailable, closedHeading, sentence)
			hasNot(t, "the form's page after a restart", form.body, "<form")

			// When storage answers again, so does the form.
			w.store.fail(nil)
			w.clock.pass(lookAfterFailure)
			has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "<form", addHeading)
		})
	}
}

func TestALimitClosesTheForm(t *testing.T) {
	w := newWorld(t)
	w.fill()
	ana := w.known("Ana")
	w.site.board.limits = limits{waiting: 4, waitingNew: 2, day: 100, dayNew: 100, shown: 100}

	// New people cannot take the places kept for those who have a post on
	// the board: two of the four are theirs, and no more.
	w.begin("New one", "One.", "")
	w.begin("New two", "Two.", "")
	a := w.send(sending{name: "New three", words: "Three."})
	w.says("a third new post", a, http.StatusOK, waitingFullForNew, "Three.")
	// The form says so to whoever opens it, and stays open for the others.
	w.clock.pass(lookEvery)
	form := w.page(writeAt, http.StatusOK)
	has(t, "the form", form, closedToNewHeading, htmlText(waitingFullForNew), "<form")
	w.says("a post of somebody with one on the board", w.send(sending{name: "Ana", words: "Mine.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)
	bo := w.other("Bo", "first-posts")
	w.says("another", w.send(sending{name: "Bo", words: "Mine too.", username: bo.username, password: bo.password}), http.StatusOK, sentTitle)

	// Four wait. Now the form is closed to everybody, with the reason.
	cy := w.other("Cy", "first-posts")
	w.says("a fifth post", w.send(sending{name: "Cy", words: "Too many.", username: cy.username, password: cy.password}), http.StatusOK, waitingFullSentence, "Too many.")
	w.clock.pass(lookEvery)
	form = w.page(writeAt, http.StatusOK)
	has(t, "the form's page", form, closedHeading, htmlText(waitingFullSentence))
	hasNot(t, "the form's page", form, "<form")
	list := w.page("/board/", http.StatusOK)
	has(t, "the list", list, "Photos for five", closedHeading)
	hasNot(t, "the list", list, beginAsk)
}

func TestTheOtherLimits(t *testing.T) {
	roomy := limits{waiting: 100, waitingNew: 100, day: 100, dayNew: 100, shown: 100}

	// As many posts as the board takes in a day, whoever sent them and
	// wherever they lie by now.
	w := newWorld(t)
	ana := w.known("Ana")
	w.site.board.limits = roomy
	w.site.board.limits.day = 3
	bo := w.begin("Bo", "One today.", "")
	w.begin("Cy", "Two today.", "")
	w.takeBack(bo)
	w.begin("Dee", "Three today.", "")
	w.says("a fourth post that day, by somebody new", w.send(sending{name: "Eve", words: "Four."}), http.StatusOK, dayFullSentence, "Four.")
	w.says("a fourth post that day, by somebody with a post", w.send(sending{name: "Ana", words: "Four.", username: ana.username, password: ana.password}), http.StatusOK, dayFullSentence)
	w.clock.pass(lookEvery)
	hasNot(t, "the form's page", w.page(writeAt, http.StatusOK), "<form")
	w.nextDay()
	w.says("the next day", w.send(sending{name: "Ana", words: "Four.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)

	// As many new people as it takes in a day. The others go on writing.
	w = newWorld(t)
	ana = w.known("Ana")
	w.site.board.limits = roomy
	w.site.board.limits.dayNew = 2
	w.begin("Bo", "One new today.", "")
	gone := w.begin("Cy", "Two new today.", "")
	// A place that somebody new used today stays used, whatever became of
	// their post: or a flood could be sent, thrown away and sent again.
	w.store.remove(boardfile.WaitingDir + "new/" + w.todayIs() + "-" + gone.mark)
	w.store.remove(boardfile.AgreedDir + w.todayIs() + "-" + gone.mark)
	w.says("a third new one that day", w.send(sending{name: "Dee", words: "Three."}), http.StatusOK, dayFullForNew, "Three.")
	w.says("somebody with a post", w.send(sending{name: "Ana", words: "Not new.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)
	w.clock.pass(lookEvery)
	has(t, "the form's page", w.page(writeAt, http.StatusOK), "<form", closedToNewHeading, htmlText(dayFullForNew))
	w.nextDay()
	w.begin("Dee", "Three.", "")

	// As many posts as the board holds.
	w = newWorld(t)
	w.fill()
	ana = w.known("Ana")
	w.site.board.limits = roomy
	w.site.board.limits.shown = 6
	w.says("somebody new at a full board", w.send(sending{name: "Bo", words: "Room?"}), http.StatusOK, boardFullSentence, "Room?")
	w.says("somebody with a post at a full board", w.send(sending{name: "Ana", words: "Room?", username: ana.username, password: ana.password}), http.StatusOK, boardFullSentence)
	w.site.board.limits.shown = 7
	w.begin("Bo", "Room?", "")
}

// other makes one more writer with a post on the board, on the same day.
func (w *world) other(name, title string) way {
	w.t.Helper()
	keep := w.site.board.limits
	w.site.board.limits = firstGuesses
	defer func() { w.site.board.limits = keep }()
	who := w.wayIn(w.send(sending{name: name, words: "A first post by " + name + "."}))
	w.letThrough(w.todayIs()+"-"+who.mark, title)
	// The first post was sent today, so today's place is used. A test that
	// goes on today writes under a second mark of the same writer's day:
	// it moves the first post to the day before instead.
	old := boardfile.ShownDir + title + "/" + w.todayIs() + "-" + who.mark
	text, _ := w.store.get(old)
	w.store.remove(old)
	w.store.remove(boardfile.AgreedDir + w.todayIs() + "-" + who.mark)
	w.store.put(boardfile.ShownDir+title+"/2027-01-30-"+who.mark, text)
	return who
}

// takeBack takes back the post that a writer sent today.
func (w *world) takeBack(who way) {
	w.t.Helper()
	w.takeBackOf(who, w.todayIs())
}

func (w *world) takeBackOf(who way, day string) {
	w.t.Helper()
	w.says("taking back", w.send(sending{do: doBack, username: who.username, password: who.password, day: day}), http.StatusOK, goneTitle)
}

// ---- the four ways against a flood ----

// A. The public door says that too many forms came from one address. The
// board then takes posts only from people who have one on it. Taking back,
// blocking and saving a password go on for everybody.
func TestTooManyFromOneAddress(t *testing.T) {
	w := newWorld(t)
	ana := w.known("Ana")
	bo := w.begin("Bo", "Bo's first post, sent before the address was full.", "")
	limit := []string{tooManyHeader, "limit"}

	a := w.send(sending{name: "Cy", words: "My first post.", header: limit})
	w.says("somebody new", a, http.StatusOK, tooManySentence, "My first post.")
	// Bo has a password and no post on the board yet: still new.
	sent := w.todayIs()
	w.nextDay()
	w.takeBackOf(bo, sent)
	a = w.send(sending{name: "Bo", words: "Bo again.", username: bo.username, password: bo.password, header: limit})
	w.says("somebody new who has a password", a, http.StatusOK, tooManySentence)

	w.says("somebody with a post on the board", w.send(sending{name: "Ana", words: "From the same address.", username: ana.username, password: ana.password, header: limit}), http.StatusOK, sentTitle)
	w.says("saving a password", w.send(sending{do: doKeep, username: bo.username, password: bo.password, header: limit}), http.StatusOK, keptTitle)
	w.says("taking back", w.send(sending{do: doBack, username: ana.username, password: ana.password, day: w.todayIs(), header: limit}), http.StatusOK, goneTitle)
	w.says("blocking", w.send(sending{do: doBlock, username: bo.username, password: bo.password, header: limit}), http.StatusOK, blockedTitle)

	// When the door could not ask, it says so, and the board does not say
	// "tomorrow". Anything else it might say is read as that: a sign nobody
	// understands never opens the form wider.
	for _, sign := range []string{"unknown", "yes", "LIMIT", "limit, unknown"} {
		a = w.send(sending{name: "Dee", words: "My first post.", header: []string{tooManyHeader, sign}})
		w.says("the sign "+sign, a, http.StatusOK, tooManyUnknown, "My first post.")
		hasNot(t, "the answer to the sign "+sign, a.body, "tomorrow")
	}
	if got := w.store.under(boardfile.WaitingDir + "new/"); len(got) != 0 {
		t.Errorf("%v waits from new people", got)
	}
}

// B. Somebody new has one try. C. They wait in a pile of their own.
func TestNewPeopleHaveOneTryAndAPileOfTheirOwn(t *testing.T) {
	w := newWorld(t)
	ana := w.known("Ana")
	bo := w.begin("Bo", "Bo's first.", "")
	w.send(sending{name: "Ana", words: "Ana's second.", username: ana.username, password: ana.password})

	day := w.todayIs()
	if got, want := w.store.under(boardfile.WaitingDir), []string{"known/" + day + "-" + ana.mark, "new/" + day + "-" + bo.mark}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("what waits is %v, want %v", got, want)
	}
	w.nextDay()
	w.says("a second try", w.send(sending{name: "Bo", words: "Bo's second.", username: bo.username, password: bo.password}), http.StatusOK, oneTrySentence)
	// Somebody whose only post on the board is gone is new again.
	w.letThrough(day+"-"+ana.mark, "first-posts")
	for _, id := range []string{"2027-02-01-" + ana.mark, day + "-" + ana.mark} {
		w.store.put(boardfile.GoneDir+id, "day: 2027-02-03\nreason: removed\ntitle: first-posts\n")
	}
	w.says("after their posts were removed", w.send(sending{name: "Ana", words: "Ana's third.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)
	if _, ok := w.store.get(boardfile.WaitingDir + "new/" + w.todayIs() + "-" + ana.mark); !ok {
		t.Errorf("it waits in %v, want among the new people", w.store.under(boardfile.WaitingDir))
	}
}

// D. The owner closes the form to new people, with one small object.
func TestTheSwitchThatClosesTheFormToNewPeople(t *testing.T) {
	w := newWorld(t)
	w.fill()
	ana := w.known("Ana")
	has(t, "the form", w.page(writeAt, http.StatusOK), "<form")
	hasNot(t, "the form", w.page(writeAt, http.StatusOK), closedToNewHeading)

	w.store.put(boardfile.ClosedToNew, "")
	// A form is decided by storage as it is now.
	a := w.send(sending{name: "Bo", words: "My first post."})
	w.says("somebody new", a, http.StatusOK, closedToNewSentence, "My first post.")
	w.says("somebody with a post on the board", w.send(sending{name: "Ana", words: "Still open to me.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)
	// The pages follow within five minutes, and keep the form for the others.
	w.clock.pass(lookEvery)
	for _, at := range []string{writeAt, "/board/photos-for-five/"} {
		page := w.page(at, http.StatusOK)
		has(t, at, page, closedToNewHeading, htmlText(closedToNewSentence), "<form")
	}
	has(t, "the list", w.page("/board/", http.StatusOK), closedToNewHeading, beginAsk)

	w.store.remove(boardfile.ClosedToNew)
	w.wayIn(w.send(sending{name: "Bo", words: "My first post."}))
}

// Against simple programs that fill in every form they find: a field that
// people do not see and that must stay empty, and a time in the form.
func TestAgainstSimplePrograms(t *testing.T) {
	w := newWorld(t)
	a := w.send(sending{name: "Ana", words: "Filled by a program.", fields: []string{"empty", "https://example.com"}})
	w.says("a form with the hidden field filled", a, http.StatusOK, trapSentence, "Filled by a program.")
	has(t, "the form", w.page(writeAt, http.StatusOK), `<p hidden><label>Leave this field empty <input type="text" name="empty" tabindex="-1" autocomplete="off"></label></p>`)

	a = w.send(sending{name: "Ana", words: "Sent at once.", atOnce: true})
	w.says("a form sent at once", a, http.StatusOK, fastSentence, "Sent at once.")
	// The form that came back was read already: it can be sent at once.
	again := stampField.FindStringSubmatch(a.body)[1]
	w.wayIn(w.send(sending{name: "Ana", words: "Sent at once.", stamp: again, atOnce: true}))

	// A form that was open for more than a day, one from another copy of the
	// program, and one with no number or a made-up one.
	old := w.stamp()
	w.clock.pass(tooOld + time.Minute)
	// Another copy made its number at this very moment: only the key tells.
	otherCopy := newWorld(t).site.stamps.make(w.clock.now(), false)
	changed := []byte(w.stamp())
	changed[20] ^= 1
	for name, stamp := range map[string]string{"old": old, "another copy's": otherCopy, "a changed": string(changed),
		"made-up": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "no": "x"} {
		a = w.send(sending{name: "Bo", words: "Open for long.", stamp: stamp})
		w.says("a form with "+name+" number", a, http.StatusOK, staleSentence, "Open for long.")
	}
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 {
		t.Errorf("%v waits, want the one post that was sent again", got)
	}
}

// ---- the waits ----

func TestAWriterWhoMustWait(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	send := func() answer {
		return w.send(sending{name: "Ana", words: "May I?", username: who.username, password: who.password})
	}
	// The owner gives a day. The latest counts.
	w.store.put(boardfile.QuietDir+who.mark+"/2027-02-05", "")
	w.store.put(boardfile.QuietDir+who.mark+"/2027-02-03", "")
	w.says("while they must wait", send(), http.StatusOK, "You may write here again from 5 February 2027.", "May I?")
	// Somebody else is not held by it.
	w.says("somebody else", w.send(sending{name: "Bo", words: "I may."}), http.StatusOK, sentTitle)
	// It holds on the day before, and ends by itself on the day.
	now := w.clock.now()
	w.clock.pass(time.Date(2027, 2, 4, 23, 50, 0, 0, time.UTC).Sub(now))
	w.says("the evening before", send(), http.StatusOK, "5 February 2027")
	w.clock.pass(20 * time.Minute)
	w.says("on the day", send(), http.StatusOK, sentTitle)
	// To end a wait early, the owner deletes the object. For good is a day
	// that never comes.
	w.store.put(boardfile.QuietDir+who.mark+"/9999-12-31", "")
	w.nextDay()
	a := send()
	w.says("for good", a, http.StatusOK, quietForGoodSentence)
	hasNot(t, "the answer", a.body, "9999")
	w.store.remove(boardfile.QuietDir + who.mark + "/9999-12-31")
	w.says("after the owner ended it", send(), http.StatusOK, sentTitle)
	// Taking back goes on while a writer must wait.
	w.store.put(boardfile.QuietDir+who.mark+"/2030-01-01", "")
	w.takeBack(who)
}

// ---- blocking ----

func TestABlockedPasswordCanNeitherWriteNorTakeBack(t *testing.T) {
	w := newWorld(t)
	who := w.known("Ana")
	w.says("writing", w.send(sending{name: "Ana", words: "Before the block.", username: who.username, password: who.password}), http.StatusOK, sentTitle)

	// Nobody blocks it without the password, and nobody learns anything
	// about the mark by trying.
	stranger := sending{do: doBlock, username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"}
	nobody := sending{do: doBlock, username: "nobody-zzzzzz", password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"}
	if a, b := w.send(stranger), w.send(nobody); between(a.body) != strings.ReplaceAll(between(b.body), "nobody-zzzzzz", who.username) {
		t.Error("a stranger is told something about a mark that is somebody's")
	}
	w.says("a stranger", w.send(stranger), http.StatusOK, unknownSentence)

	// Its writer blocks it, alone and at once.
	page := w.page(writeAt+"?do=block", http.StatusOK)
	has(t, "the page", page, blockTitle, htmlText(blockLead), `<input type="hidden" name="do" value="block">`, `autocomplete="current-password"`)
	w.says("blocking", w.send(sending{do: doBlock, username: who.username, password: who.password}), http.StatusOK, blockedTitle, blockedLead)
	notes := w.store.under(boardfile.WriterDir + who.mark + "/")
	if len(notes) != 2 {
		t.Fatalf("the mark has the notes %v, want the fingerprint and the block", notes)
	}
	if last, _ := w.store.get(boardfile.WriterDir + who.mark + "/" + notes[1]); last != "blocked: yes\n" {
		t.Errorf("the latest note is %q", last)
	}

	// From then on nobody can write or take back with it. That is final.
	w.nextDay()
	w.says("writing", w.send(sending{name: "Ana", words: "After the block.", username: who.username, password: who.password}), http.StatusOK, blockedSentence, "After the block.")
	w.says("taking back", w.send(sending{do: doBack, username: who.username, password: who.password, day: "2027-02-02"}), http.StatusOK, blockedSentence)
	w.says("saving it", w.send(sending{do: doKeep, username: who.username, password: who.password}), http.StatusOK, notOursSentence)
	w.says("blocking it again", w.send(sending{do: doBlock, username: who.username, password: who.password}), http.StatusOK, blockedTitle)
	if n := len(w.store.under(boardfile.WriterDir + who.mark + "/")); n != 2 {
		t.Errorf("the mark has %d notes", n)
	}
	if got := w.store.under(boardfile.WaitingDir); len(got) != 1 || !strings.HasSuffix(got[0], "2027-02-02-"+who.mark) {
		t.Errorf("%v waits, want the post from before the block", got)
	}
	// A stranger still learns nothing, not even that it was blocked.
	w.says("a stranger", w.send(sending{name: "X", words: "Y", username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"}), http.StatusOK, unknownSentence)
	// The old posts stay, and the writer begins as somebody new.
	if _, ok := w.store.get(boardfile.ShownDir + "first-posts/" + today + "-" + who.mark); !ok {
		t.Error("the post from before is gone")
	}
	if again := w.begin("Ana", "As somebody new.", ""); again.mark == who.mark {
		t.Error("the new mark is the blocked one")
	}

	// A block is the latest note also when this machine's clock is behind.
	bo := w.begin("Bo", "Bo's.", "")
	w.clock.pass(-time.Hour)
	w.says("blocking with a clock that is behind", w.send(sending{do: doBlock, username: bo.username, password: bo.password}), http.StatusOK, blockedTitle)
	w.clock.pass(time.Hour)
	w.says("after it", w.send(sending{do: doKeep, username: bo.username, password: bo.password}), http.StatusOK, notOursSentence)
}

// ---- taking back ----

func TestTakingAPostBack(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.known("Ana")
	first := today + "-" + who.mark

	page := w.page(writeAt+"?do=back", http.StatusOK)
	has(t, "the page", page, backTitle, htmlText(backLead), `<input type="hidden" name="do" value="back">`, `type="date"`, `autocomplete="current-password"`)

	// A post that waits: the text is deleted, and no line stays, because
	// nobody could read it.
	w.send(sending{name: "Ana", words: "A post I regret.", to: "photos-for-five", username: who.username, password: who.password})
	second := tomorrow + "-" + who.mark
	// Not without the password, and not somebody else's post.
	other := w.begin("Bo", "Bo's post.", "")
	w.says("without the password", w.send(sending{do: doBack, username: who.username, password: other.password, day: tomorrow}), http.StatusOK, unknownSentence)
	w.says("with somebody else's password", w.send(sending{do: doBack, username: other.username, password: other.password, day: today}), http.StatusOK, noPostSentence)
	w.says("a day with no post", w.send(sending{do: doBack, username: who.username, password: who.password, day: "2027-01-12"}), http.StatusOK, noPostSentence)
	w.says("no day", w.send(sending{do: doBack, username: who.username, password: who.password}), http.StatusOK, noDaySentence)
	if _, ok := w.store.get(boardfile.WaitingDir + "known/" + second); !ok {
		t.Fatal("the post was taken back by somebody who may not")
	}
	// The board holds a writer to their own posts, whatever a form may say.
	canon, _ := boardfile.CanonPassword(who.password)
	if out := w.site.board.takeBack(t.Context(), w.clock.now(), who.mark, canon, tomorrow+"-"+other.mark); out.refusal != refNoPost {
		t.Errorf("a writer took back somebody else's post: %+v", out)
	}
	if _, ok := w.store.get(boardfile.WaitingDir + "new/" + tomorrow + "-" + other.mark); !ok {
		t.Fatal("somebody else's post is gone")
	}

	a := w.send(sending{do: doBack, username: who.username, password: who.password, day: tomorrow})
	w.says("taking back a post that waits", a, http.StatusOK, goneTitle, "The ideas in it stay free, as you agreed when you sent it.")
	if note, _ := w.store.get(boardfile.GoneDir + second); note != "day: 2027-02-02\nreason: taken-back\n" {
		t.Errorf("the note is %q", note)
	}
	if _, ok := w.store.get(boardfile.WaitingDir + "known/" + second); ok {
		t.Error("the text is still in storage")
	}
	// The agreement stays: removing a post is not taking back an idea.
	if _, ok := w.store.get(boardfile.AgreedDir + second); !ok {
		t.Error("the agreement went with the post")
	}
	// Twice is as good as once.
	w.says("taking it back again", w.send(sending{do: doBack, username: who.username, password: who.password, day: tomorrow}), http.StatusOK, goneTitle)

	// A post that is shown: the text is deleted from storage and from the
	// program's memory at once, and one line stays in its place.
	has(t, "the conversation before", w.page("/board/first-posts/", http.StatusOK), "A first post by Ana.")
	a = w.send(sending{do: doBack, username: who.username, password: who.password, day: today})
	w.says("taking back a post that is shown", a, http.StatusOK, goneTitle)
	talk := w.page("/board/first-posts/", http.StatusOK)
	has(t, "the conversation after", talk, takenBackSentence)
	hasNot(t, "the conversation after", talk, "A first post by Ana.")
	if note, _ := w.store.get(boardfile.GoneDir + first); note != "day: 2027-02-02\nreason: taken-back\ntitle: first-posts\n" {
		t.Errorf("the note is %q", note)
	}
	for _, key := range w.store.under("") {
		if text, _ := w.store.get(key); strings.Contains(text, "A first post by Ana.") || strings.Contains(text, "regret") {
			t.Errorf("%s still holds the text", key)
		}
	}
	w.site.board.mu.Lock()
	for key, p := range w.site.board.posts {
		if strings.Contains(p.Words, "A first post by Ana.") {
			t.Errorf("the program's memory still holds the text of %s", key)
		}
	}
	w.site.board.mu.Unlock()
	if _, ok := w.store.get(boardfile.AgreedDir + first); !ok {
		t.Error("the agreement went with the post")
	}
}

// The races of the design's section 5, which the names settle without a lock.
func TestTheRacesBetweenAWriterAndTheOwner(t *testing.T) {
	// Take back while letting through: the owner's helper has written the
	// post under shown, and the writer takes it back before the helper
	// deleted the one that waits. Both objects exist, and the post stays
	// hidden.
	w := newWorld(t)
	who := w.known("Ana")
	w.send(sending{name: "Ana", words: "Let through and taken back.", username: who.username, password: who.password})
	id := tomorrow + "-" + who.mark
	waiting, _ := w.store.get(boardfile.WaitingDir + "known/" + id)
	w.store.put(boardfile.ShownDir+"first-posts/"+id, strings.Replace(waiting, "title: \n", "title: first-posts\n", 1))
	w.takeBack(who)
	if _, ok := w.store.get(boardfile.GoneDir + id); !ok {
		t.Fatal("no note says that the post is gone")
	}
	// The helper finishes: it deletes what waited. Nothing changes.
	w.store.remove(boardfile.WaitingDir + "known/" + id)
	w.clock.pass(lookEvery)
	hasNot(t, "the conversation", w.page("/board/first-posts/", http.StatusOK), "Let through and taken back.")
	// The other order: the note is there, and then the helper writes shown.
	w.store.put(boardfile.ShownDir+"first-posts/"+id, strings.Replace(waiting, "title: \n", "title: first-posts\n", 1))
	w.clock.pass(lookEvery)
	hasNot(t, "the conversation", w.page("/board/first-posts/", http.StatusOK), "Let through and taken back.")

	// The helper stops between its two writes: the post is shown and still
	// waits. It is shown once, it uses one place, and it does not count as
	// waiting.
	w = newWorld(t)
	who = w.known("Ana")
	w.send(sending{name: "Ana", words: "Shown, and still waiting.", username: who.username, password: who.password})
	id = tomorrow + "-" + who.mark
	waiting, _ = w.store.get(boardfile.WaitingDir + "known/" + id)
	w.store.put(boardfile.ShownDir+"first-posts/"+id, strings.Replace(waiting, "title: \n", "title: first-posts\n", 1))
	w.clock.pass(lookEvery)
	if n := strings.Count(w.page("/board/first-posts/", http.StatusOK), "Shown, and still waiting."); n != 1 {
		t.Errorf("the post is shown %d times", n)
	}
	w.says("a second post that day", w.send(sending{name: "Ana", words: "One more.", username: who.username, password: who.password}), http.StatusOK, todaySentence)
	if v := w.site.board.lookNow(t.Context()); len(v.reading.index.waiting) != 0 || len(v.reading.index.hidden) != 1 {
		t.Errorf("the board counts %d posts as waiting and %d as left over", len(v.reading.index.waiting), len(v.reading.index.hidden))
	}
}

// ---- the form itself ----

func TestOnlyAFormOfThisSiteIsTaken(t *testing.T) {
	w := newWorld(t)
	w.fill()
	form := url.Values{"do": {doWrite}, "form": {w.stamp()}, "name": {"Ana"}, "words": {"A post."}, "agree": {"yes"}}.Encode()
	w.clock.pass(time.Minute)

	// POST at one address, and nowhere else.
	for _, at := range []string{"/", "/board/", "/board/photos-for-five/", "/board/write/", "/ideas/", "/board/form.css"} {
		a := w.post(at, form)
		if a.status != http.StatusMethodNotAllowed || a.header.Get("Allow") != "GET, HEAD" {
			t.Errorf("a form sent to %s: status %d, Allow %q", at, a.status, a.header.Get("Allow"))
		}
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		a := w.ask(method, writeAt)
		if a.status != http.StatusMethodNotAllowed || a.header.Get("Allow") != "GET, HEAD, POST" {
			t.Errorf("%s at the form's address: status %d, Allow %q", method, a.status, a.header.Get("Allow"))
		}
	}
	// An ordinary web form, and no other kind of body.
	for _, kind := range []string{"multipart/form-data; boundary=x", "application/json", "text/plain", ""} {
		if a := w.post(writeAt, form, "Content-Type", kind); a.status != http.StatusUnsupportedMediaType {
			t.Errorf("a body of the kind %q: status %d", kind, a.status)
		}
	}
	// From this site's own pages, as far as the browser says.
	for _, from := range [][]string{
		{"Origin", "https://evil.example"}, {"Origin", "null"}, {"Origin", "http://example.com.evil.example"},
		{"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"},
	} {
		if a := w.post(writeAt, form, from...); a.status != http.StatusForbidden {
			t.Errorf("a form with %v: status %d", from, a.status)
		}
	}
	// Not more than a form may hold, and not something that is no form.
	big := url.Values{"do": {doWrite}, "words": {strings.Repeat("w", maxForm)}}.Encode()
	if a := w.post(writeAt, big); a.status != http.StatusRequestEntityTooLarge {
		t.Errorf("a form over the limit: status %d", a.status)
	}
	if a := w.post(writeAt, "name=%zz"); a.status != http.StatusBadRequest {
		t.Errorf("a body that is no form: status %d", a.status)
	}
	if got := w.store.under(boardfile.WaitingDir); len(got) != 0 {
		t.Fatalf("%v was stored", got)
	}

	// The same form, sent as a browser sends it, is taken. A browser that
	// says nothing about where a form came from is one behind the public
	// door, which has asked already and passes neither header on.
	w.wayIn(w.post(writeAt, form, "Origin", "", "Sec-Fetch-Site", ""))
	form = url.Values{"do": {doWrite}, "form": {w.stamp()}, "name": {"Bo"}, "words": {"A post."}, "agree": {"yes"}}.Encode()
	w.clock.pass(time.Minute)
	w.wayIn(w.post(writeAt, form, "Sec-Fetch-Site", "same-origin"))

	// The form's address can be read, and its style is the program's own.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if a := w.ask(method, writeAt); a.status != http.StatusOK {
			t.Errorf("%s at the form's address: status %d", method, a.status)
		}
	}
	if a := w.get(writeAt + "/"); a.status != http.StatusMovedPermanently || a.header.Get("Location") != writeAt {
		t.Errorf("%s/ leads to %q with %d", writeAt, a.header.Get("Location"), a.status)
	}
	css := w.get(sheetAt)
	if css.status != http.StatusOK || !strings.HasPrefix(css.header.Get("Content-Type"), "text/css") || css.body != string(sheet) || css.header.Get("ETag") == "" {
		t.Errorf("the form's style: status %d, %q", css.status, css.header.Get("Content-Type"))
	}
	if a := w.ask(http.MethodGet, sheetAt, "If-None-Match", css.header.Get("ETag")); a.status != http.StatusNotModified {
		t.Errorf("the form's style, asked for again: status %d", a.status)
	}
}

func TestWhatAFormMayHold(t *testing.T) {
	w := newWorld(t)
	// 4,000 characters fit, in any script: 4,000 Cyrillic letters are 24 KB
	// as a form sends them, and 4,000 Chinese characters 36 KB.
	for i, letter := range []string{"w", "ж", "字", "😀"} {
		words := strings.Repeat(letter, boardfile.FormWords)
		who := w.wayIn(w.send(sending{name: "Writer " + twoDigits(i), words: words}))
		text, _ := w.store.get(boardfile.WaitingDir + "new/" + today + "-" + who.mark)
		if !strings.HasSuffix(text, "\n\n"+words+"\n") {
			t.Errorf("4,000 times %q did not arrive whole", letter)
		}
		a := w.send(sending{name: "Writer", words: words + letter})
		w.says("one more than fits", a, http.StatusOK, "Your post has 4001 characters, and 4,000 fit.")
		if !strings.Contains(a.body, words+letter+"</textarea>") {
			t.Error("the text did not come back whole")
		}
	}
	// A name has up to 40, and is one line.
	w.wayIn(w.send(sending{name: strings.Repeat("ñ", boardfile.FormName), words: "A long name."}))
	w.says("a name too long", w.send(sending{name: strings.Repeat("n", boardfile.FormName+1), words: "A longer name."}), http.StatusOK, longNameSentence)
	w.says("no name", w.send(sending{name: " \t\n ", words: "No name."}), http.StatusOK, noNameSentence)
	w.says("no words", w.send(sending{name: "Ana", words: " \r\n \t "}), http.StatusOK, noWordsSentence)
	who := w.wayIn(w.send(sending{name: "Two\r\nlines\x00 here", words: "A name on two lines."}))
	if text, _ := w.store.get(boardfile.WaitingDir + "new/" + today + "-" + who.mark); !strings.HasPrefix(text, "name: Two lines here\nmark: ") {
		t.Errorf("the name was stored as %q", text)
	}

	// The owner's name is nobody else's, however it is written.
	for _, name := range []string{"FarCast", "farcast", " Far Cast ", "F.a.r.C.a.s.t", "FARCAST!"} {
		w.says("the name "+name, w.send(sending{name: name, words: "As the owner."}), http.StatusOK, ownersNameSentence)
	}
	w.wayIn(w.send(sending{name: "FarCast fan", words: "Not the owner."}))

	// A post is added to a conversation that is there, or begins one.
	w.fill()
	a := w.send(sending{name: "Ana", words: "Into the void.", to: "never-was"})
	w.says("a conversation that is not there", a, http.StatusOK, conversationGone, "Into the void.")
	has(t, "the form that comes back", a.body, `<input type="hidden" name="to" value="">`)
	a = w.send(sending{name: "Ana", words: "Into the void.", to: "../../etc"})
	w.says("a conversation that cannot be one", a, http.StatusOK, conversationGone)
	if _, ok := w.store.get(boardfile.ShownDir + "write/x"); ok || boardfile.ValidTitle(boardfile.WriteTitle) {
		t.Error("a conversation can have the form's own address")
	}
}

func TestHostileTextThroughTheForm(t *testing.T) {
	w := newWorld(t)
	hostile := `"><script>alert(1)</script><img src=x onerror=alert(2)> </textarea><form action="https://evil.example/">` + "\u202e\x00"
	// It comes back as text, in the field and in the box.
	a := w.send(sending{name: hostile[:30], words: hostile, username: hostile, to: hostile, untick: true})
	for _, no := range []string{"<script>alert", "<img src=x", `action="https://evil.example/"`, "\u202e", "\x00", `value=""><script>`} {
		if strings.Contains(between(a.body), no) {
			t.Errorf("the form that comes back holds %q", no)
		}
	}
	if n := strings.Count(a.body, "<form"); n != 1 {
		t.Errorf("the page has %d forms", n)
	}
	has(t, "the form that comes back", a.body, "&lt;script&gt;alert(1)&lt;/script&gt;")
	// Stored as plain text, and shown as text once it was let through.
	who := w.wayIn(w.send(sending{name: `<b>Ana</b>`, words: hostile}))
	id := today + "-" + who.mark
	text, _ := w.store.get(boardfile.WaitingDir + "new/" + id)
	hasNot(t, "the stored post", text, "\u202e", "\x00", "\r")
	w.letThrough(id, "hostile")
	w.clock.pass(lookEvery)
	page := w.page("/board/hostile/", http.StatusOK)
	has(t, "the conversation", page, "<bdi>&lt;b&gt;Ana&lt;/b&gt;</bdi>", "&lt;script&gt;alert(1)&lt;/script&gt;")
	hasNot(t, "the conversation", readPart(body(t, page)), "<script", "<img", "<form", "<b>")
	// What a form says of its writer is never put into a header's line.
	a = w.send(sending{name: "Ana\r\nSet-Cookie: x=1", words: "A post."})
	if a.header.Get("Set-Cookie") != "" {
		t.Error("a form set a cookie")
	}
}

func TestNothingOfAFormReachesTheLog(t *testing.T) {
	var log safeBuffer
	restore := farcast.SetLogWriter(&log)
	defer restore()

	const (
		name  = "Xanthippe-Of-Nowhere"
		words = "the-sentence-nobody-else-would-write"
	)
	w := newWorld(t)
	w.site.board.tidies = true
	who := w.begin(name, words, "")
	secrets := []string{name, words, who.username, who.password, who.mark, strings.ToLower(name), "AAAAAA-BBBBBB"}
	w.send(sending{do: doKeep, username: who.username, password: who.password})
	w.send(sending{do: doKeep, username: who.username, password: "AAAAAA-BBBBBB-CCCCCC-DDDDDD"})
	w.send(sending{name: name, words: words, username: who.username, password: "AAAAAA-BBBBBB-CCCCCC-DDDDDD"})
	w.letThrough(today+"-"+who.mark, "a-title-of-its-own")
	w.nextDay()
	w.send(sending{name: name, words: words, username: who.username, password: who.password})
	w.send(sending{name: name, words: words, untick: true})
	w.send(sending{name: name, words: words, header: []string{tooManyHeader, "limit"}})
	// Every failure of storage, at every form.
	for _, failure := range []error{farcast.ErrStorageSealed, farcast.ErrStorageUnavailable, farcast.ErrIntegrity, farcast.ErrPermission} {
		stamp := w.stamp()
		w.store.fail(failure)
		w.send(sending{name: name, words: words, stamp: stamp})
		w.send(sending{name: name, words: words, username: who.username, password: who.password, stamp: stamp})
		w.send(sending{do: doBack, username: who.username, password: who.password, day: today})
		w.send(sending{do: doBlock, username: who.username, password: who.password})
		w.send(sending{do: doKeep, username: who.username, password: who.password})
		w.store.fail(nil)
		w.clock.pass(lookEvery)
		w.get("/board/")
	}
	w.store.failDelete(boardfile.ShownDir+"a-title-of-its-own/"+today+"-"+who.mark, farcast.ErrStorageUnavailable)
	w.send(sending{do: doBack, username: who.username, password: who.password, day: today})
	w.send(sending{do: doBack, username: who.username, password: who.password, day: tomorrow})
	w.send(sending{do: doBlock, username: who.username, password: who.password})
	w.site.board.tidy(w.site.board.lookNow(t.Context()).reading)

	out := log.String()
	if !strings.Contains(out, "the board was read") || !strings.Contains(out, "did not answer a form") {
		t.Fatalf("the log does not hold what the test expects it to:\n%s", out)
	}
	for _, secret := range append(secrets, "a-title-of-its-own", today+"-"+who.mark, "board/", "agreed/") {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
	}
}

// What a browser is told about the form's pages.
func TestWhatABrowserIsToldAboutTheForm(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.begin("Ana", "A post.", "")
	for name, a := range map[string]answer{
		"the form":           w.get(writeAt),
		"taking back":        w.get(writeAt + "?do=back"),
		"blocking":           w.get(writeAt + "?do=block"),
		"a conversation":     w.get("/board/photos-for-five/"),
		"the answer to one":  w.send(sending{name: "Bo", words: "A post."}),
		"a form that failed": w.send(sending{name: "", words: ""}),
		"saving":             w.send(sending{do: doKeep, username: who.username, password: who.password}),
	} {
		h := a.header
		if h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s may be kept: %q", name, h.Get("Cache-Control"))
		}
		// A form may be sent to this site alone, and no script runs.
		if got := h.Get("Content-Security-Policy"); got != boardPolicy || !strings.Contains(got, "form-action 'self'") || !strings.Contains(got, "default-src 'none'") {
			t.Errorf("%s: the policy is %q", name, got)
		}
		// Not no-referrer: a browser then sends "Origin: null" with a form,
		// and the public door refuses it.
		if h.Get("Referrer-Policy") != "same-origin" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: Referrer-Policy %q, X-Content-Type-Options %q", name, h.Get("Referrer-Policy"), h.Get("X-Content-Type-Options"))
		}
		if h.Get("Set-Cookie") != "" {
			t.Errorf("%s sets a cookie", name)
		}
		if strings.Count(a.body, "<form") > 1 || strings.Contains(a.body, "<script") || strings.Contains(a.body, " style=") {
			t.Errorf("%s holds more than one form, a script or a style", name)
		}
		for _, m := range regexp.MustCompile(`<form[^>]*>`).FindAllString(a.body, -1) {
			if m != `<form class="pane board-form" method="post" action="/board/write">` {
				t.Errorf("%s holds the form %q", name, m)
			}
		}
	}
	// A page the builder wrote lets no form be sent anywhere.
	if got := w.get("/ideas/").header.Get("Content-Security-Policy"); got != policy || !strings.Contains(got, "form-action 'none'") {
		t.Errorf("a finished page: the policy is %q", got)
	}
	// The password is never part of an address: nothing of a form is read
	// from one.
	a := w.post(writeAt+"?do=keep&username="+who.username+"&password="+who.password, "do=keep")
	w.says("a password in the address", a, http.StatusOK, notOursSentence)
	// No page counts, ranks or lists a person's posts, also not for the
	// person: taking back asks for a day, and shows nothing.
	back := w.send(sending{do: doBack, username: who.username, password: who.password, day: "2020-01-01"})
	hasNot(t, "the page of somebody who may take back", between(back.body), today, "A post.", "posts of yours")
}

// The whole of the form, over a folder that stands in for storage, as it is
// tried on a machine that is no FarCast.
func TestTheFormOverAFolder(t *testing.T) {
	dir := t.TempDir()
	w := newWorld(t)
	w.site.board.store, w.site.board.prefix = folder{dir: dir}, ""
	who := w.begin("Ana", "Into a folder.", "")
	f := folder{dir: dir}
	keys, err := f.List(t.Context(), "")
	if err != nil || len(keys) != 3 {
		t.Fatalf("the folder holds %v, %v", keys, err)
	}
	sort.Strings(keys)
	data, _ := f.Read(t.Context(), boardfile.WaitingDir+"new/"+today+"-"+who.mark)
	if !bytes.HasSuffix(data, []byte("\n\nInto a folder.\n")) {
		t.Errorf("the post in the folder is %q", data)
	}
	w.says("taking back", w.send(sending{do: doBack, username: who.username, password: who.password, day: today}), http.StatusOK, goneTitle)
	if _, err := f.Read(t.Context(), boardfile.WaitingDir+"new/"+today+"-"+who.mark); err == nil {
		t.Error("the text is still in the folder")
	}
	// A folder that is locked takes nothing.
	write(t, dir+"/"+lockedMark, "")
	w.says("writing into a locked folder", w.send(sending{name: "Bo", words: "Locked."}), http.StatusServiceUnavailable, notStoredSentence)
}

// ---- what an independent review found, each as a test ----

// A writer takes a post back while it waits, and the owner, who fetched it
// before and is still reading, lets it through after that. Nothing of the
// post becomes public: no text, no line, and no conversation under a title
// made of its first words. The text that reached storage is deleted.
func TestTakenBackWhileTheOwnerWasStillReading(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.begin("Ana", "My secret first words, and the rest of it.", "")
	id := today + "-" + who.mark
	fetched, _ := w.store.get(boardfile.WaitingDir + "new/" + id)

	w.takeBack(who)
	if note, _ := w.store.get(boardfile.GoneDir + id); note != "day: 2027-02-01\nreason: taken-back\n" {
		t.Fatalf("the note is %q", note)
	}
	// The helper uploads what it fetched, under the title it offered.
	shown := boardfile.ShownDir + "my-secret-first-words-and/" + id
	w.store.put(shown, strings.Replace(fetched, "title: \n", "title: my-secret-first-words-and\n", 1))

	w.clock.pass(lookEvery)
	list := w.page("/board/", http.StatusOK)
	hasNot(t, "the list", list, "secret", "My secret first words")
	w.page("/board/my-secret-first-words-and/", http.StatusNotFound)
	for _, title := range []string{"photos-for-five", "a-cheaper-night", "keys-on-a-second-mac"} {
		hasNot(t, title, w.page("/board/"+title+"/", http.StatusOK), "secret", takenBackSentence)
	}
	// Its writer is not known by it, and its day's place is still used.
	if v := w.site.board.lookNow(t.Context()); v.reading.index.known(who.mark) || len(v.reading.index.shown) != 5 {
		t.Error("a post that was taken back counts as one on the board")
	}
	w.tidyNow()
	w.there("the text that was put on the board after it was taken back", shown, false)
	w.there("its note", boardfile.GoneDir+id, true)
	for _, key := range w.store.under("") {
		if text, _ := w.store.get(key); strings.Contains(text, "secret") {
			t.Errorf("%s still holds the text", key)
		}
	}
	// And the note is never deleted while the text is there: it is what
	// hides the post.
	w.store.put(shown, strings.Replace(fetched, "title: \n", "title: my-secret-first-words-and\n", 1))
	w.store.failDelete(shown, farcast.ErrStorageUnavailable)
	w.clock.pass(40 * 24 * time.Hour)
	w.tidyNow()
	w.there("the note, while the text cannot be deleted", boardfile.GoneDir+id, true)
	hasNot(t, "the list, forty days on", w.page("/board/", http.StatusOK), "secret")
}

// The places for new people are used by whoever writes without a post on
// the board, also by a mark from an earlier day whose post is taken back at
// once. Otherwise marks saved up over days could fill a day's posts, with
// nothing ever waiting for the owner to see, and shut out everybody.
func TestSavedUpMarksDoNotGetRoundTheLimitForNewPeople(t *testing.T) {
	w := newWorld(t)
	ana := w.known("Ana")
	var saved []way
	for _, name := range []string{"One", "Two", "Three"} {
		who := w.begin(name, "A first post by "+name+".", "")
		w.takeBack(who)
		saved = append(saved, who)
	}
	w.nextDay()
	w.site.board.limits = limits{waiting: 100, waitingNew: 100, day: 100, dayNew: 2, shown: 100}
	for _, who := range saved[:2] {
		w.says("a saved-up mark", w.send(sending{name: "Again", words: "And gone at once.", username: who.username, password: who.password}), http.StatusOK, sentTitle)
		w.takeBack(who)
	}
	if got := w.store.under(boardfile.WaitingDir); len(got) != 0 {
		t.Fatalf("%v waits", got)
	}
	w.says("a third saved-up mark", w.send(sending{name: "Again", words: "And gone at once.", username: saved[2].username, password: saved[2].password}), http.StatusOK, dayFullForNew)
	w.says("somebody new", w.send(sending{name: "New", words: "No room for me."}), http.StatusOK, dayFullForNew)
	// The others go on writing.
	w.says("somebody with a post on the board", w.send(sending{name: "Ana", words: "Room for me.", username: ana.username, password: ana.password}), http.StatusOK, sentTitle)
}

// Storage takes an object and reports a failure all the same, when its
// answer comes too late. No post may stay without its agreement then.
func TestAWriteThatLandsAndReportsAFailure(t *testing.T) {
	late := farcast.ErrStorageUnavailable
	// The post itself lands. It is deleted again, and then what came before it.
	w := newWorld(t)
	w.store.landButFail(boardfile.WaitingDir, late)
	w.says("the answer", w.send(sending{name: "Ana", words: "Did it arrive?"}), http.StatusServiceUnavailable, notStoredSentence, "Did it arrive?")
	if got := w.store.under(""); len(got) != 0 {
		t.Errorf("%v is left", got)
	}
	// It lands and cannot be deleted either. Then the post is there, and its
	// agreement stays with it.
	w = newWorld(t)
	w.store.landButFail(boardfile.WaitingDir, late)
	w.store.after = func(what, key string) {
		if what == "write" && strings.HasPrefix(key, boardfile.WaitingDir) {
			w.store.deletes[own+key] = late // the store's lock is held here
		}
	}
	w.says("the answer", w.send(sending{name: "Ana", words: "Did it arrive?"}), http.StatusServiceUnavailable, notStoredSentence)
	waiting, agreed := w.store.under(boardfile.WaitingDir), w.store.under(boardfile.AgreedDir)
	if len(waiting) != 1 || len(agreed) != 1 || "new/"+agreed[0] != waiting[0] {
		t.Errorf("what waits is %v, and what was agreed to %v: a post is without its agreement", waiting, agreed)
	}
	// The same for the password's note: it lands, and the agreement goes
	// only if the note went.
	w = newWorld(t)
	w.store.landButFail(boardfile.WriterDir, late)
	w.says("the answer", w.send(sending{name: "Ana", words: "Did it arrive?"}), http.StatusServiceUnavailable, notStoredSentence)
	if got := w.store.under(""); len(got) != 0 {
		t.Errorf("%v is left", got)
	}
}

// What can be refused without reading the whole board is refused first: a
// made-up username and password, and somebody new from an address that sent
// too many. Such forms can come fast, and must not make everybody wait.
func TestAFormThatCanBeRefusedCheaplyIs(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.known("Ana")
	w.page("/board/", http.StatusOK)
	board := w.store.timesListedAt(boardfile.BoardDir)
	all := w.store.timesListed()

	// Somebody new, with the door's sign: storage is not asked at all.
	for _, sign := range []string{"limit", "unknown"} {
		a := w.send(sending{name: "New", words: "From a full address.", header: []string{tooManyHeader, sign}})
		w.says("somebody new with the sign "+sign, a, http.StatusOK, "network")
	}
	if n := w.store.timesListed(); n != all {
		t.Errorf("storage was listed %d times for forms that the door's sign refuses", n-all)
	}
	// A username and password that are nobody's: the notes of that one mark
	// are asked for, and nothing else.
	for _, s := range []sending{
		{name: "X", words: "Y", username: "nobody-zzzzzz", password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
		{name: "X", words: "Y", username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
		{do: doBack, username: "nobody-zzzzzz", password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA", day: today},
		{do: doBack, username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA", day: today},
		{do: doBlock, username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
		{do: doKeep, username: who.username, password: "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
	} {
		w.send(s)
	}
	if n := w.store.timesListedAt(boardfile.BoardDir); n != board {
		t.Errorf("the whole board was listed %d times for forms with a wrong password", n-board)
	}
	// With the right one the board is read, once for each form.
	w.says("the right password", w.send(sending{name: "Ana", words: "Mine.", username: who.username, password: who.password}), http.StatusOK, sentTitle)
	if n := w.store.timesListedAt(boardfile.BoardDir); n != board+1 {
		t.Errorf("the board was listed %d times for one form", n-board)
	}

	// A password that is blocked while the board is being read is blocked:
	// the note that came in between counts.
	bo := w.known("Bo")
	w.store.after = nil
	blocked := false
	w.store.mu.Lock()
	w.store.lists[own+boardfile.BoardDir] = nil
	w.store.mu.Unlock()
	w.site.board.clock = func() time.Time {
		// The board's own clock is read when a look begins: just then,
		// another copy of the program takes the block.
		if !blocked && w.store.timesListedAt(boardfile.WriterDir+bo.mark+"/") > 0 {
			blocked = true
			w.store.put(boardfile.WriterDir+bo.mark+"/20991231T000000Z", "blocked: yes\n")
		}
		return w.clock.now()
	}
	a := w.send(sending{name: "Bo", words: "While it was blocked.", username: bo.username, password: bo.password})
	w.says("a form whose password was blocked meanwhile", a, http.StatusOK, blockedSentence)
}

// A post that was taken back leaves what the program shows at once, also if
// storage stops answering in that very moment.
func TestTakenBackWhileStorageLocks(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.known("Ana")
	has(t, "the conversation before", w.page("/board/first-posts/", http.StatusOK), "A first post by Ana.")
	// Storage takes the note and the delete, and locks before the board is
	// read again.
	w.store.after = func(what, key string) {
		if what == "delete" {
			w.store.lists[own+boardfile.BoardDir] = farcast.ErrStorageSealed
		}
	}
	w.takeBackOf(who, today)
	talk := w.page("/board/first-posts/", http.StatusOK)
	hasNot(t, "the conversation, read from memory", talk, "A first post by Ana.")
	has(t, "the conversation, read from memory", talk, takenBackSentence, staleLockedHeading)
}

func TestSmallThingsTheReviewFound(t *testing.T) {
	// A block in the same second as the password's own note is a note of
	// its own, and the latest.
	w := newWorld(t)
	who := w.begin("Ana", "A post.", "")
	w.clock.pass(400 * time.Millisecond)
	w.says("blocking in the same second", w.send(sending{do: doBlock, username: who.username, password: who.password}), http.StatusOK, blockedTitle)
	if notes := w.store.under(boardfile.WriterDir + who.mark + "/"); len(notes) != 2 {
		t.Errorf("the mark has the notes %v, want the fingerprint and the block", notes)
	}
	w.nextDay()
	w.says("writing with it", w.send(sending{name: "Ana", words: "After.", username: who.username, password: who.password}), http.StatusOK, blockedSentence)

	// The door's sign counts whatever shape it comes in: twice, or empty.
	for name, values := range map[string][]string{"twice": {"", "limit"}, "empty": {""}, "limit and more": {"limit", "limit"}} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, v := range values {
			req.Header.Add(tooManyHeader, v)
		}
		if got := doorSays(req.Header); got == "" {
			t.Errorf("the door's sign, %s, is read as none", name)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if doorSays(req.Header) != "" {
		t.Error("no sign is read as one")
	}
	req.Header.Set(tooManyHeader, "limit")
	if doorSays(req.Header) != tooManyLimit {
		t.Error("the door's limit is not read as that")
	}
}
