// Command build writes the website of farcast.one.
//
// It reads the pages in website/pages, puts the bar, the foot and the HTML <head>
// they share around each, and writes plain HTML into website/site. That folder is
// the whole site but its board: any web server can serve it, and nothing in it
// runs. The board comes from the program that will serve farcast.one. It is to cut
// website/frame.html in two and send each page of the board between the halves.
//
//	go run ./website/build          write the site, frame.html and docs/sitemap.md
//	go run ./website/build -ready   the same, and fail while a blank is left
//
// A page's source is HTML with a few short tags of its own, listed in
// website/README.md, so that a page is mostly its words.
package main

import (
	"errors"
	"flag"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A source is one page as it was read.
type source struct {
	page
	desc  string // for search engines and shared links
	rests string // the documents its claims rest on, for docs/sitemap.md
	body  string
}

func main() {
	root := flag.String("root", "website", "the website's folder")
	ready := flag.Bool("ready", false, "fail while a page still has a blank to fill in")
	flag.Parse()
	if err := run(*root, *ready); err != nil {
		fmt.Fprintln(os.Stderr, "website:", err)
		os.Exit(1)
	}
}

func run(root string, ready bool) error {
	files, blanks, err := build(root)
	if err != nil {
		return err
	}
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%d pages written\n", len(pages))
	for _, b := range blanks {
		fmt.Println("blank:", b)
	}
	if ready && len(blanks) > 0 {
		return fmt.Errorf("%d blanks are left, so the site is not ready to publish", len(blanks))
	}
	return nil
}

// build returns every file it would write, by its path under root, and the
// blanks that are still in the pages.
func build(root string) (map[string]string, []string, error) {
	out := map[string]string{}
	var blanks []string
	var all []source
	for _, p := range pages {
		s, err := read(root, p)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, s)
		body, err := expand(s)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", p.file(), err)
		}
		for _, m := range blank.FindAllStringSubmatch(body, -1) {
			blanks = append(blanks, p.path+"  "+m[1])
		}
		out[filepath.Join("site", p.path, "index.html")] = shell(s, body)
	}
	out["frame.html"] = shell(board, "")
	out[filepath.Join("docs", "sitemap.md")] = sitemap(all)
	return out, blanks, nil
}

func read(root string, p page) (source, error) {
	s := source{page: p}
	b, err := os.ReadFile(filepath.Join(root, "pages", p.file()))
	if errors.Is(err, fs.ErrNotExist) {
		return s, fmt.Errorf("%s has no page: write pages/%s", p.path, p.file())
	}
	if err != nil {
		return s, err
	}
	head, body, ok := strings.Cut(string(b), "\n---\n")
	if !ok {
		return s, fmt.Errorf("pages/%s has no line of three dashes after its head", p.file())
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch key {
		case "desc":
			s.desc = value
		case "rests":
			s.rests = value
		default:
			return s, fmt.Errorf("pages/%s: unknown line %q in the head", p.file(), line)
		}
	}
	if s.desc == "" || s.rests == "" {
		return s, fmt.Errorf("pages/%s needs desc and rests", p.file())
	}
	s.body = strings.TrimSpace(body)
	return s, nil
}

// ------------------------------------------------------------ short tags ---

var (
	tag   = regexp.MustCompile(`<(/?)(section|open|close|ask|cards|steps|card|step|beside|limit|contents|blank)((?:\s+[a-z-]+(?:="[^"]*")?)*)\s*(/?)>`)
	attr  = regexp.MustCompile(`([a-z-]+)(?:="([^"]*)")?`)
	blank = regexp.MustCompile(`<span class="blank">([^<]*)</span>`)
	open  = regexp.MustCompile(`<section id="([^"]+)">\s*<open [^>]*title="([^"]+)"`)
)

// expand turns the short tags of a page into the theme's own markup.
func expand(s source) (string, error) {
	var fail error
	var stack []string // the closing markup of every short tag that is open
	first := !strings.Contains(s.body, "<h1")
	end := func(name, closing string) { stack = append(stack, name+"\x00"+closing) }
	text := tag.ReplaceAllStringFunc(s.body, func(t string) string {
		m := tag.FindStringSubmatch(t)
		name, a := m[2], attrs(m[3])
		if m[1] == "/" {
			if len(stack) == 0 {
				fail = errors.Join(fail, fmt.Errorf("</%s> closes nothing", name))
				return ""
			}
			was, closing, _ := strings.Cut(stack[len(stack)-1], "\x00")
			stack = stack[:len(stack)-1]
			if was != name {
				fail = errors.Join(fail, fmt.Errorf("</%s> closes <%s>", name, was))
			}
			return closing
		}
		need := func(keys ...string) {
			for _, k := range keys {
				if a[k] == "" {
					fail = errors.Join(fail, fmt.Errorf("<%s> needs %s", name, k))
				}
			}
		}
		switch name {
		case "section":
			// The first section of a page is its head, unless the page brings a
			// title of its own.
			if first {
				end("section", "</div>\n</section>")
				return `<section class="section masthead"` + id(a) + ">\n" + `<div class="pane">`
			}
			class := "section"
			if a["kind"] != "" {
				class += " " + a["kind"]
			}
			end(name, "</section>")
			return `<section class="` + class + `"` + id(a) + `>`
		case "open":
			need("label", "title")
			h, label, class := "h2", a["label"], "pane opening"
			if first {
				h, class, first = "h1", "words", false
				if up := s.parent(); up != "" {
					label = `<a href="` + up + `">` + label + `</a>`
				}
			}
			end(name, "</div>\n</div>")
			return `<div class="` + class + `">` + "\n" + `<hgroup><p class="label">` + label + "</p>\n<" + h + ">" + a["title"] + "</" + h + "></hgroup>\n<div>"
		case "close":
			button := ""
			if a["to"] != "" {
				need("say")
				button = `<a class="button" data-kind="quiet" href="` + a["to"] + `">` + a["say"] + `</a>`
			}
			end(name, "</p>"+button+"</div>")
			return `<div class="pane closing"><p>`
		case "ask":
			need("q")
			end(name, "</div></details>")
			return `<details class="more"><summary>` + a["q"] + `</summary><div class="flow">`
		case "cards", "steps":
			need("n")
			element, class := "div", "cards"
			if name == "steps" {
				element, class = "ol", "cards counted"
			}
			o := `<` + element + ` class="` + class + `" data-across="` + a["n"] + `"`
			if a["parts"] != "" {
				o += ` data-parts="` + a["parts"] + `"`
			}
			if name == "steps" {
				need("label")
				o += ` role="list" aria-label="` + a["label"] + `"`
			}
			end(name, "</"+element+">")
			return o + ">"
		case "card", "step":
			need("t")
			element := "div"
			if name == "step" {
				element = "li"
			}
			title, class, top := a["t"], "pane", ""
			if a["to"] != "" {
				title = `<a href="` + a["to"] + `">` + title + `</a>`
				element, class = "article", "pane door"
			}
			if i := a["icon"]; i != "" {
				if icons[i] == "" {
					fail = errors.Join(fail, fmt.Errorf("no icon %q", i))
				}
				top = `<div class="top"><svg class="icon" viewBox="0 0 24 24" aria-hidden="true">` + icons[i] + `</svg></div>` + "\n"
			}
			o := "<" + element + ` class="` + class + `"` + id(a)
			if _, wide := a["wide"]; wide {
				o += " data-wide"
			}
			end(name, "</"+element+">")
			if a["amount"] != "" {
				return o + `>` + top + `<h3 class="amount"><small>` + a["amount"] + `</small> ` + title + `</h3>`
			}
			if a["state"] != "" {
				return o + `>` + top + `<h3 class="mark" data-state="` + a["state"] + `">` + title + `</h3>`
			}
			return o + `>` + top + `<h3>` + title + `</h3>`
		case "beside":
			need("t")
			end(name, "</div></div>")
			o := `<div class="pane halves"` + id(a) + `><div class="flow"><h3>` + a["t"] + `</h3>`
			if _, limit := a["limit"]; limit {
				o += `<p class="mark" data-state="limit">The limit</p>`
			}
			return o + `</div><div class="flow">`
		case "limit":
			end(name, "</p>")
			return `<p class="limit"><span class="mark" data-state="limit">The limit</span> `
		case "blank":
			end(name, "</span>")
			return `<span class="blank">`
		case "contents":
			return contents(s.body)
		}
		return t
	})
	if len(stack) > 0 {
		name, _, _ := strings.Cut(stack[len(stack)-1], "\x00")
		fail = errors.Join(fail, fmt.Errorf("<%s> is never closed", name))
	}
	return text, fail
}

func attrs(s string) map[string]string {
	m := map[string]string{}
	for _, a := range attr.FindAllStringSubmatch(s, -1) {
		m[a[1]] = a[2]
	}
	return m
}

func id(a map[string]string) string {
	if a["id"] == "" {
		return ""
	}
	return ` id="` + a["id"] + `"`
}

// contents lists the sections of a page that have a name to link to, as stops
// on the way down.
func contents(body string) string {
	var b strings.Builder
	b.WriteString(`<nav class="way" aria-labelledby="here"><h2 class="label" id="here">On this page</h2><ul>`)
	for _, m := range open.FindAllStringSubmatch(body, -1) {
		b.WriteString(`<li><a href="#` + m[1] + `">` + m[2] + `</a></li>`)
	}
	b.WriteString(`</ul></nav>`)
	return b.String()
}

// ------------------------------------------------- what every page shares ---

func shell(s source, body string) string {
	title := s.title + " · FarCast"
	if s.path == "/" {
		title = "FarCast: " + strings.ToLower(s.title[:1]) + s.title[1:]
	}
	e := html.EscapeString
	wide := `(min-width: 1600px) or ((min-width: 900px) and (min-resolution: 1.5dppx))`
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + e(title) + `</title>
<meta name="description" content="` + e(s.desc) + `">
<meta name="color-scheme" content="dark">
<meta name="theme-color" content="#0d1519">
<link rel="canonical" href="https://farcast.one` + s.path + `">
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="preload" as="image" type="image/avif" href="/theme/golden-hour-4k.avif" media="` + wide + `">
<link rel="preload" as="image" type="image/avif" href="/theme/golden-hour.avif" media="not (` + wide + `)">
<link rel="stylesheet" href="/theme/golden-hour.css">
</head>
<body>
<a class="skip" href="#main">Skip to the page</a>
<header class="site-bar">
<a class="brand" href="/">FarCast</a>
<button class="menu-button" type="button" popovertarget="site-menu">Menu</button>
<nav class="site-menu" id="site-menu" popover aria-label="Main"><ul>
` + menu(s.path) + `</ul></nav>
</header>
` + kin(s.path) + `<main id="main">
` + body + `
</main>
<footer class="section site-foot">
<div class="pane index">
<div class="flow">
<a class="brand" href="/">FarCast</a>
<p class="quiet small">` + footnote + `</p>
</div>
<nav aria-label="Every page">
` + foot() + `</nav>
</div>
</footer>
</body>
</html>
`
}

// here marks the link to the page a reader is on. The board's address stands
// for all its pages, so there the link is marked as the part they are in.
func here(p, at string) string {
	if p == at && p == board.path {
		return ` aria-current="true"`
	}
	if p == at {
		return ` aria-current="page"`
	}
	return ""
}

func menu(at string) string {
	var b strings.Builder
	list := func(class, label, id string, ps []string) {
		if len(ps) == 0 {
			return
		}
		fmt.Fprintf(&b, `<div class="%s"><p class="label" id="%s">%s</p><ul aria-labelledby="%s">`, class, id, label, id)
		for _, p := range ps {
			q := byPath[p]
			fmt.Fprintf(&b, `<li><a href="%s"%s><span><b>%s</b></span> <small>%s</small></a></li>`, p, here(p, at), q.title, q.question)
		}
		b.WriteString("</ul></div>\n")
	}
	for _, f := range bar {
		if f.alone() {
			fmt.Fprintf(&b, `<li><a href="%s"%s><b>%s</b></a></li>`+"\n", f.first, here(f.first, at), f.name)
			continue
		}
		id, current := "menu-"+strings.Trim(f.first, "/"), ""
		if f.holds(at) {
			current = ` aria-current="true"`
		}
		q := byPath[f.first]
		fmt.Fprintf(&b, `<li><button type="button" popovertarget="%s" tabindex="0"%s>%s</button>`+"\n", id, current, f.name)
		fmt.Fprintf(&b, `<div class="family" id="%s" popover>`+"\n", id)
		fmt.Fprintf(&b, `<a class="head" href="%s"%s><b>%s</b> <small>%s</small></a>`+"\n", f.first, here(f.first, at), q.title, q.question)
		list("pages", "In this part", id+"-pages", f.pages)
		list("also", "See also", id+"-also", f.also)
		b.WriteString("</div></li>\n")
	}
	return b.String()
}

// kin names the pages of one family under the bar, on each of them.
func kin(at string) string {
	top := "/" + strings.Split(at, "/")[1] + "/"
	if at == "/" || at == top {
		return ""
	}
	o := `<nav class="pane kin" aria-label="` + byPath[top].title + `"><ul><li><a href="` + top + `">Overview</a></li>`
	for _, p := range pages {
		if p.parent() == top {
			o += `<li><a href="` + p.path + `"` + here(p.path, at) + `>` + p.title + `</a></li>`
		}
	}
	return o + "</ul></nav>\n"
}

func foot() string {
	var b strings.Builder
	for _, g := range footer {
		b.WriteString("<section><h2>" + g.name + `</h2><ul class="links">`)
		for _, p := range g.pages {
			b.WriteString(`<li><a href="` + p + `">` + byPath[p].title + `</a></li>`)
		}
		b.WriteString("</ul></section>\n")
	}
	return b.String()
}
