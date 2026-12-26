package translate

import "text/template"

// workloadText is one application's Deployment and Service. Render, for run,
// and RenderWorkload, for publish and redeploy, both render this text, so an
// application is the same object whichever command applied it, but for its
// number of copies (ADR 0026 decision 1).
const workloadText = `{{define "workload" -}}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
    # TechnoCore stops applications and only applications (ADR 0009 decision
    # 6). Without this label the kernel treats the workload as unclassified
    # and protects it, which sounds safer and means a cost shutdown cannot
    # contain the thing it was deployed to contain.
    farcast.sofmon.com/tier: app
spec:
{{- /* A caller that must not start a stopped application leaves the number
       out. 0 would stop one that runs, and 1 start one that is stopped. What
       leaving it out does is at Workload.Replicas. */}}
{{- if .Replicas}}
  replicas: {{.Replicas}}
{{- end}}
  selector:
    matchLabels:
      app.kubernetes.io/name: {{.Name}}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: {{.Name}}
        # Both labels go on the POD, not only the workload. A controller does
        # not copy its own labels onto the pods it creates, and TechnoCore
        # meters pods: without managed-by here the application is invisible to
        # the cost meter, which reports $0 and looks healthy while doing it.
        # Found on a live cluster during the 4.1 walk.
        app.kubernetes.io/managed-by: farcast
        app.kubernetes.io/part-of: {{.Deployment}}
        farcast.sofmon.com/tier: app
{{- /* Which repository these Pods came from (ADR 0026 decision 3). On the Pod
       alone: the policy that admits visitors selects Pods by it, and the
       Deployment's own selector can never change once it exists. */}}
        {{.OriginLabel}}: "{{.Origin}}"
{{- if .Door}}{{template "door mark" .Door}}{{end}}
    spec:
      # An application is handed no Kubernetes identity. It talks to FarCast's
      # services over the network with the credentials in its ConfigMap; it has
      # no business reaching the API server, and a projected token is the
      # difference between an app compromise and a cluster compromise.
      automountServiceAccountToken: false
      securityContext:
        seccompProfile:
          type: RuntimeDefault
{{- if .Door}}{{template "door grace" .Door}}{{end}}
      containers:
        - name: {{.Name}}
          image: {{.Image}}
          envFrom:
            - configMapRef:
                name: {{.Name}}
            # The proxy address, with this application's egress credential in
            # it. There is no direct-dial fallback: the NetworkPolicy above
            # denies everything else, so an app that ignores the variable fails
            # closed rather than quietly bypassing the boundary (ADR 0005), and
            # one that reaches FatLine without the credential is refused
            # because FatLine cannot tell whose declarations to enforce.
            - secretRef:
                name: {{.Name}}-egress
          ports:
            - name: http
              containerPort: {{.Port}}
          resources:
            requests:
              cpu: {{.RequestCPUMilli}}m
              memory: {{.RequestMemMiB}}Mi
          securityContext:
            allowPrivilegeEscalation: false
            capabilities:
              drop:
                - ALL
{{- if .Door}}{{template "door beside" .Door}}{{end}}
---
apiVersion: v1
kind: Service
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
spec:
{{- if .Door}}
  # ClusterIP, never LoadBalancer. A published application gets no public
  # address of its own either: its visitors come in through Concourse, at the
  # one address the instance has for the public (ADR 0026 decision 4). A
  # LoadBalancer here would be a way around it, and a standing bill nobody
  # approved.
{{- else}}
  # ClusterIP, never LoadBalancer. An application does not get its own public
  # address: the instance has exactly one point of presence and it is FatLine's
  # (ADR 0005). A translator that emitted a LoadBalancer would hand every app a
  # way around the boundary — and a standing bill nobody approved.
{{- end}}
  type: ClusterIP
  selector:
    app.kubernetes.io/name: {{.Name}}
  ports:
    - name: http
      port: {{.Port}}
      targetPort: http
{{- if .Door}}{{template "door port" .Door}}{{end}}
{{- end}}`

// workloadTemplate renders a translated deployment. Its "workload" part, in
// workloadText, is an application's Deployment and Service, which
// RenderWorkload executes alone.
//
// Three things here differ from how FarCast deploys its OWN components, and
// each is a deliberate judgement rather than an oversight:
//
//   - **No runAsNonRoot.** Autopilot permits root, and requiring non-root
//     would reject a large share of perfectly ordinary application images for
//     a property FarCast cannot supply on the operator's behalf. FarCast's own
//     images run non-root because FarCast builds them.
//   - **No readOnlyRootFilesystem.** Applications write to /tmp; system
//     components do not.
//   - **allowPrivilegeEscalation: false, all capabilities dropped, and the
//     RuntimeDefault seccomp profile are NOT relaxed**, because none of them
//     stops an ordinary application from running. None needs a low port
//     either: every application is expected on port 8080 (DefaultPort), at
//     every address of its Pod, and its Service leads to that port and to no
//     other of the application's.
//
// Each application's NetworkPolicy comes before its Deployment, because a
// stream stopped part-way (farcast interrupted, or since ADR 0023 M2.7 the
// in-process apply at its first failing document, design D3) leaves what came
// before it, so a policy after its workload could leave the pods running
// without it.
var workloadTemplate = template.Must(template.New("workloads").Parse(workloadText + doorText + `apiVersion: v1
kind: Namespace
metadata:
  name: {{.Namespace}}
  labels:
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
{{- if .Instance}}
    farcast.sofmon.com/instance: {{.Instance}}
{{- end}}
{{- range .Apps}}
---
apiVersion: v1
kind: Secret
metadata:
  name: {{.Name}}-egress
  namespace: {{$.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{$.Deployment}}
# This application's egress credential, inside the proxy address it is given.
#
# It rides as userinfo because that is the universal HTTP proxy convention —
# every standard client turns it into Proxy-Authorization on its own — which is
# what lets ADR 0013 change how an application is identified without changing
# the application (decision 2).
#
# What it authorises is exactly this app's declared hosts, nothing wider, and it
# is reminted on every deploy.
#
# Rendered as data:, each value the base64 of the exact bytes the application
# reads, because in Kubernetes' words "The stringData field for a Secret does
# not work well with server-side apply" (ADR 0023 decision 2). Each value is
# quoted, so no YAML reader can take one for anything but a string.
data:
  FARCAST_FATLINE_PROXY: "{{.ProxyURLB64}}"
{{- if $.HasStorage}}
  # This application's identity on the keyholder's data path (ADR 0018
  # decision 1): the leaf that names it farcast://<instance>/app/<ns>/<name>,
  # and the key that proves it. The keyholder derives what this application
  # may reach from the name — its scope, and its own secrets and nobody
  # else's — and admits nothing it cannot identify.
  #
  # Same class as the credential above (ADR 0013 decision 8): scoped,
  # rotated on every deploy, and worth exactly one application's storage to
  # whoever reads it — which a cloud that can read the keyholder's memory
  # already has. It binds neighbours, tenants and thieves, not the provider.
  FARCAST_STORAGE_CLIENT_CERT: "{{.ClientCertB64}}"
  FARCAST_STORAGE_CLIENT_KEY: "{{.ClientKeyB64}}"
{{- end}}
{{- if .HasAI}}
  # This application's identity at AllThing: a leaf of the same kind, and the
  # key that proves it. AllThing takes the application's name from it, so whose
  # work this is, and whether it may leave the instance, is never something
  # the application says about itself (ADR 0025 decision 10).
  FARCAST_AI_CLIENT_CERT: "{{.AICertB64}}"
  FARCAST_AI_CLIENT_KEY: "{{.AIKeyB64}}"
{{- end}}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{.Name}}
  namespace: {{$.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{$.Deployment}}
data:
  # Ambient identity. The SDK stamps these on every log record it emits, and
  # without them an application reports the executable's base name and the
  # string "local" — on a real instance, in the operator's own log stream.
  #
  # Worse than cosmetic: two applications built from one image are then
  # INDISTINGUISHABLE in the operator log stream, and farcast.AppName() — the accessor
  # ADR 0017 points applications at, because Config refuses this namespace —
  # answers with something the manifest never said. Found on the 5.3 walk,
  # where alpha and beta both logged themselves as "demo".
  FARCAST_APP_NAME: {{.Name}}
{{- if $.Instance}}
  FARCAST_INSTANCE_ID: {{$.Instance}}
{{- end}}
  # FARCAST_FATLINE_PROXY is NOT here. It carries this application's egress
  # credential (ADR 0013), so it lives in the Secret below — a ConfigMap is
  # readable by anything that can read ConfigMaps, and this value is what tells
  # FatLine which application is asking.
{{- if $.HasStorage}}
  FARCAST_STORAGE_ENDPOINT: https://{{$.StorageService}}.{{$.SystemNamespace}}.svc.cluster.local:{{$.StoragePort}}
  # Plain http, and that is not an oversight: the status listener is the one
  # the kubelet probes and the one that must answer while sealed, so it has no
  # TLS at all (datasphere/cmd/datasphere serve). Rendered https, the SDK's
  # probe failed its handshake and reported a seal as an outage.
  FARCAST_STORAGE_STATUS_ENDPOINT: http://{{$.StorageStatusService}}.{{$.SystemNamespace}}.svc.cluster.local:{{$.StorageStatusPort}}
  # The scope this application owns, and nobody else does. It is a
  # cross-check the keyholder refuses on mismatch rather than a claim: what
  # this application may reach follows from the leaf below (ADR 0018).
  FARCAST_STORAGE_SCOPE: {{.Scope}}
  # The address an app dials and the identity the keyholder must present are
  # different things and are carried separately, on purpose — the certificate
  # names an instance-scoped identity that never appears in public DNS.
  FARCAST_STORAGE_SERVER_NAME: {{$.StorageServerName}}
  # The instance CA certificate. A certificate, not a key: it is published in
  # every TLS handshake, and guarding it more than this would imply otherwise.
  FARCAST_STORAGE_CA: |
{{$.StorageCA}}
{{- end}}
{{- if .HasAI}}
  # AllThing, for the applications that are given AI. One address: the
  # application asks about AllThing's condition in the same place, where
  # AllThing knows who is asking.
  FARCAST_AI_ENDPOINT: https://{{$.AIService}}.{{$.SystemNamespace}}.svc.cluster.local:{{$.AIPort}}
  # The name AllThing's certificate must carry, which is not the address.
  FARCAST_AI_SERVER_NAME: {{$.AIServerName}}
  FARCAST_AI_CA: |
{{$.AICA}}
{{- end}}
  # Where this application's secrets live, fully qualified. The SDK never
  # derives it: a prefix guessed one segment away addresses somebody else's
  # subtree, or one the keyholder does not protect.
  #
  # It is inside this application's own scope, so it IS a boundary: another
  # application's leaf does not reach this scope at all, and the keyholder
  # refuses it before the key is decoded (ADR 0018 decisions 1 and 5). What
  # the reserved segment still buys on top of that is the rule about the
  # OPERATION — no application creates or destroys a secret, whoever it is.
  FARCAST_SECRETS_PREFIX: {{.SecretsPrefix}}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.Name}}
  namespace: {{$.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Name}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{$.Deployment}}
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.Name}}
  policyTypes:
    - Ingress
    - Egress
  ingress:
    # Reachable from its own deployment and nowhere else. Apps in one manifest
    # are one system and may talk; apps in another deployment are a different
    # tenant of the same instance.
    - from:
        - podSelector: {}
  egress:
    # DNS, by both paths a GKE cluster may use. The namespaceSelector covers
    # a cluster whose pods talk to kube-dns directly; the ipBlock covers
    # NodeLocal DNSCache, which listens on a LINK-LOCAL address on the node
    # and is what GKE Autopilot actually runs.
    #
    # Without the second one an application resolves nothing — not even
    # FatLine's proxy — and the failure looks like a broken application
    # rather than a policy. Found on the 4.2 walk.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
        - ipBlock:
            cidr: {{$.NodeLocalDNS}}
      ports:
        - protocol: UDP
          port: 53
        - protocol: TCP
          port: 53
    # FatLine's forward proxy — the only route to anything outside the
    # cluster. This is what makes the deny-by-default boundary real rather
    # than advisory: an app that ignores FARCAST_FATLINE_PROXY does not reach
    # the internet by another path, it simply fails.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{$.SystemNamespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{$.FatLineWorkload}}
      ports:
        - protocol: TCP
          port: {{$.FatLineEgressPort}}
{{- if $.HasStorage}}
    # The keyholder's data and status ports.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{$.SystemNamespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{$.StorageService}}
      ports:
        - protocol: TCP
          port: {{$.StoragePort}}
        - protocol: TCP
          port: {{$.StorageStatusPort}}
{{- end}}
{{- if .HasAI}}
    # AllThing's data port, and not its other two: one is the kubelet's and
    # one the operator's. The model itself is behind AllThing, and no
    # application has a route to it.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{$.SystemNamespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{$.AIService}}
      ports:
        - protocol: TCP
          port: {{$.AIPort}}
{{- end}}
---
{{template "workload" .Workload}}
{{- end}}
`))
