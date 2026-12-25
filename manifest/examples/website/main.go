// Command website is the example website of ADR 0026: a few pages, and the
// smallest server that keeps every rule a public website has on FarCast. The
// rules are in manifest/docs/website.md.
//
// It uses Go's standard library alone, and it carries the pages inside the
// binary. So it reads no file while it runs, and an address can only ever name
// one of the pages it was built with.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"
)

const (
	// listenAddress names the port and no host, which means every address of
	// the container. FarCast expects each application on port 8080, and a
	// published one is called at the Pod's own address: a server that listens
	// on 127.0.0.1 only would never be reached.
	listenAddress = ":8080"

	// stopWait is how long running answers may take to finish after SIGTERM.
	stopWait = 5 * time.Second
)

//go:embed public
var embedded embed.FS

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)
	if err := run(net.Listen, stopWait, logger); err != nil {
		logger.Fatal(err)
	}
}

// run is the whole program. It is handed the way to listen, so that a test can
// see which address it asks for and need not open that port.
func run(listen func(network, address string) (net.Listener, error), wait time.Duration, logger *log.Logger) error {
	public, err := fs.Sub(embedded, "public")
	if err != nil {
		return err
	}
	pages, err := newSite(public)
	if err != nil {
		return err
	}
	ln, err := listen("tcp", listenAddress)
	if err != nil {
		return err
	}
	return serve(ln, pages, wait, logger)
}

// serve answers on ln until the process gets SIGTERM. Then it takes no new
// connection, lets running answers finish for at most wait, and returns.
func serve(ln net.Listener, h http.Handler, wait time.Duration, logger *log.Logger) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(stop)

	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		// The server writes a line with the caller's address when something
		// goes wrong on a connection. This website keeps no visitor's data,
		// and its log is no exception.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.Printf("serving on %s", ln.Addr())

	select {
	case err := <-served:
		return err
	case <-stop:
	}
	logger.Print("stopping")
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		// Someone is still reading. They are cut off, or the container would
		// run, and cost money, for as long as they like.
		return srv.Close()
	}
	return nil
}

// contentTypes are the kinds of file this website has. The list is written out
// because Go would otherwise ask the system, and a small image has no such
// table to ask.
var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
}

// page is one file under public/.
type page struct {
	body        []byte
	contentType string
	tag         string
}

// site is the whole website, by address. An address that is not in it does not
// exist: there is no path to clean, and no folder to list.
type site struct {
	pages map[string]page // "/", "/index.html", "/guide/", "/style.css"
	dirs  map[string]bool // "/guide", which has a page only as "/guide/"
}

func newSite(files fs.FS) (*site, error) {
	s := &site{pages: map[string]page{}, dirs: map[string]bool{}}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		contentType, ok := contentTypes[path.Ext(name)]
		if !ok {
			return fmt.Errorf("public/%s: this server does not know files that end in %q; add the kind to contentTypes in main.go", name, path.Ext(name))
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		// The tag comes from the content alone, so it is the same for every
		// visitor and changes only with the page.
		sum := sha256.Sum256(body)
		p := page{body: body, contentType: contentType, tag: `"` + hex.EncodeToString(sum[:16]) + `"`}
		s.pages["/"+name] = p
		if dir, file := path.Split("/" + name); file == "index.html" {
			s.pages[dir] = p
			if dir != "/" {
				s.dirs[strings.TrimSuffix(dir, "/")] = true
			}
		}
		return nil
	})
	return s, err
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A browser may keep a page, and asks each time whether it is still the
	// same. The page's tag makes that answer a short one.
	w.Header().Set("Cache-Control", "no-cache")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "This website is only for reading.", http.StatusMethodNotAllowed)
		return
	}
	if p, ok := s.pages[r.URL.Path]; ok {
		w.Header().Set("Content-Type", p.contentType)
		w.Header().Set("ETag", p.tag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(p.body))
		return
	}
	if s.dirs[r.URL.Path] {
		http.Redirect(w, r, withLastSlash(r), http.StatusMovedPermanently)
		return
	}
	missing := s.pages["/404.html"]
	w.Header().Set("Content-Type", missing.contentType)
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(missing.body)
}

// withLastSlash is where a directory's address without its last slash leads.
//
// The relative address "/guide/" would do. This one is written out in full, as
// common web servers do it, and it says http because that is all this server
// speaks. On a published website that would lead a visitor away from https, so
// the app's door repairs it (ADR 0026 decision 5), and this example has one
// such address so that the repair can be tested.
func withLastSlash(r *http.Request) string {
	target := "http://" + r.Host + r.URL.Path + "/"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	return target
}
