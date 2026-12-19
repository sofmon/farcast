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
// told from the records alone: the instances' metadata.yaml and the pending
// entries' pending.yaml are read; nothing under identity/ is opened or
// stat'ed, and no key is read.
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

// routerWarnings is every warning the router prints before a command runs,
// graded at now: per instance on this machine, a line for each
// certificate-route role whose anchor has ended or ends within 45 days
// (anchorWarnings); then a line for each pending install or device add that
// is stale (pendingWarning). A list that fails, and an entry that cannot be
// read or is refused, gives no warning: the command that reads it says why.
func routerWarnings(dir config.Dir, now time.Time) []string {
	var lines []string
	if names, err := dir.ListInstances(); err == nil {
		for _, name := range names {
			lines = append(lines, anchorWarnings(dir, name, now)...)
		}
	}
	if names, err := dir.ListPending(); err == nil {
		for _, name := range names {
			if line := pendingWarning(dir, name, now); line != "" {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

// anchorWarnings is instance name's anchor warnings at now: none when its
// metadata.yaml is not a plain file (config's CheckInstanceRecordFile, so a
// FIFO in its place is never opened), cannot be read, or holds an identity
// farcast refuses (checkRecordIdentity). ListInstances lists any directory,
// so name may be one 'farcast install' would refuse: it is quoted in the
// line, and in the remedy, a command to run, it is quoted where
// config.ValidateInstanceName refuses it.
func anchorWarnings(dir config.Dir, name string, now time.Time) []string {
	if dir.CheckInstanceRecordFile(name) != nil {
		return nil
	}
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil || checkRecordIdentity(name, meta) != nil {
		return nil
	}
	arg := name
	if config.ValidateInstanceName(name) != nil {
		arg = strconv.Quote(name)
	}
	var lines []string
	for _, a := range anchorEnds(meta, now) {
		date := a.NotAfter.UTC().Format("2006-01-02")
		switch a.Grade {
		case anchorExpired:
			lines = append(lines, fmt.Sprintf(msgAnchorEndedWarning, name, a.Role, date, arg))
		case anchorExpiring:
			lines = append(lines, fmt.Sprintf(msgAnchorEndsWarning, name, a.Role, a.Days, date, arg))
		}
	}
	return lines
}

// pendingWarning is pending entry name's warning at now, or "" when it is
// not stale (pendingStale), cannot be read or is refused (config's
// LoadPending, which refuses a pending.yaml that is not a plain file before
// it opens it), or is of a kind farcast does not write. ListPending keeps
// only names 'farcast install' accepts, so the name in each remedy is one a
// command takes as it is.
func pendingWarning(dir config.Dir, name string, now time.Time) string {
	p, err := dir.LoadPending(name)
	if err != nil || !pendingStale(p.CreatedAt, now) {
		return ""
	}
	since := p.CreatedAt.UTC().Format("2006-01-02")
	days := int(now.Sub(p.CreatedAt) / (24 * time.Hour))
	switch p.Kind {
	case config.PendingInstall:
		return fmt.Sprintf(msgPendingInstallWarning, name, since, days, name, name)
	case config.PendingDeviceAdd:
		return fmt.Sprintf(msgPendingDeviceAddWarning, name, since, days, name, name)
	}
	return ""
}
