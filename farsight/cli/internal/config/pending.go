package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/goccy/go-yaml"
)

// The pending store's names, under the config root:
//
//	pending/              0700
//	  <name>/             0700  one pending install or device add
//	    pending.yaml      0600  the Pending record
//	    identity/         0700  the device's keys, made by devicekey
//	    credentials.yaml  0600  fallback 3's Google-made key, from verified
//
// It sits beside instances/, never in it, so a pending entry is no instance:
// ListInstances never lists one, and no command that takes an instance can
// open one by its name. Its keys move into the instance only at the hand-off
// (AdoptPending), after their enrolment is verified: AdoptPending refuses an
// entry that holds keys or a Google-made key, or whose record puts a role on
// the certificate route, until its state is PendingVerified.
const (
	pendingSubdir  = "pending"
	pendingFile    = "pending.yaml"
	identitySubdir = "identity"
)

// PendingKind is what began a pending entry.
type PendingKind string

// The pending kinds.
const (
	PendingInstall   PendingKind = "install"    // 'farcast install', before its record exists
	PendingDeviceAdd PendingKind = "device_add" // 'farcast device add' on a machine with no record of the instance
)

// PendingState is how far a pending entry has come.
type PendingState string

// The pending states, in their order.
const (
	// PendingKeysMade: the IDs are drawn and recorded, and the keys made, or
	// about to be: the record is written before devicekey makes the keys.
	// Fallback 3 makes no device keys: its entry holds no identity/, and
	// its writer's key is Google's, staged at PendingVerified.
	PendingKeysMade PendingState = "keys_made"
	// PendingSetupShown: the certificates, the setup block and the guide
	// were shown.
	PendingSetupShown PendingState = "setup_shown"
	// PendingCoordinatesReceived: the human's line came back.
	PendingCoordinatesReceived PendingState = "coordinates_received"
	// PendingVerified: every role this entry enrols passed D4's
	// verification. It is recorded before devicekey's EnrolmentVerified is
	// called for any of them, so a resume that finds it, and meets
	// devicekey's ErrNotEnrolling, has nothing left to verify.
	//
	// config cannot see devicekey's enrolling markers, so this state is the
	// only evidence of a verification it has, and the hand-off's caller keeps
	// the order: SavePending at PendingVerified, then EnrolmentVerified for
	// each role the entry enrols, then AdoptPending. A resume that finds an
	// entry at PendingVerified calls EnrolmentVerified for each of those roles
	// again before it hands off (a window already closed is no error there),
	// so no marker moves into the instance with the keys.
	PendingVerified PendingState = "verified"
)

// PendingDraw is the IDs a pending entry drew, recorded before anything that
// uses them is shown or made, so an abandoned entry can always print the
// teardown of what its setup created. Each is a non-secret coordinate.
type PendingDraw struct {
	Pool           string `yaml:"pool,omitempty"`
	ReaderProvider string `yaml:"reader_provider,omitempty"`
	WriterProvider string `yaml:"writer_provider,omitempty"`
	ReaderAccount  string `yaml:"reader_account,omitempty"`
	WriterAccount  string `yaml:"writer_account,omitempty"`
	NodeAccount    string `yaml:"node_account,omitempty"`
	ConditionTitle string `yaml:"condition_title,omitempty"`
}

// Pending is one pending install's or device add's record, pending.yaml.
//
// One secret is in pending.yaml, PlanKey, and it protects one value, the
// project's number, in a plan's digest; it opens nothing. The device's keys
// are in identity/ beside it, and fallback 3's Google-made key in
// credentials.yaml beside it, from PendingVerified (SavePendingCredentials,
// ADR 0024 M3b.14).
type Pending struct {
	Kind     PendingKind `yaml:"kind"`
	Name     string      `yaml:"name"`
	Provider string      `yaml:"provider"`
	Project  string      `yaml:"project,omitempty"`
	// ProjectOrigin is where Project came from: ProjectFromSetup, whose ID
	// was drawn with Draw's, or "" for one the operator named. Only an
	// install on the certificate route has a project its setup makes.
	ProjectOrigin ProjectOrigin `yaml:"project_origin,omitempty"`
	Region        string        `yaml:"region,omitempty"`
	CostLimit     CostLimit     `yaml:"cost_limit"`
	CreatedAt     time.Time     `yaml:"created_at"`
	State         PendingState  `yaml:"state"`
	Draw          PendingDraw   `yaml:"draw"`
	// Route is the route the entry enrols on: the certificate route, or a
	// fallback; never none.
	Route Route `yaml:"route"`
	// ProjectNumber is the project's number, from the human's line; "" until
	// it came back.
	ProjectNumber string `yaml:"project_number,omitempty"`
	// PlanKey keys the HMAC a plan of this install states its setup line by;
	// "" on an entry begun without one. It never leaves this file.
	PlanKey PlanKey `yaml:"plan_key,omitempty" json:"-"`
}

// The pending store's sentinels.
var (
	// ErrNoPending is a name with no pending entry. The error that carries
	// it matches fs.ErrNotExist too.
	ErrNoPending = errors.New("no pending install or device add by that name on this machine")
	// ErrPendingExists is a pending entry CreatePending would have made, and
	// that is already there.
	ErrPendingExists = errors.New("a pending install or device add by that name already exists on this machine")
	// ErrPendingRecord is a pending.yaml holding a value outside the shape
	// farcast writes it in, or naming another instance than its directory.
	// The error that carries it names the field, never the value.
	ErrPendingRecord = errors.New("the pending record is not one farcast writes")
	// ErrInstanceRecorded is a name that has an instance record on this
	// machine where only a pending entry may be.
	ErrInstanceRecorded = errors.New("the instance has a record on this machine")
	// ErrUnsafePath is a path in the pending store or an instance's
	// identity that is a symbolic link, or not a directory or file of its
	// own, or a directory other accounts can reach.
	ErrUnsafePath = errors.New("not a private directory or file of its own")
	// ErrPendingUnverified is a hand-off of a pending entry whose enrolment
	// is not recorded as verified (PendingVerified), while it holds keys or
	// its record puts a role on the certificate route: its keys would move
	// into the instance with their enrolment windows still open.
	ErrPendingUnverified = errors.New("the pending entry's enrolment is not recorded as verified")
)

// noPending is a missing pending entry, marked ErrNoPending.
type noPending struct{ name string }

func (e *noPending) Error() string {
	return fmt.Sprintf("instance %q: %v", e.name, ErrNoPending)
}
func (e *noPending) Unwrap() []error { return []error{ErrNoPending, fs.ErrNotExist} }

// pendingRefused is ErrPendingRecord, with what is wrong.
func pendingRefused(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrPendingRecord}, a...)...)
}

// PendingDir is the root of every pending entry on this machine.
func (d Dir) PendingDir() string { return filepath.Join(string(d), pendingSubdir) }

// pendingEntry is name's pending directory. Its callers validate name first.
func (d Dir) pendingEntry(name string) string { return filepath.Join(d.PendingDir(), name) }

// PendingIdentityDir is the directory a pending entry's keys are made in,
// <config>/pending/<name>/identity, for devicekey.Enrol. It refuses a name
// 'farcast install' would refuse before it builds the path, and a symbolic
// link, a non-directory or a directory other accounts can reach in place of
// pending/, pending/<name>/ or identity/, where each is there
// (ErrUnsafePath). It needs none of them to be there.
func (d Dir) PendingIdentityDir(name string) (string, error) {
	if err := ValidateInstanceName(name); err != nil {
		return "", err
	}
	if err := d.checkTree(d.PendingDir(), name, identitySubdir, true); err != nil {
		return "", err
	}
	return filepath.Join(d.pendingEntry(name), identitySubdir), nil
}

// checkTree checks root, root/name and root/name/sub with checkDir, private
// as given, each that is there, top down; the first one absent ends it, as
// nothing below it can be there.
func (d Dir) checkTree(root, name, sub string, private bool) error {
	for _, p := range []string{root, filepath.Join(root, name), filepath.Join(root, name, sub)} {
		present, err := d.checkDir(p, private)
		if err != nil {
			return err
		}
		if !present {
			return nil
		}
	}
	return nil
}

// checkDir reports whether path is there, refusing with ErrUnsafePath
// anything there but a real directory, read by Lstat so a symbolic link is
// never followed, and, when private, a directory whose mode lets another
// account in. Removing a directory needs it real only: a widened mode, which
// is when what it holds is exposed, does not keep that on disk. path is
// under d, and every error names it relative to d.
func (d Dir) checkDir(path string, private bool) (present bool, err error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, d.relPath(err)
	}
	if err := d.dirRefused(path, fi, private); err != nil {
		return false, err
	}
	return true, nil
}

// dirRefused is checkDir's refusal of fi, path's Lstat: ErrUnsafePath for a
// symbolic link, anything but a directory, and, when private, a directory
// whose mode lets another account in; nil otherwise.
func (d Dir) dirRefused(path string, fi fs.FileInfo, private bool) error {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link: %w", d.rel(path), ErrUnsafePath)
	case !fi.IsDir():
		return fmt.Errorf("%s is not a directory: %w", d.rel(path), ErrUnsafePath)
	case private && fi.Mode().Perm()&0o077 != 0:
		return fmt.Errorf("%s is mode %04o, which other accounts on this machine can reach: %w", d.rel(path), fi.Mode().Perm(), ErrUnsafePath)
	}
	return nil
}

// checkFile refuses with ErrUnsafePath anything at path but a regular file,
// read by Lstat, so a symbolic link is refused, not followed. Nothing there
// is no refusal: the read or the write that follows says so, or makes it.
// path is under d, and every error names it relative to d.
func (d Dir) checkFile(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return d.relPath(err)
	}
	return d.fileRefused(path, fi)
}

// fileRefused is checkFile's refusal of fi, path's Lstat: ErrUnsafePath for
// anything but a regular file; nil otherwise.
func (d Dir) fileRefused(path string, fi fs.FileInfo) error {
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is a symbolic link or not a file of its own: %w", d.rel(path), ErrUnsafePath)
	}
	return nil
}

// pendingPresent reports whether name has a pending entry, refusing an
// unsafe pending/ or pending/<name>/ (checkDir, private as given). name is
// validated by the caller.
func (d Dir) pendingPresent(name string, private bool) (bool, error) {
	present, err := d.checkDir(d.PendingDir(), private)
	if err != nil || !present {
		return false, err
	}
	return d.checkDir(d.pendingEntry(name), private)
}

// checkPending refuses a Pending that is not one farcast writes: a kind, a
// state or a route farcast does not write (none is not a pending route), a
// name 'farcast install' would refuse, and a project, a project number, a
// drawn ID or a plan key out of its shape, each checked where it is present,
// as CheckedIdentity checks the record's; two roles or two accounts sharing a
// drawn ID; and a project's origin farcast does not write, or a project the
// setup makes on anything but an install on the certificate route: a device
// add joins an instance whose project is there, and no other route has a
// setup that makes one. The error names the field, never the value.
func checkPending(p *Pending) error {
	if p == nil {
		return pendingRefused("no record")
	}
	switch p.Kind {
	case PendingInstall, PendingDeviceAdd:
	default:
		return pendingRefused("kind is neither %s nor %s", PendingInstall, PendingDeviceAdd)
	}
	if ValidateInstanceName(p.Name) != nil {
		return pendingRefused("name is not one 'farcast install' would create")
	}
	switch p.State {
	case PendingKeysMade, PendingSetupShown, PendingCoordinatesReceived, PendingVerified:
	default:
		return pendingRefused("state is not a pending state farcast writes")
	}
	if !p.Route.valid() || p.Route == RouteNone {
		return pendingRefused("route is not a route a pending entry enrols on")
	}
	switch {
	case !p.ProjectOrigin.valid():
		return pendingRefused("project_origin is not one farcast writes")
	case p.ProjectOrigin == ProjectFromSetup && p.Kind != PendingInstall:
		return pendingRefused("project_origin says the setup makes the project, which only a pending %s's does", PendingInstall)
	case p.ProjectOrigin == ProjectFromSetup && p.Route != RouteCertificate:
		return pendingRefused("project_origin says the setup makes the project, which only the %s route's does", RouteCertificate)
	}
	if err := checkShapes(pendingRefused, []shaped{
		{"project", p.Project, projectIDShape, shapeProject},
		{"project_number", p.ProjectNumber, projectNumberShape, shapeNumber},
		{"draw.pool", p.Draw.Pool, longIDShape, shapeLongID},
		{"draw.reader_provider", p.Draw.ReaderProvider, longIDShape, shapeLongID},
		{"draw.writer_provider", p.Draw.WriterProvider, longIDShape, shapeLongID},
		{"draw.reader_account", p.Draw.ReaderAccount, shortIDShape, shapeShortID},
		{"draw.writer_account", p.Draw.WriterAccount, shortIDShape, shapeShortID},
		{"draw.node_account", p.Draw.NodeAccount, shortIDShape, shapeShortID},
		{"draw.condition_title", p.Draw.ConditionTitle, shortIDShape, shapeShortID},
		{"plan_key", string(p.PlanKey), planKeyShape, shapePlanKey},
	}); err != nil {
		return err
	}
	if p.Draw.ReaderProvider != "" && p.Draw.ReaderProvider == p.Draw.WriterProvider {
		return pendingRefused("draw names one provider for both roles")
	}
	return distinctAccounts(pendingRefused, "draw", p.Draw.ReaderAccount, p.Draw.WriterAccount, p.Draw.NodeAccount)
}

// CreatePending makes name's pending entry, <config>/pending/<name>/ at
// 0700, and writes p into it as pending.yaml, 0600. The entry's directory is
// made with one exclusive mkdir, so of two commands beginning the same name
// at once one is refused with ErrPendingExists and nothing of the other's is
// touched. It makes no identity/: devicekey makes that, with the keys.
//
// It refuses, before it makes anything: a name 'farcast install' would
// refuse; a p that is not one farcast writes (ErrPendingRecord), or that
// names another instance; a name that already has an instance directory
// (ErrInstanceRecorded), because a name is pending or recorded, never both,
// but inside AdoptPending; and an unsafe pending/ (ErrUnsafePath). An
// entry whose pending.yaml could not be written is removed again.
func (d Dir) CreatePending(name string, p *Pending) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	if p.Name != name {
		return pendingRefused("it names another instance than %q", name)
	}
	if err := d.Ensure(); err != nil {
		return err
	}
	if _, err := os.Lstat(d.instanceDir(name)); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("instance %q: %w; a recorded instance is never pending", name, ErrInstanceRecorded)
	}
	if err := os.Mkdir(d.PendingDir(), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return d.fileErr("create %s", d.PendingDir(), err)
	}
	if _, err := d.checkDir(d.PendingDir(), true); err != nil {
		return err
	}
	entry := d.pendingEntry(name)
	if err := os.Mkdir(entry, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("instance %q: %w", name, ErrPendingExists)
		}
		return d.fileErr("create %s", entry, err)
	}
	data, err := yaml.Marshal(p)
	if err == nil {
		err = d.writeFileAtomic(filepath.Join(entry, pendingFile), data)
	}
	if err != nil {
		// The entry is this call's own and holds nothing: writeFileAtomic
		// removes its temporary file.
		_ = os.Remove(entry)
		return fmt.Errorf("write instance %q's pending record: %w", name, err)
	}
	return nil
}

// SavePending writes p over name's pending.yaml, whole or not at all
// (writeFileAtomic), at 0600. It refuses what CreatePending refuses of p and
// of the name, a name with no pending entry (ErrNoPending), and a symbolic
// link or anything but a private directory in place of pending/ or
// pending/<name>/, or anything but a file in place of pending.yaml
// (ErrUnsafePath).
func (d Dir) SavePending(name string, p *Pending) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	if p.Name != name {
		return pendingRefused("it names another instance than %q", name)
	}
	present, err := d.pendingPresent(name, true)
	if err != nil {
		return err
	}
	if !present {
		return &noPending{name: name}
	}
	path := filepath.Join(d.pendingEntry(name), pendingFile)
	if err := d.checkFile(path); err != nil {
		return err
	}
	data, err := yaml.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode instance %q's pending record: %w", name, err)
	}
	return d.writeFileAtomic(path, data)
}

// LoadPending reads name's pending.yaml, through readFile, so ObserveReads
// sees it. It reads strictly: a field this build does not know, or a key
// given twice, is refused. It refuses a name 'farcast install' would refuse
// before it builds a path, a name with no pending entry (ErrNoPending), an
// unsafe pending/, pending/<name>/ or pending.yaml (ErrUnsafePath), a
// record that is not one farcast writes (ErrPendingRecord), and a record that
// names another instance than its directory: a copied or renamed entry is
// not the entry it claims to be. No refusal quotes the file, which holds the
// plan key and the project's number (pendingParseError).
//
// An entry whose pending.yaml is missing is the read's fs.ErrNotExist, not
// ErrNoPending: the entry is there. Two stops leave one: a CreatePending
// that stopped between its mkdir and its write, with no record beside it,
// which an abandon removes; and a RemovePending that stopped inside its
// removal, which removes the entry's identity/, then its credentials.yaml,
// then pending.yaml, then the entry, beside the record of a hand-off whose
// keys have moved, which ResumeAdoption finishes. Since that order (ADR 0024
// M3b.14), no stop leaves keys or a Google-made key beside no pending.yaml.
func (d Dir) LoadPending(name string) (*Pending, error) { return d.loadPending(name, true) }

// LoadPendingToRemove is LoadPending for an abandon (ADR 0024 M3b.14, H7):
// it reads pending.yaml whatever the mode of pending/ and pending/<name>/, as
// PendingOnly and RemovePending accept a widened mode, so an abandon prints
// the exact teardown of an entry whose directories other accounts can reach
// before it removes them. The file's one secret, PlanKey, is no reason to
// refuse: it protects a project's number alone, reading it here shows it to
// nobody, and a refusal would only keep it on disk. It refuses all else
// LoadPending refuses: a symbolic link or anything but a real directory in
// place of pending/ or pending/<name>/, anything but a regular file in place
// of pending.yaml, and a record that is not one farcast writes or names
// another instance.
func (d Dir) LoadPendingToRemove(name string) (*Pending, error) { return d.loadPending(name, false) }

// loadPending is LoadPending's body, pending/ and pending/<name>/ checked
// private as given (checkDir).
func (d Dir) loadPending(name string, private bool) (*Pending, error) {
	if err := ValidateInstanceName(name); err != nil {
		return nil, err
	}
	present, err := d.pendingPresent(name, private)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, &noPending{name: name}
	}
	path := filepath.Join(d.pendingEntry(name), pendingFile)
	if err := d.checkFile(path); err != nil {
		return nil, err
	}
	data, err := d.readFile(path)
	if err != nil {
		return nil, err
	}
	var p Pending
	if err := yaml.UnmarshalWithOptions(data, &p, yaml.Strict()); err != nil {
		fault, _ := ParseFault(err)
		return nil, &pendingParseError{path: d.rel(path), fault: fault}
	}
	if err := checkPending(&p); err != nil {
		return nil, err
	}
	if p.Name != name {
		return nil, pendingRefused("%s names another instance than its directory", d.rel(path))
	}
	return &p, nil
}

// pendingParseError is a pending.yaml that does not parse: its path, relative
// to the config directory, and ParseFault's fault and position, "" for a
// fault ParseFault does not read. It holds nothing of the YAML library's
// error, whose text quotes the lines around the fault, and those can hold the
// plan key and the project's number: the hand-off's callers print what
// LoadPending returns, and nothing they unwrap it to says more.
type pendingParseError struct{ path, fault string }

func (e *pendingParseError) Error() string {
	return fmt.Sprintf("parse %s: %s", e.path, cmp.Or(e.fault, "a YAML error"))
}

// ListPending returns the names of the pending entries on this machine,
// sorted: each directory in pending/ whose name 'farcast install' would
// accept. A file, or a directory whose name it would refuse, is not an
// entry and is passed over, as ListInstances passes over a file in
// instances/. A symbolic link among them is refused (ErrUnsafePath):
// whatever it points at is not where farcast keeps keys. No pending/ is no
// entries.
func (d Dir) ListPending() ([]string, error) {
	names, link, err := d.pendingNames()
	if err == nil && link != "" {
		return nil, fmt.Errorf("%s is a symbolic link: %w", d.rel(filepath.Join(d.PendingDir(), link)), ErrUnsafePath)
	}
	return names, err
}

// ListPendingPastLinks is ListPending for a caller that asks of the other
// entries and passes over what it cannot read: a symbolic link among them is
// passed over, not refused. pending/ itself is held to what ListPending
// holds it to.
func (d Dir) ListPendingPastLinks() ([]string, error) {
	names, _, err := d.pendingNames()
	return names, err
}

// pendingNames is the entries of pending/ that install's names could be,
// sorted, and the first symbolic link among them, "" with none.
func (d Dir) pendingNames() (names []string, link string, err error) {
	present, err := d.checkDir(d.PendingDir(), true)
	if err != nil || !present {
		return nil, "", err
	}
	entries, err := os.ReadDir(d.PendingDir())
	if err != nil {
		return nil, "", d.relPath(err)
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			link = cmp.Or(link, e.Name())
			continue
		}
		if e.IsDir() && ValidateInstanceName(e.Name()) == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, link, nil
}

// PendingExists reports whether name has a pending entry. It refuses a name
// 'farcast install' would refuse before it builds a path, and a symbolic
// link or anything but a private directory in place of pending/ or
// pending/<name>/ (ErrUnsafePath). It reads no file.
func (d Dir) PendingExists(name string) (bool, error) {
	if err := ValidateInstanceName(name); err != nil {
		return false, err
	}
	return d.pendingPresent(name, true)
}

// PendingOnly is the abandon precondition: name has a pending entry, and no
// instance record. It refuses a name with no pending entry (ErrNoPending),
// and a name with a record, metadata.yaml in its instance directory
// (ErrInstanceRecorded): an abandon acts on a pending entry alone, never on
// a finished record, which is release's. An instance directory holding no
// record, which only an AdoptPending that stopped after its first step
// leaves, does not stop it. A symbolic link, or anything but a real
// directory, in place of pending/ or pending/<name>/ is refused
// (ErrUnsafePath); a widened mode is not, as an abandon removes what it
// exposes. It reads no file.
func (d Dir) PendingOnly(name string) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	exists, err := d.pendingPresent(name, false)
	if err != nil {
		return err
	}
	if !exists {
		return &noPending{name: name}
	}
	if _, err := os.Lstat(filepath.Join(d.instanceDir(name), metadataFile)); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("instance %q: %w; a recorded instance is released, not abandoned", name, ErrInstanceRecorded)
	}
	return nil
}

// RemovePending removes name's pending entry: identity/ with whatever keys
// are still in it, then credentials.yaml, fallback 3's staged key, then
// pending.yaml, then the entry with anything else in it, in that order (ADR
// 0024 M3b.14), so a stop anywhere never leaves keys or a key file beside no
// pending.yaml: what is left is abandoned again, its teardown printed from
// pending.yaml. It refuses a name 'farcast install' would refuse before it
// builds a path, a name with no pending entry (ErrNoPending), and a symbolic
// link or anything but a real directory in place of pending/,
// pending/<name>/ or identity/, or anything but a file in place of
// pending.yaml or credentials.yaml (ErrUnsafePath). A widened mode does not
// stop it: that is when the keys are exposed, and removing them is the fix.
//
// When the name has no record, it first removes the instance directory an
// AdoptPending that stopped after its first step left beside the entry
// (removeUnrecorded), which would otherwise read as an instance whose record
// is unreadable and keep the name from a new install. It removes it before
// the entry, so a stop between the two leaves an entry that is abandoned
// again. A record, and an instance directory holding anything else, it
// leaves as they are: a recorded instance is release's.
//
// Every check and removal in the entry goes through handles on the real
// directories (openPendingEntryRoots), never through pending/<name> by path
// again: an abandon acts on a pending/ other accounts may write (H7), and a
// symbolic link one of them puts at pending/<name> after the checks would
// otherwise send the removals to wherever it points, another instance's
// keys included. What is left in the entry is removed through the entry's
// root, and the entry, then empty, through pending/'s, so a link put at
// pending/<name> by then is only unlinked, and nothing outside the entry it
// opened is touched.
//
// It removes whatever real directory is at pending/<name> when it opens it,
// as the hand-off's callers, which checked a private entry, want; an
// abandon, which holds the entry it checked, calls RemovePendingIn.
func (d Dir) RemovePending(name string) error {
	return d.removePending(name, nil)
}

// RemovePendingIn is RemovePending for an abandon (ADR 0024 M3b.14, fix
// round 2) that holds held, its root on name's entry, opened at its checks
// by OpenPendingEntryToRemove: it removes that entry and no other. On a
// pending/ other accounts can write (H7), one of them can rename another
// real directory, another pending entry included, to pending/<name> after
// the abandon's checks, and RemovePending would take it. So once pending/
// and the entry are opened as RemovePending opens them, the entry must be
// held's directory (os.SameFile), or it is refused with ErrUnsafePath
// before anything is checked or removed. The removals then go through the
// entry's root, proven to be held's directory, in RemovePending's order,
// and the entry, then empty, through pending/'s root, which can only unlink
// a link or remove an empty directory: a directory with anything in it put
// at pending/<name> by then is not emptied, and its removal's failure is
// returned. pending/<name> gone is ErrNoPending, as RemovePending says it.
// A nil held is refused, with nothing removed.
func (d Dir) RemovePendingIn(name string, held *os.Root) error {
	if held == nil {
		return fmt.Errorf("remove instance %q's pending entry: no root on the entry was given", name)
	}
	return d.removePending(name, held)
}

// removePending is RemovePending, and with held set RemovePendingIn, whose
// entry must be held's directory (heldEntry) before anything is checked or
// removed.
func (d Dir) removePending(name string, held *os.Root) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	pending, entry, err := d.openPendingEntryRoots(name)
	if err != nil {
		return err
	}
	defer func() { _, _ = entry.Close(), pending.Close() }()
	base := d.pendingEntry(name)
	if held != nil {
		if err := d.heldEntry(base, held, entry); err != nil {
			return err
		}
	}
	for _, f := range []string{pendingFile, credentialsFile} {
		if err := d.checkFileIn(entry, base, f); err != nil {
			return err
		}
	}
	if err := d.checkDirIn(entry, base, identitySubdir); err != nil {
		return err
	}
	if err := d.removeUnrecorded(name); err != nil {
		return err
	}
	for _, r := range []struct{ step, name string }{
		{removeIdentity, identitySubdir},
		{removeCredentials, credentialsFile},
		{removeRecord, pendingFile},
	} {
		if err := stopRemovalAt(r.step); err != nil {
			return err
		}
		if err := entry.RemoveAll(r.name); err != nil {
			return fmt.Errorf("remove instance %q's pending entry: %w", name, d.inRoot(base, err))
		}
	}
	if err := stopRemovalAt(removeEntry); err != nil {
		return err
	}
	return d.removeEntry(name, pending, entry)
}

// heldEntry refuses entry, the root removePending opened on base, the
// pending entry's path, unless it is held's directory (os.SameFile): the
// entry the abandon checked, not another directory put at base after its
// checks. The refusal is ErrUnsafePath, naming base relative to d.
func (d Dir) heldEntry(base string, held, entry *os.Root) error {
	want, err := held.Stat(".")
	if err != nil {
		return d.inRoot(base, err)
	}
	got, err := entry.Stat(".")
	if err != nil {
		return d.inRoot(base, err)
	}
	if !os.SameFile(want, got) {
		return fmt.Errorf("%s is not the entry the abandon checked, as when another directory is put in its place: %w", d.rel(base), ErrUnsafePath)
	}
	return nil
}

// removeEntry is RemovePending's last removal: whatever is left in name's
// entry, through entry, its root, and then the entry, now empty, through
// pending, pending/'s root. pending/<name> gone by then is no error, as
// os.RemoveAll found it; a symbolic link there is unlinked, never followed.
func (d Dir) removeEntry(name string, pending, entry *os.Root) error {
	base := d.pendingEntry(name)
	left, err := rootNames(entry)
	if err != nil {
		return fmt.Errorf("remove instance %q's pending entry: %w", name, d.inRoot(base, err))
	}
	for _, n := range left {
		if err := entry.RemoveAll(n); err != nil {
			return fmt.Errorf("remove instance %q's pending entry: %w", name, d.inRoot(base, err))
		}
	}
	if err := pending.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove instance %q's pending entry: %w", name, d.inRoot(d.PendingDir(), err))
	}
	return nil
}

// OpenPendingEntryToRemove opens name's pending entry, pending/<name>/, as a
// root for an abandon's removals (ADR 0024 M3b.14, H7): RemovePending's
// checks of pending/ and of the entry (openPendingEntryRoots), whatever
// their mode, so a symbolic link or anything but a real directory in place
// of either is refused (ErrUnsafePath), and a link or another directory
// swapped in between a check and its open is refused too. What the abandon
// erases through it is the directory its checks saw, whatever is put at
// pending/<name> later, and RemovePendingIn, handed it, removes that
// directory or nothing. It refuses a name 'farcast install' would refuse
// before it builds a path, and a name with no entry (ErrNoPending). The
// caller closes the root.
func (d Dir) OpenPendingEntryToRemove(name string) (*os.Root, error) {
	if err := ValidateInstanceName(name); err != nil {
		return nil, err
	}
	pending, entry, err := d.openPendingEntryRoots(name)
	if err != nil {
		return nil, err
	}
	_ = pending.Close()
	return entry, nil
}

// openPendingEntryRoots opens pending/ and pending/<name>/ as roots, each
// checked as a removal checks it: a real directory whatever its mode, read
// by Lstat (pending/'s by its path, the entry's through pending/'s root), so
// a symbolic link in its place is refused, not followed; and the directory
// the open gave (os.SameFile), so a link or another directory put in its
// place between the Lstat and the open is refused too. pending/ or the entry
// not there is ErrNoPending; anything refused is ErrUnsafePath. name is
// validated by the caller, who closes both roots.
func (d Dir) openPendingEntryRoots(name string) (pending, entry *os.Root, err error) {
	pending, err = d.openRemovalRoot(nil, d.PendingDir(), name)
	if err != nil {
		return nil, nil, err
	}
	entry, err = d.openRemovalRoot(pending, d.pendingEntry(name), name)
	if err != nil {
		_ = pending.Close()
		return nil, nil, err
	}
	return pending, entry, nil
}

// openRemovalRoot opens path, under d, as a root: by its path when parent is
// nil, else by its last element in parent, a root on path's directory. It
// Lstats path the same way, refuses what dirRefused refuses, with any mode,
// and requires the opened root to be the directory the Lstat saw
// (os.SameFile). path not there is name's ErrNoPending. Every error names
// path relative to d.
func (d Dir) openRemovalRoot(parent *os.Root, path, name string) (*os.Root, error) {
	lstat, open := os.Lstat, os.OpenRoot
	arg := path
	if parent != nil {
		lstat, open, arg = parent.Lstat, parent.OpenRoot, filepath.Base(path)
	}
	missing := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return &noPending{name: name}
		}
		return d.inRoot(filepath.Dir(path), err)
	}
	fi, err := lstat(arg)
	if err != nil {
		return nil, missing(err)
	}
	if err := d.dirRefused(path, fi, false); err != nil {
		return nil, err
	}
	if f := removalOpenFault.Load(); f != nil {
		(*f)(path)
	}
	root, err := open(arg)
	if err != nil {
		return nil, missing(err)
	}
	opened, err := root.Stat(".")
	switch {
	case err != nil:
		err = d.inRoot(path, err)
	case !os.SameFile(fi, opened) || !opened.IsDir():
		err = fmt.Errorf("%s is not the directory its check found, as when another is put in its place: %w", d.rel(path), ErrUnsafePath)
	}
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}

// checkFileIn is checkFile for base/name, read through root, base's root.
func (d Dir) checkFileIn(root *os.Root, base, name string) error {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return d.inRoot(base, err)
	}
	return d.fileRefused(filepath.Join(base, name), fi)
}

// checkDirIn is checkDir, with any mode, for base/name, read through root,
// base's root: nothing there is no refusal.
func (d Dir) checkDirIn(root *os.Root, base, name string) error {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return d.inRoot(base, err)
	}
	return d.dirRefused(filepath.Join(base, name), fi, false)
}

// inRoot is err, which an os.Root on base returned, with the relative name
// its *fs.PathError carries made relative to d: base/name, as relPath names
// a path the os package was given whole. A path already absolute, or any
// other error, is relPath's.
func (d Dir) inRoot(base string, err error) error {
	if pe, ok := err.(*fs.PathError); ok && !filepath.IsAbs(pe.Path) {
		return &fs.PathError{Op: pe.Op, Path: d.rel(filepath.Join(base, pe.Path)), Err: pe.Err}
	}
	return d.relPath(err)
}

// rootNames lists root's own entries.
func rootNames(root *os.Root) ([]string, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Readdirnames(-1)
}

// RemovePending's removals, in their order, as removeFault names them.
const (
	removeIdentity    = "identity"
	removeCredentials = "credentials"
	removeRecord      = "pending.yaml"
	removeEntry       = "entry"
)

// removeFault, when set, is asked before each of RemovePending's removals
// whether to stop there, with the error it returns: the tests' crash windows
// inside an abandon or the hand-off's last step, as adoptFault is the
// hand-off's. Nil in product code.
var removeFault atomic.Pointer[func(step string) error]

// removalOpenFault, when set, is called with the directory's path between
// openRemovalRoot's Lstat and its open: the tests' swap of pending/ or of an
// entry between the check and the open it guards (os.SameFile). Nil in
// product code.
var removalOpenFault atomic.Pointer[func(path string)]

// stopRemovalAt is removeFault's answer for step: nil in product code.
func stopRemovalAt(step string) error {
	if f := removeFault.Load(); f != nil {
		return (*f)(step)
	}
	return nil
}

// PendingCredentialsExist reports whether name's pending entry holds
// credentials.yaml, fallback 3's staged Google-made key (ADR 0024 M3b.14).
// It stats the file by Lstat and never opens it, refusing anything there but
// a regular file, and a symbolic link or anything but a real directory in
// place of pending/ or pending/<name>/ (ErrUnsafePath), whatever their mode,
// as an abandon asks it. No entry is false.
func (d Dir) PendingCredentialsExist(name string) (bool, error) {
	if err := ValidateInstanceName(name); err != nil {
		return false, err
	}
	present, err := d.pendingPresent(name, false)
	if err != nil || !present {
		return false, err
	}
	return d.pendingKeyPresent(name)
}

// pendingKeyPresent reports whether name's entry, which is there, holds
// credentials.yaml, refusing anything there but a regular file (checkFile).
func (d Dir) pendingKeyPresent(name string) (bool, error) {
	path := filepath.Join(d.pendingEntry(name), credentialsFile)
	if err := d.checkFile(path); err != nil {
		return false, err
	}
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, d.relPath(err)
	}
	return true, nil
}

// SavePendingCredentials stages c, fallback 3's Google-made key, in name's
// pending entry as credentials.yaml, whole or not at all (writeFileAtomic),
// at 0600 (ADR 0024 M3b.14, H2): install writes it once the writer's reads
// confirmed the line's number, and saves PendingVerified after it; the
// hand-off moves it into the instance (AdoptPending) after the record and
// before the entry goes, so the record holds the key before any cluster
// call, and an abandon removes it before pending.yaml (RemovePending). It
// marshals c and reads none of its fields. It refuses a name 'farcast
// install' would refuse, no c, a name with no pending entry (ErrNoPending),
// a symbolic link or anything but a private directory in place of pending/
// or pending/<name>/, and anything but a file in place of credentials.yaml
// (ErrUnsafePath). Every error names its path relative to the config
// directory.
func (d Dir) SavePendingCredentials(name string, c *InstanceCredentials) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	if c == nil {
		return fmt.Errorf("stage instance %q's Google-made key: no key to stage", name)
	}
	present, err := d.pendingPresent(name, true)
	if err != nil {
		return err
	}
	if !present {
		return &noPending{name: name}
	}
	path := filepath.Join(d.pendingEntry(name), credentialsFile)
	if err := d.checkFile(path); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode instance %q's Google-made key", name)
	}
	return d.writeFileAtomic(path, data)
}

// PendingIdentityDirToRemove is PendingIdentityDir for a removal, which
// opens no key: an abandon's erase of a pending entry's device keys and its
// read of their anchors (ADR 0024 M3b.14, H7), the twin of
// InstanceIdentityDirToRemove. It refuses a name 'farcast install' would
// refuse before it builds the path, and a symbolic link or a non-directory
// in place of pending/, pending/<name>/ or identity/, where each is there
// (ErrUnsafePath); a directory other accounts can reach it accepts, as
// config's removals do, because a widened mode is when the keys are
// exposed, and an abandon must not keep them on disk. It needs none of them
// to be there.
func (d Dir) PendingIdentityDirToRemove(name string) (string, error) {
	if err := ValidateInstanceName(name); err != nil {
		return "", err
	}
	if err := d.checkTree(d.PendingDir(), name, identitySubdir, false); err != nil {
		return "", err
	}
	return filepath.Join(d.pendingEntry(name), identitySubdir), nil
}

// recordTempPrefix begins the name writeFileAtomic gives metadata.yaml's
// temporary file, which a process that dies inside SaveInstanceMetadata's
// write leaves in the instance directory.
const recordTempPrefix = ".tmp-" + metadataFile + "-"

// recordLeftovers reports whether name's instance directory, which is there,
// holds nothing but what an AdoptPending that stopped after its first step
// can leave in it: nothing, or the temporary files of a record whose write
// did not finish, each a regular file. files are those temporary files.
func (d Dir) recordLeftovers(name string) (files []string, only bool, err error) {
	entries, err := os.ReadDir(d.instanceDir(name))
	if err != nil {
		return nil, false, d.relPath(err)
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), recordTempPrefix) {
			return nil, false, nil
		}
		files = append(files, filepath.Join(d.instanceDir(name), e.Name()))
	}
	return files, true, nil
}

// removeLeftovers removes the temporary files recordLeftovers found.
func (d Dir) removeLeftovers(name string, files []string) error {
	for _, f := range files {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove instance %q's unfinished record: %w", name, d.relPath(err))
		}
	}
	return nil
}

// removeUnrecorded removes name's instance directory when it is a real
// directory in a real instances/, read by Lstat, and holds nothing but
// recordLeftovers' leftovers. Anything else there, a record included, it
// leaves as it is and does not refuse: the abandon that calls it acts on the
// pending entry, and what is in instances/ is not the entry's.
func (d Dir) removeUnrecorded(name string) error {
	for _, p := range []string{d.instancesDir(), d.instanceDir(name)} {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return d.relPath(err)
		}
		if !fi.IsDir() {
			return nil
		}
	}
	files, only, err := d.recordLeftovers(name)
	if err != nil || !only {
		return err
	}
	if err := d.removeLeftovers(name, files); err != nil {
		return err
	}
	if err := os.Remove(d.instanceDir(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove instance %q's directory, which holds no record: %w", name, d.relPath(err))
	}
	return nil
}

// The hand-off's steps, as adoptFault names them.
const (
	adoptCreate      = "create"
	adoptRecord      = "record"
	adoptCredentials = "credentials"
	adoptIdentity    = "identity"
	adoptRemove      = "remove"
)

// adoptFault, when set, is asked before each of the hand-off's steps whether
// to stop there, with the error it returns: the tests' crash windows. Nil in
// product code.
var adoptFault atomic.Pointer[func(step string) error]

// stopAt is adoptFault's answer for step: nil in product code.
func stopAt(step string) error {
	if f := adoptFault.Load(); f != nil {
		return (*f)(step)
	}
	return nil
}

// ErrAdoptionMismatch is a record that is not the hand-off of the pending
// entry by its name: it names another project, or another origin of it, or
// an identity other than the one the entry drew. The error that carries it
// names the field, never the value.
var ErrAdoptionMismatch = errors.New("the instance record is not the hand-off of its pending entry")

// AdoptPending hands name's pending entry over to an instance record, in
// pitfall 10.1's order, D7's:
//  1. CreateInstance;
//  2. SaveInstanceMetadata, of meta, which holds the Identity and the status
//     the entry's kind gives it (below);
//  3. the rename of pending/<name>/credentials.yaml, fallback 3's staged
//     Google-made key, to instances/<name>/credentials.yaml, where the entry
//     holds one (ADR 0024 M3b.14, H2), then the rename of
//     pending/<name>/identity to instances/<name>/identity;
//  4. RemovePending.
//
// So the record names the keys before they move, and the keys are in the
// instance before the pending entry goes: a stop at any point leaves either
// the pending entry whole, or a record ResumeAdoption finishes. It undoes
// nothing on a failure. An instance directory that is there and holds
// nothing, or nothing but the temporary files of a record whose write did
// not finish (recordLeftovers), is taken as step 1 done, since only an
// AdoptPending that stopped after it leaves one beside a pending entry;
// AdoptPending again removes those files and finishes that hand-off, which
// ResumeAdoption cannot, as it has no record to read.
//
// The record's status is provisioning for an install's entry, whose cluster
// is yet to be made, and running for a device add's, whose instance is
// there already (the M3b plan's M3b.16).
//
// It refuses, before step 1: a name 'farcast install' would refuse; a name
// with no pending entry, or one LoadPending refuses; a meta that names
// another instance, a status other than the entry's kind's, or an Identity
// CheckedIdentity refuses; a meta that is not this entry's hand-off
// (ErrAdoptionMismatch); a certificate-route role when the entry holds no
// identity/, as the record would name keys that are not there; a writer on
// google_made_key when the entry holds no credentials.yaml, and a
// credentials.yaml when the record's writer is on any other route (ADR 0024
// M3b.14), as the record would name a key that is not there, or the key
// would move into a record that does not use it; an entry not at
// PendingVerified while it holds an identity/ or a credentials.yaml, or the
// record puts a role on the certificate route (ErrPendingUnverified), as the
// keys would move with their enrolment windows open, or before the writer's
// reads confirmed the line's number; an instance directory that holds
// anything else, or a record; an identity/ or a credentials.yaml already in
// the instance; and a symbolic link, or anything but a private directory, in
// place of the directories it moves keys between, or anything but a file in
// place of credentials.yaml (ErrUnsafePath).
func (d Dir) AdoptPending(name string, meta *InstanceMetadata) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	p, err := d.LoadPending(name)
	if err != nil {
		return err
	}
	status := InstanceProvisioning
	if p.Kind == PendingDeviceAdd {
		status = InstanceRunning
	}
	switch {
	case meta == nil:
		return errors.New("adopt a pending entry: no instance record to adopt it into")
	case meta.Name != name:
		return fmt.Errorf("adopt instance %q's pending entry: the record names another instance", name)
	case meta.Status != status:
		return fmt.Errorf("adopt instance %q's pending %s: the record's status is not %s", name, p.Kind, status)
	}
	id, err := CheckedIdentity(meta)
	if err != nil {
		return err
	}
	if err := adoptionMatches(p, meta); err != nil {
		return err
	}
	src, dst, err := d.adoptionPaths(name)
	if err != nil {
		return err
	}
	srcPresent, err := d.checkDir(src, true)
	if err != nil {
		return err
	}
	if !srcPresent {
		for _, r := range id.Roles {
			if r.Route == RouteCertificate {
				return fmt.Errorf("adopt instance %q's pending entry: its %s role is on the %s route, and the entry holds no identity/ with its keys", name, r.Role, RouteCertificate)
			}
		}
	}
	keyPresent, err := d.pendingKeyPresent(name)
	if err != nil {
		return err
	}
	if err := requireVerified(p, id, srcPresent || keyPresent); err != nil {
		return err
	}
	switch writer, _ := id.RouteOf(RoleWriter); {
	case writer == RouteGoogleMadeKey && !keyPresent:
		return fmt.Errorf("adopt instance %q's pending entry: its writer is on %s, and the entry holds no %s", name, RouteGoogleMadeKey, credentialsFile)
	case writer != RouteGoogleMadeKey && keyPresent:
		return fmt.Errorf("adopt instance %q's pending entry: it holds a %s, and its writer is not on %s", name, credentialsFile, RouteGoogleMadeKey)
	}
	instPresent, err := d.checkDir(d.instanceDir(name), true)
	if err != nil {
		return err
	}
	var leftovers []string
	if instPresent {
		files, only, err := d.recordLeftovers(name)
		if err != nil {
			return err
		}
		if !only {
			return fmt.Errorf("adopt instance %q's pending entry: %w, or holds something already, at %s", name, ErrInstanceRecorded, d.rel(d.instanceDir(name)))
		}
		leftovers = files
	}

	if err := stopAt(adoptCreate); err != nil {
		return err
	}
	if !instPresent {
		if err := d.CreateInstance(name); err != nil {
			return err
		}
	}
	if err := stopAt(adoptRecord); err != nil {
		return err
	}
	if err := d.removeLeftovers(name, leftovers); err != nil {
		return err
	}
	if err := d.SaveInstanceMetadata(name, meta); err != nil {
		return err
	}
	if keyPresent {
		if err := d.moveCredentials(name); err != nil {
			return err
		}
	}
	if srcPresent {
		if err := d.moveIdentity(name, src, dst); err != nil {
			return err
		}
	}
	if err := stopAt(adoptRemove); err != nil {
		return err
	}
	return d.RemovePending(name)
}

// ResumeAdoption finishes a hand-off AdoptPending began and did not finish:
// when name has both a pending entry and an instance record, it moves the
// entry's credentials.yaml, fallback 3's staged key (ADR 0024 M3b.14), and
// then its identity/ into the instance, each unless it is there already,
// and then removes the entry. Each of its steps can stop and be run again.
//
// It refuses: a name 'farcast install' would refuse; a name with no pending
// entry (ErrNoPending), or one LoadPending refuses; a name with no record,
// marked ErrNoInstanceRecord, whose hand-off stopped before its record and
// is finished by AdoptPending again; a record whose Identity
// CheckedIdentity refuses, or that is not this entry's hand-off
// (ErrAdoptionMismatch); a credentials.yaml in the entry while the record's
// writer is not on google_made_key; a credentials.yaml in both the entry
// and the instance; an entry AdoptPending would refuse as not verified
// (ErrPendingUnverified); an identity/ in both the entry and the instance,
// where neither is moved over the other; and a symbolic link, or anything
// but a private directory, in place of either, or anything but a file in
// place of either credentials.yaml (ErrUnsafePath).
//
// An identity/ or a credentials.yaml in neither is no refusal: the entry's
// route kept no keys in one, or something outside farcast removed them,
// which the record's first use reports.
//
// An entry whose pending.yaml is gone beside a record is the hand-off's
// step 4 stopped inside RemovePending, which unlinks the entry's files
// before the entry, and ResumeAdoption finishes it (onlyRemovalLeft).
func (d Dir) ResumeAdoption(name string) error {
	left, err := d.leftToAdopt(name)
	if err != nil {
		return err
	}
	if left.key {
		if err := d.moveCredentials(name); err != nil {
			return err
		}
	}
	if left.identity {
		if err := d.moveIdentity(name, left.src, left.dst); err != nil {
			return err
		}
	}
	if err := stopAt(adoptRemove); err != nil {
		return err
	}
	return d.RemovePending(name)
}

// CheckAdoption is what ResumeAdoption would refuse of name now, or nil, and
// changes nothing. A release asks it before it marks the record of a hand-off
// that stopped (ADR 0024 M3b.13): one it cannot finish on this machine is
// refused while the record still says what it said.
func (d Dir) CheckAdoption(name string) error {
	_, err := d.leftToAdopt(name)
	return err
}

// adoptionLeft is what a stopped hand-off has still to do before its entry is
// removed: the entry's credentials.yaml to move (key), and its identity/, from
// src to dst (identity).
type adoptionLeft struct {
	key, identity bool
	src, dst      string
}

// leftToAdopt is name's adoptionLeft, or ResumeAdoption's refusal. It changes
// nothing.
func (d Dir) leftToAdopt(name string) (left adoptionLeft, err error) {
	if err := ValidateInstanceName(name); err != nil {
		return left, err
	}
	p, err := d.LoadPending(name)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist) && !errors.Is(err, ErrNoPending):
		return left, d.onlyRemovalLeft(name, err)
	default:
		return left, err
	}
	if left.src, left.dst, err = d.adoptionPaths(name); err != nil {
		return left, err
	}
	meta, err := d.LoadInstanceMetadata(name)
	if errors.Is(err, ErrNoInstanceRecord) {
		return left, fmt.Errorf("resume instance %q's hand-off: %w; its hand-off stopped before its record, and adopting the entry again finishes it", name, err)
	}
	if err != nil {
		return left, fmt.Errorf("resume instance %q's hand-off: %w", name, err)
	}
	id, err := CheckedIdentity(meta)
	if err != nil {
		return left, err
	}
	if err := adoptionMatches(p, meta); err != nil {
		return left, err
	}
	if left.identity, err = d.checkDir(left.src, true); err != nil {
		return left, err
	}
	if left.key, err = d.pendingKeyPresent(name); err != nil {
		return left, err
	}
	if left.key {
		if writer, _ := id.RouteOf(RoleWriter); writer != RouteGoogleMadeKey {
			return left, fmt.Errorf("resume instance %q's hand-off: its pending entry holds a %s, and its record's writer is not on %s", name, credentialsFile, RouteGoogleMadeKey)
		}
		instKey := filepath.Join(d.instanceDir(name), credentialsFile)
		if err := d.checkFile(instKey); err != nil {
			return left, err
		}
		if _, err := os.Lstat(instKey); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return left, d.relPath(err)
			}
			return left, fmt.Errorf("resume instance %q's hand-off: both its pending entry and the instance hold a %s, and neither is moved over the other", name, credentialsFile)
		}
	}
	if err := requireVerified(p, id, left.identity || left.key); err != nil {
		return left, err
	}
	if left.identity {
		return left, d.identityFree(name, left.dst)
	}
	return left, nil
}

// onlyRemovalLeft is leftToAdopt for name's entry whose pending.yaml is
// gone (loadErr, LoadPending's fs.ErrNotExist): nil where nothing is left of
// the hand-off but the entry's removal. Beside a record that
// CheckedIdentity passes and that names this instance, with no identity/
// and no credentials.yaml in the entry, it is the hand-off's step 4 stopped
// inside RemovePending, after the keys moved and pending.yaml was removed
// (RemovePending removes identity/ and credentials.yaml before pending.yaml),
// and ResumeAdoption removes the entry, as step 4 would have: the entry holds
// nothing step 4 does not remove. With no record it is a CreatePending that stopped
// before its write, which is abandoned, not handed off; and keys or a
// Google-made key in an entry with no pending record are left to the
// operator. Each is refused with nothing changed.
func (d Dir) onlyRemovalLeft(name string, loadErr error) error {
	meta, err := d.LoadInstanceMetadata(name)
	if errors.Is(err, ErrNoInstanceRecord) {
		return fmt.Errorf("resume instance %q's hand-off: %w; the entry holds no pending record and the instance no record, and an entry that was never written is abandoned, not handed off", name, loadErr)
	}
	if err != nil {
		return fmt.Errorf("resume instance %q's hand-off: %w", name, err)
	}
	if _, err := CheckedIdentity(meta); err != nil {
		return err
	}
	if meta.Name != name {
		return fmt.Errorf("instance %q: %w: name differs", name, ErrAdoptionMismatch)
	}
	src, err := d.PendingIdentityDir(name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(src); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("resume instance %q's hand-off: %w; the entry still holds an identity/ with no pending record beside it, and nothing is moved or removed", name, loadErr)
	}
	key := filepath.Join(d.pendingEntry(name), credentialsFile)
	if _, err := os.Lstat(key); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("resume instance %q's hand-off: %w; the entry still holds a %s with no pending record beside it, and nothing is moved or removed", name, loadErr, credentialsFile)
	}
	return nil
}

// requireVerified refuses, as ErrPendingUnverified, a hand-off of p before
// its state is PendingVerified, when the entry holds keys, an identity/ or a
// credentials.yaml (fallback 3's Google-made key, staged once the writer's
// reads confirmed the line's number, and saved at PendingVerified after it),
// or the record puts any role on the certificate route. config cannot see
// devicekey's enrolling markers (PendingVerified says why the state is
// enough). keys is whether the entry holds either.
func requireVerified(p *Pending, id *Identity, keys bool) error {
	if p.State == PendingVerified {
		return nil
	}
	certificate := false
	for _, r := range id.Roles {
		certificate = certificate || r.Route == RouteCertificate
	}
	if keys || certificate {
		return fmt.Errorf("adopt instance %q's pending entry: %w; it is at %s, and is handed off only at %s", p.Name, ErrPendingUnverified, p.State, PendingVerified)
	}
	return nil
}

// adoptionPaths are the hand-off's identity/ in the pending entry and in the
// instance, refusing an unsafe pending/, pending/<name>/, instances/ or
// instances/<name>/ (checkTree).
func (d Dir) adoptionPaths(name string) (src, dst string, err error) {
	src, err = d.PendingIdentityDir(name)
	if err != nil {
		return "", "", err
	}
	dst, err = d.InstanceIdentityDir(name)
	if err != nil {
		return "", "", err
	}
	return src, dst, nil
}

// moveCredentials is the first half of the hand-off's step 3 (ADR 0024
// M3b.14): it renames name's pending credentials.yaml, fallback 3's staged
// Google-made key, to instances/<name>/credentials.yaml, refusing a
// destination that is there, whatever it is, as moveIdentity does: a key
// there is not the hand-off's to replace.
func (d Dir) moveCredentials(name string) error {
	src := filepath.Join(d.pendingEntry(name), credentialsFile)
	dst := filepath.Join(d.instanceDir(name), credentialsFile)
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("adopt instance %q's pending entry: %s is there already, and the entry's %s is not moved over it", name, d.rel(dst), credentialsFile)
	}
	if err := stopAt(adoptCredentials); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("adopt instance %q's pending entry: move its %s: %w", name, credentialsFile, d.relPath(err))
	}
	return nil
}

// moveIdentity is the hand-off's step 3: it renames src to dst, refusing a
// dst that is there, whatever it is. rename(2) would put a directory over an
// empty one, and a directory there is not the hand-off's to replace.
func (d Dir) moveIdentity(name, src, dst string) error {
	if err := d.identityFree(name, dst); err != nil {
		return err
	}
	if err := stopAt(adoptIdentity); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("adopt instance %q's pending entry: move its keys: %w", name, d.relPath(err))
	}
	return nil
}

// identityFree refuses to move the entry's keys to dst, the instance's
// identity/, where anything is there already.
func (d Dir) identityFree(name, dst string) error {
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return d.relPath(err)
		}
		return fmt.Errorf("adopt instance %q's pending entry: %s is there already, and the entry's keys are not moved over it", name, d.rel(dst))
	}
	return nil
}

// adoptionMatches refuses a record that is not the hand-off of p: one that
// names another instance or project, that says the project came from
// elsewhere (ProjectOrigin), that holds no Identity, or whose Identity
// differs from any ID p drew, or from p's project number, where p has one.
// Without it, a pending entry's keys could move into another install's
// record of the same name, and a record could lose the mark that its
// project is left over once it is released.
func adoptionMatches(p *Pending, meta *InstanceMetadata) error {
	mismatch := func(field string) error {
		return fmt.Errorf("instance %q: %w: %s differs", p.Name, ErrAdoptionMismatch, field)
	}
	if meta.Name != p.Name {
		return mismatch("name")
	}
	if meta.Project != p.Project {
		return mismatch("project")
	}
	if meta.ProjectOrigin != p.ProjectOrigin {
		return mismatch("project_origin")
	}
	id := meta.Identity
	if id == nil {
		return mismatch("identity")
	}
	provider := func(role string) string {
		for _, r := range id.Roles {
			if r.Role == role {
				return r.Provider
			}
		}
		return ""
	}
	for _, f := range []struct{ field, drew, has string }{
		{"identity.project_number", p.ProjectNumber, id.ProjectNumber},
		{"identity.pool", p.Draw.Pool, id.Pool},
		{"identity.reader_account", p.Draw.ReaderAccount, id.ReaderAccount},
		{"identity.writer_account", p.Draw.WriterAccount, id.WriterAccount},
		{"identity.node_account", p.Draw.NodeAccount, id.NodeAccount},
		{"identity.condition_title", p.Draw.ConditionTitle, id.ConditionTitle},
		{"the reader's provider", p.Draw.ReaderProvider, provider(RoleReader)},
		{"the writer's provider", p.Draw.WriterProvider, provider(RoleWriter)},
	} {
		if f.drew != "" && f.drew != f.has {
			return mismatch(f.field)
		}
	}
	return nil
}
