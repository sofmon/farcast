package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// ---- the finished pages, as any web server would send them ----

func TestThePagesAreServed(t *testing.T) {
	w := newWorld(t)

	first := w.get("/")
	if first.status != http.StatusOK || first.body != firstPage {
		t.Errorf("/ is not the first page as the builder wrote it: status %d", first.status)
	}
	if got := first.header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("/ is sent as %q", got)
	}
	has(t, "/ideas/", w.page("/ideas/", http.StatusOK), "Bring an idea")
	if got := w.get("/theme/golden-hour.css").header.Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Errorf("the style sheet is sent as %q", got)
	}
	if got := w.get("/favicon.svg").header.Get("Content-Type"); got != "image/svg+xml" {
		t.Errorf("the icon is sent as %q", got)
	}

	// A folder asked for without its last slash is sent to the address with it.
	for from, to := range map[string]string{"/ideas": "/ideas/", "/theme": "", "/board": "/board/", "/board/photos-for-five": "/board/photos-for-five/",
		"/board?page=2": "/board/?page=2", "/board/photos-for-five?page=2": "/board/photos-for-five/?page=2", "/board?page=%3Cb%3E&x=1": "/board/"} {
		a := w.get(from)
		if to == "" {
			if a.status != http.StatusNotFound {
				t.Errorf("%s: status %d, want 404: a folder without a page of its own is no page", from, a.status)
			}
			continue
		}
		if a.status != http.StatusMovedPermanently || a.header.Get("Location") != to {
			t.Errorf("%s: status %d to %q, want 301 to %q", from, a.status, a.header.Get("Location"), to)
		}
	}

	// Reading only.
	head := w.ask(http.MethodHead, "/")
	if head.status != http.StatusOK || head.body != "" || head.header.Get("Content-Length") == "0" {
		t.Errorf("HEAD /: status %d, %d bytes, length %q", head.status, len(head.body), head.header.Get("Content-Length"))
	}
	if a := w.ask(http.MethodHead, "/board/"); a.status != http.StatusOK || a.body != "" {
		t.Errorf("HEAD /board/: status %d, %d bytes", a.status, len(a.body))
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		for _, at := range []string{"/", "/board/", "/board/photos-for-five/"} {
			a := w.ask(method, at)
			if a.status != http.StatusMethodNotAllowed || a.header.Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s: status %d, Allow %q", method, at, a.status, a.header.Get("Allow"))
			}
		}
	}

	// A browser that has the page is told so, and not sent it again.
	tag := first.header.Get("ETag")
	if tag == "" || first.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/ has the tag %q and Cache-Control %q", tag, first.header.Get("Cache-Control"))
	}
	if a := w.ask(http.MethodGet, "/", "If-None-Match", tag); a.status != http.StatusNotModified || a.body != "" {
		t.Errorf("/ asked for again: status %d, %d bytes", a.status, len(a.body))
	}
	if a := w.ask(http.MethodGet, "/", "If-None-Match", `"another"`); a.status != http.StatusOK {
		t.Errorf("/ asked for with another tag: status %d", a.status)
	}
}

func TestAnAddressThatLeadsNowhere(t *testing.T) {
	w := newWorld(t)
	w.fill()
	for _, at := range []string{"/nothing", "/nothing/", "/ideas/more/", "/index.htm", "/theme/", "/ideas/index.html/"} {
		a := w.get(at)
		if a.status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", at, a.status)
		}
		has(t, at, a.body, noPageSentence, `<header class="site-bar">`, "The foot.", `href="/"`)
		hasNot(t, at, a.body, `rel="canonical"`)
	}
	for _, at := range []string{"/board/never-was/", "/board/k7f2m9/", "/board/Ana/", "/board/photos-for-five/2027-01-12-k7f2m9/", "/board//", "/board/x/y", "/board/-a/", "/board/a--b/"} {
		a := w.get(at)
		if a.status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", at, a.status)
		}
		has(t, at, a.body, noConversationSentence, `href="/board/"`)
		hasNot(t, at, a.body, empty...)
	}
}

// No address a visitor can think of leads to a file outside the folder, or to
// one in it that is not part of the site.
func TestNothingButTheSiteGetsOut(t *testing.T) {
	dir := smallSite(t)
	secret := filepath.Join(filepath.Dir(dir), "secret.html")
	write(t, secret, "NOT A PAGE OF THE SITE")
	t.Cleanup(func() { _ = os.Remove(secret) })
	write(t, filepath.Join(dir, ".hidden.html"), "NOT A PAGE OF THE SITE")
	write(t, filepath.Join(dir, ".git", "config.txt"), "NOT A PAGE OF THE SITE")
	write(t, filepath.Join(dir, "art", "master.heic"), "NOT A PAGE OF THE SITE")
	write(t, filepath.Join(dir, "notes.md"), "NOT A PAGE OF THE SITE")
	write(t, filepath.Join(dir, "Containerfile"), "NOT A PAGE OF THE SITE")
	if err := os.Symlink(secret, filepath.Join(dir, "linked.html")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(dir), filepath.Join(dir, "up")); err != nil {
		t.Fatal(err)
	}
	w := newWorldOver(t, dir)

	for _, at := range []string{
		"/../secret.html", "/..%2fsecret.html", "/%2e%2e/secret.html", "/theme/../../secret.html", "/ideas/../../secret.html",
		"//secret.html", "/./../secret.html", "/..", "/../", "/up/secret.html", "/linked.html",
		"/.hidden.html", "/.git/config.txt", "/art/master.heic", "/notes.md", "/Containerfile",
		"/index.html%00.css", "/theme\\..\\..\\secret.html",
	} {
		req, err := http.NewRequest(http.MethodGet, "http://farcast.one"+at, nil)
		if err != nil {
			// An address no client can even send.
			continue
		}
		rec := newRecorder()
		w.site.ServeHTTP(rec, req)
		if rec.status != http.StatusNotFound || strings.Contains(rec.body.String(), "NOT A PAGE OF THE SITE") {
			t.Errorf("%s: status %d", at, rec.status)
		}
	}
}

// Every answer tells the browser to run no script and to load from this
// address only, whatever the answer is.
func TestEveryAnswerForbidsScripts(t *testing.T) {
	w := newWorld(t)
	w.fill()
	asked := map[string]string{
		"/": http.MethodGet, "/ideas": http.MethodGet, "/theme/golden-hour.css": http.MethodGet, "/nothing": http.MethodGet,
		"/board/": http.MethodGet, "/board/photos-for-five/": http.MethodGet, "/board/never-was/": http.MethodGet,
		"/board": http.MethodPost,
	}
	for at, method := range asked {
		h := w.ask(method, at).header
		policy := h.Get("Content-Security-Policy")
		for _, rule := range []string{"default-src 'none'", "style-src 'self'", "img-src 'self'", "base-uri 'none'", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, rule) {
				t.Errorf("%s %s: the policy %q lacks %s", method, at, policy, rule)
			}
		}
		if strings.Contains(policy, "script-src") || strings.Contains(policy, "unsafe") || strings.Contains(policy, "http") {
			t.Errorf("%s %s: the policy %q lets something in", method, at, policy)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s: a browser may guess what the answer is", method, at)
		}
		// With no-referrer a browser sends "Origin: null" to the site itself,
		// and the form that comes later could not tell its own pages.
		if got := h.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("%s %s: Referrer-Policy is %q", method, at, got)
		}
	}
	// A page of the board is never kept: a post that is taken back must not
	// stay behind in a browser.
	for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/never-was/"} {
		if got := w.get(at).header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control is %q", at, got)
		}
	}
}

// ---- hostile text comes out as text ----

func TestHostileTextComesOutAsText(t *testing.T) {
	hostile := []string{
		`<script>alert("x")</script>`,
		`</main></body></html><script src=//evil.example/x.js></script>`,
		`"><img src=x onerror=alert(1)>`,
		`'><svg/onload=alert(1)>`,
		`<a href="javascript:alert(1)">press</a>`,
		`<style>*{display:none}</style>`,
		`<form action="https://evil.example/"><input name=password></form>`,
		`<iframe src="https://evil.example/"></iframe>`,
		`<meta http-equiv="refresh" content="0;url=https://evil.example/">`,
		`<base href="https://evil.example/">`,
		`<!-- `,
		`]]> &lt;script&gt; &#60;script&#62; &amp;lt;`,
		`{{.Name}} {{template "head" .}} ${7*7} <%= 7*7 %>`,
		"<\x00script>alert(1)</script\x00>",
		"\xff\xfe<script>",
		"\u202e<tpircs>\u202c \u2066x\u2069",
	}
	w := newWorld(t)
	for i, text := range hostile {
		id := "2027-01-" + twoDigits(i+1) + "-k7f2m9"
		// As the name, and as the words.
		w.store.show("hostile-words", id, "Ana", "before "+text+" after\n"+text)
		w.store.put(boardfile.ShownDir+"hostile-names/"+id, "name: "+text+"\nmark: k7f2m9\ntime: 2027-01-01T12:00:00Z\ntitle: hostile-names\n\nWords.\n")
	}
	// What a post says in its first lines beyond the four it should.
	w.store.put(boardfile.ShownDir+"hostile-lines/2027-01-01-k7f2m9",
		"name: Ana\nmark: k7f2m9\ntime: 2027-01-01T12:00:00Z\ntitle: hostile-lines\n<script>: <script>alert(1)</script>\n\nWords.\n")
	// An address in a post is text, and not a link.
	w.store.show("an-address", "2027-01-01-k7f2m9", "Ana", "See https://evil.example/ and www.evil.example and mailto:x@evil.example")

	tag := regexp.MustCompile(`<[^>]*>`)
	for _, at := range []string{"/board/", "/board/hostile-words/", "/board/hostile-names/", "/board/hostile-lines/", "/board/an-address/"} {
		page := w.page(at, http.StatusOK)
		inner := body(t, page)
		// What the page shows of the board. The part where somebody writes
		// comes after it and holds nothing out of storage: the tests of the
		// form look at that one.
		shown := readPart(inner)
		hasNot(t, at, strings.ToLower(inner), "<script", "<img", "<svg", "<style", "<iframe", "<meta", "<base", "<!--",
			"href=\"javascript", "href=\"https://", "href=\"//", "href=\"mailto", "\x00", "\u202e", "\u2066")
		hasNot(t, at, strings.ToLower(shown), "<form", "<input", "<button", "<textarea")
		if n := strings.Count(inner, "<form"); n > 1 {
			t.Errorf("%s has %d forms", at, n)
		}
		// Every element there is one of the program's own. A post adds text
		// between them, and never one of its own.
		for _, el := range tag.FindAllString(shown, -1) {
			if !allowedElement.MatchString(el) {
				t.Errorf("%s: the body holds %q, which the program does not write", at, el)
			}
		}
		// The frame around the body is whole, and as the builder wrote it.
		before, after, _ := strings.Cut(page, bodyOpen+inner+bodyClose)
		if !strings.HasSuffix(firstPage, after) || !strings.HasSuffix(before, boardBar+"\n") {
			t.Errorf("%s: the frame around the body is not the site's", at)
		}
		if strings.Count(page, "<main") != 1 || strings.Count(page, "</main>") != 1 || strings.Count(page, "</html>") != 1 {
			t.Errorf("%s: the page is not one page", at)
		}
	}

	// The text is all there, as text.
	words := w.page("/board/hostile-words/", http.StatusOK)
	has(t, "the words", words, "before &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; after",
		"&lt;a href=&#34;javascript:alert(1)&#34;&gt;press&lt;/a&gt;", "{{.Name}} {{template &#34;head&#34; .}} ${7*7}",
		"]]&gt; &amp;lt;script&amp;gt; &amp;#60;script&amp;#62; &amp;amp;lt;")
	names := w.page("/board/hostile-names/", http.StatusOK)
	has(t, "the names", names, "<h3><bdi>&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;</bdi></h3>")
	if n := strings.Count(names, "<h3><bdi>"); n != len(hostile) {
		t.Errorf("%d of %d posts with a hostile name are shown", n, len(hostile))
	}
	has(t, "the address", w.page("/board/an-address/", http.StatusOK), "See https://evil.example/ and www.evil.example and mailto:x@evil.example")

	// A hostile address is not said back.
	for _, at := range []string{"/board/%3Cscript%3Ealert(1)%3C%2Fscript%3E/", "/%3Cscript%3Ealert(1)%3C%2Fscript%3E", "/board/x%22%3E%3Cimg%20src=x%3E/"} {
		a := w.get(at)
		if a.status != http.StatusNotFound {
			t.Errorf("%s: status %d", at, a.status)
		}
		hasNot(t, at, a.body, "alert(1)", "<img", "script>")
	}
}

// allowedElement matches the elements the board's layouts write, and no
// other. An attribute's value may hold a title or a mark, which are held to
// letters, digits and dashes before they get here.
var allowedElement = regexp.MustCompile(`^</?(section|div|hgroup|p|h1|h2|h3|nav|ul|li|a|article|bdi|br|span)( (class|id|href|aria-labelledby|aria-current|aria-hidden|data-across|data-parts|data-wide|data-kind)="[a-z0-9 #/?=-]*")*>$`)

// ownForm matches the board's own form, the one to write with and the smaller
// ones, and no other.
var ownForm = regexp.MustCompile(`<form class="(?:pane board-form|board-form board-write)" method="post" action="/board/write">`)

// ownPager matches the pager under a list. Its numbers are of pages, and never
// of posts or people.
var ownPager = regexp.MustCompile(`(?s)<div class="pane closing board-pager">.*?</nav></div>`)

// readPart is what a page shows of the board: everything before the part
// where somebody writes.
func readPart(inner string) string {
	before, _, _ := strings.Cut(inner, `<section class="section" id="write">`)
	return before
}

// The addresses of the form, to which the board's pages may lead.
var formAddresses = map[string]bool{writeAt: true, writeAt + "?do=back": true, writeAt + "?do=block": true}

func twoDigits(n int) string {
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// ---- nothing of a post reaches the log ----

// A buffer two goroutines may write to and read.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestNothingOfAPostReachesTheLog(t *testing.T) {
	var log safeBuffer
	restore := farcast.SetLogWriter(&log)
	defer restore()

	// The days of these posts are far from any day this test runs on: the log
	// stamps each of its lines with the time, and that is no leak.
	const (
		name  = "Xanthippe-Of-Nowhere"
		words = "the-sentence-nobody-else-would-write"
		title = "a-title-of-its-own"
		mark  = "q8n4tc"
		id    = "2019-03-12-" + mark
	)
	w := newWorld(t)
	w.store.show(title, id, name, words)
	w.store.show(title, "2019-03-13-"+mark, name+" <script>", words+" <script>alert(1)</script>")
	// A post that is not written as one, one under a name that is none, one
	// that is gone, and one that cannot be read.
	w.store.put(boardfile.ShownDir+title+"/2019-03-14-"+mark, "name: "+name+"\n"+words)
	w.store.put(boardfile.ShownDir+"Not-A-Title-"+title+"/"+id, postText(title, id, name, words))
	w.store.put(boardfile.ShownDir+title+"/not-a-post-"+mark, postText(title, id, name, words))
	w.store.show(title, "2019-03-15-"+mark, name, words)
	w.store.put(boardfile.GoneDir+"2019-03-15-"+mark, "day: 2019-03-16\nreason: taken-back\ntitle: "+title+"\n")
	w.store.put(boardfile.GoneDir+"not-a-post-"+mark, "reason: "+words+"\n")
	w.store.show(title, "2019-03-16-"+mark, name, words)
	w.store.failRead(boardfile.ShownDir+title+"/2019-03-16-"+mark, farcast.ErrIntegrity)

	visit := func() {
		for _, at := range []string{"/", "/board/", "/board/" + title + "/", "/board/" + title, "/board/never-was/",
			"/board/" + name + "/", "/nothing/" + words, "/board/%3Cscript%3E/"} {
			w.get(at)
		}
		w.ask(http.MethodPost, "/board/"+title+"/")
	}
	visit()
	has(t, "the conversation", w.page("/board/"+title+"/", http.StatusOK), name, words)

	// Every condition of storage, with the posts in memory and without.
	for _, failure := range []error{farcast.ErrStorageSealed, farcast.ErrStorageUnavailable, farcast.ErrIntegrity, nil} {
		w.store.fail(failure)
		w.clock.pass(lookEvery)
		visit()
	}
	w.store.failRead(boardfile.ShownDir+title+"/"+id, farcast.ErrStorageSealed)
	fresh := newWorld(t)
	fresh.store = w.store
	fresh.site.board.store = w.store
	fresh.get("/board/" + title + "/")

	lines := log.String()
	if !strings.Contains(lines, `"msg":"the board was read"`) || !strings.Contains(lines, `"unreadable":4`) ||
		!strings.Contains(lines, `"condition":"locked"`) || !strings.Contains(lines, `"condition":"out of reach"`) {
		t.Fatalf("the log does not say what happened to the board, so this test proves nothing:\n%s", lines)
	}
	for what, secret := range map[string]string{
		"a name": name, "a text": words, "a title": title, "a mark": mark, "a day of a post": "2019-03-1",
		"the place of the posts": "board/", "the application's part of storage": "app/farcast-one", "markup from a post": "script",
		"an address somebody asked for": "never-was", "another": "nothing/",
	} {
		if strings.Contains(lines, secret) {
			t.Errorf("the log holds %s (%q):\n%s", what, secret, lines)
		}
	}
}

// ---- no page counts, ranks or lists a person's posts ----

func TestNoPageCountsRanksOrListsAPersonsPosts(t *testing.T) {
	w := newWorld(t)
	// One writer, in three conversations, under two names. Another, once.
	for i, title := range []string{"photos-for-five", "a-cheaper-night", "keys-on-a-second-mac"} {
		w.store.show(title, "2027-01-1"+twoDigits(i)[1:]+"-k7f2m9", "Ana", "Something Ana wrote.")
		w.store.show(title, "2027-01-2"+twoDigits(i)[1:]+"-k7f2m9", "Ana K.", "Something Ana wrote later.")
	}
	w.store.show("photos-for-five", "2027-01-15-p3w8xa", "Bo", "Something Bo wrote.")

	// The list names conversations, and nobody who wrote in them.
	list := body(t, w.page("/board/", http.StatusOK))
	hasNot(t, "the list", list, "Ana", "k7f2m9", "p3w8xa", "wrote")
	hasNot(t, "the list", readPart(list), "Bo")

	// No address is a person's: not their name, not their mark, in no form.
	for _, at := range []string{"/board/k7f2m9/", "/board/ana/", "/board/Ana/", "/board/writer/k7f2m9/", "/board/by/k7f2m9/",
		"/board/?mark=k7f2m9", "/board/?writer=Ana", "/board/photos-for-five/k7f2m9/", "/writer/k7f2m9/", "/k7f2m9/"} {
		a := w.get(at)
		if a.status == http.StatusOK && strings.Contains(a.body, "Something Ana wrote") {
			t.Errorf("%s lists what one person wrote", at)
		}
	}
	// A question in the address changes nothing: the list is the list.
	if a, b := w.page("/board/?mark=k7f2m9", http.StatusOK), w.page("/board/", http.StatusOK); a != b {
		t.Error("the list answers to a question about a writer")
	}

	link := regexp.MustCompile(`href="([^"]*)"`)
	number := regexp.MustCompile(`\d+`)
	pages := map[string]string{"/board/": list}
	for _, title := range []string{"photos-for-five", "a-cheaper-night", "keys-on-a-second-mac"} {
		pages["/board/"+title+"/"] = body(t, w.page("/board/"+title+"/", http.StatusOK))
	}
	for at, page := range pages {
		// Nothing leads from a post or a name anywhere: the only links are
		// to the list, to a conversation, to a place on the page and to the
		// form, which is the same for everybody.
		for _, m := range link.FindAllStringSubmatch(page, -1) {
			to := m[1]
			toAConversation := at == "/board/" && boardfile.ValidTitle(strings.Trim(strings.TrimPrefix(to, "/board/"), "/"))
			if to != "/board/" && !strings.HasPrefix(to, "#") && !toAConversation && !formAddresses[to] {
				t.Errorf("%s leads to %s", at, to)
			}
		}
		// The part where somebody writes is the same whoever reads it: it
		// names no writer and no mark.
		_, writing, _ := strings.Cut(page, readPart(page))
		hasNot(t, at+", where somebody writes", writing, "Ana", "k7f2m9", "p3w8xa", "Something Ana", "Something Bo")
		// No number on the page is a count: every one is part of a day, a
		// mark, or the layout. The form's own numbers are its limits.
		page = readPart(page)
		if n := len(ownPager.FindAllString(page, -1)); n != 1 {
			t.Errorf("%s has %d pagers, want one", at, n)
		}
		page = ownPager.ReplaceAllString(page, "")
		text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(page, " ")
		for _, days := range []string{`\d{1,2} January 2027`, `k7f2m9`, `p3w8xa`} {
			text = regexp.MustCompile(days).ReplaceAllString(text, "")
		}
		if n := number.FindString(text); n != "" {
			t.Errorf("%s shows the number %s, which is no day and no mark", at, n)
		}
		hasNot(t, at, strings.ToLower(page), "posts by", "started by", "idea by", "best", "rank", "points", "top ", "most ")
	}
}

// ---- the board's pages keep the rules of the site's own ----

// These are the builder's tests (website/build/main_test.go) for the pages the
// program writes itself: nothing from elsewhere, one title, headings one step
// at a time, and a head with a stop for each section that has a name.
func TestTheBoardsPagesKeepTheRulesOfTheSite(t *testing.T) {
	w := newWorld(t)
	w.fill()
	w.store.put(boardfile.GoneDir+"2027-01-14-p3w8xa", "day: 2027-01-15\nreason: taken-back\n")
	w.store.show("photos-for-five", "2027-01-16-zz91qq", "Zed", "Not readable.")
	w.store.failRead(boardfile.ShownDir+"photos-for-five/2027-01-16-zz91qq", farcast.ErrIntegrity)

	// A summary of each, so that every part of the pages is looked at.
	w.store.put(boardfile.SummaryDir+"20270121T060000Z", "posts: 2027-01-20-k7f2m9\n\nA cloud that rests: [Could it](a-cheaper-night) sleep at night?\n")
	w.store.put(boardfile.SummaryDir+"photos-for-five/20270121T060000Z", "posts: 2027-01-12-k7f2m9\n\nThe wish: One place for the photos of a family.\n")

	pages := map[string]string{}
	collect := func(state string) {
		for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/never-was/", "/nothing/"} {
			pages[state+" "+at] = w.get(at).body
		}
	}
	collect("open")
	for _, at := range []string{"/board/", "/board/photos-for-five/"} {
		has(t, at, pages["open "+at], "An AI wrote this on", `<li><a href="#summary">Summary</a></li>`, `<li><a href="#write">Write</a></li>`)
		if n := strings.Count(pages["open "+at], `<li><a href="#`); n != 3 {
			t.Errorf("the head of %s has %d stops, want three", at, n)
		}
	}
	w.store.fail(farcast.ErrStorageSealed)
	w.clock.pass(lookEvery)
	collect("locked while running")
	w.store.fail(farcast.ErrStorageUnavailable)
	w.clock.pass(lookEvery)
	collect("out of reach while running")
	for state, failure := range map[string]error{"locked": farcast.ErrStorageSealed, "out of reach": farcast.ErrStorageUnavailable, "empty": nil} {
		w = newWorld(t)
		w.store.fail(failure)
		collect(state)
	}

	heading := regexp.MustCompile(`<h([1-6])[ >]`)
	stop := regexp.MustCompile(`<li><a href="#([^"]+)">`)
	named := regexp.MustCompile(`<section class="section[^"]*" id="([^"]+)">`)
	ids := regexp.MustCompile(` id="([^"]+)"`)
	for name, page := range pages {
		inner := body(t, page)
		for _, no := range []string{"<script", "<style", " style=", "<iframe", "<img", "data:image", "http://", "@import"} {
			if strings.Contains(inner, no) {
				t.Errorf("%s contains %s", name, no)
			}
		}
		// One form at most, and only where somebody writes. It is sent to
		// this site and nowhere else.
		for _, no := range []string{"<form", "<input", "<button", "<textarea"} {
			if strings.Contains(readPart(inner), no) {
				t.Errorf("%s contains %s where the board is read", name, no)
			}
		}
		if n := strings.Count(inner, "<form"); n > 1 || n != len(ownForm.FindAllString(inner, -1)) {
			t.Errorf("%s has %d forms, or one that is not the board's own", name, n)
		}
		if n := strings.Count(inner, "<h1"); n != 1 {
			t.Errorf("%s has %d titles", name, n)
		}
		last := 1
		for _, m := range heading.FindAllStringSubmatch(inner, -1) {
			level := int(m[1][0] - '0')
			if level > last+1 {
				t.Errorf("%s: a heading of level %d follows one of level %d", name, level, last)
			}
			last = level
		}
		if n := strings.Count(inner, "masthead"); n != 1 || !strings.HasPrefix(strings.TrimSpace(inner), `<section class="section masthead">`) {
			t.Errorf("%s does not begin with its one head", name)
		}
		head, rest, _ := strings.Cut(inner, "</section>")
		var stops, sections []string
		for _, m := range stop.FindAllStringSubmatch(head, -1) {
			stops = append(stops, m[1])
		}
		for _, m := range named.FindAllStringSubmatch(rest, -1) {
			sections = append(sections, m[1])
		}
		if strings.Join(stops, " ") != strings.Join(sections, " ") {
			t.Errorf("%s: the stops are %v and the sections %v", name, stops, sections)
		}
		seen := map[string]bool{}
		for _, m := range ids.FindAllStringSubmatch(inner, -1) {
			if seen[m[1]] {
				t.Errorf("%s has two places named %s", name, m[1])
			}
			seen[m[1]] = true
		}
		// Every link leads to a place on the page, to the board or to the
		// first page.
		for _, m := range regexp.MustCompile(`href="([^"]*)"`).FindAllStringSubmatch(inner, -1) {
			to := m[1]
			toAPlace := strings.HasPrefix(to, "#") && seen[to[1:]]
			toAConversation := boardfile.ValidTitle(strings.Trim(strings.TrimPrefix(to, "/board/"), "/"))
			if to != "/" && to != "/board/" && !toAPlace && !toAConversation && !formAddresses[to] {
				t.Errorf("%s links to %s, which is not there", name, to)
			}
		}
	}

	// A page of the program's own has the title, the description and the
	// address of its own, written as the builder writes them.
	w = newWorld(t)
	w.fill()
	talk := w.page("/board/photos-for-five/", http.StatusOK)
	has(t, "the conversation", talk, "<title>Photos for five · FarCast</title>",
		`<meta name="description" content="A conversation on the FarCast board.">`,
		`<link rel="canonical" href="https://farcast.one/board/photos-for-five/">`)
	hasNot(t, "the conversation", talk, "A small site", "A site for the tests.", `href="https://farcast.one/">`)
	has(t, "the list", w.page("/board/", http.StatusOK), "<title>Conversations · FarCast</title>", `<link rel="canonical" href="https://farcast.one/board/">`)
}

// ---- starting and stopping ----

func TestItRefusesToStartWithoutItsPages(t *testing.T) {
	empty := t.TempDir()
	noFrame := t.TempDir()
	write(t, filepath.Join(noFrame, "index.html"), "<html><body>no frame</body></html>")
	// The pages without the board's frame beside them, and with one that is
	// no frame, or one of another site.
	alone := filepath.Join(t.TempDir(), "site")
	write(t, filepath.Join(alone, "index.html"), firstPage)
	notOne := filepath.Join(t.TempDir(), frameName)
	write(t, notOne, "<html><body>no frame</body></html>")
	another := filepath.Join(t.TempDir(), frameName)
	write(t, another, strings.Replace(boardFrame(), "https://farcast.one/board/", "https://example.org/board/", 1))
	for name, args := range map[string][]string{
		"no folder":               {"-site", filepath.Join(empty, "nowhere"), "-listen", "127.0.0.1:0"},
		"an empty folder":         {"-site", empty, "-listen", "127.0.0.1:0"},
		"no frame":                {"-site", noFrame, "-listen", "127.0.0.1:0"},
		"no frame for the board":  {"-site", alone, "-listen", "127.0.0.1:0"},
		"a frame file not there":  {"-site", smallSite(t), "-frame", filepath.Join(empty, "nowhere.html"), "-listen", "127.0.0.1:0"},
		"a frame file that is no": {"-site", smallSite(t), "-frame", notOne, "-listen", "127.0.0.1:0"},
		"a frame of another site": {"-site", smallSite(t), "-frame", another, "-listen", "127.0.0.1:0"},
		"an unknown flag":         {"-nothing"},
		"an address taken":        {"-site", smallSite(t), "-listen", "256.0.0.1:99999"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := run(ctx, args); err == nil {
			t.Errorf("%s: it started", name)
		}
		cancel()
	}
}

// Asked to stop, as at every update, it stops without an error.
func TestItStopsWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-site", smallSite(t), "-listen", "127.0.0.1:0", "-board", t.TempDir()})
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("it stopped with %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("it did not stop")
	}
}

// The board is kept below the application's own part of storage, which the
// SDK names, or in a folder that stands in for storage.
func TestWhereTheBoardIsKept(t *testing.T) {
	const platformSays = "FARCAST_SECRETS_PREFIX"
	ctx := context.Background()

	t.Setenv(platformSays, "app/farcast-one/web/secrets/")
	store, prefix := boardStorage(ctx, "", farcast.Log())
	if _, none := store.(noStorage); none || prefix != "app/farcast-one/web/" {
		t.Errorf("on a FarCast the board is kept in %T below %q", store, prefix)
	}
	// A folder comes before what the platform says: it is what somebody
	// asked for who wants to look at a board on their own machine.
	dir := t.TempDir()
	if store, prefix := boardStorage(ctx, dir, farcast.Log()); store != (folder{dir: dir}) || prefix != "" {
		t.Errorf("with a folder the board is kept in %#v below %q", store, prefix)
	}
	// Where the platform says nothing, or something the SDK cannot use, the
	// program reads nowhere: a part of storage that is one segment off would
	// be somebody else's.
	for _, says := range []string{"", "app/farcast-one/web/", "app/farcast-one/web/secrets/more/", "secrets/"} {
		t.Setenv(platformSays, says)
		store, prefix := boardStorage(ctx, "", farcast.Log())
		if _, none := store.(noStorage); !none || prefix != "" {
			t.Errorf("with %s=%q the board is kept in %T below %q", platformSays, says, store, prefix)
		}
	}
}

// Where the program does not know its own part of storage, the board is out
// of reach, and the pages are served all the same.
func TestWithoutItsOwnPartOfStorageTheBoardIsOutOfReach(t *testing.T) {
	site, err := newSite(smallSite(t), "", noStorage{}, "", farcast.Log())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, site: site, clock: &clock{t: start}}
	has(t, "the board", w.page("/board/", http.StatusServiceUnavailable), awaySentence)
	hasNot(t, "the board", w.get("/board/").body, empty...)
	has(t, "the first page", w.page("/", http.StatusOK), "A small site")
}

// A recorder that keeps what a handler wrote, for requests httptest cannot
// make.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newRecorder() *recorder { return &recorder{header: http.Header{}, status: http.StatusOK} }

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(status int)      { r.status = status }
func (r *recorder) Write(p []byte) (int, error) { return r.body.Write(p) }

// The board's pages stand in the frame the builder writes for the board,
// whose bar marks the board as the part a reader is in. A page elsewhere that
// is not there stands in the first page's frame, which marks nothing. The
// finished pages are sent as they are.
func TestTheBoardStandsInItsOwnFrame(t *testing.T) {
	w := newWorld(t)
	w.fill()
	who := w.begin("Ana", "A post.", "")
	for name, a := range map[string]answer{
		"the list":                w.get("/board/"),
		"a conversation":          w.get("/board/photos-for-five/"),
		"no such conversation":    w.get("/board/never-was/"),
		"the form":                w.get(writeAt),
		"taking back":             w.get(writeAt + "?do=back"),
		"the answer to a form":    w.send(sending{name: "Bo", words: "A post."}),
		"a form that came back":   w.send(sending{name: "", words: ""}),
		"the answer to a save":    w.send(sending{do: doKeep, username: who.username, password: who.password}),
		"the list while locked":   lockedList(t),
		"a conversation, unknown": w.get("/board/Not-A-Title/"),
	} {
		if !strings.Contains(a.body, boardBar) || strings.Contains(a.body, plainBar) {
			t.Errorf("%s does not stand in the board's frame", name)
		}
		if n := strings.Count(a.body, `<link rel="stylesheet" href="`+sheetAt+`">`); n != 1 {
			t.Errorf("%s loads the form's style %d times", name, n)
		}
		if strings.Count(a.body, "<title>") != 1 || strings.Contains(a.body, "<title>Conversations · FarCast</title>") && name != "the list" && name != "the list while locked" {
			t.Errorf("%s has not one title of its own", name)
		}
		hasNot(t, name, a.body, "What people say.", `href="https://farcast.one/">`)
	}
	missing := w.get("/nothing/")
	if !strings.Contains(missing.body, plainBar) || strings.Contains(missing.body, "aria-current") || strings.Contains(missing.body, sheetAt) {
		t.Error("a page that is not there does not stand in the first page's frame")
	}
	if got := w.page("/", http.StatusOK); got != firstPage {
		t.Error("the first page is not sent as the builder wrote it")
	}
	// The frame file itself is no page of the site.
	for _, at := range []string{"/" + frameName, "/../" + frameName, "/board/" + frameName} {
		if a := w.get(at); a.status == http.StatusOK && strings.Contains(a.body, "What people say.") {
			t.Errorf("%s serves the frame file", at)
		}
	}
	// A frame file can be named, wherever it lies.
	other := filepath.Join(t.TempDir(), "another-name.html")
	write(t, other, strings.Replace(boardFrame(), "Conversations</a>", "Talk</a>", 1))
	site, err := newSite(smallSite(t), other, newPretended(), own, farcast.Log())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(site.frame.beforeBody, "Talk</a>") {
		t.Error("the named frame file was not taken")
	}
}

// lockedList is the list of conversations of a site whose storage is locked
// when it starts.
func lockedList(t *testing.T) answer {
	t.Helper()
	w := newWorld(t)
	w.store.fail(farcast.ErrStorageSealed)
	return w.get("/board/")
}
