package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/planck"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// printedPlan is the part of a printed plan that these tests read.
type printedPlan struct {
	Digest string
	Bound  struct {
		Facts []struct{ Type, Kind, Name string }
	}
}

const (
	recordPath   = "/api/v1/namespaces/farcast-system/configmaps/" + routes.ConfigMapName
	entrancePath = "/apis/apps/v1/namespaces/farcast-system/deployments/" + deploy.Entrance
	renewerPath  = "/apis/apps/v1/namespaces/farcast-system/deployments/" + deploy.Renewer
	webPath      = "/apis/apps/v1/namespaces/shop/deployments/web"
	keysPath     = "/api/v1/namespaces/farcast-system/secrets/" + tcdeploy.ConcourseSecretName
	accountPath  = "/api/v1/namespaces/farcast-system/secrets/" + deploy.AccountSecret
)

// publicWrites are the writes from the route record's on.
func (r *redeployRig) publicWrites() []string {
	all := r.written()
	i := slices.Index(all, "PATCH "+recordPath)
	if i < 0 {
		return nil
	}
	return all[i:]
}

// atWrite calls do right before the public write number n, counted from 1 with
// the route record's. do may answer it.
func (r *redeployRig) atWrite(n int, do func(q kubetest.Request) (int, []byte, bool)) {
	begun := false
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !isWrite(q) {
			return 0, nil, false
		}
		begun = begun || q.Path == recordPath
		if !begun {
			return 0, nil, false
		}
		if n--; n == 0 {
			return do(q)
		}
		return 0, nil, false
	}
}

// letsIn fails the test unless TechnoCore, at a look now, lets visitors in.
func (r *redeployRig) letsIn(t *testing.T) {
	t.Helper()
	r.shut = 0
	r.now = r.now.Add(time.Second)
	r.partsLook(t)
	if r.shut > 0 {
		t.Error("visitors cannot come in")
	}
}

// One yes starts everything public anew after the tunnel, and visitors can come
// in the whole time.
func TestRedeployStartsEverythingPublicAnew(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"), webAt(t, "api."+pubHost, "api"))
	account := string(r.s.Stored("v1", "Secret", routes.Namespace, deploy.AccountSecret))
	line := string(r.s.Stored("v1", "Secret", routes.Namespace, deploy.LineSecret))
	technocore := string(r.s.Stored("apps/v1", "Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName))
	was := r.routes(t)
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	for _, want := range []string{"  public side: started anew\n    new door:  shop/api, shop/web\n    visitors:  can come in\n"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("the result does not say %q:\n%s", want, got.stdout)
		}
	}
	if !strings.Contains(got.stderr, msgRedeployAll) || strings.Contains(got.stderr, msgRedeployQuestion) {
		t.Errorf("the question:\n%s", got.stderr)
	}
	if r.anew(t) != 1 {
		t.Errorf("the record says %d times", r.anew(t))
	}
	// It has no other way into the record than these three.
	now := r.routes(t)
	was.Revision, was.Replaced, was.DoorImage = now.Revision, now.Replaced, now.DoorImage
	if a, b := string(mustJSON(t, was)), string(mustJSON(t, now)); a != b {
		t.Errorf("the route record changed\nfrom %s\nto   %s", a, b)
	}
	r.runsAnew(t, "web", "api")
	if r.shut > 0 {
		t.Errorf("visitors could not come in at %d looks", r.shut)
	}

	writes := r.written()
	order := []string{
		"/apis/apps/v1/namespaces/farcast-system/deployments/fatline", recordPath,
		"/api/v1/namespaces/farcast-system/secrets/" + deploy.EgressSecret, renewerPath,
		"/apis/apps/v1/namespaces/shop/deployments/api", webPath, keysPath, entrancePath,
	}
	last := -1
	for _, path := range order {
		i := slices.Index(writes, "PATCH "+path)
		if i <= last {
			t.Errorf("%s is write %d, and the one before it %d:\n%s", path, i, last, strings.Join(writes, "\n"))
		}
		last = i
	}
	if account != string(r.s.Stored("v1", "Secret", routes.Namespace, deploy.AccountSecret)) || line != string(r.s.Stored("v1", "Secret", routes.Namespace, deploy.LineSecret)) ||
		technocore != string(r.s.Stored("apps/v1", "Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName)) {
		t.Error("the account, the key of the counting line or TechnoCore changed")
	}
	for name, c := range map[string]string{deploy.Entrance: "concourse-entrance", deploy.Renewer: "concourse-renewer"} {
		if d := r.kept(t).SystemImages[c]; d.Image == "" {
			t.Errorf("this machine did not note the image of %s", name)
		}
	}

	// Another one does all of it again.
	if got := r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil || r.anew(t) != 2 {
		t.Fatalf("the second one: %v, the record says %d times\n%s", got.err, r.anew(t), got.stderr)
	} else if strings.Contains(got.stderr, "Nothing here says which of the two is newer") {
		t.Errorf("the second one does not know the images of the first:\n%s", got.stderr)
	}
	r.runsAnew(t, "web", "api")
}

// A command that was stopped after any write leaves a site that visitors can
// come into, and the same command makes everything whole.
func TestRedeployStoppedAfterEveryWrite(t *testing.T) {
	t.Parallel()
	whole := publicInstance(t, webAt(t, pubHost, "web"))
	if got := whole.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil {
		t.Fatal(got.err)
	}
	all := whole.publicWrites()
	if len(all) < 20 {
		t.Fatalf("only %d writes", len(all))
	}
	for n := 1; n <= len(all)+1; n++ {
		name := "after the last"
		if n <= len(all) {
			name = "before " + all[n-1]
		}
		t.Run(fmt.Sprintf("%02d %s", n, strings.ReplaceAll(name, "/", "_")), func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			r.atWrite(n, func(kubetest.Request) (int, []byte, bool) {
				stop()
				return http.StatusServiceUnavailable, []byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":503}`), true
			})
			env, out, _ := testEnvBoth(r.dir, output.ModeHuman)
			env.In = types("y")
			err := r.redeployer(t).Run(ctx, env, []string{writeName})
			if n <= len(all) {
				if err == nil {
					t.Fatalf("a command that was stopped says that all is well:\n%s", out)
				}
				if !strings.Contains(out.String(), "public side: not finished") {
					t.Errorf("the result:\n%s", out)
				}
				if strings.Contains(err.Error(), "nobody knows how TechnoCore stands") {
					t.Errorf("the cluster answers, and it says that it does not: %v", err)
				}
			}
			r.before = nil
			r.letsIn(t)
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err != nil {
				t.Fatalf("again: %v\n%s", got.err, got.stderr)
			}
			r.runsAnew(t, "web")
			r.letsIn(t)
			if r.startedWith != r.last || !r.oldSince.IsZero() {
				t.Error("the entrance does not have TechnoCore's keys")
			}
		})
	}
}

// Somebody else's command between any two writes wins: a 'farcast publish'
// stops this one, and a 'farcast run' keeps what it deployed.
func TestRedeployBesideAnotherCommand(t *testing.T) {
	t.Parallel()
	whole := publicInstance(t, webAt(t, pubHost, "web"))
	if got := whole.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil {
		t.Fatal(got.err)
	}
	all := whole.publicWrites()
	for n := 2; n <= len(all); n++ {
		where := strings.ReplaceAll(all[n-1], "/", "_")
		t.Run("publish/"+where, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			var other string
			r.atWrite(n, func(q kubetest.Request) (int, []byte, bool) {
				r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision, d.Budget.MonthlyUSDCents = d.Revision+1, 2100 })
				other = r.value(t, routes.ConfigMapName, routes.Key)
				return 0, nil, false
			})
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if r.value(t, routes.ConfigMapName, routes.Key) != other {
				t.Error("the other command's record is gone")
			}
			// The entrance's own writes are the last ones, and go together.
			late := strings.HasSuffix(where, deploy.Entrance)
			if got.err == nil && !late {
				t.Errorf("all is well although the record moved:\n%s", got.stderr)
			}
			if got.err != nil && strings.Count(got.err.Error(), "route record") > 1 {
				t.Errorf("it went on after the other command, and says it again: %v", got.err)
			}
			if after := r.publicWrites(); got.err != nil && len(after) > n+4 {
				t.Errorf("%d writes after the other command's", len(after)-n)
			}
			r.letsIn(t)
		})
		t.Run("run/"+where, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			mine := "registry.example/web@" + sha("9")
			r.atWrite(n, func(q kubetest.Request) (int, []byte, bool) {
				r.deploys(t, mine, r.routes(t))
				return 0, nil, false
			})
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			st, err := r.writer(t).DeploymentState(t.Context(), "shop", "web")
			// Right between the last reading of the application and its write nobody
			// can tell.
			if err != nil || st.Images["web"] != mine && all[n-1] != "PATCH "+webPath {
				t.Errorf("the application runs %q and not what 'farcast run' deployed (%v)", st.Images["web"], err)
			}
			r.runsAnew(t, "web")
		})
	}
}

// deploys is what 'farcast run' does to shop/web when it has read this record.
func (r *redeployRig) deploys(t *testing.T, image string, d *routes.Document) {
	t.Helper()
	one := 1
	stream, err := translate.RenderWorkload(translate.Workload{Namespace: "shop", Deployment: "shop", App: "web", Image: image, Origin: shopOrigin(t),
		Replicas: &one, Door: &translate.Door{Image: d.DoorImage, Replaced: d.Replaced}})
	if err != nil {
		t.Error(err)
	}
	for _, doc := range strings.Split(string(stream), "\n---\n") {
		var v map[string]any
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			t.Error(err)
		}
		if v["kind"] == "Deployment" {
			v["status"] = deployment("shop", "web", 1, nil, nil)["status"]
			r.app(v)
		}
	}
}

// A 'farcast run' that had read the old route record ends between the two
// readings of the application. Its image stays, and it gets the new door.
func TestRedeployKeepsWhatWasDeployedAMomentAgo(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	was, mine, done := r.routes(t), "registry.example/web@"+sha("9"), false
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if !done && isWrite(q) && strings.HasPrefix(q.Path, "/api/v1/namespaces/shop/secrets/") {
			done = true
			r.deploys(t, mine, was)
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil || !done {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	if st, err := r.writer(t).DeploymentState(t.Context(), "shop", "web"); err != nil || st.Images["web"] != mine {
		t.Errorf("the application runs %q (%v)", st.Images["web"], err)
	}
	r.runsAnew(t, "web")
}

// The write of the route record happens and its answer is lost.
func TestRedeployWhenTheAnswerOfTheRecordIsLost(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			r.losesAnswer(t, 0, status, false)
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			r.runsAnew(t, "web")

			r = publicInstance(t, webAt(t, pubHost, "web"))
			r.losesAnswer(t, 0, status, true)
			got = r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err == nil || !strings.Contains(got.err.Error(), "nobody knows whether it was written") {
				t.Fatalf("unread: %v", got.err)
			}
			r.before = nil
			if got = r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil {
				t.Fatalf("again: %v\n%s", got.err, got.stderr)
			}
			r.runsAnew(t, "web")
		})
	}
}

// Nothing that is stopped starts, also when it was stopped while the command
// ran. TechnoCore's own Deployment is never written.
func TestRedeployStartsNothingThatIsStopped(t *testing.T) {
	t.Parallel()
	closes := func(r *redeployRig) { r.state, r.reason = "closed", kernel.StopReasonPublicLimit }
	for _, c := range []struct {
		name string
		do   func(t *testing.T, r *redeployRig)
		web  int
		says []string
	}{
		{"both before", func(t *testing.T, r *redeployRig) {
			closes(r)
			r.scaledToZero(t, "shop", "web")
			r.scaledToZero(t, routes.Namespace, deploy.Entrance)
			r.partsLook(t)
		}, 0, []string{"shop/web is stopped. It gets the new door and stays stopped", msgPublicHalting}},
		{"the entrance, when the renewer is written", func(t *testing.T, r *redeployRig) {
			r.atWrite(9, func(kubetest.Request) (int, []byte, bool) {
				closes(r)
				r.scaledToZero(t, routes.Namespace, deploy.Entrance)
				return 0, nil, false
			})
		}, 1, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			c.do(t, r)
			if c.web == 0 {
				if got, _ := anewIn(t, r); !slices.Equal(got, []string{deploy.Renewer}) {
					t.Errorf("what the plan says restarts: %v", got)
				}
			}
			got := r.redeploy(t, output.ModeJSON, []string{"y"})
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			res := printedAs[redeployResult](t, got.stdout)
			if res.Public == nil || res.Public.Site.State != "closed" || res.Public.Site.Reason != kernel.StopReasonPublicLimit {
				t.Errorf("the result: %s", got.stdout)
			}
			st, err := r.writer(t).DeploymentState(t.Context(), "shop", "web")
			if err != nil || wantsCopy(st) != (c.web > 0) {
				t.Errorf("the application has copies: %v (%v)", wantsCopy(st), err)
			}
			if n := r.copies(t, deploy.Entrance); n != 0 {
				t.Errorf("the entrance has %d copies", n)
			}
			for _, w := range c.says {
				if !strings.Contains(got.stderr, w) {
					t.Errorf("not said: %q\n%s", w, got.stderr)
				}
			}
			r.runsAnew(t, "web")
			for _, w := range r.written() {
				if strings.Contains(w, "/deployments/"+tcdeploy.DefaultName) {
					t.Errorf("TechnoCore's Deployment was written: %s", w)
				}
			}
		})
	}
}

// Somebody deleted TechnoCore's keys, and TechnoCore started again after that. So
// it has none, visitors cannot come in, and this command repairs it.
func TestRedeployBringsBackLostKeys(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.s.Remove("v1", "Secret", routes.Namespace, tcdeploy.ConcourseSecretName)
	r.restarts()
	r.partsLook(t)
	if r.shut == 0 {
		t.Fatal("the test's TechnoCore lets visitors in without keys")
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	r.letsIn(t)
	r.runsAnew(t, "web")
	if !strings.Contains(got.stderr, msgPublicKeyless) {
		t.Errorf("it does not say what it repairs:\n%s", got.stderr)
	}
}

// Without TechnoCore's answer the command does not go on, and says which of the
// things that can have happened did.
func TestRedeployWhenTechnoCoreDoesNotAnswer(t *testing.T) {
	t.Parallel()
	also := func(edit func(*kernel.PublicObservation)) func(*testing.T, *redeployRig) {
		return func(_ *testing.T, r *redeployRig) {
			sees := r.sees
			r.sees = func(cp *kernel.Checkpoint) {
				if sees(cp); cp.Observed.Public != nil {
					edit(cp.Observed.Public)
				}
			}
		}
	}
	for _, c := range []struct {
		name string
		do   func(t *testing.T, r *redeployRig)
		says string
		kind string
		keys bool // the new keys lie in the cluster
		new  bool // the entrance was replaced
		also []string
	}{
		{"it stops looking after the record", func(t *testing.T, r *redeployRig) {
			r.atWrite(2, func(kubetest.Request) (int, []byte, bool) { r.blind = true; return 0, nil, false })
		}, "TechnoCore has not seen the change after 6 minutes. No new keys were made", kindTimeout, false, false,
			[]string{"visitors probably cannot come in now", "'farcast world atlas'", "'farcast kernel deploy atlas'"}},
		{"this machine loses the cluster after the record", func(t *testing.T, r *redeployRig) { r.unreadableAfter(renewerPath) },
			"nobody knows how TechnoCore stands: read TechnoCore's checkpoint: ", kindForbidden, false, false, []string{". " + msgAnewNoKeys}},
		{"this machine loses the cluster after the keys", func(t *testing.T, r *redeployRig) { r.unreadableAfter(keysPath) },
			"nobody knows how TechnoCore stands: read TechnoCore's checkpoint: ", kindForbidden, true, false, []string{". " + msgAnewHasKeys}},
		{"this machine loses the cluster after the entrance", func(t *testing.T, r *redeployRig) { r.unreadableAfter(entrancePath) },
			"the new visitors' entrance runs, and nobody knows how TechnoCore stands: read TechnoCore's checkpoint: ", kindForbidden, true, true, nil},
		{"it looks, and cannot read the record", also(func(p *kernel.PublicObservation) {
			p.Revision, p.Leased, p.Problems = 1, 0, []string{"It may not read the route record."}
		}), "TechnoCore looks at the instance, and has not taken the change over after 6 minutes. TechnoCore says: It may not read the route record.", kindTimeout, false, false,
			[]string{"visitors probably cannot come in now", "'farcast publish check atlas' says what is in its way"}},
		{"it cannot see the Pods", func(t *testing.T, r *redeployRig) {
			sees := r.sees
			r.sees = func(cp *kernel.Checkpoint) {
				if sees(cp); r.anew(t) > 0 {
					cp.Observed.Public.Leased, cp.Observed.Unreachable = 0, []string{routes.Namespace + ": no answer"}
				}
			}
		}, "TechnoCore looks at the instance, and has not taken the change over after 6 minutes", kindTimeout, false, false, nil},
		{"it stops looking after the keys while the site rests", func(t *testing.T, r *redeployRig) {
			r.state = string(lease.Resting)
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				r.blind = r.blind || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
		}, "TechnoCore does not look at the instance any more", kindTimeout, true, false, nil},
		{"it cannot read the new keys while the site rests", func(t *testing.T, r *redeployRig) {
			r.deaf, r.state = true, string(lease.Resting)
			looks, written := r.waited, false
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				written = written || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
			// Without a lease to give it writes down only every five minutes and a
			// half, so its last look is that old when the wait ends.
			r.waited = func() {
				looks()
				r.blind = written
			}
		}, "TechnoCore looks at the instance, and does not work with the new keys after 6 minutes", kindTimeout, true, false, []string{msgAnewOldGoesOn}},
		{"it cannot read the new keys", func(t *testing.T, r *redeployRig) { r.deaf = true },
			"TechnoCore looks at the instance, and does not work with the new keys after 6 minutes", kindTimeout, true, false, []string{msgAnewOldGoesOn}},
		{"it cannot read them, and there was no entrance", func(t *testing.T, r *redeployRig) {
			r.deaf = true
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
			r.partsLook(t)
		}, "TechnoCore looks at the instance, and does not work with the new keys after 6 minutes", kindTimeout, true, false, []string{msgAnewNobodyIn}},
		{"it stops looking after the keys", func(t *testing.T, r *redeployRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				r.blind = r.blind || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
		}, "TechnoCore does not look at the instance any more", kindTimeout, true, false,
			[]string{"visitors probably cannot come in now", "it may know only the new keys", "'farcast world atlas'", "'farcast kernel deploy atlas'"}},
		// It looked once after that. But a lease lasts five minutes, and this wait six.
		{"it stops looking a moment after the keys", func(t *testing.T, r *redeployRig) {
			r.deaf = true
			written, looks := false, r.waited
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				written = written || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
			r.waited = func() {
				looks()
				r.blind = written
			}
		}, "TechnoCore does not look at the instance any more", kindTimeout, true, false, []string{"visitors probably cannot come in now"}},
		{"it had none, and gets none", func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "Secret", routes.Namespace, tcdeploy.ConcourseSecretName)
			r.restarts()
			r.partsLook(t)
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				r.blind = r.blind || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
		}, "TechnoCore had no keys for the visitors' entrance, and does not work with the new ones after 6 minutes", kindTimeout, true, false, nil},
		{"the new meter does not answer", func(t *testing.T, r *redeployRig) { r.mute = true },
			"TechnoCore has not let everybody in after 6 minutes", kindTimeout, true, true, nil},
		// Each sign counts alone: TechnoCore goes on giving leases for a while to an
		// entrance whose meter is silent, or that still has the old keys.
		{"only the meter is silent", also(func(p *kernel.PublicObservation) { p.Meter = "silent" }),
			"TechnoCore has not let everybody in after 6 minutes", kindTimeout, true, true, nil},
		{"only the keys are old", also(func(p *kernel.PublicObservation) { p.OldKeysSince = time.Unix(1, 0).UTC() }),
			"TechnoCore has not let everybody in after 6 minutes", kindTimeout, true, true, nil},
		{"only one Pod has a lease", also(func(p *kernel.PublicObservation) { p.Pods = p.Leased + 1 }),
			"TechnoCore has not let everybody in after 6 minutes", kindTimeout, true, true, nil},
		{"only the record of the entrance is old", also(func(p *kernel.PublicObservation) { p.EntranceRevision = 1 }),
			"TechnoCore has not let everybody in after 6 minutes", kindTimeout, true, true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			c.do(t, r)
			before, _ := r.keysIn(t)
			was := string(r.s.Stored("apps/v1", "Deployment", routes.Namespace, deploy.Entrance))
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err == nil || !strings.Contains(got.err.Error(), c.says) || kindOf(classified(got.err)) != c.kind {
				t.Fatalf("%v (%s)", got.err, kindOf(classified(got.err)))
			}
			stands := 0
			for _, w := range []string{"nobody knows how TechnoCore stands", "TechnoCore does not look", "TechnoCore looks at"} {
				if strings.Contains(got.err.Error(), w) {
					stands++
				}
			}
			if stands > 1 {
				t.Errorf("it says two things about TechnoCore: %v", got.err)
			}
			if !strings.Contains(got.err.Error(), `the private tunnel of instance "atlas" runs with its new certificates`) {
				t.Errorf("it does not say that the tunnel is done: %v", got.err)
			}
			if !strings.Contains(got.stdout, "    visitors:  not known. 'farcast publish check atlas' says how it stands\n") {
				t.Errorf("the result:\n%s", got.stdout)
			}
			for _, w := range c.also {
				if !strings.Contains(got.err.Error(), w) {
					t.Errorf("not said: %q\n%v", w, got.err)
				}
			}
			if n := strings.Count(strings.ToLower(got.err.Error()), "the same command"); n != 1 {
				t.Errorf("it says %d times what to do next: %v", n, got.err)
			}
			if now, _ := r.keysIn(t); (now != before) != c.keys {
				t.Errorf("new keys: %v", now != before)
			}
			if now := string(r.s.Stored("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)); (now != was) != c.new {
				t.Errorf("the entrance was replaced: %v", now != was)
			}
		})
	}
}

// What cannot be started anew is left alone and named, after the tunnel's part,
// and nothing public is written.
func TestRedeployLeavesThePublicSideAlone(t *testing.T) {
	t.Parallel()
	look := func(t *testing.T, r *redeployRig, edit func(*kernel.Checkpoint)) {
		cp, err := kernel.DecodeCheckpoint([]byte(r.value(t, kernel.DefaultCheckpointName, kernel.CheckpointKey())))
		if err != nil {
			t.Fatal(err)
		}
		r.look(t, r.spent(t, 12), func(next *kernel.Checkpoint) {
			next.Last, next.Observed, next.Public, next.PublicVersion = cp.Last, cp.Observed, cp.Public, cp.PublicVersion
			edit(next)
		})
		r.waited = nil
	}
	open := []routes.Route{webAt(t, pubHost, "web")}
	for _, c := range []struct {
		name  string
		rs    []routes.Route
		do    func(t *testing.T, r *redeployRig)
		flags []string
		says  string
		kind  string // "" when the command ends well
		yes   string // what --yes says, the same as says when ""
	}{
		{"nothing is open", nil, func(t *testing.T, r *redeployRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Address, d.AddressName = pubNumber, pubName })
			r.applied(t)(deploy.RenderRenewer(deploy.RenewerConfig{Image: "registry.example/concourse-renewer@" + sha("d"), Copies: 1}))
			r.partsLook(t)
		}, nil, "Nothing is public on instance \"atlas\", and yet there is: the certificate renewer.", "", ""},
		{"the record is gone", open, func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
		}, nil, "The public side of instance \"atlas\" stays as it is", kindDocumentUnreadable, ""},
		{"the record is damaged", open, func(t *testing.T, r *redeployRig) {
			r.configMap(routes.ConfigMapName, routes.Key, `{"version":1,"revision":"x"}`)
		}, nil, "The public side of instance \"atlas\" stays as it is", kindDocumentUnreadable, ""},
		{"the record is not read", open, func(t *testing.T, r *redeployRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if q.Path != recordPath {
					return 0, nil, false
				}
				return failedAt(http.StatusForbidden)
			}
		}, nil, "The public side of instance \"atlas\" stays as it is", kindForbidden, ""},
		{"the renewer's record is not read", open, func(t *testing.T, r *redeployRig) {
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !strings.HasSuffix(q.Path, "/configmaps/"+routes.CertificatesConfigMap) {
					return 0, nil, false
				}
				return failedAt(http.StatusForbidden)
			}
		}, nil, "it could not be read: read the certificate renewer's record: ", kindForbidden, msgPublicYes},
		{"TechnoCore wrote nothing", open, func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, kernel.DefaultCheckpointName)
			r.waited = nil
		}, nil, "TechnoCore has not written down yet how the instance stands", kindNotCheckpointed, msgPublicYes},
		{"TechnoCore is away", open, func(t *testing.T, r *redeployRig) { r.now, r.waited = r.now.Add(16*time.Minute), nil }, nil,
			"TechnoCore has not looked at the instance for more than 15 minutes", kindNotCheckpointed, msgPublicYes},
		{"TechnoCore is older", open, func(t *testing.T, r *redeployRig) {
			look(t, r, func(cp *kernel.Checkpoint) { cp.Observed.Public.LeaseKeys = "" })
		}, nil, "TechnoCore is from before this farcast", kindVersionSkew, msgPublicYes},
		{"TechnoCore is from before public sites", open, func(t *testing.T, r *redeployRig) {
			look(t, r, func(cp *kernel.Checkpoint) { cp.PublicVersion, cp.Observed.Public, cp.Public = 0, nil, nil })
		}, nil, "TechnoCore is from before this farcast", kindVersionSkew, msgPublicYes},
		{"TechnoCore's checkpoint is damaged", open, func(t *testing.T, r *redeployRig) {
			r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{")
			r.waited = nil
		}, nil, "run the same command again then. If it stays, 'farcast logs atlas technocore --namespace farcast-system' shows why TechnoCore does not start", kindDocumentUnreadable, msgPublicYes},
		{"TechnoCore is newer", open, func(t *testing.T, r *redeployRig) {
			r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), `{"version":99}`)
			r.waited = nil
		}, nil, "Run the same command with the farcast that brought this TechnoCore", kindVersionSkew, msgPublicYes},
		{"TechnoCore never saw it", open, func(t *testing.T, r *redeployRig) {
			look(t, r, func(cp *kernel.Checkpoint) { cp.Observed.Public = nil })
		}, nil, msgPublicNotYet, kindNotCheckpointed, msgPublicYes},
		{"nobody knows its certificate authority", open, func(t *testing.T, r *redeployRig) {
			raw := strings.ReplaceAll(r.value(t, routes.ConfigMapName, routes.Key), "https://dv.acme-v02.test-api.pki.goog/", "https://ca.example/")
			r.configMap(routes.ConfigMapName, routes.Key, raw)
		}, nil, "it cannot be used", kindDocumentUnreadable, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, c.rs...)
			c.do(t, r)
			mark := len(r.s.Requests())
			stays := func(t *testing.T, got answered, says, kind string) {
				t.Helper()
				if all := got.stderr + fmt.Sprint(got.err); !strings.Contains(all, says) {
					t.Errorf("not said: %q\nerr %v\n%s", says, got.err, got.stderr)
				}
				if got.err != nil && strings.Count(got.err.Error(), "reader grant") > 1 {
					t.Errorf("it says the same twice: %v", got.err)
				}
				if kind == "" && got.err != nil || kind != "" && (got.err == nil || kindOf(got.err) != kind) {
					t.Errorf("it ended with %v (%s), want %q", got.err, kindOf(got.err), kind)
				}
				if !strings.Contains(got.stdout, "rollout:     complete") || !strings.Contains(got.stdout, "public side: stays as it was") {
					t.Errorf("the result:\n%s", got.stdout)
				}
				for _, q := range r.s.Requests()[mark:] {
					if isWrite(q) && !strings.Contains(q.Path, "fatline") && !strings.HasSuffix(q.Path, "/namespaces/farcast-system") || q.Path == "/api/v1/namespaces/farcast-system/configmaps/"+fldeploy.PolicyConfigMap && isWrite(q) {
						t.Errorf("written: %s %s", q.Method, q.Path)
					}
				}
			}
			stays(t, r.redeploy(t, output.ModeHuman, []string{"y"}, c.flags...), c.says, c.kind)
			yes := c.yes
			if yes == "" {
				yes = c.says
			}
			stays(t, r.redeploy(t, output.ModeHuman, nil, append([]string{"--yes"}, c.flags...)...), yes, "")
		})
	}
}

// --yes does the tunnel's part alone, and says so where something is open.
func TestRedeployYesLeavesThePublicSide(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	got := r.redeploy(t, output.ModeJSON, nil, "--yes")
	if got.err != nil {
		t.Fatal(got.err)
	}
	if res := printedAs[redeployResult](t, got.stdout); res.Public == nil || res.Public.Status != publicUntouched || !strings.Contains(res.Public.Says, msgPublicYes) {
		t.Errorf("the result: %s", got.stdout)
	}
	if !strings.Contains(got.stderr, msgPublicYes) || r.anew(t) != 0 {
		t.Errorf("anew %d times:\n%s", r.anew(t), got.stderr)
	}
}

// Without a reader nobody could look before the question. The tunnel is done, and
// an open site is an error that names what helps.
func TestRedeployWithoutAReader(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{true, false} {
		t.Run(fmt.Sprint(open), func(t *testing.T) {
			t.Parallel()
			var rs []routes.Route
			if open {
				rs = append(rs, webAt(t, pubHost, "web"))
			}
			r := publicInstance(t, rs...)
			r.keep(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if !strings.Contains(got.stderr, "Whether something is public on instance \"atlas\" was not read, because its reader is not granted. If something is, it stays as it is.") {
				t.Errorf("before the question:\n%s", got.stderr)
			}
			if !open {
				if got.err != nil || strings.Contains(got.stdout, "public side") {
					t.Errorf("%v\n%s", got.err, got.stdout)
				}
				return
			}
			if got.err == nil || !strings.Contains(got.err.Error(), "farcast reader grant atlas") || kindOf(got.err) != kindCredentialMissing || r.anew(t) != 0 {
				t.Errorf("%v, anew %d times", got.err, r.anew(t))
			}
		})
	}
}

// The reader is refused at the first reading. The command says what refused it,
// before the question, and in the plan only that it could not read.
func TestRedeploySaysWhyNobodyCouldLook(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.As == "reader" && q.Path == "/api/v1/namespaces" {
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
	const because = "because its reader could not read the cluster"
	got := r.redeploy(t, output.ModeHuman, nil, "--plan")
	if got.err != nil || !strings.Contains(got.stdout, because) || !strings.Contains(got.stdout, "403") || strings.Contains(got.stdout, "as its writer") {
		t.Errorf("the plan: %v\n%s\n%s", got.err, got.stdout, got.stderr)
	}
	got = r.redeploy(t, output.ModeHuman, []string{"y"})
	question := strings.Index(got.stderr, msgRedeployQuestion)
	if question < 0 || !strings.Contains(got.stderr[:question], because) || !strings.Contains(got.stderr[:question], "403") {
		t.Errorf("before the question:\n%s", got.stderr)
	}
	if got.err == nil || kindOf(got.err) != kindForbidden || r.publicWrites() != nil || !strings.Contains(got.err.Error(), "403") {
		t.Errorf("%v (%s)", got.err, kindOf(got.err))
	}
}

// A part that somebody deleted comes back, and the question has its price.
func TestRedeployBringsBackWhatIsGone(t *testing.T) {
	t.Parallel()
	entrance := pricing.PodMonthlyUSD(deploy.EntranceRequestCPUMilli+deploy.MeterRequestCPUMilli, deploy.EntranceRequestMemMiB+deploy.MeterRequestMemMiB)
	renewer := pricing.PodMonthlyUSD(deploy.RenewerRequestCPUMilli, deploy.RenewerRequestMemMiB)
	if entrance == renewer {
		t.Fatal("the two parts cost the same, so this test cannot tell them apart")
	}
	for _, c := range []struct {
		name  string
		do    func(t *testing.T, r *redeployRig)
		price float64
		says  string
		site  string
	}{
		{"the entrance", func(t *testing.T, r *redeployRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, entrance, "Brought back because they are not there: the visitors' entrance", "open"},
		{"the entrance of a site that rests", func(t *testing.T, r *redeployRig) {
			r.state = string(lease.Resting)
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, entrance, "Brought back because they are not there: the visitors' entrance", "resting"},
		{"both", func(t *testing.T, r *redeployRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}, entrance + renewer, "Brought back because they are not there: the visitors' entrance, the certificate renewer", "open"},
		{"the entrance that sent too much", func(t *testing.T, r *redeployRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicMeter
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, 0, fmt.Sprintf(msgPublicThen, writeName, writeName), "closed"},
		{"the entrance of a closed site", func(t *testing.T, r *redeployRig) {
			r.state, r.reason = "closed", kernel.StopReasonPublicLimit
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, 0, "comes back without a copy, because TechnoCore keeps the public side closed (" + kernel.StopReasonText(kernel.StopReasonPublicLimit) + "). Raise the limit with ", "closed"},
		{"the renewer", func(t *testing.T, r *redeployRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
		}, renewer, "Brought back because they are not there: the certificate renewer", "open"},
		{"a renewer without a copy", func(t *testing.T, r *redeployRig) {
			r.applied(t)(deploy.RenderRenewer(deploy.RenewerConfig{Image: "registry.example/concourse-renewer@" + sha("d"), Copies: 0}))
		}, renewer, "Brought back because they are not there: the certificate renewer", "open"},
		{"the load balancer", func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "Service", routes.Namespace, deploy.Entrance)
		}, 0, "Brought back because they are not there: the load balancer for visitors", "open"},
		{"the renewer's record", func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		}, 0, msgPublicRecord, "open"},
		{"the renewer and its record", func(t *testing.T, r *redeployRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		}, renewer, msgPublicRecord, "open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			c.do(t, r)
			r.partsLook(t)
			if c.name == "the renewer's record" {
				r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
			}
			got := r.redeploy(t, output.ModeJSON, []string{"y"})
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			price := ""
			if c.price > 0 {
				price = fmt.Sprintf("What comes back costs about %s a month.", money(costCurrency, cents(c.price)))
			}
			if !strings.Contains(got.stderr, c.says) || !strings.Contains(got.stderr, price) || price == "" && strings.Contains(got.stderr, "What comes back costs") {
				t.Errorf("before the question, which has to say %q:\n%s", price, got.stderr)
			}
			if strings.Contains(got.stderr, "'farcast redeploy "+writeName+"' brings it back") {
				t.Errorf("it is told to run itself:\n%s", got.stderr)
			}
			if strings.Contains(got.stderr, "it is replaced now") {
				t.Errorf("nothing is replaced before the yes:\n%s", got.stderr)
			}
			if strings.Contains(got.stderr, msgAnewForgot) {
				t.Errorf("nothing was forgotten:\n%s", got.stderr)
			}
			r.runsAnew(t, "web")
			if res := printedAs[redeployResult](t, got.stdout); res.Public.Site.State != c.site {
				t.Errorf("the result: %s", got.stdout)
			}
			if want := map[bool]int{true: 0, false: 1}[c.site == "closed"]; r.copies(t, deploy.Entrance) != want || r.copies(t, deploy.Renewer) != 1 {
				t.Errorf("the entrance has %d copies and the renewer %d", r.copies(t, deploy.Entrance), r.copies(t, deploy.Renewer))
			}
		})
	}
}

// A load balancer that comes back with another address than the hostnames lead to
// is an error, and nothing is closed.
func TestRedeployAnotherAddress(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Address = "203.0.113.77" })
	r.s.Remove("v1", "Service", routes.Namespace, deploy.Entrance)
	r.partsLook(t)
	for _, c := range []struct{ name, address, says, kind string }{
		{"the first time", "", "the load balancer for visitors has the address 203.0.113.10, and not the reserved one, 203.0.113.77, to which the hostnames lead. ", kindClusterRejected},
		// Now the load balancer is there, and nothing better.
		{"the second time", "", "the load balancer for visitors has the address 203.0.113.10, and not the reserved one, 203.0.113.77, to which the hostnames lead. ", kindClusterRejected},
		{"none at all", "none", "the load balancer for visitors has no address after 5 minutes, and the hostnames lead to the reserved one, 203.0.113.77. ", kindTimeout},
	} {
		r.address = c.address
		got := r.redeploy(t, output.ModeHuman, []string{"y"})
		if got.err == nil || !strings.HasSuffix(got.err.Error(), c.says+fmt.Sprintf(msgAnewReserved, writeName)) || kindOf(got.err) != c.kind {
			t.Errorf("%s: %v (%s)", c.name, got.err, kindOf(got.err))
		}
		if !strings.Contains(got.stdout, "    visitors:  cannot come in: the load balancer does not have the address that the hostnames lead to\n") {
			t.Errorf("%s: the result:\n%s", c.name, got.stdout)
		}
		if r.copies(t, deploy.Entrance) != 1 || len(r.routes(t).Routes) != 1 {
			t.Errorf("%s: something was closed", c.name)
		}
	}
	r.address = "203.0.113.77"
	if got := r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil || !strings.Contains(got.stdout, "    visitors:  can come in\n") {
		t.Errorf("with the right address: %v\n%s", got.err, got.stdout)
	}
	// Of a site that TechnoCore keeps closed, that reason stays the first one.
	r.address = ""
	r.closes(t, kernel.StopReasonPublicLimit)
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || !strings.Contains(got.err.Error(), "the load balancer for visitors has the address 203.0.113.10") ||
		!strings.Contains(got.stdout, "    visitors:  cannot come in ("+kernel.StopReasonText(kernel.StopReasonPublicLimit)+"): Raise the limit") {
		t.Errorf("a closed one: %v\n%s", got.err, got.stdout)
	}
}

// A new entrance that does not start is taken away again while the old one still
// serves, because TechnoCore would soon close the site for its silence. What is
// put back is the copy that runs, whatever an earlier run left in the Deployment.
func TestRedeployPutsTheOldEntranceBack(t *testing.T) {
	t.Parallel()
	shutBy := func(reason string) func(*testing.T, *redeployRig) {
		return func(t *testing.T, r *redeployRig) {
			r.during = map[string]func(){deploy.Entrance: func() {
				if r.state != string(lease.Closed) {
					r.closes(t, reason)
				}
			}}
		}
	}
	const shut = "TechnoCore has closed the site meanwhile ("
	silent := kernel.StopReasonText(kernel.StopReasonPublicMeterSilent) + ")"
	late := func(t *testing.T, r *redeployRig) { // it has given the old one a lease a moment before
		r.during = map[string]func(){deploy.Entrance: func() {
			end, looks := r.now.Add(7*time.Minute), r.waited
			r.waited = func() {
				if !end.IsZero() && r.now.After(end) {
					end = time.Time{}
					r.restarts()
				}
				looks()
			}
		}}
	}
	for _, c := range []struct {
		name string
		do   func(t *testing.T, r *redeployRig)
		ends error
		says []string
		back bool
		site string // "" is open
		next string // what the error and the result both say
	}{
		{"in time", func(_ *testing.T, r *redeployRig) { r.silent = 442 }, kube.ErrTimedOut,
			[]string{"the new visitors' entrance did not start: ", msgAnewPutBack + msgAnewSilence + ". At its last look it had counted 7 of them"}, true, "", ""},
		{"Kubernetes gave up", nil, kube.ErrRolloutStalled, []string{msgAnewPutBack, "it had counted 0 of them"}, true, "", ""},
		{"today's part of the budget is used", func(_ *testing.T, r *redeployRig) { r.state = string(lease.Resting) }, kube.ErrTimedOut, []string{msgAnewPutBack}, true, "", ""},
		{"after a run of which nobody knows", func(t *testing.T, r *redeployRig) {
			r.halts = map[string]error{deploy.Entrance: errors.New("no answer")}
			if got := r.redeploy(t, output.ModeHuman, []string{"y"}); got.err == nil || !strings.Contains(got.err.Error(), "nobody knows whether the new visitors' entrance has started: ") {
				t.Fatalf("the run before: %v", got.err)
			}
		}, kube.ErrTimedOut, []string{msgAnewPutBack}, true, "", ""},
		{"its copy is another one than before the keys", func(t *testing.T, r *redeployRig) {
			written, looks := false, r.waited
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				written = written || isWrite(q) && q.Path == keysPath
				return 0, nil, false
			}
			r.waited = func() {
				if written {
					r.waited = looks
					r.pod(t, r.started) // on another machine, and it starts with the new keys
					_, r.startedWith = r.keysIn(t)
				}
				looks()
			}
		}, kube.ErrTimedOut, []string{msgAnewPutBack}, true, "", ""},
		{"it cannot be written", func(_ *testing.T, r *redeployRig) {
			n := 0
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !isWrite(q) || q.Path != entrancePath {
					return 0, nil, false
				}
				if n++; n < 2 {
					return 0, nil, false
				}
				return failedAt(http.StatusForbidden)
			}
		}, kube.ErrTimedOut, []string{"The old one goes on, but it is not sure that the new one is gone ("}, false, "", ""},
		{"it does not get alone again", func(_ *testing.T, r *redeployRig) { r.stuck = true }, kube.ErrTimedOut,
			[]string{"The old one goes on, but it is not sure that the new one is gone (", msgAnewSilence}, true, "", ""},
		{"no copy was ready", func(t *testing.T, r *redeployRig) { r.pod(t, "") }, kube.ErrTimedOut,
			[]string{"The old one was not put back (" + msgAnewNoOld + "), and the new one is still there. ", msgAnewSilence}, false, "", ""},
		{"nobody could come in before", func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "Secret", routes.Namespace, tcdeploy.ConcourseSecretName)
			r.restarts()
			r.partsLook(t)
		}, kube.ErrTimedOut, []string{msgAnewNobodyIn}, false, "", ""},
		// It knows only the new keys then, and the old entrance has the old ones.
		{"TechnoCore starts again meanwhile", func(t *testing.T, r *redeployRig) {
			r.during = map[string]func(){deploy.Entrance: func() { r.restarts(); r.partsLook(t) }}
		}, kube.ErrTimedOut, []string{msgAnewUnreached}, false, "", ""},
		{"it starts again as the wait ends", late, kube.ErrTimedOut, []string{msgAnewUnreached}, false, "", ""},
		{"the same while the site rests", func(t *testing.T, r *redeployRig) {
			r.state = string(lease.Resting)
			late(t, r)
		}, kube.ErrTimedOut, []string{msgAnewUnreached}, false, "", ""},
		{"it goes away meanwhile", func(t *testing.T, r *redeployRig) {
			r.during = map[string]func(){deploy.Entrance: func() { r.blind = true }}
		}, kube.ErrTimedOut, []string{"TechnoCore does not look at the instance any more. ", "'farcast kernel deploy atlas'"}, false, "", ""},
		{"it goes away while the site rests", func(t *testing.T, r *redeployRig) {
			r.state = string(lease.Resting)
			r.during = map[string]func(){deploy.Entrance: func() { r.blind = true }}
		}, kube.ErrTimedOut, []string{"TechnoCore does not look at the instance any more. "}, false, "", ""},
		{"this machine loses the cluster", func(t *testing.T, r *redeployRig) { r.unreadableAfter(entrancePath) },
			kube.ErrTimedOut, []string{"nobody knows how TechnoCore stands: read TechnoCore's checkpoint: ", msgAnewHasKeys}, false, "", ""},
		{"nobody knows", nil, errors.New("no answer"), []string{"nobody knows whether the new visitors' entrance has started: "}, false, "", ""},
		// To Kubernetes a Deployment without a copy is a finished one.
		{"TechnoCore closes the site for its silence", shutBy(kernel.StopReasonPublicMeterSilent), nil,
			[]string{"the new visitors' entrance did not start: " + msgAnewQuiet + ". " + shut + silent + ". The old one was put back without a copy. ", "again only when visitors can come in"},
			true, kernel.StopReasonPublicMeterSilent, "'farcast publish budget atlas <USD a month>' opens the site again with the old one"},
		{"it closes the site as the wait ends", shutBy(kernel.StopReasonPublicMeterSilent), kube.ErrTimedOut,
			[]string{"The old one was put back without a copy"}, true, kernel.StopReasonPublicMeterSilent, "opens the site again with the old one"},
		{"it has closed the site, and stops the entrance next", func(_ *testing.T, r *redeployRig) {
			r.during = map[string]func(){deploy.Entrance: func() { r.state, r.reason = string(lease.Closed), kernel.StopReasonPublicMeterSilent }}
		}, kube.ErrTimedOut, []string{"The old one was put back without a copy"}, true, kernel.StopReasonPublicMeterSilent, "opens the site again with the old one"},
		{"it closes the site for the limit as the wait ends", shutBy(kernel.StopReasonPublicLimit), kube.ErrTimedOut,
			[]string{"The old one was put back without a copy"}, true, kernel.StopReasonPublicLimit, "Raise the limit with 'farcast kernel deploy atlas --cost-limit <USD>'"},
		{"it closes the site for the limit before anybody saw it start", shutBy(kernel.StopReasonPublicLimit), nil,
			[]string{"before the new visitors' entrance had started, so nobody knows whether it starts. ", "run 'farcast redeploy atlas' with the farcast from before"},
			false, kernel.StopReasonPublicLimit, "Raise the limit with 'farcast kernel deploy atlas --cost-limit <USD>'"},
		{"it closes a site into which nobody could come", func(t *testing.T, r *redeployRig) {
			r.s.Remove("v1", "Secret", routes.Namespace, tcdeploy.ConcourseSecretName)
			r.restarts()
			r.partsLook(t)
			shutBy(kernel.StopReasonPublicMeterSilent)(t, r)
		}, nil, []string{"and the old one was not put back (" + msgAnewNoBetter + "). "}, false, kernel.StopReasonPublicMeterSilent,
			"So first run 'farcast redeploy atlas' with a farcast whose visitors' entrance starts, for example the one from before. After that: 'farcast publish budget atlas <USD a month>' opens it again"},
		{"it closes the site, and no copy was ready", func(t *testing.T, r *redeployRig) {
			r.pod(t, "")
			shutBy(kernel.StopReasonPublicMeterSilent)(t, r)
		}, nil, []string{"and the old one was not put back (" + msgAnewNoOld + "). "}, false, kernel.StopReasonPublicMeterSilent, "Opening the site now would start the new one"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			// The second time, so that the old one has a number too. The first time it
			// has another image than this farcast's.
			if c.name != "Kubernetes gave up" {
				if got := r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil {
					t.Fatal(got.err)
				}
			}
			was := r.template()
			if c.do != nil {
				c.do(t, r)
			}
			r.halts = map[string]error{deploy.Entrance: c.ends}
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err == nil {
				t.Fatalf("it says that all is well:\n%s", got.stdout)
			}
			for _, w := range append(c.says, c.next) {
				if !strings.Contains(got.err.Error(), w) {
					t.Errorf("not said: %q\n%v", w, got.err)
				}
			}
			if strings.Contains(got.err.Error(), "The same command does everything again") {
				t.Errorf("it says twice what to do next: %v", got.err)
			}
			if !strings.Contains(got.stdout, c.next) {
				t.Errorf("the result does not say %q:\n%s", c.next, got.stdout)
			}
			copies, visitors := 1, "    visitors:  not known"
			if c.site != "" {
				copies, visitors = 0, "    visitors:  cannot come in ("+kernel.StopReasonText(c.site)+"): "
			}
			if !strings.Contains(got.stdout, "public side: not finished") || !strings.Contains(got.stdout, visitors) {
				t.Errorf("the result:\n%s", got.stdout)
			}
			if back := r.template() == was; back != c.back || r.copies(t, deploy.Entrance) != copies {
				t.Errorf("the old one was put back: %v, with %d copies", back, r.copies(t, deploy.Entrance))
			}
			if !c.back || c.site != "" || r.stuck {
				return
			}
			uid := r.uid
			if r.letsIn(t); r.uid != uid {
				t.Error("the old one was started again")
			}
			r.halts = nil
			if got = r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil {
				t.Fatalf("the next time: %v", got.err)
			}
			r.runsAnew(t, "web")
		})
	}
}

// TechnoCore closes the site for the limit after the new entrance has started. Then
// everything was started anew, and the result says what opens the site.
func TestRedeployOfASiteThatIsClosedAtTheEnd(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	looks := r.waited
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && q.Path == entrancePath {
			r.waited = func() { r.waited = looks; r.closes(t, kernel.StopReasonPublicLimit) }
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil || !strings.Contains(got.stdout, "public side: started anew") || !strings.Contains(got.stdout, "cannot come in ("+kernel.StopReasonText(kernel.StopReasonPublicLimit)+"): Raise the limit") {
		t.Fatalf("%v\n%s", got.err, got.stdout)
	}
	r.runsAnew(t, "web")
}

// The Deployment of the new entrance is written, and what comes after it fails.
// Then nobody knows how it stands, and nothing says that the old one goes on.
func TestRedeployWritesHalfOfTheEntrance(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, path, says string }{
		{"after the Deployment", "/api/v1/namespaces/farcast-system/services/" + deploy.Entrance, "nobody knows whether the new visitors' entrance has started: "},
		{"before it", "/apis/networking.k8s.io/v1/namespaces/farcast-system/networkpolicies/" + deploy.Entrance, msgAnewOldGoesOn},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			refused := false
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if !isWrite(q) || q.Path != c.path {
					return 0, nil, false
				}
				refused = true
				return failedAt(http.StatusForbidden)
			}
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if !refused || got.err == nil || !strings.Contains(got.err.Error(), c.says) || kindOf(classified(got.err)) != kindForbidden {
				t.Fatalf("refused %v: %v (%s)\n%s", refused, got.err, kindOf(classified(got.err)), strings.Join(r.written(), "\n"))
			}
		})
	}
}

// Today's part of the budget is used. Everything starts anew all the same, and
// the result says when visitors can come in.
func TestRedeployWhileTheSiteRests(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.state = string(lease.Resting)
	r.partsLook(t)
	got := r.redeploy(t, output.ModeJSON, []string{"y"})
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	if site := printedAs[redeployResult](t, got.stdout).Public.Site; site.State != string(lease.Resting) || site.OpensAt != plan.Time(nextDay(r.now)) {
		t.Errorf("the result: %+v", site)
	}
	r.runsAnew(t, "web")
	if got = r.redeploy(t, output.ModeHuman, []string{"y"}); !strings.Contains(got.stdout, "    visitors:  can come in again at "+plan.Time(nextDay(r.now))+", because today's part of the budget is used\n") {
		t.Errorf("%v\n%s", got.err, got.stdout)
	}
}

// The command is stopped in the moment in which a step has ended well. That is no
// good end.
func TestRedeployStoppedBetweenTwoSteps(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	r.during = map[string]func(){deploy.Renewer: stop}
	env, out, _ := testEnvBoth(r.dir, output.ModeHuman)
	env.In = types("y")
	c := r.redeployer(t)
	open := c.newCluster
	c.newCluster = func(ref clusterRef) (clusterApplier, error) {
		cl, err := open(ref)
		return endsWell{cl}, err
	}
	if err := c.Run(ctx, env, []string{writeName}); !errors.Is(err, context.Canceled) || !strings.Contains(out.String(), "public side: not finished") {
		t.Errorf("%v\n%s", err, out)
	}
}

// endsWell is a writer whose wait for the renewer ends well, also when the
// command was stopped in it.
type endsWell struct{ clusterApplier }

func (w endsWell) RolloutStatus(ctx context.Context, ns, name string, timeout time.Duration) error {
	if name != deploy.Renewer {
		return w.clusterApplier.RolloutStatus(ctx, ns, name, timeout)
	}
	_ = w.clusterApplier.RolloutStatus(ctx, ns, name, timeout)
	return nil
}

// What does not start is named, and everything else is done.
func TestRedeployPartsThatDoNotStart(t *testing.T) {
	t.Parallel()
	gone := errors.New("no answer")
	for _, c := range []struct {
		name, part, says string
		ends             error
	}{
		{"the renewer", deploy.Renewer, "the new certificate renewer did not start: ", kube.ErrTimedOut},
		{"an application", "web", "Its old copy goes on serving visitors, and its new one costs money beside it", kube.ErrTimedOut},
		{"the renewer, and nobody knows", deploy.Renewer, "nobody knows whether the new certificate renewer has started: ", gone},
		{"an application, and nobody knows", "web", "nobody knows whether shop/web has started: ", gone},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"), webAt(t, "api."+pubHost, "api"))
			r.halts = map[string]error{c.part: c.ends}
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err == nil || !strings.Contains(got.err.Error(), c.says) {
				t.Fatalf("%v", got.err)
			}
			if n := strings.Count(strings.ToLower(got.err.Error()), "the same command"); n != 1 {
				t.Errorf("it says %d times what to do next: %v", n, got.err)
			}
			if !strings.Contains(got.stdout, "public side: not finished") || !strings.Contains(got.stdout, "    visitors:  can come in\n") {
				t.Errorf("the result:\n%s", got.stdout)
			}
			r.runsAnew(t, "web", "api")
			r.letsIn(t)
		})
	}
}

// anewIn are the public parts that the plan says restart, in its order, and the
// secrets for them that it says are made new.
func anewIn(t *testing.T, r *redeployRig) (restarts, mints []string) {
	t.Helper()
	got := r.redeploy(t, output.ModeJSON, nil, "--plan")
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	p := printedAs[struct {
		Bound struct {
			Facts []struct{ Type, Component, Because, What string }
		}
	}](t, got.stdout)
	for _, f := range p.Bound.Facts {
		switch {
		case f.Type == plan.TypeRestart && f.Because == plan.RestartReplaced:
			restarts = append(restarts, f.Component)
		case f.Type == plan.TypeMint && f.What != plan.MintFatLineLeaf && f.What != plan.MintOperatorLeaf:
			mints = append(mints, f.What)
		}
	}
	return restarts, mints
}

// Somebody else writes the application right after this command. The door that it
// has then is the old one, and that is said.
func TestRedeployBesideARunThatEndsLater(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	was := r.routes(t)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && strings.HasPrefix(q.Path, "/api/v1/namespaces/shop/services/farcast-door-") {
			r.deploys(t, "registry.example/web@"+sha("9"), was)
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || !strings.Contains(got.err.Error(), fmt.Sprintf(msgAnewAppRun, "shop/web")) || kindOf(got.err) != kindClusterRejected {
		t.Fatalf("%v (%s)", got.err, kindOf(got.err))
	}
	if strings.Contains(got.stdout, "new door:") {
		t.Errorf("the result:\n%s", got.stdout)
	}
}

// The renewer's record is gone, and the renewer that runs writes nothing into the
// new one in time. The command says what may be lost, and goes on.
func TestRedeployWhenTheOldRenewerSaysNothing(t *testing.T) {
	t.Parallel()
	for name, made := range map[string]bool{"this run makes it": false, "an earlier one made it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			oldRenewerSaysNothing(t, made)
		})
	}
}

func oldRenewerSaysNothing(t *testing.T, made bool) {
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
	if made {
		empty, err := certstatus.EmptyConfigMap()
		if err != nil {
			t.Fatal(err)
		}
		r.s.Put(json.RawMessage(empty))
	}
	r.waited = func() {
		was := r.s.Stored("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
		r.partsLook(t)
		if r.replaced(t, routes.Namespace, deploy.Renewer) == "" && was != nil {
			r.s.Put(json.RawMessage(was))
		}
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil || !strings.Contains(got.stderr, msgAnewForgot) {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	r.runsAnew(t, "web")
}

// The renewer's record is gone and cannot be made. So what the old renewer knew
// is lost, and that is said too.
func TestRedeployCannotMakeTheRenewersRecord(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
	r.waited = nil
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.Method == http.MethodPost && strings.HasSuffix(q.Path, "/configmaps") {
			r.waited = func() { r.partsLook(t) }
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || !strings.Contains(got.err.Error(), "make the certificate renewer's record: ") || !strings.Contains(got.stderr, msgAnewForgot) {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
}

// Without the account a new renewer could not start. One that runs stays, a
// missing one is made, and everything else is done.
func TestRedeployWithoutTheAccount(t *testing.T) {
	t.Parallel()
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprint(gone), func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			r.s.Remove("v1", "Secret", routes.Namespace, deploy.AccountSecret)
			if gone {
				r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Renewer)
			}
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err == nil || !strings.HasSuffix(got.err.Error(), "Run 'farcast publish rekey atlas --account', and then run the same command again") || kindOf(got.err) != kindNotFound {
				t.Fatalf("%v (%s)", got.err, kindOf(got.err))
			}
			if wrote := slices.Contains(r.written(), "PATCH "+renewerPath); wrote != gone {
				t.Errorf("the renewer was written: %v", wrote)
			}
			for _, name := range []string{deploy.Entrance} {
				if r.replaced(t, routes.Namespace, name) != "1" {
					t.Errorf("%s was not started anew", name)
				}
			}
			if r.replaced(t, "shop", "web") != "1" || r.shut > 0 {
				t.Error("the application was not started anew, or the site was closed")
			}
		})
	}
}

// An application that farcast does not know is left out and named, and one that
// does not start does not keep the rest from being done.
func TestRedeployGoesOnWithTheOtherApplications(t *testing.T) {
	t.Parallel()
	both := []routes.Route{webAt(t, pubHost, "web"), webAt(t, "api."+pubHost, "api")}
	t.Run("one is gone", func(t *testing.T) {
		t.Parallel()
		r := publicInstance(t, both...)
		r.s.Remove("apps/v1", "Deployment", "shop", "api")
		got := r.redeploy(t, output.ModeJSON, []string{"y"})
		if got.err != nil {
			t.Fatalf("%v\n%s", got.err, got.stderr)
		}
		if res := printedAs[redeployResult](t, got.stdout); !slices.Equal(res.Public.LeftOut, []string{"shop/api"}) || !slices.Equal(res.Public.Applications, []string{"shop/web"}) {
			t.Errorf("the result: %s", got.stdout)
		}
		if !strings.Contains(got.stderr, "Left out: shop/api") {
			t.Errorf("before the question:\n%s", got.stderr)
		}
		r.runsAnew(t, "web")
	})
	t.Run("one comes from another repository", func(t *testing.T) {
		t.Parallel()
		r := publicInstance(t, both...)
		var d map[string]any
		if err := json.Unmarshal(r.s.Stored("apps/v1", "Deployment", "shop", "api"), &d); err != nil {
			t.Fatal(err)
		}
		d["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)["labels"].(map[string]any)[routes.OriginLabel] = strings.Repeat("7", len(shopOrigin(t)))
		r.s.Put(d)
		got := r.redeploy(t, output.ModeHuman, []string{"y"})
		if got.err != nil || !strings.Contains(got.stderr, "shop/api comes from another repository") || !strings.Contains(got.stdout, "left out:  shop/api") {
			t.Fatalf("%v\n%s%s", got.err, got.stderr, got.stdout)
		}
		if r.replaced(t, "shop", "api") != "" {
			t.Error("it was started anew")
		}
	})
	t.Run("one does not start", func(t *testing.T) {
		t.Parallel()
		r := publicInstance(t, both...)
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if q.Path == "/apis/apps/v1/namespaces/shop/deployments/api" && isWrite(q) {
				return failedAt(http.StatusForbidden)
			}
			return 0, nil, false
		}
		got := r.redeploy(t, output.ModeJSON, []string{"y"})
		if got.err == nil || !strings.Contains(got.err.Error(), "shop/api") {
			t.Fatalf("%v", got.err)
		}
		if res := printedAs[redeployResult](t, got.stdout); res.Public.Status != publicUnfinished || !slices.Equal(res.Public.Applications, []string{"shop/web"}) {
			t.Errorf("the result: %s", got.stdout)
		}
		r.before = nil
		r.runsAnew(t, "web")
	})
}

// An application with a door and no hostname is somebody's work in progress. It
// is named before the question and not touched.
func TestRedeployNamesADoorWithoutAHostname(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"), webAt(t, "api."+pubHost, "api"))
	r.record(t, recordOf(t, webAt(t, pubHost, "web")))
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Address = pubNumber })
	r.partsLook(t)
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	if !strings.Contains(got.stderr, "shop/api has the app's door, and no hostname leads to it") {
		t.Errorf("before the question:\n%s", got.stderr)
	}
	if r.replaced(t, "shop", "api") != "" {
		t.Error("shop/api was started anew")
	}
}

// The plan names every write that the command makes, and its digest is good for
// what it says and nothing else.
func TestRedeployPlanNamesThePublicWrites(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"), webAt(t, "api."+pubHost, "api"))
	planned := func(t *testing.T) (printedPlan, map[string]bool) {
		t.Helper()
		got := r.redeploy(t, output.ModeJSON, nil, "--plan")
		if got.err != nil {
			t.Fatalf("%v\n%s", got.err, got.stderr)
		}
		p := printedAs[printedPlan](t, got.stdout)
		writes := map[string]bool{}
		for _, f := range p.Bound.Facts {
			if f.Type == "write" {
				writes[f.Kind+"/"+f.Name] = true
			}
		}
		return p, writes
	}
	p, writes := planned(t)
	restarts, mints := anewIn(t, r)
	if want := []string{"shop/api", "shop/web", deploy.Renewer, deploy.Entrance}; !slices.Equal(restarts, want) {
		t.Errorf("what the plan says restarts: %v, want %v", restarts, want)
	}
	if want := []string{plan.MintEgressCredential, plan.MintLeaseKeys}; !slices.Equal(mints, want) {
		t.Errorf("what the plan says is made new: %v, want %v", mints, want)
	}
	for _, q := range r.s.Requests()[r.mark:] {
		if q.As == "writer" || isWrite(q) {
			t.Errorf("a plan asked %s %s as %q", q.Method, q.Path, q.As)
		}
	}
	if again, _ := planned(t); again.Digest != p.Digest {
		t.Error("two plans of the same instance differ")
	}
	got := r.redeploy(t, output.ModeHuman, nil, "--confirm", p.Digest)
	if got.err != nil {
		t.Fatalf("%v\n%s", got.err, got.stderr)
	}
	r.runsAnew(t, "web", "api")
	for _, q := range r.s.Requests()[r.mark:] {
		if !isWrite(q) || strings.HasSuffix(q.Path, "/namespaces/farcast-system") || q.Method == http.MethodPost {
			continue
		}
		var o struct {
			Kind     string
			Metadata struct{ Name string }
		}
		if err := yaml.Unmarshal(q.Body, &o); err != nil {
			t.Fatal(err)
		}
		if _, named := writes[o.Kind+"/"+o.Metadata.Name]; !named {
			t.Errorf("the plan does not name the write of %s %s", o.Kind, o.Metadata.Name)
		}
		writes[o.Kind+"/"+o.Metadata.Name] = false
	}
	for what, left := range writes {
		if left && !strings.HasPrefix(what, "Namespace/") {
			t.Errorf("the plan names %s, and it was not written", what)
		}
	}

	// The same digest does not do it again, nor after somebody closed a hostname.
	mark := len(r.publicWrites())
	if got := r.redeploy(t, output.ModeHuman, nil, "--confirm", p.Digest); got.err == nil || kindOf(got.err) != kindPlanChanged {
		t.Errorf("the used digest: %v", got.err)
	}
	next, _ := planned(t)
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Routes = d.Routes[:1] })
	if got := r.redeploy(t, output.ModeHuman, nil, "--confirm", next.Digest); got.err == nil || kindOf(got.err) != kindPlanChanged {
		t.Errorf("after a change: %v", got.err)
	}
	if len(r.publicWrites()) != mark {
		t.Error("something was written")
	}
}

// Somebody changes the public side while the question stands there. Nothing is
// written, also not of the tunnel.
func TestRedeployChangedWhileItAsked(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, r *redeployRig){
		"another hostname": func(t *testing.T, r *redeployRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Budget.MonthlyUSDCents = 2100 })
		},
		"the last one closed": func(t *testing.T, r *redeployRig) {
			r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Revision++; d.Routes = nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			done := false
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if q.As == "writer" && !done {
					done = true
					change(t, r)
				}
				return 0, nil, false
			}
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if !done || got.err == nil || kindOf(got.err) != kindPlanChanged || len(r.written()) > 0 {
				t.Errorf("%v, written: %v", got.err, r.written())
			}
		})
	}
}

// Nobody can read the public side after the yes. That is no changed plan, and the
// error says what refused it.
func TestRedeployCannotReadItOnceMore(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.As == "writer" && q.Path == recordPath {
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || kindOf(got.err) != kindForbidden || len(r.written()) > 0 || !strings.Contains(got.err.Error(), "nothing was written") || !strings.Contains(got.err.Error(), "403") {
		t.Errorf("%v (%s), written: %v", got.err, kindOf(got.err), r.written())
	}
}

// The images were pushed, and the command was stopped before anything ran with
// them. The next plan says what runs, not what lies in the registry.
func TestRedeployAfterAStoppedRunNamesWhatRuns(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.atWrite(1, func(kubetest.Request) (int, []byte, bool) { return failedAt(http.StatusForbidden) })
	if got := r.redeploy(t, output.ModeHuman, []string{"y"}); got.err == nil || len(r.kept(t).SystemImages) < 5 {
		t.Fatalf("%v, noted: %v", got.err, r.kept(t).SystemImages)
	}
	r.before = nil
	r.partsLook(t)
	st, err := r.writer(t).DeploymentState(t.Context(), routes.Namespace, deploy.Entrance)
	if err != nil {
		t.Fatal(err)
	}
	runs := st.Images[deploy.EntranceContainer]
	got := r.redeploy(t, output.ModeHuman, nil, "--plan")
	if got.err != nil || !strings.Contains(got.stdout, "today: "+runs+" (this machine's record does not say where it came from)") {
		t.Errorf("%v\n%s", got.err, got.stdout)
	}
	if strings.Contains(got.stdout, "today: "+carriedIn("concourse-entrance")) {
		t.Errorf("the plan says that the new image runs today:\n%s", got.stdout)
	}
}

// Somebody may have taken the entrance over, and this command replaced it. So the
// result names what comes next, and not this command again.
func TestRedeployOfAnEntranceThatSentTooMuch(t *testing.T) {
	t.Parallel()
	for name, scaled := range map[string]bool{"before it is taken down": false, "after": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			r.state, r.reason = "closed", kernel.StopReasonPublicMeter
			if scaled {
				r.scaledToZero(t, routes.Namespace, deploy.Entrance)
			}
			r.partsLook(t)
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if want := reopeningAfter(writeName, kernel.StopReasonPublicMeter, false); got.err != nil || !strings.Contains(got.stdout, want+"\n") {
				t.Fatalf("%v\n%s", got.err, got.stdout)
			}
			if strings.Contains(got.stdout, "farcast redeploy") {
				t.Errorf("it sends to itself:\n%s", got.stdout)
			}
		})
	}
}

// TechnoCore stops an application, or the entrance, after the plan was read. Each
// stays stopped.
func TestRedeployBesideAStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, ns, app string
		says          string
	}{
		{"an application", "shop", "web", "    visitors:  can come in\n"},
		{"the entrance, and nobody says why", routes.Namespace, deploy.Entrance, "    visitors:  cannot come in: it has no copy. 'farcast publish budget atlas <USD a month>' starts it\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t, webAt(t, pubHost, "web"))
			r.atWrite(2, func(kubetest.Request) (int, []byte, bool) {
				r.scaledToZero(t, c.ns, c.app)
				return 0, nil, false
			})
			got := r.redeploy(t, output.ModeHuman, []string{"y"})
			if got.err != nil || !strings.Contains(got.stdout, c.says) {
				t.Fatalf("%v\n%s", got.err, got.stdout)
			}
			if st, err := r.writer(t).DeploymentState(t.Context(), c.ns, c.app); err != nil || wantsCopy(st) {
				t.Errorf("it has a copy again (%v)", err)
			}
			r.runsAnew(t, "web")
		})
	}
}

// TechnoCore stopped looking while the tunnel's part ran. Nothing public is
// written, because the new keys would close the site.
func TestRedeployWhenTechnoCoreStopsDuringTheTunnel(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && strings.HasSuffix(q.Path, "/deployments/fatline") {
			r.now, r.blind = r.now.Add(16*time.Minute), true
		}
		return 0, nil, false
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || kindOf(got.err) != kindNotCheckpointed || !strings.Contains(got.err.Error(), "TechnoCore has not looked at the instance for more than 15 minutes") {
		t.Fatalf("%v (%s)", got.err, kindOf(got.err))
	}
	if w := r.publicWrites(); w != nil {
		t.Errorf("written: %v", w)
	}
	if !strings.Contains(got.stdout, "public side: stays as it was") {
		t.Errorf("the result:\n%s", got.stdout)
	}
}

// Without the registry there are no images for the public side. The tunnel's
// repair goes on with --fatline-image alone.
func TestRedeployFatlineImageWithoutTheRegistry(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	c := r.redeployer(t, "--fatline-image", testNamedImage)
	c.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		return nil, errors.New("no provider")
	}
	got := r.run(t, output.ModeHuman, c, []string{writeName}, []string{"y"})
	if got.err == nil || !strings.Contains(got.err.Error(), msgPublicNoFatline) || kindOf(got.err) != kindCredentialMissing {
		t.Errorf("%v (%s)\n%s", got.err, kindOf(got.err), got.stderr)
	}
	if !strings.Contains(got.stdout, "rollout:     complete") || r.publicWrites() != nil {
		t.Errorf("the result:\n%s", got.stdout)
	}
}

// Images that --embedded put there are this machine's own afterwards, so the next
// redeploy is not refused because of them. On another machine the plan says what
// runs and what takes its place.
func TestRedeployKnowsItsOwnImages(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	for _, name := range []string{"concourse-door", "concourse-entrance", "concourse-renewer"} {
		r.keep(t, func(m *config.InstanceMetadata) {
			if m.SystemImages == nil {
				m.SystemImages = map[string]config.SystemImage{}
			}
			m.SystemImages[name] = config.SystemImage{Image: registryPrefix(m) + "/system/" + name + "@" + sha("b"), Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: "v9.9.9"}
		})
	}
	got := r.redeploy(t, output.ModeHuman, []string{"y"})
	if got.err == nil || kindOf(got.err) != kindVersionSkew || len(r.written()) > 0 {
		t.Fatalf("images of another version: %v (%s), written %v", got.err, kindOf(got.err), r.written())
	}
	if got = r.redeploy(t, output.ModeHuman, []string{"y"}, "--embedded"); got.err != nil {
		t.Fatalf("--embedded: %v\n%s", got.err, got.stderr)
	}
	if got = r.redeploy(t, output.ModeHuman, []string{"y"}); got.err != nil || strings.Contains(got.stderr, "Nothing here says which of the two is newer") {
		t.Fatalf("after --embedded: %v\n%s", got.err, got.stderr)
	}
	if got = r.redeploy(t, output.ModeHuman, nil, "--plan"); got.err != nil || strings.Contains(got.stdout, "(this machine's record does not say where it came from)") {
		t.Fatalf("the plan does not know its own images: %v\n%s", got.err, got.stdout)
	}
	r.keep(t, func(m *config.InstanceMetadata) { delete(m.SystemImages, "concourse-entrance") })
	r.entrance(1)
	if got = r.redeploy(t, output.ModeHuman, nil, "--plan"); got.err != nil || !strings.Contains(got.stdout, "The visitors' entrance has the image ") || strings.Contains(got.stdout, "The app's door has the image ") {
		t.Fatalf("another machine: %v\n%s", got.err, got.stdout)
	}
	// What a build makes is not known before.
	c := r.redeployer(t, "--plan", "--source", "/checkouts/farcast")
	c.findSource = func(string) (string, error) { return "/checkouts/farcast", nil }
	c.findToolchain = fakeToolchain
	if got = r.run(t, output.ModeHuman, c, []string{writeName}, nil); got.err != nil || !strings.Contains(got.stdout, " now, and gets a source build of /checkouts/farcast. ") {
		t.Fatalf("a source build: %v\n%s", got.err, got.stdout)
	}
}

// A cluster that does not answer the reader does not keep the tunnel from its new
// certificates.
func TestRedeployDoesNotWaitForASilentCluster(t *testing.T) {
	t.Parallel()
	r := publicInstance(t, webAt(t, pubHost, "web"))
	release := make(chan struct{})
	var asked atomic.Bool
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.As == "reader" && q.Path == recordPath {
			asked.Store(true)
			<-release // no answer as long as the command runs
		}
		return 0, nil, false
	}
	c := r.redeployer(t)
	c.readWait = 2 * time.Second
	got := r.run(t, output.ModeHuman, c, []string{writeName}, []string{"y"})
	close(release)
	if !asked.Load() {
		t.Error("the record was not asked for, so nothing was silent")
	}
	if got.err == nil || !strings.Contains(got.stdout, "rollout:     complete") || r.publicWrites() != nil {
		t.Errorf("%v\n%s", got.err, got.stdout)
	}
}

// On an instance on which nothing was ever public the command says and prints
// what it did before there was a public side, to the letter.
func TestRedeployOfAnInstanceThatNeverPublished(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		lines []string
		flags []string
	}{{"asked", []string{"y"}, nil}, {"--yes", nil, []string{"--yes"}}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := publicInstance(t)
			r.waited = nil
			r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.CertificatesConfigMap)
			r.forgotten(t)
			r.record(t, func() string {
				raw, err := routes.EmptyConfigMap()
				if err != nil {
					t.Fatal(err)
				}
				var o struct{ Data map[string]string }
				if err := yaml.Unmarshal(raw, &o); err != nil {
					t.Fatal(err)
				}
				return o.Data[routes.Key]
			}())
			got := r.redeploy(t, output.ModeHuman, slices.Clone(c.lines), c.flags...)
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			fatline, shrike := carriedIn("fatline"), carriedIn("shrike")
			if want := "✓ redeployed FatLine to \"atlas\"\n" +
				"  carrier:     public mTLS NLB  192.0.2.10:8443 (unchanged)\n" +
				"  registry:    us-central1-docker.pkg.dev/proj-test1/farcast-atlas\n" +
				"  image:       " + fatline + "\n" +
				"  tunnel:      both certificates are new, until " + r.tunnelUntil(t) + "\n" +
				"  rollout:     complete\n"; got.stdout != want {
				t.Errorf("it prints\n%s\nand not\n%s", got.stdout, want)
			}
			want := ""
			if c.lines != nil { // with no terminal it tells nothing on the way
				_, digest, _ := strings.Cut(shrike, "@")
				pushing := ": pushing the image this farcast carries (go1.27.4, " + digest + ")\n"
				want = "this redeploys \"atlas\" with " + fatline + "; local state does not record what it runs today.\n" + msgRenewal +
					"\nRe-apply FatLine's workload now? [y/N]:   fatline" + pushing + "  shrike" + pushing + "Re-applying FatLine's workload to \"atlas\"…\n"
			}
			if got.stderr != want {
				t.Errorf("it says\n%s\nand not\n%s", got.stderr, want)
			}
		})
	}
}

// tunnelUntil is the day on which the tunnel's certificates on this machine end.
func (r *redeployRig) tunnelUntil(t *testing.T) string {
	t.Helper()
	client, _, err := r.dir.TunnelLeaves(writeName)
	if err != nil {
		t.Fatal(err)
	}
	until, err := identity.EndOf(client)
	if err != nil {
		t.Fatal(err)
	}
	return until.UTC().Format(time.DateOnly)
}

// carriedIn is the image that the test's farcast carries, in the rig's registry.
func carriedIn(component string) string {
	return "us-central1-docker.pkg.dev/proj-test1/farcast-" + writeName + "/system/" + component + "@" + sha("e")
}
