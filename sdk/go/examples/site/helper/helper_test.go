package main

import (
	"bufio"
	"bytes"
	"errors"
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
	did     []string
	fail    map[string]error // an action that fails, by its first word
	saysNo  map[string]bool  // an action the operator answers with no: farcast prints "Aborted." and reports no failure
	fetches int
	onFetch func(n int) // called before the nth fetch of the board
}

func (r *recorder) note(what string) (bool, error) {
	r.did = append(r.did, what)
	word := strings.Fields(what)[0]
	return !r.saysNo[word], r.fail[word]
}

func (r *recorder) fetch(place, dir string) error {
	if place == "board" {
		r.fetches++
		if r.onFetch != nil {
			r.onFetch(r.fetches)
		}
	}
	if _, err := r.note("fetch " + place); err != nil {
		return err
	}
	return r.inFolder.fetch(place, dir)
}

func (r *recorder) send(dir, place string) error {
	if does, err := r.note("send " + place); err != nil || !does {
		return err
	}
	return r.inFolder.send(dir, place)
}

func (r *recorder) remove(keys []string) error {
	if does, err := r.note("remove " + strings.Join(keys, " ")); err != nil || !does {
		return err
	}
	return r.inFolder.remove(keys)
}

func (r *recorder) removeAll(place string) error {
	if does, err := r.note("removeAll " + place); err != nil || !does {
		return err
	}
	return r.inFolder.removeAll(place)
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
	b.carried.did, b.carried.fetches = nil, 0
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
	// The pile first, then the agreements that belonged to it.
	b.same("what was carried", b.carried.acts(), []string{"removeAll board/waiting/new", "remove agreed/2027-02-02-bbbbbb agreed/2027-02-02-cccccc"})
	if !b.carried.readBack("removeAll", "remove ") {
		t.Errorf("nothing was read back between the pile and its agreements: %q", b.carried.did)
	}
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
		v.removeAll("board/waiting/new"),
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
		{"farcast", "storage", "rm", "-r", "one:app/farcast-one/web/board/waiting/new"},
	}
	if len(ran) != 6 || !reflect.DeepEqual(ran[:4], want) || len(ran[4]) != 3+removeAtOnce || len(ran[5]) != 3+1 {
		t.Errorf("the helper ran\n%q", ran)
	}
	for _, cmd := range ran {
		for _, arg := range cmd {
			if arg == "-y" || arg == "--yes" || arg == "--force" {
				t.Errorf("the helper answers for the operator, or replaces what is there: %q", cmd)
			}
		}
	}
	// It says what it runs, so the operator knows what farcast asks about.
	if !strings.Contains(out.String(), "> farcast storage rm -r one:app/farcast-one/web/board/waiting/new") {
		t.Errorf("it said:\n%s", out)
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

	// The pile: a no to its delete leaves every agreement where it is.
	b := newBench(t)
	b.wait(boardfile.New, "2027-02-02-bbbbbb", "Bo", "", "A flood.")
	b.carried.saysNo["removeAll"] = true
	b.answers("y")
	if err := b.desk.clearNew(); err == nil || !strings.Contains(err.Error(), "answered with no") {
		t.Errorf("a no to the pile's delete was taken for done: %v", err)
	}
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-bbbbbb", "board/waiting/new/2027-02-02-bbbbbb"})
	// A no to the agreements' delete is said too.
	b.carried.saysNo = map[string]bool{"remove": true}
	b.answers("y")
	if err := b.desk.clearNew(); err == nil {
		t.Error("a no to the agreements' delete was taken for done")
	}
	b.same("storage", keys(t, b.storage), []string{"agreed/2027-02-02-bbbbbb"})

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
