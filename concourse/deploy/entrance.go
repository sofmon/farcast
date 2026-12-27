package deploy

import (
	"bytes"
	"errors"
	"slices"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
)

// EntranceConfig is what RenderEntrance needs to know.
type EntranceConfig struct {
	Image string // concourse-entrance, by digest

	// Copies is 0 or 1. farcast reads first how many there are: neither
	// `redeploy` nor a second `publish add` may start an entrance that
	// TechnoCore has stopped.
	Copies int

	// Replaced is the route record's number of `farcast redeploy` runs. It
	// replaces the Pod even when nothing else in it changed. The entrance and
	// the meter read their keys once, when they start, so whoever applies new
	// ones ([RenderLeaseKeys]) raises this too.
	Replaced int64

	// Address and AddressName are the reserved address, as the route record
	// holds them. Without both the Service has no load balancer. That is how
	// the last `publish rm` gives it up: farcast deletes no Service.
	Address     string
	AddressName string
}

// The ports. The program has no right to one below 1024, so it listens on
// others, and the Service leads there. A policy names the Pod's own ports.
const (
	visitorsPort      = 8443
	visitorsPlainPort = 8080
)

// RenderEntrance renders the visitors' entrance: its policy, its Deployment
// with the separate meter, and its Service, in this order. The Service is last
// because it costs money and brings the visitors. Without an address it is
// first, for the same reason: when farcast is stopped between two writes, the
// load balancer is gone.
func RenderEntrance(c EntranceConfig) ([]byte, error) {
	w, err := newWorkload("the visitors' entrance", c.Image, c.Copies, c.Replaced)
	if err != nil {
		return nil, err
	}
	if (c.Address == "") != (c.AddressName == "") {
		return nil, errors.New("concourse: the visitors' entrance needs the reserved address and its name, or neither")
	}
	if c.Address != "" {
		if err := routes.CheckAddress(c.Address, c.AddressName); err != nil {
			return nil, err
		}
	}
	raw, err := render(entranceTemplate, struct {
		common
		workload
		Address, AddressName            string
		VisitorsPort, VisitorsPlainPort int
		LeasePort, MeterPort            int
		DoorLabel                       string
		DoorPort                        int
		LeaseSecret, MeterSecret        string
		RequestCPUMilli, RequestMemMiB  int
		LimitMemMiB                     int
		MeterCPUMilli, MeterMemMiB      int
		MeterLimitMemMiB                int
		LoadBalancerClass               string
		TierAnnotation, NameOfAnAddress string
		CheaperNetwork                  string
	}{
		common: shared, workload: w,
		Address: c.Address, AddressName: c.AddressName,
		VisitorsPort: visitorsPort, VisitorsPlainPort: visitorsPlainPort,
		LeasePort: lease.LeasePort, MeterPort: lease.MeterPort,
		DoorLabel: translate.DoorLabel, DoorPort: translate.DoorPort,
		LeaseSecret: EntranceLeaseSecret, MeterSecret: MeterLeaseSecret,
		RequestCPUMilli: EntranceRequestCPUMilli, RequestMemMiB: EntranceRequestMemMiB,
		LimitMemMiB:   EntranceLimitMemMiB,
		MeterCPUMilli: MeterRequestCPUMilli, MeterMemMiB: MeterRequestMemMiB,
		MeterLimitMemMiB:  MeterLimitMemMiB,
		LoadBalancerClass: loadBalancerClass,
		TierAnnotation:    networkTierAnnotation, NameOfAnAddress: addressAnnotation,
		CheaperNetwork: standardTier,
	})
	if err != nil || c.Address != "" {
		return raw, err
	}
	const between = "\n---\n"
	i := bytes.LastIndex(raw, []byte(between))
	return slices.Concat(raw[i+len(between):], []byte("---\n"), raw[:i+1]), nil
}

// What Google's controller for load balancers reads, from its documentation and
// its source on 2026-12-25. No walk has tried it.
//
//   - The class chooses the regional balancer that only passes bytes on. It
//     needs GKE 1.33.1 and can never be changed or added later, so it is there
//     from the first apply.
//   - The Standard tier is the cheaper network. The reserved address must be of
//     the same tier, or the controller refuses.
//   - **An address whose name the controller does not find is no error to it: it
//     quietly takes another one,** and the site's DNS would lead nowhere. So the
//     Service says the address itself too, in loadBalancerIP, which is what the
//     controller uses next. The name wins while it is found.
//   - It takes a machine without a ready entrance out after two checks, 3
//     seconds apart.
//   - When the type becomes ClusterIP it deletes everything it made, and never a
//     reserved address.
const (
	loadBalancerClass     = "networking.gke.io/l4-regional-external"
	networkTierAnnotation = "cloud.google.com/network-tier"
	addressAnnotation     = "networking.gke.io/load-balancer-ip-addresses"
	standardTier          = "Standard"
)

var entranceTemplate = parse("the visitors' entrance", `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{.Entrance}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Entrance}}
    app.kubernetes.io/managed-by: farcast
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: {{.Entrance}}
  policyTypes:
    - Ingress
    - Egress
  ingress:
    # Visitors, from any address: this is the one part of an instance that the
    # internet reaches. A rule without "from" admits everybody. The other
    # spelling, 0.0.0.0/0, would leave out the cluster's own Pods.
    - ports:
        - protocol: TCP
          port: {{.VisitorsPort}}
        - protocol: TCP
          port: {{.VisitorsPlainPort}}
    # TechnoCore alone: its lease for the entrance, and its question to the
    # separate meter. Both ports accept one certificate each. This rule keeps
    # everybody else from trying.
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: {{.Namespace}}
          podSelector:
            matchLabels:
              app.kubernetes.io/name: {{.Kernel}}
      ports:
        - protocol: TCP
          port: {{.LeasePort}}
        - protocol: TCP
          port: {{.MeterPort}}
  egress:
    {{- template "way to DNS" .}}
    # The app's door of every published application, and no other port there. The
    # label is on Pods with a door alone and is the same on all of them. So this
    # rule never changes, and two machines that publish cannot overwrite each
    # other's. Which application a hostname leads to is the entrance's own table,
    # and each application's policy decides whether it lets the entrance in.
    - to:
        - namespaceSelector:
            matchLabels:
              app.kubernetes.io/managed-by: farcast
          podSelector:
            matchLabels:
              {{.DoorLabel}}: "true"
      ports:
        - protocol: TCP
          port: {{.DoorPort}}
    # Nothing else: no internet, no application's own port, no cluster API, and
    # not the address from which a Pod would get a Google credential.
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Entrance}}
  namespace: {{.Namespace}}
  labels:
    app.kubernetes.io/name: {{.Entrance}}
    app.kubernetes.io/managed-by: farcast
    # TechnoCore stops this tier at 90% of the cost limit, before any
    # application (ADR 0026 decision 10).
    {{.TierLabel}}: {{.PublicTier}}
spec:
  # Always written, 0 too. See the package comment.
  replicas: {{.Copies}}
  strategy:
    type: RollingUpdate
    rollingUpdate:
      # The new Pod first, and then the old one goes.
      maxSurge: 1
      maxUnavailable: 0
  # The new Pod must have been ready for this long before the old one is told to
  # stop, so that the load balancer has seen the new machine. A first guess.
  minReadySeconds: 10
  selector:
    matchLabels:
      app.kubernetes.io/name: {{.Entrance}}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: {{.Entrance}}
        app.kubernetes.io/managed-by: farcast
        {{.TierLabel}}: {{.PublicTier}}
      {{- template "replaced" .}}
    spec:
      # It has nothing to ask of the cluster, so it gets no token.
      automountServiceAccountToken: false
      # The entrance goes on for 10 seconds, until the load balancer has noticed,
      # and has ended every connection after 45. The meter outlasts it by 5.
      terminationGracePeriodSeconds: 60
      {{- template "a user without rights" .}}
      containers:
        - name: entrance
          image: {{.Image}}
          args:
            - serve
            - --listen=:{{.VisitorsPort}}
            - --listen-plain=:{{.VisitorsPlainPort}}
            - --lease=/var/run/farcast/lease
            - --routes=/etc/farcast/routes
          ports:
            - name: visitors
              containerPort: {{.VisitorsPort}}
            - name: visitors-plain
              containerPort: {{.VisitorsPlainPort}}
            - name: lease
              containerPort: {{.LeasePort}}
          # Ready once it has held a lease and every hostname is open, or 3
          # minutes after the start, and then for good. At the first publish it is
          # the 3 minutes. It prints nothing: the provider keeps the text of a
          # failed check.
          readinessProbe:
            exec:
              command:
                - /concourse-entrance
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
          {{- template "locked down" .}}
          volumeMounts:
            - name: lease
              mountPath: /var/run/farcast/lease
              readOnly: true
            # The whole folder, never a subPath: a subPath is read once, when
            # the Pod starts, so a changed record would never arrive.
            - name: routes
              mountPath: /etc/farcast/routes
              readOnly: true
        # The separate meter: the same image, started another way, with a key of
        # its own that the entrance does not get. It reads what the whole Pod has
        # sent, so an entrance that was taken over cannot hide it from TechnoCore
        # (ADR 0026, choice 8).
        - name: {{.Meter}}
          image: {{.Image}}
          args:
            - meter
            - --lease=/var/run/farcast/lease
          ports:
            - name: meter
              containerPort: {{.MeterPort}}
          resources:
            requests:
              cpu: {{.MeterCPUMilli}}m
              memory: {{.MeterMemMiB}}Mi
            limits:
              memory: {{.MeterLimitMemMiB}}Mi
          {{- template "locked down" .}}
          volumeMounts:
            - name: meter-lease
              mountPath: /var/run/farcast/lease
              readOnly: true
      volumes:
        # 0440, for both Secrets: the group above may read them, and nobody may
        # change them.
        - name: lease
          secret:
            secretName: {{.LeaseSecret}}
            defaultMode: 288
        - name: meter-lease
          secret:
            secretName: {{.MeterSecret}}
            defaultMode: 288
        - name: routes
          configMap:
            name: {{.RoutesConfigMap}}
---
apiVersion: v1
kind: Service
metadata:
  name: {{.Entrance}}
  namespace: {{.Namespace}}
{{- if .Address}}
  annotations:
    {{.TierAnnotation}}: {{.CheaperNetwork}}
    {{.NameOfAnAddress}}: "{{.AddressName}}"
{{- end}}
  labels:
    app.kubernetes.io/name: {{.Entrance}}
    app.kubernetes.io/managed-by: farcast
spec:
{{- if .Address}}
  # The second load balancer. It passes bytes on, holds no certificate and opens
  # nothing.
  type: LoadBalancer
  loadBalancerClass: {{.LoadBalancerClass}}
  # The same address once more. If the name above were not found, the balancer
  # would take any other address without a word.
  loadBalancerIP: "{{.Address}}"
  # Each visitor's own address arrives here. Otherwise the limits for one address
  # would hit everybody at once.
  externalTrafficPolicy: Local
{{- else}}
  # Nothing is public, so there is no load balancer. The Service stays because
  # farcast deletes none, and this one costs nothing.
  type: ClusterIP
{{- end}}
  # The cheaper network has no IPv6.
  ipFamilyPolicy: SingleStack
  ipFamilies:
    - IPv4
  selector:
    app.kubernetes.io/name: {{.Entrance}}
  ports:
    - name: visitors
      port: 443
      targetPort: visitors
    - name: visitors-plain
      port: 80
      targetPort: visitors-plain
`)
