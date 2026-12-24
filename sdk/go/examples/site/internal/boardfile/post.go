package boardfile

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// A Post is one post: a few lines that name it, and its words.
type Post struct {
	Name  string
	Mark  string
	Day   time.Time // the day in its name in storage
	At    time.Time // when it was written, to order the posts of one day
	Title string    // the conversation it stands in or was sent to; "" where it begins one
	Words string    // in the shape Words gives
}

// Paragraphs returns the post's words as they are shown.
func (p *Post) Paragraphs() [][]string { return Paragraphs(p.Words) }

// ErrPost is what every refusal to read a post is.
var ErrPost = errors.New("not a post")

// ParsePost reads the object of a post that is shown: a few lines that name
// it, an empty line, and then the words.
//
//	name: Ana
//	mark: k7f2m9
//	time: 2027-01-12T14:05:33Z
//	title: photos-for-five
//
//	The words, as plain text.
//
// All four lines are needed, and the mark and the title must be the ones in
// the object's own name: a post that says something else about itself than
// its place does is not shown. A line this program does not know is passed
// over, so that a later one can be added.
func ParsePost(title string, id PostName, data []byte) (*Post, error) {
	p, err := parse(id, data)
	if err != nil {
		return nil, err
	}
	if p.Title != title || !ValidTitle(title) {
		return nil, fmt.Errorf("%w: its title is not the one in its place", ErrPost)
	}
	return p, nil
}

// ParseWaiting reads the object of a post that waits to be read. It is
// written as one that is shown, but for its title: that names the
// conversation the writer added to, or is empty where they began a new one,
// which gets its title only when its owner lets the post through.
func ParseWaiting(id PostName, data []byte) (*Post, error) {
	p, err := parse(id, data)
	if err != nil {
		return nil, err
	}
	if p.Title != "" && !ValidTitle(p.Title) {
		return nil, fmt.Errorf("%w: it names a conversation that cannot be one", ErrPost)
	}
	return p, nil
}

func parse(id PostName, data []byte) (*Post, error) {
	if len(data) > MaxObject {
		return nil, fmt.Errorf("%w: over %d bytes", ErrPost, MaxObject)
	}
	text := strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\r\n", "\n")
	if !strings.Contains(text, "\n\n") {
		return nil, fmt.Errorf("%w: no empty line after its first lines", ErrPost)
	}
	head, words, ok := lines(text)
	if !ok {
		return nil, fmt.Errorf("%w: a first line without a colon, or one that comes twice", ErrPost)
	}
	p := &Post{Mark: id.Mark, Day: id.Day, Title: head["title"]}
	if p.Name = OneLine(head["name"]); p.Name == "" || len([]rune(p.Name)) > MaxName {
		return nil, fmt.Errorf("%w: no name, or too long a one", ErrPost)
	}
	if head["mark"] != id.Mark {
		return nil, fmt.Errorf("%w: its mark is not the one in its place", ErrPost)
	}
	at, err := time.Parse(time.RFC3339, head["time"])
	if err != nil {
		return nil, fmt.Errorf("%w: no time", ErrPost)
	}
	p.At = at.UTC()
	if p.Words = Words(words); p.Words == "" {
		return nil, fmt.Errorf("%w: no words", ErrPost)
	}
	return p, nil
}

// Format writes the post's object. What ParsePost or ParseWaiting reads from
// it is the post again.
func (p *Post) Format() []byte {
	return []byte("name: " + OneLine(p.Name) +
		"\nmark: " + p.Mark +
		"\ntime: " + p.At.UTC().Format(time.RFC3339) +
		"\ntitle: " + p.Title +
		"\n\n" + Words(p.Words) + "\n")
}

// Why a post is gone. Anything else in a note reads as removed.
const (
	GoneTakenBack = "taken-back" // by its writer
	GoneRefused   = "refused"    // by the owner, who read it and did not let it through
	GoneRunOut    = "run-out"    // nobody read it for 30 days
	GoneRemoved   = "removed"    // by the owner, after it was shown
)

// A GoneNote is what board/gone/<post> says: no text, only the day and the
// reason. Where others could already read the post, it also names the
// conversation it stood in, so that a line can stay in its place.
//
//	day: 2027-01-14
//	reason: taken-back
//	title: photos-for-five
type GoneNote struct {
	Day    time.Time // when the post went; the zero time when the note does not say
	Reason string
	Title  string // "" when the post was never shown
}

// ParseGone never fails. That the note exists is what hides a post, whatever
// it says: a note nobody can read still means gone.
func ParseGone(data []byte) GoneNote {
	n := GoneNote{Reason: GoneRemoved}
	if len(data) > MaxObject {
		return n
	}
	head, _, _ := lines(strings.ReplaceAll(strings.ToValidUTF8(string(data), ""), "\r\n", "\n"))
	switch r := head["reason"]; r {
	case GoneTakenBack, GoneRefused, GoneRunOut:
		n.Reason = r
	}
	if ValidTitle(head["title"]) {
		n.Title = head["title"]
	}
	if day, err := time.Parse(DayLayout, head["day"]); err == nil {
		n.Day = day
	}
	return n
}

// Format writes the note's object.
func (n GoneNote) Format() []byte {
	s := "day: " + Day(n.Day) + "\nreason: " + n.Reason + "\n"
	if n.Title != "" {
		s += "title: " + n.Title + "\n"
	}
	return []byte(s)
}

// Sentences are what a writer agrees to with every post, in the design's
// section 4. They are a proposal that a lawyer has yet to read. Every version
// that was ever shown stays in this file, under its number, because the
// record of an agreement names the version and not the words.
var Sentences = map[string][]string{
	"1": {
		"Everyone may use the ideas in this post, FarCast included, for ever.",
		"They are mine to give: not patented as far as I know, not my employer's, not somebody else's.",
		"I can have this post removed. The ideas in it stay free.",
	},
}

// SentencesNow is the version the form shows today.
const SentencesNow = "1"

// An Agreement is what agreed/<post> says: that the writer with this mark
// agreed, on this day, to this version of the sentences, for a text with this
// fingerprint. It holds no name, no text and no address, and it stays when
// the post is removed.
//
//	day: 2027-01-12
//	mark: k7f2m9
//	sentences: 1
//	text: sha256:9f2c…
type Agreement struct {
	Day       time.Time
	Mark      string
	Sentences string
	Text      string // the fingerprint of the words
}

// Format writes the agreement's object.
func (a Agreement) Format() []byte {
	return []byte("day: " + Day(a.Day) + "\nmark: " + a.Mark + "\nsentences: " + a.Sentences + "\ntext: " + a.Text + "\n")
}

// ParseAgreed reads an agreement. It reports false for an object that is not
// one in full.
func ParseAgreed(data []byte) (Agreement, bool) {
	if len(data) > MaxObject {
		return Agreement{}, false
	}
	head, _, ok := lines(strings.ReplaceAll(strings.ToValidUTF8(string(data), ""), "\r\n", "\n"))
	day, err := time.Parse(DayLayout, head["day"])
	a := Agreement{Day: day, Mark: head["mark"], Sentences: head["sentences"], Text: head["text"]}
	if !ok || err != nil || !ValidMark(a.Mark) || a.Sentences == "" || !strings.HasPrefix(a.Text, "sha256:") {
		return Agreement{}, false
	}
	return a, true
}

// Holds reports whether the agreement is the one for this post and these
// words. The owner's helper asks before it shows a post to its owner, and
// lets nothing through for which the answer is no.
func (a Agreement) Holds(id PostName, words string) bool {
	return a.Mark == id.Mark && a.Day.Equal(id.Day) && Sentences[a.Sentences] != nil && a.Text == Fingerprint(words)
}
