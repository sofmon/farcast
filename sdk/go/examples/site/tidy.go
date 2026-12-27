package main

import (
	"context"
	"strings"
	"time"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// What the board deletes by itself, as the design's sections 4 and 5 say:
// the text of a post that is gone, a summary that was written from one or
// that a later one replaced, posts that nobody read for 30 days, notes of
// posts that were never shown after 30 more, the fingerprint of a password
// whose mark nothing names any more, and a wait that has ended.
//
// How long each is kept stands in boardfile, as KeepUnread and KeepUnnamed.
// The owner's helper forgets by the same rules in the copy on its own
// machine (forget, in helper/desk.go): whoever changes a rule here changes it
// there.

// tidyEvery is how often the board tidies its storage, at most. It does so
// after a look, so a board nobody visits is not tidied either.
const tidyEvery = 6 * time.Hour

// tidy deletes from storage what the board must not keep. It goes by one
// reading and reads no text. Whatever it does not manage it tries again the
// next time: every step leaves storage in a state the rules of the names
// still hold in, and can be done twice.
//
// It returns how many objects it deleted or wrote.
func (b *board) tidy(r *reading) int {
	ctx, cancel := context.WithTimeout(context.Background(), lookTimeout)
	defer cancel()
	x, done := r.index, 0
	drop := func(key string) bool {
		if b.drop(ctx, key) != nil {
			return false
		}
		done++
		return true
	}

	// The text of a post that is gone, or that is shown and still waits.
	for _, h := range x.hidden {
		if x.unsure[h.post] {
			// Its note cannot be read right now. Nothing of it is touched
			// until it can. The text is shown to nobody meanwhile.
			continue
		}
		drop(h.key)
	}

	// A summary that a later one replaced, or that was written from a post
	// that is gone: what it says of that post goes as the post's text does.
	// They stand in the order they were made in, and the first one that cannot
	// be deleted ends it: without the later one, the earlier would count again.
	sumsWent := true
	for _, key := range x.oldSums {
		if sumsWent = drop(key); !sumsWent {
			break
		}
	}

	// A post that waited for 30 days and was not read goes, and its
	// agreement with it: nobody read what was agreed to. The note comes
	// first, so that a tidying that stops here is finished by the next one.
	for id, pile := range x.waiting {
		name, _ := boardfile.ParsePostName(id)
		if !boardfile.RanOut(name.Day, r.at) {
			continue
		}
		note := boardfile.GoneNote{Day: r.at, Reason: boardfile.GoneRunOut}
		if b.store.Write(ctx, b.prefix+boardfile.GoneDir+id, note.Format()) != nil {
			continue
		}
		done++
		if drop(boardfile.WaitingDir + pile + "/" + id) {
			drop(boardfile.AgreedDir + id)
		}
	}

	// The note of a post that nobody but its writer and the owner ever saw.
	// Never while an object of that post is still in storage, or a summary
	// that had to go: the note is what hides it.
	stands := map[string]bool{}
	for _, h := range x.hidden {
		stands[h.post] = true
	}
	for id, note := range x.gone {
		if note.Title != "" || x.unsure[id] || stands[id] || !sumsWent {
			continue
		}
		since := note.Day
		if name, _ := boardfile.ParsePostName(id); since.IsZero() {
			since = name.Day
		}
		if !boardfile.RanOut(since, r.at) {
			continue
		}
		if note.Reason == boardfile.GoneRunOut && !drop(boardfile.AgreedDir+id) {
			continue
		}
		drop(boardfile.GoneDir + id)
	}

	// The fingerprint of a password, once neither a post nor an agreement
	// names its mark. Without the list of agreements nothing is forgotten.
	if agreed, err := b.store.List(ctx, b.prefix+boardfile.AgreedDir); err == nil {
		named := map[string]bool{}
		for _, key := range agreed {
			if name, ok := boardfile.ParsePostName(strings.TrimPrefix(key, b.prefix+boardfile.AgreedDir)); ok {
				named[name.Mark] = true
			}
		}
		for mark, m := range x.marks {
			if len(m.made) == 0 || len(m.posts) > 0 || named[mark] {
				continue
			}
			if last, ok := boardfile.ParseWriterName(m.made[len(m.made)-1]); !ok || r.at.Sub(last) < boardfile.KeepUnnamed {
				continue
			}
			// The oldest first, and no further when one cannot be deleted:
			// a block is the latest note, and must never go before the
			// fingerprint it blocks.
			for _, made := range m.made {
				if !drop(boardfile.WriterDir + mark + "/" + made) {
					break
				}
			}
		}
	}

	// A wait that has ended.
	today := boardfile.Day(r.at)
	for _, m := range x.marks {
		for _, w := range m.waits {
			if w.day < today {
				drop(w.key)
			}
		}
	}

	if done > 0 {
		b.mu.Lock()
		b.say("the board tidied its storage", "objects", done, "as_of", r.at.UTC().Format(time.RFC3339))
		b.mu.Unlock()
	}
	return done
}
