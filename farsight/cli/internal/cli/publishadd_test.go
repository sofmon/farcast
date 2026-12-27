package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

var addArgs = []string{writeName, pubURL}

// reserved is an instance whose address is reserved, on which TechnoCore and the
// renewer work.
func (r *publishRig) reserved(t *testing.T) *publishRig {
	t.Helper()
	r.keep(t, func(m *config.InstanceMetadata) {
		if m.Public == nil {
			m.Public = new(config.Public)
		}
		m.Public.Show(pubName, r.now)
		m.Public.TakeLine(pubName, pubNumber)
	})
	r.waited = func() { r.partsLook(t) }
	return r
}

// add is `publish add` of site.example with every question answered yes.
func (r *publishRig) add(t *testing.T, flags ...string) answered {
	t.Helper()
	return r.addAt(t, addArgs, flags...)
}

func (r *publishRig) addAt(t *testing.T, args []string, flags ...string) answered {
	t.Helper()
	return r.run(t, output.ModeJSON, r.adder(t, flags...), args, []string{"y\n", "y\n", "y\n"})
}

func (r *publishRig) mustAdd(t *testing.T, flags ...string) publishAddResult {
	t.Helper()
	got := r.add(t, flags...)
	if got.err != nil {
		t.Fatalf("add: %v\n%s", got.err, got.stderr)
	}
	return printedAs[publishAddResult](t, got.stdout)
}

// secretIn is one file of a Secret that is stored, nil when it is not there.
func (r *publishRig) secretIn(t *testing.T, ns, name, file string) []byte {
	t.Helper()
	v := storedAs[struct{ Data map[string]string }](t, r.s, "v1", "Secret", ns, name).Data[file]
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// isOpen checks an instance on which the hostnames lead to shop/web and nothing
// else is public: everything is there, and every key belongs to its other half.
func (r *publishRig) isOpen(t *testing.T, hostnames ...string) {
	t.Helper()
	d := r.routes(t)
	var open []string
	for _, route := range d.Routes {
		open = append(open, route.Hostname)
		p := route.Paths[0]
		if p.Namespace+"/"+p.Application != pubAppAt || p.Origin != shopOrigin(t) || p.Kind != routes.KindPages || p.Path != "/" {
			t.Errorf("%s leads to %+v", route.Hostname, p)
		}
		if got := linePublicOf(t, r.secretIn(t, "shop", "farcast-door-key-web", doorrules.KeyFile)); got != p.DoorKey {
			t.Errorf("the key of the app's door is not the one that the route record names")
		}
	}
	if slices.Sort(open); !slices.Equal(open, slices.Sorted(slices.Values(hostnames))) {
		t.Errorf("open are %v, want %v", open, hostnames)
	}
	if got := linePublicOf(t, r.secretIn(t, routes.Namespace, deploy.LineSecret, deploy.LineKeyFile)); got != d.EntranceKey {
		t.Error("the entrance's key for the counting line is not the one that the route record names")
	}
	rules := r.doorRules(t, "web")
	var known []string
	for _, h := range rules.Hostnames {
		known = append(known, h.Hostname)
	}
	if slices.Sort(known); !slices.Equal(known, open) || !slices.Equal(rules.EntranceKeys, []string{d.EntranceKey}) {
		t.Errorf("the rules of the app's door are %+v", rules)
	}
	if !r.hasDoor(t, "web") || !r.admits(t, "web") || len(r.secrets(t, "web")) != 2 {
		t.Errorf("the application has the app's door: %v, admits the entrance: %v, Secrets: %v", r.hasDoor(t, "web"), r.admits(t, "web"), r.secrets(t, "web"))
	}
	if r.copies(t, deploy.Entrance) != 1 || r.copies(t, deploy.Renewer) != 1 {
		t.Error("the visitors' entrance or the certificate renewer has no copy")
	}
	service := storedAs[struct {
		Metadata struct{ Annotations map[string]string }
		Spec     struct{ Type string }
	}](t, r.s, "v1", "Service", routes.Namespace, deploy.Entrance)
	if service.Spec.Type != "LoadBalancer" || !slices.Contains(slices.Collect(mapValues(service.Metadata.Annotations)), d.AddressName) {
		t.Errorf("the entrance's Service is %+v", service)
	}
	for _, name := range []string{deploy.EntranceLeaseSecret, deploy.MeterLeaseSecret, tcdeploy.ConcourseSecretName} {
		if r.s.Stored("v1", "Secret", routes.Namespace, name) == nil {
			t.Errorf("there is no Secret %s", name)
		}
	}

	account := order.Account{Address: d.ACMEAccount}
	key, err := order.ParseAccountKey(r.secretIn(t, routes.Namespace, deploy.AccountSecret, order.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	account.Key = key
	if at := string(r.secretIn(t, routes.Namespace, deploy.AccountSecret, order.AddressFile)); strings.TrimSpace(at) != d.ACMEAccount {
		t.Errorf("the renewer's account is %q, and the record's %q", at, d.ACMEAccount)
	}
	a, err := authority.ByAccount(d.ACMEAccount)
	if err != nil {
		t.Fatal(err)
	}
	_, way := r.authority(t, a.Name)
	if at, err := order.New(a, "", key, way).Open(t.Context(), "https://"+a.Host+"/terms", "none", []byte("none")); err != nil || at != d.ACMEAccount {
		t.Errorf("the renewer's key belongs to the account %q, %v", at, err)
	}
	doc, err := parseEgressPolicy(r.value(t, fldeploy.PolicyConfigMap, fldeploy.PolicyKey))
	if err != nil {
		t.Fatal(err)
	}
	proxy := string(r.secretIn(t, routes.Namespace, deploy.EgressSecret, "proxy"))
	i := slices.IndexFunc(doc.Apps, func(a policy.App) bool { return a.Name == deploy.Renewer })
	if i < 0 || len(doc.Apps) != 2 || len(doc.Apps[i].External) != 1 || doc.Apps[i].External[0].Host != a.Host {
		t.Errorf("FatLine's policy has %+v", doc.Apps)
	} else if _, rest, _ := strings.Cut(proxy, deploy.Renewer+":"); policy.HashCredential(rest[:strings.Index(rest, "@")]) != doc.Apps[i].CredentialSHA256 {
		t.Error("the renewer's credential is not the one in FatLine's policy")
	}

	m := r.kept(t)
	if m.Public.AccountHere() != d.ACMEAccount {
		t.Errorf("this machine keeps the account %q", m.Public.AccountHere())
	}
	files, err := r.dir.PublicKeys(writeName)
	if err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
		t.Errorf("this machine keeps the key files %v, %v", files, err)
	}
	if known, _ := m.Public.Of(d.AddressName); known.Line || known.Address != d.Address {
		t.Errorf("this machine keeps of the address: %+v", known)
	}
}

func mapValues[K comparable, V any](m map[K]V) func(func(V) bool) {
	return func(yield func(V) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

func linePublicOf(t *testing.T, private []byte) string {
	t.Helper()
	key, err := doorrules.ParseKey(private)
	if err != nil {
		t.Fatalf("not a key: %v", err)
	}
	_, public, err := doorrules.EncodeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return public
}

// The plan names every write that the opening sends, in the same order, and
// --confirm sends them. No key of a plan ever reaches the cluster.
func TestPublishAddDoesWhatItsPlanSays(t *testing.T) {
	r := newPublishRig(t).reserved(t)
	shown := r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--plan")...), addArgs, nil)
	if shown.err != nil {
		t.Fatal(shown.err)
	}
	r.quiet(t)
	if len(r.builder.embedded) > 0 || r.cloud.asked > 0 {
		t.Fatal("a plan pushed an image or asked for a one-time secret")
	}
	if files, err := r.dir.PublicKeys(writeName); err != nil || len(files) > 0 {
		t.Fatalf("a plan made the key files %v, %v", files, err)
	}
	p, b := r.planned(t, addArgs, addFlags...)
	digest := printedAs[struct{ Digest string }](t, shown.stdout).Digest
	if again := digestOfBound(t, b); again != digest {
		t.Fatalf("the plan's digest is %s, and the one made again %s", digest, again)
	}
	if len(b.Blocked) > 0 {
		t.Fatalf("the plan is blocked: %+v", b.Blocked)
	}

	got := r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--confirm", digest)...), addArgs, nil)
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	// The plan's reader may not read the rules of the app's door, so the plan does
	// not know that there are none yet.
	want, sent := plannedWrites(t, b.Facts), r.written()
	rules := " /api/v1/namespaces/shop/configmaps/farcast-door-web"
	if i := slices.Index(sent, "POST"+rules); i < 0 {
		t.Error("the rules of the app's door were not made")
	} else if sent[i] = "PATCH" + rules; !slices.Equal(want, sent) {
		t.Errorf("the plan names\n%s\nand the command sent\n%s", strings.Join(want, "\n"), strings.Join(sent, "\n"))
	}
	r.isOpen(t, pubHost)
	if len(r.builder.embedded) != 3 {
		t.Errorf("%d images were pushed", len(r.builder.embedded))
	}
	if m := r.kept(t); m.SystemImages["concourse-door"].Image != r.routes(t).DoorImage || m.SystemImages["concourse-entrance"].Image == "" || m.SystemImages["concourse-renewer"].Image == "" {
		t.Errorf("this machine keeps the images %+v", m.SystemImages)
	}

	res := printedAs[publishAddResult](t, got.stdout)
	account := r.routes(t).ACMEAccount
	result := publishAddResult{Instance: writeName, Hostname: pubHost, Application: pubAppAt, Address: pubNumber, siteState: siteState{State: "open"}, Authority: "google", Browsers: true,
		DNS: []dnsRecord{
			{pubHost, "A", pubNumber},
			{pubHost, "CAA", `0 issue "pki.goog; accounturi=` + account + `"`},
			{"_validation-persist." + pubHost, "TXT", "pki.goog; accounturi=" + account},
		}}
	if fmt.Sprintf("%+v", res) != fmt.Sprintf("%+v", result) {
		t.Errorf("the result is\n%+v, want\n%+v", res, result)
	}

	keys, err := planKeys(p.decision.authority)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range r.s.Requests() {
		for _, fixed := range []string{keys.linePublic, keys.doorPublic, base64.StdEncoding.EncodeToString(keys.line), base64.StdEncoding.EncodeToString(keys.door), "farcast-placeholder", keys.account.Address + `"`} {
			if isWrite(q) && strings.Contains(string(q.Body), fixed) {
				t.Errorf("%s %s carries a key of a plan", q.Method, q.Path)
			}
		}
	}
}

// planned is the plan of a command line, made without printing it.
func (r *publishRig) planned(t *testing.T, args []string, flags ...string) (preparedAdd, plan.Bound) {
	t.Helper()
	c := r.adder(t, flags...)
	c.ensureDefaults()
	q, err := c.request(args)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := publishReaderDefault(clusterRef{Dir: r.dir, Meta: r.kept(t), Identity: kube.Reader})
	if err != nil {
		t.Fatal(err)
	}
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	meta := r.kept(t)
	p, err := c.prepare(t.Context(), env, rd, kube.Reader, meta, q)
	if err != nil {
		t.Fatal(err)
	}
	var images publicImages
	if len(p.refused) == 0 && p.decision.first {
		if images, err = c.decideImages(t.Context(), env, meta, consentPlan); err != nil {
			t.Fatal(err)
		}
	}
	b, err := p.plan(meta, c.options(q), images)
	if err != nil {
		t.Fatal(err)
	}
	return p, b
}

// addWrites is the number of writes that open the first hostname.
const addWrites = 27

// An opening that ends before any of its writes is finished by the same command,
// and leaves the same as one that was not stopped. `publish rm` takes away what
// a stopped one left.
func TestAStoppedPublishAddIsFinishedOrTakenAway(t *testing.T) {
	stopped := func(t *testing.T, n int) *publishRig {
		r := newPublishRig(t).reserved(t)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		r.stopAt(n, func(kubetest.Request) { stop() })
		env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
		env.In = types("y\n", "y\n")
		err := r.adder(t, addFlags...).Run(ctx, env, addArgs)
		if err == nil {
			t.Fatalf("a command that was stopped ended well\n%s", errb)
		}
		// What costs money now is said, wherever it stopped.
		says := err.Error()
		if run := strings.Contains(says, "may run by now, and cost about USD "); strings.Count(says, "about $0.24 a day") != 1 || !run && r.copies(t, deploy.Renewer) > 0 || run && n < addWrites/2 {
			t.Errorf("stopped before write %d it says: %v", n+1, err)
		}
		r.before = nil
		return r
	}
	for n := range addWrites {
		t.Run(fmt.Sprintf("before write %d, and again", n+1), func(t *testing.T) {
			t.Parallel()
			r := stopped(t, n)
			r.mustAdd(t, addFlags...)
			r.isOpen(t, pubHost)
			if r.cloud.asked > 1 {
				t.Errorf("the command asked for %d one-time secrets", r.cloud.asked)
			}
		})
		t.Run(fmt.Sprintf("before write %d, and rm", n+1), func(t *testing.T) {
			t.Parallel()
			r := stopped(t, n)
			if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
				t.Fatalf("rm: %v", got.err)
			}
			if n == 0 {
				if r.routes(t).EverPublished() {
					t.Error("something was written before the first write")
				}
				return
			}
			if r.hasDoor(t, "web") || len(r.secrets(t, "web")) > 0 || r.copies(t, deploy.Entrance) > 0 || r.copies(t, deploy.Renewer) > 0 || r.wayOut(t) {
				t.Errorf("rm left something: the app's door %v, %v, %d copies of the entrance, %d of the renewer, its way out %v",
					r.hasDoor(t, "web"), r.secrets(t, "web"), r.copies(t, deploy.Entrance), r.copies(t, deploy.Renewer), r.wayOut(t))
			}
		})
	}
	r := newPublishRig(t).reserved(t)
	r.mustAdd(t, addFlags...)
	if n := len(r.written()); n != addWrites {
		t.Errorf("a first site takes %d writes, and the test stops before %d", n, addWrites)
	}
}

// Another publish command that writes the route record in between wins: this one
// stops before its next write, and what the other one wrote stays.
func TestPublishAddStopsWhenAnotherCommandWrites(t *testing.T) {
	for n := 1; n < addWrites; n++ {
		t.Run(fmt.Sprintf("before write %d", n+1), func(t *testing.T) {
			r := newPublishRig(t).reserved(t)
			left := n
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if isWrite(q) {
					if left--; left == -1 {
						r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Former = append(d.Former, otherHost) })
					}
				}
				return 0, nil, false
			}
			got := r.add(t, addFlags...)
			if !errors.Is(got.err, errRecordMoved) {
				t.Fatalf("the command ended with %v", got.err)
			}
			if d := r.routes(t); len(d.Routes) > 0 || !slices.Contains(d.Former, otherHost) {
				t.Errorf("the other command's record is gone: %+v", d)
			}
		})
	}
}

// A second hostname takes what is there: no image, no account, and the
// application does not restart. Another application gets its own door.
func TestPublishAddOfAnotherHostname(t *testing.T) {
	others := []string{writeName, "https://" + otherHost}
	t.Run("of the same application", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.mustAdd(t, addFlags...)
		r.mark = len(r.s.Requests())
		pushed, asked := len(r.builder.embedded), r.cloud.asked
		got := r.addAt(t, others, "--app", pubAppAt)
		if got.err != nil {
			t.Fatal(got.err)
		}
		want := []string{"PATCH /api/v1/namespaces/farcast-system/configmaps/farcast-routes", "PATCH /api/v1/namespaces/shop/configmaps/farcast-door-web",
			"PATCH /apis/networking.k8s.io/v1/namespaces/shop/networkpolicies/farcast-door-web", "PATCH /api/v1/namespaces/farcast-system/configmaps/farcast-routes"}
		if !slices.Equal(r.written(), want) {
			t.Errorf("it wrote %v, want %v", r.written(), want)
		}
		if len(r.builder.embedded) != pushed || r.cloud.asked != asked || strings.Contains(got.stderr, "restarts once") || strings.Contains(got.stderr, "agreement") {
			t.Errorf("it did more than a second hostname needs\n%s", got.stderr)
		}
		r.isOpen(t, pubHost, otherHost)
	})
	t.Run("of another application", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.app(deployment("shop", "api", 2, map[string]any{"app.kubernetes.io/part-of": "shop"}, map[string]any{routes.OriginLabel: shopOrigin(t)},
			map[string]any{"name": "api", "image": "registry.example/api@" + sha("c"), "resources": requestsFor("50m", "64Mi")}))
		r.mustAdd(t, addFlags...)
		got := r.addAt(t, others, "--app", "shop/api")
		if got.err != nil {
			t.Fatal(got.err)
		}
		r.isOpenOnly(t, pubHost)
		to, _ := pathOf(r.routes(t), otherHost)
		if key := linePublicOf(t, r.secretIn(t, "shop", "farcast-door-key-api", doorrules.KeyFile)); to.DoorKey != key {
			t.Error("the record does not name the key of the second app's door")
		}
		if web, _ := pathOf(r.routes(t), pubHost); web.DoorKey == to.DoorKey {
			t.Error("two applications share one key")
		}
		if h := r.doorRules(t, "api").Hostnames; len(h) != 1 || h[0].Hostname != otherHost {
			t.Errorf("the second app's door knows %v", h)
		}
		if !r.hasDoor(t, "api") || !r.admits(t, "api") {
			t.Error("the second application has no door, or its policy does not admit the entrance")
		}
		if d := storedAs[storedDeployment](t, r.s, "apps/v1", "Deployment", "shop", "api"); d.Spec.Replicas == nil || *d.Spec.Replicas != 1 {
			t.Error("the second application did not go back to one copy")
		}
	})
	t.Run("while a rekey is not finished", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.mustAdd(t, addFlags...)
		older := publicRoute("x.example", "shop", "web", shopOrigin(t)).Paths[0].DoorKey
		rules := r.doorRules(t, "web")
		rules.EntranceKeys = append(rules.EntranceKeys, older)
		raw, err := translate.RenderDoorRules("shop", "web", "shop", rules, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.writer(t).Apply(t.Context(), raw); err != nil {
			t.Fatal(err)
		}
		if got := r.addAt(t, others, "--app", pubAppAt); got.err != nil {
			t.Fatal(got.err)
		}
		if keys := r.doorRules(t, "web").EntranceKeys; len(keys) != 2 || !slices.Contains(keys, older) {
			t.Errorf("the app's door trusts %d keys, and the rekey needs both", len(keys))
		}
	})
}

// isOpenOnly is isOpen for one hostname of several.
func (r *publishRig) isOpenOnly(t *testing.T, hostname string) {
	t.Helper()
	to, open := pathOf(r.routes(t), hostname)
	if !open || to.Application != "web" || !r.hasDoor(t, "web") || !r.admits(t, "web") {
		t.Errorf("%s is not open any more", hostname)
	}
}

// Each question can be answered with no, and nothing is written then.
func TestPublishAddAsks(t *testing.T) {
	const agreement, question = "Do you accept it? [y/N]", "Open https://site.example to everybody on the internet, leading to shop/web? [y/N]"
	for _, c := range []struct {
		name  string
		lines []string
		asked []string
		not   string
	}{
		{"no to the agreement", []string{"n\n"}, []string{agreement}, question},
		{"no to the question", []string{"y\n", "\n"}, []string{agreement, question}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t).reserved(t)
			got := r.run(t, output.ModeHuman, r.adder(t, addFlags...), addArgs, c.lines)
			if got.err != nil || got.stdout != "" || !strings.Contains(got.stderr, "Aborted. Nothing was written.") ||
				!strings.Contains(got.stderr, "The reserved address 203.0.113.10 costs about $0.24 a day until a site uses it.") {
				t.Errorf("it ended with %v and printed %q\n%s", got.err, got.stdout, got.stderr)
			}
			r.quiet(t)
			if files, _ := r.dir.PublicKeys(writeName); len(files) > 0 || r.cloud.asked > 0 || len(r.builder.embedded) > 0 {
				t.Error("something was made before the yes")
			}
			for _, a := range c.asked {
				if !strings.Contains(got.stderr, a) {
					t.Errorf("it did not ask %q", a)
				}
			}
			if c.not != "" && strings.Contains(got.stderr, c.not) {
				t.Errorf("after a no it asked %q", c.not)
			}
		})
	}

	// What the question says is in the plan's notices too, word for word.
	r := newPublishRig(t).reserved(t)
	got := r.run(t, output.ModeHuman, r.adder(t, addFlags...), addArgs, []string{"n\n"})
	said := strings.Join(strings.Fields(got.stderr), " ")
	_, b := r.planned(t, addArgs, addFlags...)
	n := 0
	for _, f := range b.Facts {
		if notice, ok := f.(plan.NoticeFact); ok {
			n++
			if !strings.Contains(said, strings.Join(strings.Fields(notice.Text), " ")) {
				t.Errorf("the terminal does not say %q", notice.Text)
			}
		}
	}
	for _, w := range []string{"mail.example.com", "login", "USD 10.00", "97 GiB", "no such limit", "restarts once", "for good", "counts for every name below it", "At most a tenth of it goes in one day", "USD 96.25 with the whole budget", "site.example has no address in DNS now"} {
		if !strings.Contains(said, w) {
			t.Errorf("the question does not say %q", w)
		}
	}
	if n < 10 {
		t.Errorf("the plan has %d notices", n)
	}
}

// What the operator answered holds for what they saw. When the instance changed
// since, nothing is written.
func TestPublishAddOfAnInstanceThatChanged(t *testing.T) {
	redeployed := func(t *testing.T, r *publishRig) {
		r.app(shopWeb(t, func(d map[string]any) {
			containersOf(d)[0].(map[string]any)["image"] = "registry.example/web@" + sha("9")
		}))
	}
	t.Run("after the plan", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		shown := r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--plan")...), addArgs, nil)
		redeployed(t, r)
		r.mark = len(r.s.Requests())
		got := r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--confirm", printedAs[struct{ Digest string }](t, shown.stdout).Digest)...), addArgs, nil)
		if kindOf(classified(got.err)) != kindPlanChanged || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
	t.Run("after the yes", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.As == "writer" {
				r.before = nil
				redeployed(t, r)
			}
			return 0, nil, false
		}
		got := r.add(t, addFlags...)
		if kindOf(classified(got.err)) != kindPlanChanged || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
	t.Run("it is the first one now", func(t *testing.T) {
		r := opened(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.As == "writer" {
				r.before = nil
				r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Routes = nil; d.Former = append(d.Former, pubHost) })
			}
			return 0, nil, false
		}
		got := r.addAt(t, []string{writeName, "https://" + otherHost}, withFlagsOf()...)
		if kindOf(classified(got.err)) != kindPlanChanged || strings.Contains(got.err.Error(), "not valid") || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
	t.Run("the release of the instance", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.As == "reader" && strings.HasSuffix(q.Path, fldeploy.PolicyConfigMap) {
				r.before = nil
				r.keep(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
			}
			return 0, nil, false
		}
		if got := r.add(t, addFlags...); got.err == nil || !strings.Contains(got.err.Error(), "release") || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
}

// slowWriter is a writer whose waits end as the test says.
type slowWriter struct {
	publicWriter
	rollout error // of the application with its door, once
	failed  *bool
	why     cluster.NotReady
	noPod   bool
	address string
	noneYet bool
}

func (w slowWriter) RolloutStatus(ctx context.Context, ns, name string, timeout time.Duration) error {
	if w.rollout != nil && ns == "shop" && !*w.failed {
		*w.failed = true
		return fmt.Errorf("the rollout: %w", w.rollout)
	}
	return w.publicWriter.RolloutStatus(ctx, ns, name, timeout)
}

func (w slowWriter) WhyNotReady(context.Context, string, string) (cluster.NotReady, bool, error) {
	return w.why, !w.noPod, nil
}

func (w slowWriter) WaitExternalIP(ctx context.Context, ns, name string, timeout time.Duration) (string, error) {
	switch {
	case w.noneYet:
		return "", fmt.Errorf("the balancer: %w", kube.ErrTimedOut)
	case w.address != "":
		return w.address, nil
	}
	return w.publicWriter.WaitExternalIP(ctx, ns, name, timeout)
}

// An application that does not come back with the app's door, and a load balancer
// that does not get the reserved address, leave nothing behind: the application
// runs as before, and nothing costs money but the address.
func TestAPublishAddThatFailsCleansUp(t *testing.T) {
	stalled := kube.ErrRolloutStalled
	for _, c := range []struct {
		name    string
		w       slowWriter
		kind    string
		says    []string
		forgets bool // the address may be gone
	}{
		{"nothing answers on 8080", slowWriter{rollout: stalled, why: cluster.NotReady{Container: translate.DoorContainer, DoorAlone: true}}, kindRolloutStalled,
			[]string{"shop/web runs, but nothing in it answers on port 8080", "127.0.0.1 alone"}, false},
		{"it ends again and again", slowWriter{rollout: stalled, why: cluster.NotReady{Container: translate.DoorContainer, DoorAlone: true, AppLast: "OOMKilled"}}, kindRolloutStalled,
			[]string{"shop/web ends again and again (OOMKilled)"}, false},
		{"no Pod came", slowWriter{rollout: kube.ErrTimedOut, noPod: true}, kindRolloutStalled,
			[]string{"the Pod of shop/web with the app's door did not start within 5 minutes"}, false},
		{"its own container waits", slowWriter{rollout: stalled, why: cluster.NotReady{Container: "web", Reason: "ImagePullBackOff"}}, kindRolloutStalled,
			[]string{"the container web in the Pod of shop/web was not ready within 5 minutes: ImagePullBackOff"}, false},
		{"another address", slowWriter{address: "203.0.113.99"}, kindClusterRejected,
			[]string{"the load balancer has the address 203.0.113.99, and 203.0.113.10 was reserved"}, true},
		{"no address", slowWriter{noneYet: true}, kindTimeout,
			[]string{"the load balancer got no address within 5 minutes"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t).reserved(t)
			a := r.adder(t, addFlags...)
			a.newWriter = func(ref clusterRef) (publicWriter, error) {
				cl, err := publishWriterDefault(ref)
				c.w.publicWriter, c.w.failed = cl, new(bool)
				return c.w, err
			}
			got := r.run(t, output.ModeHuman, a, addArgs, []string{"y\n", "y\n"})
			if got.err == nil || output.KindOf(got.err) != c.kind {
				t.Fatalf("it ended with %v (%s)", got.err, output.KindOf(got.err))
			}
			for _, w := range append(c.says, "https://site.example is not open: ", "What was started for it was taken away again", "about $0.24 a day", "The same command tries again") {
				if !strings.Contains(got.err.Error(), w) {
					t.Errorf("it does not say %q: %v", w, got.err)
				}
			}
			if strings.Contains(got.err.Error(), "publish rm") {
				t.Errorf("nothing is left, and it names 'publish rm': %v", got.err)
			}
			r.nothingPublic(t)
			if known, _ := r.kept(t).Public.Of(pubName); known.Line == c.forgets {
				t.Errorf("this machine keeps the address as %+v", known)
			}

			// And the same command opens it once the reason is gone.
			if c.forgets {
				r.reserved(t)
			}
			r.waited = func() { r.partsLook(t) }
			r.mustAdd(t, addFlags...)
			r.isOpen(t, pubHost)
		})
	}

	t.Run("and what cannot be taken away is named", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		a := r.adder(t, addFlags...)
		a.newWriter = func(ref clusterRef) (publicWriter, error) {
			cl, err := publishWriterDefault(ref)
			return slowWriter{publicWriter: cl, failed: new(bool), rollout: stalled, noPod: true}, err
		}
		doors := 0
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.Method == http.MethodPatch && strings.HasSuffix(q.Path, "/namespaces/shop/deployments/web") {
				if doors++; doors > 1 {
					return http.StatusInternalServerError, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500,"message":"no"}`), true
				}
			}
			return 0, nil, false
		}
		got := r.run(t, output.ModeHuman, a, addArgs, []string{"y\n", "y\n"})
		if got.err == nil || !strings.Contains(got.err.Error(), "could not all be taken away") {
			t.Errorf("it ended with %v", got.err)
		}
		r.before = nil
		r.remove(t)
		r.nothingPublic(t)
	})
}

// Somebody deploys the application while it restarts: no visitor is led to what
// the operator never saw.
func TestPublishAddOfAnApplicationThatIsDeployedMeanwhile(t *testing.T) {
	for _, at := range []string{"/namespaces/shop/services/farcast-door-web", "/namespaces/shop/networkpolicies/farcast-door-web"} {
		r := newPublishRig(t).reserved(t)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if isWrite(q) && strings.HasSuffix(q.Path, at) {
				r.before = nil
				r.app(shopWeb(t, func(d map[string]any) {
					containersOf(d)[0].(map[string]any)["image"] = "registry.example/web@" + sha("9")
				}))
			}
			return 0, nil, false
		}
		got := r.add(t, addFlags...)
		if !errors.Is(got.err, errRecordMoved) || !strings.Contains(got.err.Error(), "shop/web is not as farcast left it") {
			t.Errorf("%s: it ended with %v", at, got.err)
		}
		if len(r.routes(t).Routes) > 0 {
			t.Errorf("%s: visitors are led to the new application", at)
		}
	}
}

// What another command writes at the same moment stays, and this one writes its
// own part again.
func TestPublishAddWritesAgainWhatSomebodyElseChanged(t *testing.T) {
	r := newPublishRig(t).reserved(t)
	seen := map[string]int{}
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.Method != http.MethodPatch || seen[q.Path] > 0 {
			return 0, nil, false
		}
		if strings.HasSuffix(q.Path, "/configmaps/"+fldeploy.PolicyConfigMap) {
			seen[q.Path]++
			r.mayReach(t, policy.App{Name: "web", Namespace: "shop", CredentialSHA256: strings.Repeat("3", 64)})
		}
		return 0, nil, false
	}
	r.mustAdd(t, addFlags...)
	r.isOpen(t, pubHost)
	doc, err := parseEgressPolicy(r.value(t, fldeploy.PolicyConfigMap, fldeploy.PolicyKey))
	if err != nil || len(seen) != 1 {
		t.Fatal(err, seen)
	}
	if i := slices.IndexFunc(doc.Apps, func(a policy.App) bool { return a.Name == "web" }); i < 0 || doc.Apps[i].CredentialSHA256 != strings.Repeat("3", 64) {
		t.Error("what the other command wrote into FatLine's policy is gone")
	}
}

// The public side was closed when the last site went. TechnoCore opens it again
// for the new budget before anything starts, or the command ends there.
func TestPublishAddOnAClosedInstance(t *testing.T) {
	closed := func(t *testing.T) *publishRig {
		r := newPublishRig(t).reserved(t)
		r.change(t, r.openRecord(t), func(d *routes.Document) {
			d.Former, d.ACMEAccount, d.Address, d.AddressName = []string{otherHost}, "", pubNumber, pubName
		})
		r.state, r.reason = "closed", kernel.StopReasonPublicBudget
		r.partsLook(t)
		return r
	}
	t.Run("it opens", func(t *testing.T) {
		r := closed(t)
		raised := r.routes(t).Budget.Raised
		r.waited = func() {
			if r.routes(t).Budget.Raised > raised {
				r.state, r.reason = "open", ""
			}
			r.partsLook(t)
		}
		if res := r.mustAdd(t, addFlags...); res.State != "open" {
			t.Errorf("it is %+v", res)
		}
		r.isOpen(t, pubHost)
	})
	t.Run("it stays closed", func(t *testing.T) {
		r := closed(t)
		got := r.add(t, addFlags...)
		if output.KindOf(got.err) != kindClusterRejected || !strings.Contains(got.err.Error(), "TechnoCore keeps the public side of the instance closed (the month's budget for public traffic was used), so nothing was started") {
			t.Errorf("it ended with %v", got.err)
		}
		if w := r.written(); len(w) != 1 {
			t.Errorf("it started something: %v", w)
		}
	})
}

// The end of the command says how TechnoCore sees the site.
func TestHowAPublishAddEnds(t *testing.T) {
	ending := func(t *testing.T, edit func(*kernel.Checkpoint)) (publishAddResult, answered) {
		r := newPublishRig(t).reserved(t)
		r.waited = func() {
			r.partsLook(t)
			if len(r.routes(t).Routes) > 0 && edit != nil {
				r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) {
					d := r.routes(t)
					cp.Last, cp.Observed.At = r.now, r.now
					cp.Observed.Public = &kernel.PublicObservation{State: "open", Revision: d.Revision, EntranceRevision: uint64(d.Revision), Pods: 1, Leased: 1}
					cp.Public = &kernel.PublicLedger{Published: true, State: "open", Revision: d.Revision}
					edit(cp)
				})
			}
		}
		got := r.add(t, addFlags...)
		if known, _ := r.kept(t).Public.Of(pubName); known.Line {
			t.Error("the address is used, and this machine still counts on its line")
		}
		return printedAs[publishAddResult](t, got.stdout), got
	}
	t.Run("resting", func(t *testing.T) {
		res, got := ending(t, func(cp *kernel.Checkpoint) { cp.Observed.Public.State, cp.Observed.Public.Reason = "resting", "day" })
		if got.err != nil || res.State != "resting" || !strings.HasSuffix(res.OpensAt, "T00:00:00Z") {
			t.Errorf("%+v, %v", res, got.err)
		}
	})
	t.Run("closed", func(t *testing.T) {
		res, got := ending(t, func(cp *kernel.Checkpoint) {
			cp.Observed.Public.State, cp.Observed.Public.Reason = "closed", kernel.StopReasonPublicBudget
		})
		if got.err == nil || !strings.Contains(got.err.Error(), "'farcast publish budget atlas") || strings.Contains(got.err.Error(), "costs about $0.24") || res.State != "closed" || len(res.DNS) != 3 {
			t.Errorf("%+v, %v", res, got.err)
		}
	})
	t.Run("closed at the cost limit", func(t *testing.T) {
		_, got := ending(t, func(cp *kernel.Checkpoint) {
			cp.Observed.Public.State, cp.Observed.Public.Reason = "closed", kernel.StopReasonPublicLimit
		})
		if got.err == nil || !strings.Contains(got.err.Error(), "Raise the limit with 'farcast kernel deploy atlas --cost-limit") {
			t.Errorf("%v", got.err)
		}
	})
	t.Run("nobody is served", func(t *testing.T) {
		res, got := ending(t, func(cp *kernel.Checkpoint) {
			cp.Observed.Public.Leased, cp.Observed.Public.Problems = 0, []string{"The entrance does not answer."}
		})
		if output.KindOf(got.err) != kindTimeout || !strings.Contains(got.err.Error(), "TechnoCore says: The entrance does not answer.") || res.State != "unknown" {
			t.Errorf("%+v, %v", res, got.err)
		}
	})
	t.Run("the entrance has an older record", func(t *testing.T) {
		if res, got := ending(t, func(cp *kernel.Checkpoint) { cp.Observed.Public.EntranceRevision-- }); output.KindOf(got.err) != kindTimeout || res.State != "unknown" {
			t.Errorf("%+v, %v", res, got.err)
		}
	})

	r := newPublishRig(t).reserved(t)
	got := r.run(t, output.ModeHuman, r.adder(t, withFlagsOf("--authority", authority.GoogleStaging)...), addArgs, []string{"y\n", "y\n"})
	if got.err != nil {
		t.Fatal(got.err)
	}
	for _, w := range []string{"✓ https://site.example is open on instance \"atlas\" and leads to shop/web.", "  site.example  A  203.0.113.10\n", `  site.example  CAA  0 issue "`,
		`  _validation-persist.site.example  TXT  "`, "The CAA record of site.example also counts for every name below it", "which is for tests. Every browser warns of them.", "'farcast publish check atlas'"} {
		if !strings.Contains(got.stdout, w) {
			t.Errorf("it does not say %q:\n%s", w, got.stdout)
		}
	}
	r.isOpen(t, pubHost)
}

// The account at the certificate authority is opened once, and its key is saved
// before anybody uses it.
func TestTheAccountOfAFirstSite(t *testing.T) {
	t.Run("the right is new, and the cloud refuses for a while", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.cloud.refuses = 5
		got := r.add(t, addFlags...)
		if got.err != nil || r.cloud.asked != 6 || strings.Count(got.stderr, "waiting until the project lets farcast ask") != 1 {
			t.Errorf("%v after %d questions\n%s", got.err, r.cloud.asked, got.stderr)
		}
	})
	t.Run("the right never comes", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		r.cloud.refuses = 1000
		got := r.add(t, addFlags...)
		if output.KindOf(got.err) != kindForbidden || !strings.Contains(got.err.Error(), "the role Public CA External Account Key Creator again") || !strings.Contains(got.err.Error(), "The reserved address 203.0.113.10 costs about $0.24 a day") || len(r.written()) > 0 {
			t.Errorf("%v, and it wrote %v", got.err, r.written())
		}
		if r.cloud.asked < 30 || r.cloud.asked > 41 {
			t.Errorf("it asked %d times", r.cloud.asked)
		}
		// The key that was made waits for the next command, which uses it.
		files, err := r.dir.PublicKeys(writeName)
		if err != nil || len(files) != 1 {
			t.Fatalf("the key files are %v, %v", files, err)
		}
		r.cloud.refuses = 0
		r.mustAdd(t, addFlags...)
		r.isOpen(t, pubHost)
	})
	t.Run("the agreement changes after the yes", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		a, _ := r.authority(t, authority.Google)
		host, err := authority.ByName(authority.Google)
		if err != nil {
			t.Fatal(err)
		}
		a.Before = func(http.ResponseWriter, *http.Request) bool {
			if r.cloud.asked > 0 {
				a.Agreement = "https://" + host.Host + "/newer-terms"
			}
			return false
		}
		got := r.add(t, addFlags...)
		if got.err == nil || !strings.Contains(got.err.Error(), "it has another agreement than the one that was shown") || len(r.written()) > 0 {
			t.Errorf("%v, and it wrote %v", got.err, r.written())
		}
		// The same command shows the new one, and then it goes on.
		if got = r.add(t, addFlags...); got.err != nil || !strings.Contains(got.stderr, "/newer-terms") {
			t.Errorf("%v\n%s", got.err, got.stderr)
		}
		a.Before, a.Agreement = nil, ""
		r.isOpen(t, pubHost)
	})
	t.Run("the authority does not answer", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		a, _ := r.authority(t, authority.Google)
		a.Before = func(w http.ResponseWriter, q *http.Request) bool {
			if strings.Contains(q.URL.Path, "new-acct") {
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
			return false
		}
		got := r.add(t, addFlags...)
		if got.err == nil || !strings.Contains(got.err.Error(), "open an account at the certificate authority google") || len(r.written()) > 0 {
			t.Errorf("%v, and it wrote %v", got.err, r.written())
		}
		a.Before = nil
		r.mustAdd(t, addFlags...)
		r.isOpen(t, pubHost)
	})
}

// A second machine opens the next hostname. It is told what it does not know, and
// keeps it from then on.
func TestPublishAddFromAnotherMachine(t *testing.T) {
	r := newPublishRig(t).reserved(t)
	r.mustAdd(t, addFlags...)
	account := r.routes(t).ACMEAccount
	r.keep(t, func(m *config.InstanceMetadata) { m.Public = nil })
	if err := os.Remove(filepath.Join(string(r.dir), "instances", writeName, "concourse", config.PublicKeyFile)); err != nil {
		t.Fatal(err)
	}
	got := r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt)
	if got.err != nil {
		t.Fatal(got.err)
	}
	for _, w := range []string{"This machine did not write the instance's route record", pubNumber, pubName, account, "https://site.example"} {
		if !strings.Contains(strings.Join(strings.Fields(got.stderr), " "), strings.TrimPrefix(w, "https://")) {
			t.Errorf("it does not say %q", w)
		}
	}
	m := r.kept(t)
	if known, _ := m.Public.Of(pubName); known.Address != pubNumber || known.Line || m.Public.AccountHere() != account {
		t.Errorf("this machine keeps %+v and %+v", known, m.Public)
	}
	if got := r.addAt(t, []string{writeName, "https://third.example"}, "--app", pubAppAt); got.err != nil || strings.Contains(got.stderr, "did not write") {
		t.Errorf("the next one: %v\n%s", got.err, got.stderr)
	}
}

// What stands in DNS is said, and only what is in the way.
func TestWhatDNSSaysNow(t *testing.T) {
	const account = "https://ca.example/acct/1"
	addr := netip.MustParseAddr
	right := dnsrecords.CAA{Tag: "issue", Value: "pki.example; accounturi=" + account}
	for _, c := range []struct {
		name string
		dns  pubDNS
		want []string
	}{
		{"nothing", pubDNS{}, []string{"site.example has no address in DNS now"}},
		{"no answer", pubDNS{err: errors.New("x")}, []string{"what DNS says about site.example could not be looked up now", "its CAA records could not be looked up now"}},
		{"ours", pubDNS{addresses: []netip.Addr{addr(pubNumber)}, caa: dnsrecords.Found{At: pubHost, Records: []dnsrecords.CAA{right}}},
			[]string{"site.example leads to this instance's address already"}},
		{"another one", pubDNS{addresses: []netip.Addr{addr("198.51.100.1"), addr("2001:db8::1")}},
			[]string{"site.example leads to 198.51.100.1 now. When its A record names 203.0.113.10, nobody reaches under that name any more what is there today",
				"it has an AAAA record too (2001:db8::1). That one has to go, or visitors with IPv6 come out there and not here"}},
		{"other authorities", pubDNS{caa: dnsrecords.Found{At: pubHost, Records: []dnsrecords.CAA{right, {Tag: "issue", Value: "other.example"}}}},
			[]string{"site.example has no address in DNS now", "the CAA records at site.example let other authorities make certificates for it. Replace them with the one above"}},
		{"those of the name above", pubDNS{caa: dnsrecords.Found{At: "example", Records: []dnsrecords.CAA{{Tag: "issue", Value: "other.example"}}}},
			[]string{"site.example has no address in DNS now", "the CAA records at example count for site.example now. The one above, at the name itself, takes their place for it and for the names below it"}},
	} {
		if got := dnsNow(t.Context(), c.dns, pubHost, pubNumber, "pki.example", account); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := dnsNow(t.Context(), nil, pubHost, pubNumber, "pki.example", account); len(got) != 1 {
		t.Errorf("with nobody to ask it says %q", got)
	}
}
