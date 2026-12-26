//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/tunnel"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// The run of the whole FarCast (installwholerun.go), on the rig that begins
// with nothing but a verified setup (wholerig_test.go): 'install --plan' and
// '--confirm' make it whole, or make the rest of it whole; a stop says where
// it stopped and what is up, and the next plan goes on from there.

// answers puts replicas of the keyholder behind the rig's tunnel, which
// start in phase once the cluster has them, with the pin it has then. A wait
// for them never sleeps.
func (r *wholeRig) answers(t *testing.T, phase string) *fakeWaitedReplicas {
	t.Helper()
	v := &vaultReplicas{name: "atlas", pin: func() string {
		cm, err := r.peek.GetConfigMap(t.Context(), tcdeploy.DefaultNamespace, dsdeploy.PinConfigMapName(""))
		if err != nil {
			t.Errorf("a replica started before its pin was written: %v", err)
		}
		return cm.Data[dsdeploy.PinKey]
	}, starts: func(_ int, vault *dskeyholder.Vault) {
		switch phase {
		case string(dskeyholder.PhaseUnsealed):
			openVault(t, vault, "atlas", liveKeyring(t, r.dir, "atlas"))
		case string(dskeyholder.PhaseOperatorHold):
			vault.Seal(true, "the machines move")
		}
	}}
	f := &fakeWaitedReplicas{vaults: v, unseal: v.unseal, state: func(ctx context.Context, n, i int) (keyholder.State, error) {
		if !r.holds(objectPath("StatefulSet", tcdeploy.DefaultNamespace, "datasphered")) {
			return keyholder.State{}, errNoReplica
		}
		return v.state(ctx, n, i)
	}}
	setFor(t, &openKeyholderDefault, f.opener)
	setFor(t, &storageWaitClock, (&fakeSettleClock{t: r.now()}).clock)
	return f
}

// newRunRig is a wholeRig whose keyholder answers, sealed.
func newRunRig(t *testing.T) *wholeRig {
	t.Helper()
	r := newWholeRig(t)
	r.answers(t, "restart-sealed")
	return r
}

// clusterAlone makes the cluster and nothing after it, as --yes does.
func (r *wholeRig) clusterAlone(t *testing.T) (stdout, stderr string) {
	t.Helper()
	stdout, stderr, code := r.farcast(t, "install", "--name", "atlas", "--coordinates", m3b14cLine(t, r.e.p, testProjectNumber), "--yes")
	if code != 0 {
		t.Fatalf("install --yes exited %d:\n%s", code, printable(stdout+stderr))
	}
	return stdout, stderr
}

// impatient has install wait for a tunnel no longer than a moment.
func (r *wholeRig) impatient(t *testing.T) {
	t.Helper()
	setFor(t, &routerRegistry, func() *Registry {
		reg := r.commands()
		connect := reg.byName["install"].(*installCommand).wholeCommands().connect
		connect.warmupRetry, connect.warmupWindow = time.Millisecond, 5*time.Millisecond
		return reg
	})
}

// theRest is the command line whose plan is of what the instance lacks.
var theRest = []string{"install", "--name", "atlas"}

// confirm is theRest's plan, and it confirmed. broken, when set, happens
// between the two.
func (r *wholeRig) confirm(t *testing.T, broken func(), args ...string) (stdout, stderr string, code int) {
	t.Helper()
	_, digest := r.plan(t, theRest...)
	if broken != nil {
		broken()
	}
	return r.farcast(t, append(append(slices.Clone(theRest), "--confirm", digest), args...)...)
}

// wholeResult is a run's result, which it must end with.
func wholeResult(t *testing.T, stdout, stderr string, code int) installResult {
	t.Helper()
	var got installResult
	if code != 0 {
		t.Fatalf("exited %d:\n%s", code, printable(stdout+stderr))
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Kind != installResultKind {
		t.Fatalf("no result:\n%s", printable(stdout))
	}
	return got
}

// states is each of r's parts with its state.
func states(r installResult) []string {
	var out []string
	for _, p := range r.Parts {
		out = append(out, p.Name+" "+p.State)
	}
	return out
}

// partsMissingNow is what 'farcast instances' says atlas lacks.
func (r *wholeRig) partsMissingNow(t *testing.T) []string {
	t.Helper()
	stdout, stderr, code := r.farcast(t, "instances")
	var doc struct {
		Instances []struct {
			Name    string
			Missing []string
		}
	}
	if err := json.Unmarshal([]byte(stdout), &doc); code != 0 || err != nil || len(doc.Instances) != 1 || doc.Instances[0].Missing == nil {
		t.Fatalf("instances exited %d:\n%s", code, printable(stdout+stderr))
	}
	return doc.Instances[0].Missing
}

// taken fails t unless a plan of the rest is refused, as of an instance with
// nothing missing.
func (r *wholeRig) taken(t *testing.T) {
	t.Helper()
	stdout, _, code := r.farcast(t, append(slices.Clone(theRest), "--plan")...)
	if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindNameTaken || message != fmt.Sprintf(msgInstallWhole, "atlas", "atlas", "atlas") {
		t.Errorf("a plan of a whole FarCast exited %d, %s: %s", code, kind, message)
	}
}

// One plan and one confirm of a verified setup make a whole FarCast, whose
// result says of each part that it is up, the storage open among them;
// nothing is left to plan.
func TestInstallMakesTheWhole(t *testing.T) {
	r := newRunRig(t)
	stdout, stderr, code := r.confirm(t, nil)
	got := wholeResult(t, stdout, stderr, code)
	wholeFarCast(t, r)
	want := []string{"cluster up", "carrier up", "fatline up", "reader up", "technocore up", "keyholder up"}
	if !slices.Equal(states(got), want) || got.Missing == nil || len(got.Missing) != 0 || !strings.HasPrefix(got.Address, "203.0.113.10:") {
		t.Errorf("the result says %q, missing %q, at %q", states(got), got.Missing, got.Address)
	}
	if missing := r.partsMissingNow(t); len(missing) != 0 {
		t.Errorf("instances says that %q are missing", missing)
	}
	r.taken(t)
	wholeFarCast(t, r)
}

// An instance that lacks one part is finished by a plan of that part alone.
func TestInstallMakesTheRest(t *testing.T) {
	for _, row := range []struct {
		name    string
		steps   []int // of wholeSteps
		missing []string
		lacks   []string
	}{
		{"all but the cluster", []int{0}, []string{floorCarrier, floorFatLine, partReader, floorTechnoCore, floorKeyholder}, wholeSteps[0].wants},
		{"TechnoCore", []int{0, 1, 2, 4, 5}, []string{floorTechnoCore}, []string{"technocore"}},
		{"the keyholder", []int{0, 1, 2, 3}, []string{floorKeyholder}, []string{"bucket read", "datasphered", "storage"}},
		{"the reader's read of the bucket", []int{0, 1, 2, 3, 4}, []string{partReader}, []string{"bucket read"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRunRig(t)
			for _, i := range row.steps {
				r.planAndConfirm(t, wholeSteps[i].line...)
			}
			if missing, lacks := r.partsMissingNow(t), parts(r.lacks(t)); !slices.Equal(missing, row.missing) || !slices.Equal(lacks, row.lacks) {
				t.Fatalf("before the run %q are missing, and the rig lacks %q", missing, lacks)
			}
			pushed := len(r.holdings().images)
			stdout, stderr, code := r.confirm(t, nil)
			got := wholeResult(t, stdout, stderr, code)
			wholeFarCast(t, r)
			keyholder := "keyholder up"
			if !slices.Contains(row.missing, floorKeyholder) {
				keyholder = "keyholder sealed" // which another run left so, and only 'storage unseal' opens
			}
			if len(got.Missing) != 0 || states(got)[5] != keyholder {
				t.Errorf("the result says %q, missing %q", states(got), got.Missing)
			}
			if after := len(r.holdings().images); row.name == "the reader's read of the bucket" && after != pushed {
				t.Errorf("the registry held %d images and holds %d", pushed, after)
			}
			r.taken(t)
		})
	}
}

// A run that a part ends says on stdout only the envelope, with the cause's
// kind, where it stopped, what is up and bills, and the way on; and the same
// command, planned and confirmed again, makes the FarCast whole with one of
// everything.
func TestInstallGoesOnAfterAStop(t *testing.T) {
	path := func(kind, name string) string { return objectPath(kind, tcdeploy.DefaultNamespace, name) }
	refuse := func(call string, err error) func(*wholeRig) {
		return func(r *wholeRig) { r.refuse[call] = err }
	}
	for _, row := range []struct {
		name  string
		stop  func(*wholeRig)
		at    string
		kind  string
		up    string
		says  []string // the cause's own words
		never []string // what the message must not hold
	}{
		{"FatLine's apply", func(r *wholeRig) { r.server.Fail("PATCH", path("Deployment", "fatline"), 403, kube.Status{}) },
			atFatLine, kindForbidden, "The cluster is up and bills", []string{"writer service account"}, nil},
		{"the reader's verification", func(r *wholeRig) {
			r.server.Fail("POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", 500, kube.Status{})
		},
			atReader, "", "The cluster, the load balancer and FatLine are up and bill", nil, []string{"writer service account", "'farcast reader grant"}},
		{"the bucket's create", refuse("EnsureBucket", errEventCause),
			atDataSphere, "", "The cluster, the load balancer, FatLine and TechnoCore are up and bill", []string{errEventCause.Error()}, []string{"farcast storage deploy"}},
		{"the bucket's policy", refuse("EnsureGrant", fmt.Errorf("test: %w", datasphere.ErrPolicyRejected)),
			atDataSphere, "", "The cluster, the load balancer, FatLine and TechnoCore are up and bill",
			[]string{"A project Owner can make the keyholder's grant on the bucket: 'farcast storage deploy atlas --plan' prints the commands. After it, "}, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRunRig(t)
			stdout, _, code := r.confirm(t, func() { row.stop(r) })
			clear(r.refuse)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || row.kind != "" && kind != row.kind {
				t.Errorf("exited %d with %s; want 1 with %s", code, kind, row.kind)
			}
			if !strings.HasPrefix(message, `instance "atlas"'s install stopped at `+row.at+": ") {
				t.Errorf("the stop does not say where: %s", message)
			}
			for _, want := range append([]string{row.up + ". ", "'farcast install --name atlas'", "'farcast release atlas'"}, row.says...) {
				if strings.Count(message, want) != 1 {
					t.Errorf("the stop says %d times %q:\n%s", strings.Count(message, want), want, message)
				}
			}
			for _, not := range append(row.never, "farcast connect", msgPlanAgain) {
				if strings.Contains(message, not) {
					t.Errorf("the stop says %q:\n%s", not, message)
				}
			}
			quotesNoneOf(t, "the stop", message, m3b14cValues(r.e))

			stdout, stderr, code := r.confirm(t, nil)
			wholeResult(t, stdout, stderr, code)
			wholeFarCast(t, r)
			r.taken(t)
		})
	}
}

// Under --yes, in a script and at a terminal, install asks nothing and makes
// the cluster and its registry and nothing else: no request reaches the
// cluster's API, nobody is granted anything, no bucket is made and no replica
// is given a key. The result names the parts that are missing, and the way to
// them.
func TestInstallYesMakesTheClusterAlone(t *testing.T) {
	for _, way := range []string{"in a script", "at a terminal"} {
		t.Run(way, func(t *testing.T) {
			r := newRunRig(t)
			line := m3b14cLine(t, r.e.p, testProjectNumber)
			var got installResult
			if way == "in a script" {
				stdout, stderr := r.clusterAlone(t)
				got = wholeResult(t, stdout, stderr, 0)
			} else {
				setInteractive(t, true)
				stdout, stderr, code := routerInstall(t, r.dir, strings.NewReader(""), "install", "--name", "atlas", "--coordinates", line, "--yes")
				if code != 0 || strings.Contains(stderr, "[y/N") || !strings.Contains(stdout, fmt.Sprintf(msgResultRest+"\n", "atlas")) || !strings.Contains(stdout, "the reader: missing") {
					t.Fatalf("exited %d:\n%s", code, printable(stdout+stderr))
				}
				meta, err := r.dir.LoadInstanceMetadata("atlas")
				if err != nil {
					t.Fatal("the record could not be loaded")
				}
				got = installResultOf(r.dir, meta, nil)
			}
			if want := []string{"cluster up", "carrier missing", "fatline missing", "reader missing", "technocore missing", "keyholder missing"}; !slices.Equal(states(got), want) ||
				!slices.Equal(got.Missing, wholeParts[1:]) || got.Address != "" {
				t.Errorf("the result says %q, missing %q, at %q", states(got), got.Missing, got.Address)
			}
			if n := len(r.server.Requests()); n != 0 {
				t.Errorf("the cluster's API was sent %d requests", n)
			}
			h := r.holdings()
			if len(h.clusters) != 1 || len(h.registries) != 1 || h.readable(r.readerIs())+len(h.images)+len(h.buckets)+len(h.written) != 0 {
				t.Errorf("it left more than a cluster and its registry:\n%s", r.made())
			}
		})
	}
}

// A run that nobody agreed to after its plan was shown stops at its first
// part, whoever calls it, and so does the reader's grant.
func TestTheWholeIsNeverMadeUnderYes(t *testing.T) {
	for _, m := range []consentMode{consentYes, consentAsk, consentPlan} {
		run := &wholeRun{mode: m, consent: writerConsent(m, m == consentYes), p: preparedWhole{work: &installWork{name: "atlas", meta: &config.InstanceMetadata{Name: "atlas"}}, connect: &preparedConnect{}}}
		for name, begin := range map[string]func(context.Context) error{"the rest": run.rest, "an instance that is up": run.goOn} {
			if err := begin(t.Context()); err == nil || kindOf(classified(err)) != kindInternal || err.Error() != msgWholeNoPlan {
				t.Errorf("mode %v, %s: %v", m, name, err)
			}
		}
	}
	for _, consent := range []roleConsent{{}, writerConsent(consentYes, true)} {
		if _, err := (&readerGrantCommand{}).grant(t.Context(), nil, "atlas", nil, preparedReaderGrant{}, nil, nil, consent); !errors.Is(err, errReaderGrantUnseen) {
			t.Errorf("the reader's grant under consent %v: %v", consent.Kind(), err)
		}
	}
}

// The one yes opens the storage too: the plan names the applications whose
// keys this machine's keyring holds, and the run gives each replica those keys
// as the keys of a storage that never was open.
func TestInstallOpensTheStorage(t *testing.T) {
	r := newWholeRig(t)
	f := r.answers(t, "restart-sealed")
	for _, step := range wholeSteps[:4] {
		r.planAndConfirm(t, step.line...)
	}
	keys := scopedKeyring(t, r.dir, "atlas", "shop", "web", "board")
	b, digest := r.plan(t, theRest...)
	want := plan.UnsealFact{Type: plan.TypeUnseal, Component: partDatasphered, Replicas: 2, Applications: []string{"shop/board", "shop/web"}}
	if got := factsOf[plan.UnsealFact](b); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("the plan's opening is %+v; want %+v", got, want)
	}
	if f.unsealed != 0 {
		t.Fatal("the storage was opened before the yes")
	}
	stdout, stderr, code := r.farcast(t, append(slices.Clone(theRest), "--confirm", digest)...)
	if got := wholeResult(t, stdout, stderr, code); states(got)[5] != "keyholder up" {
		t.Errorf("the result says %q", states(got))
	}
	if want := []string{"0 restart-reseed", "1 restart-reseed"}; !slices.Equal(f.vaults.pushes, want) {
		t.Errorf("pushed %q; want %q", f.vaults.pushes, want)
	}
	for i := range 2 {
		if st := f.vaults.says(i); st.Sealed() || !sameKeys(st.Keys, heldKeys(keys)) {
			t.Errorf("replica %d is %s with the keys of %d applications", i, st.Phase, len(st.Keys))
		}
	}
	quotesNoneOf(t, "the run", stdout+stderr, []string{"shop", "board"})
}

// What is made and does not answer yet is no failure: the run ends well, says
// once that the replicas are late, and its result has the part's state.
func TestInstallSaysWhatIsNotReadyYet(t *testing.T) {
	kernel := objectPath("Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName)
	for _, row := range []struct {
		name  string
		phase string // the replicas' answer, "" for none
		late  bool   // TechnoCore's Pod is not up at the last look
		want  []string
		next  string // the one next step a person is given
	}{
		{"the replicas are late", "", false, []string{"technocore up", "keyholder starting"},
			"  next:        'farcast storage unseal atlas' opens what is still locked, once DataSphere answers; 'farcast storage state atlas' says whether it does"},
		{"somebody unsealed them", "unsealed", false, []string{"technocore up", "keyholder up"}, fmt.Sprintf(msgResultRun, "atlas")},
		{"TechnoCore is late", "restart-sealed", true, []string{"technocore starting", "keyholder up"}, fmt.Sprintf(msgResultRun, "atlas")},
	} {
		t.Run(row.name, func(t *testing.T) {
			late := row.phase == ""
			rig := func() *wholeRig {
				r := newWholeRig(t)
				f := r.answers(t, row.phase)
				answer := f.state
				f.state = func(ctx context.Context, n, i int) (keyholder.State, error) {
					if row.late && n == 1 && i == 0 {
						r.server.Fail("GET", kernel, 500, kube.Status{})
					}
					if late {
						return keyholder.State{}, errNoReplica
					}
					return answer(ctx, n, i)
				}
				return r
			}

			// For the app: the states, and the one warning by its code.
			r := rig()
			stdout, stderr, code := r.confirm(t, nil, "--events")
			got := wholeResult(t, stdout, stderr, code)
			wholeFarCast(t, r)
			if !slices.Equal(states(got)[4:], row.want) || len(got.Missing) != 0 {
				t.Errorf("the result says %q, missing %q", states(got), got.Missing)
			}
			var warned []eventLine
			for _, l := range eventLines(t, stderr) {
				if l.Kind == "warning" && l.Code != warnBelowFloor {
					warned = append(warned, l)
				}
			}
			if len(warned) != btoi(late) || late && (warned[0].Code != warnRolloutUnfinished || warned[0].Part != partDatasphered) {
				t.Errorf("the run warns of %+v", warned)
			}

			// For a person: the same, and one next step.
			r = rig()
			_, digest := r.plan(t, theRest...)
			stdout, stderr, code = routerInstall(t, r.dir, nil, append(slices.Clone(theRest), "--confirm", digest)...)
			if code != 0 || !strings.Contains(stdout, row.next+"\n") || strings.Count(stdout, "  next: ") != 1 {
				t.Errorf("exited %d and does not end with %q:\n%s", code, row.next, printable(stdout))
			}
			if n := strings.Count(stderr, "did not all answer within "+waitWords(storageWaitBound)); n != btoi(late) {
				t.Errorf("stderr says %d times that the replicas are late", n)
			}
		})
	}
}

// anotherNamespace is farcast-system, made again: with another uid.
var anotherNamespace = json.RawMessage(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"` + tcdeploy.DefaultNamespace + `"}}`)

// Before each part the record is read again, and must be the run's own: one
// that was released, removed or edited meanwhile stops the run, and nothing
// is written after it. So do a CA that is not FatLine's, and a namespace that
// was made again. Each happens as FatLine's tunnel is dialed, the last thing
// its part does.
func TestInstallStopsWhereTheInstanceChanged(t *testing.T) {
	edit := func(change func(m *config.InstanceMetadata)) func(*testing.T, *wholeRig) {
		return func(t *testing.T, r *wholeRig) { r.saveRecord(t, change) }
	}
	for _, row := range []struct {
		name   string
		change func(*testing.T, *wholeRig)
		kind   string
		at     string // the part that stops, "" where the instance is gone
		says   string
	}{
		{"released", edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting }), "", "", "was released while this run was making its parts"},
		{"removed", func(t *testing.T, r *wholeRig) { m3b14fix2Gone(t, r.dir) }, "", "", "was released while this run was making its parts"},
		{"another project's number", edit(func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = "111111111111" }), kindPlanChanged, atReader, "no longer names"},
		{"another cluster", edit(func(m *config.InstanceMetadata) { m.Cluster = "farcast-other" }), kindPlanChanged, atReader, "no longer names"},
		{"another endpoint", edit(func(m *config.InstanceMetadata) { m.Endpoint = "gke-x.example" }), kindPlanChanged, atReader, "no longer names"},
		{"another region", edit(func(m *config.InstanceMetadata) { m.Region = "europe-west4" }), kindPlanChanged, atReader, "no longer names"},
		{"the namespace, made again", func(_ *testing.T, r *wholeRig) {
			r.server.Put(anotherNamespace)
		}, kindPlanChanged, atReader, "is not the one this run began in"},
		{"another CA on this machine", func(t *testing.T, r *wholeRig) {
			mtls, err := r.dir.LoadInstanceMTLS("atlas")
			if err != nil {
				t.Fatal(err)
			}
			mtls.CACertPEM = []byte(vectorCACert)
			if err := r.dir.SaveInstanceMTLS("atlas", mtls); err != nil {
				t.Fatal(err)
			}
		}, kindPlanChanged, atDataSphere, "is not the one its FatLine was deployed with"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRunRig(t)
			dial, sent := r.dial, -1
			r.dial = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
				conn, err := dial(ctx, endpoint, id)
				if sent < 0 {
					row.change(t, r)
					sent = len(r.holdings().written)
				}
				return conn, err
			}
			stdout, _, code := r.confirm(t, nil)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || row.kind != "" && kind != row.kind || !strings.Contains(message, row.says) || row.at != "" && !strings.Contains(message, " stopped at "+row.at+": ") {
				t.Errorf("exited %d, %s: %s", code, kind, message)
			}
			if now := len(r.holdings().written); row.at != atDataSphere && now != sent {
				t.Errorf("%d objects were written after it", now-sent)
			}
			if r.holds(objectPath("StatefulSet", tcdeploy.DefaultNamespace, "datasphered")) {
				t.Error("DataSphere was deployed")
			}
			quotesNoneOf(t, "the stop", message, append(m3b14cValues(r.e), "111111111111", "another"))
		})
	}
}

// A bucket that 'storage cp' made before anything of FarCast was in the
// cluster, or before there was a cluster, is kept and is no reason to ask for
// a reader first: 'reader grant' could make none there, and its plan does not
// know it.
func TestInstallKeepsABucketMadeFirst(t *testing.T) {
	for name, before := range map[string]func(*testing.T, *wholeRig){
		"the cluster alone": func(t *testing.T, r *wholeRig) { r.clusterAlone(t) },
		"a create that failed": func(t *testing.T, r *wholeRig) {
			if _, _, code := r.confirm(t, func() { r.fp.createErr = errEventCause }); code != 1 {
				t.Fatalf("the create did not fail: %d", code)
			}
			r.fp.createErr = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRunRig(t)
			before(t, r)
			file := filepath.Join(t.TempDir(), "a.txt")
			if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
				t.Fatal(err)
			}
			if stdout, stderr, code := r.farcast(t, "storage", "cp", file, "atlas:app/a.txt", "--yes"); code != 0 {
				t.Fatalf("the upload exited %d:\n%s", code, printable(stdout+stderr))
			}
			bucket := loadedRecord(t, r.dir, "atlas").Storage.Bucket
			stdout, stderr, code := r.confirm(t, nil)
			wholeResult(t, stdout, stderr, code)
			wholeFarCast(t, r)
			if now := loadedRecord(t, r.dir, "atlas").Storage.Bucket; bucket == "" || now != bucket {
				t.Error("the bucket that was there is not the one the FarCast has")
			}
		})
	}
}

// On an instance whose cluster is up the run looks before its first part: a
// cluster that does not answer, one whose namespace is not the plan's, and a
// tunnel that is recorded and silent each stop it there, with nothing written.
func TestInstallLooksBeforeItGoesOn(t *testing.T) {
	for _, row := range []struct {
		name   string
		steps  int // of wholeSteps, done before
		change func(*testing.T, *wholeRig)
		kind   string
	}{
		{"the cluster does not answer", 1, func(_ *testing.T, r *wholeRig) { r.fp.statusErr = errEventCause }, kindClusterUnreachable},
		{"the namespace is another", 3, func(_ *testing.T, r *wholeRig) {
			r.server.Put(anotherNamespace)
		}, kindPlanChanged},
		{"the tunnel is silent", 3, func(_ *testing.T, r *wholeRig) {
			r.dial = func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error) { return nil, errEventCause }
		}, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRunRig(t)
			r.impatient(t)
			for _, step := range wholeSteps[:row.steps] {
				r.planAndConfirm(t, step.line...)
			}
			before := r.made()
			// The plan itself would be another after some of these.
			setFor(t, &installAfterCompare, func() { row.change(t, r) })
			stdout, _, code := r.confirm(t, nil)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || row.kind != "" && kind != row.kind || !strings.Contains(message, " stopped at "+atWhatIsThere+": ") {
				t.Errorf("exited %d, %s: %s", code, kind, message)
			}
			if after := r.made(); after != before {
				t.Errorf("the run made something first:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// lockingImages is the rig's registry, which runs then once Shrike's image is
// in it: FatLine's certificates are saved by then, and its record is not.
type lockingImages struct {
	rigImages
	then func()
}

func (b lockingImages) PushEmbedded(ctx context.Context, opts image.EmbeddedOptions, user, pass string) (image.Pushed, error) {
	pushed, err := b.rigImages.PushEmbedded(ctx, opts, user, pass)
	if strings.Contains(opts.Ref, "shrike") {
		b.then()
	}
	return pushed, err
}

// A FatLine that is up and that its record could not be told of ends the run
// there: TechnoCore is never deployed on an instance that says it has none.
// The next run makes the FarCast whole, on the CA the first one made.
func TestInstallStopsWhereItsRecordIsNotWritten(t *testing.T) {
	m3b13bNotRoot(t)
	r := newRunRig(t)
	at := r.dir.InstancePath("atlas")
	locks := func(mode os.FileMode) {
		if err := os.Chmod(at, mode); err != nil {
			t.Error("the instance's directory could not be locked, or opened again")
		}
	}
	setFor(t, &newBuilderDefault, func(func(string)) imageBuilder { return lockingImages{rigImages{rig: r}, func() { locks(0o500) }} })
	stdout, _, code := r.confirm(t, nil)
	locks(0o700)
	kind, message := envelopeOf(t, stdout)
	if code != 1 || kind != kindInternal || !strings.Contains(message, " stopped at "+atFatLine+": record carrier: ") || !strings.Contains(message, "may bill too") {
		t.Errorf("exited %d, %s: %s", code, kind, message)
	}
	if r.holds(objectPath("Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName)) {
		t.Error("TechnoCore was deployed")
	}
	ca, err := r.dir.LoadInstanceCACert("atlas")
	if err != nil {
		t.Fatal(err)
	}
	newBuilderDefault = func(func(string)) imageBuilder { return rigImages{rig: r} }
	stdout, stderr, code := r.confirm(t, nil)
	wholeResult(t, stdout, stderr, code)
	wholeFarCast(t, r)
	if now, err := r.dir.LoadInstanceCACert("atlas"); err != nil || !bytes.Equal(now, ca) {
		t.Error("the second run made another CA")
	}
}
