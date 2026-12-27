// Package doorrules is what farcast tells an app's door, and how the door reads
// it: the door's rules in a ConfigMap, and its own key in a Secret ([ADR 0026]
// decisions 14 and 15).
//
// Every door has both from the application's first `publish add`. In this
// version the door uses the hostnames alone. The keys are for the counting line
// between the entrance and the doors, which a form needs. They are here from
// the first day, so that opening a form later replaces no Pod.
//
// The rules are read as strictly as the route record, and for the same reason:
// a door that read them otherwise than farcast wrote them would serve the wrong
// site.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package doorrules

import (
	"bytes"
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"slices"

	"github.com/sofmon/farcast/concourse/internal/strictjson"
	"github.com/sofmon/farcast/concourse/routes"
)

const (
	// RulesFile is the key of the ConfigMap, and so the name of the file that
	// the door reads.
	RulesFile = "rules.json"
	// KeyFile is the key of the Secret.
	KeyFile = "door.key"
	// Version is the one version of the rules that this program knows.
	Version = 1
)

// form is how the rules are written. 64 hostnames of the longest kind take
// about 20 KiB.
var form = strictjson.Form{Name: "the door's rules", Version: Version, MaxBytes: 64 << 10}

// Rules is the whole document.
type Rules struct {
	Version int `json:"version"`

	// EntranceKeys are the public keys that the entrance may show on the
	// counting line, spelled like a door's key in the route record. There is
	// one. While `publish rekey` changes it there are two, because the entrance
	// and the doors do not learn of the new one at the same moment.
	EntranceKeys []string `json:"entrance_keys"`

	// Hostnames are those that lead to this application now. None is right too:
	// the last one was closed, and the door is about to go.
	Hostnames []Hostname `json:"hostnames"`
}

// Hostname is one of them.
type Hostname struct {
	Hostname string `json:"hostname"`

	// Kind is routes.KindPages. The other kinds are for later.
	Kind string `json:"kind"`
}

// Parse reads the rules, and refuses what this version does not know in full.
// The error names what is wrong with the document. It is for farcast, which
// wrote it, and the door does not log it.
func Parse(raw []byte) (*Rules, error) {
	r, err := strictjson.Decode[Rules](raw, form)
	if err != nil {
		return nil, err
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return r, nil
}

// Validate says whether r is a document that this version can write and act on.
func (r *Rules) Validate() error {
	if r.Version != Version {
		return &strictjson.VersionError{Found: r.Version}
	}
	if n := len(r.EntranceKeys); n < 1 || n > 2 {
		return form.Invalid("they name %d keys of the entrance, and there is one, or two while it changes", n)
	}
	for _, key := range r.EntranceKeys {
		if _, err := routes.ParseDoorKey(key); err != nil {
			return form.Invalid("a key of the entrance is not one that farcast wrote")
		}
	}
	if len(r.EntranceKeys) == 2 && r.EntranceKeys[0] == r.EntranceKeys[1] {
		return form.Invalid("they name the same key of the entrance twice")
	}
	if len(r.Hostnames) > routes.MaxRoutes {
		return form.Invalid("they name %d hostnames, and at most %d are allowed", len(r.Hostnames), routes.MaxRoutes)
	}
	seen := map[string]bool{}
	for _, h := range r.Hostnames {
		if err := routes.CheckHostname(h.Hostname); err != nil {
			return form.Invalid("%w", err)
		}
		if seen[h.Hostname] {
			return form.Invalid("the hostname %s is there twice", strictjson.Show(h.Hostname))
		}
		seen[h.Hostname] = true
		switch h.Kind {
		case routes.KindPages:
		case routes.KindForm, routes.KindApp:
			return form.Invalid("%w", &routes.LaterError{What: "the kind " + strictjson.Show(h.Kind), Form: h.Kind == routes.KindForm})
		default:
			return form.Invalid("the hostname %s has the unknown kind %s", strictjson.Show(h.Hostname), strictjson.Show(h.Kind))
		}
	}
	return nil
}

// Marshal writes the rules, with the hostnames in order, so that rules that did
// not change have the same bytes. It refuses what [Parse] would refuse.
func (r *Rules) Marshal() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	out := *r
	// Never null, which Parse refuses.
	out.Hostnames = append([]Hostname{}, r.Hostnames...)
	slices.SortFunc(out.Hostnames, func(a, b Hostname) int { return cmp.Compare(a.Hostname, b.Hostname) })
	return strictjson.Encode(out, form)
}

// NewKey makes a key pair for a door, or for the entrance's end of the counting
// line. private is the PEM file for the Secret of the part it belongs to, and
// no other part may get it. public is its spelling in the route record and in
// the rules.
func NewKey() (private []byte, public string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", errors.New("this machine could not make a key")
	}
	return EncodeKey(key)
}

// EncodeKey writes a key as NewKey does. A plan shows documents that hold a key,
// before there is one, with a fixed key in its place.
func EncodeKey(key *ecdsa.PrivateKey) (private []byte, public string, err error) {
	if key == nil || key.Curve != elliptic.P256() {
		return nil, "", errors.New("this is not a key for a door or the entrance")
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, "", errors.New("this machine could not write a key")
	}
	if public, err = routes.EncodeDoorKey(&key.PublicKey); err != nil {
		return nil, "", err
	}
	return pem.EncodeToMemory(&pem.Block{Type: keyBlock, Bytes: der}), public, nil
}

const keyBlock = "PRIVATE KEY"

// ParseKey reads the file that NewKey wrote, and nothing else. The error says
// nothing about the key.
func ParseKey(file []byte) (*ecdsa.PrivateKey, error) {
	bad := errors.New("the file is not a key that farcast made for a door or the entrance")
	block, _ := pem.Decode(file)
	// pem.Decode skips what stands before the block. Written again and
	// compared, only the one form that NewKey writes is left.
	if block == nil || block.Type != keyBlock || !bytes.Equal(pem.EncodeToMemory(block), file) {
		return nil, bad
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, bad
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, bad
	}
	return key, nil
}
