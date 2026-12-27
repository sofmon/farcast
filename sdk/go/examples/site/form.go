package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// The form has one address. It shows the form to whoever reads it, and takes
// all four things a form of this site can ask for: writing, letting a
// browser save a password, taking a post back, and blocking a password.
//
// The public door (ADR 0026, decision 15) lets a visitor send a form to the
// addresses its owner named and nowhere else, so everything goes to this one.
// The door has checked by then that the form is an ordinary one of at most
// 64 KiB that came from this site's own pages. The program checks it again:
// it also runs where no door stands before it, as on this machine.
const (
	writeAt = "/board/write"
	sheetAt = "/board/board.css"

	// maxForm is the most a form may hold. 4,000 characters of a script
	// that needs three bytes each are 36 KB as a form sends them.
	maxForm = 64 << 10

	// tooManyHeader is how the door tells the program that its visitors'
	// entrance counted too many forms from one internet address today, or
	// could not ask. The program never learns the address. A visitor cannot
	// send this header: the door removes it.
	tooManyHeader = "Farcast-Too-Many"
	tooManyLimit  = "limit"

	// The door waits 30 seconds for the answer to a form. So a form waits
	// at most formQueue for its turn, and then has formPatience to be
	// decided and stored. One that waited that long is not taken at all,
	// and its writer is told: forms that come faster than storage answers
	// must not pile up behind each other without end.
	formQueue    = 8 * time.Second
	formPatience = 18 * time.Second
)

// What a form asks for.
const (
	doWrite = "write"
	doKeep  = "keep"
	doBack  = "back"
	doBlock = "block"
)

// sheet is the style of what only the board's pages have: the form, the
// points of a summary and the pager. The theme has none for them.
//
//go:embed board.css
var sheet []byte

// showForm answers a reader at the form's address.
func (s *server) showForm(w http.ResponseWriter, r *http.Request) {
	switch do := r.URL.Query().Get("do"); do {
	case doBack, doBlock:
		title, desc := backTitle, backDesc
		if do == doBlock {
			title, desc = blockTitle, blockDesc
		}
		s.send(w, r, http.StatusOK, title, desc, "", yoursPage(do, "", "", ""))
	default:
		v, now := s.board.view(r.Context()), s.clock()
		status := http.StatusOK
		if v.now != open || v.reading == nil {
			status = http.StatusServiceUnavailable
		}
		s.send(w, r, status, writeTitle, writeDesc, writeAt, writingPage(s.writePart(v, now, "", nil, "")))
	}
}

// writePart is the part of a page where somebody writes. to is the
// conversation the page shows, or "" where a new one begins. back is what a
// writer sent before, when the form comes back to them, with the reason.
func (s *server) writePart(v view, now time.Time, to string, back *formData, problem string) *writeData {
	part := &writeData{Opening: openingData{writeLabel, beginHeading, beginLead}}
	if to != "" {
		part.Opening = openingData{writeLabel, addHeading, addLead}
	}
	if problem != "" {
		part.Notices = append(part.Notices, noticeData{Heading: notSentHeading, Sentence: problem})
	}
	form := &formData{To: to}
	if back != nil {
		form = back
	} else {
		// Nobody has sent anything yet. If nobody can write now, say so in
		// place of a form that would only come back.
		switch {
		case v.now == locked:
			part.Notices = append(part.Notices, noticeData{Heading: closedHeading, Sentence: closedLockedSentence})
			return part
		case v.now != open || v.reading == nil:
			part.Notices = append(part.Notices, noticeData{Heading: closedHeading, Sentence: closedAwaySentence})
			return part
		}
		x, today := v.reading.index, boardfile.Day(now)
		if r := s.board.limits.reached(x.count(today), false); r != taken {
			part.Notices = append(part.Notices, noticeData{Heading: closedHeading, Sentence: sentences[r], To: s.contact, Say: formWords.Reach})
			return part
		}
		if x.closedToNew {
			part.Notices = append(part.Notices, noticeData{Heading: closedToNewHeading, Sentence: closedToNewSentence, To: s.contact, Say: formWords.Reach})
		} else if r := s.board.limits.reached(x.count(today), true); r != taken {
			part.Notices = append(part.Notices, noticeData{Heading: closedToNewHeading, Sentence: sentences[r], To: s.contact, Say: formWords.Reach})
		}
	}
	form.T, form.MaxName, form.Contact = formWords, boardfile.FormName, s.contact
	form.Sentences = boardfile.Sentences[boardfile.SentencesNow]
	form.Stamp = s.stamps.make(now, back != nil)
	part.Form = form
	return part
}

// takeForm answers a form that somebody sent.
func (s *server) takeForm(w http.ResponseWriter, r *http.Request) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/x-www-form-urlencoded" {
		http.Error(w, onlyAForm, http.StatusUnsupportedMediaType)
		return
	}
	if !fromOwnPage(r) {
		http.Error(w, fromElsewhere, http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxForm))
	if err != nil {
		status := http.StatusBadRequest
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, tooMuch, status)
		return
	}
	sent, err := url.ParseQuery(string(raw))
	if err != nil {
		http.Error(w, onlyAForm, http.StatusBadRequest)
		return
	}

	who := writer{username: boardfile.OneLine(sent.Get("username"))}
	if who.username != "" || sent.Get("password") != "" {
		who.returning = true
		who.mark, _ = boardfile.MarkOfUsername(who.username)
		if canon, ok := boardfile.CanonPassword(sent.Get("password")); ok {
			who.password = canon
		}
	}
	switch sent.Get("do") {
	case doKeep:
		s.keep(w, r, who)
	case doBack:
		s.back(w, r, who, sent.Get("day"))
	case doBlock:
		s.block(w, r, who)
	default:
		s.write(w, r, who, sent)
	}
}

// takeTurn waits for a form's turn: one form is decided at a time, so that a
// form which comes twice is known the second time, and no two decide by the
// same look. It reports false for a form that waited too long, or whose
// visitor went away meanwhile. Such a form has changed nothing yet.
func (s *server) takeTurn(r *http.Request) bool {
	timer := time.NewTimer(s.queue)
	defer timer.Stop()
	select {
	case s.turn <- struct{}{}:
		return true
	case <-timer.C:
	case <-r.Context().Done():
	}
	return false
}

func (s *server) endTurn() { <-s.turn }

// formTime is the time a form has once its turn has come. A visitor who goes
// away then does not end what their form began: half a post in storage is
// worse than a whole one nobody waits for.
func formTime(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), formPatience)
}

// A writer is who a form says it is from. Nothing in it is believed before
// storage has been asked.
type writer struct {
	username       string
	mark, password string // "" where the form's were not of the right shape
	returning      bool
}

// fromOwnPage reports whether a form came from one of this site's own pages,
// as far as the browser says. The public door checks the same and then lets
// neither header through, so this only matters where no door stands.
func fromOwnPage(r *http.Request) bool {
	if from := r.Header.Get("Sec-Fetch-Site"); from != "" && from != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && u.Host == r.Host
}

// write takes a post.
func (s *server) write(w http.ResponseWriter, r *http.Request, who writer, sent url.Values) {
	now := s.clock()
	l := letter{
		now: now, name: boardfile.OneLine(sent.Get("name")), words: boardfile.Words(sent.Get("words")), to: sent.Get("to"),
		mark: who.mark, password: who.password, returning: who.returning,
		tooMany: doorSays(r.Header),
	}
	back := func(status int, problem string) {
		// The form comes back with what its writer sent, and never with a
		// password: the browser fills that in again.
		form := &formData{To: l.to, Name: l.name, Words: l.words, Username: who.username, Agree: sent.Get("agree") != ""}
		s.send(w, r, status, writeTitle, writeDesc, "", writingPage(s.writePart(view{}, now, l.to, form, problem)))
	}

	id, stamp := s.stamps.read(sent.Get("form"), now)
	long := len([]rune(l.words))
	switch {
	case l.to != "" && !boardfile.ValidTitle(l.to):
		l.to = ""
		back(http.StatusOK, conversationGone)
	case sent.Get("empty") != "":
		back(http.StatusOK, trapSentence)
	case stamp == stampOld:
		back(http.StatusOK, staleSentence)
	case stamp == stampFast:
		back(http.StatusOK, fastSentence)
	case l.name == "":
		back(http.StatusOK, noNameSentence)
	case len([]rune(l.name)) > boardfile.FormName:
		back(http.StatusOK, longNameSentence)
	case isOwnersName(l.name):
		back(http.StatusOK, ownersNameSentence)
	case l.words == "":
		back(http.StatusOK, noWordsSentence)
	case long > boardfile.FormWords:
		back(http.StatusOK, fmt.Sprintf(longWordsSentence, long))
	case sent.Get("agree") == "":
		back(http.StatusOK, noTickSentence)
	case !s.takeTurn(r):
		back(http.StatusServiceUnavailable, busySentence)
	default:
		defer s.endTurn()
		if !who.returning && s.stamps.wasUsed(id) {
			// The form of somebody new, a second time. Their post is in
			// storage once, and their password was on the first answer.
			s.send(w, r, http.StatusOK, againTitle, againLead, "", alonePage(sentLabel, againTitle, againLead, sentWhere))
			return
		}
		ctx, cancel := formTime(r)
		defer cancel()
		switch out := s.board.take(ctx, l, s.random); {
		case out.refusal == refNoConversation:
			l.to = ""
			back(http.StatusOK, conversationGone)
		case out.refusal != taken:
			back(refusalStatus(out.refusal), refusalSentence(out))
		case out.again:
			s.send(w, r, http.StatusOK, againTitle, againLead, "", alonePage(sentLabel, againTitle, againLead, sentWhere))
		case out.password != "":
			s.stamps.use(id, now)
			s.send(w, r, http.StatusOK, sentTitle, sentLead, "", savePage(l.name, out.username, out.password))
		default:
			s.send(w, r, http.StatusOK, sentTitle, sentLead, "", alonePage(sentLabel, sentTitle, sentLead, sentWhere))
		}
	}
}

// keep answers the form that lets a browser save a username and password.
// It changes nothing: the browser offers to save them because a form with
// both was sent and a page came back.
func (s *server) keep(w http.ResponseWriter, r *http.Request, who writer) {
	ctx, cancel := formTime(r)
	defer cancel()
	switch out := s.board.check(ctx, who.mark, who.password); out.refusal {
	case taken:
		s.send(w, r, http.StatusOK, keptTitle, keptLead, "", alonePage(keptLabel, keptTitle, keptLead, sentWhere))
	case refStorage:
		s.send(w, r, http.StatusServiceUnavailable, notSentHeading, notStoredSentence, "", alonePage(keptLabel, notSentHeading, closedAwaySentence, sentWhere))
	default:
		s.send(w, r, http.StatusOK, notSentHeading, notOursSentence, "", alonePage(keptLabel, notSentHeading, notOursSentence, sentWhere))
	}
}

// back takes a writer's own post back.
func (s *server) back(w http.ResponseWriter, r *http.Request, who writer, day string) {
	again := func(status int, problem string) {
		s.send(w, r, status, backTitle, backDesc, "", yoursPage(doBack, who.username, day, problem))
	}
	if _, err := time.Parse(boardfile.DayLayout, day); err != nil {
		again(http.StatusOK, noDaySentence)
		return
	}
	if !s.takeTurn(r) {
		again(http.StatusServiceUnavailable, busySentence)
		return
	}
	defer s.endTurn()
	ctx, cancel := formTime(r)
	defer cancel()
	switch out := s.board.takeBack(ctx, s.clock(), who.mark, who.password, day+"-"+who.mark); out.refusal {
	case taken:
		s.send(w, r, http.StatusOK, goneTitle, goneLead, "", alonePage(backLabel, goneTitle, goneLead, sentWhere))
	default:
		again(refusalStatus(out.refusal), refusalSentence(out))
	}
}

// block ends a writer's password.
func (s *server) block(w http.ResponseWriter, r *http.Request, who writer) {
	if !s.takeTurn(r) {
		s.send(w, r, http.StatusServiceUnavailable, blockTitle, blockDesc, "", yoursPage(doBlock, who.username, "", busySentence))
		return
	}
	defer s.endTurn()
	ctx, cancel := formTime(r)
	defer cancel()
	switch out := s.board.block(ctx, s.clock(), who.mark, who.password); out.refusal {
	case taken:
		s.send(w, r, http.StatusOK, blockedTitle, blockedLead, "", alonePage(backLabel, blockedTitle, blockedLead, sentWhere))
	default:
		s.send(w, r, refusalStatus(out.refusal), blockTitle, blockDesc, "", yoursPage(doBlock, who.username, "", refusalSentence(out)))
	}
}

// doorSays reads the public door's sign that too many forms came from one
// address. No such header means none. One value is the door's word. More
// than one, or an empty one, is something the door does not send: it is read
// as a sign all the same, and never as none.
func doorSays(h http.Header) string {
	switch values := h.Values(tooManyHeader); {
	case len(values) == 0:
		return ""
	case len(values) == 1 && values[0] == tooManyLimit:
		return tooManyLimit
	}
	return "unknown"
}

// refusalStatus is the status a refusal is answered with. A form that its
// writer can mend is an ordinary page. Storage that does not answer is not
// theirs to mend.
func refusalStatus(r refusal) int {
	if r == refStorage {
		return http.StatusServiceUnavailable
	}
	return http.StatusOK
}

func refusalSentence(out receipt) string {
	if out.refusal != refQuiet {
		return sentences[out.refusal]
	}
	until, err := time.Parse(boardfile.DayLayout, out.until)
	if err != nil || until.Year() >= 9000 {
		return quietForGoodSentence
	}
	return fmt.Sprintf(quietSentence, day(until))
}

// isOwnersName reports whether a name reads as the one the owner writes
// under: the same letters, whatever stands between them and however they
// are written large or small.
func isOwnersName(name string) bool {
	fold := func(s string) string {
		return strings.Map(func(r rune) rune {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, s)
	}
	return fold(name) == fold(ownerName)
}
