package main

import (
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// The board's pages are written with the theme's own parts, as
// website/README.md describes them under "Laying out a page": a head, and
// sections of an opening and a body. They hold no script and no style, as no
// page of the site does, and one form: the board's own. What the form needs
// that the theme does not have is in form.css beside this file.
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
{{if .Stop}}<nav class="way" aria-labelledby="here"><h2 class="label" id="here">{{.OnThisPage}}</h2><ul><li><a href="#{{.StopID}}">{{.Stop}}</a></li>{{if .More}}<li><a href="#{{.MoreID}}">{{.More}}</a></li>{{end}}</ul></nav>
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

{{define "list"}}{{template "head" .Head}}
<section class="section" id="{{.Head.StopID}}">
{{template "opening" .Opening}}{{range .Notices}}{{template "notice" .}}{{end}}{{if .Conversations}}<div class="cards" data-across="3">
{{range .Conversations}}<article class="pane door"><h3><a href="{{.To}}">{{.Heading}}</a></h3><p class="small quiet">{{.Last}}</p></article>
{{end}}</div>
{{end}}</section>
{{template "write" .}}{{end}}

{{define "conversation"}}{{template "head" .Head}}
<section class="section" id="{{.Head.StopID}}">
{{template "opening" .Opening}}{{range .Notices}}{{template "notice" .}}{{end}}{{range .Entries}}{{if .Gone}}<div class="pane halves"><div class="flow"><p class="small quiet">{{.Day}}</p></div><div class="flow"><p class="quiet">{{.Gone}}</p></div></div>
{{else}}<div class="pane halves"><div class="flow"><h3><bdi>{{.Name}}</bdi></h3><p class="small quiet">{{.Mark}} · {{.Day}}</p></div><div class="flow">{{range .Paragraphs}}<p>{{range $i, $line := .}}{{if $i}}<br>{{end}}{{$line}}{{end}}</p>{{end}}</div></div>
{{end}}{{end}}</section>
{{template "write" .}}{{end}}

{{define "alone"}}{{template "head" .Head}}
<section class="section">
<div class="pane closing"><p>{{.Closing.Sentence}}</p><a class="button" data-kind="quiet" href="{{.Closing.To}}">{{.Closing.Say}}</a></div>
</section>{{end}}

{{define "write"}}{{if .Write}}<section class="section" id="write">
{{template "opening" .Write.Opening}}{{range .Write.Notices}}{{template "notice" .}}{{end}}{{with .Write.Ask}}<div class="pane closing"><p>{{.Sentence}}</p><a class="button" href="{{.To}}">{{.Say}}</a></div>
{{end}}{{with .Write.Form}}<form class="pane board-form" method="post" action="/board/write">
<input type="hidden" name="do" value="write"><input type="hidden" name="form" value="{{.Stamp}}"><input type="hidden" name="to" value="{{.To}}">
<p hidden><label>{{.T.Trap}} <input type="text" name="empty" tabindex="-1" autocomplete="off"></label></p>
<p class="board-field"><label for="board-name">{{.T.Name}}</label><input id="board-name" name="name" type="text" maxlength="{{.MaxName}}" required autocomplete="nickname" value="{{.Name}}"><span class="small quiet">{{.T.NameHint}}</span></p>
<p class="board-field"><label for="board-words">{{.T.Words}}</label><textarea id="board-words" name="words" rows="10" required>
{{.Words}}</textarea><span class="small quiet">{{.T.WordsHint}}</span></p>
<fieldset><legend>{{.T.Agree}}</legend>
<ul>{{range .Sentences}}<li>{{.}}</li>{{end}}</ul>
<p><label class="board-tick"><input type="checkbox" name="agree" value="yes" required{{if .Agree}} checked{{end}}> {{.T.Tick}}</label></p>
</fieldset>
<fieldset><legend>{{.T.Before}}</legend>
<p class="small quiet">{{.T.BeforeHint}}</p>
<p class="board-field"><label for="board-username">{{.T.Username}}</label><input id="board-username" name="username" type="text" autocomplete="username" autocapitalize="none" spellcheck="false" value="{{.Username}}"></p>
<p class="board-field"><label for="board-password">{{.T.Password}}</label><input id="board-password" name="password" type="password" autocomplete="current-password"></p>
<p class="small quiet"><a href="/board/write?do=back">{{.T.BackLink}}</a> · <a href="/board/write?do=block">{{.T.BlockLink}}</a></p>
</fieldset>
<p><button class="button" type="submit">{{.T.Send}}</button></p>
<p class="small quiet">{{.T.NoteDay}}</p>
<p class="small quiet">{{.T.NotePublic}}{{if .Contact}} <a href="{{.Contact}}">{{.T.Reach}}</a>{{end}}</p>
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
<p class="board-field"><label for="board-username">{{.T.Username}}</label><input id="board-username" name="username" type="text" required autocomplete="username" autocapitalize="none" spellcheck="false" value="{{.Username}}"></p>
<p class="board-field"><label for="board-password">{{.T.Password}}</label><input id="board-password" name="password" type="password" required autocomplete="current-password"></p>
{{if .AskDay}}<p class="board-field"><label for="board-day">{{.T.Day}}</label><input id="board-day" name="day" type="date" required value="{{.Day}}"><span class="small quiet">{{.T.DayHint}}</span></p>
{{end}}<p><button class="button" type="submit">{{.Button}}</button></p>
<p class="small quiet"><a href="/board/write">{{.T.WriteLink}}</a> · <a href="{{.OtherTo}}">{{.Other}}</a></p>
</form>
{{end}}</section>{{end}}
`))

type headData struct {
	Label, Up, Title, Lead string
	Stop, StopID           string
	More, MoreID           string
	OnThisPage             string
}

type openingData struct{ Label, Heading, Lead string }

type noticeData struct{ Heading, Sentence, To, Say string }

type cardData struct{ To, Heading, Last string }

type entryData struct {
	Name, Mark, Day string
	Paragraphs      [][]string
	Gone            string
}

type pageData struct {
	Head          headData
	Opening       openingData
	Notices       []noticeData
	Conversations []cardData
	Entries       []entryData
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

// notices says what a reader must know before they read on: that the storage
// does not answer and since when, or that some posts are missing.
func notices(v view, now time.Time) []noticeData {
	var out []noticeData
	switch v.now {
	case locked:
		out = append(out, noticeData{Heading: staleLockedHeading, Sentence: fmt.Sprintf(staleLockedSentence, asOf(v.reading.at, now))})
	case away:
		out = append(out, noticeData{Heading: staleAwayHeading, Sentence: fmt.Sprintf(staleAwaySentence, asOf(v.reading.at, now))})
	}
	if v.reading.unreadable > 0 {
		out = append(out, noticeData{Heading: unreadableHeading, Sentence: unreadableSentence})
	}
	return out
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

func boardHead() headData {
	return headData{Label: boardLabel, Title: boardTitle, Lead: boardLead,
		Stop: listHeading, StopID: "conversations", More: writeStop, MoreID: "write", OnThisPage: onThisPage}
}

// listPage is the page of all conversations. write is its last part: the
// way to the form, or why nobody can write now.
func listPage(v view, now time.Time, write *writeData) string {
	data := pageData{Head: boardHead(), Opening: openingData{listLabel, listHeading, listLead}, Write: write}
	if write == nil {
		data.Head.More = ""
	}
	if v.nothing() {
		data.Notices = []noticeData{nothing(v.now)}
		return render("list", data)
	}
	data.Notices = notices(v, now)
	for _, c := range v.reading.conversations {
		data.Conversations = append(data.Conversations, cardData{
			To: "/board/" + c.title + "/", Heading: boardfile.Heading(c.title), Last: lastPostOn + day(c.last),
		})
	}
	// "Nobody has written yet" is said only when storage has answered and
	// there is nothing in it at all. A board whose posts are there and cannot
	// be shown is not an empty board.
	if len(data.Conversations) == 0 && v.reading.unreadable == 0 {
		data.Notices = append(data.Notices, noticeData{Heading: nobodyHeading, Sentence: nobodySentence})
	}
	return render("list", data)
}

// conversationPage is the page of one conversation. write is its last part:
// the form to add to it, or why nobody can write now.
func conversationPage(c *conversation, v view, now time.Time, write *writeData) string {
	data := pageData{
		Head: headData{Label: boardTitle, Up: "/board/", Title: boardfile.Heading(c.title), Lead: conversationLead,
			Stop: postsHeading, StopID: "posts", More: writeStop, MoreID: "write", OnThisPage: onThisPage},
		Opening: openingData{postsLabel, postsHeading, postsLead},
		Notices: notices(v, now),
		Write:   write,
	}
	for _, e := range c.entries {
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
