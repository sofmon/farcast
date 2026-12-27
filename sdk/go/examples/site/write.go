package main

import (
	"context"
	"errors"
	"io"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// This file is the board's side of the form: whether a post is taken, and
// what is written to storage when it is. It decides by what storage says at
// that moment, and never by what a visitor's form claims about its writer.
//
// Two copies of the program run for a moment at every update, and the
// owner's helper writes from another machine. No lock reaches across them.
// What keeps them from spoiling each other's work is in the names: a writer
// has one place a day, and gone beats shown beats waiting.

// A refusal says why a form was not taken. The zero value means that it was.
type refusal int

const (
	taken refusal = iota

	// Storage does not answer. Nothing was stored, and the writer is told to
	// keep a copy.
	refStorage

	// About the writer.
	refUnknown   // no such username and password
	refBlocked   // the password was blocked, which is final
	refQuiet     // the owner told this writer to wait
	refToday     // one post a day
	refOneTry    // somebody new has one post waiting already
	refBeginAnew // the first post was refused: the writer begins as somebody new

	// About new people, while others can still write.
	refTooMany        // the public door counted too many forms from this address today
	refTooManyUnknown // the door could not ask how many there were
	refClosedToNew    // the owner closed the form to new people
	refWaitingFullForNew
	refDayFullForNew

	// About everybody.
	refWaitingFull
	refDayFull
	refBoardFull

	// About the form itself.
	refNoConversation // it adds to a conversation that is not there
	refNoPost         // there is no such post of this writer to take back
)

// A letter is a post as a form sent it, checked for its shape and not yet
// for whether it may be taken.
type letter struct {
	now   time.Time
	name  string // on one line
	words string // in the shape boardfile.Words gives
	to    string // the conversation it adds to, or "" to begin one

	// Of somebody who comes back: the mark at the end of their username, and
	// their password in the shape it is compared in. Both are empty for
	// somebody new.
	mark, password string
	returning      bool

	tooMany string // what the public door said: "", "limit" or "unknown"
}

// A receipt is what became of a form.
type receipt struct {
	refusal refusal
	until   string // for refQuiet: the day from which the writer may write again
	again   bool   // this very post was taken before, and still is
	post    string // the post's name in storage

	// For somebody new: what their phone or browser is to keep. The password
	// is in no other place after this: storage gets its fingerprint.
	username, password string
}

// take decides whether a post is taken, and stores it if so. random is where
// a new writer's mark and password are drawn from.
func (b *board) take(ctx context.Context, l letter, random io.Reader) receipt {
	b.writing.Lock()
	defer b.writing.Unlock()

	// What can be refused without reading the whole board is refused first.
	// A form with a made-up username, or one from an address that sent too
	// many, must not cost a listing of everything: forms that come fast
	// would keep everybody else waiting.
	mark, fromNew := l.mark, true
	var names []string
	if l.returning {
		var refused *receipt
		if names, refused = b.whose(ctx, mark, l.password, nil); refused != nil {
			return *refused
		}
	} else if r := tooMany(l.tooMany); r != taken {
		return receipt{refusal: r}
	}

	v := b.lookNow(ctx)
	if v.now != open || v.reading == nil {
		return receipt{refusal: refStorage}
	}
	x := v.reading.index
	today := boardfile.Day(l.now)
	if l.to != "" && v.reading.byTitle[l.to] == nil {
		return receipt{refusal: refNoConversation}
	}

	if l.returning {
		// The board was read after the password was checked. If the mark
		// got a note in between, a block for one, that note counts.
		if _, refused := b.whose(ctx, mark, l.password, &whoseBefore{names: names, now: made(x, mark)}); refused != nil {
			return *refused
		}
		if until := x.quietUntil(mark, today); until != "" {
			return receipt{refusal: refQuiet, until: until}
		}
		if id := today + "-" + mark; x.taken(mark, id) {
			// The day's place is used. If it is by this very post, the form
			// came twice: a browser sends one again by itself when the
			// connection ends before the answer (ADR 0026, decision 15).
			if same, err := b.agreedTo(ctx, id, l.words); err != nil {
				return b.unstored(err)
			} else if same && (x.waiting[id] != "" || x.shown[id] != "") {
				return receipt{again: true, post: id}
			}
			return receipt{refusal: refToday}
		}
		if fromNew = !x.known(mark); fromNew {
			switch {
			case x.refused(mark):
				return receipt{refusal: refBeginAnew}
			case x.waits(mark):
				return receipt{refusal: refOneTry}
			}
		}
	}
	if fromNew {
		if r := tooMany(l.tooMany); r != taken {
			return receipt{refusal: r}
		}
		if x.closedToNew {
			return receipt{refusal: refClosedToNew}
		}
	}
	if r := b.limits.reached(x.count(today), fromNew); r != taken {
		return receipt{refusal: r}
	}

	out := receipt{}
	var note []byte
	if !l.returning {
		var err error
		if mark, err = freeMark(x, random); err != nil {
			return b.unstored(err)
		}
		if out.password, err = boardfile.NewPassword(random); err != nil {
			return b.unstored(err)
		}
		canon, _ := boardfile.CanonPassword(out.password)
		note = boardfile.WriterNote{Password: boardfile.PasswordFingerprint(mark, canon)}.Format()
		out.username = boardfile.Username(l.name, mark)
	}
	out.post = today + "-" + mark
	name, _ := boardfile.ParsePostName(out.post)
	pile := boardfile.Known
	if fromNew {
		pile = boardfile.New
	}
	post := boardfile.Post{Name: l.name, Mark: mark, Day: name.Day, At: l.now, Title: l.to, Words: l.words}
	agreed := boardfile.Agreement{Day: name.Day, Mark: mark, Sentences: boardfile.SentencesNow, Text: boardfile.Fingerprint(l.words)}

	// The agreement first, so that no post is without one. Then the way
	// back, so that no post waits whose writer was shown a password that
	// opens nothing. The post last: until it is written, nothing waits.
	steps := []struct {
		key  string
		data []byte
	}{
		{boardfile.AgreedDir + out.post, agreed.Format()},
		{boardfile.WriterDir + mark + "/" + boardfile.WriterName(l.now), note},
		{boardfile.WaitingDir + pile + "/" + out.post, post.Format()},
	}
	for i, s := range steps {
		if s.data == nil {
			continue
		}
		if err := b.store.Write(ctx, b.prefix+s.key, s.data); err != nil {
			// Take back what was written, the last first, and beginning
			// with the write that failed: storage may have taken an object
			// and still reported a failure, when the answer came too late.
			// It stops at the first object it cannot delete, so that the
			// agreement never goes while its post may be there. What stays
			// then is a post with its agreement, or an agreement to a post
			// that does not exist, or a fingerprint that opens nothing.
			for j := i; j >= 0; j-- {
				if steps[j].data == nil {
					continue
				}
				if b.drop(context.WithoutCancel(ctx), steps[j].key) != nil {
					break
				}
			}
			return b.unstored(err)
		}
	}
	return out
}

// takeBack removes a writer's own post at once, whether it waits or is
// shown. The text is deleted. Where others could already read it, a line
// stays in its place.
func (b *board) takeBack(ctx context.Context, now time.Time, mark, password, id string) receipt {
	b.writing.Lock()
	defer b.writing.Unlock()

	names, refused := b.whose(ctx, mark, password, nil)
	if refused != nil {
		return *refused
	}
	v := b.lookNow(ctx)
	if v.now != open || v.reading == nil {
		return receipt{refusal: refStorage}
	}
	x := v.reading.index
	if _, refused := b.whose(ctx, mark, password, &whoseBefore{names: names, now: made(x, mark)}); refused != nil {
		return *refused
	}
	if name, ok := boardfile.ParsePostName(id); !ok || name.Mark != mark || name.N != 0 {
		return receipt{refusal: refNoPost}
	}
	if _, gone := x.gone[id]; gone {
		return receipt{post: id, again: true}
	}
	note := boardfile.GoneNote{Day: now, Reason: boardfile.GoneTakenBack}
	var text string
	if title, ok := x.shown[id]; ok {
		note.Title, text = title, boardfile.ShownDir+title+"/"+id
	} else if pile, ok := x.waiting[id]; ok {
		text = boardfile.WaitingDir + pile + "/" + id
	} else {
		return receipt{refusal: refNoPost}
	}
	// The note first: from that moment the post is shown to nobody, because
	// gone beats shown. Then the text.
	if err := b.store.Write(ctx, b.prefix+boardfile.GoneDir+id, note.Format()); err != nil {
		return b.unstored(err)
	}
	if err := b.drop(ctx, text); err != nil {
		// Hidden, and its text still in storage. The board removes it the
		// next time it tidies, and says so in the log until then.
		b.complain("a post was taken back and its text could not be deleted yet", err)
	}
	// Read again, so that the text leaves what the program shows now and
	// not in five minutes. If storage does not answer just then, the post is
	// taken out of what is shown all the same.
	again := b.lookNow(ctx)
	if again.now != open {
		b.hide(id, boardfile.GoneTakenBack)
		return receipt{post: id}
	}
	// A summary that was written from the post goes with it.
	for _, key := range again.reading.index.oldSums {
		if err := b.drop(ctx, key); err != nil {
			b.complain("a post was taken back and a summary could not be deleted yet", err)
			break
		}
	}
	return receipt{post: id}
}

// block ends a password, at once and for good. Nobody can write or take a
// post back with it after that, and nobody can undo it: whoever stole a
// password can block it too, and that ends the matter better than letting
// them write.
func (b *board) block(ctx context.Context, now time.Time, mark, password string) receipt {
	b.writing.Lock()
	defer b.writing.Unlock()

	names, err := b.madeNow(ctx, mark)
	if err != nil {
		return b.unstored(err)
	}
	switch s, err := b.standing(ctx, mark, password, names); {
	case err != nil:
		return b.unstored(err)
	case s == blockedNow:
		return receipt{again: true}
	case s != opens:
		return receipt{refusal: refUnknown}
	}
	// The latest note counts, so this one must be the latest by its name,
	// also if this machine's clock is behind the one that wrote the last.
	// A name holds whole seconds: a block in the same second as the note
	// before it would take that note's name, and its place.
	at := now.Truncate(time.Second)
	if last, ok := boardfile.ParseWriterName(names[len(names)-1]); ok && !at.After(last) {
		at = last.Add(time.Second)
	}
	key := boardfile.WriterDir + mark + "/" + boardfile.WriterName(at)
	if err := b.store.Write(ctx, b.prefix+key, boardfile.WriterNote{Blocked: true}.Format()); err != nil {
		return b.unstored(err)
	}
	return receipt{}
}

// check says whether a username and password are a writer's, and changes
// nothing. It answers the form that lets a browser save them.
func (b *board) check(ctx context.Context, mark, password string) receipt {
	names, err := b.madeNow(ctx, mark)
	if err != nil {
		return b.unstored(err)
	}
	switch s, err := b.standing(ctx, mark, password, names); {
	case err != nil:
		return b.unstored(err)
	case s == blockedNow:
		return receipt{refusal: refBlocked}
	case s != opens:
		return receipt{refusal: refUnknown}
	}
	return receipt{}
}

// tooMany reads what the public door said about the address a form came
// from, for a writer who has no post on the board.
func tooMany(sign string) refusal {
	switch sign {
	case "":
		return taken
	case tooManyLimit:
		return refTooMany
	}
	// The door could not ask, or said something this program does not know.
	// A sign nobody understands never opens the form wider.
	return refTooManyUnknown
}

// whoseBefore is what whose already knows from an earlier call: the names of
// the mark's notes it went by then, and the names as they are now.
type whoseBefore struct{ names, now []string }

// whose says whether a username and password are a writer's, by the notes of
// that one mark, and returns the names of those notes. It lists nothing but
// them. With before, it asks storage again only if the mark has got a note
// since. The receipt is the refusal, or nil for the mark's own password.
func (b *board) whose(ctx context.Context, mark, password string, before *whoseBefore) ([]string, *receipt) {
	var names []string
	if before != nil {
		if len(before.now) == len(before.names) && (len(before.now) == 0 || before.now[len(before.now)-1] == before.names[len(before.names)-1]) {
			return before.names, nil
		}
		names = before.now
	} else {
		var err error
		if names, err = b.madeNow(ctx, mark); err != nil {
			r := b.unstored(err)
			return nil, &r
		}
	}
	switch s, err := b.standing(ctx, mark, password, names); {
	case err != nil:
		r := b.unstored(err)
		return nil, &r
	case s == blockedNow:
		return nil, &receipt{refusal: refBlocked}
	case s != opens:
		return nil, &receipt{refusal: refUnknown}
	}
	return names, nil
}

// How a password stands.
type standing int

const (
	unknown    standing = iota // no such mark, or not its password
	opens                      // the mark's password
	blockedNow                 // it was the mark's password, and is blocked
)

// standing reads the notes of a mark, the latest first, and says how the
// password stands. names are the names of the notes, the oldest first.
//
// The latest note counts. If that is a block, the notes before it tell
// whether the caller holds the password that was blocked: only then are they
// told so. Anybody else learns nothing about the mark, not even that its
// writer blocked it.
func (b *board) standing(ctx context.Context, mark, password string, names []string) (standing, error) {
	if password == "" || !boardfile.ValidMark(mark) {
		return unknown, nil
	}
	blocked := false
	for i := len(names) - 1; i >= 0; i-- {
		data, err := b.store.Read(ctx, b.prefix+boardfile.WriterDir+mark+"/"+names[i])
		switch {
		case errors.Is(err, farcast.ErrObjectNotFound):
			continue
		case errors.Is(err, farcast.ErrIntegrity), errors.Is(err, farcast.ErrTooLarge):
			return unknown, nil // a note nobody can read opens nothing
		case err != nil:
			return unknown, err
		}
		n, ok := boardfile.ParseWriter(data)
		switch {
		case !ok:
			return unknown, nil
		case n.Blocked:
			blocked = true
			continue
		case !n.Opens(mark, password):
			return unknown, nil
		case blocked:
			return blockedNow, nil
		}
		return opens, nil
	}
	return unknown, nil
}

func made(x *index, mark string) []string {
	if m := x.marks[mark]; m != nil {
		return m.made
	}
	return nil
}

// madeNow lists the notes of one mark, for a form that needs nothing else of
// the board.
func (b *board) madeNow(ctx context.Context, mark string) ([]string, error) {
	if !boardfile.ValidMark(mark) {
		return nil, nil
	}
	dir := b.prefix + boardfile.WriterDir + mark + "/"
	keys, err := b.store.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, key := range keys {
		if _, ok := boardfile.ParseWriterName(key[len(dir):]); ok {
			names = append(names, key[len(dir):])
		}
	}
	return names, nil
}

// agreedTo reports whether the agreement kept for a post is one to these
// very words.
func (b *board) agreedTo(ctx context.Context, id, words string) (bool, error) {
	data, err := b.store.Read(ctx, b.prefix+boardfile.AgreedDir+id)
	switch {
	case errors.Is(err, farcast.ErrObjectNotFound), errors.Is(err, farcast.ErrIntegrity), errors.Is(err, farcast.ErrTooLarge):
		return false, nil
	case err != nil:
		return false, err
	}
	a, ok := boardfile.ParseAgreed(data)
	name, _ := boardfile.ParsePostName(id)
	return ok && a.Holds(name, words), nil
}

// freeMark draws a mark that nothing in storage names yet.
func freeMark(x *index, random io.Reader) (string, error) {
	for range 16 {
		mark, err := boardfile.NewMark(random)
		if err != nil {
			return "", err
		}
		if x.marks[mark] == nil {
			return mark, nil
		}
	}
	return "", errors.New("no free mark was drawn")
}

// drop deletes an object. One that is not there is deleted.
func (b *board) drop(ctx context.Context, key string) error {
	if err := b.store.Delete(ctx, b.prefix+key); err != nil && !errors.Is(err, farcast.ErrObjectNotFound) {
		return err
	}
	return nil
}

// unstored says in the log that storage did not take or give something, by
// the kind of the failure alone, and returns the receipt for it.
func (b *board) unstored(err error) receipt {
	b.complain("the board's storage did not answer a form", err)
	return receipt{refusal: refStorage}
}

func (b *board) complain(msg string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.say(msg, "kind", kind(err))
}
