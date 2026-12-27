package main

import (
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// An index is what the names under board/ say, with the notes of what is
// gone. It holds no text and no writer's name. The board decides by it
// whether somebody may write: a listing returns names only, and everything
// such a decision needs is in the names (the design's section 5).
//
// It belongs to one reading and is never changed after that is made.
type index struct {
	shown       map[string]string             // a post that stands on the board, to its title
	gone        map[string]boardfile.GoneNote // a post that is gone, to its note
	unsure      map[string]bool               // gone posts whose note could not be read
	waiting     map[string]string             // a post that waits to be read, to its pile
	marks       map[string]*marked
	closedToNew bool
	hidden      []hidden // objects whose text nobody is shown any more
	oldSums     []string // summaries nobody is shown any more: a later one took their place, or a post they were written from is gone
}

// A marked is what the names say about one mark.
type marked struct {
	posts []string // every post of this mark, wherever it lies
	shown int      // how many of them can be read on the board now
	quiet string   // the last day before which it may not write, or ""
	waits []wait   // every such day, with its object
	made  []string // the names of its writer objects, the oldest first
}

type wait struct{ day, key string }

// A hidden is an object that is still in storage and is shown to nobody,
// because its post is gone, or is shown and does not wait any more.
type hidden struct {
	key   string // below the application's own part of storage
	post  string
	title string // for an object under shown; "" for one that waited
}

func newIndex() *index {
	return &index{
		shown: map[string]string{}, gone: map[string]boardfile.GoneNote{}, unsure: map[string]bool{},
		waiting: map[string]string{}, marks: map[string]*marked{},
	}
}

func (x *index) mark(m string) *marked {
	if x.marks[m] == nil {
		x.marks[m] = &marked{}
	}
	return x.marks[m]
}

func (m *marked) post(id string) {
	for _, have := range m.posts {
		if have == id {
			return
		}
	}
	m.posts = append(m.posts, id)
}

// wait notes a day before which the mark may not write. The latest counts.
func (m *marked) wait(day, key string) {
	m.waits = append(m.waits, wait{day, key})
	if day > m.quiet {
		m.quiet = day
	}
}

// known reports whether somebody has a post on the board: one that the owner
// let through and that can be read there now.
func (x *index) known(mark string) bool {
	m := x.marks[mark]
	return m != nil && m.shown > 0
}

// taken reports whether the post's place is used: one writer has one place a
// day, wherever its post lies now. A post that was refused or taken back
// still uses up the day.
func (x *index) taken(mark, id string) bool {
	m := x.marks[mark]
	if m == nil {
		return false
	}
	for _, have := range m.posts {
		if have == id {
			return true
		}
	}
	return false
}

// waits reports whether a post of this mark waits to be read.
func (x *index) waits(mark string) bool {
	m := x.marks[mark]
	if m == nil {
		return false
	}
	for _, id := range m.posts {
		if _, ok := x.waiting[id]; ok {
			return true
		}
	}
	return false
}

// refused reports whether the owner read a post of this mark and did not let
// it through.
func (x *index) refused(mark string) bool {
	m := x.marks[mark]
	if m == nil {
		return false
	}
	for _, id := range m.posts {
		if n, ok := x.gone[id]; ok && n.Reason == boardfile.GoneRefused {
			return true
		}
	}
	return false
}

// quietUntil returns the day before which the mark may not write, or "" when
// it may write today.
func (x *index) quietUntil(mark, today string) string {
	if m := x.marks[mark]; m != nil && m.quiet > today {
		return m.quiet
	}
	return ""
}

// A tally is how full the board is.
type tally struct {
	shown      int // posts on the board
	waiting    int // posts that wait to be read
	waitingNew int // of them, from new people
	today      int // posts taken today, wherever they lie now
	newToday   int // people who wrote today and have no post on the board, or began today
}

// count counts by the names alone. There is no counter in storage: two
// writers would overwrite each other there.
func (x *index) count(today string) tally {
	t := tally{shown: len(x.shown), waiting: len(x.waiting)}
	for _, pile := range x.waiting {
		if pile == boardfile.New {
			t.waitingNew++
		}
	}
	for mark, m := range x.marks {
		id := today + "-" + mark
		began := false
		if len(m.made) > 0 {
			if at, ok := boardfile.ParseWriterName(m.made[0]); ok {
				began = boardfile.Day(at) == today
			}
		}
		posted := false
		for _, have := range m.posts {
			if have == id {
				t.today++
				posted = true
			}
		}
		// Somebody new today: whoever began today, and whoever wrote today
		// and has no post on the board, wherever their post lies by now. A
		// post that was taken back at once still used one of these places.
		if began || (posted && m.shown == 0) {
			t.newToday++
		}
	}
	return t
}

// The limits of the board, all first guesses of the design's section 4. The
// board limits itself because nothing else does yet: FarCast does not count
// what an application stores.
type limits struct {
	waiting    int // posts that may wait to be read
	waitingNew int // of them, from new people: the rest is kept for the others
	day        int // posts taken in one day
	dayNew     int // of them, from new people
	shown      int // posts on the board
}

var firstGuesses = limits{waiting: 200, waitingNew: 100, day: 300, dayNew: 100, shown: 10000}

// reached says which limit keeps a post out, if one does. fromNew is whether
// its writer has no post on the board yet.
func (l limits) reached(t tally, fromNew bool) refusal {
	switch {
	case t.shown >= l.shown:
		return refBoardFull
	case t.waiting >= l.waiting:
		return refWaitingFull
	case t.today >= l.day:
		return refDayFull
	case fromNew && t.waitingNew >= l.waitingNew:
		return refWaitingFullForNew
	case fromNew && t.newToday >= l.dayNew:
		return refDayFullForNew
	}
	return taken
}
