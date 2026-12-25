package lease

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
)

// The three questions.
const (
	pathReport = "/v1/report"
	pathGrant  = "/v1/grant"
	pathMeter  = "/v1/meter"
)

var (
	errOtherCertificate = errors.New("lease: the other side showed another certificate")
	errTooMuch          = errors.New("lease: the other side sent too much")
	errBody             = errors.New("lease: the message says no usable length")
)

// tlsConfig is one side's half of the encryption: TLS 1.3, this side's own
// certificate, and exactly one certificate that it accepts from the other.
//
// It serves both sides, so neither can become looser than the other.
func tlsConfig(own KeyPair, other Certificate) (*tls.Config, error) {
	switch {
	case own.private == nil:
		return nil, errBadKey
	case other.key == nil:
		return nil, errBadCertificate
	case own.certificate.key.Equal(other.key):
		return nil, errSameKey
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{own.tls()},

		// Go's own check asks for a name and an authority. Neither exists here,
		// and either would accept more than the one certificate we know. So it
		// is off on both sides, and VerifyConnection takes its place. TLS still
		// makes the other side prove that it holds the certificate's key.
		InsecureSkipVerify: true,
		ClientAuth:         tls.RequireAnyClientCert,
		VerifyConnection: func(s tls.ConnectionState) error {
			// A resumed session shows no certificate again. There are none, and
			// this is what says so if that ever changes.
			if s.DidResume || len(s.PeerCertificates) != 1 || !bytes.Equal(s.PeerCertificates[0].Raw, other.der) {
				return errOtherCertificate
			}
			return nil
		},
		SessionTicketsDisabled: true,
	}, nil
}

// capped is a connection that stops reading after a number of bytes, whatever
// they are: handshake, headers or message. It is the one bound on memory that
// holds before the other side has proved anything.
type capped struct {
	net.Conn
	left int
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errTooMuch
	}
	if len(p) > c.left {
		p = p[:c.left]
	}
	n, err := c.Conn.Read(p)
	c.left -= n
	return n, err
}

// Both halves of the conversation are written by hand, and read with net/http's
// parsers alone. Its client and its server would bring what this call must not
// have: redirects, proxies, compression, HTTP/2, a second request on one
// connection, a log, and errors that quote the other side.

func requestBytes(path string, body []byte) []byte {
	return withBody("POST "+path+" HTTP/1.1\r\nHost: farcast\r\n", body)
}

func answerBytes(status int, body []byte) []byte {
	return withBody("HTTP/1.1 "+strconv.Itoa(status)+" "+http.StatusText(status)+"\r\n", body)
}

func withBody(head string, body []byte) []byte {
	head += "Content-Type: application/json\r\n" +
		"Content-Length: " + strconv.Itoa(len(body)) + "\r\n" +
		"Connection: close\r\n\r\n"
	return append([]byte(head), body...)
}

// readBody reads a message whose length was given before it. net/http gives -1
// when there was none, and for a body in chunks, which may carry more headers
// behind it. Both are refused, and the length is looked at before memory is
// taken for it.
func readBody(body io.Reader, length int64) ([]byte, error) {
	if length < 0 || length > MaxMessage {
		return nil, errBody
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(body, raw); err != nil {
		return nil, err
	}
	return raw, nil
}
