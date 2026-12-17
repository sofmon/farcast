package oci

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

// The account the rows cut, as a registry might name the instance's writer,
// and another, withheld before it.
const (
	cutID      = "farcast-writer-0a1b2c3d"
	cutAccount = cutID + "@proj-test1.iam.gserviceaccount.com"
	cutOtherID = "farcast-reader-9f8e7d6c"
	cutOther   = cutOtherID + "@proj-02.iam.gserviceaccount.com"
	// cutHead is a registry's refusal up to the account it names.
	cutHead = `{"errors":[{"code":"DENIED","message":"Permission denied for `
	// escapedAt is the @ JSON-escaped, as a registry's body may carry it.
	escapedAt = `\` + "u0040"
)

// cutOthers is forty other accounts, and cutOthersWithheld what withholding
// makes of them: shorter by more than errorBodySlack, so a stump at the read
// window's end comes inside the cut.
var (
	cutOthers         = strings.Repeat(cutOther+" ", 40)
	cutOthersWithheld = strings.Repeat(msgAccountWithheld+" ", 40)
)

// cutErrors are the ways a transfer is cut short: the connection closes
// before its Content-Length, an HTTP/2 stream is reset, a client timeout.
var cutErrors = []struct {
	name string
	err  error
}{
	{"unexpected EOF", io.ErrUnexpectedEOF},
	{"stream reset", errors.New("stream error: stream ID 3; INTERNAL_ERROR; received from peer")},
	{"timeout", fmt.Errorf("net/http: request canceled (Client.Timeout or context cancellation while reading body): %w", os.ErrDeadlineExceeded)},
}

// noPartOf fails t when msg holds any four bytes in a row of an id, in any
// case: no part of an account's ID, and no stump of four bytes or more of
// it, may reach an error.
func noPartOf(t *testing.T, what, msg string, ids ...string) {
	t.Helper()
	low := strings.ToLower(msg)
	for _, id := range ids {
		id = strings.ToLower(id)
		for i := 0; i+4 <= len(id); i++ {
			if strings.Contains(low, id[i:i+4]) {
				t.Errorf("%s: Error() keeps %q of %q; it ends %q", what, id[i:i+4], id, msg[max(0, len(msg)-60):])
				break
			}
		}
	}
}

// inRun is the test's own copy of an account's characters, so a mutant of
// isAccountByte cannot change what a row's preconditions see.
func inRun(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(`._%+-@\`, c) >= 0
}

// failRead is a body whose next read fails with err.
type failRead struct{ err error }

func (f failRead) Read([]byte) (int, error) { return 0, f.err }

// newErrorOf is newError over a 403 whose body is r.
func newErrorOf(r io.Reader) *Error {
	return newError("GET manifest", "r", &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(r)})
}

// padTo is lead and x up to at, then a space: whatever follows starts at
// byte at.
func padTo(lead string, at int) string {
	return lead + strings.Repeat("x", at-len(lead)-1) + " "
}

// hijack answers w's request itself: the status line, proto and status, a
// Content-Type, header (each line ending in CRLF), and sent, and then it
// closes the connection, which over TLS sends close_notify first.
func hijack(t *testing.T, w http.ResponseWriter, proto, status, header, sent string) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Error("the test server cannot hijack its connection")
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprintf(rw, "%s %s\r\nContent-Type: text/html\r\n%s\r\n%s", proto, status, header, sent)
	_ = rw.Flush()
}

// hijackServer answers every request with status, headers and sent, under a
// Content-Length 200 bytes longer than sent, and then closes the connection:
// a transfer cut short. answer, if set, takes a request first.
func hijackServer(t *testing.T, status string, sent string, answer func(http.ResponseWriter, *http.Request) bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != nil && answer(w, r) {
			return
		}
		hijack(t, w, "HTTP/1.1", status, fmt.Sprintf("Content-Length: %d\r\n", len(sent)+200), sent)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// closeFraming is an answer whose body ends only where its connection
// closes, so a connection closed inside an account reads as a body read
// whole, with no error (review round 3, G-1).
type closeFraming struct{ name, proto, header string }

var closeFramings = []closeFraming{
	{"HTTP/1.1, Connection: close and no length", "HTTP/1.1", "Connection: close\r\n"},
	{"HTTP/1.0 and no length", "HTTP/1.0", ""},
}

// closeStumps are where the G-1 rows close the connection inside cutAccount:
// after its ID, its @, its project's start, its project and dot, and after
// the whole of it with nothing following.
var closeStumps = []string{cutID, cutID + "@", cutID + "@proj-te", cutID + "@proj-test1.", cutAccount}

// stumpName is what a row calls stump: the part of cutAccount after the ID.
func stumpName(stump string) string {
	if stump == cutAccount {
		return "whole account"
	}
	return "ID" + stump[len(cutID):]
}

// closingRegistry is a registry that answers every request with status and
// sent, framed by f, and then closes the connection; answer, if set, takes a
// request first. Over TLS it is example.com, the name httptest's certificate
// carries, reached at the server's loopback listener, and its close sends
// close_notify. It returns a client for it and the registry's host.
func closingRegistry(t *testing.T, overTLS bool, f closeFraming, status, sent string, answer func(http.ResponseWriter, *http.Request) bool) (*Client, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != nil && answer(w, r) {
			return
		}
		hijack(t, w, f.proto, status, f.header, sent)
	}))
	t.Cleanup(srv.Close)
	if !overTLS {
		srv.Start()
		return &Client{}, strings.TrimPrefix(srv.URL, "http://")
	}
	srv.StartTLS()
	cfg := srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	cfg.ServerName = "example.com"
	addr := srv.Listener.Addr().String()
	tr := &http.Transport{
		TLSClientConfig: cfg,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &Client{HTTP: &http.Client{Transport: tr}}, "example.com"
}

// bearerChallenge answers every request but the token endpoint's with a 401
// whose Bearer realm is the registry's own /token over scheme.
func bearerChallenge(scheme string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/token" {
			return false
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s://%s/token",service="fake"`, scheme, r.Host))
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
}

// TestACutTransferKeepsNoPartOfAnAccount (ADR 0024 M3b.12, F8; review round
// 2, K-1): a registry's refusal whose transfer is cut short inside the
// account it names, by a short read, a reset stream or a timeout, keeps no
// part of it, whether the cut is before errorBodyLimit or in the slack after
// it, where the accounts withheld before it bring it inside the cut: the run
// of an account's characters a cut body ends in is dropped, all of it. A
// transfer cut after a byte that is no account's keeps every byte it read.
func TestACutTransferKeepsNoPartOfAnAccount(t *testing.T) {
	if shrink := len(cutOthers) - len(cutOthersWithheld); shrink <= errorBodySlack {
		t.Fatalf("the accounts withheld shorten the body by %d bytes, not more than the slack; the rows test nothing", shrink)
	}
	const inSlack = 4300
	if inSlack <= errorBodyLimit || inSlack >= errorBodyLimit+errorBodySlack {
		t.Fatalf("%d is not inside the slack; the rows test nothing", inSlack)
	}
	for _, stump := range []string{cutID, cutID + "@", cutID + "@proj-te", cutID + "@proj-test1."} {
		if !strings.HasPrefix(cutAccount, stump) {
			t.Fatalf("%q is not a stump of %q", stump, cutAccount)
		}
		after := "ID" + stump[len(cutID):]
		for _, ce := range cutErrors {
			t.Run("before errorBodyLimit, after the "+after+", "+ce.name, func(t *testing.T) {
				e := newErrorOf(io.MultiReader(strings.NewReader(cutHead+stump), failRead{ce.err}))
				if want := strings.TrimSpace(cutHead); e.Body != want {
					t.Errorf("Body = %q, want %q", e.Body, want)
				}
				noPartOf(t, "a cut transfer", e.Error(), cutID)
			})
		}
		t.Run("in the slack, after the "+after+", forty accounts withheld before it", func(t *testing.T) {
			lead := padTo(cutOthers, inSlack-len(stump))
			e := newErrorOf(io.MultiReader(strings.NewReader(lead+stump), failRead{io.ErrUnexpectedEOF}))
			if want := strings.TrimSpace(cutOthersWithheld + lead[len(cutOthers):]); e.Body != want {
				t.Errorf("Body ends %q, want it to end %q", e.Body[max(0, len(e.Body)-40):], want[max(0, len(want)-40):])
			}
			noPartOf(t, "a transfer cut in the slack", e.Error(), cutID, cutOtherID)
		})
	}
	t.Run("cut after a byte that is no account's", func(t *testing.T) {
		sent := cutHead + msgAccountWithheld + `"`
		e := newErrorOf(io.MultiReader(strings.NewReader(sent), failRead{io.ErrUnexpectedEOF}))
		if e.Body != sent {
			t.Errorf("Body = %q, want %q", e.Body, sent)
		}
		noPartOf(t, "a transfer cut after a quote", e.Error(), cutID)
	})
}

// TestAPullCutShortKeepsNoPartOfAnAccount (review round 2, K-1): a real
// Client.Pull against a registry that closes the connection before its
// Content-Length, inside the account its 403 names, keeps no part of it.
func TestAPullCutShortKeepsNoPartOfAnAccount(t *testing.T) {
	srv := hijackServer(t, "403 Forbidden", cutHead+cutID+"@proj-te", nil)
	ref, err := ParseReference(strings.TrimPrefix(srv.URL, "http://") + "/proj/repo/app:v1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = (&Client{}).Pull(t.Context(), ref, linuxAMD64)
	var oe *Error
	if !errors.As(err, &oe) || oe.Status != http.StatusForbidden {
		t.Fatalf("pull = %v, want the registry's 403", err)
	}
	if want := strings.TrimSpace(cutHead); oe.Body != want {
		t.Errorf("Body = %q, want %q", oe.Body, want)
	}
	noPartOf(t, "a pull cut short", err.Error(), cutID)
}

// TestARunPastTheWindowKeepsNoPartOfAnAccount (review round 2, F-1): an
// account whose start comes before errorBodyLimit, in a run of an account's
// characters that reaches past the read window, a url.PathEscape'd message
// or a '+'-joined form-encoded one, keeps no part of it: the drop has no
// floor at errorBodyLimit, so the whole run goes.
func TestARunPastTheWindowKeepsNoPartOfAnAccount(t *testing.T) {
	window := errorBodyLimit + errorBodySlack
	msg := "Permission denied for " + cutAccount + " on resource projects/p/locations/us/repositories/" +
		strings.Repeat("r", 40) + " (or it may not exist; see the troubleshooting guide for the principal and the resource named here)" +
		strings.Repeat(" and more words", 40)
	for _, shape := range []struct {
		name, link, run string
	}{
		{"a url.PathEscape'd message", "https://cloud.google.com/troubleshoot/", url.PathEscape(msg)},
		{"a '+'-joined form-encoded message", "https://example.invalid/denied?reason=",
			"Permission+denied+for+" + cutAccount + strings.Repeat("+lacks+permission+on+the+repository", 40)},
	} {
		at := strings.Index(shape.run, cutAccount)
		if at < 0 {
			t.Fatalf("%s does not name the account as it is", shape.name)
		}
		head := func(k int) string {
			return `{"errors":[{"code":"DENIED","message":"Permission denied ` + strings.Repeat("x", k) + `","help":"` + shape.link
		}
		for _, keep := range []struct {
			what string
			n    int
		}{
			{"its ID's start", 5},
			{"its ID", len(cutID)},
			{"its ID and @", len(cutID) + 1},
			{"its ID, @ and its project's start", len(cutID) + len("@proj-te")},
		} {
			t.Run(shape.name+", "+keep.what+" before errorBodyLimit", func(t *testing.T) {
				k := errorBodyLimit - keep.n - at - len(head(0))
				if k < 1 {
					t.Fatalf("k = %d; the row tests nothing", k)
				}
				body := head(k) + shape.run + `"}]}`
				start := strings.Index(body, cutAccount)
				if start+keep.n != errorBodyLimit {
					t.Fatalf("the account's first %d bytes end at %d, not errorBodyLimit; the row tests nothing", keep.n, start+keep.n)
				}
				for i := start - at; i < window; i++ {
					if !inRun(body[i]) {
						t.Fatalf("the run ends at %d, before the window's end; the row tests nothing", i)
					}
				}
				if strings.Contains(withholdAccounts(body), cutID) {
					t.Fatalf("the body read whole keeps the ID; the row tests nothing")
				}
				e := newErrorOf(strings.NewReader(body))
				if want := strings.TrimSpace(head(k)); e.Body != want {
					t.Errorf("Body ends %q, want it to end %q", e.Body[max(0, len(e.Body)-60):], want[max(0, len(want)-60):])
				}
				noPartOf(t, shape.name, e.Error(), cutID)
			})
		}
	}
}

// TestATokenAnswerCutIsRefusedUnquoted (review round 2, F-2): a token
// endpoint's answer longer than maxTokenSize is refused, naming the
// endpoint's host and the limit and quoting none of it, so a page of white
// space whose account crosses maxTokenSize keeps no part of it; one of
// maxTokenSize bytes is read whole. A token answer cut short by the
// transport is refused unquoted too.
func TestATokenAnswerCutIsRefusedUnquoted(t *testing.T) {
	pull := func(t *testing.T, reg *fakeRegistry) error {
		t.Helper()
		seedIndexedImage(t, reg, "chainguard/git", "latest-dev")
		ref, err := ParseReference(reg.host() + "/chainguard/git:latest-dev")
		if err != nil {
			t.Fatal(err)
		}
		_, err = clientFor(reg, "", "").Pull(t.Context(), ref, linuxAMD64)
		return err
	}
	tooLong := fmt.Sprintf("answered with more than %d bytes", maxTokenSize)
	ws := strings.Repeat(" \n\t", maxTokenSize/3+10)
	for _, end := range []struct {
		what string
		n    int // the account's first n bytes end at byte at
		at   int
	}{
		{"its ID ending at maxTokenSize", len(cutID), maxTokenSize},
		{"its ID ending one byte past maxTokenSize", len(cutID), maxTokenSize + 1},
		{"its ID and @ ending one byte past maxTokenSize", len(cutID) + 1, maxTokenSize + 1},
		{"its ID, @ and its project's start ending one byte past maxTokenSize", len(cutID) + len("@proj-te"), maxTokenSize + 1},
	} {
		t.Run("a page of white space, "+end.what, func(t *testing.T) {
			lead := "<html>"
			page := lead + ws[:end.at-end.n-len(lead)] + cutAccount + " denied</html>"
			if got := strings.Index(page, cutAccount) + end.n; got != end.at {
				t.Fatalf("the account's first %d bytes end at %d, not %d; the row tests nothing", end.n, got, end.at)
			}
			reg := newFakeRegistry(t)
			reg.mode = authBearer
			reg.tokenContentType = "text/html"
			reg.tokenBody = page
			err := pull(t, reg)
			if err == nil {
				t.Fatal("a token answer past maxTokenSize was taken")
			}
			if !strings.Contains(err.Error(), tooLong) || !strings.Contains(err.Error(), reg.host()) {
				t.Errorf("pull = %v, want the token endpoint %s refused as %q", err, reg.host(), tooLong)
			}
			if strings.Contains(err.Error(), "body") || strings.Contains(err.Error(), "html") {
				t.Errorf("the refusal quotes the answer: %v", err)
			}
			noPartOf(t, "a token answer past maxTokenSize", err.Error(), cutID)
		})
	}
	token := `{"token":"fake-bearer-token"}`
	for _, tc := range []struct {
		name string
		size int
		ok   bool
	}{
		{"a JSON answer of maxTokenSize bytes is read whole", maxTokenSize, true},
		{"a JSON answer of maxTokenSize+1 bytes is refused", maxTokenSize + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newFakeRegistry(t)
			reg.mode = authBearer
			reg.tokenBody = token + strings.Repeat(" ", tc.size-len(token))
			err := pull(t, reg)
			switch {
			case tc.ok && err != nil:
				t.Errorf("pull = %v, want the token taken", err)
			case !tc.ok && (err == nil || !strings.Contains(err.Error(), tooLong)):
				t.Errorf("pull = %v, want %q", err, tooLong)
			}
		})
	}
	t.Run("a token answer cut short by the transport", func(t *testing.T) {
		srv := hijackServer(t, "200 OK", "<html> denied for "+cutID+"@proj-te", bearerChallenge("http"))
		ref, err := ParseReference(strings.TrimPrefix(srv.URL, "http://") + "/proj/repo/app:v1")
		if err != nil {
			t.Fatal(err)
		}
		_, err = (&Client{}).Pull(t.Context(), ref, linuxAMD64)
		if err == nil {
			t.Fatal("a token answer cut short was taken")
		}
		if !strings.Contains(err.Error(), "oci: read token response") {
			t.Errorf("pull = %v, want the token answer's read refused", err)
		}
		if strings.Contains(err.Error(), "body") || strings.Contains(err.Error(), "denied") {
			t.Errorf("the refusal quotes the answer: %v", err)
		}
		noPartOf(t, "a token answer cut short", err.Error(), cutID)
	})
}

// TestTheDropTakesEveryClassOfAnAccountsCharacters (review round 2, F-3): a
// cut that stops just after each of isAccountByte's classes inside a
// person's account, a lower-case letter, an upper-case one, a digit, '.',
// '_', '%', '+', '-', the @ and the backslash of a JSON-escaped one, keeps
// no part of it, whether the transfer was cut short or the read window
// ended there with forty accounts withheld before it.
func TestTheDropTakesEveryClassOfAnAccountsCharacters(t *testing.T) {
	window := errorBodyLimit + errorBodySlack
	for _, tc := range []struct {
		class, account, stump string
	}{
		{"a lower-case letter", "QUILLzED@EXAMPLE.COM", "QUILLzE"},
		{"an upper-case letter", "quillZed@example.com", "quillZe"},
		{"a digit", "quill0ed@example.com", "quill0e"},
		{"'.'", "quill.ed@example.com", "quill.e"},
		{"'_'", "quill_ed@example.com", "quill_e"},
		{"'%'", "quill%ed@example.com", "quill%e"},
		{"'+'", "quill+ed@example.com", "quill+e"},
		{"'-'", "quill-ed@example.com", "quill-e"},
		{"the @", "quilled@example.com", "quilled@e"},
		{"the backslash of a JSON-escaped @", "quilled" + escapedAt + "example.com", "quilled" + escapedAt[:2]},
	} {
		if !strings.HasPrefix(tc.account, tc.stump) {
			t.Fatalf("%s: %q is not a stump of %q", tc.class, tc.stump, tc.account)
		}
		id, _, _ := strings.Cut(strings.ReplaceAll(tc.account, escapedAt, "@"), "@")
		t.Run(tc.class+", a transfer cut short", func(t *testing.T) {
			e := newErrorOf(io.MultiReader(strings.NewReader(cutHead+tc.stump), failRead{io.ErrUnexpectedEOF}))
			if want := strings.TrimSpace(cutHead); e.Body != want {
				t.Errorf("Body = %q, want %q", e.Body, want)
			}
			noPartOf(t, tc.class, e.Error(), id)
		})
		t.Run(tc.class+", the read window ending there", func(t *testing.T) {
			lead := padTo(cutOthers, window-len(tc.stump))
			e := newErrorOf(strings.NewReader(lead + tc.account + " lacks permission"))
			if want := strings.TrimSpace(cutOthersWithheld + lead[len(cutOthers):]); e.Body != want {
				t.Errorf("Body ends %q, want it to end %q", e.Body[max(0, len(e.Body)-40):], want[max(0, len(want)-40):])
			}
			noPartOf(t, tc.class, e.Error(), id, cutOtherID)
		})
	}
}

// TestEveryBodyLosesTheRunItEndsIn (review round 3, G-1): a body read
// whole, ending before the window filled, loses the run of an account's
// characters it ends in, as a cut one does, since nothing tells the two
// apart: a JSON body, which ends in a closing brace, loses nothing, its
// account withheld; a plain-text body that ends in a word loses that word,
// and one that ends in an account loses it whole. A body that ends in white
// space ends in no run, so it keeps its last word: the run is the body's
// own, taken before it is trimmed.
func TestEveryBodyLosesTheRunItEndsIn(t *testing.T) {
	window := errorBodyLimit + errorBodySlack
	jsonBody := cutHead + cutAccount + ` on proj-01"}]}`
	long := strings.Repeat("y ", 2000) + strings.Repeat("x", window-1-4000)
	for _, tc := range []struct {
		name, body, want string
	}{
		{"a JSON body loses nothing", jsonBody, cutHead + msgAccountWithheld + ` on proj-01"}]}`},
		{"a plain-text body ending in white space after a word keeps the word", "quota exceeded for project proj-01\n", "quota exceeded for project proj-01"},
		{"a plain-text body ending in a word loses that word", "quota exceeded for project proj-01", "quota exceeded for project"},
		{"a plain-text body ending in an account loses it whole", "denied for " + cutAccount, "denied for"},
		{"a plain-text body of one word is left empty", "Forbidden", ""},
		{"a body one byte short of the window, ending in a run across errorBodyLimit, loses the run", long, strings.TrimSpace(strings.Repeat("y ", 2000))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newErrorOf(strings.NewReader(tc.body))
			if e.Body != tc.want {
				t.Errorf("Body = %q, want %q", e.Body[max(0, len(e.Body)-60):], tc.want[max(0, len(tc.want)-60):])
			}
			noPartOf(t, tc.name, e.Error(), cutID)
		})
	}
	// The excerpt of a token endpoint's answer follows the same rule.
	for _, tc := range []struct {
		name, body, want string
	}{
		{"an excerpt of a plain-text body ending in a word loses that word", "denied for " + cutAccount + " today", "body: denied for " + msgAccountWithheld},
		{"an excerpt of a plain-text body ending in white space after a word keeps the word", "denied for " + cutAccount + " today\n", "body: denied for " + msgAccountWithheld + " today"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := excerpt([]byte(tc.body))
			if got != tc.want {
				t.Errorf("excerpt = %q, want %q", got, tc.want)
			}
			noPartOf(t, tc.name, got, cutID)
		})
	}
	// Through a real Client.Pull, each body read whole under its
	// Content-Length.
	for _, tc := range []struct {
		name, body, want string
	}{
		{"a pull's JSON body loses nothing", jsonBody, cutHead + msgAccountWithheld + ` on proj-01"}]}`},
		{"a pull's plain-text body ending in an account loses it whole", "denied for " + cutAccount, "denied for"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)))
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			ref, err := ParseReference(strings.TrimPrefix(srv.URL, "http://") + "/proj/repo/app:v1")
			if err != nil {
				t.Fatal(err)
			}
			_, err = (&Client{}).Pull(t.Context(), ref, linuxAMD64)
			var oe *Error
			if !errors.As(err, &oe) || oe.Status != http.StatusForbidden {
				t.Fatalf("pull = %v, want the registry's 403", err)
			}
			if oe.Body != tc.want {
				t.Errorf("Body = %q, want %q", oe.Body, tc.want)
			}
			noPartOf(t, tc.name, err.Error(), cutID)
		})
	}
}

// TestABodyEndedByItsConnectionsCloseKeepsNoPartOfAnAccount (review round
// 3, G-1): a registry's refusal, and a token endpoint's answer that is not
// JSON, whose body ends where the connection closes, HTTP/1.1 with
// Connection: close and no length, or HTTP/1.0 with no length, plain or over
// TLS with close_notify, closed inside the account it names, after its ID,
// its @, its project's start, its project and dot, or the whole account,
// keep no part of it, through a real Client.Pull and a real token fetch. The
// read ends in a clean EOF, as a body read whole does, and the body still
// loses the run it ends in.
func TestABodyEndedByItsConnectionsCloseKeepsNoPartOfAnAccount(t *testing.T) {
	for _, overTLS := range []bool{false, true} {
		over, scheme := "plain", "http"
		if overTLS {
			over, scheme = "over TLS with close_notify", "https"
		}
		for _, f := range closeFramings {
			for _, stump := range closeStumps {
				if !strings.HasPrefix(cutAccount, stump) {
					t.Fatalf("%q is not a stump of %q", stump, cutAccount)
				}
				name := f.name + ", " + over + ", closed after the " + stumpName(stump)
				t.Run("a refusal, "+name, func(t *testing.T) {
					c, host := closingRegistry(t, overTLS, f, "403 Forbidden", cutHead+stump, nil)
					ref, err := ParseReference(host + "/proj/repo/app:v1")
					if err != nil {
						t.Fatal(err)
					}
					_, err = c.Pull(t.Context(), ref, linuxAMD64)
					var oe *Error
					if !errors.As(err, &oe) || oe.Status != http.StatusForbidden {
						t.Fatalf("pull = %v, want the registry's 403", err)
					}
					if want := strings.TrimSpace(cutHead); oe.Body != want {
						t.Errorf("Body = %q, want %q", oe.Body, want)
					}
					noPartOf(t, "a refusal ended by its close", err.Error(), cutID)
				})
				t.Run("a token answer, "+name, func(t *testing.T) {
					c, host := closingRegistry(t, overTLS, f, "200 OK", "<html> denied for "+stump, bearerChallenge(scheme))
					ref, err := ParseReference(host + "/proj/repo/app:v1")
					if err != nil {
						t.Fatal(err)
					}
					_, err = c.Pull(t.Context(), ref, linuxAMD64)
					if err == nil {
						t.Fatal("a token answer that is not JSON was taken")
					}
					if want := "(body: <html> denied for)"; !strings.HasSuffix(err.Error(), want) {
						t.Errorf("pull = %v, want it to end %q", err, want)
					}
					noPartOf(t, "a token answer ended by its close", err.Error(), cutID)
				})
			}
		}
	}
}

// TestALongRunCutByAReadErrorKeepsNoPartOfAnAccount (review round 3, G-2):
// a url.PathEscape'd message naming the account, one run of an account's
// characters from its first word, cut by each kind of read error at every
// offset of the account, after a short lead or after a few thousand bytes of
// words, keeps no part of it: the whole run goes, back to the lead.
func TestALongRunCutByAReadErrorKeepsNoPartOfAnAccount(t *testing.T) {
	run := url.PathEscape("Permission denied for " + cutAccount + " on resource projects/p/locations/us/repositories/r (see the troubleshooting guide)")
	at := strings.Index(run, cutAccount)
	if at < 0 {
		t.Fatal("the run does not name the account as it is")
	}
	for i := range at {
		if !inRun(run[i]) {
			t.Fatalf("the run breaks at %d, before the account; the rows test nothing", i)
		}
	}
	for _, lead := range []struct{ what, s string }{
		{"after a short lead", `{"message":"`},
		{"after a few thousand bytes of words", `{"message":"` + strings.Repeat("words ", 500)},
	} {
		if len(lead.s)+at+len(cutAccount) >= errorBodyLimit {
			t.Fatalf("%s: the body reaches errorBodyLimit; the rows test the window, not the read error", lead.what)
		}
		for _, ce := range cutErrors {
			t.Run(lead.what+", "+ce.name, func(t *testing.T) {
				for k := 0; k <= len(cutAccount); k++ {
					e := newErrorOf(io.MultiReader(strings.NewReader(lead.s+run[:at+k]), failRead{ce.err}))
					if want := strings.TrimSpace(lead.s); e.Body != want {
						t.Errorf("cut %d bytes into the account: Body ends %q, want it to end %q", k, e.Body[max(0, len(e.Body)-40):], want[max(0, len(want)-40):])
					}
					noPartOf(t, fmt.Sprintf("cut %d bytes into the account", k), e.Error(), cutID)
				}
			})
		}
	}
}
