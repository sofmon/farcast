package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/sofmon/farcast/concourse/entrance"
)

const (
	// doorPort is where every app's door listens, and doorPrefix begins the
	// name of an application's second Service. planck/translate has both. It is
	// not imported, because it would bring a YAML parser into a program that
	// strangers reach. A test compares them.
	doorPort   = 10443
	doorPrefix = "farcast-door-"

	// An application's own Service keeps its address as long as it exists. The
	// second one has none: DNS names its Pods, and they change. Asking again
	// for every visitor would let strangers cause one question to DNS each.
	known     = time.Minute
	knownPods = 5 * time.Second
	unknown   = time.Second
	asking    = time.Second
)

var errNoDoor = errors.New("the application has no door that answers")

// doors finds the way to the doors of the applications.
type doors struct {
	lookup func(ctx context.Context, name string) ([]netip.Addr, error) // none without an error: there is no such name
	port   uint16

	mu       sync.Mutex
	services map[string]*service
}

// service is what DNS has said about one Service.
type service struct {
	lookup func() ([]netip.Addr, error)
	known  time.Duration

	mu        sync.Mutex
	addresses []netip.Addr
	next      int           // which of them is tried now
	until     time.Time     // then DNS is asked again
	asking    chan struct{} // closed when the answer is there, or nil
}

func newDoors() *doors {
	return &doors{lookup: inCluster, port: doorPort, services: map[string]*service{}}
}

// inCluster asks for the full name, with the last dot. Without that, DNS would
// also be asked for it below every name in the Pod's search list.
func inCluster(ctx context.Context, name string) ([]netip.Addr, error) {
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", name+".svc.cluster.local.")
	if no := (*net.DNSError)(nil); errors.As(err, &no) && no.IsNotFound {
		return nil, nil
	}
	return found, err
}

// dial is one attempt to reach a door. What Go says about a failed one has
// addresses in it, so nobody passes it on.
func (d *doors) dial(ctx context.Context, to entrance.Destination, second bool) (net.Conn, error) {
	name, keep := to.Application+"."+to.Namespace, known
	if second {
		name, keep = doorPrefix+name, knownPods
	}
	d.mu.Lock()
	s := d.services[name]
	if s == nil {
		s = &service{known: keep, lookup: func() ([]netip.Addr, error) {
			// Not the visitor's own time: others wait for the same answer.
			ctx, cancel := context.WithTimeout(context.Background(), asking)
			defer cancel()
			return d.lookup(ctx, name)
		}}
		d.services[name] = s
	}
	d.mu.Unlock()

	address := s.find(ctx)
	if !address.IsValid() {
		return nil, errNoDoor
	}
	dialer := net.Dialer{KeepAlive: -1}
	dialer.SetMultipathTCP(false)
	conn, err := dialer.DialContext(ctx, "tcp4", netip.AddrPortFrom(address, d.port).String())
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) { // or the visitor has left
			s.forget(address)
		}
		return nil, errNoDoor
	}
	return conn, nil
}

// find is the address to try, or the zero one. Only the first visitors wait for
// DNS. Later the old answer is used until there is a new one: when DNS is
// silent, the doors are still where they were.
func (s *service) find(ctx context.Context) netip.Addr {
	s.mu.Lock()
	if s.asking == nil && !time.Now().Before(s.until) {
		s.asking = make(chan struct{})
		go s.ask()
	}
	if asking := s.asking; asking != nil && len(s.addresses) == 0 {
		s.mu.Unlock()
		select {
		case <-asking:
		case <-ctx.Done():
		}
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	if len(s.addresses) == 0 {
		return netip.Addr{}
	}
	return s.addresses[s.next%len(s.addresses)].Unmap()
}

func (s *service) ask() {
	found, err := s.lookup()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil: // nobody knows, so nothing changes
		s.until = time.Now().Add(unknown)
	case len(found) == 0:
		s.addresses, s.until = nil, time.Now().Add(unknown)
	default:
		s.addresses, s.until = found, time.Now().Add(s.known)
	}
	close(s.asking)
	s.asking = nil
}

// forget is for an address where nobody has answered. The next visitor tries the
// next one, and DNS is asked again, at most once a second.
func (s *service) forget(address netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.addresses); n == 0 || s.addresses[s.next%n].Unmap() != address {
		return
	}
	s.next++
	if soon := time.Now().Add(unknown); s.until.After(soon) {
		s.until = soon
	}
}

// keep drops what is known about applications that no hostname leads to.
func (d *doors) keep(table map[string]entrance.Destination) {
	wanted := map[string]bool{}
	for _, to := range table {
		name := to.Application + "." + to.Namespace
		wanted[name], wanted[doorPrefix+name] = true, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for name := range d.services {
		if !wanted[name] {
			delete(d.services, name)
		}
	}
}
