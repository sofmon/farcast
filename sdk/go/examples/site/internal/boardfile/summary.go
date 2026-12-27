package boardfile

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Limits on a summary. It is there to be read at a glance, so what is longer
// is not shown.
const (
	MaxTopic    = 60  // characters in a point's topic
	MaxPoints   = 5   // points about one conversation
	MaxSentence = 280 // characters in what such a point says
	MaxGoals    = 6   // goals in the summary of the whole board
	MaxGoal     = 360 // characters in what a goal says
)

// A Summary is a few points about one conversation, or the few goals that the
// conversations on the whole board lead to. An AI writes it, and the owner
// reads it before anybody else does, like every post.
//
//	posts: 2027-01-12-k7f2m9 2027-01-13-farcast-1
//
//	What is asked for: One place for the photos of a family.
//	What it costs: Uploads are counted as they happen.
//
// It names the posts it was written from, and it is shown only while every
// one of them stands on the board. So nothing of a post that its writer took
// back, or that the owner removed, lives on in a summary.
//
// In the one of the whole board a point is a goal: where people want to go,
// found in several conversations, which may be about different things.
type Summary struct {
	Title  string    // the conversation, or "" for the whole board
	At     time.Time // when the posts were read, which is in its name in storage
	Posts  []string  // the names of the posts it was written from
	Points []Point
}

// A Point is one topic, and a few sentences about it. The sentences can lead
// to a conversation on the board, and nowhere else:
//
//	People want [one place for their photos](photos-for-five).
type Point struct{ Topic, Says string }

// A Part is a stretch of what a point says: words, or words that lead to the
// conversation with that title.
type Part struct{ Words, Title string }

var reference = regexp.MustCompile(`\[([^\[\]]+)\]\(([a-z0-9-]+)\)`)

// Parts takes what a point says apart. What looks like a link and names no
// conversation's title stays as it was written.
func (p Point) Parts() []Part {
	var out []Part
	from := 0
	for _, at := range reference.FindAllStringSubmatchIndex(p.Says, -1) {
		title := p.Says[at[4]:at[5]]
		if !ValidTitle(title) {
			continue
		}
		if at[0] > from {
			out = append(out, Part{Words: p.Says[from:at[0]]})
		}
		out = append(out, Part{Words: p.Says[at[2]:at[3]], Title: title})
		from = at[1]
	}
	if from < len(p.Says) {
		out = append(out, Part{Words: p.Says[from:]})
	}
	return out
}

// length is how many characters of what a point says a reader sees.
func (p Point) length() int {
	n := 0
	for _, part := range p.Parts() {
		n += len([]rune(part.Words))
	}
	return n
}

// ErrSummary is what every refusal to read a summary is.
var ErrSummary = errors.New("not a summary")

// SummaryPlace is where the summary of a conversation lies that was made at a
// moment, written as WriterName does. With no title it is the one of the
// whole board.
func SummaryPlace(title, made string) string {
	if title == "" {
		return SummaryDir + made
	}
	return SummaryDir + title + "/" + made
}

// ParseSummary reads the object of a summary. title and made are what its
// name in storage says. Where only the points are none, the summary comes back
// without them beside the error: the posts it names still say when it goes.
func ParseSummary(title, made string, data []byte) (*Summary, error) {
	at, ok := ParseWriterName(made)
	if !ok {
		return nil, fmt.Errorf("%w: its name gives no time", ErrSummary)
	}
	if len(data) > MaxObject {
		return nil, fmt.Errorf("%w: over %d bytes", ErrSummary, MaxObject)
	}
	head, rest, ok := lines(strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\r\n", "\n"))
	if !ok {
		return nil, fmt.Errorf("%w: a first line without a colon, or one that comes twice", ErrSummary)
	}
	s := &Summary{Title: title, At: at, Posts: strings.Fields(head["posts"])}
	if len(s.Posts) == 0 {
		return nil, fmt.Errorf("%w: it names no post it was written from", ErrSummary)
	}
	for _, id := range s.Posts {
		if _, ok := ParsePostName(id); !ok {
			return nil, fmt.Errorf("%w: it names something that is no post", ErrSummary)
		}
	}
	return s, s.Read(rest)
}

// Limits returns how many points this summary may have, and how many
// characters each may say.
func (s *Summary) Limits() (points, characters int) {
	if s.Title == "" {
		return MaxGoals, MaxGoal
	}
	return MaxPoints, MaxSentence
}

// Read takes the points of the summary out of a text, one to a line: the
// topic, a colon, a space, and what there is to say about it.
func (s *Summary) Read(text string) error {
	most, longest := s.Limits()
	var out []Point
	for line := range strings.SplitSeq(Words(text), "\n") {
		if line == "" {
			continue
		}
		topic, says, colon := strings.Cut(OneLine(line), ": ")
		p := Point{Topic: OneLine(topic), Says: OneLine(says)}
		switch {
		case !colon || p.Topic == "" || p.Says == "":
			return fmt.Errorf("%w: a line that is not a topic, a colon and a sentence: %q", ErrSummary, line)
		case len([]rune(p.Topic)) > MaxTopic:
			return fmt.Errorf("%w: a topic of over %d characters: %q", ErrSummary, MaxTopic, p.Topic)
		case p.length() > longest:
			return fmt.Errorf("%w: over %d characters about %q", ErrSummary, longest, p.Topic)
		}
		out = append(out, p)
	}
	if len(out) == 0 || len(out) > most {
		return fmt.Errorf("%w: it has %d points, and needs 1 to %d", ErrSummary, len(out), most)
	}
	s.Points = out
	return nil
}

// Format writes the summary's object. What ParseSummary reads from it is the
// summary again.
func (s *Summary) Format() []byte {
	var b strings.Builder
	b.WriteString("posts: " + strings.Join(s.Posts, " ") + "\n\n")
	for _, p := range s.Points {
		b.WriteString(OneLine(p.Topic) + ": " + OneLine(p.Says) + "\n")
	}
	return []byte(b.String())
}
