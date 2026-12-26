package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/fatline/identity"
)

// An instance's private tunnel has two certificates, FatLine's and the one this
// machine shows to it. Both last 90 days, and 'farcast redeploy' alone makes new
// ones. After that nothing goes through the tunnel: not connect, not usage, not
// the unlocking of storage. So every command warns three weeks before, and a
// command that needs the tunnel says what is wrong and names the cure, in place
// of a TLS library's words (docs/design/instance-certificates-design.md).

// tunnelWarnBefore is how long before their end the warnings begin.
const tunnelWarnBefore = 21 * 24 * time.Hour

const (
	msgTunnelEndedWarning = "the certificates of %q's private tunnel ended on %s, and nothing goes through it any more; 'farcast redeploy %s' makes them new"
	msgTunnelEndsWarning  = "the certificates of %q's private tunnel end in %d days (%s); 'farcast redeploy %s' makes them new"

	// The same two in the last 90 days of the instance's own authority, when
	// redeploy refuses. A new instance is the only cure there is.
	msgTunnelEndedLastWarning = "the certificates of %q's private tunnel ended on %s, and nothing goes through it any more; %s"
	msgTunnelEndsLastWarning  = "the certificates of %q's private tunnel end in %d days (%s); %s"

	// msgTunnelEnded is a dial that is not made, because this machine's own
	// certificate has ended.
	msgTunnelEnded = "this machine's certificate for the private tunnel of %q ended on %s; %s"
	// msgTunnelRefused is a dial that one of the two sides refused for the end of
	// a certificate. Two clocks that differ look the same.
	msgTunnelRefused = "a certificate of the private tunnel of %q has ended, or one of the two clocks is wrong: %w; %s"
	// msgTunnelPair is a certificate that lies beside another one's key: this
	// machine stopped between two renames, or two redeploys saved at once.
	msgTunnelPair = "this machine's certificate and key for the private tunnel of %q do not belong together, or are damaged: %w; %s"

	// The two cures.
	msgTunnelRenew   = "run 'farcast redeploy %s', which does not use the tunnel and makes both certificates new"
	msgTunnelNoRenew = "no new ones can be made, because the instance's own certificate authority ends on %s: 'farcast release %s', then 'farcast install'"
)

// tunnelNow is the clock that a dial of the tunnel holds its certificate to. It
// is a variable for the tests alone.
var tunnelNow = time.Now

// tunnelWarning is the warning about the tunnel's certificates of instance name,
// and whether there is one. It goes by whichever ends first. It reads the two
// certificates, which are public, and opens no key. Files that are missing or
// cannot be read give no warning: the command that needs them says why.
func tunnelWarning(dir config.Dir, name string, meta *config.InstanceMetadata, now time.Time) (routerWarning, bool) {
	if !meta.FatLineDeployed || meta.Status == config.InstanceDeleting {
		return routerWarning{}, false
	}
	client, server, err := dir.TunnelLeaves(name)
	if err != nil {
		return routerWarning{}, false
	}
	end, err := identity.EndOf(client)
	if err != nil {
		return routerWarning{}, false
	}
	other, err := identity.EndOf(server)
	if err != nil {
		return routerWarning{}, false
	}
	if other.Before(end) {
		end = other
	}
	if end.Sub(now) > tunnelWarnBefore {
		return routerWarning{}, false
	}
	w := routerWarning{code: warnTunnelExpiring, about: warningOf{instance: name}, date: end.UTC().Format(time.DateOnly), days: daysUntil(now, end)}
	if ca, err := dir.LoadInstanceCACert(name); err == nil {
		w.authority = lastAuthority(ca, now)
	}
	if now.After(end) {
		w.code = warnTunnelExpired
	}
	return w, true
}

// lastAuthority is the day when the instance's own authority ends, if that is
// too soon for a redeploy to make certificates, and "" otherwise.
func lastAuthority(caCertPEM []byte, now time.Time) string {
	end, err := identity.EndOf(caCertPEM)
	if err != nil || identity.CheckRenewal(caCertPEM, now) == nil {
		return ""
	}
	return end.UTC().Format(time.DateOnly)
}

// tunnelCure is the command that opens the tunnel of name again.
func tunnelCure(caCertPEM []byte, name string) string {
	if end := lastAuthority(caCertPEM, tunnelNow()); end != "" {
		return fmt.Sprintf(msgTunnelNoRenew, end, name)
	}
	return fmt.Sprintf(msgTunnelRenew, name)
}

// ownLeafUsable refuses a dial with a certificate of this machine's that has
// ended, or that has no key here, before anything is sent.
func ownLeafUsable(m config.MTLSMaterial, name string) error {
	if _, err := tls.X509KeyPair(m.ClientCertPEM, m.ClientKeyPEM); err != nil {
		return fmt.Errorf(msgTunnelPair, name, err, tunnelCure(m.CACertPEM, name))
	}
	end, err := identity.EndOf(m.ClientCertPEM)
	if err != nil {
		return err
	}
	if !tunnelNow().After(end) {
		return nil
	}
	return withKind(kindCredentialExpired, fmt.Errorf(msgTunnelEnded, name, end.UTC().Format(time.DateOnly), tunnelCure(m.CACertPEM, name)))
}

// serverLeafEnded reports whether this machine refused the other side's
// certificate because it has ended, by this machine's clock, or is not valid
// yet.
func serverLeafEnded(err error) bool {
	var invalid x509.CertificateInvalidError
	return errors.As(err, &invalid) && invalid.Reason == x509.Expired
}

// tunnelRefusal gives the failure of a dial its cure where a certificate has
// ended, and any other failure back as it is.
func tunnelRefusal(caCertPEM []byte, name string, err error) error {
	// This machine refused FatLine's, or FatLine refused this machine's.
	if !serverLeafEnded(err) && (!certificateRefused(err) || !strings.Contains(err.Error(), "expired")) {
		return err
	}
	return withKind(kindCredentialExpired, fmt.Errorf(msgTunnelRefused, name, err, tunnelCure(caCertPEM, name)))
}
