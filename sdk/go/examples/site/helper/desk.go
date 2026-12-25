package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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
	asked  bool // this run has asked storage anew for what the writers of posts that were never shown agreed to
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
	// it was about to send, a post's text among it.
	for _, changing := range []string{outDir, boardfile.WaitingDir, boardfile.ClosedToNew} {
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
		agreed: map[string]bool{}, waits: map[string]string{}, made: map[string][]string{}}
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
	if strings.HasPrefix(key, boardfile.WriterDir) || strings.HasPrefix(key, boardfile.QuietDir) || strings.HasPrefix(key, boardfile.ShownDir) {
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
	c := &copyOf{shown: map[string]string{}, gone: map[string]bool{}, titles: map[string]string{}, known: map[string]bool{}, marks: map[string]bool{}}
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
	wipe   string   // a place to delete everything below, before the rest
	wiped  []string // the objects that lay there when the owner said yes
	lines  []string // what it means, for the owner to read before they say yes
	after  []string // what the owner is told once it is done, and not before
}

func newChange() *change { return &change{put: map[string][]byte{}, from: map[string]string{}} }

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
	if len(ch.put) == 0 && len(ch.remove) == 0 && ch.wipe == "" {
		d.say("Nothing to do.")
		return nil
	}
	d.say("")
	for _, line := range ch.lines {
		d.say("  %s", line)
	}
	if !d.yes("Carry this out?") {
		d.say("Nothing was changed.")
		return nil
	}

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
				return fmt.Errorf("%w\nNothing was deleted. Run this again to go on", err)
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
			return fmt.Errorf("%w\nNothing was deleted. Run this again to go on", err)
		} else if missing := len(sent) - len(still); missing > 0 {
			return fmt.Errorf("%s did not reach storage. Was farcast's question answered with no? Nothing was deleted. Run this again to go on", count(missing, "object"))
		}
	}
	// A post can still go between that look and the upload: its writer took
	// it back in that moment, or it ran out. Its note beats what was just
	// sent, so nobody is shown it. The owner is told: a "Done." alone would
	// say that it stands on the board.
	late := 0
	for key := range ch.put {
		if p := boardfile.ParsePlace(key); p.Kind == "shown" {
			if _, err := os.Lstat(d.path(boardfile.GoneDir + p.Post)); err == nil {
				late++
			}
		}
	}
	if late > 0 {
		d.say("%s went while this was carried out, taken back by its writer or run out. Nobody is shown it. The site's program deletes what was sent of it the next time it tidies.", count(late, "post"))
	}
	if ch.wipe != "" {
		if err := d.carry.removeAll(strings.TrimSuffix(ch.wipe, "/")); err != nil {
			return err
		}
		// What came into the pile since the owner counted it may lie there
		// again. What they counted must be gone, or nothing else is deleted:
		// an agreement never goes while its post is there.
		still, err := d.inStorage(ch.wiped)
		if err != nil {
			return err
		}
		if len(still) > 0 {
			return fmt.Errorf("%s of the pile is still in storage. Was farcast's question answered with no? Nothing else was deleted. Run this again", count(len(still), "post"))
		}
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

// undone is what the owner reads when a delete did not happen: what to do
// about each kind of object that is left. Another run of the same command
// finishes the work only where it can still find what to go by.
func undone(left []string) string {
	var waits, texts int
	var agreed []string
	for _, key := range left {
		switch {
		case strings.HasPrefix(key, boardfile.AgreedDir):
			agreed = append(agreed, key)
		case strings.HasPrefix(key, boardfile.ShownDir):
			texts++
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
	if len(agreed) > 0 {
		// Thrown away with a pile. Another run finds no post to go by.
		said += " What the writers of the pile agreed to is not deleted, and running this again does not find it, because their posts are gone. Delete it with farcast storage rm, below the application's own part of storage:\n  " + strings.Join(agreed, "\n  ")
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

// clearNew throws the whole pile of new people's posts away, unread. Then
// nobody read them, so what their writers agreed to goes with them.
func (d *desk) clearNew() error {
	if err := d.fetch(); err != nil {
		return err
	}
	c, err := d.load()
	if err != nil {
		return err
	}
	ch := newChange()
	n := 0
	for _, w := range c.waiting {
		if w.pile == boardfile.New {
			ch.wiped = append(ch.wiped, w.key)
			ch.remove = append(ch.remove, boardfile.AgreedDir+w.id)
			n++
		}
	}
	if n == 0 {
		d.say("No post of somebody new waits.")
		return nil
	}
	ch.wipe = boardfile.WaitingDir + boardfile.New + "/"
	ch.lines = []string{fmt.Sprintf("Throw away %s from new people, unread, and what their writers agreed to.", count(n, "post"))}
	return d.carryOut(ch)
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
