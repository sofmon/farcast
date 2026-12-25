package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = ".."

func built(t *testing.T) map[string]string {
	t.Helper()
	files, _, err := build(root)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The pages in site/ are what the sources say now.
func TestSiteIsBuilt(t *testing.T) {
	for name, want := range built(t) {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Errorf("%s is not what its source says: run go run ./website/build", name)
		}
	}
}

// Every page but the first stands behind one title of the bar, and in the foot,
// and so does the board, which is not written here.
func TestEveryPageIsListedOnce(t *testing.T) {
	behind, listed := map[string]int{}, map[string]int{}
	for _, f := range bar {
		behind[f.first]++
		for _, p := range f.pages {
			behind[p]++
		}
	}
	for _, g := range footer {
		for _, p := range g.pages {
			listed[p]++
		}
	}
	want := append([]page{board.page}, pages[1:]...)
	for _, p := range want {
		if behind[p.path] != 1 || listed[p.path] != 1 {
			t.Errorf("%s: %d times in the bar and %d in the foot, want once in each", p.path, behind[p.path], listed[p.path])
		}
	}
	if len(behind) != len(want) || len(listed) != len(want) {
		t.Errorf("the bar has %d pages and the foot %d, want %d", len(behind), len(listed), len(want))
	}
}

// The program that will serve the site cuts frame.html and the first page at
// these marks, and puts pages of its own between them. Each mark is there
// once, in this order, and the description and the address end where the
// program looks for their end.
func TestFrame(t *testing.T) {
	files := built(t)
	for _, name := range []string{"frame.html", filepath.Join("site", "index.html")} {
		rest := files[name]
		head, _, _ := strings.Cut(rest, "</head>")
		for _, mark := range []string{"<title>", "</title>", `<meta name="description" content="`, `<link rel="canonical" href="https://farcast.one/`, "</head>", "<main id=\"main\">\n", "\n</main>"} {
			in := files[name]
			if strings.HasSuffix(mark, `title>`) { // a drawing may have a title too
				in = head
			}
			if n := strings.Count(in, mark); n != 1 {
				t.Errorf("%s has %q %d times, want once", name, mark, n)
			}
			_, after, ok := strings.Cut(rest, mark)
			if !ok {
				t.Errorf("%s: %q is missing, or stands before a mark it should follow", name, mark)
				break
			}
			rest = after
			if strings.HasPrefix(mark, "<meta") || strings.HasPrefix(mark, "<link") {
				if value, _, ok := strings.Cut(rest, "\">\n"); !ok || strings.Contains(value, `"`) {
					t.Errorf("%s: what follows %q does not end in a quote, a bracket and a new line", name, mark)
				}
			}
		}
	}
	frame := files["frame.html"]
	if !strings.Contains(frame, "<main id=\"main\">\n\n</main>") {
		t.Error("the frame is not empty")
	}
	// The bar marks the board's own title, and nothing else.
	if strings.Contains(frame, `aria-current="page"`) {
		t.Error("the frame marks a page as the one a reader is on, and it serves many")
	}
	marked := strings.Count(frame, "\n<li><a href=\"/board/\" aria-current=\"true\"><b>"+board.title+"</b>")
	if all := strings.Count(frame, "aria-current"); marked != 1 || all != 1 {
		t.Errorf("the frame has %d marks and %d on the board's title in the bar, want that one alone", all, marked)
	}
	// It lies beside the site and not in it, or it would be served as a page.
	for _, p := range []string{"frame.html", "board"} {
		if _, err := os.Stat(filepath.Join(root, "site", p)); err == nil {
			t.Errorf("site/%s is there: the board's address belongs to the program", p)
		}
	}
}

// The board is one click away on every page: its title in the bar is a link of
// its own, and not a button that opens a sheet first.
func TestBoardIsOneClickAway(t *testing.T) {
	for name, text := range built(t) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		menu, _, _ := strings.Cut(text, "</header>")
		if n := strings.Count(menu, "\n<li><a href=\"/board/\""); n != 1 {
			t.Errorf("%s: the board has %d titles in the bar, want one", name, n)
		}
		if n := strings.Count(menu, `href="/board/"`); n != 1 {
			t.Errorf("%s: the bar leads to the board %d times, want once", name, n)
		}
	}
}

var (
	href    = regexp.MustCompile(`href="([^"]*)"`)
	ids     = regexp.MustCompile(` id="([^"]+)"`)
	heading = regexp.MustCompile(`<h([1-6])[ >]`)
	picture = regexp.MustCompile(`url\("([^"]*)"\)`)
)

// The one address outside the site that a page may lead to.
const sourceCode = "https://github.com/sofmon/farcast"

// Every link leads to a page, the board, a place on a page, a file of the site
// or the code.
func TestLinks(t *testing.T) {
	files := built(t)
	places := map[string]bool{board.path: true, "/favicon.svg": true, "/theme/golden-hour.css": true, "/theme/golden-hour.avif": true, "/theme/golden-hour-4k.avif": true}
	for _, p := range pages {
		text := files[filepath.Join("site", p.path, "index.html")]
		places[p.path] = true
		for _, m := range ids.FindAllStringSubmatch(text, -1) {
			if places[p.path+"#"+m[1]] {
				t.Errorf("%s has two places named %s", p.path, m[1])
			}
			places[p.path+"#"+m[1]] = true
		}
	}
	for _, p := range pages {
		for _, m := range href.FindAllStringSubmatch(files[filepath.Join("site", p.path, "index.html")], -1) {
			to := m[1]
			if strings.HasPrefix(to, "#") {
				to = p.path + to
			}
			if !places[to] && !strings.HasPrefix(to, "https://farcast.one/") && to != sourceCode && !strings.HasPrefix(to, "mailto:") {
				t.Errorf("%s links to %s, which is not there", p.path, m[1])
			}
		}
	}
}

// The pictures the theme and the pages name are files of the site.
func TestPicturesAreThere(t *testing.T) {
	css, err := os.ReadFile(filepath.Join(root, "site", "theme", "golden-hour.css"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"favicon.svg"}
	for _, m := range picture.FindAllStringSubmatch(string(css), -1) {
		want = append(want, "theme/"+m[1])
	}
	if !strings.Contains(strings.Join(want, " "), "theme/logo.svg") {
		t.Error("the theme does not show the logo")
	}
	for _, name := range want {
		if _, err := os.Stat(filepath.Join(root, "site", filepath.FromSlash(name))); err != nil {
			t.Error(err)
		}
	}
}

// A page a FarCast serves may load from its own address alone, so the pages
// have no script, no style of their own and nothing from elsewhere.
func TestNothingFromElsewhere(t *testing.T) {
	for name, text := range built(t) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, no := range []string{"<script", "<style", " style=", "<form", "<iframe", "<img", "data:image", "http://", "@import"} {
			if strings.Contains(text, no) {
				t.Errorf("%s contains %s", name, no)
			}
		}
	}
}

// Headings go down one step at a time, and a page has one title.
func TestHeadings(t *testing.T) {
	for name, text := range built(t) {
		if !strings.HasSuffix(name, ".html") || name == "frame.html" {
			continue
		}
		text = text[strings.Index(text, `<main`):strings.Index(text, `</main>`)]
		if n := strings.Count(text, "<h1"); n != 1 {
			t.Errorf("%s has %d titles", name, n)
		}
		last := 1
		for _, m := range heading.FindAllStringSubmatch(text, -1) {
			level := int(m[1][0] - '0')
			if level > last+1 {
				t.Errorf("%s: a heading of level %d follows one of level %d", name, level, last)
			}
			last = level
		}
	}
}

// Every page but the first has one head, before anything else, with a stop for
// each section that has a name. The theme times the dusk by it.
func TestHeads(t *testing.T) {
	stop := regexp.MustCompile(`<li><a href="#([^"]+)">`)
	named := regexp.MustCompile(`<section class="section[^"]*" id="([^"]+)">`)
	files := built(t)
	for i, p := range pages {
		text := files[filepath.Join("site", p.path, "index.html")]
		want := 1
		if i == 0 {
			want = 0
		}
		if n := strings.Count(text, "masthead"); n != want {
			t.Errorf("%s has %d heads, want %d", p.path, n, want)
			continue
		}
		if want == 0 {
			continue
		}
		_, main, _ := strings.Cut(text, `<main id="main">`)
		head, rest, _ := strings.Cut(main, "</section>")
		if !strings.HasPrefix(strings.TrimSpace(head), `<section class="section masthead">`) {
			t.Errorf("%s does not begin with its head", p.path)
		}
		var stops, sections []string
		for _, m := range stop.FindAllStringSubmatch(head, -1) {
			stops = append(stops, m[1])
		}
		for _, m := range named.FindAllStringSubmatch(rest, -1) {
			sections = append(sections, m[1])
		}
		if len(stops) == 0 || strings.Join(stops, " ") != strings.Join(sections, " ") {
			t.Errorf("%s: the stops are %v and the sections %v", p.path, stops, sections)
		}
	}
}

var (
	row     = regexp.MustCompile(`<(div|ol) class="cards[^"]*" data-across="\d" data-parts="(\d)"[^>]*>`)
	element = regexp.MustCompile(`<(/?)([a-z][a-z0-9]*)[^>]*?(/?)>`)
)

// Cards that share their rows say how many parts they have, and a card with
// more parts than that would print them on top of each other.
func TestCardsHaveRoom(t *testing.T) {
	for name, text := range built(t) {
		for _, m := range row.FindAllStringSubmatchIndex(text, -1) {
			room, depth, parts := int(text[m[4]]-'0'), 0, 0
			for _, e := range element.FindAllStringSubmatch(text[m[0]:], -1) {
				if e[1] == "/" {
					depth--
				} else {
					switch depth {
					case 1:
						parts = 0
					case 2:
						parts++
					}
					if e[3] == "" && e[2] != "br" {
						depth++
					}
				}
				if parts > room {
					t.Errorf("%s: a card with %d parts stands in a row made for %d", name, parts, room)
					break
				}
				if depth == 0 {
					break
				}
			}
		}
	}
}

// Words the site must not use of FarCast, because they are not true or send a
// reader the wrong way. README.md gives the reason for each.
func TestWords(t *testing.T) {
	no := regexp.MustCompile(`(?i)(computer of your own|your own computer in the cloud|private computer|end-to-end encrypted|unhackable|military.grade|cannot be hacked|the cloud is blind|bill is capped|never costs? more than|always online|zero.knowledge|works on any cloud|runs on any cloud|100% private|completely private|anonymous)`)
	for name, text := range built(t) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, m := range no.FindAllString(plain(text), -1) {
			t.Errorf("%s says %q", name, m)
		}
	}
}
