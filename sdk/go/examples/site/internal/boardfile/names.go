// Package boardfile says how the board's objects are named and written in
// storage, as docs/design/discussion-board-design.md section 5 lays them out.
//
// Two programs go by it: the site's program, which takes what visitors send,
// and the owner's helper, which lets a post through or refuses it. What one of
// them writes the other must read, so neither has a format of its own.
//
// Everything lies in the application's own part of storage:
//
//	board/waiting/known/<post>    sent, not yet read, from somebody who has a post on the board
//	board/waiting/new/<post>      sent, not yet read, from somebody new
//	board/shown/<title>/<post>    read and let through
//	board/gone/<post>             taken back, refused or run out: no text
//	board/quiet/<mark>/<day>      this writer may not write before that day
//	board/writer/<mark>/<time>    the fingerprint of this mark's password, or that it is blocked
//	board/closed-to-new           while this exists, only people with a post on the board can write
//	board/summary/<time>          what the whole board talks about, written by AI
//	board/summary/<title>/<time>  the same for one conversation
//	agreed/<post>                 what the writer agreed to: no text, no name
//
// <title> is the short title its owner gave a conversation, and its address.
// <post> is the day and the writer's mark, 2027-01-12-k7f2m9. The owner's own
// posts carry a number as well, 2027-01-12-farcast-2, because they may write
// more than one a day.
//
// An object is written once and never changed. Three rules settle what
// happens when two programs act at the same moment, without a lock: gone
// beats shown, shown beats waiting, and under board/writer/<mark>/ the latest
// counts. Of the summaries of one conversation the latest counts too.
package boardfile

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Where the objects lie.
const (
	BoardDir    = "board/"
	ShownDir    = "board/shown/"
	GoneDir     = "board/gone/"
	WaitingDir  = "board/waiting/"
	QuietDir    = "board/quiet/"
	WriterDir   = "board/writer/"
	SummaryDir  = "board/summary/"
	ClosedToNew = "board/closed-to-new"
	AgreedDir   = "agreed/"
)

// The two piles of posts that wait to be read.
const (
	Known = "known" // from somebody who has a post on the board
	New   = "new"   // from somebody new
)

// Limits on what is read. They keep a strange object from being shown, or
// from filling the memory.
const (
	MaxObject = 64 << 10 // bytes in one object
	MaxTitle  = 60       // characters in a conversation's title
	MaxName   = 200      // characters in a writer's name
)

// Limits on what the form takes, first guesses of the design's section 4.
const (
	FormName  = 40   // characters in a name
	FormWords = 4000 // characters in a post
)

// WriteTitle is the one word that cannot be a conversation's title: the
// form's own address is /board/write.
const WriteTitle = "write"

var (
	titlePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	postPattern  = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})-([a-z0-9]{4,16})(?:-([1-9]\d{0,3}))?$`)
)

// DayLayout is how a day is written in a name: 2027-01-12.
const DayLayout = "2006-01-02"

// ValidTitle reports whether s can be a conversation's title, and so a part
// of an address.
func ValidTitle(s string) bool {
	return len(s) <= MaxTitle && s != WriteTitle && titlePattern.MatchString(s)
}

// A PostName is the last part of a post's name in storage, taken apart.
type PostName struct {
	Day  time.Time // midnight UTC
	Mark string
	N    int // the number on one of the owner's own posts, or 0
}

// ParsePostName takes a post's name apart: 2027-01-12-k7f2m9, or with a
// number behind it.
func ParsePostName(s string) (PostName, bool) {
	m := postPattern.FindStringSubmatch(s)
	if m == nil {
		return PostName{}, false
	}
	day, err := time.Parse(DayLayout, m[1])
	if err != nil {
		return PostName{}, false
	}
	p := PostName{Day: day, Mark: m[2]}
	if m[3] != "" {
		p.N, _ = strconv.Atoi(m[3])
	}
	return p, true
}

// String puts the name together again.
func (p PostName) String() string {
	s := p.Day.UTC().Format(DayLayout) + "-" + p.Mark
	if p.N > 0 {
		s += "-" + strconv.Itoa(p.N)
	}
	return s
}

// Day returns the day a moment falls on, by the calendar in UTC. The board
// counts one post a day by it.
func Day(t time.Time) string { return t.UTC().Format(DayLayout) }

// writerTime is how the moment a writer's object or a summary was made is
// written in its name. Names made so sort as the moments do, so the last name is the latest.
const writerTime = "20060102T150405Z"

// WriterName returns the last part of the name of a writer's object, or of a
// summary, made at t.
func WriterName(t time.Time) string { return t.UTC().Format(writerTime) }

// ParseWriterName gives the moment back.
func ParseWriterName(s string) (time.Time, bool) {
	t, err := time.Parse(writerTime, s)
	return t, err == nil && WriterName(t) == s
}

// A Place is what one name under board/ says, without the object's content.
type Place struct {
	Kind  string // "shown", "gone", "waiting", "quiet", "writer", "summary", "closed-to-new", or "" for a name nobody knows
	Post  string // the post's name, for shown, gone and waiting
	Name  PostName
	Title string // for shown, and for summary: "" there means the whole board
	Pile  string // for waiting: Known or New
	Mark  string // for quiet and writer
	Day   string // for quiet: the day before which the mark may not write
	Made  string // for writer and summary: the last part of the name, which is a time
}

// ParsePlace reads a name below the application's own part of storage, such
// as board/shown/photos-for-five/2027-01-12-k7f2m9. A name that fits nothing
// comes back with an empty Kind.
func ParsePlace(key string) Place {
	post := func(s string) (PostName, bool) { return ParsePostName(s) }
	switch {
	case key == ClosedToNew:
		return Place{Kind: "closed-to-new"}
	case strings.HasPrefix(key, ShownDir):
		title, id, _ := strings.Cut(key[len(ShownDir):], "/")
		if n, ok := post(id); ok && ValidTitle(title) {
			return Place{Kind: "shown", Post: id, Name: n, Title: title}
		}
	case strings.HasPrefix(key, GoneDir):
		id := key[len(GoneDir):]
		if n, ok := post(id); ok {
			return Place{Kind: "gone", Post: id, Name: n}
		}
	case strings.HasPrefix(key, WaitingDir):
		pile, id, _ := strings.Cut(key[len(WaitingDir):], "/")
		if n, ok := post(id); ok && (pile == Known || pile == New) {
			return Place{Kind: "waiting", Post: id, Name: n, Pile: pile}
		}
	case strings.HasPrefix(key, QuietDir):
		mark, day, _ := strings.Cut(key[len(QuietDir):], "/")
		if _, err := time.Parse(DayLayout, day); err == nil && ValidMark(mark) {
			return Place{Kind: "quiet", Mark: mark, Day: day}
		}
	case strings.HasPrefix(key, WriterDir):
		mark, made, _ := strings.Cut(key[len(WriterDir):], "/")
		if _, ok := ParseWriterName(made); ok && ValidMark(mark) {
			return Place{Kind: "writer", Mark: mark, Made: made}
		}
	case strings.HasPrefix(key, SummaryDir):
		// No title looks like a time: a title has no capital letter.
		title, made, one := strings.Cut(key[len(SummaryDir):], "/")
		if !one {
			title, made = "", title
		}
		if _, ok := ParseWriterName(made); ok && (!one || ValidTitle(title)) {
			return Place{Kind: "summary", Title: title, Made: made}
		}
	}
	return Place{}
}

var markPattern = regexp.MustCompile(`^[a-z0-9]{4,16}$`)

// ValidMark reports whether s can be a writer's mark: 4 to 16 small letters
// and digits. The marks the site makes itself are six of 32 characters that
// do not look alike (NewMark), and the owner's own mark is longer than that,
// so the site never makes it for a visitor.
func ValidMark(s string) bool { return markPattern.MatchString(s) }
