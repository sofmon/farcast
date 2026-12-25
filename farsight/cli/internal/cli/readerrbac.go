package cli

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sofmon/farcast/concourse/routes"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	pbuild "github.com/sofmon/farcast/planck/build"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// The reader's Kubernetes RBAC (ADR 0023 M2.3, design §7.2, P3 decided): two
// ClusterRoles, one bound cluster-wide and holding only namespaces list, the
// other a rule set bound per namespace, in farcast-system and in every
// namespace the kernel meters. The reader is therefore never bound in a kube-
// namespace, kube-system among them: validNamespace refuses those, for the
// reader's bindings as for the kernel's. GKE's other managed namespaces
// (gke-managed-system, gmp-system and the like) are not refused, so the reader
// is bound in one exactly when the operator meters it, as the kernel is. A
// binding outlives 'kernel meter --remove', which deletes nothing. Since
// M2.8 (design §33, A33-16) a Role and its RoleBinding in farcast-system
// alone add one more read there: a get of two ServiceAccounts, by name,
// whose uid a grant names. farcast asks for their metadata alone; the rule
// allows the whole object, which holds no secret value.

// readerScopeMetered is Reader.Scope once 'reader grant' has verified the
// reader read-only: the scope its consent named, farcast-system and every
// namespace the kernel meters, now and later. Only with it do 'kernel meter',
// 'kernel deploy' and 'run' bind the reader in a namespace they meter.
const readerScopeMetered = "metered"

// The names of the reader's RBAC objects. kube's kind table allows a
// ClusterRoleBinding by the one name readerNamespacesRole only.
// readerServiceAccountsRole names a Role and its RoleBinding, both in
// farcast-system alone.
const (
	readerRole                = "farcast-reader"
	readerNamespacesRole      = "farcast-reader-namespaces"
	readerServiceAccountsRole = "farcast-reader-serviceaccounts"
)

// readerConfigMaps are the ConfigMaps the reader may get, by name: exactly the
// names the read commands and the plan builders pass, taken from the same
// constants those call sites use, so the two cannot drift apart
// (TestReaderRoleNamesTheConfigMapsReadsUse). technocore-confirmed is not
// among them: only 'kernel confirm' reads and writes it, as the writer.
//
// The last one has no reader yet. It is the status record of the certificate
// renewer, which comes with ADR 0026's P3. The right to it is here already so
// that an operator runs 'reader grant' once more for that ADR and not twice.
var readerConfigMaps = []string{
	kernel.DefaultNamespacesName,  // world.go
	kernel.DefaultCheckpointName,  // costs.go, world.go
	kernel.DefaultProfilesName,    // usage.go
	fldeploy.PolicyConfigMap,      // runpolicy.go
	dsdeploy.PinConfigMapName(""), // storagepin.go
	routes.ConfigMapName,          // runpublic.go
	routes.CertificatesConfigMap,  // nothing before ADR 0026's P3
}

// readerServiceAccounts are the ServiceAccounts the reader may get in
// farcast-system, by name (design §33, A33-16): the keyholder's and the
// builder's, whose uid the bucket and the push grants name. A get through
// PartialObjectMetadata returns their metadata alone. They are granted by a
// Role of their own in farcast-system, never by the ClusterRole readerRole,
// which is bound in every metered namespace too
// (TestReaderRoleNamesTheServiceAccountsPlansRead).
var readerServiceAccounts = []string{
	dsdeploy.DefaultName,  // the keyholder, datasphered
	pbuild.ServiceAccount, // the builder, farcast-builder
}

// readerSubjectShape is every email a reader's RBAC may name: the derived
// account, farcast-reader- and 8 hex characters, at a project's
// iam.gserviceaccount.com (Google mode) or at a test name under .invalid
// (loopback mode, the domain derivedReader accepts); or, on the certificate
// route (ADR 0024 M3b.7), the drawn reader account, a letter and 29 of
// [a-z0-9], at a project's iam.gserviceaccount.com in either mode, which
// readerSubject holds equal to the account the record names. It holds only
// characters a plain YAML scalar keeps as they are, so the email can never
// become more than one scalar in the stream.
var readerSubjectShape = regexp.MustCompile(
	`^(?:farcast-reader-[0-9a-f]{8}@(?:` + googleProjectDomain + `|` + loopbackReaderDomain + `)|[a-z][a-z0-9]{29}@` + googleProjectDomain + `)$`)

// googleProjectDomain is a project's service-account domain: Google's
// project-ID shape, then .iam.gserviceaccount.com.
const googleProjectDomain = `[a-z][a-z0-9-]{4,28}[a-z0-9]\.iam\.gserviceaccount\.com`

// checkReaderSubject refuses an email the reader's RBAC may not name.
func checkReaderSubject(email string) error {
	if !readerSubjectShape.MatchString(email) {
		return fmt.Errorf("the reader %q is not an account farcast derives for a reader (farcast-reader- and 8 hex characters, "+
			"at a project's iam.gserviceaccount.com or at a test name under .invalid, or a reader account of 30 letters and digits "+
			"at a project's iam.gserviceaccount.com); no RBAC was rendered for it", email)
	}
	return nil
}

// readerBoundNamespaces is the namespaces the reader's RoleBindings go into:
// farcast-system first, then each of namespaces in its order, once each. Every
// one must be a DNS label outside kube- (validNamespace, as 'kernel meter'
// checks what it meters), so it stays one YAML scalar and never names a kube-
// namespace.
func readerBoundNamespaces(namespaces []string) ([]string, error) {
	out := []string{tcdeploy.DefaultNamespace}
	for _, ns := range namespaces {
		if err := validNamespace(ns); err != nil {
			return nil, fmt.Errorf("namespace %q: %v; no RBAC was rendered for the reader", ns, err)
		}
		if !slices.Contains(out, ns) {
			out = append(out, ns)
		}
	}
	return out, nil
}

// renderReaderRBAC is the whole of the reader's RBAC, as 'reader grant'
// applies it: the cluster-wide namespaces list (a ClusterRole and its
// ClusterRoleBinding), the per-namespace rule set (a ClusterRole never bound
// cluster-wide), the read of readerServiceAccounts (a Role and its
// RoleBinding, both farcast-reader-serviceaccounts, in farcast-system alone;
// since ADR 0023 M2.8, design §33, A33-16), and one RoleBinding of that rule
// set in farcast-system and in each of namespaces: 5 documents, and 1 more
// per namespace bound.
func renderReaderRBAC(email string, namespaces []string) ([]byte, error) {
	if err := checkReaderSubject(email); err != nil {
		return nil, err
	}
	bound, err := readerBoundNamespaces(namespaces)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(readerNamespacesRoleDoc)
	buf.WriteString("---\n")
	buf.WriteString(strings.NewReplacer("{{EMAIL}}", email).Replace(readerNamespacesBindingTemplate))
	buf.WriteString("---\n")
	buf.WriteString(strings.NewReplacer("{{CONFIGMAPS}}", strings.Join(readerConfigMaps, ", ")).Replace(readerRoleTemplate))
	buf.WriteString("---\n")
	buf.WriteString(strings.NewReplacer("{{NAMESPACE}}", tcdeploy.DefaultNamespace,
		"{{SERVICEACCOUNTS}}", strings.Join(readerServiceAccounts, ", ")).Replace(readerServiceAccountsRoleTemplate))
	buf.WriteString("---\n")
	buf.WriteString(strings.NewReplacer("{{NAMESPACE}}", tcdeploy.DefaultNamespace, "{{EMAIL}}", email).Replace(readerServiceAccountsBindingTemplate))
	for _, ns := range bound {
		b, err := renderReaderBinding(email, ns)
		if err != nil {
			return nil, err
		}
		buf.WriteString("---\n")
		buf.Write(b)
	}
	return buf.Bytes(), nil
}

// renderReaderBinding is one RoleBinding of the reader's rule set in one
// namespace: what 'kernel meter', 'kernel deploy' and 'run' add beside the
// kernel's own binding once 'reader grant' has recorded the metered scope.
func renderReaderBinding(email, namespace string) ([]byte, error) {
	if err := checkReaderSubject(email); err != nil {
		return nil, err
	}
	if err := validNamespace(namespace); err != nil {
		return nil, fmt.Errorf("namespace %q: %v; no RBAC was rendered for the reader", namespace, err)
	}
	return []byte(strings.NewReplacer("{{EMAIL}}", email, "{{NAMESPACE}}", namespace).Replace(readerBindingTemplate)), nil
}

// The six document shapes of design §7.2, as A33-16 amends it. Every
// substituted value is checked first: the email by checkReaderSubject, a
// namespace by validNamespace; the ConfigMap and ServiceAccount names, and
// farcast-system, are constants.
const (
	readerNamespacesRoleDoc = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: farcast-reader-namespaces
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
rules:
- apiGroups: [""]
  resources: [namespaces]
  verbs: [list]
`
	readerNamespacesBindingTemplate = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: farcast-reader-namespaces
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: farcast-reader-namespaces
subjects:
- apiGroup: rbac.authorization.k8s.io
  kind: User
  name: {{EMAIL}}
`
	readerRoleTemplate = `# A rule set, never bound cluster-wide: each RoleBinding below grants it in one namespace.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: farcast-reader
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
rules:
- apiGroups: [apps]
  resources: [deployments, statefulsets]
  verbs: [get, list]
- apiGroups: [""]
  resources: [pods]
  verbs: [list]
- apiGroups: [""]
  resources: [pods/log]
  verbs: [get]
- apiGroups: [batch]
  resources: [jobs]
  verbs: [get]
- apiGroups: [""]
  resources: [configmaps]
  resourceNames: [{{CONFIGMAPS}}]
  verbs: [get]
`
	readerServiceAccountsRoleTemplate = `# In farcast-system alone: the ServiceAccounts whose uid a grant names, by name.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: farcast-reader-serviceaccounts
  namespace: {{NAMESPACE}}
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
rules:
- apiGroups: [""]
  resources: [serviceaccounts]
  resourceNames: [{{SERVICEACCOUNTS}}]
  verbs: [get]
`
	readerServiceAccountsBindingTemplate = `apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: farcast-reader-serviceaccounts
  namespace: {{NAMESPACE}}
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: farcast-reader-serviceaccounts
subjects:
- apiGroup: rbac.authorization.k8s.io
  kind: User
  name: {{EMAIL}}
`
	readerBindingTemplate = `# One per namespace: farcast-system, and every metered namespace.
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: farcast-reader
  namespace: {{NAMESPACE}}
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: farcast-reader
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: farcast-reader
subjects:
- apiGroup: rbac.authorization.k8s.io
  kind: User
  name: {{EMAIL}}
`
)

// msgReaderBinding is how a command's result names each reader binding it
// adds.
const msgReaderBinding = "the reader %s may now read %s"

// readerSubject is the email the reader's RBAC binds for an instance: the
// recorded one, once checkedReader accepts the record and the email is the
// one farcast derives for the instance's mode, openCluster's own check (in
// Google mode it is then byte-equal to readerEmail(name, project); in loopback
// mode it is readerName(name) at a test name under .invalid; on the
// certificate route, in either mode, it is the record's reader account's
// email). The renderers check its shape again.
func readerSubject(dir config.Dir, meta *config.InstanceMetadata) (string, error) {
	if _, _, _, err := checkedReader(meta); err != nil {
		return "", err
	}
	if meta.Reader == nil {
		return "", noReaderRecorded(meta)
	}
	// "No RBAC was rendered for it" holds for 'reader grant' and for the
	// three commands that bind the reader later, which print this inside a
	// warning and then apply their own stream without it.
	if derived, ok := recordedReaderIsDerived(dir, meta); !ok {
		if routeOf(meta, config.RoleReader) == config.RouteCertificate {
			// The certificate route's account is printed in neither form.
			return "", refuse(errCredentialMissing, "instance %q records a reader email that is not its reader account's on the certificate route; no RBAC was rendered for it", meta.Name)
		}
		return "", refuse(errCredentialMissing, "instance %q records the reader %q, which is not the reader farcast derives for it (%s); no RBAC was rendered for it",
			meta.Name, meta.Reader.Email, derived)
	}
	return meta.Reader.Email, checkReaderSubject(meta.Reader.Email)
}

// readerIAMRole is the one IAM role the Cloud Shell script grants the reader,
// which 'reader grant' asks consent to rely on and its plan binds.
const readerIAMRole = "roles/container.clusterViewer"

// readerResources is what the reader's rule set grants per namespace, in
// readerRoleTemplate's rule order, the ConfigMaps aside (readerConfigMaps
// names those): the reader fact's resources (design §9.4, A23-33;
// TestReaderResourcesFollowTheRoleRuleOrder).
var readerResources = []string{"deployments", "statefulsets", "pods", "pods/log", "jobs"}

// meteredReaderNote is the reader email a command that starts metering a
// namespace binds there beside the kernel (design §7.2, "Where each part is
// applied"): only when 'reader grant' recorded the metered scope, the consent
// to "every namespace the kernel meters, now and later". Otherwise, and when
// the record cannot be rendered from, it is "" and no reader binding is
// added. In the second case it also returns warning, the line its caller
// prints (or, in a plan, carries as a notice; A23-26), since 'reader grant'
// would otherwise lead the operator to expect a binding. 'reader grant'
// opens the writer, so where this machine does not open it
// (writerOpensHere, ADR 0024 M3b.7) the warning says when it binds the
// reader (writerStep). A reader on a route openRole refuses other than none
// (the public-key route, or any route but the certificate, uploaded-key and
// none routes: readerRouteRefused) is bound by no command, and 'reader
// grant' refuses it whatever the writer: no binding is added for it, and the
// warning is openRole's refusal of the reader alone, naming no command,
// without its "; nothing was sent": the commands that carry the warning
// (kernel deploy, kernel meter, run) go on to write.
func meteredReaderNote(env *Env, name string, meta *config.InstanceMetadata) (email, warning string) {
	if meta.Reader == nil || meta.Reader.Scope != readerScopeMetered {
		return "", ""
	}
	if err := readerRouteRefused(name, meta); err != nil {
		return "", fmt.Sprintf("Warning: no reader binding is added: %s.", strings.TrimSuffix(err.Error(), "; nothing was sent"))
	}
	email, err := readerSubject(env.ConfigDir, meta)
	if err != nil && !writerOpensHere(meta) {
		return "", fmt.Sprintf("Warning: no reader binding is added: %v. Once the record is fixed, 'farcast reader grant %s' binds the reader in every metered namespace%s.", err, name, writerStep(meta))
	}
	if err != nil {
		return "", fmt.Sprintf("Warning: no reader binding is added: %v. 'farcast reader grant %s' binds the reader in every metered namespace once the record is fixed.", err, name)
	}
	return email, ""
}
