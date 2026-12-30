package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// redeployRig is an instance with something public that 'farcast redeploy' can
// start anew: everything that 'farcast publish add' leaves behind, a private
// tunnel, and a TechnoCore that knows keys as the real one does.
type redeployRig struct {
	*publishRig

	// TechnoCore remembers every set of keys that it has read, and forgets them
	// when it starts again. "" is no usable set.
	known map[string]bool
	last  string
	// deaf keeps it from reading new keys, blind from looking at all, and mute
	// keeps a new meter from answering.
	deaf, blind, mute bool

	// The visitors' entrance and its meter read their keys once, when they start.
	started     string // the Deployment that runs, by what its Pods are made of
	startedWith string
	oldSince    time.Time
	// What TechnoCore writes down of its copy: which one it is, when its meter last
	// answered, and when its last lease ends.
	uid        string
	copiesMade int
	answered   time.Time
	leasedTill time.Time

	// shut are the looks at which visitors could not come in although nothing
	// had stopped the entrance.
	shut int

	// halts are the Deployments of which a new version does not get ready, and how
	// the wait for each ends. The old copy goes on beside it. stuck also ends the
	// wait for the old one, and during runs while the command waits. address is
	// what the load balancer has, "none" for nothing.
	halts   map[string]error
	stuck   bool
	during  map[string]func()
	address string

	// silent are the seconds in which a meter did not answer today.
	silent float64

	// unreadable is TechnoCore's checkpoint for this machine.
	unreadable bool
}

// unreadableAfter keeps this machine from reading how TechnoCore stands from this
// write on.
func (r *redeployRig) unreadableAfter(path string) {
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		r.unreadable = r.unreadable || isWrite(q) && q.Path == path
		if r.unreadable && q.Method == http.MethodGet && strings.HasSuffix(q.Path, "/configmaps/"+kernel.DefaultCheckpointName) {
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
}

// haltingWriter is a writer whose waits end as the rig says.
type haltingWriter struct {
	clusterApplier
	rig *redeployRig
}

func (w haltingWriter) RolloutStatus(ctx context.Context, ns, name string, timeout time.Duration) error {
	if during := w.rig.during[name]; during != nil {
		during()
	}
	runs := name == deploy.Entrance && w.rig.template() == w.rig.started && !w.rig.stuck
	if err := w.rig.halts[name]; err != nil && !runs {
		for end := w.rig.now.Add(timeout); w.rig.now.Before(end); {
			w.rig.now = w.rig.now.Add(time.Minute)
			w.rig.waited()
		}
		return fmt.Errorf("deployment %s/%s: %w", ns, name, err)
	}
	return w.clusterApplier.RolloutStatus(ctx, ns, name, timeout)
}

func (w haltingWriter) WaitExternalIP(ctx context.Context, ns, name string, timeout time.Duration) (string, error) {
	switch w.rig.address {
	case "":
		return w.clusterApplier.WaitExternalIP(ctx, ns, name, timeout)
	case "none":
		return "", fmt.Errorf("the balancer: %w", kube.ErrTimedOut)
	}
	return w.rig.address, nil
}

// template is what the Deployment of the visitors' entrance makes its Pods of, ""
// when there is none.
func (r *redeployRig) template() string {
	var d struct {
		Spec struct{ Template json.RawMessage }
	}
	if json.Unmarshal(r.s.Stored("apps/v1", "Deployment", routes.Namespace, deploy.Entrance), &d) != nil {
		return ""
	}
	return string(d.Spec.Template)
}

// pod is the copy of the visitors' entrance that is ready, made from this
// template, or nothing for "".
func (r *redeployRig) pod(t *testing.T, template string) {
	t.Helper()
	const name = deploy.Entrance + "-1"
	if r.s.Stored("v1", "Pod", routes.Namespace, name) != nil {
		r.s.Remove("v1", "Pod", routes.Namespace, name)
	}
	if r.uid = ""; template == "" {
		return
	}
	r.copiesMade++
	r.uid = fmt.Sprintf("entrance-%d", r.copiesMade)
	var of struct {
		Metadata struct{ Labels, Annotations map[string]string }
		Spec     map[string]any
	}
	if err := json.Unmarshal([]byte(template), &of); err != nil {
		t.Error(err)
	}
	r.s.Put(map[string]any{"apiVersion": "v1", "kind": "Pod", "spec": of.Spec,
		"metadata": map[string]any{"name": name, "namespace": routes.Namespace, "uid": r.uid, "labels": of.Metadata.Labels, "annotations": of.Metadata.Annotations,
			"creationTimestamp": r.now.UTC().Format(time.RFC3339)},
		"status": map[string]any{"phase": "Running", "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}})
}

// publicInstance is an instance on which these hostnames are open.
func publicInstance(t *testing.T, rs ...routes.Route) *redeployRig {
	t.Helper()
	r := &redeployRig{publishRig: newPublishRig(t), known: map[string]bool{}}
	material, err := identity.Mint(writeName)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.dir.SaveInstanceMTLS(writeName, toConfigMTLS(material)); err != nil {
		t.Fatal(err)
	}
	r.sees = r.publicKeys(t)
	r.keysAnew(t)
	r.applied(t)(deploy.RenderLineKey(countingKey(t)))
	r.giveAccount(t)
	r.applied(t)(deploy.RenderEgress("renewer-credential-of-the-test"))
	r.site(t, rs...)
	r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) { d.Address = pubNumber })
	r.waited = func() {
		if !r.blind {
			r.partsLook(t)
		}
	}
	return r
}

func (r *redeployRig) giveAccount(t *testing.T) {
	t.Helper()
	key, err := order.NewAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	r.applied(t)(deploy.RenderAccount(order.Account{Address: "https://dv.acme-v02.api.pki.goog/account/of-the-test", Key: key}))
}

func countingKey(t *testing.T) []byte {
	t.Helper()
	key, _, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// applied applies what farcast renders, as the instance's writer.
func (r *redeployRig) applied(t *testing.T) func([]byte, error) {
	cl := r.writer(t)
	return func(stream []byte, err error) {
		t.Helper()
		if err == nil {
			err = cl.Apply(t.Context(), stream)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func (r *redeployRig) keysAnew(t *testing.T) {
	t.Helper()
	keys, err := deploy.NewLeaseKeys()
	if err != nil {
		t.Fatal(err)
	}
	r.applied(t)(deploy.RenderLeaseKeys(keys))
}

// keysIn is the set of keys that lies in the cluster, as its three holders have
// it. "" is a set that cannot be used.
func (r *redeployRig) keysIn(t *testing.T) (technocore, entrance string) {
	t.Helper()
	name := func(from ...string) string {
		var set []lease.Certificate
		for i := 0; i < len(from); i += 2 {
			raw := storedAs[struct{ Data map[string][]byte }](t, r.s, "v1", "Secret", routes.Namespace, from[i]).Data[from[i+1]]
			c, err := lease.ParseCertificate(raw)
			if err != nil {
				return ""
			}
			set = append(set, c)
		}
		return lease.Fingerprint(set[0], set[1], set[2])
	}
	const kept = tcdeploy.ConcourseSecretName
	return name(kept, "tls.crt", kept, "entrance.crt", kept, "meter.crt"),
		name(deploy.EntranceLeaseSecret, "technocore.crt", deploy.EntranceLeaseSecret, "tls.crt", deploy.MeterLeaseSecret, "tls.crt")
}

// restarts starts TechnoCore again: it knows only the keys that lie there.
func (r *redeployRig) restarts() { r.known, r.last = map[string]bool{}, "" }

// publicKeys is what TechnoCore's look says about the keys.
func (r *redeployRig) publicKeys(t *testing.T) func(*kernel.Checkpoint) {
	return func(cp *kernel.Checkpoint) {
		p := cp.Observed.Public
		if p == nil {
			return
		}
		now, entrance := r.keysIn(t)
		if now != "" && (!r.deaf || r.last == "") {
			r.known[now], r.last = true, now
		}
		if p.LeaseKeys = r.last; p.LeaseKeys == "" {
			p.LeaseKeys = kernel.NoLeaseKeys
		}
		if r.s.Stored("v1", "Service", routes.Namespace, deploy.Entrance) != nil {
			cp.Observed.PublicCarrier = string(kernel.CarrierLoadBalancer)
		}
		p.SilentSeconds = r.silent
		if p.Pods == 0 {
			r.pod(t, "")
			r.started, r.oldSince = "", time.Time{}
			return
		}
		if pods := r.template(); pods != r.started && (r.started == "" || r.halts[deploy.Entrance] == nil) {
			r.pod(t, pods)
			r.started, r.startedWith = pods, entrance
			if r.mute {
				r.startedWith = "a meter that does not answer"
			}
		}
		if r.startedWith == r.last {
			r.oldSince = time.Time{}
		} else if r.oldSince.IsZero() {
			r.oldSince = r.now
		}
		p.OldKeysSince = r.oldSince
		if p.Meter = "answers"; r.known[r.startedWith] {
			if r.answered = r.now; p.State == string(lease.Open) {
				r.leasedTill = r.now.Add(leaseEnds)
			}
		} else {
			p.Meter, p.EntranceRevision = "silent", 0
			r.shut++
		}
		// An entrance whose keys it does not know gets no other lease. But the last
		// one runs on, and TechnoCore counts it as long as it does.
		if !r.now.Before(r.leasedTill) {
			p.Leased = 0
		}
		if r.uid != "" {
			cp.Public.Pods = []*kernel.PublicPod{{UID: "another", MeterAt: r.now}, {UID: r.uid, MeterAt: r.answered}}
		}
	}
}

// closes is TechnoCore closing the site, and taking the entrance down for it.
func (r *redeployRig) closes(t *testing.T, reason string) {
	t.Helper()
	r.state, r.reason = string(lease.Closed), reason
	r.scaledToZero(t, routes.Namespace, deploy.Entrance)
	r.partsLook(t)
}

// scaledToZero stops a Deployment as TechnoCore does.
func (r *redeployRig) scaledToZero(t *testing.T, ns, name string) {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(r.s.Stored("apps/v1", "Deployment", ns, name), &d); err != nil {
		t.Error(err)
		return
	}
	d["spec"].(map[string]any)["replicas"] = 0
	d["status"] = map[string]any{"observedGeneration": 1000}
	r.s.Put(d)
}

// redeploy runs the command as somebody who types lines, or with no terminal
// for nil.
func (r *redeployRig) redeploy(t *testing.T, mode output.Mode, lines []string, flags ...string) answered {
	t.Helper()
	return r.run(t, mode, r.redeployer(t, flags...), []string{writeName}, lines)
}

func (r *redeployRig) redeployer(t *testing.T, flags ...string) *redeployCommand {
	t.Helper()
	c := withFlags(t, testRedeploy(r.cloud, r.builder), flags...)
	c.newReader = nil // the rig's own
	c.now = func() time.Time { return r.now }
	c.sleep = r.sleep
	c.newCluster = func(ref clusterRef) (clusterApplier, error) {
		cl, err := openWriter(ref)
		if err != nil {
			return nil, err
		}
		return haltingWriter{cl, r}, nil
	}
	return c
}

// anew is how many times everything public was started anew.
func (r *redeployRig) anew(t *testing.T) int64 { t.Helper(); return r.routes(t).Replaced }

// runsAnew fails the test unless the record, the renewer, the applications and
// the entrance all carry the record's number.
func (r *redeployRig) runsAnew(t *testing.T, apps ...string) {
	t.Helper()
	want := strconv.FormatInt(r.anew(t), 10)
	parts := map[string]string{deploy.Renewer: routes.Namespace, deploy.Entrance: routes.Namespace}
	for _, app := range apps {
		parts[app] = "shop"
	}
	for name, ns := range parts {
		if got := r.replaced(t, ns, name); got != want {
			t.Errorf("%s/%s was started anew %q times, want %s", ns, name, got, want)
		}
	}
	for _, app := range apps {
		st, err := r.writer(t).DeploymentState(t.Context(), "shop", app)
		if err != nil || st.Images[translate.DoorContainer] != r.routes(t).DoorImage {
			t.Errorf("shop/%s has the door %q, and the record names %q (%v)", app, st.Images[translate.DoorContainer], r.routes(t).DoorImage, err)
		}
	}
}

func (r *redeployRig) replaced(t *testing.T, ns, name string) string {
	t.Helper()
	st, err := r.writer(t).DeploymentState(t.Context(), ns, name)
	if err != nil {
		t.Fatal(errors.Join(errors.New(ns+"/"+name), err))
	}
	return st.Replaced
}
