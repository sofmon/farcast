package main

import (
	"bytes"
	"io"
	"net/http"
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
	sheet   file          // the form's style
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
		http.Redirect(w, r, "/board/", http.StatusMovedPermanently)
		return
	}
	title := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/")
	if rest != "/" && !boardfile.ValidTitle(title) {
		s.noConversation(w, r)
		return
	}
	if !strings.HasSuffix(rest, "/") {
		http.Redirect(w, r, "/board/"+title+"/", http.StatusMovedPermanently)
		return
	}

	v, now := s.board.view(r.Context()), s.clock()
	if rest != "/" && !v.nothing() {
		if c := v.reading.byTitle[title]; c != nil {
			s.send(w, r, http.StatusOK, boardfile.Heading(c.title), conversationDesc, "/board/"+c.title+"/",
				conversationPage(c, v, now, s.writePart(v, now, c.title, nil, "")))
			return
		}
		if v.now == open {
			s.noConversation(w, r)
			return
		}
	}
	// The list of conversations. It also stands where a conversation would
	// while the board cannot read its storage: then it cannot say that there
	// is no such conversation, and says what it can, that the board is locked
	// or out of reach.
	status, path := http.StatusOK, "/board/"
	if v.nothing() || rest != "/" {
		status, path = http.StatusServiceUnavailable, ""
	}
	if rest != "/" {
		v.reading = nil
	}
	s.send(w, r, status, boardTitle, boardDesc, path, listPage(v, now, s.askToWrite(v, now)))
}

// askToWrite is the last part of the list of conversations: a button that
// leads to the form, or the reason why nobody can write now. While the board
// has nothing to show because its storage does not answer, the page says
// that once, and this part says nothing.
func (s *server) askToWrite(v view, now time.Time) *writeData {
	if v.nothing() {
		return nil
	}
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
