package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A desk is where the owner of a site reads what waits on its board: a
// folder on their own machine, and a way to carry objects to and from the
// FarCast's storage.
//
// The folder holds a copy of the board, laid out as the application's own
// part of storage is. The texts in it that wait were shown to nobody, so the
// folder is the owner's alone. It keeps nothing that the board has
// forgotten: every fetch takes out of it what storage does not keep any more
// (fetch and forget).
type desk struct {
	work   string // the folder
	carry  carrier
	asking bool                // a summary is being made, and its question and answer lie in the folder
	sums   map[string][]string // a conversation's title, or "", to when each summary that storage has of it was made, the earliest first
	asked  bool                // this run has asked storage anew for what the writers of posts that were never shown agreed to
	in     *bufio.Reader
	out    io.Writer
	now    func() time.Time
	random io.Reader // where a mark and a password for somebody who wrote by mail are drawn from
	owner  string    // the name the owner writes under
}

// outDir is where a change lies in the folder while it is uploaded, laid out
// as storage is. It is deleted when the upload is over, and at every fetch.
const outDir = "out"

// ownerMark is the mark of the owner's own posts. It is longer than the marks
// the site makes for visitors, so the site never makes it for one. No
// password is ever kept for it, so nobody comes back under it through the
// form.
const ownerMark = "farcast"

// A copy is the board as the folder on this machine has it after a fetch.
type copyOf struct {
	waiting []*waits
	shown   map[string]string // a post that stands on the board, to its title
	gone    map[string]bool
	titles  map[string]string // a conversation's title, to the day of its last post
	sums    map[string]string // a conversation's title, or "" for the whole board, to when its last summary was made
	known   map[string]bool   // marks with a post on the board
	marks   map[string]bool   // every mark that anything names
	closed  bool              // the form is closed to new people
	left    []string          // posts that wait and are shown or gone already: left over
	stale   []string          // posts under shown in this folder that are gone
}

// A waits is one post that waits to be read.
type waits struct {
	key    string // below the application's own part of storage
	id     string
	name   boardfile.PostName
	pile   string
	post   *boardfile.Post // nil if it cannot be read as a post
	agreed bool            // the agreement in storage is one to this very text
}

func (d *desk) say(format string, args ...any) { _, _ = fmt.Fprintf(d.out, format+"\n", args...) }

func (d *desk) path(key string) string { return filepath.Join(d.work, filepath.FromSlash(key)) }

// fetch brings the folder up to date. What waits and the switch are fetched
// anew every time, because they change. Everything else is written once, so
// only what is new comes down. It is the weekly copy of the design's section
// 5 as well: shown, gone, quiet, writer and agreed.
//
// What is written once can still be deleted: by the site's program, which
// tidies its storage by itself, by a writer who takes a post back, by the
// owner. A copy that only ever takes would keep all of that for good. So
// after a fetch the folder has nothing that the board has forgotten:
//
//   - the text of a post that is gone is deleted here too;
//   - what a writer agreed to stays here unasked only where others can read
//     the post or could, because storage keeps those. Every other
//     agreement is deleted here and asked of storage anew: that of a post
//     that waits at every fetch, the rest once in a run of the helper. What
//     storage has not got does not come back;
//   - a wait, the note of a post that was never shown and the fingerprint
//     of a password go by the board's own rules (forget).
func (d *desk) fetch() error { return d.fetchAnd(nil) }

// fetchAnd fetches, and calls seen when everything has come down and nothing
// was deleted yet for being gone or forgotten: what lies in the folder at
// that moment and was not there before is in storage.
func (d *desk) fetchAnd(seen func()) error {
	// outDir first: a run that was stopped while it uploaded left there what
	// it was about to send, a post's text among it. So can a question for a
	// summary have posts in it that are gone by now.
	// The summaries are few and small, and come down anew: which one counts,
	// and which are to be deleted, is said by what storage has.
	anew := []string{outDir, boardfile.SummaryDir, boardfile.WaitingDir, boardfile.ClosedToNew}
	if !d.asking {
		anew = append(anew, summaryDir)
	}
	for _, changing := range anew {
		if err := os.RemoveAll(d.path(changing)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(d.work, 0o700); err != nil {
		return err
	}
	if err := d.carry.fetch(strings.TrimSuffix(boardfile.BoardDir, "/"), d.path(boardfile.BoardDir)); err != nil {
		return err
	}
	n, err := d.names()
	if err != nil {
		return err
	}
	for id := range n.agreed {
		switch {
		case n.waiting[id]:
			// It decides whether the post may be shown, and a copy from an
			// earlier day could be one to another text.
		case n.public(id):
			continue // storage keeps this one
		case d.asked:
			continue
		}
		if err := d.drop(boardfile.AgreedDir + id); err != nil {
			return err
		}
	}
	if err := d.carry.fetch(strings.TrimSuffix(boardfile.AgreedDir, "/"), d.path(boardfile.AgreedDir)); err != nil {
		return err
	}
	d.asked = true
	d.sums = n.sums
	for _, made := range d.sums {
		slices.Sort(made)
	}
	if seen != nil {
		seen()
	}
	// Forgetting comes before the texts of what is gone are deleted here:
	// like the program, it keeps a note for as long as an object of its post
	// is there.
	if err := d.forget(); err != nil {
		return err
	}
	// What is gone leaves this machine too. An old copy could otherwise
	// bring back a post that somebody took back.
	c, err := d.load()
	if err != nil {
		return err
	}
	for _, key := range c.stale {
		if err := d.drop(key); err != nil {
			return err
		}
	}
	return nil
}

// A names is what the names in the folder say, with the notes of what is
// gone. No text is read for it.
type names struct {
	shown   map[string]bool               // posts with a text under shown
	waiting map[string]bool               // posts that wait
	gone    map[string]boardfile.GoneNote // posts that are gone, to their notes
	agreed  map[string]bool               // posts with what their writer agreed to
	waits   map[string]string             // an object under quiet, to the day in its name
	made    map[string][]string           // a mark, to the names of its writer objects
	sums    map[string][]string           // a conversation's title, or "", to the names of its summaries
}

// public reports whether others can read the post or could: it is on the
// board, or its note says where it stood. A text under shown whose note names
// no conversation was never read by anybody: its writer took the post back,
// or it ran out, in the moment in which it was let through.
func (n *names) public(id string) bool {
	note, gone := n.gone[id]
	return note.Title != "" || (n.shown[id] && !gone)
}

func (d *desk) names() (*names, error) {
	n := &names{shown: map[string]bool{}, waiting: map[string]bool{}, gone: map[string]boardfile.GoneNote{},
		agreed: map[string]bool{}, waits: map[string]string{}, made: map[string][]string{}, sums: map[string][]string{}}
	walk := func(place string, each func(key, name string) error) error {
		err := filepath.WalkDir(d.path(place), func(name string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			rel, err := filepath.Rel(d.work, name)
			if err != nil {
				return err
			}
			return each(filepath.ToSlash(rel), name)
		})
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	err := walk(boardfile.BoardDir, func(key, name string) error {
		switch p := boardfile.ParsePlace(key); p.Kind {
		case "shown":
			n.shown[p.Post] = true
		case "waiting":
			n.waiting[p.Post] = true
		case "gone":
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			n.gone[p.Post] = boardfile.ParseGone(data)
		case "quiet":
			n.waits[key] = p.Day
		case "writer":
			n.made[p.Mark] = append(n.made[p.Mark], p.Made)
		case "summary":
			n.sums[p.Title] = append(n.sums[p.Title], p.Made)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = walk(boardfile.AgreedDir, func(key, _ string) error {
		id := strings.TrimPrefix(key, boardfile.AgreedDir)
		if _, ok := boardfile.ParsePostName(id); ok {
			n.agreed[id] = true
		}
		return nil
	})
	return n, err
}

// forget deletes from the folder what the board does not keep, by the rules
// the site's program tidies its storage by (tidy.go, beside the program):
// whoever changes a rule there changes it here. The program deletes in
// storage only, and an object that is written once is never fetched twice.
//
//   - A wait that has ended.
//   - The note of a post that nobody but its writer and the owner ever saw,
//     once it ran out. Never while the folder has an object of that post,
//     and for a post that ran out unread only once what its writer agreed
//     to is gone.
//   - A summary that a later one replaced, or that was written from a post
//     that is gone, or is nowhere.
//   - The fingerprint of a password, once neither a post nor an agreement
//     names its mark and the latest is older than boardfile.KeepUnnamed.
//
// The folder can be ahead of storage: the program tidies every few hours,
// and only when somebody looks at the board. What it has not deleted yet
// comes down again with the next fetch, and is deleted here again.
func (d *desk) forget() error {
	n, err := d.names()
	if err != nil {
		return err
	}
	now := d.now()
	today := boardfile.Day(now)
	for key, day := range n.waits {
		if day < today {
			if err := d.drop(key); err != nil {
				return err
			}
		}
	}
	for title, made := range n.sums {
		sort.Strings(made)
		last := made[len(made)-1]
		for _, at := range made {
			key := boardfile.SummaryPlace(title, at)
			if at == last {
				data, err := os.ReadFile(d.path(key))
				if err != nil {
					return err
				}
				s, _ := boardfile.ParseSummary(title, at, data)
				if s == nil || !slices.ContainsFunc(s.Posts, func(id string) bool { _, gone := n.gone[id]; return gone || !n.shown[id] }) {
					continue
				}
			}
			if err := d.drop(key); err != nil {
				return err
			}
		}
	}
	named := map[string]bool{} // marks that a post or an agreement names
	name := func(id string) {
		if p, ok := boardfile.ParsePostName(id); ok {
			named[p.Mark] = true
		}
	}
	for id := range n.shown {
		name(id)
	}
	for id := range n.waiting {
		name(id)
	}
	for id := range n.agreed {
		name(id)
	}
	for id, note := range n.gone {
		if note.Title == "" && !n.shown[id] && !n.waiting[id] {
			since := note.Day
			if p, _ := boardfile.ParsePostName(id); since.IsZero() {
				since = p.Day
			}
			if boardfile.RanOut(since, now) && (note.Reason != boardfile.GoneRunOut || !n.agreed[id]) {
				if err := d.drop(boardfile.GoneDir + id); err != nil {
					return err
				}
				continue
			}
		}
		name(id)
	}
	for mark, made := range n.made {
		if named[mark] {
			continue
		}
		sort.Strings(made)
		if last, ok := boardfile.ParseWriterName(made[len(made)-1]); !ok || now.Sub(last) < boardfile.KeepUnnamed {
			continue
		}
		// The oldest first, and no further when one cannot be deleted: a
		// block is the latest note, and never goes before the fingerprint
		// it blocks.
		for _, at := range made {
			if err := d.drop(boardfile.WriterDir + mark + "/" + at); err != nil {
				return err
			}
		}
	}
	return nil
}

// drop deletes one object from the folder. One that is not there is deleted.
// A folder that carries a writer's mark or a conversation's title goes with
// its last object: neither the mark of somebody the board has forgotten nor
// a title made of the first words of a post that nobody read is kept as a
// folder's name.
func (d *desk) drop(key string) error {
	if err := os.Remove(d.path(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.HasPrefix(key, boardfile.WriterDir) || strings.HasPrefix(key, boardfile.QuietDir) ||
		strings.HasPrefix(key, boardfile.ShownDir) || strings.HasPrefix(key, boardfile.SummaryDir) {
		dir := filepath.Dir(d.path(key))
		// The Finder leaves a file of its own in a folder that was opened.
		if left, err := os.ReadDir(dir); err == nil && len(left) == 1 && left[0].Name() == finders {
			_ = os.Remove(filepath.Join(dir, finders))
		}
		_ = os.Remove(dir) // fails while anything is in it
	}
	return nil
}

// finders is the file the Finder keeps in a folder somebody looked into.
const finders = ".DS_Store"

// load reads the folder.
func (d *desk) load() (*copyOf, error) {
	c := &copyOf{shown: map[string]string{}, gone: map[string]bool{}, titles: map[string]string{}, sums: map[string]string{}, known: map[string]bool{}, marks: map[string]bool{}}
	var waiting []*waits
	root := d.path(boardfile.BoardDir)
	err := filepath.WalkDir(root, func(name string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(d.work, name)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		p := boardfile.ParsePlace(key)
		switch p.Kind {
		case "shown":
			c.shown[p.Post], c.marks[p.Name.Mark] = p.Title, true
		case "gone":
			c.gone[p.Post], c.marks[p.Name.Mark] = true, true
		case "waiting":
			waiting = append(waiting, &waits{key: key, id: p.Post, name: p.Name, pile: p.Pile})
			c.marks[p.Name.Mark] = true
		case "writer", "quiet":
			c.marks[p.Mark] = true
		case "summary":
			c.sums[p.Title] = max(c.sums[p.Title], p.Made)
		case "closed-to-new":
			c.closed = true
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for id, title := range c.shown {
		if c.gone[id] {
			delete(c.shown, id)
			c.stale = append(c.stale, boardfile.ShownDir+title+"/"+id)
			continue
		}
		name, _ := boardfile.ParsePostName(id)
		c.known[name.Mark] = true
		if day := boardfile.Day(name.Day); day > c.titles[title] {
			c.titles[title] = day
		}
	}
	for _, w := range waiting {
		if _, shown := c.shown[w.id]; shown || c.gone[w.id] {
			// Shown beats waiting, and gone beats both: the helper stopped
			// between its two writes, or the writer took the post back.
			c.left = append(c.left, w.key)
			continue
		}
		data, err := os.ReadFile(d.path(w.key))
		if err != nil {
			return nil, err
		}
		if w.post, err = boardfile.ParseWaiting(w.name, data); err == nil {
			if agreed, err := os.ReadFile(d.path(boardfile.AgreedDir + w.id)); err == nil {
				a, ok := boardfile.ParseAgreed(agreed)
				w.agreed = ok && a.Holds(w.name, w.post.Words)
			}
		} else {
			w.post = nil
		}
		c.waiting = append(c.waiting, w)
	}
	// People with a post on the board first, then the new ones, with texts
	// that are alike together: a flood of one text is one pile to look at.
	sort.SliceStable(c.waiting, func(i, j int) bool {
		a, b := c.waiting[i], c.waiting[j]
		if a.pile != b.pile {
			return a.pile == boardfile.Known
		}
		if x, y := alike(a), alike(b); x != y {
			return x < y
		}
		return a.id < b.id
	})
	return c, nil
}

// alike is what two posts have in common when they read alike: their first
// letters, without anything between them.
func alike(w *waits) string {
	if w.post == nil {
		return ""
	}
	var b strings.Builder
	for _, r := range strings.ToLower(w.post.Words) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			if b.Len() >= 80 {
				break
			}
		}
	}
	return b.String()
}

// A change is what the helper is about to do in storage: objects to put
// there first, and objects to delete after that.
type change struct {
	put    map[string][]byte
	from   map[string]string // an object to put, to the post that must still wait for it to be put
	remove []string
	lines  []string // what it means, for the owner to read before they say yes
	after  []string // what the owner is told once it is done, and not before
	again  string   // what the owner is told when an upload did not happen
}

func newChange() *change {
	return &change{put: map[string][]byte{}, from: map[string]string{}, again: "Nothing was deleted. Run this again to go on"}
}

// carryOut asks once, and then does what the change says: the uploads
// first, the deletes after them. So a post is under shown before it stops
// waiting, and under gone before its text goes. If the helper stops in
// between, nothing is lost, and the next run cleans up.
//
// It believes nothing it has not read back. farcast answers a "no" to its
// own question with "Aborted." and no failure, so a command that came back
// well may have done nothing. What was sent is fetched from storage again
// before anything is deleted, and what was deleted is looked for again
// before the helper says that it is done.
func (d *desk) carryOut(ch *change) error {
	if len(ch.put) == 0 && len(ch.remove) == 0 {
		d.say("Nothing to do.")
		return nil
	}
	if !d.agrees(ch.lines) {
		return nil
	}
	return d.act(ch)
}

// act does what the owner has said yes to.
func (d *desk) act(ch *change) error {
	// The owner may have read for a long while. A post that its writer took
	// back meanwhile, or that ran out, is left out: put on the board now, it
	// would lie there for nobody, under a title made of its own words.
	if len(ch.from) > 0 {
		if err := d.fetch(); err != nil {
			return err
		}
		c, err := d.load()
		if err != nil {
			return err
		}
		waits := map[string]bool{}
		for _, w := range c.waiting {
			waits[w.key] = true
		}
		went := map[string]bool{}
		for key, waiting := range ch.from {
			if !waits[waiting] {
				delete(ch.put, key)
				went[waiting] = true
			}
		}
		if len(went) > 0 {
			var keep []string
			for _, key := range ch.remove {
				if !went[key] {
					keep = append(keep, key)
				}
			}
			ch.remove = keep
			d.say("%s went while you read, taken back by its writer or run out. It is left out.", count(len(went), "post"))
		}
		if len(ch.put) == 0 && len(ch.remove) == 0 {
			d.say("Nothing is left to do.")
			return nil
		}
	}

	out := d.path(outDir)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(out) }()
	parts := map[string]bool{}
	for key, data := range ch.put {
		if err := writeFile(filepath.Join(out, filepath.FromSlash(key)), data); err != nil {
			return err
		}
		part, _, _ := strings.Cut(key, "/")
		parts[part] = true
	}
	// The agreements first, as the site's program does: no post is without one.
	for _, part := range []string{strings.TrimSuffix(boardfile.AgreedDir, "/"), strings.TrimSuffix(boardfile.BoardDir, "/")} {
		if parts[part] {
			if err := d.carry.send(filepath.Join(out, part), part); err != nil {
				return fmt.Errorf("%w\n%s", err, ch.again)
			}
		}
	}
	// Did it arrive? The copy on this machine comes from storage itself: what
	// is not there after a fetch was not uploaded.
	if len(ch.put) > 0 {
		var sent []string
		for key := range ch.put {
			sent = append(sent, key)
		}
		if still, err := d.inStorage(sent); err != nil {
			return fmt.Errorf("%w\n%s", err, ch.again)
		} else if missing := len(sent) - len(still); missing > 0 {
			return fmt.Errorf("%s did not reach storage. Was farcast's question answered with no? %s", count(missing, "object"), ch.again)
		}
	}
	// A post can still go between that look and the upload: its writer took
	// it back in that moment, or it ran out. Its note beats what was just
	// sent, so nobody is shown it. The owner is told: a "Done." alone would
	// say that it stands on the board.
	// A summary with something of such a post is not in the folder any more:
	// the fetch after the upload has forgotten it.
	late := 0
	for key := range ch.put {
		switch p := boardfile.ParsePlace(key); p.Kind {
		case "shown":
			if _, err := os.Lstat(d.path(boardfile.GoneDir + p.Post)); err == nil {
				late++
			}
		case "summary":
			if _, err := os.Lstat(d.path(key)); err != nil {
				return fmt.Errorf("%w. The site's program deletes what was sent the next time it tidies", errWent)
			}
		}
	}
	if late > 0 {
		d.say("%s went while this was carried out, taken back by its writer or run out. Nobody is shown it. The site's program deletes what was sent of it the next time it tidies.", count(late, "post"))
	}
	if len(ch.remove) > 0 {
		sort.Strings(ch.remove)
		if err := d.carry.remove(ch.remove); err != nil {
			return fmt.Errorf("%w\n%s", err, undone(ch.remove))
		}
		still, err := d.inStorage(ch.remove)
		if err != nil {
			return err
		}
		if len(still) > 0 {
			return fmt.Errorf("%s is still in storage. Was farcast's question answered with no? %s", count(len(still), "object"), undone(still))
		}
	}
	d.say("Done.")
	for _, line := range ch.after {
		d.say("%s", line)
	}
	return nil
}

// agrees shows the owner what is about to be done, and asks once.
func (d *desk) agrees(lines []string) bool {
	d.say("")
	for _, line := range lines {
		d.say("  %s", line)
	}
	if !d.yes("Carry this out?") {
		d.say("Nothing was changed.")
		return false
	}
	return true
}

// undone is what the owner reads when a delete did not happen: what to do
// about each kind of object that is left. Another run of the same command
// finishes the work only where it can still find what to go by.
func undone(left []string) string {
	var waits, texts, sums int
	for _, key := range left {
		switch {
		case strings.HasPrefix(key, boardfile.ShownDir):
			texts++
		case strings.HasPrefix(key, boardfile.SummaryDir):
			sums++
		default:
			waits++
		}
	}
	said := "What was uploaded stands."
	if waits > 0 {
		said += " Run this again to delete what is left."
	}
	if texts > 0 {
		// Its note went up before, and gone beats shown. Another run finds
		// no post on the board to take off.
		said += " Nobody is shown the post any more, because its note is in storage. Its text is still there, and the site's program deletes it the next time it tidies."
	}
	if sums > 0 {
		said += " Nobody is shown a summary that was written from it either, and the program deletes that then too."
	}
	return said
}

// inStorage says which of the objects are in storage now. It deletes this
// machine's copies of them and fetches: what comes back is there. It looks
// before the fetch deletes what is gone from the folder again, or the text
// of a post that was just taken off the board would never be seen here,
// whether storage still has it or not.
func (d *desk) inStorage(keys []string) ([]string, error) {
	for _, key := range keys {
		if err := d.drop(key); err != nil {
			return nil, err
		}
	}
	var there []string
	err := d.fetchAnd(func() {
		for _, key := range keys {
			if _, err := os.Lstat(d.path(key)); err == nil {
				there = append(there, key)
			}
		}
	})
	return there, err
}

// lookFor says which of the objects are in storage now, as inStorage does,
// and fetches only the places they lie in. inStorage fetches everything, and
// with it every post that waits, anew: too much to do once for every hundred
// posts of a pile.
func (d *desk) lookFor(keys []string) ([]string, error) {
	var places []string
	seen := map[string]bool{}
	for _, key := range keys {
		if err := d.drop(key); err != nil {
			return nil, err
		}
		if place := path.Dir(key); !seen[place] {
			seen[place] = true
			places = append(places, place)
		}
	}
	for _, place := range places {
		if err := d.carry.fetch(place, d.path(place)); err != nil {
			return nil, err
		}
	}
	var there []string
	for _, key := range keys {
		if _, err := os.Lstat(d.path(key)); err == nil {
			there = append(there, key)
		}
	}
	return there, nil
}

// ---- reading what waits ----

// read fetches what waits, asks about each post, and carries the answers out.
func (d *desk) read() error {
	if err := d.fetch(); err != nil {
		return err
	}
	c, err := d.load()
	if err != nil {
		return err
	}
	ch := newChange()
	if len(c.left) > 0 {
		ch.remove = append(ch.remove, c.left...)
		ch.lines = append(ch.lines, fmt.Sprintf("Delete %s that waited and is shown or gone already.", count(len(c.left), "post")))
	}
	if len(c.waiting) == 0 {
		d.say("Nothing waits to be read.")
		return d.carryOut(ch)
	}
	if c.closed {
		d.say("The form is closed to new people.")
	}
	today := boardfile.Day(d.now())
	var shown, refused, later, told int
	for i, w := range c.waiting {
		d.show(i+1, len(c.waiting), w, c)
		choices := "[s]how, [r]efuse, [l]ater, [q]uit"
		if w.post == nil || !w.agreed {
			choices = "[r]efuse, [l]ater, [q]uit"
		}
		answer := d.choose(choices, 'l')
		if answer == 'q' {
			later += len(c.waiting) - i
			break
		}
		switch answer {
		case 's':
			title := w.post.Title
			if title == "" || c.titles[title] == "" {
				if title = d.title(w, c); title == "" {
					later++
					continue
				}
			}
			post := *w.post
			post.Title = title
			ch.put[boardfile.ShownDir+title+"/"+w.id] = post.Format()
			ch.from[boardfile.ShownDir+title+"/"+w.id] = w.key
			ch.remove = append(ch.remove, w.key)
			c.titles[title] = today
			shown++
		case 'r':
			// Deleted at once. The agreement stays, because the owner read
			// the post: only its text goes.
			ch.put[boardfile.GoneDir+w.id] = boardfile.GoneNote{Day: d.now(), Reason: boardfile.GoneRefused}.Format()
			ch.from[boardfile.GoneDir+w.id] = w.key
			ch.remove = append(ch.remove, w.key)
			refused++
		default:
			later++
			continue
		}
		if until := d.wait(); until != "" {
			ch.put[boardfile.QuietDir+w.name.Mark+"/"+until] = []byte("day: " + until + "\n")
			told++
		}
	}
	ch.lines = append(ch.lines, fmt.Sprintf("Show %s, refuse %s, leave %s for later.", count(shown, "post"), count(refused, "post"), count(later, "post")))
	if told > 0 {
		ch.lines = append(ch.lines, fmt.Sprintf("Tell %s to wait.", count(told, "writer")))
	}
	return d.carryOut(ch)
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// show writes one post that waits as its owner reads it: who, when, where
// it goes, and the words. Nothing in it can steer the terminal: a post's
// words and name are plain text by the time they get here.
func (d *desk) show(i, of int, w *waits, c *copyOf) {
	d.say("\n%s", strings.Repeat("-", 64))
	from := "from somebody new"
	if w.pile == boardfile.Known {
		from = "from somebody with a post on the board"
	}
	d.say("Post %d of %d, %s", i, of, from)
	if w.post == nil {
		d.say("%s, sent on %s", w.name.Mark, w.name.Day.Format("2 January 2006"))
		d.say("\n  This object cannot be read as a post. It can only be refused.")
		return
	}
	where := "begins a conversation"
	switch {
	case w.post.Title != "" && c.titles[w.post.Title] != "":
		where = "adds to \"" + boardfile.Heading(w.post.Title) + "\""
	case w.post.Title != "":
		where = "was sent to a conversation that is not there any more"
	}
	d.say("%s · %s · %s · %s\n", w.post.Name, w.post.Mark, w.name.Day.Format("2 January 2006"), where)
	for _, line := range strings.Split(w.post.Words, "\n") {
		d.say("  %s", line)
	}
	d.say("")
	if !w.agreed {
		d.say("  No agreement to this very text is in storage, so it cannot be shown.")
	}
}

// title asks which conversation a post goes into: one that is there, or a
// new one. It offers a title made from the post's first words.
func (d *desk) title(w *waits, c *copyOf) string {
	var have []string
	for title := range c.titles {
		have = append(have, title)
	}
	sort.Slice(have, func(i, j int) bool {
		if c.titles[have[i]] != c.titles[have[j]] {
			return c.titles[have[i]] > c.titles[have[j]]
		}
		return have[i] < have[j]
	})
	if len(have) > 20 {
		have = have[:20]
	}
	offer := slug(w.post.Words)
	for {
		d.say("Which conversation?")
		for i, title := range have {
			d.say("  %2d  %s", i+1, title)
		}
		d.say("Enter takes the new title %q. Or type a number, or another short title in small letters, digits and dashes.", offer)
		line, ok := d.line()
		if !ok {
			return ""
		}
		var n int
		switch _, err := fmt.Sscanf(line, "%d", &n); {
		case line == "":
			line = offer
		case err == nil && strings.Trim(line, "0123456789") == "":
			if n < 1 || n > len(have) {
				d.say("There is no conversation with that number.")
				continue
			}
			return have[n-1]
		}
		if boardfile.ValidTitle(line) {
			return line
		}
		d.say("%q cannot be a title.", line)
	}
}

// slug makes a title out of a post's first words: up to five of them, in
// small letters, with dashes between.
func slug(words string) string {
	var parts []string
	for _, word := range strings.Fields(strings.ToLower(words)) {
		word = strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, word)
		if word != "" {
			parts = append(parts, word)
		}
		if len(parts) == 5 {
			break
		}
	}
	s := strings.Join(parts, "-")
	if len(s) > boardfile.MaxTitle {
		s = strings.TrimRight(s[:boardfile.MaxTitle], "-")
	}
	if !boardfile.ValidTitle(s) {
		return "a-conversation"
	}
	return s
}

// wait asks whether the writer must wait, and returns the day before which
// they may not write, or "".
func (d *desk) wait() string {
	now := d.now().UTC()
	switch d.choose("Must this writer wait? [n]o, a [w]eek, a [m]onth, for [g]ood", 'n') {
	case 'w':
		return boardfile.Day(now.AddDate(0, 0, 7))
	case 'm':
		return boardfile.Day(now.AddDate(0, 1, 0))
	case 'g':
		return forGood
	}
	return ""
}

// forGood is a day that never comes.
const forGood = "9999-12-31"

// ---- the rest of what the owner does ----

// remove takes a post off the board that is shown there.
func (d *desk) remove(id string) error {
	if err := d.fetch(); err != nil {
		return err
	}
	c, err := d.load()
	if err != nil {
		return err
	}
	title, ok := c.shown[id]
	if !ok {
		return fmt.Errorf("no post %q stands on the board", id)
	}
	key := boardfile.ShownDir + title + "/" + id
	name, _ := boardfile.ParsePostName(id)
	if data, err := os.ReadFile(d.path(key)); err == nil {
		if p, err := boardfile.ParsePost(title, name, data); err == nil {
			d.say("%s · %s · %s · in \"%s\"\n", p.Name, p.Mark, name.Day.Format("2 January 2006"), boardfile.Heading(title))
			for _, line := range strings.Split(p.Words, "\n") {
				d.say("  %s", line)
			}
		}
	}
	ch := newChange()
	ch.put[boardfile.GoneDir+id] = boardfile.GoneNote{Day: d.now(), Reason: boardfile.GoneRemoved, Title: title}.Format()
	ch.remove = []string{key}
	ch.lines = []string{"Remove this post. Its text is deleted, and one line stays where it stood. What its writer agreed to stays."}
	if pages, keys := d.summariesFrom(id, c); pages > 0 {
		ch.remove = append(ch.remove, keys...)
		ch.lines = append(ch.lines, fmt.Sprintf("Delete %s written from it.", summaries(pages)))
	}
	return d.carryOut(ch)
}

// closeToNew closes the form to new people, or opens it again. The site
// follows within five minutes.
func (d *desk) closeToNew(closed bool) error {
	ch := newChange()
	if closed {
		ch.put[boardfile.ClosedToNew] = []byte("day: " + boardfile.Day(d.now()) + "\n")
		ch.lines = []string{"Close the form to new people. Whoever has a post on the board goes on writing."}
	} else {
		ch.remove = []string{boardfile.ClosedToNew}
		ch.lines = []string{"Open the form to new people again."}
	}
	return d.carryOut(ch)
}

// pileAtOnce is how many posts of the pile one farcast command throws away:
// each with what its writer agreed to, so two objects for a post.
const pileAtOnce = removeAtOnce / 2

// newOnes are the posts in the pile of new people.
func newOnes(c *copyOf) []*waits {
	var pile []*waits
	for _, w := range c.waiting {
		if w.pile == boardfile.New {
			pile = append(pile, w)
		}
	}
	return pile
}

// clearNew throws the pile of new people's posts away, unread. Nobody read
// them, so what their writers agreed to goes with them.
//
// It deletes the posts it counted and no others, each with its agreement in
// the same farcast command, the agreement before its post. farcast deletes
// in the order it is given, stops at the first delete that fails, and
// deletes nothing when its question is answered with no. So no agreement is
// left in storage without its post. Nothing would find it there again, and
// it names its writer's mark, which keeps the fingerprint of their password
// too. A post that is left without its agreement cannot be shown: it waits
// in the pile, and the next run throws it away. A post that came into the
// pile after it was counted stays, with its agreement, and the owner is
// told.
//
// A pile of more than pileAtOnce posts takes a command for each part, and
// farcast asks for each. After a part the helper looks whether its posts are
// gone before it starts the next: a "no" ends the whole. The site's program
// lets no more than that into the pile today (waitingNew, in its index.go),
// so a larger pile needs a higher limit there.
//
// A writer whose post went can write again the same day, and that post has
// the same name. It is another post, which came in after the count: the
// helper tells the two apart by what the post says.
func (d *desk) clearNew() error {
	if err := d.fetch(); err != nil {
		return err
	}
	c, err := d.load()
	if err != nil {
		return err
	}
	pile := newOnes(c)
	if len(pile) == 0 {
		d.say("No post of somebody new waits.")
		return nil
	}
	was := map[string][]byte{} // what each post of the pile says, as it was counted
	for _, w := range pile {
		if was[w.key], err = os.ReadFile(d.path(w.key)); err != nil {
			return err
		}
	}
	// stays reports whether the post that was counted under this name is
	// the one this machine has now. One that cannot be read counts as that
	// post: the helper says that a post went only where it saw so.
	stays := func(key string) bool {
		now, err := os.ReadFile(d.path(key))
		return err != nil || bytes.Equal(now, was[key])
	}
	// unread is a look at storage that failed after something was deleted.
	unread := func(err error) error {
		return fmt.Errorf("%w\nThe helper could not read back how much of the pile went. Run this again: it throws away what is left", err)
	}
	if !d.agrees([]string{fmt.Sprintf("Throw away %s from new people, unread, and what their writers agreed to.", count(len(pile), "post"))}) {
		return nil
	}
	for at := 0; at < len(pile); at += pileAtOnce {
		part := pile[at:min(at+pileAtOnce, len(pile))]
		var keys, posts []string
		for _, w := range part {
			keys = append(keys, boardfile.AgreedDir+w.id, w.key)
			posts = append(posts, w.key)
		}
		if err := d.carry.remove(keys); err != nil {
			return fmt.Errorf("%w\nWhat is left of the pile still waits. Run this again to throw it away", err)
		}
		if at+pileAtOnce >= len(pile) {
			break
		}
		still, err := d.lookFor(posts)
		if err != nil {
			return unread(err)
		}
		if slices.ContainsFunc(still, stays) {
			break
		}
	}
	// What is true now, of everything that was counted: the parts that were
	// not asked about too.
	var all []string
	for _, w := range pile {
		all = append(all, boardfile.AgreedDir+w.id, w.key)
	}
	still, err := d.inStorage(all)
	if err != nil {
		return unread(err)
	}
	there := map[string]bool{}
	for _, key := range still {
		there[key] = true
	}
	stayed := 0
	var alone, lone []string // agreements in storage without their posts, and where those posts would lie
	for _, w := range pile {
		agreed := boardfile.AgreedDir + w.id
		switch {
		case there[w.key] && stays(w.key):
			stayed++
		case there[w.key]:
			// Another post under this name. It is whole, and is counted
			// below with what came in.
		case there[agreed]:
			// Its post is gone and it is not. With a note the board itself
			// knows why: the writer took the post back in this moment, and
			// the board keeps what such a writer agreed to, or the post ran
			// out, and the site's program deletes the agreement. Without a
			// note nothing knows.
			if _, err := os.Lstat(d.path(boardfile.GoneDir + w.id)); err != nil {
				alone, lone = append(alone, agreed), append(lone, w.key)
			}
		}
	}
	if len(alone) > 0 {
		// The site's program writes what a writer agreed to before the post.
		// Somebody who writes again in this very moment has the one in
		// storage and not yet the other, and the helper fetched the posts
		// before the agreements. So it looks for the posts once more.
		came, err := d.lookFor(lone)
		if err != nil {
			return unread(err)
		}
		alone = slices.DeleteFunc(alone, func(agreed string) bool {
			return slices.Contains(came, boardfile.WaitingDir+boardfile.New+"/"+strings.TrimPrefix(agreed, boardfile.AgreedDir))
		})
	}
	var said []string
	if stayed > 0 {
		if went := len(pile) - stayed; went > 0 {
			said = append(said, fmt.Sprintf("%s of the pile went.", count(went, "post")))
		}
		said = append(said, fmt.Sprintf("%s of the pile stayed in storage. Was farcast's question answered with no? Run this again to throw away what is left.", count(stayed, "post")))
	}
	if len(alone) > 0 {
		said = append(said, "What a writer of the pile agreed to is in storage without its post, and running this again does not find it. Delete it with farcast storage rm, below the application's own part of storage:\n  "+strings.Join(alone, "\n  "))
	}
	if len(said) > 0 {
		return errors.New(strings.Join(said, " "))
	}
	d.say("Done.")
	if c, err = d.load(); err != nil {
		return err
	}
	if late := len(newOnes(c)); late > 0 {
		d.say("Since the pile was counted, %s came into it. Nothing of that was thrown away.", count(late, "post"))
	}
	return nil
}

// write puts in a post that did not come through the form: one of the
// owner's own, or one that somebody sent by mail and asked to have shown
// under a name. Either stands on the board at once, because its owner has
// read it.
func (d *desk) write(title, file, byMail string) error {
	if !boardfile.ValidTitle(title) {
		return fmt.Errorf("%q cannot be a conversation's title: small letters, digits and dashes", title)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	words := boardfile.Words(string(data))
	if n := len([]rune(words)); n == 0 || n > boardfile.FormWords {
		return fmt.Errorf("the post has %d characters: it needs some, and %d fit", n, boardfile.FormWords)
	}
	if err := d.fetch(); err != nil {
		return err
	}
	c, err := d.load()
	if err != nil {
		return err
	}
	now, today := d.now(), boardfile.Day(d.now())
	ch := newChange()
	post := boardfile.Post{Name: d.owner, Mark: ownerMark, At: now, Title: title, Words: words}
	var id string
	if byMail == "" {
		// The owner may write more than one a day, so their posts carry a number.
		for n := 1; ; n++ {
			id = fmt.Sprintf("%s-%s-%d", today, ownerMark, n)
			if _, taken := c.shown[id]; !taken && !c.gone[id] {
				break
			}
		}
		ch.lines = []string{fmt.Sprintf("Put this post on the board as %s, in \"%s\".", d.owner, boardfile.Heading(title))}
	} else {
		name := boardfile.OneLine(byMail)
		if n := len([]rune(name)); n == 0 || n > boardfile.FormName {
			return fmt.Errorf("a name has up to %d characters", boardfile.FormName)
		}
		mark := ""
		for mark == "" || c.marks[mark] {
			if mark, err = boardfile.NewMark(d.random); err != nil {
				return err
			}
		}
		password, err := boardfile.NewPassword(d.random)
		if err != nil {
			return err
		}
		canon, _ := boardfile.CanonPassword(password)
		id = today + "-" + mark
		post.Name, post.Mark = name, mark
		pn, _ := boardfile.ParsePostName(id)
		// The mail is the proof of the writer's yes. The board keeps the
		// same record as for a post that came through the form.
		ch.put[boardfile.AgreedDir+id] = boardfile.Agreement{Day: pn.Day, Mark: mark, Sentences: boardfile.SentencesNow, Text: boardfile.Fingerprint(words)}.Format()
		ch.put[boardfile.WriterDir+mark+"/"+boardfile.WriterName(now)] = boardfile.WriterNote{Password: boardfile.PasswordFingerprint(mark, canon)}.Format()
		ch.lines = []string{
			fmt.Sprintf("Put this post on the board as %s, in \"%s\".", name, boardfile.Heading(title)),
			"Only if its writer agreed, in their mail, to the three sentences of the form.",
			"A username and a password are made for the writer, and shown when this is done.",
		}
		// Only once storage has the fingerprint: a password that was shown
		// and opens nothing would be given to somebody.
		ch.after = []string{
			"",
			"Give the writer these two, to come back by. They are shown here once, and kept nowhere:",
			"  " + boardfile.Username(name, mark),
			"  " + password,
		}
	}
	pn, _ := boardfile.ParsePostName(id)
	post.Day = pn.Day
	ch.put[boardfile.ShownDir+title+"/"+id] = post.Format()
	return d.carryOut(ch)
}

// ---- asking ----

func (d *desk) line() (string, bool) {
	line, err := d.in.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

// choose asks for one of the letters in square brackets. Enter takes the
// one that changes least, and so does the end of what can be read.
func (d *desk) choose(choices string, enter rune) rune {
	for {
		_, _ = fmt.Fprintf(d.out, "%s > ", choices)
		line, ok := d.line()
		if !ok {
			if strings.Contains(choices, "[q]") {
				return 'q'
			}
			return enter
		}
		if line == "" {
			return enter
		}
		r := unicode.ToLower([]rune(line)[0])
		if strings.Contains(choices, "["+string(r)+"]") {
			return r
		}
	}
}

func (d *desk) yes(question string) bool {
	return d.choose(question+" [y]es, [n]o", 'n') == 'y'
}

func realNow() time.Time { return time.Now() }
