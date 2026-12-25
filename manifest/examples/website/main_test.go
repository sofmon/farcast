package main

import (
	"bufio"
	"bytes"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

// lines is a log that the server and a test may hold at the same time.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func publicFiles(t *testing.T) fs.FS {
	t.Helper()
	files, err := fs.Sub(embedded, "public")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func website(t *testing.T) *site {
	t.Helper()
	s, err := newSite(publicFiles(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// start serves h on a free port until the test ends or the process gets
// SIGTERM. The channel gives what serve returned.
func start(t *testing.T, h http.Handler, wait time.Duration, out io.Writer) (addr string, ended <-chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	result, gone := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(gone)
		result <- serve(ln, h, wait, log.New(out, "", 0))
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-gone
	})
	return ln.Addr().String(), result
}

// client follows no redirect and keeps no connection, so each test sees the
// server's own answer and leaves nothing open behind it.
var client = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true, DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       10 * time.Second,
}

func ask(t *testing.T, method, address string, header http.Header, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(got)
}

// askRaw sends an address as it is written, which http.Client would clean.
func askRaw(t *testing.T, addr, target string) (*http.Response, string) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET "+target+" HTTP/1.1\r\nHost: site.example\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("%q: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(got)
}

// The program itself, and not one of its parts: it asks for an address with no
// host in it, which means every address of the container, and for the port
// FarCast expects of an application. It serves the pages there, and it stops
// within the time it is given, although a visitor is still sending.
func TestTheProgram(t *testing.T) {
	asked, opened := make(chan string, 1), make(chan string, 1)
	listen := func(network, address string) (net.Listener, error) {
		asked <- network + " " + address
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			opened <- ln.Addr().String()
		}
		return ln, err
	}
	ended := make(chan error, 1)
	go func() { ended <- run(listen, 50*time.Millisecond, log.New(io.Discard, "", 0)) }()

	var addr string
	select {
	case addr = <-opened:
	case err := <-ended:
		t.Fatalf("ended with %v before it listened", err)
	case <-time.After(10 * time.Second):
		t.Fatal("never asked for an address")
	}
	if got := <-asked; got != "tcp :8080" {
		t.Errorf("listens at %q, want port 8080 and no host", got)
	}

	// One page, and on the same connection a request whose text never comes.
	// The server would wait 10 seconds for it.
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: site.example\r\n\r\n"+
		"POST / HTTP/1.1\r\nHost: site.example\r\nContent-Length: 10\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	want, err := fs.ReadFile(publicFiles(t), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != http.StatusOK || string(body) != string(want) {
		t.Errorf("GET /: %s, %v and %d bytes, want 200 and the first page", resp.Status, err, len(body))
	}

	terminate(t)
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("ended with %v, want no error", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("still running 4 seconds after SIGTERM, with 50 milliseconds to finish")
	}
}

func TestPages(t *testing.T) {
	addr, _ := start(t, website(t), stopWait, io.Discard)
	for _, tc := range []struct{ path, file, contentType string }{
		{"/", "index.html", "text/html; charset=utf-8"},
		{"/index.html", "index.html", "text/html; charset=utf-8"},
		{"/guide/", "guide/index.html", "text/html; charset=utf-8"},
		{"/?page=2", "index.html", "text/html; charset=utf-8"},
		{"/style.css", "style.css", "text/css; charset=utf-8"},
		{"/pictures/hill.svg", "pictures/hill.svg", "image/svg+xml"},
	} {
		want, err := fs.ReadFile(publicFiles(t), tc.file)
		if err != nil {
			t.Fatal(err)
		}
		get, body := ask(t, http.MethodGet, "http://"+addr+tc.path, nil, "")
		if get.StatusCode != http.StatusOK || body != string(want) || get.Header.Get("Content-Type") != tc.contentType {
			t.Errorf("GET %s: %s, %s, %d bytes, want 200, %s, %d bytes", tc.path, get.Status, get.Header.Get("Content-Type"), len(body), tc.contentType, len(want))
		}
		head, body := ask(t, http.MethodHead, "http://"+addr+tc.path, nil, "")
		if head.StatusCode != http.StatusOK || body != "" || head.ContentLength != int64(len(want)) || head.Header.Get("Content-Type") != tc.contentType {
			t.Errorf("HEAD %s: %s, %s, length %d and %d bytes, want 200, %s, length %d and no body",
				tc.path, head.Status, head.Header.Get("Content-Type"), head.ContentLength, len(body), tc.contentType, len(want))
		}

		// A browser that has the page already gets a short answer.
		again, body := ask(t, http.MethodGet, "http://"+addr+tc.path, http.Header{"If-None-Match": {get.Header.Get("ETag")}}, "")
		if get.Header.Get("ETag") == "" || again.StatusCode != http.StatusNotModified || body != "" {
			t.Errorf("GET %s with its own tag: %s and %d bytes, want 304 and none", tc.path, again.Status, len(body))
		}
	}
}

func TestOnlyReading(t *testing.T) {
	addr, _ := start(t, website(t), stopWait, io.Discard)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace} {
		for _, p := range []string{"/", "/guide", "/nothing-here"} {
			resp, _ := ask(t, method, "http://"+addr+p, nil, "")
			if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s: %s, Allow %q, want 405 and GET, HEAD", method, p, resp.Status, resp.Header.Get("Allow"))
			}
		}
	}
	resp, _ := ask(t, http.MethodPost, "http://"+addr+"/", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, "text=hello")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a form sent to the first page: %s, want 405", resp.Status)
	}
}

// An address that is not a page gets the website's own page for that, and
// never a file from outside public/ or the list of a folder.
func TestNothingElseIsServed(t *testing.T) {
	missing, err := fs.ReadFile(publicFiles(t), "404.html")
	if err != nil {
		t.Fatal(err)
	}
	addr, _ := start(t, website(t), stopWait, io.Discard)
	for _, target := range []string{
		"/nothing-here", "/nothing-here.html", "/index.html/", "/GUIDE/", "/style.css/x",
		// Folders.
		"/pictures", "/pictures/", "/public", "/public/", "/public/index.html",
		// Ways out of public/, and back into it.
		"/../main.go", "/../../../../etc/passwd", "/guide/../../main.go", "/guide/../index.html", "/./index.html", "/guide/..",
		"/%2e%2e/main.go", "/..%2fmain.go", "/%2e%2e%2f%2e%2e%2fetc/passwd", "/..%5cmain.go", `/..\main.go`,
		"//index.html", "//guide", "//site.example/%2e%2e", "/main.go", "/farcast", "/index.html%00",
	} {
		resp, body := askRaw(t, addr, target)
		if resp.StatusCode != http.StatusNotFound || body != string(missing) || resp.Header.Get("Location") != "" {
			t.Errorf("GET %s: %s, Location %q, %q", target, resp.Status, resp.Header.Get("Location"), body)
		}
	}
	head, body := ask(t, http.MethodHead, "http://"+addr+"/nothing-here", nil, "")
	if head.StatusCode != http.StatusNotFound || body != "" {
		t.Errorf("HEAD of a missing page: %s and %d bytes, want 404 and none", head.Status, len(body))
	}
}

// The directory's address without its last slash leads to the one with it, and
// is written out in full with http. That is what the app's door has to repair
// on a published website (ADR 0026 decision 5).
func TestDirectoryWithoutItsLastSlash(t *testing.T) {
	addr, _ := start(t, website(t), stopWait, io.Discard)
	for address, want := range map[string]string{
		"/guide":     "http://" + addr + "/guide/",
		"/guide?a=b": "http://" + addr + "/guide/?a=b",
	} {
		resp, _ := ask(t, http.MethodGet, "http://"+addr+address, nil, "")
		if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != want {
			t.Errorf("GET %s: %s to %q, want 301 to %q", address, resp.Status, resp.Header.Get("Location"), want)
		}
		there, _ := ask(t, http.MethodGet, want, nil, "")
		if there.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %s, want 200", want, there.Status)
		}
	}
	// The name is the one the visitor used.
	if resp, _ := askRaw(t, addr, "/guide"); resp.Header.Get("Location") != "http://site.example/guide/" {
		t.Errorf("Location = %q, want the visitor's own hostname in it", resp.Header.Get("Location"))
	}
}

// The website marks nobody. Its answers set no cookie, and they are the same
// for two visitors who could not look more different.
func TestEveryVisitorGetsTheSame(t *testing.T) {
	addr, _ := start(t, website(t), stopWait, io.Discard)
	for _, p := range []string{"/", "/guide", "/guide/", "/style.css", "/nothing-here"} {
		one, body1 := ask(t, http.MethodGet, "http://"+addr+p, nil, "")
		two, body2 := ask(t, http.MethodGet, "http://"+addr+p, http.Header{
			"Cookie": {"id=1"}, "User-Agent": {"another browser"}, "Referer": {"https://example.org/"}, "Accept-Language": {"bg"},
		}, "")
		for _, resp := range []*http.Response{one, two} {
			if resp.Header.Get("Set-Cookie") != "" {
				t.Errorf("GET %s sets a cookie", p)
			}
			resp.Header.Del("Date")
		}
		if body1 != body2 || one.StatusCode != two.StatusCode || len(one.Header) != len(two.Header) || one.Header.Get("ETag") != two.Header.Get("ETag") {
			t.Errorf("GET %s differs for two visitors: %v and %v", p, one.Header, two.Header)
		}
	}
}

// The log says when the server began and when it stops, and nothing about
// anyone who came. Go's server writes the caller's address by itself when an
// answer fails, so one that fails is among the requests. The log of a container
// is whatever it prints, so nothing may be printed past the logger either.
func TestTheLogNamesNoVisitor(t *testing.T) {
	var ours, std lines
	printed, err := os.Create(filepath.Join(t.TempDir(), "printed"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	// Put back after the server has ended: start's own cleanup runs first.
	t.Cleanup(func() {
		os.Stdout, os.Stderr = stdout, stderr
		log.SetOutput(stderr)
		_ = printed.Close()
	})
	os.Stdout, os.Stderr = printed, printed
	log.SetOutput(&std)
	pages := website(t)
	addr, _ := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fails" {
			panic("this answer fails")
		}
		pages.ServeHTTP(w, r)
	}), stopWait, &ours)

	for _, p := range []string{"/", "/guide", "/a-page-that-a-visitor-asked-for?name=visitor"} {
		ask(t, http.MethodGet, "http://"+addr+p, http.Header{"User-Agent": {"a-visitors-browser"}}, "")
	}
	if resp, err := client.Get("http://" + addr + "/fails"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the failing answer did not fail, so this test shows nothing")
	}
	if got, want := ours.String(), "serving on "+addr+"\n"; got != want {
		t.Errorf("the log holds %q, want %q alone", got, want)
	}
	if got := std.String(); got != "" {
		t.Errorf("Go's own log holds %q, want nothing", got)
	}
	if got, err := os.ReadFile(printed.Name()); err != nil || len(got) != 0 {
		t.Errorf("printed past the log: %q, %v, want nothing", got, err)
	}
}

// terminate sends this process what Kubernetes sends the container. The server
// has answered a request by then, so it is listening for the signal: without
// that, the signal would end the test run itself.
func terminate(t *testing.T) {
	t.Helper()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

// On SIGTERM the server takes nobody new, finishes the answer that runs and
// ends without an error.
func TestStopsOnSIGTERM(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	addr, ended := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first half, ")
		_ = http.NewResponseController(w).Flush()
		close(started)
		<-finish
		_, _ = io.WriteString(w, "second half")
	}), 30*time.Second, io.Discard)

	answer := make(chan string, 1)
	go func() {
		resp, err := client.Get("http://" + addr + "/")
		if err != nil {
			answer <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			answer <- err.Error()
			return
		}
		answer <- string(body)
	}()
	<-started
	terminate(t)

	refused := false
	for deadline := time.Now().Add(5 * time.Second); !refused && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		conn, err := net.Dial("tcp", addr)
		if refused = err != nil; !refused {
			_ = conn.Close()
		}
	}
	if !refused {
		t.Error("still takes new connections after SIGTERM")
	}
	select {
	case err := <-ended:
		t.Fatalf("ended (%v) while an answer was still running", err)
	default:
	}

	close(finish)
	if got := <-answer; got != "first half, second half" {
		t.Errorf("the running answer arrived as %q", got)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("ended with %v, want no error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not end after its last answer")
	}
}

// A visitor who never finishes cannot keep the server, and its cost, running.
func TestStopsWithoutWaitingForEver(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	addr, ended := start(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-finish
	}), 50*time.Millisecond, io.Discard)
	defer close(finish)
	go func() {
		if resp, err := client.Get("http://" + addr + "/"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-started
	terminate(t)
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("ended with %v, want no error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running 5 seconds after SIGTERM")
	}
}

// If stopWait were longer than Kubernetes waits, the answers it protects would
// be cut anyway. A published application gets 45 seconds, 20 of which pass
// before SIGTERM (ADR 0026 decision 11), and any other gets the usual 30. That
// run obeys the time main hands it is TestTheProgram's part.
func TestStopsWithinAFewSeconds(t *testing.T) {
	if stopWait <= 0 || stopWait > 10*time.Second {
		t.Errorf("stopWait = %s, want a few seconds", stopWait)
	}
}

// The door lets a page load from its own hostname alone, so nothing here may
// name another one. Links are relative and every one of them leads somewhere,
// but for the one that shows what a missing page looks like.
func TestPagesNameNoOtherSite(t *testing.T) {
	var (
		link    = regexp.MustCompile(`(?i)\b(?:href|src|srcset|action|poster|data)\s*=\s*"([^"]*)"`)
		outside = regexp.MustCompile(`(?i)https?:|//[a-z]|@import|url\(|<script|<iframe|<form|javascript:|http-equiv`)
		// The name of the picture format, which no browser loads.
		xmlns = `xmlns="http://www.w3.org/2000/svg"`
	)
	files, pages := publicFiles(t), website(t)
	links := 0
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(body), xmlns, "")
		if found := outside.FindString(text); found != "" {
			t.Errorf("public/%s holds %q", name, found)
		}
		if path.Ext(name) != ".html" {
			return nil
		}
		base := &url.URL{Path: "/" + name}
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			links++
			to, err := url.Parse(m[1])
			if err != nil || to.IsAbs() || to.Host != "" || strings.HasPrefix(to.Path, "/") {
				t.Errorf("public/%s links to %q, want a relative address", name, m[1])
				continue
			}
			target := base.ResolveReference(to).Path
			if _, ok := pages.pages[target]; !ok && !pages.dirs[target] && m[1] != "nothing-here.html" {
				t.Errorf("public/%s links to %q, which is not there", name, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if links == 0 {
		t.Fatal("no page has a link, so this check checked nothing")
	}
}

// A kind of file the server cannot name stops it at the start, where whoever
// added the file sees it, and not at a visitor's browser.
func TestUnknownKindOfFile(t *testing.T) {
	_, err := newSite(fstest.MapFS{"index.html": {}, "notes.xyz": {}})
	if err == nil || !strings.Contains(err.Error(), "public/notes.xyz") {
		t.Errorf("got %v, want the file named", err)
	}
}
