package fatline

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/sofmon/farcast/fatline/internal/proxy"
)

// SetTunnelLimits shortens s's limits on the public tunnel, for package
// fatline_test. It must be called before Serve.
func SetTunnelLimits(s *Server, header, idle time.Duration, waiting int) {
	s.limits = tunnelLimits{header: header, idle: idle, waiting: waiting}
}

// SetEgressLimits shortens s's limits on the egress listener. It must be called
// before Serve.
func SetEgressLimits(s *Server, header, idle time.Duration, waiting int) {
	s.egressLimits.header, s.egressLimits.idle, s.egressLimits.waiting = header, idle, waiting
}

// SetEgressWorld gives s's egress proxy a resolver and a dialer of the test's.
// It must be called before Serve.
func SetEgressWorld(s *Server, resolve func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string, string) (net.Conn, error)) {
	s.egress = s.newEgress(resolve, dial)
}

// DefaultTunnelLimits are the limits a deployment runs with.
func DefaultTunnelLimits() (header, idle time.Duration, waiting int) {
	l := defaultTunnelLimits
	return l.header, l.idle, l.waiting
}

// CallLimits are the limits on calls that a deployment runs with.
func CallLimits() proxy.CallLimits { return defaultCallLimits }
