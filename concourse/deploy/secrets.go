package deploy

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/renewer"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// The Secrets in farcast-system. TechnoCore's own is
// technocore/deploy.ConcourseSecretName, which its Deployment has mounted since
// before anything could be published.
const (
	// EntranceLeaseSecret and MeterLeaseSecret hold each part's own key for its
	// talk with TechnoCore. They are two, because the entrance must not be able to
	// answer in the meter's place.
	EntranceLeaseSecret = "concourse-entrance-lease"
	MeterLeaseSecret    = "concourse-meter-lease"

	// LineSecret holds the entrance's key for the counting line (ADR 0026
	// decision 15), under LineKeyFile. Its public half is in the route record
	// and in the rules of every door. No Pod mounts it before forms are built.
	LineSecret  = "concourse-entrance-line"
	LineKeyFile = "line.key"

	// AccountSecret holds the instance's account at the certificate authority.
	AccountSecret = "concourse-renewer-account"

	// EgressSecret holds the address of FatLine with the renewer's own credential.
	EgressSecret = "concourse-renewer-egress"
)

// KeyPair is a certificate and its key, each as a PEM file.
type KeyPair struct{ Certificate, Key []byte }

// Format keeps the key out of every text and log.
func (KeyPair) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, "a key pair") }

// LeaseKeys are the keys for TechnoCore's talk with the visitors' entrance and
// with the separate meter. The private halves are in the cluster alone: farcast
// keeps none.
type LeaseKeys struct{ TechnoCore, Entrance, Meter KeyPair }

// NewLeaseKeys makes them. A plan has nothing from here: it renders the three
// Secrets with fixed texts, and says that keys will be made.
func NewLeaseKeys() (LeaseKeys, error) {
	technocore, err1 := newPair("technocore")
	entrance, err2 := newPair(Entrance)
	meter, err3 := newPair("concourse-" + MeterContainer)
	if err := errors.Join(err1, err2, err3); err != nil {
		return LeaseKeys{}, err
	}
	return LeaseKeys{TechnoCore: technocore, Entrance: entrance, Meter: meter}, nil
}

// RenderLeaseKeys renders the three Secrets with the keys.
//
// The entrance and the meter read theirs once, when they start. So the same
// command raises the route record's Replaced and applies [RenderEntrance].
//
// TechnoCore's comes first. `farcast redeploy` then waits until TechnoCore says
// that it works with the new set, and only after that it replaces the entrance.
// TechnoCore goes on with the old set for a Pod that it knows, so a command that
// stops here closes no site. It remembers that set only as long as it runs, so
// nothing may start it again in between.
func RenderLeaseKeys(k LeaseKeys) ([]byte, error) {
	for _, p := range []KeyPair{k.TechnoCore, k.Entrance, k.Meter} {
		if len(p.Certificate) == 0 || len(p.Key) == 0 {
			return nil, errors.New("concourse: a key for the talk between TechnoCore and the visitors' entrance is missing")
		}
	}
	return renderSecrets(
		secret{tcdeploy.ConcourseSecretName, tcdeploy.DefaultName, map[string][]byte{
			"tls.crt": k.TechnoCore.Certificate, "tls.key": k.TechnoCore.Key,
			"entrance.crt": k.Entrance.Certificate, "meter.crt": k.Meter.Certificate,
		}},
		secret{EntranceLeaseSecret, Entrance, map[string][]byte{
			"tls.crt": k.Entrance.Certificate, "tls.key": k.Entrance.Key, "technocore.crt": k.TechnoCore.Certificate,
		}},
		secret{MeterLeaseSecret, Entrance, map[string][]byte{
			"tls.crt": k.Meter.Certificate, "tls.key": k.Meter.Key, "technocore.crt": k.TechnoCore.Certificate,
		}},
	)
}

func newPair(name string) (p KeyPair, err error) {
	p.Certificate, p.Key, err = lease.NewKeyPair(name)
	return p, err
}

// RenderLineKey renders the Secret with the entrance's key for the counting
// line, as doorrules.NewKey made it. It is made once: every door knows its
// public half, so a new one closes every form until each door has it.
func RenderLineKey(key []byte) ([]byte, error) {
	if _, err := doorrules.ParseKey(key); err != nil {
		return nil, fmt.Errorf("concourse: the entrance's key for the counting line: %w", err)
	}
	return renderSecrets(secret{LineSecret, Entrance, map[string][]byte{LineKeyFile: key}})
}

// RenderAccount renders the Secret with the instance's account at the certificate
// authority, for the renewer. farcast alone writes it.
func RenderAccount(account order.Account) ([]byte, error) {
	files, err := account.Files()
	if err != nil {
		return nil, fmt.Errorf("concourse: %w", err)
	}
	return renderSecrets(secret{AccountSecret, Renewer, files})
}

// RenderEgress renders the Secret with which the renewer reaches the certificate
// authority through FatLine. credential is the renewer's own, as
// policy.NewCredential made it. FatLine's own document has its fingerprint and
// the one host that it opens.
func RenderEgress(credential string) ([]byte, error) {
	if credential == "" {
		return nil, errors.New("concourse: the certificate renewer needs a credential of its own for FatLine")
	}
	address := policy.ProxyURL("http",
		translate.FatLineService+"."+translate.SystemNamespace+".svc.cluster.local",
		translate.FatLineEgressPort, Renewer, credential)
	return renderSecrets(secret{EgressSecret, Renewer, map[string][]byte{renewer.ProxyFile: []byte(address)}})
}

// secret is one Secret: its name, the part it belongs to and its files.
type secret struct {
	Name, Part string
	Files      map[string][]byte
}

type entry struct{ Name, Value string }

func renderSecrets(secrets ...secret) ([]byte, error) {
	type laidOut struct {
		Name, Part string
		Files      []entry
	}
	var out []laidOut
	for _, s := range secrets {
		l := laidOut{Name: s.Name, Part: s.Part}
		for _, name := range slices.Sorted(maps.Keys(s.Files)) {
			l.Files = append(l.Files, entry{name, base64.StdEncoding.EncodeToString(s.Files[name])})
		}
		out = append(out, l)
	}
	return render(secretsTemplate, struct {
		common
		Secrets []laidOut
	}{shared, out})
}

// The Secrets have data and no stringData, as every Secret that farcast applies
// (ADR 0023 decision 2).
var secretsTemplate = parse("the Secrets of Concourse", `
{{- range $i, $s := .Secrets}}
{{- if $i}}---
{{end}}apiVersion: v1
kind: Secret
metadata:
  name: {{$s.Name}}
  namespace: {{$.Namespace}}
  labels:
    app.kubernetes.io/name: {{$s.Part}}
    app.kubernetes.io/managed-by: farcast
type: Opaque
data:
{{- range $s.Files}}
  {{.Name}}: {{.Value}}
{{- end}}
{{end}}`)
