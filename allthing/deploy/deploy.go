// Package deploy renders AllThing's gateway, the workload applications and the
// operator ask, as a multi-document YAML apply stream.
//
// It is plain YAML through text/template, as [datasphere/deploy] and
// [technocore/deploy] are, and Autopilot admits it as it admits them: resource
// requests on the container, no privilege ([ADR 0003]).
//
// Three things here differ from the keyholder's workload, and each follows
// from what the gateway is:
//
//   - It is given its ServiceAccount's token, because it reads one ConfigMap
//     from the API server: what the kernel says about the instance's money.
//   - Its egress is declared as well as its ingress. The gateway sees every
//     prompt and every answer in plain text, so what it can reach is a list.
//   - It brings the policy that lets it reach the keyholder. An instance
//     without AllThing therefore has no such opening.
//
// No model is rendered here, and nothing that could reach one: that is 6.2.
//
// [ADR 0003]: ../../docs/adr/0003-gke-autopilot.md
// [datasphere/deploy]: ../../datasphere/deploy
// [technocore/deploy]: ../../technocore/deploy
package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"text/template"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

const (
	// Name is the gateway's Deployment, Service, ServiceAccount and pod label.
	Name = "allthing"

	DefaultNamespace = "farcast-system"

	// DataPort is where applications ask, HealthPort is the kubelet's, and
	// ControlPort is the operator's, reached through FatLine's tunnel.
	DataPort    = 8443
	HealthPort  = 8444
	ControlPort = 9443

	// Replicas is one, and this is not a knob. The gateway decides when a GPU
	// starts, and two of them would each open a window for the same work.
	Replicas = 1

	// RequestCPUMilli and RequestMemMiB are what Autopilot bills for the
	// gateway. They are exported so that the estimate the operator is asked to
	// accept is computed from what the manifest asks for.
	RequestCPUMilli = 100
	RequestMemMiB   = 256

	// goMemLimitMiB is where Go's collector starts to work harder: a tenth
	// under the container's limit, so that a burst of long prompts costs time
	// and does not end the process, and with it every answer it holds.
	goMemLimitMiB = RequestMemMiB * 9 / 10

	secretName = "allthing-tls"

	// storagePolicyName is the policy that opens the keyholder's data port to
	// the gateway.
	storagePolicyName = "allthing-storage"

	// nodeLocalDNS is where GKE's NodeLocal DNSCache listens. A test holds it
	// to planck/translate's, which says how it was found.
	nodeLocalDNS = "169.254.20.10/32"
)

// Config parameterizes the rendered gateway.
//
// It carries transport material only: the instance CA's certificate, the leaf
// the gateway serves with, and the leaf it presents to the keyholder. They are
// two leaves because a leaf has one purpose. The CA's key never leaves the
// operator's machine.
type Config struct {
	Namespace string // default DefaultNamespace; the keyholder's too
	Instance  string // required
	Image     string // allthing container image, digest-pinned (required)

	CACertPEM     []byte
	ServerCertPEM []byte // <instance>.allthing.farcast
	ServerKeyPEM  []byte
	ClientCertPEM []byte // farcast://<instance>/system/allthing
	ClientKeyPEM  []byte
}

// Render produces the Kubernetes apply stream as multi-document YAML: the
// Namespace, the gateway's ServiceAccount, Role, RoleBinding and Secret, the
// two NetworkPolicies, the Service, and the Deployment last. A stream stopped
// part-way leaves what came before it, so the policies come before the Pods
// they restrict.
func Render(c Config) ([]byte, error) {
	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	b64 := base64.StdEncoding.EncodeToString
	var buf bytes.Buffer
	if err := workloadTemplate.Execute(&buf, templateData{
		Namespace:           c.Namespace,
		Name:                Name,
		Instance:            c.Instance,
		Image:               c.Image,
		SecretName:          secretName,
		StoragePolicy:       storagePolicyName,
		StatusConfigMap:     kernel.DefaultStatusName,
		CACert:              b64(c.CACertPEM),
		ServerCert:          b64(c.ServerCertPEM),
		ServerKey:           b64(c.ServerKeyPEM),
		ClientCert:          b64(c.ClientCertPEM),
		ClientKey:           b64(c.ClientKeyPEM),
		MTLSHash:            mtlsHash(c.CACertPEM, c.ServerCertPEM, c.ServerKeyPEM, c.ClientCertPEM, c.ClientKeyPEM),
		Replicas:            Replicas,
		DataPort:            DataPort,
		HealthPort:          HealthPort,
		ControlPort:         ControlPort,
		RequestCPUMilli:     RequestCPUMilli,
		RequestMemMiB:       RequestMemMiB,
		GoMemLimitMiB:       goMemLimitMiB,
		Keyholder:           dsdeploy.DefaultName,
		KeyholderDataPort:   dsdeploy.DefaultDataPort,
		KeyholderStatusPort: dsdeploy.DefaultStatusPort,
		NodeLocalDNS:        nodeLocalDNS,
	}); err != nil {
		return nil, fmt.Errorf("deploy: render AllThing's gateway: %w", err)
	}
	return buf.Bytes(), nil
}

var (
	// dnsLabel is an RFC 1123 label: what a Kubernetes namespace must be, and
	// what an instance's name is.
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	// pinnedImage is a reference that names its content. It proves that a
	// digest is there, not that it is the intended image's.
	pinnedImage = regexp.MustCompile(`^[A-Za-z0-9][^\s@]*@sha256:[0-9a-f]{64}$`)
)

// validate checks everything the stream carries, once the namespace has its
// default. No message quotes a certificate or a key.
func (c Config) validate() error {
	for _, v := range []struct{ field, value string }{{"namespace", c.Namespace}, {"instance name", c.Instance}} {
		if len(v.value) > 63 || !dnsLabel.MatchString(v.value) {
			return fmt.Errorf("deploy: AllThing's %s %q is not a DNS label", v.field, v.value)
		}
	}
	// A tag is a pointer the registry's owner can move. What reads every
	// prompt in the instance is named by its content.
	if !pinnedImage.MatchString(c.Image) {
		return fmt.Errorf("deploy: AllThing's image %q is not digest-pinned (want repo@sha256:<64 hex>)", c.Image)
	}
	for _, m := range []struct {
		what string
		pem  []byte
	}{
		{"the instance CA's certificate", c.CACertPEM},
		{"its server certificate", c.ServerCertPEM},
		{"its server key", c.ServerKeyPEM},
		{"its client certificate", c.ClientCertPEM},
		{"its client key", c.ClientKeyPEM},
	} {
		if len(bytes.TrimSpace(m.pem)) == 0 {
			return errors.New("deploy: AllThing's gateway needs " + m.what)
		}
	}
	return nil
}

// mtlsHash fingerprints the TLS material, so that new certificates restart the
// gateway. It reads them once, from its environment, and an apply that only
// changes a Secret restarts nothing (see datasphere/deploy's).
func mtlsHash(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

type templateData struct {
	Namespace       string
	Name            string
	Instance        string
	Image           string
	SecretName      string
	StoragePolicy   string
	StatusConfigMap string

	CACert     string
	ServerCert string
	ServerKey  string
	ClientCert string
	ClientKey  string
	MTLSHash   string

	Replicas        int
	DataPort        int
	HealthPort      int
	ControlPort     int
	RequestCPUMilli int
	RequestMemMiB   int
	GoMemLimitMiB   int

	Keyholder           string
	KeyholderDataPort   int
	KeyholderStatusPort int
	NodeLocalDNS        string
}

// workloadTemplate renders the gateway. The Namespace document is
// byte-identical to the other system workloads': any of the streams may be
// applied first, so the shared document has to converge.
var workloadTemplate = template.Must(template.New("allthing").Parse(`apiVersion: v1
kind: Namespace
metadata:
  name: {{.Namespace}}
  labels:
    app.kubernetes.io/managed-by: farcast
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
---
# What the gateway may ask the API server: one object, by name, and only to
# read it. It is the kernel's status, which says what the instance has spent
# and may still spend. It is not the ledger, which names every application and
# what each has cost.
#
# get and nothing else. list and watch cannot be held to a name and would
# return every ConfigMap here, and a gateway that could write this one could
# tell itself that there is money left.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
rules:
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: ["{{.StatusConfigMap}}"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{.Name}}
subjects:
  - kind: ServiceAccount
    name: {{.Name}}
    namespace: {{.Namespace}}
---
apiVersion: v1
kind: Secret
metadata:
  name: {{.SecretName}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
# Transport material only: the CA certificate that verifies the gateway's
# callers and the keyholder, the leaf the gateway serves with, and the leaf it
# presents to the keyholder. A Secret is etcd, on the cloud's machines. That is
# tolerable for keys which are replaced at every deploy, and it is why no
# storage key and no CA key is ever here.
type: Opaque
data:
  ca.crt: {{.CACert}}
  server.crt: {{.ServerCert}}
  server.key: {{.ServerKey}}
  client.crt: {{.ClientCert}}
  client.key: {{.ClientKey}}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
# Who may reach the gateway, and what it may reach. The data and control ports
# also check the caller's certificate. This is the second control, and it fails
# in different ways than the first.
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.Name}}
  policyTypes:
    - Ingress
    - Egress
  ingress:
    # The health port, from anywhere. The kubelet's probes come from the node,
    # which no selector can name, and a policy that left this port out would
    # have Kubernetes kill the gateway for failing them. The port answers
    # whether the process is alive and ready, and nothing about AllThing.
    - ports:
        - protocol: TCP
          port: {{.HealthPort}}
    # The data port: FarCast applications only. Both selectors sit in ONE
    # "from" element, which means AND. Two elements would mean OR and would
    # admit any Pod in any FarCast namespace.
    - from:
        - namespaceSelector:
            matchLabels:
              app.kubernetes.io/managed-by: farcast
          podSelector:
            matchLabels:
              farcast.sofmon.com/tier: app
      ports:
        - protocol: TCP
          port: {{.DataPort}}
    # The control port: FatLine only. The operator's commands arrive through
    # the tunnel's stream relay, so nothing else has a reason to dial it.
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.Namespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: fatline
      ports:
        - protocol: TCP
          port: {{.ControlPort}}
  # Everything the gateway may open a connection to. FatLine's proxy is not
  # here, so there is no route to a public model, whatever the gateway is told
  # to ask.
  egress:
    # DNS, by both paths a GKE cluster may use: kube-dns, and NodeLocal
    # DNSCache, which listens on a link-local address on the node and is what
    # Autopilot runs.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
        - ipBlock:
            cidr: {{.NodeLocalDNS}}
      ports:
        - protocol: UDP
          port: 53
        - protocol: TCP
          port: 53
    # The keyholder: its data port, where the work and the answers are kept,
    # and its status port, which says whether storage is sealed.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.Namespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{.Keyholder}}
      ports:
        - protocol: TCP
          port: {{.KeyholderDataPort}}
        - protocol: TCP
          port: {{.KeyholderStatusPort}}
    # The API server, for the one object the Role names. No selector can name
    # it, and its address is not known when this is rendered. FarCast's
    # clusters have a private control plane (ADR 0004), so the address is a
    # private one: this rule reaches ANY private address on 443, and nothing
    # on the Internet. That the API server answers under it is still to be
    # confirmed on a live cluster.
    - to:
        - ipBlock:
            cidr: 10.0.0.0/8
        - ipBlock:
            cidr: 172.16.0.0/12
        - ipBlock:
            cidr: 192.168.0.0/16
      ports:
        - protocol: TCP
          port: 443
---
# The keyholder's data port, opened to the gateway.
#
# The keyholder's own policy admits applications to that port and nothing else,
# and the gateway is not one. Policies on one Pod add up, so this one widens
# what may reach the keyholder and changes nothing in its own. It is part of
# AllThing's stream on purpose: an instance without AllThing has no such
# opening.
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.StoragePolicy}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.Keyholder}}
  policyTypes:
    - Ingress
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.Namespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{.Name}}
      ports:
        - protocol: TCP
          port: {{.KeyholderDataPort}}
---
apiVersion: v1
kind: Service
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
# The health port is not published: it is the kubelet's, which dials the Pod.
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: {{.Name}}
  ports:
    - name: data
      protocol: TCP
      port: {{.DataPort}}
      targetPort: data
    - name: control
      protocol: TCP
      port: {{.ControlPort}}
      targetPort: control
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    # A cost shutdown never stops the gateway. It is what tells an application
    # why there is no answer, and it costs little beside its models, which a
    # shutdown stops first.
    farcast.sofmon.com/tier: system
spec:
  replicas: {{.Replicas}}
  # Recreate, so that no moment has two gateways. Both would read the same
  # schedule, and each would start a GPU for it.
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: {{.Name}}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: {{.Name}}
        # Both of these are on the Deployment too, but a controller does not
        # copy its own labels to its Pods, and Pods are what the kernel meters.
        app.kubernetes.io/managed-by: farcast
        farcast.sofmon.com/tier: system
      annotations:
        # Fingerprint of the TLS material, so that new certificates restart
        # the gateway, which reads them once.
        farcast.sofmon.com/mtls-hash: {{.MTLSHash}}
    spec:
      serviceAccountName: {{.Name}}
      # TRUE here, unlike the keyholder's: the gateway reads the kernel's
      # status from the API server. The cost is a credential in the Pod that
      # sees every prompt. Whoever takes the Pod over has it too, and it is
      # worth what the Role above grants: one read of one ConfigMap.
      automountServiceAccountToken: true
      # Kubernetes would otherwise put the address of every Service in this
      # namespace in the environment, this one's as ALLTHING_PORT and the
      # like, beside the ALLTHING_ values below.
      enableServiceLinks: false
      # The gateway takes up to ten seconds to finish what it is answering.
      terminationGracePeriodSeconds: 30
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: {{.Name}}
          image: {{.Image}}
          args:
            - serve
            - --instance={{.Instance}}
            - --listen=:{{.DataPort}}
            - --health-listen=:{{.HealthPort}}
            - --control-listen=:{{.ControlPort}}
            - --storage=https://{{.Keyholder}}.{{.Namespace}}.svc.cluster.local:{{.KeyholderDataPort}}
            # Plain http, as the keyholder serves it: this is the port that
            # must answer while storage is sealed.
            - --storage-status=http://{{.Keyholder}}-status.{{.Namespace}}.svc.cluster.local:{{.KeyholderStatusPort}}
          env:
            # A panic must not print the stacks of a process that holds
            # prompts and answers.
            - name: GOTRACEBACK
              value: none
            - name: GOMEMLIMIT
              value: {{.GoMemLimitMiB}}MiB
            # What the gateway serves with. TLS material arrives as
            # environment and not as a volume, as the keyholder's does.
            - name: ALLTHING_TLS_CA
              valueFrom:
                secretKeyRef:
                  name: {{.SecretName}}
                  key: ca.crt
            - name: ALLTHING_TLS_CERT
              valueFrom:
                secretKeyRef:
                  name: {{.SecretName}}
                  key: server.crt
            - name: ALLTHING_TLS_KEY
              valueFrom:
                secretKeyRef:
                  name: {{.SecretName}}
                  key: server.key
            # What it presents to the keyholder, which reaches AllThing's own
            # storage and nobody else's.
            - name: ALLTHING_CLIENT_CERT
              valueFrom:
                secretKeyRef:
                  name: {{.SecretName}}
                  key: client.crt
            - name: ALLTHING_CLIENT_KEY
              valueFrom:
                secretKeyRef:
                  name: {{.SecretName}}
                  key: client.key
          ports:
            - name: data
              containerPort: {{.DataPort}}
            - name: health
              containerPort: {{.HealthPort}}
            - name: control
              containerPort: {{.ControlPort}}
          # Ready means that the gateway can classify a request, whatever its
          # models and storage are doing. The Service gives a Pod that is not
          # ready no traffic, and an honest refusal is worth more to a caller
          # than a connection that fails.
          readinessProbe:
            httpGet:
              path: /readyz
              port: health
            periodSeconds: 5
            timeoutSeconds: 2
            failureThreshold: 3
          livenessProbe:
            httpGet:
              path: /livez
              port: health
            initialDelaySeconds: 10
            periodSeconds: 10
            timeoutSeconds: 2
            failureThreshold: 3
          # GOMEMLIMIT above has a limit to stay under. There is none on the
          # processor: the request is what is billed, and planning months of
          # windows may take more for a moment where the node has it.
          resources:
            requests:
              cpu: {{.RequestCPUMilli}}m
              memory: {{.RequestMemMiB}}Mi
            limits:
              memory: {{.RequestMemMiB}}Mi
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop:
                - ALL
      # No volumes: the gateway keeps its state in the instance's encrypted
      # storage, and a disk would hold it in plain text. No
      # PodDisruptionBudget either: with one replica it would make every node
      # drain wait forever.
`))
