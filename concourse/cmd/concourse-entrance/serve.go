package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/entrance"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
)

// times are first guesses. Tests make them shorter.
type times struct {
	lease  time.Duration // between two looks at the lease
	record time.Duration // between two looks at the route record
	report time.Duration // between two lines with the counts, at least

	right  time.Duration // after a CAA record that allows this instance
	wrong  time.Duration // after one that does not, or none
	silent time.Duration // after no answer
	first  time.Duration // the same, while DNS has not answered once

	// A hostname that is open closes when the answer is still wrong after this
	// time, or after the time that a server on the way may repeat an old answer
	// for, but not later than after doubt.
	sure, doubt time.Duration

	ready time.Duration // after which the Pod is ready in any case

	notice time.Duration // the balancer needs to see that this Pod ends
	end    time.Duration // for the connections that are still used then
}

var standard = times{
	lease: 200 * time.Millisecond, record: 5 * time.Second, report: time.Minute,
	right: 3 * time.Minute, wrong: 30 * time.Second, silent: 30 * time.Second, first: 3 * time.Second,
	sure: time.Minute, doubt: time.Hour,
	ready:  3 * time.Minute,
	notice: 10 * time.Second, end: 35 * time.Second,
}

// enough is the least that a lease must allow for the entrance to be open. Below
// that, visitors would come in and get nothing.
const enough = 32 << 10

// askedAtOnce is how many hostnames are looked up in DNS at the same time.
const askedAtOnce = 4

type program struct {
	log    *slog.Logger
	times  times
	server *entrance.Server
	holder *lease.Holder
	doors  *doors
	record string // the file
	caa    func(ctx context.Context, hostname string) (dnsrecords.Found, error)

	encrypted, plain, lease, ready string // the four addresses it listens on
	listen                         func(context.Context, string) (net.Listener, error)

	read struct { // belongs to watchRecord
		any  bool
		last string // what the file held, good or not
	}

	mu        sync.Mutex
	good      bool // a route record was read
	account   string
	hostnames map[string]*name
}

// name is what DNS has said about one hostname.
type name struct {
	next     time.Time
	asking   bool
	answered bool
	open     bool
	closes   time.Time // after wrong answers while it is open, or zero
}

func newProgram(log *slog.Logger, folder string, caa func(context.Context, string) (dnsrecords.Found, error)) *program {
	p := &program{
		log: log, times: standard, holder: lease.NewHolder(), doors: newDoors(),
		record: filepath.Join(folder, routes.Key), caa: caa, listen: listen,
		hostnames: map[string]*name{},
	}
	p.server = entrance.New(entrance.Options{Take: p.holder.Take, Cost: lease.Charge, Dial: p.doors.dial})
	return p
}

// Visits is what TechnoCore asks for with the lease.
func (p *program) Visits() lease.Visits {
	c, revision := p.server.Counts()
	return lease.Visits{Connections: c.Connections, Refused: c.Refused(), Revision: revision}
}

// serve lets visitors in while there is a lease, until ctx ends and the last
// one has left.
func (p *program) serve(ctx context.Context, own lease.KeyPair, technocore lease.Certificate) error {
	answers, err := lease.NewEntranceServer(own, technocore, p.holder, p)
	if err != nil {
		return err
	}
	ln, err := p.listen(ctx, p.lease)
	if err != nil {
		return errors.New("the port for TechnoCore cannot be opened")
	}

	// Everything beside the visitors goes on until the last of them has left.
	// TechnoCore still counts what is sent.
	all, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var work sync.WaitGroup
	defer work.Wait()
	defer cancel(nil)
	work.Go(func() {
		if err := answers.Serve(all, ln); err != nil {
			cancel(err)
		}
	})
	work.Go(func() { p.watchRecord(all) })
	work.Go(func() { p.watchNames(all) })
	work.Go(func() {
		if err := p.becomeReady(all); err != nil {
			cancel(err)
		}
	})
	work.Go(func() { p.countAloud(all) })
	p.log.Info("the visitors' entrance has started. It is shut until TechnoCore gives it a lease")
	defer p.log.Info("the visitors' entrance has ended")
	return p.followLease(ctx, all)
}

// followLease opens and shuts the two ports for visitors.
func (p *program) followLease(ctx, all context.Context) error {
	var ended <-chan error // nil while the ports are shut
	shut := func() error {
		p.server.Shut()
		return <-ended
	}
	leaving := false
	stop, last := ctx.Done(), (<-chan time.Time)(nil)
	ticks := time.NewTicker(p.times.lease)
	defer ticks.Stop()
	for {
		select {
		case <-ticks.C:
		case <-stop:
			// The balancer still sends visitors here for a moment.
			stop, last = nil, time.After(p.times.notice)
			continue
		case <-last:
			leaving = true
			p.server.End(p.times.end)
			if ended == nil {
				return nil
			}
			last = nil
			continue
		case <-all.Done():
			if ended != nil {
				_ = shut()
			}
			return context.Cause(all)
		case err := <-ended:
			return err // nil after End
		}

		now := p.holder.Status()
		p.server.SetSpeed(now.SpeedMbps)
		switch open := now.Left >= enough; {
		case open && ended == nil && !leaving:
			encrypted, err := p.listen(all, p.encrypted)
			if err != nil {
				return errors.New("the port for visitors cannot be opened")
			}
			plain, err := p.listen(all, p.plain)
			if err != nil {
				_ = encrypted.Close()
				return errors.New("the port for visitors without encryption cannot be opened")
			}
			ended = p.server.Open(encrypted, plain)
			p.log.Info("the visitors' entrance is open")
		case !open && ended != nil:
			if err := shut(); err != nil {
				return err
			}
			ended = nil
			p.log.Info("the visitors' entrance is shut", "reason", whyShut(now.State))
			if leaving {
				return nil
			}
		}
	}
}

func whyShut(s lease.State) string {
	switch s {
	case lease.Resting:
		return "a tenth of the month's budget was used today. It opens after midnight UTC"
	case lease.Closed:
		return "TechnoCore has closed it. `farcast costs` says why"
	}
	return "its lease has ended, or allows nothing more"
}

// watchRecord follows the route record.
func (p *program) watchRecord(ctx context.Context) {
	for {
		p.readRecord()
		select {
		case <-time.After(p.times.record):
		case <-ctx.Done():
			return
		}
	}
}

func (p *program) readRecord() {
	raw, err := os.ReadFile(p.record)
	if err != nil {
		raw = nil // no record is one that cannot be read
	}
	if p.read.any && string(raw) == p.read.last {
		return
	}
	p.read.any, p.read.last = true, string(raw)
	d, err := routes.Parse(raw)
	if err != nil {
		// What is wrong with it can name a hostname, so it is not said.
		p.log.Error("the route record cannot be read, or is of another version. The last good one stays")
		return
	}
	table := map[string]entrance.Destination{}
	for _, r := range d.Routes {
		to := r.Paths[0] // Parse allows no other number
		table[r.Hostname] = entrance.Destination{Namespace: to.Namespace, Application: to.Application, Origin: to.Origin}
	}

	// Held to the end: an answer from DNS that comes now must meet the new table
	// and not the old one.
	p.mu.Lock()
	defer p.mu.Unlock()
	hostnames := map[string]*name{}
	for hostname := range table {
		if n := p.hostnames[hostname]; n != nil && d.ACMEAccount == p.account {
			hostnames[hostname] = n
		} else {
			hostnames[hostname] = &name{}
			// Nobody has looked for a record that names this account.
			p.server.SetSeen(hostname, false)
		}
	}
	p.hostnames, p.account, p.good = hostnames, d.ACMEAccount, true
	p.doors.keep(table)
	p.server.SetTable(entrance.Table{Revision: uint64(max(d.Revision, 0)), Hostnames: table})
	p.log.Info("the entrance works with a new route record", "revision", d.Revision, "hostnames", len(table))
}

// watchNames asks DNS for the CAA record of each hostname. One that is not
// protected by it does not open (ADR 0026 decision 5).
func (p *program) watchNames(ctx context.Context) {
	var questions sync.WaitGroup
	defer questions.Wait()
	places := make(chan struct{}, askedAtOnce)
	for {
		for hostname, account := range p.due() {
			select {
			case places <- struct{}{}:
			case <-ctx.Done():
				return
			}
			questions.Go(func() {
				defer func() { <-places }()
				p.ask(ctx, hostname, account)
			})
		}
		select {
		case <-time.After(p.times.lease):
		case <-ctx.Done():
			return
		}
	}
}

// due are the hostnames to ask for now, each with the account that its record
// must name.
func (p *program) due() map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]string{}
	for hostname, n := range p.hostnames {
		if !n.asking && !time.Now().Before(n.next) {
			n.asking = true
			out[hostname] = p.account
		}
	}
	return out
}

func (p *program) ask(ctx context.Context, hostname, account string) {
	at, err := authority.ByAccount(account)
	if err != nil {
		return // the record's reader has looked at that
	}
	found, err := p.caa(ctx, hostname)
	right := err == nil && dnsrecords.CheckCAA(found.Records, at.Issuer, account) == dnsrecords.Right

	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.hostnames[hostname]
	if n == nil || p.account != account || !n.asking {
		return // the route record has changed since
	}
	n.asking = false
	before := n.open
	switch {
	case err != nil && !n.answered:
		n.next = time.Now().Add(p.times.first)
	case err != nil:
		// No answer changes nothing: a site must not close because a DNS
		// server is slow.
		n.next = time.Now().Add(p.times.silent)
	case right:
		n.answered, n.open, n.closes, n.next = true, true, time.Time{}, time.Now().Add(p.times.right)
	case n.open && n.closes.IsZero():
		// While a zone is being changed, its servers may give an empty answer
		// for a moment, and a server on the way repeats it for as long as the
		// zone allows. So a wrong answer closes nothing before it must have
		// come from the zone itself again.
		n.closes = time.Now().Add(min(max(found.Keep, p.times.sure), p.times.doubt))
		n.next = time.Now().Add(p.times.wrong)
	case n.open && time.Now().Before(n.closes):
		n.next = time.Now().Add(p.times.wrong)
	default:
		n.answered, n.open, n.closes, n.next = true, false, time.Time{}, time.Now().Add(p.times.wrong)
	}
	if n.open != before {
		p.server.SetSeen(hostname, n.open)
		open := 0
		for _, n := range p.hostnames {
			if n.open {
				open++
			}
		}
		p.log.Info("the CAA records in DNS have changed. Only a hostname whose record allows this instance is open",
			"open", open, "of", len(p.hostnames))
	}
}

// becomeReady says that the Pod may get visitors, once and for good
// (docs/design/concourse-p3-design.md, "The visitors' entrance").
func (p *program) becomeReady(ctx context.Context) error {
	limit := time.Now().Add(p.times.ready)
	for !p.isReady() && time.Now().Before(limit) {
		select {
		case <-time.After(p.times.lease):
		case <-ctx.Done():
			return nil
		}
	}
	ln, err := p.listen(ctx, p.ready)
	if err != nil {
		return errors.New("the port that says that the entrance is ready cannot be opened")
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond) // no file was free. That passes
			continue
		}
		_ = conn.Close()
	}
}

// isReady is true when every hostname is open. If one is not, the Pod before
// this one may still serve it, and its answer from DNS may be the better one.
func (p *program) isReady() bool {
	if p.holder.Status().State == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range p.hostnames {
		if !n.open {
			return false
		}
	}
	return p.good
}

// countAloud writes the counts into the log, at most once a minute and only when
// they have changed.
func (p *program) countAloud(ctx context.Context) {
	var said entrance.Counts
	for {
		select {
		case <-time.After(p.times.report):
		case <-ctx.Done():
			return
		}
		now, _ := p.server.Counts()
		if now == said {
			continue
		}
		p.log.Info("visitors since the last line",
			"connections", now.Connections-said.Connections,
			"displaced", now.Displaced-said.Displaced,
			"no-place", now.Full-said.Full,
			"unreadable", now.Unreadable-said.Unreadable,
			"unknown-hostname", now.Unknown-said.Unknown,
			"application-not-reached", now.Unreachable-said.Unreachable,
			"faults", now.Faults-said.Faults)
		said = now
	}
}
