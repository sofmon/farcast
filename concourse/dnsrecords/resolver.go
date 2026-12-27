package dnsrecords

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// ErrNoAnswer means that nobody knows: every server was silent, refused, or
// failed. It is never the same as [Missing]. Without an answer the entrance
// keeps what it saw last, and the renewer orders nothing.
//
// It says nothing about whom was asked or for what, so it can be logged.
var ErrNoAnswer = errors.New("DNS gave no answer")

const (
	typeCAA = dnsmessage.Type(257)

	// largest is how much a server may put into one datagram. More comes over
	// TCP. It is the size that gets through nearly every network whole.
	largest = 1232

	// rounds is how often each server is asked.
	rounds = 2

	// aliases is how many a name may lead through.
	aliases = 16
)

// Resolver asks DNS servers.
type Resolver struct {
	// Servers are asked one after the other, until one answers.
	Servers []netip.AddrPort

	// Timeout is for one question to one server.
	Timeout time.Duration
}

// System asks the servers of the machine that the program runs on. In a Pod
// that is the cluster's own DNS.
func System() (*Resolver, error) { return FromFile("/etc/resolv.conf") }

// FromFile reads the servers from a file like /etc/resolv.conf. Everything else
// in it is ignored. Its search list above all: with that, a name that has no
// record could be answered with the record of another one.
func FromFile(name string) (*Resolver, error) {
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, errors.New("the list of DNS servers cannot be read")
	}
	r := &Resolver{Timeout: 3 * time.Second}
	for line := range strings.Lines(string(raw)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "nameserver" {
			if ip, err := netip.ParseAddr(f[1]); err == nil {
				r.Servers = append(r.Servers, netip.AddrPortFrom(ip, 53))
			}
		}
	}
	if len(r.Servers) == 0 {
		return nil, errors.New("there is no DNS server in the list")
	}
	return r, nil
}

// Found is what DNS says about the `CAA` records of a hostname.
type Found struct {
	At      string // the name that had them, or ""
	Records []CAA

	// Keep is how long a server on the way may give the same answer again,
	// without asking the zone's own servers. After a wrong answer, asking once
	// more proves nothing before that. It is 0 when the answer does not say it.
	Keep time.Duration
}

// CAA finds the `CAA` records that count for a hostname: its own, or else those
// of the closest name above it that has any (RFC 8659, section 3). None at all
// is no error.
func (r *Resolver) CAA(ctx context.Context, hostname string) (Found, error) {
	var out Found
	for name := hostname; name != ""; {
		a, err := r.look(ctx, name, typeCAA)
		if err != nil {
			return Found{}, err
		}
		// Nobody opens a certificate for a hostname in the records of a whole
		// top-level domain, so their time does not count.
		if strings.Contains(name, ".") {
			out.Keep = max(out.Keep, a.keep)
		}
		if len(a.found) > 0 {
			out.At = name
			for _, data := range a.found {
				out.Records = append(out.Records, readCAA(data))
			}
			return out, nil
		}
		// From the name that was asked, also when that was an alias for
		// another one.
		_, name, _ = strings.Cut(name, ".")
	}
	return out, nil
}

// readCAA reads one record. A damaged one becomes a critical property that
// nobody knows, so it is never overlooked.
func readCAA(data []byte) CAA {
	if len(data) < 2 || len(data) < 2+int(data[1]) || data[1] == 0 {
		return CAA{Critical: true}
	}
	end := 2 + int(data[1])
	return CAA{Critical: data[0]&0x80 != 0, Tag: string(data[2:end]), Value: string(data[end:])}
}

// TXT finds the texts at a name. A text that is written in several pieces is
// put together, as every reader of such records does.
func (r *Resolver) TXT(ctx context.Context, name string) ([]string, error) {
	a, err := r.look(ctx, name, dnsmessage.TypeTXT)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, data := range a.found {
		var text strings.Builder
		for len(data) > 0 {
			n := min(int(data[0]), len(data)-1)
			text.Write(data[1 : 1+n])
			data = data[1+n:]
		}
		texts = append(texts, text.String())
	}
	return texts, nil
}

// Addresses finds every address that a hostname leads to, of both kinds (`A` and
// `AAAA`). When one of the two kinds has no answer, there is none at all: an
// address that nobody could look up must never read as one that is not there.
func (r *Resolver) Addresses(ctx context.Context, hostname string) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		a, err := r.look(ctx, hostname, typ)
		if err != nil {
			return nil, err
		}
		for _, data := range a.found {
			ip, ok := netip.AddrFromSlice(data)
			if !ok || ip.Is4() != (typ == dnsmessage.TypeA) {
				return nil, ErrNoAnswer
			}
			out = append(out, ip)
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out), nil
}

// answer is what a server said to one question: the content of the records, and
// how long it may be kept.
type answer struct {
	found [][]byte
	keep  time.Duration
}

// look asks until a server answers. No records, without an error, means that the
// server said there are none.
func (r *Resolver) look(ctx context.Context, name string, typ dnsmessage.Type) (answer, error) {
	full, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return answer{}, errors.New("the name is too long for DNS")
	}
	question := dnsmessage.Question{Name: full, Type: typ, Class: dnsmessage.ClassINET}
	for range rounds {
		for _, server := range r.Servers {
			if a, err := r.ask(ctx, server, question); err == nil {
				return a, nil
			}
			if ctx.Err() != nil {
				return answer{}, ErrNoAnswer
			}
		}
	}
	return answer{}, ErrNoAnswer
}

// ask puts one question to one server.
func (r *Resolver) ask(ctx context.Context, server netip.AddrPort, q dnsmessage.Question) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	id, message, err := write(q)
	if err != nil {
		return answer{}, err
	}
	a, cut, err := exchange(ctx, "udp", server, id, message, q)
	if err == nil && cut {
		a, cut, err = exchange(ctx, "tcp", server, id, message, q)
		if cut {
			return answer{}, ErrNoAnswer
		}
	}
	return a, err
}

// write makes the question, with a number that nobody can guess. Together with
// the port it is what an answer must know to be taken for one.
func write(q dnsmessage.Question) (id uint16, message []byte, err error) {
	var random [2]byte
	_, _ = rand.Read(random[:]) // it never fails (crypto/rand)
	id = binary.BigEndian.Uint16(random[:])

	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, RecursionDesired: true})
	var size dnsmessage.ResourceHeader
	err = errors.Join(b.StartQuestions(), b.Question(q), b.StartAdditionals(),
		size.SetEDNS0(largest, dnsmessage.RCodeSuccess, false), b.OPTResource(size, dnsmessage.OPTResource{}))
	if err != nil {
		return 0, nil, err
	}
	message, err = b.Finish()
	return id, message, err
}

// exchange sends the question and waits for its answer. Everything else that
// arrives is ignored. cut means that the answer did not fit.
func exchange(ctx context.Context, network string, server netip.AddrPort, id uint16, message []byte, q dnsmessage.Question) (a answer, cut bool, err error) {
	c, err := new(net.Dialer).DialContext(ctx, network, server.String())
	if err != nil {
		return a, false, err
	}
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Now()) })
	defer stop()

	stream := network == "tcp"
	if stream {
		message = append(binary.BigEndian.AppendUint16(nil, uint16(len(message))), message...)
	}
	if _, err := c.Write(message); err != nil {
		return a, false, err
	}
	buf := make([]byte, 64<<10)
	for {
		n := 0
		if stream {
			if _, err = io.ReadFull(c, buf[:2]); err == nil {
				n, err = io.ReadFull(c, buf[:binary.BigEndian.Uint16(buf)])
			}
		} else {
			n, err = c.Read(buf)
		}
		if err != nil {
			return a, false, err
		}
		a, cut, ours, err := read(buf[:n], id, q)
		if ours {
			return a, cut, err
		}
	}
}

// read takes an answer apart. ours is false for a message that does not belong
// to the question.
func read(message []byte, id uint16, q dnsmessage.Question) (a answer, cut, ours bool, err error) {
	var p dnsmessage.Parser
	head, err := p.Start(message)
	if err != nil || head.ID != id || !head.Response {
		return answer{}, false, false, nil
	}
	asked, err := p.Question()
	if err != nil || !sameName(asked.Name, q.Name) || asked.Type != q.Type || asked.Class != q.Class {
		return answer{}, false, false, nil
	}
	if err := p.SkipAllQuestions(); err != nil {
		return answer{}, false, true, err
	}
	switch {
	case head.Truncated:
		return answer{}, true, true, nil
	case head.RCode != dnsmessage.RCodeSuccess && head.RCode != dnsmessage.RCodeNameError:
		return answer{}, false, true, ErrNoAnswer
	}

	type record struct {
		name dnsmessage.Name
		data []byte
	}
	// A name that does not exist has no records, whatever else is in there.
	missing := head.RCode == dnsmessage.RCodeNameError
	var records []record
	leads := map[string]dnsmessage.Name{} // aliases, by name in lower case
	for {
		h, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return answer{}, false, true, err
		}
		a.keep = max(a.keep, seconds(h.TTL))
		switch {
		case h.Class != dnsmessage.ClassINET:
			err = p.SkipAnswer()
		case h.Type == dnsmessage.TypeCNAME:
			var alias dnsmessage.CNAMEResource
			if alias, err = p.CNAMEResource(); err == nil {
				leads[lower(h.Name)] = alias.CNAME
			}
		case h.Type == q.Type:
			// As bytes, whatever the type: the library's own readers of some
			// types take records that are damaged.
			var raw dnsmessage.UnknownResource
			if raw, err = p.UnknownResource(); err == nil {
				records = append(records, record{h.Name, raw.Data})
			}
		default:
			err = p.SkipAnswer()
		}
		if err != nil {
			return answer{}, false, true, err
		}
	}

	name := q.Name
	for range aliases {
		next, ok := leads[lower(name)]
		if !ok {
			break
		}
		name = next
	}
	for _, r := range records {
		if sameName(r.name, name) && !missing {
			a.found = append(a.found, r.data)
		}
	}
	if len(a.found) == 0 {
		a.keep = max(a.keep, keepNothing(&p))
	}
	return a, false, true, nil
}

// keepNothing is how long the answer "there is none" may be kept. The zone says
// it in its SOA record (RFC 2308, section 5).
func keepNothing(p *dnsmessage.Parser) time.Duration {
	for {
		h, err := p.AuthorityHeader()
		if err != nil {
			return 0
		}
		if h.Type != dnsmessage.TypeSOA {
			if p.SkipAuthority() != nil {
				return 0
			}
			continue
		}
		soa, err := p.SOAResource()
		if err != nil {
			return 0
		}
		return seconds(min(h.TTL, soa.MinTTL))
	}
}

func seconds(n uint32) time.Duration { return time.Duration(n) * time.Second }

func lower(n dnsmessage.Name) string { return strings.ToLower(n.String()) }

func sameName(a, b dnsmessage.Name) bool { return lower(a) == lower(b) }
