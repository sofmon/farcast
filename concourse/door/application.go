package door

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// answerWithin is how long the application may take to begin an answer.
	// Then the visitor gets FarCast's own page (ADR 0026 decision 11).
	answerWithin = 5 * time.Second

	// silentFor is how long an application may say nothing in the middle of an
	// answer. An answer that never ends holds one of the door's places, and a
	// few of them would close the site.
	silentFor = 60 * time.Second

	// mostHeaders is the most that the headers of an answer may take, and
	// mostLines how many lines they may have. Go needs some hundred bytes for
	// each line, however short it is.
	mostHeaders = 16 << 10
	mostLines   = 100
)

var (
	errNoAnswer = errors.New("the application gave no answer")
	errLines    = errors.New("the application's answer has too many headers")
)

// application is the container beside the door, in the same Pod.
//
// It is asked at the Pod's own address, never at 127.0.0.1. Applications listen
// there anyway, and one that trusts whoever comes from its own machine is not
// tricked into trusting a visitor.
type application struct {
	at        string // address and port
	within    time.Duration
	silent    time.Duration
	transport *http.Transport

	// call opens a connection to the application, always to the one address.
	call func(ctx context.Context, network, address string) (net.Conn, error)
}

func newApplication(at string) *application {
	a := &application{
		at:     at,
		within: answerWithin,
		silent: silentFor,
		call:   (&net.Dialer{Timeout: answerWithin}).DialContext,
	}
	a.transport = &http.Transport{
		// Always the one address, whatever the request says.
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, stop := whileAsked(ctx)
			defer stop()
			c, err := a.call(ctx, "tcp", at)
			if err != nil {
				return nil, err
			}
			small(c, saidAhead, toldAhead)
			// It ends at once and leaves nothing behind. Otherwise its port
			// stays taken for a minute, and a visitor who asks and cancels
			// 500 times a second uses up all the ports there are.
			if t, ok := c.(interface{ SetLinger(int) error }); ok {
				_ = t.SetLinger(0)
			}
			return &counted{Conn: c}, nil
		},
		// One connection for each request. An application that sends more
		// than it announced, a body for HEAD for example, leaves the rest
		// on the line, and the next visitor would get it as an answer. What
		// is in it can be the choice of the one before.
		DisableKeepAlives:      true,
		Proxy:                  nil, // and never one from the environment
		DisableCompression:     true,
		MaxResponseHeaderBytes: mostHeaders,
	}
	return a
}

// ask sends a visitor's request on and waits until the answer begins. The
// request is a new one, with nothing in it but what is copied here.
//
// The caller closes the answer's body, which also ends the request.
func (a *application) ask(r *http.Request, hostname string) (*http.Response, error) {
	ctx, cancel := context.WithCancel(r.Context())
	ctx = context.WithValue(ctx, asked{}, ctx)
	out := (&http.Request{
		Method: r.Method,
		URL: &url.URL{
			Scheme: "http", Host: a.at,
			Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery, ForceQuery: r.URL.ForceQuery,
		},
		Host: hostname,
		// Present and empty, or Go would give its own name.
		Header: http.Header{"User-Agent": nil, publicHeader: {"1"}},
	}).WithContext(ctx)
	if raw := r.URL.RawPath; raw != "" && raw != r.URL.EscapedPath() && !strings.HasPrefix(raw, "//") {
		// The path has a character in it that should have been written with a
		// percent sign, | for example, which browsers leave as it is. Go would
		// write the whole path anew, and turn %2F into a slash.
		out.URL.Opaque = raw
	}
	for _, name := range passedOn {
		if values := r.Header[name]; len(values) > 0 {
			out.Header[name] = values
		}
	}

	late := time.AfterFunc(a.within, cancel)
	resp, err := a.transport.RoundTrip(out)
	if err != nil {
		late.Stop()
		cancel()
		return nil, errNoAnswer
	}
	if !late.Stop() || resp.StatusCode < 200 {
		// Too late, or an answer that is not one: 101 would turn the connection
		// into something else.
		cancel()
		_ = resp.Body.Close()
		return nil, errNoAnswer
	}
	resp.Body = &talking{body: resp.Body, silent: a.silent, quiet: time.AfterFunc(a.silent, cancel), cancel: cancel}
	resp.Body.(*talking).quiet.Stop()
	return resp, nil
}

// asked is where a request keeps its own end for the call to the application.
type asked struct{}

// whileAsked makes a call to the application end with the request that it is for.
// Go lets it go on, for a later request that could use the connection. Here none
// can, and a visitor who asks and cancels thousands of times would leave as many
// calls behind when the application takes nobody in.
func whileAsked(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	request, ok := ctx.Value(asked{}).(context.Context)
	if !ok {
		return ctx, cancel
	}
	forget := context.AfterFunc(request, cancel)
	return ctx, func() { forget(); cancel() }
}

// counted is a connection to the application that ends when an answer has more
// than mostLines lines of headers. It has one answer in it, and perhaps some
// that announce it (1xx).
type counted struct {
	net.Conn

	lines    int
	start    []byte // of the head, enough to see 1xx
	inLine   bool   // the line has something in it
	finished bool   // the body has begun
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	for _, letter := range b[:n] {
		if c.finished {
			break
		}
		// Go takes any number of spaces before the status, so only the first
		// one counts here too.
		if len(c.start) < len("HTTP/1.1 1") && (letter != ' ' || !bytes.HasSuffix(c.start, []byte(" "))) {
			c.start = append(c.start, letter)
		}
		switch letter {
		case '\r':
		case '\n':
			if c.lines++; c.lines > mostLines {
				return 0, errLines
			}
			if !c.inLine {
				c.finished = !bytes.HasSuffix(c.start, []byte(" 1"))
				c.start = c.start[:0]
			}
			c.inLine = false
		default:
			c.inLine = true
		}
	}
	return n, err
}

// talking is an answer's body that ends when nothing comes for a while. The
// time counts only while somebody waits for the application, not while a visitor
// takes what it said.
type talking struct {
	body   io.ReadCloser
	silent time.Duration
	quiet  *time.Timer
	cancel context.CancelFunc
}

func (t *talking) Read(b []byte) (int, error) {
	t.quiet.Reset(t.silent)
	defer t.quiet.Stop()
	return t.body.Read(b)
}

func (t *talking) Close() error {
	t.quiet.Stop()
	t.cancel()
	return t.body.Close()
}
