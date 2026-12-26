package renewer

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/sitecert"
)

// box is one application's Secret while a look works on it. What is changed in
// it reaches the cluster with the next save, all of it or nothing.
type box struct {
	namespace, name, version string

	data   map[string][]byte
	change map[string][]byte // nil means: take it away

	forgot bool // a list in it was full
}

func (r *Renewer) open(ctx context.Context, namespace, name string) (*box, error) {
	s, err := r.Cluster.GetSecret(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	return &box{
		namespace: namespace, name: name, version: s.Metadata.ResourceVersion,
		data: s.Data, change: map[string][]byte{},
	}, nil
}

func (r *Renewer) save(ctx context.Context, b *box) error {
	if len(b.change) == 0 {
		return nil
	}
	version, err := r.Cluster.PatchSecret(ctx, b.namespace, b.name, b.version, b.change)
	if err != nil {
		return err
	}
	b.version, b.change = version, map[string][]byte{}
	return nil
}

func (b *box) set(key string, value []byte) {
	if old, there := b.data[key]; there == (value != nil) && bytes.Equal(old, value) {
		return
	}
	b.change[key] = value
	if value == nil {
		delete(b.data, key)
		return
	}
	if b.data == nil {
		b.data = map[string][]byte{}
	}
	b.data[key] = value
}

// held is what a Secret holds for one hostname.
type held struct {
	hostname string

	// pair is what the door can use, or nil. leaf is its certificate, also when
	// something else is wrong with the pair.
	pair *tls.Certificate
	leaf *x509.Certificate

	note note
}

// ours are the names of the renewer's own keys. Whatever else is in a Secret is
// left alone.
var ours = regexp.MustCompile(`^([0-9a-f]{32})\.(crt|key|json)$`)

// read finds what there is for a hostname. some says whether there is a pair or
// a part of one.
func (b *box) read(hostname string) (h held, some bool) {
	names := sitecert.FilesOf(hostname)
	certificate, key, raw := b.data[names.Certificate], b.data[names.Key], b.data[names.Note]
	h = held{hostname: hostname, note: note{Hostname: hostname}}
	if n, ok := readNote(raw); ok && n.Hostname == hostname {
		h.note = *n
	}
	h.pair, _ = sitecert.Parse(hostname, certificate, key)
	if block, _ := pem.Decode(certificate); block != nil {
		h.leaf, _ = x509.ParseCertificate(block.Bytes)
	}
	return h, len(certificate)+len(key) > 0
}

// closed are the hostnames that the Secret still holds something for although
// they do not lead to this application any more. What belongs to no hostname
// that can be found out is taken away.
func (b *box) closed(open []string) []string {
	stems := map[string]bool{}
	for _, h := range open {
		stems[stem(h)] = true
	}
	found := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(b.data)) {
		m := ours.FindStringSubmatch(key)
		if m == nil || stems[m[1]] {
			continue
		}
		stems[m[1]] = true
		if h := b.hostnameOf(m[1]); h != "" {
			found[h] = true
			continue
		}
		for _, end := range []string{".crt", ".key", ".json"} {
			b.set(m[1]+end, nil)
		}
	}
	return slices.Sorted(maps.Keys(found))
}

func stem(hostname string) string {
	return strings.TrimSuffix(sitecert.FilesOf(hostname).Note, ".json")
}

// hostnameOf turns a key's name back into the hostname, with what is written in
// the note or in the certificate.
func (b *box) hostnameOf(s string) string {
	if n, ok := readNote(b.data[s+".json"]); ok && stem(n.Hostname) == s {
		return n.Hostname
	}
	if block, _ := pem.Decode(b.data[s+".crt"]); block != nil {
		if c, err := x509.ParseCertificate(block.Bytes); err == nil && len(c.DNSNames) == 1 && stem(c.DNSNames[0]) == s {
			return c.DNSNames[0]
		}
	}
	return ""
}

// write puts a hostname's note back, or takes it away when nothing is in it.
func (b *box) write(h *held) {
	names := sitecert.FilesOf(h.hostname)
	if h.leaf == nil && len(h.note.Earlier) == 0 {
		b.set(names.Note, nil)
		return
	}
	// It cannot be too long: the list in it is bounded.
	if raw, err := h.note.write(); err == nil {
		b.set(names.Note, raw)
	}
}

// close takes a hostname's pair away. Its certificate goes into the list.
func (b *box) close(h *held) {
	names := sitecert.FilesOf(h.hostname)
	b.set(names.Certificate, nil)
	b.set(names.Key, nil)
	b.forgot = h.note.add(h.leaf, h.note.Account, h.note.Rekey) || b.forgot
	h.pair, h.leaf = nil, nil
	h.note.Account, h.note.Rekey, h.note.Written = "", 0, certstatus.Time{}
	b.write(h)
}

// put gives a hostname a new pair. The one before goes into the list. The new
// one is not in the list any more, if it was here before: who is in the list is
// revoked at the next rekey, and does not wait for a better one.
func (b *box) put(h *held, p *obtained) {
	h.note.drop(func(e earlier) bool {
		c := e.parse()
		return c != nil && c.Equal(p.pair.Leaf)
	})
	if h.leaf != nil && !h.leaf.Equal(p.pair.Leaf) {
		b.forgot = h.note.add(h.leaf, h.note.Account, h.note.Rekey) || b.forgot
	}
	names := sitecert.FilesOf(h.hostname)
	b.set(names.Certificate, p.certificate)
	b.set(names.Key, p.key)
	h.pair, h.leaf = p.pair, p.pair.Leaf
	h.note.Account, h.note.Rekey, h.note.Written = p.account, p.rekey, certstatus.At(time.Now())
	b.write(h)
}
