// Package policy is the per-application policy an instance's FatLine enforces:
// which applications exist, which external hosts each may reach, which other
// applications it may call, and the credential that identifies each one.
//
// It is the document [ADR 0013] decision 5 puts in a ConfigMap. The operator's
// machine writes it at `farcast run`; FatLine reads it from a mounted file and
// reloads on change. Both sides import this package so the writer and the
// reader cannot disagree about the format — the same reasoning that made
// JobName exported in planck/build.
//
// It carries hashes, never credentials ([ADR 0013] decision 3), so the document
// itself holds no secret material and may be a ConfigMap rather than a Secret.
//
// The calls are [ADR 0022]'s, decision 5.
//
// [ADR 0013]: ../../docs/adr/0013-per-application-egress-identity.md
// [ADR 0022]: ../../docs/adr/0022-app-to-app-through-fatline.md
package policy

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/sofmon/farcast/manifest/parser"
)

// Version is the shape of the document. A FatLine that reads a version it does
// not know refuses the whole document rather than enforcing part of one: a
// partially understood egress policy is a policy nobody can reason about.
//
// Version 2 added the calls between applications (2026-12-26). It replaced
// version 1, which no instance holds any more. FatLine's Deployment says which
// version its FatLine reads (deploy.PolicyVersionAnnotation).
const Version = 2

// CallPort is the one port an application is called on. It is the port planck
// gives every application (translate.DefaultPort); a test in the CLI, which
// imports both, holds the two together.
const CallPort = 8080

// SystemNamespace is where FarCast's own components run. Nothing in it calls or
// is called: what may reach the keyholder is the keyholder's own decision, and
// a call would be a second way there.
const SystemNamespace = "farcast-system"

// CredentialBytes is the size of an application's egress credential.
//
// 256 bits, which is what makes decision 3's plain SHA-256 correct rather than
// lazy: at this entropy an offline search is infeasible, so the slow KDF that
// protects a human-chosen password would buy nothing while sitting on the
// per-connection path.
const CredentialBytes = 32

// Document is the whole policy: every application on the instance.
type Document struct {
	Version int   `json:"version"`
	Apps    []App `json:"apps"`
}

// App is one application's identity and its declarations.
type App struct {
	// Name and Namespace identify the application. Namespace is the
	// deployment's namespace, so two deployments may each have an "api".
	Name      string `json:"name"`
	Namespace string `json:"namespace"`

	// CredentialSHA256 is the lowercase hex SHA-256 of the credential this
	// application presents. The credential itself lives only in the
	// application's own Secret and is never written here.
	CredentialSHA256 string `json:"credential_sha256"`

	// External is what this application declared, and the whole of what it may
	// reach. An empty list means it reaches nothing outside the instance,
	// which is a real and common answer rather than a missing one.
	External []parser.External `json:"external,omitempty"`

	// Calls is what this application declared of the applications it calls, and
	// the whole of what it may call.
	Calls []Call `json:"calls,omitempty"`

	// Service is where FatLine reaches this application, ServiceAddr of it. It
	// is there when another application calls this one.
	Service string `json:"service,omitempty"`
}

// Call is one application that another one declared it calls.
type Call struct {
	Namespace string `json:"namespace"`
	App       string `json:"app"`
	Reason    string `json:"reason"`
}

// ServiceAddr is where the application name of namespace is reached inside the
// cluster. The name is absolute, so no search path applies to it.
func ServiceAddr(namespace, name string) string {
	return fmt.Sprintf("%s.%s.svc.cluster.local.:%d", name, namespace, CallPort)
}

// MayCall reports whether a declared a call to the application name of
// namespace.
func (a App) MayCall(namespace, name string) bool {
	return slices.ContainsFunc(a.Calls, func(c Call) bool { return c.Namespace == namespace && c.App == name })
}

// Tenant is the key an App is enforced under.
//
// Namespaced, because a manifest's top-level name is only unique within an
// instance once the namespace is included — and `farcast run --namespace`
// exists precisely so the same manifest can be deployed twice.
func (a App) Tenant() string { return a.Namespace + "/" + a.Name }

// NewCredential mints an application's egress credential.
func NewCredential() (string, error) {
	b := make([]byte, CredentialBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("policy: mint an egress credential: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// HashCredential is what the document records for a credential.
func HashCredential(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}

// Identify returns the application a credential belongs to.
//
// The comparison is constant-time over every entry, and it does NOT stop at the
// first match: returning early would make the time taken depend on how far down
// the list the caller's application sits, which leaks the position of a valid
// credential to anything that can time a request.
//
// A username may accompany the credential on the wire and is deliberately
// ignored. It is the caller's own claim about who they are, useful only for
// reading a packet capture, and trusting it would make the credential
// decorative.
func (d *Document) Identify(credential string) (App, bool) {
	if credential == "" {
		return App{}, false
	}
	want := HashCredential(credential)
	var found App
	var ok bool
	for _, app := range d.Apps {
		if subtle.ConstantTimeCompare([]byte(app.CredentialSHA256), []byte(want)) == 1 {
			found, ok = app, true
		}
	}
	return found, ok
}

// Find returns the application name of namespace.
func (d *Document) Find(namespace, name string) (App, bool) {
	for _, app := range d.Apps {
		if app.Namespace == namespace && app.Name == name {
			return app, true
		}
	}
	return App{}, false
}

// ByTenant is the per-tenant declaration map FatLine's allowlist is built from.
func (d *Document) ByTenant() map[string][]parser.External {
	out := make(map[string][]parser.External, len(d.Apps))
	for _, app := range d.Apps {
		out[app.Tenant()] = app.External
	}
	return out
}

// Marshal renders the document, with applications in a stable order so an
// unchanged policy produces an unchanged ConfigMap and a redeploy does not look
// like a change.
func (d *Document) Marshal() ([]byte, error) {
	out := Document{Version: Version, Apps: append([]App(nil), d.Apps...)}
	sort.Slice(out.Apps, func(i, j int) bool { return out.Apps[i].Tenant() < out.Apps[j].Tenant() })
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("policy: encode: %w", err)
	}
	return append(body, '\n'), nil
}

// Parse reads a document and refuses one it cannot fully enforce.
func Parse(data []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("policy: decode: %w", err)
	}
	if d.Version != Version {
		return nil, fmt.Errorf("policy: document version %d, this build enforces %d; "+
			"refusing to enforce part of a policy it does not fully understand", d.Version, Version)
	}
	seen := map[string]string{}
	for i, app := range d.Apps {
		switch {
		case app.Name == "":
			return nil, fmt.Errorf("policy: apps[%d] has no name", i)
		case app.Namespace == "":
			return nil, fmt.Errorf("policy: app %q has no namespace", app.Name)
		case !isSHA256Hex(app.CredentialSHA256):
			return nil, fmt.Errorf("policy: app %q has no usable credential hash; "+
				"an application FatLine cannot identify would be denied on every request", app.Tenant())
		}
		// Two applications sharing a credential hash would make one of them
		// silently enforce the other's declarations — the exact confusion this
		// whole decision exists to prevent.
		if other, dup := seen[app.CredentialSHA256]; dup {
			return nil, fmt.Errorf("policy: %q and %q share a credential", other, app.Tenant())
		}
		seen[app.CredentialSHA256] = app.Tenant()
	}
	if err := d.checkCalls(); err != nil {
		return nil, err
	}
	return &d, nil
}

// checkCalls refuses a document whose calls FatLine could not enforce as they
// are written. `farcast run` writes a deployment's applications together, so
// none of these is a state a document passes through.
func (d *Document) checkCalls() error {
	apps := make(map[[2]string]App, len(d.Apps))
	for _, app := range d.Apps {
		// Whether a call is allowed is looked up by name, so a name has to mean
		// one application.
		key := [2]string{app.Namespace, app.Name}
		if _, dup := apps[key]; dup {
			return fmt.Errorf("policy: %q is there twice", app.Tenant())
		}
		apps[key] = app
		if want := ServiceAddr(app.Namespace, app.Name); app.Service != "" && app.Service != want {
			return fmt.Errorf("policy: %q is to be reached at %q, which is not its own address %q", app.Tenant(), app.Service, want)
		}
	}
	for _, app := range d.Apps {
		called := make(map[Call]bool, len(app.Calls))
		for _, c := range app.Calls {
			callee, there := apps[[2]string{c.Namespace, c.App}]
			name := c.Namespace + "/" + c.App
			key := Call{Namespace: c.Namespace, App: c.App}
			var fault string
			switch {
			case app.Namespace == SystemNamespace || c.Namespace == SystemNamespace:
				fault = "nothing in " + SystemNamespace + " calls or is called"
			case c.Namespace != app.Namespace:
				// The other side has to agree to such a call, and this document
				// has no place yet to say that it does (ADR 0022, phase B).
				fault = "calls between two deployments are not built yet"
			case c.App == app.Name:
				fault = "it is the application itself"
			case !there:
				fault = "there is no such application"
			case callee.Service == "":
				fault = "that application has no address"
			case called[key]:
				fault = "it is there twice"
			default:
				called[key] = true
				continue
			}
			return fmt.Errorf("policy: the call of %q to %q: %s", app.Tenant(), name, fault)
		}
	}
	return nil
}

func isSHA256Hex(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// ProxyURL is the value an application receives as FARCAST_FATLINE_PROXY.
//
// The credential rides as userinfo, which is the universal HTTP proxy
// convention: Go's net/http sets Proxy-Authorization from it automatically, as
// do curl, requests and Node. That is what makes decision 2 true — an
// application does exactly what it did before, which is read one variable.
//
// The username is the application's name. It authorises nothing and exists so
// that a human reading a connection can tell who it claims to be.
func ProxyURL(scheme, host string, port int, app, credential string) string {
	return fmt.Sprintf("%s://%s:%s@%s:%d", scheme, urlSafe(app), credential, host, port)
}

// urlSafe keeps a name that would need percent-encoding out of the userinfo.
// Manifest names are DNS labels, so this never fires on a valid manifest; it is
// here so that a future name shape cannot silently produce a malformed URL.
func urlSafe(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}
