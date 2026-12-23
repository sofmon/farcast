package deploy

import (
	"encoding/base64"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/tier"
)

const digest = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func sampleConfig() Config {
	return Config{
		Instance:      "p42",
		Image:         "us-central1-docker.pkg.dev/proj/farcast-p42/system/allthing" + digest,
		CACertPEM:     []byte("the CA certificate"),
		ServerCertPEM: []byte("the server certificate"),
		ServerKeyPEM:  []byte("the server key"),
		ClientCertPEM: []byte("the client certificate"),
		ClientKeyPEM:  []byte("the client key"),
	}
}

// material is each PEM field of a Config, by the Secret key it is rendered
// under.
var material = map[string]func(*Config) *[]byte{
	"ca.crt":     func(c *Config) *[]byte { return &c.CACertPEM },
	"server.crt": func(c *Config) *[]byte { return &c.ServerCertPEM },
	"server.key": func(c *Config) *[]byte { return &c.ServerKeyPEM },
	"client.crt": func(c *Config) *[]byte { return &c.ClientCertPEM },
	"client.key": func(c *Config) *[]byte { return &c.ClientKeyPEM },
}

// document is one rendered object: its text, and what the YAML reader makes
// of it.
type document struct {
	id   string // "Kind/name"
	text string
	obj  map[string]any
}

func documents(t *testing.T, stream []byte) []document {
	t.Helper()
	var out []document
	for text := range strings.SplitSeq(string(stream), "\n---\n") {
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(text), &obj); err != nil {
			t.Fatalf("a rendered document is not valid YAML: %v\n%s", err, text)
		}
		out = append(out, document{fmt.Sprintf("%v/%v", obj["kind"], dig(obj, "metadata", "name")), text, obj})
	}
	return out
}

func render(t *testing.T, c Config) []document {
	t.Helper()
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	return documents(t, out)
}

func pick(t *testing.T, docs []document, id string) map[string]any {
	t.Helper()
	for _, d := range docs {
		if d.id == id {
			return d.obj
		}
	}
	t.Fatalf("no %s in the stream", id)
	return nil
}

// dig walks maps by key, and a list by "0" for its one element. It is nil
// where there is nothing, or where a list has more than one element.
func dig(v any, path ...string) any {
	for _, k := range path {
		switch node := v.(type) {
		case map[string]any:
			v = node[k]
		case []any:
			if k != "0" || len(node) != 1 {
				return nil
			}
			v = node[0]
		default:
			return nil
		}
	}
	return v
}

func labels(v any) map[string]string {
	out := map[string]string{}
	m, _ := v.(map[string]any)
	for k, val := range m {
		out[k] = fmt.Sprint(val)
	}
	return out
}

func podSpec(t *testing.T, docs []document) map[string]any {
	t.Helper()
	spec, ok := dig(pick(t, docs, "Deployment/allthing"), "spec", "template", "spec").(map[string]any)
	if !ok {
		t.Fatal("the Deployment has no pod spec")
	}
	return spec
}

func container(t *testing.T, docs []document) map[string]any {
	t.Helper()
	c, ok := dig(podSpec(t, docs), "containers", "0").(map[string]any)
	if !ok {
		t.Fatal("the pod does not have exactly one container")
	}
	return c
}

// The gateway is refused here rather than in the cluster, where each of these
// is a Pod that never starts or an object in a place nobody looks.
func TestRenderRefusesWhatItCannotDeploy(t *testing.T) {
	cases := map[string]func(*Config){
		"no instance":           func(c *Config) { c.Instance = "" },
		"an instance with YAML": func(c *Config) { c.Instance = "p42\nkind: Secret" },
		"a namespace with a /":  func(c *Config) { c.Namespace = "farcast/system" },
		"a long namespace":      func(c *Config) { c.Namespace = strings.Repeat("a", 64) },
		"no image":              func(c *Config) { c.Image = "" },
		"a tag":                 func(c *Config) { c.Image = "example.test/allthing:latest" },
		"a short digest":        func(c *Config) { c.Image = "example.test/allthing@sha256:abc" },
		"a digest not in hex":   func(c *Config) { c.Image = "example.test/allthing@sha256:" + strings.Repeat("z", 64) },
		"a digest alone":        func(c *Config) { c.Image = digest },
		"an image with a line":  func(c *Config) { c.Image = "example.test/a\nb" + digest },
	}
	for key, field := range material {
		cases["no "+key] = func(c *Config) { *field(c) = nil }
		cases["a blank "+key] = func(c *Config) { *field(c) = []byte(" \n") }
	}
	for name, spoil := range cases {
		c := sampleConfig()
		spoil(&c)
		if _, err := Render(c); err == nil {
			t.Errorf("Render accepted %s", name)
		}
	}
}

// The stream is applied in order and may stop anywhere, so the order is part
// of what it promises: no Pod before the policies that restrict it. The shared
// Namespace is, to the byte, what the other system workloads render, because
// whichever is applied last wins.
func TestTheStream(t *testing.T) {
	docs := render(t, sampleConfig())
	var ids []string
	for _, d := range docs {
		ids = append(ids, d.id)
		if got := labels(dig(d.obj, "metadata", "labels")); got["app.kubernetes.io/managed-by"] != "farcast" {
			t.Errorf("%s is not labelled as farcast's: %v", d.id, got)
		}
		if ns := dig(d.obj, "metadata", "namespace"); ns != DefaultNamespace && d.id != "Namespace/"+DefaultNamespace {
			t.Errorf("%s is in the namespace %v", d.id, ns)
		}
		// The API server stores no empty list, so one here would change its
		// object on every apply (ADR 0023 M2.7).
		if path := emptyList(d.obj, d.id); path != "" {
			t.Errorf("%s is an empty list", path)
		}
	}
	want := []string{
		"Namespace/farcast-system", "ServiceAccount/allthing", "Role/allthing", "RoleBinding/allthing",
		"Secret/allthing-tls", "NetworkPolicy/allthing", "NetworkPolicy/allthing-storage",
		"Service/allthing", "Deployment/allthing",
	}
	if !slices.Equal(ids, want) {
		t.Errorf("the stream is\n%v\nwant\n%v", ids, want)
	}
	if theirs := documents(t, renderKeyholder(t))[0]; docs[0].text != theirs.text {
		t.Errorf("the Namespace is\n%s\nand the keyholder's is\n%s", docs[0].text, theirs.text)
	}
}

func emptyList(v any, path string) string {
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if found := emptyList(v[k], path+"."+k); found != "" {
				return found
			}
		}
	case []any:
		if len(v) == 0 {
			return path
		}
		for i, e := range v {
			if found := emptyList(e, fmt.Sprintf("%s[%d]", path, i)); found != "" {
				return found
			}
		}
	}
	return ""
}

// The whole of what the gateway's token is worth: one verb on one object. A
// gateway taken over by a prompt or by a caller cannot list, create or change
// anything, and cannot read what each application has cost.
func TestTheRoleReadsTheKernelsStatusAndNothingElse(t *testing.T) {
	docs := render(t, sampleConfig())
	rules, _ := pick(t, docs, "Role/allthing")["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("the Role has %d rules, want 1", len(rules))
	}
	want := map[string]any{
		"apiGroups":     []any{""},
		"resources":     []any{"configmaps"},
		"resourceNames": []any{"technocore-status"},
		"verbs":         []any{"get"},
	}
	if fmt.Sprint(rules[0]) != fmt.Sprint(want) {
		t.Errorf("the rule is %v, want exactly %v", rules[0], want)
	}
	if kernel.DefaultStatusName != "technocore-status" {
		t.Errorf("the kernel writes its status to %s", kernel.DefaultStatusName)
	}
	verbs := fmt.Sprint(dig(rules, "0", "verbs"))
	for _, v := range []string{"watch", "list", "create", "delete", "deletecollection", "update", "patch", "escalate", "bind", "impersonate", "*"} {
		if strings.Contains(verbs, v) {
			t.Errorf("the gateway may %s", v)
		}
	}

	binding := pick(t, docs, "RoleBinding/allthing")
	if got := fmt.Sprint(dig(binding, "roleRef")); got != "map[apiGroup:rbac.authorization.k8s.io kind:Role name:allthing]" {
		t.Errorf("the binding gives %s", got)
	}
	if got := fmt.Sprint(dig(binding, "subjects")); got != "[map[kind:ServiceAccount name:allthing namespace:farcast-system]]" {
		t.Errorf("the binding gives it to %s", got)
	}
	if got := podSpec(t, docs)["serviceAccountName"]; got != "allthing" {
		t.Errorf("the gateway runs as %v", got)
	}
}

// The egress list, exactly. The gateway holds every prompt in plain text, so a
// rule added here is a decision and not a detail, and none may reach a public
// address.
func TestTheGatewayReachesThreeThingsAndNothingPublic(t *testing.T) {
	policy := pick(t, render(t, sampleConfig()), "NetworkPolicy/allthing")
	if got := fmt.Sprint(dig(policy, "spec", "policyTypes")); got != "[Ingress Egress]" {
		t.Fatalf("policyTypes = %s; without Egress the list below restricts nothing", got)
	}
	rules, _ := dig(policy, "spec", "egress").([]any)
	want := []string{
		"map[ports:[map[port:53 protocol:UDP] map[port:53 protocol:TCP]] " +
			"to:[map[namespaceSelector:map[matchLabels:map[kubernetes.io/metadata.name:kube-system]]] " +
			"map[ipBlock:map[cidr:169.254.20.10/32]]]]",
		"map[ports:[map[port:8443 protocol:TCP] map[port:8444 protocol:TCP]] " +
			"to:[map[namespaceSelector:map[matchLabels:map[kubernetes.io/metadata.name:farcast-system]] " +
			"podSelector:map[matchLabels:map[app.kubernetes.io/name:datasphered]]]]]",
		"map[ports:[map[port:443 protocol:TCP]] " +
			"to:[map[ipBlock:map[cidr:10.0.0.0/8]] map[ipBlock:map[cidr:172.16.0.0/12]] map[ipBlock:map[cidr:192.168.0.0/16]]]]",
	}
	if len(rules) != len(want) {
		t.Fatalf("%d egress rules, want %d", len(rules), len(want))
	}
	for i, r := range rules {
		if got := fmt.Sprint(r); got != want[i] {
			t.Errorf("egress rule %d is\n%s\nwant\n%s", i, got, want[i])
		}
		for _, peer := range dig(r, "to").([]any) {
			cidr, ok := dig(peer, "ipBlock", "cidr").(string)
			if !ok {
				continue
			}
			p := netip.MustParsePrefix(cidr)
			if !p.Addr().IsPrivate() && !p.Addr().IsLinkLocalUnicast() {
				t.Errorf("egress rule %d reaches %s, which is not a private address", i, cidr)
			}
		}
	}
	if nodeLocalDNS != translate.NodeLocalDNS {
		t.Errorf("DNS is at %s here and at %s for applications", nodeLocalDNS, translate.NodeLocalDNS)
	}
}

// Who may dial which port, decided over the labels the other packages really
// render: an application on the data port alone, FatLine on the control port
// alone, the keyholder and the kernel on neither. The health port is open,
// because the kubelet dials it from the node and no selector can name that.
func TestWhoReachesTheGateway(t *testing.T) {
	policy := pick(t, render(t, sampleConfig()), "NetworkPolicy/allthing")
	system := map[string]string{"app.kubernetes.io/managed-by": "farcast", "kubernetes.io/metadata.name": DefaultNamespace}
	appNS, app := translatedApp(t)

	for _, c := range []struct {
		who      string
		ns, pod  map[string]string
		admitted []int
	}{
		{"an application", appNS, app, []int{DataPort, HealthPort}},
		{"FatLine", system, podLabels(t, renderFatLine(t)), []int{HealthPort, ControlPort}},
		{"the keyholder", system, podLabels(t, renderKeyholder(t)), []int{HealthPort}},
		{"the kernel", system, podLabels(t, renderKernel(t)), []int{HealthPort}},
		{"a Pod with an application's label in a namespace that is not FarCast's",
			map[string]string{"kubernetes.io/metadata.name": "other"}, app, []int{HealthPort}},
		{"a Pod named fatline in another namespace",
			map[string]string{"app.kubernetes.io/managed-by": "farcast", "kubernetes.io/metadata.name": "demo"},
			map[string]string{"app.kubernetes.io/name": "fatline"}, []int{HealthPort}},
		{"the node", nil, nil, []int{HealthPort}},
	} {
		var got []int
		for _, port := range []int{DataPort, HealthPort, ControlPort} {
			if admits(t, policy, c.ns, c.pod, port) {
				got = append(got, port)
			}
		}
		if !slices.Equal(got, c.admitted) {
			t.Errorf("%s reaches %v, want %v", c.who, got, c.admitted)
		}
	}
}

// admits evaluates a policy's ingress as Kubernetes does: any rule may admit,
// a rule without "from" admits everyone, and the selectors of one element all
// have to match.
func admits(t *testing.T, policy map[string]any, ns, pod map[string]string, port int) bool {
	t.Helper()
	rules, _ := dig(policy, "spec", "ingress").([]any)
	for _, r := range rules {
		ports, _ := dig(r, "ports").([]any)
		if len(ports) == 0 {
			t.Fatalf("an ingress rule opens every port: %v", r)
		}
		if !slices.ContainsFunc(ports, func(p any) bool { return fmt.Sprint(dig(p, "port")) == fmt.Sprint(port) }) {
			continue
		}
		from, restricted := r.(map[string]any)["from"]
		if !restricted {
			return true
		}
		for _, peer := range from.([]any) {
			if matches(peer, "namespaceSelector", ns) && matches(peer, "podSelector", pod) {
				return true
			}
		}
	}
	return false
}

func matches(peer any, selector string, have map[string]string) bool {
	want := labels(dig(peer, selector, "matchLabels"))
	if len(want) == 0 {
		return false // no peer here selects everyone, so a selector that is missing is a mistake
	}
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// The other half: an application that is given AI has one rule for it, and
// that rule has to select the Pods, the address and the port rendered here.
func TestAnApplicationIsSentToThisGateway(t *testing.T) {
	docs := render(t, sampleConfig())
	if translate.AIService != Name || translate.AIPort != DataPort || translate.SystemNamespace != DefaultNamespace {
		t.Errorf("Planck sends applications to %s.%s:%d; the gateway is %s.%s:%d",
			translate.AIService, translate.SystemNamespace, translate.AIPort, Name, DefaultNamespace, DataPort)
	}
	gateway := labels(dig(pick(t, docs, "Deployment/allthing"), "spec", "template", "metadata", "labels"))
	namespace := map[string]string{"kubernetes.io/metadata.name": DefaultNamespace}
	reached := 0
	for _, d := range documents(t, renderApp(t)) {
		if d.id != "NetworkPolicy/server" {
			continue
		}
		for _, r := range dig(d.obj, "spec", "egress").([]any) {
			for _, peer := range dig(r, "to").([]any) {
				if matches(peer, "namespaceSelector", namespace) && matches(peer, "podSelector", gateway) {
					reached++
					if got := fmt.Sprint(dig(r, "ports")); got != fmt.Sprintf("[map[port:%d protocol:TCP]]", DataPort) {
						t.Errorf("an application may reach the gateway on %s", got)
					}
				}
			}
		}
	}
	if reached != 1 {
		t.Errorf("%d of the application's egress rules select the gateway's Pods, want 1", reached)
	}

	service := pick(t, docs, "Service/allthing")
	if got := dig(service, "spec", "type"); got != "ClusterIP" {
		t.Errorf("the Service is a %v; AllThing has no address outside the cluster", got)
	}
	for k, v := range labels(dig(service, "spec", "selector")) {
		if gateway[k] != v {
			t.Errorf("the Service selects %s=%s, which the Pods do not carry", k, v)
		}
	}
	if got := fmt.Sprint(dig(service, "spec", "ports")); got != "[map[name:data port:8443 protocol:TCP targetPort:data] map[name:control port:9443 protocol:TCP targetPort:control]]" {
		t.Errorf("the Service publishes %s; want the data and control ports, and not the kubelet's", got)
	}
}

// Every byte of TLS material is in the Secret and in no other document, not
// encoded and not in the clear, and the process is pointed at each of the five
// by the name it reads.
func TestTheMaterialIsInTheSecretAlone(t *testing.T) {
	c := sampleConfig()
	docs := render(t, c)
	secret := pick(t, docs, "Secret/allthing-tls")
	if _, plain := secret["stringData"]; plain {
		t.Error("the Secret uses stringData, which server-side apply does not handle well (ADR 0023)")
	}
	data := labels(secret["data"])
	if len(data) != len(material) {
		t.Errorf("the Secret holds %v, want exactly the five", slices.Sorted(maps.Keys(data)))
	}
	for key, field := range material {
		raw := *field(&c)
		encoded := base64.StdEncoding.EncodeToString(raw)
		if data[key] != encoded {
			t.Errorf("%s is not the material it was given", key)
		}
		for _, d := range docs {
			if d.id != "Secret/allthing-tls" && (strings.Contains(d.text, encoded) || strings.Contains(d.text, string(raw))) {
				t.Errorf("%s holds %s", d.id, key)
			}
		}
	}

	var env []string
	for _, e := range container(t, docs)["env"].([]any) {
		value := dig(e, "value")
		if ref, ok := dig(e, "valueFrom", "secretKeyRef").(map[string]any); ok {
			value = fmt.Sprintf("%v:%v", ref["name"], ref["key"])
		}
		env = append(env, fmt.Sprintf("%v=%v", dig(e, "name"), value))
	}
	want := []string{
		"GOTRACEBACK=none",
		"GOMEMLIMIT=230MiB",
		"ALLTHING_TLS_CA=allthing-tls:ca.crt",
		"ALLTHING_TLS_CERT=allthing-tls:server.crt",
		"ALLTHING_TLS_KEY=allthing-tls:server.key",
		"ALLTHING_CLIENT_CERT=allthing-tls:client.crt",
		"ALLTHING_CLIENT_KEY=allthing-tls:client.key",
	}
	if !slices.Equal(env, want) {
		t.Errorf("the environment is\n%s\nwant\n%s", strings.Join(env, "\n"), strings.Join(want, "\n"))
	}
}

// New certificates have to restart the gateway, which reads them once. The
// same ones must not: a restart drops the answers it is waiting for.
func TestNewMaterialRestartsTheGateway(t *testing.T) {
	hash := func(c Config) string {
		h, _ := dig(pick(t, render(t, c), "Deployment/allthing"), "spec", "template", "metadata", "annotations", "farcast.sofmon.com/mtls-hash").(string)
		if h == "" {
			t.Fatal("the pod template carries no fingerprint")
		}
		return h
	}
	first := hash(sampleConfig())
	if hash(sampleConfig()) != first {
		t.Error("the same material gives another fingerprint")
	}
	for key, field := range material {
		c := sampleConfig()
		*field(&c) = []byte("another")
		if hash(c) == first {
			t.Errorf("another %s does not restart the gateway", key)
		}
	}
}

// What the kernel meters and may stop, by the labels it reads, and the one
// gateway there may be at a time.
func TestTheGatewayIsOneSystemWorkload(t *testing.T) {
	deployment := pick(t, render(t, sampleConfig()), "Deployment/allthing")
	for _, path := range [][]string{{"metadata", "labels"}, {"spec", "template", "metadata", "labels"}} {
		got := labels(dig(deployment, path...))
		if tier.Of(got) != tier.System {
			t.Errorf("%s: tier %q; a cost shutdown would stop the gateway", strings.Join(path, "."), tier.Of(got))
		}
		if got["app.kubernetes.io/name"] != Name || got["app.kubernetes.io/managed-by"] != "farcast" {
			t.Errorf("%s = %v; the kernel would not see it", strings.Join(path, "."), got)
		}
	}
	if got := fmt.Sprint(dig(deployment, "spec", "selector", "matchLabels")); got != "map[app.kubernetes.io/name:allthing]" {
		t.Errorf("the Deployment selects %s", got)
	}
	if got := fmt.Sprint(dig(deployment, "spec", "replicas"), dig(deployment, "spec", "strategy")); got != "1 map[type:Recreate]" {
		t.Errorf("replicas and strategy are %s; two gateways would each open a window", got)
	}
}

// The Pod's posture, and that what it asks for is what the operator was
// quoted.
func TestThePod(t *testing.T) {
	docs := render(t, sampleConfig())
	spec, c := podSpec(t, docs), container(t, docs)
	for _, f := range []struct {
		name string
		got  any
		want string
	}{
		{"securityContext", spec["securityContext"], "map[runAsGroup:65532 runAsNonRoot:true runAsUser:65532 seccompProfile:map[type:RuntimeDefault]]"},
		{"the container's securityContext", c["securityContext"], "map[allowPrivilegeEscalation:false capabilities:map[drop:[ALL]] readOnlyRootFilesystem:true]"},
		{"automountServiceAccountToken", spec["automountServiceAccountToken"], "true"},
		{"enableServiceLinks", spec["enableServiceLinks"], "false"},
		{"volumes", spec["volumes"], "<nil>"},
		{"volumeMounts", c["volumeMounts"], "<nil>"},
		{"requests", dig(c, "resources", "requests"), fmt.Sprintf("map[cpu:%dm memory:%dMi]", RequestCPUMilli, RequestMemMiB)},
		{"limits", dig(c, "resources", "limits"), fmt.Sprintf("map[memory:%dMi]", RequestMemMiB)},
		{"ports", c["ports"], "[map[containerPort:8443 name:data] map[containerPort:8444 name:health] map[containerPort:9443 name:control]]"},
		{"readiness", dig(c, "readinessProbe", "httpGet"), "map[path:/readyz port:health]"},
		{"liveness", dig(c, "livenessProbe", "httpGet"), "map[path:/livez port:health]"},
	} {
		if got := fmt.Sprint(f.got); got != f.want {
			t.Errorf("%s = %s, want %s", f.name, got, f.want)
		}
	}
	if goMemLimitMiB >= RequestMemMiB || goMemLimitMiB < RequestMemMiB*3/4 {
		t.Errorf("GOMEMLIMIT is %d MiB under a limit of %d MiB", goMemLimitMiB, RequestMemMiB)
	}
	for _, k := range []string{"hostNetwork", "hostPID", "hostIPC"} {
		if v, set := spec[k]; set {
			t.Errorf("%s = %v", k, v)
		}
	}

	var args []string
	for _, a := range c["args"].([]any) {
		args = append(args, a.(string))
	}
	want := []string{
		"serve", "--instance=p42", "--listen=:8443", "--health-listen=:8444", "--control-listen=:9443",
		"--storage=https://datasphered.farcast-system.svc.cluster.local:8443",
		"--storage-status=http://datasphered-status.farcast-system.svc.cluster.local:8444",
	}
	if !slices.Equal(args, want) {
		t.Errorf("args are\n%v\nwant\n%v", args, want)
	}
	// The two addresses are Services the keyholder's own stream renders.
	keyholder := documents(t, renderKeyholder(t))
	for name, port := range map[string]string{"datasphered": "8443", "datasphered-status": "8444"} {
		if got := fmt.Sprint(dig(pick(t, keyholder, "Service/"+name), "spec", "ports", "0", "port")); got != port {
			t.Errorf("the keyholder's Service %s publishes %s, not %s", name, got, port)
		}
	}
}

func renderKeyholder(t *testing.T) []byte {
	t.Helper()
	out, err := dsdeploy.Render(dsdeploy.Config{
		Image: "example.test/datasphered" + digest, Instance: "p42", Bucket: "b",
		CACertPEM: []byte("CA"), ServerCertPEM: []byte("CRT"), ServerKeyPEM: []byte("KEY"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func renderFatLine(t *testing.T) []byte {
	t.Helper()
	out, err := fldeploy.Render(fldeploy.Config{
		Image: "example.test/fatline" + digest, CACertPEM: []byte("CA"), ServerCertPEM: []byte("CRT"), ServerKeyPEM: []byte("KEY"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func renderKernel(t *testing.T) []byte {
	t.Helper()
	out, err := tcdeploy.Render(tcdeploy.Config{Image: "example.test/technocore" + digest, Instance: "p42", CostLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// renderApp is one application that is given AI, as 'farcast run' would deploy
// it.
func renderApp(t *testing.T) []byte {
	t.Helper()
	out, err := translate.Render(translate.Config{
		Manifest:     parser.Manifest{Name: "demo", Apps: []parser.App{{Name: "server"}}},
		Images:       map[string]string{"server": "example.test/app/demo/server" + digest},
		Credentials:  map[string]string{"server": "server-egress-credential"},
		AI:           map[string]translate.AppAI{"server": {CertPEM: []byte("CRT"), KeyPEM: []byte("KEY")}},
		AICAPEM:      []byte("CA"),
		AIServerName: "p42.allthing.farcast",
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func translatedApp(t *testing.T) (ns, pod map[string]string) {
	t.Helper()
	stream := renderApp(t)
	ns = labels(dig(pick(t, documents(t, stream), "Namespace/demo"), "metadata", "labels"))
	ns["kubernetes.io/metadata.name"] = "demo" // the API server's own label
	return ns, podLabels(t, stream)
}

func podLabels(t *testing.T, stream []byte) map[string]string {
	t.Helper()
	for _, d := range documents(t, stream) {
		if got := labels(dig(d.obj, "spec", "template", "metadata", "labels")); len(got) != 0 {
			return got
		}
	}
	t.Fatal("no workload in the stream")
	return nil
}
