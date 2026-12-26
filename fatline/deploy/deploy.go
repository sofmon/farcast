// Package deploy renders FatLine's own Kubernetes workload — the Namespace,
// mTLS Secret, Deployment, and Service that run FatLine inside an instance — as
// a multi-document YAML apply stream. FatLine owns the shape of how it is
// deployed; `farcast connect` (2.3) applies the output in-process, one
// server-side apply per document (ADR 0023 M2.7).
//
// It is the one-off precursor to Planck's general manifest→workload translator
// (4.2). It deliberately renders plain YAML rather than depending on a
// Kubernetes client library — the operator-side toolchain stays minimal-deps
// (the CLI applies with its own in-process client, not client-go; ADR 0023).
// Every container carries resource requests and drops privilege, so the
// workload is GKE Autopilot-admission-compliant (ADR 0003).
package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/sofmon/farcast/fatline/policy"
	"strings"
	"text/template"
)

// Carrier is how the operator's tunnel traffic reaches FatLine.
type Carrier string

const (
	// CarrierLoadBalancer fronts FatLine with a public, mTLS-gated L4 passthrough
	// load balancer (the default 2.3 point of presence, ADR 0005).
	CarrierLoadBalancer Carrier = "LoadBalancer"
	// CarrierClusterIP exposes FatLine only inside the cluster (the control-plane
	// port-forward fallback's service type; bound in a later phase).
	CarrierClusterIP Carrier = "ClusterIP"
)

// Defaults for the FatLine workload.
const (
	DefaultNamespace  = "farcast-system"
	DefaultName       = "fatline"
	DefaultTunnelPort = 8443
	DefaultEgressPort = 3128
	secretName        = "fatline-mtls"
	tlsMountPath      = "/etc/fatline/tls"

	// PolicyConfigMap is where the per-application egress policy lives, and
	// PolicyKey the entry inside it. Exported because `farcast run` writes the
	// same ConfigMap this deployment mounts: two spellings of one name is the
	// join that mounts an empty volume forever (ADR 0013 decision 5).
	PolicyConfigMap = "fatline-egress-policy"
	PolicyKey       = "policy.json"
	policyMountPath = "/etc/fatline/policy"

	// PolicyVersionAnnotation is where FatLine's Deployment says which version
	// of the policy document its FatLine reads. `farcast run` reads it before it
	// writes a policy, because a FatLine that is older than the document would
	// refuse the whole of it (ADR 0022 decision 5).
	PolicyVersionAnnotation = "farcast.sofmon.com/policy-version"
	// envNode is fatline.EnvNode; a test pins the two together without the
	// manifest renderer importing the data plane.
	envNode = "FATLINE_NODE"

	// EgressService is the in-cluster name applications send outbound traffic
	// to. It is a SEPARATE ClusterIP Service from the tunnel's, and that
	// separation is the point rather than tidiness: the tunnel's Service is a
	// public load balancer (ADR 0005), so adding the proxy port to it would
	// publish an open forward proxy on the internet.
	//
	// Added at 4.2, after the validation walk found applications pointed at a
	// Service port that did not exist — FARCAST_FATLINE_PROXY resolved and
	// connected to nothing.
	EgressService = "fatline-egress"

	// DefaultReplicas is two for the same reason datasphered runs two
	// (ADR 0008 decision 6, ADR 0009 decision 11), and the reason is not
	// throughput. Every unseal push — and every keeper reseed at 5.4 — rides
	// this tunnel, so a single replica makes recovery time a function of
	// FatLine's own reschedule during exactly the node-drain window that
	// sealed storage in the first place. The marginal replica is ~$4/month
	// against an instance floor of roughly $73; the alternative is an
	// instance that cannot be unsealed while it keeps billing.
	//
	// Not a tuning knob. Config.Replicas exists so tests can render one, not
	// so a deployment can quietly go back to being unrecoverable.
	DefaultReplicas = 2

	// RequestCPUMilli and RequestMemMiB are the container's declared resource
	// requests, and they are exported because Autopilot bills requests: the
	// operator-facing cost estimate is computed from these very constants
	// (technocore/pricing), so the number quoted in a confirmation prompt
	// cannot drift from the number the manifest actually asks for.
	RequestCPUMilli = 100
	RequestMemMiB   = 128

	// ShrikeName is the monitoring sidecar's container name, and the socket
	// constants are the wire between it and FatLine.
	//
	// Shrike is co-scheduled rather than run as its own workload because the
	// wire is a Unix socket on a shared emptyDir: the decision stream never
	// touches the network, so it cannot be observed, delayed or spoofed by
	// anything else in the cluster, and there is no second Service to secure.
	// Shrike LISTENS and FatLine dials, so the socket exists only while the
	// monitor does — which is what makes FatLine's fail-open behaviour the
	// normal case rather than an error path.
	ShrikeName       = "shrike"
	shrikeSocketDir  = "/run/fatline"
	shrikeSocketPath = shrikeSocketDir + "/shrike.sock"

	// ShrikeStatusPort serves the live security picture as JSON. It binds
	// LOOPBACK, inside the Pod, and it still does: there is no Service and no
	// listener the cluster can reach. What changed at 5.1b is that something
	// reaches for it — `farcast usage` reads the per-application network
	// picture — and the reader is the operator, over the mTLS tunnel.
	//
	// That needed no new exposure at all, because FatLine's stream relay runs
	// in this same Pod and therefore shares its loopback: the route below
	// dials 127.0.0.1 from inside. An operator leaf reaches the picture; the
	// cluster still cannot.
	ShrikeStatusPort = 9090

	// ShrikeStreamRoute is the name an operator asks for to reach the status
	// endpoint through the tunnel. Routes are a closed list fixed at deploy
	// time and a caller names a route rather than an address, so this adds one
	// named destination and not a port-forward.
	ShrikeStreamRoute = "shrike"

	// ShrikeRequestCPUMilli and ShrikeRequestMemMiB are the sidecar's declared
	// requests, exported for the same reason FatLine's are: the cost estimate
	// an operator confirms is computed from these constants.
	//
	// On paper they add to the Pod. Whether they add to the BILL depends on
	// Autopilot's per-Pod minimum, which the fatline container alone already
	// sits under — so this is stated as an addition rather than modelled as
	// free, because a cost claim this project cannot verify is one it should
	// not make.
	ShrikeRequestCPUMilli = 50
	ShrikeRequestMemMiB   = 64

	// PodRequestCPUMilli and PodRequestMemMiB are what one FatLine Pod asks
	// for in total. Autopilot bills the POD, and since the monitor is
	// co-scheduled the Pod is two containers — so a cost model quoting only
	// the fatline container would understate the standing charge an operator
	// is being asked to approve. Every estimate reads these, not the
	// per-container constants.
	PodRequestCPUMilli = RequestCPUMilli + ShrikeRequestCPUMilli
	PodRequestMemMiB   = RequestMemMiB + ShrikeRequestMemMiB
)

// Config parameterizes the rendered FatLine workload. The Secret carries the CA
// *certificate* (to verify operator clients) plus FatLine's own server leaf+key
// — never the CA private key, which stays on the operator's machine.
type Config struct {
	Namespace  string  // default DefaultNamespace
	Name       string  // default DefaultName
	Image      string  // FatLine container image (required)
	Carrier    Carrier // default CarrierLoadBalancer
	TunnelPort int     // default DefaultTunnelPort
	EgressPort int     // default DefaultEgressPort
	Replicas   int     // default DefaultReplicas

	// StreamRoutes are the in-instance services the operator may reach
	// through the tunnel, each as name=host:port[=ordinals]. They are fixed
	// here, at deploy time, because a caller names a route and never an
	// address — that is what keeps an operator credential from becoming a
	// general port-forward into the cluster.
	StreamRoutes []string
	// KeeperRoutes names the stream routes a keeper device may open as well
	// as the operator. Every other route is the operator's alone.
	KeeperRoutes []string

	// ShrikeImage co-schedules the Shrike monitor as a sidecar. Empty renders
	// FatLine alone, which is what every deployment did before 2.2's sidecar
	// shipped — FatLine still logs every decision itself either way.
	ShrikeImage string

	CACertPEM     []byte
	ServerCertPEM []byte
	ServerKeyPEM  []byte
}

func (c *Config) withDefaults() {
	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}
	if c.Name == "" {
		c.Name = DefaultName
	}
	if c.Carrier == "" {
		c.Carrier = CarrierLoadBalancer
	}
	if c.TunnelPort == 0 {
		c.TunnelPort = DefaultTunnelPort
	}
	if c.EgressPort == 0 {
		c.EgressPort = DefaultEgressPort
	}
	if c.Replicas == 0 {
		c.Replicas = DefaultReplicas
	}
}

// Render produces the Kubernetes apply stream (Namespace, Secret, Deployment,
// PodDisruptionBudget, Service) as multi-document YAML, applied in stream
// order.
func Render(c Config) ([]byte, error) {
	c.withDefaults()
	if c.Image == "" {
		return nil, errors.New("deploy: FatLine image is required")
	}
	if len(c.CACertPEM) == 0 || len(c.ServerCertPEM) == 0 || len(c.ServerKeyPEM) == 0 {
		return nil, errors.New("deploy: incomplete mTLS material (need CA cert + server leaf+key)")
	}
	if c.Carrier != CarrierLoadBalancer && c.Carrier != CarrierClusterIP {
		return nil, fmt.Errorf("deploy: unknown carrier %q", c.Carrier)
	}
	if c.Replicas < 1 {
		return nil, fmt.Errorf("deploy: replicas must be at least 1, got %d", c.Replicas)
	}

	data := templateData{
		Namespace:       c.Namespace,
		Name:            c.Name,
		Image:           c.Image,
		Carrier:         string(c.Carrier),
		TunnelPort:      c.TunnelPort,
		EgressPort:      c.EgressPort,
		Replicas:        c.Replicas,
		RequestCPUMilli: RequestCPUMilli,
		RequestMemMiB:   RequestMemMiB,
		SecretName:      secretName,
		EgressService:   EgressService,
		MountPath:       tlsMountPath,
		PolicyMountPath: policyMountPath,
		PolicyConfigMap: PolicyConfigMap,
		PolicyKey:       PolicyKey,
		PolicyVersion:   policy.Version,
		EnvNode:         envNode,

		PolicyVersionAnnotation: PolicyVersionAnnotation,
		CACert:                  base64.StdEncoding.EncodeToString(c.CACertPEM),
		ServerCert:              base64.StdEncoding.EncodeToString(c.ServerCertPEM),
		ServerKey:               base64.StdEncoding.EncodeToString(c.ServerKeyPEM),
		StreamRoutes:            c.StreamRoutes,
		KeeperRoutes:            c.KeeperRoutes,
		MTLSHash:                mtlsHash(c.CACertPEM, c.ServerCertPEM, c.ServerKeyPEM),

		ShrikeImage:           c.ShrikeImage,
		ShrikeName:            ShrikeName,
		ShrikeSocketDir:       shrikeSocketDir,
		ShrikeSocketPath:      shrikeSocketPath,
		ShrikeStatusPort:      ShrikeStatusPort,
		ShrikeRequestCPUMilli: ShrikeRequestCPUMilli,
		ShrikeRequestMemMiB:   ShrikeRequestMemMiB,
	}
	var buf bytes.Buffer
	if err := workloadTemplate.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("deploy: render workload: %w", err)
	}
	return buf.Bytes(), nil
}

// mtlsHash fingerprints the mTLS material so a change to it reaches the running
// process.
//
// Kubernetes updates a mounted Secret in place, and FatLine reads its
// certificate once at start-up — so rotating the material while the Deployment
// spec stays byte-identical would update the Secret, restart nothing, and let
// `kubectl rollout status` report success against a Pod still serving the old
// certificate. Carrying the fingerprint in the pod template makes any change to
// the material a spec change, which is what actually triggers a rolling
// restart.
func mtlsHash(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

type templateData struct {
	StreamRoutes    []string
	KeeperRoutes    []string
	Namespace       string
	Name            string
	Image           string
	Carrier         string
	TunnelPort      int
	EgressPort      int
	Replicas        int
	SecretName      string
	EgressService   string
	MountPath       string
	PolicyMountPath string
	PolicyConfigMap string
	PolicyKey       string
	PolicyVersion   int
	EnvNode         string
	MTLSHash        string
	CACert          string
	ServerCert      string
	ServerKey       string

	PolicyVersionAnnotation string

	// Rendered from the exported constants rather than written into the
	// template, so the cost estimate and the manifest quote one number.
	RequestCPUMilli int
	RequestMemMiB   int

	ShrikeImage           string
	ShrikeName            string
	ShrikeSocketDir       string
	ShrikeSocketPath      string
	ShrikeStatusPort      int
	ShrikeRequestCPUMilli int
	ShrikeRequestMemMiB   int
}

// workloadTemplate renders an Autopilot-compliant FatLine workload: resource
// requests on the container, no privilege, runs as non-root, drops all caps.
// FatLine terminates mTLS in userspace, so only the tunnel port is exposed; the
// egress proxy is in-cluster only (apps reach it via the SDK env var, 4.2).
var workloadTemplate = template.Must(template.New("fatline").Parse(`apiVersion: v1
kind: Namespace
metadata:
  name: {{.Namespace}}
  labels:
    app.kubernetes.io/managed-by: farcast
---
apiVersion: v1
kind: Secret
metadata:
  name: {{.SecretName}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: fatline
type: Opaque
data:
  ca.crt: {{.CACert}}
  server.crt: {{.ServerCert}}
  server.key: {{.ServerKey}}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: fatline
    app.kubernetes.io/managed-by: farcast
    # Classified last-to-die (ADR 0008, ADR 0009 decision 6). TechnoCore's
    # cost shutdown stops applications only: stopping the tunnel would leave
    # storage impossible to unseal while the instance carried on billing.
    farcast.sofmon.com/tier: system
  annotations:
    # Which version of the policy document this FatLine reads.
    {{.PolicyVersionAnnotation}}: "{{.PolicyVersion}}"
spec:
  replicas: {{.Replicas}}
  # Two by default (ADR 0009 decision 11). maxUnavailable defaults to 25%,
  # which rounds DOWN to 0 at two replicas, and maxSurge rounds UP to 1 — so a
  # certificate rotation or image bump adds a pod before it removes one and the
  # tunnel never goes to zero during a rollout. Stated because the property is
  # a consequence of the replica count, and would silently disappear at one.
  selector:
    matchLabels:
      app.kubernetes.io/name: fatline
  template:
    metadata:
      labels:
        app.kubernetes.io/name: fatline
        # The kernel selects pods by this label (technocore/kernel.ManagedBy).
        # It is on the workload above as well, but a controller does not copy
        # its own labels onto the pods it creates — so without it here the
        # meter sees nothing at all and reports $0 forever.
        app.kubernetes.io/managed-by: farcast
        # On the pod too, not only the Deployment: TechnoCore reads pods to
        # meter and workloads to scale, and a label on one of the two is a
        # classification with a hole in it.
        farcast.sofmon.com/tier: system
      annotations:
        # Fingerprint of the mounted mTLS material. It exists to make a
        # certificate rotation restart the Pod: without it the Deployment spec
        # would be unchanged, apply would be a no-op, and the old certificate
        # would keep serving while the rollout reported success.
        farcast.sofmon.com/mtls-hash: {{.MTLSHash}}
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        # The mTLS material is mounted 0440 and owned by this group. Without
        # fsGroup the kubelet leaves the secret owned by root, and FatLine —
        # which runs as 65532 and must not run as root — cannot read the key it
        # was given. (Caught by the first live deploy: permission denied on
        # server.crt, crash-looping.)
        fsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
      # ScheduleAnyway, matching datasphered's constraint and its reasoning: on
      # Autopilot a hard DoNotSchedule leaves the second replica Pending when
      # only one node fits, which is the single-replica outage this constraint
      # was added to prevent. Co-located replicas still survive a pod OOM and a
      # rollout; a Pending replica survives nothing.
      topologySpreadConstraints:
        - maxSkew: 1
          topologyKey: kubernetes.io/hostname
          whenUnsatisfiable: ScheduleAnyway
          labelSelector:
            matchLabels:
              app.kubernetes.io/name: fatline
      containers:
        - name: fatline
          image: {{.Image}}
          args:
            - --tunnel-listen=:{{.TunnelPort}}
            - --egress-listen=:{{.EgressPort}}
            - --cert={{.MountPath}}/server.crt
            - --key={{.MountPath}}/server.key
            - --ca={{.MountPath}}/ca.crt
            # The per-application egress policy (ADR 0013). The file may not
            # exist yet — a freshly connected instance has no applications —
            # and until it does, no application can be identified and none may
            # reach anything.
            - --policy={{.PolicyMountPath}}/{{.PolicyKey}}
{{- if .ShrikeImage}}
            # Streamed to the sidecar IN ADDITION to being logged here. The
            # data plane never waits on Shrike and never depends on it: the
            # wire drops-and-counts when the socket is not there, which is the
            # normal case while the sidecar starts.
            - --shrike-socket={{.ShrikeSocketPath}}
{{- end}}
{{- range .StreamRoutes}}
            - --stream-route={{.}}
{{- end}}
{{- range .KeeperRoutes}}
            - --keeper-route={{.}}
{{- end}}
          env:
            # The node this replica runs on, reported in the tunnel's status
            # so the operator can see which node relayed a session (the spread
            # above is soft). A fieldRef env value; spec.nodeName never changes
            # for a Pod.
            - name: {{.EnvNode}}
              valueFrom:
                fieldRef:
                  fieldPath: spec.nodeName
          ports:
            - name: tunnel
              containerPort: {{.TunnelPort}}
            - name: egress
              containerPort: {{.EgressPort}}
          resources:
            requests:
              cpu: {{.RequestCPUMilli}}m
              memory: {{.RequestMemMiB}}Mi
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop:
                - ALL
          volumeMounts:
            - name: mtls
              mountPath: {{.MountPath}}
            - name: policy
              mountPath: {{.PolicyMountPath}}
              readOnly: true
{{- if .ShrikeImage}}
            - name: shrike-wire
              mountPath: {{.ShrikeSocketDir}}
{{- end}}
{{- if .ShrikeImage}}
        # The security monitor, co-scheduled rather than a workload of its own
        # so the decision stream is a Unix socket that never touches the
        # network. It never blocks egress — FatLine enforces inline and
        # fail-closed — and it is fail-open: if this container is down, the
        # boundary is unaffected and FatLine's own log still records every
        # decision.
        - name: {{.ShrikeName}}
          image: {{.ShrikeImage}}
          args:
            - --socket={{.ShrikeSocketPath}}
            # The same mounted document FatLine enforces from. In a cluster
            # there is no manifest to read: it was read inside the instance at
            # 'farcast run', and the policy is what survives.
            - --policy={{.PolicyMountPath}}/{{.PolicyKey}}
            # Loopback only, and inside the Pod: no Service, and nothing the
            # cluster can dial. The operator reaches it through the tunnel,
            # because FatLine's relay shares this Pod's loopback.
            - --status-listen=127.0.0.1:{{.ShrikeStatusPort}}
          resources:
            requests:
              cpu: {{.ShrikeRequestCPUMilli}}m
              memory: {{.ShrikeRequestMemMiB}}Mi
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop:
                - ALL
          volumeMounts:
            # Writable: Shrike creates and owns the socket, FatLine dials it.
            - name: shrike-wire
              mountPath: {{.ShrikeSocketDir}}
            - name: policy
              mountPath: {{.PolicyMountPath}}
              readOnly: true
{{- end}}
      volumes:
{{- if .ShrikeImage}}
        # The socket lives here. emptyDir rather than a hostPath: it is
        # created with the Pod, shared only by these two containers, and gone
        # when they are.
        - name: shrike-wire
          emptyDir: {}
{{- end}}
        # optional, because farcast connect deploys FatLine before any
        # application exists to have a policy. A missing policy is a closed
        # instance, not a broken one.
        - name: policy
          configMap:
            name: {{.PolicyConfigMap}}
            optional: true
        - name: mtls
          secret:
            secretName: {{.SecretName}}
            # 0440: readable by the running user's group, never world-readable,
            # never writable. Paired with fsGroup above — 0400 would be
            # root-only and the non-root container could not read it.
            defaultMode: 288
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: fatline
    app.kubernetes.io/managed-by: farcast
spec:
  # The counterpart to datasphered's PDB, and useless without it — a drain that
  # respects storage's budget but takes the tunnel leaves an instance that is
  # unsealable rather than sealed. minAvailable: 1 makes a node drain wait for
  # a replacement instead of taking the last tunnel. Like datasphered's, it
  # constrains voluntary disruption only: it does not survive a full pool walk
  # or a zonal loss.
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: fatline
---
# The egress proxy, in-cluster only.
#
# A SEPARATE Service from the tunnel's below, and separate on purpose: that one
# is a public load balancer (ADR 0005), so putting the proxy port on it would
# publish an open forward proxy to the internet — anyone could route traffic
# through the instance. This one is ClusterIP and is what applications are
# pointed at by FARCAST_FATLINE_PROXY.
apiVersion: v1
kind: Service
metadata:
  name: {{.EgressService}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: fatline
    app.kubernetes.io/managed-by: farcast
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: fatline
  ports:
    - name: egress
      port: {{.EgressPort}}
      targetPort: egress
---
apiVersion: v1
kind: Service
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: fatline
    app.kubernetes.io/managed-by: farcast
spec:
  type: {{.Carrier}}
  selector:
    app.kubernetes.io/name: fatline
  ports:
    - name: tunnel
      port: {{.TunnelPort}}
      targetPort: tunnel
`))

// RenderPolicyConfigMap renders the ConfigMap FatLine mounts its
// per-application egress policy from.
//
// It lives here, beside the Deployment that mounts it, so the name and the key
// are written once. `farcast run` writes this ConfigMap and this package's
// Deployment reads it: two spellings of one name would mount an empty volume
// forever, and the mount is optional precisely so that failure would be silent.
//
// resourceVersion is the ConfigMap's as `farcast run` read it, "" when it read
// none. When it is not "", the document carries it, quoted
// (`resourceVersion: "<rv>"`), and the API server holds the apply to it: an
// apply over a policy another run wrote since the read is answered 409 and
// writes nothing (ADR 0023 M2.7, design A30-40 as §31's A31-2 amends it). A
// policy that was absent carries none, and one deleted after the read is
// recreated: server-side apply cannot say "create only". A resourceVersion
// that could not sit between the quotes as it is, one holding a quote, a
// backslash, or a byte outside printable ASCII, is refused.
func RenderPolicyConfigMap(namespace string, doc *policy.Document, resourceVersion string) ([]byte, error) {
	if namespace == "" {
		namespace = DefaultNamespace
	}
	if !quotable(resourceVersion) {
		return nil, fmt.Errorf("deploy: render the egress policy: its resourceVersion %q cannot be written between quotes as it is", resourceVersion)
	}
	body, err := doc.Marshal()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := policyTemplate.Execute(&buf, map[string]any{
		"Namespace":       namespace,
		"Name":            PolicyConfigMap,
		"ResourceVersion": resourceVersion,
		"Key":             PolicyKey,
		"Policy":          indentBlock(string(body), 4),
	}); err != nil {
		return nil, fmt.Errorf("deploy: render the egress policy: %w", err)
	}
	return buf.Bytes(), nil
}

// quotable reports whether s can be written between double quotes in YAML as
// it is: printable ASCII, with no quote and no backslash, so that every YAML
// reader takes the same string from it.
func quotable(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// indentBlock shifts a block scalar's body to its position in the document.
func indentBlock(s string, n int) string {
	pad := strings.Repeat(" ", n)
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = pad + l
		}
	}
	return strings.Join(lines, "\n")
}

var policyTemplate = template.Must(template.New("policy").Parse(`apiVersion: v1
kind: ConfigMap
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
{{- if .ResourceVersion}}
  resourceVersion: "{{.ResourceVersion}}"
{{- end}}
  labels:
    app.kubernetes.io/name: fatline
    app.kubernetes.io/managed-by: farcast
# The per-application egress policy (ADR 0013): which applications exist, what
# each may reach, and a HASH of the credential that identifies each one.
#
# It is a ConfigMap and not a Secret because it holds no secret material. The
# credentials themselves live only in each application's own Secret; this side
# carries SHA-256 of them, which is all FatLine needs to recognise a caller.
data:
  {{.Key}}: |
{{.Policy}}
`))
