package deploy

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/lease/leasetest"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/renewer"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/tier"
)

const (
	digest        = "@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	entranceImage = "registry.example/project/farcast-i/system/concourse-entrance" + digest
	renewerImage  = "registry.example/project/farcast-i/system/concourse-renewer" + digest
	account       = "https://dv.acme-v02.test-api.pki.goog/account/abc"
)

func open() EntranceConfig {
	return EntranceConfig{Image: entranceImage, Copies: 1, Replaced: 3, Address: "198.18.0.7", AddressName: "farcast-public-abc"}
}

// must is for a render that has to succeed.
func must(t *testing.T) func([]byte, error) []byte {
	return func(b []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

// golden pins every byte. FARCAST_UPDATE_VECTORS=1 writes the files anew. The
// tests of both programs read their arguments from them.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name+".yaml")
	if os.Getenv("FARCAST_UPDATE_VECTORS") == "1" {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("what is rendered is not %s. If that is meant, run the test with FARCAST_UPDATE_VECTORS=1 and read the difference", path)
	}
}

func TestGolden(t *testing.T) {
	golden(t, "entrance", must(t)(RenderEntrance(open())))
	golden(t, "entrance-closed", must(t)(RenderEntrance(EntranceConfig{Image: entranceImage})))
	golden(t, "renewer", must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1, Replaced: 3})))
	golden(t, "certificate", must(t)(RenderCertificate("shop", "web", "store")))
}

type object map[string]any

func objects(t *testing.T, stream []byte) (all []object) {
	t.Helper()
	for _, d := range strings.Split(string(stream), "\n---\n") {
		var o object
		if err := yaml.Unmarshal([]byte(d), &o); err != nil {
			t.Fatalf("not YAML: %v\n%s", err, d)
		}
		all = append(all, o)
	}
	return all
}

// at follows keys and indexes, and nil is "not there".
func at(from any, path ...any) any {
	for _, p := range path {
		switch p := p.(type) {
		case string:
			switch m := from.(type) {
			case object:
				from = m[p]
			case map[string]any:
				from = m[p]
			default:
				return nil
			}
		case int:
			list, _ := from.([]any)
			if p >= len(list) {
				return nil
			}
			from = list[p]
		}
	}
	return from
}

func number(v any) int64 {
	switch n := v.(type) {
	case uint64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	}
	return -1
}

func kinds(all []object) (names []string) {
	for _, o := range all {
		names = append(names, at(o, "kind").(string)+" "+at(o, "metadata", "name").(string))
	}
	return names
}

func one(t *testing.T, all []object, kind string) object {
	t.Helper()
	i := slices.IndexFunc(all, func(o object) bool { return at(o, "kind") == kind })
	if i < 0 {
		t.Fatalf("there is no %s", kind)
	}
	return all[i]
}

// The policy comes before the Pod that it holds, and what costs money comes
// last.
func TestTheOrder(t *testing.T) {
	for _, c := range []struct {
		stream []byte
		want   []string
	}{
		{must(t)(RenderEntrance(open())), []string{
			"NetworkPolicy concourse-entrance", "Deployment concourse-entrance", "Service concourse-entrance"}},
		{must(t)(RenderRenewer(RenewerConfig{Image: renewerImage})), []string{
			"ServiceAccount concourse-renewer", "Role concourse-renewer", "RoleBinding concourse-renewer",
			"NetworkPolicy concourse-renewer", "Deployment concourse-renewer"}},
		{must(t)(RenderCertificate("shop", "web", "store")), []string{
			"Secret farcast-certificate-web", "Role farcast-certificate-web", "RoleBinding farcast-certificate-web"}},
		{newLeaseKeys(t), []string{
			"Secret technocore-concourse", "Secret concourse-entrance-lease", "Secret concourse-meter-lease"}},
	} {
		if got := kinds(objects(t, c.stream)); !slices.Equal(got, c.want) {
			t.Errorf("the order is %v, not %v", got, c.want)
		}
	}
}

// Several modules spell the same name or port, because they may not import each
// other. This package is where all of them meet.
func TestWhatTheOthersLookFor(t *testing.T) {
	if got := [3]string{Entrance, kernel.EntranceName, Renewer}; got != [3]string{"concourse-entrance", "concourse-entrance", "concourse-renewer"} {
		t.Errorf("the entrance is called %q, TechnoCore looks for %q, and the renewer is called %q", got[0], got[1], got[2])
	}
	all := objects(t, must(t)(RenderEntrance(open())))
	d, s, p := one(t, all, "Deployment"), one(t, all, "Service"), one(t, all, "NetworkPolicy")
	for _, labels := range []any{at(d, "metadata", "labels"), at(d, "spec", "template", "metadata", "labels")} {
		// The kernel meters what says managed-by, and stops the tier public.
		if at(labels, "app.kubernetes.io/name") != Entrance || at(labels, "app.kubernetes.io/managed-by") != "farcast" ||
			at(labels, tier.Label) != string(tier.Public) {
			t.Errorf("the entrance's labels are %v", labels)
		}
	}
	if at(d, "spec", "template", "metadata", "annotations", translate.ReplacedAnnotation) != "3" {
		t.Error("the Pod does not say how often it was replaced, so `redeploy` would leave the old one")
	}
	for _, o := range []object{d, s, p} {
		if at(o, "metadata", "namespace") != "farcast-system" {
			t.Errorf("%s is in %v", at(o, "kind"), at(o, "metadata", "namespace"))
		}
	}

	r := objects(t, must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1})))
	if got := at(one(t, r, "Deployment"), "spec", "template", "metadata", "labels", tier.Label); got != string(tier.System) {
		t.Errorf("the renewer's tier is %v, so TechnoCore could stop it", got)
	}
	if at(one(t, r, "Deployment"), "spec", "template", "metadata", "annotations") != nil {
		t.Error("a Pod that was never replaced says that it was")
	}
}

// Every Deployment says how many copies it has, 0 included.
func TestCopies(t *testing.T) {
	for copies := range 2 {
		for name, stream := range map[string][]byte{
			"entrance": must(t)(RenderEntrance(EntranceConfig{Image: entranceImage, Copies: copies})),
			"renewer":  must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: copies})),
		} {
			got := at(one(t, objects(t, stream), "Deployment"), "spec", "replicas")
			if got == nil || number(got) != int64(copies) {
				t.Errorf("%s: it says %v copies, not %d", name, got, copies)
			}
		}
	}
}

// A Pod is found by its labels, and is replaced in the way that its part needs:
// the entrance without a gap, the renewer without two at once.
func TestTheDeployments(t *testing.T) {
	all := objects(t, must(t)(RenderEntrance(open())))
	entrance, service := one(t, all, "Deployment"), one(t, all, "Service")
	renewer := one(t, objects(t, must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1}))), "Deployment")
	for _, c := range []struct {
		d            object
		name         string
		grace, ready int64
		strategy     map[string]any
	}{
		{entrance, Entrance, 60, 10, map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxSurge": uint64(1), "maxUnavailable": uint64(0)}}},
		{renewer, Renewer, 90, -1, map[string]any{"type": "Recreate"}},
	} {
		if got := at(c.d, "spec", "selector", "matchLabels"); !reflect.DeepEqual(got, map[string]any{"app.kubernetes.io/name": c.name}) ||
			at(c.d, "spec", "template", "metadata", "labels", "app.kubernetes.io/name") != c.name {
			t.Errorf("%s looks after the Pods %v", c.name, got)
		}
		if got := at(c.d, "spec", "strategy"); !reflect.DeepEqual(got, c.strategy) {
			t.Errorf("%s is replaced by %v", c.name, got)
		}
		if grace, ready := number(at(c.d, "spec", "template", "spec", "terminationGracePeriodSeconds")), number(at(c.d, "spec", "minReadySeconds")); grace != c.grace || ready != c.ready {
			t.Errorf("%s gets %d seconds to end, and must be ready for %d", c.name, grace, ready)
		}
	}
	if got := at(service, "spec", "selector"); !reflect.DeepEqual(got, map[string]any{"app.kubernetes.io/name": Entrance}) {
		t.Errorf("the Service leads to %v", got)
	}
	// The cheaper network has no IPv6.
	if at(service, "spec", "ipFamilyPolicy") != "SingleStack" || !reflect.DeepEqual(at(service, "spec", "ipFamilies"), []any{"IPv4"}) {
		t.Errorf("the Service has the addresses %v, %v", at(service, "spec", "ipFamilyPolicy"), at(service, "spec", "ipFamilies"))
	}
}

// Without an address there is no load balancer, and nothing that only one with
// a balancer may have: Kubernetes refuses that, and the balancer would stay.
func TestTheLoadBalancer(t *testing.T) {
	s := one(t, objects(t, must(t)(RenderEntrance(open()))), "Service")
	for _, c := range []struct {
		want any
		path []any
	}{
		{"LoadBalancer", []any{"spec", "type"}},
		{"networking.gke.io/l4-regional-external", []any{"spec", "loadBalancerClass"}},
		{"198.18.0.7", []any{"spec", "loadBalancerIP"}},
		{"Local", []any{"spec", "externalTrafficPolicy"}},
		{"Standard", []any{"metadata", "annotations", "cloud.google.com/network-tier"}},
		{"farcast-public-abc", []any{"metadata", "annotations", "networking.gke.io/load-balancer-ip-addresses"}},
	} {
		if got := at(s, c.path...); got != c.want {
			t.Errorf("%v is %v, not %v", c.path, got, c.want)
		}
	}

	closed := one(t, objects(t, must(t)(RenderEntrance(EntranceConfig{Image: entranceImage}))), "Service")
	if at(closed, "spec", "type") != "ClusterIP" {
		t.Errorf("without an address the type is %v", at(closed, "spec", "type"))
	}
	for _, path := range [][]any{{"metadata", "annotations"}, {"spec", "loadBalancerClass"}, {"spec", "loadBalancerIP"}, {"spec", "externalTrafficPolicy"}} {
		if got := at(closed, path...); got != nil {
			t.Errorf("without an address %v is still %v", path, got)
		}
	}
	for _, s := range []object{s, closed} {
		ports := map[any]any{}
		for i := range 2 {
			ports[number(at(s, "spec", "ports", i, "port"))] = at(s, "spec", "ports", i, "targetPort")
		}
		if !maps.Equal(ports, map[any]any{int64(443): "visitors", int64(80): "visitors-plain"}) || at(s, "spec", "ports", 2) != nil {
			t.Errorf("the ports are %v", at(s, "spec", "ports"))
		}
	}
}

// reaches is one rule of a policy in one line.
func reaches(t *testing.T, rule any, side string) (line string) {
	t.Helper()
	for i := 0; at(rule, side, i) != nil; i++ {
		peer := at(rule, side, i)
		for _, k := range []string{"namespaceSelector", "podSelector"} {
			labels, _ := at(peer, k, "matchLabels").(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(labels)) {
				line += k[:3] + " " + name + "=" + labels[name].(string) + " "
			}
		}
		if cidr, ok := at(peer, "ipBlock", "cidr").(string); ok {
			line += cidr + " "
		}
		line += "| "
	}
	if at(rule, side) == nil {
		line = "anybody "
	}
	for i := 0; at(rule, "ports", i) != nil; i++ {
		port := number(at(rule, "ports", i, "port"))
		if port <= 0 {
			t.Fatalf("a rule without a port number: %v", rule)
		}
		line += fmt.Sprintf("%v %d ", at(rule, "ports", i, "protocol"), port)
	}
	return strings.TrimSpace(line)
}

func rules(t *testing.T, policy object, way, side string) (lines []string) {
	t.Helper()
	for i := 0; at(policy, "spec", way, i) != nil; i++ {
		lines = append(lines, reaches(t, at(policy, "spec", way, i), side))
	}
	return lines
}

const dns = "nam kubernetes.io/metadata.name=kube-system | 169.254.20.10/32 | UDP 53 TCP 53"

// Who may reach each part, and what each may reach: the whole of it, so that a
// new way in or out changes this test.
func TestThePolicies(t *testing.T) {
	entrance := one(t, objects(t, must(t)(RenderEntrance(open()))), "NetworkPolicy")
	renewer := one(t, objects(t, must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1}))), "NetworkPolicy")
	for _, c := range []struct {
		name      string
		policy    object
		in, out   []string
		selecting string
	}{
		{"entrance", entrance, []string{
			"anybody TCP 8443 TCP 8080",
			"nam kubernetes.io/metadata.name=farcast-system pod app.kubernetes.io/name=technocore | TCP 10446 TCP 10447",
		}, []string{
			dns,
			"nam app.kubernetes.io/managed-by=farcast pod farcast.sofmon.com/door=true | TCP 10443",
		}, Entrance},
		{"renewer", renewer, nil, []string{
			dns,
			"nam kubernetes.io/metadata.name=farcast-system pod app.kubernetes.io/name=fatline | TCP 3128",
			"10.0.0.0/8 | 172.16.0.0/12 | 192.168.0.0/16 | TCP 443",
		}, Renewer},
	} {
		if got := rules(t, c.policy, "ingress", "from"); !slices.Equal(got, c.in) {
			t.Errorf("%s: it lets in\n%s", c.name, strings.Join(got, "\n"))
		}
		if got := rules(t, c.policy, "egress", "to"); !slices.Equal(got, c.out) {
			t.Errorf("%s: it lets out\n%s", c.name, strings.Join(got, "\n"))
		}
		types, _ := at(c.policy, "spec", "policyTypes").([]any)
		if !slices.Equal(types, []any{"Ingress", "Egress"}) {
			t.Errorf("%s: the policy holds %v, so a side is open", c.name, types)
		}
		if at(c.policy, "spec", "podSelector", "matchLabels", "app.kubernetes.io/name") != c.selecting {
			t.Errorf("%s: the policy holds %v", c.name, at(c.policy, "spec", "podSelector"))
		}
	}
	if lease.LeasePort != 10446 || lease.MeterPort != 10447 || translate.DoorPort != 10443 || tcdeploy.DefaultName != "technocore" {
		t.Error("a port or a name that the policies state has changed")
	}
}

// No part gets more than it needs from its Pod.
func TestThePods(t *testing.T) {
	entrance := at(one(t, objects(t, must(t)(RenderEntrance(open()))), "Deployment"), "spec", "template", "spec")
	renewer := at(one(t, objects(t, must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1}))), "Deployment"), "spec", "template", "spec")
	if at(entrance, "automountServiceAccountToken") != false || at(entrance, "serviceAccountName") != nil {
		t.Error("the visitors' entrance gets a token for the cluster")
	}
	if at(renewer, "automountServiceAccountToken") != true || at(renewer, "serviceAccountName") != Renewer {
		t.Error("the renewer has no identity in the cluster")
	}
	containers := map[string]any{EntranceContainer: at(entrance, "containers", 0), MeterContainer: at(entrance, "containers", 1), RenewerContainer: at(renewer, "containers", 0)}
	if at(entrance, "containers", 2) != nil || at(renewer, "containers", 1) != nil {
		t.Error("there is a container that this test does not know")
	}
	size := map[string][4]string{
		"entrance": {"50m", "64Mi", "256Mi"}, "meter": {"10m", "20Mi", "48Mi"}, "renewer": {"50m", "64Mi", "64Mi"},
	}
	for name, c := range containers {
		if at(c, "name") != name {
			t.Errorf("the container %v is not %s", at(c, "name"), name)
		}
		s := at(c, "securityContext")
		if at(s, "allowPrivilegeEscalation") != false || at(s, "readOnlyRootFilesystem") != true || at(s, "capabilities", "drop", 0) != "ALL" {
			t.Errorf("%s: it may do too much: %v", name, s)
		}
		got := [4]string{}
		got[0], _ = at(c, "resources", "requests", "cpu").(string)
		got[1], _ = at(c, "resources", "requests", "memory").(string)
		got[2], _ = at(c, "resources", "limits", "memory").(string)
		if got != size[name] {
			t.Errorf("%s: its sizes are %v", name, got)
		}
		// Every folder it is told of is there, and no other.
		var told, there []string
		for i := 0; at(c, "args", i) != nil; i++ {
			if _, value, ok := strings.Cut(at(c, "args", i).(string), "=/"); ok {
				told = append(told, "/"+value)
			}
		}
		for i := 0; at(c, "volumeMounts", i) != nil; i++ {
			m := at(c, "volumeMounts", i)
			if at(m, "readOnly") != true || at(m, "subPath") != nil {
				t.Errorf("%s: %v is not read only, or would never change", name, m)
			}
			there = append(there, at(m, "mountPath").(string))
		}
		slices.Sort(told)
		slices.Sort(there)
		if len(told) == 0 || !slices.Equal(told, there) {
			t.Errorf("%s reads %v and finds %v", name, told, there)
		}
	}
	for name, pod := range map[string]any{"entrance": entrance, "renewer": renewer} {
		if s := at(pod, "securityContext"); at(s, "runAsNonRoot") != true || number(at(s, "fsGroup")) != 65532 || at(s, "seccompProfile", "type") != "RuntimeDefault" {
			t.Errorf("%s: %v", name, s)
		}
	}

	// Which Secret each container sees.
	secrets := func(pod, container any) (names []any) {
		for i := 0; at(container, "volumeMounts", i) != nil; i++ {
			for j := 0; at(pod, "volumes", j) != nil; j++ {
				if v := at(pod, "volumes", j); at(v, "name") == at(container, "volumeMounts", i, "name") {
					if name := at(v, "secret", "secretName"); name != nil {
						names = append(names, name)
						if number(at(v, "secret", "defaultMode")) != 0o440 {
							t.Errorf("%v has the mode %v", name, at(v, "secret", "defaultMode"))
						}
					} else if at(v, "configMap", "name") != routes.ConfigMapName {
						t.Errorf("a volume that this test does not know: %v", v)
					}
				}
			}
		}
		return names
	}
	for name, c := range map[string]struct {
		pod  any
		want []any
	}{
		"entrance": {entrance, []any{EntranceLeaseSecret}},
		"meter":    {entrance, []any{MeterLeaseSecret}},
		"renewer":  {renewer, []any{AccountSecret, EgressSecret}},
	} {
		if got := secrets(c.pod, containers[name]); !slices.Equal(got, c.want) {
			t.Errorf("%s sees %v, not %v", name, got, c.want)
		}
	}
}

// The renewer may read and change what it must, each by its name, and nothing
// else.
func TestTheRenewersRights(t *testing.T) {
	system := objects(t, must(t)(RenderRenewer(RenewerConfig{Image: renewerImage, Copies: 1})))
	application := objects(t, must(t)(RenderCertificate("shop", "web", "store")))
	for _, c := range []struct {
		all                       []object
		namespace, resource, name string
	}{
		{system, "farcast-system", "configmaps", "farcast-certificates"},
		{application, "shop", "secrets", "farcast-certificate-web"},
	} {
		role, binding := one(t, c.all, "Role"), one(t, c.all, "RoleBinding")
		rule := at(role, "rules", 0)
		if at(role, "rules", 1) != nil || !slices.Equal(at(rule, "resources").([]any), []any{c.resource}) ||
			!slices.Equal(at(rule, "resourceNames").([]any), []any{c.name}) || !slices.Equal(at(rule, "verbs").([]any), []any{"get", "patch"}) {
			t.Errorf("in %s it may %v", c.namespace, at(role, "rules"))
		}
		if at(role, "metadata", "namespace") != c.namespace || at(binding, "metadata", "namespace") != c.namespace {
			t.Errorf("the right to %s is in %v", c.name, at(role, "metadata", "namespace"))
		}
		if at(binding, "roleRef", "kind") != "Role" || at(binding, "roleRef", "name") != at(role, "metadata", "name") || at(binding, "subjects", 1) != nil ||
			at(binding, "subjects", 0, "kind") != "ServiceAccount" || at(binding, "subjects", 0, "name") != Renewer || at(binding, "subjects", 0, "namespace") != "farcast-system" {
			t.Errorf("the right to %s goes to %v", c.name, at(binding, "subjects"))
		}
	}
	if renewer.SecretPrefix+"web" != "farcast-certificate-web" || routes.CertificatesConfigMap != "farcast-certificates" {
		t.Error("the renewer looks for another object than it has a right to")
	}
	if got := at(one(t, application, "Secret"), "data"); got != nil {
		t.Errorf("the certificate Secret holds %v, and applying it again would erase the certificate", got)
	}
}

// files is what Kubernetes puts into the folder where a Secret is mounted.
func files(t *testing.T, secret object) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for name, value := range at(secret, "data").(map[string]any) {
		raw, err := base64.StdEncoding.DecodeString(value.(string))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = raw
	}
	if at(secret, "stringData") != nil || at(secret, "type") != "Opaque" {
		t.Errorf("%v is not as farcast applies Secrets", at(secret, "metadata", "name"))
	}
	return out
}

func newLeaseKeys(t *testing.T) []byte {
	t.Helper()
	keys, err := NewLeaseKeys()
	if err != nil {
		t.Fatal(err)
	}
	return must(t)(RenderLeaseKeys(keys))
}

// A plan renders the Secrets with fixed texts, and no half of a set is rendered.
func TestLeaseKeysThatAreGiven(t *testing.T) {
	fixed := func(name string) KeyPair {
		return KeyPair{Certificate: []byte(name + " certificate"), Key: []byte(name + " key")}
	}
	keys := LeaseKeys{TechnoCore: fixed("technocore"), Entrance: fixed("entrance"), Meter: fixed("meter")}
	stream := must(t)(RenderLeaseKeys(keys))
	if !bytes.Equal(stream, must(t)(RenderLeaseKeys(keys))) {
		t.Error("the same keys give two streams")
	}
	if got := files(t, objects(t, stream)[1]); string(got["tls.key"]) != "entrance key" || string(got["technocore.crt"]) != "technocore certificate" {
		t.Errorf("the entrance gets %q", got)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x"} {
		if text := fmt.Sprintf(verb, keys) + fmt.Sprintf(verb, &keys); strings.Contains(text, "entrance key") || strings.Contains(text, "656e7472616e6365206b6579") || strings.Contains(text, "101 110 116") {
			t.Errorf("%s prints a key: %s", verb, text)
		}
	}
	for name, damage := range map[string]func(*LeaseKeys){
		"a certificate": func(k *LeaseKeys) { k.Meter.Certificate = nil }, "a key": func(k *LeaseKeys) { k.TechnoCore.Key = nil },
	} {
		half := keys
		damage(&half)
		if stream, err := RenderLeaseKeys(half); err == nil || stream != nil {
			t.Errorf("without %s: %v", name, err)
		}
	}
}

func TestLeaseKeys(t *testing.T) {
	all := objects(t, newLeaseKeys(t))
	technocore, entrance, meter := files(t, all[0]), files(t, all[1]), files(t, all[2])

	// The kernel reads these four files, and its own test keys have the same.
	dir := t.TempDir()
	leasetest.NewKeys(t).Write(t, dir)
	var want []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		want = append(want, e.Name())
	}
	if got := slices.Sorted(maps.Keys(technocore)); !slices.Equal(got, want) {
		t.Errorf("TechnoCore gets %v, and reads %v", got, want)
	}

	seen := map[string]bool{}
	for name, own := range map[string]map[string][]byte{"technocore": technocore, "entrance": entrance, "meter": meter} {
		if _, err := lease.ParseKeyPair(own["tls.crt"], own["tls.key"]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if seen[string(own["tls.key"])] {
			t.Errorf("%s has the key of another part", name)
		}
		seen[string(own["tls.key"])] = true
	}
	for name, part := range map[string]map[string][]byte{"entrance": entrance, "meter": meter} {
		if !bytes.Equal(technocore[name+".crt"], part["tls.crt"]) || !bytes.Equal(part["technocore.crt"], technocore["tls.crt"]) {
			t.Errorf("TechnoCore and the %s do not know each other", name)
		}
		if got := slices.Sorted(maps.Keys(part)); !slices.Equal(got, []string{"technocore.crt", "tls.crt", "tls.key"}) {
			t.Errorf("the %s gets %v", name, got)
		}
	}
	if again := files(t, objects(t, newLeaseKeys(t))[1]); bytes.Equal(again["tls.key"], entrance["tls.key"]) {
		t.Error("the second set has the keys of the first")
	}
}

func TestTheOtherSecrets(t *testing.T) {
	line, _, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if got := files(t, objects(t, must(t)(RenderLineKey(line)))[0]); len(got) != 1 || !bytes.Equal(got[LineKeyFile], line) {
		t.Errorf("the line's Secret holds %d files", len(got))
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	got := files(t, objects(t, must(t)(RenderAccount(order.Account{Address: account, Key: key})))[0])
	read, err := order.ParseAccount(got[order.AddressFile], got[order.KeyFile])
	if err != nil || read.Address != account || !read.Key.Equal(key) || len(got) != 2 {
		t.Errorf("the renewer cannot read its account: %v", err)
	}

	got = files(t, objects(t, must(t)(RenderEgress("c0ffee")))[0])
	proxy, err := url.Parse(string(got[renewer.ProxyFile]))
	if err != nil || len(got) != 1 {
		t.Fatal(err, len(got))
	}
	if password, _ := proxy.User.Password(); proxy.Scheme != "http" || password != "c0ffee" || proxy.User.Username() != Renewer ||
		proxy.Host != "fatline-egress.farcast-system.svc.cluster.local:3128" {
		t.Errorf("the renewer goes out by %s at %s", proxy.Scheme, proxy.Host)
	}
}

func TestWhatIsRefused(t *testing.T) {
	entrance := func(change func(*EntranceConfig)) error {
		c := open()
		change(&c)
		_, err := RenderEntrance(c)
		return err
	}
	renewer := func(c RenewerConfig) error { _, err := RenderRenewer(c); return err }
	second := func(_ []byte, err error) error { return err }
	for name, err := range map[string]error{
		"no image":             entrance(func(c *EntranceConfig) { c.Image = "" }),
		"a tag":                entrance(func(c *EntranceConfig) { c.Image = "registry.example/x:latest" }),
		"a line in the image":  entrance(func(c *EntranceConfig) { c.Image = "registry.example/x\n          command: [sh]" + digest }),
		"two entrances":        entrance(func(c *EntranceConfig) { c.Copies = 2 }),
		"no number":            entrance(func(c *EntranceConfig) { c.Copies = -1 }),
		"replaced backwards":   entrance(func(c *EntranceConfig) { c.Replaced = -1 }),
		"an address, no name":  entrance(func(c *EntranceConfig) { c.AddressName = "" }),
		"a name, no address":   entrance(func(c *EntranceConfig) { c.Address = "" }),
		"a private address":    entrance(func(c *EntranceConfig) { c.Address = "10.0.0.1" }),
		"IPv6":                 entrance(func(c *EntranceConfig) { c.Address = "2001:db8::1" }),
		"a quote in the name":  entrance(func(c *EntranceConfig) { c.AddressName = `x"` }),
		"the renewer's tag":    renewer(RenewerConfig{Image: "registry.example/x:latest"}),
		"two renewers":         renewer(RenewerConfig{Image: renewerImage, Copies: 2}),
		"a system namespace":   second(RenderCertificate("farcast-system", "web", "store")),
		"a name with a line":   second(RenderCertificate("shop", "web\n", "store")),
		"too long a name":      second(RenderCertificate("shop", strings.Repeat("a", translate.MaxPublishedName+1), "store")),
		"no credential":        second(RenderEgress("")),
		"a line key":           second(RenderLineKey([]byte("not a key"))),
		"an account elsewhere": second(RenderAccount(order.Account{Address: "https://ca.example/account/1"})),
		"an account, no key":   second(RenderAccount(order.Account{Address: account})),
	} {
		if err == nil {
			t.Errorf("%s is accepted", name)
		} else if strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: the error has two lines: %v", name, err)
		}
	}
}
