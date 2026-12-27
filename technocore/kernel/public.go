package kernel

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
)

// The public side of an instance spends money that strangers decide on, so it
// has a budget of its own and serves only under a lease from the kernel
// ([ADR 0026] decision 10). This file is one look at it: ask the visitors'
// entrance and its separate meter what they sent, charge it, decide whether the
// site may stay open, write that down, and only then allow the next bytes.
//
// Nothing here can fail a look. Whatever is missing or wrong, the kernel keeps
// metering the instance, and the site closes by itself because it gets no new
// lease.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
const (
	// EntranceName is the visitors' entrance: its Deployment, its Service and
	// the label app.kubernetes.io/name on its Pods, all in farcast-system.
	EntranceName = "concourse-entrance"

	// LeaseKeysDir is where the kernel's Deployment mounts what it needs to
	// call the entrance: tls.crt and tls.key, which are its own, and
	// entrance.crt and meter.crt, the one certificate it accepts from each.
	LeaseKeysDir = "/var/run/farcast/concourse"

	// publicInterval is the longest time between two looks while something is
	// published. A lease lasts minutes, and the separate meter must be asked at
	// least this often.
	publicInterval = 30 * time.Second
	// awayAfter is two of those. After a longer pause it was the kernel that
	// was away, and nobody can say that the meter was silent.
	awayAfter = 2 * publicInterval

	// leaseFor is how long a lease lasts, and what it is for: this long at the
	// speed in the route record.
	leaseFor = 5 * time.Minute
	// lastFor is what a Pod that is about to end may still send, at the same
	// speed.
	lastFor = time.Minute
	// savingTime is how long writing the checkpoint may take. It is part of the
	// time a grant is counted as live, because that time is written down before
	// the grant is sent. After a slower write the grant is not sent.
	savingTime = 30 * time.Second
	// leastAllowance is the smallest allowance worth a grant. A rest below it
	// counts as used up: no answer to a visitor may ever fit into it, and the
	// site would look open and serve nothing.
	leastAllowance = 1 << 20

	// maxEntrances is how many Pods of the entrance are asked at one look. One
	// is normal, and two while an update runs.
	maxEntrances = 4
	// silentLimit is how long the separate meter may be silent in one day, over
	// all Pods together.
	silentLimit = 10 * time.Minute
)

// RecordReader reads the ConfigMap that holds the route record.
type RecordReader interface {
	GetConfigMap(ctx context.Context, namespace, name string) (*kube.ConfigMap, error)
}

// PublicSide is what a Reconciler needs to look after what the instance has
// published. Without one it gives no lease, and still stops public workloads at
// 90% of the limit.
type PublicSide struct {
	Records RecordReader
	// Save writes the checkpoint. It is called before any grant is sent, so a
	// kernel that dies in between has allowed less than it wrote down, never
	// more. When it fails, nothing is granted.
	Save func(context.Context) error
	// Keys is the directory of the lease's keys. Empty is LeaseKeysDir.
	Keys string

	// dial and clock are for tests: nil means the lease's own clients, and the
	// time of the look.
	dial  func(netip.Addr, leaseKeys) (entranceCaller, meterCaller, error)
	clock func() time.Time
}

// entranceCaller and meterCaller are lease.EntranceClient and lease.MeterClient.
type entranceCaller interface {
	Report(ctx context.Context) (lease.Report, error)
	Grant(ctx context.Context, g lease.Grant) (lease.Report, error)
}

type meterCaller interface {
	Meter(ctx context.Context) (lease.Meter, error)
}

// leaseKeys is what the kernel's Deployment mounts.
type leaseKeys struct {
	own             lease.KeyPair
	entrance, meter lease.Certificate

	sum [sha256.Size]byte // of the four files, to tell two sets apart
}

// NoLeaseKeys stands in [PublicObservation.LeaseKeys] while the kernel has no
// usable set.
const NoLeaseKeys = "none"

// fingerprint names the last whole set, which is the one that a new Pod must
// know.
func (k *keyring) fingerprint() string {
	if k.last == nil {
		return NoLeaseKeys
	}
	return lease.Fingerprint(k.last.own.Certificate(), k.last.entrance, k.last.meter)
}

// keyring is what the kernel remembers of the sets it has read. `redeploy` makes
// new keys, and they arrive here before the running entrance is replaced. That
// one read its own keys when it started and never reads them again. Without this
// it would get no lease from that moment on, and when the command stopped there,
// the site would close.
//
// It is not in the checkpoint: a kernel that starts again knows only the set
// that lies there.
type keyring struct {
	last *leaseKeys         // the last whole set
	pods map[string]podKeys // by the Pod's UID
}

// podKeys are the sets that the two programs of a Pod answered to last. They
// differ when one of them has started again in between.
type podKeys struct{ entrance, meter *leaseKeys }

// read reads the set that lies there now. One that is remembered already stays
// the same one, also when somebody puts an earlier Secret back: sets are
// compared by their pointers.
func (k *keyring) read(dir string) error {
	set, err := readLeaseKeys(dir)
	if err != nil {
		return err
	}
	known := []*leaseKeys{k.last}
	for _, p := range k.pods {
		known = append(known, p.entrance, p.meter)
	}
	if i := slices.IndexFunc(known, func(old *leaseKeys) bool { return old != nil && old.sum == set.sum }); i >= 0 {
		set = known[i]
	}
	k.last = set
	return nil
}

// sets are those that a Pod may know, the likeliest first. A Pod that has never
// answered gets the last one alone: an older one may be known to somebody who
// should not have it.
func (k *keyring) sets(uid string) (all []*leaseKeys) {
	for _, set := range []*leaseKeys{k.pods[uid].entrance, k.pods[uid].meter, k.last} {
		if set != nil && !slices.Contains(all, set) {
			all = append(all, set)
		}
	}
	return all
}

const oldLeaseKeys = "TechnoCore cannot use the keys for the visitors' entrance that it has now, and goes on with the last ones. New keys need about a minute to arrive. If this stays, `farcast redeploy` makes new ones for all parts. A TechnoCore that starts again would have none, and the site would close"

var errNoLeaseKeys = errors.New("TechnoCore has no usable set of keys for the visitors' entrance, so it gives no new lease and the site closes by itself. New keys need about a minute to arrive. If this stays, `farcast redeploy` makes new ones for all parts")

// readLeaseKeys reads the keys again at every look, because `redeploy` replaces
// them under a running kernel. A pair that is half replaced is no pair.
//
// The entrance and its meter must have different certificates. With one for
// both, the entrance could answer as its own meter.
func readLeaseKeys(dir string) (*leaseKeys, error) {
	if dir == "" {
		dir = LeaseKeysDir
	}
	files := map[string][]byte{"tls.crt": nil, "tls.key": nil, "entrance.crt": nil, "meter.crt": nil}
	for name := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, errNoLeaseKeys
		}
		files[name] = raw
	}
	// The package reads one spelling of a certificate and no other, so equal
	// certificates are equal files.
	if bytes.Equal(files["entrance.crt"], files["meter.crt"]) {
		return nil, errNoLeaseKeys
	}
	k := leaseKeys{sum: sha256.Sum256(slices.Concat(files["tls.crt"], files["tls.key"], files["entrance.crt"], files["meter.crt"]))}
	var err error
	if k.own, err = lease.ParseKeyPair(files["tls.crt"], files["tls.key"]); err != nil {
		return nil, errNoLeaseKeys
	}
	if k.entrance, err = lease.ParseCertificate(files["entrance.crt"]); err != nil {
		return nil, errNoLeaseKeys
	}
	if k.meter, err = lease.ParseCertificate(files["meter.crt"]); err != nil {
		return nil, errNoLeaseKeys
	}
	return &k, nil
}

func dialLease(ip netip.Addr, k leaseKeys) (entranceCaller, meterCaller, error) {
	entranceAt, meterAt := leaseAddresses(ip)
	return dialLeaseAt(entranceAt, meterAt, k)
}

// leaseAddresses is where the two programs of one Pod answer.
func leaseAddresses(ip netip.Addr) (entranceAt, meterAt netip.AddrPort) {
	return netip.AddrPortFrom(ip, lease.LeasePort), netip.AddrPortFrom(ip, lease.MeterPort)
}

func dialLeaseAt(entranceAt, meterAt netip.AddrPort, k leaseKeys) (entranceCaller, meterCaller, error) {
	entrance, err := lease.NewEntranceClient(entranceAt, k.own, k.entrance)
	if err != nil {
		return nil, nil, errNoLeaseKeys
	}
	meter, err := lease.NewMeterClient(meterAt, k.own, k.meter)
	if err != nil {
		return nil, nil, errNoLeaseKeys
	}
	return entrance, meter, nil
}

// PublicObservation is the public side as the last look saw it: what `costs` and
// `world` read. It is absent while nothing was ever published.
type PublicObservation struct {
	// State is "open", "resting" or "closed", and empty while no route is
	// published. Reason says why it is closed, one of the StopReasonPublic
	// constants, and Since when it became so.
	State  string    `json:"state,omitempty"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// StopSentBytes and StopAllowedBytes are the two numbers after a stop
	// because of the meter: what one Pod sent, and what its leases allowed. The
	// first is as it was said and may be absurd.
	StopSentBytes    uint64 `json:"stop_sent_bytes,omitempty"`
	StopAllowedBytes uint64 `json:"stop_allowed_bytes,omitempty"`

	// Revision and Raised are what the kernel last read in the route record.
	// EntranceRevision is the lowest that a running entrance says it works with,
	// 0 while one has not read any or does not answer. One that is ending counts
	// until its time is over, because it still has visitors.
	Revision         int64  `json:"revision,omitempty"`
	Raised           int64  `json:"raised,omitempty"`
	EntranceRevision uint64 `json:"entrance_revision,omitempty"`

	// LeaseKeys is the [lease.Fingerprint] of the keys that the kernel works
	// with, or [NoLeaseKeys]. It is there while something is published. So where
	// it is missing beside an open route, the kernel is from before it was
	// written, and `farcast redeploy` cannot learn whether new keys have arrived.
	LeaseKeys string `json:"lease_keys,omitempty"`
	// OldKeysSince is since when a running entrance does not know those keys.
	// For some minutes that is how `farcast redeploy` replaces them. After that
	// the command did not end: the site is open and looks well, and closes when
	// the kernel starts again, because only the running one still has the keys
	// that the entrance knows.
	OldKeysSince time.Time `json:"old_keys_since,omitzero"`

	// The budget month and the day, both UTC, and what was charged to each.
	// MonthOver is the part of MonthUSD that was above the budget when it was
	// charged. It is in the instance's total and stops no application.
	BudgetUSD  float64 `json:"month_budget,omitempty"`
	Month      string  `json:"month,omitempty"`
	MonthUSD   float64 `json:"month_spent,omitempty"`
	MonthOver  float64 `json:"month_over,omitempty"`
	MonthBytes uint64  `json:"month_bytes,omitempty"`
	Day        string  `json:"day,omitempty"`
	DayUSD     float64 `json:"day_spent,omitempty"`

	// Connections and Refused are visitors' connections that the running
	// entrances accepted and turned away, each since it started. They are only
	// shown. Nothing checks them, so they may be any number.
	Connections uint64 `json:"connections,omitempty"`
	Refused     uint64 `json:"connections_refused,omitempty"`

	// Pods is how many Pods of the entrance run, and Leased how many of them
	// may send now. Meter is "answers" or "silent", and empty while there is
	// nobody to ask.
	Pods          int     `json:"pods,omitempty"`
	Leased        int     `json:"pods_with_lease,omitempty"`
	Meter         string  `json:"meter,omitempty"`
	SilentSeconds float64 `json:"silent_seconds,omitempty"`

	// Problems says in whole sentences why there is no new lease, or why nobody
	// is served although the site is open. No hostname and nothing that another
	// program answered is ever in them.
	Problems []string `json:"problems,omitempty"`
}

// publicLook is one look at the public side.
type publicLook struct {
	*PublicLedger
	side *PublicSide
	at   time.Time
	now  func() time.Time
	// elapsed is the time since the last look, and 0 when the kernel was away.
	elapsed time.Duration

	record  *routes.Document // nil when there is none, or none that can be read
	keys    *keyring
	pods    []*entrancePod // by UID
	changed bool           // the checkpoint must carry this soon

	// was is what the look before published. `farcast publish` waits for the two
	// revisions in it and `farcast redeploy` for the keys, so a change of one of
	// them is written down at once.
	was PublicObservation

	leaseKeys    string    // PublicObservation's
	oldKeysSince time.Time // PublicObservation's

	problems []string
}

// entrancePod is one running Pod of the entrance, at one look.
type entrancePod struct {
	kube.Pod
	book *PublicPod

	ways     []way          // how to call it, by the sets of keys that it may know
	knows    podKeys        // those that its programs answered to at this look
	entrance entranceCaller // the one that answered, or the last one tried

	report    lease.Report
	reportErr error
	count     lease.Meter
	countErr  error

	reported, metered bool   // the two answers are usable
	wrong             *claim // a number that cannot be true
	silent            bool   // its meter did not answer, and that is not the kernel's own doing
}

// way is a Pod's two programs, called with one set of keys.
type way struct {
	keys     *leaseKeys
	entrance entranceCaller
	meter    meterCaller
}

// stranger is a call that one of the two sides ended because it does not know
// the other's certificate.
func stranger(err error) bool {
	return errors.Is(err, lease.ErrCertificate) || errors.Is(err, lease.ErrOwnCertificate)
}

// ending is a Pod on its way out. It is asked until it is gone, and gets no new
// lease.
func (p *entrancePod) ending() bool { return p.Metadata.DeletionTimestamp != nil }

// overdue is a Pod that is still listed after the time it had to stop, which is
// what DeletionTimestamp says. Its machine is gone: on one that works, Kubernetes
// would have ended it, and nothing inside a Pod can change that.
func (p *entrancePod) overdue(now time.Time) bool {
	return p.ending() && !now.Before(*p.Metadata.DeletionTimestamp)
}

// lookAtPublic asks and settles: every byte the Pods sent since the last look is
// charged when it returns. It runs after the Deployments were listed, and that
// order matters. `farcast publish budget` first raises the number in the record
// and only later starts the entrance, so an entrance that this look saw running
// had its number raised before the record is read here, and is not stopped again.
// It starts the entrance only once the kernel has published that number, because
// a look that is under way could otherwise still stop it on the older one.
//
// seen says that farcast-system was listed, and pods is what was in it.
func (r *Reconciler) lookAtPublic(ctx context.Context, rep *Report, pods []kube.Pod, seen bool) *publicLook {
	if r.Public == nil {
		return nil
	}
	l := &publicLook{side: r.Public, at: rep.At, now: r.Public.clock}
	if r.Observed.Public != nil {
		l.was = *r.Observed.Public
	}
	if l.now == nil {
		began := time.Now()
		l.now = func() time.Time { return l.at.Add(time.Since(began)) }
	}
	if gap := rep.At.Sub(rep.Since); !rep.Since.IsZero() && gap > 0 && gap <= awayAfter {
		l.elapsed = gap
	}
	readable := l.readRecord(ctx)
	rep.recordUnread = !readable

	running, held := l.entrances(pods)
	if r.public == nil {
		if len(running) == 0 && l.record == nil {
			return l // nothing was ever published, as far as this kernel knows
		}
		r.public = new(PublicLedger)
	}
	l.PublicLedger = r.public
	if l.roll(rep.At) {
		l.changed = true
		l.problem("the budget for public traffic was on a day that has not come yet, so the clock of TechnoCore's machine was wrong before or is wrong now. TechnoCore goes on with today's date and kept every amount of this budget. If that day was in another month, look at `farcast costs`: the cost limit itself may count nothing until that month begins")
	}
	if readable {
		l.takeRecord()
	}

	l.keys = &r.keys
	if l.Published || len(running) > 0 {
		if err := l.keys.read(l.side.Keys); err != nil && l.keys.last == nil {
			l.problem(err.Error())
		} else if err != nil {
			l.problem(oldLeaseKeys)
		}
		l.leaseKeys = l.keys.fingerprint()
	}
	l.oldKeysSince = l.was.OldKeysSince
	switch {
	case seen:
		l.open(running)
		l.ask(ctx)
		l.remember(held)
		spent := l.settle()
		spent.add(l.settleGone(held))
		r.Ledger.AccrueTraffic(rep.At, spent.covered, spent.above)
	case l.Published || len(l.Pods) > 0:
		l.problem("TechnoCore could not list the Pods in farcast-system, so it cannot see the visitors' entrance and gives no new lease")
	}
	return l
}

func (l *publicLook) problem(s string) { l.problems = append(l.problems, s) }

// readRecord reads the route record, and reports whether it now knows what is
// published, which may be nothing.
//
// The reasons are fixed texts. A record's own error may quote a hostname, and
// what is written here ends in a checkpoint and in a log.
func (l *publicLook) readRecord(ctx context.Context) (readable bool) {
	const noLease = ". TechnoCore gives no new lease until it can"
	if l.side.Records == nil {
		l.problem("TechnoCore was not told where to read the route record" + noLease)
		return false
	}
	cm, err := l.side.Records.GetConfigMap(ctx, routes.Namespace, routes.ConfigMapName)
	switch {
	case errors.Is(err, kube.ErrNotFound):
		return true
	case errors.Is(err, kube.ErrForbidden):
		l.problem("TechnoCore has no right to read the route record (farcast-system/farcast-routes)" + noLease + ". `farcast kernel deploy` gives it the right")
		return false
	case err != nil:
		l.problem("TechnoCore could not read the route record (farcast-system/farcast-routes)" + noLease)
		return false
	}
	record, err := routes.Parse([]byte(cm.Data[routes.Key]))
	if err != nil {
		var version *routes.VersionError
		var later *routes.LaterError
		if errors.As(err, &version) || errors.As(err, &later) {
			l.problem("the route record (farcast-system/farcast-routes) was written by a newer farcast than this kernel" + noLease + " read it. `farcast kernel deploy` from that farcast brings the kernel up to it")
		} else {
			l.problem("the route record (farcast-system/farcast-routes) is damaged" + noLease + " read it. `farcast publish check` says what is wrong with it")
		}
		return false
	}
	if !record.EverPublished() {
		return true // the empty record says what no record says
	}
	l.record = record
	return true
}

// takeRecord keeps what later looks need when they cannot read the record.
func (l *publicLook) takeRecord() {
	l.Published = l.record != nil && len(l.record.Routes) > 0
	if l.record == nil {
		// There is a ledger only since a record was seen or an entrance ran, and
		// farcast takes no record away: after the last `publish rm` it is still
		// there, with no route in it.
		l.problem(lostRecord)
		return
	}
	l.Revision = l.record.Revision
	l.BudgetUSD = float64(l.record.Budget.MonthlyUSDCents) / 100
	if l.PublishedSince == "" || l.record.Since < l.PublishedSince {
		l.PublishedSince = l.record.Since
	}
}

const lostRecord = "the route record (farcast-system/farcast-routes) is empty or gone, and yet something was public on this instance. So somebody deleted it, nobody can say what was public, and visitors cannot come in. `farcast publish rm <instance> --everything` clears the rest away and writes a new record"

// entrances picks the Pods of the visitors' entrance out of farcast-system:
// those that run, by UID, and the UIDs of all that may run now or later. A Pod
// that has ended is in neither: it sends nothing more, so it counts as gone.
func (l *publicLook) entrances(pods []kube.Pod) (running []*entrancePod, held map[string]bool) {
	held = map[string]bool{}
	for _, p := range pods {
		if p.Metadata.Labels["app.kubernetes.io/name"] != EntranceName || p.Metadata.UID == "" || held[p.Metadata.UID] {
			continue
		}
		switch p.Status.Phase {
		case kube.PodSucceeded, kube.PodFailed:
			continue
		case kube.PodRunning:
			running = append(running, &entrancePod{Pod: p})
		}
		held[p.Metadata.UID] = true
	}
	slices.SortFunc(running, func(a, b *entrancePod) int { return cmp.Compare(a.Metadata.UID, b.Metadata.UID) })
	return running, held
}

// open finds or begins the book of every running Pod, and prepares the calls.
func (l *publicLook) open(running []*entrancePod) {
	l.pods = running
	for i, p := range running {
		if p.book = l.pod(p.Metadata.UID); p.book == nil {
			p.book = &PublicPod{UID: p.Metadata.UID}
			l.Pods = append(l.Pods, p.book)
		}
		p.book.Gone = time.Time{}
		sets := l.keys.sets(p.Metadata.UID)
		if len(sets) == 0 {
			continue
		}
		if i >= maxEntrances {
			p.silent = true
			l.problem(fmt.Sprintf("Pod %s is one more than the %d Pods of the visitors' entrance that TechnoCore asks at a time, so it gets no lease. `farcast ps <instance> --all` lists them", p.Metadata.Name, maxEntrances))
			continue
		}
		ip, ok := podAddress(p.Status.PodIP)
		if !ok {
			p.silent = true
			l.problem(fmt.Sprintf("Pod %s has no address that TechnoCore can call, so it gets no new lease", p.Metadata.Name))
			continue
		}
		dial := l.side.dial
		if dial == nil {
			dial = dialLease
		}
		for _, set := range sets {
			entrance, meter, err := dial(ip, *set)
			if err != nil {
				l.problem(err.Error())
				continue
			}
			p.ways = append(p.ways, way{set, entrance, meter})
		}
	}
	slices.SortFunc(l.Pods, func(a, b *PublicPod) int { return cmp.Compare(a.UID, b.UID) })
}

// podAddress accepts a plain IP address that can be a Pod's, and nothing else.
func podAddress(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(s)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	ip = ip.Unmap()
	return ip, ip.IsGlobalUnicast()
}

// ask puts the two questions to every Pod at the same time. The lease package
// ends each call after 5 seconds, and a Pod has at most three sets, so this
// needs 15 seconds at most. A program that does not know the keys says so
// at once, and is asked again with the next set.
func (l *publicLook) ask(ctx context.Context) {
	var calls sync.WaitGroup
	asked := l.now()
	for _, p := range l.pods {
		if len(p.ways) == 0 {
			continue
		}
		calls.Go(func() {
			for _, w := range p.ways {
				p.entrance = w.entrance
				if p.report, p.reportErr = w.entrance.Report(ctx); p.reportErr == nil {
					p.knows.entrance = w.keys
				}
				if !stranger(p.reportErr) {
					return
				}
			}
		})
		calls.Go(func() {
			for _, w := range p.ways {
				if p.count, p.countErr = w.meter.Meter(ctx); p.countErr == nil {
					p.knows.meter = w.keys
				}
				if !stranger(p.countErr) {
					return
				}
			}
		})
	}
	calls.Wait()
	answered := l.now()

	month := time.Date(l.at.Year(), l.at.Month(), 1, 0, 0, 0, 0, time.UTC)
	for _, p := range l.pods {
		if p.entrance == nil {
			continue
		}
		a := answers{asked: asked, answered: answered, started: l.at, born: l.at}
		if p.Status.StartTime != nil {
			// The meter of a Pod without a book also counted what the Pod sent in
			// earlier months. It is believed only up to what a machine can send
			// since this month began.
			a.started = *p.Status.StartTime
			a.born = later(a.started, month)
		}
		if l.record != nil {
			a.lease = atSpeed(l.speed(), leaseFor)
		}
		if p.reportErr == nil {
			a.report = &p.report
		}
		if p.countErr == nil {
			a.meter = &p.count
		}
		p.reported, p.metered, p.wrong = p.book.settle(a)
		p.silent = !p.metered && !errors.Is(p.countErr, context.Canceled)
		l.explain(p)
	}
}

// remember keeps which keys the programs of each Pod know, for as long as the
// Pod is there.
func (l *publicLook) remember(held map[string]bool) {
	known := map[string]podKeys{}
	l.oldKeysSince = time.Time{}
	for uid, was := range l.keys.pods {
		if held[uid] {
			known[uid] = was
		}
	}
	for _, p := range l.pods {
		is := known[p.Metadata.UID]
		is.entrance, is.meter = cmp.Or(p.knows.entrance, is.entrance), cmp.Or(p.knows.meter, is.meter)
		switch p.keysAre(is, l.keys.last) {
		case keysNewest:
			p.book.OldKeysSince = time.Time{}
		case keysOld:
			p.book.OldKeysSince = cmp.Or(p.book.OldKeysSince, l.at)
		}
		if since := p.book.OldKeysSince; !p.ending() && !since.IsZero() && (l.oldKeysSince.IsZero() || since.Before(l.oldKeysSince)) {
			l.oldKeysSince = since
		}
		if is == (podKeys{}) {
			continue
		}
		known[p.Metadata.UID] = is
		if !p.ending() && (p.knows.entrance != nil && p.knows.entrance != l.keys.last || p.knows.meter != nil && p.knows.meter != l.keys.last) {
			l.problem(fmt.Sprintf("Pod %s still has the keys from before the last `farcast redeploy`, and TechnoCore goes on with them for this Pod alone. If this stays for more than ten minutes, that command did not end: run it again", p.Metadata.Name))
		}
	}
	l.keys.pods = known
}

// keysSeen is what a look learned about the keys that a Pod knows.
type keysSeen int

const (
	keysUnsaid keysSeen = iota // it does not answer, so what was known before still holds
	keysNewest
	keysOld
)

// keysAre compares what the two programs of a Pod know with the newest set. One
// that no set fits is a stranger, and has the newest one as little as one that
// answers to an older set.
func (p *entrancePod) keysAre(known podKeys, newest *leaseKeys) keysSeen {
	switch {
	case newest == nil:
		return keysUnsaid
	case known.entrance != nil && known.entrance != newest, known.meter != nil && known.meter != newest,
		stranger(p.reportErr), stranger(p.countErr):
		return keysOld
	case known.entrance == nil, known.meter == nil:
		return keysUnsaid
	}
	return keysNewest
}

// speed is the site's, in Mbps, from the route record that this look has read.
func (l *publicLook) speed() uint64 {
	return uint64(min(max(l.record.Speed.TotalMbps, 1), lease.MaxSpeedMbps))
}

// atSpeed is how many bytes fit into that time.
func atSpeed(mbps uint64, in time.Duration) uint64 {
	return mbps * 1_000_000 / 8 * uint64(in/time.Second)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// explain says why a Pod gets no new lease. The lease package's errors are fixed
// texts, and nothing an answer held is in them.
func (l *publicLook) explain(p *entrancePod) {
	if p.ending() {
		return // its programs stop one after the other, which is as it should be
	}
	const until = ". Until it answers again, this Pod gets no new lease"
	switch {
	case p.reportErr != nil:
		l.problem(fmt.Sprintf("Pod %s: %v%s", p.Metadata.Name, p.reportErr, until))
	case !p.reported:
		l.problem(fmt.Sprintf("Pod %s: the visitors' entrance reported less than before although it had not restarted, so TechnoCore ignored the report%s", p.Metadata.Name, until))
	}
	switch {
	case p.countErr != nil:
		l.problem(fmt.Sprintf("Pod %s: %v%s", p.Metadata.Name, p.countErr, until))
	case !p.metered:
		l.problem(fmt.Sprintf("Pod %s: the separate meter reported less than before although the Pod had not restarted, so TechnoCore ignored it%s", p.Metadata.Name, until))
	}
}

// settle charges what the running Pods sent, and counts the time their meters
// were silent.
func (l *publicLook) settle() (spent spending) {
	for _, p := range l.pods {
		spent.add(l.charge(p.book, p.book.total()))
		if p.overdue(l.at) {
			// It does not run, so its silence says nothing. Counting it would close
			// a site whose new Pod answers, and close it again after every
			// `farcast publish budget`. What it may have sent is charged when it
			// goes.
			p.silent = false
		}
		if !p.silent {
			continue
		}
		silent := l.elapsed
		if born := p.Status.StartTime; born != nil {
			silent = min(silent, max(0, l.at.Sub(*born)))
		}
		l.SilentSeconds += silent.Seconds()
	}
	return spent
}

// settleGone charges a Pod that is no longer there for all it may have sent,
// because nobody can ask it any more. Its book stays for a while: when it was
// only thought to be gone, it is charged for what comes on top and no more.
func (l *publicLook) settleGone(held map[string]bool) (spent spending) {
	var gone []*PublicPod
	for _, b := range l.Pods {
		if held[b.UID] {
			continue
		}
		if b.Gone.IsZero() {
			spent.add(l.charge(b, b.possible()))
			b.Gone = l.at
		}
		gone = append(gone, b)
	}
	slices.SortFunc(gone, func(a, b *PublicPod) int { return b.Gone.Compare(a.Gone) })
	drop := map[string]bool{}
	for i, b := range gone {
		drop[b.UID] = i >= maxGoneKept || l.at.Sub(b.Gone) >= goneKept
	}
	l.Pods = slices.DeleteFunc(l.Pods, func(b *PublicPod) bool { return drop[b.UID] })
	return spent
}

// decide sets the state of the site for this look. It needs the whole total of
// the instance, so it runs after everything is metered.
func (l *publicLook) decide(level cost.Level) {
	if l.record != nil {
		// Only the operator opens a closed site, by raising the number. One that
		// comes while the site cannot open is used up all the same: otherwise an
		// old one could open the site by itself when the month turns.
		if raised := l.record.Budget.Raised; raised != l.Raised {
			if raised > l.Raised && l.closed() && l.BudgetUSD > l.MonthUSD && !level.ClosesPublic() {
				l.reopen(l.at)
			}
			l.Raised, l.changed = raised, true
		}
	}

	switch wrong := l.wrong(); {
	case wrong != nil:
		l.closeFor(*wrong)
	case l.closed():
	case l.SilentSeconds >= silentLimit.Seconds():
		l.close(StopReasonPublicMeterSilent)
	case l.Published && level.ClosesPublic():
		l.close(StopReasonPublicLimit)
	case l.Published && l.monthLeft() < leastAllowance:
		l.close(StopReasonPublicBudget)
	case !l.Published:
		l.become("")
	case l.dayLeft() < leastAllowance:
		l.become(lease.Resting)
	default:
		l.become(lease.Open)
	}
}

// wrong is the first reason to stop the entrance because of what it sent.
func (l *publicLook) wrong() *claim {
	for _, p := range l.pods {
		if p.wrong != nil && !p.forgiven() {
			return p.wrong
		}
		if c := p.book.overspent(); c != nil {
			return c
		}
	}
	return nil
}

// forgiven is a Pod that ends, from before the operator last opened the site.
// What it claims is no reason to close again: the operator has dealt with it.
func (p *entrancePod) forgiven() bool { return p.book.Forgiven && p.ending() }

// closeFor closes the site because of a number that is false or too high. This
// reason replaces any other: somebody may have taken the entrance over, and the
// operator has to hear it.
func (l *publicLook) closeFor(c claim) {
	if l.Reason != StopReasonPublicMeter {
		l.close(StopReasonPublicMeter)
		l.StopSent, l.StopAllowed = c.sent, c.allowed
	}
}

func (l *publicLook) close(reason string) {
	l.changed = l.set(lease.Closed, reason, l.at) || l.changed
}

func (l *publicLook) become(state lease.State) {
	l.changed = l.set(state, "", l.at) || l.changed
}

// sending is a grant on its way, with the book as it was before, and the report
// that answers it.
type sending struct {
	pod    *entrancePod
	grant  lease.Grant
	before PublicPod
	report lease.Report
	err    error
}

// grant works out the new leases, has them written down, and sends them, in this
// order. It returns after every call has ended.
//
// A grant whose call failed stays in the book as given: the entrance may have
// taken it, and only the answer is lost.
func (l *publicLook) grant(ctx context.Context, save func(context.Context) error) {
	planned := l.now()
	var out []*sending
	for _, p := range l.pods {
		if !p.reported {
			continue
		}
		g, size, due := l.next(p, planned)
		if !due {
			continue
		}
		s := &sending{pod: p, grant: g, before: *p.book}
		p.book.grant(g, size, planned, g.LiveUntil(planned.Add(savingTime)))
		out = append(out, s)
	}
	if len(out) == 0 {
		return
	}

	if err := save(ctx); err != nil {
		for _, s := range out {
			*s.pod.book = s.before
		}
		l.problem("TechnoCore could not write its checkpoint, so it gave no new lease: what it allows must be written down first. It tries again at its next look")
		return
	}
	l.changed = false
	if l.now().Sub(planned) > savingTime {
		l.problem("writing the checkpoint took so long that TechnoCore did not send the new lease. It tries again at its next look")
		return
	}

	var calls sync.WaitGroup
	asked := l.now()
	for _, s := range out {
		calls.Go(func() { s.report, s.err = s.pod.entrance.Grant(ctx, s.grant) })
	}
	calls.Wait()
	for _, s := range out {
		var failed *lease.CallError
		switch {
		case s.err == nil:
			// The entrance works with this grant now, so a higher total from before
			// is over at this moment. If its Pod is gone at the next look, it is
			// not charged for that one.
			b := s.pod.book
			if s.report.Boot != b.Boot || s.report.GrantNumber != s.grant.Number || !s.report.Follows(b.lastReport()) {
				continue // the next look asks again
			}
			if wrong := b.entranceSaid(s.report, asked); wrong != nil && !s.pod.forgiven() {
				l.closeFor(*wrong)
			}
		case errors.As(s.err, &failed):
			l.problem(fmt.Sprintf("Pod %s: %v. TechnoCore counts the lease it had just sent as given, and sends the next one at its next look", s.pod.Metadata.Name, failed))
		default:
			// The lease was refused before it left. That is this kernel's own
			// mistake and no reason to stop anybody.
			l.problem(fmt.Sprintf("Pod %s: TechnoCore made a lease that it may not send: %v. It tries again at its next look", s.pod.Metadata.Name, s.err))
		}
	}
}

// next is the grant a Pod gets at this look, if it gets one, and how many bytes
// in it are new.
func (l *publicLook) next(p *entrancePod, now time.Time) (g lease.Grant, size uint64, due bool) {
	b := p.book
	g = p.report.NextGrant()
	g.Number = b.nextNumber(p.report)

	if l.State != lease.Open {
		// The site closes now and not when the lease runs out.
		g.State = lease.Closed
		if l.State == lease.Resting {
			g.State = lease.Resting
		}
		return g, 0, b.live(now) && g.Number != 0
	}
	if p.ending() {
		return l.last(p, g, now)
	}
	if l.record == nil || !l.Published || !p.metered {
		return g, 0, false
	}

	speed := l.speed()
	size = min(atSpeed(speed, leaseFor), l.room(b))
	if size < leastAllowance {
		// The day and the month have more than that left, or the site would not be
		// open.
		l.problem(fmt.Sprintf("Pod %s gets no new lease yet: what is left of the budget for today or for this month is held for another Pod of the visitors' entrance, or for an earlier start of this one, that may still send it or may have sent it. TechnoCore tries again at every look", p.Metadata.Name))
		return g, 0, false
	}
	g.State, g.SpeedMbps, g.ValidForSeconds = lease.Open, speed, uint64(leaseFor/time.Second)
	g.Allowed = plus(p.report.Taken, size)
	switch {
	case b.Number == 0, p.report.GrantNumber < b.Number: // none yet, or the last one did not arrive
		due = true
	case b.Speed != speed, now.Sub(b.Granted) > leaseFor/2:
		due = true
	case now.Before(b.Granted): // by a clock that was ahead: nobody knows when that was
		due = true
	case less(b.Total, b.Taken) < b.Size/2:
		due = g.Allowed > b.Total // otherwise it would change nothing
	}
	return g, size, due
}

// last is the lower grant for a Pod that is about to end. A Pod that is gone is
// charged for all that was still allowed to it, and until then no other Pod can
// have that. So it keeps enough for a minute, for the answers it has begun, and
// no longer than it had: this is no new lease.
//
// It is sent once. After it nothing is left to lower, unless it did not arrive.
// After a grant that said resting or closed there is nothing to lower either:
// the book has no speed then, and without the route record nobody knows one.
func (l *publicLook) last(p *entrancePod, g lease.Grant, now time.Time) (lease.Grant, uint64, bool) {
	b := p.book
	speed := b.Speed
	if l.record != nil {
		speed = l.speed()
	}
	size := atSpeed(speed, lastFor)
	left := min(b.Until.Sub(now)-savingTime-2*lease.Timeout, leaseFor) / time.Second
	if speed == 0 || p.overdue(now) || !b.live(now) || left <= 0 || size >= less(b.High, p.report.Taken) {
		return g, 0, false
	}
	g.State, g.SpeedMbps, g.ValidForSeconds = lease.Open, speed, uint64(left)
	g.Allowed = plus(p.report.Taken, size)
	return g, size, true
}

// room is how much one Pod may be allowed: what is left of the day and of the
// month, less everything that may still be sent under leases already given. Its
// own unused lease does not count, because the new one takes its place.
func (l *publicLook) room(b *PublicPod) uint64 {
	var others uint64
	for _, o := range l.Pods {
		owed := o.owed()
		if o == b {
			owed = less(owed, less(b.High, b.Taken))
		}
		others = plus(others, owed)
	}
	return less(min(l.dayLeft(), l.monthLeft()), others)
}

// observation is what the look publishes.
func (l *publicLook) observation() *PublicObservation {
	if l.PublicLedger == nil {
		if len(l.problems) == 0 {
			return nil
		}
		return &PublicObservation{Problems: l.problems}
	}
	o := &PublicObservation{
		State: string(l.State), Reason: l.Reason, Since: l.Since,
		StopSentBytes: l.StopSent, StopAllowedBytes: l.StopAllowed,
		Revision: l.Revision, Raised: l.Raised,
		LeaseKeys: l.leaseKeys, OldKeysSince: l.oldKeysSince,
		BudgetUSD: l.BudgetUSD, Month: l.Month, MonthUSD: l.MonthUSD, MonthOver: l.MonthOver, MonthBytes: l.MonthBytes,
		Day: l.Day, DayUSD: l.DayUSD,
		Pods: len(l.pods), SilentSeconds: l.SilentSeconds,
		Problems: l.problems,
	}
	first := true
	for _, p := range l.pods {
		if p.book.live(l.at) {
			o.Leased++
		}
		if p.silent {
			o.Meter = "silent"
		} else if p.metered && o.Meter == "" {
			o.Meter = "answers"
		}
		var revision uint64
		if p.reported {
			revision = p.report.Revision
			o.Connections, o.Refused = plus(o.Connections, p.report.Connections), plus(o.Refused, p.report.Refused)
		}
		if p.overdue(l.at) {
			continue
		}
		if first || revision < o.EntranceRevision {
			o.EntranceRevision, first = revision, false
		}
	}
	return o
}

// finishPublic is the second half of the look, after the instance is metered:
// decide, write down, grant. What it changed is in rep and in Observed.
func (r *Reconciler) finishPublic(ctx context.Context, rep *Report, l *publicLook) {
	if l == nil {
		return
	}
	publish := func() {
		rep.Public = l.observation()
		r.Observed.Public = rep.Public
	}
	if l.PublicLedger != nil {
		l.decide(rep.Assessment.Level)
		r.explainEntrance(*rep, l)
		if is := l.observation(); is.Revision != l.was.Revision || is.EntranceRevision != l.was.EntranceRevision || is.LeaseKeys != l.was.LeaseKeys {
			l.changed = true
		}
		l.grant(ctx, func(ctx context.Context) error {
			publish()
			if l.side.Save == nil {
				return errors.New("kernel: nothing to write the checkpoint with")
			}
			return l.side.Save(ctx)
		})
	}
	publish()
	rep.PublicChanged = l.changed
}

// lookEvery is the time between two looks: the operator's interval, and no more
// than 30 seconds while something is published.
func (r *Reconciler) lookEvery() time.Duration {
	d := r.Interval
	if d <= 0 {
		d = DefaultInterval
	}
	if r.Public != nil && r.public != nil && (r.public.Published || slices.ContainsFunc(r.public.Pods, func(p *PublicPod) bool { return p.Gone.IsZero() })) {
		d = min(d, publicInterval)
	}
	return d
}
