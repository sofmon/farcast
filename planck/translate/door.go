package translate

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"text/template"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
)

// The app's door is a small FarCast container inside a published application's
// own Pod. It ends the visitor's TLS session there and passes the request on to
// the application (ADR 0026 decision 5). This file is its part of the template,
// and the objects a published application has beside its own.
//
// Its program is concourse/cmd/concourse-door, and a release farcast carries its
// image. No command publishes an application yet.
const (
	// DoorContainer is the door's container name. No application can have it,
	// because it begins with the reserved prefix.
	DoorContainer = "farcast-door"

	// DoorPort is where the door takes visitors, and DoorPortName its name in
	// the Pod and in both Services. The visitors' entrance is admitted to this
	// port alone, never to the application's own.
	DoorPort     = 10443
	DoorPortName = "farcast-door"

	// DoorRequestCPUMilli and DoorRequestMemMiB are what the door adds to the
	// price of an application. DoorLimitMemMiB is its limit: a flood of the
	// door must not take the application in the same Pod down.
	DoorRequestCPUMilli = 25
	DoorRequestMemMiB   = 64
	DoorLimitMemMiB     = 128

	// DoorPrefix begins the names of an application's second Service, of the
	// policy that admits the visitors' entrance and of the door's rules.
	DoorPrefix = "farcast-door-"

	// EntranceWorkload is the Pod label of the visitors' entrance, which the
	// policy admits by.
	EntranceWorkload = "concourse-entrance"

	// MaxPublishedName is the longest name an application may have to be
	// published: the 63 characters of a Service's name less DoorPrefix.
	MaxPublishedName = 63 - len(DoorPrefix)

	// DoorLabel is on every Pod with an app's door. The visitors' entrance may
	// open connections to Pods with this label alone. It says nothing about
	// which application it is, so one rule fits all of them, and two machines
	// that publish cannot overwrite each other's.
	DoorLabel = "farcast.sofmon.com/door"

	// ReplacedAnnotation holds the number that every `farcast redeploy` raises
	// (Door.Replaced).
	ReplacedAnnotation = "farcast.sofmon.com/replaced"

	certificatePrefix = "farcast-certificate-"
	doorKeyPrefix     = "farcast-door-key-"

	// The door stops first and the application several seconds later, so the
	// door can finish its answers while the old application still works. The
	// grace period leaves both time to end after that. All three are first
	// guesses (ADR 0026 decision 11).
	doorStopSeconds  = 5
	appStopSeconds   = 20
	stopGraceSeconds = 45
)

// Door is the app's door of a published application.
type Door struct {
	// Image is the concourse-door image, by digest. The route record holds
	// it, so every machine renders the same door (ADR 0026 decision 2).
	Image string

	// Replaced is the route record's number of `farcast redeploy` runs. It is
	// an annotation of the Pod, so a redeploy replaces the Pod even when nothing
	// else in it changed, and `run` leaves it as it is. 0 is no annotation.
	Replaced int64
}

// PublishedNames are the names of the objects a published application has of
// its own, all in its namespace. None can meet an application's name, because
// they begin with the reserved prefix.
type PublishedNames struct {
	// CertificateSecret holds the site's certificate and its key.
	CertificateSecret string
	// DoorKeySecret holds the door's own key, for the counting line and the
	// hall (ADR 0026 decisions 14 and 15).
	DoorKeySecret string
	// DoorConfigMap holds the door's rules.
	DoorConfigMap string
	// DoorService is the second Service, which also lists Pods that are not
	// ready.
	DoorService string
	// EntrancePolicy admits the visitors' entrance to the door.
	EntrancePolicy string
}

// NamesOfPublished returns the names of a published application's own objects.
// It refuses an application that cannot be published because its name is too
// long for one of them.
func NamesOfPublished(app string) (PublishedNames, error) {
	if err := validateAppName(app); err != nil {
		return PublishedNames{}, err
	}
	if len(app) > MaxPublishedName {
		return PublishedNames{}, fmt.Errorf("translate: app %q cannot be published: its name has %d characters, and a "+
			"published application's may have at most %d; give it a shorter name in the manifest "+
			"and deploy it again", app, len(app), MaxPublishedName)
	}
	return PublishedNames{
		CertificateSecret: certificatePrefix + app,
		DoorKeySecret:     doorKeyPrefix + app,
		DoorConfigMap:     DoorPrefix + app,
		DoorService:       DoorPrefix + app,
		EntrancePolicy:    DoorPrefix + app,
	}, nil
}

// data lays the door of one application out for the template.
func (d Door) data(app string) (*doorData, error) {
	names, err := NamesOfPublished(app)
	if err != nil {
		return nil, err
	}
	if err := validateImage(d.Image); err != nil {
		return nil, fmt.Errorf("translate: the image %q of the app's door for app %q %w", d.Image, app, err)
	}
	if d.Replaced < 0 {
		return nil, fmt.Errorf("translate: the app's door of app %q was replaced %d times", app, d.Replaced)
	}
	return &doorData{
		Label: DoorLabel, ReplacedAnnotation: ReplacedAnnotation, Replaced: d.Replaced,
		Container: DoorContainer, Image: d.Image, Names: names,
		Port: DoorPort, PortName: DoorPortName, ApplicationPort: DefaultPort,
		RequestCPUMilli: DoorRequestCPUMilli,
		RequestMemMiB:   DoorRequestMemMiB,
		LimitMemMiB:     DoorLimitMemMiB,
		DoorStop:        doorStopSeconds,
		AppStop:         appStopSeconds,
		StopGrace:       stopGraceSeconds,
	}, nil
}

type doorData struct {
	Label              string
	ReplacedAnnotation string
	Replaced           int64

	Container       string
	Image           string
	Names           PublishedNames
	Port            int
	PortName        string
	ApplicationPort int
	RequestCPUMilli int
	RequestMemMiB   int
	LimitMemMiB     int
	DoorStop        int
	AppStop         int
	StopGrace       int
}

// doorText is what a published application's Deployment and Service have
// beside an unpublished one's. "door beside" begins inside the application's
// container, with its wait before it stops, and goes on with the door.
//
// The door is an ordinary container, never an init container that restarts
// (Kubernetes' native sidecar): the kernel would miss its cost there and could
// resize the application again. It comes second, so the application stays the
// Pod's first container.
//
// The Pod gets no fsGroup, which would change the application's container too.
// The mounted Secrets are therefore readable by every user, and mounted in the
// door alone.
//
// All three volumes are required, never optional. publish creates the two
// Secrets and the ConfigMap before it changes the Pod (ADR 0026 decision 1). If
// one is missing all the same, the new Pod does not start, the application in
// it included, and the old Pod goes on serving, so the fault is seen and the
// site stays. With "optional: true" the new Pod would take over with a door
// that has no key or no rules. The price: a Pod that Kubernetes has to start
// again while one is missing waits for it, and the application with it.
//
// No hostname is in it: the provider's audit log can keep a Pod's spec for 400
// days (ADR 0026 decision 2).
const doorText = `{{define "door mark"}}
        {{.Label}}: "true"
{{- if .Replaced}}
      annotations:
        {{.ReplacedAnnotation}}: "{{.Replaced}}"
{{- end}}{{end}}{{define "door grace"}}
      # Longer than either container waits before it stops.
      terminationGracePeriodSeconds: {{.StopGrace}}
{{- end}}{{define "door beside"}}
          # The application outlasts the app's door by some seconds, so answers
          # under way still get their end (ADR 0026 decision 11).
          lifecycle:
            preStop:
              sleep:
                seconds: {{.AppStop}}
        # The app's door: FarCast's own container, which ends the visitor's TLS
        # session and passes the request on inside this Pod. It is given no
        # egress credential, no storage identity and no Kubernetes token, and
        # the application cannot read what it mounts (ADR 0026 decision 5).
        - name: {{.Container}}
          image: {{.Image}}
          args:
            - serve
            - --listen=:{{.Port}}
            - --application-port={{.ApplicationPort}}
            - --certificate=/var/run/farcast/certificate
            - --key=/var/run/farcast/door-key
            - --rules=/etc/farcast/door
          env:
            # Where it finds the application: at this Pod's own address, never
            # at 127.0.0.1, because much software trusts a caller from there.
            - name: FARCAST_POD_IP
              valueFrom:
                fieldRef:
                  fieldPath: status.podIP
          ports:
            - name: {{.PortName}}
              containerPort: {{.Port}}
          # The Pod is ready when the door's port is open and the application
          # accepts a connection. A door without a certificate is ready, or the
          # Pod would wait while the operator edits DNS. It prints nothing: the
          # provider keeps the text of a failed check.
          readinessProbe:
            exec:
              command:
                - /concourse-door
                - ready
            periodSeconds: 5
            timeoutSeconds: 3
            failureThreshold: 3
          resources:
            requests:
              cpu: {{.RequestCPUMilli}}m
              memory: {{.RequestMemMiB}}Mi
            limits:
              memory: {{.LimitMemMiB}}Mi
          securityContext:
            runAsNonRoot: true
            runAsUser: 65532
            runAsGroup: 65532
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities:
              drop:
                - ALL
          lifecycle:
            preStop:
              sleep:
                seconds: {{.DoorStop}}
          volumeMounts:
            - name: farcast-certificate
              mountPath: /var/run/farcast/certificate
              readOnly: true
            - name: farcast-door-key
              mountPath: /var/run/farcast/door-key
              readOnly: true
            - name: farcast-door-rules
              mountPath: /etc/farcast/door
              readOnly: true
      volumes:
        # 0444, for both Secrets: the door runs as a user of its own, and an
        # fsGroup would change the application's container too.
        - name: farcast-certificate
          secret:
            secretName: {{.Names.CertificateSecret}}
            defaultMode: 292
        - name: farcast-door-key
          secret:
            secretName: {{.Names.DoorKeySecret}}
            defaultMode: 292
        - name: farcast-door-rules
          configMap:
            name: {{.Names.DoorConfigMap}}
{{- end}}{{define "door port"}}
    # The app's door, for the visitors' entrance.
    - name: {{.PortName}}
      port: {{.Port}}
      targetPort: {{.PortName}}
{{- end}}`

// RenderDoorService renders a published application's second Service. The
// visitors' entrance uses the application's own Service first. This one also
// lists Pods that are not ready, so that the door of a crashed application can
// still say that the site is away, and it has no address of its own, so that
// DNS names each Pod (ADR 0026 decisions 11 and 15).
func RenderDoorService(namespace, app, deployment string) ([]byte, error) {
	names, err := ownNames(namespace, app, deployment)
	if err != nil {
		return nil, err
	}
	return renderDoorObject(doorServiceTemplate, doorObject{
		Object: names.DoorService, Namespace: namespace, App: app, Deployment: deployment,
	})
}

// EntrancePolicy is what RenderEntrancePolicy renders.
type EntrancePolicy struct {
	Namespace  string
	App        string
	Deployment string
	// Origin is the origin of the published application, as the route record
	// holds it. Pods of the same name from another repository are not
	// selected, so the visitors' entrance does not reach them.
	Origin string
	// Closed admits nobody. Unpublishing applies the policy so, because
	// farcast deletes no policy (ADR 0026 decision 9).
	Closed bool
}

// RenderEntrancePolicy renders the NetworkPolicy that admits the visitors'
// entrance to a published application: to Pods with that name and that origin,
// on the door's port and no other (ADR 0026 decision 3). It stands beside the
// application's own policy and widens nothing else.
func RenderEntrancePolicy(p EntrancePolicy) ([]byte, error) {
	names, err := ownNames(p.Namespace, p.App, p.Deployment)
	if err != nil {
		return nil, err
	}
	if err := validateOrigin(p.Origin); err != nil {
		return nil, err
	}
	return renderDoorObject(entrancePolicyTemplate, doorObject{
		Object: names.EntrancePolicy, Namespace: p.Namespace, App: p.App, Deployment: p.Deployment,
		Origin: p.Origin, Closed: p.Closed,
	})
}

// RenderCertificateSecret renders the Secret the certificate renewer fills. It
// carries no data and no stringData: farcast would own what it applied there,
// and a later apply would erase the renewer's certificate. Its type is Opaque,
// because kubernetes.io/tls asks for both keys from the start (ADR 0026
// decision 8).
func RenderCertificateSecret(namespace, app, deployment string) ([]byte, error) {
	names, err := ownNames(namespace, app, deployment)
	if err != nil {
		return nil, err
	}
	return renderDoorObject(certificateSecretTemplate, doorObject{
		Object: names.CertificateSecret, Namespace: namespace, App: app, Deployment: deployment,
	})
}

// RenderDoorKeySecret renders the Secret with the door's own key, as
// doorrules.NewKey made it. farcast makes the pair at an application's first
// `publish add`, and its public half is in the route record. The Secret holds
// data and no stringData, as every Secret farcast applies (ADR 0023 decision 2).
func RenderDoorKeySecret(namespace, app, deployment string, key []byte) ([]byte, error) {
	names, err := ownNames(namespace, app, deployment)
	if err != nil {
		return nil, err
	}
	if _, err := doorrules.ParseKey(key); err != nil {
		return nil, fmt.Errorf("translate: the key of the app's door for app %q: %w", app, err)
	}
	return renderDoorObject(doorKeySecretTemplate, doorObject{
		Object: names.DoorKeySecret, Namespace: namespace, App: app, Deployment: deployment,
		Key: doorrules.KeyFile, Value: secretValue(key),
	})
}

// RenderDoorRules renders the ConfigMap with the rules of an application's
// door.
//
// resourceVersion is the ConfigMap's as it was read, or "" when there was none.
// With it the API server refuses the write if somebody else has changed the
// rules since: two hostnames of one application can be published from two
// machines, and the second write would close the first one's again.
func RenderDoorRules(namespace, app, deployment string, rules *doorrules.Rules, resourceVersion string) ([]byte, error) {
	names, err := ownNames(namespace, app, deployment)
	if err != nil {
		return nil, err
	}
	if strings.Trim(resourceVersion, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return nil, errors.New("translate: the version at which the door's rules were read is not one that Kubernetes writes")
	}
	raw, err := rules.Marshal()
	if err != nil {
		return nil, fmt.Errorf("translate: the rules of the app's door for app %q: %w", app, err)
	}
	return renderDoorObject(doorRulesTemplate, doorObject{
		Object: names.DoorConfigMap, Namespace: namespace, App: app, Deployment: deployment,
		ResourceVersion: resourceVersion, Key: doorrules.RulesFile,
		// JSON as Marshal writes it has no empty line and no line break inside a
		// value.
		Value: "    " + strings.ReplaceAll(strings.TrimSuffix(string(raw), "\n"), "\n", "\n    "),
	})
}

func ownNames(namespace, app, deployment string) (PublishedNames, error) {
	if err := validateOwner(namespace, app, deployment); err != nil {
		return PublishedNames{}, err
	}
	return NamesOfPublished(app)
}

// doorObject is one of a published application's own objects.
type doorObject struct {
	Object     string
	Namespace  string
	App        string
	Deployment string
	Origin     string
	Closed     bool

	ResourceVersion string
	Key, Value      string

	OriginLabel      string
	Port             int
	PortName         string
	SystemNamespace  string
	EntranceWorkload string
}

func renderDoorObject(t *template.Template, o doorObject) ([]byte, error) {
	o.OriginLabel, o.Port, o.PortName = routes.OriginLabel, DoorPort, DoorPortName
	o.SystemNamespace, o.EntranceWorkload = SystemNamespace, EntranceWorkload
	var buf bytes.Buffer
	if err := t.Execute(&buf, o); err != nil {
		return nil, fmt.Errorf("translate: render %s for app %q: %w", o.Object, o.App, err)
	}
	return buf.Bytes(), nil
}

var doorServiceTemplate = template.Must(template.New("door service").Parse(`apiVersion: v1
kind: Service
metadata:
  name: {{.Object}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
spec:
  type: ClusterIP
  # No address of its own: DNS names each Pod, and the visitors' entrance keeps
  # a line to each.
  clusterIP: None
  # Pods that are not ready are listed too. That is when this Service is used:
  # the application has crashed, and the app's door beside it still answers.
  publishNotReadyAddresses: true
  selector:
    app.kubernetes.io/name: {{.App}}
  ports:
    - name: {{.PortName}}
      port: {{.Port}}
      targetPort: {{.PortName}}
`))

var entrancePolicyTemplate = template.Must(template.New("entrance policy").Parse(`apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.Object}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
spec:
  # The name and the origin: an application of the same name from another
  # repository gets no visitors, whichever machine deployed it.
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.App}}
      {{.OriginLabel}}: "{{.Origin}}"
  policyTypes:
    - Ingress
{{- if .Closed}}
  # No "ingress" at all admits nobody. An empty list would say the same, and
  # moved the object's generation at every apply.
{{- else}}
  ingress:
    # The visitors' entrance alone, and the port of the app's door alone: it
    # can send nothing in plain HTTP to the application.
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.SystemNamespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{.EntranceWorkload}}
      ports:
        - protocol: TCP
          port: {{.Port}}
{{- end}}
`))

var certificateSecretTemplate = template.Must(template.New("certificate secret").Parse(`apiVersion: v1
kind: Secret
metadata:
  name: {{.Object}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
# The certificate renewer writes the content. farcast never does, so an apply of
# this document leaves a certificate that is there alone.
type: Opaque
`))

var doorKeySecretTemplate = template.Must(template.New("door key").Parse(`apiVersion: v1
kind: Secret
metadata:
  name: {{.Object}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
# The app's door shows this key to the visitors' entrance when that tells it how
# often one internet address has sent a form. It opens nothing else, and no
# visitor ever sees it (ADR 0026 decision 15).
type: Opaque
data:
  {{.Key}}: {{.Value}}
`))

var doorRulesTemplate = template.Must(template.New("door rules").Parse(`apiVersion: v1
kind: ConfigMap
metadata:
  name: {{.Object}}
  namespace: {{.Namespace}}
{{- if .ResourceVersion}}
  resourceVersion: "{{.ResourceVersion}}"
{{- end}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
# What the app's door may do: for which hostnames it opens a visitor's
# connection, and which rules each has. It reads a change by itself within about
# a minute, and nothing restarts. Without a hostname in it the door is closed.
data:
  {{.Key}}: |
{{.Value}}
`))
