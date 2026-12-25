package lease

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// EntranceClient is how TechnoCore asks one Pod's visitors' entrance.
type EntranceClient struct{ caller }

// MeterClient is how TechnoCore asks one Pod's separate meter. It is a type of
// its own, because the two have different ports, keys and certificates, and
// neither answers for the other.
type MeterClient struct{ caller }

// NewEntranceClient calls the entrance at address, which is the Pod's own IP
// address and LeasePort. own is TechnoCore's pair, entrance the one certificate
// that the entrance may show.
//
// The address is a number and not a name, so no DNS answer can lead the call
// elsewhere. A Pod that got the address of an entrance that is gone cannot
// show its certificate.
func NewEntranceClient(address netip.AddrPort, own KeyPair, entrance Certificate) (*EntranceClient, error) {
	c, err := newCaller("the visitors' entrance", address, own, entrance)
	if err != nil {
		return nil, err
	}
	return &EntranceClient{c}, nil
}

// NewMeterClient calls the separate meter at address, which is the Pod's own
// IP address and MeterPort.
func NewMeterClient(address netip.AddrPort, own KeyPair, meter Certificate) (*MeterClient, error) {
	c, err := newCaller("the separate meter", address, own, meter)
	if err != nil {
		return nil, err
	}
	return &MeterClient{c}, nil
}

// Report asks the entrance what it has sent. Every error is a *CallError.
//
// The report is the entrance's own word, and may hold any number: see Report
// and Follows before any of it is charged.
func (c *EntranceClient) Report(ctx context.Context) (Report, error) {
	return ask[Report](ctx, c.caller, pathReport, nil)
}

// Grant gives the entrance a grant and returns the report it answers with, in
// which the grant is in force.
//
// g is not sent if the entrance could not accept it (ErrMessage). Any other
// error is a *CallError, and then the entrance may hold the grant all the
// same: count it as given.
func (c *EntranceClient) Grant(ctx context.Context, g Grant) (Report, error) {
	body, err := EncodeGrant(g)
	if err != nil {
		return Report{}, err
	}
	r, err := ask[Report](ctx, c.caller, pathGrant, body)
	if err != nil {
		return Report{}, err
	}
	// A yes that the report beside it contradicts is not a yes. A higher
	// number is right: a second kernel may have been faster, and its grant may
	// allow less. More than g allows is right too, where more was taken before
	// it came. Numbers that are too high are for the caller to judge.
	if r.Boot != g.Boot || r.GrantNumber < g.Number || (g.State == Open && r.GrantNumber == g.Number && r.Allowed < g.Allowed) {
		return Report{}, c.failed(ErrAnswer)
	}
	return r, nil
}

// Meter asks the separate meter what the Pod has sent. Every error is a
// *CallError.
func (c *MeterClient) Meter(ctx context.Context) (Meter, error) {
	return ask[Meter](ctx, c.caller, pathMeter, nil)
}

// caller makes one call at a time to one address. It keeps no connection, so
// several calls may run together.
type caller struct {
	part    string
	address string
	config  *tls.Config
	timeout time.Duration // Timeout; tests shorten it
}

func newCaller(part string, address netip.AddrPort, own KeyPair, other Certificate) (caller, error) {
	if !address.IsValid() || address.Port() == 0 {
		return caller{}, errors.New("lease: " + part + " has no address yet")
	}
	config, err := tlsConfig(own, other)
	if err != nil {
		return caller{}, err
	}
	return caller{part: part, address: address.String(), config: config, timeout: Timeout}, nil
}

func (c caller) failed(err error) error { return &CallError{Part: c.part, Err: err} }

func ask[M message](ctx context.Context, c caller, path string, body []byte) (M, error) {
	var none M
	raw, err := c.call(ctx, path, body)
	if err != nil {
		return none, c.failed(err)
	}
	m, err := decode[M](raw)
	switch {
	case errors.Is(err, errOtherVersion):
		return none, c.failed(ErrVersion)
	case err != nil:
		return none, c.failed(ErrAnswer)
	}
	return m, nil
}

// call opens a connection, asks one question and closes it. It returns only
// errors with fixed texts.
func (c caller) call(ctx context.Context, path string, body []byte) ([]byte, error) {
	// The one deadline. It runs from before the first packet, and nothing the
	// other side does can move it.
	limited, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	conn, err := new(net.Dialer).DialContext(limited, "tcp", c.address)
	if err != nil {
		if ended := why(ctx, limited); ended != nil {
			return nil, ended
		}
		return nil, connecting(err, tooLate(ctx, limited))
	}
	// The connection itself is closed, never the TLS session on it: ending a
	// session politely may wait five seconds more for a peer that stopped
	// reading.
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(limited, func() { _ = conn.Close() })
	defer stop()

	raw, err := c.exchange(limited, conn, path, body)
	if ended := why(ctx, limited); ended != nil && err != nil {
		return nil, ended
	}
	return raw, err
}

// why says what ended the call: the caller, or the time for it. It is nil
// while neither has.
func why(ctx, limited context.Context) error {
	switch {
	case ctx.Err() != nil:
		return ErrGaveUp
	case limited.Err() != nil:
		return ErrTimeout
	}
	return nil
}

// tooLate is the error for the moment when limited's time is over. That time
// is the caller's own where the caller gave less than one call may take, and
// then "within 5 seconds" would be wrong.
func tooLate(ctx, limited context.Context) error {
	if own, ok := ctx.Deadline(); ok {
		if end, _ := limited.Deadline(); end.Equal(own) {
			return ErrGaveUp
		}
	}
	return ErrTimeout
}

func (c caller) exchange(ctx context.Context, conn net.Conn, path string, body []byte) ([]byte, error) {
	secure := tls.Client(&capped{Conn: conn, left: maxWire}, c.config)
	if err := secure.HandshakeContext(ctx); err != nil {
		if errors.Is(err, errOtherCertificate) {
			return nil, ErrCertificate
		}
		return nil, reading(err)
	}
	if _, err := secure.Write(requestBytes(path, body)); err != nil {
		return nil, reading(err)
	}
	return readAnswer(bufio.NewReader(secure))
}

// readAnswer reads the one answer and leaves whatever comes behind it.
func readAnswer(r *bufio.Reader) ([]byte, error) {
	// The body is never closed: that would read the rest of it first, and the
	// connection below it is closed anyway.
	answer, err := http.ReadResponse(r, nil)
	if err != nil {
		return nil, reading(err)
	}
	switch answer.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrVersion
	case http.StatusConflict:
		return nil, ErrRefused
	case http.StatusInternalServerError:
		return nil, ErrUnable
	default: // a redirect among them, which is an answer like any other
		return nil, ErrAnswer
	}
	raw, err := readBody(answer.Body, answer.ContentLength)
	if err != nil {
		return nil, ErrAnswer // also when it ends early: an answer had begun
	}
	return raw, nil
}

// connecting sorts an error from the dialer. It has a timer of its own for the
// same deadline, which may ring before the context's does. late is what to say
// then.
func connecting(err, late error) error {
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return late
	}
	return ErrUnreachable
}

// badCertificate is what TLS sends when a side's own check of the other's
// certificate failed (RFC 8446, section 6). Our server refuses TechnoCore for
// no other reason.
const badCertificate = tls.AlertError(42)

// reading sorts an error from the connection: a refusal of our certificate, a
// silent end, or a wrong answer. The error itself goes no further: TLS and
// HTTP errors may quote what came in.
//
// The first two need different advice. New keys help against the one and
// change nothing for an entrance that was just starting.
func reading(err error) error {
	// crypto/tls reports the other side's refusal as a "remote error" and a
	// broken record as a "local error". The rest are the machine's own: a
	// connection that was reset or closed.
	var network *net.OpError
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return ErrNoAnswer
	case !errors.As(err, &network), network.Op == "local error":
		return ErrAnswer
	case network.Op != "remote error":
		return ErrNoAnswer
	case network.Err.Error() == badCertificate.Error(): // its type is private to crypto/tls
		return ErrOwnCertificate
	}
	return ErrAnswer
}
