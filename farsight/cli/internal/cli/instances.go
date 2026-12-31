package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// instancesCommand lists the instances this machine holds, from their local
// records alone.
type instancesCommand struct {
	// Seams: the clock and the build stamp.
	now   func() time.Time
	stamp func() buildStamp
}

func newInstancesCommand() *instancesCommand { return &instancesCommand{} }

func (*instancesCommand) Name() string     { return "instances" }
func (*instancesCommand) Synopsis() string { return "List the instances this machine holds" }

func (*instancesCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast instances

List every instance this machine holds, from each one's local record alone:
its status, region, cost limit, which of FarCast's components the record says
were deployed, how many keepers are enrolled, whether a reader identity is
recorded and how far it is set up ('farcast reader'), and its identity: the
route each role is on, the roles this machine holds keys for, and how near
its anchor is to its end (ok, expiring within 45 days, expired, or none where
no role is on the certificate route). It also lists the pending installs and
device adds on this machine, with their state and age, stale after 7 days,
from each one's pending.yaml, never the keys beside it. With -o json it also
names the parts of a whole FarCast that each record does not show up, and
says of each whether its cluster may have been asked for: "cluster_asked" is
false only where a release would say that none was.

It says of each whether another farcast is at work on it now: an install, its
abandon or a release under way in another window or in the FarSight app, or one
that went on after its window was closed. Such a one finishes, and records what
it did, and until then no second one begins beside it.

It opens no credential, no kubeconfig, no CA key, no reader key, no
device key and no keyring, and touches no network: whether a role's keys are
on this machine is told by stats alone, of the identity store's role
directories on the certificate route, of reader.key for an uploaded reader
key, and of credentials.yaml for the installer's key. A record that names no
identity route, which a farcast before M3b.7 wrote, is listed with its error.`)
}

// msgPinGCloudRetired is what 'instances pin-gcloud' says since ADR 0023 M2
// (design §7.4): a usage error, exit 2. Its --account flag went at M2.9a
// (design A37-11), so the flag parser refuses that form before Run.
const msgPinGCloudRetired = "pin-gcloud was retired by ADR 0023 M2: farcast reads each instance's cluster as its own read-only service account ('farcast reader init'), so there is no gcloud account to pin."

func (c *instancesCommand) SetFlags(*flag.FlagSet) {}

func (c *instancesCommand) ensureDefaults() {
	if c.now == nil {
		c.now = time.Now
	}
	if c.stamp == nil {
		c.stamp = currentStamp
	}
}

func (c *instancesCommand) Run(_ context.Context, env *Env, args []string) error {
	c.ensureDefaults()
	// The retired pin, with or without an instance, writes nothing and says
	// why.
	if len(args) > 0 && args[0] == "pin-gcloud" {
		return usagef("%s", msgPinGCloudRetired)
	}
	if len(args) > 0 {
		return usagef("instances takes no arguments; got %q", args[0])
	}
	names, err := env.ConfigDir.ListInstances()
	if err != nil {
		return fmt.Errorf("list the instances on this machine: %w", err)
	}
	// A pending store config refuses, a symbolic link in pending/ among
	// it, fails the command as a refused instances directory does: no kind
	// of its own, so internal (ADR 0024 M3b.12, C5).
	pending, err := env.ConfigDir.ListPending()
	if err != nil {
		return fmt.Errorf("list the pending installs on this machine: %w", err)
	}
	now := c.now()
	res := instancesResult{Schema: worldSchema, GeneratedAt: wireTime(now.UTC().Truncate(time.Second)), FarCast: c.stamp(),
		Instances: make([]instanceEntry, 0, len(names)), Pending: make([]pendingEntry, 0, len(pending))}
	for _, name := range names {
		var e instanceEntry
		busy := busyDuring(env.ConfigDir, name, func() { e = instanceEntryOf(env.ConfigDir, name, now) })
		e.Busy = busy
		res.Instances = append(res.Instances, e)
	}
	for _, name := range pending {
		var e pendingEntry
		busy := busyDuring(env.ConfigDir, name, func() { e = pendingEntryOf(env.ConfigDir, name, now) })
		e.Busy = busy
		res.Pending = append(res.Pending, e)
	}
	return env.Printer.Print(res)
}

// busyDuring reports whether a farcast was at work on name as read read its
// files: before it or after it. One that ended in between would otherwise be
// listed with its record as it was at work and as busy no more, which reads as
// a run that died.
func busyDuring(dir config.Dir, name string, read func()) bool {
	before := dir.RunInProgress(name)
	read()
	return before || dir.RunInProgress(name)
}

// instanceEntryOf is one instance as its record states it, or why the
// record could not be read. now grades its anchor.
func instanceEntryOf(dir config.Dir, name string, now time.Time) instanceEntry {
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		return instanceEntry{Name: name, Error: &sectionProblem{Kind: kindRecordUnreadable, Message: recordError(name, err).Error()}}
	}
	// A record farcast does not read (ADR 0024 M3b.7): one that names no
	// identity route, which a farcast before M3b.7 wrote, or whose identity
	// config refuses. It is shown as an unreadable one is, with its kind,
	// under the listing's name: the record's own name field is not checked
	// here, and may name another instance.
	if err := checkRecordIdentity(name, meta); err != nil {
		return instanceEntry{Name: name, Error: &sectionProblem{Kind: kindCredentialMissing, Message: err.Error()}}
	}
	// The roles this machine holds keys for, by stats alone (ADR 0024
	// M3b.12), and on the certificate route the reader's state from the
	// same open of the identity store; on any other route the reader's
	// state is readerStateOf's. Either failure is the entry's.
	held, reader, err := heldRoles(dir, name, meta)
	if err != nil {
		return instanceEntry{Name: name, Error: &sectionProblem{Kind: kindRecordUnreadable, Message: err.Error()}}
	}
	if routeOf(meta, config.RoleReader) != config.RouteCertificate {
		if reader, err = readerStateOf(dir, name, meta); err != nil {
			return instanceEntry{Name: name, Error: &sectionProblem{Kind: kindRecordUnreadable, Message: err.Error()}}
		}
	}
	e := instanceEntry{
		Name: name, Provider: meta.Provider, Region: meta.Region, Status: meta.Status,
		CostLimit: &costLimitEntry{
			Cents: cents(meta.CostLimit.Amount), Currency: meta.CostLimit.Currency, Period: meta.CostLimit.Period,
		},
		CloudLogging: cloudLoggingOf(meta.CloudLogging),
		Components: &componentsEntry{
			FatLine:   meta.FatLineDeployed,
			Kernel:    meta.Kernel != nil && meta.Kernel.Deployed,
			Keyholder: meta.Keyholder != nil && meta.Keyholder.Deployed,
		},
		Missing:  missingParts(meta),
		Reader:   reader,
		Identity: &identityEntry{Routes: routesOf(meta), Roles: held, Anchor: anchorGrade(meta, now)},

		ClusterAsked: clusterAsked(dir, name, meta),
	}
	for _, k := range meta.Keepers {
		if !k.Revoked {
			e.Keepers++
		}
	}
	return e
}

// The reader states 'instances' reports (design §8.2): how far an instance's
// read-only identity is set up, each step 'farcast reader' takes.
const (
	readerNone        = "none"         // no reader recorded: 'reader init'
	readerKeyMissing  = "key_missing"  // recorded, and reader.key is not on this machine
	readerNotUploaded = "not_uploaded" // no key id recorded: the Cloud Shell script, then 'reader record'
	readerNotGranted  = "not_granted"  // not verified read-only: 'reader grant'
	readerGranted     = "granted"      // the read commands read as it
)

// readerStateOf is how far an instance's reader is set up, from its record
// and whether reader.key exists, which is told by a stat and never by opening
// the file. A key file whose presence cannot be told is an error naming it
// relative to the config directory, as an unreadable record is.
//
// On the certificate route (ADR 0024 M3b.7) it is certificateReaderState's:
// told from the record and the identity store's open and the reader role's
// RoleState, which stat, never by opening a key; there, key_missing means
// the record holds no reader, or this machine holds no reader keys for the
// instance. A reader on any other route openRole refuses, but none (the
// public-key route, or the Google-made-key route, which is the writer's), is
// no uploaded-key reader and has no state: the error is openRole's own
// refusal of it (readerRouteRefused), which matches errCredentialMissing and
// names no command, since 'reader init', 'reader record' and 'reader grant'
// each refuse it too.
func readerStateOf(dir config.Dir, name string, meta *config.InstanceMetadata) (string, error) {
	if routeOf(meta, config.RoleReader) == config.RouteCertificate {
		return certificateReaderState(dir, name, meta)
	}
	if err := readerRouteRefused(name, meta); err != nil {
		return "", err
	}
	if meta.Reader == nil {
		return readerNone, nil
	}
	exists, err := readerKeyHere(dir, name)
	if err != nil {
		return "", err
	}
	switch {
	case !exists:
		return readerKeyMissing, nil
	case meta.Reader.KeyID == "":
		return readerNotUploaded, nil
	case meta.Reader.GrantedAt.IsZero():
		return readerNotGranted, nil
	}
	return readerGranted, nil
}

// readerKeyHere reports whether instance name's reader.key is on this
// machine, told by a stat and never by opening it. A key file whose
// presence cannot be told is an error naming it relative to the config
// directory, with the stat's own words and not the absolute path they carry.
func readerKeyHere(dir config.Dir, name string) (bool, error) {
	exists, err := dir.ReaderKeyExists(name)
	if err != nil {
		return false, statRefused(name, "reader.key", err)
	}
	return exists, nil
}

// installerKeyHere reports whether instance name's credentials.yaml, the
// installer's key, is on this machine, told by a stat and never by opening
// it, worded as readerKeyHere words its own.
func installerKeyHere(dir config.Dir, name string) (bool, error) {
	exists, err := dir.InstanceCredentialsExist(name)
	if err != nil {
		return false, statRefused(name, "credentials.yaml", err)
	}
	return exists, nil
}

// statRefused is a stat of instance name's file that failed for another
// reason than its absence: the file relative to the config directory, and
// the stat's own words without the absolute path they carry.
func statRefused(name, file string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fmt.Errorf("%s could not be checked: %v", filepath.Join("instances", name, file), err)
}

// pendingStaleAfter is how long a pending install or device add waits
// before 'instances' marks it stale and the router warns of it (ADR 0024
// M3b.12, R18b).
const pendingStaleAfter = 7 * 24 * time.Hour

// pendingStale reports whether a pending entry made at created is stale at
// now: at or past pendingStaleAfter.
func pendingStale(created, now time.Time) bool {
	return !now.Before(created.Add(pendingStaleAfter))
}

// pendingEntryOf is one pending install or device add as its pending.yaml
// states it, or why it could not be read (pendingError): its kind and
// state, config's words, when it began, to the second, and whether it is
// stale at now. It never says the entry's project, region, cost limit,
// drawn IDs, route or project number, and never looks under its identity/.
// An entry with no pending.yaml is pending_unrecorded, not
// record_unreadable: there is nothing to restore. Alone it is an install
// that stopped as it began, which an abandon removes; beside a record it is
// what a hand-off left, which 'install --coordinates' finishes and an
// abandon refuses.
func pendingEntryOf(dir config.Dir, name string, now time.Time) pendingEntry {
	p, err := dir.LoadPending(name)
	if err != nil {
		kind := kindRecordUnreadable
		if pendingUnrecorded(err) {
			kind = kindPendingUnrecorded
		}
		return pendingEntry{Name: name, Error: &sectionProblem{Kind: kind, Message: pendingError(name, err).Error()}}
	}
	return pendingEntry{
		Name: name, Kind: string(p.Kind), State: string(p.State),
		Since: wireTime(p.CreatedAt.UTC().Truncate(time.Second)), Stale: pendingStale(p.CreatedAt, now),
	}
}

// pendingUnrecorded reports whether err, LoadPending's, is an entry that is
// there with no pending.yaml in it, which an install that stopped as it
// began leaves. An entry that is not there (ErrNoPending) is not one.
func pendingUnrecorded(err error) bool {
	return errors.Is(err, fs.ErrNotExist) && !errors.Is(err, config.ErrNoPending)
}

// pendingError is why a pending entry's pending.yaml could not be read,
// recordError's rule for pending/<name>/pending.yaml: a file error by its
// system error alone; a file that does not parse by the kind of fault and
// its line (config.ParseFault), never the parser's words, which can quote
// the file's lines and so its project and its drawn IDs; a record config
// refuses, or an unsafe path, in config's own words, which name a field or
// a relative path and never a value; anything else as not parsed.
func pendingError(name string, err error) error {
	rel := filepath.Join("pending", name, "pending.yaml")
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s could not be read: %v", rel, pe.Err)
	}
	if fault, ok := config.ParseFault(err); ok {
		return fmt.Errorf("%s could not be parsed: %s", rel, fault)
	}
	if errors.Is(err, config.ErrPendingRecord) || errors.Is(err, config.ErrUnsafePath) {
		return err
	}
	return fmt.Errorf("%s could not be parsed", rel)
}

// instancesResult is 'farcast instances -o json', schema 3 (ADR 0024
// M3b.12): each instance with its identity, and the pending installs and
// device adds. A member that is added joins this schema, as missing, busy and
// cluster_asked did: a reader passes over a member it does not know, and none
// that was there changed its meaning. Project ids, project numbers, cluster names,
// endpoints, addresses, drawn IDs and the reader's account itself are never in
// it.
type instancesResult struct {
	Schema      int             `json:"schema"`
	GeneratedAt wireTime        `json:"generated_at"`
	FarCast     buildStamp      `json:"farcast"`
	Instances   []instanceEntry `json:"instances"`
	Pending     []pendingEntry  `json:"pending"`
}

// pendingEntry is one pending install or device add: its name, kind, state,
// when it began and whether it is stale; or its name and why its record
// could not be read.
type pendingEntry struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	State string   `json:"state"`
	Since wireTime `json:"since"`
	Stale bool     `json:"stale"`
	// Busy is whether a farcast is at work on it now, as on an instance.
	Busy  bool            `json:"busy"`
	Error *sectionProblem `json:"error,omitempty"`
}

// MarshalJSON keeps an unreadable entry to its name, whether a farcast is at
// work on it, and its error, as instanceEntry's does.
func (e pendingEntry) MarshalJSON() ([]byte, error) {
	type plain pendingEntry
	if e.Error != nil {
		return marshalJSON(struct {
			Name  string          `json:"name"`
			Busy  bool            `json:"busy"`
			Error *sectionProblem `json:"error"`
		}{e.Name, e.Busy, e.Error})
	}
	return marshalJSON(plain(e))
}

// instanceEntry is one instance: what its record says, and what this machine
// holds for it. Missing are the parts of a whole FarCast that the record does
// not show up (missingParts), empty for a whole one: a part whose apply
// failed is in Components, as deployed, and in Missing.
type instanceEntry struct {
	Name         string           `json:"name"`
	Provider     string           `json:"provider,omitempty"`
	Region       string           `json:"region,omitempty"`
	Status       string           `json:"status,omitempty"`
	CostLimit    *costLimitEntry  `json:"cost_limit,omitempty"`
	CloudLogging string           `json:"cloud_logging,omitempty"`
	Components   *componentsEntry `json:"components,omitempty"`
	Missing      []string         `json:"missing"`
	Keepers      int              `json:"keepers"`
	Reader       string           `json:"reader"`
	Identity     *identityEntry   `json:"identity,omitempty"`
	// ClusterAsked is whether its cluster may have been asked for, and so be
	// there and bill. It is false only where a release says that none was
	// (clusterAsked): the status does not tell, since one at provisioning or
	// deleting may be of either sort.
	ClusterAsked bool `json:"cluster_asked"`
	// Busy is whether a farcast is at work on it now (config's RunInProgress):
	// an install, or a release. It is told apart from the record, which looks
	// the same while a run waits for Google and after one died.
	Busy  bool            `json:"busy"`
	Error *sectionProblem `json:"error,omitempty"`
}

// MarshalJSON keeps an unreadable entry to its name, whether a farcast is at
// work on it, which its record does not say, and its error: the listing says
// nothing it did not read, and a zero is not a reading. That its cluster may
// have been asked for it does say, since nobody knows that none was.
func (e instanceEntry) MarshalJSON() ([]byte, error) {
	type plain instanceEntry
	if e.Error != nil {
		return marshalJSON(struct {
			Name         string          `json:"name"`
			ClusterAsked bool            `json:"cluster_asked"`
			Busy         bool            `json:"busy"`
			Error        *sectionProblem `json:"error"`
		}{e.Name, true, e.Busy, e.Error})
	}
	return marshalJSON(plain(e))
}

type costLimitEntry struct {
	Cents    int64  `json:"cents"`
	Currency string `json:"currency"`
	Period   string `json:"period"`
}

// componentsEntry is what the local record says was deployed, not what is
// running: 'world' reads that.
type componentsEntry struct {
	FatLine   bool `json:"fatline"`
	Kernel    bool `json:"kernel"`
	Keyholder bool `json:"keyholder"`
}

func (r instancesResult) Human(w io.Writer) error {
	if len(r.Instances) == 0 && len(r.Pending) == 0 {
		fprintln(w, "No instances on this machine. 'farcast install' provisions one.")
		return nil
	}
	if len(r.Instances) == 0 {
		fprintln(w, "No instances on this machine yet.")
	} else {
		r.humanInstances(w)
	}
	if len(r.Pending) == 0 {
		return nil
	}
	fprintln(w, "\nPending installs and device adds (not yet instances):")
	fprintf(w, "%-18s %-12s %-22s %s\n", "NAME", "KIND", "STATE", "SINCE")
	for _, p := range r.Pending {
		if p.Error != nil {
			fprintf(w, "%-18s %s: %s%s\n", terminalText(p.Name), p.Error.Kind, terminalText(p.Error.Message), busyWords(p.Busy))
			continue
		}
		since := time.Time(p.Since).UTC()
		age := int(time.Time(r.GeneratedAt).Sub(since) / (24 * time.Hour))
		line := fmt.Sprintf("%s (%s)", since.Format("2006-01-02"), plural(max(age, 0), "day", "days"))
		if p.Stale {
			line += " · stale"
		}
		line += busyWords(p.Busy)
		fprintf(w, "%-18s %-12s %-22s %s\n", terminalText(p.Name), terminalText(strings.ReplaceAll(p.Kind, "_", " ")),
			terminalText(strings.ReplaceAll(p.State, "_", " ")), line)
	}
	return nil
}

// busyWords ends the line of a name that a farcast is at work on.
func busyWords(busy bool) string {
	if busy {
		return " · a farcast is at work on it now"
	}
	return ""
}

// humanInstances is the instances' table: one row each, an unreadable one
// as its kind and message, and the reader's cell followed by its anchor's
// grade where it is expiring or expired.
func (r instancesResult) humanInstances(w io.Writer) {
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	fprintf(w, "%-18s %-12s %-16s %-18s %-8s %-8s %-8s %-8s %s\n",
		"NAME", "STATUS", "REGION", "LIMIT", "FATLINE", "KERNEL", "STORAGE", "KEEPERS", "READER")
	for _, e := range r.Instances {
		if e.Error != nil {
			fprintf(w, "%-18s %s: %s%s\n", terminalText(e.Name), e.Error.Kind, terminalText(e.Error.Message), busyWords(e.Busy))
			continue
		}
		limit := fmt.Sprintf("%s %.0f/%s", e.CostLimit.Currency, float64(e.CostLimit.Cents)/100, e.CostLimit.Period)
		reader := strings.ReplaceAll(e.Reader, "_", " ")
		if e.Identity != nil && (e.Identity.Anchor == anchorExpiring || e.Identity.Anchor == anchorExpired) {
			reader += " · anchor " + e.Identity.Anchor
		}
		reader += busyWords(e.Busy)
		fprintf(w, "%-18s %-12s %-16s %-18s %-8s %-8s %-8s %-8d %s\n",
			terminalText(e.Name), terminalText(e.Status), terminalText(e.Region), terminalText(limit),
			yes(e.Components.FatLine), yes(e.Components.Kernel), yes(e.Components.Keyholder), e.Keepers,
			reader)
	}
}
