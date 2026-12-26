// Package greeting reads the first message of a visitor's encrypted connection
// ([ADR 0026] decision 5).
//
// A browser says in it, before anything is encrypted, which hostname it wants.
// The visitors' entrance needs nothing more to know which application the
// connection belongs to. It passes the greeting on as it came and opens
// nothing.
//
// # Why it is strict
//
// The door in the application's Pod reads the same bytes again, with Go's TLS
// library, and picks the certificate from them. If the two could read two
// different hostnames out of one greeting, the entrance would bring a visitor
// to one application under the name of another. So this package accepts less
// than the library does, never more. A test gives both the same greetings.
//
// Every byte here was chosen by a stranger. Memory is bounded by MaxBytes, no
// error carries anything that was read, and the package logs nothing. It uses
// no TLS, HTTP or certificate library.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package greeting

import (
	"errors"
	"io"
)

// MaxBytes is the longest greeting that is read, with the headers of the
// records it comes in. A browser's is about 2 KiB.
const MaxBytes = 16 << 10

// Protocols that nobody outside may ask for, wherever they stand in the list.
const (
	// ProtocolACME is how a certificate authority asks a server to prove that a
	// hostname is its own (RFC 8737). Answered by an application, it would give
	// the application a certificate for the hostname.
	ProtocolACME = "acme-tls/1"

	// ProtocolCount is the counting line between the entrance and the doors,
	// for forms (decision 15). It is not built yet, and is refused from the
	// first day, so that no older entrance ever lets a stranger ask for it.
	ProtocolCount = "farcast-count/1"
)

// Why a greeting is refused. The visitor is told nothing. These are for the
// counts of the entrance, and none carries what the visitor sent.
var (
	ErrEnded       = errors.New("the connection ended, or was too slow, before the greeting was complete")
	ErrNotGreeting = errors.New("it does not begin with the greeting of an encrypted connection")
	ErrTooLong     = errors.New("the greeting is longer than 16 KiB")
	ErrNoHostname  = errors.New("the greeting names no hostname")
	ErrHostname    = errors.New("the greeting names something that is not a hostname as browsers write it")
	ErrProtocol    = errors.New("the greeting asks for a protocol that is not for visitors")
)

// Greeting is what the entrance needs to know of a visitor.
type Greeting struct {
	// Hostname is in lower case and has no dot at the end. That it is a
	// published one is for the caller to look up, byte for byte.
	Hostname string

	// Raw is every byte that was read, and nothing was read beyond it. The door
	// gets these bytes first.
	Raw []byte
}

const (
	recordHeader    = 5
	recordHandshake = 22
	recordMost      = 1 << 14

	messageHeader = 4
	messageHello  = 1

	extensionHostname  = 0
	extensionProtocols = 16
)

// Read reads one greeting from r, and not one byte more. The caller sets the
// time limit on r.
//
// The error is one of this package's own. What r reported is not passed on,
// because an error of a connection names the visitor's address.
func Read(r io.Reader) (Greeting, error) {
	raw := make([]byte, 0, 2<<10)
	next := func(n int) ([]byte, error) {
		if len(raw)+n > MaxBytes {
			return nil, ErrTooLong
		}
		at := len(raw)
		raw = append(raw, make([]byte, n)...)
		if _, err := io.ReadFull(r, raw[at:]); err != nil {
			return nil, ErrEnded
		}
		return raw[at:], nil
	}

	// A greeting may come in more than one record. message is what they hold
	// together.
	var message []byte
	need := messageHeader
	for len(message) < need {
		head, err := next(recordHeader)
		if err != nil {
			return Greeting{}, err
		}
		n := int(head[3])<<8 | int(head[4])
		if head[0] != recordHandshake || head[1] != 3 || n == 0 || n > recordMost {
			return Greeting{}, ErrNotGreeting
		}
		body, err := next(n)
		if err != nil {
			return Greeting{}, err
		}
		message = append(message, body...)

		if message[0] != messageHello {
			return Greeting{}, ErrNotGreeting
		}
		if len(message) >= messageHeader {
			need = messageHeader + (int(message[1])<<16 | int(message[2])<<8 | int(message[3]))
			if need > MaxBytes {
				return Greeting{}, ErrTooLong
			}
		}
	}
	if len(message) != need {
		// Something follows the greeting in its last record. A browser cannot
		// say anything more before it has an answer.
		return Greeting{}, ErrNotGreeting
	}
	hostname, err := parse(message[messageHeader:])
	if err != nil {
		return Greeting{}, err
	}
	return Greeting{Hostname: hostname, Raw: raw}, nil
}

// parse reads the inside of the message (RFC 8446, section 4.1.2).
func parse(message []byte) (string, error) {
	m := reader(message)
	_, version := m.take(2)
	_, random := m.take(32)
	_, session := m.block(1)
	suites, hasSuites := m.block(2)
	_, compression := m.block(1)
	extensions, hasExtensions := m.block(2)
	if !version || !random || !session || !hasSuites || len(suites)%2 != 0 ||
		!compression || !hasExtensions || len(m) != 0 {
		return "", ErrNotGreeting
	}

	hostname := ""
	seen := map[int]bool{}
	for len(extensions) > 0 {
		kind, hasKind := extensions.number(2)
		body, hasBody := extensions.block(2)
		// The same extension twice has two answers to one question.
		if !hasKind || !hasBody || seen[kind] {
			return "", ErrNotGreeting
		}
		seen[kind] = true

		var err error
		switch kind {
		case extensionHostname:
			hostname, err = parseHostname(body)
		case extensionProtocols:
			err = checkProtocols(body)
		}
		if err != nil {
			return "", err
		}
	}
	if hostname == "" {
		return "", ErrNoHostname
	}
	return hostname, nil
}

// parseHostname reads the extension that names the hostname (RFC 6066, section
// 3). The form allows a list of names of several kinds. Nobody has ever used
// that, and only a list of one name of the one kind there is gets through.
func parseHostname(body reader) (string, error) {
	list, ok := body.block(2)
	if !ok || len(body) != 0 {
		return "", ErrNotGreeting
	}
	kind, hasKind := list.number(1)
	name, hasName := list.block(2)
	switch {
	case !hasKind || !hasName || len(name) == 0:
		return "", ErrNotGreeting
	case kind != 0 || len(list) != 0 || !plain(name):
		return "", ErrHostname
	}
	return string(name), nil
}

// plain reports whether name is written with the characters that a published
// hostname has. Whether it is a published one, the table of the entrance says.
func plain(name []byte) bool {
	for _, c := range name {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return false
		}
	}
	return len(name) <= 253 && name[0] != '.' && name[len(name)-1] != '.'
}

// checkProtocols refuses a greeting that asks for a protocol of the machinery
// behind the site (RFC 7301, section 3.1). A greeting without any is fine.
func checkProtocols(body reader) error {
	list, ok := body.block(2)
	if !ok || len(body) != 0 || len(list) == 0 {
		return ErrNotGreeting
	}
	for len(list) > 0 {
		name, ok := list.block(1)
		if !ok || len(name) == 0 {
			return ErrNotGreeting
		}
		if s := string(name); s == ProtocolACME || s == ProtocolCount {
			return ErrProtocol
		}
	}
	return nil
}

// reader takes values off the front of a message. Every method reports whether
// the message was long enough.
type reader []byte

func (r *reader) take(n int) ([]byte, bool) {
	if len(*r) < n {
		return nil, false
	}
	out := (*r)[:n]
	*r = (*r)[n:]
	return out, true
}

// number is a number of size bytes, the highest first.
func (r *reader) number(size int) (int, bool) {
	raw, ok := r.take(size)
	n := 0
	for _, b := range raw {
		n = n<<8 | int(b)
	}
	return n, ok
}

// block is a value with its length in front of it, which takes size bytes.
func (r *reader) block(size int) (reader, bool) {
	n, ok := r.number(size)
	if !ok {
		return nil, false
	}
	return r.take(n)
}
