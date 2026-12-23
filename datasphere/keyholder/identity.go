package keyholder

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/sofmon/farcast/datasphere"
)

// Identity on the data path — ADR 0018 decision 1.
//
// Until this file existed the data listener authenticated the server only, and
// a caller was admitted by network position: a NetworkPolicy limited the port
// to application pods, and the scope a request named travelled in a header
// every application was given identically. ADR 0017 drew the consequence —
// applications in one instance could read each other's objects, and no scheme
// that handed out more scope NAMES could fix it, because a name the caller
// declares is a label, not a boundary.
//
// Now the caller presents a leaf from the instance CA, the leaf's URI names a
// role, and what the caller may reach is derived from the role. The scope
// header remains as a cross-check the keyholder refuses on mismatch; it is no
// longer an authorization input. The formats mirror fatline/identity — the
// modules mirror shapes, they do not import each other — and a test asserts
// the two agree.

// Role is what a leaf's URI says its holder is.
type Role string

const (
	// RoleOperator is the operator's own machine: the CA key and the keyring
	// live beside this leaf, so it is served everything the keyholder holds.
	RoleOperator Role = "operator"
	// RoleKeeper is a keeper device. It re-seeds and reports, and is REFUSED
	// on the data path: a keeper leaf never reads (ADR 0018 decision 2).
	RoleKeeper Role = "keeper"
	// RoleDevice is a thin device — a tablet, a second machine — holding a
	// leaf and no keyring. Served every scope the keyholder holds except those
	// of FarCast's own components, and never admitted to the control surface:
	// a data leaf never pushes.
	RoleDevice Role = "device"
	// RoleApp is a deployed application, served the scope its identity is
	// entitled to and nothing else.
	RoleApp Role = "app"
	// RoleSystem is a component of FarCast's own, served its own scope and
	// nothing else. Today that is AllThing (ADR 0025 decision 10).
	RoleSystem Role = "system"
)

// Identity is a parsed leaf URI.
type Identity struct {
	Role     Role
	Instance string
	// Name is the device name for a keeper or device, the application name
	// for an app, and the component for a system identity. Namespace is set
	// for an app only.
	Name      string
	Namespace string

	// BundleDigest is set for a keeper only: the digest of the one bundle its
	// leaf was issued for (KeeperBundleURIPrefix). Empty is a leaf that binds
	// none, which is a keeper enrolled before the binding existed.
	BundleDigest string
}

// KeeperBundleURIPrefix starts the second URI SAN a keeper's leaf carries: the
// digest of the bundle it was enrolled with. It mirrors fatline/identity, which
// issues it; a test asserts the two agree.
//
// It is what makes "a stolen leaf without its bundle cannot substitute keys"
// true. A key ID is a label (ADR 0008 decision 3), so a pin of IDs admits a
// bundle that carries keys of its own making under the pinned labels; the
// digest admits one bundle exactly, the one the operator's CA signed for.
const KeeperBundleURIPrefix = "urn:farcast:keeper-bundle:sha256:"

// keeperBundleDomain separates this digest from every other SHA-256 of a
// bundle's bytes.
const keeperBundleDomain = "farcast-keeper-bundle-v1"

// KeeperBundleDigest is the hex digest a keeper's leaf binds: SHA-256 over a
// domain label and the marshalled bundle. It is a digest of key material and
// so is never written anywhere the cloud stores; it rests on the device beside
// the bundle it names and travels only inside TLS.
func KeeperBundleDigest(payload []byte) string {
	h := sha256.New()
	h.Write([]byte(keeperBundleDomain))
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

// ErrKeeperBundle reports a keeper pushing a bundle other than the one its
// leaf was issued for, or a keeper whose leaf binds none.
var ErrKeeperBundle = errors.New("keyholder: a keeper may push only the bundle its leaf was issued for; re-enrol it")

// bindsBundle checks a keeper's push against the bundle its leaf names. Every
// other role is unaffected. A keeper leaf that binds no bundle is refused: it
// predates the binding, and re-enrolment — which every rotation already
// requires — issues one that does.
func (id Identity) bindsBundle(payload []byte) error {
	if id.Role != RoleKeeper {
		return nil
	}
	if id.BundleDigest == "" {
		return fmt.Errorf("%w: this leaf binds no bundle", ErrKeeperBundle)
	}
	if subtle.ConstantTimeCompare([]byte(KeeperBundleDigest(payload)), []byte(id.BundleDigest)) != 1 {
		return ErrKeeperBundle
	}
	return nil
}

// ErrNotAuthorized reports a caller the data path identified and will not
// serve for this key. It reaches an application as the frozen "permission"
// code: this caller may not touch that key.
var ErrNotAuthorized = errors.New("keyholder: this identity is not authorized for that key")

// ErrNoIdentity reports a data-path request that carried no client leaf.
//
// It can only arise when the listener was configured without mutual TLS —
// DataTLS and ControlTLS make the handshake itself refuse — so it is the guard
// against a composition root wiring a handler behind the wrong listener,
// rather than a condition an application or a keeper should ever see. Both
// the data and the control surface raise it, so it names neither.
var ErrNoIdentity = errors.New("keyholder: this surface requires a client identity")

// ParseIdentity reads a leaf URI for one instance.
//
// A URI for another instance is refused twice over. The prefix check below
// refuses it by name, with an error that says so; and even without that check
// the shape switch would refuse it, because a URI whose prefix was not
// stripped matches no role. Mutation testing found the first is therefore not
// load-bearing for refusal — only for the message — and that is recorded here
// rather than left to look like a boundary. The boundary against another
// instance is the CA: a leaf minted for staging never verifies against prod's.
func ParseIdentity(uri, instance string) (Identity, error) {
	prefix := "farcast://" + instance + "/"
	rest, ok := strings.CutPrefix(uri, prefix)
	if !ok || instance == "" {
		return Identity{}, fmt.Errorf("%w: not an identity for this instance", ErrNotAuthorized)
	}
	parts := strings.Split(rest, "/")
	switch {
	case rest == string(RoleOperator):
		return Identity{Role: RoleOperator, Instance: instance}, nil
	case len(parts) == 2 && parts[0] == string(RoleKeeper) && parts[1] != "":
		return Identity{Role: RoleKeeper, Instance: instance, Name: parts[1]}, nil
	case len(parts) == 2 && parts[0] == string(RoleDevice) && parts[1] != "":
		return Identity{Role: RoleDevice, Instance: instance, Name: parts[1]}, nil
	case len(parts) == 3 && parts[0] == string(RoleApp) && parts[1] != "" && parts[2] != "":
		return Identity{Role: RoleApp, Instance: instance, Namespace: parts[1], Name: parts[2]}, nil
	// A closed set, unlike devices and applications. Those are named by the
	// operator; a component is named here, by whoever decided that it needs an
	// identity on this path. An issuer's typo reaches nothing.
	case len(parts) == 2 && parts[0] == string(RoleSystem) && parts[1] == datasphere.AllThing:
		return Identity{Role: RoleSystem, Instance: instance, Name: parts[1]}, nil
	}
	// An unnamed keeper or device, an app with no namespace, a component
	// nobody declared, an unknown role: all refused. Every principal is named
	// so that one can be revoked alone.
	return Identity{}, fmt.Errorf("%w: unrecognized identity shape", ErrNotAuthorized)
}

// AllowData authorizes the identities admitted to the data path at all.
//
// Operator, device, application and AllThing leaves are admitted; a keeper leaf
// is not, and the refusal is deliberate rather than an omission. What each
// admitted role may then reach is decided per request by Identity.MayReach —
// this answers only "may this peer speak to storage".
func AllowData(instance string) func(uri string) bool {
	return func(uri string) bool {
		id, err := ParseIdentity(uri, instance)
		if err != nil {
			return false
		}
		return id.Role != RoleKeeper
	}
}

// MayReach reports whether this identity may touch keys in the named scope.
//
// The operator reaches every scope the keyholder holds. A device reaches every
// one but those of FarCast's own components (ADR 0025 decision 10): AllThing's
// holds what every application asked and was answered, and the record of what
// may leave the instance, which is more than a tablet should open. The refusal
// is by the name every such scope shares, so it covers the next one too.
//
// A component reaches exactly one scope, its own. So does an application: the
// one named for the namespace and application its leaf names (ADR 0018 decision
// 5). Before per-application scopes this compared against the single shared
// scope every application was given, which is why authorization was the only
// thing separating neighbours; now the scope is the boundary and this check is
// what binds a leaf to it.
//
// A scope name that cannot be composed — the namespace and application are too
// long together — is not reachable by anyone, which is the safe direction: the
// mint would have failed too, so there is nothing there to reach.
func (id Identity) MayReach(scopeName string) bool {
	switch id.Role {
	case RoleOperator:
		return true
	case RoleDevice:
		return !strings.HasPrefix(scopeName, datasphere.SystemScopeName(""))
	case RoleApp:
		own, err := datasphere.AppScopeName(id.Namespace, id.Name)
		return err == nil && scopeName == own
	case RoleSystem:
		return scopeName == datasphere.SystemScopeName(id.Name)
	default:
		return false
	}
}

// MayPush reports whether this identity may push a bundle with an intent.
//
// The intent arrives in the request, so it is a claim, and before this check
// it was the whole of the authorization: a keeper that asked with
// intent=operator-unseal was treated as a person, and walked through an
// operator hold. What a caller may claim now follows from the leaf the CA
// issued it. A keeper re-seeds and nothing else — that role is the entire
// point of handing an unattended device a leaf at all. The operator may claim
// any intent, the conservative restart-reseed included.
func (id Identity) MayPush(intent Intent) bool {
	switch id.Role {
	case RoleOperator:
		return intent == IntentOperator || intent == IntentHandOver || intent == IntentReseed
	case RoleKeeper:
		return intent == IntentReseed
	default:
		return false
	}
}

// MaySeal reports whether this identity may seal, place an operator hold, or
// release one. Only the operator. An operator hold is a person's decision; a
// keeper that could release one could clear it, and a keeper that could place
// one could put a decision in the operator's name.
func (id Identity) MaySeal() bool { return id.Role == RoleOperator }

// A note on secrets, and why there is no separate check for them.
//
// There used to be one. When every application shared a scope, the secrets
// subtree was the only layout that named its owner — <scope>/secrets/<app>/…
// — so it was the only place a per-application boundary could be enforced at
// all, and MayTouchSecret enforced it by comparing that segment against the
// caller's name.
//
// With a scope per application the subtree is inside the scope, so MayReach
// has already answered: an application that reaches the scope reaches its own
// secrets, and one that does not reaches nothing in it. A second check keyed
// on the path would be a second place for the rule to live and drift. What
// remains is refuseSecretMutation — nothing that runs in the instance creates
// or destroys a secret — which is about the OPERATION and not about whose key
// it is.

// identityFrom reads the caller's identity from the TLS connection.
//
// The leaf has already been verified against the instance CA by the
// listener, and its URI already admitted by AllowData, so this is a parse and
// not a check. A request with no peer certificate is refused: it means the
// handler is behind a listener that did not demand one, which is the
// fail-open ADR 0018 decision 1 says must not exist.
func identityFrom(r *http.Request, instance string) (Identity, error) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return Identity{}, ErrNoIdentity
	}
	uris := r.TLS.PeerCertificates[0].URIs
	for _, u := range uris {
		id, err := ParseIdentity(u.String(), instance)
		if err != nil {
			continue
		}
		if id.Role == RoleKeeper {
			if id.BundleDigest, err = bundleDigestOf(uris); err != nil {
				return Identity{}, err
			}
		}
		return id, nil
	}
	return Identity{}, fmt.Errorf("%w: the client leaf carries no identity for this instance", ErrNotAuthorized)
}

// bundleDigestOf reads the bundle digest a keeper leaf carries. More than one
// is refused rather than chosen between: a leaf that names two bundles binds
// neither.
func bundleDigestOf(uris []*url.URL) (string, error) {
	digest := ""
	for _, u := range uris {
		d, ok := strings.CutPrefix(u.String(), KeeperBundleURIPrefix)
		if !ok {
			continue
		}
		if digest != "" {
			return "", fmt.Errorf("%w: the leaf names more than one bundle", ErrNotAuthorized)
		}
		if b, err := hex.DecodeString(d); err != nil || len(b) != sha256.Size || d != strings.ToLower(d) {
			return "", fmt.Errorf("%w: the leaf's bundle digest is malformed", ErrNotAuthorized)
		}
		digest = d
	}
	return digest, nil
}
