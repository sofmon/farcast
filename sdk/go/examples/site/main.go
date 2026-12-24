// Command site serves the website of farcast.one, with its discussion board.
//
// It is one program for farcast.one and for every copy of it, and FarCast's
// sample application: a real site whose pages are plain files and whose
// conversations come out of locked storage. It uses the standard library and
// the SDK, and nothing else.
//
// It does three things (docs/design/discussion-board-design.md, section 7,
// steps 1 and 2):
//
//   - it serves the finished pages, as any web server would;
//   - it puts the conversations into the site's own frame, with no script;
//   - it keeps the board: it reads it from storage, and takes what visitors
//     write through one form. A post waits until its owner has read it, with
//     the helper beside this program, on their own machine.
//
// On a FarCast it needs no flag. On another machine:
//
//	go run ./examples/site -site ../../website/site -board /some/folder -listen 127.0.0.1:8080
//
// See README.md beside this file.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		farcast.Log().Error(ctx, "site stopped", "err", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("site", flag.ContinueOnError)
	// Every address, on the port a FarCast expects an application on. It is
	// above 1023, so the program needs no Linux capability to take it.
	listen := flags.String("listen", ":8080", "the address to listen on")
	dir := flags.String("site", "/site", "the folder of finished pages")
	frameFile := flags.String("frame", "", "the file the board's pages take their frame from (default: frame.html beside the folder of finished pages)")
	pretend := flags.String("board", "", "a folder that stands in for the FarCast's storage: the board is read from it and written to it")
	if err := flags.Parse(args); err != nil {
		return err
	}
	log := farcast.Log()

	store, prefix := boardStorage(ctx, *pretend, log)
	site, err := newSite(*dir, *frameFile, store, prefix, log)
	if err != nil {
		return err
	}
	go site.board.view(ctx) // read the board now, and not when the first visitor comes

	srv := &http.Server{
		Addr:              *listen,
		Handler:           site,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	log.Info(ctx, "site starting", "listen", *listen, "files", len(site.pages.files), "pretended_board", *pretend != "")

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Asked to stop, as at every update: finish what is being sent.
	end, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(end); err != nil {
		return err
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// frameName is the file the site's builder writes for the board: what it puts
// around a page of the site, with the board marked in the bar as the part a
// reader is in, and with nothing between <main> and </main>. It lies beside
// the folder of finished pages and not in it, so it is not served as a page.
const frameName = "frame.html"

// newSite reads the finished pages and the board's frame, and puts the board
// beside the pages. With no frame file named, it is the one beside the folder
// of pages.
func newSite(dir, frameFile string, store farcast.StorageAPI, prefix string, log farcast.Logger) (*server, error) {
	p, err := readPages(dir)
	if err != nil {
		return nil, err
	}
	// A page that is not there, anywhere else than on the board, stands in
	// the frame of the first page: that one marks no part of the bar.
	plain, err := cutFrame(string(p.files["/index.html"].body))
	if err != nil {
		return nil, err
	}
	if frameFile == "" {
		frameFile = filepath.Join(filepath.Dir(filepath.Clean(dir)), frameName)
	}
	raw, err := os.ReadFile(frameFile)
	if err != nil {
		return nil, fmt.Errorf("the board's frame cannot be read; the site's builder writes it as %s beside the folder of finished pages: %w", frameName, err)
	}
	f, err := cutFrame(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", frameFile, err)
	}
	if f.origin != plain.origin {
		return nil, fmt.Errorf("the board's frame gives %s as the site's address, and the first page %s", f.origin, plain.origin)
	}
	// The board's pages load one style more than the others: the form's.
	f.sheet = sheetAt
	stamps, err := newStamps(rand.Reader)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(sheet)
	s := &server{
		pages: p, frame: f, plain: plain, board: newBoard(store, prefix, log), clock: time.Now,
		random: rand.Reader, stamps: stamps, turn: make(chan struct{}, 1), queue: formQueue,
		sheet: file{body: sheet, kind: kinds[".css"], tag: `"` + hex.EncodeToString(sum[:8]) + `"`},
	}
	// Where the site says how to reach its owner, the form leads there. A
	// site without that page gets a form without the link.
	if _, ok := p.files[contactPage]; ok {
		s.contact = contactAt
	}
	return s, nil
}

// contactPage is the finished page that says how to reach the owner, and
// contactAt the place on it.
const (
	contactPage = "/about/index.html"
	contactAt   = "/about/#contact"
)

// boardStorage says where the board is kept: in a folder that stands in for
// storage, or in the FarCast's storage, below the application's own part of
// it, app/<namespace>/<app>/. An application names its objects in full, and
// the SDK says where its own begin.
func boardStorage(ctx context.Context, pretend string, log farcast.Logger) (farcast.StorageAPI, string) {
	if pretend != "" {
		return folder{dir: pretend}, ""
	}
	own, err := farcast.StoragePrefix()
	if err != nil {
		// The pages are served all the same. The board says that it is out of
		// reach, which is true, and the log says why.
		log.Error(ctx, "the board has no storage", "err", err.Error(), "hint", "to look at a board on a machine that is no FarCast, pass -board")
		return noStorage{}, ""
	}
	return farcast.Storage(), own
}

// noStorage stands in where the program does not know its own part of
// storage. It answers as storage that cannot be reached, which the board
// shows as such.
type noStorage struct{}

var _ farcast.StorageAPI = noStorage{}

func (noStorage) Read(context.Context, string) ([]byte, error) {
	return nil, farcast.ErrStorageUnavailable
}
func (noStorage) Write(context.Context, string, []byte) error { return farcast.ErrStorageUnavailable }
func (noStorage) List(context.Context, string) ([]string, error) {
	return nil, farcast.ErrStorageUnavailable
}
func (noStorage) Delete(context.Context, string) error { return farcast.ErrStorageUnavailable }
