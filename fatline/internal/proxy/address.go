package proxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

// ResolveFunc looks a host's addresses up. The name it is given is absolute: it
// ends in a dot, so no search path applies. It is injectable for tests.
type ResolveFunc func(ctx context.Context, name string) ([]netip.Addr, error)

const (
	// lookupTimeout bounds the lookup of one external host.
	lookupTimeout = 10 * time.Second
	// dialTimeout bounds reaching it, over all of its addresses together.
	dialTimeout = 30 * time.Second
	// minDialShare is the least one address gets of it.
	minDialShare = 2 * time.Second
)

// googleServiceRange is where Google gives a cluster's Services their addresses
// unless a cluster asks for a range of its own, which FarCast does not. It looks
// like a public range and is not one: Google keeps it for private use and
// announces no route to it. Without this entry every Service of the instance
// would pass for an external host (ADR 0022 decision 6).
//
// Whether a real cluster uses this range is checked at start, not assumed:
// fatline.Config.ServiceAddr.
const googleServiceRange = "34.118.224.0/20"

// internal4 is every IPv4 range an external host may not lie in: IANA's
// special-purpose ranges that are not for the internet at large, multicast, and
// Google's range for Services.
var internal4 = prefixes(
	"0.0.0.0/8",       // this network
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // shared, carrier-grade NAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, the metadata server among them
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relays, retired
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast; Google lets a cluster's Pods use it
	googleServiceRange,
)

// global6 is the one IPv6 range the internet at large is reached in, and
// internal6 what lies in it and is not that. Naming the public range, and not
// the private ones, refuses a range nobody thought of.
var (
	global6   = netip.MustParsePrefix("2000::/3")
	internal6 = prefixes(
		"2001::/23",     // IETF protocol assignments, Teredo among them
		"2001:db8::/32", // documentation
		"2002::/16",     // 6to4, which carries an IPv4 address
		"3fff::/20",     // documentation
	)
	// nat64 carries an IPv4 address in its last four bytes, and that is the
	// address that counts.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
)

func prefixes(all ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(all))
	for i, p := range all {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

func within(a netip.Addr, ranges []netip.Prefix) bool {
	for _, r := range ranges {
		if r.Contains(a) {
			return true
		}
	}
	return false
}

// internal reports whether a is anything but an address on the internet at
// large: inside the cluster, on the node, in a private network, or nowhere. An
// address with a zone is internal: it names an interface of this machine, and
// no range contains it.
func internal(a netip.Addr) bool {
	if !a.IsValid() {
		return true
	}
	a = a.Unmap()
	if a.Is6() {
		if nat64.Contains(a) {
			b := a.As16()
			a = netip.AddrFrom4([4]byte(b[12:]))
		} else {
			return !global6.Contains(a) || within(a, internal6)
		}
	}
	return within(a, internal4)
}

// Internal reports whether FatLine takes addr, an IP literal, for one inside
// the cluster or otherwise not on the internet. Text that is no address is not
// known to be internal.
func Internal(addr string) bool {
	a, err := netip.ParseAddr(addr)
	return err == nil && internal(a)
}

var errNoAddress = errors.New("fatline: the name has no address")

// lookup returns the addresses of an external host, and whether any of them is
// internal. One internal answer spoils the name: a name that answers with a
// public and a private address is how a rebinding attack looks, and picking the
// public one would only make the refusal depend on the order of the answers.
func (p *Proxy) lookup(ctx context.Context, host string) (addrs []netip.Addr, inside bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	addrs, err = p.resolve(ctx, host+".")
	if err != nil {
		return nil, false, err
	}
	if len(addrs) == 0 {
		return nil, false, errNoAddress
	}
	for i, a := range addrs {
		if internal(a) {
			return nil, true, nil
		}
		addrs[i] = a.Unmap()
	}
	return addrs, false, nil
}

// dialChecked connects to the first of addrs that answers. It dials the
// addresses lookup checked and never the name, so no second lookup can answer
// differently. Each address gets an equal share of the time that is left.
func (p *Proxy) dialChecked(ctx context.Context, addrs []netip.Addr, port string) (net.Conn, error) {
	deadline := time.Now().Add(dialTimeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	var first error
	for i, a := range addrs {
		share := max(time.Until(deadline)/time.Duration(len(addrs)-i), minDialShare)
		one, done := context.WithTimeout(ctx, share)
		conn, err := p.dial(one, "tcp", net.JoinHostPort(a.String(), port))
		done()
		if err == nil {
			return conn, nil
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	if first == nil {
		first = errNoAddress
	}
	return nil, first
}
