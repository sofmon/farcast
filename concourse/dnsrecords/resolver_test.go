package dnsrecords

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// zone is a DNS server for tests. The keys are a name in lower case and a type.
type zone struct {
	caa   map[string][]string // tag=value, or a raw record after "raw:"
	txt   map[string][]string
	addr  map[string][]string // addresses of both kinds, or raw data after "raw:" and its kind
	alias map[string]string
	none  []string // names that do not exist
	fails map[string]dnsmessage.RCode
	quiet []string                   // names that get no answer
	only  map[string]dnsmessage.Type // names that get an answer for one type alone
	big   []string                   // names whose answer is cut short on UDP
	// nothing is what the zone says about how long a "there is none" may be
	// kept: the two numbers of its SOA record.
	nothing []uint32
	// before sends something else first.
	before func(q dnsmessage.Question, id uint16) [][]byte

	mu    sync.Mutex
	asked []string
}

func name(s string) dnsmessage.Name { return dnsmessage.MustNewName(s + ".") }

func (z *zone) answer(message []byte, stream bool) [][]byte {
	var p dnsmessage.Parser
	head, err := p.Start(message)
	if err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	asked := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
	z.mu.Lock()
	z.asked = append(z.asked, asked)
	z.mu.Unlock()
	if typ, some := z.only[asked]; slices.Contains(z.quiet, asked) || some && typ != q.Type {
		return nil
	}
	var out [][]byte
	if z.before != nil {
		out = z.before(q, head.ID)
	}
	reply := dnsmessage.Header{ID: head.ID, Response: true, RecursionAvailable: true, RCode: z.fails[asked]}
	if slices.Contains(z.none, asked) {
		reply.RCode = dnsmessage.RCodeNameError
	}
	reply.Truncated = !stream && slices.Contains(z.big, asked)
	b := dnsmessage.NewBuilder(nil, reply)
	b.EnableCompression()
	must(b.StartQuestions())
	must(b.Question(q))
	must(b.StartAnswers())
	h := func(of string, t dnsmessage.Type) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name(of), Type: t, Class: dnsmessage.ClassINET, TTL: 60}
	}
	at := asked
	for range 40 {
		next, ok := z.alias[at]
		if !ok {
			break
		}
		must(b.CNAMEResource(h(at, dnsmessage.TypeCNAME), dnsmessage.CNAMEResource{CNAME: name(next)}))
		at = next
	}
	switch q.Type {
	case typeCAA:
		for _, r := range z.caa[at] {
			raw, isRaw := strings.CutPrefix(r, "raw:")
			data := []byte(raw)
			if !isRaw {
				tag, value, _ := strings.Cut(r, "=")
				data = append(append([]byte{0, byte(len(tag))}, tag...), value...)
			}
			must(b.UnknownResource(h(at, typeCAA), dnsmessage.UnknownResource{Type: typeCAA, Data: data}))
		}
	case dnsmessage.TypeA, dnsmessage.TypeAAAA:
		for _, r := range z.addr[at] {
			var data []byte
			if raw, isRaw := strings.CutPrefix(r, "raw:"+q.Type.String()+":"); isRaw {
				data = []byte(raw)
			} else if ip, err := netip.ParseAddr(r); err == nil && ip.Is4() == (q.Type == dnsmessage.TypeA) {
				data = ip.AsSlice()
			} else {
				continue
			}
			must(b.UnknownResource(h(at, q.Type), dnsmessage.UnknownResource{Type: q.Type, Data: data}))
		}
	case dnsmessage.TypeTXT:
		for _, r := range z.txt[at] {
			must(b.TXTResource(h(at, dnsmessage.TypeTXT), dnsmessage.TXTResource{TXT: strings.Split(r, "|")}))
		}
	}
	z.mu.Lock()
	nothing := z.nothing
	z.mu.Unlock()
	if nothing != nil {
		must(b.StartAuthorities())
		must(b.NSResource(dnsmessage.ResourceHeader{Name: name("example"), Class: dnsmessage.ClassINET, TTL: 9999}, dnsmessage.NSResource{NS: name("ns.example")}))
		must(b.SOAResource(dnsmessage.ResourceHeader{Name: name("example"), Class: dnsmessage.ClassINET, TTL: nothing[0]},
			dnsmessage.SOAResource{NS: name("ns.example"), MBox: name("me.example"), MinTTL: nothing[1]}))
	}
	message, err = b.Finish()
	must(err)
	return append(out, message)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// serve answers on UDP and on TCP, at one port.
func (z *zone) serve(t *testing.T) netip.AddrPort {
	t.Helper()
	var u net.PacketConn
	var l net.Listener
	for range 20 {
		var err error
		if u, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if l, err = net.Listen("tcp", u.LocalAddr().String()); err == nil {
			break
		}
		_ = u.Close()
		l = nil
	}
	if l == nil {
		t.Fatal("no port that is free for both")
	}
	t.Cleanup(func() { _ = u.Close(); _ = l.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := u.ReadFrom(buf)
			if err != nil {
				return
			}
			for _, m := range z.answer(buf[:n], false) {
				_, _ = u.WriteTo(m, from)
			}
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var size [2]byte
			if _, err := io.ReadFull(c, size[:]); err == nil {
				m := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(c, m); err == nil {
					for _, m := range z.answer(m, true) {
						_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(m))), m...))
					}
				}
			}
			_ = c.Close()
		}
	}()
	return netip.MustParseAddrPort(u.LocalAddr().String())
}

func (z *zone) resolver(t *testing.T) *Resolver {
	t.Helper()
	return &Resolver{Servers: []netip.AddrPort{z.serve(t)}, Timeout: 100 * time.Millisecond}
}

func TestWhichCAARecordsCount(t *testing.T) {
	z := &zone{
		caa: map[string][]string{
			"site.example":        {"issue=" + ours, "iodef=mailto:me@site.example"},
			"own.site.example":    {"issue=;"},
			"target.other":        {"issue=target"},
			"other":               {"issue=wrong"},
			"example":             {"issue=top"},
			"damaged.example":     {"raw:\x00", "raw:\x80\x05issue"},
			"big.example":         {"issue=big"},
			"fails.site.example":  {"issue=never"},
			"refuse.site.example": {"issue=never"},
		},
		alias: map[string]string{
			"alias.site.example": "hop.other", "hop.other": "target.other",
			"empty.site.example": "nothing.other",
			"circle.example":     "circle2.example", "circle2.example": "circle.example",
		},
		none:  []string{"gone.www.site.example"},
		big:   []string{"big.example"},
		quiet: []string{"quiet.site.example"},
		fails: map[string]dnsmessage.RCode{
			"fails.site.example": dnsmessage.RCodeServerFailure, "refuse.site.example": dnsmessage.RCodeRefused,
		},
	}
	r := z.resolver(t)
	for hostname, want := range map[string]struct {
		at    string
		first string
		err   error
	}{
		"site.example":          {"site.example", ours, nil},
		"www.site.example":      {"site.example", ours, nil},
		"gone.www.site.example": {"site.example", ours, nil},
		"own.site.example":      {"own.site.example", ";", nil},
		"a.own.site.example":    {"own.site.example", ";", nil},
		"alias.site.example":    {"alias.site.example", "target", nil},
		// The alias leads to a name without a record. The climb begins at the
		// name that was asked, and not at the one it leads to.
		"empty.site.example": {"site.example", ours, nil},
		"circle.example":     {"example", "top", nil},
		"none.example":       {"example", "top", nil},
		"nowhere.elsewhere":  {"", "", nil},
		"big.example":        {"big.example", "big", nil},
		// No answer is not "there is none". Climbing on would find the record
		// of the name above.
		"fails.site.example":  {"", "", ErrNoAnswer},
		"refuse.site.example": {"", "", ErrNoAnswer},
		"quiet.site.example":  {"", "", ErrNoAnswer},
	} {
		found, err := r.CAA(t.Context(), hostname)
		at, records := found.At, found.Records
		first := ""
		if len(records) > 0 {
			first = records[0].Value
		}
		if at != want.at || first != want.first || !errors.Is(err, want.err) || (err != nil) != (want.err != nil) {
			t.Errorf("%s: %q at %q, %v, want %q at %q, %v", hostname, first, at, err, want.first, want.at, want.err)
		}
	}
	damaged, err := r.CAA(t.Context(), "damaged.example")
	if records := damaged.Records; err != nil || len(records) != 2 ||
		records[0] != (CAA{Critical: true}) || records[1] != (CAA{Critical: true, Tag: "issue"}) {
		t.Errorf("damaged records are read as %+v, %v", records, err)
	}

	z.mu.Lock()
	defer z.mu.Unlock()
	if slices.Contains(z.asked, "") {
		t.Error("it climbed up to the root")
	}
}

func TestTXT(t *testing.T) {
	long := strings.Repeat("a", 250)
	z := &zone{txt: map[string][]string{
		"_validation-persist.site.example": {"pki.goog; accounturi=https:|//a.example/1", "x"},
		"long.example":                     {long + "|" + long + "|end"},
	}, none: []string{"none.example"}}
	r := z.resolver(t)
	if got, err := r.TXT(t.Context(), TXTName("site.example")); err != nil || !slices.Equal(got, []string{"pki.goog; accounturi=https://a.example/1", "x"}) {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := r.TXT(t.Context(), "long.example"); err != nil || len(got) != 1 || got[0] != long+long+"end" {
		t.Errorf("%q, %v", got, err)
	}
	for _, n := range []string{"none.example", "empty.example"} {
		if got, err := r.TXT(t.Context(), n); err != nil || got != nil {
			t.Errorf("%s: %q, %v", n, got, err)
		}
	}
	if _, err := r.TXT(t.Context(), strings.Repeat("a.", 200)+"example"); err == nil {
		t.Error("a name that is too long was asked for")
	}
}

func TestAddresses(t *testing.T) {
	z := &zone{addr: map[string][]string{
		"site.example":  {"203.0.113.9", "203.0.113.7", "2001:db8::7", "203.0.113.7"},
		"four.example":  {"203.0.113.7"},
		"half.example":  {"203.0.113.7"},
		"short.example": {"raw:TypeA:abc"},
		"mixed.example": {"raw:TypeAAAA:abcd"},
	}, alias: map[string]string{"www.example": "four.example"}, none: []string{"none.example"},
		quiet: []string{"quiet.example"}, only: map[string]dnsmessage.Type{"half.example": dnsmessage.TypeA}}
	r := z.resolver(t)
	for host, want := range map[string]string{
		"site.example": "[203.0.113.7 203.0.113.9 2001:db8::7]", "four.example": "[203.0.113.7]", "www.example": "[203.0.113.7]",
		"none.example": "[]", "empty.example": "[]",
	} {
		if got, err := r.Addresses(t.Context(), host); err != nil || fmt.Sprint(got) != want {
			t.Errorf("%s leads to %v, %v, not to %s", host, got, err, want)
		}
	}
	// One kind that nobody could look up is no answer for the other one either.
	for _, host := range []string{"quiet.example", "half.example", "short.example", "mixed.example"} {
		if got, err := r.Addresses(t.Context(), host); !errors.Is(err, ErrNoAnswer) || got != nil {
			t.Errorf("%s: %v, %v", host, got, err)
		}
	}
}

// TestAnswersThatAreNotOurs come first, as somebody would send them who wants
// to be believed.
func TestAnswersThatAreNotOurs(t *testing.T) {
	foreign := func(id uint16, response bool, of string, typ dnsmessage.Type) []byte {
		b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, Response: response})
		must(b.StartQuestions())
		must(b.Question(dnsmessage.Question{Name: name(of), Type: typ, Class: dnsmessage.ClassINET}))
		must(b.StartAnswers())
		h := dnsmessage.ResourceHeader{Name: name(of), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}
		must(b.TXTResource(h, dnsmessage.TXTResource{TXT: []string{"false"}}))
		m, err := b.Finish()
		must(err)
		return m
	}
	z := &zone{txt: map[string][]string{"site.example": {"true"}}, before: func(_ dnsmessage.Question, id uint16) [][]byte {
		return [][]byte{
			foreign(id+1, true, "site.example", dnsmessage.TypeTXT),
			foreign(id, false, "site.example", dnsmessage.TypeTXT),
			foreign(id, true, "other.example", dnsmessage.TypeTXT),
			foreign(id, true, "site.example", typeCAA),
			[]byte("rubbish"),
			{},
		}
	}}
	if got, err := z.resolver(t).TXT(t.Context(), "site.example"); err != nil || !slices.Equal(got, []string{"true"}) {
		t.Errorf("%q, %v", got, err)
	}
}

// TestARecordOfAnotherName is in the right answer and does not belong there.
func TestARecordOfAnotherName(t *testing.T) {
	id := uint16(7)
	q := dnsmessage.Question{Name: name("site.example"), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, Response: true})
	must(b.StartQuestions())
	must(b.Question(q))
	must(b.StartAnswers())
	for _, r := range []struct {
		of    string
		class dnsmessage.Class
		text  string
	}{{"other.example", dnsmessage.ClassINET, "false"}, {"site.example", dnsmessage.ClassCHAOS, "false"}, {"SITE.example", dnsmessage.ClassINET, "true"}} {
		must(b.TXTResource(dnsmessage.ResourceHeader{Name: name(r.of), Type: dnsmessage.TypeTXT, Class: r.class}, dnsmessage.TXTResource{TXT: []string{r.text}}))
	}
	m, err := b.Finish()
	must(err)
	a, cut, ours, err := read(m, id, q)
	found := a.found
	if err != nil || cut || !ours || len(found) != 1 || string(found[0]) != "\x04true" {
		t.Errorf("%q, %v, %v, %v", found, cut, ours, err)
	}
	// An answer that was cut off in the middle is an error and not a shorter
	// answer.
	for n := len(m) - 1; n > 40; n-- {
		if a, _, ours, err := read(m[:n], id, q); ours && err == nil {
			t.Errorf("the first %d of %d bytes are read as %q", n, len(m), a.found)
		}
	}
}

func TestTheNextServer(t *testing.T) {
	silent := &zone{quiet: []string{"site.example"}}
	broken := &zone{fails: map[string]dnsmessage.RCode{"site.example": dnsmessage.RCodeServerFailure}}
	good := &zone{txt: map[string][]string{"site.example": {"true"}}}
	r := &Resolver{Servers: []netip.AddrPort{silent.serve(t), broken.serve(t), good.serve(t)}, Timeout: 100 * time.Millisecond}
	if got, err := r.TXT(t.Context(), "site.example"); err != nil || len(got) != 1 {
		t.Errorf("%q, %v", got, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	slow := &Resolver{Servers: []netip.AddrPort{silent.serve(t)}, Timeout: time.Minute}
	begin := time.Now()
	if _, err := slow.TXT(ctx, "site.example"); !errors.Is(err, ErrNoAnswer) || time.Since(begin) > 5*time.Second {
		t.Errorf("after %s: %v", time.Since(begin), err)
	}
	if s := ErrNoAnswer.Error(); strings.Contains(s, "site") || strings.Contains(s, "127") {
		t.Errorf("the error names somebody: %s", s)
	}
}

func TestFromFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "resolv.conf")
	write := func(text string) {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("# a comment\nsearch cluster.local\nnameserver 10.0.0.10\nnameserver fe80::1%en0\nnameserver rubbish\nnameserver\noptions ndots:5\n")
	r, err := FromFile(file)
	want := []netip.AddrPort{netip.MustParseAddrPort("10.0.0.10:53"), netip.MustParseAddrPort("[fe80::1%en0]:53")}
	if err != nil || !slices.Equal(r.Servers, want) {
		t.Errorf("%+v, %v", r, err)
	}
	write("search cluster.local\n")
	if _, err := FromFile(file); err == nil {
		t.Error("a list without a server")
	}
	if _, err := FromFile(file + "2"); err == nil {
		t.Error("a list that is not there")
	}
}

func FuzzRead(f *testing.F) {
	z := &zone{caa: map[string][]string{"site.example": {"issue=" + ours}}, alias: map[string]string{"www.site.example": "site.example"}}
	q := dnsmessage.Question{Name: name("www.site.example"), Type: typeCAA, Class: dnsmessage.ClassINET}
	id, message, err := write(q)
	if err != nil {
		f.Fatal(err)
	}
	for _, m := range z.answer(message, true) {
		f.Add(m)
	}
	f.Fuzz(func(t *testing.T, m []byte) {
		if len(m) > 2 {
			binary.BigEndian.PutUint16(m, id)
		}
		a, _, _, _ := read(m, id, q)
		found := a.found
		for _, data := range found {
			CheckCAA([]CAA{readCAA(data)}, issuer, account)
		}
	})
}

// TestHowLongAnAnswerIsKept: a server on the way may give the same one again for
// that long.
func TestHowLongAnAnswerIsKept(t *testing.T) {
	z := &zone{
		caa:   map[string][]string{"site.example": {"issue=" + ours}},
		alias: map[string]string{"alias.example": "site.example"},
		none:  []string{"gone.example", "example"},
	}
	r := z.resolver(t)
	for _, c := range []struct {
		hostname string
		nothing  []uint32
		want     time.Duration
	}{
		{"site.example", nil, time.Minute},
		{"alias.example", nil, time.Minute},
		{"gone.example", nil, 0},
		{"gone.example", []uint32{300, 1800}, 5 * time.Minute},
		{"gone.example", []uint32{3600, 900}, 15 * time.Minute},
		{"www.site.example", []uint32{900, 900}, 15 * time.Minute}, // nothing there, and one above it
		{"example", []uint32{86400, 86400}, 0},                     // nobody changes that one
	} {
		z.mu.Lock()
		z.nothing = c.nothing
		z.mu.Unlock()
		if a, err := r.CAA(t.Context(), c.hostname); err != nil || a.Keep != c.want {
			t.Errorf("%s with %v: %v, %v", c.hostname, c.nothing, a.Keep, err)
		}
	}
}
