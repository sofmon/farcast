// Package deploy renders the objects of Concourse, the public side of an
// instance, as YAML that farcast applies ([ADR 0026] decisions 4, 8 and 10): the
// visitors' entrance with its separate meter, the certificate renewer, and the
// Secrets that they and TechnoCore need for each other. Only farcast imports it.
//
// What belongs to a published application itself, the app's door above all, is
// in planck/translate.
//
// Three rules hold for everything here:
//
//   - No hostname and no account is in what is rendered here, but inside a
//     Secret. The provider's audit log can keep the rest for 400 days. They are
//     also in the route record, in the renewer's status record and in the rules
//     of the doors, which are ConfigMaps, and never in a name, a label, an
//     annotation or an argument.
//   - Every Deployment says how many copies it has, 0 included. farcast owns
//     that number once it has written it. If a later apply left it out,
//     Kubernetes would put its own default there, and that is one copy: a site
//     that was closed would open.
//   - No Pod here has a disruption budget. Each has one copy. A budget for one
//     copy only delays each update of a machine by up to an hour, and then GKE
//     removes the Pod all the same.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package deploy

import (
	"bytes"
	"fmt"
	"text/template"

	"github.com/sofmon/farcast/concourse/renewer"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/tier"
)

const (
	// Entrance is the name of the visitors' entrance: its Deployment, its
	// Service, its policy and its Pods' label. TechnoCore and the policy of
	// every published application look for it.
	Entrance = translate.EntranceWorkload

	// Renewer is the name of the certificate renewer: its Deployment, its
	// identity, its rights in farcast-system and its policy.
	Renewer = renewer.Manager

	// MeterContainer is the separate meter, in the entrance's Pod.
	MeterContainer = "meter"

	// EntranceContainer and RenewerContainer are the containers with the
	// programs themselves. farcast reads there which image runs, when it applies
	// one of the two again without a new one.
	EntranceContainer = "entrance"
	RenewerContainer  = "renewer"
)

// The sizes. All are first guesses (ADR 0026, Cost). The price that `farcast
// publish` will state has to come from these constants, so that it is the price
// of what it applies. Until then no command states one.
//
// A memory limit above the request needs a cluster with bursting. The first walk
// looks whether a new one has it.
const (
	EntranceRequestCPUMilli = 50
	EntranceRequestMemMiB   = 64
	EntranceLimitMemMiB     = 256

	MeterRequestCPUMilli = 10
	MeterRequestMemMiB   = 20
	MeterLimitMemMiB     = 48

	RenewerRequestCPUMilli = 50
	RenewerRequestMemMiB   = 64
	RenewerLimitMemMiB     = 64
)

// common is what every template here can use.
type common struct {
	Namespace  string
	Entrance   string
	Renewer    string
	Meter      string
	Kernel     string
	TierLabel  string
	PublicTier tier.Tier
	SystemTier tier.Tier

	RoutesConfigMap string

	NodeLocalDNS    string
	FatLineWorkload string
	FatLinePort     int
}

var shared = common{
	Namespace:  routes.Namespace,
	Entrance:   Entrance,
	Renewer:    Renewer,
	Meter:      MeterContainer,
	Kernel:     tcdeploy.DefaultName,
	TierLabel:  tier.Label,
	PublicTier: tier.Public,
	SystemTier: tier.System,

	RoutesConfigMap: routes.ConfigMapName,

	NodeLocalDNS:    translate.NodeLocalDNS,
	FatLineWorkload: translate.FatLineWorkload,
	FatLinePort:     translate.FatLineEgressPort,
}

// workload is what both Deployments are told by the caller.
type workload struct {
	Image              string
	Copies             int
	Replaced           int64
	ReplacedAnnotation string
}

func newWorkload(part, image string, copies int, replaced int64) (workload, error) {
	if err := routes.CheckImage(image); err != nil {
		return workload{}, fmt.Errorf("concourse: the image of %s: %w", part, err)
	}
	if copies != 0 && copies != 1 {
		return workload{}, fmt.Errorf("concourse: %s has no copy or one, and not %d", part, copies)
	}
	if replaced < 0 {
		return workload{}, fmt.Errorf("concourse: %s was replaced %d times", part, replaced)
	}
	return workload{
		Image: image, Copies: copies, Replaced: replaced, ReplacedAnnotation: translate.ReplacedAnnotation,
	}, nil
}

func render(t *template.Template, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("concourse: render %s: %w", t.Name(), err)
	}
	return buf.Bytes(), nil
}

// parse adds the pieces that several templates use.
func parse(name, text string) *template.Template {
	return template.Must(template.Must(template.New(name).Parse(pieces)).Parse(text))
}

// pieces: "way to DNS" is one rule of a policy for what a Pod may reach. It names
// both paths that a GKE cluster may use, for the reason that
// translate.NodeLocalDNS gives.
const pieces = `{{define "way to DNS"}}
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
{{- end}}{{define "locked down"}}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop:
                - ALL
{{- end}}{{define "a user without rights"}}
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        # The mounted Secrets are given to this group. Without it they would be
        # root's alone.
        fsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
{{- end}}{{define "replaced"}}
{{- if .Replaced}}
      annotations:
        {{.ReplacedAnnotation}}: "{{.Replaced}}"
{{- end}}{{end}}`
