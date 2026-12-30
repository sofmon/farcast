package main

import "strings"

// A page has an address, a title and the one question it answers.
type page struct{ path, title, question string }

// file is the page's source, under pages.
func (p page) file() string {
	if p.path == "/" {
		return "home.html"
	}
	return strings.Trim(p.path, "/") + ".html"
}

// parent is the first page of the family a page stands under, or "".
func (p page) parent() string {
	parts := strings.Split(strings.Trim(p.path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return "/" + parts[0] + "/"
}

var pages = []page{
	{"/", "Turn a public cloud into your own private space", "What is it, in one minute?"},

	{"/what-it-is/", "What is FarCast?", "What is it, in ordinary words?"},
	{"/what-it-is/clouds/", "The clouds it runs on", "Which cloud provider do I need, and can I choose?"},
	{"/open-source/", "Open to everyone, for good", "What does FarCast itself cost, and can I see the code?"},
	{"/ideas/", "Bring an idea, not the code", "How can I take part?"},
	{"/names/", "Words and names", "What does this word mean?"},
	{"/about/", "About this website", "Who makes this, and does the site run on FarCast?"},

	{"/privacy/", "What stays private", "Who can see my files, and what I do?"},
	{"/privacy/what-the-cloud-sees/", "What the cloud provider still sees", "What exactly is not hidden?"},
	{"/trouble/", "When something goes wrong", "What if I lose my device, or something breaks or is stolen?"},

	{"/cost/", "What it costs", "What will I pay, and can the bill run away?"},
	{"/leaving/", "Closing it down", "How do I leave, and what stays behind?"},

	{"/apps/", "What you can run", "What can I run on it?"},
	{"/apps/publishing/", "Opening an app to the internet", "Can I put my website on it?"},
	{"/ai/", "Private AI", "Can I use AI without handing my words to an AI company?"},
	{"/map/", "Everything on one map", "What does it look like, and on which devices?"},

	{"/how-it-works/", "How it works", "What are the parts, and what does each one do?"},
	{"/how-it-works/in-and-out/", "What gets in and out", "How are my apps kept to what I agreed, and how do I get in?"},
	{"/how-it-works/files-and-keys/", "How your files are locked", "How are my files locked, and where are the keys?"},
	{"/how-it-works/spending/", "The spending guard", "How does FarCast know what I spend, and what does it switch off?"},
	{"/how-it-works/running-an-app/", "From code to a running app", "What do I add to my code, and what happens after I say run?"},
	{"/how-it-works/cloud-access/", "The access you give it", "What do I paste into the cloud provider’s site, and what does it allow?"},
	{"/how-it-works/why/", "Why it is built this way", "What was chosen, what was turned down, and what does it cost me?"},

	{"/your-own/", "Get your own FarCast", "What does it take to have one?"},
	{"/today/", "What works today", "What is finished, and what comes next?"},
	{"/today/how-we-test/", "How we test it", "Why should I believe any of this?"},
}

// The board is the one part of the site that is not written here. The program
// that will serve the site writes its pages from what people post, and sends
// each inside a copy of frame.html. It puts its own title, description and
// address in place of these, so nobody reads desc. Whoever changes the title
// changes boardTitle in that program's words.go too.
var board = source{
	page: page{"/board/", "Conversations", "What do others say, and where can I write?"},
	desc: "What people say about FarCast: ideas, questions and doubts. Read along, or write something yourself.",
}

var byPath = func() map[string]page {
	m := map[string]page{board.path: board.page}
	for _, p := range pages {
		m[p.path] = p
	}
	return m
}()

// A family is one title of the bar, and what its sheet holds. A title with
// nothing behind it but its first page has no sheet: it is a link to that page.
type family struct {
	name, first string
	pages, also []string
}

func (f family) alone() bool { return len(f.pages)+len(f.also) == 0 }

func (f family) holds(at string) bool {
	if at == f.first {
		return true
	}
	for _, p := range f.pages {
		if p == at {
			return true
		}
	}
	return false
}

var bar = []family{
	{"What it is", "/what-it-is/", []string{"/what-it-is/clouds/", "/open-source/", "/ideas/", "/names/", "/about/"}, []string{"/map/", "/how-it-works/why/"}},
	{"Privacy", "/privacy/", []string{"/privacy/what-the-cloud-sees/", "/trouble/"}, []string{"/how-it-works/files-and-keys/", "/how-it-works/in-and-out/"}},
	{"Cost", "/cost/", []string{"/leaving/"}, []string{"/open-source/", "/how-it-works/spending/", "/your-own/"}},
	{"Apps and AI", "/apps/", []string{"/apps/publishing/", "/ai/", "/map/"}, []string{"/how-it-works/running-an-app/", "/how-it-works/in-and-out/"}},
	{"How it works", "/how-it-works/", []string{"/how-it-works/in-and-out/", "/how-it-works/files-and-keys/", "/how-it-works/spending/", "/how-it-works/running-an-app/", "/how-it-works/cloud-access/", "/how-it-works/why/"}, nil},
	{board.title, board.path, nil, nil}, // one click away on every page
	{"Get started", "/your-own/", []string{"/today/", "/today/how-we-test/"}, []string{"/open-source/", "/what-it-is/clouds/", "/how-it-works/cloud-access/"}},
}

// The foot of every page lists every page, the board among them.
var footer = []struct {
	name  string
	pages []string
}{
	{"First questions", []string{"/what-it-is/", "/privacy/", "/cost/", "/apps/", "/how-it-works/", "/your-own/"}},
	{"Living with it", []string{"/map/", "/ai/", "/apps/publishing/", "/what-it-is/clouds/", "/trouble/", "/leaving/"}},
	{"In detail", []string{"/privacy/what-the-cloud-sees/", "/how-it-works/in-and-out/", "/how-it-works/files-and-keys/", "/how-it-works/spending/", "/how-it-works/running-an-app/", "/how-it-works/cloud-access/", "/how-it-works/why/"}},
	{"About", []string{"/open-source/", "/ideas/", "/board/", "/today/", "/today/how-we-test/", "/names/", "/about/"}},
}

const footnote = `Made by Sofmon, open source, and served by a FarCast. No script, no trackers, nothing loaded from anywhere else.`

var icons = map[string]string{
	"lock":   `<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>`,
	"shield": `<path d="M12 3 5 6v5c0 4.5 3 8 7 10 4-2 7-5.5 7-10V6z"/><path d="m9 12 2 2 4-4"/>`,
	"gauge":  `<path d="M4 17a8 8 0 1 1 16 0"/><path d="m12 17 4-6M3 20h18"/>`,
	"person": `<circle cx="12" cy="8" r="3.5"/><path d="M5 20c.8-4 3.5-6 7-6s6.2 2 7 6"/>`,
	"spark":  `<path d="M12 3v5M12 16v5M3 12h5M16 12h5"/><circle cx="12" cy="12" r="2.5"/>`,
	"globe":  `<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.6 2.4 3.8 5.2 3.8 8.5s-1.2 6.1-3.8 8.5c-2.6-2.4-3.8-5.2-3.8-8.5S9.4 5.9 12 3.5z"/>`,
	"cloud":  `<path d="M7 18.5a4.5 4.5 0 0 1-.4-9A5.8 5.8 0 0 1 17.8 11a3.8 3.8 0 0 1-.6 7.5z"/>`,
	"map":    `<rect x="3.5" y="4.5" width="7" height="6" rx="1.5"/><rect x="13.5" y="13.5" width="7" height="6" rx="1.5"/><path d="M10.5 7.5H15a2 2 0 0 1 2 2v4"/>`,
}
