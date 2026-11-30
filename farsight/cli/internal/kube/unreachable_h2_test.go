package kube

// The HTTP/2 rows of the cluster API path's classifier (unreachable). GKE's
// DNS endpoint negotiates h2 (newTransport's ForceAttemptHTTP2), and on h2
// the answers net/http cannot parse are other errors than on HTTP/1.1, each
// quoting what the server sent: a GOAWAY's debug data (GoAwayError's
// debug=%q), and a response header's or trailer's name that is no valid
// field name, or an unknown pseudo-header (a StreamError whose cause quotes
// the name; go1.27.4 src/net/http/internal/http2/errors.go). The server here
// writes its HTTP/2 frames itself, with the standard library alone (kube's
// tests import nothing else: doc_test.go, TestKubeImportsOnlyItsFour), so it
// can send what no conforming server would.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// The HTTP/2 frame types, flags and error codes the rows write (RFC 9113 §4,
// §6, §7), and the client's connection preface (§3.4).
const (
	h2Data      byte = 0x0
	h2Headers   byte = 0x1
	h2RSTStream byte = 0x3
	h2Settings  byte = 0x4
	h2GoAway    byte = 0x7

	h2EndStream  byte = 0x1
	h2Ack        byte = 0x1
	h2EndHeaders byte = 0x4

	h2NoError       uint32 = 0x0
	h2ProtocolError uint32 = 0x1
	h2InternalError uint32 = 0x2

	h2ClientPreface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
)

// h2Frames writes one server connection's frames.
type h2Frames struct{ w io.Writer }

func (f h2Frames) frame(typ, flags byte, stream uint32, payload []byte) {
	n := len(payload)
	b := append(make([]byte, 0, 9+n), byte(n>>16), byte(n>>8), byte(n), typ, flags)
	b = binary.BigEndian.AppendUint32(b, stream)
	_, _ = f.w.Write(append(b, payload...))
}

// headers sends one HEADERS frame holding fields, a name then its value in
// turn, ending the stream when end is true.
func (f h2Frames) headers(stream uint32, end bool, fields ...string) {
	flags := h2EndHeaders
	if end {
		flags |= h2EndStream
	}
	f.frame(h2Headers, flags, stream, hpackLiterals(fields...))
}

func (f h2Frames) data(stream uint32, s string) { f.frame(h2Data, 0, stream, []byte(s)) }

func (f h2Frames) goAway(last, code uint32, debug string) {
	p := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, last), code)
	f.frame(h2GoAway, 0, 0, append(p, debug...))
}

func (f h2Frames) rstStream(stream, code uint32) {
	f.frame(h2RSTStream, 0, stream, binary.BigEndian.AppendUint32(nil, code))
}

// hpackLiterals encodes fields, a name then its value in turn, each pair a
// literal header field without indexing with a literal name, neither string
// Huffman-coded (RFC 7541 §6.2.2): the representation every decoder takes
// whatever its table holds, which carries any name, a valid one or not.
func hpackLiterals(fields ...string) []byte {
	var b []byte
	for i := 0; i+1 < len(fields); i += 2 {
		b = hpackString(append(b, 0x00), fields[i])
		b = hpackString(b, fields[i+1])
	}
	return b
}

// hpackString appends s as a string literal: its length, a 7-bit-prefix
// integer with the Huffman bit clear (RFC 7541 §5.1, §5.2), then its bytes.
func hpackString(b []byte, s string) []byte {
	n := len(s)
	if n < 0x7f {
		b = append(b, byte(n))
	} else {
		b = append(b, 0x7f)
		for n -= 0x7f; n >= 0x80; n >>= 7 {
			b = append(b, byte(n&0x7f)|0x80)
		}
		b = append(b, byte(n))
	}
	return append(b, s...)
}

// h2ServerIdentity is a self-signed certificate for 127.0.0.1, and its PEM,
// which the client's endpoint takes as its cluster CA.
func h2ServerIdentity(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "h2 cluster"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// authRecorder records the Authorization header of every request it sends,
// as apiTransport set it.
type authRecorder struct {
	inner http.RoundTripper
	seen  func(string)
}

func (r authRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.seen(req.Header.Get("Authorization"))
	return r.inner.RoundTrip(req)
}

// h2Cluster is a loopback TLS server that speaks HTTP/2 alone (ALPN h2), and
// a client of it built by newClient with leakBearer as its token. On each
// connection the server reads the client's preface, sends its own empty
// SETTINGS, acknowledges the client's, and answers the first request's
// HEADERS with answer. Then it reads on: until the test ends when hold is
// true, else for a moment, so that what the client sends back is read and
// its close is a clean one rather than a reset that could cut the answer
// short, and closes. It decodes no HPACK: the bearer a request carried is
// what apiTransport set on it, which seen records.
type h2Cluster struct {
	c *Client

	mu    sync.Mutex
	proto string // what the last connection negotiated
	auth  string // the Authorization the last request carried
}

func (h *h2Cluster) seen() (proto, auth string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.proto, h.auth
}

func newH2Cluster(t *testing.T, answer func(f h2Frames, stream uint32), hold bool, headerTimeout time.Duration) *h2Cluster {
	t.Helper()
	cert, caPEM := h2ServerIdentity(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &h2Cluster{}
	var wg sync.WaitGroup
	var connMu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = l.Close()
		connMu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		connMu.Unlock()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			connMu.Lock()
			conns = append(conns, raw)
			connMu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { _ = raw.Close() }()
				h.serve(tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2"}, MinVersion: tls.VersionTLS12}), answer, hold)
			}()
		}
	}()
	ep, err := ParseEndpoint(l.Addr().String(), "", caPEM)
	if err != nil {
		t.Fatal(err)
	}
	if h.c, err = newClient(Config{Endpoint: ep, Credential: Credential{Email: loopbackEmail}, Identity: Writer}, staticMint(leakBearer)); err != nil {
		t.Fatal(err)
	}
	if headerTimeout > 0 {
		SetResponseHeaderTimeout(h.c, headerTimeout)
	}
	record := func(a string) {
		h.mu.Lock()
		h.auth = a
		h.mu.Unlock()
	}
	for _, hc := range []*http.Client{h.c.api, h.c.follow} {
		at := hc.Transport.(*apiTransport)
		at.inner = authRecorder{inner: at.inner, seen: record}
	}
	return h
}

func (h *h2Cluster) serve(tc *tls.Conn, answer func(f h2Frames, stream uint32), hold bool) {
	defer func() { _ = tc.Close() }()
	if err := tc.Handshake(); err != nil {
		return
	}
	h.mu.Lock()
	h.proto = tc.ConnectionState().NegotiatedProtocol
	h.mu.Unlock()
	preface := make([]byte, len(h2ClientPreface))
	if _, err := io.ReadFull(tc, preface); err != nil || string(preface) != h2ClientPreface {
		return
	}
	f := h2Frames{w: tc}
	f.frame(h2Settings, 0, 0, nil)
	answered := false
	for {
		var hdr [9]byte
		if _, err := io.ReadFull(tc, hdr[:]); err != nil {
			return
		}
		n := int64(hdr[0])<<16 | int64(hdr[1])<<8 | int64(hdr[2])
		if _, err := io.CopyN(io.Discard, tc, n); err != nil {
			return
		}
		typ, flags, stream := hdr[3], hdr[4], binary.BigEndian.Uint32(hdr[5:])&0x7fffffff
		switch {
		case typ == h2Settings && flags&h2Ack == 0:
			f.frame(h2Settings, h2Ack, 0, nil)
		case typ == h2Headers && !answered:
			answered = true
			answer(f, stream)
			if !hold {
				_ = tc.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			}
		}
	}
}

// TestAnHTTP2AnswerNetHTTPCannotParseNeverCarriesTheBearer: over HTTP/2,
// through a real client, against a server trusted by the endpoint's CA whose
// malformed answer echoes the bearer the request carried, the bearer is in
// no error of the tree. Each row checks that the connection negotiated h2
// and that the request carried the bearer the server echoes.
//
// Without the fix (the old unreachable, which kept ue.Err.Error() as its
// words and the whole *url.Error as its cause), the GOAWAY rows, the header
// and pseudo-header rows and the trailer rows carry the bearer in the
// error's text: GoAwayError quotes its debug data, and a StreamError quotes
// the field's name. The ":status" and RST_STREAM rows pin wording alone, as
// Go words both in fixed text. HTTP/2's response-header timeout is no
// context's error (an internal httpError whose Timeout is true): it reads
// "timed out", and unreachable makes it context.DeadlineExceeded's, so cli
// reads it as a timeout as it does HTTP/1.1's.
func TestAnHTTP2AnswerNetHTTPCannotParseNeverCarriesTheBearer(t *testing.T) {
	const (
		list    = "kube: GET /api/v1/namespaces: the API server could not be reached: "
		logPath = "kube: GET /api/v1/namespaces/a/pods/p/log: the API server could not be reached: "
		echo    = "Bearer " + leakBearer
		jsonCT  = "application/json"
		textCT  = "text/plain"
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
	unreachableOnly := []string{"ErrUnreachable"}
	for _, row := range []struct {
		name          string
		answer        func(f h2Frames, s uint32)
		hold          bool
		headerTimeout time.Duration
		read          func(c *Client) (string, error)
		want          string   // the whole text
		written       string   // what a log read wrote before the failure
		sentinel      []string // the cliSentinels the error is
	}{
		{"a GOAWAY before the answer, its debug data the bearer", func(f h2Frames, s uint32) {
			f.goAway(s, h2ProtocolError, echo)
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a GOAWAY NO_ERROR before the answer, its debug data the bearer", func(f h2Frames, s uint32) {
			f.goAway(s, h2NoError, echo)
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a GOAWAY mid-body (readCapped), its debug data the bearer", func(f h2Frames, s uint32) {
			f.headers(s, false, ":status", "200", "content-type", jsonCT)
			f.data(s, `{"kind":"NamespaceList",`)
			f.goAway(s, h2ProtocolError, echo)
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a response header named after the bearer", func(f h2Frames, s uint32) {
			f.headers(s, true, ":status", "200", echo, "x")
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a pseudo-header named after the bearer", func(f h2Frames, s uint32) {
			f.headers(s, true, ":status", "200", ":"+strings.ReplaceAll(echo, " ", "-"), "x")
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		// Wording: Go words a :status that is no number in fixed text.
		{"a :status that is the bearer", func(f h2Frames, s uint32) {
			f.headers(s, true, ":status", echo)
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a trailer named after the bearer (readCapped)", func(f h2Frames, s uint32) {
			f.headers(s, false, ":status", "200", "content-type", jsonCT)
			f.data(s, `{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`)
			f.headers(s, true, echo, "x")
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"a followed log, a GOAWAY mid-body, its debug data the bearer", func(f h2Frames, s uint32) {
			f.headers(s, false, ":status", "200", "content-type", textCT)
			f.data(s, "line one\n")
			f.goAway(s, h2ProtocolError, echo)
		}, false, 0, streamLog(true), logPath + "no readable answer", "line one\n", unreachableOnly},
		{"a log, a trailer named after the bearer", func(f h2Frames, s uint32) {
			f.headers(s, false, ":status", "200", "content-type", textCT)
			f.data(s, "line one\n")
			f.headers(s, true, echo, "x")
		}, false, 0, streamLog(false), logPath + "no readable answer", "line one\n", unreachableOnly},
		// Wording: a reset stream is "stream error: ...; INTERNAL_ERROR;
		// received from peer", which quotes nothing.
		{"a RST_STREAM", func(f h2Frames, s uint32) {
			f.rstStream(s, h2InternalError)
		}, false, 0, listNamespaces, list + "no readable answer", "", unreachableOnly},
		{"an answer whose headers never come", func(h2Frames, uint32) {},
			true, 100 * time.Millisecond, listNamespaces, list + "timed out", "", []string{"ErrUnreachable", "context.DeadlineExceeded"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newH2Cluster(t, row.answer, row.hold, row.headerTimeout)
			written, err := row.read(h.c)
			proto, auth := h.seen()
			if proto != "h2" {
				t.Fatalf("the connection negotiated %q, not h2", proto)
			}
			if auth != echo {
				t.Fatalf("the request carried Authorization %q; the echo is not the bearer", auth)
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
			onlySentinels(t, row.name, err, row.sentinel...)
			leakFree(t, row.name, err, leakMarkers...)
			noNilInTree(t, row.name, err)
		})
	}
}
