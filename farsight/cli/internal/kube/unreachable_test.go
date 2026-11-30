package kube

// The cluster API path's classifier of a call that fails to send, or whose
// answer cannot be read (unreachable, transport.go: send after hc.Do,
// readCapped, and StreamLog's read loop), keeps only the words Go's network
// stack wrote from nothing the server sent (ownWords). When net/http cannot
// parse an answer it describes it in the server's own bytes: a malformed
// status line (net/http response.go, "malformed HTTP status code %q"), a
// malformed header line (net/textproto, "malformed MIME header: missing
// colon: %q"), an unparsable redirect Location (net/http client.go, "failed
// to parse Location header %q"), an HTTP/2 GOAWAY's debug data, a chunked
// body's trailer. Those bytes may echo the request, which carries the bearer,
// so neither those words nor the error carrying them, nor the *url.Error, is
// kept. A redirect whose Location does not parse is the 3xx itself, an
// APIError (apiTransport's dropUnparsableLocation).

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tkube "github.com/sofmon/farcast/technocore/kube"
)

// leakBearer is the token the wire rows' clients carry, and so the bearer
// each malformed answer echoes. It has no space, so a status line that is the
// echoed Authorization value puts the whole token in the status code's place,
// which is the part net/http quotes.
const leakBearer = "LEAK-BEARER-" + fedHexID

// leakPlanted is a server's bytes as a malformed answer may carry them: the
// request's Authorization header and every planted marker.
const leakPlanted = "Bearer " + leakBearer + " " + fedPlanted

// leakMarkers are the planted values no error of a tree may carry.
var leakMarkers = append([]string{leakBearer}, fedMarkers...)

// cliSentinels are the sentinels farcast's clusterKind and its callers ask
// errors.Is about, by name.
var cliSentinels = map[string]error{
	"ErrUnreachable":           ErrUnreachable,
	"ErrTokenRefused":          ErrTokenRefused,
	"ErrUnreadable":            ErrUnreadable,
	"ErrCredentialInvalid":     ErrCredentialInvalid,
	"ErrEndpointRefused":       ErrEndpointRefused,
	"ErrUnsafeEnvironment":     ErrUnsafeEnvironment,
	"ErrIAMRefused":            ErrIAMRefused,
	"ErrTimedOut":              ErrTimedOut,
	"ErrRolloutStalled":        ErrRolloutStalled,
	"ErrRefusedDocument":       ErrRefusedDocument,
	"tkube.ErrUnauthorized":    tkube.ErrUnauthorized,
	"tkube.ErrForbidden":       tkube.ErrForbidden,
	"tkube.ErrNotFound":        tkube.ErrNotFound,
	"tkube.ErrConflict":        tkube.ErrConflict,
	"context.DeadlineExceeded": context.DeadlineExceeded,
	"context.Canceled":         context.Canceled,
}

// onlySentinels fails t unless err is exactly the named cliSentinels.
func onlySentinels(t *testing.T, name string, err error, want ...string) {
	t.Helper()
	for s, target := range cliSentinels {
		wanted := false
		for _, w := range want {
			wanted = wanted || w == s
		}
		if errors.Is(err, target) != wanted {
			t.Errorf("%s: errors.Is(err, %s) = %v, want %v: %v", name, s, !wanted, wanted, err)
		}
	}
}

// leakFree fails t when err's tree holds a *url.Error, or an error whose text
// carries one of markers.
func leakFree(t *testing.T, name string, err error, markers ...string) {
	t.Helper()
	if errors.As(err, new(*url.Error)) {
		t.Errorf("%s: a *url.Error is in the tree: %v", name, err)
	}
	for _, e := range fedErrorTree(err) {
		if m := containsAnyOf(e.Error(), markers...); m != "" {
			t.Errorf("%s: the error tree carries %q: %v", name, m, e)
		}
	}
}

// goAwayShaped is an HTTP/2 GOAWAY's error as net/http's HTTP/2 client words
// it (go1.27.4 src/net/http/internal/http2/transport.go, GoAwayError.Error),
// with its debug data, which is the server's: the type itself is internal.
type goAwayShaped struct{ debug string }

func (e goAwayShaped) Error() string {
	return fmt.Sprintf("http2: server sent GOAWAY and closed the connection; LastStreamID=%v, ErrCode=%v, debug=%q", 1, "PROTOCOL_ERROR", e.debug)
}

// The inner errors the white-box rows give unreachable and ownWords.
var (
	leakDialErr = &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 6443},
		Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	leakLocalAlert    = &net.OpError{Op: "local error", Err: errors.New("tls: bad record MAC")}
	leakCertErr       = &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}
	leakAlert         = &net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}
	errLeakStatusLine = fmt.Errorf("net/http: HTTP/1.x transport connection broken: %w",
		fmt.Errorf("malformed HTTP status code %q", leakPlanted))
	errLeakHeaderLine = fmt.Errorf("net/http: HTTP/1.x transport connection broken: %w",
		textproto.ProtocolError(fmt.Sprintf("malformed MIME header: missing colon: %q", leakPlanted)))
	errLeakLocation = fmt.Errorf("failed to parse Location header %q: %v", "http://["+leakPlanted, errors.New("missing ']' in host"))
	leakTrailer     = textproto.ProtocolError(fmt.Sprintf("malformed MIME header: missing colon: %q", leakPlanted))
)

// ownWordsRows are ownWords' rows: an inner error (a *url.Error's Err, or a
// body read's own error), its words and the cause kept with them.
func ownWordsRows() []struct {
	name  string
	inner error
	words string
	cause error
} {
	return []struct {
		name  string
		inner error
		words string
		cause error
	}{
		// An answer net/http could not parse: Go quotes the server's bytes.
		{"a malformed status line", errLeakStatusLine, "no readable answer", nil},
		{"a malformed header line", errLeakHeaderLine, "no readable answer", nil},
		{"an unparsable Location", errLeakLocation, "no readable answer", nil},
		{"an HTTP/2 GOAWAY's debug data", goAwayShaped{debug: leakPlanted}, "no readable answer", nil},
		{"a chunked body's trailer", leakTrailer, "no readable answer", nil},
		{"a chunk length Go words itself", errors.New("invalid byte in chunk length"), "no readable answer", nil},
		{"a server alert out of its shape", &net.OpError{Op: "remote error", Err: errors.New("tls: " + leakPlanted)}, "no readable answer", nil},
		// A remote alert with no inner error has no words to keep, and its
		// own Error would dereference the nil.
		{"a server alert with no words", &net.OpError{Op: "remote error"}, "no readable answer", nil},
		// Go's own network words, which name an address, never a header.
		{"a dial failure", leakDialErr, "dial tcp 127.0.0.1:6443: connect: connection refused", leakDialErr},
		{"crypto/tls's own alert", leakLocalAlert, "local error: tls: bad record MAC", leakLocalAlert},
		{"a chain the cluster CA did not issue", leakCertErr,
			"tls: failed to verify certificate: x509: certificate signed by unknown authority", leakCertErr},
		{"a record that is not TLS", tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"},
			"tls: first record does not look like a TLS handshake", nil},
		{"a context canceled", fmt.Errorf("net/http: request canceled: %w", context.Canceled), "context canceled", context.Canceled},
		{"net/http's header timeout", fedTimeout{text: "net/http: timeout awaiting response headers", deadline: true},
			"context deadline exceeded", context.DeadlineExceeded},
		{"a timeout that is no context's", fedTimeout{text: "i/o timeout " + leakPlanted}, "timed out", nil},
		// A timeout another error wraps is still a timeout. As a *url.Error's
		// Err it is found only because unreachable unwraps the *url.Error
		// first: the *url.Error is a net.Error itself, whose Timeout asks its
		// Err alone, and the wrapper has no Timeout.
		{"a timeout another error wraps", fmt.Errorf("http2: client connection lost: %w", fedTimeout{text: "i/o timeout " + leakPlanted}),
			"timed out", nil},
		{"an answer cut short", fmt.Errorf("net/http: HTTP/1.x transport connection broken: %w", io.ErrUnexpectedEOF),
			"unexpected EOF", io.ErrUnexpectedEOF},
		{"a connection closed before an answer", io.EOF, "EOF", io.EOF},
		{"a server alert in its shape", leakAlert, "remote error: tls: bad certificate", leakAlert},
	}
}

// TestOwnWords pins ownWords' words and cause for each kind of inner error,
// and that the 2LO mint's tokenError words the same error the same way, so
// the cluster API and the token endpoint keep the same words.
func TestOwnWords(t *testing.T) {
	for _, row := range ownWordsRows() {
		t.Run(row.name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("ownWords or tokenError panicked: %v", p)
				}
			}()
			words, cause := ownWords(row.inner)
			if words != row.words || cause != row.cause {
				t.Errorf("ownWords = %q, %v; want %q, %v", words, cause, row.words, row.cause)
			}
			if containsAnyOf(words, leakMarkers...) != "" {
				t.Errorf("ownWords carries a planted value: %q", words)
			}
			tokErr := tokenError(&url.Error{Op: "Post", URL: GoogleTokenURL, Err: row.inner}, googleDomain)
			if want := fmt.Sprintf(msgTokenUnreachable, googleDomain, row.words); tokErr.Error() != want {
				t.Errorf("tokenError = %q, want %q", tokErr, want)
			}
			noNilInTree(t, row.name, tokErr)
		})
	}
}

// noNilInTree fails t when an Unwrap() []error of err's tree holds a nil.
func noNilInTree(t *testing.T, name string, err error) {
	t.Helper()
	for _, e := range fedErrorTree(err) {
		if u, ok := e.(interface{ Unwrap() []error }); ok {
			for i, x := range u.Unwrap() {
				if x == nil {
					t.Errorf("%s: %T's Unwrap()[%d] is nil: %v", name, e, i, e)
				}
			}
		}
	}
}

// TestUnreachableKeepsOnlyGosOwnWords pins unreachable's whole text, its
// sentinel and its cause, and that no error of its tree is a *url.Error,
// carries a planted value or unwraps to a nil, for each kind of failure:
// every row of ownWords as a *url.Error's Err (hc.Do's failure, whose URL
// here carries a marker), a body read's own error (readCapped's and
// StreamLog's), a *url.Error with no Err, the attempt's deadline passing, and
// the caller's context ending. A timeout ownWords words "timed out" with no
// cause is context.DeadlineExceeded's to unreachable, so cli reads it as a
// timeout.
func TestUnreachableKeepsOnlyGosOwnWords(t *testing.T) {
	cl := call{method: http.MethodGet, path: "/api/v1/namespaces"}
	const prefix = "kube: GET /api/v1/namespaces: the API server could not be reached: "
	const within = 30 * time.Second
	open := t.Context()
	passed, cancelPassed := context.WithDeadline(open, time.Now().Add(-time.Second))
	defer cancelPassed()
	ended, end := context.WithCancel(open)
	end()
	urlErr := func(inner error) error {
		return &url.Error{Op: "Get", URL: "https://127.0.0.1:6443/api/v1/namespaces?" + fedSecretMarker, Err: inner}
	}

	type row struct {
		name      string
		ctx, actx context.Context
		err       error
		want      string // the whole text
		cause     error  // the wireError's cause; nil is none
		as        any    // a pointer errors.As must fill, or nil
	}
	var rows []row
	for _, r := range ownWordsRows() {
		cause := r.cause
		if r.words == msgTimedOut && cause == nil {
			cause = context.DeadlineExceeded
		}
		rows = append(rows,
			row{"hc.Do: " + r.name, open, open, urlErr(r.inner), prefix + r.words, cause, nil},
			row{"a body read: " + r.name, open, open, r.inner, prefix + r.words, cause, nil})
	}
	rows = append(rows,
		row{"hc.Do: a dial failure, kept as itself", open, open, urlErr(leakDialErr),
			prefix + "dial tcp 127.0.0.1:6443: connect: connection refused", leakDialErr, new(*net.OpError)},
		row{"hc.Do: a server alert in its shape, kept as itself", open, open, urlErr(leakAlert),
			prefix + "remote error: tls: bad certificate", leakAlert, new(*net.OpError)},
		row{"hc.Do: a chain the cluster CA did not issue, kept as itself", open, open, urlErr(leakCertErr),
			prefix + "tls: failed to verify certificate: x509: certificate signed by unknown authority", leakCertErr,
			new(*tls.CertificateVerificationError)},
		// The old code read ue.Err.Error() here, a nil dereference.
		row{"a *url.Error with no Err", open, open, &url.Error{Op: "Get", URL: "https://127.0.0.1:6443/?" + fedSecretMarker},
			prefix + "no readable answer", nil, nil},
		row{"the attempt's deadline passed", open, passed, urlErr(context.DeadlineExceeded),
			prefix + "no answer within 30s", context.DeadlineExceeded, nil},
		// The deadline's cause is context.DeadlineExceeded whatever the
		// transport said, so cli's clusterKind reads it as a timeout and no
		// quoted answer rides along.
		row{"the attempt's deadline passed as an answer failed to parse", open, passed, urlErr(errLeakStatusLine),
			prefix + "no answer within 30s", context.DeadlineExceeded, nil},
	)

	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("unreachable panicked: %v", p)
				}
			}()
			err := unreachable(r.ctx, r.actx, within, cl, r.err)
			if err == nil {
				t.Fatalf("unreachable = nil, want %q", r.want)
			}
			if err.Error() != r.want {
				t.Errorf("unreachable = %q, want %q", err, r.want)
			}
			we, ok := err.(*wireError)
			if !ok {
				t.Fatalf("unreachable is %T, not *wireError", err)
			}
			if we.sentinel != ErrUnreachable || we.cause != r.cause {
				t.Errorf("sentinel %v, cause %v; want ErrUnreachable and %v", we.sentinel, we.cause, r.cause)
			}
			want := []string{"ErrUnreachable"}
			switch r.cause {
			case context.DeadlineExceeded:
				want = append(want, "context.DeadlineExceeded")
			case context.Canceled:
				want = append(want, "context.Canceled")
			}
			onlySentinels(t, r.name, err, want...)
			if r.as != nil && !errors.As(err, r.as) {
				t.Errorf("errors.As(err, %T) is false", r.as)
			}
			leakFree(t, r.name, err, leakMarkers...)
			noNilInTree(t, r.name, err)
		})
	}

	// The caller's own context ending is that context's error, not
	// ErrUnreachable, and carries nothing of the failure.
	err := unreachable(ended, ended, within, cl, urlErr(errLeakStatusLine))
	if want := "kube: GET /api/v1/namespaces: context canceled"; err.Error() != want {
		t.Errorf("the caller's context ended: %q, want %q", err, want)
	}
	onlySentinels(t, "the caller's context ended", err, "context.Canceled")
	leakFree(t, "the caller's context ended", err, leakMarkers...)

	// The caller's own deadline passing is that context's error too. The
	// attempt's context, derived from the caller's as send derives it, has
	// passed its deadline with it, so the caller's context is asked first:
	// asked the other way round, this would be ErrUnreachable, "no answer
	// within 30s".
	attempt, cancelAttempt := context.WithTimeout(passed, within)
	defer cancelAttempt()
	err = unreachable(passed, attempt, within, cl, urlErr(errLeakStatusLine))
	if want := "kube: GET /api/v1/namespaces: context deadline exceeded"; err.Error() != want {
		t.Errorf("the caller's deadline passed: %q, want %q", err, want)
	}
	onlySentinels(t, "the caller's deadline passed", err, "context.DeadlineExceeded")
	leakFree(t, "the caller's deadline passed", err, leakMarkers...)
}

// echoCluster is a loopback API server with its own CA, on 127.0.0.1, and a
// client of it built by New with a service-account key: its /token mints
// leakBearer, and every other request is answered by api. seen is the
// Authorization header the last API request carried.
type echoCluster struct {
	c    *Client
	mu   sync.Mutex
	auth string
}

func (e *echoCluster) seen() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.auth
}

func newEchoCluster(t *testing.T, api http.HandlerFunc) *echoCluster {
	t.Helper()
	e := &echoCluster{}
	srv := quietTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"`+leakBearer+`","token_type":"Bearer","expires_in":3600}`)
			return
		}
		e.mu.Lock()
		e.auth = r.Header.Get("Authorization")
		e.mu.Unlock()
		api(w, r)
	}))
	ep, err := ParseEndpoint(srv.Listener.Addr().String(), "", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	if e.c, err = New(Config{Endpoint: ep, Credential: loopbackCredential(t), Identity: Writer}); err != nil {
		t.Fatal(err)
	}
	return e
}

// echoAnswer answers every request with raw(auth), auth being the request's
// own Authorization header value, written to the connection as it is.
func echoAnswer(raw func(auth string) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawAnswer(raw(r.Header.Get("Authorization")))(w, r)
	}
}

// chunkOf is s as one chunk of a chunked body.
func chunkOf(s string) string { return fmt.Sprintf("%x\r\n%s\r\n", len(s), s) }

// TestAnAnswerNetHTTPCannotParseNeverCarriesTheBearer: through a real client,
// against a server trusted by the endpoint's CA whose malformed answer echoes
// the request's own Authorization header, the bearer is in no error of the
// tree. Each echo is checked against the header the server saw, so the
// bearer itself is what would have leaked.
//
// Without the fix (the old unreachable, which kept ue.Err.Error() as its
// words and the whole *url.Error as its cause), the status line, header line
// and trailer rows carry the bearer in the error's text; and the header
// timeout keeps "net/http: timeout awaiting response headers". Without
// apiTransport's dropUnparsableLocation, the Location row is unreachable,
// quoting the header, and not the 302. The cut-short body keeps its words
// either way, and so does the dial, whose only failure without the fix is
// the *url.Error left in its tree.
//
// The two chunk-length rows pin wording alone: Go words a chunk-size line
// that is not hex in fixed text, "invalid byte in chunk length", which can
// quote nothing, and the fix words it "no readable answer" like every other
// answer net/http could not parse. They cannot see a leak. The HTTP/2 rows
// are TestAnHTTP2AnswerNetHTTPCannotParseNeverCarriesTheBearer's.
func TestAnAnswerNetHTTPCannotParseNeverCarriesTheBearer(t *testing.T) {
	const (
		list    = "kube: GET /api/v1/namespaces: "
		logPath = "kube: GET /api/v1/namespaces/a/pods/p/log: "
		down    = "the API server could not be reached: "
		ok200   = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
		chunked = "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nTransfer-Encoding: chunked\r\n\r\n"
	)
	listNamespaces := func(c *Client) (string, error) {
		_, err := c.ListNamespaces(t.Context(), "")
		return "", err
	}
	streamLog := func(follow bool) func(c *Client) (string, error) {
		return func(c *Client) (string, error) {
			var b strings.Builder
			err := c.StreamLog(t.Context(), "a", "p", LogOptions{Container: "c", TailLines: -1, Follow: follow}, &b)
			return b.String(), err
		}
	}
	for _, row := range []struct {
		name     string
		raw      func(auth string) string
		read     func(c *Client) (string, error)
		want     string   // the whole text
		written  string   // what a log read wrote before the failure
		kept     error    // a cause errors.Is must find, or nil
		sentinel []string // the cliSentinels the error is
	}{
		{"a malformed status line", func(auth string) string { return auth + "\r\n\r\n" },
			listNamespaces, list + down + "no readable answer", "", nil, []string{"ErrUnreachable"}},
		{"a malformed header line", func(auth string) string { return ok200 + auth + "\r\nContent-Length: 0\r\n\r\n" },
			listNamespaces, list + down + "no readable answer", "", nil, []string{"ErrUnreachable"}},
		{"an unparsable Location", func(auth string) string {
			return "HTTP/1.1 302 Found\r\nLocation: http://[" + auth + "\r\nContent-Length: 0\r\n\r\n"
		}, listNamespaces, list + "302 Found", "", nil, nil},
		{"a trailer after the body (readCapped)", func(auth string) string {
			return "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n" +
				chunkOf(`{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`) + "0\r\n" + auth + "\r\n\r\n"
		}, listNamespaces, list + down + "no readable answer", "", nil, []string{"ErrUnreachable"}},
		// Passes without the fix too: io.ErrUnexpectedEOF is Go's own word.
		{"a body cut short (readCapped)", func(auth string) string {
			return ok200 + "Content-Length: 4096\r\n\r\n" + `{"kind":"` + auth
		}, listNamespaces, list + down + "unexpected EOF", "", io.ErrUnexpectedEOF, []string{"ErrUnreachable"}},
		// Wording rows: the chunk-size line is the echo, which Go never quotes.
		{"a log whose chunk length is not hex", func(auth string) string {
			return chunked + chunkOf("line one\n") + auth + "\r\n\r\n"
		}, streamLog(false), logPath + down + "no readable answer", "line one\n", nil, []string{"ErrUnreachable"}},
		{"a followed log whose chunk length is not hex", func(auth string) string {
			return chunked + chunkOf("line one\n") + auth + "\r\n\r\n"
		}, streamLog(true), logPath + down + "no readable answer", "line one\n", nil, []string{"ErrUnreachable"}},
		{"a log whose trailer quotes the bearer", func(auth string) string {
			return chunked + chunkOf("line one\n") + "0\r\n" + auth + "\r\n\r\n"
		}, streamLog(false), logPath + down + "no readable answer", "line one\n", nil, []string{"ErrUnreachable"}},
		{"a followed log whose trailer quotes the bearer", func(auth string) string {
			return chunked + chunkOf("line one\n") + "0\r\n" + auth + "\r\n\r\n"
		}, streamLog(true), logPath + down + "no readable answer", "line one\n", nil, []string{"ErrUnreachable"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			e := newEchoCluster(t, echoAnswer(row.raw))
			written, err := row.read(e.c)
			if got := e.seen(); got != "Bearer "+leakBearer {
				t.Fatalf("the server saw Authorization %q; the echo is not the bearer", got)
			}
			if err == nil {
				t.Fatalf("err = nil, want %q", row.want)
			}
			if err.Error() != row.want {
				t.Errorf("err = %q, want %q", err, row.want)
			}
			if written != row.written {
				t.Errorf("the log read wrote %q, want %q", written, row.written)
			}
			if row.kept != nil && !errors.Is(err, row.kept) {
				t.Errorf("errors.Is(err, %v) is false", row.kept)
			}
			onlySentinels(t, row.name, err, row.sentinel...)
			leakFree(t, row.name, err, leakMarkers...)
			if row.sentinel == nil {
				// A redirect whose Location does not parse is the 3xx itself.
				var ae *APIError
				if !errors.As(err, &ae) || ae.Status.Code != http.StatusFound || ae.KubernetesStatus {
					t.Errorf("err = %#v, want an APIError with code 302 and no Status", err)
				}
			}
		})
	}

	// HTTP/1.1's header timeout is a context deadline in Go's own words, so
	// it stays a timeout to cli's clusterKind. Without the fix its words are
	// net/http's "timeout awaiting response headers"; it is a deadline
	// either way. HTTP/2's, which is no context's, is
	// TestAnHTTP2AnswerNetHTTPCannotParseNeverCarriesTheBearer's.
	t.Run("an answer whose headers never come", func(t *testing.T) {
		e := newEchoCluster(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		SetResponseHeaderTimeout(e.c, 100*time.Millisecond)
		_, err := e.c.ListNamespaces(t.Context(), "")
		if err == nil {
			t.Fatal("err = nil; the headers never came")
		}
		if want := list + down + "context deadline exceeded"; err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
		onlySentinels(t, "a header timeout", err, "ErrUnreachable", "context.DeadlineExceeded")
		leakFree(t, "a header timeout", err, leakMarkers...)
	})

	// A dial to a closed loopback port keeps Go's dial words and the
	// *net.OpError, with or without the fix; without it the *url.Error,
	// which names the request's URL, is in the tree too.
	t.Run("a dial to a closed port", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		ep, err := ParseEndpoint(addr, "", testCAPEM())
		if err != nil {
			t.Fatal(err)
		}
		c, err := newClient(Config{Endpoint: ep, Credential: Credential{Email: loopbackEmail}, Identity: Writer}, staticMint(leakBearer))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.ListNamespaces(t.Context(), "")
		if err == nil {
			t.Fatalf("err = nil; %s is closed", addr)
		}
		if want := list + down + "dial tcp " + addr + ": connect: connection refused"; err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
		if !errors.As(err, new(*net.OpError)) {
			t.Errorf("the dial's *net.OpError is not the cause: %v", err)
		}
		onlySentinels(t, "a dial", err, "ErrUnreachable")
		leakFree(t, "a dial", err, leakMarkers...)
	})
}

// TestEveryRedirectWhoseLocationDoesNotParseIsItsOwnStatus: http.Client
// parses Location for 301, 302, 303, 307 and 308 (go1.27.4
// src/net/http/client.go, redirectBehavior), so each of them, with a
// Location that echoes the bearer and does not parse, is the 3xx itself, an
// APIError with that code and no Status, never ErrUnreachable quoting the
// header.
func TestEveryRedirectWhoseLocationDoesNotParseIsItsOwnStatus(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		name := strconv.Itoa(code)
		t.Run(name, func(t *testing.T) {
			e := newEchoCluster(t, echoAnswer(func(auth string) string {
				return fmt.Sprintf("HTTP/1.1 %d %s\r\nLocation: http://[%s\r\nContent-Length: 0\r\n\r\n", code, http.StatusText(code), auth)
			}))
			_, err := e.c.ListNamespaces(t.Context(), "")
			if got := e.seen(); got != "Bearer "+leakBearer {
				t.Fatalf("the server saw Authorization %q; the echo is not the bearer", got)
			}
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status.Code != code || ae.KubernetesStatus {
				t.Errorf("err = %v, want an APIError with code %d and no Status", err, code)
			}
			if want := fmt.Sprintf("kube: GET /api/v1/namespaces: %d %s", code, http.StatusText(code)); err == nil || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
			onlySentinels(t, name, err)
			leakFree(t, name, err, leakMarkers...)
		})
	}
}

// TestDropUnparsableLocationOnlyTouchesARedirect pins dropUnparsableLocation's
// contract: the header goes only from a 3xx whose Location does not parse
// against the request's URL; a Location that parses, and any other status's,
// stays.
func TestDropUnparsableLocationOnlyTouchesARedirect(t *testing.T) {
	u, err := url.Parse("https://127.0.0.1:6443/api/v1/namespaces")
	if err != nil {
		t.Fatal(err)
	}
	const bad = "http://[x"
	for _, c := range []struct {
		code    int
		loc     string
		dropped bool
	}{
		{200, bad, false}, {299, bad, false},
		{300, bad, true}, {301, bad, true}, {302, bad, true}, {303, bad, true},
		{307, bad, true}, {308, bad, true}, {399, bad, true},
		{400, bad, false}, {500, bad, false},
		{302, "/elsewhere", false}, {308, "https://example.invalid/x", false},
	} {
		resp := &http.Response{StatusCode: c.code, Header: http.Header{"Location": {c.loc}}}
		dropUnparsableLocation(u, resp)
		if got := resp.Header.Get("Location") == ""; got != c.dropped {
			t.Errorf("%d %q: dropped = %v, want %v", c.code, c.loc, got, c.dropped)
		}
	}
}

// TestARealServerAlertKeepsItsWords: a TLS 1.3 cluster that requires a client
// certificate, which the API client never sends, answers the request with
// crypto/tls's own alert. Through net/http's wrapping it still reaches
// ownWords as a remote *net.OpError whose words fit the alert shape, so its
// words are kept, with it as the cause; a Go that wrapped alerts otherwise
// would make every real alert "no readable answer", which the white-box rows
// alone would not see.
func TestARealServerAlertKeepsItsWords(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	ep, err := ParseEndpoint(srv.Listener.Addr().String(), "", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newClient(Config{Endpoint: ep, Credential: Credential{Email: loopbackEmail}, Identity: Writer}, staticMint(leakBearer))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ListNamespaces(t.Context(), "")
	if want := "kube: GET /api/v1/namespaces: the API server could not be reached: remote error: tls: certificate required"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "remote error" {
		t.Errorf("the alert's *net.OpError is not the cause: %v", err)
	}
	onlySentinels(t, "a real alert", err, "ErrUnreachable")
	leakFree(t, "a real alert", err, leakMarkers...)
}
