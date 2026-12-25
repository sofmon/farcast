package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A bench is a helper under test: a folder that stands in for storage, the
// helper's own folder, the answers its owner will give, and what it said.
type bench struct {
	t       *testing.T
	storage string
	desk    *desk
	said    *bytes.Buffer
	carried *recorder
}

// A recorder carries to the folder and writes down what it was asked.
type recorder struct {
	inFolder
	did      []string
	fail     map[string]error // an action that fails, by its first word
	saysNo   map[string]bool  // an action the operator answers with no: farcast prints "Aborted." and reports no failure
	noAt     map[string]int   // the same, for the nth action of that word alone, counted from 1
	asked    map[string]int   // how many actions of each word there were
	fetches  int
	onFetch  func(n int)               // called before the nth fetch of the board
	places   map[string]int            // how often each place was fetched
	onPlace  func(place string, n int) // called before the nth fetch of a place
	onSend   func()                    // called before the board's part of an upload
	onRemove func()                    // called before a delete, whatever the operator answers
}

func (r *recorder) note(what string) (bool, error) {
	r.did = append(r.did, what)
	word := strings.Fields(what)[0]
	if r.asked == nil {
		r.asked = map[string]int{}
	}
	r.asked[word]++
	return !r.saysNo[word] && r.noAt[word] != r.asked[word], r.fail[word]
}

func (r *recorder) fetch(place, dir string) error {
	if place == "board" {
		r.fetches++
		if r.onFetch != nil {
			r.onFetch(r.fetches)
		}
	}
	if r.places == nil {
		r.places = map[string]int{}
	}
	r.places[place]++
	if r.onPlace != nil {
		r.onPlace(place, r.places[place])
	}
	if _, err := r.note("fetch " + place); err != nil {
		return err
	}
	return r.inFolder.fetch(place, dir)
}

func (r *recorder) send(dir, place string) error {
	if place == "board" && r.onSend != nil {
		r.onSend()
	}
	if does, err := r.note("send " + place); err != nil || !does {
		return err
	}
	return r.inFolder.send(dir, place)
}

func (r *recorder) remove(keys []string) error {
	if r.onRemove != nil {
		r.onRemove()
	}
	if does, err := r.note("remove " + strings.Join(keys, " ")); err != nil || !does {
		return err
	}
	return r.inFolder.remove(keys)
}

// acts is what the recorder was asked to change, without the fetches.
func (r *recorder) acts() []string {
	out := []string{}
	for _, what := range r.did {
		if !strings.HasPrefix(what, "fetch ") {
			out = append(out, what)
		}
	}
	return out
}

// readBack reports whether storage was fetched from between the two actions:
// the helper deletes nothing before it has read back what it sent.
func (r *recorder) readBack(first, then string) bool {
	seen, fetched := false, false
	for _, what := range r.did {
		switch {
		case strings.HasPrefix(what, first):
			seen = true
		case seen && what == "fetch board":
			fetched = true
		case strings.HasPrefix(what, then):
			return seen && fetched
		}
	}
	return false
}

// now is when every test happens.
var now = time.Date(2027, 2, 3, 9, 30, 0, 0, time.UTC)

// zeros is a source of randomness that is none, so a test knows the mark and
// the password that are drawn.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, storage: t.TempDir(), said: &bytes.Buffer{}}
	b.carried = &recorder{inFolder: inFolder{dir: b.storage}, fail: map[string]error{}, saysNo: map[string]bool{}}
	b.desk = &desk{work: filepath.Join(t.TempDir(), "desk"), carry: b.carried, out: b.said,
		now: func() time.Time { return now }, random: zeros{}, owner: "FarCast"}
	return b
}

// answers sets what the owner types, a line for each question.
func (b *bench) answers(lines ...string) {
	b.desk.in = bufio.NewReader(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	b.said.Reset()
	b.carried.did, b.carried.fetches, b.carried.asked, b.carried.places = nil, 0, nil, nil
}

func (b *bench) put(key, text string) {
	b.t.Helper()
	if err := writeFile(filepath.Join(b.storage, filepath.FromSlash(key)), []byte(text)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) get(key string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(b.storage, filepath.FromSlash(key)))
	return string(data), err == nil
}

// keys lists what is in storage, or in the helper's own folder.
func keys(t *testing.T, dir string) []string {
	t.Helper()
	out := []string{}
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, name)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// wait puts a post where the site's program puts one, with its agreement.
func (b *bench) wait(pile, id, name, title, words string) {
	b.t.Helper()
	pn, ok := boardfile.ParsePostName(id)
	if !ok {
		b.t.Fatalf("%q is no post's name", id)
	}
	p := boardfile.Post{Name: name, Mark: pn.Mark, Day: pn.Day, At: pn.Day.Add(12 * time.Hour), Title: title, Words: words}
	b.put(boardfile.WaitingDir+pile+"/"+id, string(p.Format()))
	b.put(boardfile.AgreedDir+id, string(boardfile.Agreement{Day: pn.Day, Mark: pn.Mark, Sentences: boardfile.SentencesNow, Text: boardfile.Fingerprint(words)}.Format()))
}

func (b *bench) show(title, id, name, words string) {
	b.t.Helper()
	pn, _ := boardfile.ParsePostName(id)
	p := boardfile.Post{Name: name, Mark: pn.Mark, Day: pn.Day, At: pn.Day.Add(12 * time.Hour), Title: title, Words: words}
	b.put(boardfile.ShownDir+title+"/"+id, string(p.Format()))
}

func (b *bench) has(what string, want ...string) {
	b.t.Helper()
	for _, s := range want {
		if !strings.Contains(b.said.String(), s) {
			b.t.Errorf("%s: the helper did not say %q. It said:\n%s", what, s, b.said)
		}
	}
}

func (b *bench) hasNot(what string, no ...string) {
	b.t.Helper()
	for _, s := range no {
		if strings.Contains(b.said.String(), s) {
			b.t.Errorf("%s: the helper said %q", what, s)
		}
	}
}

func (b *bench) same(what string, got, want []string) {
	b.t.Helper()
	if !reflect.DeepEqual(got, want) {
		b.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// The owner reads what waits: show, refuse, later, and whether the writer
// must wait. What is shown is what was read.
func TestReadingWhatWaits(t *testing.T) {
	b := newBench(t)
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A post to refuse.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Could a FarCast sleep at night?\n\nIt would cost less.")
	b.wait(boardfile.Known, "2027-02-02-k7f2m9", "Ana K.", "photos-for-five", "And with six of us?")
	b.wait(boardfile.New, "2027-02-02-dddddd", "Dee", "", "Left for later.")

	// People with a post on the board come first. Ana's goes into the
	// conversation she wrote in, with no question. Bo is refused and told to
	// wait a week. Cy begins a conversation, under the title offered. Dee waits.
	b.answers("s", "n", "r", "w", "s", "", "", "l", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	said := b.said.String()
	if ana, bo := strings.Index(said, "And with six of us?"), strings.Index(said, "A post to refuse."); ana < 0 || bo < 0 || ana > bo {
		t.Error("the post of somebody with one on the board was not shown first")
	}
	b.has("the reading", "Post 1 of 4, from somebody with a post on the board", `Ana K. · k7f2m9 · 2 February 2027 · adds to "Photos for five"`,
		"from somebody new", "begins a conversation", `Enter takes the new title "could-a-farcast-sleep-at"`,
		"Show 2 posts, refuse 1 post, leave 1 post for later.", "Tell 1 writer to wait.", "Done.")

	// Shown: the text the owner read, under its title.
	got, _ := b.get(boardfile.ShownDir + "photos-for-five/2027-02-02-k7f2m9")
	if want := "name: Ana K.\nmark: k7f2m9\ntime: 2027-02-02T12:00:00Z\ntitle: photos-for-five\n\nAnd with six of us?\n"; got != want {
		t.Errorf("the post that was let through is\n%q, want\n%q", got, want)
	}
	got, _ = b.get(boardfile.ShownDir + "could-a-farcast-sleep-at/2027-02-02-cccccc")
	if want := "name: Cy\nmark: cccccc\ntime: 2027-02-02T12:00:00Z\ntitle: could-a-farcast-sleep-at\n\nCould a FarCast sleep at night?\n\nIt would cost less.\n"; got != want {
		t.Errorf("the post that began a conversation is\n%q, want\n%q", got, want)
	}
	// Refused: a note with no text, the text deleted, the agreement kept.
	if note, _ := b.get(boardfile.GoneDir + "2027-02-02-bbbbbb"); note != "day: 2027-02-03\nreason: refused\n" {
		t.Errorf("the note of the refused post is %q", note)
	}
	if wait, _ := b.get(boardfile.QuietDir + "bbbbbb/2027-02-10"); wait != "day: 2027-02-10\n" {
		t.Errorf("the writer's wait is %q", wait)
	}
	b.same("storage after the reading", keys(t, b.storage), []string{
		"agreed/2027-02-02-bbbbbb", "agreed/2027-02-02-cccccc", "agreed/2027-02-02-dddddd", "agreed/2027-02-02-k7f2m9",
		"board/gone/2027-02-02-bbbbbb", "board/quiet/bbbbbb/2027-02-10",
		"board/shown/could-a-farcast-sleep-at/2027-02-02-cccccc", "board/shown/photos-for-five/2027-01-12-k7f2m9", "board/shown/photos-for-five/2027-02-02-k7f2m9",
		"board/waiting/new/2027-02-02-dddddd",
	})
	// Shown first, deleted second: a post is on the board before it stops
	// waiting.
	b.same("what the helper asked to be carried", b.carried.acts(), []string{
		"send board",
		"remove board/waiting/known/2027-02-02-k7f2m9 board/waiting/new/2027-02-02-bbbbbb board/waiting/new/2027-02-02-cccccc",
	})
	if !b.carried.readBack("send", "remove") {
		t.Errorf("nothing was read back between the upload and the delete: %q", b.carried.did)
	}
	// The helper's own folder is the copy of the board, with no text of a
	// refused post and nothing left of the uploads.
	for _, key := range keys(t, b.desk.work) {
		data, _ := os.ReadFile(filepath.Join(b.desk.work, key))
		if strings.Contains(string(data), "A post to refuse.") || strings.HasPrefix(key, "out/") {
			t.Errorf("the helper's folder still holds %s", key)
		}
	}

	// Saying no at the end changes nothing.
	b.answers("r", "g", "n")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("a no at the end", "refuse 1 post", "Nothing was changed.")
	if _, ok := b.get(boardfile.WaitingDir + "new/2027-02-02-dddddd"); !ok {
		t.Error("a no at the end deleted the post")
	}
	b.same("what was carried after a no", b.carried.did, []string{"fetch board", "fetch agreed"})
	// For good is a day that never comes. Quitting leaves the rest.
	b.wait(boardfile.New, "2027-02-03-eeeeee", "Eve", "", "One more.")
	b.answers("r", "g", "q", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.get(boardfile.QuietDir + "dddddd/9999-12-31"); !ok {
		t.Error("the writer was not told to wait for good")
	}
	if _, ok := b.get(boardfile.WaitingDir + "new/2027-02-03-eeeeee"); !ok {
		t.Error("quitting did not leave the rest waiting")
	}
}

func TestChoosingAConversation(t *testing.T) {
	b := newBench(t)
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	b.show("a-cheaper-night", "2027-01-20-k7f2m9", "Ana", "Could it sleep?")
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "Into the second one, by its number.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Under a title of the owner's own.")
	b.wait(boardfile.New, "2027-02-02-dddddd", "Dee", "gone-by-now", "To a conversation that is not there.")
	b.wait(boardfile.New, "2027-02-02-eeeeee", "Eve", "", "!!! ??? ...")

	// The posts come with texts that are alike together, so in the order of
	// their first letters: Eve's, which has none, then Bo's, Dee's and Cy's.
	// The conversation written in last is offered first. A number out of
	// range, a title that cannot be one and the form's own address are
	// asked for again.
	b.answers(
		"s", "", "n", // Eve: Enter takes the title that is offered
		"s", "7", "3", "n", // Bo: by its number, after one that is none
		"s", "3", "n", // Dee: the conversation it named is gone, so it is asked; Bo's is first by now
		"s", "Not A Title", "write", "keys-on-a-second-mac", "n", // Cy: a title of the owner's own
		"y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("choosing", "   1  a-cheaper-night\n   2  photos-for-five", "   1  a-conversation\n   2  a-cheaper-night\n   3  photos-for-five", "There is no conversation with that number.", `"Not A Title" cannot be a title.`, `"write" cannot be a title.`,
		"was sent to a conversation that is not there any more", `Enter takes the new title "a-conversation"`)
	for _, key := range []string{
		"board/shown/photos-for-five/2027-02-02-bbbbbb", "board/shown/keys-on-a-second-mac/2027-02-02-cccccc",
		"board/shown/a-cheaper-night/2027-02-02-dddddd", "board/shown/a-conversation/2027-02-02-eeeeee",
	} {
		text, ok := b.get(key)
		title := strings.Split(key, "/")[2]
		if !ok || !strings.Contains(text, "\ntitle: "+title+"\n") {
			t.Errorf("%s is %q", key, text)
		}
	}
}

// The helper checks that the text it shows its owner is the one that was
// agreed to, and lets nothing else through.
func TestNothingIsShownWithoutItsAgreement(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "The text that was agreed to.")
	b.put(boardfile.WaitingDir+"new/2027-02-02-bbbbbb", "name: Bo\nmark: bbbbbb\ntime: 2027-02-02T12:00:00Z\ntitle: \n\nAnother text, put there since.\n")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "With no agreement at all.")
	if err := os.Remove(filepath.Join(b.storage, "agreed", "2027-02-02-cccccc")); err != nil {
		t.Fatal(err)
	}
	b.put(boardfile.WaitingDir+"new/2027-02-02-dddddd", "This is no post.")
	b.wait(boardfile.New, "2027-02-02-eeeeee", "Eve\x1b[2J", "", "Words that try to clear the screen.\x1b[2J\x07")

	// "s" is not offered for the first three, so it asks again.
	b.answers("s", "l", "s", "r", "n", "s", "r", "n", "l", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("the reading", "No agreement to this very text is in storage, so it cannot be shown.", "This object cannot be read as a post. It can only be refused.",
		"Show 0 posts, refuse 2 posts, leave 2 posts for later.")
	b.hasNot("the reading", "\x1b", "\x07")
	if got := keys(t, filepath.Join(b.storage, "board", "shown")); len(got) != 0 {
		t.Errorf("%v was let through", got)
	}
}

// The races of the design's section 5, from the helper's side.
func TestTheHelperCleansUpAndNeverBringsBackWhatIsGone(t *testing.T) {
	b := newBench(t)
	// The last run stopped between its two writes: shown, and still waiting.
	b.wait(boardfile.Known, "2027-02-01-k7f2m9", "Ana", "photos-for-five", "Shown, and it still waits.")
	b.show("photos-for-five", "2027-02-01-k7f2m9", "Ana", "Shown, and it still waits.")
	// The writer took a post back while it waited, and the text is still there.
	b.wait(boardfile.New, "2027-02-01-bbbbbb", "Bo", "", "Taken back.")
	b.put(boardfile.GoneDir+"2027-02-01-bbbbbb", "day: 2027-02-02\nreason: taken-back\n")
	b.answers("y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("cleaning up", "Nothing waits to be read.", "Delete 2 posts that waited and is shown or gone already.")
	b.hasNot("cleaning up", "Taken back.")
	if got := keys(t, filepath.Join(b.storage, "board", "waiting")); len(got) != 0 {
		t.Errorf("%v still waits", got)
	}

	// The upload fails: nothing is deleted, and the post still waits.
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Not lost.")
	b.carried.fail["send"] = errors.New("farcast said no")
	b.answers("s", "", "n", "y")
	if err := b.desk.read(); err == nil || !strings.Contains(err.Error(), "Nothing was deleted") {
		t.Errorf("an upload that failed: %v", err)
	}
	if _, ok := b.get(boardfile.WaitingDir + "new/2027-02-02-cccccc"); !ok {
		t.Error("the post was deleted though it was never shown")
	}
	// The delete fails: the post is shown, and the next run deletes what waits.
	delete(b.carried.fail, "send")
	b.carried.fail["remove"] = errors.New("farcast said no")
	b.answers("s", "", "n", "y")
	if err := b.desk.read(); err == nil {
		t.Error("a delete that failed was not reported")
	}
	if _, ok := b.get(boardfile.ShownDir + "not-lost/2027-02-02-cccccc"); !ok {
		t.Error("the post is not shown")
	}
	delete(b.carried.fail, "remove")
	b.answers("y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, filepath.Join(b.storage, "board", "waiting")); len(got) != 0 {
		t.Errorf("%v still waits", got)
	}

	// A post that is gone leaves the copy on this machine at the next fetch,
	// so an old copy cannot bring it back.
	local := filepath.Join(b.desk.work, "board", "shown", "not-lost", "2027-02-02-cccccc")
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("the copy on this machine does not hold the post: %v", err)
	}
	b.put(boardfile.GoneDir+"2027-02-02-cccccc", "day: 2027-02-03\nreason: taken-back\ntitle: not-lost\n")
	b.answers()
	if err := b.desk.fetch(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the copy on this machine still holds a post that was taken back")
	}
}

func TestRemovingAPost(t *testing.T) {
	b := newBench(t)
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "A post to remove.")
	b.put(boardfile.AgreedDir+"2027-01-12-k7f2m9", "day: 2027-01-12\nmark: k7f2m9\nsentences: 1\ntext: sha256:00\n")
	b.answers("n")
	if err := b.desk.remove("2027-01-12-k7f2m9"); err != nil {
		t.Fatal(err)
	}
	b.has("asking", "A post to remove.", "Remove this post.", "Nothing was changed.")
	b.answers("y")
	if err := b.desk.remove("2027-01-12-k7f2m9"); err != nil {
		t.Fatal(err)
	}
	// The note first, then the text. The agreement stays.
	b.same("what was carried", b.carried.acts(), []string{"send board", "remove board/shown/photos-for-five/2027-01-12-k7f2m9"})
	if !b.carried.readBack("send", "remove") {
		t.Errorf("nothing was read back between the note and the delete: %q", b.carried.did)
	}
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-01-12-k7f2m9", "board/gone/2027-01-12-k7f2m9"})
	if note, _ := b.get(boardfile.GoneDir + "2027-01-12-k7f2m9"); note != "day: 2027-02-03\nreason: removed\ntitle: photos-for-five\n" {
		t.Errorf("the note is %q", note)
	}
	for _, key := range keys(t, b.desk.work) {
		if data, _ := os.ReadFile(filepath.Join(b.desk.work, key)); strings.Contains(string(data), "A post to remove.") {
			t.Errorf("the copy on this machine still holds the text, in %s", key)
		}
	}
	b.answers("y")
	if err := b.desk.remove("2027-01-12-k7f2m9"); err == nil {
		t.Error("a post that is gone was removed again")
	}
}

// The switch that closes the form to new people, and the pile that is
// thrown away in one go: then nothing was read, so the agreements go too.
func TestTheSwitchAndThePile(t *testing.T) {
	b := newBench(t)
	b.answers("y")
	if err := b.desk.closeToNew(true); err != nil {
		t.Fatal(err)
	}
	if text, ok := b.get(boardfile.ClosedToNew); !ok || text != "day: 2027-02-03\n" {
		t.Errorf("the switch is %q, %v", text, ok)
	}
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "A flood.")
	b.wait(boardfile.Known, "2027-02-02-k7f2m9", "Ana", "", "Not part of it.")
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	b.answers("l", "l", "l", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("reading while it is closed", "The form is closed to new people.")

	b.answers("n")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("asking", "Throw away 2 posts from new people, unread, and what their writers agreed to.", "Nothing was changed.")
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	// One command: each post that was counted, with what its writer agreed
	// to before it. The post of somebody known is not part of it.
	b.same("what was carried", b.carried.acts(), []string{
		"remove agreed/2027-02-02-bbbbbb board/waiting/new/2027-02-02-bbbbbb agreed/2027-02-02-cccccc board/waiting/new/2027-02-02-cccccc"})
	if did := b.carried.did; len(did) < 2 || did[len(did)-2] != "fetch board" || did[len(did)-1] != "fetch agreed" {
		t.Errorf("the helper said that it is done without reading back: %q", did)
	}
	for _, what := range b.carried.did {
		if what == "fetch board/waiting/new" {
			t.Errorf("the helper looked into the pile for a next part, and there is none: %q", b.carried.did)
		}
	}
	if 2*pileAtOnce > removeAtOnce {
		t.Errorf("a part of the pile is %d posts, more than one farcast command of %d objects takes with what their writers agreed to", pileAtOnce, removeAtOnce)
	}
	// The README, the board's design and the backlog (B273) name these two.
	if pileAtOnce != 100 || removeAtOnce != 200 {
		t.Errorf("one command takes %d posts of the pile and %d objects; the README, the design and the backlog say 100 and 200", pileAtOnce, removeAtOnce)
	}
	b.has("the pile thrown away", "Done.")
	b.hasNot("the pile thrown away", "came into it")
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-k7f2m9", "board/closed-to-new", "board/shown/photos-for-five/2027-01-12-k7f2m9", "board/waiting/known/2027-02-02-k7f2m9"})
	for _, key := range keys(t, b.desk.work) {
		if data, _ := os.ReadFile(filepath.Join(b.desk.work, key)); strings.Contains(string(data), "A flood.") {
			t.Errorf("the copy on this machine still holds a text of the pile, in %s", key)
		}
	}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("an empty pile", "No post of somebody new waits.")

	b.answers("y")
	if err := b.desk.closeToNew(false); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.get(boardfile.ClosedToNew); ok {
		t.Error("the form is still closed to new people")
	}
}

// A post of the owner's own, and one that somebody sent by mail.
func TestPuttingAPostIn(t *testing.T) {
	b := newBench(t)
	words := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(words, []byte("It is counted as it happens.\r\n\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.show("photos-for-five", "2027-02-03-farcast-1", "FarCast", "An earlier answer today.")
	b.answers("y")
	if err := b.desk.write("photos-for-five", words, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := b.get(boardfile.ShownDir + "photos-for-five/2027-02-03-farcast-2")
	if want := "name: FarCast\nmark: farcast\ntime: 2027-02-03T09:30:00Z\ntitle: photos-for-five\n\nIt is counted as it happens.\n"; got != want {
		t.Errorf("the owner's post is\n%q, want\n%q", got, want)
	}
	// The owner's mark is one the site never makes for a visitor: those
	// are six characters, and it is longer.
	if !boardfile.ValidMark(ownerMark) || len(ownerMark) == boardfile.MarkLength {
		t.Error("the owner's mark is no mark, or one the site could make for a visitor")
	}

	// By mail. The way back is shown only once storage has its fingerprint:
	// not when the owner says no, and not when the upload fails.
	b.answers("n")
	if err := b.desk.write("a-new-one", words, "Ana K."); err != nil {
		t.Fatal(err)
	}
	b.has("a no", "A username and a password are made for the writer, and shown when this is done.", "Nothing was changed.")
	b.hasNot("a no", "AAAAAA-AAAAAA", "ana-k-aaaaaa")
	b.carried.fail["send"] = errors.New("farcast said no")
	b.answers("y")
	if err := b.desk.write("a-new-one", words, "Ana K."); err == nil {
		t.Error("an upload that failed was not reported")
	}
	b.hasNot("an upload that failed", "AAAAAA-AAAAAA", "ana-k-aaaaaa")
	delete(b.carried.fail, "send")
	if _, ok := b.get(boardfile.ShownDir + "a-new-one/2027-02-03-aaaaaa"); ok {
		t.Error("the post is in storage though its upload failed")
	}

	// Shown at once, with the same record of the writer's yes, and a way
	// back that is shown once and kept nowhere.
	b.answers("y")
	if err := b.desk.write("a-new-one", words, "  Ana  K. "); err != nil {
		t.Fatal(err)
	}
	b.has("a post by mail", "Only if its writer agreed, in their mail, to the three sentences of the form.", "ana-k-aaaaaa", "AAAAAA-AAAAAA-AAAAAA-AAAAAA")
	got, _ = b.get(boardfile.ShownDir + "a-new-one/2027-02-03-aaaaaa")
	if want := "name: Ana K.\nmark: aaaaaa\ntime: 2027-02-03T09:30:00Z\ntitle: a-new-one\n\nIt is counted as it happens.\n"; got != want {
		t.Errorf("the post by mail is\n%q, want\n%q", got, want)
	}
	agreed, _ := b.get(boardfile.AgreedDir + "2027-02-03-aaaaaa")
	if a, ok := boardfile.ParseAgreed([]byte(agreed)); !ok || !a.Holds(boardfile.PostName{Day: now.Truncate(24 * time.Hour), Mark: "aaaaaa"}, "It is counted as it happens.") {
		t.Errorf("the agreement is %q", agreed)
	}
	note, _ := b.get(boardfile.WriterDir + "aaaaaa/20270203T093000Z")
	if n, ok := boardfile.ParseWriter([]byte(note)); !ok || !n.Opens("aaaaaa", "AAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Errorf("the note of the password is %q", note)
	}
	for _, key := range append(keys(t, b.storage), keys(t, b.desk.work)...) {
		for _, dir := range []string{b.storage, b.desk.work} {
			if data, _ := os.ReadFile(filepath.Join(dir, key)); strings.Contains(string(data), "AAAAAA-AAAAAA") || strings.Contains(string(data), "AAAAAAAAAAAA") {
				t.Errorf("%s holds the password", key)
			}
		}
	}

	for name, try := range map[string]func() error{
		"a title that cannot be one": func() error { return b.desk.write("Not A Title", words, "") },
		"the form's own address":     func() error { return b.desk.write("write", words, "") },
		"no words":                   func() error { return b.desk.write("a-title", filepath.Join(t.TempDir(), "none"), "") },
		"too long a name":            func() error { return b.desk.write("a-title", words, strings.Repeat("n", boardfile.FormName+1)) },
	} {
		b.answers("y")
		if err := try(); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// The helper carries through the operator's own farcast, with the commands
// its README gives, and never answers farcast's questions for the operator.
func TestTheCommandsItRuns(t *testing.T) {
	var ran [][]string
	out := &bytes.Buffer{}
	v := newViaFarcast("farcast", "one", "app/farcast-one/web/", out)
	v.run = func(name string, args ...string) error {
		ran = append(ran, append([]string{name}, args...))
		return nil
	}
	many := make([]string, removeAtOnce+1)
	for i := range many {
		many[i] = "agreed/x"
	}
	for _, err := range []error{
		v.fetch("board", "/desk/board"),
		v.send("/desk/out/board", "board"),
		v.remove([]string{"board/waiting/new/2027-02-02-bbbbbb", "agreed/2027-02-02-bbbbbb"}),
		v.fetch("board/waiting/new", "/desk/board/waiting/new"),
		v.remove(many),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{
		{"farcast", "storage", "cp", "-r", "--skip-existing", "one:app/farcast-one/web/board", "/desk/board"},
		{"farcast", "storage", "cp", "-r", "--skip-existing", "/desk/out/board", "one:app/farcast-one/web/board"},
		{"farcast", "storage", "rm", "one:app/farcast-one/web/board/waiting/new/2027-02-02-bbbbbb", "one:app/farcast-one/web/agreed/2027-02-02-bbbbbb"},
		{"farcast", "storage", "cp", "-r", "--skip-existing", "one:app/farcast-one/web/board/waiting/new", "/desk/board/waiting/new"},
	}
	if len(ran) != 6 || !reflect.DeepEqual(ran[:4], want) || len(ran[4]) != 3+removeAtOnce || len(ran[5]) != 3+1 {
		t.Errorf("the helper ran\n%q", ran)
	}
	for _, cmd := range ran {
		for _, arg := range cmd {
			if arg == "-y" || arg == "--yes" || arg == "--force" {
				t.Errorf("the helper answers for the operator, or replaces what is there: %q", cmd)
			}
			if cmd[2] == "rm" && arg == "-r" {
				t.Errorf("the helper deletes whatever lies below a place, and not what it named: %q", cmd)
			}
		}
	}
	// It says what it runs, so the operator knows what farcast asks about.
	if !strings.Contains(out.String(), "> farcast storage rm one:app/farcast-one/web/board/waiting/new/2027-02-02-bbbbbb one:app/farcast-one/web/agreed/2027-02-02-bbbbbb\n") {
		t.Errorf("it said:\n%.600s", out)
	}
	v.run = func(string, ...string) error { return errors.New("exit status 1") }
	if err := v.fetch("board", "/desk/board"); err == nil || !strings.Contains(err.Error(), "farcast storage cp") {
		t.Errorf("a command that failed: %v", err)
	}
}

func TestTheHelpersOwnCommand(t *testing.T) {
	storage, work := t.TempDir(), filepath.Join(t.TempDir(), "desk")
	out := &bytes.Buffer{}
	do := func(answers string, args ...string) error {
		out.Reset()
		return run(append([]string{"-folder", storage, "-work", work}, args...), strings.NewReader(answers), out)
	}
	if err := do("y\n", "close"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(storage, "board", "closed-to-new")); err != nil {
		t.Errorf("the form was not closed: %v", err)
	}
	if err := do("", "read"); err != nil || !strings.Contains(out.String(), "Nothing waits to be read.") {
		t.Errorf("read: %v\n%s", err, out)
	}
	// With nothing to do it asks nothing.
	if !strings.Contains(out.String(), "Nothing to do.") || strings.Contains(out.String(), "Carry this out?") {
		t.Errorf("read, with nothing to do, said:\n%s", out)
	}
	if err := do("", "copy"); err != nil || !strings.Contains(out.String(), work) {
		t.Errorf("copy: %v\n%s", err, out)
	}
	if err := do("y\n", "open"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(work); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the helper's folder: %v, %v", info, err)
	}
	for name, args := range map[string][]string{
		"nothing to do":         {},
		"something it does not": {"dance"},
		"remove with no post":   {"remove"},
		"write with no title":   {"write", "-words", "x"},
	} {
		if err := do("", args...); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A FarCast or a folder, and not both or neither.
	if err := run([]string{"read"}, strings.NewReader(""), out); err == nil {
		t.Error("neither a FarCast nor a folder was accepted")
	}
	if err := run([]string{"-instance", "one", "-folder", storage, "read"}, strings.NewReader(""), out); err == nil {
		t.Error("both a FarCast and a folder were accepted")
	}
}

// farcast answers a "no" to its own question with "Aborted." and no
// failure. The helper must not take that for done: it deletes nothing that
// it has not read back from storage.
func TestFarcastsNoIsNotDone(t *testing.T) {
	const post = "board/waiting/new/2027-02-02-cccccc"
	shown := boardfile.ShownDir + "not-lost/2027-02-02-cccccc"
	for name, no := range map[string][]string{"no to the upload": {"send"}, "no to the delete": {"remove"}, "no to both": {"send", "remove"}} {
		b := newBench(t)
		b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Not lost.")
		for _, word := range no {
			b.carried.saysNo[word] = true
		}
		b.answers("s", "", "n", "y")
		err := b.desk.read()
		if err == nil || !strings.Contains(err.Error(), "answered with no") {
			t.Errorf("%s: the helper took it for done: %v", name, err)
		}
		// What still waits is cleaned up by another run, and the helper says so.
		if name == "no to the delete" && (err == nil || !strings.HasSuffix(err.Error(), "What was uploaded stands. Run this again to delete what is left.")) {
			t.Errorf("%s: the helper does not say that another run finishes it: %v", name, err)
		}
		b.hasNot(name, "Done.")
		_, waits := b.get(post)
		_, stands := b.get(shown)
		uploaded := !b.carried.saysNo["send"]
		// The post is never lost: it waits, or it stands on the board.
		if !waits && !stands {
			t.Fatalf("%s: the post is gone from storage", name)
		}
		if stands != uploaded {
			t.Errorf("%s: the post stands on the board: %v", name, stands)
		}
		if !uploaded && strings.Contains(strings.Join(b.carried.did, "\n"), "remove") {
			t.Errorf("%s: the helper went on to delete after an upload that did not arrive: %q", name, b.carried.did)
		}
		// The copy on this machine does not claim what storage does not have.
		if _, err := os.Stat(filepath.Join(b.desk.work, filepath.FromSlash(shown))); (err == nil) != stands {
			t.Errorf("%s: the copy on this machine and storage disagree about the post", name)
		}

		// The next run, with farcast answered yes, finishes the work and
		// loses nothing: the post is read again, or cleaned up as shown.
		b.carried.saysNo = map[string]bool{}
		if stands {
			b.answers("y")
		} else {
			b.answers("s", "", "n", "y")
		}
		if err := b.desk.read(); err != nil {
			t.Fatalf("%s: the next run: %v", name, err)
		}
		if _, ok := b.get(shown); !ok {
			t.Errorf("%s: after the next run the post does not stand on the board", name)
		}
		if _, ok := b.get(post); ok {
			t.Errorf("%s: after the next run the post still waits", name)
		}
	}

	// The pile: a no to its delete leaves every post and every agreement
	// where it is, and another run finds them.
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.saysNo["remove"] = true
	b.answers("y")
	err := b.desk.clearNew()
	if err == nil {
		t.Fatal("a no to the pile's delete was taken for done")
	}
	for _, want := range []string{"1 post of the pile stayed in storage", "answered with no", "Run this again to throw away what is left"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("after a no to the pile's delete the helper does not say %q:\n%v", want, err)
		}
	}
	for _, no := range []string{"went", "without its post", "by hand", "farcast storage rm"} {
		if strings.Contains(err.Error(), no) {
			t.Errorf("after a no to the pile's delete the helper says %q:\n%v", no, err)
		}
	}
	b.hasNot("a no to the pile's delete", "Done.")
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-bbbbbb", "board/waiting/new/2027-02-02-bbbbbb"})
	b.carried.saysNo = map[string]bool{}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("another run", "Throw away 1 post from new people", "Done.")
	b.same("storage after another run", keys(t, b.storage), []string{})

	// The switch: a no leaves the form as it was, and the helper says so.
	b = newBench(t)
	b.carried.saysNo["send"] = true
	b.answers("y")
	if err := b.desk.closeToNew(true); err == nil {
		t.Error("a no to closing the form was taken for done")
	}
	if _, ok := b.get(boardfile.ClosedToNew); ok {
		t.Error("the form was closed")
	}
}

// A writer takes a post back while its owner is still reading it. The helper
// looks again before it uploads, and leaves that post out: on the board it
// would lie for nobody, under a title made of its own first words.
func TestTakenBackWhileTheOwnerReads(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "My secret first words, taken back in time.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Still wanted.")
	b.wait(boardfile.New, "2027-02-02-dddddd", "Dee", "", "Refused, and taken back before that.")
	takeBack := func(id string) {
		b.put(boardfile.GoneDir+id, "day: 2027-02-03\nreason: taken-back\n")
		if err := os.Remove(filepath.Join(b.storage, "board", "waiting", "new", id)); err != nil {
			t.Fatal(err)
		}
	}
	b.answers("s", "", "n", "r", "n", "s", "", "n", "y")
	// The owner has answered every question. Before the helper looks again,
	// two writers take their posts back.
	b.carried.onFetch = func(n int) {
		if n == 2 {
			takeBack("2027-02-02-bbbbbb")
			takeBack("2027-02-02-dddddd")
		}
	}
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("the reading", "2 posts went while you read", "Done.")
	b.same("what stands on the board", keys(t, filepath.Join(b.storage, "board", "shown")), []string{"still-wanted/2027-02-02-cccccc"})
	// The writer's own note stays as it is: taken back, not refused.
	if note, _ := b.get(boardfile.GoneDir + "2027-02-02-dddddd"); note != "day: 2027-02-03\nreason: taken-back\n" {
		t.Errorf("the note of a post that was taken back is %q", note)
	}
	for _, dir := range []string{b.storage, b.desk.work} {
		for _, key := range keys(t, dir) {
			if data, _ := os.ReadFile(filepath.Join(dir, key)); strings.Contains(string(data), "secret") {
				t.Errorf("%s still holds the text of a post that was taken back", key)
			}
		}
	}

	// All of them gone: nothing is uploaded and nothing deleted.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "Taken back in time.")
	b.answers("s", "", "n", "y")
	b.carried.onFetch = func(n int) {
		if n == 2 {
			b.put(boardfile.GoneDir+"2027-02-02-bbbbbb", "day: 2027-02-03\nreason: taken-back\n")
			_ = os.Remove(filepath.Join(b.storage, "board", "waiting", "new", "2027-02-02-bbbbbb"))
		}
	}
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("the reading", "1 post went while you read", "Nothing is left to do.")
	if acts := b.carried.acts(); len(acts) != 0 {
		t.Errorf("the helper still carried %q", acts)
	}
}

// The agreement of a post that waits is fetched anew at every run. A copy
// from an earlier run could be one to another text.
func TestTheAgreementOfWhatWaitsIsFetchedAnew(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "The first text.")
	b.answers("l", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	// The site's program took the post back out and another in its place:
	// storage failed at the first try, and the writer sent other words.
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "The second text.")
	b.answers("s", "", "n", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.hasNot("the reading", "No agreement to this very text")
	if text, ok := b.get(boardfile.ShownDir + "the-second-text/2027-02-02-bbbbbb"); !ok || !strings.Contains(text, "The second text.") {
		t.Errorf("the post was not let through: %q", text)
	}
}

// ---- what the folder forgets ----

func day(s string) time.Time {
	t, err := time.Parse(boardfile.DayLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

// on sets the day the helper runs on, at half past nine, and begins a run:
// the helper is started anew for every command.
func (b *bench) on(s string) {
	at := day(s).Add(9*time.Hour + 30*time.Minute)
	b.desk.now = func() time.Time { return at }
	b.desk.asked = false
	b.answers()
}

// agree puts what a writer agreed to where the site's program puts it.
func (b *bench) agree(id string) string {
	b.t.Helper()
	pn, ok := boardfile.ParsePostName(id)
	if !ok {
		b.t.Fatalf("%q is no post's name", id)
	}
	key := boardfile.AgreedDir + id
	b.put(key, string(boardfile.Agreement{Day: pn.Day, Mark: pn.Mark, Sentences: boardfile.SentencesNow, Text: boardfile.Fingerprint("Some words.")}.Format()))
	return key
}

// made puts the fingerprint of a password where the site's program puts it.
func (b *bench) made(mark string, at time.Time) string {
	key := boardfile.WriterDir + mark + "/" + boardfile.WriterName(at)
	b.put(key, string(boardfile.WriterNote{Password: "sha256:" + strings.Repeat("ab", 32)}.Format()))
	return key
}

// went puts the note of a post that is gone.
func (b *bench) went(id, reason, on, title string) string {
	key := boardfile.GoneDir + id
	b.put(key, string(boardfile.GoneNote{Day: day(on), Reason: reason, Title: title}.Format()))
	return key
}

// del deletes from storage, as the site's program does when it tidies.
func (b *bench) del(keys ...string) {
	b.t.Helper()
	for _, key := range keys {
		if err := os.Remove(filepath.Join(b.storage, filepath.FromSlash(key))); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *bench) fetched() {
	b.t.Helper()
	if err := b.desk.fetch(); err != nil {
		b.t.Fatal(err)
	}
}

// folders lists the folders below one, by their names from there.
func folders(t *testing.T, dir string) []string {
	t.Helper()
	out := []string{}
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, name)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func without(all []string, gone ...string) []string {
	out := []string{}
	for _, key := range all {
		keep := true
		for _, g := range gone {
			keep = keep && key != g
		}
		if keep {
			out = append(out, key)
		}
	}
	return out
}

// The site's program deletes from storage by itself: a post that nobody read
// for 30 days with what its writer agreed to, the note of a post that was
// never shown, the fingerprint of a password nothing names, a wait that has
// ended. The copy in the helper's folder follows at the next fetch, whether
// the owner fetched every week or was away the whole time. What the board
// keeps, the folder keeps.
func TestTheFolderForgetsWhatTheBoardForgot(t *testing.T) {
	noon := func(s string) time.Time { return day(s).Add(12 * time.Hour) }
	for _, away := range []bool{false, true} {
		b := newBench(t)
		// On the board, and so kept for good, with a wait that never ends.
		b.show("kept", "2027-01-10-aaaaaa", "Ana", "It stays.")
		b.agree("2027-01-10-aaaaaa")
		b.made("aaaaaa", noon("2027-01-10"))
		b.put(boardfile.QuietDir+"aaaaaa/"+forGood, "day: "+forGood+"\n")
		// Stood on the board and was removed: one line stays, and what its
		// writer agreed to.
		b.went("2027-01-11-iiiiii", boardfile.GoneRemoved, "2027-01-12", "kept")
		b.agree("2027-01-11-iiiiii")
		b.made("iiiiii", noon("2027-01-11"))
		// Waits to be read.
		const waits = "board/waiting/new/2027-01-30-cccccc"
		b.wait(boardfile.New, "2027-01-30-cccccc", "Cy", "", "Nobody will read this.")
		cMade := b.made("cccccc", noon("2027-01-30"))
		// Refused, and told to wait a month.
		bNote := b.went("2027-01-25-bbbbbb", boardfile.GoneRefused, "2027-01-25", "")
		b.agree("2027-01-25-bbbbbb")
		b.made("bbbbbb", noon("2027-01-25"))
		const bWait = "board/quiet/bbbbbb/2027-03-01"
		b.put(bWait, "day: 2027-03-01\n")
		// Taken back by its writer before anybody read it.
		hNote := b.went("2027-01-26-hhhhhh", boardfile.GoneTakenBack, "2027-01-26", "")
		b.agree("2027-01-26-hhhhhh")
		b.made("hhhhhh", noon("2027-01-26"))
		// A password that was made yesterday and wrote nothing yet.
		fMade := b.made("ffffff", noon("2027-02-02"))
		// What the program has not tidied away yet: a wait that ended, and a
		// password that never wrote anything.
		const dWait = "board/quiet/dddddd/2027-02-01"
		b.put(dWait, "day: 2027-02-01\n")
		gMade := b.made("gggggg", noon("2027-01-01"))

		// The folder is ahead of a board that has not tidied yet.
		b.on("2027-02-03")
		b.fetched()
		b.same("3 February", keys(t, b.desk.work), without(keys(t, b.storage), dWait, gMade))
		b.del(dWait, gMade)

		// By 5 March the post that waited has run out, with what its writer
		// agreed to. The notes of the two that were never shown are forgotten,
		// and what their writers agreed to is not. The month's wait is over,
		// and the password that never wrote is forgotten.
		b.del(waits, "agreed/2027-01-30-cccccc", bNote, hNote, bWait, fMade)
		cNote := b.went("2027-01-30-cccccc", boardfile.GoneRunOut, "2027-03-02", "")
		if !away {
			b.on("2027-03-05")
			b.fetched()
			b.same("5 March", keys(t, b.desk.work), keys(t, b.storage))
		}

		// By 10 April the note of the post that ran out is forgotten, and the
		// fingerprint of its writer's password with it.
		b.del(cNote, cMade)
		b.on("2027-04-10")
		b.fetched()
		b.same("10 April", keys(t, b.desk.work), keys(t, b.storage))
		for _, key := range keys(t, b.desk.work) {
			if strings.Contains(key, "cccccc") {
				t.Errorf("away %v: the folder still has %s of a writer the board has forgotten", away, key)
			}
		}
		// Not even a folder carries the mark of somebody who is forgotten.
		for _, name := range folders(t, b.desk.work) {
			for _, mark := range []string{"cccccc", "dddddd", "ffffff", "gggggg"} {
				if strings.Contains(name, mark) {
					t.Errorf("away %v: the folder %s is still there", away, name)
				}
			}
		}
		// What the board keeps is still here.
		for _, key := range []string{
			"agreed/2027-01-10-aaaaaa", "agreed/2027-01-11-iiiiii", "agreed/2027-01-25-bbbbbb", "agreed/2027-01-26-hhhhhh",
			"board/gone/2027-01-11-iiiiii", "board/quiet/aaaaaa/" + forGood, "board/shown/kept/2027-01-10-aaaaaa",
		} {
			if _, err := os.Stat(filepath.Join(b.desk.work, filepath.FromSlash(key))); err != nil {
				t.Errorf("away %v: the folder lost %s, which the board keeps", away, key)
			}
		}
	}
}

// Each rule the folder forgets by, at its edge. They are the rules the
// site's program tidies its storage by.
func TestTheFolderForgetsByTheBoardsRules(t *testing.T) {
	at := day("2027-02-03").Add(9*time.Hour + 30*time.Minute)
	for name, c := range map[string]struct {
		put   func(b *bench) string // puts objects into storage and names the one that is asked about
		stays bool
	}{
		"a wait that ends today": {func(b *bench) string {
			b.put("board/quiet/aaaaaa/2027-02-03", "day: 2027-02-03\n")
			return "board/quiet/aaaaaa/2027-02-03"
		}, true},
		"a wait that ended yesterday": {func(b *bench) string {
			b.put("board/quiet/aaaaaa/2027-02-02", "day: 2027-02-02\n")
			return "board/quiet/aaaaaa/2027-02-02"
		}, false},
		"a refusal of 30 days ago": {func(b *bench) string {
			return b.went("2027-01-04-aaaaaa", boardfile.GoneRefused, "2027-01-04", "")
		}, true},
		"a refusal of 31 days ago": {func(b *bench) string {
			return b.went("2027-01-03-aaaaaa", boardfile.GoneRefused, "2027-01-03", "")
		}, false},
		"an old note whose post stood on the board": {func(b *bench) string {
			return b.went("2026-01-03-aaaaaa", boardfile.GoneTakenBack, "2026-01-04", "kept")
		}, true},
		"a note without a day, of a post of 30 days ago": {func(b *bench) string {
			b.put("board/gone/2027-01-04-aaaaaa", "reason: refused\n")
			return "board/gone/2027-01-04-aaaaaa"
		}, true},
		"a note without a day, of a post of 31 days ago": {func(b *bench) string {
			b.put("board/gone/2027-01-03-aaaaaa", "reason: refused\n")
			return "board/gone/2027-01-03-aaaaaa"
		}, false},
		"an old note whose post still waits in storage": {func(b *bench) string {
			b.wait(boardfile.New, "2026-12-01-aaaaaa", "Ana", "", "Still there.")
			return b.went("2026-12-01-aaaaaa", boardfile.GoneTakenBack, "2026-12-02", "")
		}, true},
		"an old note whose text is still under shown in storage": {func(b *bench) string {
			b.show("kept", "2026-12-01-aaaaaa", "Ana", "Still there.")
			return b.went("2026-12-01-aaaaaa", boardfile.GoneTakenBack, "2026-12-02", "")
		}, true},
		"an old note of a post that ran out, with what its writer agreed to still in storage": {func(b *bench) string {
			b.agree("2026-11-01-aaaaaa")
			return b.went("2026-11-01-aaaaaa", boardfile.GoneRunOut, "2026-12-02", "")
		}, true},
		"an old note of a post that ran out": {func(b *bench) string {
			return b.went("2026-11-01-aaaaaa", boardfile.GoneRunOut, "2026-12-02", "")
		}, false},
		"an old refusal, with what its writer agreed to": {func(b *bench) string {
			b.agree("2026-11-01-aaaaaa")
			return b.went("2026-11-01-aaaaaa", boardfile.GoneRefused, "2026-11-02", "")
		}, false},
		"a password nothing names, 48 hours old": {func(b *bench) string {
			return b.made("aaaaaa", at.Add(-48*time.Hour))
		}, false},
		"a password nothing names, a second younger": {func(b *bench) string {
			return b.made("aaaaaa", at.Add(-48*time.Hour+time.Second))
		}, true},
		"an old password, blocked yesterday": {func(b *bench) string {
			b.put(boardfile.WriterDir+"aaaaaa/"+boardfile.WriterName(at.Add(-24*time.Hour)), string(boardfile.WriterNote{Blocked: true}.Format()))
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password that only a wait names": {func(b *bench) string {
			b.put(boardfile.QuietDir+"aaaaaa/"+forGood, "day: "+forGood+"\n")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, false},
		"an old password whose post is on the board": {func(b *bench) string {
			b.show("kept", "2026-11-01-aaaaaa", "Ana", "It stays.")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password whose post waits": {func(b *bench) string {
			b.wait(boardfile.New, "2027-02-02-aaaaaa", "Ana", "", "It waits.")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password whose post waits without what its writer agreed to": {func(b *bench) string {
			b.wait(boardfile.New, "2027-02-02-aaaaaa", "Ana", "", "It waits.")
			b.del("agreed/2027-02-02-aaaaaa")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password that only an agreement names": {func(b *bench) string {
			b.agree("2026-11-01-aaaaaa")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password whose post was refused last week": {func(b *bench) string {
			b.went("2027-01-27-aaaaaa", boardfile.GoneRefused, "2027-01-27", "")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, true},
		"an old password whose only note is forgotten in the same fetch": {func(b *bench) string {
			b.went("2026-11-01-aaaaaa", boardfile.GoneRefused, "2026-11-02", "")
			return b.made("aaaaaa", at.Add(-90*24*time.Hour))
		}, false},
	} {
		b := newBench(t)
		key := c.put(b)
		b.on("2027-02-03")
		b.fetched()
		if _, err := os.Stat(filepath.Join(b.desk.work, filepath.FromSlash(key))); (err == nil) != c.stays {
			t.Errorf("%s: it stays in the folder: %v, and should: %v", name, err == nil, c.stays)
		}
		// The folder never forgets in storage.
		if _, ok := b.get(key); !ok {
			t.Errorf("%s: it was deleted from storage", name)
		}
		if got := b.carried.acts(); len(got) != 0 {
			t.Errorf("%s: a fetch changed storage: %q", name, got)
		}
	}

	// A block and the fingerprint it blocks go together, and the folder that
	// carried the mark with them.
	b := newBench(t)
	b.made("aaaaaa", at.Add(-90*24*time.Hour))
	b.put(boardfile.WriterDir+"aaaaaa/"+boardfile.WriterName(at.Add(-60*24*time.Hour)), string(boardfile.WriterNote{Blocked: true}.Format()))
	b.made("bbbbbb", at.Add(-time.Hour))
	b.on("2027-02-03")
	b.fetched()
	b.same("the folder", keys(t, b.desk.work), []string{"board/writer/bbbbbb/" + boardfile.WriterName(at.Add(-time.Hour))})
	b.same("its folders", folders(t, filepath.Join(b.desk.work, "board", "writer")), []string{".", "bbbbbb"})
}

// What a writer agreed to stays in the folder unasked only where the post
// is on the board or stood there. Every other agreement is asked of storage
// anew, once in a run of the helper: the folder has it only while storage
// has it.
func TestWhatWasAgreedToIsAskedOfStorageAnew(t *testing.T) {
	b := newBench(t)
	b.show("kept", "2027-01-10-aaaaaa", "Ana", "It stays.")
	shown := b.agree("2027-01-10-aaaaaa")
	b.went("2027-01-11-iiiiii", boardfile.GoneRemoved, "2027-01-12", "kept")
	stood := b.agree("2027-01-11-iiiiii")
	b.went("2027-01-25-bbbbbb", boardfile.GoneRefused, "2027-01-25", "")
	refused := b.agree("2027-01-25-bbbbbb")
	nowhere := b.agree("2026-10-01-cccccc")
	b.wait(boardfile.New, "2027-02-02-dddddd", "Di", "", "It waits.")
	const waits = "agreed/2027-02-02-dddddd"
	// Let through in the moment in which it ran out: its text lies under
	// shown, and its note names no conversation. Nobody ever read it.
	b.show("kept", "2027-01-01-eeeeee", "Eli", "Too late.")
	b.went("2027-01-01-eeeeee", boardfile.GoneRunOut, "2027-02-01", "")
	late := b.agree("2027-01-01-eeeeee")
	b.on("2027-02-03")
	b.fetched()
	b.same("the first fetch", keys(t, filepath.Join(b.desk.work, "agreed")), keys(t, filepath.Join(b.storage, "agreed")))

	// Storage loses all six. In the same run only the one of the post that
	// waits is asked for again.
	b.del(shown, stood, refused, nowhere, waits, late)
	b.answers()
	b.fetched()
	b.same("a second fetch in the same run", keys(t, filepath.Join(b.desk.work, "agreed")),
		[]string{"2026-10-01-cccccc", "2027-01-01-eeeeee", "2027-01-10-aaaaaa", "2027-01-11-iiiiii", "2027-01-25-bbbbbb"})

	// The next run asks for every one whose post nobody else could read. The
	// two of posts that were on the board stay: storage never deletes those,
	// and the folder is the only other copy.
	b.on("2027-02-03")
	b.fetched()
	b.same("the next run", keys(t, filepath.Join(b.desk.work, "agreed")), []string{"2027-01-10-aaaaaa", "2027-01-11-iiiiii"})
}

// The folder is the only copy of the board outside its storage. A fetch
// from a storage that has lost everything leaves in it what was public, and
// what belongs to it: the posts, the lines of what was removed, what their
// writers agreed to, their passwords' fingerprints and their waits.
func TestAFetchFromALostBoardKeepsWhatWasPublic(t *testing.T) {
	b := newBench(t)
	at := day("2027-02-03")
	b.show("kept", "2027-01-10-aaaaaa", "Ana", "It stays.")
	b.agree("2027-01-10-aaaaaa")
	b.made("aaaaaa", at.Add(-60*24*time.Hour))
	b.put(boardfile.QuietDir+"aaaaaa/"+forGood, "day: "+forGood+"\n")
	b.went("2027-01-11-iiiiii", boardfile.GoneRemoved, "2027-01-12", "kept")
	b.agree("2027-01-11-iiiiii")
	b.made("iiiiii", at.Add(-60*24*time.Hour))
	b.went("2027-01-25-bbbbbb", boardfile.GoneRefused, "2027-01-25", "")
	b.agree("2027-01-25-bbbbbb")
	b.made("bbbbbb", at.Add(-60*24*time.Hour))
	b.wait(boardfile.New, "2027-02-02-dddddd", "Di", "", "It waits.")
	b.made("dddddd", at.Add(-60*24*time.Hour))
	b.on("2027-02-03")
	b.fetched()
	b.same("before", keys(t, b.desk.work), keys(t, b.storage))

	if err := os.RemoveAll(b.storage); err != nil {
		t.Fatal(err)
	}
	b.on("2027-02-04")
	b.fetched()
	b.same("after", keys(t, b.desk.work), []string{
		"agreed/2027-01-10-aaaaaa", "agreed/2027-01-11-iiiiii",
		"board/gone/2027-01-11-iiiiii", "board/gone/2027-01-25-bbbbbb",
		"board/quiet/aaaaaa/" + forGood,
		"board/shown/kept/2027-01-10-aaaaaa",
		"board/writer/aaaaaa/" + boardfile.WriterName(at.Add(-60*24*time.Hour)),
		"board/writer/bbbbbb/" + boardfile.WriterName(at.Add(-60*24*time.Hour)),
		"board/writer/iiiiii/" + boardfile.WriterName(at.Add(-60*24*time.Hour)),
	})
}

// A no to the delete of a post that is taken off the board is not done
// either. Its text comes back with the fetch, and the helper sees it before
// it deletes its own copy of what is gone.
func TestANoToTakingAPostOffIsNotDone(t *testing.T) {
	b := newBench(t)
	b.show("kept", "2027-01-10-aaaaaa", "Ana", "To be removed.")
	b.carried.saysNo["remove"] = true
	b.answers("y")
	err := b.desk.remove("2027-01-10-aaaaaa")
	if err == nil || !strings.Contains(err.Error(), "still in storage") {
		t.Fatalf("a no to the delete was taken for done: %v", err)
	}
	b.hasNot("a no", "Done.")
	// Another run would find no post on the board to take off. The helper
	// says what is so: the post is hidden, and the program deletes the text.
	if !strings.Contains(err.Error(), "Nobody is shown the post any more") || !strings.Contains(err.Error(), "the site's program deletes it the next time it tidies") {
		t.Errorf("the helper does not say what becomes of the text: %v", err)
	}
	if strings.Contains(err.Error(), "Run this again") || strings.Contains(err.Error(), "farcast storage rm") {
		t.Errorf("the helper tells its owner to do what does not help: %v", err)
	}
	b.carried.saysNo = map[string]bool{}
	b.answers("y")
	if err := b.desk.remove("2027-01-10-aaaaaa"); err == nil || !strings.Contains(err.Error(), "stands on the board") {
		t.Errorf("another run found the post to take off: %v", err)
	}
	if _, ok := b.get("board/shown/kept/2027-01-10-aaaaaa"); !ok {
		t.Fatal("the text is not in storage: the test is wrong")
	}
	// The note went up, so nobody is shown the post, and the copy here does
	// not hold its text.
	if _, ok := b.get("board/gone/2027-01-10-aaaaaa"); !ok {
		t.Error("the note is not in storage")
	}
	if _, err := os.Stat(filepath.Join(b.desk.work, "board", "shown", "kept", "2027-01-10-aaaaaa")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the copy on this machine holds the text of a post that is gone")
	}
}

// A run that is stopped while it uploads leaves what it was about to send in
// the folder: the text of a post, a wait, and for a post that came by mail
// the fingerprint of a password. The next fetch deletes it, whatever storage
// has.
func TestWhatAStoppedRunLeftToUploadGoesAtTheNextFetch(t *testing.T) {
	b := newBench(t)
	b.on("2027-02-03")
	for _, key := range []string{"out/board/shown/my-first-words/2027-02-02-bbbbbb", "out/board/quiet/bbbbbb/2027-03-01", "out/agreed/2027-02-02-bbbbbb"} {
		if err := writeFile(filepath.Join(b.desk.work, filepath.FromSlash(key)), []byte("left behind\n")); err != nil {
			t.Fatal(err)
		}
	}
	b.fetched()
	b.same("the folder", keys(t, b.desk.work), []string{})
	for _, name := range folders(t, b.desk.work) {
		if strings.Contains(name, "out") || strings.Contains(name, "bbbbbb") || strings.Contains(name, "my-first-words") {
			t.Errorf("the folder %s is still there", name)
		}
	}
}

// A post goes in the moment between the helper's last look and its upload:
// its writer takes it back. The note beats what was sent, so nobody is shown
// the post, and the helper says so instead of a bare "Done.". Neither the
// text nor a folder with the title that was made of its first words stays
// on this machine.
func TestTakenBackInTheMomentOfTheUpload(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "My secret first words.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Still wanted.")
	b.answers("s", "", "n", "s", "", "n", "y")
	b.carried.onSend = func() {
		b.put(boardfile.GoneDir+"2027-02-02-bbbbbb", "day: 2027-02-03\nreason: taken-back\n")
		if err := os.Remove(filepath.Join(b.storage, "board", "waiting", "new", "2027-02-02-bbbbbb")); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("the reading", "1 post went while this was carried out", "Nobody is shown it.", "Done.")
	b.hasNot("the reading", "2 posts went", "did not reach storage")
	// The other post stands, and nothing waits any more.
	if _, ok := b.get("board/shown/still-wanted/2027-02-02-cccccc"); !ok {
		t.Error("the post that was still wanted does not stand on the board")
	}
	if got := keys(t, filepath.Join(b.storage, "board", "waiting")); len(got) != 0 {
		t.Errorf("%v still waits", got)
	}
	for _, key := range keys(t, b.desk.work) {
		if data, _ := os.ReadFile(filepath.Join(b.desk.work, key)); strings.Contains(string(data), "secret") {
			t.Errorf("%s on this machine still holds the text of a post that was taken back", key)
		}
	}
	for _, name := range folders(t, b.desk.work) {
		if strings.Contains(name, "my-secret-first-words") {
			t.Errorf("the folder %s still carries the first words of a post that was taken back", name)
		}
	}

	// Without such a post the helper says nothing of the kind.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "Still wanted.")
	b.answers("s", "", "n", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("an ordinary reading", "Done.")
	b.hasNot("an ordinary reading", "went while")
}

// The Finder's own file does not keep a folder that carried a mark, and a
// folder that still holds an object stays.
func TestAFoldersNameGoesWithItsLastObject(t *testing.T) {
	b := newBench(t)
	// A password of yesterday that wrote nothing, and a wait that ends today.
	b.made("aaaaaa", day("2027-01-31").Add(12*time.Hour))
	b.put("board/quiet/bbbbbb/2027-02-01", "day: 2027-02-01\n")
	b.put("board/quiet/bbbbbb/"+forGood, "day: "+forGood+"\n")
	b.on("2027-02-01")
	b.fetched()
	b.same("the folder on the first day", keys(t, b.desk.work), keys(t, b.storage))
	if err := writeFile(filepath.Join(b.desk.work, "board", "writer", "aaaaaa", finders), []byte("the Finder's")); err != nil {
		t.Fatal(err)
	}
	b.on("2027-02-03")
	b.fetched()
	b.same("the folder", keys(t, b.desk.work), []string{"board/quiet/bbbbbb/" + forGood})
	b.same("the folders under writer", folders(t, filepath.Join(b.desk.work, "board", "writer")), []string{"."})
	b.same("the folders under quiet", folders(t, filepath.Join(b.desk.work, "board", "quiet")), []string{".", "bbbbbb"})

	// The only post of a conversation is taken off the board: its text
	// leaves this machine, and the folder with the conversation's title too.
	b = newBench(t)
	b.show("only-one", "2027-01-10-aaaaaa", "Ana", "To be removed.")
	b.show("kept", "2027-01-11-cccccc", "Cy", "It stays.")
	b.answers("y")
	if err := b.desk.remove("2027-01-10-aaaaaa"); err != nil {
		t.Fatal(err)
	}
	b.same("the folders under shown", folders(t, filepath.Join(b.desk.work, "board", "shown")), []string{".", "kept"})
}

// ---- the pile of new people's posts ----

// pairs reports whether a delete names, for each post, what its writer
// agreed to and then the post itself, and nothing else.
func pairs(what string) bool {
	keys := strings.Fields(what)[1:]
	if len(keys) == 0 || len(keys)%2 != 0 {
		return false
	}
	for i := 0; i < len(keys); i += 2 {
		id := strings.TrimPrefix(keys[i], boardfile.AgreedDir)
		if id == keys[i] || keys[i+1] != boardfile.WaitingDir+boardfile.New+"/"+id {
			return false
		}
	}
	return true
}

// halves reports what in storage is a post of the pile without what its
// writer agreed to, or the other way round.
func (b *bench) halves() []string {
	b.t.Helper()
	all := keys(b.t, b.storage)
	has := map[string]bool{}
	for _, key := range all {
		has[key] = true
	}
	out := []string{}
	for _, key := range all {
		pile := boardfile.WaitingDir + boardfile.New + "/"
		switch {
		case strings.HasPrefix(key, pile) && !has[boardfile.AgreedDir+strings.TrimPrefix(key, pile)]:
			out = append(out, key)
		case strings.HasPrefix(key, boardfile.AgreedDir) && !has[pile+strings.TrimPrefix(key, boardfile.AgreedDir)]:
			out = append(out, key)
		}
	}
	return out
}

// A post that comes into the pile after the owner was told how many posts
// go is not thrown away with them. Its writer's agreement would stay in
// storage for good, with nothing to find it by.
func TestAPostThatComesIntoThePileLateStays(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.wait(boardfile.Known, "2027-02-02-k7f2m9", "Ana", "", "Not part of it.")
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	// Dee's post arrives while farcast asks its question.
	b.carried.onRemove = func() { b.wait(boardfile.New, "2027-02-02-dddddd", "Dee", "", "Came late.") }
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.same("what was carried", b.carried.acts(), []string{"remove agreed/2027-02-02-bbbbbb board/waiting/new/2027-02-02-bbbbbb"})
	b.has("a post that came late", "Throw away 1 post from new people", "Done.",
		"Since the pile was counted, 1 post came into it. Nothing of that was thrown away.")
	b.same("storage", keys(t, b.storage), []string{
		"agreed/2027-02-02-dddddd", "agreed/2027-02-02-k7f2m9",
		"board/shown/photos-for-five/2027-01-12-k7f2m9", "board/waiting/known/2027-02-02-k7f2m9", "board/waiting/new/2027-02-02-dddddd"})

	// It is whole, so it can be read, or thrown away by the next run.
	b.carried.onRemove = nil
	b.answers("l", "l", "y")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("reading the late post", "Came late.")
	b.hasNot("reading the late post", "No agreement to this very text")
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("the next run", "Throw away 1 post from new people", "Done.")
	b.hasNot("the next run", "came into it")
	b.same("storage after the next run", keys(t, b.storage), []string{
		"agreed/2027-02-02-k7f2m9", "board/shown/photos-for-five/2027-01-12-k7f2m9", "board/waiting/known/2027-02-02-k7f2m9"})
}

// A pile of more posts than one farcast command takes goes a part at a time,
// and a post is never asked about in another command than what its writer
// agreed to. A no ends the whole: no further question is asked.
func TestABigPileGoesAPartAtATime(t *testing.T) {
	b := newBench(t)
	n := 2*pileAtOnce + pileAtOnce/2
	for i := range n {
		b.wait(boardfile.New, fmt.Sprintf("2027-02-02-m%05d", i), "Somebody", "", "A flood.")
	}
	b.wait(boardfile.Known, "2027-02-02-k7f2m9", "Ana", "", "Not part of it.")
	b.show("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five.")
	rest := []string{"agreed/2027-02-02-k7f2m9", "board/shown/photos-for-five/2027-01-12-k7f2m9", "board/waiting/known/2027-02-02-k7f2m9"}
	removes := func() []string {
		var out []string
		for _, what := range b.carried.acts() {
			if !strings.HasPrefix(what, "remove ") {
				t.Errorf("the helper did something else than delete: %.60q", what)
			}
			if !pairs(what) {
				t.Errorf("a delete does not name each post after what its writer agreed to: %.200q", what)
			}
			out = append(out, what)
		}
		return out
	}

	// No to the first question.
	b.carried.noAt = map[string]int{"remove": 1}
	b.answers("y")
	err := b.desk.clearNew()
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d posts of the pile stayed in storage", n)) || strings.Contains(err.Error(), "went") {
		t.Errorf("after a no to the first part: %v", err)
	}
	if got := removes(); len(got) != 1 || len(strings.Fields(got[0])) != 1+removeAtOnce {
		t.Errorf("after a no to the first part the helper went on asking: %d deletes", len(got))
	}
	if got := len(keys(t, b.storage)); got != 2*n+len(rest) {
		t.Errorf("after a no to the first part storage has %d objects, want %d", got, 2*n+len(rest))
	}

	// Yes to the first, no to the second: the first part is gone, and the
	// rest is whole.
	b.carried.noAt = map[string]int{"remove": 2}
	b.answers("y")
	err = b.desk.clearNew()
	for _, want := range []string{fmt.Sprintf("%d posts of the pile went.", pileAtOnce), fmt.Sprintf("%d posts of the pile stayed in storage", n-pileAtOnce), "Run this again to throw away what is left"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("after a no to the second part the helper does not say %q: %v", want, err)
		}
	}
	if got := removes(); len(got) != 2 {
		t.Errorf("after a no to the second part the helper asked %d times, want 2", len(got))
	}
	looked := false
	for i, what := range b.carried.did {
		if strings.HasPrefix(what, "remove ") {
			if i+1 >= len(b.carried.did) || !strings.HasPrefix(b.carried.did[i+1], "fetch ") {
				t.Errorf("nothing was read back after a delete: %.60q is followed by no fetch", what)
			}
			if !looked {
				looked = b.carried.did[i+1] == "fetch board/waiting/new"
			}
		}
	}
	if !looked {
		t.Error("the helper did not look into the pile between two parts")
	}
	if got := len(keys(t, b.storage)); got != 2*(n-pileAtOnce)+len(rest) {
		t.Errorf("after a no to the second part storage has %d objects, want %d", got, 2*(n-pileAtOnce)+len(rest))
	}
	b.same("posts and agreements without the other", b.halves(), []string{"agreed/2027-02-02-k7f2m9"})

	// Yes to everything: what is left goes, in two parts.
	b.carried.noAt = nil
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("the rest", fmt.Sprintf("Throw away %d posts from new people", n-pileAtOnce), "Done.")
	if got := removes(); len(got) != 2 || len(strings.Fields(got[0])) != 1+removeAtOnce || len(strings.Fields(got[1])) != 1+pileAtOnce {
		t.Errorf("the rest went in %d deletes", len(got))
	}
	b.same("storage in the end", keys(t, b.storage), rest)
}

// farcast stops where a delete fails. By its code it deletes in the order it
// is given, so what went before the stop is what a writer agreed to, never a
// post alone. This test stages that state itself, with one agreement gone
// and a failure, and looks at the helper's part: what it says, that the post
// cannot be shown meanwhile, and that the next run throws the posts away.
func TestAPileThatFarcastStoppedInGoesWithTheNextRun(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "A flood.")
	b.carried.onRemove = func() { b.del("agreed/2027-02-02-bbbbbb") }
	b.carried.fail["remove"] = errors.New("rm stopped at a key after 1 deleted")
	b.answers("y")
	err := b.desk.clearNew()
	for _, want := range []string{"rm stopped at a key after 1 deleted", "What is left of the pile still waits. Run this again to throw it away"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("after farcast stopped the helper does not say %q: %v", want, err)
		}
	}
	b.hasNot("after farcast stopped", "Done.")
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-cccccc", "board/waiting/new/2027-02-02-bbbbbb", "board/waiting/new/2027-02-02-cccccc"})

	// The post that lost its agreement cannot be shown meanwhile.
	b.carried.onRemove, b.carried.fail = nil, map[string]error{}
	b.answers("q")
	if err := b.desk.read(); err != nil {
		t.Fatal(err)
	}
	b.has("reading before the next run", "No agreement to this very text is in storage, so it cannot be shown.")
	b.hasNot("reading before the next run", "[s]how, [r]efuse")

	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.same("what was carried", b.carried.acts(), []string{
		"remove agreed/2027-02-02-bbbbbb board/waiting/new/2027-02-02-bbbbbb agreed/2027-02-02-cccccc board/waiting/new/2027-02-02-cccccc"})
	b.has("the next run", "Throw away 2 posts from new people", "Done.")
	b.same("storage after the next run", keys(t, b.storage), []string{})
}

// The helper says that the pile is gone only for what it read back. An
// agreement that is in storage without its post, with no note that says
// where the post went, is named: no run would find it again.
func TestAnAgreementWithoutItsPostIsNamed(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.wait(boardfile.New, "2027-02-02-cccccc", "Cy", "", "A flood.")
	// Something else deletes Bo's post, and farcast is answered with no.
	b.carried.onRemove = func() { b.del("board/waiting/new/2027-02-02-bbbbbb") }
	b.carried.saysNo["remove"] = true
	b.answers("y")
	err := b.desk.clearNew()
	for _, want := range []string{"1 post of the pile went.", "1 post of the pile stayed in storage", "in storage without its post",
		"running this again does not find it", "farcast storage rm", "\n  agreed/2027-02-02-bbbbbb"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the helper does not say %q: %v", want, err)
		}
	}
	if err != nil && strings.Contains(err.Error(), "agreed/2027-02-02-cccccc") {
		t.Errorf("the helper names what a writer agreed to whose post still waits: %v", err)
	}
	b.hasNot("an agreement without its post", "Done.")

	// The same in a pile of one: nothing stayed, and it is not done either.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.onRemove = func() { b.del("board/waiting/new/2027-02-02-bbbbbb") }
	b.carried.saysNo["remove"] = true
	b.answers("y")
	err = b.desk.clearNew()
	for _, want := range []string{"in storage without its post", "\n  agreed/2027-02-02-bbbbbb"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a pile of one: the helper does not say %q: %v", want, err)
		}
	}
	if err != nil && (strings.Contains(err.Error(), "stayed") || strings.Contains(err.Error(), "went")) {
		t.Errorf("a pile of one: the helper says that a post stayed or went: %v", err)
	}
	b.hasNot("an agreement without its post, in a pile of one", "Done.")
	// It looked for the post once more before it said so.
	if b.carried.places["board/waiting/new"] != 1 {
		t.Errorf("the helper named an agreement without looking for its post again: %q", b.carried.did)
	}

	// Its writer took the post back in that moment: the note says where it
	// went, and the board keeps what such a writer agreed to.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.onRemove = func() {
		b.went("2027-02-02-bbbbbb", boardfile.GoneTakenBack, "2027-02-03", "")
		b.del("board/waiting/new/2027-02-02-bbbbbb")
	}
	b.carried.saysNo["remove"] = true
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatalf("a post that its writer took back was held against the pile: %v", err)
	}
	b.has("taken back in that moment", "Done.")
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-bbbbbb", "board/gone/2027-02-02-bbbbbb"})

	// The same with a yes: what the writer agreed to goes with the pile it
	// was counted in. Nobody had read the post.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.onRemove = func() {
		b.went("2027-02-02-bbbbbb", boardfile.GoneTakenBack, "2027-02-03", "")
		b.del("board/waiting/new/2027-02-02-bbbbbb")
	}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("taken back in that moment, and a yes", "Done.")
	b.same("storage", keys(t, b.storage), []string{"board/gone/2027-02-02-bbbbbb"})
}

// What waits in the pile and is gone already is no post of the pile: the
// helper counts it nowhere, and reading cleans it up.
func TestWhatIsGoneAlreadyIsNotCountedInThePile(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "Taken back.")
	b.went("2027-02-02-bbbbbb", boardfile.GoneTakenBack, "2027-02-03", "")
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatal(err)
	}
	b.has("a pile of what is gone", "No post of somebody new waits.")
	b.same("what was carried", b.carried.acts(), []string{})
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-bbbbbb", "board/gone/2027-02-02-bbbbbb", "board/waiting/new/2027-02-02-bbbbbb"})
}

// A writer whose post was thrown away can write again the same day, and the
// new post has the old one's name. It is another post, which came in after
// the count: the helper does not take it for one that stayed, and does not
// take what its writer agreed to for an agreement without a post.
func TestTheSameWriterWritesAgainWhileThePileGoes(t *testing.T) {
	const id = "2027-02-02-bbbbbb"
	post, agreed := boardfile.WaitingDir+boardfile.New+"/"+id, boardfile.AgreedDir+id

	// Before the helper reads back: both are there again, with other words.
	b := newBench(t)
	b.wait(boardfile.New, id, "Bo", "", "A flood.")
	b.carried.onFetch = func(n int) {
		if n == 2 {
			b.wait(boardfile.New, id, "Bo", "", "Something else, a moment later.")
		}
	}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatalf("a post written again was held against the pile: %v", err)
	}
	b.has("written again", "Done.", "Since the pile was counted, 1 post came into it. Nothing of that was thrown away.")
	if text, _ := b.get(post); !strings.Contains(text, "Something else, a moment later.") {
		t.Errorf("the post that was written again is %q", text)
	}
	b.same("storage", keys(t, b.storage), []string{agreed, post})

	// While the helper reads back: what the writer agreed to arrives after
	// the helper fetched the posts and before it fetches the agreements, and
	// the post right after it.
	b = newBench(t)
	b.wait(boardfile.New, id, "Bo", "", "A flood.")
	b.carried.onPlace = func(place string, n int) {
		switch {
		case place == "agreed" && n == 2:
			b.agree(id)
		case place == "board/waiting/new":
			b.put(post, "name: Bo\nmark: bbbbbb\ntime: 2027-02-03T09:30:01Z\ntitle: \n\nSomething else, a moment later.\n")
		}
	}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatalf("what a writer agreed to a moment ago was taken for one without its post: %v", err)
	}
	b.has("written again in the moment of the look", "Done.", "Since the pile was counted, 1 post came into it.")
	b.same("storage", keys(t, b.storage), []string{agreed, post})

	// In a pile of several parts such a post does not end the whole: only a
	// post that is still what it was does.
	b = newBench(t)
	for i := range pileAtOnce + 1 {
		b.wait(boardfile.New, fmt.Sprintf("2027-02-02-m%05d", i), "Somebody", "", "A flood.")
	}
	b.carried.onPlace = func(place string, n int) {
		if place == "board/waiting/new" && n == 1 {
			b.wait(boardfile.New, "2027-02-02-m00000", "Somebody", "", "Something else, a moment later.")
		}
	}
	b.answers("y")
	if err := b.desk.clearNew(); err != nil {
		t.Fatalf("a post written again ended the whole: %v", err)
	}
	if n := b.carried.asked["remove"]; n != 2 {
		t.Errorf("the pile went in %d commands, want 2", n)
	}
	b.has("written again between two parts", "Done.", "1 post came into it")
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-m00000", "board/waiting/new/2027-02-02-m00000"})
}

// A look at storage that fails after the delete is not a bare failure of a
// download: the owner is told what it means for the pile.
func TestTheHelperCannotReadBackHowMuchOfThePileWent(t *testing.T) {
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.onRemove = func() { b.carried.fail["fetch"] = errors.New("farcast storage cp: exit status 1") }
	b.answers("y")
	err := b.desk.clearNew()
	for _, want := range []string{"exit status 1", "could not read back how much of the pile went", "Run this again"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the helper does not say %q: %v", want, err)
		}
	}
	b.hasNot("a look that failed", "Done.")
	b.same("storage", keys(t, b.storage), []string{})

	// Between two parts too.
	b = newBench(t)
	for i := range pileAtOnce + 1 {
		b.wait(boardfile.New, fmt.Sprintf("2027-02-02-m%05d", i), "Somebody", "", "A flood.")
	}
	b.carried.onRemove = func() { b.carried.fail["fetch"] = errors.New("farcast storage cp: exit status 1") }
	b.answers("y")
	err = b.desk.clearNew()
	if err == nil || !strings.Contains(err.Error(), "could not read back how much of the pile went") {
		t.Errorf("between two parts the helper does not say that it could not read back: %v", err)
	}
	if n := b.carried.asked["remove"]; n != 1 {
		t.Errorf("after a look that failed the helper went on deleting: %d commands", n)
	}

	// And where it looks for a post once more, before it names what its
	// writer agreed to.
	b = newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.onRemove = func() { b.del("board/waiting/new/2027-02-02-bbbbbb") }
	b.carried.saysNo["remove"] = true
	b.carried.onPlace = func(place string, _ int) {
		if place == "board/waiting/new" {
			b.carried.fail["fetch"] = errors.New("farcast storage cp: exit status 1")
		}
	}
	b.answers("y")
	err = b.desk.clearNew()
	if err == nil || !strings.Contains(err.Error(), "could not read back how much of the pile went") || strings.Contains(err.Error(), "without its post") {
		t.Errorf("the second look failed, and the helper says: %v", err)
	}
}
