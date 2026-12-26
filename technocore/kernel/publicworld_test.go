package kernel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/lease/leasetest"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
	"github.com/sofmon/farcast/technocore/tier"
)

// noon is when these tests begin: a day with most of its budget month ahead.
var noon = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

const (
	mib = 1 << 20
	gib = 1 << 30
	// tenMbps is what the lease of the record below allows: five minutes at 10
	// Mbps.
	tenMbps = 10_000_000 / 8 * 300
)

// world is an instance that publishes one application: the cluster, the route
// record, the checkpoint, and Pods of the visitors' entrance that a test makes
// lie, die and restart. Its time stands still until the test moves it.
type world struct {
	t       testing.TB
	clock   *leasetest.Clock
	cluster *fakeCluster
	record  *routes.Document
	rawErr  error  // the record cannot be read
	raw     string // read instead of record
	stored  *fakeConfigMaps
	r       *Reconciler
	keys    string
	pods    map[netip.Addr]*fakeEntrance
	saves   int
	saveErr error
	onSave  func()
	reads   int
}

func (w *world) GetConfigMap(_ context.Context, ns, name string) (*kube.ConfigMap, error) {
	if ns != routes.Namespace || name != routes.ConfigMapName {
		w.t.Errorf("the kernel read %s/%s for the route record", ns, name)
	}
	w.reads++
	switch {
	case w.rawErr != nil:
		return nil, w.rawErr
	case w.raw != "":
		return &kube.ConfigMap{Data: map[string]string{routes.Key: w.raw}}, nil
	case w.record == nil:
		return nil, kube.ErrNotFound
	}
	raw, err := w.record.Marshal()
	if err != nil {
		w.t.Fatal(err)
	}
	return &kube.ConfigMap{Data: map[string]string{routes.Key: string(raw)}}, nil
}

// aRecord publishes one application with that monthly budget, at 10 Mbps.
func aRecord(t testing.TB, usd float64) *routes.Document {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	door, err := routes.EncodeDoorKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := routes.Origin("p41", "site", "https://example.org/a/site", "")
	if err != nil {
		t.Fatal(err)
	}
	return &routes.Document{
		Version: routes.Version, Revision: 1, Since: "2026-12-01",
		Budget:      routes.Budget{MonthlyUSDCents: int64(usd*100 + 0.5), Raised: 1},
		Speed:       routes.Speed{TotalMbps: 10},
		DoorImage:   "example.org/door@sha256:" + strings.Repeat("a", 64),
		ACMEAccount: "https://dv.acme-v02.test-api.pki.goog/account/1",
		Address:     "203.0.113.7", AddressName: "farcast-p41-abcd", EntranceKey: door,
		Routes: []routes.Route{{Hostname: "www.site.example", Protocol: routes.ProtocolHTTPS, Port: routes.PortHTTPS,
			OpenedIn: routes.OpenedInPod,
			Paths:    []routes.Path{{Path: "/", Namespace: "site", Application: "web", Origin: origin, DoorKey: door, Kind: routes.KindPages}}}},
	}
}

var oneSetOfKeys = sync.OnceValue(func() (k leasetest.Keys) {
	pair := func(name string) ([]byte, []byte) {
		c, key, err := lease.NewKeyPair(name)
		if err != nil {
			panic(err)
		}
		return c, key
	}
	k.TechnoCoreCert, k.TechnoCoreKey = pair("technocore")
	k.EntranceCert, k.EntranceKey = pair("concourse-entrance")
	k.MeterCert, k.MeterKey = pair("concourse-meter")
	return k
})

// newWorld is an instance with a limit of $1000, a public budget of usd and one
// Pod, "a", that has not been looked at yet.
func newWorld(t testing.TB, usd float64) *world {
	t.Helper()
	w := &world{t: t, clock: leasetest.NewClock(noon), record: aRecord(t, usd), stored: &fakeConfigMaps{},
		keys: t.TempDir(), pods: map[netip.Addr]*fakeEntrance{},
		cluster: &fakeCluster{byNS: map[string][]kube.Pod{}, depsNS: map[string][]kube.Deployment{
			"farcast-system": {deployment(EntranceName, "farcast-system", EntranceName, tier.Public, 1)},
		}}}
	oneSetOfKeys().Write(t, w.keys)
	w.start()
	return w
}

// start runs a new kernel process: it knows what the checkpoint says and nothing
// else.
func (w *world) start() {
	w.t.Helper()
	from, to, err := cost.PeriodFor(w.clock.Now(), cost.PeriodMonthly)
	if err != nil {
		w.t.Fatal(err)
	}
	ledger, err := cost.NewLedger(from, to)
	if err != nil {
		w.t.Fatal(err)
	}
	w.r = &Reconciler{Cluster: w.cluster, Namespaces: []string{"farcast-system", "farcast-apps"}, Ledger: ledger,
		Limit: 1000, Interval: 30 * time.Second, Period: cost.PeriodMonthly, Selector: ManagedBy}
	w.r.Public = &PublicSide{Records: w, Keys: w.keys, clock: w.clock.Now, Save: w.save,
		dial: func(ip netip.Addr, _ leaseKeys) (entranceCaller, meterCaller, error) {
			if e := w.pods[ip]; e != nil {
				return e, e, nil
			}
			return nobody{}, nobody{}, nil
		}}
	if _, err := w.r.Restore(context.Background(), NewConfigMapStore(w.stored)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) save(ctx context.Context) error {
	if w.onSave != nil {
		w.onSave()
	}
	if w.saveErr != nil {
		return w.saveErr
	}
	w.saves++
	return w.r.Save(ctx, NewConfigMapStore(w.stored))
}

// checkpoint is what is stored now.
func (w *world) checkpoint() Checkpoint {
	w.t.Helper()
	cp, _, err := NewConfigMapStore(w.stored).Load(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	return cp
}

// add starts a Pod of the entrance.
func (w *world) add(uid string) *fakeEntrance {
	e := &fakeEntrance{uid: uid, clock: w.clock, holder: lease.NewHolder(),
		ip: netip.AddrFrom4([4]byte{10, 4, 0, byte(len(w.pods) + 1)})}
	w.pods[e.ip] = e
	p := pod(EntranceName+"-"+uid, "farcast-system", EntranceName, tier.Public, kube.PodRunning, "250m", "512Mi")
	born := w.clock.Now()
	p.Metadata.UID, p.Status.PodIP, p.Status.StartTime = uid, e.ip.String(), &born
	w.cluster.byNS["farcast-system"] = append(w.cluster.byNS["farcast-system"], p)
	return e
}

// change edits the Pod as the cluster lists it.
func (w *world) change(e *fakeEntrance, f func(*kube.Pod)) {
	for i := range w.cluster.byNS["farcast-system"] {
		if p := &w.cluster.byNS["farcast-system"][i]; p.Metadata.UID == e.uid {
			f(p)
		}
	}
}

// remove takes the Pod out of the list and returns it as it was there.
func (w *world) remove(e *fakeEntrance) (was kube.Pod) {
	w.change(e, func(p *kube.Pod) { was = *p })
	w.cluster.byNS["farcast-system"] = slices.DeleteFunc(slices.Clone(w.cluster.byNS["farcast-system"]),
		func(p kube.Pod) bool { return p.Metadata.UID == e.uid })
	return was
}

// timeToStop is what a Pod of the entrance has between being told to stop and
// its end.
const timeToStop = 45 * time.Second

// end tells a Pod to stop. Kubernetes writes down when that has to be done.
func (w *world) end(e *fakeEntrance) {
	by := w.clock.Now().Add(timeToStop)
	w.change(e, func(p *kube.Pod) { p.Metadata.DeletionTimestamp = &by })
}

// look moves the time by d and lets the kernel look once.
func (w *world) look(d time.Duration) Report {
	w.t.Helper()
	w.clock.Add(d)
	rep, err := w.r.Reconcile(context.Background(), w.clock.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	if rep.Public == nil {
		w.t.Fatal("the report says nothing about the public side")
	}
	return rep
}

const tick = 30 * time.Second

// lookAndStop is a look and what the kernel's supervisor does after it.
func (w *world) lookAndStop(d time.Duration) Report {
	w.t.Helper()
	rep := w.look(d)
	if w.r.PublicMustStop(rep) {
		if _, err := w.r.StopPublic(context.Background(), rep, rep.At); err != nil {
			w.t.Fatal(err)
		}
	}
	if rep.AppsAssessment.Level.Acts() {
		if _, err := w.r.Shutdown(context.Background(), rep, rep.At); err != nil {
			w.t.Fatal(err)
		}
	}
	return rep
}

func (w *world) book(e *fakeEntrance) PublicPod {
	w.t.Helper()
	p := w.r.public.pod(e.uid)
	if p == nil {
		w.t.Fatalf("there is no book for Pod %s", e.uid)
	}
	return *p
}

// spend charges the instance for something that is not public.
func (w *world) spend(usd float64) {
	w.r.Ledger.Accrue(w.clock.Now(), "farcast-apps/other", usd, time.Hour)
}

func (w *world) wantState(rep Report, state lease.State, reason string) {
	w.t.Helper()
	if rep.Public.State != string(state) || rep.Public.Reason != reason {
		w.t.Errorf("at %s the site is %q because %q, want %q because %q (%v)", rep.At.Format(time.DateTime),
			rep.Public.State, rep.Public.Reason, state, reason, rep.Public.Problems)
	}
	if w.r.Observed.Public == nil || w.r.Observed.Public.State != rep.Public.State || w.r.Observed.Public.Reason != rep.Public.Reason {
		w.t.Errorf("the report and what is published differ: %+v and %+v", rep.Public, w.r.Observed.Public)
	}
}

func (w *world) wantProblem(rep Report, part string) {
	w.t.Helper()
	if !slices.ContainsFunc(rep.Public.Problems, func(p string) bool { return strings.Contains(p, part) }) {
		w.t.Errorf("no problem says %q: %q", part, rep.Public.Problems)
	}
}

func usd(bytes uint64) float64 { return pricing.TrafficUSD(bytes) }

// fakeEntrance is a Pod of the entrance with its separate meter, without the
// network between it and the kernel. The lease is kept by the real Holder, and
// the test's clock says when it runs out.
type fakeEntrance struct {
	uid   string
	ip    netip.Addr
	clock *leasetest.Clock

	mu     sync.Mutex
	holder *lease.Holder
	last   lease.Grant
	until  time.Time
	sent   uint64 // what the meter counts
	really uint64 // every byte that left, also from before the meter began again
	seen   uint64 // the revision it works with

	silent, meterSilent   bool
	grantLost, answerLost bool
	lie                   func(*lease.Report)
	lieMeter              func(*lease.Meter)
	onGrant               func(lease.Grant)
	grants                []lease.Grant
}

func noAnswer(part string) error { return &lease.CallError{Part: part, Err: lease.ErrTimeout} }

func (e *fakeEntrance) Report(context.Context) (lease.Report, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.silent {
		return lease.Report{}, noAnswer("the visitors' entrance")
	}
	r := e.holder.Report(lease.Visits{Revision: e.seen})
	if e.lie != nil {
		e.lie(&r)
	}
	return r, nil
}

func (e *fakeEntrance) Meter(context.Context) (lease.Meter, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.meterSilent {
		return lease.Meter{}, noAnswer("the separate meter")
	}
	m := lease.Meter{Version: lease.Version, Sent: e.sent}
	if e.lieMeter != nil {
		e.lieMeter(&m)
	}
	return m, nil
}

func (e *fakeEntrance) Grant(ctx context.Context, g lease.Grant) (lease.Report, error) {
	if _, err := lease.EncodeGrant(g); err != nil {
		return lease.Report{}, err // as the real client does
	}
	e.mu.Lock()
	if e.onGrant != nil {
		e.onGrant(g)
	}
	lost := e.silent || e.grantLost
	if !lost {
		long := g
		long.ValidForSeconds = uint64(lease.MaxValidFor / time.Second)
		if err := e.holder.Accept(long); err != nil {
			e.mu.Unlock()
			return lease.Report{}, &lease.CallError{Part: "the visitors' entrance", Err: lease.ErrRefused}
		}
		e.last, e.grants = g, append(e.grants, g)
		e.until = e.clock.Now().Add(time.Duration(g.ValidForSeconds) * time.Second)
	}
	lost = lost || e.answerLost
	e.mu.Unlock()
	if lost {
		return lease.Report{}, noAnswer("the visitors' entrance")
	}
	return e.Report(ctx)
}

// send is an honest entrance with n bytes for a visitor. They count 4% more.
func (e *fakeEntrance) send(n uint64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.clock.Now().Before(e.until) || !e.holder.Take(int(n)) {
		return false
	}
	e.sent += lease.Charge(n)
	e.really += lease.Charge(n)
	return true
}

// use sends the given number of bytes, the 4% included, or as many of them as
// the lease allows.
func (e *fakeEntrance) use(n uint64) uint64 {
	n = min(n, e.left())
	n -= n % 26
	if n == 0 || !e.send(n/26*25) {
		return 0
	}
	return n
}

func (e *fakeEntrance) left() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.clock.Now().Before(e.until) {
		return 0
	}
	return e.holder.Status().Left
}

// leak sends bytes that no lease knows of.
func (e *fakeEntrance) leak(n uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent += n
	e.really += n
}

// restart is a new start of the entrance's program in the same Pod.
func (e *fakeEntrance) restart() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.holder, e.last, e.until = lease.NewHolder(), lease.Grant{}, time.Time{}
}

// rebuild is a new network for the same Pod: everything in it starts again.
func (e *fakeEntrance) rebuild() {
	e.restart()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = 0
}

// nobody is an address where nothing answers.
type nobody struct{}

func (nobody) Report(context.Context) (lease.Report, error) {
	return lease.Report{}, &lease.CallError{Part: "the visitors' entrance", Err: lease.ErrUnreachable}
}
func (nobody) Meter(context.Context) (lease.Meter, error) {
	return lease.Meter{}, &lease.CallError{Part: "the separate meter", Err: lease.ErrUnreachable}
}
func (nobody) Grant(context.Context, lease.Grant) (lease.Report, error) {
	return lease.Report{}, errors.New("nobody was asked for a report, so nobody can be granted anything")
}

// storedText is the whole checkpoint as it is written.
func (w *world) storedText() string {
	w.t.Helper()
	if w.stored.cm == nil {
		return ""
	}
	raw, err := json.Marshal(w.stored.cm)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(raw)
}
