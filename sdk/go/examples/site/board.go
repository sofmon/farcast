package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// How the board keeps up with storage.
const (
	// lookEvery is how long the program is content with what it read. It looks
	// again only when somebody visits, so a board nobody reads costs nothing.
	lookEvery = 5 * time.Minute

	// lookAfterFailure is how soon it looks again after storage did not answer.
	// A look that fails costs nothing at the cloud, and a board that comes back
	// a minute after its storage is unlocked is worth more than four minutes.
	lookAfterFailure = time.Minute

	// lookTimeout ends a look that hangs.
	lookTimeout = 5 * time.Minute

	// formTimeout ends the look that a form waits for. The public door gives
	// the program 30 seconds to answer a form (ADR 0026, decision 15), and
	// the form may have waited for its turn before (form.go).
	formTimeout = 12 * time.Second

	// patience is how long a visitor waits for a look that their own visit
	// began, or for the first one. After that they get what there is.
	patience = 2 * time.Second

	// readers is how many posts are fetched at once.
	readers = 8
)

// A condition is what the board knows about its storage.
type condition int

const (
	// loading: nothing was read yet, and nothing has failed yet.
	loading condition = iota
	// open: storage answered the last time the board looked.
	open
	// locked: storage is sealed. The posts are intact, and nobody can read
	// them until the storage is unlocked.
	locked
	// away: storage could not be reached, or its answer could not be used.
	// Nothing is known about the posts.
	away
)

func (c condition) String() string {
	return [...]string{"loading", "open", "locked", "out of reach"}[c]
}

// An entry is one place in a conversation: a post, or the line that stays
// where a post stood that is gone.
type entry struct {
	id   string
	day  time.Time
	post *boardfile.Post // nil when the post is gone
	gone string          // why, when it is
}

// A conversation is the posts under one title, the oldest first.
type conversation struct {
	title   string
	entries []entry
	last    time.Time          // the day of its last post that is shown, or of the first line where none is
	summary *boardfile.Summary // nil where there is none to show
}

// A reading is everything the board read from storage at one moment. It is
// never changed after it is made, so a page can be written from it without a
// lock.
type reading struct {
	at            time.Time
	conversations []*conversation // the liveliest comes first: see inOrder
	byTitle       map[string]*conversation
	summary       *boardfile.Summary // of the whole board; nil where there is none to show
	unreadable    int                // posts that are there and could not be shown
	badSums       int                // summaries that are there and cannot be read, or are none
	index         *index
}

// A view is what a page is written from: the last full reading, if there ever
// was one, and what the board knows of its storage now.
type view struct {
	reading *reading
	now     condition
}

// nothing reports whether the board has nothing it can show. That is so
// before its first reading, and also when storage stopped answering after a
// reading that found no conversation: "there was nothing at 14:05" would be
// read as "there is nothing", and nobody knows that.
func (v view) nothing() bool {
	return v.reading == nil || (v.now != open && len(v.reading.conversations) == 0)
}

// A board holds the conversations in memory and answers from there, as
// section 5 of the design says: it reads everything once, and after that looks
// for changes when somebody visits, at most every five minutes.
//
// A post's object is written once and never changed, so the board fetches
// each only once. What changes is which objects there are, and a listing
// tells that.
type board struct {
	store  farcast.StorageAPI
	prefix string // the application's own part of storage, ending in "/"
	log    farcast.Logger
	clock  func() time.Time
	wait   time.Duration // patience, shorter in tests

	mu      sync.Mutex
	reading *reading
	now     condition
	tried   time.Time     // when the last look began
	failed  bool          // whether it failed
	looking chan struct{} // closed when the look that is running ends
	said    string        // the last line written to the log, not to repeat it

	// Only the one look that runs at a time touches these.
	posts map[string]*boardfile.Post    // by the object's full name
	notes map[string]boardfile.GoneNote // the same
	sums  map[string]*boardfile.Summary // the same; nil for one that is no summary

	// The form's side: see write.go and upkeep.go.
	writing sync.Mutex // one form is decided at a time
	limits  limits
	tidies  bool      // whether it tidies its storage by itself; not in most tests
	kept    time.Time // when it last did; under mu
}

func newBoard(store farcast.StorageAPI, prefix string, log farcast.Logger) *board {
	return &board{
		store: store, prefix: prefix, log: log,
		clock: time.Now, wait: patience, limits: firstGuesses, tidies: true,
		posts: map[string]*boardfile.Post{}, notes: map[string]boardfile.GoneNote{}, sums: map[string]*boardfile.Summary{},
	}
}

// view returns what there is to show. When the last look is old enough it
// begins a new one, and waits a moment for it: for a small board that is
// enough to answer with what storage says now.
func (b *board) view(ctx context.Context) view {
	b.mu.Lock()
	began := false
	if b.looking == nil && b.due() {
		b.looking, b.tried, began = make(chan struct{}), b.clock(), true
		go b.look(b.looking, lookTimeout)
	}
	running := b.looking
	first := b.reading == nil
	b.mu.Unlock()

	if running != nil && (began || first) {
		timer := time.NewTimer(b.wait)
		select {
		case <-running:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	return view{reading: b.reading, now: b.now}
}

// due reports whether it is time to look again. The caller holds the lock.
func (b *board) due() bool {
	if b.tried.IsZero() {
		return true
	}
	every := lookEvery
	if b.failed {
		every = lookAfterFailure
	}
	return b.clock().Sub(b.tried) >= every
}

// lookNow reads the board at this moment and returns what it found. A form
// is decided by it: whether somebody may write is asked of storage as it is
// now, and not as it was five minutes ago.
func (b *board) lookNow(ctx context.Context) view {
	for {
		b.mu.Lock()
		if b.looking == nil {
			done := make(chan struct{})
			b.looking, b.tried = done, b.clock()
			b.mu.Unlock()
			b.look(done, formTimeout)
			break
		}
		// A look is under way. It began before this form came, so its
		// answer is not new enough: wait for it, and then look again.
		running := b.looking
		b.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
			return view{now: away}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return view{reading: b.reading, now: b.now}
}

// hide takes a post out of what the board shows, in memory alone. It is for
// the moment after a post was taken back in which storage does not answer:
// the note is written, and no new reading says so yet. A summary that was
// written from the post goes with it.
func (b *board) hide(id, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reading == nil {
		return
	}
	r := *b.reading
	r.conversations, r.byTitle = nil, map[string]*conversation{}
	if from(r.summary, id) {
		r.summary = nil
	}
	for _, c := range b.reading.conversations {
		without := *c
		without.entries = append([]entry(nil), c.entries...)
		if from(c.summary, id) {
			without.summary = nil
		}
		for i := range without.entries {
			if without.entries[i].id == id {
				without.entries[i].post, without.entries[i].gone = nil, reason
			}
		}
		r.conversations = append(r.conversations, &without)
		r.byTitle[without.title] = &without
	}
	r.inOrder()
	b.reading = &r
}

// from reports whether a summary was written from this post.
func from(s *boardfile.Summary, id string) bool {
	return s != nil && slices.Contains(s.Posts, id)
}

// look reads the board once and keeps the outcome. It runs apart from the
// visit that began it, so a visitor who leaves does not end it.
func (b *board) look(done chan struct{}, within time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	r, strange, err := b.read(ctx)

	b.mu.Lock()
	defer b.mu.Unlock()
	defer close(done)
	b.looking = nil
	b.failed = err != nil
	if err != nil {
		// What was read before stays. A storage that does not answer says
		// nothing about the posts, and least of all that there are none.
		b.now = locked
		if !errors.Is(err, farcast.ErrStorageSealed) {
			b.now = away
		}
		b.say("the board's storage does not answer", "condition", b.now.String(), "kind", kind(err))
		return
	}
	b.reading, b.now = r, open
	shown, gone, summaries := 0, 0, 0
	if r.summary != nil {
		summaries++
	}
	for _, c := range r.conversations {
		if c.summary != nil {
			summaries++
		}
		for _, e := range c.entries {
			if e.post != nil {
				shown++
			} else {
				gone++
			}
		}
	}
	b.say("the board was read", "conversations", len(r.conversations), "posts", shown,
		"gone", gone, "summaries", summaries, "waiting", len(r.index.waiting), "unreadable", r.unreadable, "unreadable_summaries", r.badSums, "strange_names", strange)
	if b.tidies && (b.kept.IsZero() || b.clock().Sub(b.kept) >= tidyEvery) {
		b.kept = b.clock()
		go b.tidy(r)
	}
}

// say writes a line to the log unless it is the one written last. The log
// gets numbers and conditions only: never a name, a text, a title or the name
// of an object. The name of an object is locked in storage, and a log is not.
func (b *board) say(msg string, args ...any) {
	line := fmt.Sprintln(append([]any{msg}, args...)...)
	if line == b.said {
		return
	}
	b.said = line
	b.log.Info(context.Background(), msg, args...)
}

// kind names an error by what the SDK says it is, without its words.
func kind(err error) string {
	switch {
	case errors.Is(err, farcast.ErrStorageSealed):
		return "sealed"
	case errors.Is(err, farcast.ErrNotImplemented):
		return "no storage in this build"
	case errors.Is(err, farcast.ErrPermission):
		return "not permitted"
	case errors.Is(err, farcast.ErrIntegrity):
		return "failed authentication"
	case errors.Is(err, farcast.ErrInvalidKey):
		return "malformed key"
	case errors.Is(err, context.DeadlineExceeded):
		return "took too long"
	case errors.Is(err, farcast.ErrStorageUnavailable):
		return "unavailable"
	}
	return "other"
}

// read lists everything under board/, fetches the posts and notes it does not
// have yet, and puts the conversations together. It also returns how many
// names in storage it did not understand.
//
// One listing tells it all: listing returns names only, and what the board
// must know about a post that waits, a writer who must wait or a mark that
// has a password is in the names. The text of a post that waits is never
// fetched here.
//
// Any error means that storage did not answer in full, and then nothing is
// returned: half a board would read as if the rest did not exist.
func (b *board) read(ctx context.Context) (*reading, int, error) {
	keys, err := b.store.List(ctx, b.prefix+boardfile.BoardDir)
	if err != nil {
		return nil, 0, err
	}
	r := &reading{at: b.clock(), byTitle: map[string]*conversation{}, index: newIndex()}
	x := r.index
	strange := 0

	type place struct {
		key string
		boardfile.Place
	}
	var shown, waiting []place
	gone := map[string]string{} // a post's name to its note's full name
	sums := map[string]place{}  // a conversation's title, or "", to its latest summary
	for _, key := range keys {
		own := strings.TrimPrefix(key, b.prefix)
		p := boardfile.ParsePlace(own)
		switch p.Kind {
		case "shown":
			shown = append(shown, place{key, p})
		case "gone":
			gone[p.Post] = key
		case "waiting":
			waiting = append(waiting, place{key, p})
		case "quiet":
			x.mark(p.Mark).wait(p.Day, own)
		case "writer":
			x.mark(p.Mark).made = append(x.mark(p.Mark).made, p.Made)
		case "summary":
			latest, have := sums[p.Title]
			if have && latest.Made > p.Made {
				x.oldSums = append(x.oldSums, own)
				continue
			}
			if have {
				x.oldSums = append(x.oldSums, strings.TrimPrefix(latest.key, b.prefix))
			}
			sums[p.Title] = place{key, p}
		case "closed-to-new":
			x.closedToNew = true
		default:
			strange++
			if strings.HasPrefix(own, boardfile.ShownDir) {
				// Something stands where a post would, and is none.
				r.unreadable++
			}
		}
	}

	// What is gone comes first, because gone beats shown: a post with a note
	// under gone is not fetched at all, and one that was is forgotten.
	var want []string
	listed := map[string]bool{}
	for _, p := range shown {
		listed[p.key] = true
		if _, isGone := gone[p.Post]; isGone {
			delete(b.posts, p.key)
		} else if b.posts[p.key] == nil {
			want = append(want, p.key)
		}
	}
	for _, key := range gone {
		listed[key] = true
		if _, have := b.notes[key]; !have {
			want = append(want, key)
		}
	}
	for _, p := range sums {
		listed[p.key] = true
		if _, have := b.sums[p.key]; !have {
			want = append(want, p.key)
		}
	}

	fetched, err := b.fetch(ctx, want)
	if err != nil {
		return nil, 0, err
	}

	for _, p := range shown {
		x.mark(p.Name.Mark).post(p.Post)
		if _, isGone := gone[p.Post]; isGone {
			// The text is still in storage, where nobody is shown it. The
			// board removes it when it tidies. Whether a line stays in its
			// place is the note's to say, below, and never this object's:
			// it may have been put here after the post was taken back, by
			// an owner who was still reading it.
			x.hidden = append(x.hidden, hidden{key: strings.TrimPrefix(p.key, b.prefix), post: p.Post, title: p.Title})
			continue
		}
		have := b.posts[p.key]
		if have == nil {
			data, ok := fetched[p.key]
			if !ok {
				// Listed, and not there when it was fetched: removed in between.
				continue
			}
			// It stands on the board, also if it cannot be read: its place
			// is used, and its writer can take it back.
			x.shown[p.Post] = p.Title
			if data == nil {
				r.unreadable++
				continue
			}
			if have, err = boardfile.ParsePost(p.Title, p.Name, data); err != nil {
				r.unreadable++
				continue
			}
			b.posts[p.key] = have
		}
		x.shown[p.Post] = p.Title
		x.mark(p.Name.Mark).shown++
		r.add(p.Title, entry{id: p.Post, day: p.Name.Day, post: have})
	}
	for id, noteKey := range gone {
		name, _ := boardfile.ParsePostName(id)
		x.mark(name.Mark).post(id)
		if data, ok := fetched[noteKey]; ok && data == nil {
			// The note is there and cannot be read. The post is gone all the
			// same. Nobody knows whether a line belongs somewhere: something
			// may be missing, and the page says so.
			x.gone[id], x.unsure[id] = boardfile.GoneNote{Reason: boardfile.GoneRemoved}, true
			r.unreadable++
			continue
		}
		n := b.note(noteKey, fetched)
		x.gone[id] = n
		// A line stays where others could read the post, and the note says
		// where that was. A note that names no conversation leaves none: the
		// post was never shown.
		if n.Title == "" {
			continue
		}
		r.add(n.Title, entry{id: id, day: name.Day, gone: n.Reason})
	}

	// Shown beats waiting, and gone beats both. A post that waits and is
	// also shown or gone was let through, refused or taken back while this
	// was written, and does not wait any more.
	shownAnywhere := map[string]bool{}
	for _, p := range shown {
		shownAnywhere[p.Post] = true
	}
	for _, p := range waiting {
		x.mark(p.Name.Mark).post(p.Post)
		_, isGone := gone[p.Post]
		if isGone || shownAnywhere[p.Post] {
			x.hidden = append(x.hidden, hidden{key: strings.TrimPrefix(p.key, b.prefix), post: p.Post})
			continue
		}
		if x.waiting[p.Post] != boardfile.Known {
			x.waiting[p.Post] = p.Pile
		}
	}

	// What is no longer in storage leaves the memory too.
	for key := range b.posts {
		if !listed[key] {
			delete(b.posts, key)
		}
	}
	for key := range b.notes {
		if !listed[key] {
			delete(b.notes, key)
		}
	}
	for key := range b.sums {
		if !listed[key] {
			delete(b.sums, key)
		}
	}

	texts := map[string]bool{} // the posts whose text is shown, by title/post, and by /post for any title
	for _, c := range r.byTitle {
		sort.SliceStable(c.entries, func(i, j int) bool { return before(c.entries[i], c.entries[j]) })
		for _, e := range c.entries {
			if e.post != nil {
				texts["/"+e.id], texts[c.title+"/"+e.id] = true, true
			}
		}
		r.conversations = append(r.conversations, c)
	}
	r.inOrder()
	for title, p := range sums {
		s, there := b.summary(p.key, p.Place, fetched)
		bad := s == nil || len(s.Points) == 0
		if bad && there {
			r.badSums++
		}
		// What cannot be shown goes from storage like any other, once a post
		// it was written from is gone.
		if s == nil || !r.stands(s, strings.TrimPrefix(p.key, b.prefix), texts) || bad {
			continue
		}
		if title == "" {
			r.summary = s
		} else if c := r.byTitle[title]; c != nil {
			c.summary = s
		}
	}
	return r, strange, nil
}

// inOrder finds the day of each conversation's last post, and puts the
// liveliest first, and of two that are equally lively the one that was
// written in last.
func (r *reading) inOrder() {
	var today time.Time // the day of the last post on the board: any day gives the same order
	for _, c := range r.conversations {
		c.last = time.Time{}
		for _, e := range c.entries {
			if e.post != nil || c.last.IsZero() {
				c.last = e.day
			}
		}
		if c.last.After(today) {
			today = c.last
		}
	}
	heat := map[*conversation]float64{}
	for _, c := range r.conversations {
		var posts []boardfile.PostName
		for _, e := range c.entries {
			if name, ok := boardfile.ParsePostName(e.id); ok && e.post != nil {
				posts = append(posts, name)
			}
		}
		heat[c] = boardfile.Heat(posts, today)
	}
	slices.SortFunc(r.conversations, func(x, y *conversation) int {
		return cmp.Or(cmp.Compare(heat[y], heat[x]), y.last.Compare(x.last), strings.Compare(x.title, y.title))
	})
}

// summary returns a summary, from memory or from what was just fetched, or
// nil where the object is none. Where only its points cannot be read it has
// none, and says which posts it was written from. It also reports whether the object is there:
// one that was removed while the board was read is not.
func (b *board) summary(key string, p boardfile.Place, fetched map[string][]byte) (*boardfile.Summary, bool) {
	if s, have := b.sums[key]; have {
		return s, true
	}
	data, there := fetched[key]
	if data == nil {
		return nil, there // it is asked for again at the next look
	}
	s, _ := boardfile.ParseSummary(p.Title, p.Made, data)
	b.sums[key] = s
	return s, true
}

// stands reports whether a summary may be shown: every post it was written
// from is shown, with its text, where it was. One that was written from a post
// that is gone is shown to nobody, and is deleted when the board tidies.
func (r *reading) stands(s *boardfile.Summary, key string, texts map[string]bool) bool {
	x, stands, went := r.index, true, false
	for _, id := range s.Posts {
		if _, gone := x.gone[id]; gone {
			// A note that cannot be read right now hides the post, and says
			// nothing for good.
			stands, went = false, went || !x.unsure[id]
		} else if !texts[s.Title+"/"+id] {
			// Somebody may have deleted the post by hand, with no note.
			stands, went = false, went || x.shown[id] == ""
		}
	}
	if went {
		x.oldSums = append(x.oldSums, key)
	}
	return stands
}

// note returns what a note under gone says, from memory or from what was just
// fetched. A note that could not be read still hides its post.
func (b *board) note(key string, fetched map[string][]byte) boardfile.GoneNote {
	if n, have := b.notes[key]; have {
		return n
	}
	data, ok := fetched[key]
	if !ok || data == nil {
		return boardfile.GoneNote{Reason: boardfile.GoneRemoved}
	}
	n := boardfile.ParseGone(data)
	b.notes[key] = n
	return n
}

func (r *reading) add(title string, e entry) {
	c := r.byTitle[title]
	if c == nil {
		c = &conversation{title: title}
		r.byTitle[title] = c
	}
	c.entries = append(c.entries, e)
}

// before orders the entries of a conversation: by day, then by the time a
// post was written, then by name, so that the order never changes.
func before(x, y entry) bool {
	if !x.day.Equal(y.day) {
		return x.day.Before(y.day)
	}
	var xt, yt time.Time
	if x.post != nil {
		xt = x.post.At
	}
	if y.post != nil {
		yt = y.post.At
	}
	if !xt.Equal(yt) {
		return xt.Before(yt)
	}
	return x.id < y.id
}

// fetch reads the named objects, a few at a time. An object that is not there
// any more is left out of the answer, and one that fails authentication is in
// it as nil: there, and not readable. Anything else ends the fetch, because
// then storage itself did not answer.
func (b *board) fetch(ctx context.Context, keys []string) (map[string][]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu    sync.Mutex
		out   = make(map[string][]byte, len(keys))
		first error
		wg    sync.WaitGroup
		next  = make(chan string)
	)
	for range min(readers, len(keys)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for key := range next {
				data, err := b.store.Read(ctx, key)
				mu.Lock()
				switch {
				case err == nil:
					if data == nil {
						data = []byte{}
					}
					out[key] = data
				case errors.Is(err, farcast.ErrObjectNotFound):
				case errors.Is(err, farcast.ErrIntegrity), errors.Is(err, farcast.ErrTooLarge):
					out[key] = nil
				default:
					if first == nil {
						first = err
						cancel()
					}
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, key := range keys {
		select {
		case next <- key:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	if first != nil {
		return nil, first
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
