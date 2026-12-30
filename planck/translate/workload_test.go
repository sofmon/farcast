package translate

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/routes"
)

// documents parses the documents of a rendered stream.
func documents(t *testing.T, stream []byte) []map[string]any {
	t.Helper()
	var docs []map[string]any
	for _, d := range strings.Split(string(stream), "\n---\n") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(d), &m); err != nil {
			t.Fatalf("rendered document is not valid YAML: %v\n%s", err, d)
		}
		docs = append(docs, m)
	}
	return docs
}

// sampleWorkload is sampleConfig's web, as publish or redeploy would describe
// it: with no number of copies.
func sampleWorkload() Workload {
	return Workload{
		Namespace: "my-platform", Deployment: "my-platform", App: "web",
		Image: "reg/app/my-platform/web" + digest, Origin: origin,
	}
}

func renderWorkload(t *testing.T, w Workload) (string, []map[string]any) {
	t.Helper()
	out, err := RenderWorkload(w)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), documents(t, out)
}

// has reports whether doc has a value at path, without failing.
func has(doc map[string]any, path ...string) bool {
	var cur any = doc
	for _, k := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		if cur, ok = m[k]; !ok {
			return false
		}
	}
	return true
}

// The label is what the policy of a published application selects by, so it
// must be on the Pods. It must be nowhere else: a Deployment's selector can
// never change once it exists, so an application that moved to another
// repository could not be deployed at all, and a Service that selected by it
// would lead nowhere while the Pods are replaced.
func TestTheOriginLabelIsOnThePodTemplateOnly(t *testing.T) {
	c := sampleConfig()
	c.Doors = map[string]Door{"web": {Image: doorImage}}
	_, docs := render(t, c)
	service, err := RenderDoorService("my-platform", "web", "my-platform")
	if err != nil {
		t.Fatal(err)
	}
	docs = append(docs, documents(t, service)...)

	pods := 0
	for _, d := range docs {
		if d["kind"] == "Deployment" {
			template := at(t, d, "spec", "template", "metadata", "labels").(map[string]any)
			if template[routes.OriginLabel] != origin {
				t.Errorf("%v: the Pod template's origin is %v, want %s", at(t, d, "metadata", "name"), template[routes.OriginLabel], origin)
			}
			delete(template, routes.OriginLabel)
			pods++
		}
		if rest := fmt.Sprint(d); strings.Contains(rest, routes.OriginLabel) || strings.Contains(rest, origin) {
			t.Errorf("%v %v names the origin outside its Pod template", d["kind"], at(t, d, "metadata", "name"))
		}
	}
	if pods != 2 {
		t.Errorf("checked %d Deployments, want 2", pods)
	}
}

func TestAnOriginThatCannotBeALabelIsRefused(t *testing.T) {
	for _, tc := range []struct{ origin, says string }{
		{strings.Repeat("a", 64), "1 to 63"},
		{"-abc", "label value"},
		{"abc-", "label value"},
		{"ab c", "label value"},
		{"abc\n        app.kubernetes.io/name: other", "label value"},
		{`abc"`, "label value"},
	} {
		c := sampleConfig()
		c.Origin = tc.origin
		if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("Render with origin %q: %v, want an error that says %q", tc.origin, err, tc.says)
		}
		w := sampleWorkload()
		w.Origin = tc.origin
		if out, err := RenderWorkload(w); out != nil || err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("RenderWorkload with origin %q: %v, want an error that says %q", tc.origin, err, tc.says)
		}
	}

	// A missing one is two different faults. farcast works out what run
	// renders with, but reads what publish and redeploy render with from the
	// running application. An older farcast gave it none, and one run helps.
	c := sampleConfig()
	c.Origin = ""
	if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), "a fault in farcast") {
		t.Errorf("Render without an origin: %v, want an error that blames farcast", err)
	}
	w := sampleWorkload()
	w.Origin = ""
	if out, err := RenderWorkload(w); out != nil || err == nil || strings.Contains(err.Error(), "fault in farcast") ||
		!strings.Contains(err.Error(), `app "web"`) || !strings.Contains(err.Error(), "'farcast run'") {
		t.Errorf("RenderWorkload without an origin: %v, want an error that names web and 'farcast run'", err)
	}

	made, err := routes.Origin("p42", "my-platform", "https://example.org/team/site.git", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{made, "a", strings.Repeat("a", 63), "A-b_c.9", "1234", "true"} {
		w := sampleWorkload()
		w.Origin = ok
		_, docs := renderWorkload(t, w)
		// The label must arrive as text, also when YAML could read a number.
		if got := at(t, docs[0], "spec", "template", "metadata", "labels", routes.OriginLabel); got != ok {
			t.Errorf("origin %q arrived as %v (%T)", ok, got, got)
		}
	}
}

// Whichever command applied an application last, it is the same object but for
// its number of copies: with a second template, redeploy would undo what run
// did, or the other way round.
func TestRenderWorkloadIsWhatRenderPutsIntoItsStream(t *testing.T) {
	c := sampleConfig()
	c.Doors = map[string]Door{"web": {Image: doorImage}}
	stream, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	one := 1
	for _, app := range []string{"api", "web"} {
		w := sampleWorkload()
		w.App, w.Image, w.Replicas = app, c.Images[app], &one
		if d, ok := c.Doors[app]; ok {
			w.Door = &d
		}
		out, docs := renderWorkload(t, w)
		if !bytes.Contains(append(stream, "---\n"...), []byte("\n---\n"+out+"---\n")) {
			t.Errorf("%s: the Deployment and Service are not the ones in Render's stream", app)
		}
		if len(docs) != 2 || docs[0]["kind"] != "Deployment" || docs[1]["kind"] != "Service" {
			t.Errorf("%s: rendered %d documents, want a Deployment and a Service and nothing else", app, len(docs))
		}
	}
}

// publish rm and redeploy must not start an application that was stopped. 0
// would stop a running application and 1 would start a stopped one, so the
// document must be able to say nothing. That Kubernetes then keeps the kernel's
// 0 is not shown here: it took a real API server
// (TestApplyWithoutReplicasKeepsAStoppedApplication, passed 2026-12-25).
func TestWithoutReplicasTheFieldIsAbsent(t *testing.T) {
	for _, door := range []*Door{nil, {Image: doorImage}} {
		w := sampleWorkload()
		w.Door = door
		out, docs := renderWorkload(t, w)
		if has(docs[0], "spec", "replicas") || strings.Contains(out, "replicas") {
			t.Errorf("door %v: the document says how many copies: %v", door, docs[0]["spec"])
		}
	}
	for _, n := range []int{0, 1, 3} {
		w := sampleWorkload()
		w.Replicas = &n
		_, docs := renderWorkload(t, w)
		if got := fmt.Sprint(at(t, docs[0], "spec", "replicas")); got != fmt.Sprint(n) {
			t.Errorf("replicas = %s, want %d", got, n)
		}
	}
	_, docs := render(t, sampleConfig())
	if got := fmt.Sprint(at(t, pick(t, docs, "Deployment", "api"), "spec", "replicas")); got != "1" {
		t.Errorf("run deploys %s copies, want 1", got)
	}
}

func TestAWorkloadsRequestsAreItsOwnOrTheDefault(t *testing.T) {
	for _, tc := range []struct {
		cpu, mem int
		want     string
	}{
		{0, 0, "map[cpu:100m memory:128Mi]"},
		{250, 512, "map[cpu:250m memory:512Mi]"},
		{0, 512, "map[cpu:100m memory:512Mi]"},
	} {
		w := sampleWorkload()
		w.CPUMilli, w.MemMiB = tc.cpu, tc.mem
		_, docs := renderWorkload(t, w)
		containers := at(t, docs[0], "spec", "template", "spec", "containers").([]any)
		if got := fmt.Sprint(at(t, containers[0].(map[string]any), "resources", "requests")); got != tc.want {
			t.Errorf("requests = %s, want %s", got, tc.want)
		}
	}
}

// What RenderWorkload is given is read from the cluster, so each value is
// checked for the place it is written to.
func TestRenderWorkloadRefusesWhatItCannotRender(t *testing.T) {
	minus := -1
	for name, tc := range map[string]struct {
		change func(*Workload)
		says   string
	}{
		"no namespace":          {func(w *Workload) { w.Namespace = "" }, "namespace"},
		"FarCast's namespace":   {func(w *Workload) { w.Namespace = SystemNamespace }, "FarCast itself"},
		"a managed namespace":   {func(w *Workload) { w.Namespace = "kube-public" }, "managed namespace"},
		"no name":               {func(w *Workload) { w.App = "" }, "must not be empty"},
		"a reserved name":       {func(w *Workload) { w.App = "farcast-web" }, "belong to FarCast"},
		"no deployment":         {func(w *Workload) { w.Deployment = "" }, "deployment"},
		"two lines":             {func(w *Workload) { w.Deployment = "a\nb" }, "deployment"},
		"a word YAML knows":     {func(w *Workload) { w.App = "on" }, "YAML"},
		"no image":              {func(w *Workload) { w.Image = "" }, "digest-pinned"},
		"a tag":                 {func(w *Workload) { w.Image = "reg/web:latest" }, "digest-pinned"},
		"a digest alone":        {func(w *Workload) { w.Image = digest }, "digest-pinned"},
		"an image of two lines": {func(w *Workload) { w.Image = "reg/web\n          command: [sh]\n#" + digest }, `the character '\n'`},
		// YAML would read the image as reg/web and its digest as a comment.
		"a digest in a comment": {func(w *Workload) { w.Image = "reg/web #" + digest }, "the character ' '"},
		"an image with a #":     {func(w *Workload) { w.Image = "reg/web#" + digest }, "the character '#'"},
		"an image with a space": {func(w *Workload) { w.Image = "reg/we b" + digest }, "the character ' '"},
		"less than no copies":   {func(w *Workload) { w.Replicas = &minus }, "-1 copies"},
		"less than no memory":   {func(w *Workload) { w.MemMiB = -1 }, "-1 MiB"},
	} {
		w := sampleWorkload()
		tc.change(&w)
		if out, err := RenderWorkload(w); out != nil || err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error that says %q", name, err, tc.says)
		}
	}
}

// The parser refuses such a name too. This is the second wall: FarCast's own
// objects in an application's namespace begin so. A deployment and its
// namespace may, and farcast-one is one.
func TestAnApplicationMayNotTakeAReservedName(t *testing.T) {
	c := oneApp()
	c.Manifest.Apps[0].Name = "farcast-door-web"
	c.Images["farcast-door-web"] = c.Images["api"]
	c.Credentials["farcast-door-web"] = "credential"
	c.Storage["farcast-door-web"] = c.Storage["api"]
	if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), `begin with "farcast-"`) {
		t.Errorf("Render accepted an application called farcast-door-web: %v", err)
	}

	c = sampleConfig()
	c.Manifest.Name, c.Namespace = "farcast-one", ""
	_, docs := render(t, c)
	pick(t, docs, "Namespace", "farcast-one")
	for _, app := range []string{"farcast", "farcaster", "my-farcast-app"} {
		if err := validateAppName(app); err != nil {
			t.Errorf("%s: %v", app, err)
		}
	}
}

// The API server's YAML reader takes these for true, false, nothing or a
// number, and the documents name an application without quotes. Kubernetes
// would refuse the first document that needs text there, after a run had
// applied the ones before it. The words are all that reader has and a name can
// spell; the numbers are one of each kind.
func TestANameThatYAMLDoesNotReadAsTextIsRefused(t *testing.T) {
	for _, name := range []string{
		"true", "false", "null", "yes", "no", "on", "off", "y", "n",
		"0", "12", "007", "089", "1e3", "1e-3", "0x1f", "0o17", "0b101", "99999999999999999999",
	} {
		c := oneApp()
		c.Manifest.Apps[0].Name = name
		c.Images[name], c.Credentials[name], c.Storage[name] = c.Images["api"], "credential", c.Storage["api"]
		if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), "does not read as text") {
			t.Errorf("Render of an app called %s: %v, want an error about YAML", name, err)
		}
		c = oneApp()
		c.Namespace = name
		if out, err := Render(c); out != nil || err == nil || !strings.Contains(err.Error(), "does not read as text") {
			t.Errorf("Render into the namespace %s: %v, want an error about YAML", name, err)
		}
		w := sampleWorkload()
		w.Deployment = name
		if out, err := RenderWorkload(w); out != nil || err == nil || !strings.Contains(err.Error(), "does not read as text") {
			t.Errorf("RenderWorkload of the deployment %s: %v, want an error about YAML", name, err)
		}
		if _, err := NamesOfPublished(name); err == nil {
			t.Errorf("NamesOfPublished accepts %s", name)
		}
	}
	for _, name := range []string{"x", "one", "online", "no-1", "nan", "inf", "infinity", "none", "e1", "1st", "3d", "1-2", "2026-12-24"} {
		if err := validateAppName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
