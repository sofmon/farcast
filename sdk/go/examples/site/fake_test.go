package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// The tests write a great many lines to the log, and nobody reads them: they
// go nowhere, but in the test that reads them itself.
func TestMain(m *testing.M) {
	farcast.SetLogWriter(io.Discard)
	os.Exit(m.Run())
}

// own is the part of storage the tests pretend to have, as a FarCast would
// give it to the application "web" of "farcast-one".
const own = "app/farcast-one/web/"

// A pretended storage: objects in memory, and switches for everything a real
// one can do to an application.
type pretended struct {
	mu          sync.Mutex
	objects     map[string][]byte
	all         error                  // every call fails with this
	lists       map[string]error       // a listing of this prefix fails
	reads       map[string]error       // reading this object fails
	hold        chan struct{}          // while set, every call waits until it is closed
	read        map[string]int         // how often each object was read
	listed      int                    // how often anything was listed
	deletes     map[string]error       // deleting this object fails
	writesUnder map[string]error       // writing anything below this place fails
	landsUnder  map[string]error       // writing below this place stores the object and reports a failure all the same
	listedAt    map[string]int         // how often each place was listed
	after       func(what, key string) // called after every write and delete that was done
	wrote       []string               // every object written, in order
	deleted     []string               // every object deleted, in order
}

var _ farcast.StorageAPI = (*pretended)(nil)

func newPretended() *pretended {
	return &pretended{objects: map[string][]byte{}, lists: map[string]error{}, reads: map[string]error{}, read: map[string]int{},
		deletes: map[string]error{}, writesUnder: map[string]error{}, landsUnder: map[string]error{}, listedAt: map[string]int{}}
}

func (p *pretended) waitIfHeld(ctx context.Context) error {
	p.mu.Lock()
	hold := p.hold
	p.mu.Unlock()
	if hold == nil {
		return nil
	}
	select {
	case <-hold:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *pretended) Read(ctx context.Context, key string) ([]byte, error) {
	if err := p.waitIfHeld(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.read[key]++
	if p.all != nil {
		return nil, p.all
	}
	if err := p.reads[key]; err != nil {
		return nil, err
	}
	data, ok := p.objects[key]
	if !ok {
		return nil, farcast.ErrObjectNotFound
	}
	return bytes.Clone(data), nil
}

func (p *pretended) List(ctx context.Context, prefix string) ([]string, error) {
	if err := p.waitIfHeld(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listed++
	p.listedAt[strings.TrimPrefix(prefix, own)]++
	if p.all != nil {
		return nil, p.all
	}
	if err := p.lists[prefix]; err != nil {
		return nil, err
	}
	keys := []string{}
	for key := range p.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

func (p *pretended) Write(ctx context.Context, key string, data []byte) error {
	if err := p.waitIfHeld(ctx); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.all != nil {
		return p.all
	}
	for dir, err := range p.writesUnder {
		if strings.HasPrefix(key, dir) {
			return err
		}
	}
	p.objects[key] = bytes.Clone(data)
	p.wrote = append(p.wrote, strings.TrimPrefix(key, own))
	if p.after != nil {
		p.after("write", strings.TrimPrefix(key, own))
	}
	for dir, err := range p.landsUnder {
		if strings.HasPrefix(key, dir) {
			return err
		}
	}
	return nil
}

func (p *pretended) Delete(ctx context.Context, key string) error {
	if err := p.waitIfHeld(ctx); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.all != nil {
		return p.all
	}
	if err := p.deletes[key]; err != nil {
		return err
	}
	if _, ok := p.objects[key]; !ok {
		return farcast.ErrObjectNotFound
	}
	delete(p.objects, key)
	p.deleted = append(p.deleted, strings.TrimPrefix(key, own))
	if p.after != nil {
		p.after("delete", strings.TrimPrefix(key, own))
	}
	return nil
}

// landButFail makes every write below a place store its object and report a
// failure all the same, as when storage's answer comes too late.
func (p *pretended) landButFail(dir string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.landsUnder = map[string]error{}
		return
	}
	p.landsUnder[own+dir] = err
}

// timesListedAt returns how often a place was listed.
func (p *pretended) timesListedAt(dir string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listedAt[dir]
}

// failAnyWrite makes every write below a place fail. With no error it ends
// all such failures.
func (p *pretended) failAnyWrite(dir string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.writesUnder = map[string]error{}
		return
	}
	p.writesUnder[own+dir] = err
}

// written returns every object that was written, in order.
func (p *pretended) written() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.wrote...)
}

func (p *pretended) failDelete(key string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deletes[own+key] = err
}

// get returns an object's text, and whether it is there.
func (p *pretended) get(key string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, ok := p.objects[own+key]
	return string(data), ok
}

// under returns the names of the objects below a place, without that place.
func (p *pretended) under(dir string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	names := []string{}
	for key := range p.objects {
		if rest, ok := strings.CutPrefix(key, own+dir); ok {
			names = append(names, rest)
		}
	}
	sort.Strings(names)
	return names
}

// What the tests do to the storage, as the owner would by hand.

func (p *pretended) put(key, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.objects[own+key] = []byte(text)
}

func (p *pretended) remove(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.objects, own+key)
}

func (p *pretended) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all = err
}

func (p *pretended) failList(dir string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists[own+dir] = err
}

func (p *pretended) failRead(key string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reads[own+key] = err
}

func (p *pretended) timesRead(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.read[own+key]
}

func (p *pretended) timesListed() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listed
}

// show puts a post where a shown one lies, written as the board expects it.
func (p *pretended) show(title, id, name, words string) {
	p.put(boardfile.ShownDir+title+"/"+id, postText(title, id, name, words))
}

// postText writes a post's object. The time is noon of the post's day.
func postText(title, id, name, words string) string {
	n, _ := boardfile.ParsePostName(id)
	return "name: " + name + "\nmark: " + n.Mark + "\ntime: " + id[:10] + "T12:00:00Z\ntitle: " + title + "\n\n" + words + "\n"
}

// A clock the tests move by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// start is when every test begins: five past two in the afternoon, as in the
// design's own example.
var start = time.Date(2027, 2, 1, 14, 5, 0, 0, time.UTC)

// A small site, in the shape the builder writes: enough of a first page to
// cut the frame from, one more page, and the files beside them.
const firstPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>FarCast: a small site</title>
<meta name="description" content="A site for the tests.">
<meta name="color-scheme" content="dark">
<link rel="canonical" href="https://farcast.one/">
<link rel="stylesheet" href="/theme/golden-hour.css">
</head>
<body>
<header class="site-bar"><a class="brand" href="/">FarCast</a></header>
<main id="main">
<section class="section hero"><div class="pane"><h1>A small site</h1><svg><title>A drawing</title></svg></div></section>
</main>
<footer class="section site-foot"><p>The foot.</p></footer>
</body>
</html>
`

// The bar as the builder writes it around the board: the same, with the
// board marked as the part a reader is in.
const (
	plainBar = `<header class="site-bar"><a class="brand" href="/">FarCast</a></header>`
	boardBar = `<header class="site-bar"><a class="brand" href="/">FarCast</a><a href="/board/" aria-current="true">Conversations</a></header>`
)

// boardFrame is the file the builder writes for the board: the frame of a
// page, with the board marked in the bar and nothing in the page.
func boardFrame() string {
	head, _, _ := strings.Cut(firstPage, bodyOpen)
	_, foot, _ := strings.Cut(firstPage, bodyClose)
	page := head + bodyOpen + bodyClose + foot
	for old, new := range map[string]string{
		"<title>FarCast: a small site</title>": "<title>Conversations · FarCast</title>",
		`content="A site for the tests."`:      `content="What people say."`,
		`href="https://farcast.one/">`:         `href="https://farcast.one/board/">`,
		plainBar:                               boardBar,
	} {
		page = strings.Replace(page, old, new, 1)
	}
	return page
}

// smallSite makes the folder of finished pages, with the board's frame
// beside it, and returns the folder.
func smallSite(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "site")
	for name, text := range map[string]string{
		"index.html":            firstPage,
		"ideas/index.html":      strings.Replace(firstPage, "A small site", "Bring an idea", 2),
		"theme/golden-hour.css": "body { color: gold }\n",
		"favicon.svg":           `<svg xmlns="http://www.w3.org/2000/svg"/>`,
	} {
		write(t, filepath.Join(dir, name), text)
	}
	write(t, filepath.Join(root, frameName), boardFrame())
	return dir
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A site under test: the program, a pretended storage and a clock.
type world struct {
	t     *testing.T
	site  *server
	store *pretended
	clock *clock
}

// newWorld makes the site over the small pages and a pretended storage. A
// visitor waits for the look that their visit began for as long as it takes,
// so that a test sees its outcome and not a moment before it.
func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldOver(t, smallSite(t))
}

func newWorldOver(t *testing.T, dir string) *world {
	t.Helper()
	w := &world{t: t, store: newPretended(), clock: &clock{t: start}}
	site, err := newSite(dir, "", w.store, own, farcast.Log())
	if err != nil {
		t.Fatal(err)
	}
	site.clock, site.board.clock, site.board.wait = w.clock.now, w.clock.now, time.Minute
	// The board tidies its storage only where a test asks it to, so that
	// nothing is deleted behind a test's back.
	site.board.tidies = false
	w.site = site
	return w
}

// An answer is what a visitor got.
type answer struct {
	status int
	header http.Header
	body   string
}

func (w *world) ask(method, at string, header ...string) answer {
	w.t.Helper()
	req := httptest.NewRequest(method, at, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	w.site.ServeHTTP(rec, req)
	res := rec.Result()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return answer{status: res.StatusCode, header: res.Header, body: string(body)}
}

func (w *world) get(at string) answer {
	w.t.Helper()
	return w.ask(http.MethodGet, at)
}

// page gets a page and fails the test unless it came with the status.
func (w *world) page(at string, status int) string {
	w.t.Helper()
	a := w.get(at)
	if a.status != status {
		w.t.Fatalf("%s: status %d, want %d", at, a.status, status)
	}
	return a.body
}

// body is what stands between <main> and </main>: the page without the frame.
func body(t *testing.T, page string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, bodyOpen)
	inner, _, ok2 := strings.Cut(rest, bodyClose)
	if !ok || !ok2 {
		t.Fatalf("the page has no <main>:\n%s", page)
	}
	return inner
}

func has(t *testing.T, where, text string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(text, s) {
			t.Errorf("%s does not say %q", where, s)
		}
	}
}

func hasNot(t *testing.T, where, text string, no ...string) {
	t.Helper()
	// The number in a form is drawn at random, and now and then it spells a
	// short word. Nothing a test looks for stands in it.
	text = stampField.ReplaceAllString(text, "")
	for _, s := range no {
		if strings.Contains(text, s) {
			t.Errorf("%s says %q", where, s)
		}
	}
}

// The sentences that mean an empty board. No page may say them while the
// board does not know what is in its storage.
var empty = []string{nobodyHeading, nobodySentence}
