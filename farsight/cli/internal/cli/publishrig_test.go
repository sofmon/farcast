package cli

import (
	"cmp"
	"context"
	"crypto"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// publishRig is an instance on which 'farcast publish' works: a cluster that
// kubetest pretends, whose reader has the rights that 'reader grant' gives and
// no other, TechnoCore with a limit of USD 150 and a look from just now, the
// application shop/web, and an empty route record.
type publishRig struct {
	dir config.Dir
	s   *kubetest.Server
	now time.Time
	// random gives the names of addresses.
	random io.Reader

	// before sees every request to the cluster before it is answered, and may
	// answer it. waited is called when a command waits, after the clock went on.
	before func(q kubetest.Request) (status int, body []byte, handled bool)
	waited func()
	stop   func() // Ctrl-C for the command that runs
	// renews changes what the renewer says of an application.
	renews func(*certstatus.Application)
	// state is how TechnoCore says that the public side stands, "open" when it is
	// "", and reason why.
	state, reason string
	// ledger changes TechnoCore's book of the public side at every look.
	ledger func(*kernel.PublicLedger)
	// sees changes TechnoCore's checkpoint at every look.
	sees func(*kernel.Checkpoint)
	// saw says that TechnoCore keeps such a book: since the first look at a
	// record that something was published in, or at a running entrance.
	saw bool
	// mark is the number of requests at the end of site.
	mark int

	// cloud gives the images' registry and the one-time secrets, builder puts
	// the images there, and dns answers for this machine's servers.
	cloud   *pubCloud
	builder *fakeBuilder
	dns     pubDNS
	// authorities are the certificate authorities by their names.
	authorities map[string]*ordertest.Authority
	ways        map[string]order.Way
}

const (
	pubHost   = "site.example"
	pubURL    = "https://" + pubHost
	pubAppAt  = "shop/web"
	pubName   = "abcdefghijklmnop" // the address name that a reader of bytes 0, 1, 2 … draws
	pubNumber = "203.0.113.10"     // the one that kubetest gives a load balancer
	pubLine   = "a1 " + pubNumber + " " + pubName
	pubWriter = "wabcdefghijklmnopqrstuvwxyz012"
)

func newPublishRig(t *testing.T) *publishRig {
	t.Helper()
	account := readerName(writeName) + "@kubetest.invalid"
	rbac, err := renderReaderRBAC(account, []string{"shop"})
	if err != nil {
		t.Fatal(err)
	}
	r := &publishRig{now: planNow, builder: &fakeBuilder{resolveErr: image.ErrNotFound}, authorities: map[string]*ordertest.Authority{}, ways: map[string]order.Way{}}
	r.cloud = &pubCloud{fakeProvider: &fakeProvider{}, rig: r}
	r.dns = pubDNS{}
	s := kubetest.New(t, kubetest.WithSettledWorkloads(), kubetest.WithRBAC(account, rbac),
		kubetest.WithHandler(func(q kubetest.Request) (int, []byte, bool) {
			if r.before == nil {
				return 0, nil, false
			}
			return r.before(q)
		}))
	r.s = s
	r.dir, _ = writeInstance(t, s, true)
	r.keep(t, func(m *config.InstanceMetadata) {
		m.Kernel.Limit = 150
		m.CostLimit.Amount = 150
		m.Kernel.Namespaces = []string{"farcast-system", "shop"}
		m.Identity.WriterAccount, m.Identity.ReaderAccount, m.Identity.NodeAccount = pubWriter, "r"+pubWriter[1:], "n"+pubWriter[1:]
		m.Identity.ConditionTitle = "c" + pubWriter[1:]
	})
	meta := r.kept(t)
	r.cloud.registry = &planck.Registry{Ref: registryRefFor(meta), Prefix: meta.Registry.Prefix}
	answersPullFor(r.cloud.fakeProvider, meta)
	systemNamespace(s)
	for _, ns := range []string{"kube-system", "shop"} {
		s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	r.kernel(kernelArguments("150")...)
	r.look(t, r.spent(t, 12), nil)
	r.app(shopWeb(t, nil))
	empty, err := routes.EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	s.Put(json.RawMessage(empty))
	r.mayReach(t, policy.App{Name: "web", Namespace: "shop", CredentialSHA256: strings.Repeat("1", 64), External: []parser.External{{Host: "mail.example.com"}}})
	r.mark = len(s.Requests())
	return r
}

// mayReach puts FatLine's policy.
func (r *publishRig) mayReach(t *testing.T, apps ...policy.App) {
	t.Helper()
	raw, err := (&policy.Document{Version: policy.Version, Apps: apps}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	r.configMap(fldeploy.PolicyConfigMap, fldeploy.PolicyKey, string(raw))
}

// keep changes this machine's record of the instance.
func (r *publishRig) keep(t *testing.T, edit func(*config.InstanceMetadata)) {
	t.Helper()
	if _, err := r.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error { edit(m); return nil }); err != nil {
		t.Fatal(err)
	}
}

func (r *publishRig) kept(t *testing.T) *config.InstanceMetadata {
	t.Helper()
	m, err := r.dir.LoadInstanceMetadata(writeName)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func kernelArguments(limit string) []string {
	return []string{"serve", "--instance=" + writeName, "--cost-limit=" + limit, "--cost-currency=USD", "--cost-period=monthly", "--namespaces=farcast-system,shop"}
}

// kernel puts TechnoCore's Deployment, with these arguments.
func (r *publishRig) kernel(args ...string) {
	r.s.Put(deployment(tcdeploy.DefaultNamespace, tcdeploy.DefaultName, 1, nil, nil,
		map[string]any{"name": tcdeploy.DefaultName, "image": "registry.example/technocore@" + sha("a"), "args": anySlice(args)}))
}

// look puts TechnoCore's checkpoint.
func (r *publishRig) look(t *testing.T, ledger cost.Snapshot, edit func(*kernel.Checkpoint)) {
	t.Helper()
	r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), checkpointOf(t, ledger, edit))
}

// forgotten is TechnoCore's checkpoint on an instance that never published, or
// after somebody deleted the old one.
func (r *publishRig) forgotten(t *testing.T) {
	t.Helper()
	r.saw = false
	r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) { cp.Last, cp.Observed.At = r.now, r.now })
}

func (r *publishRig) record(t *testing.T, raw string) {
	t.Helper()
	if _, err := routes.Parse([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	r.configMap(routes.ConfigMapName, routes.Key, raw)
}

// change is record with a valid record changed by edit.
func (r *publishRig) change(t *testing.T, raw string, edit func(*routes.Document)) {
	t.Helper()
	d, err := routes.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	edit(d)
	b, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	r.record(t, string(b))
}

func (r *publishRig) configMap(name, key, value string) {
	r.s.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": name, "namespace": routes.Namespace}, "data": map[string]any{key: value}})
}

func (r *publishRig) app(d map[string]any) { r.s.Put(d) }

// entrance puts the visitors' entrance with that many copies.
func (r *publishRig) entrance(copies int) {
	r.s.Put(deployment(routes.Namespace, deploy.Entrance, copies, nil, nil,
		map[string]any{"name": deploy.EntranceContainer, "image": "registry.example/concourse-entrance@" + sha("b"), "resources": requestsFor("50m", "64Mi")}))
}

// spent is a ledger of the running month in which usd was spent.
func (r *publishRig) spent(t *testing.T, usd float64) cost.Snapshot {
	t.Helper()
	first := time.Date(r.now.Year(), r.now.Month(), 1, 0, 0, 0, 0, time.UTC)
	l, err := cost.NewLedger(first, first.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	l.Accrue(r.now.Add(-time.Hour), "shop/web", usd, time.Hour)
	return l.Snapshot()
}

func shopOrigin(t *testing.T) string {
	t.Helper()
	return originOf(t, writeName, "shop", stageRepo, "")
}

// shopWeb is the application shop/web as farcast deployed it, changed by edit.
func shopWeb(t *testing.T, edit func(d map[string]any)) map[string]any {
	t.Helper()
	d := deployment("shop", "web", 1, map[string]any{"app.kubernetes.io/part-of": "shop"}, map[string]any{routes.OriginLabel: shopOrigin(t)},
		map[string]any{"name": "web", "image": "registry.example/web@" + sha("c"), "resources": requestsFor("50m", "64Mi")})
	if edit != nil {
		edit(d)
	}
	return d
}

func requestsFor(cpu, mem string) map[string]any {
	return map[string]any{"requests": map[string]any{"cpu": cpu, "memory": mem}}
}

func anySlice(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func deployment(ns, name string, copies int, labels, podLabels map[string]any, containers ...map[string]any) map[string]any {
	cs := make([]any, len(containers))
	for i, c := range containers {
		cs[i] = c
	}
	pod := map[string]any{"app.kubernetes.io/name": name}
	for k, v := range podLabels {
		pod[k] = v
	}
	return map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": name, "namespace": ns, "generation": 1, "labels": labels},
		"spec": map[string]any{"replicas": copies, "selector": map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": name}},
			"template": map[string]any{"metadata": map[string]any{"labels": pod}, "spec": map[string]any{"containers": cs}}},
		"status": map[string]any{"replicas": copies, "updatedReplicas": copies, "availableReplicas": copies, "readyReplicas": copies, "observedGeneration": 1}}
}

// containersOf are the containers of a Deployment that deployment made.
func containersOf(d map[string]any) []any {
	return d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
}

// openRecord is the record of an instance on which https://<hostname> leads to
// shop/web, for each hostname.
func (r *publishRig) openRecord(t *testing.T, hostnames ...string) string {
	t.Helper()
	var rs []routes.Route
	for _, h := range hostnames {
		rs = append(rs, publicRoute(h, "shop", "web", shopOrigin(t)))
	}
	return recordOf(t, rs...)
}

// open makes shop/web public at the hostnames, with an entrance that serves.
func (r *publishRig) open(t *testing.T, hostnames ...string) {
	t.Helper()
	r.record(t, r.openRecord(t, hostnames...))
	r.entrance(1)
	r.app(shopWeb(t, func(d map[string]any) {
		pod := d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		pod["containers"] = append(containersOf(d), map[string]any{"name": translate.DoorContainer, "image": pubDoorImage, "resources": requestsFor("25m", "64Mi")})
	}))
}

// webAt is the route from hostname to an application in the namespace shop.
func webAt(t *testing.T, hostname, app string) routes.Route {
	t.Helper()
	return publicRoute(hostname, "shop", app, shopOrigin(t))
}

// site is an instance with these routes and everything that 'farcast publish
// add' writes for them, applied as farcast applies it. The certificate renewer
// and TechnoCore work: they answer to what changes each time a command waits.
func (r *publishRig) site(t *testing.T, rs ...routes.Route) {
	t.Helper()
	cl := r.writer(t)
	apply := func(stream []byte, err error) {
		t.Helper()
		if err == nil {
			err = cl.Apply(t.Context(), stream)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	r.record(t, recordOf(t, rs...))
	record := r.routes(t)
	apps := map[string][]doorrules.Hostname{}
	for _, route := range rs {
		app := route.Paths[0].Application
		apps[app] = append(apps[app], doorrules.Hostname{Hostname: route.Hostname, Kind: routes.KindPages})
	}
	for app, hostnames := range apps {
		one := 1
		w := translate.Workload{Namespace: "shop", Deployment: "shop", App: app, Image: "registry.example/" + app + "@" + sha("c"),
			Origin: shopOrigin(t), Replicas: &one, Door: &translate.Door{Image: pubDoorImage}}
		apply(translate.RenderDoorRules("shop", app, "shop", &doorrules.Rules{Version: doorrules.Version, EntranceKeys: []string{record.EntranceKey}, Hostnames: hostnames}, ""))
		apply(translate.RenderEntrancePolicy(translate.EntrancePolicy{Namespace: "shop", App: app, Deployment: "shop", Origin: shopOrigin(t)}))
		apply(translate.RenderDoorService("shop", app, "shop"))
		key, _, err := doorrules.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		apply(translate.RenderDoorKeySecret("shop", app, "shop", key))
		apply(deploy.RenderCertificate("shop", app, "shop"))
		apply(translate.RenderWorkload(w))
	}
	status, err := certstatus.EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	r.s.Put(json.RawMessage(status))
	if len(rs) > 0 {
		apply(deploy.RenderEntrance(deploy.EntranceConfig{Image: "registry.example/concourse-entrance@" + sha("b"), Copies: 1, Address: record.Address, AddressName: record.AddressName}))
		apply(deploy.RenderRenewer(deploy.RenewerConfig{Image: "registry.example/concourse-renewer@" + sha("d"), Copies: 1}))
	}
	apply(fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, &policy.Document{Version: policy.Version, Apps: []policy.App{
		{Name: "web", Namespace: "shop", CredentialSHA256: strings.Repeat("1", 64)},
		{Name: deploy.Renewer, Namespace: routes.Namespace, CredentialSHA256: strings.Repeat("2", 64)},
	}}, ""))
	r.waited = func() { r.partsLook(t) }
	r.partsLook(t)
	r.mark = len(r.s.Requests())
}

// routes is the instance's route record as it is stored now.
func (r *publishRig) routes(t *testing.T) *routes.Document {
	t.Helper()
	d, err := routes.Parse([]byte(r.value(t, routes.ConfigMapName, routes.Key)))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// value is one key of a ConfigMap in farcast-system, and "" when it is not
// there.
func (r *publishRig) value(t *testing.T, name, key string) string {
	t.Helper()
	return storedAs[struct{ Data map[string]string }](t, r.s, "v1", "ConfigMap", routes.Namespace, name).Data[key]
}

// storedAs is an object of the cluster, and the zero value when there is none.
func storedAs[T any](t *testing.T, s *kubetest.Server, apiVersion, kind, ns, name string) (v T) {
	t.Helper()
	if raw := s.Stored(apiVersion, kind, ns, name); raw != nil {
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

type storedDeployment struct {
	Spec struct {
		Replicas *int
		Template struct {
			Spec struct {
				Containers []struct{ Name, Image string }
			}
		}
	}
}

func (r *publishRig) copies(t *testing.T, name string) int {
	t.Helper()
	d := storedAs[storedDeployment](t, r.s, "apps/v1", "Deployment", routes.Namespace, name)
	if d.Spec.Replicas == nil {
		return 0
	}
	return *d.Spec.Replicas
}

// partsLook is one look of the certificate renewer and of TechnoCore, each only
// while it has a copy.
func (r *publishRig) partsLook(t *testing.T) {
	t.Helper()
	record := r.routes(t)
	if r.copies(t, deploy.Renewer) > 0 {
		d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: record.Revision, Account: record.ACMEAccount}
		for _, app := range []string{"api", "web"} {
			names, err := translate.NamesOfPublished(app)
			if err != nil {
				t.Fatal(err)
			}
			if r.s.Stored("v1", "Secret", "shop", names.CertificateSecret) == nil {
				continue
			}
			a := certstatus.Application{Namespace: "shop", Application: app, Revision: record.Revision}
			if len(pathsTo(record, appAt{"shop", app})) == 0 {
				a.StillGood, a.GoodUntil = 1, certstatus.At(r.now.AddDate(0, 0, 60))
			}
			if r.renews != nil {
				r.renews(&a)
			}
			d.Applications = append(d.Applications, a)
		}
		raw, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if old := r.value(t, routes.CertificatesConfigMap, certstatus.Key); old != string(raw) {
			r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
		}
	}
	r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) {
		cp.Last, cp.Observed.At = r.now, r.now
		pods := r.copies(t, deploy.Entrance)
		if r.saw = r.saw || record.EverPublished() || pods > 0; !r.saw {
			return
		}
		p := &kernel.PublicObservation{Revision: record.Revision, Raised: record.Budget.Raised, EntranceRevision: uint64(record.Revision), Pods: pods, Leased: pods}
		if r.state != "" || len(record.Routes) > 0 {
			p.State, p.Reason = cmp.Or(r.state, "open"), r.reason
		}
		cp.Observed.Public = p
		cp.Public = &kernel.PublicLedger{Published: len(record.Routes) > 0, Revision: p.Revision, Raised: p.Raised, State: lease.State(p.State), Reason: p.Reason, Month: r.now.UTC().Format("2006-01"), Day: r.now.UTC().Format(time.DateOnly)}
		if r.ledger != nil {
			r.ledger(cp.Public)
		}
		if r.sees != nil {
			r.sees(cp)
		}
	})
}

// written are the writes to the cluster since site, as "<method> <path>". The
// path of an object that is made ends with its name too.
func (r *publishRig) written() []string {
	var out []string
	for _, q := range r.s.Requests()[r.mark:] {
		if !isWrite(q) {
			continue
		}
		if q.Method == http.MethodPost {
			var made struct {
				Metadata struct{ Name string }
			}
			if yaml.Unmarshal(q.Body, &made) == nil {
				q.Path += "/" + made.Metadata.Name
			}
		}
		out = append(out, q.Method+" "+q.Path)
	}
	return out
}

func isWrite(q kubetest.Request) bool {
	return q.Method != "GET" && !strings.HasPrefix(q.Path, "/token") && !strings.Contains(q.Path, "selfsubjectaccessreviews")
}

func (r *publishRig) sleep(ctx context.Context, d time.Duration) error {
	r.now = r.now.Add(d)
	if r.waited != nil {
		r.waited()
	}
	return ctx.Err()
}

func (r *publishRig) remover(t *testing.T, flags ...string) *publishRmCommand {
	t.Helper()
	c := withFlags(t, &publishRmCommand{}, flags...)
	c.publishSeams = r.seams()
	return c
}

func (r *publishRig) seams() publishSeams {
	return publishSeams{now: func() time.Time { return r.now }, sleep: r.sleep}
}

// atTerminal is what somebody types at a terminal. TestMain knows it, so tests
// with it can run side by side.
type atTerminal struct{ typed }

func types(lines ...string) *atTerminal { return &atTerminal{typed{lines: lines}} }

// answered is what a run printed and how it ended.
type answered struct {
	stdout, stderr string
	err            error
}

// run runs cmd as somebody in a terminal who types lines, or with no terminal
// for nil.
func (r *publishRig) run(t *testing.T, mode output.Mode, cmd Command, args []string, lines []string) answered {
	t.Helper()
	env, out, errb := testEnvBoth(r.dir, mode)
	if lines != nil {
		env.In = types(lines...)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	r.stop = stop
	err := cmd.Run(ctx, env, args)
	return answered{out.String(), errb.String(), err}
}

// quiet fails the test when the instance's cluster was written to, or read as
// its writer.
func (r *publishRig) quiet(t *testing.T) {
	t.Helper()
	for _, q := range r.s.Requests() {
		if q.As == "writer" || q.Method != "GET" && !strings.HasPrefix(q.Path, "/token") {
			t.Errorf("the cluster was asked %s %s as %q", q.Method, q.Path, q.As)
		}
	}
}

func (r *publishRig) adder(t *testing.T, flags ...string) *publishAddCommand {
	t.Helper()
	c := withFlags(t, &publishAddCommand{}, flags...)
	c.deployer.findSource = func(string) (string, error) { return "/checkouts/farcast", nil }
	c.deployer.findToolchain = fakeToolchain
	asRelease(&c.deployer, nil)
	c.deployer.now = func() time.Time { return r.now }
	c.random = r.random
	if c.random == nil {
		c.random = &counting{}
	}
	c.deployer.openProvider = providerOf(r.cloud)
	c.deployer.newBuilder = func(func(string)) imageBuilder { return r.builder }
	c.authorityAt = func(a authority.Authority, account string, key crypto.Signer) certificateAuthority {
		_, way := r.authority(t, a.Name)
		return order.New(a, account, key, way)
	}
	c.dns = func() (publicDNS, error) { return r.dns, nil }
	c.sleep = r.sleep
	return c
}

// writer is the instance's writer.
func (r *publishRig) writer(t *testing.T) publicWriter {
	t.Helper()
	cl, err := publishWriterDefault(clusterRef{Dir: r.dir, Meta: r.kept(t), Identity: kube.Writer, Consent: writerConsent(consentYes, true)})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

// authority is a pretended certificate authority, which speaks the real
// protocol.
func (r *publishRig) authority(t *testing.T, name string) (*ordertest.Authority, order.Way) {
	t.Helper()
	if r.authorities[name] == nil {
		a, err := authority.ByName(name)
		if err != nil {
			t.Fatal(err)
		}
		r.authorities[name] = ordertest.New(a.Host)
		r.ways[name], _ = r.authorities[name].Serve(t)
	}
	return r.authorities[name], r.ways[name]
}

// pubCloud is the provider of an instance that is to publish.
type pubCloud struct {
	*fakeProvider
	rig *publishRig
	// refuses is how often the writer has no right yet, and asked how often it
	// asked.
	refuses, asked int
	failure        error
}

func (c *pubCloud) NewCertificateAccountSecret(_ context.Context, staging bool) (planck.CertificateAccountSecret, error) {
	if c.asked++; c.asked <= c.refuses {
		return planck.CertificateAccountSecret{}, fmt.Errorf("the cloud: %w", planck.ErrCertificateAccountRefused)
	}
	if c.failure != nil {
		return planck.CertificateAccountSecret{}, c.failure
	}
	name := authority.Google
	if staging {
		name = authority.GoogleStaging
	}
	id, key := fmt.Sprintf("secret-%d", c.asked), []byte(strings.Repeat("k", 32))
	c.rig.authorities[name].Secrets[id] = key
	return planck.NewSecretOf(id, key), nil
}

// pubDNS is what DNS says about every name.
type pubDNS struct {
	addresses []netip.Addr
	caa       dnsrecords.Found
	txt       []string
	err       error
}

func (d pubDNS) Addresses(context.Context, string) ([]netip.Addr, error) { return d.addresses, d.err }
func (d pubDNS) CAA(context.Context, string) (dnsrecords.Found, error)   { return d.caa, d.err }
func (d pubDNS) TXT(context.Context, string) ([]string, error)           { return d.txt, d.err }

// counting reads as the bytes 0, 1, 2 and so on.
type counting struct{ next byte }

func (c *counting) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = c.next
		c.next++
	}
	return len(p), nil
}

func printedAs[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, raw)
	}
	return v
}
