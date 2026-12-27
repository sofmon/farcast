// Package order speaks with the certificate authority over the open protocol
// ACME, RFC 8555 ([ADR 0026] decisions 7 and 8). The certificate renewer orders
// and revokes certificates with it, and farcast opens and closes the instance's
// account.
//
// The protocol itself is in golang.org/x/crypto/acme. This package puts the
// bounds around it that the library leaves to its caller:
//
//   - it talks to one host and to no other, whatever addresses the answers name;
//   - an answer has at most 1 MiB, and one that asks to be left alone for a day
//     does not hold up a program that has other hostnames to look after;
//   - an order whose last answer leaves out its own address is still finished.
//     Without that the library loses a certificate that was made and counted;
//   - no word that the authority sent leaves this package. An error is one of a
//     short list of problems.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package order

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
)

const (
	// largest is the longest answer that is read.
	largest = 1 << 20

	// oneRequest is how long one request may take, its answer included.
	oneRequest = 30 * time.Second

	// The library sleeps as long as the authority says, in the middle of an
	// order. These bound it. What the authority really asked for is in the
	// error, for a caller that can come back later.
	shortestPause = time.Second
	longestPause  = 15 * time.Second

	// polling is the pause between two looks at something that is not finished,
	// when the authority names none.
	polling = 3 * time.Second

	// allTheSame is how long to look for a result after the request to look at
	// the hostname got no good answer. It may have arrived.
	allTheSame = 30 * time.Second

	// headers is the most that the headers of an answer may take.
	headers = 64 << 10

	// tries is how often a request is repeated that the authority could not
	// answer.
	tries = 3
)

// Way is how the authority is reached.
type Way struct {
	// Proxy is FatLine's address with the caller's credential in it, or nil for
	// no proxy. The variables of the environment never count.
	Proxy *url.URL

	// Roots are the ones that the authority's own TLS certificate is checked
	// with, or nil for those of the system.
	Roots *x509.CertPool

	// Transport changes how connections are made, for tests.
	Transport func(*http.Transport)
}

// Client is one account at one authority. It is not for two goroutines at once.
type Client struct {
	acme  *acme.Client
	guard *guard

	// orders is the address where an order is placed.
	orders string
}

// New makes a client. account is the address of the account that key belongs to,
// or "" before it exists.
func New(a authority.Authority, account string, key crypto.Signer, way Way) *Client {
	t := &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: way.Roots},
		// One idle connection is enough, and it does not outlive a look.
		MaxIdleConns: 1, IdleConnTimeout: 10 * time.Second,
		TLSHandshakeTimeout:    10 * time.Second,
		ForceAttemptHTTP2:      true,
		MaxResponseHeaderBytes: headers,
	}
	if way.Proxy != nil {
		t.Proxy = http.ProxyURL(way.Proxy)
	}
	if way.Transport != nil {
		way.Transport(t)
	}
	g := &guard{host: a.Host, next: t}
	c := &Client{guard: g}
	c.acme = &acme.Client{
		Key:          key,
		KID:          acme.KeyID(account),
		DirectoryURL: a.Directory,
		RetryBackoff: c.again,
		HTTPClient:   &http.Client{Transport: g, Timeout: oneRequest},
	}
	return c
}

// Error is why the authority gave no certificate, or did not do something else.
type Error struct {
	Problem certstatus.Problem

	// After is how long the authority asked us to stay away, or 0.
	After time.Duration

	// Unplaced says that there is no order, as far as anybody knows: the
	// authority refused one, or gave no answer.
	Unplaced bool
}

// Error holds nothing that came from outside.
func (e *Error) Error() string { return "the certificate authority: " + string(e.Problem) }

func problem(p certstatus.Problem) *Error { return &Error{Problem: p} }

// Reach asks for the authority's directory, where everything else begins. It
// costs nothing there. So a caller that counts its orders asks this first, and
// counts nothing while there is no way to the authority.
func (c *Client) Reach(ctx context.Context) error {
	return c.told(ctx, c.discover(ctx))
}

func (c *Client) discover(ctx context.Context) error {
	dir, err := c.acme.Discover(ctx)
	c.orders = dir.OrderURL
	return err
}

// Order gets a certificate for one hostname and the key, and returns it in DER
// with its chain, the hostname's own first. It does not judge what it got.
//
// The authority finds the hostname's standing `TXT` record. Nothing is prepared
// for the order, and nothing is taken away after it.
func (c *Client) Order(ctx context.Context, hostname string, key *ecdsa.PrivateKey) ([][]byte, error) {
	if err := c.discover(ctx); err != nil {
		e := c.why(ctx, err)
		e.Unplaced = true
		return nil, e
	}
	o, err := c.acme.AuthorizeOrder(ctx, acme.DomainIDs(hostname))
	if err != nil {
		e := c.why(ctx, err)
		e.Unplaced = true
		if is(err, "unauthorized") || is(err, "malformed") {
			// Nobody has looked at the hostname yet. It is the account that was
			// closed, or a signature by a key that is not the account's any more.
			e.Problem = certstatus.Account
		}
		return nil, e
	}
	// The address of the order is in this answer alone for certain.
	at := o.URI
	for _, a := range o.AuthzURLs {
		if err := c.prove(ctx, a); err != nil {
			return nil, err
		}
	}
	if e := c.patient(ctx, func() (err error) { o, err = c.acme.WaitOrder(ctx, at); return err }); e != nil {
		return nil, e
	}
	request, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{hostname}}, key)
	if err != nil {
		return nil, problem(certstatus.Other)
	}
	return c.collect(ctx, at, o.FinalizeURL, request)
}

// collect finishes an order and fetches the certificate.
//
// With the first request the certificate may be made, and it counts at the
// authority. So whatever goes wrong here is tried again until ctx is done. Only
// the order itself can say that there is no certificate.
func (c *Client) collect(ctx context.Context, at, finalize string, request []byte) ([][]byte, error) {
	last := problem(certstatus.TooSlow)
	var refused *Error
	for finish := true; ; {
		var chain [][]byte
		var err error
		looked := !finish
		if finish {
			finish = false
			chain, _, err = c.acme.CreateOrderCert(ctx, finalize, request, true)
			if said := (*acme.Error)(nil); errors.As(err, &said) && said.StatusCode/100 == 4 &&
				said.StatusCode != http.StatusTooManyRequests && !is(err, "orderNotReady") {
				refused = c.why(ctx, err)
			}
		} else {
			var o *acme.Order
			o, err = c.acme.GetOrder(ctx, at)
			switch {
			case err != nil:
			case o.Status == acme.StatusValid:
				chain, err = c.acme.FetchCert(ctx, o.CertURL, true)
			case o.Status == acme.StatusInvalid:
				return nil, c.why(ctx, &acme.OrderError{Status: o.Status, Problem: o.Error})
			case o.Status == acme.StatusReady && refused != nil:
				return nil, refused // and so there is none
			case o.Status == acme.StatusReady:
				finish = true // the request was lost, or this answer is old
			}
		}
		switch e := c.why(ctx, err); {
		case err == nil && len(chain) > 0:
			return chain, nil
		case looked && final(err): // before that, the order's own address may have been left out
			return nil, e
		case err == nil:
			last = problem(certstatus.TooSlow)
		case ctx.Err() == nil:
			last = e
		}
		if !c.pause(ctx) {
			return nil, last
		}
	}
}

// patient asks a question again when its answer is lost, for allTheSame at most.
// The order is there, and it would count.
func (c *Client) patient(ctx context.Context, ask func() error) *Error {
	var until time.Time
	for {
		e := c.why(ctx, ask())
		if e == nil || e.Problem != certstatus.NoWay || !until.IsZero() && time.Now().After(until) {
			return e
		}
		if until.IsZero() {
			until = time.Now().Add(allTheSame)
		}
		if !c.pause(ctx) {
			return problem(certstatus.TooSlow)
		}
	}
}

// prove lets the authority look for the standing record.
func (c *Client) prove(ctx context.Context, at string) error {
	told := false
	var failed *Error // when it was told to look
	var until time.Time
	for {
		var a *acme.Authorization
		if e := c.patient(ctx, func() (err error) { a, err = c.acme.GetAuthorization(ctx, at); return err }); e != nil {
			return e
		}
		var way *acme.Challenge
		for _, w := range a.Challenges {
			if w.Type == dnsrecords.Method {
				way = w
			}
		}
		switch {
		case a.Status == acme.StatusValid:
			return nil // perhaps from an order not long ago
		case a.Status == acme.StatusInvalid:
			return refusal(a)
		case a.Status != acme.StatusPending && a.Status != acme.StatusProcessing:
			return problem(certstatus.Other) // it has expired, for example
		case way == nil:
			return problem(certstatus.NoMethod)
		case way.Status != acme.StatusPending: // it is looking
		case !told:
			told = true
			if _, err := c.acme.Accept(ctx, way); err != nil {
				// It may have begun to look all the same.
				if failed = c.why(ctx, err); final(err) || ctx.Err() != nil {
					return failed
				}
				until = time.Now().Add(allTheSame)
			}
			continue
		case failed != nil && time.Now().After(until):
			return failed
		}
		if !c.pause(ctx) {
			return problem(certstatus.TooSlow)
		}
	}
}

// refusal is why an authorization failed. That something was wrong on the
// authority's own side says nothing about the hostname.
func refusal(a *acme.Authorization) *Error {
	for _, w := range a.Challenges {
		var said *acme.Error
		if errors.As(w.Error, &said) {
			switch p := problemOf(said); p {
			case certstatus.TooMany, certstatus.NoWay, certstatus.TheirDNS:
				return problem(p)
			}
		}
	}
	return problem(certstatus.Refused)
}

// pause waits before the next look, as long as the authority asked for, within
// bounds. It is false when ctx is done.
func (c *Client) pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(min(max(time.Duration(c.guard.asked.Load()), polling), longestPause)):
		return true
	}
}

// final says that the same question would get no better answer.
func final(err error) bool { return errors.Is(err, errOtherHost) || errors.Is(err, errTooLong) }

// Revoke tells the authority that a certificate's key is not to be trusted any
// more. certificate is in DER. One that was revoked before is no error.
func (c *Client) Revoke(ctx context.Context, certificate []byte) error {
	err := c.acme.RevokeCert(ctx, nil, certificate, acme.CRLReasonKeyCompromise)
	// Some authorities take this reason only from somebody who shows the
	// certificate's own key, which is gone. Revoked is what counts.
	if is(err, "badRevocationReason") {
		err = c.acme.RevokeCert(ctx, nil, certificate, acme.CRLReasonUnspecified)
	}
	return c.told(ctx, err)
}

// Terms is the address of the authority's agreement, for a human to read before
// the account is opened. "" means that it has none.
//
// This and the account's address are the two things from outside that this
// package hands on. So it must be an ordinary https address, and
// [authority.ByAccount] looks at the other one.
func (c *Client) Terms(ctx context.Context) (string, error) {
	dir, err := c.acme.Discover(ctx)
	if err != nil {
		return "", c.why(ctx, err)
	}
	u, err := url.Parse(dir.Terms)
	switch {
	case dir.Terms == "":
		return "", nil
	case err != nil, u.Scheme != "https", u.Host == "", u.User != nil, u.String() != dir.Terms,
		strings.ContainsFunc(dir.Terms, func(r rune) bool { return r <= ' ' || r > '~' }):
		return "", problem(certstatus.Other)
	}
	return dir.Terms, nil
}

// Open makes the account and returns its address. name and secret are the
// one-time secret that the cloud provider gave for it. agreed is the address of
// the agreement that a human said yes to, as [Client.Terms] gave it. When the
// authority has another one by now, no account is made.
//
// The key says which account it is: if there is one already, Open returns that
// one. So it can be repeated after an answer was lost.
func (c *Client) Open(ctx context.Context, agreed, name string, secret []byte) (account string, err error) {
	// The directory is read once for a client, so Register goes by the same one.
	switch terms, err := c.Terms(ctx); {
	case err != nil:
		return "", err
	case terms != agreed:
		return "", problem(certstatus.Agreement)
	}
	_, err = c.acme.Register(ctx, &acme.Account{
		ExternalAccountBinding: &acme.ExternalAccountBinding{KID: name, Key: secret},
	}, acme.AcceptTOS)
	if err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return "", c.why(ctx, err)
	}
	account = string(c.acme.KID)
	if a, err := authority.ByAccount(account); err != nil || a.Host != c.guard.host {
		return "", problem(certstatus.Other)
	}
	return account, nil
}

// Close closes the account for good. Its certificates stay valid.
func (c *Client) Close(ctx context.Context) error {
	return c.told(ctx, c.acme.DeactivateReg(ctx))
}

// told is why for a caller outside, where no error has to be nil itself.
func (c *Client) told(ctx context.Context, err error) error {
	if e := c.why(ctx, err); e != nil {
		return e
	}
	return nil
}

// why turns an error of the library into one of ours. The library's holds text
// that the authority chose, and hostnames.
func (c *Client) why(ctx context.Context, err error) *Error {
	if err == nil {
		return nil
	}
	var (
		order  *acme.OrderError
		said   *acme.Error
		failed *url.Error
	)
	switch {
	case final(err):
		return problem(certstatus.Other)
	case ctx.Err() != nil:
		return problem(certstatus.TooSlow)
	case errors.As(err, &order):
		said = order.Problem
	case errors.As(err, &failed):
		return problem(certstatus.NoWay)
	default:
		errors.As(err, &said)
	}
	if said == nil {
		return problem(certstatus.Other)
	}
	return &Error{Problem: problemOf(said), After: time.Duration(c.guard.asked.Load())}
}

// problemOf reads the kind of an error (RFC 8555, section 6.7).
func problemOf(e *acme.Error) certstatus.Problem {
	_, kind, _ := strings.Cut(e.ProblemType, "urn:ietf:params:acme:error:")
	switch {
	case e.StatusCode == http.StatusTooManyRequests, kind == "rateLimited":
		return certstatus.TooMany
	// An account that was closed is "unauthorized" with this number.
	case e.StatusCode == http.StatusUnauthorized:
		return certstatus.Account
	}
	switch kind {
	case "accountDoesNotExist", "badPublicKey", "badSignatureAlgorithm", "externalAccountRequired":
		return certstatus.Account
	case "userActionRequired":
		return certstatus.Agreement
	case "caa", "rejectedIdentifier", "unauthorized", "incorrectResponse":
		return certstatus.Refused
	case "dns":
		return certstatus.TheirDNS
	case "serverInternal":
		return certstatus.NoWay
	}
	if e.StatusCode >= 500 {
		return certstatus.NoWay
	}
	return certstatus.Other
}

func is(err error, kind string) bool {
	var said *acme.Error
	return errors.As(err, &said) && strings.HasSuffix(said.ProblemType, ":"+kind)
}

// again is how long the library waits before it repeats a request, and 0 is
// never. n counts from 1. After "too many requests" it is never: the caller
// comes back later, with a pause that nobody should wait for here. The same for
// a new order that got no good answer: it may have been placed.
func (c *Client) again(n int, req *http.Request, resp *http.Response) time.Duration {
	switch {
	case resp.StatusCode >= 500 && req.URL.String() == c.orders:
		return 0
	case resp.StatusCode >= 500 && n < tries:
		return time.Duration(n) * 2 * time.Second
	// The number that keeps a request from being sent twice was used up.
	case resp.StatusCode == http.StatusBadRequest && n < 2*tries:
		return 100 * time.Millisecond
	}
	return 0
}

var (
	errOtherHost = errors.New("the certificate authority named another host")
	errTooLong   = errors.New("the certificate authority's answer is too long")
)

// guard stands below the library. A redirect comes by here too.
type guard struct {
	host string
	next http.RoundTripper

	// asked is what the last answer said about coming back.
	asked atomic.Int64
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != g.host {
		return nil, errOtherHost
	}
	resp, err := g.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	asked := pause(resp.Header.Get("Retry-After"))
	g.asked.Store(int64(asked))
	if asked != 0 {
		bounded := min(max(asked, shortestPause), longestPause)
		resp.Header.Set("Retry-After", strconv.Itoa(int(bounded/time.Second)))
	} else {
		// One that nobody can read, or that lies in the past: the library would
		// ask again without any pause.
		resp.Header.Del("Retry-After")
	}
	resp.Body = &bounded{ReadCloser: resp.Body, left: largest}
	return resp, nil
}

// pause reads a Retry-After: seconds, or a moment.
func pause(v string) time.Duration {
	if n, err := strconv.Atoi(v); err == nil {
		// More than a year is a year, so that nothing overflows.
		return time.Duration(min(max(n, 0), 365*24*3600)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

// bounded ends an answer that is too long with an error, so that nobody takes
// the beginning for the whole.
type bounded struct {
	io.ReadCloser
	left int
}

func (b *bounded) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errTooLong
	}
	n, err := b.ReadCloser.Read(p[:min(len(p), b.left)])
	b.left -= n
	return n, err
}

// Wait is how long to stay away after err: what the authority asked for, or
// else what the caller would do on its own. At most a day.
func Wait(err error, own time.Duration) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		own = max(own, e.After)
	}
	return min(own, 24*time.Hour)
}

// Problem is the problem in an error of this package.
func Problem(err error) certstatus.Problem {
	var e *Error
	if !errors.As(err, &e) {
		return certstatus.Other
	}
	return cmp.Or(e.Problem, certstatus.Other)
}
