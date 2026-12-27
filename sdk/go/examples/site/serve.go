package main

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A server answers for the whole site: the finished pages, and the board.
//
// It writes no line to the log for a request. Which page somebody read is
// theirs to know, and a log leaves the FarCast it was written in.
type server struct {
	pages *pages
	frame frame // around the board's own pages: the bar marks the board
	plain frame // around a page elsewhere that is not there: the bar marks nothing
	board *board
	clock func() time.Time

	// The form's side.
	random  io.Reader     // where marks and passwords are drawn from: the system's random source
	stamps  *stamps       // the numbers in the forms
	turn    chan struct{} // holds one: the form that is being decided
	queue   time.Duration // how long a form waits for its turn
	sheet   file          // the style of what only the board's pages have
	contact string        // the page that says how to reach the owner, or "" where the site has none
}

// policy is what a browser is told about every answer: load styles and
// pictures from this address only, and nothing else from anywhere. No script
// runs on this site, also not one that somebody got into a page. A form may
// be sent nowhere, but on the board's own pages, and there only to this
// site.
const (
	policy      = "default-src 'none'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	boardPolicy = "default-src 'none'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	// Not no-referrer: with it a browser sends "Origin: null" even to the
	// site itself, and the form that comes later is told apart by its Origin
	// (the design's section 9, no. 4). This one tells other sites nothing.
	h.Set("Referrer-Policy", "same-origin")

	at := r.URL.Path
	if r.Method == http.MethodPost && at == writeAt {
		s.takeForm(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		if at == writeAt {
			h.Set("Allow", "GET, HEAD, POST")
		}
		http.Error(w, onlyReading, http.StatusMethodNotAllowed)
		return
	}
	switch at {
	case writeAt:
		s.showForm(w, r)
		return
	case writeAt + "/":
		http.Redirect(w, r, writeAt, http.StatusMovedPermanently)
		return
	case sheetAt:
		s.sendFile(w, r, s.sheet)
		return
	}
	if onTheBoard(at) {
		s.serveBoard(w, r, strings.TrimPrefix(at, "/board"))
		return
	}
	s.servePage(w, r)
}

// onTheBoard reports whether an address belongs to the board.
func onTheBoard(at string) bool { return at == "/board" || strings.HasPrefix(at, "/board/") }

// servePage sends a finished page or one of the files beside them.
func (s *server) servePage(w http.ResponseWriter, r *http.Request) {
	f, redirect, ok := s.pages.find(r.URL.Path)
	if redirect != "" {
		http.Redirect(w, r, redirect, http.StatusMovedPermanently)
		return
	}
	if !ok {
		s.send(w, r, http.StatusNotFound, noPageTitle, noPageSentence, "",
			missingPage(noPageTitle, noPageSentence, noPageWhere, "/", noPageButton))
		return
	}
	s.sendFile(w, r, f)
}

func (s *server) sendFile(w http.ResponseWriter, r *http.Request, f file) {
	h := w.Header()
	h.Set("Content-Type", f.kind)
	h.Set("ETag", f.tag)
	// A browser may keep the file, and asks each time whether it is still the
	// one. So a changed page is seen at once, and an unchanged one costs a
	// few bytes.
	h.Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}

// serveBoard sends the list of conversations, or one of them. rest is the
// address behind /board.
func (s *server) serveBoard(w http.ResponseWriter, r *http.Request, rest string) {
	if rest == "" {
		http.Redirect(w, r, asAsked("/board/", r), http.StatusMovedPermanently)
		return
	}
	title := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/")
	if rest != "/" && !boardfile.ValidTitle(title) {
		s.noConversation(w, r)
		return
	}
	if !strings.HasSuffix(rest, "/") {
		http.Redirect(w, r, asAsked("/board/"+title+"/", r), http.StatusMovedPermanently)
		return
	}

	v, now := s.board.view(r.Context()), s.clock()
	n, isPage := pageAsked(r)
	if !v.nothing() {
		c, pages := v.reading.byTitle[title], 0
		switch {
		case rest == "/":
			pages = pagesOf(len(v.reading.conversations), conversationsOnPage)
		case c != nil:
			pages = pagesOf(len(c.entries), postsOnPage)
		case v.now == open:
			s.noConversation(w, r)
			return
		}
		switch {
		case pages == 0:
		case !isPage, n > pages && v.now == open:
			s.send(w, r, http.StatusNotFound, noPageTitle, noNumberSentence, "",
				missingPage(noPageTitle, noNumberSentence, noConversationWhere, "/board/", noConversationButton))
			return
		case n > pages:
		case c == nil:
			s.send(w, r, http.StatusOK, pageTitle(boardTitle, n), boardDesc, listAt(n), listPage(v, now, n, s.askToWrite(v, now)))
			return
		default:
			s.send(w, r, http.StatusOK, pageTitle(boardfile.Heading(c.title), n), conversationDesc, conversationAt(c.title, n),
				conversationPage(c, v, now, n, s.writePart(v, now, c.title, nil, "")))
			return
		}
	}
	// There is nothing to show, because the board cannot read its storage.
	// It cannot say either that there is no such conversation, or that a
	// conversation has no such page: they may have come since. So it says
	// what it can, that the board is locked or out of reach.
	s.send(w, r, http.StatusServiceUnavailable, boardTitle, boardDesc, "", lockedPage(v))
}

// asAsked is an address with the number of the page somebody asks for.
func asAsked(at string, r *http.Request) string {
	if n, ok := pageAsked(r); ok {
		return withPage(at, n)
	}
	return at
}

// pageAsked is the number of the page somebody asks for, 1 where they name
// none. It reports false for what is no number of a page.
func pageAsked(r *http.Request) (int, bool) {
	asked, ok := r.URL.Query()["page"]
	if !ok {
		return 1, true
	}
	n, err := strconv.Atoi(asked[0])
	return n, len(asked) == 1 && err == nil && n >= 1 && strconv.Itoa(n) == asked[0]
}

// pageTitle is the title of a page in the browser's own list: the pages after
// the first say which they are.
func pageTitle(title string, n int) string {
	if n > 1 {
		return title + ", page " + strconv.Itoa(n)
	}
	return title
}

// askToWrite is the last part of the list of conversations: a button that
// leads to the form, or the reason why nobody can write now.
func (s *server) askToWrite(v view, now time.Time) *writeData {
	part := s.writePart(v, now, "", nil, "")
	if part.Form != nil {
		part.Form = nil
		part.Ask = &noticeData{Sentence: beginAsk, To: writeAt, Say: beginHeading}
	}
	return part
}

func (s *server) noConversation(w http.ResponseWriter, r *http.Request) {
	s.send(w, r, http.StatusNotFound, noConversationTitle, noConversationSentence, "",
		missingPage(noConversationTitle, noConversationSentence, noConversationWhere, "/board/", noConversationButton))
}

// send writes a page of the program's own into the frame. Such a page is
// never kept by a browser: the board changes, and what stands in for it while
// its storage is locked must not outlive the lock.
func (s *server) send(w http.ResponseWriter, r *http.Request, status int, title, desc, path, body string) {
	h := w.Header()
	h.Set("Content-Type", kinds[".html"])
	h.Set("Content-Security-Policy", boardPolicy)
	h.Set("Cache-Control", "no-store")
	if status == http.StatusServiceUnavailable {
		h.Set("Retry-After", "60")
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	f := s.plain
	if onTheBoard(r.URL.Path) {
		f = s.frame
	}
	_, _ = w.Write([]byte(f.page(title+" · "+siteName, desc, path, body)))
}
