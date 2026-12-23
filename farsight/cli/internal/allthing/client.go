// Package allthing is the operator's side of AllThing's control listener: the
// whole state, the operator's own tasks with their prompts and answers, and
// the operator's hold.
//
// Every call rides an opaque byte stream through FatLine with a TLS session of
// its own inside, as the keyholder's do. FatLine relays bytes it holds no key
// for, so a prompt and an answer are in plain text on this machine and in the
// gateway, and nowhere between them.
package allthing

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/tunnel"
)

const (
	// callTimeout is what one call may take. The gateway answers from its
	// memory, or with arithmetic.
	callTimeout = 30 * time.Second
	// answersTimeout is for the one that it does not: a task's answers are
	// read from storage one by one, can be long, and come over the operator's
	// own line.
	answersTimeout = 5 * time.Minute

	// maxDocument bounds what is read of one answer to a call. One answer of a
	// model may be 2 MiB, and six times that written down, and a task's answers
	// come in one document, so this has room for five of the longest and for
	// thousands of ordinary ones. A document that is longer is refused and
	// never cut: half of one would read as a task with fewer answers than it
	// has.
	maxDocument = 64 << 20

	// MaxRequest is the largest body the gateway reads (gateway.MaxRequestBytes).
	// A longer one is refused here, before it is sent.
	MaxRequest = 4 << 20
	// headerCode carries a refusal's code beside the body (gateway.HeaderCode).
	headerCode = "X-Farcast-Code"
)

var (
	// ErrNotTheGateway: what answered did not present a certificate this
	// instance's CA vouches for, in the gateway's name and in date.
	ErrNotTheGateway = errors.New("what answered did not present a certificate this instance's CA vouches for as AllThing's gateway")
	// ErrCertificateRefused: the gateway did not take this machine's
	// certificate.
	ErrCertificateRefused = errors.New("AllThing's gateway refused this machine's certificate")
	// ErrUnanswered: a call that changes something was sent, and its answer did
	// not come. The gateway may have done it all the same: it does not stop
	// halfway because whoever asked has left.
	ErrUnanswered = errors.New("it may have been done all the same")
	// ErrTooLong: a document is larger than this client reads or sends.
	ErrTooLong = errors.New("too large")
)

// Refusal is the gateway declining a call.
type Refusal struct {
	// Code is one of allthing/control's, or of allthing/docs/wire.md. Empty is
	// a refusal that carried none.
	Code string
	// Text is the gateway's own words, or the HTTP status if it sent none.
	Text string
	// Status is the HTTP status it answered with.
	Status int
}

// Error is the refusal as prose. The words are the gateway's, and an error
// keeps its newlines, so words that do not print as they are go in quoted.
// Code and Text stay raw on the struct for a caller that decides on them.
func (r *Refusal) Error() string {
	msg := "AllThing refused: " + shown(r.Text)
	if r.Code != "" {
		msg += " (" + shown(r.Code) + ")"
	}
	return msg
}

func shown(s string) string {
	if !output.Printable(s) {
		return strconv.QuoteToGraphic(s)
	}
	return s
}

// VersionError is a document in a version this farcast does not know. Nothing
// of it was used: a field may have changed its meaning.
type VersionError struct{ Got int }

// GatewayOlder reports which side has to be brought up to date.
func (e *VersionError) GatewayOlder() bool { return e.Got < control.Version }

func (e *VersionError) Error() string {
	older := "this farcast is the older one"
	if e.GatewayOlder() {
		older = "the gateway is the older one"
	}
	return fmt.Sprintf("AllThing's gateway writes version %d of its documents and this farcast reads version %d; %s",
		e.Got, control.Version, older)
}

// Dialer opens a stream through FatLine. It is an interface so the commands
// can be tested without a cluster.
type Dialer interface {
	DialStream(ctx context.Context, route string, ordinal int) (net.Conn, error)
}

// Conn adapts a live tunnel connection to the Dialer this package needs.
func Conn(c *tunnel.Conn) Dialer { return c }

// Client speaks to an instance's gateway.
type Client struct {
	dialer Dialer
	tlsCfg *tls.Config

	// The bounds above, held here so that a test can meet one.
	callTimeout, answersTimeout time.Duration
	maxDocument                 int64
}

// New builds a client from the operator's own mTLS material.
func New(dialer Dialer, instance string, caCertPEM, clientCertPEM, clientKeyPEM []byte) (*Client, error) {
	cert, err := tls.X509KeyPair(clientCertPEM, clientKeyPEM)
	if err != nil {
		return nil, errors.New("allthing: the operator certificate and key do not form a valid pair")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		return nil, errors.New("allthing: no certificate in the instance CA material")
	}
	return &Client{
		dialer:         dialer,
		callTimeout:    callTimeout,
		answersTimeout: answersTimeout,
		maxDocument:    maxDocument,
		tlsCfg: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			MaxVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
			RootCAs:      pool,
			ServerName:   identity.AllThingServerName(instance),
			// One request rides each stream, so there is nothing to multiplex.
			NextProtos: []string{"http/1.1"},
		},
	}, nil
}

// State is everything the operator may see at once.
func (c *Client) State(ctx context.Context) (control.State, error) {
	var st control.State
	err := c.read(ctx, c.callTimeout, http.MethodGet, control.PathState, nil, &st)
	return st, err
}

// Quote says what a task would add to the month, and whether it would be
// accepted. It changes nothing.
func (c *Client) Quote(ctx context.Context, task control.Task) (control.Quote, error) {
	var q control.Quote
	err := c.read(ctx, c.callTimeout, http.MethodPost, control.PathQuote, task, &q)
	return q, err
}

// AddTask adds a task at the price the operator accepted, or at a lower one. It
// returns what was added: its first slot may be a later one than was quoted, if
// that has passed in the meantime.
func (c *Client) AddTask(ctx context.Context, add control.AddTask) (control.Quote, error) {
	var q control.Quote
	err := c.read(ctx, c.callTimeout, http.MethodPut, taskPath(add.Task.Name), add, &q)
	if errors.Is(err, errUnintelligible) {
		err = fmt.Errorf("%w; %w", err, ErrUnanswered)
	}
	return q, err
}

// RemoveTask removes one of the operator's tasks, with its waiting work and
// its answers.
func (c *Client) RemoveTask(ctx context.Context, name string) error {
	return c.call(ctx, c.callTimeout, http.MethodDelete, taskPath(name), nil, nil)
}

// Tasks lists every task, the applications' among them, without prompts.
func (c *Client) Tasks(ctx context.Context) (control.Tasks, error) {
	var ts control.Tasks
	err := c.read(ctx, c.callTimeout, http.MethodGet, control.PathTasks, nil, &ts)
	return ts, err
}

// Answers gives one of the operator's tasks with its prompt and its answers,
// the newest first. It does not count as collecting them.
func (c *Client) Answers(ctx context.Context, name string) (control.Answers, error) {
	var as control.Answers
	err := c.read(ctx, c.answersTimeout, http.MethodGet, taskPath(name)+control.PathAnswers, nil, &as)
	return as, err
}

// Hold keeps new windows from opening. One that is open goes on.
func (c *Client) Hold(ctx context.Context) error {
	return c.call(ctx, c.callTimeout, http.MethodPut, control.PathHold, nil, nil)
}

// Release lets windows open again.
func (c *Client) Release(ctx context.Context) error {
	return c.call(ctx, c.callTimeout, http.MethodDelete, control.PathHold, nil, nil)
}

func taskPath(name string) string { return control.PathTasks + "/" + url.PathEscape(name) }

// read is a call that is answered with a versioned document. The version is
// looked at first and alone, because nothing else in a document of another
// version can be relied on to mean what it says here.
func (c *Client) read(ctx context.Context, limit time.Duration, method, path string, body, out any) error {
	var raw json.RawMessage
	if err := c.call(ctx, limit, method, path, body, &raw); err != nil {
		return err
	}
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || v.Version == 0 {
		return errUnintelligible
	}
	if v.Version != control.Version {
		return &VersionError{Got: v.Version}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errUnintelligible
	}
	return nil
}

// errUnintelligible never says what the parser met: that can quote a prompt or
// an answer.
var errUnintelligible = errors.New("AllThing's gateway answered with something farcast cannot read")

// call runs one request over a relayed stream of its own.
//
// No error it returns holds any of what was sent or received, but the
// gateway's words in a refusal.
func (c *Client) call(ctx context.Context, limit time.Duration, method, path string, body any, out *json.RawMessage) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return errors.New("allthing: the request cannot be written")
		}
		if len(payload) > MaxRequest {
			return fmt.Errorf("the task is %w: AllThing takes at most %d MiB", ErrTooLong, MaxRequest>>20)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	raw, err := c.dialer.DialStream(ctx, control.StreamRoute, -1)
	if err != nil {
		return fmt.Errorf("reaching AllThing's gateway: %w", err)
	}
	defer func() { _ = raw.Close() }()
	// A relayed stream has no deadlines of its own. This is what makes the
	// limit hold for a gateway that takes the request and says nothing.
	defer context.AfterFunc(ctx, func() { _ = raw.Close() })()

	conn := tls.Client(raw, c.tlsCfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
			// The reason can quote the names in a certificate that nobody
			// vouched for, so it is not taken as it is.
			return fmt.Errorf("%w: %s", ErrNotTheGateway, shown(err.Error()))
		}
		return fmt.Errorf("opening a session with AllThing's gateway: %w", ended(ctx, err))
	}
	defer func() { _ = conn.Close() }()

	req, err := http.NewRequestWithContext(ctx, method, "https://"+c.tlsCfg.ServerName+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// A write that fails is not the end of it: a gateway that refuses a
	// request before it has read all of it says why, and in TLS 1.3 the
	// refusal of a certificate arrives only now, as the first thing read.
	writeErr := req.Write(conn)
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "remote error" {
			return fmt.Errorf("%w: %w", ErrCertificateRefused, err)
		}
		if writeErr != nil {
			err = writeErr
		}
		return unanswered(method, fmt.Errorf("asking AllThing's gateway: %w", ended(ctx, err)))
	}
	defer func() { _ = resp.Body.Close() }()

	answer, err := io.ReadAll(io.LimitReader(resp.Body, c.maxDocument+1))
	if err != nil {
		return unanswered(method, fmt.Errorf("reading from AllThing's gateway: %w", ended(ctx, err)))
	}
	if int64(len(answer)) > c.maxDocument {
		return fmt.Errorf("what AllThing's gateway answered is %w: farcast reads at most %d MiB at once", ErrTooLong, c.maxDocument>>20)
	}
	if resp.StatusCode/100 != 2 {
		return refusal(resp, answer)
	}
	if out != nil {
		*out = answer
	}
	return nil
}

// unanswered adds to a failure what is not known after it. The reason comes
// first, because the kind of a failure is read from it.
func unanswered(method string, err error) error {
	if method != http.MethodPut && method != http.MethodDelete {
		return err
	}
	return fmt.Errorf("%w; %w", err, ErrUnanswered)
}

// ended is err, or the reason the call was over when that is why it failed: a
// stream closed under a read says only that it is closed.
func ended(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// refusal reads the gateway's refusal. The header is what is left when
// something between the two ends replaced the body.
func refusal(resp *http.Response, body []byte) *Refusal {
	r := &Refusal{Code: resp.Header.Get(headerCode), Text: resp.Status, Status: resp.StatusCode}
	var doc control.Error
	if json.Unmarshal(body, &doc) == nil {
		if doc.Code != "" {
			r.Code = doc.Code
		}
		if doc.Text != "" {
			r.Text = doc.Text
		}
	}
	return r
}
