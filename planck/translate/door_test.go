package translate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
)

// doorImage stands for an image that does not exist yet.
const doorImage = "reg/system/concourse-door" + digest

// published renders sampleConfig with web published, and returns its Pod's
// spec and its two containers by position.
func published(t *testing.T) (docs []map[string]any, pod, app, door map[string]any) {
	t.Helper()
	c := sampleConfig()
	c.Doors = map[string]Door{"web": {Image: doorImage}}
	_, docs = render(t, c)
	pod = at(t, pick(t, docs, "Deployment", "web"), "spec", "template", "spec").(map[string]any)
	containers := pod["containers"].([]any)
	if len(containers) != 2 {
		t.Fatalf("a published application has %d containers, want 2", len(containers))
	}
	return docs, pod, containers[0].(map[string]any), containers[1].(map[string]any)
}

// As a Kubernetes native sidecar (an init container that restarts) the door
// would be missed by the kernel's cost and by its rule that a Pod of two
// containers is never resized.
func TestTheDoorIsASecondOrdinaryContainer(t *testing.T) {
	_, pod, app, door := published(t)
	if _, ok := pod["initContainers"]; ok {
		t.Error("the Pod has init containers")
	}
	if app["name"] != "web" || door["name"] != DoorContainer {
		t.Errorf("containers are %v and %v, want web and then %s", app["name"], door["name"], DoorContainer)
	}
	if door["image"] != doorImage {
		t.Errorf("the door's image is %v", door["image"])
	}
	const args = "[serve --listen=:10443 --application-port=8080 --certificate=/var/run/farcast/certificate " +
		"--key=/var/run/farcast/door-key --rules=/etc/farcast/door]"
	if got := fmt.Sprint(door["args"]); got != args {
		t.Errorf("args = %s, want %s", got, args)
	}
	if got := fmt.Sprint(door["ports"]); got != "[map[containerPort:10443 name:farcast-door]]" {
		t.Errorf("ports = %s", got)
	}
}

// The door is on the open internet's side. Whoever takes it over must find the
// site's key there and nothing that opens storage, egress or the cluster.
func TestTheDoorIsGivenNoCredential(t *testing.T) {
	_, pod, _, door := published(t)
	if _, ok := door["envFrom"]; ok {
		t.Error("the door reads a whole ConfigMap or Secret into its environment")
	}
	if got := fmt.Sprint(door["env"]); got != "[map[name:FARCAST_POD_IP valueFrom:map[fieldRef:map[fieldPath:status.podIP]]]]" {
		t.Errorf("env = %s, want the Pod's own address and nothing else", got)
	}
	// By value and by way: the egress Secret and the application's ConfigMap
	// are neither named by the door nor mounted into the Pod.
	reach := fmt.Sprint(door, pod["volumes"])
	for _, forbidden := range []string{"web-egress", "configMapRef", "secretRef", "secretKeyRef", "configMapKeyRef", "serviceAccountToken", "projected"} {
		if strings.Contains(reach, forbidden) {
			t.Errorf("the door can reach %q: %s", forbidden, reach)
		}
	}
	if pod["automountServiceAccountToken"] != false {
		t.Error("the Pod is given a Kubernetes token")
	}
	if _, ok := pod["serviceAccountName"]; ok {
		t.Error("the Pod is given a ServiceAccount")
	}
}

// The certificate, the door's key and its rules are the door's alone. All
// three are mounted by names no application chose, and read-only.
func TestOnlyTheDoorMountsTheKeys(t *testing.T) {
	_, pod, app, door := published(t)
	for _, key := range []string{"volumeMounts", "volumeDevices", "env"} {
		if v, ok := app[key]; ok {
			t.Errorf("the application's container has %s: %v", key, v)
		}
	}
	if strings.Contains(fmt.Sprint(app), "FARCAST_POD_IP") {
		t.Error("the application is given FARCAST_POD_IP")
	}

	sources := map[string]string{}
	for _, v := range pod["volumes"].([]any) {
		m := v.(map[string]any)
		name := m["name"].(string)
		delete(m, "name")
		sources[name] = fmt.Sprint(m)
	}
	// Readable by every user: the door is not root, and the Pod has no fsGroup.
	want := map[string]string{
		"/var/run/farcast/certificate": fmt.Sprintf("map[secret:map[defaultMode:%d secretName:farcast-certificate-web]]", 0o444),
		"/var/run/farcast/door-key":    fmt.Sprintf("map[secret:map[defaultMode:%d secretName:farcast-door-key-web]]", 0o444),
		"/etc/farcast/door":            "map[configMap:map[name:farcast-door-web]]",
	}
	mounts := door["volumeMounts"].([]any)
	if len(mounts) != len(want) || len(sources) != len(want) {
		t.Errorf("%d mounts of %d volumes, want %d of each", len(mounts), len(sources), len(want))
	}
	for _, m := range mounts {
		m := m.(map[string]any)
		path := m["mountPath"].(string)
		if got := sources[m["name"].(string)]; got != want[path] {
			t.Errorf("%s holds %s, want %s", path, got, want[path])
		}
		if m["readOnly"] != true {
			t.Errorf("%s is not mounted read-only", path)
		}
	}
}

// Publishing changes the Pod's security for the door alone. An fsGroup, or a
// user on the Pod, would change what the application's container runs as.
func TestTheDoorIsHardenedAndTheApplicationIsLeftAlone(t *testing.T) {
	docs, pod, app, door := published(t)
	plain := at(t, pick(t, docs, "Deployment", "api"), "spec", "template", "spec").(map[string]any)
	plainApp := plain["containers"].([]any)[0].(map[string]any)

	if got := fmt.Sprint(pod["securityContext"]); got != fmt.Sprint(plain["securityContext"]) || strings.Contains(got, "fsGroup") {
		t.Errorf("the Pod's securityContext is %s, want what an unpublished one has", got)
	}
	if got, want := fmt.Sprint(app["securityContext"]), fmt.Sprint(plainApp["securityContext"]); got != want {
		t.Errorf("the application's securityContext is %s, want %s", got, want)
	}
	const want = "map[allowPrivilegeEscalation:false capabilities:map[drop:[ALL]] readOnlyRootFilesystem:true " +
		"runAsGroup:65532 runAsNonRoot:true runAsUser:65532]"
	if got := fmt.Sprint(door["securityContext"]); got != want {
		t.Errorf("the door's securityContext is %s, want %s", got, want)
	}
}

// Only the door has a readiness check, and nothing has another probe: an
// application that serves nothing would never become ready.
func TestOnlyTheDoorIsProbed(t *testing.T) {
	docs, _, app, door := published(t)
	const want = "map[exec:map[command:[/concourse-door ready]] failureThreshold:3 periodSeconds:5 timeoutSeconds:3]"
	if got := fmt.Sprint(door["readinessProbe"]); got != want {
		t.Errorf("readinessProbe = %s, want %s", got, want)
	}
	for _, probe := range []string{"readinessProbe", "livenessProbe", "startupProbe"} {
		if _, ok := app[probe]; ok {
			t.Errorf("the application has a %s", probe)
		}
		if _, ok := door[probe]; ok && probe != "readinessProbe" {
			t.Errorf("the door has a %s", probe)
		}
		if strings.Contains(fmt.Sprint(pick(t, docs, "Deployment", "api")), probe) {
			t.Errorf("an unpublished application has a %s", probe)
		}
	}
}

// The door is told to stop first and the application several seconds later,
// and Kubernetes waits for both.
func TestTheDoorStopsBeforeTheApplication(t *testing.T) {
	_, pod, app, door := published(t)
	for _, tc := range []struct {
		container map[string]any
		want      string
	}{{app, "map[preStop:map[sleep:map[seconds:20]]]"}, {door, "map[preStop:map[sleep:map[seconds:5]]]"}} {
		if got := fmt.Sprint(tc.container["lifecycle"]); got != tc.want {
			t.Errorf("%v: lifecycle = %s, want %s", tc.container["name"], got, tc.want)
		}
	}
	if got := fmt.Sprint(pod["terminationGracePeriodSeconds"]); got != "45" {
		t.Errorf("terminationGracePeriodSeconds = %s, want 45", got)
	}
	if doorStopSeconds >= appStopSeconds || appStopSeconds >= stopGraceSeconds {
		t.Error("the waits are in the wrong order")
	}
}

// Autopilot admits and bills by requests, and a container without them gets
// the platform's own, larger ones.
func TestEveryContainerHasRequests(t *testing.T) {
	docs, _, _, door := published(t)
	n := 0
	for _, d := range docs {
		if d["kind"] != "Deployment" {
			continue
		}
		for _, c := range at(t, d, "spec", "template", "spec", "containers").([]any) {
			requests := at(t, c.(map[string]any), "resources", "requests").(map[string]any)
			if requests["cpu"] == nil || requests["memory"] == nil {
				t.Errorf("container %v requests %v", c.(map[string]any)["name"], requests)
			}
			n++
		}
	}
	if n != 3 {
		t.Errorf("checked %d containers, want 3", n)
	}
	const want = "map[limits:map[memory:128Mi] requests:map[cpu:25m memory:64Mi]]"
	if got := fmt.Sprint(door["resources"]); got != want {
		t.Errorf("the door's resources are %s, want %s", got, want)
	}
}

// Only the application that is published changes, and its Service leads to the
// door as well. The application's own policy does not change: the visitors'
// entrance gets in by a policy of its own.
func TestADoorChangesOneApplicationOnly(t *testing.T) {
	before, _ := render(t, sampleConfig())
	c := sampleConfig()
	c.Doors = map[string]Door{"web": {Image: doorImage}}
	after, docs := render(t, c)

	was, is := strings.Split(before, "\n---\n"), strings.Split(after, "\n---\n")
	if len(was) != len(is) {
		t.Fatalf("a door makes %d documents of %d", len(is), len(was))
	}
	for i, d := range docs {
		kind, name := d["kind"], at(t, d, "metadata", "name")
		changed := name == "web" && (kind == "Deployment" || kind == "Service")
		if (was[i] != is[i]) != changed {
			t.Errorf("%v %v: changed is %t, want %t", kind, name, was[i] != is[i], changed)
		}
	}

	const want = "[map[name:http port:8080 targetPort:http] map[name:farcast-door port:10443 targetPort:farcast-door]]"
	service := pick(t, docs, "Service", "web")
	if got := fmt.Sprint(at(t, service, "spec", "ports")); got != want {
		t.Errorf("ports = %s, want %s", got, want)
	}
	if got := fmt.Sprint(at(t, service, "spec", "selector")); got != "map[app.kubernetes.io/name:web]" {
		t.Errorf("selector = %s", got)
	}

	// Neither gets a public address. The comments say which door is whose:
	// FatLine is the operator's, and visitors come in through Concourse.
	for i, d := range docs {
		if d["kind"] != "Service" {
			continue
		}
		name := at(t, d, "metadata", "name")
		if got := at(t, d, "spec", "type"); got != "ClusterIP" {
			t.Errorf("%v: type = %v, want ClusterIP", name, got)
		}
		if concourse, fatline := strings.Contains(is[i], "Concourse"), strings.Contains(is[i], "FatLine"); concourse != (name == "web") || fatline == concourse {
			t.Errorf("%v: its Service names Concourse %t and FatLine %t", name, concourse, fatline)
		}
	}
}

func TestADoorThatCannotWorkIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		app  string
		door Door
		says string
	}{
		"an unknown app":      {"worker", Door{Image: doorImage}, `"worker" is published`},
		"no image":            {"web", Door{}, "digest-pinned"},
		"a number below zero": {"web", Door{Image: doorImage, Replaced: -1}, "-1 times"},
		"a floating image":    {"web", Door{Image: "reg/system/concourse-door:latest"}, "digest-pinned"},
		"a short digest":      {"web", Door{Image: "reg/system/concourse-door@sha256:abc"}, "digest-pinned"},
		// YAML would read the image without its digest, which is then a comment.
		"a digest in a comment": {"web", Door{Image: "reg/system/concourse-door #" + digest}, "the character ' '"},
	} {
		c := sampleConfig()
		c.Doors = map[string]Door{tc.app: tc.door}
		if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error that says %q", name, err, tc.says)
		}
	}
}

// Names of 50 characters fill a Service's 63 exactly, and one more is refused
// before anything is rendered. An application that is not published may still
// have all 63.
func TestTheNamesOfAPublishedApplicationFit(t *testing.T) {
	// The route record refuses a longer name too, so the two must agree.
	if got := [2]int{MaxPublishedName, routes.MaxApplicationName}; got != [2]int{50, 50} {
		t.Fatalf("MaxPublishedName = %d and the route record allows %d, want 50", MaxPublishedName, routes.MaxApplicationName)
	}
	every := map[string]func(app string) ([]byte, error){
		"Render": func(app string) ([]byte, error) {
			c := oneApp()
			c.Manifest.Apps[0].Name = app
			c.Images[app], c.Credentials[app], c.Storage[app] = c.Images["api"], "credential", c.Storage["api"]
			c.Doors = map[string]Door{app: {Image: doorImage}}
			return Render(c)
		},
		"RenderWorkload": func(app string) ([]byte, error) {
			w := sampleWorkload()
			w.App, w.Door = app, &Door{Image: doorImage}
			return RenderWorkload(w)
		},
		"RenderDoorService": func(app string) ([]byte, error) { return RenderDoorService("ns", app, "ns") },
		"RenderEntrancePolicy": func(app string) ([]byte, error) {
			return RenderEntrancePolicy(EntrancePolicy{Namespace: "ns", App: app, Deployment: "ns", Origin: origin})
		},
		"RenderCertificateSecret": func(app string) ([]byte, error) { return RenderCertificateSecret("ns", app, "ns") },
		"RenderDoorKeySecret":     func(app string) ([]byte, error) { return RenderDoorKeySecret("ns", app, "ns", testDoorKey(t)) },
		"RenderDoorRules":         func(app string) ([]byte, error) { return RenderDoorRules("ns", app, "ns", testRules(t), "") },
	}
	longest, tooLong := strings.Repeat("a", 50), strings.Repeat("a", 51)
	for name, render := range every {
		out, err := render(longest)
		if err != nil {
			t.Errorf("%s refuses a name of 50 characters: %v", name, err)
			continue
		}
		for _, d := range documents(t, out) {
			object := at(t, d, "metadata", "name").(string)
			limit := 253
			if d["kind"] == "Service" || d["kind"] == "Namespace" {
				limit = 63
			}
			if len(object) > limit {
				t.Errorf("%s: %v %s has %d characters, and Kubernetes allows %d", name, d["kind"], object, len(object), limit)
			}
			for k, v := range labels(t, at(t, d, "metadata", "labels")) {
				if len(v) > 63 {
					t.Errorf("%s: label %s has %d characters", name, k, len(v))
				}
			}
		}
		if out, err := render(tooLong); out != nil || err == nil || !strings.Contains(err.Error(), "at most 50") {
			t.Errorf("%s of a name of 51 characters: %v, want an error that says at most 50", name, err)
		}
	}
	if _, err := NamesOfPublished(tooLong); err == nil {
		t.Error("NamesOfPublished accepts a name of 51 characters")
	}
	// Port names have a limit of their own, 15 characters.
	if len(DoorPortName) > 15 {
		t.Errorf("%s has %d characters; a port's name may have 15", DoorPortName, len(DoorPortName))
	}

	w := sampleWorkload()
	w.App = strings.Repeat("a", 63)
	if _, err := RenderWorkload(w); err != nil {
		t.Errorf("an unpublished application with a name of 63 characters is refused: %v", err)
	}
}

func TestNamesOfPublished(t *testing.T) {
	got, err := NamesOfPublished("web")
	want := PublishedNames{
		CertificateSecret: "farcast-certificate-web",
		DoorKeySecret:     "farcast-door-key-web",
		DoorConfigMap:     "farcast-door-web",
		DoorService:       "farcast-door-web",
		EntrancePolicy:    "farcast-door-web",
	}
	if err != nil || got != want {
		t.Errorf("NamesOfPublished = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "Web", "farcast-web"} {
		if _, err := NamesOfPublished(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// The second Service lists Pods that are not ready, which is the only time it
// is used, and has no address, so DNS names each Pod.
func TestTheSecondServiceListsPodsThatAreNotReady(t *testing.T) {
	out, err := RenderDoorService("my-platform", "web", "my-platform")
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, out)
	service := pick(t, docs, "Service", "farcast-door-web")
	const want = "map[clusterIP:None ports:[map[name:farcast-door port:10443 targetPort:farcast-door]] " +
		"publishNotReadyAddresses:true selector:map[app.kubernetes.io/name:web] type:ClusterIP]"
	if got := fmt.Sprint(at(t, service, "spec")); len(docs) != 1 || got != want {
		t.Errorf("%d documents, spec\n%s\nwant\n%s", len(docs), got, want)
	}
	if at(t, service, "metadata", "namespace") != "my-platform" {
		t.Error("the Service is in another namespace")
	}
}

// The policy is the cluster's own answer to a different repository under the
// same name: it opens one port of one application, of one origin, to one
// workload of one namespace.
func TestThePolicyAdmitsTheEntranceToTheDoorAndNothingElse(t *testing.T) {
	p := EntrancePolicy{Namespace: "my-platform", App: "web", Deployment: "my-platform", Origin: origin}
	out, err := RenderEntrancePolicy(p)
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, out)
	policy := pick(t, docs, "NetworkPolicy", "farcast-door-web")
	selector := "podSelector:map[matchLabels:map[app.kubernetes.io/name:web farcast.sofmon.com/origin:" + origin + "]]"
	// One source, whose two selectors must both hold. As two sources they
	// would admit every Pod of farcast-system.
	want := "map[ingress:[map[from:[map[namespaceSelector:map[matchLabels:map[kubernetes.io/metadata.name:farcast-system]] " +
		"podSelector:map[matchLabels:map[app.kubernetes.io/name:concourse-entrance]]]] " +
		"ports:[map[port:10443 protocol:TCP]]]] " + selector + " policyTypes:[Ingress]]"
	if got := fmt.Sprint(at(t, policy, "spec")); len(docs) != 1 || got != want {
		t.Errorf("%d documents, spec\n%s\nwant\n%s", len(docs), got, want)
	}

	// Closed, the same Pods admit nobody by it. The key is left out: an empty
	// list moved the object's generation at every apply (ADR 0023 M2.7).
	p.Closed = true
	if out, err = RenderEntrancePolicy(p); err != nil {
		t.Fatal(err)
	}
	closed := pick(t, documents(t, out), "NetworkPolicy", "farcast-door-web")
	if has(closed, "spec", "ingress") {
		t.Error("a closed policy has an ingress key")
	}
	if got, want := fmt.Sprint(at(t, closed, "spec")), "map["+selector+" policyTypes:[Ingress]]"; got != want {
		t.Errorf("closed, spec\n%s\nwant\n%s", got, want)
	}

	p.Origin = ""
	if out, err := RenderEntrancePolicy(p); out != nil || err == nil {
		t.Error("a policy without an origin was rendered; it would admit the entrance to any repository's Pods")
	}
}

// The policy selects the Pods this package renders, and no Pod of the same
// name from another repository.
func TestThePolicySelectsThePublishedPodsByOrigin(t *testing.T) {
	out, err := RenderEntrancePolicy(EntrancePolicy{
		Namespace: "my-platform", App: "web", Deployment: "my-platform", Origin: origin,
	})
	if err != nil {
		t.Fatal(err)
	}
	selector := labels(t, at(t, documents(t, out)[0], "spec", "podSelector", "matchLabels"))
	selects := func(w Workload) bool {
		_, docs := renderWorkload(t, w)
		pod := labels(t, at(t, docs[0], "spec", "template", "metadata", "labels"))
		for k, v := range selector {
			if pod[k] != v {
				return false
			}
		}
		return true
	}
	w := sampleWorkload()
	if !selects(w) {
		t.Error("the policy does not select the published application's Pods")
	}
	w.Origin = strings.Repeat("b", 52)
	if selects(w) {
		t.Error("the policy selects the same name from another repository")
	}
}

// farcast must own nothing of the certificate's content, or its next apply
// would erase what the renewer wrote.
func TestTheCertificateSecretCarriesNoContent(t *testing.T) {
	out, err := RenderCertificateSecret("my-platform", "web", "my-platform")
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, out)
	secret := pick(t, docs, "Secret", "farcast-certificate-web")
	if len(docs) != 1 || secret["type"] != "Opaque" {
		t.Errorf("%d documents, type %v", len(docs), secret["type"])
	}
	for k := range secret {
		switch k {
		case "apiVersion", "kind", "metadata", "type":
		default:
			t.Errorf("the Secret carries %s", k)
		}
	}
}

func TestThePublishedObjectsRefuseWhatTheyCannotName(t *testing.T) {
	for name, tc := range map[string]struct{ namespace, app, deployment string }{
		"FarCast's namespace": {SystemNamespace, "web", "my-platform"},
		"a managed namespace": {"kube-system", "web", "my-platform"},
		"no namespace":        {"", "web", "my-platform"},
		"a reserved name":     {"my-platform", "farcast-web", "my-platform"},
		"no app":              {"my-platform", "", "my-platform"},
		"no deployment":       {"my-platform", "web", ""},
	} {
		if out, err := RenderDoorService(tc.namespace, tc.app, tc.deployment); out != nil || err == nil {
			t.Errorf("%s: RenderDoorService accepted it", name)
		}
		if out, err := RenderCertificateSecret(tc.namespace, tc.app, tc.deployment); out != nil || err == nil {
			t.Errorf("%s: RenderCertificateSecret accepted it", name)
		}
		if out, err := RenderDoorKeySecret(tc.namespace, tc.app, tc.deployment, testDoorKey(t)); out != nil || err == nil {
			t.Errorf("%s: RenderDoorKeySecret accepted it", name)
		}
		if out, err := RenderDoorRules(tc.namespace, tc.app, tc.deployment, testRules(t), ""); out != nil || err == nil {
			t.Errorf("%s: RenderDoorRules accepted it", name)
		}
		if out, err := RenderEntrancePolicy(EntrancePolicy{
			Namespace: tc.namespace, App: tc.app, Deployment: tc.deployment, Origin: origin,
		}); out != nil || err == nil {
			t.Errorf("%s: RenderEntrancePolicy accepted it", name)
		}
	}
}

// The visitors' entrance may open connections to Pods with this label alone, so
// it is on every Pod with a door and on no other. Neither the label nor the
// number is in the Deployment's selector, which can never change.
func TestAPodWithADoorSaysSo(t *testing.T) {
	c := sampleConfig()
	c.Doors = map[string]Door{"web": {Image: doorImage, Replaced: 12}}
	_, docs := render(t, c)
	for app, want := range map[string]bool{"web": true, "api": false} {
		d := pick(t, docs, "Deployment", app)
		pod := at(t, d, "spec", "template", "metadata").(map[string]any)
		label, marked := labels(t, pod["labels"])["farcast.sofmon.com/door"]
		if marked != want || marked && label != "true" {
			t.Errorf("%s: the label is %q, %v", app, label, marked)
		}
		if notes, ok := pod["annotations"]; ok != want || ok && fmt.Sprint(notes) != "map[farcast.sofmon.com/replaced:12]" {
			t.Errorf("%s: the annotations are %v", app, notes)
		}
		if got := fmt.Sprint(at(t, d, "spec", "selector")); got != "map[matchLabels:map[app.kubernetes.io/name:"+app+"]]" {
			t.Errorf("%s: the selector is %s", app, got)
		}
		if strings.Contains(fmt.Sprint(d["metadata"]), "/door") || strings.Contains(fmt.Sprint(d["metadata"]), "/replaced") {
			t.Errorf("%s: the Deployment itself carries them: %v", app, d["metadata"])
		}
	}
	// 0 is before the first redeploy, and then there is nothing to say.
	docs, _, _, _ = published(t)
	if has(pick(t, docs, "Deployment", "web"), "spec", "template", "metadata", "annotations") {
		t.Error("there is an annotation before the first redeploy")
	}
}

func testDoorKey(t *testing.T) []byte {
	t.Helper()
	key, _, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func testRules(t *testing.T) *doorrules.Rules {
	t.Helper()
	_, public, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return &doorrules.Rules{Version: doorrules.Version, EntranceKeys: []string{public}, Hostnames: []doorrules.Hostname{
		{Hostname: "site.example", Kind: routes.KindPages}, {Hostname: "www.site.example", Kind: routes.KindPages},
	}}
}

// What farcast renders is what the door reads.
func TestTheDoorsKeyAndRules(t *testing.T) {
	key := testDoorKey(t)
	out, err := RenderDoorKeySecret("my-platform", "web", "my-platform", key)
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, out)
	secret := pick(t, docs, "Secret", "farcast-door-key-web")
	if got := secretData(t, docs, "farcast-door-key-web"); len(docs) != 1 || secret["type"] != "Opaque" || len(got) != 1 || got["door.key"] != string(key) {
		t.Errorf("%d documents, type %v, %d keys", len(docs), secret["type"], len(got))
	}
	if stringDataKey.Match(out) {
		t.Error("the Secret has stringData")
	}
	if out, err := RenderDoorKeySecret("my-platform", "web", "my-platform", []byte("no key")); out != nil || err == nil || strings.Contains(err.Error(), "no key") {
		t.Errorf("text for a key: %v", err)
	}

	rules := testRules(t)
	want, err := rules.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"", "12345"} {
		out, err := RenderDoorRules("my-platform", "web", "my-platform", rules, version)
		if err != nil {
			t.Fatal(err)
		}
		docs := documents(t, out)
		m := pick(t, docs, "ConfigMap", "farcast-door-web")
		data := at(t, m, "data").(map[string]any)
		if len(docs) != 1 || len(data) != 1 || data["rules.json"] != string(want) {
			t.Errorf("%d documents, data\n%v\nwant\n%s", len(docs), data, want)
		}
		if _, err := doorrules.Parse([]byte(data["rules.json"].(string))); err != nil {
			t.Error(err)
		}
		if meta := at(t, m, "metadata").(map[string]any); version == "" && meta["resourceVersion"] != nil || version != "" && meta["resourceVersion"] != version {
			t.Errorf("at version %q: %v", version, meta["resourceVersion"])
		}
	}
	if out, err := RenderDoorRules("my-platform", "web", "my-platform", rules, "1\"\n  x: y"); out != nil || err == nil {
		t.Errorf("a version with a line in it: %v", err)
	}
	rules.Hostnames[0].Kind = "blog"
	if out, err := RenderDoorRules("my-platform", "web", "my-platform", rules, ""); out != nil || err == nil {
		t.Errorf("rules that the door would refuse: %v", err)
	}
}
