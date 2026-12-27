package main

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// The board's pages are written with the theme's own parts, as
// website/README.md describes them under "Laying out a page": a head, and
// sections of an opening and a body. They hold no script and no style, as no
// page of the site does, and one form: the board's own. What they need that
// the theme does not have is in board.css beside this file.
//
// Everything that comes out of storage goes through html/template, which
// writes it as text wherever it stands. A post cannot bring markup, and an
// address in it is not a link.
var layouts = template.Must(template.New("board").Parse(`
{{define "head"}}<section class="section masthead">
<div class="pane">
<div class="words">
<hgroup><p class="label">{{if .Up}}<a href="{{.Up}}">{{.Label}}</a>{{else}}{{.Label}}{{end}}</p>
<h1>{{.Title}}</h1></hgroup>
<div>
<p>{{.Lead}}</p>
</div>
</div>
{{if .Stops}}<nav class="way" aria-labelledby="here"><h2 class="label" id="here">{{.OnThisPage}}</h2><ul>{{range .Stops}}<li><a href="#{{.ID}}">{{.Say}}</a></li>{{end}}</ul></nav>
{{end}}</div>
</section>
{{end}}

{{define "opening"}}<div class="pane opening">
<hgroup><p class="label">{{.Label}}</p>
<h2>{{.Heading}}</h2></hgroup>
<div>
<p>{{.Lead}}</p>
</div>
</div>
{{end}}

{{define "notice"}}<div class="pane halves"><div class="flow"><h3>{{.Heading}}</h3></div><div class="flow"><p>{{.Sentence}}</p>{{if .To}}<p><a class="button" data-kind="quiet" href="{{.To}}">{{.Say}}</a></p>{{end}}</div></div>
{{end}}

{{define "summary"}}{{with .Summary}}<section class="section" id="summary">
{{template "opening" .Opening}}{{if .Points}}<div class="pane"><ul class="board-summary">
{{range .Points}}<li class="halves"><h3>{{.Topic}}</h3><p>{{template "says" .Says}}</p></li>
{{end}}</ul></div>
{{end}}{{if .Goals}}<div class="cards" data-across="{{.Across}}" data-parts="2">
{{range .Goals}}<article class="pane"{{if .Wide}} data-wide=""{{end}}><h3>{{.Topic}}</h3><p>{{template "says" .Says}}</p></article>
{{end}}</div>
<div class="pane closing"><p>{{.ByAI}}</p><a class="button" data-kind="quiet" href="#write">{{.Missing}}</a></div>
{{end}}</section>
{{end}}{{end}}

{{define "says"}}{{range .}}{{if .To}}<a href="{{.To}}">{{.Words}}</a>{{else}}{{.Words}}{{end}}{{end}}{{end}}

{{define "pager"}}{{with .Pager}}<div class="pane closing board-pager"><p id="pages">{{.Here}}</p><nav aria-labelledby="pages"><ul>
<li>{{if .Before}}<a href="{{.Before}}">{{.SayBefore}}</a>{{else}}<span aria-hidden="true">{{.SayBefore}}</span>{{end}}</li>
{{range .Numbers}}<li>{{if .Here}}<span aria-current="page">{{.N}}</span>{{else if .To}}<a href="{{.To}}">{{.N}}</a>{{else}}<span aria-hidden="true">…</span>{{end}}</li>
{{end}}<li>{{if .After}}<a href="{{.After}}">{{.SayAfter}}</a>{{else}}<span aria-hidden="true">{{.SayAfter}}</span>{{end}}</li>
</ul></nav></div>
{{end}}{{end}}

{{define "list"}}{{template "head" .Head}}
{{template "summary" .}}<section class="section" id="conversations">
{{template "opening" .Opening}}{{range .Notices}}{{template "notice" .}}{{end}}{{if .Conversations}}<div class="cards" data-across="3">
{{range .Conversations}}<article class="pane door"><h3><a href="{{.To}}">{{.Heading}}</a></h3><p class="small quiet">{{.Last}}</p></article>
{{end}}</div>
{{end}}{{template "pager" .}}</section>
{{template "write" .}}{{end}}

{{define "conversation"}}{{template "head" .Head}}
{{template "summary" .}}<section class="section" id="posts">
{{template "opening" .Opening}}{{range .Notices}}{{template "notice" .}}{{end}}{{range .Entries}}{{if .Gone}}<div class="pane halves"><div class="flow"><p class="small quiet">{{.Day}}</p></div><div class="flow"><p class="quiet">{{.Gone}}</p></div></div>
{{else}}<div class="pane halves"><div class="flow"><h3><bdi>{{.Name}}</bdi></h3><p class="small quiet">{{.Mark}} · {{.Day}}</p></div><div class="flow">{{range .Paragraphs}}<p>{{range $i, $line := .}}{{if $i}}<br>{{end}}{{$line}}{{end}}</p>{{end}}</div></div>
{{end}}{{end}}{{template "pager" .}}</section>
{{template "write" .}}{{end}}

{{define "alone"}}{{template "head" .Head}}
<section class="section">
<div class="pane closing"><p>{{.Closing.Sentence}}</p><a class="button" data-kind="quiet" href="{{.Closing.To}}">{{.Closing.Say}}</a></div>
</section>{{end}}

{{define "write"}}{{if .Write}}<section class="section" id="write">
{{template "opening" .Write.Opening}}{{range .Write.Notices}}{{template "notice" .}}{{end}}{{with .Write.Ask}}<div class="pane closing"><p>{{.Sentence}}</p><a class="button" href="{{.To}}">{{.Say}}</a></div>
{{end}}{{with .Write.Form}}<form class="board-form board-write" method="post" action="/board/write">
<input type="hidden" name="do" value="write"><input type="hidden" name="form" value="{{.Stamp}}"><input type="hidden" name="to" value="{{.To}}">
<p hidden><label>{{.T.Trap}} <input type="text" name="empty" tabindex="-1" autocomplete="off"></label></p>
<div class="pane">
<p class="board-field"><label for="board-name">{{.T.Name}}</label><input id="board-name" name="name" type="text" maxlength="{{.MaxName}}" required autocomplete="nickname" value="{{.Name}}"><span class="small quiet">{{.T.NameHint}}</span></p>
<p class="board-field"><label for="board-words">{{.T.Words}}</label><textarea id="board-words" name="words" rows="10" required>
{{.Words}}</textarea><span class="small quiet">{{.T.WordsHint}}</span></p>
</div>
<fieldset class="pane"><legend>{{.T.Agree}}</legend>
<div class="board-part">
<ul>{{range .Sentences}}<li>{{.}}</li>{{end}}</ul>
<p><label class="board-tick"><input type="checkbox" name="agree" value="yes" required{{if .Agree}} checked{{end}}> {{.T.Tick}}</label></p>
</div>
</fieldset>
<fieldset class="pane"><legend>{{.T.Before}}</legend>
<div class="board-part">
<p class="small quiet">{{.T.BeforeHint}}</p>
<div class="board-pair">
<p class="board-field"><label for="board-username">{{.T.Username}}</label><input id="board-username" name="username" type="text" autocomplete="username" autocapitalize="none" spellcheck="false" value="{{.Username}}"></p>
<p class="board-field"><label for="board-password">{{.T.Password}}</label><input id="board-password" name="password" type="password" autocomplete="current-password"></p>
</div>
<p class="small quiet"><a href="/board/write?do=back">{{.T.BackLink}}</a> · <a href="/board/write?do=block">{{.T.BlockLink}}</a></p>
</div>
</fieldset>
<div class="pane board-send">
<div class="flow"><p class="small quiet">{{.T.NotePublic}}{{if .Contact}} <a href="{{.Contact}}">{{.T.Reach}}</a>{{end}}</p>
<p class="small quiet">{{.T.NoteDay}}</p></div>
<button class="button" type="submit">{{.T.Send}}</button>
</div>
</form>
{{end}}</section>{{end}}{{end}}

{{define "writing"}}{{template "head" .Head}}
{{template "write" .}}{{end}}

{{define "save"}}{{template "head" .Head}}
<section class="section">
{{with .Save}}<form class="pane board-form" method="post" action="/board/write">
<input type="hidden" name="do" value="keep">
<h2>{{.Heading}}</h2>
<p>{{.T.Save}}</p>
<p class="board-field"><label for="board-username">{{.T.Username}}</label><input id="board-username" name="username" type="text" autocomplete="username" autocapitalize="none" spellcheck="false" readonly value="{{.Username}}"></p>
<p class="board-field"><label for="board-password">{{.T.Password}}</label><input id="board-password" name="password" type="password" autocomplete="new-password" readonly value="{{.Password}}"></p>
<p><button class="button" type="submit">{{.T.SaveButton}}</button></p>
<p class="small quiet">{{.T.SaveHint}}</p>
<p>{{.T.AsText}}</p>
<p class="board-secret"><code>{{.Username}}</code><br><code>{{.Password}}</code></p>
</form>
{{end}}</section>{{end}}

{{define "yours"}}{{template "head" .Head}}
<section class="section">
{{range .Notices}}{{template "notice" .}}{{end}}{{with .Yours}}<form class="pane board-form" method="post" action="/board/write">
<input type="hidden" name="do" value="{{.Do}}">
<p class="small quiet">{{.T.BeforeFill}}</p>
<div class="board-pair">
<p class="board-field"><label for="board-username">{{.T.Username}}</label><input id="board-username" name="username" type="text" required autocomplete="username" autocapitalize="none" spellcheck="false" value="{{.Username}}"></p>
<p class="board-field"><label for="board-password">{{.T.Password}}</label><input id="board-password" name="password" type="password" required autocomplete="current-password"></p>
</div>
{{if .AskDay}}<p class="board-field"><label for="board-day">{{.T.Day}}</label><input id="board-day" name="day" type="date" required value="{{.Day}}"><span class="small quiet">{{.T.DayHint}}</span></p>
{{end}}<p><button class="button" type="submit">{{.Button}}</button></p>
<p class="small quiet"><a href="/board/write">{{.T.WriteLink}}</a> · <a href="{{.OtherTo}}">{{.Other}}</a></p>
</form>
{{end}}</section>{{end}}
`))

// How much stands on one page. The conversations stand three to a row.
const (
	conversationsOnPage = 12
	postsOnPage         = 20
)

type headData struct {
	Label, Up, Title, Lead string
	Stops                  []stopData
	OnThisPage             string
}

// A stopData is one place on the page that its head leads to.
type stopData struct{ ID, Say string }

type openingData struct{ Label, Heading, Lead string }

type noticeData struct{ Heading, Sentence, To, Say string }

type cardData struct{ To, Heading, Last string }

// summaryData is the part of a page that an AI wrote.
type summaryData struct {
	Opening openingData
	Points  []pointData // of a conversation, in one pane under each other
	Goals   []pointData // of the whole board, each in a pane of its own
	Across  int         // how many goals stand in a row
	ByAI    string      // that an AI wrote it, where the opening does not say so
	Missing string
}

type pointData struct {
	Topic string
	Says  []saysData
	Wide  bool // it takes two places in its row
}

type saysData struct{ Words, To string }

// pagerData is the last pane under the conversations and under the posts: it
// says which page this is and leads to the others. It stands there on a
// single page too, and it counts pages and never posts.
type pagerData struct {
	Here                string // "Page 1 of 3"
	Before, After       string // the addresses beside this one, or ""
	SayBefore, SayAfter string
	Numbers             []numberData
}

// A numberData is one page to go to, or with no address the pages left out
// between two others.
type numberData struct {
	N    int
	To   string
	Here bool
}

type entryData struct {
	Name, Mark, Day string
	Paragraphs      [][]string
	Gone            string
}

type pageData struct {
	Head          headData
	Summary       *summaryData
	Opening       openingData
	Notices       []noticeData
	Conversations []cardData
	Entries       []entryData
	Pager         *pagerData
	Closing       noticeData
	Write         *writeData
	Save          *saveData
	Yours         *yoursData
}

// writeData is the part of a page where somebody writes: the form, or a
// button that leads to it, or the reason why nobody can write now.
type writeData struct {
	Opening openingData
	Notices []noticeData
	Ask     *noticeData // a line and a button that leads to the form
	Form    *formData
}

// formData is the form with what stands in it. Only what its writer sent
// themselves comes back in it, and never a password.
type formData struct {
	T                     formText
	Stamp, To             string
	Name, Words, Username string
	Agree                 bool
	Sentences             []string
	MaxName               int
	Contact               string
}

// saveData is the one page a password is ever shown on.
type saveData struct {
	T                           formText
	Heading, Username, Password string
}

// yoursData is the small form by which a writer takes a post back or blocks
// their password.
type yoursData struct {
	T                         formText
	Do, Username, Day, Button string
	AskDay                    bool
	Other, OtherTo            string
}

func render(name string, data pageData) string {
	var b strings.Builder
	if err := layouts.ExecuteTemplate(&b, name, data); err != nil {
		// The layouts are fixed and their data is plain, so this cannot
		// happen. If it does, the visitor gets a plain sentence, and never
		// half a page.
		return "<p>" + template.HTMLEscapeString(awaySentence) + "</p>"
	}
	return b.String()
}

// day writes a day as a reader says it: 12 January 2027. The board shows the
// day of a post, never the minute.
func day(t time.Time) string { return t.UTC().Format("2 January 2006") }

// asOf says when the board last read its storage, to the minute. On another
// day than today it names the day too.
func asOf(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	if boardfile.Day(at) == boardfile.Day(now) {
		return at.Format("15:04") + " UTC"
	}
	return at.Format("15:04") + " UTC on " + day(at)
}

// since says what a reader must know before they read on: that the storage
// does not answer, and since when. It stands with the list, or the posts,
// because every link of the pager leads there. A summary needs no such line:
// it says on which day it was written.
func since(v view, now time.Time) []noticeData {
	switch v.now {
	case locked:
		return []noticeData{{Heading: staleLockedHeading, Sentence: fmt.Sprintf(staleLockedSentence, asOf(v.reading.at, now))}}
	case away:
		return []noticeData{{Heading: staleAwayHeading, Sentence: fmt.Sprintf(staleAwaySentence, asOf(v.reading.at, now))}}
	}
	return nil
}

// missing says that some posts are not shown, beside the ones that are.
func missing(v view) []noticeData {
	if v.reading.unreadable == 0 {
		return nil
	}
	return []noticeData{{Heading: unreadableHeading, Sentence: unreadableSentence}}
}

// nothing is the board when there is no reading to show: locked, out of
// reach, or still being fetched. It never says that nobody has written.
func nothing(c condition) noticeData {
	switch c {
	case locked:
		return noticeData{Heading: lockedHeading, Sentence: lockedSentence}
	case loading:
		return noticeData{Heading: loadingHeading, Sentence: loadingSentence}
	}
	return noticeData{Heading: awayHeading, Sentence: awaySentence}
}

// summaryPart is the first part of a page: what an AI made of the posts, or
// one sentence where it made nothing that can be shown. The one of a
// conversation is a list in one pane. The one of the whole board is a row or
// two of goals, with a closing under them as in the site's other sections. A
// text in it leads only to conversations that stand on the board.
func summaryPart(s *boardfile.Summary, v view, heading string) *summaryData {
	part := &summaryData{Opening: openingData{summaryLabel, heading, noSummary}}
	if s == nil {
		return part
	}
	var points []pointData
	for _, p := range s.Points {
		d := pointData{Topic: p.Topic}
		for _, x := range p.Parts() {
			says := saysData{Words: x.Words}
			if v.reading.byTitle[x.Title] != nil {
				says.To = conversationAt(x.Title, 1)
			}
			d.Says = append(d.Says, says)
		}
		points = append(points, d)
	}
	byAI := fmt.Sprintf(summaryLead, day(s.At))
	if s.Title != "" {
		part.Opening.Lead, part.Points = byAI, points
		return part
	}
	part.Opening.Lead, part.Goals, part.ByAI, part.Missing = goalsLead, points, byAI, goalMissing
	// Three in a row, and no row with a hole at its end: two and four stand
	// in pairs, and the last of five takes two places.
	switch part.Across = 3; len(points) {
	case 1:
		part.Across = 1
	case 2, 4:
		part.Across = 2
	case 5:
		points[4].Wide = true
	}
	return part
}

// The addresses of the board's pages. The first page of the list, and of a
// conversation, is the address without a number.
func listAt(n int) string { return withPage("/board/", n) }

func conversationAt(title string, n int) string { return withPage("/board/"+title+"/", n) }

func withPage(at string, n int) string {
	if n > 1 {
		return at + "?page=" + strconv.Itoa(n)
	}
	return at
}

// pagesOf is how many pages so many things take. Nothing takes one page too.
func pagesOf(things, onPage int) int { return max(1, (things+onPage-1)/onPage) }

// onPage returns the things that stand on page n.
func onPage[T any](things []T, n, size int) []T {
	from := min((n-1)*size, len(things))
	return things[from:min(from+size, len(things))]
}

// pagerOf is the pager of page n of so many. at gives the address of a page,
// and place is where on it a reader lands: at the list itself, and not at the
// head and the summary above it, which are the same on every page.
func pagerOf(n, of int, at func(int) string, place string) *pagerData {
	to := func(n int) string { return at(n) + "#" + place }
	p := &pagerData{Here: fmt.Sprintf(pageOf, n, of), SayBefore: pageBefore, SayAfter: pageAfter}
	if n > 1 {
		p.Before = to(n - 1)
	}
	if n < of {
		p.After = to(n + 1)
	}
	// The first page, the last one, and this one with its neighbours. What
	// lies between them is one gap, unless that is a single page.
	last := 0
	for i := 1; i <= of; i++ {
		if i != 1 && i != of && (i < n-1 || i > n+1) {
			continue
		}
		switch i - last {
		case 1:
		case 2:
			p.Numbers = append(p.Numbers, numberData{N: i - 1, To: to(i - 1)})
		default:
			p.Numbers = append(p.Numbers, numberData{})
		}
		p.Numbers = append(p.Numbers, numberData{N: i, To: to(i), Here: i == n})
		last = i
	}
	return p
}

// lockedPage is the list of conversations while there is nothing to show in
// it, because storage does not answer.
func lockedPage(v view) string {
	return render("list", pageData{
		Head:    headData{Label: boardLabel, Title: boardTitle, Lead: boardLead, Stops: []stopData{{"conversations", listLabel}}, OnThisPage: onThisPage},
		Opening: openingData{listLabel, listHeading, listLead},
		Notices: []noticeData{nothing(v.now)},
	})
}

// listPage is page n of all conversations. write is its last part: the way to
// the form, or why nobody can write now.
func listPage(v view, now time.Time, n int, write *writeData) string {
	all := v.reading.conversations
	data := pageData{
		Head: headData{Label: boardLabel, Title: boardTitle, Lead: boardLead, OnThisPage: onThisPage,
			Stops: []stopData{{"summary", summaryLabel}, {"conversations", listLabel}, {"write", writeLabel}}},
		Summary: summaryPart(v.reading.summary, v, goalsHeading),
		Opening: openingData{pageTitle(listLabel, n), listHeading, listLead},
		Notices: append(since(v, now), missing(v)...),
		Write:   write,
	}
	for _, c := range onPage(all, n, conversationsOnPage) {
		data.Conversations = append(data.Conversations, cardData{
			To: conversationAt(c.title, 1), Heading: boardfile.Heading(c.title), Last: lastPostOn + day(c.last),
		})
	}
	switch {
	case len(all) > 0:
		data.Pager = pagerOf(n, pagesOf(len(all), conversationsOnPage), listAt, "conversations")
	case v.reading.unreadable == 0:
		// "Nobody has written yet" is said only when storage has answered and
		// there is nothing in it at all. A board whose posts are there and
		// cannot be shown is not an empty board.
		data.Notices = append(data.Notices, noticeData{Heading: nobodyHeading, Sentence: nobodySentence})
	}
	return render("list", data)
}

// conversationPage is page n of one conversation. write is its last part: the
// form to add to it, or why nobody can write now.
func conversationPage(c *conversation, v view, now time.Time, n int, write *writeData) string {
	data := pageData{
		Head: headData{Label: boardTitle, Up: "/board/", Title: boardfile.Heading(c.title), Lead: conversationLead, OnThisPage: onThisPage,
			Stops: []stopData{{"summary", summaryLabel}, {"posts", postsLabel}, {"write", writeLabel}}},
		Summary: summaryPart(c.summary, v, shortHeading),
		Opening: openingData{pageTitle(postsLabel, n), postsHeading, postsLead},
		Notices: append(since(v, now), missing(v)...),
		Pager:   pagerOf(n, pagesOf(len(c.entries), postsOnPage), func(n int) string { return conversationAt(c.title, n) }, "posts"),
		Write:   write,
	}
	for _, e := range onPage(c.entries, n, postsOnPage) {
		d := entryData{Day: day(e.day)}
		switch {
		case e.post != nil:
			d.Name, d.Mark, d.Paragraphs = e.post.Name, e.post.Mark, e.post.Paragraphs()
		case e.gone == boardfile.GoneTakenBack:
			d.Gone = takenBackSentence
		default:
			d.Gone = removedSentence
		}
		data.Entries = append(data.Entries, d)
	}
	return render("conversation", data)
}

// missingPage says that an address leads nowhere, and where to go instead.
func missingPage(title, sentence, where, to, say string) string {
	return render("alone", pageData{
		Head:    headData{Label: missingLabel, Title: title, Lead: sentence},
		Closing: noticeData{Sentence: where, To: to, Say: say},
	})
}

// alonePage is a page that says one thing and leads on: what became of a
// form, mostly.
func alonePage(label, title, lead, where string) string {
	return render("alone", pageData{
		Head:    headData{Label: label, Up: "/board/", Title: title, Lead: lead},
		Closing: noticeData{Sentence: where, To: "/board/", Say: toTheBoard},
	})
}

// writingPage is the page of the form alone: to begin a conversation, or a
// form that came back to its writer.
func writingPage(write *writeData) string {
	return render("writing", pageData{
		Head:  headData{Label: boardTitle, Up: "/board/", Title: writeTitle, Lead: writeLead},
		Write: write,
	})
}

// savePage shows somebody new their username and password, once, in a form
// that their phone or browser offers to save when they press its button.
func savePage(name, username, password string) string {
	return render("save", pageData{
		Head: headData{Label: sentLabel, Up: "/board/", Title: sentTitle, Lead: sentLead},
		Save: &saveData{T: formWords, Heading: fmt.Sprintf(saveHeading, name), Username: username, Password: password},
	})
}

// yoursPage is the form to take a post back, or to block a password.
func yoursPage(do, username, day, problem string) string {
	data := pageData{
		Head:  headData{Label: backLabel, Up: "/board/", Title: backTitle, Lead: backLead},
		Yours: &yoursData{T: formWords, Do: doBack, Username: username, Day: day, AskDay: true, Button: formWords.BackButton, Other: formWords.BlockLink, OtherTo: writeAt + "?do=" + doBlock},
	}
	if do == doBlock {
		data.Head.Title, data.Head.Lead = blockTitle, blockLead
		data.Yours.Do, data.Yours.AskDay, data.Yours.Button = doBlock, false, formWords.BlockButton
		data.Yours.Other, data.Yours.OtherTo = formWords.BackLink, writeAt+"?do="+doBack
	}
	if problem != "" {
		data.Notices = []noticeData{{Heading: notSentHeading, Sentence: problem}}
	}
	return render("yours", data)
}
