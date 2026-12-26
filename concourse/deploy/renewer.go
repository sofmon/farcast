package deploy

import (
	"fmt"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
)

// RenewerConfig is what RenderRenewer needs to know.
type RenewerConfig struct {
	Image string // concourse-renewer, by digest

	// Copies is 1 from the first `publish add` on, already before the route is
	// in the record, because that is written last. It is 0 again only after the
	// last `publish rm`, once nothing is left to revoke.
	Copies int

	// Replaced is the route record's number of `farcast redeploy` runs. The
	// renewer needs no new start for a new account or route, because it reads
	// both again every minute.
	Replaced int64
}

// RenderRenewer renders the certificate renewer: its identity, its rights in
// farcast-system, its policy and its Deployment. Its right to an application's
// certificate comes with that application ([RenderCertificate]).
//
// The status record that it writes must be there before it
// (certstatus.EmptyConfigMap): it may change that record and create none.
func RenderRenewer(c RenewerConfig) ([]byte, error) {
	w, err := newWorkload("the certificate renewer", c.Image, c.Copies, c.Replaced)
	if err != nil {
		return nil, err
	}
	return render(renewerTemplate, struct {
		common
		workload
		StatusConfigMap                string
		AccountSecret, EgressSecret    string
		RequestCPUMilli, RequestMemMiB int
		LimitMemMiB                    int
	}{
		common: shared, workload: w,
		StatusConfigMap: routes.CertificatesConfigMap,
		AccountSecret:   AccountSecret, EgressSecret: EgressSecret,
		RequestCPUMilli: RenewerRequestCPUMilli, RequestMemMiB: RenewerRequestMemMiB,
		LimitMemMiB: RenewerLimitMemMiB,
	})
}

// RenderCertificate renders what an application needs to get a certificate: the
// Secret that the renewer fills, empty, and the renewer's right to this one
// Secret. All three are in the application's own namespace.
//
// The right is a Role for each application and not one shared list, because a
// machine that knows fewer applications would shorten such a list.
//
// `publish rm` deletes the Secret and leaves the right, which then leads to
// nothing. The other order would be wrong: the renewer knows that nothing is left
// to revoke in a Secret that is gone, and knows nothing about one that it may
// not read.
func RenderCertificate(namespace, app, deployment string) ([]byte, error) {
	secret, err := translate.RenderCertificateSecret(namespace, app, deployment)
	if err != nil {
		return nil, err
	}
	names, err := translate.NamesOfPublished(app)
	if err != nil {
		return nil, err
	}
	right, err := render(certificateRightTemplate, struct {
		common
		Object, In, App, Deployment string
	}{common: shared, Object: names.CertificateSecret, In: namespace, App: app, Deployment: deployment})
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "%s---\n%s", secret, right), nil
}

var renewerTemplate = parse("the certificate renewer", `apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{.Renewer}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Renewer}}
    app.kubernetes.io/managed-by: farcast
---
# What the renewer may do in farcast-system: read and change its own status
# record. It can create, list and delete nothing, here or anywhere. Its right to
# an application's certificate is a Role in that application's namespace.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{.Renewer}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Renewer}}
    app.kubernetes.io/managed-by: farcast
rules:
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: ["{{.StatusConfigMap}}"]
    verbs: ["get", "patch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{.Renewer}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Renewer}}
    app.kubernetes.io/managed-by: farcast
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{.Renewer}}
subjects:
  - kind: ServiceAccount
    name: {{.Renewer}}
    namespace: {{.Namespace}}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.Renewer}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Renewer}}
    app.kubernetes.io/managed-by: farcast
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.Renewer}}
  # It listens nowhere. "Ingress" without a rule admits nobody.
  policyTypes:
    - Ingress
    - Egress
  egress:
    {{- template "way to DNS" .}}
    # The certificate authority, through FatLine, which lets the renewer reach
    # that one host and no other.
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.Namespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{.FatLineWorkload}}
      ports:
        - protocol: TCP
          port: {{.FatLinePort}}
    # The cluster's API. A policy has no name for it, and its Service's address
    # does not count here, only the control plane's own address, which is a
    # private one. So this opens port 443 at private addresses and nowhere else:
    # 443 at every address would be a way around FatLine. On Google's data plane
    # such a rule never covers another Pod. The first walk checks this rule.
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
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Renewer}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Renewer}}
    app.kubernetes.io/managed-by: farcast
    # Never stopped for cost: certificates must renew while the entrance is
    # stopped (ADR 0026 decision 10).
    {{.TierLabel}}: {{.SystemTier}}
spec:
  # Always written, 0 too. See the package comment.
  replicas: {{.Copies}}
  # The old Pod ends before the new one starts. Two at once would order the same
  # certificates twice, and the authority counts orders.
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: {{.Renewer}}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: {{.Renewer}}
        app.kubernetes.io/managed-by: farcast
        {{.TierLabel}}: {{.SystemTier}}
      {{- template "replaced" .}}
    spec:
      serviceAccountName: {{.Renewer}}
      # It writes certificates into Secrets, so it needs the cluster's token.
      automountServiceAccountToken: true
      # An order that has begun gets a minute to end, and its certificate 20
      # seconds more to be written.
      terminationGracePeriodSeconds: 90
      {{- template "a user without rights" .}}
      containers:
        # No probe. It listens nowhere, and farcast sees in the status record when
        # it last looked.
        - name: renewer
          image: {{.Image}}
          args:
            - serve
            - --routes=/etc/farcast/routes
            - --account=/var/run/farcast/account
            - --proxy=/var/run/farcast/egress
          resources:
            requests:
              cpu: {{.RequestCPUMilli}}m
              memory: {{.RequestMemMiB}}Mi
            limits:
              memory: {{.LimitMemMiB}}Mi
          {{- template "locked down" .}}
          volumeMounts:
            # Whole folders, never a subPath: it reads all three again at every
            # look, and a subPath would never change.
            - name: routes
              mountPath: /etc/farcast/routes
              readOnly: true
            - name: account
              mountPath: /var/run/farcast/account
              readOnly: true
            - name: egress
              mountPath: /var/run/farcast/egress
              readOnly: true
      volumes:
        - name: routes
          configMap:
            name: {{.RoutesConfigMap}}
        # 0440, for both Secrets: the group above may read them, and nobody may
        # change them.
        - name: account
          secret:
            secretName: {{.AccountSecret}}
            defaultMode: 288
        - name: egress
          secret:
            secretName: {{.EgressSecret}}
            defaultMode: 288
`)

var certificateRightTemplate = parse("the renewer's right to a certificate", `# The certificate renewer may read this one Secret and change it, and nothing else
# in this namespace. It has no right to create, list or delete.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{.Object}}
  namespace: {{.In}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
rules:
  - apiGroups: [""]
    resources: ["secrets"]
    resourceNames: ["{{.Object}}"]
    verbs: ["get", "patch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{.Object}}
  namespace: {{.In}}
  labels:
    app.kubernetes.io/name: {{.App}}
    app.kubernetes.io/managed-by: farcast
    app.kubernetes.io/part-of: {{.Deployment}}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{.Object}}
subjects:
  - kind: ServiceAccount
    name: {{.Renewer}}
    namespace: {{.Namespace}}
`)
