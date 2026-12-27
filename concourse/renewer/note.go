package renewer

import (
	"crypto/x509"
	"encoding/pem"
	"slices"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/internal/strictjson"
)

// note is what the renewer writes beside a pair, for itself: who obtained it,
// and which certificates there were before it. It is in the application's
// Secret and not in the status record, so that a certificate and what is known
// about it are always written together.
type note struct {
	Version  int    `json:"version"`
	Hostname string `json:"hostname"`

	// Account and Rekey are the ones the pair was obtained under, and Written is
	// when it was written here, for the doors to find. All three are empty when
	// there is no pair any more.
	Account string          `json:"account"`
	Rekey   int64           `json:"rekey"`
	Written certstatus.Time `json:"written"`

	// Earlier are the certificates before this one that have not ended.
	Earlier []earlier `json:"earlier"`
}

// earlier is a certificate that no door uses any more. Its key is gone. It is
// kept because a rekey has to revoke it as long as it is good.
type earlier struct {
	Certificate string `json:"certificate"` // PEM, without its chain
	Account     string `json:"account"`
	Rekey       int64  `json:"rekey"`
}

// mostEarlier keeps the note far below what a Secret can hold. One or two are
// there in ordinary life. Those that a rekey has revoked are taken out.
const mostEarlier = 20

var noteForm = strictjson.Form{Name: "the note beside a certificate", Version: 1, MaxBytes: 512 << 10}

func readNote(raw []byte) (*note, bool) {
	n, err := strictjson.Decode[note](raw, noteForm)
	return n, err == nil
}

func (n note) write() ([]byte, error) {
	n.Version = noteForm.Version
	n.Earlier = append([]earlier{}, n.Earlier...) // never null
	return strictjson.Encode(n, noteForm)
}

func (e earlier) parse() *x509.Certificate {
	block, _ := pem.Decode([]byte(e.Certificate))
	if block == nil {
		return nil
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return c
}

// add puts a certificate into the list, if there is one. It says yes when the
// list was full and another one is forgotten. Those from before the last rekey
// are kept, because they still have to be revoked.
func (n *note) add(c *x509.Certificate, account string, rekey int64) (forgotten bool) {
	if c == nil {
		return false
	}
	n.Earlier = append(n.Earlier, earlier{
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})),
		Account:     account, Rekey: rekey,
	})
	if len(n.Earlier) <= mostEarlier {
		return false
	}
	i := slices.IndexFunc(n.Earlier, func(e earlier) bool { return e.Rekey >= rekey })
	if i == mostEarlier { // that is the new one
		i = 0
	}
	n.Earlier = slices.Delete(n.Earlier, i, i+1)
	return true
}

// drop takes out the ones for which gone says yes, and says whether there were
// any.
func (n *note) drop(gone func(earlier) bool) bool {
	var left []earlier
	for _, e := range n.Earlier {
		if !gone(e) {
			left = append(left, e)
		}
	}
	some := len(left) != len(n.Earlier)
	n.Earlier = left
	return some
}

// olderThan is how many of the earlier ones a rekey has to revoke, and when the
// last of those ends. The ones that can says no to are not counted: nobody waits
// for what cannot be done.
func (n *note) olderThan(rekey int64, can func(earlier) bool) (count int, until time.Time) {
	for _, e := range n.Earlier {
		if c := e.parse(); c != nil && e.Rekey < rekey && can(e) {
			count++
			until = later(until, c.NotAfter)
		}
	}
	return count, until
}

func sooner(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
