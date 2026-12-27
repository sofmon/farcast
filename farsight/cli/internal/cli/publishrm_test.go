package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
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

const otherHost = "other.example"

var rmArgs = []string{writeName, pubURL}

// remove runs rm --yes for site.example, and wants it to succeed.
func (r *publishRig) remove(t *testing.T) publishRmResult {
	t.Helper()
	got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
	if got.err != nil {
		t.Fatalf("rm: %v\n%s", got.err, got.stderr)
	}
	return printedAs[publishRmResult](t, got.stdout)
}

// secrets are the published application's Secrets that are there.
func (r *publishRig) secrets(t *testing.T, app string) []string {
	t.Helper()
	names, err := translate.NamesOfPublished(app)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range []string{names.CertificateSecret, names.DoorKeySecret} {
		if r.s.Stored("v1", "Secret", "shop", n) != nil {
			out = append(out, n)
		}
	}
	return out
}

func (r *publishRig) hasDoor(t *testing.T, app string) bool {
	t.Helper()
	d := storedAs[storedDeployment](t, r.s, "apps/v1", "Deployment", "shop", app)
	return slices.ContainsFunc(d.Spec.Template.Spec.Containers, func(c struct{ Name, Image string }) bool { return c.Name == translate.DoorContainer })
}

// admits reports whether the application's policy admits the visitors' entrance.
func (r *publishRig) admits(t *testing.T, app string) bool {
	t.Helper()
	p := storedAs[struct{ Spec struct{ Ingress []any } }](t, r.s, "networking.k8s.io/v1", "NetworkPolicy", "shop", translate.DoorPrefix+app)
	return len(p.Spec.Ingress) > 0
}

func (r *publishRig) doorRules(t *testing.T, app string) *doorrules.Rules {
	t.Helper()
	m := storedAs[struct{ Data map[string]string }](t, r.s, "v1", "ConfigMap", "shop", translate.DoorPrefix+app)
	d, err := doorrules.Parse([]byte(m.Data[doorrules.RulesFile]))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// private checks that nothing of a published application is left at app.
func (r *publishRig) private(t *testing.T, app string) {
	t.Helper()
	if r.hasDoor(t, app) {
		t.Errorf("%s still has the app's door", app)
	}
	if left := r.secrets(t, app); len(left) > 0 {
		t.Errorf("%s still has the Secrets %v", app, left)
	}
	if r.admits(t, app) {
		t.Errorf("the policy of %s still admits the visitors' entrance", app)
	}
	d, key := r.doorRules(t, app), r.routes(t).EntranceKey // "" after a record that was lost
	if len(d.Hostnames) > 0 || key != "" && !slices.Equal(d.EntranceKeys, []string{key}) {
		t.Errorf("the rules of the app's door of %s are %+v", app, d)
	}
}

// nothingPublic checks an instance on which everything public is gone.
func (r *publishRig) nothingPublic(t *testing.T) {
	t.Helper()
	d := r.routes(t)
	if len(d.Routes) > 0 || !slices.ContainsFunc(d.Former, func(h string) bool { return h == pubHost }) {
		t.Errorf("the route record has the routes %v and the former hostnames %v", d.Routes, d.Former)
	}
	r.private(t, "web")
	if n := r.copies(t, deploy.Entrance); n != 0 {
		t.Errorf("the visitors' entrance has %d copies", n)
	}
	service := storedAs[struct {
		Spec struct{ Type, LoadBalancerIP string }
	}](t, r.s, "v1", "Service", routes.Namespace, deploy.Entrance)
	if service.Spec.Type == "LoadBalancer" || service.Spec.LoadBalancerIP != "" {
		t.Errorf("the visitors' entrance still has a load balancer: %+v", service.Spec)
	}
	if n := r.copies(t, deploy.Renewer); n != 0 {
		t.Errorf("the certificate renewer has %d copies", n)
	}
	if r.wayOut(t) {
		t.Error("the certificate renewer is still in FatLine's policy")
	}
}

func (r *publishRig) wayOut(t *testing.T) bool {
	t.Helper()
	d, err := parseEgressPolicy(r.value(t, fldeploy.PolicyConfigMap, fldeploy.PolicyKey))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(d.Apps, func(a policy.App) bool { return a.Name == "web" }) {
		t.Error("the application's own entry is gone from FatLine's policy")
	}
	return dropRenewer(d)
}

// plannedWrites are the writes of a plan, as written gives those that were sent.
func plannedWrites(t *testing.T, facts []plan.Fact) []string {
	t.Helper()
	var out []string
	for _, f := range facts {
		w, ok := f.(plan.WriteFact)
		if !ok {
			continue
		}
		k, ok := kube.KindOf(w.API, w.Kind)
		if !ok {
			t.Fatalf("farcast does not know %s %s", w.API, w.Kind)
		}
		method := http.MethodPatch
		switch w.Method {
		case plan.WriteDelete:
			method = http.MethodDelete
		case plan.WriteCreate, plan.WriteCreateMissing:
			method = http.MethodPost
		}
		out = append(out, method+" "+k.Path(w.Namespace, w.Name))
	}
	return out
}

// The plan names every write that the closing sends, in the same order, and
// --confirm sends them.
func TestPublishRmDoesWhatItsPlanSays(t *testing.T) {
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	r.keep(t, func(m *config.InstanceMetadata) {
		m.Public = &config.Public{}
		m.Public.TakeLine("farcast-p41-abcd", "203.0.113.7")
	})

	shown := r.run(t, output.ModeJSON, r.remover(t, "--plan"), rmArgs, nil)
	if shown.err != nil {
		t.Fatal(shown.err)
	}
	if w := r.written(); len(w) > 0 {
		t.Fatalf("a plan wrote %v", w)
	}
	rd, err := publishReaderDefault(clusterRef{Dir: r.dir, Meta: r.kept(t), Identity: kube.Reader})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.remover(t).prepare(t.Context(), rd, r.kept(t), pubHost)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.plan(r.kept(t))
	if err != nil {
		t.Fatal(err)
	}
	digest := printedAs[struct{ Digest string }](t, shown.stdout).Digest
	if again := digestOfBound(t, b); again != digest {
		t.Fatalf("the plan's digest is %s, and the one made again %s", digest, again)
	}

	got := r.run(t, output.ModeJSON, r.remover(t, "--confirm", digest), rmArgs, nil)
	if got.err != nil {
		t.Fatal(got.err)
	}
	if want, sent := plannedWrites(t, b.Facts), r.written(); !slices.Equal(want, sent) {
		t.Errorf("the plan names\n%s\nand the command sent\n%s", strings.Join(want, "\n"), strings.Join(sent, "\n"))
	}
	r.nothingPublic(t)
	res := printedAs[publishRmResult](t, got.stdout)
	want := publishRmResult{Instance: writeName, Hostname: pubHost, Closed: []closedHostname{{pubHost, "shop/web"}}, TakenAway: []string{"shop/web"}, CertificateLeft: []string{},
		ValidCertificates: res.ValidCertificates, RemoveDNS: res.RemoveDNS, StillOpen: []string{}, Address: "203.0.113.7", AddressName: "farcast-p41-abcd"}
	if fmt.Sprintf("%+v", res) != fmt.Sprintf("%+v", want) {
		t.Errorf("the result is %+v, want %+v", res, want)
	}
	if len(res.ValidCertificates) != 1 || res.ValidCertificates[0].Count != 1 {
		t.Errorf("the certificates that are still valid are %+v", res.ValidCertificates)
	}
	if len(res.RemoveDNS) != 1 || res.RemoveDNS[0].Name != "_validation-persist."+pubHost || res.RemoveDNS[0].Record != "TXT" {
		t.Errorf("the DNS records to remove are %+v", res.RemoveDNS)
	}
	// The next publish shows the block for the address again: the operator may
	// have given the address back in the meantime.
	if a, ok := r.kept(t).Public.Of("farcast-p41-abcd"); ok && a.Line {
		t.Error("this machine still counts on the address")
	}
}

// Another hostname stays as it is, with its application, the entrance and the
// renewer.
func TestPublishRmLeavesTheOthersOpen(t *testing.T) {
	t.Run("the same application", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "web"))
		res := r.remove(t)
		if want := []string{"PATCH /api/v1/namespaces/farcast-system/configmaps/farcast-routes", "PATCH /api/v1/namespaces/shop/configmaps/farcast-door-web"}; !slices.Equal(r.written(), want) {
			t.Errorf("the command wrote %v, want %v", r.written(), want)
		}
		if !slices.Equal(res.StillOpen, []string{otherHost}) || len(res.TakenAway) > 0 || res.Address != "" {
			t.Errorf("the result is %+v", res)
		}
		if h := r.doorRules(t, "web").Hostnames; len(h) != 1 || h[0].Hostname != otherHost {
			t.Errorf("the app's door knows %v", h)
		}
		if !r.admits(t, "web") || !r.hasDoor(t, "web") || len(r.secrets(t, "web")) != 2 {
			t.Error("the application lost something that its other hostname needs")
		}
	})
	t.Run("another application", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "api"))
		res := r.remove(t)
		r.private(t, "web")
		if !r.admits(t, "api") || !r.hasDoor(t, "api") || len(r.secrets(t, "api")) != 2 {
			t.Error("the other application lost something")
		}
		if r.copies(t, deploy.Entrance) != 1 || r.copies(t, deploy.Renewer) != 1 || !r.wayOut(t) {
			t.Error("the entrance or the renewer was stopped while a hostname is open")
		}
		if !slices.Equal(res.TakenAway, []string{"shop/web"}) || !slices.Equal(res.StillOpen, []string{otherHost}) {
			t.Errorf("the result is %+v", res)
		}
	})
}

// stopAt answers the write number n itself, once: the write does not happen.
// n is changed by nothing else.
func (r *publishRig) stopAt(n int, then func(q kubetest.Request)) {
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !isWrite(q) {
			return 0, nil, false
		}
		if n--; n != -1 {
			return 0, nil, false
		}
		then(q)
		return http.StatusInternalServerError, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500,"message":"no"}`), true
	}
}

// rmWrites is the number of writes that close the only hostname.
const rmWrites = 16

// A closing that ends after any of its writes, or of which any one write fails,
// is finished by the same command. After a failure it goes on with what does not
// depend on it.
func TestPublishRmIsFinishedByTheSameCommand(t *testing.T) {
	for n := range rmWrites {
		t.Run(fmt.Sprintf("stopped before write %d", n+1), func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			r.stopAt(n, func(kubetest.Request) { stop() })
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			if err := r.remover(t, "--yes").Run(ctx, env, rmArgs); err == nil {
				t.Fatalf("a command that was stopped ended well\n%s", errb)
			}
			r.before = nil
			r.remove(t)
			r.nothingPublic(t)
		})
		t.Run(fmt.Sprintf("write %d fails", n+1), func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			var failed string
			r.stopAt(n, func(q kubetest.Request) { failed = q.Path })
			got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), rmArgs, nil)
			switch {
			case got.err == nil && n == 0:
				// The policy is written a second time later on.
				r.nothingPublic(t)
			case got.err == nil:
				t.Fatalf("the write of %s failed, and the command ended well\n%s", failed, got.stdout)
			case strings.HasSuffix(failed, "/farcast-routes"):
				if !strings.Contains(got.err.Error(), "nobody knows whether "+pubURL+" is closed") || got.stdout != "" {
					t.Errorf("without the record's write the command says %q and prints %q", got.err, got.stdout)
				}
			default:
				if !strings.Contains(got.err.Error(), "is closed, and something is left to do. The same command goes on from here") {
					t.Errorf("the command says %q", got.err)
				}
				if len(r.routes(t).Routes) > 0 || r.copies(t, deploy.Entrance) > 0 && !strings.Contains(failed, deploy.Entrance) {
					t.Errorf("after a failed write of %s the site is still open", failed)
				}
			}
			r.before = nil
			r.remove(t)
			r.nothingPublic(t)
		})
	}
}

// Another publish command that writes the record in between wins. What it needs
// is not taken away.
func TestPublishRmStopsWhenAnotherCommandWrites(t *testing.T) {
	for _, c := range []struct {
		name, at string // the write before which the other command writes
		left     string // what must not be written any more
	}{
		{"while the entrance stops", "/deployments/concourse-entrance", "/namespaces/shop/"},
		{"while the application restarts", "/namespaces/shop/deployments/web", "/secrets/"},
		{"while the certificate is deleted", "/secrets/farcast-certificate-web", "concourse-renewer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			met := 0
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if isWrite(q) && strings.HasSuffix(q.Path, c.at) && met == 0 {
					met = len(r.written())
					d := r.routes(t)
					next, err := d.Next(routes.Open(otherHost, webAt(t, otherHost, "web").Paths[0]))
					if err != nil {
						t.Error(err)
						return 0, nil, false
					}
					raw, _ := next.Marshal()
					r.configMap(routes.ConfigMapName, routes.Key, string(raw))
				}
				return 0, nil, false
			}
			got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), rmArgs, nil)
			if met == 0 {
				t.Fatalf("the write to %s never came", c.at)
			}
			if got.err == nil || !strings.Contains(got.err.Error(), "another 'farcast publish' changed the route record") || output.KindOf(got.err) != kindClusterRejected {
				t.Errorf("the command says %v (%s)", got.err, output.KindOf(got.err))
			}
			for _, w := range r.written()[met:] {
				if strings.Contains(w, c.left) {
					t.Errorf("after the other command it still wrote %s", w)
				}
			}
			if _, open := pathOf(r.routes(t), otherHost); !open {
				t.Error("what the other command opened is not in the record any more")
			}
		})
	}
}

// The record is written anew when somebody else wrote it at the same moment, and
// the policy opens again when they opened another hostname of the application.
func TestPublishRmWritesTheRecordAnew(t *testing.T) {
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	met := false
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && strings.HasSuffix(q.Path, "/farcast-routes") && !met {
			met = true
			r.record(t, recordOf(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "web")))
		}
		return 0, nil, false
	}
	res := r.remove(t)
	if !slices.Equal(res.StillOpen, []string{otherHost}) {
		t.Errorf("still open are %v", res.StillOpen)
	}
	if !r.admits(t, "web") || !r.hasDoor(t, "web") || r.copies(t, deploy.Entrance) != 1 {
		t.Error("the other command's hostname lost its application")
	}

	r = newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && strings.HasSuffix(q.Path, "/farcast-routes") {
			r.record(t, recordOf(t, webAt(t, pubHost, "web")))
		}
		return 0, nil, false
	}
	got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), rmArgs, nil)
	if got.err == nil || !strings.Contains(got.err.Error(), "changed by somebody else each time") {
		t.Errorf("a record that always changes gives %v", got.err)
	}
}

// Nobody who has a certificate's key keeps it, but the certificate that must
// still be revoked is named only in its Secret. So that one stays, with the
// renewer, until the renewer says that it is done.
func TestPublishRmWaitsForTheRevocation(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(r *publishRig)
		says string
	}{
		{"one is left to revoke", func(r *publishRig) {
			r.renews = func(a *certstatus.Application) {
				a.Closed = []certstatus.Closed{{Hostname: pubHost, ToRevoke: 1, Until: certstatus.At(r.now.AddDate(0, 0, 60))}}
			}
		}, "still has to be revoked after 5 minutes"},
		{"the renewer does not look", func(r *publishRig) { r.waited = nil }, "the certificate renewer has not seen the change after 5 minutes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			looks := r.waited
			c.edit(r)
			got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), rmArgs, nil)
			if got.err == nil || !strings.Contains(got.err.Error(), c.says) || !strings.Contains(got.err.Error(), "The same command goes on from here") {
				t.Fatalf("the command says %v", got.err)
			}
			if r.hasDoor(t, "web") || !slices.Equal(r.secrets(t, "web"), []string{"farcast-certificate-web"}) || r.copies(t, deploy.Renewer) != 1 || !r.wayOut(t) {
				t.Errorf("the application has a door: %v, and the Secrets %v; the renewer has %d copies", r.hasDoor(t, "web"), r.secrets(t, "web"), r.copies(t, deploy.Renewer))
			}
			if r.copies(t, deploy.Entrance) != 0 {
				t.Error("the entrance waited for the renewer")
			}
			r.waited, r.renews = looks, nil
			r.remove(t)
			r.nothingPublic(t)
		})
	}
}

// A site is closed whatever else is broken.
func TestPublishRmNeedsNothingElse(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(t *testing.T, r *publishRig)
	}{
		{"no TechnoCore", func(_ *testing.T, r *publishRig) {
			r.s.Remove("apps/v1", "Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName)
		}},
		{"a key of the account that is damaged", func(t *testing.T, r *publishRig) {
			dir := filepath.Join(string(r.dir), "instances", writeName)
			if err := os.WriteFile(filepath.Join(dir, "account.key"), []byte("no key"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"an instance that is being released", func(t *testing.T, r *publishRig) {
			r.keep(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}},
		{"no certificate renewer", func(_ *testing.T, r *publishRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}},
		{"rules that are damaged", func(_ *testing.T, r *publishRig) {
			r.s.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "farcast-door-web", "namespace": "shop"}, "data": map[string]any{doorrules.RulesFile: "{"}})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t)
			r.site(t, webAt(t, pubHost, "web"))
			c.edit(t, r)
			r.remove(t)
			r.nothingPublic(t)
		})
	}

	t.Run("a renewer's record that cannot be read", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		r.waited = nil
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, "{")
		got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, []string{"y\n"})
		if got.err == nil || len(r.routes(t).Routes) > 0 || r.copies(t, deploy.Entrance) != 0 || r.hasDoor(t, "web") {
			t.Errorf("the site is still open (%v)", got.err)
		}
		if !strings.Contains(got.stderr, "the certificate renewer's record could not be read") {
			t.Errorf("the question does not say what could not be read:\n%s", got.stderr)
		}
	})
	t.Run("an application that farcast cannot write", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		d := printedAs[map[string]any](t, string(r.s.Stored("apps/v1", "Deployment", "shop", "web")))
		pod := d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		pod["containers"] = append(containersOf(d), map[string]any{"name": "helper", "image": "x"})
		r.s.Put(d)
		got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), rmArgs, nil)
		if got.err == nil || !strings.Contains(got.err.Error(), "the app's door stays in shop/web") {
			t.Errorf("the command says %v", got.err)
		}
		if !r.hasDoor(t, "web") || len(r.secrets(t, "web")) != 2 || r.copies(t, deploy.Renewer) != 1 {
			t.Error("an application whose door stays lost what the door needs to start")
		}
		if r.admits(t, "web") || r.copies(t, deploy.Entrance) != 0 {
			t.Error("the site is still open")
		}
	})
}

// Who may close, and what is said before.
func TestPublishRmAsks(t *testing.T) {
	t.Run("no terminal and no answer", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, nil)
		var usage *usageError
		if !errors.As(got.err, &usage) || !strings.Contains(got.err.Error(), "--yes") || !strings.Contains(got.err.Error(), "--plan") {
			t.Errorf("it says %v", got.err)
		}
		if len(r.s.Requests()) != r.mark {
			t.Error("the cluster was asked something")
		}
	})
	t.Run("no", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, []string{"\n"})
		if got.err != nil || got.stdout != "" || len(r.written()) > 0 || !strings.Contains(got.stderr, "Close https://site.example? Visitors reach nothing there from then on, and shop/web restarts once. [y/N]") {
			t.Errorf("it ended with %v, printed %q and wrote %v\n%s", got.err, got.stdout, r.written(), got.stderr)
		}
	})
	t.Run("a digest of something else", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		got := r.run(t, output.ModeHuman, r.remover(t, "--confirm", "sha256:"+strings.Repeat("0", 64)), rmArgs, nil)
		if output.KindOf(got.err) != kindPlanChanged || len(r.written()) > 0 {
			t.Errorf("it ended with %v and wrote %v", got.err, r.written())
		}
	})
	t.Run("no reader", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		r.keep(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		if got := r.run(t, output.ModeHuman, r.remover(t, "--plan"), rmArgs, nil); kindOf(classified(got.err)) != kindCredentialMissing {
			t.Errorf("a plan without a reader ended with %v", got.err)
		}
		got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, []string{"n\n"})
		if got.err != nil || len(r.s.Requests()) != r.mark || !strings.Contains(got.stderr, "farcast cannot say where https://site.example leads") {
			t.Errorf("before the yes it ended with %v and asked %d things\n%s", got.err, len(r.s.Requests())-r.mark, got.stderr)
		}
		if got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, []string{"y\n"}); got.err != nil {
			t.Fatal(got.err)
		}
		r.nothingPublic(t)
	})
	t.Run("a hostname without https", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"))
		if got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), []string{writeName, pubHost}, nil); got.err != nil {
			t.Fatal(got.err)
		}
		r.nothingPublic(t)
	})
	t.Run("words that are no address", func(t *testing.T) {
		r := newPublishRig(t)
		for _, args := range [][]string{{writeName}, {writeName, "http://site.example"}, {writeName, "site"}, {writeName, pubURL, "more"}} {
			var usage *usageError
			if got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), args, nil); !errors.As(got.err, &usage) {
				t.Errorf("%v ends with %v", args, got.err)
			}
		}
	})
}

// A hostname that is not open keeps its name in the record, because its DNS
// record may lead here all the same. What an earlier command left behind goes.
func TestPublishRmOfWhatIsNotOpen(t *testing.T) {
	t.Run("nothing was ever public", func(t *testing.T) {
		r := newPublishRig(t)
		for _, flags := range [][]string{{"--yes"}, {"--plan"}, nil} {
			got := r.run(t, output.ModeHuman, r.remover(t, flags...), rmArgs, []string{})
			if got.err != nil || !strings.Contains(got.stdout, `Nothing was ever public on instance "atlas"`) || len(r.written()) > 0 {
				t.Errorf("%v ended with %v, wrote %v and printed\n%s", flags, got.err, r.written(), got.stdout)
			}
		}
	})
	t.Run("another one is open", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, otherHost, "web"))
		res := r.remove(t)
		if len(res.Closed)+len(res.TakenAway) > 0 {
			t.Errorf("the result is %+v", res)
		}
		if w := r.written(); len(w) != 1 || !strings.HasSuffix(w[0], "/farcast-routes") {
			t.Errorf("it wrote %v", w)
		}
		if !slices.Contains(r.routes(t).Former, pubHost) {
			t.Error("the hostname is not kept as one that led here")
		}
	})
	t.Run("an application that a stopped publish left with a door", func(t *testing.T) {
		r := newPublishRig(t)
		r.site(t, webAt(t, otherHost, "web"), webAt(t, pubHost, "api"))
		d, err := r.routes(t).Next(routes.Close(pubHost))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := d.Marshal()
		r.configMap(routes.ConfigMapName, routes.Key, string(raw))
		r.waited()

		got := r.run(t, output.ModeHuman, r.remover(t), rmArgs, []string{"y\n"})
		if got.err != nil {
			t.Fatal(got.err)
		}
		if !strings.Contains(got.stderr, "https://site.example is not open. Look for what an earlier command left behind, and take it away?") || !strings.Contains(got.stderr, "apply Deployment shop/api") {
			t.Errorf("the question does not name what goes:\n%s", got.stderr)
		}
		r.private(t, "api")
		if !r.hasDoor(t, "web") || !r.admits(t, "web") {
			t.Error("the application that is public lost its door")
		}
	})
}

// --everything closes every hostname, and it does so when the route record is of
// no use too. Then it writes a new one, which the next command can work with.
func TestPublishRmEverything(t *testing.T) {
	two := func(t *testing.T) *publishRig {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "api"))
		record := r.routes(t)
		// What the renewer and this machine know, when the record says nothing.
		d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: record.Revision, Account: record.ACMEAccount}
		for _, h := range []struct{ name, app string }{{otherHost, "api"}, {pubHost, "web"}} {
			d.Hostnames = append(d.Hostnames, certstatus.Hostname{Hostname: h.name, State: certstatus.WaitingForDNS, Namespace: "shop", Application: h.app})
			d.Applications = append(d.Applications, certstatus.Application{Namespace: "shop", Application: h.app, Revision: record.Revision})
		}
		raw, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
		r.keep(t, func(m *config.InstanceMetadata) {
			m.Public = &config.Public{}
			m.Public.Learn(record.AddressName, record.Address)
		})
		return r
	}
	everything := func(t *testing.T, r *publishRig) publishRmResult {
		t.Helper()
		got := r.run(t, output.ModeJSON, r.remover(t, "--everything", "--yes"), []string{writeName}, nil)
		if got.err != nil {
			t.Fatalf("%v\n%s", got.err, got.stderr)
		}
		r.nothingPublic(t)
		r.private(t, "api")
		return printedAs[publishRmResult](t, got.stdout)
	}
	removes := func(t *testing.T, res publishRmResult) {
		t.Helper()
		if len(res.RemoveDNS) != 2 || res.RemoveDNS[0].Name != "_validation-persist."+otherHost || res.RemoveDNS[1].Name != "_validation-persist."+pubHost {
			t.Errorf("the DNS records to remove are %v", res.RemoveDNS)
		}
	}

	t.Run("two applications", func(t *testing.T) {
		r := two(t)
		res := everything(t, r)
		if !slices.Equal(res.Closed, []closedHostname{{otherHost, "shop/api"}, {pubHost, "shop/web"}}) || res.NewRecord || res.Hostname != "" {
			t.Errorf("the result is %+v", res)
		}
		removes(t, res)
		if again := everything(t, r); len(again.Closed)+len(again.RemoveDNS)+len(again.TakenAway) > 0 {
			t.Errorf("the second time the result is %+v", again)
		}
	})

	for name, spoil := range map[string]func(r *publishRig, record string){
		"a field that nobody knows": func(r *publishRig, record string) {
			r.configMap(routes.ConfigMapName, routes.Key, strings.Replace(record, `"rekey"`, `"more": 1, "rekey"`, 1))
		},
		"a newer version": func(r *publishRig, record string) {
			r.configMap(routes.ConfigMapName, routes.Key, strings.Replace(record, `"version": 1`, `"version": 2`, 1))
		},
		"no JSON": func(r *publishRig, _ string) { r.configMap(routes.ConfigMapName, routes.Key, "{") },
		"another key": func(r *publishRig, record string) {
			r.configMap(routes.ConfigMapName, "routes.yaml", record)
		},
		"none": func(r *publishRig, _ string) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		},
		"an empty one": func(r *publishRig, _ string) {
			empty, err := routes.EmptyConfigMap()
			if err != nil {
				t.Fatal(err)
			}
			r.s.Put(json.RawMessage(empty))
		},
	} {
		t.Run("a damaged record: "+name, func(t *testing.T) {
			r := two(t)
			before := r.routes(t)
			spoil(r, r.value(t, routes.ConfigMapName, routes.Key))

			// Without --everything nothing is written, and the way out is named.
			for _, flags := range [][]string{{"--yes"}, {"--plan"}, nil} {
				got := r.run(t, output.ModeHuman, r.remover(t, flags...), rmArgs, []string{"y\n"})
				if got.err == nil || !strings.Contains(got.err.Error(), "'farcast publish rm atlas --everything' closes everything public and writes a new record") || len(r.written()) > 0 {
					t.Errorf("%v ended with %v and wrote %v", flags, got.err, r.written())
				}
				if got.err != nil && strings.Contains(got.err.Error(), "--yes") {
					t.Errorf("%v names --yes, which does not help: %v", flags, got.err)
				}
			}

			res := everything(t, r)
			if !res.NewRecord || len(res.Closed) > 0 || !slices.Equal(res.TakenAway, []string{"shop/api", "shop/web"}) {
				t.Errorf("the result is %+v", res)
			}
			removes(t, res)
			after := r.routes(t)
			if after.Revision <= before.Revision || after.ACMEAccount != before.ACMEAccount || after.Address != before.Address || !after.EverPublished() {
				t.Errorf("the new record is %+v", after)
			}
		})
	}

	// Somebody deleted the visitors' entrance too. Then TechnoCore alone says
	// that something was public, and since when.
	t.Run("the record and the entrance are gone", func(t *testing.T) {
		r := two(t)
		r.ledger = func(g *kernel.PublicLedger) { g.PublishedSince = "2026-11-02" }
		r.partsLook(t)
		before := r.routes(t)
		r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		r.mark = len(r.s.Requests())

		// Without TechnoCore's word nobody knows. Nothing is written, and nothing
		// is said to be closed.
		value := r.value(t, kernel.DefaultCheckpointName, kernel.CheckpointKey())
		refused := func(what, kind string) {
			t.Helper()
			for _, flags := range [][]string{{"--everything", "--yes"}, {"--everything", "--plan"}, {"--yes"}} {
				args := []string{writeName}
				if len(flags) == 1 {
					args = rmArgs
				}
				got := r.run(t, output.ModeHuman, r.remover(t, flags...), args, nil)
				if got.err == nil || !strings.Contains(got.err.Error(), errNeverUnsure.Error()) || strings.Contains(got.err.Error(), " is closed, ") ||
					kindOf(classified(got.err)) != kind || len(r.written()) > 0 {
					t.Errorf("%s, %v: it ended with %v (%s) and wrote %v", what, flags, got.err, kindOf(classified(got.err)), r.written())
				}
			}
		}
		r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{")
		refused("a damaged checkpoint", kindDocumentUnreadable)
		r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), value)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.Method != http.MethodGet || !strings.HasSuffix(q.Path, "/configmaps/"+kernel.DefaultCheckpointName) {
				return 0, nil, false
			}
			return failedAt(http.StatusForbidden)
		}
		refused("a checkpoint that may not be read", kindForbidden)
		r.before = nil

		// One that this farcast cannot use shows all the same that something was
		// public.
		for what, edit := range map[string]func(*kernel.Checkpoint){
			"a newer checkpoint": func(cp *kernel.Checkpoint) { cp.Version = 99 },
			"a damaged ledger":   func(cp *kernel.Checkpoint) { cp.Ledger.Hourly = map[string]float64{"noon": 1} },
			"a good checkpoint":  func(*kernel.Checkpoint) {},
		} {
			var cp kernel.Checkpoint
			if err := json.Unmarshal([]byte(value), &cp); err != nil {
				t.Fatal(err)
			}
			edit(&cp)
			raw, err := json.Marshal(cp)
			if err != nil {
				t.Fatal(err)
			}
			r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), string(raw))
			if got := r.run(t, output.ModeHuman, r.remover(t, "--everything", "--plan"), []string{writeName}, nil); got.err != nil {
				t.Errorf("%s: --plan ended with %v", what, got.err)
			}
			got := r.run(t, output.ModeJSON, r.remover(t, "--everything", "--yes"), []string{writeName}, nil)
			if got.err != nil || !printedAs[publishRmResult](t, got.stdout).NewRecord {
				t.Fatalf("%s: it ended with %v\n%s", what, got.err, got.stdout)
			}
			if after := r.routes(t); after.Since != "2026-11-02" || after.Revision <= before.Revision {
				t.Errorf("%s: the new record is %+v", what, after)
			}
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		}
	})

	t.Run("asked at a terminal", func(t *testing.T) {
		r := two(t)
		r.configMap(routes.ConfigMapName, routes.Key, "{")
		got := r.run(t, output.ModeHuman, r.remover(t, "--everything"), []string{writeName}, []string{"y\n"})
		if got.err != nil {
			t.Fatal(got.err)
		}
		for _, want := range []string{`Close everything that is public on instance "atlas"? Visitors reach nothing there from then on, and shop/api, shop/web restart once. [y/N]`,
			"The instance's route record cannot be used", "Nobody can say for certain which hostnames were open"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("before the yes it does not say %q:\n%s", want, got.stderr)
			}
		}
		for _, want := range []string{`✓ Everything public is closed on instance "atlas"`, "There is a new one now, with nothing open in it"} {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("the answer does not say %q:\n%s", want, got.stdout)
			}
		}
		r.nothingPublic(t)
	})
	t.Run("nothing was ever public", func(t *testing.T) {
		r := newPublishRig(t)
		got := r.run(t, output.ModeHuman, r.remover(t, "--everything", "--yes"), []string{writeName}, nil)
		if got.err != nil || !strings.Contains(got.stdout, "Nothing was ever public") || len(r.written()) > 0 {
			t.Errorf("it ended with %v, wrote %v and printed\n%s", got.err, r.written(), got.stdout)
		}
	})
	t.Run("with a hostname too", func(t *testing.T) {
		r := newPublishRig(t)
		var usage *usageError
		if got := r.run(t, output.ModeHuman, r.remover(t, "--everything", "--yes"), rmArgs, nil); !errors.As(got.err, &usage) {
			t.Errorf("it ended with %v", got.err)
		}
	})
}

// A part whose image farcast would not run is stopped all the same, and the load
// balancer goes before the copy.
func TestPublishRmStopsAnEntranceWithAnyImage(t *testing.T) {
	r := newPublishRig(t)
	r.site(t, webAt(t, pubHost, "web"))
	for _, name := range []string{deploy.Entrance, deploy.Renewer} {
		d := printedAs[map[string]any](t, string(r.s.Stored("apps/v1", "Deployment", routes.Namespace, name)))
		for _, c := range containersOf(d) {
			c.(map[string]any)["image"] = "registry.example/some:latest"
		}
		r.s.Put(d)
	}
	r.remove(t)
	r.nothingPublic(t)
	sent := r.written()
	service := slices.IndexFunc(sent, func(w string) bool { return strings.HasSuffix(w, "/services/"+deploy.Entrance) })
	copies := slices.IndexFunc(sent, func(w string) bool { return strings.HasSuffix(w, "/deployments/"+deploy.Entrance) })
	if service < 0 || copies < service {
		t.Errorf("it wrote\n%s", strings.Join(sent, "\n"))
	}
}
