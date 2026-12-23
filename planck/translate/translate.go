// Package translate turns a parsed ./farcast manifest into the Kubernetes
// workloads that run it.
//
// It is the 4.2 half of Planck: the module provisions a cluster and then
// translates manifests into workloads, and does no watching, scaling or cost
// enforcement — those are TechnoCore's ([`../../technocore/README.md`]).
//
// Like [fatline/deploy], [datasphere/deploy] and [technocore/deploy] it renders
// plain YAML rather than depending on a Kubernetes client library, and every
// container it emits is Autopilot-admission compliant ([ADR 0003]).
//
// It is an exported package rather than planck/internal/translator, which is
// what the 1.2 roadmap sketched: the operator CLI has to render these workloads
// and Go's internal rule would put them out of its reach. Every other module's
// deploy package settled on the same shape.
//
// [ADR 0003]: ../../docs/adr/0003-gke-autopilot.md
package translate

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
)

// Defaults for a translated workload.
const (
	// SystemNamespace is where FarCast's own components live, and therefore
	// where an application's egress and storage traffic is allowed to go.
	SystemNamespace = "farcast-system"

	// FatLineService and FatLineEgressPort are the forward proxy an
	// application's outbound traffic must use. Nothing else is reachable:
	// the NetworkPolicy denies it and FatLine's allowlist enforces the hosts
	// (ADR 0005).
	// FatLineService is the ClusterIP Service carrying the forward proxy —
	// NOT the tunnel's Service, which is a public load balancer and does not
	// publish this port at all. The 4.2 walk found applications pointed at a
	// Service port that did not exist.
	FatLineService = "fatline-egress"

	// FatLineWorkload is the pod label the egress NetworkPolicy selects on.
	// The Service name and the workload name differ, and conflating them
	// produces a policy that permits nothing.
	FatLineWorkload   = "fatline"
	FatLineEgressPort = 3128

	// StorageService and StoragePort are the keyholder's data path.
	StorageService       = "datasphered"
	StoragePort          = 8443
	StorageStatusService = "datasphered-status"
	StorageStatusPort    = 8444

	// AIService and AIPort are AllThing's data path. It is one port: an
	// application asks for its answers and for AllThing's condition in the
	// same place, where AllThing knows who is asking. AIService is the
	// gateway's pod label too, which the egress NetworkPolicy selects on.
	AIService = "allthing"
	AIPort    = 8443

	// NodeLocalDNS is the link-local address GKE's NodeLocal DNSCache listens
	// on, and applications must be allowed to reach it or they resolve
	// nothing at all.
	//
	// Found on the 4.2 walk, twice: the build hit it first and the
	// application hit it again. A policy that permits DNS "to the kube-system
	// namespace" is correct on a cluster without the cache and silently wrong
	// on one with it — and the symptom is an application that cannot even
	// find FatLine's proxy, which reads like a broken app rather than a
	// policy.
	NodeLocalDNS = "169.254.20.10/32"

	// RequestCPUMilli and RequestMemMiB are the conservative starting
	// requests every translated application gets, matching what FarCast's own
	// components ask for.
	//
	// "Conservative" is PLAN 4.2's word and it is about cost, not headroom:
	// Autopilot bills requests, TechnoCore adapts them at 5.2, and a first
	// deploy that is too small fails visibly while one that is too large bills
	// silently. On a cluster without bursting support Autopilot raises these
	// to its own 250m/512Mi floor — the operator sees that in the cost report
	// rather than here.
	RequestCPUMilli = 100
	RequestMemMiB   = 128

	// DefaultPort is the container port a translated app is assumed to serve
	// on, and the port its Service publishes.
	DefaultPort = 8080
)

// Config parameterizes a translation.
type Config struct {
	// Manifest is the parsed ./farcast document.
	Manifest parser.Manifest

	// Namespace defaults to the manifest's top-level name. It is separate
	// from that name so a caller can deploy the same manifest twice under
	// different namespaces without editing the repository.
	Namespace string

	// Images maps each app's name to its digest-pinned image reference. Every
	// app in the manifest must have one: a translation that guessed, or that
	// emitted a tag, would deploy something other than what was built
	// (ADR 0007 decision 4).
	Images map[string]string

	// Instance is the instance these workloads belong to, recorded as a label
	// so a console or a bill reads as one recognisable set of resources.
	Instance string

	// Storage maps each app's name to everything that is ITS OWN about
	// storage: the leaf it presents, and the scope and secrets subtree that
	// leaf entitles it to (ADR 0018 decisions 1 and 5).
	//
	// An empty map means storage is not wired up, and the SDK reports the
	// capability as absent rather than reaching a keyholder it was not told
	// about. A map missing one app while others have entries is refused:
	// the keyholder admits only callers it can identify, so that application
	// would reach nothing and report a transport failure rather than a
	// misconfiguration.
	Storage map[string]AppStorage

	// StorageCAPEM is the instance CA certificate an application uses to
	// verify the keyholder. It is a certificate, not a key: it goes in a
	// ConfigMap, and putting it anywhere more guarded would imply it is
	// secret when it is published in every TLS handshake.
	StorageCAPEM []byte

	// StorageServerName pins the identity the keyholder must present,
	// separately from the address used to reach it (see sdk/go's
	// FARCAST_STORAGE_SERVER_NAME).
	StorageServerName string

	// AI maps the name of each app that is given AI to its identity there.
	//
	// Unlike Storage it may name some apps and not others: an app that is not
	// here gets no address, no certificate and no route to AllThing, and its
	// SDK reports the capability as absent. A name the manifest does not have
	// is refused, because it is an app that was meant to have AI and would
	// not.
	AI map[string]AppAI

	// AICAPEM and AIServerName are to AllThing what StorageCAPEM and
	// StorageServerName are to the keyholder. Both are required when AI names
	// an app.
	AICAPEM      []byte
	AIServerName string

	// Credentials maps each app's name to its egress credential (ADR 0013).
	//
	// Every app in the manifest must have one. A translation that left one out
	// would deploy an application FatLine cannot identify, which reaches
	// nothing and reports it as an unidentified caller rather than as a
	// misconfiguration — so it is refused here, where the message can say what
	// actually happened.
	Credentials map[string]string
}

// AppStorage is one application's whole storage identity.
//
// CertPEM and KeyPEM are the client leaf that names it
// farcast://<instance>/app/<namespace>/<name>; they travel in the same
// Kubernetes Secret as the egress credential and are the same class of thing —
// a scoped, rotatable transport credential.
//
// Scope and SecretsPrefix are what that leaf entitles it to. The caller
// supplies them rather than letting this package compose them, because the
// keyring is what actually owns a prefix and a name composed here could differ
// from the one minted there — a scope that owns nothing, discovered by an
// application failing to read its own data.
type AppStorage struct {
	CertPEM []byte
	KeyPEM  []byte
	// Scope is the keyring's name for this application's scope. The SDK sends
	// it as a cross-check the keyholder refuses on mismatch; it authorizes
	// nothing (ADR 0018 decision 1).
	Scope string
	// SecretsPrefix is this application's secrets subtree, fully qualified
	// and ending in "/".
	SecretsPrefix string
}

// AppAI is one application's identity at AllThing: the client leaf that names
// it farcast://<instance>/app/<namespace>/<name>, and its key. AllThing takes
// the application's name from the leaf and from nowhere else (ADR 0025
// decision 10).
//
// It is the same kind of leaf as AppStorage's, and may be the same one.
type AppAI struct {
	CertPEM []byte
	KeyPEM  []byte
}

func (c *Config) withDefaults() {
	if c.Namespace == "" {
		c.Namespace = c.Manifest.Name
	}
}

// Render produces the Kubernetes apply stream for a manifest: one Namespace,
// then a Secret, ConfigMap, NetworkPolicy, Deployment and Service for each app.
func Render(c Config) ([]byte, error) {
	c.withDefaults()
	if c.Manifest.Name == "" {
		return nil, fmt.Errorf("translate: the manifest has no name")
	}
	if len(c.Manifest.Apps) == 0 {
		return nil, fmt.Errorf("translate: manifest %q declares no apps", c.Manifest.Name)
	}
	if err := validateName(c.Namespace); err != nil {
		return nil, fmt.Errorf("translate: namespace %q: %w", c.Namespace, err)
	}
	if c.Namespace == SystemNamespace {
		// FarCast's own components live there, and an application namespace
		// is deleted wholesale when its deployment is removed.
		return nil, fmt.Errorf("translate: refusing to deploy applications into %q, which belongs to FarCast itself", SystemNamespace)
	}
	for app, st := range c.Storage {
		if st.SecretsPrefix != "" && !strings.HasSuffix(st.SecretsPrefix, "/") {
			// A prefix that does not end at a segment boundary claims a
			// partial name: "app" would also own "application/…". Refusing
			// here beats rendering a ConfigMap that points an application at
			// the wrong subtree.
			return nil, fmt.Errorf("translate: secrets prefix %q for app %q must end in %q", st.SecretsPrefix, app, "/")
		}
	}
	if strings.HasPrefix(c.Namespace, "kube-") {
		return nil, fmt.Errorf("translate: refusing to deploy into the managed namespace %q (ADR 0003)", c.Namespace)
	}

	if len(c.AI) > 0 && (len(c.AICAPEM) == 0 || c.AIServerName == "") {
		// Rendering the rest would deploy applications that report AI as
		// broken, one by one, for a fault that is here.
		return nil, fmt.Errorf("translate: AI is wired without the instance CA or without AllThing's name; " +
			"no application could verify the gateway it asks")
	}

	data := templateData{
		Namespace:            c.Namespace,
		Deployment:           c.Manifest.Name,
		Instance:             c.Instance,
		SystemNamespace:      SystemNamespace,
		FatLineService:       FatLineService,
		FatLineWorkload:      FatLineWorkload,
		FatLineEgressPort:    FatLineEgressPort,
		StorageService:       StorageService,
		StoragePort:          StoragePort,
		StorageStatusService: StorageStatusService,
		StorageStatusPort:    StorageStatusPort,
		AIService:            AIService,
		AIPort:               AIPort,
		AIServerName:         c.AIServerName,
		AICA:                 indentPEM(c.AICAPEM),

		StorageServerName: c.StorageServerName,
		StorageCA:         indentPEM(c.StorageCAPEM),
		NodeLocalDNS:      NodeLocalDNS,
		HasStorage:        len(c.Storage) > 0 && len(c.StorageCAPEM) > 0,
		RequestCPUMilli:   RequestCPUMilli,
		RequestMemMiB:     RequestMemMiB,
		Port:              DefaultPort,
	}

	seen := map[string]bool{}
	for _, app := range c.Manifest.Apps {
		if err := validateName(app.Name); err != nil {
			return nil, fmt.Errorf("translate: app %q: %w", app.Name, err)
		}
		if seen[app.Name] {
			return nil, fmt.Errorf("translate: app %q appears twice in the manifest", app.Name)
		}
		seen[app.Name] = true

		image := c.Images[app.Name]
		if image == "" {
			return nil, fmt.Errorf("translate: no image for app %q; every app must be built before it is translated", app.Name)
		}
		if !hasDigest(image) {
			return nil, fmt.Errorf("translate: image %q for app %q is not digest-pinned (want repo@sha256:<64 hex>)", image, app.Name)
		}
		credential := c.Credentials[app.Name]
		if credential == "" {
			return nil, fmt.Errorf("translate: no egress credential for app %q; FatLine could not tell which "+
				"application is calling, so it would reach nothing (ADR 0013)", app.Name)
		}
		entry := appData{
			Name: app.Name, Image: image,
			ProxyURLB64: secretValue([]byte(policy.ProxyURL("http",
				FatLineService+"."+SystemNamespace+".svc.cluster.local",
				FatLineEgressPort, app.Name, credential))),
		}
		if data.HasStorage {
			st := c.Storage[app.Name]
			if len(st.CertPEM) == 0 || len(st.KeyPEM) == 0 {
				return nil, fmt.Errorf("translate: no storage identity for app %q; the keyholder admits only "+
					"callers it can identify, so it would reach no storage at all (ADR 0018)", app.Name)
			}
			if st.Scope == "" || st.SecretsPrefix == "" {
				return nil, fmt.Errorf("translate: no storage scope for app %q; its leaf would name a scope "+
					"the keyring never minted (ADR 0018 decision 5)", app.Name)
			}
			entry.ClientCertB64 = secretValue(blockScalarText(st.CertPEM))
			entry.ClientKeyB64 = secretValue(blockScalarText(st.KeyPEM))
			entry.Scope = st.Scope
			entry.SecretsPrefix = st.SecretsPrefix
		}
		if ai, ok := c.AI[app.Name]; ok {
			if len(ai.CertPEM) == 0 || len(ai.KeyPEM) == 0 {
				return nil, fmt.Errorf("translate: no AI identity for app %q; AllThing admits only callers it can "+
					"identify, so it would get no answer at all", app.Name)
			}
			entry.HasAI = true
			entry.AICertB64 = secretValue(blockScalarText(ai.CertPEM))
			entry.AIKeyB64 = secretValue(blockScalarText(ai.KeyPEM))
		}
		data.Apps = append(data.Apps, entry)
	}
	for app := range c.AI {
		if !seen[app] {
			return nil, fmt.Errorf("translate: AI is wired for app %q, which the manifest does not have", app)
		}
	}

	var buf bytes.Buffer
	if err := workloadTemplate.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("translate: render workloads: %w", err)
	}
	return buf.Bytes(), nil
}

// validateName enforces the DNS-label shape Kubernetes requires for a
// namespace or a workload name. The manifest parser validates app names for
// its own purposes; this validates them for the thing they become.
func validateName(s string) error {
	if s == "" {
		return fmt.Errorf("must not be empty")
	}
	if len(s) > 63 {
		return fmt.Errorf("must be at most 63 characters")
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i != 0 && i != len(s)-1:
		default:
			return fmt.Errorf("must be a DNS label: lowercase letters, digits and interior hyphens")
		}
	}
	return nil
}

func hasDigest(image string) bool {
	_, digest, ok := strings.Cut(image, "@sha256:")
	if !ok || len(digest) != 64 {
		return false
	}
	for i := range len(digest) {
		switch c := digest[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// indentPEM lays a certificate out as a YAML block scalar body.
func indentPEM(pem []byte) string {
	if len(pem) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(pem), "\n"), "\n")
	for i, l := range lines {
		lines[i] = "    " + l
	}
	return strings.Join(lines, "\n")
}

// blockScalarText is the string a "|" block scalar holding pem reads as, which
// is what the egress Secret carried while it was rendered as stringData: the
// lines without their trailing newlines, then exactly one (YAML's clip
// chomping). indentPEM lays out the same lines. That holds for a PEM as
// encoding/pem writes it, which is the only kind run passes: LF line ends and
// no leading whitespace on its first line. A CRLF PEM, or one that is only
// newlines, would have read differently as a block scalar.
func blockScalarText(pem []byte) []byte {
	return []byte(strings.TrimRight(string(pem), "\n") + "\n")
}

// secretValue renders one value of a Secret's data: the standard base64 of
// the bytes the application reads.
func secretValue(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

type appData struct {
	Name  string
	Image string
	// ProxyURLB64 is the base64 of the app's egress address, which carries
	// its own credential (ADR 0013 decision 2).
	ProxyURLB64 string
	// ClientCertB64 and ClientKeyB64 are the base64 of the app's storage
	// identity, each PEM ending in one newline; empty when storage is not
	// wired.
	ClientCertB64 string
	ClientKeyB64  string
	// Scope and SecretsPrefix are this application's own key space.
	Scope         string
	SecretsPrefix string
	// HasAI is whether this app is given AI, and AICertB64 and AIKeyB64 the
	// base64 of its identity there, laid out like the storage pair.
	HasAI     bool
	AICertB64 string
	AIKeyB64  string
}

type templateData struct {
	Apps                 []appData
	Namespace            string
	Deployment           string
	Instance             string
	SystemNamespace      string
	FatLineService       string
	FatLineWorkload      string
	StorageService       string
	StorageStatusService string
	StorageServerName    string
	StorageCA            string
	NodeLocalDNS         string
	HasStorage           bool
	FatLineEgressPort    int
	StoragePort          int
	StorageStatusPort    int
	AIService            string
	AIServerName         string
	AICA                 string
	AIPort               int
	RequestCPUMilli      int
	RequestMemMiB        int
	Port                 int
}
