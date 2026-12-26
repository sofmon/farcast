package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// The router's warnings (ADR 0024 M3b.12, S2b): what this machine holds
// that needs a human, said by every command the router runs past
// config.Load, help and version among them, on stderr, before the command
// runs. Each line names the instance or the pending entry, the role or the
// kind, and a day count or a date, and nothing else of the record. They are
// told from the records and from public certificates: the instances'
// metadata.yaml, the pending entries' pending.yaml, and the tunnel's two
// certificates of each connected instance, with the one of the authority behind
// them where they end soon (tunnelWarning), are read; nothing
// under identity/ is opened or stat'ed, and no key is read.
const (
	// msgAnchorEndedWarning and msgAnchorEndsWarning are a certificate-route
	// role's anchor on this machine that has ended, or that ends within 45
	// days, as the record's AnchorNotAfter says. 'device renew' is M3b.16's.
	msgAnchorEndedWarning = "instance %q's %s anchor on this machine ended on %s; 'farcast device renew %s' renews it, from M3b.16"
	msgAnchorEndsWarning  = "instance %q's %s anchor on this machine ends in %d days (%s); 'farcast device renew %s' renews it, from M3b.16"
	// msgPendingInstallWarning and msgPendingDeviceAddWarning are a pending
	// entry that has waited pendingStaleAfter or more. install's
	// --coordinates and --abandon are built (ADR 0024 M3b.14); device add
	// is M3b.16's.
	msgPendingInstallWarning   = "pending install %q has waited since %s (%d days); 'farcast install --name %s --coordinates <line>' resumes it and 'farcast install --name %s --abandon' removes it"
	msgPendingDeviceAddWarning = "pending device add %q has waited since %s (%d days); 'farcast device add %s' resumes it and 'farcast device add %s --abandon' removes it, from M3b.16"
)

// routerWarning is one warning as a value: the code --events says, whom it
// is about, and what else its text holds.
type routerWarning struct {
	code  string
	about warningOf
	// date is the anchor's end, or the day the entry was made, and days how
	// long until the one or since the other.
	date string
	days int
	// authority is the day when the instance's own authority ends, where that is
	// too soon to make the tunnel's certificates new.
	authority string
}

// text is the warning in words. A pending entry's name is one 'farcast
// install' accepts, so each remedy takes it as it is. An instance's can be
// any directory's: in its remedy, a command to run, it is quoted where
// config.ValidateInstanceName refuses it.
func (w routerWarning) text() string {
	name := w.about.instance
	switch {
	case w.code == warnPendingStale && w.about.entry == staleDevice:
		return fmt.Sprintf(msgPendingDeviceAddWarning, name, w.date, w.days, name, name)
	case w.code == warnPendingStale:
		return fmt.Sprintf(msgPendingInstallWarning, name, w.date, w.days, name, name)
	}
	arg := name
	if config.ValidateInstanceName(name) != nil {
		arg = strconv.Quote(name)
	}
	last := fmt.Sprintf(msgTunnelNoRenew, w.authority, arg)
	switch w.code {
	case warnAnchorExpired:
		return fmt.Sprintf(msgAnchorEndedWarning, name, w.about.role, w.date, arg)
	case warnTunnelExpired:
		if w.authority != "" {
			return fmt.Sprintf(msgTunnelEndedLastWarning, name, w.date, last)
		}
		return fmt.Sprintf(msgTunnelEndedWarning, name, w.date, arg)
	case warnTunnelExpiring:
		if w.authority != "" {
			return fmt.Sprintf(msgTunnelEndsLastWarning, name, w.days, w.date, last)
		}
		return fmt.Sprintf(msgTunnelEndsWarning, name, w.days, w.date, arg)
	}
	return fmt.Sprintf(msgAnchorEndsWarning, name, w.about.role, w.days, w.date, arg)
}

// The kinds of pending entry a stale one is said to be.
const (
	staleInstall = "install"
	staleDevice  = "device"
)

// routerWarnings is every warning the router prints before a command runs,
// graded at now: per instance on this machine, a line for each
// certificate-route role whose anchor has ended or ends within 45 days
// (instanceWarnings), and one for the tunnel's certificates that have ended or
// end within 21 days (tunnelWarning); then a line for each pending install or
// device add that is stale (pendingWarning). A list that fails, and an entry that cannot be
// read or is refused, gives no warning: the command that reads it says why.
func routerWarnings(dir config.Dir, now time.Time) []routerWarning {
	var out []routerWarning
	if names, err := dir.ListInstances(); err == nil {
		for _, name := range names {
			out = append(out, instanceWarnings(dir, name, now)...)
		}
	}
	if names, err := dir.ListPending(); err == nil {
		for _, name := range names {
			if w, ok := pendingWarning(dir, name, now); ok {
				out = append(out, w)
			}
		}
	}
	return out
}

// instanceWarnings is instance name's warnings at now: none when its
// metadata.yaml is not a plain file (config's CheckInstanceRecordFile, so a
// FIFO in its place is never opened), cannot be read, or holds an identity
// farcast refuses (checkRecordIdentity). ListInstances lists any directory,
// so name may be one 'farcast install' would refuse (routerWarning.text).
func instanceWarnings(dir config.Dir, name string, now time.Time) []routerWarning {
	if dir.CheckInstanceRecordFile(name) != nil {
		return nil
	}
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil || checkRecordIdentity(name, meta) != nil {
		return nil
	}
	var out []routerWarning
	for _, a := range anchorEnds(meta, now) {
		w := routerWarning{about: warningOf{instance: name, role: a.Role}, date: a.NotAfter.UTC().Format("2006-01-02"), days: a.Days}
		switch a.Grade {
		case anchorExpired:
			w.code = warnAnchorExpired
		case anchorExpiring:
			w.code = warnAnchorExpiring
		default:
			continue
		}
		out = append(out, w)
	}
	if w, ok := tunnelWarning(dir, name, meta, now); ok {
		out = append(out, w)
	}
	return out
}

// pendingWarning is pending entry name's warning at now, and whether there
// is one: none when it is not stale (pendingStale), cannot be read or is
// refused (config's LoadPending, which refuses a pending.yaml that is not a
// plain file before it opens it), or is of a kind farcast does not write.
// ListPending keeps only names 'farcast install' accepts.
func pendingWarning(dir config.Dir, name string, now time.Time) (routerWarning, bool) {
	p, err := dir.LoadPending(name)
	if err != nil || !pendingStale(p.CreatedAt, now) {
		return routerWarning{}, false
	}
	w := routerWarning{code: warnPendingStale, about: warningOf{instance: name},
		date: p.CreatedAt.UTC().Format("2006-01-02"), days: int(now.Sub(p.CreatedAt) / (24 * time.Hour))}
	switch p.Kind {
	case config.PendingInstall:
		w.about.entry = staleInstall
	case config.PendingDeviceAdd:
		w.about.entry = staleDevice
	default:
		return routerWarning{}, false
	}
	return w, true
}
