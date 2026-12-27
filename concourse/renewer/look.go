package renewer

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/concourse/sitecert"
	"github.com/sofmon/farcast/technocore/kube"
)

// look is one look at everything.
type look struct {
	*Renewer
	began time.Time

	// stop is done when the program has to end, work a little later, and
	// cluster, which is for reading and writing there, at the very last.
	stop, work, cluster context.Context

	record    *routes.Document
	account   order.Account // its Key is nil when it is not the record's account
	at        authority.Authority
	authority Authority

	status  *certstatus.Document
	version string
	blind   bool   // the status record cannot be read
	lost    bool   // it was damaged or empty
	before  string // what it said when it was read or written last
	looked  time.Time

	places []*place
	asked  bool  // whether the authority is there
	way    error // why it is not
	over   bool  // no other order is begun
	stuck  bool  // and that is because the status record cannot be written
}

// place is an application with the hostnames that lead to it. There are none
// when it is not published any more.
type place struct {
	namespace, application string
	hostnames              []string

	box  *box // nil when the Secret cannot be read, or not be written
	gone bool // there is no Secret
	held map[string]*held
	past []string // hostnames that it had before
}

// topic is where the log keeps what it said about an application.
func (p *place) topic(doing string) string { return doing + " " + p.namespace + "/" + p.application }

// Look does everything once that is due. It never fails: what goes wrong is in
// the status record or in the log, and the next look tries again.
func (r *Renewer) Look(ctx context.Context) {
	if r.waiting == nil {
		r.waiting, r.heard = map[string]*obtained{}, map[string]time.Time{}
		r.refused, r.old = map[string]refusal{}, map[string]old{}
		r.marked = map[string]mark{}
	}
	cluster, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	work, endWork := context.WithCancel(cluster)
	defer endWork()
	defer context.AfterFunc(ctx, func() {
		for _, then := range []struct {
			within time.Duration
			end    func()
		}{{lastWords, endWork}, {lastWrite, end}} {
			select {
			case <-time.After(then.within):
				then.end()
			case <-cluster.Done():
				return
			}
		}
	})()

	l := &look{Renewer: r, began: time.Now(), stop: ctx, work: work, cluster: cluster}
	if !l.begin() {
		return
	}
	for _, p := range l.places {
		l.tidy(p)
	}
	for _, p := range l.places {
		l.revoke(p)
	}
	// Each write from here on says what is true now, also in the middle of the
	// orders.
	for _, p := range l.places {
		for _, name := range p.hostnames {
			l.describe(p, l.entry(name))
		}
	}
	l.applications()
	if l.blind {
		return // what cannot be written down is not done
	}
	l.hostnames()
	l.finish()
}

// begin reads what a look needs. Without the route record it does nothing at
// all, and the status record then shows an old time.
func (l *look) begin() bool {
	record, err := l.Record()
	l.tell("record", "the route record cannot be read, and no certificate is ordered until it can", err)
	if err != nil {
		return false
	}
	l.record = record
	if record.ACMEAccount != "" {
		// The record's reader has checked it.
		if l.at, err = authority.ByAccount(record.ACMEAccount); err != nil {
			l.tell("authority", "the route record names an account at an authority that this version does not know", err)
			return false
		}
		if a, err := l.Account(); err == nil && a.Address == record.ACMEAccount {
			l.account = a
			l.authority = l.Connect(l.at, a)
		}
	}
	l.readStatus()

	// Everything that has changed since the last look is a reason to try again.
	d := l.status
	for i := range d.Hostnames {
		h := &d.Hostnames[i]
		if h.State != certstatus.Ordering {
			continue
		}
		if m, ok := l.marked[h.Hostname]; ok && m.day == h.Day && m.orders == h.Orders {
			*h = m.now // only the record had not heard of it
		} else {
			// The program ended in the middle of an order. What ended it may do
			// so again.
			failed(h, &order.Error{Problem: certstatus.TooSlow})
		}
	}
	if now := (edition{record.Revision, record.Rekey, record.ACMEAccount}); l.seen != now {
		l.seen = now
		clear(l.refused)
	}
	if d.Account != record.ACMEAccount {
		// Until now both DNS records had to name another one.
		d.Account, l.alone = record.ACMEAccount, time.Time{}
		for i := range d.Hostnames {
			h := &d.Hostnames[i]
			h.Right, h.Failures, h.Failed = certstatus.Time{}, 0, ""
		}
	}
	if d.Revision != record.Revision {
		d.Revision = record.Revision
		for i := range d.Hostnames {
			d.Hostnames[i].Pause = certstatus.Time{}
		}
		clear(l.heard)
	}
	if d.Rekey < record.Rekey {
		d.Rekey = record.Rekey
		for i := range d.Hostnames {
			d.Hostnames[i].Failures, d.Hostnames[i].Failed = 0, ""
		}
	}
	d.Orders = slices.DeleteFunc(slices.Clone(d.Orders), func(t certstatus.Time) bool {
		return time.Since(t.Time) >= time.Hour
	})
	l.findPlaces()
	l.openHostnames()
	return true
}

func (l *look) readStatus() {
	l.status = &certstatus.Document{Version: certstatus.Version}
	cm, err := l.Cluster.GetConfigMap(l.cluster, routes.Namespace, routes.CertificatesConfigMap)
	l.tell("status read", "the renewer's own record cannot be read, and no certificate is ordered until it can", err)
	if err != nil {
		// A leaked key goes away all the same.
		l.blind = true
		return
	}
	l.version = cm.Metadata.ResourceVersion
	d, err := certstatus.Parse([]byte(cm.Data[certstatus.Key]))
	if err != nil {
		err = errInside
		l.lost = true
	} else {
		l.status = d
	}
	l.tell("status damaged", "the renewer's own record is damaged and is made again. Each hostname gets one order today, and applications that were closed before may be forgotten", err)
	l.before, l.looked = said(*l.status), l.status.Looked.Time
}

// findPlaces lists the applications to look after. Those that the last look
// knew are among them, also when they are not published any more: something in
// them may still have to be revoked.
func (l *look) findPlaces() {
	find := func(namespace, application string) *place {
		for _, p := range l.places {
			if p.namespace == namespace && p.application == application {
				return p
			}
		}
		p := &place{namespace: namespace, application: application, held: map[string]*held{}}
		l.places = append(l.places, p)
		return p
	}
	for _, route := range l.record.Routes {
		for _, path := range route.Paths {
			if p := find(path.Namespace, path.Application); !slices.Contains(p.hostnames, route.Hostname) {
				p.hostnames = append(p.hostnames, route.Hostname)
			}
		}
	}
	for _, a := range slices.Concat(l.status.Applications, l.known) {
		find(a.Namespace, a.Application)
	}
}

// openHostnames gives every open hostname its entry. Of the others only those
// with an order today stay, so that a hostname that is closed and opened again
// does not get more orders.
func (l *look) openHostnames() {
	open := map[string]*place{}
	for _, p := range l.places {
		for _, name := range p.hostnames {
			open[name] = p
		}
	}
	var kept, closed []certstatus.Hostname
	for _, h := range l.status.Hostnames {
		p := open[h.Hostname]
		switch {
		case p != nil && h.Namespace == p.namespace && h.Application == p.application:
			delete(open, h.Hostname)
			kept = append(kept, h)
		case p != nil:
			// What was true at another application says nothing about this one.
			delete(open, h.Hostname)
			kept = append(kept, certstatus.Hostname{
				Hostname: h.Hostname, State: certstatus.WaitingForDNS, Namespace: p.namespace, Application: p.application,
				CAA: h.CAA, TXT: h.TXT, Right: h.Right,
				Failures: h.Failures, Failed: h.Failed, Pause: h.Pause, Day: h.Day, Orders: h.Orders,
			})
		case h.Day == today() && h.Orders > 0:
			closed = append(closed, certstatus.Hostname{Hostname: h.Hostname, State: certstatus.WasClosed, Day: h.Day, Orders: h.Orders})
		}
	}
	for name, p := range open {
		h := certstatus.Hostname{Hostname: name, State: certstatus.WaitingForDNS, Namespace: p.namespace, Application: p.application}
		if l.lost {
			h.Day, h.Orders = today(), mostADay-1 // there may have been many
		}
		kept = append(kept, h)
	}
	l.status.Hostnames = append(kept, closed[:min(len(closed), certstatus.MaxHostnames-len(kept))]...)
}

// entry is what the status record says about an open hostname, to be changed.
func (l *look) entry(hostname string) *certstatus.Hostname {
	i := slices.IndexFunc(l.status.Hostnames, func(h certstatus.Hostname) bool { return h.Hostname == hostname })
	return &l.status.Hostnames[i]
}

func today() string { return time.Now().UTC().Format(time.DateOnly) }

// unplaced says that the authority never accepted the order. It does not count
// for the day then.
func unplaced(err error) bool {
	var e *order.Error
	return errors.As(err, &e) && e.Unplaced
}

// failed writes down that an order gave no certificate. The authority may ask
// for a longer pause, but no bound of our own gives way to that.
func failed(h *certstatus.Hostname, err error) {
	h.Failures++
	h.Failed = order.Problem(err)
	own := pauses[min(h.Failures, len(pauses))-1]
	pause := order.Wait(err, own)
	if now := time.Now(); !now.Before(h.Ends.Time) || !h.Closes.IsZero() && !now.Before(h.Closes.Time) {
		// The site is closed, or the next look closes it, and one wrong answer
		// must not keep it closed for a day.
		pause = min(pause, max(own, longestWish))
	}
	atMost := func(most time.Duration) {
		if pause > most {
			// The pause was not kept, so the next one does not get longer.
			pause, h.Failures = most, max(h.Failures-1, 1)
		}
	}
	free := unplaced(err)
	if free && h.Failed == certstatus.NoWay {
		atMost(noWayPause)
	}
	// The pair that is there will go. There is another try before that. But
	// each of them is one order less for the time after it. So there is only
	// one, and the pauses of one, three and eight hours can still follow. The
	// last order of the day is then left for when somebody has repaired
	// something. Without a try before the end there is one soon after it.
	for _, end := range []time.Time{h.Ends.Time, h.Closes.Time} {
		left := time.Until(end)
		switch {
		case left <= 0:
		case free || h.Orders <= mostADay-4:
			atMost(max(left/2, pauses[0]))
		default:
			atMost(left + pauses[1])
		}
	}
	h.Pause = certstatus.At(time.Now().Add(pause))
}

// tidy reads an application's Secret and puts it in order: certificates that
// could not be written before, hostnames that were closed, certificates that
// have ended, and a pair that a rekey has waited too long for.
func (l *look) tidy(p *place) {
	b, err := l.open(l.cluster, p.namespace, SecretPrefix+p.application)
	p.gone = errors.Is(err, kube.ErrNotFound)
	if p.gone && len(p.hostnames) == 0 {
		return
	}
	l.tell(p.topic("read"), "an application's certificates cannot be read", err)
	if err != nil {
		return
	}
	p.box = b
	now := time.Now()
	var changed, away []string
	p.past = b.closed(p.hostnames)
	for _, name := range slices.Concat(p.hostnames, p.past) {
		h, some := b.read(name)
		p.held[name] = &h
		if slices.Contains(p.past, name) {
			b.close(&h) // also what is damaged, and nothing if it was closed before
		} else {
			e := l.entry(name)
			if some && e.Day == "" {
				// The record was replaced by an empty one.
				e.Day, e.Orders = today(), mostADay-1
			}
			// This is asked about the pair that is in the cluster. Whether the
			// new one gets there is not known yet.
			goes := l.mustGo(&h, e, now)
			if w := l.waiting[name]; w != nil && l.wanted(w, p) {
				b.put(&h, w)
				changed = append(changed, name)
			} else if goes {
				b.close(&h)
				changed, away = append(changed, name), append(away, name)
			}
		}
		if h.note.drop(func(e earlier) bool {
			c := e.parse()
			at, err := authority.ByAccount(e.Account)
			// One of the test side is no danger to anybody, and the real side
			// does not know it.
			harmless := err == nil && !at.Browsers && at.Name != l.at.Name
			return c == nil || !now.Before(c.NotAfter) || harmless
		}) {
			b.write(&h)
		}
	}
	if !l.saved(p) {
		return
	}
	for range away {
		l.Log.Warn("a rekey has not brought a new certificate in time. The old one is taken away, and its hostname is closed until there is one")
	}
	for _, name := range changed {
		l.replaced(l.entry(name))
	}
	for _, name := range p.hostnames {
		delete(l.waiting, name)
	}
}

// mustGo says whether a pair from before a rekey has been in use for too long.
// The time counts from the look that saw it first, also when there is another
// rekey in between. It is in the memory too, so that it passes also when the
// status record cannot be written.
func (l *look) mustGo(h *held, e *certstatus.Hostname, now time.Time) bool {
	if h.leaf == nil || h.note.Rekey >= l.record.Rekey {
		l.replaced(e)
		return false
	}
	o := old{since: now, turn: later(e.Turn.Time, l.old[h.hostname].turn)}
	for _, t := range []time.Time{e.Since.Time, l.old[h.hostname].since} {
		// One from before the pair was written speaks of the pair before it.
		if !t.IsZero() && !t.Before(h.note.Written.Time) {
			o.since = sooner(o.since, t)
		}
	}
	l.stays(e, o)
	return !now.Before(o.goes())
}

// stays writes down that a pair from before a rekey is still in use.
func (l *look) stays(e *certstatus.Hostname, o old) {
	l.old[e.Hostname] = o
	e.Since, e.Turn, e.Closes = certstatus.At(o.since), certstatus.At(o.turn), certstatus.At(o.goes())
}

// replaced writes down that there is none any more.
func (l *look) replaced(e *certstatus.Hostname) {
	delete(l.old, e.Hostname)
	e.Since, e.Turn, e.Closes = certstatus.Time{}, certstatus.Time{}, certstatus.Time{}
}

// saved writes what has changed in an application's Secret.
func (l *look) saved(p *place) bool {
	// Without a change there is no write, and nobody knows whether one would
	// work now.
	if len(p.box.change) > 0 {
		err := l.save(l.cluster, p.box)
		l.tell(p.topic("write"), "an application's certificates cannot be written", err)
		if err != nil {
			p.box = nil // it is not what is in the cluster
			return false
		}
	}
	l.forgot(p.box)
	return true
}

// forgot writes into the log that a list was full.
func (l *look) forgot(b *box) {
	if b.forgot {
		b.forgot = false
		l.Log.Warn("a hostname has had so many certificates that the oldest one is forgotten. No rekey can revoke that one any more")
	}
}

// wanted says whether a certificate that was obtained may still go where it was
// meant to go.
func (l *look) wanted(w *obtained, p *place) bool {
	return w.namespace == p.namespace && w.application == p.application &&
		w.account == l.record.ACMEAccount && w.rekey >= l.record.Rekey && sitecert.Good(w.pair, time.Now())
}

// revoke revokes what was made before the last rekey and is not used any more.
func (l *look) revoke(p *place) {
	if p.box == nil || l.authority == nil {
		return
	}
	for _, name := range slices.Concat(p.hostnames, p.past) {
		h := p.held[name]
		// The doors need time to take the new pair. Until then the last one in
		// the list is still in use.
		if h.leaf != nil && time.Since(h.note.Written.Time) < changeOver {
			continue
		}
		proved := l.proved(name)
		if h.note.drop(func(e earlier) bool {
			return e.Rekey < l.record.Rekey && l.may(e, proved) && l.revoked(e)
		}) {
			p.box.write(h)
		}
	}
	l.saved(p)
}

// may says whether the record's account may revoke a certificate. One that
// another account obtained it may revoke only after it has proved that the
// hostname is its own (RFC 8555, section 7.6), and only at the same authority.
func (l *look) may(e earlier, proved bool) bool {
	if e.Account == "" || e.Account == l.record.ACMEAccount {
		return true
	}
	at, err := authority.ByAccount(e.Account)
	return proved && err == nil && at.Name == l.at.Name
}

// proved says whether the record's account has a certificate for a hostname. It
// can be at another application than the one that is asked about, because a
// hostname can move.
func (l *look) proved(hostname string) bool {
	return slices.ContainsFunc(l.places, func(p *place) bool {
		h := p.held[hostname]
		return h != nil && h.leaf != nil && h.note.Account == l.record.ACMEAccount
	})
}

// isOpen says whether a hostname leads to any application.
func (l *look) isOpen(hostname string) bool {
	return slices.ContainsFunc(l.places, func(p *place) bool { return slices.Contains(p.hostnames, hostname) })
}

func (l *look) revoked(e earlier) bool {
	c := e.parse()
	if c == nil {
		return true
	}
	serial := c.SerialNumber.Text(16)
	before := l.refused[serial]
	if before.done {
		return true
	}
	if l.stop.Err() != nil || time.Since(l.began) >= revokeWithin ||
		time.Now().Before(l.unwilling) || time.Now().Before(before.until) || l.away() != nil ||
		l.stop.Err() != nil { // once more: away can take most of a minute
		return false
	}
	ctx, cancel := context.WithTimeout(l.work, time.Minute)
	defer cancel()
	err := l.authority.Revoke(ctx, c.Raw)
	l.tell(revoking+serial, "an old certificate could not be revoked", err)
	if err != nil {
		if general(err) {
			// This says nothing about orders. They have a way of their own to
			// find out.
			l.unwilling = time.Now().Add(min(order.Wait(err, every/2), longestAlone))
		}
		l.refused[serial] = refusal{times: before.times + 1, until: time.Now().Add(min(revokeAgain<<min(before.times, 10), 24*time.Hour))}
		return false
	}
	// Until the list in the Secret is written, the next look comes here again.
	l.refused[serial] = refusal{until: time.Now(), done: true}
	l.Log.Info("an old certificate was revoked")
	return true
}

// away says why the authority should not be asked for anything now, or nil. It
// finds out once in each look, before the first request that counts.
func (l *look) away() error {
	if l.asked {
		return l.way
	}
	l.asked = true
	if time.Now().Before(l.alone) {
		l.way = l.why
		return l.way
	}
	ctx, cancel := context.WithTimeout(l.work, time.Minute)
	defer cancel()
	err := l.authority.Reach(ctx)
	l.next(err)
	l.way = err
	l.tell("way", "the certificate authority cannot be asked for anything now", err)
	return l.way
}

// next looks at an error of the authority. After some of them the next request
// would only get the same answer, so this look sends none.
func (l *look) next(err error) {
	if !general(err) {
		return
	}
	l.way = err
	if after := order.Wait(err, 0); after > 0 {
		l.alone, l.why = time.Now().Add(min(after, longestAlone)), err
	}
}

// general says that an error is not about one hostname or one certificate.
func general(err error) bool {
	var e *order.Error
	return errors.As(err, &e) && slices.Contains([]certstatus.Problem{
		certstatus.NoWay, certstatus.TooSlow, certstatus.TooMany, certstatus.Account, certstatus.Agreement}, e.Problem)
}

// answer is what DNS says about a hostname. One that is silent has no states.
type answer struct {
	at       time.Time
	caa, txt dnsrecords.State
	silent   bool
}

func (a answer) right() bool {
	return a.caa == dnsrecords.Right && a.txt == dnsrecords.Right
}

func (l *look) ask(hostname string) answer {
	ctx, cancel := context.WithTimeout(l.work, askWithin)
	defer cancel()
	a := answer{at: time.Now()}
	caa, err1 := l.DNS.CAA(ctx, hostname)
	texts, err2 := l.DNS.TXT(ctx, dnsrecords.TXTName(hostname))
	if err1 != nil || err2 != nil {
		a.silent = true
		return a
	}
	a.caa = dnsrecords.CheckCAA(caa.Records, l.at.Issuer, l.record.ACMEAccount)
	a.txt, _ = dnsrecords.CheckTXT(texts, l.at.Issuer, l.record.ACMEAccount, a.at)
	return a
}

// askAll asks for many hostnames at once. A domain whose servers are silent
// would hold up all others otherwise.
func (l *look) askAll(hostnames []string) map[string]answer {
	var (
		all  = map[string]answer{}
		mu   sync.Mutex
		wait sync.WaitGroup
		room = make(chan struct{}, 8)
	)
	for _, h := range hostnames {
		wait.Go(func() {
			room <- struct{}{}
			defer func() { <-room }()
			a := l.ask(h)
			mu.Lock()
			defer mu.Unlock()
			all[h] = a
		})
	}
	wait.Wait()
	return all
}

// hears writes down what DNS said. Silence changes nothing.
func (l *look) hears(e *certstatus.Hostname, a answer) {
	if a.silent {
		return
	}
	l.heard[e.Hostname] = a.at
	if e.CAA != a.caa || e.TXT != a.txt {
		// The reason why an order failed may be gone.
		e.CAA, e.TXT, e.Pause = a.caa, a.txt, certstatus.Time{}
	}
	if !a.right() {
		e.Right = certstatus.Time{}
	} else if e.Right.IsZero() {
		e.Right = certstatus.At(a.at)
	}
}

// due says whether a hostname needs a new certificate.
func (l *look) due(h *held) bool {
	now := time.Now()
	return !sitecert.Good(h.pair, now) || !now.Before(renew(h.pair.Leaf)) ||
		h.note.Account != l.record.ACMEAccount || h.note.Rekey < l.record.Rekey
}

// renew is when a certificate has a third of its time left.
func renew(c *x509.Certificate) time.Time {
	return c.NotAfter.Add(-c.NotAfter.Sub(c.NotBefore) / 3)
}

// hostnames brings every hostname one step further. Those whose orders failed
// least come first, so that one that always fails cannot hold up the others.
// Among them, the one whose old pair has waited longest for a rekey comes first,
// because that one goes first. Then come those that nothing is taken away from.
func (l *look) hostnames() {
	type one struct {
		*place
		*certstatus.Hostname
	}
	var all []one
	var ask []string
	for _, p := range l.places {
		for _, name := range p.hostnames {
			h := p.held[name]
			if h == nil || l.due(h) || time.Since(l.heard[name]) >= quiet {
				ask = append(ask, name)
			}
			all = append(all, one{p, l.entry(name)})
		}
	}
	waits := func(o one) time.Time {
		if o.Since.IsZero() {
			return l.began.Add(every) // later than any
		}
		return o.Since.Time
	}
	slices.SortStableFunc(all, func(a, b one) int {
		return cmp.Or(cmp.Compare(a.Failures, b.Failures), waits(a).Compare(waits(b)))
	})
	answers := l.askAll(ask)
	for _, o := range all {
		a, asked := answers[o.Hostname.Hostname]
		if asked {
			l.hears(o.Hostname, a)
		}
		// One that has become due since this look began has no answer yet. The
		// next look asks.
		if h := o.held[o.Hostname.Hostname]; asked || h == nil || !l.due(h) {
			l.one(o.place, o.Hostname, a)
		}
		if e := o.Hostname; e.State == certstatus.WaitingForTurn && !e.Since.IsZero() {
			l.stays(e, old{e.Since.Time, time.Now()})
		}
		l.describe(o.place, o.Hostname)
	}
}

// one decides about a hostname.
func (l *look) one(p *place, e *certstatus.Hostname, a answer) {
	name, now := e.Hostname, time.Now()
	var never time.Time
	say := func(state certstatus.State, problem certstatus.Problem, next time.Time) {
		e.State, e.Problem, e.Next = state, problem, certstatus.At(next)
	}
	h, ready := p.held[name], e.Right.Add(settle)
	switch {
	case p.box == nil:
		say(certstatus.WaitingToRetry, certstatus.NoWrite, never)
		return
	case !l.due(h):
		l.good(e)
		return
	case !a.right():
		say(certstatus.WaitingForDNS, e.Failed, never)
		return
	case l.authority == nil:
		say(certstatus.WaitingToRetry, certstatus.NoKey, never)
		return
	case now.Before(e.Pause.Time) && e.Pause.After(ready):
		say(certstatus.WaitingToRetry, e.Failed, e.Pause.Time)
		return
	case now.Before(ready):
		// The authority may still see what was there before.
		say(certstatus.Settling, e.Failed, ready)
		return
	}

	if e.Day != today() {
		e.Day, e.Orders = today(), 0
	}
	if e.Orders >= mostADay {
		midnight := now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		say(certstatus.WaitingToRetry, cmp.Or(e.Failed, certstatus.OwnLimit), midnight)
		return
	}
	if l.stuck {
		// No turn comes for anybody, so nobody waits for one.
		say(certstatus.WaitingToRetry, certstatus.NoWrite, never)
		return
	}
	if len(l.status.Orders) >= mostAnHour {
		say(certstatus.WaitingForTurn, "", l.status.Orders[0].Add(time.Hour))
		return
	}
	// What comes first in a look is what a rekey takes away. So a look must not
	// last for hours.
	if l.stop.Err() != nil || l.over || time.Since(l.began) >= lookWithin || l.changed() {
		l.over = true
		say(certstatus.WaitingForTurn, "", never)
		return
	}
	if err := l.away(); err != nil {
		// Nothing was ordered, so nothing is counted.
		say(certstatus.WaitingToRetry, order.Problem(err), never)
		return
	}
	// The answers are older than this look when other orders came before.
	if time.Since(a.at) > fresh {
		a = l.ask(name)
		if l.hears(e, a); !a.right() {
			say(certstatus.WaitingForDNS, e.Failed, never)
			return
		}
	}
	if l.stop.Err() != nil { // once more: the two questions can take most of a minute
		l.over = true
		say(certstatus.WaitingForTurn, "", never)
		return
	}

	say(certstatus.Ordering, "", never)
	e.Orders++
	made := mark{day: e.Day, orders: e.Orders}
	l.status.Orders = append(l.status.Orders, certstatus.At(time.Now()))
	if err := l.write(); err != nil {
		// It is not written down, so it is not done.
		e.Orders--
		l.status.Orders = l.status.Orders[:len(l.status.Orders)-1]
		l.stuck = true
		say(certstatus.WaitingToRetry, certstatus.NoWrite, never)
		if !errors.Is(err, kube.ErrConflict) {
			made.now = *e // perhaps only the answer is lost
			l.marked[name] = made
		} // else the mark that the next look finds is somebody else's
		return
	}
	defer func() {
		made.now = *e
		l.marked[name] = made
	}()
	got, err := l.obtain(name, p)
	if err != nil {
		if unplaced(err) {
			e.Orders--
		}
		failed(e, err)
		l.next(err)
		l.tell(ordering+name, "an order failed: "+string(e.Failed), errInside)
		say(certstatus.WaitingToRetry, e.Failed, e.Pause.Time)
		return
	}
	l.waiting[name] = got
	switch there, wanted := l.deliver(p, name); {
	case !wanted:
		l.over = true
		say(certstatus.WaitingForTurn, "", never) // the next look knows more
	case !there:
		// The next look writes it, and orders nothing.
		say(certstatus.WaitingToRetry, certstatus.NoWrite, never)
	default:
		l.good(e)
		l.replaced(e)
		l.applications() // the next write says until when this one is good
		l.tell(ordering+name, "", nil)
		l.Log.Info("a certificate was obtained")
	}
}

func (l *look) good(e *certstatus.Hostname) {
	e.State, e.Problem, e.Next = certstatus.Good, "", certstatus.Time{}
	e.Failures, e.Failed, e.Pause = 0, "", certstatus.Time{}
}

// changed says whether the route record is another one than this look began
// with, or cannot be read any more.
func (l *look) changed() bool {
	r, err := l.Record()
	return err != nil || r.Revision != l.record.Revision || r.Rekey != l.record.Rekey || r.ACMEAccount != l.record.ACMEAccount
}

// obtain orders a certificate and checks it as a door and a browser will.
func (l *look) obtain(name string, p *place) (*obtained, error) {
	ctx, cancel := context.WithTimeout(l.work, orderWithin)
	defer cancel()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	chain, err := l.authority.Order(ctx, name, key)
	if err != nil {
		return nil, err
	}
	unusable := &order.Error{Problem: certstatus.BadCertificate}
	// One that the status record has no words for would stop it for all.
	fits := func(c *x509.Certificate) bool {
		h := certstatus.Hostname{Hostname: name, State: certstatus.Good, Namespace: p.namespace, Application: p.application}
		shown(&h, c)
		d := certstatus.Document{Version: certstatus.Version, Hostnames: []certstatus.Hostname{h}}
		return d.Validate() == nil
	}
	got := &obtained{
		namespace: p.namespace, application: p.application,
		account: l.record.ACMEAccount, rekey: l.record.Rekey,
	}
	if got.certificate, got.key, err = sitecert.Encode(chain, key); err != nil {
		return nil, unusable
	}
	if got.pair, err = sitecert.Parse(name, got.certificate, got.key); err != nil || !sitecert.Good(got.pair, time.Now()) || !fits(got.pair.Leaf) {
		return nil, unusable
	}
	between := x509.NewCertPool()
	last := got.pair.Leaf
	for _, der := range chain[1:] {
		c, err := x509.ParseCertificate(der)
		if err != nil || last.CheckSignatureFrom(c) != nil {
			return nil, unusable
		}
		between.AddCert(c)
		last = c
	}
	if l.at.Browsers {
		if _, err := got.pair.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: l.Roots, Intermediates: between}); err != nil {
			return nil, unusable
		}
	}
	return got, nil
}

// deliver writes a new certificate into the application's Secret, if its
// hostname still leads there. One that nobody wants any more is thrown away.
func (l *look) deliver(p *place, name string) (there, wanted bool) {
	// An order can take minutes. The record may be another one by now, and the
	// Secret too.
	record, err := l.Record()
	if err != nil {
		return false, true
	}
	if !leads(record, name, p) {
		delete(l.waiting, name)
		return false, false
	}
	b, err := l.open(l.cluster, p.namespace, SecretPrefix+p.application)
	if err == nil {
		h, _ := b.read(name)
		b.put(&h, l.waiting[name])
		if err = l.save(l.cluster, b); err == nil {
			l.forgot(b)
			p.box, p.held[name] = b, &h
			delete(l.waiting, name)
		}
	}
	l.tell(p.topic("deliver"), "a new certificate cannot be written yet", err)
	return err == nil, true
}

func leads(record *routes.Document, hostname string, p *place) bool {
	return slices.ContainsFunc(record.Routes, func(r routes.Route) bool {
		return r.Hostname == hostname && slices.ContainsFunc(r.Paths, func(x routes.Path) bool {
			return x.Namespace == p.namespace && x.Application == p.application
		})
	})
}

// describe writes down which certificate the door has, and what is left of a
// rekey.
func (l *look) describe(p *place, e *certstatus.Hostname) {
	h := p.held[e.Hostname]
	if h == nil || p.box == nil {
		return // nobody knows
	}
	e.Begins, e.Ends, e.Renew, e.Serial = certstatus.Time{}, certstatus.Time{}, certstatus.Time{}, ""
	if h.pair != nil {
		shown(e, h.pair.Leaf)
	} else if e.State == certstatus.Good {
		e.State = certstatus.WaitingForTurn // until this look comes to it
	}
	e.ToRevoke, _ = h.note.olderThan(l.record.Rekey, func(earlier) bool { return true })
	if h.leaf != nil && h.note.Rekey < l.record.Rekey {
		e.ToRevoke++
	}
	if e.ToRevoke == 0 {
		e.Rekey = l.record.Rekey
	}
}

func shown(e *certstatus.Hostname, c *x509.Certificate) {
	e.Begins, e.Ends, e.Renew, e.Serial = certstatus.At(c.NotBefore), certstatus.At(c.NotAfter), certstatus.At(renew(c)), c.SerialNumber.Text(16)
}

// remember is what stays in the status record about an application, or nothing
// when it is not published any more and no certificate of it is left.
func (l *look) remember(p *place) (certstatus.Application, bool) {
	a := certstatus.Application{Namespace: p.namespace, Application: p.application, Revision: l.record.Revision}
	switch {
	case p.box != nil:
		var until time.Time
		for _, name := range p.past {
			note := p.held[name].note
			for _, e := range note.Earlier {
				if c := e.parse(); c != nil && time.Now().Before(c.NotAfter) {
					a.StillGood++
					a.GoodUntil = certstatus.At(later(a.GoodUntil.Time, c.NotAfter))
				}
			}
			// For a hostname that is closed everywhere no order follows, so a new
			// account never gets to revoke what an earlier one obtained. Counted
			// here, it would keep `publish rm` waiting until the certificate ends.
			open := l.isOpen(name)
			n, last := note.olderThan(l.record.Rekey, func(e earlier) bool { return l.may(e, open) })
			switch {
			case n == 0:
			case len(a.Closed) == certstatus.MaxClosed:
				a.Revision = 0 // so nobody takes the list for all of it
			default:
				a.Closed = append(a.Closed, certstatus.Closed{Hostname: name, ToRevoke: n, Until: certstatus.At(last)})
			}
		}
		for _, h := range p.held {
			if h.leaf != nil {
				until = later(until, h.leaf.NotAfter)
			}
			for _, e := range h.note.Earlier {
				if c := e.parse(); c != nil {
					until = later(until, c.NotAfter)
				}
			}
		}
		a.Until = certstatus.At(until)
		return a, len(p.hostnames)+len(a.Closed)+a.StillGood > 0
	case p.gone:
		return a, len(p.hostnames) > 0
	}
	// It cannot be read now. What is known about it stays, until all of it has
	// ended. When nobody knows how long that takes, it stays for as long as it
	// can take.
	a.Revision = 0
	some := len(p.hostnames) > 0
	for _, old := range slices.Concat(l.status.Applications, l.known) { // the memory is newer
		if old.Namespace == p.namespace && old.Application == p.application {
			a, some = old, true
			a.Closed = slices.DeleteFunc(slices.Clone(old.Closed), func(c certstatus.Closed) bool { return !time.Now().Before(c.Until.Time) })
			if !time.Now().Before(a.GoodUntil.Time) {
				a.StillGood, a.GoodUntil = 0, certstatus.Time{}
			}
		}
	}
	if len(p.hostnames) == 0 && some {
		if a.Until.IsZero() {
			a.Until = certstatus.At(time.Now().Add(longestLife))
		}
		some = time.Now().Before(a.Until.Time)
	}
	return a, some
}

// applications writes down what is left to do in each of them.
func (l *look) applications() {
	var known []certstatus.Application
	full := false
	for _, p := range l.places { // those that are published come first
		if a, some := l.remember(p); some && len(known) == certstatus.MaxApplications {
			full = true
		} else if some {
			known = append(known, a)
			full = full || p.box != nil && a.Revision == 0
		}
	}
	l.status.Applications, l.known = known, known
	if full {
		l.tell("full", "there is more to revoke than the renewer's record has room for", errInside)
	}
}

// finish brings the status record up to date and writes it when something has
// changed, or when it would look as if nobody were here.
func (l *look) finish() {
	l.applications()
	open := map[string]bool{}
	for _, p := range l.places {
		for _, name := range p.hostnames {
			open[name] = true
		}
	}
	for name := range l.heard {
		if !open[name] {
			delete(l.heard, name)
		}
	}
	for name := range l.old {
		if !open[name] {
			delete(l.old, name)
		}
	}
	for name, w := range l.waiting {
		if !open[name] || !sitecert.Good(w.pair, time.Now()) {
			delete(l.waiting, name)
		}
	}
	for topic := range l.told {
		if name, is := strings.CutPrefix(topic, ordering); is && !open[name] {
			delete(l.told, topic)
		}
	}
	for serial, r := range l.refused {
		if time.Since(r.until) > 24*time.Hour {
			delete(l.refused, serial)
			delete(l.told, revoking+serial)
		}
	}

	if l.lost || said(*l.status) != l.before || time.Since(l.looked) >= quiet {
		_ = l.write() // the log says it, and the next look tries again
	}
}

// said is what a record says, without the time of the look.
func said(d certstatus.Document) string {
	d.Looked = certstatus.Time{}
	raw, _ := d.Marshal() // the write that follows says what is wrong with it
	return string(raw)
}

// write saves the status record. It fails with [kube.ErrConflict] when somebody
// else has written it since this look began.
func (l *look) write() error {
	l.status.Looked = certstatus.At(time.Now())
	raw, err := l.status.Marshal()
	if err != nil {
		l.tell("status written", "the renewer's own record cannot be written, because something in it is wrong", errInside)
		return err
	}
	version, err := l.Cluster.PatchConfigMap(l.cluster, routes.Namespace, routes.CertificatesConfigMap, l.version, map[string]string{certstatus.Key: string(raw)})
	l.tell("status written", "the renewer's own record cannot be written", err)
	if err != nil {
		return err
	}
	l.version, l.before, l.looked, l.lost = version, said(*l.status), l.status.Looked.Time, false
	clear(l.marked)
	return nil
}
