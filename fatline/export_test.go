package fatline

import "time"

// SetTunnelLimits shortens s's limits on the public tunnel, for package
// fatline_test. It must be called before Serve.
func SetTunnelLimits(s *Server, header, idle time.Duration, waiting int) {
	s.limits = tunnelLimits{header: header, idle: idle, waiting: waiting}
}

// DefaultTunnelLimits are the limits a deployment runs with.
func DefaultTunnelLimits() (header, idle time.Duration, waiting int) {
	l := defaultTunnelLimits
	return l.header, l.idle, l.waiting
}
