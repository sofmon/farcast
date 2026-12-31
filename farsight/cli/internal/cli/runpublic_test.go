package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/pricing"
)

// run and storage deploy with the instance's route record (ADR 0026 decisions
// 3 and 15, phase P1). Nothing writes that record yet, so every test puts the
// one it needs into its cluster by hand.

const (
	pubDoorImage = "registry.example/farcast/concourse-door@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	routesKey = routes.Namespace + "/" + routes.ConfigMapName
)

func originOf(t *testing.T, instance, ns, repo, manifest string) string {
	t.Helper()
	o, err := routes.Origin(instance, ns, repo, manifest)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// notPublic is what a run of stageRepo finds on an instance on which nothing
// was published: its origin alone.
func notPublic(t *testing.T, instance, ns string) publicApps {
	t.Helper()
	return publicApps{origin: originOf(t, instance, ns, stageRepo, "")}
}

// doorKeys is one key for each application's door, made when it is first asked
// for: the record refuses two applications with the same one.
var doorKeys = struct {
	sync.Mutex
	by map[string]string
}{by: map[string]string{}}

func doorKeyOf(ns, app string) string {
	doorKeys.Lock()
	defer doorKeys.Unlock()
	id := ns + "/" + app
	if doorKeys.by[id] == "" {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		if doorKeys.by[id], err = routes.EncodeDoorKey(&key.PublicKey); err != nil {
			panic(err)
		}
	}
	return doorKeys.by[id]
}

func publicRoute(hostname, ns, app, origin string) routes.Route {
	return routes.Route{Protocol: routes.ProtocolHTTPS, Port: routes.PortHTTPS, Hostname: hostname, OpenedIn: routes.OpenedInPod,
		Paths: []routes.Path{{Path: "/", Namespace: ns, Application: app, Origin: origin, DoorKey: doorKeyOf(ns, app), Kind: routes.KindPages}}}
}

// recordOf is a valid route record that holds rs.
func recordOf(t *testing.T, rs ...routes.Route) string {
	t.Helper()
	doc := &routes.Document{Version: routes.Version, Revision: 1, Since: "2026-12-24", Budget: routes.Budget{MonthlyUSDCents: 1000}, Speed: routes.Speed{TotalMbps: 10},
		DoorImage: pubDoorImage, ACMEAccount: "https://dv.acme-v02.test-api.pki.goog/account/1234", Routes: rs,
		Address: "203.0.113.7", AddressName: "farcast-p41-abcd", EntranceKey: doorKeyOf("", "the entrance")}
	b, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stageOrigin is the origin of the run that the stage rig and p1Run make.
func stageOrigin(t *testing.T) string {
	t.Helper()
	return originOf(t, stageName, "my-platform", stageRepo, "")
}

// webIsPublic is the record of an instance on which my-platform's web is public
// at https://site.example, published from the repository the tests run.
func webIsPublic(t *testing.T) string {
	t.Helper()
	return recordOf(t, publicRoute("site.example", "my-platform", "web", stageOrigin(t)))
}

// publish puts the route record into f's cluster, and "" takes it away.
func publish(f *fakeRunCluster, record string) {
	if f.configMaps == nil {
		f.configMaps = map[string]string{}
	}
	if record == "" {
		delete(f.configMaps, routesKey+"/"+routes.Key)
		return
	}
	f.configMaps[routesKey+"/"+routes.Key] = record
}

// withoutTheirKey is the record's ConfigMap with its key missing.
func withoutTheirKey(f *fakeRunCluster) {
	publish(f, "")
	f.configMaps[routesKey+"/other"] = "{}"
}

// deployedPod is what a test reads of an applied Deployment.
type deployedPod struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				Containers []struct {
					Name  string `yaml:"name"`
					Image string `yaml:"image"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func (d deployedPod) containers() []string {
	var out []string
	for _, c := range d.Spec.Template.Spec.Containers {
		out = append(out, c.Name)
	}
	return out
}

func (d deployedPod) origin() string { return d.Spec.Template.Metadata.Labels[routes.OriginLabel] }

// deploymentsOf is every Deployment the run applied, by name.
func deploymentsOf(t *testing.T, f *fakeRunCluster) map[string]deployedPod {
	t.Helper()
	out := map[string]deployedPod{}
	for _, stream := range f.applied {
		for _, d := range strings.Split(stream, "\n---\n") {
			var p deployedPod
			if err := yaml.Unmarshal([]byte(d), &p); err != nil {
				t.Fatal(err)
			}
			if p.Kind == "Deployment" {
				out[p.Metadata.Name] = p
			}
		}
	}
	return out
}

// neverWritesTheRecord fails t if the run applied the route record or the
// certificate renewer's: `farcast publish` alone will write the first.
func neverWritesTheRecord(t *testing.T, f *fakeRunCluster) {
	t.Helper()
	for kind := range appliedKinds(t, f) {
		if kind == "ConfigMap/"+routes.ConfigMapName || kind == "ConfigMap/"+routes.CertificatesConfigMap {
			t.Errorf("run applied %s", kind)
		}
	}
}

// publicModes are the four ways a run is answered, each over a cluster that
// prepare set up: what it printed on stderr, its error, and the applies.
type publicMode struct {
	name string
	run  func(t *testing.T, f *fakeRunCluster, flags ...string) (string, error)
}

func publicModes() []publicMode {
	flagged := func(t *testing.T, f *fakeRunCluster, flags []string) *runCommand {
		t.Helper()
		c, parsed := p1Cmd(f), withFlags(t, &runCommand{}, flags...)
		c.manifestPath, c.namespace, c.replaceRepository = parsed.manifestPath, parsed.namespace, parsed.replaceRepository
		return c
	}
	return []publicMode{
		{"--yes", func(t *testing.T, f *fakeRunCluster, flags ...string) (string, error) {
			return p1Run(t, flagged(t, f, flags), "")
		}},
		{"a terminal, no reader route", func(t *testing.T, f *fakeRunCluster, flags ...string) (string, error) {
			return p1Ask(t, interactively(flagged(t, f, flags)), "y\n")
		}},
		{"a terminal, with a reader", func(t *testing.T, f *fakeRunCluster, flags ...string) (string, error) {
			return m3b8t1fGrantedAsk(t, interactively(flagged(t, f, flags)), "y\n")
		}},
		{"--confirm", func(t *testing.T, f *fakeRunCluster, flags ...string) (string, error) {
			t.Helper()
			r := newStageRig(t, metering)
			for _, ns := range []string{"farcast-system", "kube-system"} {
				if !slices.Contains(f.namespaces, ns) {
					f.namespaces = append(f.namespaces, ns)
				}
			}
			f.uid, f.jobUIDs = r.f.uid, r.f.jobUIDs
			r.f = f
			// The change under the builds is for the deploy, not the plan.
			fetch := r.fetchPlan(flags...)
			out, stderr, err := r.run(output.ModeJSON, append(slices.Clone(flags), "--confirm", fetch.Digest)...)
			if err != nil {
				return stderr, err
			}
			_, stderr, err = r.confirm(printedDocument(t, []byte(out)), flags...)
			return stderr, err
		}},
	}
}

// ADR 0026 decision 3: an application with a route that was published for this
// repository and manifest file keeps the app's door, with the image the record
// names, in every mode. No fixture here has a record of an earlier deployment,
// so this is a machine that never deployed it. The application beside it gets
// no door; both get the origin as a label.
func TestAPublicApplicationKeepsItsDoor(t *testing.T) {
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, webIsPublic(t))
			stderr, err := mode.run(t, f)
			if err != nil {
				t.Fatalf("run = %v\n%s", err, stderr)
			}
			d := deploymentsOf(t, f)
			web, api := d["web"], d["api"]
			if want := []string{"web", translate.DoorContainer}; !slices.Equal(web.containers(), want) || web.Spec.Template.Spec.Containers[1].Image != pubDoorImage {
				t.Errorf("web runs %+v; want its own container, then the app's door from the record's image", web.Spec.Template.Spec.Containers)
			}
			if want := []string{"api"}; !slices.Equal(api.containers(), want) {
				t.Errorf("api, which is not public, runs %q", api.containers())
			}
			if want := stageOrigin(t); web.origin() != want || api.origin() != want {
				t.Errorf("the origins are %q and %q; want %q on both", web.origin(), api.origin(), want)
			}
			neverWritesTheRecord(t, f)
			// The operator reads that new commits go live, with --yes too
			// (choice 5). The review says it, or the plan's notice does.
			if !strings.Contains(stderr, msgNewCommitsGoLive) {
				t.Errorf("stderr does not say that new commits go live:\n%s", stderr)
			}
			if mode.name != "--confirm" && !strings.Contains(stderr, "\n  web\n    build   services/web/Containerfile\n    public at https://site.example\n") {
				t.Errorf("the review does not show web's address under it:\n%s", stderr)
			}
			if strings.Contains(stderr, "public at") && strings.Count(stderr, "public at") != 1 {
				t.Errorf("the review shows more than web as public:\n%s", stderr)
			}
		})
	}
}

// ADR 0026 decision 3: run ties a deployment to its repository and manifest
// path as the operator gave them. Another spelling of the same repository has
// the same origin, another manifest path another one.
func TestRunsOriginIsTheRepositoryAndTheManifestPath(t *testing.T) {
	for _, tc := range []struct{ repo, manifest, namespace string }{
		{"github.com/example/my-platform", "", ""},
		{"https://GitHub.com/example/my-platform.git/", "", ""},
		{"github.com/example/my-platform", "deploy/farcast", ""},
		{"github.com/example/my-platform", "", "beside"},
	} {
		t.Run(fmt.Sprintf("%s %s %s", tc.repo, tc.manifest, tc.namespace), func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			runnableInstance(t, dir, stageName)
			f := newFakeRun(twoAppManifest)
			c := p1Cmd(f)
			c.manifestPath, c.namespace = tc.manifest, tc.namespace
			env, _ := testEnv(dir, output.ModeHuman)
			if err := c.Run(t.Context(), env, []string{stageName, tc.repo}); err != nil {
				t.Fatal(err)
			}
			ns := tc.namespace
			if ns == "" {
				ns = "my-platform"
			}
			want := originOf(t, stageName, ns, stageRepo, tc.manifest)
			d := deploymentsOf(t, f)
			for _, app := range []string{"api", "web"} {
				if got := d[app].origin(); got != want {
					t.Errorf("%s's origin is %q; want %q", app, got, want)
				}
			}
		})
	}
}

// A repository or a manifest path that no origin can be made of is a usage
// error before anything is opened: the read bills, and what comes after it
// could never be deployed.
func TestRunRefusesARepositoryThatHasNoOrigin(t *testing.T) {
	const plain = "farcast ties every application to its repository's address, so it needs the address in one plain form: the repository's address "
	for _, tc := range []struct{ repo, manifest, want string }{
		{"github.com/example/my-platform?ref=next", "", plain + "has a ? or a # in it. Write it without that and without what follows"},
		{"https://git.example/srv/my-platform/.git", "", plain + `"https://git.example/srv/my-platform/.git" has two slashes together in it, or ends in /.git. ` +
			"Write it with single slashes and without the /.git at the end"},
		{"https://git.example/team//my-platform", "", plain + `"https://git.example/team//my-platform" has two slashes together in it, or ends in /.git. ` +
			"Write it with single slashes and without the /.git at the end"},
		{"https://[2001:db8::1]/team/my-platform", "", plain + `"https://[2001:db8::1]/team/my-platform" has an IPv6 address, which cannot be used here. Write the server's name`},
		// The address is in order here, so nothing is said about it.
		{"github.com/example/my-platform", "../farcast", `the manifest's path "../farcast" leads out of the repository`},
		// Both are wrong: the address is said first.
		{"https://git.example/srv/my-platform/.git", "../farcast", plain + `"https://git.example/srv/my-platform/.git" has two slashes together in it, or ends in /.git. ` +
			"Write it with single slashes and without the /.git at the end"},
	} {
		dir := config.Dir(t.TempDir())
		runnableInstance(t, dir, stageName)
		f := newFakeRun(twoAppManifest)
		c := p1Cmd(f)
		c.manifestPath = tc.manifest
		env, _ := testEnv(dir, output.ModeHuman)
		err := c.Run(t.Context(), env, []string{stageName, tc.repo})
		if err == nil || err.Error() != tc.want || exitCodeOf(err) != 2 {
			t.Errorf("run of %s, --manifest %q = %v (exit %d); want the usage error %q", tc.repo, tc.manifest, err, exitCodeOf(err), tc.want)
		}
		if len(f.applied) != 0 || f.uidReads != 0 {
			t.Errorf("run of %s applied %d streams and read the cluster %d times first", tc.repo, len(f.applied), f.uidReads)
		}
	}
}

// ADR 0026 decision 3: into a namespace with a site that was published for
// other code, no run deploys anything, in no mode and also not with
// --replace-repository. An application's name is no proof: web is the same name
// in every case here.
func TestARunNeverTakesOverAnotherRepositorysAddress(t *testing.T) {
	const (
		one = `https://site.example is public and leads into namespace "my-platform", which belongs to another repository or to another manifest file. ` +
			`A manifest file that was moved inside its repository counts as another one too. ` +
			`The same repository address written with other capital letters counts as another repository too: type it as it was when the public address was opened. ` +
			`The manifest was read, and nothing was built or deployed. --replace-repository does not change this. ` +
			`Close that address first, with 'farcast publish rm'. Or pass --namespace to deploy beside it`
		two = `https://site.example, https://www.site.example are public and lead into namespace "my-platform", which belongs to another repository or to another manifest file. ` +
			`A manifest file that was moved inside its repository counts as another one too. ` +
			`The same repository address written with other capital letters counts as another repository too: type it as it was when the public address was opened. ` +
			`The manifest was read, and nothing was built or deployed. --replace-repository does not change this. ` +
			`Close those addresses first, with 'farcast publish rm'. Or pass --namespace to deploy beside it`
	)
	elsewhere := originOf(t, stageName, "my-platform", "https://github.com/example/another", "")
	for _, tc := range []struct {
		name, want string
		routes     []routes.Route
		flags      []string
	}{
		{"another repository", one, []routes.Route{publicRoute("site.example", "my-platform", "web", elsewhere)}, nil},
		{"another manifest file", one, []routes.Route{publicRoute("site.example", "my-platform", "web",
			originOf(t, stageName, "my-platform", stageRepo, "deploy/farcast"))}, nil},
		{"this manifest file, published from the default one", one, []routes.Route{publicRoute("site.example", "my-platform", "web", stageOrigin(t))},
			[]string{"--manifest", "deploy/farcast"}},
		{"the same repository in other capital letters", one, []routes.Route{publicRoute("site.example", "my-platform", "web",
			originOf(t, stageName, "my-platform", "https://github.com/Example/My-Platform", ""))}, nil},
		{"published in another namespace", one, []routes.Route{publicRoute("site.example", "my-platform", "web",
			originOf(t, stageName, "elsewhere", stageRepo, ""))}, nil},
		{"an application this manifest does not name", one, []routes.Route{publicRoute("site.example", "my-platform", "old", elsewhere)}, nil},
		{"two addresses", two, []routes.Route{publicRoute("www.site.example", "my-platform", "web", elsewhere),
			publicRoute("site.example", "my-platform", "web", elsewhere), publicRoute("site.example.org", "elsewhere", "web", stageOrigin(t))}, nil},
	} {
		for _, replace := range []bool{false, true} {
			for _, mode := range publicModes() {
				t.Run(fmt.Sprintf("%s/replace=%v/%s", tc.name, replace, mode.name), func(t *testing.T) {
					flags := slices.Clone(tc.flags)
					if replace {
						flags = append(flags, "--replace-repository")
					}
					f := newFakeRun(twoAppManifest)
					publish(f, recordOf(t, tc.routes...))
					stderr, err := mode.run(t, f, flags...)
					if err == nil || err.Error() != tc.want || exitCodeOf(err) != 1 {
						t.Fatalf("run = %v\nwant %s\n%s", err, tc.want, stderr)
					}
					if builtAnything(t, f) || len(appliedAfterTheBuilds(t, f)) != 0 {
						t.Errorf("the refused run applied %v", appliedKinds(t, f))
					}
					for _, r := range tc.routes {
						if o := r.Paths[0].Origin; strings.Contains(err.Error()+stderr, o) {
							t.Errorf("the refusal prints the origin %s", o)
						}
					}
					neverWritesTheRecord(t, f)
				})
			}
		}
	}
}

// The deploy plan carries that refusal as its block, and binds nothing else.
func TestAnotherRepositorysAddressIsABlockOfThePlan(t *testing.T) {
	r := newStageRig(t, nil)
	publish(r.f, recordOf(t, publicRoute("site.example", "my-platform", "web", originOf(t, stageName, "my-platform", "https://github.com/example/another", ""))))
	b := decodedBound(t, r.deployPlan())
	if len(b.Blocked) != 1 || !strings.HasPrefix(b.Blocked[0].Message, "https://site.example is public and leads into namespace ") || len(b.Facts) != 0 {
		t.Errorf("blocked %+v with %d facts; want the one block", b.Blocked, len(b.Facts))
	}
}

// Another namespace has another origin, so the same repository deployed beside
// its public namespace gets no door and says nothing about the internet.
func TestTheSameRepositoryBesideItsPublicNamespaceIsNotPublic(t *testing.T) {
	for _, mode := range publicModes()[:2] {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, webIsPublic(t))
			stderr, err := mode.run(t, f, "--namespace", "beside")
			if err != nil {
				t.Fatalf("run = %v\n%s", err, stderr)
			}
			for name, d := range deploymentsOf(t, f) {
				if !slices.Equal(d.containers(), []string{name}) || d.origin() != originOf(t, stageName, "beside", stageRepo, "") {
					t.Errorf("%s in the other namespace runs %q with the origin %s", name, d.containers(), d.origin())
				}
			}
			if strings.Contains(stderr, "public at") || strings.Contains(stderr, "internet") {
				t.Errorf("the review speaks of the internet:\n%s", stderr)
			}
		})
	}
}

// A published application that the manifest no longer names stays deployed and
// public, and the plan, the review and the result say so.
func TestAPublicApplicationLeftOutOfTheManifestIsSaid(t *testing.T) {
	const want = `https://old.site.example stays public. It leads to the application "old", which this manifest no longer names. ` +
		`This deploy does not touch it, but takes away every host it may reach outside the instance. ` +
		`'farcast publish rm' closes it.`
	record := func(t *testing.T) string {
		return recordOf(t, publicRoute("old.site.example", "my-platform", "old", stageOrigin(t)))
	}

	r := newStageRig(t, nil)
	publish(r.f, record(t))
	d := r.deployPlan()
	b := decodedBound(t, d)
	if got := noticesOf(b); !slices.Contains(got, want) || slices.Contains(got, msgNewCommitsGoLive) {
		t.Errorf("the plan's notices are %q; want %q, and nothing about new commits, which do not reach it", got, want)
	}
	stdout, stderr, err := r.confirm(d)
	if err != nil {
		t.Fatalf("--confirm = %v\n%s", err, stderr)
	}
	var res runResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Notices, []string{want}) {
		t.Errorf("the result's notices are %q", res.Notices)
	}
	if ds := deploymentsOf(t, r.f); len(ds) != 2 || len(ds["web"].containers()) != 1 || len(ds["api"].containers()) != 1 {
		t.Errorf("deployed %v; want api and web without a door, and old untouched", ds)
	}

	f := newFakeRun(twoAppManifest)
	publish(f, record(t))
	stderr, err = p1Run(t, p1Cmd(f), "")
	if err != nil || strings.Count(stderr, "\n"+want+"\n") != 1 {
		t.Errorf("run --yes = %v; its review should say it once:\n%s", err, stderr)
	}
}

// The result says what is public now: the address under its application, and a
// line for the whole deployment, in its own words and not in the review's, which
// speak of a deploy still to come. An instance without a route has neither field
// in its JSON.
func TestTheResultNamesWhatIsPublic(t *testing.T) {
	for _, public := range []bool{true, false} {
		dir := config.Dir(t.TempDir())
		runnableInstance(t, dir, stageName)
		f := newFakeRun(twoAppManifest)
		if public {
			publish(f, recordOf(t, publicRoute("www.site.example", "my-platform", "web", stageOrigin(t)), publicRoute("site.example", "my-platform", "web", stageOrigin(t))))
		}
		run := func(mode output.Mode) string {
			env, out := testEnv(dir, mode)
			if err := p1Cmd(f).Run(t.Context(), env, runArgs); err != nil {
				t.Fatal(err)
			}
			return out.String()
		}
		const live = "Everybody on the internet now sees the new version of web. Whoever can push to the repository can change what the public sees."
		js, human := run(output.ModeJSON), run(output.ModeHuman)
		if !public {
			for _, word := range []string{`"public"`, `"notices"`, "public at", "internet"} {
				if strings.Contains(js+human, word) {
					t.Errorf("the result of a run without anything public holds %s:\n%s\n%s", word, js, human)
				}
			}
			continue
		}
		var res runResult
		if err := json.Unmarshal([]byte(js), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Apps) != 2 || res.Apps[0].Public != nil || !slices.Equal(res.Apps[1].Public, []string{"https://site.example", "https://www.site.example"}) ||
			!slices.Equal(res.Notices, []string{live}) {
			t.Errorf("the JSON result says %+v, notices %q", res.Apps, res.Notices)
		}
		if want := "  web\n    public at https://site.example\n    public at https://www.site.example\n    reaches nothing outside the instance\n"; !strings.Contains(human, want) ||
			!strings.Contains(human, "\n"+live+"\n") || strings.Contains(js+human, "as soon as this deploy is done") {
			t.Errorf("the result does not say what is public:\n%s", human)
		}
	}
}

// unreadableRecords are the states of the route record in which nobody can say
// what is public, with the kind and a part of the refusal.
func unreadableRecords(t *testing.T) []struct {
	name, kind string
	want       []string
	put        func(f *fakeRunCluster)
} {
	t.Helper()
	good := webIsPublic(t)
	record := func(old, now string) func(f *fakeRunCluster) {
		if !strings.Contains(good, old) {
			t.Fatalf("the record has no %s:\n%s", old, good)
		}
		return func(f *fakeRunCluster) { publish(f, strings.Replace(good, old, now, 1)) }
	}
	return []struct {
		name, kind string
		want       []string
		put        func(f *fakeRunCluster)
	}{
		{"without its key", kindDocumentUnreadable, []string{`the route record in the ConfigMap farcast-system/farcast-routes has no "routes.json"`, "does not guess"}, withoutTheirKey},
		{"not JSON", kindDocumentUnreadable, []string{"is not correct JSON", "farcast-system/farcast-routes", "does not guess"}, func(f *fakeRunCluster) { publish(f, "{") }},
		{"not valid", kindDocumentUnreadable, []string{"the route record is not valid", "does not guess"}, record(`"origin": "`, `"origin": "x`)},
		{"another version", kindVersionSkew, []string{"written in version 2", msgUpdateFarcast}, record(`"version": 1`, `"version": 2`)},
		{"a value for later", kindVersionSkew, []string{`the kind "form" is for a later version`, "This farcast is too old for what the record holds", msgUpdateFarcast},
			record(`"kind": "pages"`, `"kind": "form"`)},
	}
}

// ADR 0026 decision 2: a record that cannot be read refuses the run in every
// mode. Read as "nothing is public", it would take the door from a public site.
func TestAnUnreadableRouteRecordRefusesTheRun(t *testing.T) {
	for _, tc := range unreadableRecords(t) {
		for _, mode := range publicModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				tc.put(f)
				stderr, err := mode.run(t, f)
				if err == nil || kindOf(classified(err)) != tc.kind || exitCodeOf(err) != 1 {
					t.Fatalf("run = %v (kind %s); want %s\n%s", err, kindOf(classified(err)), tc.kind, stderr)
				}
				for _, want := range append(slices.Clone(tc.want), msgNothingDeployed) {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the refusal does not say %q:\n%v", want, err)
					}
				}
				if builtAnything(t, f) || len(appliedAfterTheBuilds(t, f)) != 0 {
					t.Errorf("the refused run applied %v", appliedKinds(t, f))
				}
			})
		}
	}
	// With a deploy digest: the record broke after the plan was printed.
	for _, tc := range unreadableRecords(t) {
		t.Run(tc.name+"/--confirm with the deploy plan's digest", func(t *testing.T) {
			r := newStageRig(t, nil)
			publish(r.f, webIsPublic(t))
			d := r.deployPlan()
			tc.put(r.f)
			_, _, err := r.confirm(d)
			if err == nil || kindOf(classified(err)) != tc.kind || len(r.f.applied) != 0 {
				t.Errorf("--confirm = %v (kind %s), applying %d streams; want %s and nothing applied", err, kindOf(classified(err)), len(r.f.applied), tc.kind)
			}
		})
	}
}

// ADR 0022, step A2: a declaration that nothing carries yet is refused in every
// mode, before anything is built. Step A8 replaces this test.
func TestAManifestWithCallsIsRefused(t *testing.T) {
	manifest := twoAppManifest + "    calls:\n      - app: api\n        reason: Reads orders\n"
	m, err := parser.Parse([]byte(manifest))
	if err != nil {
		t.Fatalf("the parser refuses the manifest itself: %v", err)
	}
	caller := m.Apps[len(m.Apps)-1].Name
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(manifest)
			_, err := mode.run(t, f)
			if err == nil || exitCodeOf(err) != 1 {
				t.Fatalf("run = %v, want a refusal", err)
			}
			for _, want := range []string{fmt.Sprintf("application %q calls %q", caller, "api"), "ADR 0022", msgNothingDeployed} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q:\n%v", want, err)
				}
			}
			if builtAnything(t, f) || len(appliedAfterTheBuilds(t, f)) != 0 {
				t.Errorf("the refused run applied %v", appliedKinds(t, f))
			}
		})
	}
}

// A read of the record that fails is the plan's read error, as the reader's,
// and never "nothing is public".
func TestAFailedReadOfTheRouteRecordIsThePlansReadError(t *testing.T) {
	r := newStageRig(t, nil)
	r.f.dataErrs = map[string]error{routesKey: errors.New("the API server is unavailable")}
	fetch := r.fetchPlan()
	stdout, _, err := r.run(output.ModeJSON, "--confirm", fetch.Digest)
	want := "read the instance's route record: the API server is unavailable; " + msgNothingDeployed
	var reader *readerPhaseError
	if err == nil || err.Error() != want || stdout != "" || !errors.As(err, &reader) {
		t.Errorf("--confirm = %v, printing %q; want %q, the reader's, and no plan", err, stdout, want)
	}
}

// ADR 0026 decision 3: the record is read again once the images are built, and
// before the egress policy is written. Whatever changed in this namespace stops
// the run there: no policy, no workload, no credential, in every mode.
func TestARouteRecordChangedDuringTheBuildsStopsTheRun(t *testing.T) {
	was := func(t *testing.T) string { return webIsPublic(t) }
	none := func(*testing.T) string { return "" }
	const changed = `what is public in namespace "my-platform" changed while the images were built: %s; the images were built, and nothing was deployed`
	for _, tc := range []struct {
		name, what string
		before     func(*testing.T) string
		after      func(*testing.T) string
	}{
		{"opened", "https://site.example was opened", none, was},
		{"closed", "https://site.example was closed", was, none},
		{"to another application", "https://site.example leads to something else", was, func(t *testing.T) string {
			return recordOf(t, publicRoute("site.example", "my-platform", "api", stageOrigin(t)))
		}},
		{"by another repository", "https://site.example leads to something else", was, func(t *testing.T) string {
			return recordOf(t, publicRoute("site.example", "my-platform", "web", originOf(t, stageName, "my-platform", "https://github.com/example/another", "")))
		}},
		{"one opened and one closed", "https://api.site.example was opened, https://site.example was closed", was, func(t *testing.T) string {
			return recordOf(t, publicRoute("api.site.example", "my-platform", "api", stageOrigin(t)))
		}},
		{"the door's image", "the app's door has another image", was, func(t *testing.T) string {
			return strings.Replace(webIsPublic(t), "@sha256:01234567", "@sha256:76543210", 1)
		}},
		{"a redeploy", "`farcast redeploy` has replaced the public parts", was, func(t *testing.T) string {
			return strings.Replace(webIsPublic(t), `"replaced": 0`, `"replaced": 1`, 1)
		}},
	} {
		for _, mode := range publicModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				publish(f, tc.before(t))
				f.onBuild = func(string) { publish(f, tc.after(t)) }
				stderr, err := mode.run(t, f)
				want, kind := fmt.Sprintf(changed, tc.what), kindInternal
				switch mode.name {
				case "--confirm":
					want, kind = want+"; "+msgPlanAgain, kindPlanChanged
				case "a terminal, with a reader":
					want, kind = want+"; "+msgAskAgain, kindPlanChanged
				default:
					want += "; run the command again"
				}
				if err == nil || err.Error() != want || kindOf(classified(err)) != kind || exitCodeOf(err) != 1 {
					t.Fatalf("run = %v (kind %s)\nwant %s (kind %s)\n%s", err, kindOf(classified(err)), want, kind, stderr)
				}
				stoppedBeforeThePolicy(t, f)
			})
		}
	}
	// The API server fails at the second reading: nobody can say what is
	// public now, and what the plan read is no answer.
	for _, mode := range publicModes() {
		t.Run("a failed read/"+mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, webIsPublic(t))
			f.onBuild = func(string) { f.dataErrs = map[string]error{routesKey: errors.New("the API server is unavailable")} }
			stderr, err := mode.run(t, f)
			const want = "read the instance's route record: the API server is unavailable; the images were built, and nothing was deployed"
			if err == nil || err.Error() != want {
				t.Fatalf("run = %v\nwant %s\n%s", err, want, stderr)
			}
			stoppedBeforeThePolicy(t, f)
		})
	}
	for _, tc := range unreadableRecords(t) {
		for _, mode := range publicModes() {
			t.Run("unreadable, "+tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				publish(f, webIsPublic(t))
				f.onBuild = func(string) { tc.put(f) }
				_, err := mode.run(t, f)
				if err == nil || kindOf(classified(err)) != tc.kind || !strings.HasSuffix(err.Error(), "; the images were built, and nothing was deployed") {
					t.Fatalf("run = %v (kind %s); want %s", err, kindOf(classified(err)), tc.kind)
				}
				stoppedBeforeThePolicy(t, f)
			})
		}
	}
}

// runningApps puts api and web of my-platform into f's cluster, running, each
// of withDoor with the app's door beside it.
func runningApps(f *fakeRunCluster, withDoor ...string) {
	f.namespaces = []string{"farcast-system", "kube-system", "my-platform"}
	f.deployments = map[string]cluster.DeploymentState{}
	for _, app := range []string{"api", "web"} {
		one := int32(1)
		st := cluster.DeploymentState{Present: true, Replicas: &one,
			Requests: map[string]cluster.Requests{app: {CPUMilli: 100, MemMiB: 128}}, Images: map[string]string{app: "registry.example/" + app}}
		if slices.Contains(withDoor, app) {
			st.Requests[translate.DoorContainer] = cluster.Requests{CPUMilli: 25, MemMiB: 64}
			st.Images[translate.DoorContainer] = pubDoorImage
		}
		f.deployments["my-platform/"+app] = st
	}
}

// ADR 0026 decisions 1 and 3: an application that runs with the app's door
// while the record names no address for it is not "never published". This deploy
// takes the door out and is not refused for it, and it says so before and
// after, in every mode, whether there is no record, one without a route, or one
// that leads to the other application.
func TestADoorWithoutAnAddressIsNotTakenOutSilently(t *testing.T) {
	const goes = "web has the app's door, and the route record names no address for it. This deploy takes the door out. " +
		"If somebody is publishing it from another machine now, stop, and wait until that has ended."
	const went = "web had the app's door, and the route record named no address for it. This deploy took the door out."
	for _, tc := range []struct {
		name   string
		record string
	}{
		{"no record", ""},
		{"no route", recordOf(t)},
		{"a route to api", recordOf(t, publicRoute("api.site.example", "my-platform", "api", stageOrigin(t)))},
	} {
		doors := []string{"web"}
		if strings.Contains(tc.record, "api.site.example") {
			doors = append(doors, "api")
		}
		for _, mode := range publicModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				publish(f, tc.record)
				runningApps(f, doors...)
				stderr, err := mode.run(t, f)
				if err != nil {
					t.Fatalf("run = %v; want it to go on\n%s", err, stderr)
				}
				if got := deploymentsOf(t, f)["web"].containers(); !slices.Equal(got, []string{"web"}) {
					t.Errorf("web runs %q; without an address it gets no door", got)
				}
				if strings.Count(stderr, goes+"\n") != 1 || strings.Count(stderr, "has the app's door") != 1 {
					t.Errorf("stderr does not say once that web's door goes, and of no other:\n%s", stderr)
				}
			})
		}
		t.Run(tc.name+"/the plan and the results", func(t *testing.T) {
			r := newStageRig(t, metering)
			publish(r.f, tc.record)
			runningApps(r.f, doors...)
			d := r.deployPlan()
			if got := noticesOf(decodedBound(t, d)); !slices.Contains(got, goes) {
				t.Errorf("the plan's notices are %q; want %q", got, goes)
			}
			stdout, stderr, err := r.confirm(d)
			if err != nil {
				t.Fatalf("--confirm = %v\n%s", err, stderr)
			}
			f := newFakeRun(twoAppManifest)
			publish(f, tc.record)
			runningApps(f, doors...)
			for _, js := range []string{stdout, deployedWith(t, f, output.ModeJSON)} {
				if got := resultIn(t, js).Notices; !slices.Contains(got, went) || slices.Contains(got, goes) {
					t.Errorf("the result's notices are %q; want %q in place of the plan's", got, went)
				}
			}
			if human := deployedWith(t, f, output.ModeHuman); strings.Count(human, "\n"+went+"\n") != 1 || strings.Contains(human, "This deploy takes the door out") {
				t.Errorf("the result does not say it once, as done:\n%s", human)
			}
		})
	}
}

// ADR 0026 decision 1: a publish on another machine puts the door in first and
// writes the route last. A door that came or went while the images were built is
// therefore a change of what is public, though the record says nothing yet, and
// it stops the run before the policy.
func TestADoorThatChangedDuringTheBuildsStopsTheRun(t *testing.T) {
	const changed = `what is public in namespace "my-platform" changed while the images were built: %s; the images were built, and nothing was deployed`
	for _, tc := range []struct {
		name, what    string
		before, after []string
		record        string
	}{
		{"a door appeared", "the app's door of web appeared", nil, []string{"web"}, ""},
		{"two doors appeared", "the app's door of api appeared, the app's door of web appeared", nil, []string{"api", "web"}, ""},
		{"a door without an address is gone", "the app's door of web is gone", []string{"web"}, nil, ""},
		{"a public application's door is gone", "the app's door of web is gone", []string{"web"}, nil, webIsPublic(t)},
	} {
		for _, mode := range publicModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				publish(f, tc.record)
				runningApps(f, tc.before...)
				f.onBuild = func(string) { runningApps(f, tc.after...) }
				stderr, err := mode.run(t, f)
				want, kind := fmt.Sprintf(changed, tc.what), kindInternal
				switch mode.name {
				case "--confirm":
					want, kind = want+"; "+msgPlanAgain, kindPlanChanged
				case "a terminal, with a reader":
					want, kind = want+"; "+msgAskAgain, kindPlanChanged
				default:
					want += "; run the command again"
				}
				if err == nil || err.Error() != want || kindOf(classified(err)) != kind || exitCodeOf(err) != 1 {
					t.Fatalf("run = %v (kind %s)\nwant %s (kind %s)\n%s", err, kindOf(classified(err)), want, kind, stderr)
				}
				stoppedBeforeThePolicy(t, f)
			})
		}
	}
	// The writer's plan goes on past an application that it could not read, so
	// nobody was told of a door there. Found after the builds it stops the run,
	// unless the record gives it an address: then it is the door that belongs.
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("an application the plan could not read/public=%v", public), func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			if public {
				publish(f, webIsPublic(t))
			}
			runningApps(f, "web")
			f.deployErrs = map[string]error{"my-platform/web": errors.New("the API server is unavailable")}
			f.onBuild = func(string) { f.deployErrs = nil }
			stderr, err := p1Run(t, p1Cmd(f), "")
			if public {
				if err != nil {
					t.Errorf("run = %v; web's door is the one the record asks for\n%s", err, stderr)
				}
				return
			}
			if want := fmt.Sprintf(changed, "the app's door of web appeared") + "; run the command again"; err == nil || err.Error() != want {
				t.Fatalf("run = %v\nwant %s", err, want)
			}
			stoppedBeforeThePolicy(t, f)
		})
	}
}

// The door is told by the reads that run makes of each application anyway: one
// for the plan and one after the builds, and none more.
func TestTheDoorsCostNoReadOfTheirOwn(t *testing.T) {
	f := newFakeRun(twoAppManifest)
	runningApps(f, "web")
	if stderr, err := p1Run(t, p1Cmd(f), ""); err != nil {
		t.Fatalf("run = %v\n%s", err, stderr)
	}
	if want := []string{"my-platform/api", "my-platform/web", "my-platform/api", "my-platform/web"}; !slices.Equal(f.stateReads, want) {
		t.Errorf("read the Deployments %q; want %q", f.stateReads, want)
	}
}

// Between the second reading and the workloads come the policy and the
// hand-over of the scopes. What changed in that time, or cannot be told any
// more, is said on stderr and in the result, and the run does not fail: the
// workloads are in.
func TestARouteRecordChangedAfterTheSecondReadingIsSaid(t *testing.T) {
	const (
		changed = `What is public in namespace "my-platform" changed while the applications were being deployed: %s. ` +
			`This deploy did not take that into account. Run the same command again.`
		unread = `The route record could not be read again after the applications were deployed, so what is public in namespace "my-platform" may have changed meanwhile: `
		live   = "Everybody on the internet now sees the new version of web. Whoever can push to the repository can change what the public sees."
	)
	type row struct {
		name   string
		before string
		change func(f *fakeRunCluster)
		// begins and ends are the notice's; more are the result's other ones.
		begins, ends string
		more         []string
		doors        int
		// public is where the result says that web is public.
		public []string
	}
	site := []string{"https://site.example"}
	put := func(record string) func(f *fakeRunCluster) { return func(f *fakeRunCluster) { publish(f, record) } }
	is := func(what string) string { return fmt.Sprintf(changed, what) }
	rows := []row{
		{"opened", "", put(webIsPublic(t)), is("https://site.example was opened"), "", nil, 1, nil},
		{"closed", webIsPublic(t), put(""), is("https://site.example was closed"), "", nil, 2, nil},
		{"one of two closed", recordOf(t, publicRoute("site.example", "my-platform", "web", stageOrigin(t)), publicRoute("api.site.example", "my-platform", "api", stageOrigin(t))),
			put(webIsPublic(t)), is("https://api.site.example was closed"), "", []string{live}, 2, site},
		{"by another repository", "", put(recordOf(t, publicRoute("site.example", "my-platform", "web",
			originOf(t, stageName, "my-platform", "https://github.com/example/another", "")))), is("https://site.example was opened"), "", nil, 1, nil},
		{"the door's image", webIsPublic(t), put(strings.Replace(webIsPublic(t), "@sha256:01234567", "@sha256:76543210", 1)),
			is("the app's door has another image"), "", []string{live}, 2, site},
		{"one that the manifest does not name", recordOf(t, publicRoute("old.site.example", "my-platform", "old", stageOrigin(t))), put(""),
			is("https://old.site.example was closed"), "", nil, 1, nil},
		{"a failed read", webIsPublic(t), func(f *fakeRunCluster) {
			f.dataErrs = map[string]error{routesKey: errors.New("the API server is unavailable")}
		}, unread + "read the instance's route record: the API server is unavailable. Run the same command again.", "", nil, 2, site},
	}
	for _, tc := range unreadableRecords(t) {
		ends := "Run the same command again."
		if tc.kind == kindVersionSkew {
			ends = "Update farcast on this machine, and run the command again."
		}
		rows = append(rows, row{"unreadable, " + tc.name, webIsPublic(t), tc.put, unread + "the route record ", ends, nil, 2, site})
	}
	for _, tc := range rows {
		noticed := func(line string) bool { return strings.HasPrefix(line, tc.begins) && strings.HasSuffix(line, tc.ends) }
		for _, mode := range publicModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				publish(f, tc.before)
				// The write of the policy comes after the second reading.
				f.onApplyAt = func() { tc.change(f) }
				stderr, err := mode.run(t, f)
				if err != nil {
					t.Fatalf("run = %v; the workloads are in, so it does not fail\n%s", err, stderr)
				}
				if got := deploymentsOf(t, f)["web"].containers(); len(got) != tc.doors {
					t.Errorf("web runs %q; want what the second reading said", got)
				}
				said := 0
				for line := range strings.SplitSeq(stderr, "\n") {
					if noticed(line) {
						said++
					}
				}
				if said != 1 {
					t.Errorf("stderr says it %d times; want once %q…%q:\n%s", said, tc.begins, tc.ends, stderr)
				}
				neverWritesTheRecord(t, f)
			})
		}
		t.Run(tc.name+"/the result", func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, tc.before)
			f.onApplyAt = func() { tc.change(f) }
			res := resultIn(t, deployedWith(t, f, output.ModeJSON))
			got := res.Notices
			if len(got) != len(tc.more)+1 || !slices.Equal(got[:len(tc.more)], tc.more) || !noticed(got[len(got)-1]) {
				t.Errorf("the notices are\n%s\nwant %q, then %q…%q and nothing that contradicts it", strings.Join(got, "\n"), tc.more, tc.begins, tc.ends)
			}
			for _, line := range got {
				if strings.Contains(line, "stops here") {
					t.Errorf("the run did not stop, and the result says so: %s", line)
				}
			}
			for _, app := range res.Apps {
				want := tc.public
				if app.Name != "web" {
					want = nil
				}
				if !slices.Equal(app.Public, want) {
					t.Errorf("the result says that %s is public at %q; want %q", app.Name, app.Public, want)
				}
			}
		})
	}
}

// recordReads is run's cluster with a log of who read the route record, and
// what was written between the reads.
type recordReads struct {
	*fakeRunCluster
	t   *testing.T
	as  kube.Identity
	log *[]string
}

func (c recordReads) say(what string) { *c.log = append(*c.log, string(c.as)+" "+what) }

func (c recordReads) ConfigMapData(ctx context.Context, ns, name string) (map[string]string, string, bool, error) {
	if ns+"/"+name == routesKey {
		c.say("reads the record")
	}
	return c.fakeRunCluster.ConfigMapData(ctx, ns, name)
}

func (c recordReads) Apply(ctx context.Context, m []byte) error {
	what := "meters"
	for name := range docsIn(c.t, string(m)) {
		switch {
		case strings.HasPrefix(name, "Job/fetch-"):
			what = "fetches"
		case strings.HasPrefix(name, "Job/build-"):
			what = "builds"
		case strings.HasPrefix(name, "Deployment/"):
			what = "deploys"
		}
	}
	c.say(what)
	return c.fakeRunCluster.Apply(ctx, m)
}

func (c recordReads) ApplyAt(ctx context.Context, m []byte, rv string) error {
	c.say("writes the policy")
	return c.fakeRunCluster.ApplyAt(ctx, m, rv)
}

// Who reads the route record, and when, in every mode. A reader asks for it
// before the read of the manifest, which bills, then reads it for the plan. The
// writer reads it for the plan where no reader does, and in every mode after the
// builds and before the policy, and once the applications are deployed.
func TestWhoReadsTheRouteRecordAndWhen(t *testing.T) {
	const reader, writer = "reader reads the record", "writer reads the record"
	deploys := []string{"writer builds", "writer builds", writer, "writer writes the policy", "writer deploys", writer}
	watched := func(f *fakeRunCluster, c *runCommand) (*runCommand, *[]string) {
		log := &[]string{}
		c.newCluster = func(ref clusterRef) (runCluster, error) { return recordReads{f, t, ref.Identity, log}, nil }
		c.newPlanReader = func(ref clusterRef) (runPlanReader, error) { return recordReads{f, t, ref.Identity, log}, nil }
		return c, log
	}
	check := func(t *testing.T, log []string, err error, want ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.DeleteFunc(slices.Clone(log), func(s string) bool { return s == "writer meters" }); !slices.Equal(got, want) {
			t.Errorf("the run did\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	for _, public := range []bool{false, true} {
		cluster := func() *fakeRunCluster {
			f := newFakeRun(twoAppManifest)
			if public {
				publish(f, webIsPublic(t))
			}
			return f
		}
		t.Run(fmt.Sprintf("--yes/public=%v", public), func(t *testing.T) {
			c, log := watched(cluster(), p1Cmd(nil))
			_, err := p1Run(t, c, "")
			check(t, *log, err, append([]string{"writer fetches", writer}, deploys...)...)
		})
		t.Run(fmt.Sprintf("a terminal, no reader route/public=%v", public), func(t *testing.T) {
			c, log := watched(cluster(), interactively(p1Cmd(nil)))
			_, err := p1Ask(t, c, "y\n")
			check(t, *log, err, append([]string{"writer fetches", writer}, deploys...)...)
		})
		t.Run(fmt.Sprintf("a terminal, with a reader/public=%v", public), func(t *testing.T) {
			c, log := watched(cluster(), interactively(p1Cmd(nil)))
			_, err := m3b8t1fGrantedAsk(t, c, "y\n")
			check(t, *log, err, append([]string{reader, "writer fetches", reader}, deploys...)...)
		})
		t.Run(fmt.Sprintf("--plan and --confirm/public=%v", public), func(t *testing.T) {
			r := newStageRig(t, nil)
			if public {
				publish(r.f, webIsPublic(t))
			}
			run := func(flags ...string) (plan.Document, []string, error) {
				c, log := watched(r.f, r.cmd(flags...))
				env, out, _ := testEnvBoth(r.dir, output.ModeJSON)
				if err := c.Run(t.Context(), env, stageArgs); err != nil || !strings.Contains(out.String(), `"digest"`) {
					return plan.Document{}, *log, err
				}
				return printedDocument(t, out.Bytes()), *log, nil
			}
			fetch, log, err := run("--plan")
			check(t, log, err)
			deploy, log, err := run("--confirm", fetch.Digest)
			check(t, log, err, reader, "writer fetches", reader)
			_, log, err = run("--confirm", deploy.Digest)
			check(t, log, err, append([]string{reader}, deploys...)...)
		})
	}
}

// A run that finds nothing changed says nothing about the last look.
func TestAnUnchangedRouteRecordIsNotSpokenOf(t *testing.T) {
	for _, record := range []string{"", webIsPublic(t)} {
		for _, mode := range publicModes() {
			f := newFakeRun(twoAppManifest)
			publish(f, record)
			stderr, err := mode.run(t, f)
			if err != nil || strings.Contains(stderr, "while the applications were being deployed") || strings.Contains(stderr, "could not be read again") {
				t.Errorf("%s, public=%v: run = %v\n%s", mode.name, record != "", err, stderr)
			}
		}
	}
}

// This machine recorded the namespace under another repository, and that
// repository's site is public there. --replace-repository does not lift the
// second refusal, so the first one must not advise it: the public address is
// what the run is refused for, with and without the flag.
func TestAPublicNamespaceIsRefusedBeforeItsRecordedRepository(t *testing.T) {
	const other = "https://github.com/example/another"
	run := func(t *testing.T, record string, flags ...string) (*fakeRunCluster, error) {
		t.Helper()
		dir := config.Dir(t.TempDir())
		runnableInstance(t, dir, stageName)
		if _, err := dir.UpdateInstanceMetadata(stageName, func(m *config.InstanceMetadata) error {
			m.Deployments = map[string]config.Deployment{"my-platform": {Repository: other}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		f := newFakeRun(twoAppManifest)
		publish(f, record)
		c, parsed := p1Cmd(f), withFlags(t, &runCommand{}, flags...)
		c.namespace, c.replaceRepository = parsed.namespace, parsed.replaceRepository
		env, _ := testEnv(dir, output.ModeHuman)
		return f, c.Run(t.Context(), env, runArgs)
	}
	theirs := recordOf(t, publicRoute("site.example", "my-platform", "web", originOf(t, stageName, "my-platform", other, "")))
	for _, flags := range [][]string{nil, {"--replace-repository"}} {
		f, err := run(t, theirs, flags...)
		if err == nil || !strings.HasPrefix(err.Error(), "https://site.example is public and leads into namespace ") || strings.Contains(err.Error(), "Pass --replace-repository") {
			t.Errorf("run %q = %v; want the refusal that names the public address", flags, err)
		}
		if builtAnything(t, f) {
			t.Errorf("run %q built or deployed", flags)
		}
	}

	const begins = `namespace "my-platform" in "p43" was deployed from https://github.com/example/another, and this run is https://github.com/example/my-platform. ` +
		`One namespace holds one repository: deploying this one there would replace the other's egress entries and reuse its applications' storage scopes. `
	// Nothing is public there: the advice works, and is what it was.
	_, err := run(t, "")
	if want := begins + "The manifest was read inside the instance; nothing was built or deployed. Pass --replace-repository to replace it, or --namespace to deploy beside it"; err == nil || err.Error() != want {
		t.Errorf("run = %v\nwant %s", err, want)
	}
	// Before the fetch this machine cannot ask, so the advice says when it works.
	f, err := run(t, theirs, "--namespace", "my-platform")
	if want := begins + "Nothing was read, built or deployed. Pass --replace-repository to replace it, " +
		"which works unless something in that namespace is public; or pass --namespace to deploy beside it"; err == nil || err.Error() != want || len(f.applied) != 0 {
		t.Errorf("run --namespace my-platform = %v, applying %d streams\nwant %s", err, len(f.applied), want)
	}
}

// stoppedBeforeThePolicy checks that a run built both images and then wrote
// nothing: no egress policy, no workload.
func stoppedBeforeThePolicy(t *testing.T, f *fakeRunCluster) {
	t.Helper()
	if got := appliedAfterTheBuilds(t, f); len(got) != 0 || len(builds(t, f)) != 2 || len(f.appliedAt) != 0 {
		t.Errorf("applied %q after the builds %q, the policy at %q; want the builds alone", got, builds(t, f), f.appliedAt)
	}
	neverWritesTheRecord(t, f)
}

// What changes in another namespace, or in the shared budget, is no business of
// this deployment: the run goes on.
func TestARouteOfAnotherNamespaceDoesNotStopTheRun(t *testing.T) {
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, webIsPublic(t))
			f.onBuild = func(string) {
				publish(f, strings.Replace(recordOf(t, publicRoute("site.example", "my-platform", "web", stageOrigin(t)),
					publicRoute("shop.example.org", "shop", "web", originOf(t, stageName, "shop", stageRepo, ""))),
					`"monthly_usd_cents": 1000`, `"monthly_usd_cents": 2000`, 1))
			}
			if stderr, err := mode.run(t, f); err != nil {
				t.Fatalf("run = %v\n%s", err, stderr)
			}
			if got := deploymentsOf(t, f)["web"].containers(); len(got) != 2 {
				t.Errorf("web runs %q; want its door too", got)
			}
		})
	}
}

// The workloads of an application that is not public are byte for byte the ones
// of an instance without a route record. The origin is the one line they have
// more than before ADR 0026.
func TestAnApplicationThatIsNotPublicRendersAsWithoutARecord(t *testing.T) {
	m := mustManifest(t, twoAppManifest)
	meta := &config.InstanceMetadata{Name: stageName}
	images := map[string]string{"api": "registry.example/app/my-platform/api@" + sha("e"), "web": "registry.example/app/my-platform/web@" + sha("f")}
	credentials := map[string]string{"api": "credential-api", "web": "credential-web"}
	render := func(record string) []kube.Document {
		doc := &routes.Document{Version: routes.Version}
		if record != "" {
			var err error
			if doc, err = routes.Parse([]byte(record)); err != nil {
				t.Fatal(err)
			}
		}
		p, err := publicPlan(doc, "my-platform", stageOrigin(t), m)
		if err != nil {
			t.Fatal(err)
		}
		b, err := (&runCommand{}).translate(meta, "my-platform", m, images, credentials, map[string]datasphere.Scope{}, nil, nil, p)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := kube.SplitStream(b)
		if err != nil {
			t.Fatal(err)
		}
		return docs
	}
	// of is the documents of api: the ones that name it, and no other.
	of := func(docs []kube.Document) []byte {
		var out []byte
		for _, d := range docs {
			if strings.Contains(d.Name, "api") {
				out = append(append(out, d.Raw...), "\n---\n"...)
			}
		}
		return out
	}
	without, with := of(render("")), of(render(webIsPublic(t)))
	if len(without) == 0 || !bytes.Equal(without, with) {
		t.Errorf("api renders differently beside a public web:\n%s\nwithout a record:\n%s", with, without)
	}
	if n := bytes.Count(without, []byte(routes.OriginLabel)); n != 1 {
		t.Errorf("api's documents hold the origin label %d times; want once, on its Pod", n)
	}
	for _, word := range []string{translate.DoorContainer, "readinessProbe", "preStop"} {
		if bytes.Contains(without, []byte(word)) {
			t.Errorf("api, which is not public, renders %s:\n%s", word, without)
		}
	}
}

// ADR 0026, *Cost*: a Pod is priced, not a container, and a Pod has a floor. So
// the door's requests are added to the application's before anything is priced.
// The application costs $3.70 a month there and the door $1.04 more.
func TestAPublicApplicationIsPricedWithItsDoor(t *testing.T) {
	m := mustManifest(t, twoAppManifest)
	meta := &config.InstanceMetadata{Name: stageName, CostLimit: config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}}
	doc, err := routes.Parse([]byte(webIsPublic(t)))
	if err != nil {
		t.Fatal(err)
	}
	public, err := publicPlan(doc, "my-platform", stageOrigin(t), m)
	if err != nil {
		t.Fatal(err)
	}
	plain, door := pricing.PodMonthlyUSD(100, 128), pricing.PodMonthlyUSD(125, 192)
	if p, d := fmt.Sprintf("%.2f", plain), fmt.Sprintf("%.2f", door-plain); p != "3.70" || d != "1.04" {
		t.Errorf("an application costs $%s a month and its door $%s more; ADR 0026 says $3.70 and $1.04", p, d)
	}

	before, after := deployCost(meta, floorNow(meta), m, notPublic(t, stageName, "my-platform")), deployCost(meta, floorNow(meta), m, public)
	if s := after.Standing[1]; s.What != "web" || s.CPUMilli != 125 || s.MemMiB != 192 || s.MonthCents != cents(door) || s.Replicas != appReplicas {
		t.Errorf("web is priced as %+v; want one Pod of 125m and 192 MiB at %d cents", s, cents(door))
	}
	// Two of USD 3.6956 are USD 7.39, so the second is a cent less than alone.
	if after.Standing[0] != before.Standing[0] || before.Standing[0].MonthCents != cents(plain) || before.Standing[1].MonthCents != cents(plain)-1 ||
		before.Standing[1].CPUMilli != 100 || before.Standing[1].MemMiB != 128 {
		t.Errorf("the applications that are not public are priced as %+v and %+v", before.Standing, after.Standing[0])
	}
	if got, want := after.FloorMonthCents-before.FloorMonthCents, cents(door-plain); got < want-1 || got > want+1 {
		t.Errorf("the door adds %d cents to the floor; want %d", got, want)
	}
	if got, want := applicationsMonthlyUSD(2, 1), plain+door; math.Abs(got-want) > 1e-9 {
		t.Errorf("two applications, one of them public, cost %.4f; want %.4f", got, want)
	}

	text := func(p publicApps) string {
		var b strings.Builder
		review{Instance: stageName, Manifest: m, Limit: config.CostLimit{Amount: 1, Currency: "USD", Period: "monthly"}, Floor: floorNow(meta), Public: p}.printCost(&b)
		return b.String()
	}
	with, without := text(public), text(notPublic(t, stageName, "my-platform"))
	for _, want := range []string{
		fmt.Sprintf("  running    ~USD %.2f/mo for 2 applications at 100m/128Mi\n             with the app's door in the Pod of 1 public application, at 25m/64Mi more\n", plain+door),
		"2 translated workloads (TechnoCore adapts these at 5.2), 1 of them public, with the app's door in the same Pod, which it does not adapt\n",
	} {
		if !strings.Contains(with, want) {
			t.Errorf("the review's cost does not say %q:\n%s", want, with)
		}
	}
	if want := fmt.Sprintf("  running    ~USD %.2f/mo for 2 applications at 100m/128Mi\n  instance ", 2*plain); !strings.Contains(without, want) ||
		!strings.Contains(without, "2 translated workloads (TechnoCore adapts these at 5.2)\n") || strings.Contains(without, "door") {
		t.Errorf("the cost of an instance without a route changed:\n%s", without)
	}
}

// ADR 0026 decision 11: a public application has a readiness check, so its
// rollout can fail because nothing answers on the port the door calls. Only a
// public application is told so.
func TestAPublicApplicationThatDoesNotGetReadyIsToldWhy(t *testing.T) {
	const want = "web is public, so it counts as ready only when something answers on port 8080 at the Pod's own address. " +
		"It may be that nothing answers there: the application may listen on another port, or on 127.0.0.1 alone. " +
		"If a version of it ran before this deploy, that one keeps serving visitors until the new one is ready. " +
		"But it can no longer reach any host outside the instance, because this deploy gave its credential to the new one. " +
		"Fix the application and run the command again.\n"
	f := newFakeRun(twoAppManifest)
	f.rolloutErr = errors.New("it is still waiting")
	publish(f, webIsPublic(t))
	// The running version's credential is in the policy, until this deploy.
	old := policy.HashCredential("the old version's credential")
	doc := &policy.Document{Version: policy.Version, Apps: []policy.App{{Name: "web", Namespace: "my-platform", CredentialSHA256: old, External: []parser.External{}}}}
	raw, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.configMaps[fldeploy.DefaultNamespace+"/"+fldeploy.PolicyConfigMap+"/"+fldeploy.PolicyKey] = string(raw)
	stderr, err := p1Run(t, p1Cmd(f), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "api did not roll out: it is still waiting\nweb did not roll out: it is still waiting\n"+want) ||
		strings.Count(stderr, "counts as ready only when") != 1 {
		t.Errorf("stderr:\n%s", stderr)
	}
	// What the message says about the old version is so.
	if strings.Contains(appliedWith(t, f, "name: "+fldeploy.PolicyConfigMap), old) {
		t.Error("guard: the policy still knows the old version's credential, so the message is not true")
	}
}

// The result of a run whose public application did not get ready says that, and
// nowhere that the new version is live. Where one of two is ready, each is said
// by its name.
func TestTheResultDoesNotCallAnApplicationLiveThatIsNotReady(t *testing.T) {
	const push = " Whoever can push to the repository can change what the public sees."
	for _, tc := range []struct {
		name     string
		notReady []string
		want     string
	}{
		{"both ready", nil, "Everybody on the internet now sees the new version of api, web." + push},
		{"neither ready", []string{"api", "web"}, "The new version of api, web is not live yet." + push},
		{"one ready", []string{"web"}, "Everybody on the internet now sees the new version of api. The new version of web is not live yet." + push},
	} {
		for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
			t.Run(fmt.Sprintf("%s/%v", tc.name, mode), func(t *testing.T) {
				f := newFakeRun(twoAppManifest)
				f.rolloutErrs = map[string]error{}
				for _, app := range tc.notReady {
					f.rolloutErrs["my-platform/"+app] = errors.New("it is still waiting")
				}
				publish(f, recordOf(t, publicRoute("site.example", "my-platform", "web", stageOrigin(t)), publicRoute("api.site.example", "my-platform", "api", stageOrigin(t))))
				out := deployedWith(t, f, mode)
				if mode == output.ModeHuman {
					if !strings.Contains(out, "\n"+tc.want+"\n") || strings.Contains(out, "as soon as this deploy is done") {
						t.Errorf("want %q in\n%s", tc.want, out)
					}
					return
				}
				res := resultIn(t, out)
				if !slices.Equal(res.Notices, []string{tc.want}) || !slices.Equal(res.NotReady, tc.notReady) {
					t.Errorf("notices %q beside not_ready %q; want %q", res.Notices, res.NotReady, tc.want)
				}
			})
		}
	}
}

// deployedWith is what a run --yes over f prints as its result, in mode.
func deployedWith(t *testing.T, f *fakeRunCluster, mode output.Mode) string {
	t.Helper()
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, stageName)
	env, out, errb := testEnvBoth(dir, mode)
	if err := p1Cmd(f).Run(t.Context(), env, runArgs); err != nil {
		t.Fatalf("run --yes = %v\n%s", err, errb)
	}
	return out.String()
}

func resultIn(t *testing.T, js string) runResult {
	t.Helper()
	var res runResult
	if err := json.Unmarshal([]byte(js), &res); err != nil {
		t.Fatalf("%v\n%s", err, js)
	}
	return res
}

// What run reads of a Deployment with the app's door beside the application: the
// application is the container with its name, wherever it
// stands, and the door's requests are not taken for the application's.
func TestAnApplicationWithADoorIsReadByItsOwnContainer(t *testing.T) {
	replicas := int32(1)
	st := cluster.DeploymentState{Present: true, Replicas: &replicas, Requests: map[string]cluster.Requests{
		translate.DoorContainer: {CPUMilli: 25, MemMiB: 64}, "web": {CPUMilli: 100, MemMiB: 128}}}
	a := classifyApp("my-platform", "web", st, nil, limitState{})
	if a.Err != nil || a.RequestsLive == nil || *a.RequestsLive != (plan.Requests{CPUMilli: 100, MemMiB: 128}) || a.state() != "" {
		t.Errorf("web beside its door reads as %+v", a)
	}
	delete(st.Requests, "web")
	if a := classifyApp("my-platform", "web", st, nil, limitState{}); a.Err == nil {
		t.Error("a Deployment with the door alone reads as the application")
	}
}

// The whole of it on an in-memory API server, through the real client and as
// the instance's reader: the record is read, web keeps its door, and the two
// containers of the running Pod are told apart.
func TestThePlanReadsTheRouteRecordAsTheReader(t *testing.T) {
	row, s, dir := runFixture(t)
	running := runDeployment("api", "250m", "512Mi", runClock.Add(-48*time.Hour), runClock.Add(-time.Hour))
	template := running["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	template["containers"] = append([]any{map[string]any{"name": translate.DoorContainer, "image": pubDoorImage,
		"resources": map[string]any{"requests": map[string]any{"cpu": "25m", "memory": "64Mi"}}}}, template["containers"].([]any)...)
	s.Put(running)
	origin := originOf(t, writeName, runTarget, stageRepo, "")
	s.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": routes.ConfigMapName, "namespace": routes.Namespace},
		"data": map[string]any{routes.Key: recordOf(t, publicRoute("site.example", runTarget, "api", origin))}})
	d, _ := runDeployPlan(t, dir, row, output.ModeJSON)
	b := decodedBound(t, d)
	apps := runFactOf(t, b).Apps
	if len(apps) != 2 || !slices.Equal(apps[0].Public, []string{"https://site.example"}) || len(apps[1].Public) != 0 {
		t.Errorf("the run fact's applications are %+v; want api alone public", apps)
	}
	resets := factsOf[plan.ApplicationResetFact](b)
	if len(resets) == 0 || resets[0].App != "api" || resets[0].RequestsLive == nil || *resets[0].RequestsLive != (plan.Requests{CPUMilli: 250, MemMiB: 512}) {
		t.Errorf("api, whose Pod has a door too, is read as %+v; want its own container's 250m and 512 MiB", resets)
	}
}

// A reader that was granted before ADR 0026 may not read the route record. Its
// refusal names the command that lets it, once, and nothing is deployed. run
// finds it out before the read of the manifest, which bills.
func TestAReaderGrantedBeforeTheRouteRecordIsToldWhatToRun(t *testing.T) {
	const sentence = "; run 'farcast reader grant atlas'"
	refused := func(t *testing.T, s *kubetest.Server, err error) {
		t.Helper()
		if err == nil || kindOf(classified(err)) != kindForbidden || strings.Count(err.Error(), sentence) != 1 || !strings.Contains(err.Error(), "read the instance's route record") {
			t.Errorf("refused with %v (kind %s); want forbidden, with %q once", err, kindOf(classified(err)), sentence)
		}
		for _, r := range appliedRequests(s) {
			if strings.Contains(r.Path, "/deployments/") || strings.Contains(r.Path, "/configmaps/") {
				t.Errorf("applied %s", r.Path)
			}
		}
	}
	beforeTheFetch := func(t *testing.T, s *kubetest.Server, err error) {
		t.Helper()
		if err == nil || !strings.HasSuffix(err.Error(), sentence+". Nothing was written.") {
			t.Errorf("refused with %v; want it to end with %q and that nothing was written", err, sentence)
		}
		if applied := appliedRequests(s); len(applied) != 0 {
			t.Errorf("applied %d documents first, the first at %s; the read of the manifest bills", len(applied), applied[0].Path)
		}
		for _, r := range s.Requests() {
			if r.As == "writer" {
				t.Errorf("the writer sent %s %s", r.Method, r.Path)
			}
		}
	}
	t.Run("run", func(t *testing.T) {
		row, s, dir := runFixture(t)
		s.Fail(http.MethodGet, routesPath, http.StatusForbidden, kube.Status{})
		fetch, _ := runPlan(t, dir, row, output.ModeJSON)
		env, out, _ := testEnvBoth(dir, output.ModeJSON)
		err := withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--confirm", fetch.Digest)...).Run(t.Context(), env, row.args)
		refused(t, s, err)
		if out.Len() != 0 {
			t.Errorf("it printed %s", out)
		}
		beforeTheFetch(t, s, err)
	})
	t.Run("run, in a terminal", func(t *testing.T) {
		row, s, dir := runFixture(t)
		s.Fail(http.MethodGet, routesPath, http.StatusForbidden, kube.Status{})
		env, out, errb := testEnvBoth(dir, output.ModeHuman)
		env.In = &typed{lines: []string{"y\n", "y\n"}}
		err := interactively(withFlags(t, row.cmd(), row.flags...).(*runCommand)).Run(t.Context(), env, row.args)
		refused(t, s, err)
		if out.Len() != 0 || strings.Contains(errb.String(), "Start the fetch Job") {
			t.Errorf("it asked before it refused:\n%s\n%s", errb, out)
		}
		beforeTheFetch(t, s, err)
	})
	t.Run("storage deploy", func(t *testing.T) {
		row := planCommandNamed(t, "storage deploy", "a first deploy")
		s, dir := planFixture(t, row)
		s.Fail(http.MethodGet, routesPath, http.StatusForbidden, kube.Status{})
		env, out, _ := testEnvBoth(dir, output.ModeJSON)
		refused(t, s, withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--plan")...).Run(t.Context(), env, row.args))
		if out.Len() != 0 {
			t.Errorf("it printed %s", out)
		}
	})
}

// ADR 0026 decision 3: --confirm binds what is public. A route opened between
// the plan and its confirmation is another plan.
func TestThePlanBindsWhatIsPublic(t *testing.T) {
	r := newStageRig(t, nil)
	d := r.deployPlan()
	if apps := runFactOf(t, decodedBound(t, d)).Apps; len(apps) != 2 || len(apps[0].Public)+len(apps[1].Public) != 0 {
		t.Fatalf("nothing is published, and the plan says %+v", apps)
	}
	publish(r.f, webIsPublic(t))
	_, _, err := r.confirm(d)
	if err == nil || kindOf(classified(err)) != kindPlanChanged || len(r.f.applied) != 0 {
		t.Errorf("--confirm after a route was opened = %v, applying %d streams; want plan_changed and nothing applied", err, len(r.f.applied))
	}
}

// Nothing but `farcast publish` writes the route record (ADR 0026 decision 2),
// except that 'farcast redeploy' puts the door's new image and its own number
// there. It has no way to open or close a hostname, or to change the budget: the
// one change it makes is routes.Replace.
func TestNothingButPublishWritesTheRouteRecord(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	changes, rendered := 0, 0
	// The whole call, with this one change in it and no other.
	replaces := regexp.MustCompile(`ecord\.Next\(routes\.Replace\([\w.]+(\(\))?\)\)`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "publish") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "redeploy") {
			all, replace := bytes.Count(b, []byte(".Next(")), len(replaces.FindAll(b, -1))
			if all != replace {
				t.Errorf("%s changes the route record %d times, and %d of them with routes.Replace", name, all, replace)
			}
			changes += replace
			rendered += bytes.Count(b, []byte("routes.RenderConfigMap"))
			continue
		}
		if bytes.Contains(b, []byte("routes.RenderConfigMap")) {
			t.Errorf("%s renders the route record", name)
		}
	}
	if changes != 2 || rendered != 1 { // the plan's and the command's, and the plan renders it itself
		t.Errorf("redeploy changes the route record in %d places, and renders it in %d", changes, rendered)
	}
}

// ---------------------------------------------------------------- storage deploy

// formRecord is a route record with one form, open or closed.
func formRecord(t *testing.T, open bool) string {
	t.Helper()
	const pages = `"kind": "pages"`
	good := webIsPublic(t)
	if !strings.Contains(good, pages) {
		t.Fatalf("the record has no %s:\n%s", pages, good)
	}
	return strings.Replace(good, pages, fmt.Sprintf(`"form": {"addresses": ["/ideas/new"], "open": %v, "daily": 5}, "kind": "form"`, open), 1)
}

// ADR 0026 decision 15: while the record holds a form, open or closed, storage
// deploy puts in no keyholder, because none of this farcast's limits what an
// application may store. A record it cannot read may hold one, so it refuses
// too. The refusal is a block of the plan, and nothing is spent.
func TestStorageDeployRefusesWhileTheRecordHoldsAForm(t *testing.T) {
	const form = `the route record of instance "atlas" holds a form, and no keyholder that this farcast deploys limits how much an application may store, ` +
		`so visitors could fill the instance's storage without end. Update farcast on this machine, and run the command again; nothing was deployed. `
	const unknown = ". It may hold a form, which no keyholder that this farcast deploys has a limit for; nothing was deployed"
	// The record's reader looks for a form before anything else, so here there
	// is none, and nothing says that there may be.
	const noForm = ". This farcast is too old for what the record holds. Update farcast on this machine, and run the command again. " +
		"No keyholder is deployed beside a record that this farcast cannot read whole; nothing was deployed"
	version2 := strings.Replace(webIsPublic(t), `"version": 1`, `"version": 2`, 1)
	for _, tc := range []struct {
		name, kind   string
		record       map[string]string
		begins, ends string
	}{
		{"an open form", kindVersionSkew, map[string]string{routes.Key: formRecord(t, true)}, form, ""},
		{"a closed form", kindVersionSkew, map[string]string{routes.Key: formRecord(t, false)}, form, ""},
		{"another version", kindVersionSkew, map[string]string{routes.Key: version2}, "the route record is written in version 2", unknown},
		{"another value for later", kindVersionSkew, map[string]string{routes.Key: strings.Replace(webIsPublic(t), `"port": 443`, `"port": 8443`, 1)},
			`the route record cannot be used here. In the route for "site.example", the port 8443`, noForm},
		{"carried paths", kindVersionSkew, map[string]string{routes.Key: strings.Replace(webIsPublic(t), `"carried_paths": false`, `"carried_paths": true`, 1)},
			`the route record cannot be used here. In the route for "site.example", a hostname that has carried paths`, noForm},
		{"not JSON", kindDocumentUnreadable, map[string]string{routes.Key: "{"}, "the route record cannot be read", unknown},
		{"without its key", kindDocumentUnreadable, map[string]string{"other": "{}"}, "the route record in the ConfigMap farcast-system/farcast-routes has no", unknown},
	} {
		refused := func(t *testing.T, r *storageRig, err error) {
			t.Helper()
			if err == nil || !strings.HasPrefix(err.Error(), tc.begins) || !strings.HasSuffix(err.Error(), tc.ends) ||
				(tc.ends == noForm && strings.Contains(err.Error(), "a form")) || kindOf(classified(err)) != tc.kind || exitCodeOf(err) != 1 {
				t.Errorf("storage deploy = %v (kind %s)\nwant %s…%s, %s", err, kindOf(classified(err)), tc.begins, tc.ends, tc.kind)
			}
			r.wroteNothing(t)
			if r.ps.exists {
				t.Error("the refused deploy wrote the key pin")
			}
		}
		t.Run(tc.name+"/--plan and its --confirm", func(t *testing.T) {
			r := newStorageRig(t, nil)
			r.ps.routes = tc.record
			d := r.plan(t)
			b := decodedBound(t, d)
			if len(b.Blocked) != 1 || b.Blocked[0].Kind != tc.kind || !strings.HasPrefix(b.Blocked[0].Message, tc.begins) || len(b.Facts) != 0 {
				t.Errorf("blocked %+v, %d facts; want the one block", b.Blocked, len(b.Facts))
			}
			_, _, err := r.run(t, "--confirm", d.Digest)
			refused(t, r, err)
			if r.writers != 0 || r.opened != 0 {
				t.Errorf("opened the writer %d times and the registry %d times", r.writers, r.opened)
			}
		})
		t.Run(tc.name+"/--yes", func(t *testing.T) {
			r := newStorageRig(t, nil)
			r.ps.routes = tc.record
			_, _, err := r.run(t, "--yes")
			refused(t, r, err)
		})
		for _, reader := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/a terminal, reader=%v", tc.name, reader), func(t *testing.T) {
				r := newStorageRig(t, nil)
				if !reader {
					m3b8bNoReaderRoute(t, r.dir, writeName)
				}
				r.ps.routes = tc.record
				log := &m3b8bLog{}
				env, _, _ := m3b8bAsk(t, r.dir, log, "y")
				refused(t, r, m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName}))
				if reader && slices.Contains(log.Events(), "asked") {
					t.Error("the refused deploy asked first")
				}
			})
		}
		// The record is read again beside the pin, by the writer, before
		// anything is touched.
		t.Run(tc.name+"/after the plan", func(t *testing.T) {
			r := newStorageRig(t, nil)
			d := r.plan(t)
			r.onWriter = func() { r.ps.routes = tc.record }
			_, _, err := r.run(t, "--confirm", d.Digest)
			if r.writers != 1 {
				t.Fatalf("guard: the writer opened %d times", r.writers)
			}
			refused(t, r, err)
		})
	}
}

// A record without a form changes nothing, and neither does no record at all:
// the plan is the same, byte for byte, and it is carried out.
func TestStorageDeployIgnoresARecordWithoutAForm(t *testing.T) {
	r := newStorageRig(t, nil)
	without := r.plan(t)
	for name, record := range map[string]map[string]string{
		"none":       nil,
		"pages only": {routes.Key: webIsPublic(t)},
		"no route":   {routes.Key: recordOf(t)},
	} {
		t.Run(name, func(t *testing.T) {
			r := newStorageRig(t, nil)
			r.ps.routes = record
			b := decodedBound(t, r.plan(t))
			if len(b.Blocked) != 0 || len(b.Facts) != len(decodedBound(t, without).Facts) {
				t.Errorf("blocked %+v, %d facts; want no block and the same facts", b.Blocked, len(b.Facts))
			}
			if _, stderr, err := r.run(t, "--confirm", r.plan(t).Digest); err != nil || !r.ps.exists {
				t.Errorf("--confirm = %v\n%s", err, stderr)
			}
		})
	}
}

// A read of the record that fails is an error and never "no form".
func TestStorageDeployStopsWhenTheRouteRecordCannotBeFetched(t *testing.T) {
	r := newStorageRig(t, nil)
	d := r.plan(t)
	const want = "read the instance's route record: the API server is unavailable; nothing was deployed"
	r.ps.failRoutes = errors.New("the API server is unavailable")
	for _, flags := range [][]string{{"--plan"}, {"--yes"}, {"--confirm", d.Digest}} {
		if _, _, err := r.run(t, flags...); err == nil || err.Error() != want {
			t.Errorf("storage deploy %q = %v; want %q", flags, err, want)
		}
	}
	// And at the second reading, as the writer.
	r.ps.failRoutes = nil
	r.onWriter = func() { r.ps.failRoutes = errors.New("the API server is unavailable") }
	if _, _, err := r.run(t, "--confirm", d.Digest); err == nil || err.Error() != want {
		t.Errorf("--confirm whose second reading fails = %v; want %q", err, want)
	}
	r.wroteNothing(t)
}

// At the limit a run of a public application is still held by the cost gate:
// being public changes nothing about it.
func TestAPublicApplicationIsNoWayAroundTheCostLimit(t *testing.T) {
	f := newFakeRun(twoAppManifest)
	withLedger(f, savedCheckpoint(t, cost.LevelReached.String(), freshAt))
	publish(f, webIsPublic(t))
	_, err := p1Run(t, p1Cmd(f), "")
	refusedByTheGate(t, err, gateText("limit reached", "", msgNothingBuilt))
	if builtAnything(t, f) {
		t.Errorf("built or deployed at the limit: %v", appliedKinds(t, f))
	}
}

// publicPlan on its own: the applications by name, their addresses sorted, and
// what is left out.
func TestPublicPlan(t *testing.T) {
	m := parser.Manifest{Name: "my-platform", Apps: []parser.App{{Name: "api"}, {Name: "web"}}}
	doc, err := routes.Parse([]byte(recordOf(t, publicRoute("www.site.example", "my-platform", "web", stageOrigin(t)), publicRoute("site.example", "my-platform", "web", stageOrigin(t)),
		publicRoute("old.site.example", "my-platform", "old", stageOrigin(t)), publicRoute("web.example.org", "jobs", "web", stageOrigin(t)))))
	if err != nil {
		t.Fatal(err)
	}
	p, err := publicPlan(doc, "my-platform", stageOrigin(t), m)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.doors) != 1 || p.doors["web"] != (translate.Door{Image: pubDoorImage}) || len(p.addresses) != 1 ||
		!slices.Equal(p.addresses["web"], []string{"https://site.example", "https://www.site.example"}) {
		t.Errorf("doors %+v, addresses %+v; want web's alone", p.doors, p.addresses)
	}
	if len(p.left) != 1 || p.left[0].Application != "old" || len(p.here) != 3 || p.origin != stageOrigin(t) {
		t.Errorf("left %+v of %+v", p.left, p.here)
	}
	if none, err := publicPlan(&routes.Document{Version: routes.Version}, "my-platform", stageOrigin(t), m); err != nil || len(none.doors)+len(none.left)+len(none.here)+len(none.notices()) != 0 {
		t.Errorf("an instance without a route has %+v (%v)", none, err)
	}
}
