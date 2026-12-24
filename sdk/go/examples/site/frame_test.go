package main

import (
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	farcast "github.com/sofmon/farcast/sdk/go"
)

func TestTheFrameIsCutFromAFinishedPage(t *testing.T) {
	f, err := cutFrame(firstPage)
	if err != nil {
		t.Fatal(err)
	}
	if f.origin != "https://farcast.one" {
		t.Errorf("the site's own address is read as %q", f.origin)
	}
	// Nothing is lost in the cut: with the page's own title, description,
	// address and body, the frame gives the page back, byte for byte.
	if got := f.page("FarCast: a small site", "A site for the tests.", "/",
		`<section class="section hero"><div class="pane"><h1>A small site</h1><svg><title>A drawing</title></svg></div></section>`); got != firstPage {
		t.Errorf("the frame does not give its own page back:\n%s", got)
	}

	// The title and the description are text, whatever they hold.
	page := f.page(`</title><script>alert(1)</script>`, `"><script>alert(2)</script>`, "/board/", "<p>The body.</p>")
	has(t, "the page", page, "<title>&lt;/title&gt;&lt;script&gt;alert(1)&lt;/script&gt;</title>",
		`content="&#34;&gt;&lt;script&gt;alert(2)&lt;/script&gt;">`, `<link rel="canonical" href="https://farcast.one/board/">`,
		"<main id=\"main\">\n<p>The body.</p>\n</main>")
	hasNot(t, "the page", page, "<script>")
	// A page with no address of its own names none.
	hasNot(t, "a page with no address", f.page("Nothing", "Nothing.", "", ""), "canonical")
}

func TestAPageThatIsNoFrameIsRefused(t *testing.T) {
	for name, change := range map[string]func(string) string{
		"no title":          func(s string) string { return strings.Replace(s, "<title>", "<h1>", 1) },
		"two titles":        func(s string) string { return strings.Replace(s, "<title>", "<title></title><title>", 1) },
		"no description":    func(s string) string { return strings.Replace(s, `name="description"`, `name="about"`, 1) },
		"no address":        func(s string) string { return strings.Replace(s, `rel="canonical"`, `rel="other"`, 1) },
		"a plain address":   func(s string) string { return strings.Replace(s, "https://farcast.one/", "http://farcast.one/", 1) },
		"no address at all": func(s string) string { return strings.Replace(s, "https://farcast.one/", "", 1) },
		"no body":           func(s string) string { return strings.Replace(s, `<main id="main">`, `<main>`, 1) },
		"two bodies":        func(s string) string { return s + "<main id=\"main\">\n\n</main>" },
		"an open body":      func(s string) string { return strings.Replace(s, "</main>", "", 1) },
		"no head":           func(s string) string { return strings.Replace(s, "</head>", "", 1) },
		"nothing":           func(string) string { return "" },
	} {
		if _, err := cutFrame(change(firstPage)); err == nil {
			t.Errorf("%s: the page was taken for a frame", name)
		}
	}
}

// ---- the site as the builder wrote it ----

// realSite is the finished site in this repository. Outside the repository,
// where somebody fetched the SDK alone, it is not there, and these tests have
// nothing to say.
func realSite(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "website", "site")
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Skip("the site is not here: these tests run in FarCast's own repository")
	}
	return dir
}

// The program takes its frame from the builder's first page. If the builder
// changes what that page looks like, this fails before the program does.
func TestTheRealSitesFirstPageIsAFrame(t *testing.T) {
	dir := realSite(t)
	raw, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	f, err := cutFrame(page)
	if err != nil {
		t.Fatal(err)
	}
	if f.origin != "https://farcast.one" {
		t.Errorf("the site's own address is read as %q", f.origin)
	}
	between := func(open, close string) string {
		_, rest, _ := strings.Cut(page, open)
		inner, _, _ := strings.Cut(rest, close)
		return inner
	}
	title := html.UnescapeString(between(titleOpen, titleClose))
	desc := html.UnescapeString(between(descOpen, valueClose))
	if got := f.page(title, desc, "/", between(bodyOpen, bodyClose)); got != page {
		t.Error("the frame does not give the first page back, byte for byte")
	}
	// The first page stands behind no title of the bar, so its bar marks no
	// page as the one a reader is on. A board's page would carry that mark
	// to the wrong place.
	around := f.beforeTitle + f.beforeDesc + f.beforeAddress + f.beforeBody + f.afterBody
	hasNot(t, "the frame", around, "aria-current")
	has(t, "the frame", around, `<header class="site-bar">`, `<footer class="section site-foot">`, `href="/theme/golden-hour.css"`)
}

// The whole site and the board, as it will run: every page the builder wrote
// is served at its address, and a page of the board stands in the same frame,
// with every link of that frame leading somewhere.
func TestTheRealSiteWithABoard(t *testing.T) {
	dir := realSite(t)
	w := newWorldOver(t, dir)
	w.fill()

	served := 0
	err := filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, name)
		at := "/" + filepath.ToSlash(rel)
		want, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if _, known := kinds[filepath.Ext(name)]; !known {
			t.Errorf("%s is a file of the site and of a kind the program does not serve", at)
			return nil
		}
		if got := w.page(at, http.StatusOK); got != string(want) {
			t.Errorf("%s is not served as the builder wrote it", at)
		}
		if strings.HasSuffix(at, "/index.html") {
			if got := w.page(strings.TrimSuffix(at, "index.html"), http.StatusOK); got != string(want) {
				t.Errorf("%s is not served at its folder's address", at)
			}
		}
		served++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if served < 20 {
		t.Errorf("only %d files of the site were found", served)
	}

	link := regexp.MustCompile(`href="(/[^"#]*)`)
	for _, at := range []string{"/board/", "/board/photos-for-five/", "/board/never-was/", "/nothing/"} {
		page := w.get(at).body
		has(t, at, page, `<header class="site-bar">`, `<footer class="section site-foot">`)
		for _, m := range link.FindAllStringSubmatch(page, -1) {
			if a := w.get(m[1]); a.status != http.StatusOK {
				t.Errorf("%s links to %s, which answers %d", at, m[1], a.status)
			}
		}
		for _, no := range []string{"<script", "<style", " style=", "<iframe", "<img", "data:image", "http://", "@import"} {
			if strings.Contains(page, no) {
				t.Errorf("%s contains %s", at, no)
			}
		}
		// One form at most, the board's own. No page the builder wrote has
		// one, so on the real site this is the only form there is.
		if n := strings.Count(page, "<form"); n > 1 || n != strings.Count(page, `<form class="pane board-form" method="post" action="/board/write">`) {
			t.Errorf("%s has %d forms, or one that is not the board's own", at, n)
		}
	}
	// The real site says how to reach its owner, and the form leads there.
	has(t, "the form", w.page(writeAt, http.StatusOK), `href="`+contactAt+`"`)
	if !strings.Contains(w.page("/about/", http.StatusOK), ` id="contact"`) {
		t.Errorf("the form leads to %s, and that page has no such place", contactAt)
	}

	// The board is written with the theme's own parts. If the theme drops
	// one, the board would stand there unstyled, so it is noticed here. What
	// the form needs beyond the theme is in the program's own sheet, which
	// the board's pages load, and which uses the theme's colours and sizes.
	css, err := os.ReadFile(filepath.Join(dir, "theme", "golden-hour.css"))
	if err != nil {
		t.Fatal(err)
	}
	class := regexp.MustCompile(`class="([^"]+)"`)
	pages := w.page("/board/", http.StatusOK) + w.page("/board/photos-for-five/", http.StatusOK) + w.get("/nothing/").body + w.page(writeAt, http.StatusOK) + w.page(writeAt+"?do=back", http.StatusOK)
	for _, m := range class.FindAllStringSubmatch(pages, -1) {
		for name := range strings.FieldsSeq(m[1]) {
			if !strings.Contains(string(css), "."+name) && !strings.Contains(string(sheet), "."+name) {
				t.Errorf("the pages use the class %q, which neither the theme nor the form's sheet has", name)
			}
		}
	}
	has(t, "a page of the board", pages, `<link rel="stylesheet" href="`+sheetAt+`">`)
	hasNot(t, "a page the builder wrote", w.page("/ideas/", http.StatusOK), sheetAt)
	for _, token := range regexp.MustCompile(`var\((--[a-z0-9-]+)`).FindAllStringSubmatch(string(sheet), -1) {
		if !strings.Contains(string(css), token[1]+":") {
			t.Errorf("the form's sheet uses %s, which the theme does not set", token[1])
		}
	}
	for _, no := range []string{"url(", "@import", "http://", "https://"} {
		if strings.Contains(string(sheet), no) {
			t.Errorf("the form's sheet holds %s: nothing comes from elsewhere", no)
		}
	}

	// And with the storage locked, the real pages are served as before.
	w.store.fail(farcast.ErrStorageSealed)
	w.clock.pass(lookEvery)
	w.page("/board/", http.StatusOK)
	w.page("/ideas/", http.StatusOK)
}
