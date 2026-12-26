package greeting

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"go/build"
	"io"
	"net"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// hello is a greeting taken apart, so that a test can break one piece of it.
type hello struct {
	extensions []extension
	suites     []byte
	behind     []byte // after the extensions, inside the message
	after      []byte // after the message, inside the last record
	piece      int    // the most bytes in one record, 0 for all in one
}

type extension struct {
	kind uint16
	body []byte
}

func sized(size int, body []byte) []byte {
	n := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	return append(n[4-size:], body...)
}

func hostnames(names ...string) extension {
	var list []byte
	for _, n := range names {
		list = append(list, 0)
		list = append(list, sized(2, []byte(n))...)
	}
	return extension{extensionHostname, sized(2, list)}
}

func protocols(names ...string) extension {
	var list []byte
	for _, n := range names {
		list = append(list, sized(1, []byte(n))...)
	}
	return extension{extensionProtocols, sized(2, list)}
}

// tls13 is what a greeting needs besides, for Go's library to look at the name.
var tls13 = extension{43, []byte{2, 3, 4}}

// hidden is where a browser puts an encrypted second hostname. Browsers send it
// filled with chance bytes too, to every site, so that nobody can tell the two
// apart. The name outside is the one that counts.
var hidden = extension{0xfe0d, append([]byte{0, 0, 1, 0, 1, 7}, append(sized(2, make([]byte, 32)), sized(2, make([]byte, 144))...)...)}

func with(e ...extension) hello { return hello{extensions: append(e, tls13)} }

func record(body []byte) []byte { return append([]byte{22, 3, 1}, sized(2, body)...) }

func (h hello) bytes() []byte {
	message := append([]byte{3, 3}, make([]byte, 32)...)
	message = append(message, 0) // no session
	suites := h.suites
	if suites == nil {
		suites = []byte{0x13, 0x01}
	}
	message = append(message, sized(2, suites)...)
	message = append(message, 1, 0) // no compression
	var extensions []byte
	for _, e := range h.extensions {
		extensions = binary.BigEndian.AppendUint16(extensions, e.kind)
		extensions = append(extensions, sized(2, e.body)...)
	}
	message = append(message, sized(2, extensions)...)
	message = append(message, h.behind...)
	message = append(append([]byte{1}, sized(3, message)...), h.after...)

	if h.piece == 0 {
		return record(message)
	}
	var out []byte
	for len(message) > 0 {
		n := min(h.piece, len(message))
		out = append(out, record(message[:n])...)
		message = message[n:]
	}
	return out
}

func TestTheHostnameIsRead(t *testing.T) {
	long := strings.Repeat(strings.Repeat("a", 49)+".", 5) + "exe"
	for name, h := range map[string]hello{
		"alone":                 with(hostnames("site.example")),
		"with protocols":        with(protocols("h2", "http/1.1"), hostnames("site.example")),
		"an unknown extension":  with(extension{0x3a3a, nil}, hostnames("site.example")),
		"a hidden second name":  with(hostnames("site.example"), hidden),
		"one byte in a record":  {extensions: []extension{hostnames("site.example"), tls13}, piece: 1},
		"a few bytes in each":   {extensions: []extension{hostnames("site.example"), tls13}, piece: 7},
		"an address as a name":  with(hostnames("192.0.2.1")),
		"the longest name":      with(hostnames(long)),
		"a name much like ACME": with(protocols("acme-tls/10", "acme-tls"), hostnames("site.example")),
	} {
		raw := h.bytes()
		rest := []byte("not read")
		r := bytes.NewReader(append(bytes.Clone(raw), rest...))
		g, err := Read(r)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if want := "site.example"; g.Hostname != want && g.Hostname != "192.0.2.1" && g.Hostname != long {
			t.Errorf("%s: read %q", name, g.Hostname)
		}
		if !bytes.Equal(g.Raw, raw) {
			t.Errorf("%s: the greeting is not passed on as it came", name)
		}
		if left, _ := io.ReadAll(r); !bytes.Equal(left, rest) {
			t.Errorf("%s: more was read than the greeting", name)
		}
		if again, err := Read(iotest.OneByteReader(bytes.NewReader(raw))); err != nil || again.Hostname != g.Hostname {
			t.Errorf("%s: read byte by byte it is %q, %v", name, again.Hostname, err)
		}
		if library, ok := asGoReadsIt(raw); !ok || library.ServerName != g.Hostname {
			t.Errorf("%s: Go's library reads %q, %v", name, library.ServerName, ok)
		}
	}
}

func TestWhatIsRefused(t *testing.T) {
	name := hostnames("site.example")
	two := hostnames("site.example", "other.example")
	otherKind := extension{extensionHostname, sized(2, append([]byte{1}, sized(2, []byte("site.example"))...))}
	oneByte := with(name).bytes()
	oneByte[4]++ // the record is one byte longer than the greeting in it
	for what, c := range map[string]struct {
		raw  []byte
		want error
	}{
		"nothing":                 {nil, ErrEnded},
		"plain HTTP":              {[]byte("GET / HTTP/1.1\r\nHost: site.example\r\n\r\n"), ErrNotGreeting},
		"an old greeting":         {[]byte{0x80, 0x2e, 1, 3, 1, 0, 0}, ErrNotGreeting},
		"an alert":                {[]byte{21, 3, 1, 0, 2, 1, 0}, ErrNotGreeting},
		"an empty record":         {append([]byte{22, 3, 1, 0, 0}, with(name).bytes()...), ErrNotGreeting},
		"too long a record":       {[]byte{22, 3, 1, 0x40, 1}, ErrNotGreeting},
		"another message":         {record([]byte{2, 0, 0, 1, 0}), ErrNotGreeting},
		"a promise of 16 MB":      {record([]byte{1, 0xff, 0xff, 0xff}), ErrTooLong},
		"cut off":                 {with(name).bytes()[:40], ErrEnded},
		"more in the record":      {hello{extensions: []extension{name, tls13}, after: []byte{0}}.bytes(), ErrNotGreeting},
		"a record that waits":     {oneByte, ErrEnded},
		"more in the message":     {hello{extensions: []extension{name, tls13}, behind: []byte{0}}.bytes(), ErrNotGreeting},
		"half a cipher suite":     {hello{extensions: []extension{name}, suites: []byte{1, 2, 3}}.bytes(), ErrNotGreeting},
		"no hostname":             {with().bytes(), ErrNoHostname},
		"an empty hostname":       {with(hostnames("")).bytes(), ErrNotGreeting},
		"two hostnames":           {with(two).bytes(), ErrHostname},
		"two extensions of names": {with(name, name).bytes(), ErrNotGreeting},
		"another kind of name":    {with(otherKind).bytes(), ErrHostname},
		"capital letters":         {with(hostnames("Site.example")).bytes(), ErrHostname},
		"a dot at the end":        {with(hostnames("site.example.")).bytes(), ErrHostname},
		"a dot in front":          {with(hostnames(".site.example")).bytes(), ErrHostname},
		"a zero byte":             {with(hostnames("site.example\x00.other.example")).bytes(), ErrHostname},
		"too long a name":         {with(hostnames(strings.Repeat("a", 254))).bytes(), ErrHostname},
		"ACME's protocol":         {with(name, protocols(ProtocolACME)).bytes(), ErrProtocol},
		"ACME's protocol, last":   {with(name, protocols("h2", "http/1.1", ProtocolACME)).bytes(), ErrProtocol},
		"the counting line":       {with(protocols("h2", ProtocolCount), name).bytes(), ErrProtocol},
		"an empty protocol":       {with(name, protocols("")).bytes(), ErrNotGreeting},
		"no protocol in the list": {with(name, protocols()).bytes(), ErrNotGreeting},
		"two lists of protocols":  {with(name, protocols("h2"), protocols(ProtocolACME)).bytes(), ErrNotGreeting},
	} {
		g, err := Read(bytes.NewReader(c.raw))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
		if g.Hostname != "" || g.Raw != nil {
			t.Errorf("%s: refused, and something was given all the same", what)
		}
	}
}

// TestTheLimit fills a greeting up to the last byte that is allowed.
func TestTheLimit(t *testing.T) {
	name := hostnames("site.example")
	empty := len(with(name, extension{21, nil}).bytes())
	full := with(name, extension{21, make([]byte, MaxBytes-empty)}).bytes()
	if len(full) != MaxBytes {
		t.Fatalf("the test made %d bytes", len(full))
	}
	if _, err := Read(bytes.NewReader(full)); err != nil {
		t.Errorf("a greeting of 16 KiB: %v", err)
	}
	more := with(name, extension{21, make([]byte, MaxBytes-empty+1)}).bytes()
	r := bytes.NewReader(more)
	if _, err := Read(r); !errors.Is(err, ErrTooLong) {
		t.Errorf("one byte more: %v", err)
	}
	if r.Len() != len(more)-recordHeader {
		t.Error("a record that is too long was read before it was refused")
	}
	// Many small records reach the limit by their own headers.
	small := hello{extensions: []extension{name, {21, make([]byte, 4000)}, tls13}, piece: 1}.bytes()
	if _, err := Read(bytes.NewReader(small)); !errors.Is(err, ErrTooLong) {
		t.Errorf("4000 records of one byte: %v", err)
	}
}

// TestARealGreeting reads what Go's own client sends.
func TestARealGreeting(t *testing.T) {
	visitor, entrance := net.Pipe()
	defer func() { _ = entrance.Close() }()
	go func() {
		c := tls.Client(visitor, &tls.Config{ServerName: "site.example", NextProtos: []string{"h2", "http/1.1"}})
		_ = c.Handshake()
	}()
	_ = entrance.SetDeadline(time.Now().Add(10 * time.Second))
	g, err := Read(entrance)
	if err != nil || g.Hostname != "site.example" {
		t.Errorf("%q, %v", g.Hostname, err)
	}
}

// TestAnErrorNamesNobody checks that an address in a connection's own error
// does not get out.
func TestAnErrorNamesNobody(t *testing.T) {
	broken := &net.OpError{Op: "read", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 7)}, Err: errors.New("reset")}
	_, err := Read(iotest.ErrReader(broken))
	if !errors.Is(err, ErrEnded) || errors.Is(err, broken) || strings.Contains(err.Error(), "192.0.2.7") {
		t.Errorf("%v", err)
	}
}

func TestOnlyWhatReadsBytes(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range pkg.Imports {
		if path != "errors" && path != "io" {
			t.Errorf("the package imports %s. It reads what strangers send, and needs nothing but errors and io", path)
		}
	}
}

// asGoReadsIt gives a greeting to Go's TLS library, as the door does, and
// returns what the library read out of it. ok is false if it refused it.
func asGoReadsIt(raw []byte) (info tls.ClientHelloInfo, ok bool) {
	stop := errors.New("enough")
	c := tls.Server(&onlyReads{r: bytes.NewReader(raw)}, &tls.Config{
		GetConfigForClient: func(i *tls.ClientHelloInfo) (*tls.Config, error) {
			info, ok = *i, true
			return nil, stop
		},
	})
	_ = c.Handshake()
	return info, ok
}

type onlyReads struct {
	net.Conn
	r io.Reader
}

func (c *onlyReads) Read(b []byte) (int, error)  { return c.r.Read(b) }
func (c *onlyReads) Write(b []byte) (int, error) { return len(b), nil }
func (c *onlyReads) Close() error                { return nil }

// FuzzRead holds the package to its promise: what it accepts, Go's library
// reads the same way or refuses.
func FuzzRead(f *testing.F) {
	name := hostnames("site.example")
	for _, h := range []hello{
		with(name),
		with(name, protocols("h2", "http/1.1"), hidden),
		with(protocols("h2", ProtocolACME), name),
		with(hostnames("site.example", "other.example")),
		with(name, hostnames("other.example")),
		{extensions: []extension{name, protocols("h2"), tls13}, piece: 9},
		{extensions: []extension{name, tls13}, after: []byte{1, 0, 0, 0}},
	} {
		f.Add(h.bytes())
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		g, err := Read(bytes.NewReader(raw))
		if err != nil {
			if g.Hostname != "" || g.Raw != nil {
				t.Errorf("refused, and something was given all the same: %+v", g)
			}
			return
		}
		if !bytes.HasPrefix(raw, g.Raw) || len(g.Raw) > MaxBytes || g.Hostname == "" {
			t.Errorf("accepted %q with %d bytes", g.Hostname, len(g.Raw))
		}
		library, ok := asGoReadsIt(g.Raw)
		if !ok {
			return
		}
		if library.ServerName != g.Hostname {
			t.Errorf("this package reads %q, and Go's library %q", g.Hostname, library.ServerName)
		}
		for _, p := range library.SupportedProtos {
			if p == ProtocolACME || p == ProtocolCount {
				t.Errorf("Go's library reads the protocol %q, and this package let it through", p)
			}
		}
	})
}
